package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

const (
	// Thân đơn hàng nhỏ: chỉ id ảnh, cỡ, số lượng và liên hệ khách.
	maxOrderBodyBytes = 32 << 10
	// Đơn tạo thử nhiều mã nếu mã đơn trùng ngẫu nhiên (cực hiếm).
	orderCodeAttempts = 5
)

var errOrderPrintOff = errors.New("máy chủ chưa nối đường dựng ảnh in cho gói lab")

// orderSettingsInput là thân PUT /v1/me/photo-orders.
type orderSettingsInput struct {
	Enabled         bool        `json:"enabled"`
	Sizes           []PrintSize `json:"sizes"`
	DigitalPrice    int64       `json:"digitalPrice"`
	BankBIN         string      `json:"bankBin"`
	BankAccount     string      `json:"bankAccount"`
	BankAccountName string      `json:"bankAccountName"`
	Message         string      `json:"message"`
}

func settingsToPayload(s OrderSettings) map[string]any {
	sizes := s.Sizes
	if sizes == nil {
		sizes = []PrintSize{}
	}
	out := map[string]any{
		"enabled": s.Enabled, "sizes": sizes, "digitalPrice": s.DigitalPrice,
		"bankBin": s.BankBIN, "bankAccount": s.BankAccount, "bankAccountName": s.BankAccountName,
		"message": s.Message,
	}
	if !s.UpdatedAt.IsZero() {
		out["updatedAt"] = s.UpdatedAt
	}
	return out
}

func (h *Handler) getOrderSettings(w http.ResponseWriter, r *http.Request, uid string) error {
	st, err := h.d.Repo.OrderSettings(r.Context(), uid)
	if errors.Is(err, ErrNotFound) {
		respond(w, http.StatusOK, settingsToPayload(OrderSettings{Sizes: []PrintSize{}}))
		return nil
	}
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, settingsToPayload(st))
	return nil
}

func (h *Handler) putOrderSettings(w http.ResponseWriter, r *http.Request, uid string) error {
	var in orderSettingsInput
	if err := decode(w, r, &in); err != nil {
		return err
	}
	st, err := ValidateOrderSettings(OrderSettings{
		Enabled: in.Enabled, Sizes: in.Sizes, DigitalPrice: in.DigitalPrice,
		BankBIN: in.BankBIN, BankAccount: in.BankAccount, BankAccountName: in.BankAccountName, Message: in.Message,
	})
	if err != nil {
		return err
	}
	st.UpdatedAt = h.svc.clock()
	if err := h.d.Repo.PutOrderSettings(r.Context(), uid, st); err != nil {
		return err
	}
	respond(w, http.StatusOK, settingsToPayload(st))
	return nil
}

// ---- phía khách ----

type orderSizePayload struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	WidthMM  int    `json:"widthMm"`
	HeightMM int    `json:"heightMm"`
	Price    int64  `json:"price"`
}

type orderBankPayload struct {
	BIN         string `json:"bin"`
	Account     string `json:"account"`
	AccountName string `json:"accountName"`
}

type guestOrderConfig struct {
	Sizes        []orderSizePayload `json:"sizes"`
	DigitalPrice int64              `json:"digitalPrice"`
	Bank         orderBankPayload   `json:"bank"`
	Message      string             `json:"message,omitempty"`
	Currency     string             `json:"currency"`
}

