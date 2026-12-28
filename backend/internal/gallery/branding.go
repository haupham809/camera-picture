package gallery

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

// Thương hiệu album là cấu hình của studio (lưu theo tài khoản gốc) mà trang
// khách đọc lúc mở link. Ảnh logo/ảnh bìa đi qua cùng bộ chuẩn hoá với logo
// đóng dấu: chỉ nhận PNG/JPEG, giới hạn byte/kích thước/pixel, mã hoá lại thành
// PNG 8-bit để mất EXIF/ICC.
const (
	maxStudioNameRunes = 80
	maxGreetingRunes   = 300

	// Trần tổng byte của hai ảnh thương hiệu mỗi studio; mỗi ảnh đã bị chặn ở
	// watermark.MaxLogoPNG khi chuẩn hoá, trần này chặn cả cặp.
	maxBrandingStoredBytes = 2 * watermark.MaxLogoPNG

	// Màu nhấn mặc định trùng với --accent của trang khách trước khi có thương hiệu.
	DefaultAccent = "#4c8dff"
	// Nền nâng cao nhất trên trang khách; màu nhấn được kéo sáng tới mức đọc
	// được trên nền này thì các nền tối hơn cũng đạt.
	accentSurface = "#232327"
	// Ngưỡng WCAG AA cho chữ thường.
	minAccentContrast = 4.5
)

// BrandingImageKind là loại ảnh thương hiệu: logo hoặc ảnh bìa.
type BrandingImageKind string

const (
	BrandingLogoKind  BrandingImageKind = "logo"
	BrandingCoverKind BrandingImageKind = "cover"
)

func (k BrandingImageKind) valid() bool { return k == BrandingLogoKind || k == BrandingCoverKind }

func (k BrandingImageKind) label() string {
	if k == BrandingCoverKind {
		return "ảnh bìa"
	}
	return "logo"
}

// BrandingImage là một ảnh thương hiệu đã chuẩn hoá. Ảnh đọc từ
// AlbumBranding (metadata) có PNG nil; muốn bytes thì gọi AlbumBrandingImage.
type BrandingImage struct {
	PNG           []byte
	SHA256        []byte
	Width, Height int
	UpdatedAt     time.Time
}

// AlbumBranding là thương hiệu của một studio. Accent lưu nguyên giá trị người
// dùng chọn (đã chuẩn hoá chữ thường); màu hiển thị và màu chữ tính lúc đọc
// bằng ResolveAccent để link cũ không cần ghi lại khi đổi luật tương phản.
type AlbumBranding struct {
	StudioName string
	Accent     string
	Greeting   string
	Logo       *BrandingImage
	Cover      *BrandingImage
	UpdatedAt  time.Time
}

// ValidateAccent chỉ nhận đúng dạng #rrggbb; rỗng nghĩa là dùng màu mặc định.
// Không nhận tên màu, #rgb, alpha hay chuỗi CSS: giá trị này được đặt vào biến
// CSS trên trang khách nên phải là một mã hex duy nhất, không có chỗ cho CSS lạ.
func ValidateAccent(v string) (string, error) {
	s := strings.TrimSpace(v)
	if s == "" {
		return "", nil
	}
	if len(s) != 7 || s[0] != '#' {
		return "", errors.New("màu nhấn phải có dạng #rrggbb")
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return "", errors.New("màu nhấn phải có dạng #rrggbb")
		}
	}
	return strings.ToLower(s), nil
}

func parseHex(h string) (r, g, b int, ok bool) {
	if len(h) != 7 || h[0] != '#' {
		return 0, 0, 0, false
	}
	var vals [3]int
	for i := range 3 {
		v, err := parseHexByte(h[1+2*i : 3+2*i])
		if err != nil {
			return 0, 0, 0, false
		}
		vals[i] = v
	}
	return vals[0], vals[1], vals[2], true
}

