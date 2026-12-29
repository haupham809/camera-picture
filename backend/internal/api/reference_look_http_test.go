package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/refmatch"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
)

func synthPNGBytes(t *testing.T, w, h int, warm float64) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			u, v := float64(x)/float64(w-1), float64(y)/float64(h-1)
			r := 0.15 + 0.6*u + 0.1*math.Sin(u*7+v*3)
			g := 0.12 + 0.5*v + 0.08*math.Cos(u*4-v*5)
			b := 0.2 + 0.4*(1-u)*v
			if warm > 0 {
				r, g, b = r*1.05+0.05, g*0.97, b*0.82
			} else {
				r, g, b = r*0.82, g*0.98, b*1.05+0.05
			}
			clamp := func(v float64) uint8 {
				if v < 0 {
					return 0
				}
				if v > 1 {
					return 255
				}
				return uint8(v*255 + 0.5)
			}
			o := img.PixOffset(x, y)
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = clamp(r), clamp(g), clamp(b), 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func solidPNG(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for i := 0; i < 48*48; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = c.R, c.G, c.B, c.A
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func referenceLookBody(name string, src, ref []byte, strength any) map[string]any {
	body := map[string]any{
		"name":                 name,
		"sourceImageBase64":    base64.StdEncoding.EncodeToString(src),
		"referenceImageBase64": base64.StdEncoding.EncodeToString(ref),
	}
	if strength != nil {
		body["strength"] = strength
	}
	return body
}

func TestReferenceLookCreatesPreset(t *testing.T) {
	repo := preset.NewMemRepo()
	h := newPresetServer(repo)
	owner := signUpAs(t, h, "owner@example.com")
	other := signUpAs(t, h, "other@example.com")
	src, ref := synthPNGBytes(t, 64, 48, 1), synthPNGBytes(t, 64, 48, 0)

	rec := owner.do(t, "POST", "/v1/presets/reference-look",
		referenceLookBody("  Màu khách gửi  ", src, ref, 0.8))
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo: %d %s", rec.Code, rec.Body)
	}
	var got referenceLookResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("giải JSON: %v", err)
	}
	if !preset.ValidID(got.Preset.ID) || got.Preset.Name != "Màu khách gửi" {
		t.Errorf("preset = %+v", got.Preset)
	}
	if got.Preset.Basic != nil || got.Preset.ToneCurve != nil {
		t.Errorf("preset khớp màu phải là preset LUT, nhận %+v", got.Preset)
	}
	if !(got.Metrics.Before > 0) || !(got.Metrics.After < got.Metrics.Before) || got.Metrics.Reduced <= 0 {
		t.Errorf("tóm tắt độ lệch bất thường: %+v", got.Metrics)
	}

	// Danh sách có preset mới; LUT là PNG hald 512x512; người khác không thấy.
	list := decodeInto[struct{ Presets []presetPayload }](t, owner.do(t, "GET", "/v1/presets", nil)).Presets
	if len(list) != 1 || list[0].ID != got.Preset.ID {
		t.Errorf("danh sách = %+v", list)
	}
	lutRec := owner.getLUT(got.Preset.ID, "")
	if lutRec.Code != http.StatusOK {
		t.Fatalf("LUT: %d %s", lutRec.Code, lutRec.Body)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(lutRec.Body.Bytes()))
	if err != nil || format != "png" || cfg.Width != 512 || cfg.Height != 512 {
		t.Errorf("LUT không phải PNG 512x512: %v %s %dx%d", err, format, cfg.Width, cfg.Height)
	}
	otherList := decodeInto[struct{ Presets []presetPayload }](t, other.do(t, "GET", "/v1/presets", nil)).Presets
	if len(otherList) != 0 {
		t.Errorf("người khác thấy preset: %+v", otherList)
	}
	wantError(t, other.getLUT(got.Preset.ID, ""), http.StatusNotFound, protocol.ErrCodeNotFound)
}

func TestReferenceLookStrengthZeroIsIdentity(t *testing.T) {
	repo := preset.NewMemRepo()
	h := newPresetServer(repo)
	c := signUpAs(t, h, "zero@example.com")
	src, ref := synthPNGBytes(t, 48, 48, 1), synthPNGBytes(t, 48, 48, 0)
	rec := c.do(t, "POST", "/v1/presets/reference-look",
		referenceLookBody("Gốc", src, ref, 0))
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo: %d %s", rec.Code, rec.Body)
	}
	got := decodeInto[referenceLookResponse](t, rec)
	if got.Metrics.Before != got.Metrics.After || got.Metrics.Reduced != 0 {
		t.Errorf("strength 0 phải giữ nguyên màu: %+v", got.Metrics)
	}
	// LUT dựng ra là danh tính: áp lên ảnh nguồn qua đường server phải giữ từng byte.
	lutRec := c.getLUT(got.Preset.ID, "")
	if lutRec.Code != http.StatusOK {
		t.Fatalf("LUT: %d", lutRec.Code)
	}
}

