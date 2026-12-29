package gallery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type receiptSummary struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	ConfirmedAt time.Time `json:"confirmedAt"`
	Count       int       `json:"count"`
}

func toReceiptSummary(s *ReceiptSummary) *receiptSummary {
	if s == nil {
		return nil
	}
	return &receiptSummary{ID: s.ID, Name: s.Name, ConfirmedAt: s.ConfirmedAt, Count: s.Count}
}

type guestReceiptPayload struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Note        string    `json:"note,omitempty"`
	ConfirmedAt time.Time `json:"confirmedAt"`
	Count       int       `json:"count"`
	Code        string    `json:"code"`
}

type receiptPhotoPayload struct {
	ImageID  string `json:"imageId"`
	Filename string `json:"filename"`
}

type receiptPayload struct {
	ID                 string                `json:"id"`
	ShareID            string                `json:"shareId"`
	Name               string                `json:"name"`
	Note               string                `json:"note,omitempty"`
	ConfirmedAt        time.Time             `json:"confirmedAt"`
	ReopenedAt         *time.Time            `json:"reopenedAt,omitempty"`
	Count              int                   `json:"count"`
	Photos             []receiptPhotoPayload `json:"photos"`
	SignaturePngBase64 string                `json:"signaturePngBase64"`
	Code               string                `json:"code"`
	Verified           bool                  `json:"verified"`
}

func toReceiptPayload(rc Receipt) receiptPayload {
	photos := make([]receiptPhotoPayload, 0, len(rc.Photos))
	for _, p := range rc.Photos {
		photos = append(photos, receiptPhotoPayload{ImageID: p.ImageID, Filename: p.Filename})
	}
	return receiptPayload{
		ID: rc.ID, ShareID: rc.ShareID, Name: rc.Name, Note: rc.Note,
		ConfirmedAt: rc.ConfirmedAt, ReopenedAt: rc.ReopenedAt, Count: rc.Count,
		Photos:             photos,
		SignaturePngBase64: base64.StdEncoding.EncodeToString(rc.SignaturePNG),
		Code:               rc.Code, Verified: rc.Verified,
	}
}

func (h *Handler) decorateReceipt(rc *Receipt) {
	rc.Code = ReceiptCode(rc.ID, rc.Signature)
	rc.Verified = VerifyReceipt(rc, h.svc.receiptKeys())
}

// receiptInfo thêm trạng thái biên nhận vào /info; link không bật giữ nguyên như cũ.
func (h *Handler) receiptInfo(ctx context.Context, sh Share, out map[string]any) error {
	if !sh.Receipt {
		return nil
	}
	out["receipt"] = true
	rc, err := h.d.Repo.CurrentReceipt(ctx, sh.OwnerID, sh.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	h.decorateReceipt(&rc)
	out["receiptConfirmed"] = guestReceiptPayload{
		ID: rc.ID, Name: rc.Name, ConfirmedAt: rc.ConfirmedAt, Count: rc.Count, Code: rc.Code,
	}
	return nil
}

// decodeReceiptBody: chữ ký là ảnh PNG base64 nên body lớn hơn 16KB của các route khác.
func decodeReceiptBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			return fmt.Errorf("%w: cần Content-Type application/json", ErrInvalid)
		}
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxReceiptBodyBytes))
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

func (h *Handler) confirmReceipt(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	if !sh.Receipt {
		return ErrNotFound
	}
	if !h.svc.hasReceiptKey() {
		return errReceiptKeyMiss
	}
	var req struct {
		Name               string `json:"name"`
		Note               string `json:"note"`
		SignaturePngBase64 string `json:"signaturePngBase64"`
	}
	if err := decodeReceiptBody(w, r, &req); err != nil {
		return err
	}
	rc, err := h.svc.confirmReceipt(r.Context(), sh, req.Name, req.Note, req.SignaturePngBase64, h.d.ClientIP(r))
	if err != nil {
		return err
	}
	respond(w, http.StatusCreated, guestReceiptPayload{
		ID: rc.ID, Name: rc.Name, Note: rc.Note, ConfirmedAt: rc.ConfirmedAt, Count: rc.Count, Code: rc.Code,
	})
	return nil
}

