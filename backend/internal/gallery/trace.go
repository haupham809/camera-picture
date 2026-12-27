package gallery

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/trace"
)

const (
	// Ảnh gửi đi xác minh là base64 trong JSON. Trần rộng hơn 8 MB byte ảnh để
	// chứa phần phình 4/3 của base64 cộng vỏ JSON.
	maxTraceBodyBytes = 12 << 20
	// Giới hạn theo chủ tài khoản: mỗi lượt tốn vài trăm mili giây CPU một nhân.
	traceWindow      = 15 * time.Minute
	traceMaxPerOwner = 8
	// Số ảnh giải mã cùng lúc trên toàn tiến trình; quá trần thì trả 429 thay vì
	// xếp hàng để một người không giữ hết CPU của việc phục vụ album.
	traceConcurrency = 2

	traceNotFoundMessage = "không tìm thấy dấu truy vết trong ảnh này"
)

var errTraceOff = errors.New("truy vết ảnh chưa được cấu hình trên máy chủ này")

type traceHit struct {
	start time.Time
	count int
}

type traceLimiter struct {
	mu   sync.Mutex
	hits map[string]traceHit
}

// take tăng bộ đếm của key trong cửa sổ trượt cố định, trả số lượt và lúc đặt lại.
func (l *traceLimiter) take(key string, now time.Time) (count int, reset time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hits == nil {
		l.hits = map[string]traceHit{}
	}
	h := l.hits[key]
	if h.start.IsZero() || !now.Before(h.start.Add(traceWindow)) {
		h = traceHit{start: now}
	}
	h.count++
	l.hits[key] = h
	// Dọn lười: bảng chỉ phình theo số tài khoản từng xác minh, nên quét khi đã
	// vượt ngưỡng thay vì giữ thêm một worker chạy nền.
	if len(l.hits) > 1024 {
		for k, v := range l.hits {
			if !now.Before(v.start.Add(2 * traceWindow)) {
				delete(l.hits, k)
			}
		}
	}
	return h.count, h.start.Add(traceWindow)
}

type traceRequest struct {
	ImageBase64 string `json:"imageBase64"`
}

type traceSharePayload struct {
	ID        string     `json:"id"`
	SessionID string     `json:"sessionId"`
	Title     string     `json:"title"`
	Status    string     `json:"status"`
	ExpiresAt time.Time  `json:"expiresAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
}

type traceResponse struct {
	Found   bool               `json:"found"`
	Message string             `json:"message,omitempty"`
	Share   *traceSharePayload `json:"share,omitempty"`
}

// shareStatus tách trạng thái link cho câu trả lời xác minh. Thu hồi được ưu tiên
// hơn hết hạn: chủ album đã chủ động tắt link thì đó là sự thật cần thấy trước.
func shareStatus(s Share, now time.Time) string {
	switch {
	case s.RevokedAt != nil:
		return "revoked"
	case !now.Before(s.ExpiresAt):
		return "expired"
	default:
		return "active"
	}
}

// traceImage là POST /v1/leak-trace: chủ tài khoản gửi ảnh nghi rò rỉ, máy chủ đọc
// dấu chìm vô hình rồi đối chiếu với các link của CHÍNH người đó.
//
// Ảnh chỉ nằm trong bộ nhớ của lượt yêu cầu và không bao giờ được ghi xuống đĩa,
// log hay cơ sở dữ liệu. Link của người khác trông y như ảnh không có dấu.
func (h *Handler) traceImage(w http.ResponseWriter, r *http.Request, uid string) error {
	if len(h.d.TraceKey) == 0 {
		return errTraceOff
	}
	now := h.d.Now()
	if n, reset := h.trace.take(uid, now); n > traceMaxPerOwner {
		return rateError{retryAfter: reset.Sub(now)}
	}
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			return fmt.Errorf("%w: cần Content-Type application/json", ErrInvalid)
		}
	}
	var req traceRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTraceBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return fmt.Errorf("%w: ảnh quá lớn, tối đa %d MB", ErrInvalid, trace.MaxBytes>>20)
		}
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: thiếu nội dung: %w", ErrInvalid, io.EOF)
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: thừa dữ liệu sau JSON", ErrInvalid)
	}
	b64 := strings.TrimSpace(req.ImageBase64)
	if b64 == "" {
		return fmt.Errorf("%w: thiếu imageBase64", ErrInvalid)
	}
	// Chặn trước khi giải base64: chuỗi vượt trần thì tốn công vô ích.
	if base64.StdEncoding.DecodedLen(len(b64)) > trace.MaxBytes+2 {
		return fmt.Errorf("%w: ảnh lớn hơn %d MB", ErrInvalid, trace.MaxBytes>>20)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return fmt.Errorf("%w: imageBase64 không phải base64 hợp lệ", ErrInvalid)
	}

	select {
	case h.traceSlots <- struct{}{}:
		defer func() { <-h.traceSlots }()
	default:
		return rateError{retryAfter: 15 * time.Second}
	}

	code, ok, err := trace.DecodeBytes(raw)
	switch {
	case errors.Is(err, trace.ErrTooLarge):
		return fmt.Errorf("%w: ảnh quá lớn hoặc quá nhiều pixel để kiểm tra", ErrInvalid)
	case errors.Is(err, trace.ErrUnsupported):
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	case err != nil:
		return err
	}
	if !ok {
		respond(w, http.StatusOK, traceResponse{Found: false, Message: traceNotFoundMessage})
		return nil
	}

	// Chỉ đối chiếu trong link của chính chủ tài khoản. Mã khớp link người khác
	// cũng thành "không tìm thấy", không để lộ link đó tồn tại.
	list, err := h.d.Repo.SharesOfOwner(r.Context(), uid)
	if err != nil {
		return err
	}
	for _, sh := range list {
		if trace.Derive(h.d.TraceKey, sh.ID) != code {
			continue
		}
		respond(w, http.StatusOK, traceResponse{
			Found: true,
			Share: &traceSharePayload{
				ID: sh.ID, SessionID: sh.SessionID, Title: sh.Title,
				Status: shareStatus(sh, h.d.Now()), ExpiresAt: sh.ExpiresAt, RevokedAt: sh.RevokedAt,
			},
		})
		return nil
	}
	respond(w, http.StatusOK, traceResponse{Found: false, Message: traceNotFoundMessage})
	return nil
}
