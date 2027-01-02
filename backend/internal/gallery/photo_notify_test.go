package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/mail"
	"github.com/hauph/camera/backend/internal/mail/smtptest"
	"github.com/hauph/camera/backend/internal/notify"
)

type notifyBox struct {
	srv  *smtptest.Server
	q    *mail.Queue
	logs *bytes.Buffer
	once sync.Once
}

func newNotifyBox(t *testing.T, opts smtptest.Options) *notifyBox {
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
	return &notifyBox{srv: s, q: q, logs: &logs}
}

func (b *notifyBox) drain(t *testing.T) {
	t.Helper()
	b.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := b.q.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	})
}

func (b *notifyBox) waitTo(t *testing.T, to string, n int) smtptest.Mail {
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

func (b *notifyBox) count(to string) int {
	n := 0
	for _, m := range b.srv.Mails() {
		if m.To == to {
			n++
		}
	}
	return n
}

func newOrderNotifyEnv(t *testing.T, f fixture, n *notify.Notifier, ownerEmail string) *env {
	t.Helper()
	return newEnvWithOptions(t, f, testReceiptKey, nil, func(e *env) {
		e.notifier = n
		e.ownerEmail = func(context.Context, string) string { return ownerEmail }
	})
}

func orderBodyFor(key, name, phone, email, note, img1, img2 string) string {
	b, _ := json.Marshal(map[string]any{
		"idempotencyKey": key,
		"customer":       map[string]any{"name": name, "phone": phone, "email": email, "note": note},
		"items": []map[string]any{
			{"imageId": img1, "kind": "print", "sizeKey": "10x15", "quantity": 2},
			{"imageId": img2, "kind": "digital", "quantity": 1},
		},
	})
	return string(b)
}

func TestOrderNotifications(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		box := newNotifyBox(t, smtptest.Options{})
		e := newOrderNotifyEnv(t, f, notify.New(box.q), "studio@example.test")
		owner := e.as(e.owner)
		guest := e.guest()
		p1 := f.photo(t, e.sess, photoSpec{name: "DSC_0001.NEF"})
		p2 := f.photo(t, e.sess, photoSpec{name: "DSC_0002.NEF"})
		owner.want(200, "PUT", "/v1/me/photo-orders", testOrderSettingsBody)
		sh := e.share(`{"title":"Đặt ảnh","orders":true,"showFilenames":true}`)
		base := "/g/" + sh.Token
		create := func(path, body string) (int, guestOrderPayload) {
			r := guest.do("POST", path, body)
			var out struct {
				Order guestOrderPayload `json:"order"`
			}
			if r.status == 200 || r.status == 201 {
				r.into(t, &out)
			}
			return r.status, out.Order
		}
		orderID := func(code string) string {
			var list struct {
				Orders []ownerOrderPayload `json:"orders"`
			}
			owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders", "").into(t, &list)
			for _, o := range list.Orders {
				if o.Code == code {
					return o.ID
				}
			}
			t.Fatalf("không thấy đơn %s", code)
			return ""
		}

		// 1. Tạo đơn với lang=en: khách nhận thư tiếng Anh, studio nhận thư tiếng Việt.
		body1 := orderBodyFor("notify-key-0001", "Cô dâu Lan", "0900000001", "khach@example.test", "Giao trước lễ", p1, p2)
		status, o1 := create(base+"/orders?lang=en", body1)
		if status != 201 {
			t.Fatalf("tạo đơn = %d", status)
		}
		custMail := box.waitTo(t, "khach@example.test", 1)
		for _, want := range []string{"Photo order " + o1.Code + " confirmation", "Your photo order has been received", "Print 10×15 cm × 2", "80,000 VND", "0123456789", "VietQR (EMVCo): 000201", "enter order code " + o1.Code} {
			if !strings.Contains(custMail.Subject+custMail.Text+custMail.HTML, want) {
				t.Errorf("thư khách en thiếu %q\nsubject=%q\ntext=%s", want, custMail.Subject, custMail.Text)
			}
		}
		if !strings.Contains(custMail.HTML, `<html lang="en">`) {
			t.Error("thư khách en thiếu html lang=en")
		}
		if strings.Contains(custMail.Text, "DSC_0001.NEF") {
			t.Error("thư khách lộ tên file")
		}
		studioMail := box.waitTo(t, "studio@example.test", 1)
		for _, want := range []string{"Đơn ảnh mới " + o1.Code, "Cô dâu Lan", "0900000001", "khach@example.test", "DSC_0001.NEF", "Giao trước lễ", "80.000 đ"} {
			if !strings.Contains(studioMail.Subject+studioMail.Text+studioMail.HTML, want) {
				t.Errorf("thư studio thiếu %q\nsubject=%q", want, studioMail.Subject)
			}
		}

		// Gửi lại cùng khoá idempotency: trả đơn cũ, không gửi thêm thư.
		if s, again := create(base+"/orders?lang=en", body1); s != 200 || again.Code != o1.Code {
			t.Fatalf("gửi lại = %d, %s", s, again.Code)
		}

		id1 := orderID(o1.Code)
		// 2. Đổi trạng thái: xác nhận → chuẩn bị → giao; lặp lại cùng trạng thái không gửi thư.
		if r := owner.do("POST", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/status", `{"status":"delivered"}`); r.status != 409 {
			t.Fatalf("nhảy cóc = %d", r.status)
		}
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/status", `{"status":"confirmed"}`)
		m2 := box.waitTo(t, "khach@example.test", 2)
		if m2.Subject != "Đơn ảnh "+o1.Code+" đã được xác nhận" || !strings.Contains(m2.Text, "nhập mã đơn "+o1.Code) ||
			!strings.Contains(m2.Text, "VietQR (EMVCo)") {
			t.Errorf("thư xác nhận sai: %q\n%s", m2.Subject, m2.Text)
		}
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/status", `{"status":"confirmed"}`)
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/status", `{"status":"preparing"}`)
		box.waitTo(t, "khach@example.test", 3)
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/status", `{"status":"delivered"}`)
		m4 := box.waitTo(t, "khach@example.test", 4)
		if m4.Subject != "Đơn ảnh "+o1.Code+" đã giao" {
			t.Errorf("thư đã giao sai: %q", m4.Subject)
		}

		// 3. Xác nhận đã nhận tiền: báo khách một lần; lặp lại hoặc bỏ xác nhận thì im.
		owner.want(200, "PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/paid", `{"paid":true}`)
		m5 := box.waitTo(t, "khach@example.test", 5)
		if m5.Subject != "Đã nhận thanh toán đơn "+o1.Code || !strings.Contains(m5.Text, "80.000 đ") {
			t.Errorf("thư nhận tiền sai: %q\n%s", m5.Subject, m5.Text)
		}
		owner.want(200, "PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/paid", `{"paid":true}`)
		owner.want(200, "PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/paid", `{"paid":false}`)
		owner.want(200, "PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+id1+"/paid", `{"paid":true}`)
		box.waitTo(t, "khach@example.test", 6)

		// 4. Đơn không có email khách: chỉ studio nhận thư báo.
		body2 := orderBodyFor("notify-key-0002", "Anh Minh", "0912345678", "", "", p1, p2)
		if s, _ := create(base+"/orders", body2); s != 201 {
			t.Fatalf("tạo đơn không email = %d", s)
		}
		mStudio2 := box.waitTo(t, "studio@example.test", 2)
		if !strings.Contains(mStudio2.Subject, "Đơn ảnh mới") || !strings.Contains(mStudio2.Text, "0912345678") {
			t.Errorf("thư studio cho đơn không email sai: %q", mStudio2.Subject)
		}

		// 5. Huỷ đơn: khách nhận thư huỷ, không kèm VietQR.
		body3 := orderBodyFor("notify-key-0003", "Chị Huyền", "", "huy@example.test", "", p1, p2)
		s3, o3 := create(base+"/orders?lang=fr", body3)
		if s3 != 201 {
			t.Fatalf("tạo đơn huỷ = %d", s3)
		}
		// lang lạ (fr) rơi về tiếng Việt.
		first3 := box.waitTo(t, "huy@example.test", 1)
		if !strings.HasPrefix(first3.Subject, "Xác nhận đơn ảnh "+o3.Code) {
			t.Errorf("lang lạ không rơi về vi: %q", first3.Subject)
		}
		box.waitTo(t, "studio@example.test", 3) // thư báo đơn của khách huy@
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID(o3.Code)+"/status", `{"status":"cancelled"}`)
		last3 := box.waitTo(t, "huy@example.test", 2)
		if last3.Subject != "Đơn ảnh "+o3.Code+" đã bị huỷ" || strings.Contains(last3.Text, "VietQR") {
			t.Errorf("thư huỷ sai: %q\n%s", last3.Subject, last3.Text)
		}

		// 6. Chèn HTML trong tên/ghi chú: bản HTML escape, tiêu đề không ký tự điều khiển.
		body4 := orderBodyFor("notify-key-0004", `<script>alert(1)</script>`, "0900000009", "xss@example.test", `<img src=x onerror=alert(2)> & "note"`, p1, p2)
		if s, o4 := create(base+"/orders", body4); s != 201 {
			t.Fatalf("tạo đơn chèn HTML = %d", s)
		} else {
			m := box.waitTo(t, "xss@example.test", 1)
			if strings.Contains(m.HTML, `<script>alert(1)</script>`) || strings.Contains(m.HTML, "<img src=x") {
				t.Error("thư khách chứa HTML chưa escape")
			}
			if !strings.Contains(m.HTML, "&lt;script&gt;alert(1)&lt;/script&gt;") || !strings.Contains(m.HTML, "&lt;img src=x onerror=alert(2)&gt;") {
				t.Errorf("thư khách thiếu dạng đã escape: %s", m.HTML)
			}
			if strings.ContainsAny(m.Subject, "\r\n") || strings.Contains(m.Subject, o4.Code) == false {
				t.Errorf("tiêu đề khách sai: %q", m.Subject)
			}
		}
		mStudio4 := box.waitTo(t, "studio@example.test", 4)
		if strings.Contains(mStudio4.HTML, "<img src=x") || !strings.Contains(mStudio4.HTML, "&lt;img src=x onerror=alert(2)&gt;") {
			t.Error("thư studio chứa ghi chú chưa escape")
		}

		// 7. lang=en lần nữa cho đơn khách, kiểm cả thư xác nhận.
		body5 := orderBodyFor("notify-key-0005", "Bạn Việt", "0900000005", "vi@example.test", "", p1, p2)
		longStatus, o5 := create(base+"/orders?lang=en", body5)
		if longStatus != 201 {
			t.Fatalf("tạo đơn vi = %d", longStatus)
		}
		if m := box.waitTo(t, "vi@example.test", 1); !strings.HasPrefix(m.Subject, "Photo order "+o5.Code+" confirmation") {
			t.Errorf("thư en sai: %q", m.Subject)
		}
		box.waitTo(t, "studio@example.test", 5)

		box.drain(t)
		if got := box.count("khach@example.test"); got != 6 {
			t.Errorf("khách khach nhận %d thư, muốn 6", got)
		}
		if got := box.count("studio@example.test"); got != 5 {
			t.Errorf("studio nhận %d thư, muốn 5", got)
		}
		if got := box.count("huy@example.test"); got != 2 {
			t.Errorf("khách huỷ nhận %d thư, muốn 2", got)
		}
		if got := box.count("xss@example.test"); got != 1 {
			t.Errorf("khách xss nhận %d thư, muốn 1", got)
		}
		// Log của handler và hàng đợi không chứa email, mã đơn hay tên khách.
		allLogs := e.logs.String() + box.logs.String()
		for _, secret := range []string{"khach@example.test", "studio@example.test", "Cô dâu Lan", "0900000001", o1.Code, o3.Code} {
			if strings.Contains(allLogs, secret) {
				t.Errorf("log lọt %q:\n%s", secret, allLogs)
			}
		}
	})
}

