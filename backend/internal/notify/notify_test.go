package notify

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/mail"
	"github.com/hauph/camera/backend/internal/mail/smtptest"
)

type mailBox struct {
	srv  *smtptest.Server
	q    *mail.Queue
	logs *bytes.Buffer
	once sync.Once
}

func newMailBox(t *testing.T) *mailBox {
	t.Helper()
	s := smtptest.Start(t, smtptest.Options{})
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	c, err := mail.New(mail.Config{
		Host: s.Host, Port: s.Port, RootCAs: s.RootCAs,
		From: "hfoto <no-reply@example.com>", Security: mail.NoTLS,
	})
	if err != nil {
		t.Fatalf("mail.New: %v", err)
	}
	q := mail.NewQueue(c, log)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = q.Shutdown(ctx)
	})
	return &mailBox{srv: s, q: q, logs: &logs}
}

// drain đóng hàng đợi và gửi nốt để đếm thư chính xác cho trường hợp "không gửi".
func (b *mailBox) drain(t *testing.T) {
	t.Helper()
	b.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := b.q.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown: %v", err)
		}
	})
}

// waitMail đợi thư thứ n gửi tới đúng địa chỉ (hàng đợi có nhiều worker nên
// thứ tự tới giữa các người nhận không cố định).
func waitMail(t *testing.T, s *smtptest.Server, to string, n int) smtptest.Mail {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var got []smtptest.Mail
		for _, m := range s.Mails() {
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

func sampleOrder(lang string) Order {
	paid := int64(105000)
	return Order{
		Code: "DH-AB12CD34", StudioName: "Studio Ánh Sáng", CustomerName: "Cô dâu Lan",
		CustomerPhone: "0900000001", CustomerEmail: "lan@example.test", CustomerNote: "Giao trước lễ",
		Items: []OrderLine{
			{Kind: "print", Filename: "DSC_4000.NEF", SizeKey: "10x15", SizeLabel: "10×15 cm", Quantity: 2, UnitPrice: 15000, LineTotal: 30000},
			{Kind: "digital", Filename: "DSC_4001.NEF", Quantity: 1, UnitPrice: 50000, LineTotal: 50000},
		},
		Total: 105000, Status: "pending", Paid: false, PaidAmount: &paid,
		BankBIN: "970436", BankAccount: "0123456789", BankAccountName: "NGUYEN VAN AN",
		Message: "Ghi mã đơn khi chuyển khoản", VietQR: "00020101021238570010A000000727010101234567890204QRIBFTTA530370454061050005802VN621005DH-AB12CD346304ABCD",
		Lang: lang, OwnerEmail: "studio@example.test",
	}
}

func sampleBooking(lang string) Booking {
	return Booking{
		Code: "BK-AB12CD34", StudioName: "Studio Ánh Sáng", CustomerName: "Cô dâu Lan",
		CustomerPhone: "0900000001", CustomerEmail: "lan@example.test", CustomerNote: "Chụp buổi sáng",
		PackageName: "Cưới căn bản", PackageDescription: "2 giờ ngoài trời", DurationMinutes: 120,
		Price: 3000000, Deposit: 500000, DesiredDate: time.Date(2027, 1, 12, 0, 0, 0, 0, time.UTC), DesiredTime: "09:30",
		Status:  "pending",
		BankBIN: "970436", BankAccount: "0123456789", BankAccountName: "NGUYEN VAN AN",
		Message: "Ghi mã yêu cầu", VietQR: "00020101021238570010A000000727010101234567890204QRIBFTTA530370454065000005802VN621005BK-AB12CD346304ABCD",
		Lang: lang, OwnerEmail: "studio@example.test",
	}
}

func TestOrderCreatedViEn(t *testing.T) {
	for _, tc := range []struct {
		lang string
		want []string
	}{
		{"vi", []string{"Xác nhận đơn ảnh DH-AB12CD34", "Đơn ảnh của bạn đã được ghi nhận", "In 10×15 cm × 2", "105.000 đ", "0123456789", "NGUYEN VAN AN", "DH-AB12CD34", "VietQR (EMVCo): 000201", "nhập mã đơn DH-AB12CD34"}},
		{"en", []string{"Photo order DH-AB12CD34 confirmation", "Your photo order has been received", "Print 10×15 cm × 2", "105,000 VND", "Account number", "0123456789", "VietQR (EMVCo): 000201", "enter order code DH-AB12CD34"}},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			b := newMailBox(t)
			New(b.q).OrderCreated(sampleOrder(tc.lang))
			cust := waitMail(t, b.srv, "lan@example.test", 1)
			studio := waitMail(t, b.srv, "studio@example.test", 1)
			for _, s := range tc.want {
				if !strings.Contains(cust.Subject+cust.Text+cust.HTML, s) {
					t.Errorf("thư khách thiếu %q\nsubject=%q\ntext=%s", s, cust.Subject, cust.Text)
				}
			}
			if !strings.Contains(cust.HTML, `<html lang="`+tc.lang+`">`) {
				t.Errorf("thẻ html thiếu lang=%s: %s", tc.lang, cust.HTML[:120])
			}
			// Thư studio luôn tiếng Việt, có tên file và liên hệ khách.
			for _, s := range []string{"Đơn ảnh mới DH-AB12CD34", "Cô dâu Lan", "0900000001", "lan@example.test", "DSC_4000.NEF", "Ghi chú của khách", "Giao trước lễ"} {
				if !strings.Contains(studio.Subject+studio.Text+studio.HTML, s) {
					t.Errorf("thư studio thiếu %q", s)
				}
			}
			// Thư khách không lộ tên file nội bộ.
			if strings.Contains(cust.Text, "DSC_4000.NEF") {
				t.Error("thư khách lộ tên file")
			}
		})
	}
}

