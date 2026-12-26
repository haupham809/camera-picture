package api

import (
	"crypto/sha256"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
)

// appCallbackURL phải khớp URL scheme trong mobile/ios/CameraPicture/Info.plist và
// DRIVE_LINK_PREFIX trong mobile/src/state/driveLink.ts.
const appCallbackURL = "hfoto://drive"

const driveCallbackCSS = `:root{color-scheme:light dark}` +
	`body{margin:0;min-height:100vh;display:grid;place-content:center;text-align:center;padding:1.5rem;font:1.0625rem/1.6 -apple-system,system-ui,sans-serif}` +
	`a{display:inline-block;margin:1rem 0;padding:.8rem 1.5rem;border-radius:.6rem;background:#0b5cad;color:#fff;text-decoration:none;font-weight:600}`

var (
	driveCallbackTmpl = template.Must(template.New("cb").Parse(`<!doctype html>
<html lang="vi">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<meta http-equiv="refresh" content="0;url={{.URL}}">
<title>Quay lại hfoto</title>
<style>{{.CSS}}</style>
</head>
<body>
<main>
<h1>Quay lại hfoto</h1>
<p>Ứng dụng sẽ tự mở để hoàn tất. Nếu không, hãy bấm nút dưới đây.</p>
<p><a href="{{.URL}}">Mở hfoto</a></p>
<p>Vẫn không được? Chép địa chỉ của trang này và dán vào Cài đặt của hfoto.</p>
</main>
</body>
</html>
`))

	driveCallbackCSP = func() string {
		sum := sha256.Sum256([]byte(driveCallbackCSS))
		return "default-src 'none'; style-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) +
			"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	}()
)

// driveCallback đưa kết quả của Google về app.
//
// Google không nhận scheme tự đặt làm redirect URI cho loại client có secret, nên phải
// có một trang https đứng giữa. Trang này KHÔNG đổi mã lấy token: trình duyệt không có
// phiên của người dùng, còn app thì có, và POST /v1/storage/drive/link kiểm state với
// đúng người đó. App khác cướp được scheme cũng chỉ có một mã không dùng được.
//
// Là trang HTML chứ không phải 302: máy chưa cài app thì chuyển thẳng ra một lỗi trống
// của trình duyệt, và mất luôn địa chỉ để dán tay.
func driveCallback(w http.ResponseWriter, r *http.Request) {
	in, out := r.URL.Query(), url.Values{}
	for _, k := range []string{"state", "code", "error"} {
		if v := in.Get(k); v != "" {
			out.Set(k, v)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", driveCallbackCSP)
	// Địa chỉ trang mang mã uỷ quyền: không để nó nằm trong cache hay Referer.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_ = driveCallbackTmpl.Execute(w, struct {
		URL template.URL
		CSS template.CSS
	}{template.URL(appCallbackURL + "?" + out.Encode()), driveCallbackCSS})
}
