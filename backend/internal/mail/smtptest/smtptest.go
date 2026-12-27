// Package smtptest là máy chủ SMTP giả chạy ngay trong tiến trình test.
//
// Nói giao thức thật trên socket thật: thứ dễ sai ở phía gửi là bắt tay TLS, thứ tự lệnh
// và mã hoá thư, và một Sender giả không chạm tới chỗ nào trong số đó.
package smtptest

import (
	"bufio"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type Options struct {
	// ImplicitTLS: TLS ngay từ byte đầu tiên.
	ImplicitTLS bool
	// STARTTLS: mời STARTTLS trong EHLO.
	STARTTLS bool
	// Auth: mời AUTH PLAIN trong EHLO.
	Auth bool
	// Respond cho phép trả lỗi: trả chuỗi khác rỗng là thay câu trả lời mặc định.
	Respond func(command string) string
	// Silent: nhận kết nối rồi không nói gì, để thử thời hạn.
	Silent bool
}

// Mail là một lá thư đã nhận, kèm phần đã giải mã.
type Mail struct {
	From, To string
	Raw      string
	Header   mail.Header
	Subject  string
	Text     string
	HTML     string
	// TLS: thư tới qua kết nối đã mã hoá.
	TLS bool
	// Auth là "user:password" mà client đã gửi.
	Auth string
}

type Server struct {
	Host    string
	Port    int
	RootCAs *x509.CertPool

	opts Options
	conf *tls.Config
	ln   net.Listener

	mu       sync.Mutex
	mails    []Mail
	commands []string
	arrived  chan struct{}
}

func Start(t testing.TB, opts Options) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mở cổng SMTP giả: %v", err)
	}
	cert, pool := selfSigned(t)
	s := &Server{
		Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, RootCAs: pool,
		opts: opts, conf: &tls.Config{Certificates: []tls.Certificate{cert}}, ln: ln,
		arrived: make(chan struct{}, 1024),
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c)
		}
	}()
	return s
}

func selfSigned(t testing.TB) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "smtptest"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

func (s *Server) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	if s.opts.Silent {
		_, _ = io.Copy(io.Discard, conn)
		return
	}
	secure := s.opts.ImplicitTLS
	if secure {
		conn = tls.Server(conn, s.conf)
	}
	r := bufio.NewReader(conn)
	say := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }
	var cur Mail
	say("220 smtptest ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.mu.Lock()
		s.commands = append(s.commands, line)
		s.mu.Unlock()
		if s.opts.Respond != nil {
			if reply := s.opts.Respond(line); reply != "" {
				say(reply)
				continue
			}
		}
		switch verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0]); verb {
		case "EHLO":
			ext := []string{"smtptest", "8BITMIME"}
			if s.opts.STARTTLS && !secure {
				ext = append(ext, "STARTTLS")
			}
			if s.opts.Auth {
				ext = append(ext, "AUTH LOGIN PLAIN")
			}
			for i, e := range ext {
				if i == len(ext)-1 {
					say("250 " + e)
				} else {
					say("250-" + e)
				}
			}
		case "STARTTLS":
			say("220 mời")
			conn = tls.Server(conn, s.conf)
			r = bufio.NewReader(conn)
			secure = true
		case "AUTH":
			parts := strings.Fields(line)
			raw, _ := base64.StdEncoding.DecodeString(parts[len(parts)-1])
			if f := strings.Split(string(raw), "\x00"); len(f) == 3 {
				cur.Auth = f[1] + ":" + f[2]
			}
			say("235 2.7.0 xong")
		case "MAIL":
			cur.From = between(line)
			say("250 2.1.0 ok")
		case "RCPT":
			cur.To = between(line)
			say("250 2.1.5 ok")
		case "DATA":
			say("354 gửi đi")
			data, err := io.ReadAll(textproto.NewReader(r).DotReader())
			if err != nil {
				return
			}
			got := cur
			got.TLS, got.Raw = secure, string(data)
			got.decode()
			s.mu.Lock()
			s.mails = append(s.mails, got)
			s.mu.Unlock()
			select {
			case s.arrived <- struct{}{}:
			default:
			}
			say("250 2.0.0 đã nhận")
		case "QUIT":
			say("221 chào")
			return
		default:
			say("250 ok")
		}
	}
}

func between(line string) string {
	_, rest, _ := strings.Cut(line, "<")
	addr, _, _ := strings.Cut(rest, ">")
	return addr
}

func (m *Mail) decode() {
	msg, err := mail.ReadMessage(strings.NewReader(m.Raw))
	if err != nil {
		return
	}
	m.Header = msg.Header
	m.Subject, _ = new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		return
	}
	mr := multipart.NewReader(msg.Body, params["boundary"])
	for {
		// NextRawPart: NextPart tự gỡ quoted-printable và xoá luôn header đó.
		p, err := mr.NextRawPart()
		if err != nil {
			return
		}
		var b bytes.Buffer
		_, _ = io.Copy(&b, quotedprintable.NewReader(p))
		if strings.HasPrefix(p.Header.Get("Content-Type"), "text/html") {
			m.HTML = b.String()
		} else {
			m.Text = b.String()
		}
	}
}

func (s *Server) Mails() []Mail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Mail(nil), s.mails...)
}

func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

// Wait đợi tới khi đã nhận ít nhất n lá thư rồi trả lá thứ n.
func (s *Server) Wait(t testing.TB, n int) Mail {
	t.Helper()
	timeout := time.After(15 * time.Second)
	for {
		if got := s.Mails(); len(got) >= n {
			return got[n-1]
		}
		select {
		case <-s.arrived:
		case <-timeout:
			t.Fatalf("chờ thư thứ %d, mới nhận %d", n, len(s.Mails()))
		}
	}
}

var codeLine = regexp.MustCompile(`(?m)^\s*(\d{8})\s*$`)

// Code lấy mã đứng riêng một dòng trong bản chữ.
func (m Mail) Code(t testing.TB) string {
	t.Helper()
	f := codeLine.FindStringSubmatch(m.Text)
	if f == nil {
		t.Fatalf("không thấy mã trong thư %q", m.Subject)
	}
	return f[1]
}
