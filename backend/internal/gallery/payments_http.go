package gallery

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxPaymentImportBodyBytes = 512 << 10

type paymentImportRequest struct {
	CSV   string `json:"csv"`
	Apply bool   `json:"apply"`
}

type paymentPayload struct {
	ID          string             `json:"id"`
	Source      PaymentSource      `json:"source"`
	ExternalID  string             `json:"externalId"`
	Amount      int64              `json:"amount"`
	Content     string             `json:"content"`
	OccurredAt  time.Time          `json:"occurredAt"`
	MatchStatus PaymentMatchStatus `json:"matchStatus"`
	OrderID     string             `json:"orderId,omitempty"`
	OrderCode   string             `json:"orderCode,omitempty"`
	MatchMethod string             `json:"matchMethod,omitempty"`
	MatchedAt   *time.Time         `json:"matchedAt,omitempty"`
	CreatedAt   time.Time          `json:"createdAt"`
}

func toPaymentPayload(p PaymentTransaction) paymentPayload {
	return paymentPayload{
		ID: p.ID, Source: p.Source, ExternalID: p.ExternalID, Amount: p.Amount, Content: p.Content,
		OccurredAt: p.OccurredAt, MatchStatus: p.MatchStatus, OrderID: p.OrderID, OrderCode: p.OrderCode,
		MatchMethod: p.MatchMethod, MatchedAt: p.MatchedAt, CreatedAt: p.CreatedAt,
	}
}

type paymentImportRowPayload struct {
	Line        int            `json:"line"`
	Status      PaymentOutcome `json:"status"`
	Reason      string         `json:"reason,omitempty"`
	ExternalID  string         `json:"externalId,omitempty"`
	Amount      int64          `json:"amount,omitempty"`
	OccurredAt  *time.Time     `json:"occurredAt,omitempty"`
	Content     string         `json:"content,omitempty"`
	OrderID     string         `json:"orderId,omitempty"`
	OrderCode   string         `json:"orderCode,omitempty"`
	OrderTotal  int64          `json:"orderTotal,omitempty"`
	PaymentID   string         `json:"paymentId,omitempty"`
	Message     string         `json:"message,omitempty"`
	WouldImport bool           `json:"wouldImport,omitempty"`
}

type paymentImportPayload struct {
	DryRun    bool                      `json:"dryRun"`
	Applied   bool                      `json:"applied"`
	Rows      []paymentImportRowPayload `json:"rows"`
	Total     int                       `json:"total"`
	Matched   int                       `json:"matched"`
	Underpaid int                       `json:"underpaid"`
	Ambiguous int                       `json:"ambiguous"`
	NotFound  int                       `json:"notFound"`
	Duplicate int                       `json:"duplicate"`
	Invalid   int                       `json:"invalid"`
	Imported  int                       `json:"imported"`
	Skipped   int                       `json:"skipped"`
}

func (h *Handler) listPayments(w http.ResponseWriter, r *http.Request, uid string) error {
	filter := PaymentFilter(strings.TrimSpace(r.URL.Query().Get("status")))
	if filter == "all" {
		filter = PaymentFilterAll
	}
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return fmt.Errorf("%w: limit phải là số nguyên không âm", ErrInvalid)
		}
		limit = n
	}
	list, err := h.d.Repo.PaymentTransactions(r.Context(), uid, filter, limit)
	if err != nil {
		return err
	}
	out := make([]paymentPayload, 0, len(list))
	for _, p := range list {
		out = append(out, toPaymentPayload(p))
	}
	respond(w, http.StatusOK, map[string]any{"payments": out})
	return nil
}