// ordersInfo thêm bảng giá + thông tin chuyển khoản vào /info khi link bật và
// studio đang mở nhận đơn; link tắt cờ thì không lộ gì.
func (h *Handler) ordersInfo(ctx context.Context, sh Share, out map[string]any) error {
	if !sh.Orders {
		return nil
	}
	st, err := h.d.Repo.OrderSettings(ctx, sh.OwnerID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Enabled {
		return nil
	}
	sizes := make([]orderSizePayload, 0, len(st.Sizes))
	for _, s := range st.Sizes {
		sizes = append(sizes, orderSizePayload(s))
	}
	out["orders"] = guestOrderConfig{
		Sizes: sizes, DigitalPrice: st.DigitalPrice,
		Bank:    orderBankPayload{BIN: st.BankBIN, Account: st.BankAccount, AccountName: st.BankAccountName},
		Message: st.Message, Currency: CurrencyVND,
	}
	return nil
}

type orderItemPayload struct {
	ImageID   string `json:"imageId"`
	Filename  string `json:"filename"`
	Kind      string `json:"kind"`
	SizeKey   string `json:"sizeKey,omitempty"`
	SizeLabel string `json:"sizeLabel,omitempty"`
	WidthMM   int    `json:"widthMm,omitempty"`
	HeightMM  int    `json:"heightMm,omitempty"`
	Quantity  int    `json:"quantity"`
	UnitPrice int64  `json:"unitPrice"`
	LineTotal int64  `json:"lineTotal"`
}

func toOrderItemPayloads(items []PhotoOrderItem) []orderItemPayload {
	out := make([]orderItemPayload, 0, len(items))
	for _, it := range items {
		out = append(out, orderItemPayload{
			ImageID: it.ImageID, Filename: it.Filename, Kind: it.Kind,
			SizeKey: it.SizeKey, SizeLabel: it.SizeLabel, WidthMM: it.WidthMM, HeightMM: it.HeightMM,
			Quantity: it.Quantity, UnitPrice: it.UnitPrice, LineTotal: it.LineTotal,
		})
	}
	return out
}

// guestItemPayloads ẩn tên file khi link tắt showFilenames, đúng như lưới ảnh.
func guestItemPayloads(items []PhotoOrderItem, showFilenames bool) []orderItemPayload {
	out := toOrderItemPayloads(items)
	if !showFilenames {
		for i := range out {
			out[i].Filename = ""
		}
	}
	return out
}

type orderHistoryPayload struct {
	Status OrderStatus `json:"status"`
	At     time.Time   `json:"at"`
}

func toOrderHistory(history []OrderHistoryEntry) []orderHistoryPayload {
	out := make([]orderHistoryPayload, 0, len(history))
	for _, e := range history {
		out = append(out, orderHistoryPayload{Status: e.Status, At: e.At})
	}
	return out
}

type orderPaymentPayload struct {
	Currency        string          `json:"currency"`
	BankBIN         string          `json:"bankBin"`
	BankAccount     string          `json:"bankAccount"`
	BankAccountName string          `json:"bankAccountName"`
	Amount          int64           `json:"amount"`
	Content         string          `json:"content"`
	VietQR          string          `json:"vietQr"`
	QR              orderQRSnapshot `json:"qr"`
	Message         string          `json:"message,omitempty"`
}

// guestOrderPayload là đơn khách thấy sau khi đặt hoặc tra theo mã: không lộ
// liên hệ (đã nhập ở tab này) hay dữ liệu nội bộ của studio.
type guestOrderPayload struct {
	Code      string                `json:"code"`
	Status    OrderStatus           `json:"status"`
	Paid      bool                  `json:"paid"`
	Total     int64                 `json:"total"`
	Currency  string                `json:"currency"`
	CreatedAt time.Time             `json:"createdAt"`
	UpdatedAt time.Time             `json:"updatedAt"`
	Items     []orderItemPayload    `json:"items"`
	History   []orderHistoryPayload `json:"history"`
}

func toGuestOrderPayload(o PhotoOrder, showFilenames bool) guestOrderPayload {
	return guestOrderPayload{
		Code: o.Code, Status: o.Status, Paid: o.Paid, Total: o.Total, Currency: CurrencyVND,
		CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt,
		Items: guestItemPayloads(o.Items, showFilenames), History: toOrderHistory(o.History),
	}
}

type orderCustomerPayload struct {
	Name  string `json:"name"`
	Phone string `json:"phone,omitempty"`
	Email string `json:"email,omitempty"`
	Note  string `json:"note,omitempty"`
}

type ownerOrderPayload struct {
	ID         string                `json:"id"`
	Code       string                `json:"code"`
	ShareID    string                `json:"shareId"`
	SessionID  string                `json:"sessionId"`
	Status     OrderStatus           `json:"status"`
	Paid       bool                  `json:"paid"`
	PaidAt     *time.Time            `json:"paidAt,omitempty"`
	PaidAmount *int64                `json:"paidAmount,omitempty"`
	Total      int64                 `json:"total"`
	Currency   string                `json:"currency"`
	Customer   orderCustomerPayload  `json:"customer"`
	Items      []orderItemPayload    `json:"items"`
	History    []orderHistoryPayload `json:"history"`
	CreatedAt  time.Time             `json:"createdAt"`
	UpdatedAt  time.Time             `json:"updatedAt"`
}

func toOwnerOrderPayload(o PhotoOrder) ownerOrderPayload {
	return ownerOrderPayload{
		ID: o.ID, Code: o.Code, ShareID: o.ShareID, SessionID: o.SessionID, Status: o.Status,
		Paid: o.Paid, PaidAt: o.PaidAt, PaidAmount: o.PaidAmount, Total: o.Total, Currency: CurrencyVND,
		Customer: orderCustomerPayload{Name: o.CustomerName, Phone: o.CustomerPhone, Email: o.CustomerEmail, Note: o.CustomerNote},
		Items:    toOrderItemPayloads(o.Items), History: toOrderHistory(o.History),
		CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt,
	}
}

func (h *Handler) orderPayment(ctx context.Context, ownerID string, o PhotoOrder) (orderPaymentPayload, error) {
	st, err := h.d.Repo.OrderSettings(ctx, ownerID)
	if err != nil {
		return orderPaymentPayload{}, err
	}
	payload, err := VietQRPayload(st, o.Total, o.Code)
	if err != nil {
		return orderPaymentPayload{}, err
	}
	qr, err := encodeVietQRSnapshot(payload)
	if err != nil {
		return orderPaymentPayload{}, err
	}
	return orderPaymentPayload{
		Currency: CurrencyVND, BankBIN: st.BankBIN, BankAccount: st.BankAccount, BankAccountName: st.BankAccountName,
		Amount: o.Total, Content: o.Code, VietQR: payload, QR: qr, Message: st.Message,
	}, nil
}

// decodeOrderBody giống decode nhưng thân đơn được lớn hơn 16KB một chút.
func decodeOrderBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			return fmt.Errorf("%w: cần Content-Type application/json", ErrInvalid)
		}
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOrderBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return fmt.Errorf("%w: dữ liệu quá lớn", ErrInvalid)
		}
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: thiếu nội dung", ErrInvalid)
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: thừa dữ liệu sau JSON", ErrInvalid)
	}
	return nil
}

