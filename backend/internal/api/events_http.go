package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// eventTimings tách ra để test không phải chờ thật.
type eventTimings struct {
	// heartbeat phải ngắn hơn hạn im lặng của mọi thứ ở giữa: proxy thường 60 giây, và
	// URLSession của iOS cũng 60 giây.
	heartbeat time.Duration
	// recheck là thời gian tối đa một phiên đã thu hồi còn nhận được lời nhắc.
	recheck time.Duration
	// settle gom một loạt thay đổi dồn dập (lô ảnh, lượt xuất) thành một lần gửi.
	settle time.Duration
	// write là hạn cho mỗi lần ghi; quá hạn nghĩa là client không còn đọc nữa.
	write time.Duration
}

var defaultEventTimings = eventTimings{
	heartbeat: 20 * time.Second,
	recheck:   30 * time.Second,
	settle:    200 * time.Millisecond,
	write:     10 * time.Second,
}

// evictedRetry bảo client bị ngắt vì mở quá nhiều kết nối hãy chờ, nếu không hai nhóm
// thiết bị sẽ thay nhau đá nhau ra liên tục.
const evictedRetry = "retry: 60000\n\n"

// SetEvents bật GET /v1/sessions/{id}/events. Người gọi tự đóng hub khi tắt server.
func (s *Server) SetEvents(hub *events.Hub) { s.events, s.eventTimings = hub, defaultEventTimings }

// sessionEvents giữ kết nối và gửi lời nhắc dạng server-sent events cho người có
// quyền đọc buổi chụp (chủ studio hoặc thành viên owner/editor/viewer).
//
// Token chỉ nằm trong header như mọi route khác. EventSource của trình duyệt không gửi
// được header, nhưng đưa token vào URL là ghi nó vào log của mọi proxy trên đường.
func (s *Server) sessionEvents(w http.ResponseWriter, r *http.Request) {
	if s.events == nil {
		s.notConfigured(w, "cập nhật tức thời")
		return
	}
	sessionID := r.PathValue("sessionID")
	actor, ok := s.actorID(w, r)
	if !ok {
		return
	}
	sess, _, err := s.authz.AuthorizeSession(r.Context(), actor, sessionID, authz.ActionRead)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeSession")
		return
	}
	sub, err := s.events.SubscribeStudio(actor, sess.UserID, sess.ID)
	if err != nil {
		fail(w, http.StatusServiceUnavailable, protocol.ErrCodeInternal, err.Error())
		return
	}
	defer sub.Close()
	// Đọc revision SAU khi đã nghe: thay đổi rơi vào giữa hai bước thì hoặc nằm trong số
	// này, hoặc tới bằng lời nhắc, không thể lọt cả hai.
	if sess, err = s.store.GetSession(r.Context(), sess.ID); err != nil {
		s.failStore(w, err, "GetSession")
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	// no-transform cấm proxy nén, và nén nghĩa là gom đủ khối mới gửi. X-Accel-Buffering
	// là cách nginx cho từng phản hồi tắt bộ đệm.
	h.Set("Cache-Control", "no-store, no-transform")
	h.Set("X-Accel-Buffering", "no")
	h.Set("X-Content-Type-Options", "nosniff")

	out := eventWriter{w: w, rc: http.NewResponseController(w), timeout: s.eventTimings.write}
	sent := sess.Revision
	// Đệm vì có tầng mạng giữ lại vài trăm byte đầu rồi mới giao.
	if out.send(":"+strings.Repeat(" ", 1024)+"\n\n"+revisionEvent(sent)) != nil {
		return
	}

	heartbeat := time.NewTicker(s.eventTimings.heartbeat)
	defer heartbeat.Stop()
	recheck := time.NewTicker(s.eventTimings.recheck)
	defer recheck.Stop()
	for {
		var msg string
		select {
		case <-r.Context().Done():
			return
		case <-sub.Done():
			if sub.Evicted() {
				_ = out.send(evictedRetry)
			}
			return
		case <-heartbeat.C:
			msg = ":\n\n"
		case <-recheck.C:
			fresh, ok := s.stillAllowed(r, actor, sess)
			if !ok {
				return
			}
			// Tiện thể bù lời nhắc bị lỡ khi kết nối nghe Postgres đang đứt.
			if fresh.Revision > sent {
				sent = fresh.Revision
				msg = revisionEvent(sent)
			}
		case <-sub.Wake():
			select {
			case <-r.Context().Done():
				return
			case <-time.After(s.eventTimings.settle):
			}
			p := sub.Take()
			if p.Revision > sent {
				sent = p.Revision
				msg += revisionEvent(sent)
			}
			for _, id := range p.Shares {
				msg += event("feedback", map[string]string{"shareId": id})
			}
			for _, id := range p.Orders {
				msg += event("order", map[string]string{"shareId": id})
			}
			if p.Job {
				msg += event("job", struct{}{})
			}
			if p.Resync {
				msg += event("resync", struct{}{})
			}
		}
		if msg != "" && out.send(msg) != nil {
			return
		}
	}
}

// stillAllowed kiểm lại phiên và quyền của một kết nối đang mở. requireAuth chỉ
// chạy lúc bắt đầu, còn kết nối này sống hàng giờ — thành viên có thể bị xoá khỏi
// studio hoặc bị hạ vai trò giữa chừng.
func (s *Server) stillAllowed(r *http.Request, actorID string, was store.Session) (store.Session, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	user, err := s.auth.Authenticate(ctx, bearerToken(r))
	if err != nil || user.ID != actorID {
		return was, false
	}
	now, _, err := s.authz.AuthorizeSession(ctx, actorID, was.ID, authz.ActionRead)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrForbidden) {
		return was, false
	}
	if err != nil {
		return was, true // cơ sở dữ liệu trục trặc không phải là mất quyền
	}
	return now, true
}

type eventWriter struct {
	w       io.Writer
	rc      *http.ResponseController
	timeout time.Duration
}

// send đặt lại hạn ghi trước MỖI lần ghi: hạn này thay cho WriteTimeout của server (vốn
// tính cho cả phản hồi), và là thứ duy nhất giải phóng goroutine khi client treo.
func (e eventWriter) send(msg string) error {
	err := e.rc.SetWriteDeadline(time.Now().Add(e.timeout))
	if err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if _, err := io.WriteString(e.w, msg); err != nil {
		return err
	}
	return e.rc.Flush()
}

func revisionEvent(n int64) string { return event("revision", map[string]int64{"revision": n}) }

func event(name string, data any) string {
	raw, _ := json.Marshal(data)
	return "event: " + name + "\ndata: " + string(raw) + "\n\n"
}
