package mail

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Security là cách bảo vệ kết nối tới máy chủ thư.
type Security string

const (
	// STARTTLS: nối thường rồi nâng lên TLS (cổng 587). Máy chủ không mời STARTTLS thì
	// DỪNG chứ không gửi tiếp: kẻ đứng giữa gỡ được dòng mời đó.
	STARTTLS Security = "starttls"
	// ImplicitTLS: TLS ngay từ đầu (cổng 465).
	ImplicitTLS Security = "tls"
	// NoTLS chỉ dành cho máy chủ thử trên chính máy này hoặc relay trong mạng nội bộ.
	NoTLS Security = "none"
)

const (
	dialTimeout = 10 * time.Second
	// sendTimeout bao trọn một lần gửi: máy chủ treo không được giữ worker mãi.
	sendTimeout = 30 * time.Second
)

type Config struct {
	Host     string
	Port     int
	Username string
	Password string
	// From nhận cả dạng "hfoto <no-reply@example.com>".
	From     string
	Security Security
	// RootCAs nil là dùng kho chứng thư của hệ thống.
	RootCAs *x509.CertPool
}

// ConfigFromEnv đọc SMTP_*. ok = false khi thiếu SMTP_HOST: tính năng tắt.
func ConfigFromEnv(getenv func(string) string) (cfg Config, ok bool, err error) {
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }
	cfg = Config{
		Host:     get("SMTP_HOST"),
		Username: get("SMTP_USERNAME"),
		// Không cắt khoảng trắng: nó có thể là một phần của mật khẩu.
		Password: getenv("SMTP_PASSWORD"),
		From:     get("SMTP_FROM"),
		Security: Security(strings.ToLower(get("SMTP_TLS"))),
	}
	if cfg.Host == "" {
		return Config{}, false, nil
	}
	if p := get("SMTP_PORT"); p != "" {
		if cfg.Port, err = strconv.Atoi(p); err != nil {
			return Config{}, false, errors.New("SMTP_PORT phải là số")
		}
	}
	return cfg, true, nil
}

type Client struct {
	cfg  Config
	from mail.Address
	now  func() time.Time
}

// New kiểm tra cấu hình ngay lúc khởi động: cấu hình sai mà chỉ lộ ra ở lần gửi đầu tiên
// thì người đang quên mật khẩu là người phát hiện.
func New(cfg Config) (*Client, error) {
	if cfg.Security == "" {
		cfg.Security = STARTTLS
		if cfg.Port == 465 {
			cfg.Security = ImplicitTLS
		}
	}
	switch cfg.Security {
	case STARTTLS, ImplicitTLS, NoTLS:
	default:
		return nil, fmt.Errorf("SMTP_TLS phải là %q, %q hoặc %q", STARTTLS, ImplicitTLS, NoTLS)
	}
	if cfg.Port == 0 {
		cfg.Port = map[Security]int{STARTTLS: 587, ImplicitTLS: 465, NoTLS: 25}[cfg.Security]
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("SMTP_PORT ngoài khoảng 1-65535")
	}
	from, err := mail.ParseAddress(cfg.From)
	if err != nil || !ValidAddress(from.Address) {
		return nil, errors.New("SMTP_FROM phải là một địa chỉ email, ví dụ hfoto <no-reply@example.com>")
	}
	if (cfg.Username == "") != (cfg.Password == "") {
		return nil, errors.New("SMTP_USERNAME và SMTP_PASSWORD phải đi cùng nhau")
	}
	if cfg.Security == NoTLS && cfg.Username != "" && !isLoopback(cfg.Host) {
		return nil, errors.New("SMTP_TLS=none cùng SMTP_USERNAME chỉ dùng được với localhost — " +
			"từ chối gửi mật khẩu SMTP dạng thô qua mạng")
	}
	return &Client{cfg: cfg, from: *from, now: time.Now}, nil
}

// Encrypted cho biết thư có rời máy này dưới dạng mã hoá không, để main cảnh báo.
func (c *Client) Encrypted() bool { return c.cfg.Security != NoTLS || isLoopback(c.cfg.Host) }

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// SendError là lỗi gửi an toàn để ghi log: KHÔNG chứa nguyên văn trả lời của máy chủ, vì
// nhiều máy chủ nhắc lại địa chỉ người nhận trong đó.
type SendError struct {
	Stage string
	// Code là mã SMTP; 0 khi lỗi nằm ở mạng hay TLS.
	Code      int
	Permanent bool
	detail    string
	err       error
}

