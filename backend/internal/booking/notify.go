package booking

import (
	"context"
	"net/http"

	"github.com/hauph/camera/backend/internal/notify"
	"github.com/hauph/camera/backend/internal/vietqr"
)

// guestNotifyLang đọc ?lang= của trang đặt lịch; thiếu hoặc giá trị lạ thì tiếng Việt.
func guestNotifyLang(r *http.Request) string {
	return notify.NormalizeLang(r.URL.Query().Get("lang"))
}

// bookingNotice gom dữ liệu một yêu cầu thành thư: thông tin ngân hàng, VietQR
// tiền cọc (dạng chữ, không kèm ma trận) và email chủ studio. Lỗi đọc cấu hình bị
// bỏ qua để thư vẫn đi với phần còn lại — thư không được làm hỏng thao tác đặt lịch.
func (h *Handler) bookingNotice(ctx context.Context, r BookingRequest) notify.Booking {
	n := notify.Booking{
		Code: r.Code, CustomerName: r.CustomerName, CustomerPhone: r.CustomerPhone,
		CustomerEmail: r.CustomerEmail, CustomerNote: r.CustomerNote,
		PackageName: r.PackageName, PackageDescription: r.PackageDescription,
		DurationMinutes: r.DurationMinutes, Price: r.Price, Deposit: r.Deposit,
		DesiredDate: r.DesiredDate, DesiredTime: r.DesiredTime,
		Status: string(r.Status), DepositPaid: r.DepositPaid,
	}
	if st, err := h.d.Repo.Settings(ctx, r.OwnerID); err == nil {
		n.BankBIN, n.BankAccount, n.BankAccountName, n.Message = st.BankBIN, st.BankAccount, st.BankAccountName, st.Message
		if r.Deposit > 0 && st.Complete() {
			if payload, err := vietqr.BuildPayload(st.BankBIN, st.BankAccount, st.BankAccountName, r.Deposit, r.Code); err == nil {
				n.VietQR = payload
			}
		}
	}
	if h.d.OwnerEmail != nil {
		n.OwnerEmail = h.d.OwnerEmail(ctx, r.OwnerID)
	}
	return n
}