func TestOrderStatusAndPaidViEn(t *testing.T) {
	for _, tc := range []struct {
		status         string
		vi, en         string
		viBody, enBody string
	}{
		{"confirmed", "Đơn ảnh DH-AB12CD34 đã được xác nhận", "Order DH-AB12CD34 confirmed", "Đơn ảnh đã được xác nhận", "Order confirmed"},
		{"preparing", "Đơn ảnh DH-AB12CD34 đang được chuẩn bị", "Order DH-AB12CD34 is being prepared", "Đơn ảnh đang được chuẩn bị", "Order is being prepared"},
		{"delivered", "Đơn ảnh DH-AB12CD34 đã giao", "Order DH-AB12CD34 delivered", "Đơn ảnh đã giao", "Order delivered"},
		{"cancelled", "Đơn ảnh DH-AB12CD34 đã bị huỷ", "Order DH-AB12CD34 cancelled", "Đơn ảnh đã bị huỷ", "Order cancelled"},
	} {
		for _, lang := range []string{"vi", "en"} {
			t.Run(tc.status+"-"+lang, func(t *testing.T) {
				b := newMailBox(t)
				o := sampleOrder(lang)
				o.Status = tc.status
				New(b.q).OrderStatusChanged(o)
				m := waitMail(t, b.srv, "lan@example.test", 1)
				want, wantBody := tc.vi, tc.viBody
				if lang == "en" {
					want, wantBody = tc.en, tc.enBody
				}
				if m.Subject != want || !strings.Contains(m.Text, wantBody) {
					t.Errorf("subject=%q text=%s, muốn %q / %q", m.Subject, m.Text, want, wantBody)
				}
				if tc.status == "cancelled" && strings.Contains(m.Text, "VietQR") {
					t.Error("đơn huỷ vẫn kèm VietQR")
				}
				if tc.status == "confirmed" && !strings.Contains(m.Text, "VietQR (EMVCo)") {
					t.Error("đơn chưa thanh toán thiếu hướng dẫn chuyển khoản")
				}
				b.drain(t)
				if got := len(b.srv.Mails()); got != 1 {
					t.Errorf("có %d thư, muốn 1 (studio không nhận thư trạng thái)", got)
				}
			})
		}
	}
	// Đã nhận tiền: khách nhận; studio chỉ nhận khi thư là từ đối soát tự động.
	for _, studioToo := range []bool{false, true} {
		b := newMailBox(t)
		o := sampleOrder("en")
		o.Paid, o.Status, o.PaidAmount = true, "confirmed", nil
		New(b.q).OrderPaid(o, studioToo)
		m := waitMail(t, b.srv, "lan@example.test", 1)
		if m.Subject != "Payment received for order DH-AB12CD34" || !strings.Contains(m.Text, "105,000 VND") {
			t.Errorf("thư paid en sai: %q / %s", m.Subject, m.Text)
		}
		b.drain(t)
		want := 1
		if studioToo {
			want = 2
			sm := waitMail(t, b.srv, "studio@example.test", 1)
			if !strings.Contains(sm.Subject, "Đã xác nhận thanh toán đơn DH-AB12CD34") {
				t.Errorf("thư studio paid sai: %q → %s", sm.Subject, sm.To)
			}
		}
		if got := len(b.srv.Mails()); got != want {
			t.Errorf("có %d thư, muốn %d", got, want)
		}
	}
}