func TestOrderNotifyReconcile(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		box := newNotifyBox(t, smtptest.Options{})
		e := newOrderNotifyEnv(t, f, notify.New(box.q), "studio@example.test")
		owner := e.as(e.owner)
		guest := e.guest()
		p1 := f.photo(t, e.sess, photoSpec{name: "DSC_0001.NEF"})
		p2 := f.photo(t, e.sess, photoSpec{name: "DSC_0002.NEF"})
		owner.want(200, "PUT", "/v1/me/photo-orders", testOrderSettingsBody)
		sh := e.share(`{"title":"Đặt ảnh","orders":true,"showFilenames":true}`)
		r := guest.want(201, "POST", "/g/"+sh.Token+"/orders",
			orderBodyFor("reconcile-key-0001", "Khách CK", "0900000022", "ck@example.test", "", p1, p2))
		var created struct {
			Order guestOrderPayload `json:"order"`
		}
		r.into(t, &created)
		box.waitTo(t, "ck@example.test", 1)
		box.waitTo(t, "studio@example.test", 1)

		csvBody, _ := json.Marshal(map[string]any{
			"apply": true,
			"csv": "Ngày giao dịch;Số tiền;Nội dung chuyển khoản;Mã giao dịch\r\n" +
				"02/01/2026 09:00:00;80000 đ;" + created.Order.Code + ";FT-NOTIFY-1\r\n",
		})
		owner.want(200, "POST", "/v1/me/photo-payments/import", string(csvBody))
		cust := box.waitTo(t, "ck@example.test", 2)
		if cust.Subject != "Đã nhận thanh toán đơn "+created.Order.Code || !strings.Contains(cust.Text, "Đã nhận: 80.000 đ") {
			t.Errorf("thư khách sau đối soát sai: %q\n%s", cust.Subject, cust.Text)
		}
		st := box.waitTo(t, "studio@example.test", 2)
		if !strings.Contains(st.Subject, "Đã xác nhận thanh toán đơn "+created.Order.Code+" từ đối soát") ||
			!strings.Contains(st.Text, "Hệ thống vừa đối soát") {
			t.Errorf("thư studio sau đối soát sai: %q\n%s", st.Subject, st.Text)
		}

		// Nhập lại cùng tệp: trùng, không gửi thêm thư.
		owner.want(200, "POST", "/v1/me/photo-payments/import", string(csvBody))
		box.drain(t)
		if got := box.count("ck@example.test"); got != 2 {
			t.Errorf("khách nhận %d thư sau khi nhập lại, muốn 2", got)
		}
		if got := box.count("studio@example.test"); got != 2 {
			t.Errorf("studio nhận %d thư sau khi nhập lại, muốn 2", got)
		}
	})
}

