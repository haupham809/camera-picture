package api

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/protocol"
)

// SetAudit bật nhật ký hoạt động và endpoint GET /v1/audit. Không gọi thì thao tác
// người dùng vẫn chạy bình thường (chỉ cảnh báo), còn route đọc trả 501.
func (s *Server) SetAudit(svc *audit.Service) { s.audit = svc }

// record ghi một hoạt động. Mọi lỗi — kể cả chưa cấu hình — chỉ cảnh báo: đây là
// việc phụ, không bao giờ được làm hỏng thao tác người dùng vừa thực hiện.
func (s *Server) record(ctx context.Context, userID string, action audit.Action, targetKind, targetID string, metadata map[string]string) {
	if s.audit == nil {
		s.log.Warn("không ghi được nhật ký hoạt động: chưa cấu hình", "action", string(action))
		return
	}
	s.audit.Record(ctx, userID, action, targetKind, targetID, metadata)
}

type auditListResponse struct {
	Events []audit.Event `json:"events"`
	// NextBefore rỗng/omitted nghĩa là đã hết.
	NextBefore string `json:"nextBefore,omitempty"`
}

// listAudit trả nhật ký của ĐÚNG người đang đăng nhập, mới nhất trước.
func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	if s.audit == nil {
		s.notConfigured(w, "nhật ký hoạt động")
		return
	}
	q := r.URL.Query()
	limit, err := parseInt64(q.Get("limit"), 0)
	if err != nil || limit < 0 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "limit phải là số nguyên không âm")
		return
	}
	before, err := decodeAuditCursor(q.Get("before"))
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "con trỏ phân trang không hợp lệ")
		return
	}

	n := audit.ClampLimit(int(limit))
	list, err := s.audit.List(r.Context(), user.ID, n, before)
	if err != nil {
		if errors.Is(err, audit.ErrInvalidCursor) {
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "con trỏ phân trang không hợp lệ")
			return
		}
		s.log.Error("liệt kê nhật ký hoạt động", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}
	if list == nil {
		list = []audit.Event{}
	}
	resp := auditListResponse{Events: list}
	// Trang đầy thì CÓ THỂ còn nữa. Trường hợp vừa khít tốn thêm một lượt gọi trả
	// về rỗng, rẻ hơn bỏ sót.
	if len(list) == n {
		resp.NextBefore = encodeAuditCursor(list[len(list)-1])
	}
	// Nhật ký bảo mật là dữ liệu riêng: đừng để proxy hay URLCache giữ lại.
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK, resp)
}

// Con trỏ mờ với client: gộp (thời điểm, id) để đổi cách phân trang sau này mà
// không vỡ app đã cài. Cùng định dạng với con trỏ danh sách buổi chụp.
func encodeAuditCursor(ev audit.Event) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(ev.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + ev.ID))
}

func decodeAuditCursor(raw string) (*audit.Cursor, error) {
	if raw == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, audit.ErrInvalidCursor
	}
	at, id, ok := strings.Cut(string(b), "|")
	if !ok || id == "" || strings.Contains(id, "\x00") {
		return nil, audit.ErrInvalidCursor
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, audit.ErrInvalidCursor
	}
	return &audit.Cursor{CreatedAt: t, ID: id}, nil
}