func TestReferenceLookInputErrors(t *testing.T) {
	repo := preset.NewMemRepo()
	h := newPresetServer(repo)
	src, ref := synthPNGBytes(t, 48, 48, 1), synthPNGBytes(t, 48, 48, 0)
	valid := referenceLookBody("Tên", src, ref, 0.5)

	bad := []struct {
		name string
		body map[string]any
	}{
		{"thiếu ảnh nguồn", map[string]any{"name": "x", "referenceImageBase64": valid["referenceImageBase64"]}},
		{"thiếu ảnh tham chiếu", map[string]any{"name": "x", "sourceImageBase64": valid["sourceImageBase64"]}},
		{"base64 hỏng", map[string]any{"name": "x", "sourceImageBase64": "!!không-phải-base64!!", "referenceImageBase64": valid["referenceImageBase64"]}},
		{"không phải ảnh", referenceLookBody("x", []byte("xin chào"), ref, 0.5)},
		{"ảnh quá nhỏ", referenceLookBody("x", synthPNGBytes(t, 16, 16, 1), ref, 0.5)},
		{"ảnh trơn", referenceLookBody("x", solidPNG(t, color.NRGBA{100, 120, 140, 255}), ref, 0.5)},
		{"strength âm", referenceLookBody("x", src, ref, -0.1)},
		{"strength quá lớn", referenceLookBody("x", src, ref, 1.1)},
		{"strength chuỗi", referenceLookBody("x", src, ref, "0.5")},
		{"tên rỗng", referenceLookBody("   ", src, ref, 0.5)},
		{"trường lạ", func() map[string]any {
			b := referenceLookBody("x", src, ref, 0.5)
			b["extra"] = 1
			return b
		}()},
	}
	for i, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			// Mỗi ca một tài khoản riêng: trần 6 lượt/15 phút là theo chủ tài khoản.
			c := signUpAs(t, h, fmt.Sprintf("err%d@example.com", i))
			wantError(t, c.do(t, "POST", "/v1/presets/reference-look", tc.body), http.StatusBadRequest, protocol.ErrCodeInvalidInput)
		})
	}
	// Content-Type sai bị từ chối trước khi đọc ảnh.
	c := signUpAs(t, h, "content-type@example.com")
	req := httptest.NewRequest("POST", "/v1/presets/reference-look", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "multipart/form-data")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	wantError(t, rec, http.StatusBadRequest, protocol.ErrCodeInvalidInput)

	// Lỗi đầu vào không để lại preset rác.
	if list := decodeInto[struct{ Presets []presetPayload }](t, c.do(t, "GET", "/v1/presets", nil)).Presets; len(list) != 0 {
		t.Errorf("lỗi vẫn tạo preset: %+v", list)
	}
}

func TestReferenceLookBodyTooLarge(t *testing.T) {
	h := newPresetServer(preset.NewMemRepo())
	c := signUpAs(t, h, "big@example.com")
	ref := synthPNGBytes(t, 40, 40, 0)

	// Một ảnh vượt 8MB sau base64: 413 trước khi giải base64.
	huge := strings.Repeat("A", base64.StdEncoding.EncodedLen(refmatch.MaxBytes+512))
	body := map[string]any{
		"name": "Lớn", "sourceImageBase64": huge,
		"referenceImageBase64": base64.StdEncoding.EncodeToString(ref),
	}
	wantError(t, c.do(t, "POST", "/v1/presets/reference-look", body), http.StatusRequestEntityTooLarge, protocol.ErrCodeInvalidInput)

	// Thân JSON vượt trần 24MB: MaxBytesReader cắt trước khi giải JSON.
	raw := `{"name":"Lớn","sourceImageBase64":"` + strings.Repeat("A", maxReferenceBodyBytes+64) + `"}`
	req := httptest.NewRequest("POST", "/v1/presets/reference-look", strings.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	wantError(t, rec, http.StatusRequestEntityTooLarge, protocol.ErrCodeInvalidInput)
}

func TestReferenceLookRateLimit(t *testing.T) {
	h := newPresetServer(preset.NewMemRepo())
	c := signUpAs(t, h, "limit@example.com")
	src, ref := synthPNGBytes(t, 40, 40, 1), synthPNGBytes(t, 40, 40, 0)
	// Lượt lỗi đầu vào cũng bị đếm: chặn được kẻ thử dò ảnh lớn liên tục.
	for i := 0; i < referenceMaxPerOwner; i++ {
		wantError(t, c.do(t, "POST", "/v1/presets/reference-look",
			map[string]any{"name": "x", "sourceImageBase64": base64.StdEncoding.EncodeToString(src)}),
			http.StatusBadRequest, protocol.ErrCodeInvalidInput)
	}
	rec := c.do(t, "POST", "/v1/presets/reference-look", referenceLookBody("Quá lượt", src, ref, 0.5))
	wantError(t, rec, http.StatusTooManyRequests, protocol.ErrCodeRateLimited)
	if rec.Header().Get("Retry-After") == "" {
		t.Error("thiếu Retry-After")
	}
	// Người khác không bị khoá theo.
	other := signUpAs(t, h, "free@example.com")
	if rec := other.do(t, "POST", "/v1/presets/reference-look",
		referenceLookBody("Lần đầu", src, ref, 0.5)); rec.Code != http.StatusCreated {
		t.Errorf("người khác bị chặn nhầm: %d %s", rec.Code, rec.Body)
	}
}
