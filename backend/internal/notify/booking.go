package notify

import (
	"fmt"
	"time"

	"github.com/hauph/camera/backend/internal/mail"
)

// Booking là dữ liệu một yêu cầu đặt lịch cần để dựng thư. Không chứa token link
// hay khoá nội bộ.
type Booking struct {
	Code               string
	StudioName         string
	CustomerName       string
	CustomerPhone      string
	CustomerEmail      string
	CustomerNote       string
	PackageName        string
	PackageDescription string
	DurationMinutes    int
	Price              int64
	Deposit            int64
	DesiredDate        time.Time
	DesiredTime        string
	Status             string
	DepositPaid        bool

	BankBIN         string
	BankAccount     string
	BankAccountName string
	Message         string
	VietQR          string

	// Lang là ngôn ngữ của thư gửi khách ("en" hoặc còn lại là vi). Thư studio luôn vi.
	Lang string
	// OwnerEmail là email chủ studio; rỗng hoặc không hợp lệ thì không gửi thư studio.
	OwnerEmail string
}

func (b Booking) when() string {
	return desiredLabel(b.DesiredDate.UTC().Format("2006-01-02"), b.DesiredTime)
}

func (b Booking) paymentDoc(lang string, title string) *paymentDoc {
	if b.Deposit <= 0 || b.BankBIN == "" || b.BankAccount == "" || b.VietQR == "" {
		return nil
	}
	p := &paymentDoc{Title: title, VietQR: b.VietQR}
	p.Rows = []kv{
		{pick(lang, "Ngân hàng (BIN)", "Bank (BIN)"), b.BankBIN},
		{pick(lang, "Số tài khoản", "Account number"), b.BankAccount},
		{pick(lang, "Chủ tài khoản", "Account holder"), b.BankAccountName},
		{pick(lang, "Số tiền cọc", "Deposit amount"), formatVND(b.Deposit, lang)},
		{pick(lang, "Nội dung chuyển khoản", "Transfer content"), b.Code},
	}
	if b.Message != "" {
		p.Rows = append(p.Rows, kv{pick(lang, "Lời nhắn của studio", "Message from the studio"), b.Message})
	}
	return p
}

func (b Booking) summaryRows(lang string) []kv {
	rows := []kv{
		{pick(lang, "Trạng thái", "Status"), bookingStatusLabel(b.Status, lang)},
		{pick(lang, "Gói dịch vụ", "Package"), b.PackageName},
		{pick(lang, "Thời lượng", "Duration"), durationLabel(b.DurationMinutes, lang)},
		{pick(lang, "Ngày giờ mong muốn", "Requested date and time"), b.when()},
		{pick(lang, "Giá gói", "Package price"), formatVND(b.Price, lang)},
	}
	if b.Deposit > 0 {
		rows = append(rows, kv{pick(lang, "Tiền cọc", "Deposit"), formatVND(b.Deposit, lang)})
	}
	return rows
}

func bookingLookupFooter(b Booking, lang string) string {
	return pick(lang,
		fmt.Sprintf("Đây là email tự động. Để xem trạng thái yêu cầu, hãy mở lại link đặt lịch studio đã gửi và nhập mã yêu cầu %s. "+
			"Studio sẽ liên hệ xác nhận lịch; ứng dụng không tự xác minh chuyển khoản và không hoàn tiền tự động.", b.Code),
		fmt.Sprintf("This is an automated email. To check your request status, reopen the booking link the studio sent you and enter request code %s. "+
			"The studio will contact you to confirm the session; the app does not verify bank transfers or issue automatic refunds.", b.Code))
}