func (s *service) activeOrderSettings(ctx context.Context, ownerID string) (OrderSettings, error) {
	st, err := s.repo.OrderSettings(ctx, ownerID)
	if errors.Is(err, ErrNotFound) {
		return OrderSettings{}, ErrOrdersClosed
	}
	if err != nil {
		return OrderSettings{}, err
	}
	if !st.Enabled {
		return OrderSettings{}, ErrOrdersClosed
	}
	return st, nil
}

func (s *service) orderLookup(ctx context.Context, sh Share) func(string) (Photo, error) {
	return func(imageID string) (Photo, error) { return s.repo.Photo(ctx, sh, imageID) }
}

func (s *service) quoteOrder(ctx context.Context, sh Share, items []OrderItemRequest) (OrderQuote, error) {
	if !sh.Orders {
		return OrderQuote{}, ErrNotFound
	}
	st, err := s.activeOrderSettings(ctx, sh.OwnerID)
	if err != nil {
		return OrderQuote{}, err
	}
	return priceOrder(st, items, s.orderLookup(ctx, sh))
}

// createOrder tính tiền từ bảng giá studio (không tin client), chụp ảnh/tên file
// vào dòng đơn và lưu trong cùng giao dịch với khoá link + idempotency key.
func (s *service) createOrder(ctx context.Context, sh Share, in OrderCreateInput, clientIP string) (PhotoOrder, bool, error) {
	if !sh.Orders {
		return PhotoOrder{}, false, ErrNotFound
	}
	st, err := s.activeOrderSettings(ctx, sh.OwnerID)
	if err != nil {
		return PhotoOrder{}, false, err
	}
	cust, err := cleanCustomer(in.Customer)
	if err != nil {
		return PhotoOrder{}, false, err
	}
	key := strings.TrimSpace(in.IdempotencyKey)
	if !orderIdemKeyRe.MatchString(key) {
		return PhotoOrder{}, false, fmt.Errorf("%w: thiếu hoặc sai khoá chống gửi trùng", ErrInvalid)
	}
	if err := s.limit(ctx, sh.ID, hitKey("ord", sh.ID, clientIP), maxOrdersClient); err != nil {
		return PhotoOrder{}, false, err
	}
	quote, err := priceOrder(st, in.Items, s.orderLookup(ctx, sh))
	if err != nil {
		return PhotoOrder{}, false, err
	}
	now := s.clock()
	for i := range quote.Items {
		quote.Items[i].ID = ids.New()
	}
	for attempt := 0; attempt < orderCodeAttempts; attempt++ {
		code, err := newOrderCode()
		if err != nil {
			return PhotoOrder{}, false, err
		}
		o := PhotoOrder{
			ID: ids.New(), Code: code, IdempotencyKey: key,
			CustomerName: cust.Name, CustomerPhone: cust.Phone, CustomerEmail: cust.Email, CustomerNote: cust.Note,
			Items: quote.Items, Total: quote.Total, Status: OrderPending,
			History:   []OrderHistoryEntry{{Status: OrderPending, At: now}},
			CreatedAt: now, UpdatedAt: now,
		}
		replayed, err := s.repo.CreatePhotoOrder(ctx, sh, &o, maxOrdersPerShare)
		if errors.Is(err, errOrderCodeClash) {
			continue
		}
		if err != nil {
			return PhotoOrder{}, false, err
		}
		return o, replayed, nil
	}
	return PhotoOrder{}, false, errors.New("không sinh được mã đơn không trùng")
}

