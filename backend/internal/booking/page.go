package booking

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

//go:embed web/index.html
var indexTmpl string

//go:embed web/404.html
var notFoundTmpl string

//go:embed web/app.css
var appCSS string

//go:embed web/i18n.js
var bookingI18nJS string

//go:embed web/rules.js
var rulesJS string

//go:embed web/app.js
var mainJS string

// Một khối <script> và một khối <style> duy nhất nên CSP chỉ cần hai hash, giống
// trang album: không 'unsafe-inline', không file tĩnh ngoài, không innerHTML.
var appJS = bookingI18nJS + rulesJS + mainJS

var (
	pageHTML     = assemblePage(indexTmpl, "vi")
	notFoundHTML = assemblePage(notFoundTmpl, "vi")
	pageEN       = assemblePage(indexTmpl, "en")
	notFoundEN   = assemblePage(notFoundTmpl, "en")
)

var pageTexts = map[string]map[string]string{
	"vi": {
		"lang":           "vi",
		"title":          "Đặt lịch chụp",
		"noscript.title": "Cần bật JavaScript",
		"noscript.text":  "Trang đặt lịch cần JavaScript để chọn gói và gửi yêu cầu.",
		"loading":        "Đang tải…",
		"retry":          "Thử lại",
		"intro":          "Chọn gói dịch vụ, khung giờ còn trống (hoặc ngày giờ mong muốn) rồi để lại liên hệ. Nhiếp ảnh gia sẽ liên hệ xác nhận lịch.",
		"packages":       "Chọn gói dịch vụ",
		"slots":          "Chọn khung giờ còn trống",
		"slotsEmpty":     "Không còn khung giờ trống trong thời gian tới. Hãy liên hệ nhiếp ảnh gia hoặc thử lại sau.",
		"noPackages":     "Hiện chưa có gói dịch vụ nào để đặt. Hãy quay lại sau.",
		"date":           "Ngày mong muốn",
		"time":           "Giờ mong muốn (không bắt buộc)",
		"name":           "Tên của bạn",
		"phone":          "Số điện thoại",
		"email":          "Email (không bắt buộc)",
		"note":           "Ghi chú cho nhiếp ảnh gia (không bắt buộc)",
		"submit":         "Gửi yêu cầu đặt lịch",
		"resultTitle":    "Yêu cầu đặt lịch của bạn",
		"codeLabel":      "Mã yêu cầu",
		"statusLabel":    "Trạng thái",
		"paidYes":        "Nhiếp ảnh gia đã xác nhận nhận cọc.",
		"paidNo":         "Chưa xác nhận cọc (nhiếp ảnh gia tự kiểm tra giao dịch).",
		"payTitle":       "Chuyển cọc qua VietQR",
		"qrLabel":        "Mã VietQR chuyển tiền cọc",
		"payHint":        "Chuyển đúng số tiền và ghi rõ mã yêu cầu trong nội dung. Trang chỉ ghi nhận yêu cầu, không tự xác minh chuyển khoản hay hoàn tiền; nhiếp ảnh gia tự xác nhận khi nhận được tiền.",
		"bank":           "Ngân hàng (BIN)",
		"account":        "Số tài khoản",
		"accountName":    "Chủ tài khoản",
		"amount":         "Số tiền",
		"content":        "Nội dung chuyển khoản",
		"newRequest":     "Đặt lịch mới",
		"lookupTitle":    "Đã có mã yêu cầu?",
		"lookupLabel":    "Mã yêu cầu",
		"lookupBtn":      "Xem trạng thái",
		"orderCodeSaved": "Mã yêu cầu được lưu trong trình duyệt này để bạn xem lại trạng thái.",
		"notfound.title": "Không mở được trang đặt lịch",
		"notfound.text":  "Đường link này không đúng hoặc không còn hiệu lực. Hãy kiểm tra lại link, hoặc nhờ nhiếp ảnh gia gửi link mới.",
	},
	"en": {
		"lang":           "en",
		"title":          "Book a photo session",
		"noscript.title": "JavaScript required",
		"noscript.text":  "This booking page needs JavaScript to pick a package and send a request.",
		"loading":        "Loading…",
		"retry":          "Try again",
		"intro":          "Pick a service package, an available time slot (or a preferred date and time), and leave your contact. The photographer will get back to confirm the schedule.",
		"packages":       "Choose a service package",
		"slots":          "Choose an available time slot",
		"slotsEmpty":     "No available time slots in the coming days. Please contact the photographer or try again later.",
		"noPackages":     "There are no service packages to book right now. Please come back later.",
		"date":           "Preferred date",
		"time":           "Preferred time (optional)",
		"name":           "Your name",
		"phone":          "Phone number",
		"email":          "Email (optional)",
		"note":           "Note for the photographer (optional)",
		"submit":         "Send booking request",
		"resultTitle":    "Your booking request",
		"codeLabel":      "Request code",
		"statusLabel":    "Status",
		"paidYes":        "The photographer confirmed receiving the deposit.",
		"paidNo":         "Deposit not confirmed yet (the photographer checks the transfer manually).",
		"payTitle":       "Pay the deposit with VietQR",
		"qrLabel":        "VietQR deposit code",
		"payHint":        "Transfer the exact amount with the request code in the note. This page only records the request, it does not verify bank transfers or refund automatically; the photographer confirms the payment.",
		"bank":           "Bank (BIN)",
		"account":        "Account number",
		"accountName":    "Account holder",
		"amount":         "Amount",
		"content":        "Transfer note",
		"newRequest":     "New booking",
		"lookupTitle":    "Already have a request code?",
		"lookupLabel":    "Request code",
		"lookupBtn":      "Check status",
		"orderCodeSaved": "The request code is saved in this browser so you can check its status later.",
		"notfound.title": "Could not open booking page",
		"notfound.text":  "This link is incorrect or no longer valid. Check the link, or ask the photographer for a new link.",
	},
}

