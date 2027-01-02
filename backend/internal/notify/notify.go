// Package notify dựng và xếp hàng thư thông báo giao dịch cho đơn ảnh và yêu cầu
// đặt lịch: mỗi sự kiện thương mại sinh thư cho khách (nếu có email hợp lệ) và
// cho chủ studio khi phù hợp.
//
// Gửi ở nền qua mail.Queue. Thiếu hàng đợi, hàng đợi đầy hay lỗi SMTP đều im
// lặng: thao tác thương mại đã thành công thì không được hỏng vì thư. Không
// lưu địa chỉ hay nội dung thư; không ghi email, mã đơn hay nội dung vào log.
package notify

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/hauph/camera/backend/internal/mail"
)

// Enqueuer là hàng đợi gửi thư ở nền (mail.Queue thoả mãn).
type Enqueuer interface {
	Enqueue(kind string, prepare mail.Prepare) error
}

// Notifier xếp thư thông báo vào hàng đợi. Con trỏ nil nghĩa là tắt (mọi phương
// thức im lặng), nên bên gọi không cần kiểm nil trước mỗi sự kiện.
type Notifier struct {
	q Enqueuer
}

func New(q Enqueuer) *Notifier {
	if q == nil {
		return nil
	}
	return &Notifier{q: q}
}

func (n *Notifier) Enabled() bool { return n != nil && n.q != nil }

// EmailsEnabled đọc công tắc NOTIFY_EMAILS. Chỉ tắt khi đặt rõ 0/false/off/no;
// thiếu hoặc giá trị khác là bật (khi đã cấu hình SMTP).
func EmailsEnabled(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// NormalizeLang chỉ nhận en; mọi giá trị khác (kể cả thiếu) là vi.
func NormalizeLang(lang string) string {
	if strings.TrimSpace(lang) == "en" {
		return "en"
	}
	return "vi"
}

// send kiểm địa chỉ trước khi xếp hàng: địa chỉ không hợp lệ bị bỏ lặng lẽ,
// không chiếm chỗ hàng đợi và không sinh lỗi SMTP rác.
func (n *Notifier) send(kind, to string, build func() (*mail.Message, error)) {
	if !n.Enabled() || !mail.ValidAddress(to) {
		return
	}
	// Lỗi hàng đợi đầy (ErrQueueFull) cũng nuốt: thư là best-effort.
	_ = n.q.Enqueue(kind, func(context.Context) (*mail.Message, error) {
		return build()
	})
}

// cleanSubject bỏ mọi ký tự điều khiển và gộp khoảng trắng để tiêu đề không bao
// giờ chèn được header; giới hạn độ dài để không vi phạm RFC 5322.
func cleanSubject(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			r = ' '
		}
		if unicode.IsSpace(r) {
			if space {
				continue
			}
			r, space = ' ', true
		} else {
			space = false
		}
		b.WriteRune(r)
	}
	out := []rune(strings.TrimSpace(b.String()))
	if len(out) > 200 {
		out = out[:200]
	}
	return string(out)
}

func pick(lang, vi, en string) string {
	if lang == "en" {
		return en
	}
	return vi
}

func studioName(s string) string {
	if s = strings.TrimSpace(s); s != "" {
		return s
	}
	// Tên đệm khi studio chưa đặt thương hiệu; trùng tên gọi trong thư tài khoản.
	return "hfoto"
}

// formatVND: vi "105.000 đ", en "105,000 VND".
func formatVND(n int64, lang string) string {
	neg := n < 0
	if neg {
		n = -n
	}
	digits := strconv.FormatInt(n, 10)
	sep, suffix := ".", " đ"
	if lang == "en" {
		sep, suffix = ",", " VND"
	}
	var parts []string
	for len(digits) > 3 {
		parts = append([]string{digits[len(digits)-3:]}, parts...)
		digits = digits[:len(digits)-3]
	}
	parts = append([]string{digits}, parts...)
	if neg {
		return "-" + strings.Join(parts, sep) + suffix
	}
	return strings.Join(parts, sep) + suffix
}

func orderStatusLabel(status, lang string) string {
	switch status {
	case "confirmed":
		return pick(lang, "Đã xác nhận", "Confirmed")
	case "preparing":
		return pick(lang, "Đang chuẩn bị", "Preparing")
	case "delivered":
		return pick(lang, "Đã giao", "Delivered")
	case "cancelled":
		return pick(lang, "Đã huỷ", "Cancelled")
	}
	return pick(lang, "Chờ xác nhận", "Pending")
}

func bookingStatusLabel(status, lang string) string {
	switch status {
	case "confirmed":
		return pick(lang, "Đã xác nhận", "Confirmed")
	case "cancelled":
		return pick(lang, "Đã huỷ", "Cancelled")
	case "completed":
		return pick(lang, "Đã hoàn tất", "Completed")
	}
	return pick(lang, "Chờ xác nhận", "Pending")
}

func durationLabel(minutes int, lang string) string {
	if lang == "en" {
		return fmt.Sprintf("%d minutes", minutes)
	}
	return fmt.Sprintf("%d phút", minutes)
}

func desiredLabel(date string, clock string) string {
	if clock != "" {
		return date + " " + clock
	}
	return date
}