func TestBookingEventsViEn(t *testing.T) {
	// Tạo yêu cầu: khách vi/en + studio vi.
	for _, tc := range []struct {
		lang string
		want []string
	}{
		{"vi", []string{"Đã nhận yêu cầu đặt lịch BK-AB12CD34", "Cưới căn bản", "2027-01-12 09:30", "Tiền cọc", "Số tiền cọc", "500.000 đ", "0123456789", "VietQR (EMVCo): 000201", "nhập mã yêu cầu BK-AB12CD34"}},
		{"en", []string{"Booking request BK-AB12CD34 received", "Cưới căn bản", "2027-01-12 09:30", "Deposit", "500,000 VND", "0123456789", "VietQR (EMVCo): 000201", "enter request code BK-AB12CD34"}},
	} {
		t.Run("created-"+tc.lang, func(t *testing.T) {
			b := newMailBox(t)
			New(b.q).BookingCreated(sampleBooking(tc.lang))
			cust := waitMail(t, b.srv, "lan@example.test", 1)
			studio := waitMail(t, b.srv, "studio@example.test", 1)
			for _, s := range tc.want {
				if !strings.Contains(cust.Subject+cust.Text+cust.HTML, s) {
					t.Errorf("thư khách thiếu %q\nsubject=%q\ntext=%s", s, cust.Subject, cust.Text)
				}
			}
			for _, s := range []string{"Yêu cầu đặt lịch mới BK-AB12CD34", "Cô dâu Lan", "0900000001", "lan@example.test", "Chụp buổi sáng", "500.000 đ"} {
				if !strings.Contains(studio.Subject+studio.Text+studio.HTML, s) {
					t.Errorf("thư studio thiếu %q", s)
				}
			}
		})
	}
	for _, tc := range []struct {
		status string
		vi, en string
	}{
		{"confirmed", "Yêu cầu đặt lịch BK-AB12CD34 đã được xác nhận", "Booking request BK-AB12CD34 confirmed"},
		{"cancelled", "Yêu cầu đặt lịch BK-AB12CD34 đã bị huỷ", "Booking request BK-AB12CD34 cancelled"},
		{"completed", "Yêu cầu đặt lịch BK-AB12CD34 đã hoàn tất", "Booking request BK-AB12CD34 completed"},
	} {
		for _, lang := range []string{"vi", "en"} {
			t.Run(tc.status+"-"+lang, func(t *testing.T) {
				b := newMailBox(t)
				x := sampleBooking(lang)
				x.Status = tc.status
				New(b.q).BookingStatusChanged(x)
				m := waitMail(t, b.srv, "lan@example.test", 1)
				want := tc.vi
				if lang == "en" {
					want = tc.en
				}
				if m.Subject != want {
					t.Errorf("subject=%q, muốn %q", m.Subject, want)
				}
				b.drain(t)
				if got := len(b.srv.Mails()); got != 1 {
					t.Errorf("có %d thư, muốn 1", got)
				}
			})
		}
	}
	for _, lang := range []string{"vi", "en"} {
		t.Run("deposit-"+lang, func(t *testing.T) {
			b := newMailBox(t)
			x := sampleBooking(lang)
			x.Status, x.DepositPaid = "confirmed", true
			New(b.q).BookingDepositPaid(x)
			m := waitMail(t, b.srv, "lan@example.test", 1)
			want := "Đã nhận tiền cọc yêu cầu BK-AB12CD34"
			if lang == "en" {
				want = "Deposit received for booking request BK-AB12CD34"
			}
			if m.Subject != want {
				t.Errorf("subject=%q, muốn %q", m.Subject, want)
			}
		})
	}
}

