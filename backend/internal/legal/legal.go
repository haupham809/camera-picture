// Package legal phục vụ trang điều khoản, quyền riêng tư và hỗ trợ.
//
// Nội dung nằm trong binary chứ không ở một trang web riêng: chính sách phải đúng với
// ĐÚNG phiên bản server đang chạy, và legal_test.go so nó với lược đồ cơ sở dữ liệu.
//
// Đây là BẢN NHÁP. Chỉ bỏ nhãn nháp trong web/layout.html sau khi luật sư đã duyệt.
package legal

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"net/http"
	"net/mail"
	"strings"
)

//go:embed web
var web embed.FS

// Config là những thứ chỉ chủ dịch vụ biết. Để trống thì trang hiện rõ chỗ còn thiếu,
// không bao giờ tự điền một cái tên hay địa chỉ nghe hợp lý.
type Config struct {
	CompanyName    string
	CompanyAddress string
	SupportEmail   string
	// DataLocation là nơi đặt máy chủ và kho ảnh, ví dụ tên quốc gia và nhà cung cấp.
	DataLocation string
}

// Missing trả tên biến môi trường còn thiếu hoặc sai, để cảnh báo lúc khởi động.
func (c Config) Missing() []string {
	var out []string
	for _, f := range []struct{ env, value string }{
		{"LEGAL_COMPANY_NAME", c.CompanyName},
		{"LEGAL_COMPANY_ADDRESS", c.CompanyAddress},
		{"LEGAL_SUPPORT_EMAIL", supportEmail(c.SupportEmail)},
		{"LEGAL_DATA_LOCATION", c.DataLocation},
	} {
		if strings.TrimSpace(f.value) == "" {
			out = append(out, f.env)
		}
	}
	return out
}

// supportEmail bỏ địa chỉ gõ sai: một link mailto hỏng trông như có hỗ trợ mà không có.
func supportEmail(v string) string {
	a, err := mail.ParseAddress(strings.TrimSpace(v))
	if err != nil || a.Name != "" {
		return ""
	}
	return a.Address
}

type page struct {
	Config
	Title string
	Path  string
	CSS   template.CSS
}

var titles = map[string]string{
	"terms":   "Điều khoản sử dụng",
	"privacy": "Chính sách quyền riêng tư",
	"support": "Hỗ trợ",
}

// Handler giữ các trang đã dựng sẵn: nội dung không phụ thuộc người gọi.
type Handler struct {
	pages map[string][]byte
	csp   string
}

func New(cfg Config) (*Handler, error) {
	cfg.CompanyName = strings.TrimSpace(cfg.CompanyName)
	cfg.CompanyAddress = strings.TrimSpace(cfg.CompanyAddress)
	cfg.DataLocation = strings.TrimSpace(cfg.DataLocation)
	cfg.SupportEmail = supportEmail(cfg.SupportEmail)

	css, err := web.ReadFile("web/style.css")
	if err != nil {
		return nil, err
	}
	h := &Handler{pages: map[string][]byte{}, csp: csp(css)}
	for name, title := range titles {
		t, err := template.ParseFS(web, "web/layout.html", "web/"+name+".html")
		if err != nil {
			return nil, fmt.Errorf("legal: %s: %w", name, err)
		}
		var buf bytes.Buffer
		if err := t.ExecuteTemplate(&buf, "layout.html",
			page{Config: cfg, Title: title, Path: name, CSS: template.CSS(css)}); err != nil {
			return nil, fmt.Errorf("legal: %s: %w", name, err)
		}
		h.pages[name] = buf.Bytes()
	}
	return h, nil
}

// csp chỉ cho đúng đoạn CSS nhúng chạy; trang không có script, ảnh hay biểu mẫu nào.
func csp(css []byte) string {
	sum := sha256.Sum256(css)
	return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
		"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

// Register đăng ký các trang. Chúng công khai: phải đọc được trước khi có tài khoản.
func (h *Handler) Register(mux *http.ServeMux) {
	for name, body := range h.pages {
		mux.HandleFunc("GET /legal/"+name, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", h.csp)
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			// Ngắn: sửa chính sách rồi triển khai lại thì người đọc phải thấy bản mới.
			w.Header().Set("Cache-Control", "public, max-age=300")
			_, _ = w.Write(body)
		})
	}
}