// SMTP lỗi vĩnh viễn hoặc hàng đợi đầy: thao tác đơn vẫn thành công, log không lọt PII.
func TestOrderNotifySMTPFailureAndQueueFull(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		box := newNotifyBox(t, smtptest.Options{Respond: func(cmd string) string {
			if strings.HasPrefix(cmd, "RCPT") {
				return "550 5.1.1 no such user"
			}
			return ""
		}})
		e := newOrderNotifyEnv(t, f, notify.New(box.q), "studio@example.test")
		owner := e.as(e.owner)
		guest := e.guest()
		p1 := f.photo(t, e.sess, photoSpec{name: "DSC_0001.NEF"})
		p2 := f.photo(t, e.sess, photoSpec{name: "DSC_0002.NEF"})
		owner.want(200, "PUT", "/v1/me/photo-orders", testOrderSettingsBody)
		sh := e.share(`{"title":"Đặt ảnh","orders":true}`)
		r := guest.want(201, "POST", "/g/"+sh.Token+"/orders?lang=en",
			orderBodyFor("fail-smtp-key-0001", "Khách Lỗi", "0900000033", "loi@example.test", "", p1, p2))
		var created struct {
			Order guestOrderPayload `json:"order"`
		}
		r.into(t, &created)
		var list struct {
			Orders []ownerOrderPayload `json:"orders"`
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders", "").into(t, &list)
		id := list.Orders[0].ID
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+id+"/status", `{"status":"confirmed"}`)
		owner.want(200, "PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+id+"/paid", `{"paid":true}`)

		// Hàng đợi đầy: Enqueue trả ErrQueueFull, thao tác vẫn thành công.
		e.h.svc.notify = notify.New(fullEnqueuer{})
		body2 := orderBodyFor("fail-queue-key-0001", "Khách Đầy", "0900000034", "day@example.test", "", p1, p2)
		if s, _ := func() (int, guestOrderPayload) {
			r := guest.do("POST", "/g/"+sh.Token+"/orders", body2)
			var out struct {
				Order guestOrderPayload `json:"order"`
			}
			if r.status == 201 {
				r.into(t, &out)
			}
			return r.status, out.Order
		}(); s != 201 {
			t.Fatalf("hàng đợi đầy làm hỏng tạo đơn: %d", s)
		}

		box.drain(t)
		if len(box.srv.Mails()) != 0 {
			t.Errorf("máy chủ từ chối mà vẫn nhận %d thư", len(box.srv.Mails()))
		}
		allLogs := e.logs.String() + box.logs.String()
		if !strings.Contains(box.logs.String(), "không gửi được thư") {
			t.Errorf("thiếu log lỗi gửi thư:\n%s", allLogs)
		}
		for _, secret := range []string{"loi@example.test", "day@example.test", "studio@example.test", "Khách Lỗi", "0900000033", created.Order.Code} {
			if strings.Contains(allLogs, secret) {
				t.Errorf("log lọt %q:\n%s", secret, allLogs)
			}
		}
	})
}