var pageTokenRe = regexp.MustCompile(`\{\{([A-Za-z0-9.]+)\}\}`)

func assemblePage(tmpl, lang string) []byte {
	texts := pageTexts[lang]
	if texts == nil {
		texts = pageTexts["vi"]
	}
	filled := pageTokenRe.ReplaceAllStringFunc(tmpl, func(tok string) string {
		key := tok[2 : len(tok)-2]
		if v, ok := texts[key]; ok {
			return v
		}
		return pageTexts["vi"][key]
	})
	return []byte(strings.NewReplacer("/*APP_CSS*/", appCSS, "/*APP_JS*/", appJS).Replace(filled))
}

func pageFor(lang string) []byte {
	if lang == "en" {
		return pageEN
	}
	return pageHTML
}

func notFoundFor(lang string) []byte {
	if lang == "en" {
		return notFoundEN
	}
	return notFoundHTML
}

// guestLang chọn ngôn ngữ theo Accept-Language: vi ưu tiên cao nhất → tiếng Việt;
// mọi ngôn ngữ khác dùng tiếng Anh; thiếu header giữ tiếng Việt (như trang album).
func guestLang(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("Accept-Language"))
	if raw == "" {
		return "vi"
	}
	best, bestQ := "", -1.0
	for _, part := range strings.Split(raw, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		tag := strings.ToLower(strings.TrimSpace(fields[0]))
		if tag == "" {
			continue
		}
		q := 1.0
		for _, f := range fields[1:] {
			f = strings.TrimSpace(strings.ToLower(f))
			if strings.HasPrefix(f, "q=") {
				if v, err := strconv.ParseFloat(strings.TrimSpace(f[2:]), 64); err == nil {
					q = v
				}
			}
		}
		if q <= 0 {
			continue
		}
		if q > bestQ {
			bestQ, best = q, tag
		}
	}
	if best == "" || best == "*" || strings.HasPrefix(best, "vi") {
		return "vi"
	}
	return "en"
}

func cspHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

func pageCSP() string {
	return strings.Join([]string{
		"default-src 'none'",
		"script-src " + cspHash(appJS),
		"style-src " + cspHash(appCSS),
		"img-src 'none'",
		"connect-src 'self'",
		"base-uri 'none'",
		"form-action 'none'",
		"frame-ancestors 'none'",
		"require-trusted-types-for 'script'",
		"trusted-types 'none'",
	}, "; ")
}

func writeHTML(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = bytes.NewReader(body).WriteTo(w)
}