func bookingCreatedCustomerDoc(b Booking) doc {
	lang := NormalizeLang(b.Lang)
	studio := studioName(b.StudioName)
	d := doc{Lang: lang}
	d.Title = pick(lang, "Đã nhận yêu cầu đặt lịch", "Booking request received")
	d.Subject = pick(lang,
		fmt.Sprintf("Đã nhận yêu cầu đặt lịch %s — %s", b.Code, studio),
		fmt.Sprintf("Booking request %s received — %s", b.Code, studio))
	d.Intro = []string{pick(lang,
		fmt.Sprintf("Xin chào %s, %s đã nhận yêu cầu đặt lịch của bạn. Đây chưa phải xác nhận lịch; studio sẽ liên hệ xác nhận.", b.CustomerName, studio),
		fmt.Sprintf("Hello %s, %s has received your booking request. This is not a confirmed session yet; the studio will contact you to confirm.", b.CustomerName, studio))}
	if b.Deposit > 0 {
		d.Intro = append(d.Intro, pick(lang,
			fmt.Sprintf("Yêu cầu được xác nhận sau khi studio kiểm tra và xác nhận tiền cọc %s.", formatVND(b.Deposit, lang)),
			fmt.Sprintf("Your request is confirmed after the studio checks and confirms the deposit of %s.", formatVND(b.Deposit, lang))))
	}
	d.Code = b.Code
	d.Rows = b.summaryRows(lang)
	if b.PackageDescription != "" {
		d.Rows = append(d.Rows, kv{pick(lang, "Mô tả gói", "Package description"), b.PackageDescription})
	}
	d.Payment = b.paymentDoc(lang, pick(lang, "Thông tin chuyển cọc", "Deposit transfer details"))
	if b.CustomerNote != "" {
		d.NoteLabel, d.Note = pick(lang, "Ghi chú của bạn", "Your note"), b.CustomerNote
	}
	d.Footer = bookingLookupFooter(b, lang)
	return d
}

func bookingCreatedStudioDoc(b Booking) doc {
	d := doc{Lang: "vi"}
	d.Title = fmt.Sprintf("Yêu cầu đặt lịch mới %s", b.Code)
	d.Subject = fmt.Sprintf("Yêu cầu đặt lịch mới %s — %s", b.Code, studioName(b.StudioName))
	d.Intro = []string{fmt.Sprintf("Khách %s vừa gửi yêu cầu đặt lịch.", b.CustomerName)}
	d.Code = b.Code
	d.Rows = b.summaryRows("vi")
	d.Rows = append(d.Rows,
		kv{"Tên khách", b.CustomerName},
	)
	if b.CustomerPhone != "" {
		d.Rows = append(d.Rows, kv{"Điện thoại", b.CustomerPhone})
	}
	if b.CustomerEmail != "" {
		d.Rows = append(d.Rows, kv{"Email", b.CustomerEmail})
	}
	if b.PackageDescription != "" {
		d.Rows = append(d.Rows, kv{"Mô tả gói", b.PackageDescription})
	}
	if b.CustomerNote != "" {
		d.NoteLabel, d.Note = "Ghi chú của khách", b.CustomerNote
	}
	d.Footer = "Email tự động báo yêu cầu đặt lịch mới. Xem chi tiết, xác nhận yêu cầu và cọc trong ứng dụng."
	return d
}

func bookingStatusCustomerDoc(b Booking) doc {
	lang := NormalizeLang(b.Lang)
	d := doc{Lang: lang}
	switch b.Status {
	case "confirmed":
		d.Title = pick(lang, "Yêu cầu đặt lịch đã được xác nhận", "Booking request confirmed")
		d.Subject = pick(lang, fmt.Sprintf("Yêu cầu đặt lịch %s đã được xác nhận", b.Code), fmt.Sprintf("Booking request %s confirmed", b.Code))
	case "cancelled":
		d.Title = pick(lang, "Yêu cầu đặt lịch đã bị huỷ", "Booking request cancelled")
		d.Subject = pick(lang, fmt.Sprintf("Yêu cầu đặt lịch %s đã bị huỷ", b.Code), fmt.Sprintf("Booking request %s cancelled", b.Code))
	case "completed":
		d.Title = pick(lang, "Yêu cầu đặt lịch đã hoàn tất", "Booking request completed")
		d.Subject = pick(lang, fmt.Sprintf("Yêu cầu đặt lịch %s đã hoàn tất", b.Code), fmt.Sprintf("Booking request %s completed", b.Code))
	default:
		d.Title = pick(lang, "Cập nhật yêu cầu đặt lịch", "Booking request update")
		d.Subject = pick(lang, fmt.Sprintf("Cập nhật yêu cầu đặt lịch %s", b.Code), fmt.Sprintf("Booking request %s update", b.Code))
	}
	d.Intro = []string{pick(lang,
		fmt.Sprintf("Xin chào %s, trạng thái yêu cầu đặt lịch %s vừa được cập nhật.", b.CustomerName, b.Code),
		fmt.Sprintf("Hello %s, the status of booking request %s has just been updated.", b.CustomerName, b.Code))}
	d.Code = b.Code
	d.Rows = b.summaryRows(lang)
	depositText := pick(lang, "Chưa xác nhận cọc", "Deposit not confirmed")
	if b.DepositPaid {
		depositText = pick(lang, "Đã nhận cọc", "Deposit received")
	}
	d.Rows = append(d.Rows, kv{pick(lang, "Tình trạng cọc", "Deposit status"), depositText})
	if b.Deposit > 0 && !b.DepositPaid && b.Status != "cancelled" {
		d.Payment = b.paymentDoc(lang, pick(lang, "Thông tin chuyển cọc", "Deposit transfer details"))
	}
	d.Footer = bookingLookupFooter(b, lang)
	return d
}

