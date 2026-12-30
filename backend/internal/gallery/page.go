package gallery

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
var guestI18nJS string

//go:embed web/branding.js
var brandingJS string

//go:embed web/picks.js
var picksJS string

//go:embed web/live.js
var liveJS string

//go:embed web/insights.js
var insightsJS string

//go:embed web/receipt.js
var receiptJS string

//go:embed web/orders.js
var ordersJS string

//go:embed web/app.js
var mainJS string

// Một khối <script> duy nhất nên CSP chỉ cần một hash.
var appJS = guestI18nJS + brandingJS + picksJS + liveJS + insightsJS + receiptJS + ordersJS + mainJS

// CSS và JS được nhúng thẳng vào trang và cho phép bằng HASH trong CSP, không phải
// 'unsafe-inline' hay 'self'. Nhờ vậy trang chỉ là một request, không có file tĩnh
// nào phải tính chuyện cache, và một đoạn script lọt vào HTML bằng cách nào đó cũng
// không chạy được vì không khớp hash.
var (
	pageHTML     = assemble(indexTmpl, "vi")
	notFoundHTML = assemble(notFoundTmpl, "vi")
	pageEN       = assemble(indexTmpl, "en")
	notFoundEN   = assemble(notFoundTmpl, "en")
)

// Câu chữ tĩnh của hai trang. Chuỗi động trong JS nằm ở web/i18n.js; cookie/token
// không bao giờ đi vào HTML nên vỏ trang vẫn giống hệt nhau cho mọi link hợp lệ.
var pageTexts = map[string]map[string]string{
	"vi": {
		"lang":              "vi",
		"title":             "Album ảnh",
		"noscript.title":    "Cần bật JavaScript",
		"noscript.text":     "Album này cần JavaScript để hiển thị ảnh và lưu lựa chọn của bạn.",
		"retry":             "Thử lại",
		"lock.title":        "Album có mật khẩu",
		"lock.prompt":       "Nhập mật khẩu nhiếp ảnh gia đã gửi cho bạn.",
		"lock.password":     "Mật khẩu",
		"lock.submit":       "Mở album",
		"filters.label":     "Lọc ảnh",
		"filter.all":        "Tất cả",
		"filter.fav":        "Yêu thích",
		"downloads.label":   "Tải ảnh về máy",
		"download.all":      "Tải tất cả",
		"download.fav":      "Tải ảnh yêu thích",
		"live.label":        "Album trực tiếp",
		"present.open":      "Trình chiếu",
		"grid.label":        "Ảnh trong album",
		"more":              "Xem thêm ảnh",
		"pickbar.label":     "Chốt danh sách ảnh",
		"pick.open":         "Chốt ảnh",
		"viewer.download":   "Tải ảnh này",
		"viewer.close":      "Đóng ảnh",
		"photo.retry":       "Tải lại ảnh",
		"viewer.prev":       "Ảnh trước",
		"viewer.fav":        "Yêu thích",
		"viewer.notes":      "Nhận xét",
		"viewer.next":       "Ảnh sau",
		"notes.title":       "Nhận xét",
		"notes.author":      "Tên của bạn",
		"notes.guest":       "Khách",
		"notes.text":        "Nhận xét về ảnh này",
		"notes.hint":        "Mọi người có link album đều đọc được nhận xét.",
		"notes.submit":      "Gửi nhận xét",
		"confirm.photos":    "Ảnh sẽ chốt",
		"confirm.name":      "Tên của bạn",
		"confirm.guest":     "Khách",
		"confirm.note":      "Lời nhắn cho nhiếp ảnh gia (không bắt buộc)",
		"confirm.hint":      "Chỉ nhiếp ảnh gia đọc được lời nhắn. Ai có link album cũng thấy tên bạn.",
		"confirm.review":    "Xem lại",
		"present.label":     "Trình chiếu ảnh",
		"present.exit":      "Thoát trình chiếu",
		"present.prev":      "Ảnh trước",
		"present.next":      "Ảnh sau",
		"rcpt.title":        "Xác nhận đã nhận ảnh",
		"rcpt.intro":        "Nhập họ tên, ký tên và xác nhận bạn đã nhận các ảnh trong album này. Biên nhận ghi lại danh sách ảnh tại thời điểm xác nhận.",
		"rcpt.name":         "Họ và tên",
		"rcpt.nameph":       "Họ và tên của bạn",
		"rcpt.note":         "Ghi chú (không bắt buộc)",
		"rcpt.sign":         "Chữ ký",
		"rcpt.signhint":     "Ký trong khung bằng ngón tay hoặc chuột.",
		"rcpt.clear":        "Xóa chữ ký",
		"rcpt.submit":       "Xác nhận đã nhận ảnh",
		"rcpt.download":     "Tải biên nhận PDF",
		"rcpt.warn":         "Biên nhận này là bằng chứng nội bộ giữa bạn và nhiếp ảnh gia, không phải chữ ký số hợp pháp đã được xác thực.",
		"viewer.order":      "Đặt ảnh",
		"ord.title":         "Đặt ảnh in / bản số",
		"ord.intro":         "Chọn ảnh, cỡ in hoặc bản số rồi gửi đơn. Giá do nhiếp ảnh gia đặt; tạm tính do máy chủ tính.",
		"ord.cartTitle":     "Giỏ ảnh",
		"ord.cartEmpty":     "Giỏ chưa có ảnh nào. Chạm nút dấu cộng trên ảnh để chọn cỡ in hoặc bản số.",
		"ord.name":          "Tên của bạn",
		"ord.phone":         "Số điện thoại",
		"ord.email":         "Email",
		"ord.note":          "Ghi chú cho nhiếp ảnh gia (không bắt buộc)",
		"ord.contactHint":   "Cần ít nhất số điện thoại hoặc email để nhiếp ảnh gia liên hệ giao ảnh.",
		"ord.submit":        "Gửi đơn đặt ảnh",
		"ord.qrLabel":       "Mã VietQR chuyển khoản",
		"ord.bankHint":      "Chuyển khoản đúng số tiền và ghi rõ mã đơn trong nội dung. Ứng dụng chỉ ghi nhận đơn, không tự xác minh chuyển khoản hay hoàn tiền; nhiếp ảnh gia tự xác nhận khi nhận được tiền.",
		"ord.refreshStatus": "Kiểm tra trạng thái đơn",
		"ord.newOrder":      "Đặt đơn mới",
		"ord.lookupLabel":   "Đã có mã đơn?",
		"ord.lookupPh":      "DH-XXXXXXXX",
		"ord.lookupBtn":     "Xem trạng thái",
		"ord.addTitle":      "Thêm ảnh vào giỏ",
		"ord.kind":          "Cỡ in hoặc bản số",
		"ord.qty":           "Số lượng",
		"ord.cancel":        "Thôi",
		"ord.add":           "Thêm vào giỏ",
		"notfound.title":    "Không mở được album",
		"notfound.text":     "Đường link này không đúng hoặc không còn hiệu lực. Hãy kiểm tra lại link, hoặc nhờ nhiếp ảnh gia gửi link mới.",
	},
	"en": {
		"lang":              "en",
		"title":             "Photo album",
		"noscript.title":    "JavaScript required",
		"noscript.text":     "This album needs JavaScript to display photos and save your choices.",
		"retry":             "Try again",
		"lock.title":        "Password-protected album",
		"lock.prompt":       "Enter the password the photographer sent you.",
		"lock.password":     "Password",
		"lock.submit":       "Open album",
		"filters.label":     "Filter photos",
		"filter.all":        "All",
		"filter.fav":        "Favourites",
		"downloads.label":   "Download photos",
		"download.all":      "Download all",
		"download.fav":      "Download favourite photos",
		"live.label":        "Live album",
		"present.open":      "Slideshow",
		"grid.label":        "Photos in album",
		"more":              "Show more photos",
		"pickbar.label":     "Finalize photo list",
		"pick.open":         "Finalize photos",
		"viewer.download":   "Download this photo",
		"viewer.close":      "Close photo",
		"photo.retry":       "Reload photo",
		"viewer.prev":       "Previous photo",
		"viewer.fav":        "Favourite",
		"viewer.notes":      "Comments",
		"viewer.next":       "Next photo",
		"notes.title":       "Comments",
		"notes.author":      "Your name",
		"notes.guest":       "Guest",
		"notes.text":        "Comment on this photo",
		"notes.hint":        "Anyone with the album link can read comments.",
		"notes.submit":      "Send comment",
		"confirm.photos":    "Photos to finalize",
		"confirm.name":      "Your name",
		"confirm.guest":     "Guest",
		"confirm.note":      "Message for the photographer (optional)",
		"confirm.hint":      "Only the photographer can read your message. Anyone with the album link can see your name.",
		"confirm.review":    "Review",
		"present.label":     "Photo slideshow",
		"present.exit":      "Exit slideshow",
		"present.prev":      "Previous photo",
		"present.next":      "Next photo",
		"rcpt.title":        "Confirm photo delivery",
		"rcpt.intro":        "Enter your full name, sign and confirm that you received the photos in this album. The receipt records the photo list at the time of confirmation.",
		"rcpt.name":         "Full name",
		"rcpt.nameph":       "Your full name",
		"rcpt.note":         "Note (optional)",
		"rcpt.sign":         "Signature",
		"rcpt.signhint":     "Sign in the box with your finger or mouse.",
		"rcpt.clear":        "Clear signature",
		"rcpt.submit":       "Confirm receipt",
		"rcpt.download":     "Download receipt PDF",
		"rcpt.warn":         "This receipt is internal evidence between you and the photographer, not a legally verified digital signature.",
		"viewer.order":      "Order",
		"ord.title":         "Order prints / digital copies",
		"ord.intro":         "Pick photos, print sizes or digital copies and send an order. The photographer sets the prices; the server calculates the estimate.",
		"ord.cartTitle":     "Photo cart",
		"ord.cartEmpty":     "Your cart is empty. Tap the plus button on a photo to pick a print size or digital copy.",
		"ord.name":          "Your name",
		"ord.phone":         "Phone number",
		"ord.email":         "Email",
		"ord.note":          "Message for the photographer (optional)",
		"ord.contactHint":   "At least a phone number or an email is needed so the photographer can reach you.",
		"ord.submit":        "Send order",
		"ord.qrLabel":       "VietQR transfer code",
		"ord.bankHint":      "Transfer the exact amount with the order code in the note. The app only records the order, it does not verify bank transfers or refund automatically; the photographer confirms the payment.",
		"ord.refreshStatus": "Check order status",
		"ord.newOrder":      "Place a new order",
		"ord.lookupLabel":   "Already have an order code?",
		"ord.lookupPh":      "DH-XXXXXXXX",
		"ord.lookupBtn":     "Check status",
		"ord.addTitle":      "Add photo to cart",
		"ord.kind":          "Print size or digital copy",
		"ord.qty":           "Quantity",
		"ord.cancel":        "Cancel",
		"ord.add":           "Add to cart",
		"notfound.title":    "Could not open album",
		"notfound.text":     "This link is incorrect or no longer valid. Check the link, or ask the photographer for a new link.",
	},
}

var pageTokenRe = regexp.MustCompile(`\{\{([a-z0-9.]+)\}\}`)

func assemble(tmpl, lang string) []byte {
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

// guestLang chọn ngôn ngữ trang khách theo Accept-Language: ưu tiên cao nhất là vi
// thì tiếng Việt; mọi ngôn ngữ khác (kể cả en) dùng tiếng Anh. Thiếu header thì giữ
// tiếng Việt như trước để link cũ và công cụ không gửi header không đổi.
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
			bestQ = q
			best = tag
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
