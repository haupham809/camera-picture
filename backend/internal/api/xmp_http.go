package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/xmp"
)

// sidecarWriteTimeout chặn client nhận nhỏ giọt giữ goroutine mãi. Server không có
// WriteTimeout chung; gói của vài nghìn ảnh chỉ cỡ vài MB.
const sidecarWriteTimeout = 5 * time.Minute

func (s *Server) sessionXMP(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	if !s.ownsSession(w, r, sessionID) {
		return
	}
	var opts xmp.Options
	if raw := r.URL.Query().Get("adjustments"); raw != "" {
		on, err := strconv.ParseBool(raw)
		if err != nil {
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "adjustments phải là true hoặc false")
			return
		}
		opts.Adjustments = on
	}

	// ownsSession đã chắc chắn có người dùng trong context.
	user, _ := userFrom(r.Context())

	// Đọc hết database trước khi ghi byte đầu: đã gửi 200 rồi thì không báo lỗi được nữa.
	photos, err := xmp.Collect(r.Context(), s.store, sessionID, user.ID)
	if err != nil {
		s.failStore(w, err, "xmp.Collect")
		return
	}

	h := w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="hfoto-xmp.zip"`)
	h.Set("Cache-Control", "no-store")

	// ResponseWriter của test không hỗ trợ thời hạn; bỏ qua là đúng.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(sidecarWriteTimeout))
	// Trả lại như cũ, vì thời hạn gắn với kết nối chứ không với request.
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()

	if err := xmp.Write(w, photos, opts); err != nil {
		s.log.Warn("gói XMP bị ngắt giữa chừng", "session", sessionID, "err", err)
		// Cắt kết nối để client thấy lỗi thay vì nhận một file ZIP cụt với mã 200.
		panic(http.ErrAbortHandler)
	}
}
