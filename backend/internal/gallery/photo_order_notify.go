package gallery

import (
	"context"
	"net/http"

	"github.com/hauph/camera/backend/internal/notify"
)

// guestNotifyLang đọc ?lang= của trang khách; thiếu hoặc giá trị lạ thì tiếng Việt.
func guestNotifyLang(r *http.Request) string {
	return notify.NormalizeLang(r.URL.Query().Get("lang"))
}

// orderNotice gom dữ liệu một đơn thành thư: thông tin chuyển khoản công khai,
// tên studio nếu có, email chủ studio. Lỗi đọc cấu hình/thương hiệu bị bỏ qua để
// thư vẫn đi với phần còn lại — thư không được làm hỏng thao tác đơn.
func (h *Handler) orderNotice(ctx context.Context, o PhotoOrder) notify.Order {
	n := notify.Order{
		Code: o.Code, CustomerName: o.CustomerName, CustomerPhone: o.CustomerPhone,
		CustomerEmail: o.CustomerEmail, CustomerNote: o.CustomerNote,
		Total: o.Total, Status: string(o.Status), Paid: o.Paid, PaidAmount: o.PaidAmount,
	}
	if st, err := h.d.Repo.OrderSettings(ctx, o.OwnerID); err == nil {
		n.BankBIN, n.BankAccount, n.BankAccountName, n.Message = st.BankBIN, st.BankAccount, st.BankAccountName, st.Message
		if payload, err := VietQRPayload(st, o.Total, o.Code); err == nil {
			n.VietQR = payload
		}
	}
	if b, err := h.d.Repo.AlbumBranding(ctx, o.OwnerID); err == nil {
		n.StudioName = b.StudioName
	}
	if n.OwnerEmail == "" && h.d.OwnerEmail != nil {
		n.OwnerEmail = h.d.OwnerEmail(ctx, o.OwnerID)
	}
	for _, it := range o.Items {
		n.Items = append(n.Items, notify.OrderLine{
			Kind: it.Kind, Filename: it.Filename, SizeKey: it.SizeKey, SizeLabel: it.SizeLabel,
			Quantity: it.Quantity, UnitPrice: it.UnitPrice, LineTotal: it.LineTotal,
		})
	}
	return n
}

// notifyReconciledOrders báo khách (và chủ studio) những đơn vừa được đối soát
// đánh dấu nhận tiền trong lượt này. Dòng trùng không có Inserted nên không gửi lại.
func (h *Handler) notifyReconciledOrders(ctx context.Context, ownerID string, rows []PaymentResultRow, studioToo bool) {
	if !h.svc.notify.Enabled() {
		return
	}
	for _, row := range rows {
		if !row.Inserted || row.Status != PaymentOutcomeMatched || row.OrderID == "" || row.ShareID == "" {
			continue
		}
		o, err := h.d.Repo.PhotoOrder(ctx, ownerID, row.ShareID, row.OrderID)
		if err != nil {
			continue
		}
		h.svc.notify.OrderPaid(h.orderNotice(ctx, o), studioToo)
	}
}
