package mail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/mail/smtptest"
)

func client(t *testing.T, s *smtptest.Server, cfg Config) *Client {
	t.Helper()
	cfg.Host, cfg.Port, cfg.RootCAs = s.Host, s.Port, s.RootCAs
	if cfg.From == "" {
		cfg.From = "hfoto Ảnh <no-reply@example.com>"
	}
	c, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

var sample = Message{
	To:      "khach@example.net",
	Subject: "Mã đặt lại mật khẩu hfoto của bạn, một tiêu đề đủ dài để phải ngắt dòng khi mã hoá",
	Text:    "Xin chào,\n.dòng bắt đầu bằng dấu chấm\n" + strings.Repeat("chữ có dấu ", 200) + "\n12345678\n",
	HTML:    "<p>Xin chào</p>",
}

func TestSendModes(t *testing.T) {
	for name, tc := range map[string]struct {
		opts smtptest.Options
		cfg  Config
		tls  bool
	}{
		"STARTTLS có đăng nhập":  {smtptest.Options{STARTTLS: true, Auth: true}, Config{Security: STARTTLS, Username: "u", Password: " p "}, true},
		"TLS ngay từ đầu":        {smtptest.Options{ImplicitTLS: true, Auth: true}, Config{Security: ImplicitTLS, Username: "u", Password: " p "}, true},
		"không TLS trên máy này": {smtptest.Options{Auth: true}, Config{Security: NoTLS, Username: "u", Password: " p "}, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := smtptest.Start(t, tc.opts)
			if err := client(t, s, tc.cfg).Send(context.Background(), sample); err != nil {
				t.Fatalf("Send: %v", err)
			}
			m := s.Wait(t, 1)
			if m.TLS != tc.tls || m.Auth != "u: p " {
				t.Errorf("tls=%v auth=%q", m.TLS, m.Auth)
			}
			if m.From != "no-reply@example.com" || m.To != sample.To {
				t.Errorf("phong bì: %q -> %q", m.From, m.To)
			}
			if m.Subject != sample.Subject {
				t.Errorf("tiêu đề = %q", m.Subject)
			}
			if got := strings.ReplaceAll(m.Text, "\r\n", "\n"); got != sample.Text {
				t.Errorf("bản chữ sai lệch: %q", got)
			}
			if m.HTML != sample.HTML {
				t.Errorf("bản HTML = %q", m.HTML)
			}
			from, err := m.Header.AddressList("From")
			if err != nil || from[0].Name != "hfoto Ảnh" {
				t.Errorf("From = %v, %v", from, err)
			}
			for _, h := range []string{"Date", "Message-Id", "Mime-Version", "Auto-Submitted"} {
				if m.Header.Get(h) == "" {
					t.Errorf("thiếu header %s", h)
				}
			}
			for i := 0; i < len(m.Raw); i++ {
				if m.Raw[i] >= 0x80 {
					t.Fatal("thư còn byte ngoài ASCII")
				}
			}
		})
	}
}

// Máy chủ không mời STARTTLS: có thể là kẻ đứng giữa đã gỡ dòng mời. Không được gửi gì.
func TestRefusesDowngrade(t *testing.T) {
	s := smtptest.Start(t, smtptest.Options{Auth: true})
	err := client(t, s, Config{Security: STARTTLS, Username: "u", Password: "p"}).Send(context.Background(), sample)
	if !IsPermanent(err) {
		t.Fatalf("err = %v, muốn lỗi vĩnh viễn", err)
	}
	for _, c := range s.Commands() {
		if !strings.HasPrefix(c, "EHLO") && c != "QUIT" {
			t.Errorf("đã gửi %q sau khi mất TLS", c)
		}
	}
}

func TestRejectsUntrustedCertificate(t *testing.T) {
	s := smtptest.Start(t, smtptest.Options{ImplicitTLS: true})
	c := client(t, s, Config{Security: ImplicitTLS})
	c.cfg.RootCAs = nil
	if err := c.Send(context.Background(), sample); err == nil {
		t.Fatal("chấp nhận chứng thư lạ")
	}
	if len(s.Mails()) != 0 {
		t.Error("thư đã được gửi cho máy chủ không tin cậy")
	}
}