func (h *Handler) receipts(w http.ResponseWriter, r *http.Request, uid string) error {
	if !h.svc.hasReceiptKey() {
		return errReceiptKeyMiss
	}
	list, err := h.d.Repo.Receipts(r.Context(), uid, r.PathValue("shareID"))
	if err != nil {
		return err
	}
	out := make([]receiptPayload, 0, len(list))
	for _, rc := range list {
		h.decorateReceipt(&rc)
		out = append(out, toReceiptPayload(rc))
	}
	respond(w, http.StatusOK, map[string]any{"receipts": out})
	return nil
}

func (h *Handler) reopenReceipt(w http.ResponseWriter, r *http.Request, uid string) error {
	if err := h.d.Repo.ReopenReceipt(r.Context(), uid, r.PathValue("shareID"), r.PathValue("receiptID"), h.svc.clock()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// receiptBranding đọc thương hiệu hiện tại của studio để dựng PDF. Thiếu thương
// hiệu vẫn ra PDF với giao diện mặc định.
func (h *Handler) receiptBranding(ctx context.Context, ownerID string) (AlbumBranding, []byte, error) {
	b, err := h.d.Repo.AlbumBranding(ctx, ownerID)
	if errors.Is(err, ErrNotFound) {
		b = defaultBranding()
	} else if err != nil {
		return AlbumBranding{}, nil, err
	}
	var logo []byte
	if b.Logo != nil {
		img, err := h.d.Repo.AlbumBrandingImage(ctx, ownerID, BrandingLogoKind)
		if err == nil {
			logo = img.PNG
		} else if !errors.Is(err, ErrNotFound) {
			return AlbumBranding{}, nil, err
		}
	}
	return b, logo, nil
}

func receiptPDFName(rc Receipt) string {
	code := strings.ToLower(strings.ReplaceAll(rc.Code, "-", ""))
	if len(code) > 8 {
		code = code[:8]
	}
	if code == "" {
		code = "giao-anh"
	}
	return "bien-nhan-" + code + ".pdf"
}

func writeReceiptPDF(w http.ResponseWriter, rc Receipt, lang string, pdf []byte) {
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.Header().Set("Content-Disposition", `attachment; filename="`+receiptPDFName(rc)+`"`)
	w.Header().Set("Content-Language", lang)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdf)
}

func (h *Handler) ownerReceiptPDF(w http.ResponseWriter, r *http.Request, uid string) error {
	if !h.svc.hasReceiptKey() {
		return errReceiptKeyMiss
	}
	list, err := h.d.Repo.Receipts(r.Context(), uid, r.PathValue("shareID"))
	if err != nil {
		return err
	}
	wantID := r.URL.Query().Get("id")
	var rc *Receipt
	for i := range list {
		if wantID != "" {
			if list[i].ID == wantID {
				rc = &list[i]
				break
			}
		} else if list[i].ReopenedAt == nil {
			rc = &list[i]
			break
		}
	}
	if rc == nil {
		return ErrNotFound
	}
	h.decorateReceipt(rc)
	if !rc.Verified {
		return ErrReceiptTampered
	}
	branding, logo, err := h.receiptBranding(r.Context(), rc.OwnerID)
	if err != nil {
		return err
	}
	lang := guestLang(r)
	pdf, err := renderReceiptPDF(rc, branding, logo, lang)
	if err != nil {
		return err
	}
	writeReceiptPDF(w, *rc, lang, pdf)
	return nil
}

func (h *Handler) guestReceiptPDF(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.open(r)
	if err != nil {
		return err
	}
	if !sh.Receipt {
		return ErrNotFound
	}
	if !h.svc.hasReceiptKey() {
		return errReceiptKeyMiss
	}
	rc, err := h.d.Repo.CurrentReceipt(r.Context(), sh.OwnerID, sh.ID)
	if err != nil {
		return err
	}
	h.decorateReceipt(&rc)
	if !rc.Verified {
		return ErrReceiptTampered
	}
	branding, logo, err := h.receiptBranding(r.Context(), sh.OwnerID)
	if err != nil {
		return err
	}
	lang := guestLang(r)
	pdf, err := renderReceiptPDF(&rc, branding, logo, lang)
	if err != nil {
		return err
	}
	writeReceiptPDF(w, rc, lang, pdf)
	return nil
}
