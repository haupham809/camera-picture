package gallery

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

// Logo tối đa 2 MB sau khi giải base64; base64 phình 4/3 nên body JSON có trần
// riêng, rộng hơn nhiều so với 16 KB của các body khác trong package này.
const maxLogoBodyBytes = 3 << 20

// logoPayload là thông tin định vị logo trong JSON của link; không kèm ảnh.
type logoPayload struct {
	Position string  `json:"position"`
	Scale    float64 `json:"scale"`
	Opacity  float64 `json:"opacity"`
	SHA256   string  `json:"sha256"`
}

func toLogoPayload(l *ShareLogo) *logoPayload {
	if l == nil {
		return nil
	}
	return &logoPayload{
		Position: string(l.Position), Scale: l.Scale, Opacity: l.Opacity,
		SHA256: hex.EncodeToString(l.SHA256),
	}
}

// watermarkLogoPayload là phản hồi của /v1/me/watermark-logo. Có pngBase64 để app
// hiện lại logo đang dùng mà không cần thêm đường tải ảnh cần header.
type watermarkLogoPayload struct {
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	ByteSize  int       `json:"byteSize"`
	SHA256    string    `json:"sha256"`
	UpdatedAt time.Time `json:"updatedAt"`
	PNGBase64 string    `json:"pngBase64"`
}

func toWatermarkLogoPayload(l WatermarkLogo) watermarkLogoPayload {
	return watermarkLogoPayload{
		Width: l.Width, Height: l.Height, ByteSize: len(l.PNG),
		SHA256: hex.EncodeToString(l.SHA256), UpdatedAt: l.UpdatedAt,
		PNGBase64: base64.StdEncoding.EncodeToString(l.PNG),
	}
}

func (h *Handler) getLogo(w http.ResponseWriter, r *http.Request, uid string) error {
	l, err := h.d.Repo.WatermarkLogo(r.Context(), uid)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toWatermarkLogoPayload(l))
	return nil
}

type putLogoRequest struct {
	PNGBase64 string `json:"pngBase64"`
}

// putLogo nhận logo dạng base64 trong JSON: React Native không dựng được Blob từ
// ArrayBuffer để gửi dữ liệu nhị phân thô bằng fetch, còn trình duyệt đọc File ra
// data URL rồi bỏ phần đầu đi là gửi được ngay.
func (h *Handler) putLogo(w http.ResponseWriter, r *http.Request, uid string) error {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			return fmt.Errorf("%w: cần Content-Type application/json", ErrInvalid)
		}
	}
	var req putLogoRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLogoBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return fmt.Errorf("%w: logo quá lớn, tối đa %d MB", ErrInvalid, watermark.MaxLogoBytes>>20)
		}
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: thiếu nội dung: %w", ErrInvalid, io.EOF)
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: thừa dữ liệu sau JSON", ErrInvalid)
	}
	b64 := strings.TrimSpace(req.PNGBase64)
	if b64 == "" {
		return fmt.Errorf("%w: thiếu pngBase64", ErrInvalid)
	}
	// Chặn trước khi giải: chuỗi dài hơn 2 MB sau khi giải thì tốn công vô ích.
	if base64.StdEncoding.DecodedLen(len(b64)) > watermark.MaxLogoBytes+2 {
		return fmt.Errorf("%w: logo lớn hơn %d MB", ErrInvalid, watermark.MaxLogoBytes>>20)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return fmt.Errorf("%w: pngBase64 không phải base64 hợp lệ", ErrInvalid)
	}
	img, err := watermark.NormalizeLogo(raw)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	saved, err := h.svc.putLogo(r.Context(), uid, img)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toWatermarkLogoPayload(saved))
	return nil
}

func (h *Handler) deleteLogo(w http.ResponseWriter, r *http.Request, uid string) error {
	if err := h.d.Repo.DeleteWatermarkLogo(r.Context(), uid); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// putLogo đã qua watermark.NormalizeLogo; trần tổng byte mỗi tài khoản do repo giữ
// để hai bản lưu trữ hành xử giống nhau.
func (s *service) putLogo(ctx context.Context, ownerID string, img watermark.LogoImage) (WatermarkLogo, error) {
	l := WatermarkLogo{
		PNG: img.PNG, SHA256: img.SHA256, Width: img.Width, Height: img.Height, UpdatedAt: s.clock(),
	}
	if err := s.repo.PutWatermarkLogo(ctx, ownerID, l, maxLogoStoredBytes); err != nil {
		return WatermarkLogo{}, err
	}
	return l, nil
}