func (h *Handler) importPayments(w http.ResponseWriter, r *http.Request, uid string) error {
	var req paymentImportRequest
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			return fmt.Errorf("%w: cần Content-Type application/json", ErrInvalid)
		}
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxPaymentImportBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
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
	if strings.TrimSpace(req.CSV) == "" {
		return fmt.Errorf("%w: thiếu nội dung CSV", ErrInvalid)
	}
	parsed, err := ParsePaymentCSV([]byte(req.CSV))
	if err != nil {
		return err
	}
	res, err := h.d.Repo.ReconcilePayments(r.Context(), uid, PaymentSourceCSV, parsed.Rows, req.Apply, h.svc.clock())
	if err != nil {
		return err
	}
	rows := make([]PaymentResultRow, 0, len(res.Rows)+len(parsed.Errors))
	rows = append(rows, res.Rows...)
	for _, pe := range parsed.Errors {
		rows = append(rows, PaymentResultRow{Line: pe.Line, Status: PaymentOutcomeInvalid, Reason: pe.Reason, Message: pe.Message})
	}
	slices.SortStableFunc(rows, func(a, b PaymentResultRow) int { return cmp.Compare(a.Line, b.Line) })

	out := paymentImportPayload{DryRun: !req.Apply, Applied: req.Apply, Rows: make([]paymentImportRowPayload, 0, len(rows)), Imported: res.Imported}
	for _, row := range rows {
		out.Total++
		switch row.Status {
		case PaymentOutcomeMatched:
			out.Matched++
		case PaymentOutcomeUnderpaid:
			out.Underpaid++
		case PaymentOutcomeAmbiguous:
			out.Ambiguous++
		case PaymentOutcomeNotFound:
			out.NotFound++
		case PaymentOutcomeDuplicate:
			out.Duplicate++
			if !row.WouldImport {
				out.Skipped++
			}
		case PaymentOutcomeInvalid:
			out.Invalid++
		}
		out.Rows = append(out.Rows, paymentImportRowPayload{
			Line: row.Line, Status: row.Status, Reason: row.Reason, ExternalID: row.ExternalID,
			Amount: row.Amount, OccurredAt: row.OccurredAt, Content: row.Content,
			OrderID: row.OrderID, OrderCode: row.OrderCode, OrderTotal: row.OrderTotal,
			PaymentID: row.PaymentID, Message: row.Message, WouldImport: row.WouldImport,
		})
	}
	if req.Apply {
		h.auditPayment(r.Context(), "payment.import", "studio", uid)
		// Dòng trùng/nhập lại không có Inserted nên chỉ đơn vừa tự khớp mới nhận thư.
		h.notifyReconciledOrders(r.Context(), uid, res.Rows, true)
	}
	respond(w, http.StatusOK, out)
	return nil
}

func (h *Handler) matchPayment(w http.ResponseWriter, r *http.Request, uid string) error {
	var req struct {
		OrderID string `json:"orderId"`
	}
	if err := decode(w, r, &req); err != nil {
		return err
	}
	orderID := strings.TrimSpace(req.OrderID)
	if orderID == "" {
		return fmt.Errorf("%w: thiếu orderId", ErrInvalid)
	}
	paymentID := r.PathValue("paymentID")
	pay, order, err := h.d.Repo.MatchPaymentManual(r.Context(), uid, paymentID, orderID, h.svc.clock())
	if err != nil {
		return err
	}
	h.auditPayment(r.Context(), "payment.match", "payment", pay.ID)
	if h.svc.notify.Enabled() {
		h.svc.notify.OrderPaid(h.orderNotice(r.Context(), order), false)
	}
	respond(w, http.StatusOK, map[string]any{
		"payment": toPaymentPayload(pay), "order": toOwnerOrderPayload(order),
	})
	return nil
}

type awaitingOrderPayload struct {
	ID           string      `json:"id"`
	Code         string      `json:"code"`
	ShareID      string      `json:"shareId"`
	Total        int64       `json:"total"`
	Status       OrderStatus `json:"status"`
	Paid         bool        `json:"paid"`
	CustomerName string      `json:"customerName"`
	CreatedAt    time.Time   `json:"createdAt"`
}

func (h *Handler) pendingPaymentOrders(w http.ResponseWriter, r *http.Request, uid string) error {
	list, err := h.d.Repo.PhotoOrdersAwaitingPayment(r.Context(), uid, maxAwaitingPaymentList)
	if err != nil {
		return err
	}
	out := make([]awaitingOrderPayload, 0, len(list))
	for _, o := range list {
		out = append(out, awaitingOrderPayload{
			ID: o.ID, Code: o.Code, ShareID: o.ShareID, Total: o.Total, Status: o.Status,
			Paid: o.Paid, CustomerName: o.CustomerName, CreatedAt: o.CreatedAt,
		})
	}
	respond(w, http.StatusOK, map[string]any{"orders": out})
	return nil
}

func (h *Handler) auditPayment(ctx context.Context, action, targetKind, targetID string) {
	if h.d.RecordAudit == nil {
		return
	}
	actor, ok := h.d.UserID(ctx)
	if !ok {
		return
	}
	h.d.RecordAudit(ctx, actor, action, targetKind, targetID)
}
