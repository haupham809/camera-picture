package booking

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/mail"
	"github.com/hauph/camera/backend/internal/mail/smtptest"
	"github.com/hauph/camera/backend/internal/notify"
)

type notifyMailBox struct {
	srv  *smtptest.Server
	q    *mail.Queue
	logs *bytes.Buffer
	once sync.Once
}

func newNotifyMailBox(t *testing.T, opts smtptest.Options) *notifyMailBox {
	t.Helper()
	s := smtptest.Start(t, opts)
	var logs bytes.Buffer
	c, err := mail.New(mail.Config{
		Host: s.Host, Port: s.Port, RootCAs: s.RootCAs,
		From: "hfoto <no-reply@example.com>", Security: mail.NoTLS,
	})
	if err != nil {
		t.Fatalf("mail.New: %v", err)
	}
	q := mail.NewQueue(c, slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = q.Shutdown(ctx)
	})
	return &notifyMailBox{srv: s, q: q, logs: &logs}
}

func (b *notifyMailBox) drain(t *testing.T) {
	t.Helper()
	b.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := b.q.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	})
}

func (b *notifyMailBox) waitTo(t *testing.T, to string, n int) smtptest.Mail {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var got []smtptest.Mail
		for _, m := range b.srv.Mails() {
			if m.To == to {
				got = append(got, m)
			}
		}
		if len(got) >= n {
			return got[n-1]
		}
		if time.Now().After(deadline) {
			t.Fatalf("chờ thư thứ %d tới %s, mới có %d", n, to, len(got))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (b *notifyMailBox) count(to string) int {
	n := 0
	for _, m := range b.srv.Mails() {
		if m.To == to {
			n++
		}
	}
	return n
}

func newNotifyBookEnv(t *testing.T, n *notify.Notifier, ownerEmail string, logs *bytes.Buffer) *bookEnv {
	t.Helper()
	clk := &testClock{t: t0}
	repo := NewMemRepo()
	h, err := New(Deps{
		Repo: repo, PublicBaseURL: "http://book.test", Now: clk.now,
		ClientIP: func(r *http.Request) string { return "203.0.113.1" },
		RequireAuth: func(next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				u := r.Header.Get("X-User")
				next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
			}
		},
		UserID: func(ctx context.Context) (string, bool) {
			u, _ := ctx.Value(ctxKey{}).(string)
			return u, u != ""
		},
		Notify:     n,
		OwnerEmail: func(context.Context, string) string { return ownerEmail },
		Log:        slog.New(slog.NewTextHandler(logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &bookEnv{t: t, srv: srv, clock: clk, repo: repo}
}

func bookingReqBody(key, pkgID, name, phone, email, note, date, clock string) string {
	b, _ := json.Marshal(map[string]any{
		"idempotencyKey": key, "packageId": pkgID,
		"customer":    map[string]any{"name": name, "phone": phone, "email": email, "note": note},
		"desiredDate": date, "desiredTime": clock,
	})
	return string(b)
}

func TestBookingNotifications(t *testing.T) {
	box := newNotifyMailBox(t, smtptest.Options{})
	var handlerLogs bytes.Buffer
	e := newNotifyBookEnv(t, notify.New(box.q), "studio@example.test", &handlerLogs)
	owner := ids.New()
	pkg, link := e.setupStudio(owner)
	base := "/book/" + link.Token
	date, clock := "2027-01-12", "09:30"

	create := func(path, body string) (int, reqResp) {
		r := e.do("POST", path, body)
		var out struct {
			Request reqResp `json:"request"`
		}
		if r.status == 200 || r.status == 201 {
			r.into(t, &out)
		}
		return r.status, out.Request
	}
	requestID := func(code string) string {
		var list struct {
			Requests []ownerRequestPayload `json:"requests"`
		}
		e.as(owner, "GET", "/v1/booking/requests", "").want(t, 200).into(t, &list)
		for _, r := range list.Requests {
			if r.Code == code {
				return r.ID
			}
		}
		t.Fatalf("không thấy yêu cầu %s", code)
		return ""
	}

	// 1. Khách gửi yêu cầu lang=en: khách nhận thư tiếng Anh, studio nhận tiếng Việt.
	body1 := bookingReqBody("notify-bk-0001", pkg.ID, "Cô dâu Lan", "0900000001", "khach@example.test", "Chụp buổi sáng", date, clock)
	status, r1 := create(base+"/requests?lang=en", body1)
	if status != 201 {
		t.Fatalf("tạo yêu cầu = %d", status)
	}
	cust := box.waitTo(t, "khach@example.test", 1)
	for _, want := range []string{"Booking request " + r1.Code + " received", "Booking request received", "Cưới căn bản", date + " " + clock, "500,000 VND", "0123456789", "VietQR (EMVCo): 000201", "enter request code " + r1.Code} {
		if !strings.Contains(cust.Subject+cust.Text+cust.HTML, want) {
			t.Errorf("thư khách en thiếu %q\nsubject=%q\ntext=%s", want, cust.Subject, cust.Text)
		}
	}
	if !strings.Contains(cust.HTML, `<html lang="en">`) {
		t.Error("thư khách en thiếu html lang=en")
	}
	studio := box.waitTo(t, "studio@example.test", 1)
	for _, want := range []string{"Yêu cầu đặt lịch mới " + r1.Code, "Cô dâu Lan", "0900000001", "khach@example.test", "Chụp buổi sáng", "Cưới căn bản", "2 giờ ngoài trời", "500.000 đ"} {
		if !strings.Contains(studio.Subject+studio.Text+studio.HTML, want) {
			t.Errorf("thư studio thiếu %q\nsubject=%q", want, studio.Subject)
		}
	}

	// Gửi lại cùng khoá idempotency: trả yêu cầu cũ, không gửi thêm thư.
	if s, again := create(base+"/requests?lang=en", body1); s != 200 || again.Code != r1.Code {
		t.Fatalf("gửi lại = %d, %s", s, again.Code)
	}

	id1 := requestID(r1.Code)
	// 2. Xác nhận → khách nhận thư; lặp lại cùng trạng thái không gửi thư.
	e.as(owner, "POST", "/v1/booking/requests/"+id1+"/status", `{"status":"confirmed"}`).want(t, 200)
	m2 := box.waitTo(t, "khach@example.test", 2)
	if m2.Subject != "Yêu cầu đặt lịch "+r1.Code+" đã được xác nhận" || !strings.Contains(m2.Text, "VietQR (EMVCo)") {
		t.Errorf("thư xác nhận sai: %q\n%s", m2.Subject, m2.Text)
	}
	e.as(owner, "POST", "/v1/booking/requests/"+id1+"/status", `{"status":"confirmed"}`).want(t, 200)
	// 3. Xác nhận cọc: báo khách một lần; lặp lại hoặc bỏ xác nhận thì im.
	e.as(owner, "PUT", "/v1/booking/requests/"+id1+"/deposit", `{"paid":true,"reference":"FT-1"}`).want(t, 200)
	m3 := box.waitTo(t, "khach@example.test", 3)
	if m3.Subject != "Đã nhận tiền cọc yêu cầu "+r1.Code || !strings.Contains(m3.Text, "500.000 đ") {
		t.Errorf("thư nhận cọc sai: %q\n%s", m3.Subject, m3.Text)
	}
	e.as(owner, "PUT", "/v1/booking/requests/"+id1+"/deposit", `{"paid":true,"reference":"FT-1"}`).want(t, 200)
	e.as(owner, "PUT", "/v1/booking/requests/"+id1+"/deposit", `{"paid":false}`).want(t, 200)
	e.as(owner, "PUT", "/v1/booking/requests/"+id1+"/deposit", `{"paid":true,"reference":"FT-2"}`).want(t, 200)
	box.waitTo(t, "khach@example.test", 4)
	// Huỷ: khách nhận thư huỷ, không kèm VietQR.
	e.as(owner, "POST", "/v1/booking/requests/"+id1+"/status", `{"status":"cancelled"}`).want(t, 200)
	m5 := box.waitTo(t, "khach@example.test", 5)
	if m5.Subject != "Yêu cầu đặt lịch "+r1.Code+" đã bị huỷ" || strings.Contains(m5.Text, "VietQR") {
		t.Errorf("thư huỷ sai: %q\n%s", m5.Subject, m5.Text)
	}

	// 4. Hoàn tất: yêu cầu khác đi pending → confirmed → completed.
	body2 := bookingReqBody("notify-bk-0002", pkg.ID, "Anh Xong", "0900000002", "xong@example.test", "", date, clock)
	if s, r2 := create(base+"/requests", body2); s != 201 {
		t.Fatalf("tạo yêu cầu 2 = %d", s)
	} else {
		id2 := requestID(r2.Code)
		box.waitTo(t, "xong@example.test", 1)
		box.waitTo(t, "studio@example.test", 2)
		e.as(owner, "POST", "/v1/booking/requests/"+id2+"/status", `{"status":"confirmed"}`).want(t, 200)
		box.waitTo(t, "xong@example.test", 2)
		e.as(owner, "POST", "/v1/booking/requests/"+id2+"/status", `{"status":"completed"}`).want(t, 200)
		if m := box.waitTo(t, "xong@example.test", 3); m.Subject != "Yêu cầu đặt lịch "+r2.Code+" đã hoàn tất" {
			t.Errorf("thư hoàn tất sai: %q", m.Subject)
		}
	}

	// 5. Không có email khách: chỉ studio nhận thư báo.
	body3 := bookingReqBody("notify-bk-0003", pkg.ID, "Chị Không Email", "0900000003", "", "", date, "")
	if s, _ := create(base+"/requests", body3); s != 201 {
		t.Fatalf("tạo yêu cầu không email = %d", s)
	}
	if m := box.waitTo(t, "studio@example.test", 3); !strings.Contains(m.Subject, "Yêu cầu đặt lịch mới") || !strings.Contains(m.Text, "0900000003") {
		t.Errorf("thư studio cho yêu cầu không email sai: %q", m.Subject)
	}

	// 6. Chèn HTML trong tên, ghi chú và tên/mô tả gói: bản HTML escape.
	var xssPkg pkgResp
	e.as(owner, "POST", "/v1/booking/packages",
		`{"name":"<b>Cưới</b>","description":"<script>alert(4)</script>","durationMinutes":60,"price":100000,"deposit":0,"active":true}`).
		want(t, 201).into(t, &xssPkg)
	body4 := bookingReqBody("notify-bk-0004", xssPkg.ID, `<script>alert(1)</script>`, "0900000004", "xss@example.test", `<img src=x onerror=alert(2)> & "note"`, date, clock)
	if s, _ := create(base+"/requests", body4); s != 201 {
		t.Fatalf("tạo yêu cầu chèn HTML = %d", s)
	}
	mx := box.waitTo(t, "xss@example.test", 1)
	if strings.Contains(mx.HTML, `<script>alert(1)</script>`) || strings.Contains(mx.HTML, "<img src=x") || strings.Contains(mx.HTML, "<script>alert(4)</script>") || strings.Contains(mx.HTML, "<b>Cưới</b>") {
		t.Error("thư khách chứa HTML chưa escape")
	}
	for _, want := range []string{"&lt;script&gt;alert(1)&lt;/script&gt;", "&lt;img src=x onerror=alert(2)&gt;", "&lt;script&gt;alert(4)&lt;/script&gt;", "&lt;b&gt;Cưới&lt;/b&gt;"} {
		if !strings.Contains(mx.HTML, want) {
			t.Errorf("thư khách thiếu dạng đã escape %q", want)
		}
	}
	msx := box.waitTo(t, "studio@example.test", 4)
	if strings.Contains(msx.HTML, "<img src=x") || !strings.Contains(msx.HTML, "&lt;img src=x onerror=alert(2)&gt;") {
		t.Error("thư studio chứa ghi chú chưa escape")
	}

	// 7. lang lạ rơi về tiếng Việt.
	body5 := bookingReqBody("notify-bk-0005", pkg.ID, "Bạn Việt", "0900000005", "vi@example.test", "", date, "")
	if s, r5 := create(base+"/requests?lang=xx", body5); s != 201 {
		t.Fatalf("tạo yêu cầu lang lạ = %d", s)
	} else if m := box.waitTo(t, "vi@example.test", 1); !strings.HasPrefix(m.Subject, "Đã nhận yêu cầu đặt lịch "+r5.Code) {
		t.Errorf("lang lạ không rơi về vi: %q", m.Subject)
	}
	box.waitTo(t, "studio@example.test", 5)

	box.drain(t)
	if got := box.count("khach@example.test"); got != 5 {
		t.Errorf("khách khach nhận %d thư, muốn 5", got)
	}
	if got := box.count("xong@example.test"); got != 3 {
		t.Errorf("khách xong nhận %d thư, muốn 3", got)
	}
	if got := box.count("xss@example.test"); got != 1 {
		t.Errorf("khách xss nhận %d thư, muốn 1", got)
	}
	if got := box.count("vi@example.test"); got != 1 {
		t.Errorf("khách vi nhận %d thư, muốn 1", got)
	}
	if got := box.count("studio@example.test"); got != 5 {
		t.Errorf("studio nhận %d thư, muốn 5", got)
	}
	allLogs := handlerLogs.String() + box.logs.String()
	for _, secret := range []string{"khach@example.test", "studio@example.test", "Cô dâu Lan", "0900000001", r1.Code} {
		if strings.Contains(allLogs, secret) {
			t.Errorf("log lọt %q:\n%s", secret, allLogs)
		}
	}
}

// SMTP lỗi vĩnh viễn hoặc hàng đợi đầy: tạo/xác nhận/cọc vẫn thành công, log không lọt PII.
func TestBookingNotifySMTPFailureAndQueueFull(t *testing.T) {
	box := newNotifyMailBox(t, smtptest.Options{Respond: func(cmd string) string {
		if strings.HasPrefix(cmd, "RCPT") {
			return "550 5.1.1 no such user"
		}
		return ""
	}})
	var handlerLogs bytes.Buffer
	e := newNotifyBookEnv(t, notify.New(box.q), "studio@example.test", &handlerLogs)
	owner := ids.New()
	pkg, link := e.setupStudio(owner)
	base := "/book/" + link.Token
	body := bookingReqBody("fail-bk-0001", pkg.ID, "Khách Lỗi", "0900000033", "loi@example.test", "", "2027-01-12", "09:30")
	r := e.do("POST", base+"/requests?lang=en", body)
	if r.status != 201 {
		t.Fatalf("tạo yêu cầu khi SMTP lỗi = %d %s", r.status, r.body)
	}
	var created struct {
		Request reqResp `json:"request"`
	}
	r.into(t, &created)
	var list struct {
		Requests []ownerRequestPayload `json:"requests"`
	}
	e.as(owner, "GET", "/v1/booking/requests", "").want(t, 200).into(t, &list)
	id := list.Requests[0].ID
	e.as(owner, "POST", "/v1/booking/requests/"+id+"/status", `{"status":"confirmed"}`).want(t, 200)
	e.as(owner, "PUT", "/v1/booking/requests/"+id+"/deposit", `{"paid":true}`).want(t, 200)
	box.drain(t)
	if len(box.srv.Mails()) != 0 {
		t.Errorf("máy chủ từ chối mà vẫn nhận %d thư", len(box.srv.Mails()))
	}
	allLogs := handlerLogs.String() + box.logs.String()
	if !strings.Contains(box.logs.String(), "không gửi được thư") {
		t.Errorf("thiếu log lỗi gửi thư:\n%s", allLogs)
	}
	for _, secret := range []string{"loi@example.test", "studio@example.test", "Khách Lỗi", "0900000033", created.Request.Code} {
		if strings.Contains(allLogs, secret) {
			t.Errorf("log lọt %q:\n%s", secret, allLogs)
		}
	}

	// Hàng đợi đầy: Enqueue trả ErrQueueFull, thao tác vẫn thành công.
	full := newNotifyBookEnv(t, notify.New(fullEnqueuer{}), "studio@example.test", &bytes.Buffer{})
	pkg2, link2 := full.setupStudio(owner)
	body2 := bookingReqBody("full-bk-0001", pkg2.ID, "Khách Đầy", "0900000034", "day@example.test", "", "2027-01-12", "")
	r2 := full.do("POST", "/book/"+link2.Token+"/requests", body2)
	if r2.status != 201 {
		t.Fatalf("hàng đợi đầy làm hỏng tạo yêu cầu: %d %s", r2.status, r2.body)
	}
	var created2 struct {
		Request reqResp `json:"request"`
	}
	r2.into(t, &created2)
	var list2 struct {
		Requests []ownerRequestPayload `json:"requests"`
	}
	full.as(owner, "GET", "/v1/booking/requests", "").want(t, 200).into(t, &list2)
	var id2 string
	for _, x := range list2.Requests {
		if x.Code == created2.Request.Code {
			id2 = x.ID
		}
	}
	full.as(owner, "POST", "/v1/booking/requests/"+id2+"/status", `{"status":"confirmed"}`).want(t, 200)
	full.as(owner, "PUT", "/v1/booking/requests/"+id2+"/deposit", `{"paid":true}`).want(t, 200)

	// Không có notifier: như cũ, thành công bình thường.
	plain := newNotifyBookEnv(t, nil, "", &bytes.Buffer{})
	pkg3, link3 := plain.setupStudio(owner)
	r3 := plain.do("POST", "/book/"+link3.Token+"/requests", bookingReqBody("nil-bk-0001", pkg3.ID, "Lan", "0900000001", "lan@example.test", "", "2027-01-12", ""))
	if r3.status != 201 {
		t.Fatalf("không có notifier làm hỏng tạo yêu cầu: %d %s", r3.status, r3.body)
	}
	if got := fmt.Sprint(len(link3.Token)); got != "43" {
		t.Errorf("token link = %s", got)
	}
}

type fullEnqueuer struct{}

func (fullEnqueuer) Enqueue(string, mail.Prepare) error { return mail.ErrQueueFull }