func parseHexByte(s string) (int, error) {
	var v int
	for i := range len(s) {
		c := s[i]
		var d int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		default:
			return 0, errors.New("không phải hex")
		}
		v = v*16 + d
	}
	return v, nil
}

func channelLinear(v int) float64 {
	c := float64(v) / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func luminosity(hexColor string) float64 {
	r, g, b, ok := parseHex(hexColor)
	if !ok {
		return 0
	}
	return 0.2126*channelLinear(r) + 0.7152*channelLinear(g) + 0.0722*channelLinear(b)
}

func contrast(a, b float64) float64 {
	hi, lo := math.Max(a, b), math.Min(a, b)
	return (hi + 0.05) / (lo + 0.05)
}

// ContrastRatio là tỷ lệ tương phản WCAG 2.x giữa hai màu #rrggbb.
func ContrastRatio(a, b string) float64 {
	return contrast(luminosity(a), luminosity(b))
}

// ResolveAccent trả màu nhấn an toàn để hiển thị trên trang khách và màu chữ
// (đen/trắng) trên nền màu nhấn. Màu quá tối được kéo dần về phía trắng tới
// khi đạt tương phản >= 4.5:1 với nền tối; màu chữ chọn bên cho tương phản
// cao hơn (luôn >= 4.58:1 với đen hoặc trắng). Accent rỗng/không hợp lệ lùi về
// mặc định — validation đã chặn từ lúc ghi.
func ResolveAccent(accent string) (effective, ink string) {
	normalized, err := ValidateAccent(accent)
	if err != nil || normalized == "" {
		normalized = DefaultAccent
	}
	surface := luminosity(accentSurface)
	cur := normalized
	if contrast(luminosity(cur), surface) < minAccentContrast {
		r, g, b, _ := parseHex(normalized)
		for t := 1; t <= 100; t++ {
			nr := r + int(math.Round(float64(255-r)*float64(t)/100))
			ng := g + int(math.Round(float64(255-g)*float64(t)/100))
			nb := b + int(math.Round(float64(255-b)*float64(t)/100))
			cand := fmt.Sprintf("#%02x%02x%02x", nr, ng, nb)
			if contrast(luminosity(cand), surface) >= minAccentContrast {
				cur = cand
				break
			}
			if t == 100 {
				cur = "#ffffff"
			}
		}
	}
	l := luminosity(cur)
	ink = "#ffffff"
	if contrast(l, 0) >= contrast(l, 1) {
		ink = "#000000"
	}
	return cur, ink
}

// ---- JSON ----

type brandingRequest struct {
	StudioName string `json:"studioName"`
	Accent     string `json:"accent"`
	Greeting   string `json:"greeting"`
}

type brandingImagePayload struct {
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	ByteSize  int       `json:"byteSize"`
	SHA256    string    `json:"sha256"`
	UpdatedAt time.Time `json:"updatedAt"`
	PNGBase64 string    `json:"pngBase64"`
}

type brandingPayload struct {
	StudioName     string                `json:"studioName"`
	Accent         string                `json:"accent"`
	ResolvedAccent string                `json:"resolvedAccent"`
	AccentInk      string                `json:"accentInk"`
	Greeting       string                `json:"greeting"`
	Logo           *brandingImagePayload `json:"logo"`
	Cover          *brandingImagePayload `json:"cover"`
}

// brandingPublicPayload là phần trang khách nhận trong /info. Không có màu
// gốc người dùng chọn, chỉ có màu đã điều chỉnh tương phản.
type brandingPublicPayload struct {
	StudioName string `json:"studioName"`
	Greeting   string `json:"greeting"`
	Accent     string `json:"accent"`
	AccentInk  string `json:"accentInk"`
	HasLogo    bool   `json:"hasLogo"`
	HasCover   bool   `json:"hasCover"`
}

func toBrandingImagePayload(img BrandingImage) *brandingImagePayload {
	return &brandingImagePayload{
		Width: img.Width, Height: img.Height, ByteSize: len(img.PNG),
		SHA256: hex.EncodeToString(img.SHA256), UpdatedAt: img.UpdatedAt,
		PNGBase64: base64.StdEncoding.EncodeToString(img.PNG),
	}
}

func defaultBranding() AlbumBranding { return AlbumBranding{} }

// ---- service ----

type brandingInput struct {
	StudioName string
	Accent     string
	Greeting   string
}

func (s *service) setBranding(ctx context.Context, ownerID string, in brandingInput) (AlbumBranding, error) {
	name, err := cleanText("tên studio", in.StudioName, maxStudioNameRunes, false)
	if err != nil {
		return AlbumBranding{}, err
	}
	accent, err := ValidateAccent(in.Accent)
	if err != nil {
		return AlbumBranding{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	greeting, err := cleanText("lời chào", in.Greeting, maxGreetingRunes, true)
	if err != nil {
		return AlbumBranding{}, err
	}
	b := AlbumBranding{StudioName: name, Accent: accent, Greeting: greeting, UpdatedAt: s.clock()}
	if err := s.repo.PutAlbumBranding(ctx, ownerID, b); err != nil {
		return AlbumBranding{}, err
	}
	return b, nil
}

func (s *service) putBrandingImage(ctx context.Context, ownerID string, kind BrandingImageKind, img watermark.LogoImage) (BrandingImage, error) {
	b := BrandingImage{
		PNG: img.PNG, SHA256: img.SHA256, Width: img.Width, Height: img.Height, UpdatedAt: s.clock(),
	}
	if err := s.repo.PutAlbumBrandingImage(ctx, ownerID, kind, b, maxBrandingStoredBytes); err != nil {
		return BrandingImage{}, err
	}
	return b, nil
}

// ---- HTTP phía chủ studio ----

func (h *Handler) getBranding(w http.ResponseWriter, r *http.Request, uid string) error {
	out, err := h.ownerBranding(r.Context(), uid)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, out)
	return nil
}

func (h *Handler) putBranding(w http.ResponseWriter, r *http.Request, uid string) error {
	var req brandingRequest
	if err := decode(w, r, &req); err != nil {
		return err
	}
	if _, err := h.svc.setBranding(r.Context(), uid, brandingInput{
		StudioName: req.StudioName, Accent: req.Accent, Greeting: req.Greeting,
	}); err != nil {
		return err
	}
	out, err := h.ownerBranding(r.Context(), uid)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, out)
	return nil
}

func (h *Handler) deleteBranding(w http.ResponseWriter, r *http.Request, uid string) error {
	if err := h.d.Repo.DeleteAlbumBranding(r.Context(), uid); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) putBrandingImage(kind BrandingImageKind) func(http.ResponseWriter, *http.Request, string) error {
	return func(w http.ResponseWriter, r *http.Request, uid string) error {
		raw, err := decodeBrandingImage(w, r, kind)
		if err != nil {
			return err
		}
		img, err := watermark.NormalizeImage(raw, kind.label())
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		saved, err := h.svc.putBrandingImage(r.Context(), uid, kind, img)
		if err != nil {
			return err
		}
		respond(w, http.StatusOK, toBrandingImagePayload(saved))
		return nil
	}
}

func (h *Handler) deleteBrandingImage(kind BrandingImageKind) func(http.ResponseWriter, *http.Request, string) error {
	return func(w http.ResponseWriter, r *http.Request, uid string) error {
		if err := h.d.Repo.DeleteAlbumBrandingImage(r.Context(), uid, kind); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

// decodeBrandingImage đọc {"pngBase64": "..."} như route logo đóng dấu: cùng
// lý do React Native không gửi được dữ liệu nhị phân thô bằng fetch.
func decodeBrandingImage(w http.ResponseWriter, r *http.Request, kind BrandingImageKind) ([]byte, error) {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			return nil, fmt.Errorf("%w: cần Content-Type application/json", ErrInvalid)
		}
	}
	var req struct {
		PNGBase64 string `json:"pngBase64"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLogoBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, fmt.Errorf("%w: %s quá lớn, tối đa %d MB", ErrInvalid, kind.label(), watermark.MaxLogoBytes>>20)
		}
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%w: thiếu nội dung: %w", ErrInvalid, io.EOF)
		}
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: thừa dữ liệu sau JSON", ErrInvalid)
	}
	b64 := strings.TrimSpace(req.PNGBase64)
	if b64 == "" {
		return nil, fmt.Errorf("%w: thiếu pngBase64", ErrInvalid)
	}
	if base64.StdEncoding.DecodedLen(len(b64)) > watermark.MaxLogoBytes+2 {
		return nil, fmt.Errorf("%w: %s lớn hơn %d MB", ErrInvalid, kind.label(), watermark.MaxLogoBytes>>20)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("%w: pngBase64 không phải base64 hợp lệ", ErrInvalid)
	}
	return raw, nil
}

// ownerBranding dựng payload đầy đủ (kèm PNG) cho phía chủ studio. Chưa đặt
// thương hiệu vẫn trả 200 với giá trị mặc định để Cài đặt mở form được ngay.
func (h *Handler) ownerBranding(ctx context.Context, ownerID string) (brandingPayload, error) {
	b, err := h.d.Repo.AlbumBranding(ctx, ownerID)
	if errors.Is(err, ErrNotFound) {
		b = defaultBranding()
	} else if err != nil {
		return brandingPayload{}, err
	}
	resolved, ink := ResolveAccent(b.Accent)
	out := brandingPayload{
		StudioName: b.StudioName, Accent: b.Accent, ResolvedAccent: resolved, AccentInk: ink, Greeting: b.Greeting,
	}
	for _, kind := range []BrandingImageKind{BrandingLogoKind, BrandingCoverKind} {
		meta := b.Logo
		if kind == BrandingCoverKind {
			meta = b.Cover
		}
		if meta == nil {
			continue
		}
		full, err := h.d.Repo.AlbumBrandingImage(ctx, ownerID, kind)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return brandingPayload{}, err
		}
		p := toBrandingImagePayload(full)
		if kind == BrandingLogoKind {
			out.Logo = p
		} else {
			out.Cover = p
		}
	}
	return out, nil
}

// ---- HTTP phía khách ----

// publicBranding là phần /info trả cho khách. Chỉ tên/lời chào/màu đã điều
// chỉnh và cờ có ảnh; ảnh được tải riêng qua /g/{token}/branding/{kind} để
// /info không kéo theo MB bytea mỗi lần trang hỏi lại.
func (h *Handler) publicBranding(ctx context.Context, ownerID string) (brandingPublicPayload, error) {
	b, err := h.d.Repo.AlbumBranding(ctx, ownerID)
	if errors.Is(err, ErrNotFound) {
		b = defaultBranding()
	} else if err != nil {
		return brandingPublicPayload{}, err
	}
	resolved, ink := ResolveAccent(b.Accent)
	return brandingPublicPayload{
		StudioName: b.StudioName, Greeting: b.Greeting, Accent: resolved, AccentInk: ink,
		HasLogo: b.Logo != nil, HasCover: b.Cover != nil,
	}, nil
}

// brandingImage trả logo hoặc ảnh bìa qua route công khai có kiểm token: cùng
// định nghĩa link hợp lệ như ảnh album (thu hồi/hết hạn đều 404, album có mật
// khẩu phải mở khoá trước). Thương hiệu đọc trực tiếp từ studio lúc khách mở
// link, nên đổi thương hiệu sau đó có hiệu lực cả ở link cũ còn hiệu lực.
func (h *Handler) brandingImage(kind BrandingImageKind) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		sh, err := h.open(r)
		if err != nil {
			return err
		}
		img, err := h.d.Repo.AlbumBrandingImage(r.Context(), sh.OwnerID, kind)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Length", fmt.Sprint(len(img.PNG)))
		_, _ = w.Write(img.PNG)
		return nil
	}
}
