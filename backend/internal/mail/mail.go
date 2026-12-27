// Package mail gửi thư giao dịch (mã đặt lại mật khẩu, xác minh email) qua SMTP.
//
// Chỉ dùng thư viện chuẩn: mọi nhà cung cấp thư đều nhận SMTP, nên đổi nhà cung cấp là
// đổi biến môi trường, không phải đổi code.
package mail

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
)

var (
	ErrInvalidAddress = errors.New("địa chỉ email không hợp lệ")
	ErrInvalidSubject = errors.New("tiêu đề thư không được chứa ký tự điều khiển")
)

// Message là một lá thư gửi cho ĐÚNG MỘT người.
type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

// ValidAddress chỉ nhận dạng trần "a@b", ASCII.
//
// Đăng ký chỉ kiểm có dấu "@", nên cột email có thể chứa bất cứ thứ gì, kể cả xuống dòng
// (chèn header) hay dấu phẩy (thêm người nhận). Địa chỉ có dấu tiếng Việt cần SMTPUTF8 mà
// nhiều máy chủ không hỗ trợ; từ chối rõ ràng tốt hơn thư mất trong im lặng.
func ValidAddress(s string) bool {
	if s == "" || len(s) > 254 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return false
		}
	}
	a, err := mail.ParseAddress(s)
	return err == nil && a.Name == "" && a.Address == s
}

// build dựng thư theo RFC 5322: text và HTML song song, quoted-printable để không dòng
// nào vượt 998 byte và không máy chủ trung gian nào làm hỏng tiếng Việt.
func build(from mail.Address, m Message, now time.Time) ([]byte, error) {
	if !ValidAddress(m.To) {
		return nil, ErrInvalidAddress
	}
	if strings.ContainsFunc(m.Subject, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return nil, ErrInvalidSubject
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	// Bản cuối là bản ưu tiên (RFC 2046 5.1.4), nên HTML đứng sau.
	for _, p := range []struct{ kind, content string }{{"text/plain", m.Text}, {"text/html", m.HTML}} {
		if p.content == "" {
			continue
		}
		w, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {p.kind + "; charset=utf-8"},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		q := quotedprintable.NewWriter(w)
		if _, err := q.Write([]byte(p.content)); err != nil {
			return nil, err
		}
		if err := q.Close(); err != nil {
			return nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}

	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, fmt.Errorf("sinh Message-ID: %w", err)
	}
	var out bytes.Buffer
	for _, h := range [][2]string{
		{"From", from.String()},
		{"To", (&mail.Address{Address: m.To}).String()},
		{"Subject", mime.QEncoding.Encode("utf-8", m.Subject)},
		{"Date", now.Format(time.RFC1123Z)},
		{"Message-ID", "<" + hex.EncodeToString(id) + "@" + domainOf(from.Address) + ">"},
		// Để máy trả lời tự động không trả lời lại thư này.
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "multipart/alternative; boundary=" + mw.Boundary()},
	} {
		out.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	out.WriteString("\r\n")
	out.Write(body.Bytes())
	return out.Bytes(), nil
}

func domainOf(address string) string {
	return address[strings.LastIndexByte(address, '@')+1:]
}