type fullEnqueuer struct{}

func (fullEnqueuer) Enqueue(string, mail.Prepare) error { return mail.ErrQueueFull }

// Phòng thủ: nếu fixture lỗi, việc nối Notify không được làm thay đổi mã HTTP thao tác.
func TestOrderNotifyNilNotifierStillWorks(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newOrderNotifyEnv(t, f, nil, "")
		owner := e.as(e.owner)
		guest := e.guest()
		p1 := f.photo(t, e.sess, photoSpec{name: "DSC_0001.NEF"})
		owner.want(200, "PUT", "/v1/me/photo-orders", testOrderSettingsBody)
		sh := e.share(`{"title":"Đặt ảnh","orders":true}`)
		b, _ := json.Marshal(map[string]any{
			"idempotencyKey": "nil-notify-0001",
			"customer":       map[string]any{"name": "Lan", "phone": "0900000001", "email": "lan@example.test"},
			"items":          []map[string]any{{"imageId": p1, "kind": "print", "sizeKey": "10x15", "quantity": 1}},
		})
		r := guest.want(201, "POST", "/g/"+sh.Token+"/orders", string(b))
		var created struct {
			Order guestOrderPayload `json:"order"`
		}
		r.into(t, &created)
		var list struct {
			Orders []ownerOrderPayload `json:"orders"`
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders", "").into(t, &list)
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+list.Orders[0].ID+"/status", `{"status":"confirmed"}`)
		owner.want(200, "PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+list.Orders[0].ID+"/paid", `{"paid":true}`)
		if got := fmt.Sprint(len(created.Order.Items)); got != "1" {
			t.Errorf("đơn nil notify sai: %s", got)
		}
	})
}
