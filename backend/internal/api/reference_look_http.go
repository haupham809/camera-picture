package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/imaging/refmatch"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	// Hai ảnh base64 (mỗi ảnh tối đa 8MB) phình 4/3 rồi bọc JSON: 24MB là trần sát
	// thực tế. Chặn trước khi giải mã để một request lỗi không chiếm RAM.
	maxReferenceBodyBytes = 24 << 20
	// Giới hạn theo chủ tài khoản: mỗi lượt tốn CPU thống kê + dựng 33³ LUT.
	referenceWindow      = 15 * time.Minute
	referenceMaxPerOwner = 6
	// Số lượt khớp màu chạy đồng thời trên toàn tiến trình; vượt thì trả 429 ngay.
	refLookConcurrency = 2
	// Mặc định khi client không gửi strength.
	referenceDefaultStrength = 0.85
)

type refLookHit struct {
	start time.Time
	count int
}

type refLookLimiter struct {
	mu   sync.Mutex
	hits map[string]refLookHit
}

// take tăng bộ đếm của key trong cửa sổ cố định, trả số lượt và lúc đặt lại.
func (l *refLookLimiter) take(key string, now time.Time) (count int, reset time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string]refLookHit{}
	}
	h := l.hits[key]
	if h.start.IsZero() || !now.Before(h.start.Add(referenceWindow)) {
		h = refLookHit{start: now}
	}
	h.count++
	l.hits[key] = h
	// Dọn lười khi bảng lớn dần theo số tài khoản từng gọi.
	if len(l.hits) > 1024 {
		for k, v := range l.hits {
			if !now.Before(v.start.Add(2 * referenceWindow)) {
				delete(l.hits, k)
			}
		}
	}
	return h.count, h.start.Add(referenceWindow)
}

type referenceLookRequest struct {
	Name                 string   `json:"name"`
	SourceImageBase64    string   `json:"sourceImageBase64"`
	ReferenceImageBase64 string   `json:"referenceImageBase64"`
	Strength             *float64 `json:"strength"`
}

type referenceLookMetricsPayload struct {
	Before  float64 `json:"before"`
	After   float64 `json:"after"`
	Reduced float64 `json:"reduced"`
}

type referenceLookResponse struct {
	Preset  presetPayload               `json:"preset"`
	Metrics referenceLookMetricsPayload `json:"metrics"`
}

// referenceLookPreset là POST /v1/presets/reference-look: nhận ảnh nguồn và ảnh
// tham chiếu (base64 JPEG/PNG), dựng LUT 3D tất định rồi lưu thành preset của
// chủ studio. Ảnh chỉ nằm trong RAM của lượt gọi; không lưu, không log nội dung.
func (s *Server) referenceLookPreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, actorID string) {
	now := time.Now()
	if n, reset := s.refLook.take(ownerID, now); n > referenceMaxPerOwner {
		secs := max(1, int(math.Ceil(reset.Sub(now).Seconds())))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		fail(w, http.StatusTooManyRequests, protocol.ErrCodeRateLimited,
			"bạn đã khớp màu quá nhiều lần, hãy đợi ít phút rồi thử lại")
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "cần Content-Type application/json")
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxReferenceBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req referenceLookRequest
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, http.StatusRequestEntityTooLarge, protocol.ErrCodeInvalidInput,
				"dữ liệu gửi lên quá lớn — hai ảnh JPEG/PNG mỗi ảnh tối đa 8 MB")
			return
		}
		if errors.Is(err, io.EOF) {
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thiếu nội dung")
			return
		}
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return
	}
	if dec.More() {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thừa dữ liệu sau JSON")
		return
	}

	strength := referenceDefaultStrength
	if req.Strength != nil {
		strength = *req.Strength
	}
	if math.IsNaN(strength) || math.IsInf(strength, 0) || strength < 0 || strength > 1 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "strength phải nằm trong khoảng 0..1")
		return
	}

	srcRaw, ok := decodeReferenceImage(w, "sourceImageBase64", req.SourceImageBase64, "ảnh nguồn")
	if !ok {
		return
	}
	refRaw, ok := decodeReferenceImage(w, "referenceImageBase64", req.ReferenceImageBase64, "ảnh tham chiếu")
	if !ok {
		return
	}

	select {
	case s.refLookSlots <- struct{}{}:
		defer func() { <-s.refLookSlots }()
	default:
		w.Header().Set("Retry-After", "15")
		fail(w, http.StatusTooManyRequests, protocol.ErrCodeRateLimited,
			"máy chủ đang khớp màu cho lượt khác, thử lại sau ít giây")
		return
	}

	cube, metrics, err := refmatch.MatchBytes(srcRaw, refRaw, strength)
	if err != nil {
		switch {
		case errors.Is(err, refmatch.ErrTooLarge):
			fail(w, http.StatusRequestEntityTooLarge, protocol.ErrCodeInvalidInput, err.Error())
		case errors.Is(err, refmatch.ErrUnsupported), errors.Is(err, refmatch.ErrTooSmall),
			errors.Is(err, refmatch.ErrFlat), errors.Is(err, refmatch.ErrInvalidStrength):
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		default:
			s.log.Error("khớp màu theo ảnh mẫu hỏng", "op", "ReferenceLook", "err", err)
			fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		}
		return
	}

	p, err := svc.CreateFromCube(r.Context(), ownerID, req.Name, cube)
	if err != nil {
		s.failPreset(w, err, "ReferenceLookPreset")
		return
	}
	s.record(r.Context(), actorID, audit.ActionPresetCreate, "preset", p.ID, map[string]string{"kind": "lut"})
	round := func(v float64) float64 { return math.Round(v*1e6) / 1e6 }
	respond(w, http.StatusCreated, referenceLookResponse{
		Preset: toPresetPayload(p),
		Metrics: referenceLookMetricsPayload{
			Before: round(metrics.Before), After: round(metrics.After), Reduced: round(metrics.Reduced),
		},
	})
}

// decodeReferenceImage giải base64 một trường ảnh, chặn kích thước trước khi giải.
func decodeReferenceImage(w http.ResponseWriter, field, raw, label string) ([]byte, bool) {
	b64 := strings.TrimSpace(raw)
	if b64 == "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thiếu "+field)
		return nil, false
	}
	if base64.StdEncoding.DecodedLen(len(b64)) > refmatch.MaxBytes+2 {
		fail(w, http.StatusRequestEntityTooLarge, protocol.ErrCodeInvalidInput,
			label+" lớn hơn "+strconv.Itoa(refmatch.MaxBytes>>20)+" MB")
		return nil, false
	}
	out, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, field+" không phải base64 hợp lệ")
		return nil, false
	}
	return out, true
}
