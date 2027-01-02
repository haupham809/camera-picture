package gallery

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Webhook cổng thanh toán chung: nhận JSON giao dịch, xác thực HMAC-SHA256 bằng
// PAYMENT_WEBHOOK_KEY, idempotent theo mã giao dịch. Đây là adapter chung, chưa
// gắn nhà cung cấp cụ thể nào; thiếu khoá thì trả 501, không nhận bừa.

const (
	maxPaymentWebhookBodyBytes = 8 << 10
	maxPaymentWebhookPerWindow = 120
	paymentWebhookWindow       = 15 * time.Minute
	paymentWebhookHeader       = "X-Payment-Signature"
)

type paymentWebhookRequest struct {
	StudioID      string    `json:"studioId"`
	TransactionID string    `json:"transactionId"`
	Amount        int64     `json:"amount"`
	Content       string    `json:"content"`
	OccurredAt    time.Time `json:"occurredAt"`
}

type paymentWebhookResponse struct {
	Accepted  bool           `json:"accepted"`
	Duplicate bool           `json:"duplicate"`
	Status    PaymentOutcome `json:"status"`
	Reason    string         `json:"reason,omitempty"`
	PaymentID string         `json:"paymentId,omitempty"`
	OrderCode string         `json:"orderCode,omitempty"`
}

type webhookHit struct {
	start time.Time
	count int
}

// webhookLimiter đếm lượt theo khoá băm của địa chỉ trong RAM, có dọn lười.
type webhookLimiter struct {
	mu   sync.Mutex
	hits map[string]webhookHit
}

func (l *webhookLimiter) take(key string, now time.Time) (count int, reset time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string]webhookHit{}
	}
	h := l.hits[key]
	if h.start.IsZero() || !now.Before(h.start.Add(paymentWebhookWindow)) {
		h = webhookHit{start: now}
	}
	h.count++
	l.hits[key] = h
	if len(l.hits) > 1024 {
		for k, v := range l.hits {
			if !now.Before(v.start.Add(2 * paymentWebhookWindow)) {
				delete(l.hits, k)
			}
		}
	}
	return h.count, h.start.Add(paymentWebhookWindow)
}

func verifyPaymentSignature(key, body []byte, header string) bool {
	sig := strings.TrimSpace(header)
	sig = strings.TrimPrefix(sig, "sha256=")
	sig = strings.TrimPrefix(sig, "SHA256=")
	got, err := hex.DecodeString(sig)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

func (h *Handler) paymentWebhook(w http.ResponseWriter, r *http.Request) error {
	if len(h.d.WebhookKey) == 0 {
		return errPaymentWebhookOff
	}
	now := h.svc.clock()
	if n, reset := h.webhook.take(hitKey("payhook", "", h.d.ClientIP(r)), now); n > maxPaymentWebhookPerWindow {
		return rateError{retryAfter: reset.Sub(now)}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPaymentWebhookBodyBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return errPaymentTooLarge
		}
		return fmt.Errorf("%w: không đọc được dữ liệu webhook", ErrInvalid)
	}
	if !verifyPaymentSignature(h.d.WebhookKey, body, r.Header.Get(paymentWebhookHeader)) {
		return errInvalidSignature
	}
	var req paymentWebhookRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return fmt.Errorf("%w: JSON webhook không hợp lệ", ErrInvalid)
	}
	if dec.More() {
		return fmt.Errorf("%w: thừa dữ liệu sau JSON", ErrInvalid)
	}
	if !validID(req.StudioID) {
		return ErrNotFound
	}
	externalID, err := cleanPaymentExternalID(req.TransactionID)
	if err != nil || externalID == "" {
		return fmt.Errorf("%w: thiếu hoặc sai transactionId", ErrInvalid)
	}
	if !validPaymentAmount(req.Amount) {
		return fmt.Errorf("%w: amount phải là số nguyên VND dương", ErrInvalid)
	}
	content, err := cleanPaymentContent(req.Content)
	if err != nil {
		return err
	}
	if req.OccurredAt.IsZero() {
		return fmt.Errorf("%w: thiếu occurredAt", ErrInvalid)
	}
	row := PaymentRowInput{
		ExternalID: externalID, Amount: req.Amount, Content: content,
		OccurredAt: req.OccurredAt.UTC().Truncate(time.Microsecond),
	}
	res, err := h.d.Repo.ReconcilePayments(r.Context(), req.StudioID, PaymentSourceWebhook, []PaymentRowInput{row}, true, now)
	if err != nil {
		return err
	}
	if len(res.Rows) != 1 {
		return errors.New("webhook: kết quả đối soát không hợp lệ")
	}
	out := res.Rows[0]
	if out.Inserted && out.Status == PaymentOutcomeMatched {
		h.notifyReconciledOrders(r.Context(), req.StudioID, res.Rows, true)
	}
	duplicate := out.Status == PaymentOutcomeDuplicate
	status := http.StatusCreated
	if duplicate {
		status = http.StatusOK
	}
	respond(w, status, paymentWebhookResponse{
		Accepted: true, Duplicate: duplicate, Status: out.Status, Reason: out.Reason,
		PaymentID: out.PaymentID, OrderCode: out.OrderCode,
	})
	return nil
}
