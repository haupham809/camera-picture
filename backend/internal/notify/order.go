package notify

import (
	"fmt"

	"github.com/hauph/camera/backend/internal/mail"
)

// OrderLine là một dòng đơn đã chụp lại (snapshot), cùng trường với photo_order_items.
type OrderLine struct {
	Kind      string // "print" | "digital"
	Filename  string
	SizeKey   string
	SizeLabel string
	Quantity  int
	UnitPrice int64
	LineTotal int64
}

// Order là dữ liệu một đơn ảnh cần để dựng thư. Không chứa token link hay khoá
// nội bộ: thư chỉ nêu mã đơn, nội dung đơn và thông tin chuyển khoản công khai.
type Order struct {
	Code          string
	StudioName    string
	CustomerName  string
	CustomerPhone string
	CustomerEmail string
	CustomerNote  string
	Items         []OrderLine
	Total         int64
	Status        string
	Paid          bool
	PaidAmount    *int64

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

func (o Order) itemLabel(it OrderLine, lang string, withFilename bool) string {
	name := ""
	if withFilename && it.Filename != "" {
		name = " — " + it.Filename
	}
	money := formatVND(it.LineTotal, lang)
	if it.Kind == "digital" {
		return pick(lang,
			fmt.Sprintf("Bản số (số lượng %d)%s: %s", it.Quantity, name, money),
			fmt.Sprintf("Digital copy (qty %d)%s: %s", it.Quantity, name, money))
	}
	label := it.SizeLabel
	if label == "" {
		label = it.SizeKey
	}
	return pick(lang,
		fmt.Sprintf("In %s × %d%s: %s", label, it.Quantity, name, money),
		fmt.Sprintf("Print %s × %d%s: %s", label, it.Quantity, name, money))
}

func (o Order) paymentDoc(lang string, title string) *paymentDoc {
	if o.Total <= 0 || o.BankBIN == "" || o.BankAccount == "" || o.VietQR == "" {
		return nil
	}
	p := &paymentDoc{Title: title, VietQR: o.VietQR}
	p.Rows = []kv{
		{pick(lang, "Ngân hàng (BIN)", "Bank (BIN)"), o.BankBIN},
		{pick(lang, "Số tài khoản", "Account number"), o.BankAccount},
		{pick(lang, "Chủ tài khoản", "Account holder"), o.BankAccountName},
		{pick(lang, "Số tiền", "Amount"), formatVND(o.Total, lang)},
		{pick(lang, "Nội dung chuyển khoản", "Transfer content"), o.Code},
	}
	if o.Message != "" {
		p.Rows = append(p.Rows, kv{pick(lang, "Lời nhắn của studio", "Message from the studio"), o.Message})
	}
	return p
}

func (o Order) items(lang string, withFilename bool) []string {
	out := make([]string, 0, len(o.Items))
	for _, it := range o.Items {
		out = append(out, o.itemLabel(it, lang, withFilename))
	}
	return out
}

func orderLookupFooter(o Order, lang string) string {
	return pick(lang,
		fmt.Sprintf("Đây là email tự động. Để xem trạng thái đơn, hãy mở lại link album studio đã gửi và nhập mã đơn %s. "+
			"Studio tự xác nhận khi nhận được tiền; ứng dụng không tự xác minh chuyển khoản và không hoàn tiền tự động.", o.Code),
		fmt.Sprintf("This is an automated email. To check your order status, reopen the album link the studio sent you and enter order code %s. "+
			"The studio confirms payments manually; the app does not verify bank transfers or issue automatic refunds.", o.Code))
}

func orderCreatedCustomerDoc(o Order) doc {
	lang := NormalizeLang(o.Lang)
	studio := studioName(o.StudioName)
	d := doc{Lang: lang}
	d.Title = pick(lang, "Đơn ảnh của bạn đã được ghi nhận", "Your photo order has been received")
	d.Subject = pick(lang,
		fmt.Sprintf("Xác nhận đơn ảnh %s — %s", o.Code, studio),
		fmt.Sprintf("Photo order %s confirmation — %s", o.Code, studio))
	d.Intro = []string{pick(lang,
		fmt.Sprintf("Xin chào %s, %s đã nhận đơn ảnh của bạn. Đây chưa phải xác nhận thanh toán; studio sẽ kiểm tra và xác nhận khi nhận được tiền.", o.CustomerName, studio),
		fmt.Sprintf("Hello %s, %s has received your photo order. This is not a payment confirmation; the studio will check and confirm once payment arrives.", o.CustomerName, studio))}
	d.Code = o.Code
	d.Rows = []kv{
		{pick(lang, "Trạng thái", "Status"), orderStatusLabel(o.Status, lang)},
		{pick(lang, "Tổng tiền", "Total"), formatVND(o.Total, lang)},
	}
	if len(o.Items) > 0 {
		d.ItemsTitle = pick(lang, "Chi tiết đơn", "Order details")
		d.Items = o.items(lang, false)
	}
	d.Payment = o.paymentDoc(lang, pick(lang, "Thông tin chuyển khoản", "Bank transfer details"))
	if o.CustomerNote != "" {
		d.NoteLabel, d.Note = pick(lang, "Ghi chú của bạn", "Your note"), o.CustomerNote
	}
	d.Footer = orderLookupFooter(o, lang)
	return d
}

func orderCreatedStudioDoc(o Order) doc {
	d := doc{Lang: "vi"}
	d.Title = fmt.Sprintf("Đơn ảnh mới %s", o.Code)
	d.Subject = fmt.Sprintf("Đơn ảnh mới %s — %s", o.Code, studioName(o.StudioName))
	d.Intro = []string{fmt.Sprintf("Khách %s vừa đặt đơn trên link album.", o.CustomerName)}
	d.Code = o.Code
	d.Rows = []kv{
		{"Trạng thái", orderStatusLabel(o.Status, "vi")},
		{"Tổng tiền", formatVND(o.Total, "vi")},
		{"Tên khách", o.CustomerName},
	}
	if o.CustomerPhone != "" {
		d.Rows = append(d.Rows, kv{"Điện thoại", o.CustomerPhone})
	}
	if o.CustomerEmail != "" {
		d.Rows = append(d.Rows, kv{"Email", o.CustomerEmail})
	}
	if len(o.Items) > 0 {
		d.ItemsTitle = "Chi tiết đơn"
		d.Items = o.items("vi", true)
	}
	if o.CustomerNote != "" {
		d.NoteLabel, d.Note = "Ghi chú của khách", o.CustomerNote
	}
	d.Footer = "Email tự động báo đơn ảnh mới. Xem chi tiết, xác nhận thanh toán và xử lý đơn trong ứng dụng."
	return d
}

func orderStatusCustomerDoc(o Order) doc {
	lang := NormalizeLang(o.Lang)
	d := doc{Lang: lang}
	switch o.Status {
	case "confirmed":
		d.Title = pick(lang, "Đơn ảnh đã được xác nhận", "Order confirmed")
		d.Subject = pick(lang, fmt.Sprintf("Đơn ảnh %s đã được xác nhận", o.Code), fmt.Sprintf("Order %s confirmed", o.Code))
	case "preparing":
		d.Title = pick(lang, "Đơn ảnh đang được chuẩn bị", "Order is being prepared")
		d.Subject = pick(lang, fmt.Sprintf("Đơn ảnh %s đang được chuẩn bị", o.Code), fmt.Sprintf("Order %s is being prepared", o.Code))
	case "delivered":
		d.Title = pick(lang, "Đơn ảnh đã giao", "Order delivered")
		d.Subject = pick(lang, fmt.Sprintf("Đơn ảnh %s đã giao", o.Code), fmt.Sprintf("Order %s delivered", o.Code))
	case "cancelled":
		d.Title = pick(lang, "Đơn ảnh đã bị huỷ", "Order cancelled")
		d.Subject = pick(lang, fmt.Sprintf("Đơn ảnh %s đã bị huỷ", o.Code), fmt.Sprintf("Order %s cancelled", o.Code))
	default:
		d.Title = pick(lang, "Cập nhật đơn ảnh", "Order update")
		d.Subject = pick(lang, fmt.Sprintf("Cập nhật đơn ảnh %s", o.Code), fmt.Sprintf("Order %s update", o.Code))
	}
	d.Intro = []string{pick(lang,
		fmt.Sprintf("Xin chào %s, trạng thái đơn %s vừa được cập nhật.", o.CustomerName, o.Code),
		fmt.Sprintf("Hello %s, the status of order %s has just been updated.", o.CustomerName, o.Code))}
	d.Code = o.Code
	paidText := pick(lang, "Chưa xác nhận thanh toán", "Payment not confirmed")
	if o.Paid {
		paidText = pick(lang, "Đã nhận thanh toán", "Payment received")
	}
	d.Rows = []kv{
		{pick(lang, "Trạng thái", "Status"), orderStatusLabel(o.Status, lang)},
		{pick(lang, "Tổng tiền", "Total"), formatVND(o.Total, lang)},
		{pick(lang, "Thanh toán", "Payment"), paidText},
	}
	if len(o.Items) > 0 {
		d.ItemsTitle = pick(lang, "Chi tiết đơn", "Order details")
		d.Items = o.items(lang, false)
	}
	if !o.Paid && o.Status != "cancelled" {
		d.Payment = o.paymentDoc(lang, pick(lang, "Thông tin chuyển khoản", "Bank transfer details"))
	}
	d.Footer = orderLookupFooter(o, lang)
	return d
}

func orderPaidCustomerDoc(o Order) doc {
	lang := NormalizeLang(o.Lang)
	received := o.Total
	if o.PaidAmount != nil {
		received = *o.PaidAmount
	}
	d := doc{Lang: lang}
	d.Title = pick(lang, "Đã nhận thanh toán đơn ảnh", "Payment received for your order")
	d.Subject = pick(lang, fmt.Sprintf("Đã nhận thanh toán đơn %s", o.Code), fmt.Sprintf("Payment received for order %s", o.Code))
	d.Intro = []string{pick(lang,
		fmt.Sprintf("Xin chào %s, studio đã xác nhận nhận được thanh toán cho đơn %s.", o.CustomerName, o.Code),
		fmt.Sprintf("Hello %s, the studio has confirmed payment for order %s.", o.CustomerName, o.Code))}
	d.Code = o.Code
	d.Rows = []kv{
		{pick(lang, "Trạng thái", "Status"), orderStatusLabel(o.Status, lang)},
		{pick(lang, "Đã nhận", "Received"), formatVND(received, lang)},
		{pick(lang, "Tổng đơn", "Order total"), formatVND(o.Total, lang)},
	}
	if len(o.Items) > 0 {
		d.ItemsTitle = pick(lang, "Chi tiết đơn", "Order details")
		d.Items = o.items(lang, false)
	}
	d.Footer = orderLookupFooter(o, lang)
	return d
}

func orderPaidStudioDoc(o Order) doc {
	received := o.Total
	if o.PaidAmount != nil {
		received = *o.PaidAmount
	}
	d := doc{Lang: "vi"}
	d.Title = fmt.Sprintf("Đã tự động xác nhận thanh toán đơn %s", o.Code)
	d.Subject = fmt.Sprintf("Đã xác nhận thanh toán đơn %s từ đối soát", o.Code)
	d.Intro = []string{fmt.Sprintf("Hệ thống vừa đối soát và đánh dấu đơn %s đã nhận tiền. Đơn đang chờ được chuyển sang đã xác nhận.", o.Code)}
	d.Code = o.Code
	d.Rows = []kv{
		{"Trạng thái", orderStatusLabel(o.Status, "vi")},
		{"Đã nhận", formatVND(received, "vi")},
		{"Tổng đơn", formatVND(o.Total, "vi")},
		{"Khách", o.CustomerName},
	}
	d.Footer = "Email tự động từ đối soát chuyển khoản. Kiểm tra lại giao dịch trong ứng dụng trước khi giao ảnh."
	return d
}

// OrderCreated gửi thư xác nhận cho khách (nếu có email hợp lệ) và báo đơn mới
// cho chủ studio. Gọi đúng một lần khi đơn vừa được tạo, không gọi khi replay.
func (n *Notifier) OrderCreated(o Order) {
	if !n.Enabled() {
		return
	}
	if mail.ValidAddress(o.CustomerEmail) {
		n.send("order-created-customer", o.CustomerEmail, func() (*mail.Message, error) {
			return orderCreatedCustomerDoc(o).message(o.CustomerEmail)
		})
	}
	n.send("order-created-studio", o.OwnerEmail, func() (*mail.Message, error) {
		return orderCreatedStudioDoc(o).message(o.OwnerEmail)
	})
}

// OrderStatusChanged gửi thư trạng thái mới cho khách. Chỉ gọi khi trạng thái
// thực sự đổi; cùng trạng thái lặp lại không gửi gì.
func (n *Notifier) OrderStatusChanged(o Order) {
	if !n.Enabled() || !mail.ValidAddress(o.CustomerEmail) {
		return
	}
	n.send("order-status-customer", o.CustomerEmail, func() (*mail.Message, error) {
		return orderStatusCustomerDoc(o).message(o.CustomerEmail)
	})
}

// OrderPaid báo khách đã nhận thanh toán. studioToo dùng khi tiền được xác nhận
// tự động (đối soát CSV/webhook) để chủ studio cũng có thư.
func (n *Notifier) OrderPaid(o Order, studioToo bool) {
	if !n.Enabled() {
		return
	}
	if mail.ValidAddress(o.CustomerEmail) {
		n.send("order-paid-customer", o.CustomerEmail, func() (*mail.Message, error) {
			return orderPaidCustomerDoc(o).message(o.CustomerEmail)
		})
	}
	if studioToo {
		n.send("order-paid-studio", o.OwnerEmail, func() (*mail.Message, error) {
			return orderPaidStudioDoc(o).message(o.OwnerEmail)
		})
	}
}