func TestHeaderInjection(t *testing.T) {
	s := smtptest.Start(t, smtptest.Options{})
	c := client(t, s, Config{Security: NoTLS})
	for _, to := range []string{
		"a@example.com\r\nBcc: b@example.com", "a@example.com\nX: y", "a@example.com, b@example.com",
		"Tên <a@example.com>", "<a@example.com>", "a b@example.com", "a@example.com\x00", "khách@example.com", "", "a", "a@",
		strings.Repeat("a", 250) + "@example.com",
	} {
		m := sample
		m.To = to
		if err := c.Send(context.Background(), m); !errors.Is(err, ErrInvalidAddress) || !IsPermanent(err) {
			t.Errorf("người nhận %q: %v", to, err)
		}
	}
	for _, subject := range []string{"a\r\nBcc: b@example.com", "a\nb", "a\x00"} {
		m := sample
		m.Subject = subject
		if err := c.Send(context.Background(), m); !errors.Is(err, ErrInvalidSubject) {
			t.Errorf("tiêu đề %q: %v", subject, err)
		}
	}
	if len(s.Commands()) != 0 {
		t.Errorf("đã nói chuyện với máy chủ: %q", s.Commands())
	}
	for _, ok := range []string{"a@example.com", "a.b+c@sub.example.com", "o'brien@example.com"} {
		if !ValidAddress(ok) {
			t.Errorf("từ chối nhầm %q", ok)
		}
	}
}

func TestConfig(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	if _, ok, err := ConfigFromEnv(env("SMTP_FROM", "a@example.com")); ok || err != nil {
		t.Errorf("thiếu SMTP_HOST: ok=%v err=%v", ok, err)
	}
	if _, _, err := ConfigFromEnv(env("SMTP_HOST", "h", "SMTP_PORT", "x")); err == nil {
		t.Error("nhận SMTP_PORT không phải số")
	}

	base := []string{"SMTP_HOST", "smtp.example.com", "SMTP_FROM", "a@example.com"}
	for name, tc := range map[string]struct {
		kv   []string
		sec  Security
		port int
		ok   bool
	}{
		"mặc định STARTTLS 587":                  {nil, STARTTLS, 587, true},
		"cổng 465 là TLS ngay":                   {[]string{"SMTP_PORT", "465"}, ImplicitTLS, 465, true},
		"tls thì mặc định 465":                   {[]string{"SMTP_TLS", "TLS"}, ImplicitTLS, 465, true},
		"mật khẩu không TLS ra ngoài bị từ chối": {[]string{"SMTP_TLS", "none", "SMTP_USERNAME", "u", "SMTP_PASSWORD", "p"}, "", 0, false},
		"mật khẩu không TLS trên localhost":      {[]string{"SMTP_HOST", "localhost", "SMTP_TLS", "none", "SMTP_USERNAME", "u", "SMTP_PASSWORD", "p"}, NoTLS, 25, true},
		"thiếu mật khẩu":                         {[]string{"SMTP_USERNAME", "u"}, "", 0, false},
		"chế độ lạ":                              {[]string{"SMTP_TLS", "ssl"}, "", 0, false},
		"thiếu người gửi":                        {[]string{"SMTP_FROM", ""}, "", 0, false},
		"cổng ngoài khoảng":                      {[]string{"SMTP_PORT", "70000"}, "", 0, false},
	} {
		cfg, _, err := ConfigFromEnv(env(append(append([]string{}, base...), tc.kv...)...))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c, err := New(cfg)
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", name, err)
			continue
		}
		if tc.ok && (c.cfg.Security != tc.sec || c.cfg.Port != tc.port) {
			t.Errorf("%s: %s %d", name, c.cfg.Security, c.cfg.Port)
		}
	}
}

func TestServerErrorsAreClassifiedAndRedacted(t *testing.T) {
	reply := ""
	s := smtptest.Start(t, smtptest.Options{Respond: func(cmd string) string {
		if strings.HasPrefix(cmd, "RCPT") {
			return reply
		}
		return ""
	}})
	c := client(t, s, Config{Security: NoTLS})
	for _, tc := range []struct {
		reply     string
		permanent bool
	}{
		{"550 5.1.1 <khach@example.net> không tồn tại", true},
		{"451 4.7.1 khach@example.net hãy thử lại sau", false},
	} {
		reply = tc.reply
		err := c.Send(context.Background(), sample)
		if err == nil || IsPermanent(err) != tc.permanent {
			t.Errorf("%s: err=%v permanent=%v", tc.reply, err, IsPermanent(err))
			continue
		}
		if strings.Contains(err.Error(), "khach@") {
			t.Errorf("lỗi lộ địa chỉ người nhận: %v", err)
		}
		if !strings.Contains(err.Error(), tc.reply[:9]) {
			t.Errorf("lỗi thiếu mã máy chủ: %v", err)
		}
	}
}

