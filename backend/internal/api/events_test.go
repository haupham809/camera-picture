package api

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

type eventServer struct {
	*httptest.Server
	hub    *events.Hub
	client *testClient
	sid    string
}

// newEventServer chạy qua TCP thật: hạn ghi và việc client ngắt giữa chừng không tồn tại
// trong httptest.ResponseRecorder.
func newEventServer(t *testing.T, tune func(*eventTimings), config ...func(*http.Server)) *eventServer {
	t.Helper()
	hub := events.NewHub()
	mem := memory.New(ids.New, time.Now)
	mem.OnRevision(func(id string, n int64) {
		hub.Publish(events.Event{Kind: events.KindRevision, SessionID: id, Revision: n})
	})
	users := memrepo.New(time.Now)
	srv := New(mem, auth.NewService(users, nil, time.Now), StorageDeps{},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	srv.SetAccounts(account.NewMemRepo(users.DeleteUser, mem.DeleteUser), nil)
	srv.SetEvents(hub)
	srv.eventTimings.settle = time.Millisecond
	if tune != nil {
		tune(&srv.eventTimings)
	}
	h := srv.Routes()
	ts := httptest.NewUnstartedServer(h)
	for _, fn := range config {
		fn(ts.Config)
	}
	ts.Start()
	t.Cleanup(ts.Close)
	t.Cleanup(hub.Close)
	c := signUpAs(t, h, "chu@example.com")
	sess := decodeInto[store.Session](t, c.do(t, "POST", "/v1/sessions", map[string]any{"name": "Cưới"}))
	return &eventServer{Server: ts, hub: hub, client: c, sid: sess.ID}
}

func (s *eventServer) push(t *testing.T, clientID string) {
	t.Helper()
	rec := s.client.do(t, "POST", "/v1/sessions/"+s.sid+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: clientID, Filename: clientID, Format: "NEF"}}})
	if rec.Code != 200 {
		t.Fatalf("đẩy ảnh: %d %s", rec.Code, rec.Body.String())
	}
}

type stream struct {
	t     *testing.T
	res   *http.Response
	lines chan string // đóng khi luồng kết thúc
}

func (s *eventServer) open(t *testing.T, token string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", s.URL+"/v1/sessions/"+s.sid+"/events", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	st := &stream{t: t, res: res, lines: make(chan string, 1000)}
	go func() {
		defer close(st.lines)
		defer res.Body.Close()
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			st.lines <- sc.Text()
		}
	}()
	return st
}

// until đọc tới dòng mong đợi; "" nghĩa là tới khi luồng kết thúc.
func (s *stream) until(want string) {
	s.t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case line, ok := <-s.lines:
			if !ok {
				if want != "" {
					s.t.Fatalf("luồng kết thúc khi đang chờ %q", want)
				}
				return
			}
			if want != "" && line == want {
				return
			}
		case <-timeout:
			s.t.Fatalf("quá lâu mà không thấy %q", want)
		}
	}
}

func TestEventStream(t *testing.T) {
	s := newEventServer(t, func(e *eventTimings) { e.heartbeat = 30 * time.Millisecond })
	s.push(t, "a")
	st := s.open(t, s.client.token)
	h := st.res.Header
	if st.res.StatusCode != 200 || h.Get("Content-Type") != "text/event-stream; charset=utf-8" ||
		h.Get("X-Accel-Buffering") != "no" || !strings.Contains(h.Get("Cache-Control"), "no-transform") {
		t.Fatalf("mở luồng: %d %v", st.res.StatusCode, h)
	}
	st.until(`data: {"revision":1}`) // trạng thái hiện tại, không cần đợi thay đổi
	s.push(t, "b")
	st.until("event: revision")
	st.until(`data: {"revision":2}`)
	st.until(":")

	s.hub.Publish(events.Event{Kind: events.KindFeedback, SessionID: s.sid, ShareID: "link"})
	st.until("event: feedback")
	st.until(`data: {"shareId":"link"}`)
	s.hub.Publish(events.Event{Kind: events.KindJob, SessionID: s.sid})
	st.until("event: job")
	s.hub.Resync()
	st.until("event: resync")
}

