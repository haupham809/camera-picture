package gallery

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"net/http"
	"strings"
)

//go:embed web/index.html
var indexTmpl string

//go:embed web/404.html
var notFoundTmpl string

//go:embed web/app.css
var appCSS string

//go:embed web/branding.js
var brandingJS string

//go:embed web/picks.js
var picksJS string

//go:embed web/live.js
var liveJS string

//go:embed web/insights.js
var insightsJS string

//go:embed web/app.js
var mainJS string

// Một khối <script> duy nhất nên CSP chỉ cần một hash.
var appJS = brandingJS + picksJS + liveJS + insightsJS + mainJS

// CSS và JS được nhúng thẳng vào trang và cho phép bằng HASH trong CSP, không phải
// 'unsafe-inline' hay 'self'. Nhờ vậy trang chỉ là một request, không có file tĩnh
// nào phải tính chuyện cache, và một đoạn script lọt vào HTML bằng cách nào đó cũng
// không chạy được vì không khớp hash.
var (
	pageHTML     = assemble(indexTmpl)
	notFoundHTML = assemble(notFoundTmpl)
)

func assemble(tmpl string) []byte {
	return []byte(strings.NewReplacer("/*APP_CSS*/", appCSS, "/*APP_JS*/", appJS).Replace(tmpl))
}

func cspHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

func pageCSP(imageOrigins []string) string {
	return strings.Join([]string{
		"default-src 'none'",
		"script-src " + cspHash(appJS),
		"style-src " + cspHash(appCSS),
		// 'self' cho /g/{token}/photos/…, origin lưu trữ cho đích chuyển hướng: CSP
		// kiểm tra cả hai chặng.
		"img-src " + strings.Join(append([]string{"'self'"}, imageOrigins...), " "),
		"connect-src 'self'",
		"base-uri 'none'",
		"form-action 'none'",
		"frame-ancestors 'none'",
		// Cấm innerHTML và họ hàng ở mức trình duyệt, để người sửa trang sau này
		// không lỡ tay mở lại đường XSS qua nhận xét của khách.
		"require-trusted-types-for 'script'",
		"trusted-types 'none'",
	}, "; ")
}

func writeHTML(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = bytes.NewReader(body).WriteTo(w)
}