func TestSendHonoursContext(t *testing.T) {
	s := smtptest.Start(t, smtptest.Options{Silent: true})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := client(t, s, Config{Security: NoTLS}).Send(ctx, sample); err == nil {
		t.Fatal("máy chủ im lặng mà vẫn báo gửi xong")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("mất %v mới bỏ cuộc", d)
	}
}

type senderFunc func(context.Context, Message) error

func (f senderFunc) Send(ctx context.Context, m Message) error { return f(ctx, m) }

func ready(context.Context) (*Message, error) { return &sample, nil }

func TestQueueRetriesTransientOnly(t *testing.T) {
	for _, tc := range []struct {
		name      string
		permanent bool
		sends     int32
	}{{"lỗi tạm thời", false, 3}, {"lỗi vĩnh viễn", true, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			var sends, prepares atomic.Int32
			q := newQueue(senderFunc(func(context.Context, Message) error {
				sends.Add(1)
				return &SendError{Stage: "x", Permanent: tc.permanent}
			}), slog.New(slog.DiscardHandler), 8, 1, []time.Duration{time.Millisecond, time.Millisecond})
			_ = q.Enqueue("thu", func(ctx context.Context) (*Message, error) {
				prepares.Add(1)
				return ready(ctx)
			})
			if err := q.Shutdown(context.Background()); err != nil {
				t.Fatal(err)
			}
			// Dựng lại thư là sinh mã mới, vô hiệu mã có thể đã tới nơi.
			if sends.Load() != tc.sends || prepares.Load() != 1 {
				t.Errorf("gửi %d lần, dựng %d lần", sends.Load(), prepares.Load())
			}
		})
	}
}

func TestQueueBoundAndShutdown(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 8)
	var sent atomic.Int32
	q := newQueue(senderFunc(func(context.Context, Message) error {
		started <- struct{}{}
		<-release
		sent.Add(1)
		return nil
	}), slog.New(slog.DiscardHandler), 2, 1, nil)

	_ = q.Enqueue("a", ready)
	<-started
	for i := range 2 {
		if err := q.Enqueue("b", ready); err != nil {
			t.Fatalf("thư %d: %v", i, err)
		}
	}
	if err := q.Enqueue("c", ready); !errors.Is(err, ErrQueueFull) {
		t.Errorf("hàng đợi đầy: %v", err)
	}
	close(release)
	if err := q.Shutdown(context.Background()); err != nil {
		t.Errorf("Shutdown: %v", err)
	}
	if sent.Load() != 3 {
		t.Errorf("tắt server làm mất thư: gửi được %d/3", sent.Load())
	}
	if err := q.Enqueue("d", ready); !errors.Is(err, ErrQueueFull) {
		t.Errorf("sau khi tắt: %v", err)
	}
}

func TestQueueShutdownGivesUp(t *testing.T) {
	q := newQueue(senderFunc(func(ctx context.Context, _ Message) error {
		<-ctx.Done()
		return ctx.Err()
	}), slog.New(slog.DiscardHandler), 8, 1, []time.Duration{time.Hour})
	for range 5 {
		_ = q.Enqueue("a", ready)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := q.Shutdown(ctx); err == nil {
		t.Error("báo gửi hết trong khi thư còn kẹt")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("tắt mất %v", d)
	}
}

func TestQueueSurvivesPanicAndLogsNoSecrets(t *testing.T) {
	var mu sync.Mutex
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	}), nil))
	var sent atomic.Int32
	q := newQueue(senderFunc(func(context.Context, Message) error { sent.Add(1); return nil }), log, 8, 1, nil)
	_ = q.Enqueue("hong", func(context.Context) (*Message, error) { panic(fmt.Sprint("12345678 ", sample.To)) })
	_ = q.Enqueue("khong-co-gi", func(context.Context) (*Message, error) { return nil, nil })
	_ = q.Enqueue("tot", ready)
	if err := q.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if sent.Load() != 1 {
		t.Errorf("gửi %d thư, muốn 1", sent.Load())
	}
	if out := buf.String(); !strings.Contains(out, "hong") || strings.Contains(out, "12345678") || strings.Contains(out, sample.To) {
		t.Errorf("log: %s", out)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