func bookingDepositCustomerDoc(b Booking) doc {
	lang := NormalizeLang(b.Lang)
	d := doc{Lang: lang}
	d.Title = pick(lang, "Đã nhận tiền cọc", "Deposit received")
	d.Subject = pick(lang, fmt.Sprintf("Đã nhận tiền cọc yêu cầu %s", b.Code), fmt.Sprintf("Deposit received for booking request %s", b.Code))
	d.Intro = []string{pick(lang,
		fmt.Sprintf("Xin chào %s, studio đã xác nhận nhận tiền cọc %s cho yêu cầu %s.", b.CustomerName, formatVND(b.Deposit, lang), b.Code),
		fmt.Sprintf("Hello %s, the studio has confirmed receipt of the %s deposit for request %s.", b.CustomerName, formatVND(b.Deposit, lang), b.Code))}
	d.Code = b.Code
	d.Rows = []kv{
		{pick(lang, "Trạng thái", "Status"), bookingStatusLabel(b.Status, lang)},
		{pick(lang, "Gói dịch vụ", "Package"), b.PackageName},
		{pick(lang, "Ngày giờ mong muốn", "Requested date and time"), b.when()},
		{pick(lang, "Tiền cọc", "Deposit"), formatVND(b.Deposit, lang)},
	}
	if b.PackageDescription != "" {
		d.Rows = append(d.Rows, kv{pick(lang, "Mô tả gói", "Package description"), b.PackageDescription})
	}
	d.Footer = bookingLookupFooter(b, lang)
	return d
}

// BookingCreated gửi thư xác nhận cho khách (nếu có email hợp lệ) và báo yêu
// cầu mới cho chủ studio. Gọi đúng một lần khi yêu cầu vừa được tạo.
func (n *Notifier) BookingCreated(b Booking) {
	if !n.Enabled() {
		return
	}
	if mail.ValidAddress(b.CustomerEmail) {
		n.send("booking-created-customer", b.CustomerEmail, func() (*mail.Message, error) {
			return bookingCreatedCustomerDoc(b).message(b.CustomerEmail)
		})
	}
	n.send("booking-created-studio", b.OwnerEmail, func() (*mail.Message, error) {
		return bookingCreatedStudioDoc(b).message(b.OwnerEmail)
	})
}

// BookingStatusChanged gửi thư trạng thái mới cho khách. Chỉ gọi khi trạng thái
// thực sự đổi.
func (n *Notifier) BookingStatusChanged(b Booking) {
	if !n.Enabled() || !mail.ValidAddress(b.CustomerEmail) {
		return
	}
	n.send("booking-status-customer", b.CustomerEmail, func() (*mail.Message, error) {
		return bookingStatusCustomerDoc(b).message(b.CustomerEmail)
	})
}

// BookingDepositPaid báo khách studio đã xác nhận nhận tiền cọc.
func (n *Notifier) BookingDepositPaid(b Booking) {
	if !n.Enabled() || !mail.ValidAddress(b.CustomerEmail) {
		return
	}
	n.send("booking-deposit-customer", b.CustomerEmail, func() (*mail.Message, error) {
		return bookingDepositCustomerDoc(b).message(b.CustomerEmail)
	})
}