func (e *SendError) Error() string { return "gửi thư, bước " + e.Stage + ": " + e.detail }
func (e *SendError) Unwrap() error { return e.err }

// IsPermanent: gửi lại y hệt cũng sẽ hỏng y hệt.
func IsPermanent(err error) bool {
	var se *SendError
	return errors.As(err, &se) && se.Permanent
}

var enhancedCode = regexp.MustCompile(`^\d\.\d{1,3}\.\d{1,3}`)

func stageError(stage string, err error) error {
	if err == nil {
		return nil
	}
	e := &SendError{Stage: stage, detail: err.Error(), err: err}
	var te *textproto.Error
	if errors.As(err, &te) {
		e.Code = te.Code
		e.Permanent = te.Code >= 500
		e.detail = strings.TrimSpace(strconv.Itoa(te.Code) + " " + enhancedCode.FindString(te.Msg))
	}
	return e
}

// Send gửi một lá thư, mở kết nối mới mỗi lần: lượng thư ở đây chỉ vài lá mỗi phút.
func (c *Client) Send(ctx context.Context, m Message) error {
	data, err := build(c.from, m, c.now())
	if err != nil {
		return &SendError{Stage: "dựng thư", Permanent: true, detail: err.Error(), err: err}
	}

	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, "tcp",
		net.JoinHostPort(c.cfg.Host, strconv.Itoa(c.cfg.Port)))
	if err != nil {
		return stageError("kết nối", err)
	}
	defer conn.Close()
	// net/smtp không biết context: hạn chót và lệnh huỷ đều phải đi qua kết nối.
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	raw := conn
	defer context.AfterFunc(ctx, func() { _ = raw.Close() })()

	tlsConf := &tls.Config{ServerName: c.cfg.Host, RootCAs: c.cfg.RootCAs, MinVersion: tls.VersionTLS12}
	if c.cfg.Security == ImplicitTLS {
		conn = tls.Client(conn, tlsConf)
	}
	sc, err := smtp.NewClient(conn, c.cfg.Host)
	if err != nil {
		return stageError("chào hỏi", err)
	}
	defer sc.Close()
	// Mặc định của net/smtp là "localhost", vốn bị nhiều máy chủ coi là dấu hiệu thư rác.
	if err := sc.Hello(domainOf(c.from.Address)); err != nil {
		return stageError("chào hỏi", err)
	}
	if c.cfg.Security == STARTTLS {
		if ok, _ := sc.Extension("STARTTLS"); !ok {
			return &SendError{Stage: "STARTTLS", Permanent: true, detail: "máy chủ không hỗ trợ STARTTLS"}
		}
		if err := sc.StartTLS(tlsConf); err != nil {
			return stageError("STARTTLS", err)
		}
	}
	if c.cfg.Username != "" {
		if ok, mechs := sc.Extension("AUTH"); !ok || !strings.Contains(" "+mechs+" ", " PLAIN ") {
			return &SendError{Stage: "đăng nhập", Permanent: true, detail: "máy chủ không hỗ trợ AUTH PLAIN"}
		}
		// PlainAuth cũng tự từ chối khi không có TLS và không phải localhost: lớp chặn thứ hai.
		if err := sc.Auth(smtp.PlainAuth("", c.cfg.Username, c.cfg.Password, c.cfg.Host)); err != nil {
			return stageError("đăng nhập", err)
		}
	}
	if err := sc.Mail(c.from.Address); err != nil {
		return stageError("người gửi", err)
	}
	if err := sc.Rcpt(m.To); err != nil {
		return stageError("người nhận", err)
	}
	w, err := sc.Data()
	if err != nil {
		return stageError("nội dung", err)
	}
	if _, err := w.Write(data); err != nil {
		return stageError("nội dung", err)
	}
	if err := w.Close(); err != nil {
		return stageError("nội dung", err)
	}
	// Máy chủ đã nhận thư. Lỗi ở QUIT mà coi là hỏng thì lần thử lại gửi trùng.
	_ = sc.Quit()
	return nil
}