func (h *Handler) quoteOrder(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	if !sh.Orders {
		return ErrNotFound
	}
	var req struct {
		Items []OrderItemRequest `json:"items"`
	}
	if err := decodeOrderBody(w, r, &req); err != nil {
		return err
	}
	if err := h.svc.limit(r.Context(), sh.ID, hitKey("oqt", sh.ID, h.d.ClientIP(r)), maxOrderQuotesClient); err != nil {
		return err
	}
	q, err := h.svc.quoteOrder(r.Context(), sh, req.Items)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, map[string]any{
		"items": guestItemPayloads(q.Items, sh.ShowFilenames), "total": q.Total, "currency": q.Currency,
	})
	return nil
}

func (h *Handler) createOrder(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	if !sh.Orders {
		return ErrNotFound
	}
	var in OrderCreateInput
	if err := decodeOrderBody(w, r, &in); err != nil {
		return err
	}
	o, replayed, err := h.svc.createOrder(r.Context(), sh, in, h.d.ClientIP(r))
	if err != nil {
		return err
	}
	pay, err := h.orderPayment(r.Context(), sh.OwnerID, o)
	if err != nil {
		return err
	}
	// Chỉ đơn vừa tạo mới gửi thư; gửi lại cùng khoá idempotency không nhân bản email.
	if !replayed && h.svc.notify.Enabled() {
		n := h.orderNotice(r.Context(), o)
		n.Lang = guestNotifyLang(r)
		h.svc.notify.OrderCreated(n)
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	respond(w, status, map[string]any{
		"order": toGuestOrderPayload(o, sh.ShowFilenames), "payment": pay, "customer": orderCustomerPayload{
			Name: o.CustomerName, Phone: o.CustomerPhone, Email: o.CustomerEmail, Note: o.CustomerNote,
		},
	})
	return nil
}

func (h *Handler) guestOrder(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	if !sh.Orders {
		return ErrNotFound
	}
	o, err := h.d.Repo.PhotoOrderByCode(r.Context(), sh, r.PathValue("code"))
	if err != nil {
		return err
	}
	out := map[string]any{"order": toGuestOrderPayload(o, sh.ShowFilenames)}
	if o.Status != OrderCancelled {
		pay, err := h.orderPayment(r.Context(), sh.OwnerID, o)
		if err != nil {
			return err
		}
		out["payment"] = pay
	}
	respond(w, http.StatusOK, out)
	return nil
}

// ---- phía chủ album ----

func (h *Handler) shareOrders(w http.ResponseWriter, r *http.Request, uid string) error {
	list, err := h.d.Repo.PhotoOrdersOfShare(r.Context(), uid, r.PathValue("shareID"))
	if err != nil {
		return err
	}
	out := make([]ownerOrderPayload, 0, len(list))
	for _, o := range list {
		out = append(out, toOwnerOrderPayload(o))
	}
	respond(w, http.StatusOK, map[string]any{"orders": out})
	return nil
}

func (h *Handler) sessionOrders(w http.ResponseWriter, r *http.Request, uid string) error {
	list, err := h.d.Repo.PhotoOrdersOfSession(r.Context(), uid, r.PathValue("sessionID"))
	if err != nil {
		return err
	}
	out := make([]ownerOrderPayload, 0, len(list))
	for _, o := range list {
		out = append(out, toOwnerOrderPayload(o))
	}
	respond(w, http.StatusOK, map[string]any{"orders": out})
	return nil
}

func (h *Handler) orderDetail(w http.ResponseWriter, r *http.Request, uid string) error {
	o, err := h.d.Repo.PhotoOrder(r.Context(), uid, r.PathValue("shareID"), r.PathValue("orderID"))
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toOwnerOrderPayload(o))
	return nil
}