// Nội dung người dùng nhập phải được escape trong bản HTML và tiêu đề không chứa
// ký tự điều khiển (không chèn được header).
func TestHTMLEscapingAndSubject(t *testing.T) {
	b := newMailBox(t)
	o := sampleOrder("vi")
	o.StudioName = "Studio <b>\"X\"</b> & Co\r\nBcc: ke@evil.test"
	o.CustomerName = "<script>alert('name')</script>"
	o.CustomerNote = "<img src=x onerror=alert(1)> & <a href=\"https://evil.test\">bấm</a>"
	o.Items[0].SizeLabel = "<svg onload=alert(2)>"
	New(b.q).OrderCreated(o)
	cust := waitMail(t, b.srv, "lan@example.test", 1)
	studio := waitMail(t, b.srv, "studio@example.test", 1)
	for _, bad := range []string{"<script>", "<img src=x", "<svg onload", "<b>\"X\"</b>", "<a href="} {
		if strings.Contains(cust.HTML, bad) || strings.Contains(studio.HTML, bad) {
			t.Errorf("HTML chưa escape %q\n%s\n%s", bad, cust.HTML, studio.HTML)
		}
	}
	for _, good := range []string{"&lt;script&gt;", "&lt;img src=x onerror=alert(1)&gt;", "&lt;svg onload=alert(2)&gt;", "&lt;b&gt;"} {
		if !strings.Contains(cust.HTML, good) {
			t.Errorf("HTML thiếu dạng đã escape %q", good)
		}
	}
	for _, m := range []smtptest.Mail{cust, studio} {
		if strings.ContainsAny(m.Subject, "\r\n") || strings.ContainsFunc(m.Subject, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			t.Errorf("tiêu đề còn ký tự điều khiển: %q", m.Subject)
		}
		if strings.Contains(m.Header.Get("Subject"), "\r") || strings.Contains(m.Header.Get("Subject"), "\n") {
			t.Errorf("header Subject bị chèn: %q", m.Header.Get("Subject"))
		}
	}
	// Không có header Bcc lọt vào thư.
	if cust.Header.Get("Bcc") != "" || studio.Header.Get("Bcc") != "" {
		t.Error("lọt header Bcc")
	}

	// Booking: tên gói và ghi chú cũng được escape.
	b2 := newMailBox(t)
	x := sampleBooking("en")
	x.PackageName = `<img src=x onerror=alert(3)>`
	x.PackageDescription = `<script>alert(4)</script>`
	x.CustomerNote = `<iframe src="https://evil.test"></iframe>`
	New(b2.q).BookingCreated(x)
	m := waitMail(t, b2.srv, "lan@example.test", 1)
	for _, bad := range []string{"<img src=x", "<script>alert(4)</script>", "<iframe"} {
		if strings.Contains(m.HTML, bad) {
			t.Errorf("thư booking chưa escape %q", bad)
		}
	}
}

// Địa chỉ không hợp lệ bị bỏ lặng: không xếp hàng, không gửi tới ai.
func TestInvalidAddressesSkipped(t *testing.T) {
	for _, addr := range []string{"", "khong-phai-email", "a b@example.test", "a@example.test\r\nBcc: b@example.test", "Tên <a@example.test>", "khách@example.test"} {
		b := newMailBox(t)
		o := sampleOrder("vi")
		o.CustomerEmail = addr
		o.OwnerEmail = addr
		New(b.q).OrderCreated(o)
		New(b.q).OrderStatusChanged(o)
		New(b.q).OrderPaid(o, true)
		x := sampleBooking("vi")
		x.CustomerEmail, x.OwnerEmail = addr, addr
		New(b.q).BookingCreated(x)
		New(b.q).BookingStatusChanged(x)
		New(b.q).BookingDepositPaid(x)
		b.drain(t)
		if got := b.srv.Mails(); len(got) != 0 {
			t.Errorf("địa chỉ %q vẫn nhận thư: %d lá", addr, len(got))
		}
		if strings.Contains(b.logs.String(), "không gửi được thư") {
			t.Errorf("địa chỉ %q bị xếp hàng rồi lỗi", addr)
		}
	}
	// Thiếu email khách: chỉ studio nhận.
	b := newMailBox(t)
	o := sampleOrder("vi")
	o.CustomerEmail = ""
	New(b.q).OrderCreated(o)
	m := waitMail(t, b.srv, "studio@example.test", 1)
	if m.To != "studio@example.test" {
		t.Errorf("gửi tới %q, muốn studio", m.To)
	}
	b.drain(t)
	if len(b.srv.Mails()) != 1 {
		t.Errorf("có %d thư, muốn 1", len(b.srv.Mails()))
	}
}