func TestEventStreamOwnership(t *testing.T) {
	s := newEventServer(t, nil)
	stranger := signUpAs(t, s.Config.Handler, "la@example.com")
	if st := s.open(t, stranger.token); st.res.StatusCode != 404 {
		t.Errorf("người khác: %d, muốn 404", st.res.StatusCode)
	}
	if st := s.open(t, "token-gia"); st.res.StatusCode != 401 {
		t.Errorf("token giả: %d, muốn 401", st.res.StatusCode)
	}
	c := newAuthed(t)
	sess := decodeInto[store.Session](t, c.do(t, "POST", "/v1/sessions", map[string]any{"name": "x"}))
	if rec := c.do(t, "GET", "/v1/sessions/"+sess.ID+"/events", nil); rec.Code != 501 {
		t.Errorf("chưa bật: %d, muốn 501", rec.Code)
	}
}

func TestEventStreamEndsWhenAccessDoes(t *testing.T) {
	for name, revoke := range map[string]func(*eventServer) string{
		"đăng xuất":     func(*eventServer) string { return "POST /v1/auth/signout" },
		"xoá buổi chụp": func(s *eventServer) string { return "DELETE /v1/sessions/" + s.sid },
	} {
		t.Run(name, func(t *testing.T) {
			s := newEventServer(t, func(e *eventTimings) { e.recheck = 20 * time.Millisecond })
			st := s.open(t, s.client.token)
			st.until(`data: {"revision":0}`)
			time.Sleep(100 * time.Millisecond) // vài lượt kiểm lại khi quyền vẫn còn
			s.push(t, "a")
			st.until(`data: {"revision":1}`)

			method, path, _ := strings.Cut(revoke(s), " ")
			if rec := s.client.do(t, method, path, nil); rec.Code != 204 {
				t.Fatalf("%s: %d", path, rec.Code)
			}
			st.until("")
		})
	}
}

func TestEventStreamLimitTellsClientToWait(t *testing.T) {
	s := newEventServer(t, nil)
	first := s.open(t, s.client.token)
	first.until(`data: {"revision":0}`)
	for range events.MaxPerUser {
		s.open(t, s.client.token).until(`data: {"revision":0}`)
	}
	first.until("retry: 60000")
	first.until("")
}

func TestShutdownDoesNotWaitForStreams(t *testing.T) {
	s := newEventServer(t, nil)
	st := s.open(t, s.client.token)
	st.until(`data: {"revision":0}`)
	s.hub.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.Config.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown: %v", err)
	}
	st.until("")
}

func TestEventStreamOutlivesWriteTimeout(t *testing.T) {
	s := newEventServer(t, func(e *eventTimings) { e.heartbeat = 50 * time.Millisecond },
		func(srv *http.Server) { srv.WriteTimeout = 100 * time.Millisecond })
	st := s.open(t, s.client.token)
	st.until(`data: {"revision":0}`)
	time.Sleep(300 * time.Millisecond)
	s.push(t, "a")
	st.until(`data: {"revision":1}`)
}

// Client giữ kết nối mà không đọc: chỉ có hạn ghi giải phóng được goroutine.
// Hạn ghi phải ngắn hơn nhiều mức "giao nhỏ giọt" của nhân macOS (với bộ đệm nhỏ,
// loopback vẫn nhận thêm vài KB mỗi ~100ms), nếu không lần ghi luôn kịp xong trước
// khi hết hạn và test chỉ đo tốc độ lõi của máy chạy.
func TestStalledClientIsDropped(t *testing.T) {
	ended := make(chan struct{})
	s := newEventServer(t, func(e *eventTimings) {
		e.heartbeat, e.write = 5*time.Microsecond, 30*time.Millisecond
	}, func(srv *http.Server) {
		next := srv.Handler
		srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r)
			close(ended)
		})
		srv.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
			_ = c.(*net.TCPConn).SetWriteBuffer(4096)
			return ctx
		}
	})
	conn, err := net.Dial("tcp", s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.(*net.TCPConn).SetReadBuffer(4096)
	_, _ = io.WriteString(conn, "GET /v1/sessions/"+s.sid+"/events HTTP/1.1\r\nHost: x\r\nAuthorization: Bearer "+
		s.client.token+"\r\n\r\n")
	select {
	case <-ended:
	case <-time.After(20 * time.Second):
		t.Error("client treo vẫn giữ goroutine")
	}
}