func (h *Handler) setOrderStatus(w http.ResponseWriter, r *http.Request, uid string) error {
	var req struct {
		Status string `json:"status"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	to, ok := validOrderStatus(req.Status)
	if !ok {
		return fmt.Errorf("%w: trạng thái đơn không hợp lệ", ErrInvalid)
	}
	shareID, orderID := r.PathValue("shareID"), r.PathValue("orderID")
	before, err := h.d.Repo.PhotoOrder(r.Context(), uid, shareID, orderID)
	if err != nil {
		return err
	}
	at := h.svc.clock()
	o, err := h.d.Repo.SetPhotoOrderStatus(r.Context(), uid, shareID, orderID, to, at)
	if err != nil {
		return err
	}
	// Cùng trạng thái là idempotent: không gửi lại thư. UpdatedAt.Equal(at) loại
	// lượt thua khi hai request song song cùng đổi một trạng thái.
	if h.svc.notify.Enabled() && before.Status != o.Status && o.UpdatedAt.Equal(at) {
		h.svc.notify.OrderStatusChanged(h.orderNotice(r.Context(), o))
	}
	respond(w, http.StatusOK, toOwnerOrderPayload(o))
	return nil
}

func (h *Handler) setOrderPaid(w http.ResponseWriter, r *http.Request, uid string) error {
	var req struct {
		Paid *bool `json:"paid"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	if req.Paid == nil {
		return fmt.Errorf("%w: thiếu trường paid", ErrInvalid)
	}
	shareID, orderID := r.PathValue("shareID"), r.PathValue("orderID")
	before, err := h.d.Repo.PhotoOrder(r.Context(), uid, shareID, orderID)
	if err != nil {
		return err
	}
	at := h.svc.clock()
	o, err := h.d.Repo.SetPhotoOrderPaid(r.Context(), uid, shareID, orderID, *req.Paid, at)
	if err != nil {
		return err
	}
	// Chỉ báo khách khi vừa chuyển sang đã nhận tiền; bỏ xác nhận hoặc lặp lại thì im.
	if h.svc.notify.Enabled() && *req.Paid && !before.Paid && o.Paid && o.UpdatedAt.Equal(at) {
		h.svc.notify.OrderPaid(h.orderNotice(r.Context(), o), false)
	}
	respond(w, http.StatusOK, toOwnerOrderPayload(o))
	return nil
}
