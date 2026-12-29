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

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/provenance"
)

const (
	// Ảnh là base64 trong JSON: trần rộng hơn 32 MB byte ảnh cho phần phình 4/3
	// cộng vỏ JSON, nhưng chặn body khổng lồ trước khi giải mã.
	provenanceMaxBodyBytes = 45 << 20
	// Giới hạn theo chủ tài khoản: mỗi lượt giải mã một ảnh JPEG tốn CPU/RAM.
	provenanceWindow      = 15 * time.Minute
	provenanceMaxPerOwner = 12
	// Số ảnh giải mã cùng lúc trên toàn tiến trình; quá trần thì trả 429 thay vì
	// xếp hàng, để một người không giữ hết CPU của việc phục vụ API.
	provenanceConcurrency = 2
)

var errProvenanceOff = errors.New("chữ ký nguồn gốc chưa được cấu hình trên máy chủ này")

type provenanceHit struct {
	start time.Time
	count int
}

type provenanceGate struct {
	mu    sync.Mutex
	hits  map[string]provenanceHit
	slots chan struct{}
	now   func() time.Time
}

func newProvenanceGate() *provenanceGate {
	return &provenanceGate{
		hits:  map[string]provenanceHit{},
		slots: make(chan struct{}, provenanceConcurrency),
		now:   time.Now,
	}
}

// take tăng bộ đếm của key trong cửa sổ cố định, trả số lượt và lúc đặt lại.
func (g *provenanceGate) take(key string, now time.Time) (int, time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	h := g.hits[key]
	if h.start.IsZero() || !now.Before(h.start.Add(provenanceWindow)) {
		h = provenanceHit{start: now}
	}
	h.count++
	g.hits[key] = h
	// Dọn lười: bảng chỉ phình theo số tài khoản từng xác minh.
	if len(g.hits) > 1024 {
		for k, v := range g.hits {
			if !now.Before(v.start.Add(2 * provenanceWindow)) {
				delete(g.hits, k)
			}
		}
	}
	return h.count, h.start.Add(provenanceWindow)
}

// SetProvenance bật ký và xác minh nguồn gốc ảnh xuất. Gọi trước SetExport thì
// worker ký ảnh mới; không gọi thì tính năng tắt rõ ràng (xuất không nhúng chữ ký,
// endpoint trả 501 not_configured).
func (s *Server) SetProvenance(keyring *provenance.Keyring) { s.provenance = keyring }

type provenanceRequest struct {
	ImageBase64 string `json:"imageBase64"`
}

// verifyProvenance là POST /v1/provenance/verify: người dùng đã đăng nhập gửi
// ảnh JPEG xuất từ studio (base64) để máy chủ kiểm chữ ký và digest.
//
// Ảnh chỉ nằm trong bộ nhớ của lượt yêu cầu, không ghi đĩa, không log nội dung
// hay chữ ký. Không tra cơ sở dữ liệu: kết quả chỉ gồm những gì vốn nằm công
// khai trong manifest của chính ảnh (tên studio, thời điểm, mã buổi/ảnh rút gọn).
func (s *Server) verifyProvenance(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	if s.provenance == nil || !s.provenance.Active() {
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, errProvenanceOff.Error())
		return
	}
	gate := s.provGate
	if gate == nil {
		gate = newProvenanceGate()
	}
	now := gate.now()
	if n, reset := gate.take(user.ID, now); n > provenanceMaxPerOwner {
		retryAfter(w, reset.Sub(now))
		fail(w, http.StatusTooManyRequests, protocol.ErrCodeRateLimited,
			"bạn đã kiểm tra quá nhiều ảnh, hãy đợi vài phút rồi thử lại")
		return
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "cần Content-Type application/json")
			return
		}
	}
	var req provenanceRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, provenanceMaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			fail(w, http.StatusRequestEntityTooLarge, protocol.ErrCodeInvalidInput,
				"ảnh quá lớn, tối đa 32 MB")
		case errors.Is(err, io.EOF):
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thiếu nội dung")
		default:
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "body không hợp lệ: "+err.Error())
		}
		return
	}
	if dec.More() {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thừa dữ liệu sau JSON")
		return
	}
	b64 := strings.TrimSpace(req.ImageBase64)
	if b64 == "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thiếu imageBase64")
		return
	}
	// Chặn trước khi giải base64: chuỗi vượt trần thì tốn công vô ích.
	if base64.StdEncoding.DecodedLen(len(b64)) > provenance.MaxImageBytes+2 {
		fail(w, http.StatusRequestEntityTooLarge, protocol.ErrCodeInvalidInput, "ảnh lớn hơn 32 MB")
		return
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "imageBase64 không phải base64 hợp lệ")
		return
	}
	if len(raw) > provenance.MaxImageBytes {
		fail(w, http.StatusRequestEntityTooLarge, protocol.ErrCodeInvalidInput, "ảnh lớn hơn 32 MB")
		return
	}
	if !provenance.IsJPEG(raw) {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "chỉ xác minh được ảnh JPEG")
		return
	}
	select {
	case gate.slots <- struct{}{}:
		defer func() { <-gate.slots }()
	default:
		retryAfter(w, 15*time.Second)
		fail(w, http.StatusTooManyRequests, protocol.ErrCodeRateLimited,
			"máy chủ đang kiểm tra nhiều ảnh, hãy thử lại sau vài giây")
		return
	}
	respond(w, http.StatusOK, s.provenance.VerifyImage(raw))
}

func retryAfter(w http.ResponseWriter, d time.Duration) {
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
}