type fullQueue struct{ calls int }

func (q *fullQueue) Enqueue(string, mail.Prepare) error { q.calls++; return mail.ErrQueueFull }

func TestQueueFullAndNilAreSilent(t *testing.T) {
	var nilNotifier *Notifier
	nilNotifier.OrderCreated(sampleOrder("vi"))
	nilNotifier.OrderStatusChanged(sampleOrder("vi"))
	nilNotifier.OrderPaid(sampleOrder("vi"), true)
	nilNotifier.BookingCreated(sampleBooking("vi"))
	nilNotifier.BookingStatusChanged(sampleBooking("vi"))
	nilNotifier.BookingDepositPaid(sampleBooking("vi"))
	if nilNotifier.Enabled() {
		t.Error("Notifier nil báo Enabled")
	}
	if New(nil) != nil {
		t.Error("New(nil) phải là nil")
	}
	q := &fullQueue{}
	n := New(q)
	n.OrderCreated(sampleOrder("vi"))
	n.BookingCreated(sampleBooking("vi"))
	if q.calls != 4 {
		t.Errorf("gọi Enqueue %d lần, muốn 4 (2 người nhận × 2 sự kiện)", q.calls)
	}
}

// Log của hàng đợi chỉ có loại thư, không có email, mã đơn hay nội dung thư.
func TestLogsHaveNoPII(t *testing.T) {
	b := newMailBox(t)
	n := New(b.q)
	n.OrderCreated(sampleOrder("vi"))
	waitMail(t, b.srv, "lan@example.test", 1)
	waitMail(t, b.srv, "studio@example.test", 1)
	b.drain(t)
	// Lỗi gửi: máy chủ trả 550 (vĩnh viễn, không thử lại) để hàng đợi ghi log.
	s := smtptest.Start(t, smtptest.Options{Respond: func(cmd string) string {
		if strings.HasPrefix(cmd, "RCPT") {
			return "550 5.1.1 no such user"
		}
		return ""
	}})
	var logs bytes.Buffer
	c, err := mail.New(mail.Config{Host: s.Host, Port: s.Port, RootCAs: s.RootCAs, From: "hfoto <no-reply@example.com>", Security: mail.NoTLS})
	if err != nil {
		t.Fatal(err)
	}
	q := mail.NewQueue(c, slog.New(slog.NewTextHandler(&logs, nil)))
	New(q).OrderCreated(sampleOrder("vi"))
	New(q).BookingCreated(sampleBooking("vi"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = q.Shutdown(ctx)
	out := b.logs.String() + logs.String()
	for _, secret := range []string{"lan@example.test", "studio@example.test", "DH-AB12CD34", "BK-AB12CD34", "Cô dâu Lan", "0900000001", "Cưới căn bản"} {
		if strings.Contains(out, secret) {
			t.Errorf("log lọt %q:\n%s", secret, out)
		}
	}
}

func TestEmailsEnabledAndNormalizeLang(t *testing.T) {
	for v, want := range map[string]bool{"": true, "1": true, "true": true, "on": true, "0": false, "false": false, "OFF": false, " no ": false} {
		if got := EmailsEnabled(v); got != want {
			t.Errorf("EmailsEnabled(%q) = %v, muốn %v", v, got, want)
		}
	}
	for v, want := range map[string]string{"": "vi", "vi": "vi", "en": "en", "EN": "vi", "fr": "vi", " en ": "en"} {
		if got := NormalizeLang(v); got != want {
			t.Errorf("NormalizeLang(%q) = %q, muốn %q", v, got, want)
		}
	}
}
