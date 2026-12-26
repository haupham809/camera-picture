package gallery

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	// Mỗi lượt tải giữ tối đa một ảnh trong RAM, nên maxZips*maxPhotoBytes là trần bộ
	// nhớ. Đếm theo tiến trình: thứ cần bảo vệ là RAM và CPU của chính máy này.
	maxZips         = 4
	maxZipsPerShare = 2
	maxPhotoBytes   = 40 << 20

	// Server không có WriteTimeout, nên khách ngừng nhận mà không ngắt kết nối sẽ giữ
	// lượt tải mãi mãi nếu không có hai mốc này.
	writeStall     = 2 * time.Minute
	maxZipDuration = 2 * time.Hour
	// Gồm cả lúc xếp hàng chờ dựng sau các ZIP khác.
	photoReadLimit = 4 * time.Minute

	zipPageSize    = 50
	missingName    = "ANH-THIEU"
	maxNameBytes   = 150
	flagUTF8Name   = 0x800
	zipVersion2    = 20
	busyRetryAfter = time.Minute
)

var (
	errDownloadOff  = errors.New("nhiếp ảnh gia chưa cho tải ảnh từ album này")
	errDownloadBusy = errors.New("đang có nhiều lượt tải cùng lúc, hãy đợi vài phút rồi thử lại")
)

// zipSlots đếm các file ZIP đang được gửi đi.
type zipSlots struct {
	mu      sync.Mutex
	total   int
	byShare map[string]int
}

func (z *zipSlots) free(shareID string) bool {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.total < maxZips && z.byShare[shareID] < maxZipsPerShare
}

func (z *zipSlots) take(shareID string) bool {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.total >= maxZips || z.byShare[shareID] >= maxZipsPerShare {
		return false
	}
	z.total++
	z.byShare[shareID]++
	return true
}

func (z *zipSlots) release(shareID string) {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.total--
	if z.byShare[shareID]--; z.byShare[shareID] == 0 {
		delete(z.byShare, shareID)
	}
}

func (h *Handler) openForDownload(r *http.Request) (Share, error) {
	sh, err := h.open(r)
	if err == nil && !sh.AllowDownload {
		err = errDownloadOff
	}
	return sh, err
}

// openPhoto mở đúng những byte mà album đang hiện cho ảnh này. bulk xem RenderRequest.
func (h *Handler) openPhoto(ctx context.Context, sh Share, p Photo, bulk bool) (io.ReadCloser, error) {
	tier := pickTier(p, protocol.TierPreview)
	data, err := h.rendered(ctx, sh, p, tier, bulk)
	if err != nil {
		return nil, err
	}
	if data != nil {
		return io.NopCloser(bytes.NewReader(data)), nil
	}
	if h.d.Open == nil {
		return nil, ErrUnavailable
	}
	return h.d.Open(ctx, sh.OwnerID, p.ID, tier)
}

// imageType nhận dạng theo nội dung: file do app của người dùng tải lên, tên và loại
// khai báo không đáng tin để phát tiếp cho khách.
func imageType(head []byte) (contentType, ext string, err error) {
	switch ct := http.DetectContentType(head); ct {
	case "image/jpeg":
		return ct, ".jpg", nil
	case "image/png":
		return ct, ".png", nil
	case "image/webp":
		return ct, ".webp", nil
	}
	return "", "", fmt.Errorf("%w: nội dung không phải ảnh", ErrUnavailable)
}

// downloadPhoto gửi một ảnh kèm Content-Disposition. Không chuyển hướng tới nơi lưu trữ
// như image: trình duyệt bỏ qua thuộc tính download khi đích khác origin.
func (h *Handler) downloadPhoto(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.openForDownload(r)
	if err != nil {
		return err
	}
	p, err := h.d.Repo.Photo(r.Context(), sh, r.PathValue("imageID"))
	if err != nil {
		return err
	}
	rc, err := h.openPhoto(r.Context(), sh, p, false)
	if err != nil {
		return err
	}
	defer rc.Close()
	body := bufio.NewReader(rc)
	head, err := body.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	ct, ext, err := imageType(head)
	if err != nil {
		return err
	}
	base := ""
	if sh.ShowFilenames {
		base = safeName(stripExt(p.Filename))
	}
	if base == "" {
		// Đuôi của id chứ không phải đầu: đầu UUIDv7 là thời gian, ảnh chụp liền nhau
		// sẽ trùng tên.
		base = "anh-" + p.ID[len(p.ID)-8:]
	}
	attachment(w, ct, base+ext)
	if r.Method == http.MethodHead {
		return nil
	}
	out := h.stallWriter(w)
	if _, err := io.Copy(out, body); err != nil {
		h.abort(r, err)
	}
	out.clear()
	return nil
}

// downloadZip gửi cả album, hoặc chỉ ảnh người này đã thích hay ảnh đã chốt, dựng tới đâu gửi tới đó.
//
// HEAD chạy cùng các phép kiểm mà không gửi gì: trang hỏi trước để báo lỗi bằng lời,
// vì lỗi của một lượt tải chỉ hiện thành "tải xuống thất bại".
func (h *Handler) downloadZip(w http.ResponseWriter, r *http.Request) error {
	sh, err := h.openForDownload(r)
	if err != nil {
		return err
	}
	viewer, onlyFavs := viewerHash(r), r.URL.Query().Get("favourites") == "1"
	onlySubmitted := r.URL.Query().Get("submitted") == "1"
	total, favs, err := h.d.Repo.CountPhotos(r.Context(), sh, viewer)
	if err != nil {
		return err
	}
	submitted := 0
	if onlySubmitted {
		if _, submitted, err = h.d.Repo.OpenSubmission(r.Context(), sh); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
	}
	if (onlyFavs && favs == 0) || (onlySubmitted && submitted == 0) || total == 0 {
		return fmt.Errorf("%w: chưa có ảnh nào để tải", ErrInvalid)
	}
	name := safeName(sh.Title)
	if name == "" {
		name = "album"
	}
	if onlyFavs {
		name += " - yêu thích"
	}
	if onlySubmitted {
		name += " - đã chốt"
	}
	if r.Method == http.MethodHead {
		if !h.zips.free(sh.ID) {
			return errDownloadBusy
		}
		attachment(w, "application/zip", name+".zip")
		return nil
	}
	if !h.zips.take(sh.ID) {
		return errDownloadBusy
	}
	defer h.zips.release(sh.ID)

	ctx, cancel := context.WithTimeout(r.Context(), maxZipDuration)
	defer cancel()
	attachment(w, "application/zip", name+".zip")
	out := h.stallWriter(w)
	// Ảnh đầu có thể mất vài giây mới dựng xong; gửi header ngay để khách thấy đã bắt đầu.
	out.flush()
	if err := h.writeZip(ctx, out, r, sh, viewer, PhotoQuery{Limit: zipPageSize, FavouritesOnly: onlyFavs, SubmittedOnly: onlySubmitted}); err != nil {
		h.abort(r, err)
	}
	out.clear()
	return nil
}

// abort cắt ngang phản hồi đã bắt đầu. Kết thúc bình thường ở đây sẽ khiến trình duyệt
// báo "tải xong" cho một file cụt.
func (h *Handler) abort(r *http.Request, err error) {
	if r.Context().Err() == nil {
		h.d.Log.Warn("ngắt lượt tải album", "route", r.Pattern, "err", err)
	}
	panic(http.ErrAbortHandler)
}

func (h *Handler) writeZip(ctx context.Context, out *stallWriter, r *http.Request, sh Share, viewer []byte, q PhotoQuery) error {
	zw := zip.NewWriter(out)
	names := nameSet{}
	missingFile := names.take(missingName, ".txt")
	var missing []string
	var firstErr error
	for n := 0; ; {
		page, err := h.d.Repo.Photos(ctx, sh, viewer, q)
		if err != nil {
			return err
		}
		for _, p := range page {
			n++
			q.After = &Cursor{CapturedAt: p.CapturedAt, ID: p.ID}
			// Tải cả album có thể mất hàng chục phút. Thu hồi link giữa chừng phải dừng
			// được, và ảnh vừa bị loại thì không gửi nữa.
			if now, err := h.svc.lookup(ctx, r.PathValue("token")); err != nil {
				return err
			} else if !now.AllowDownload {
				return errDownloadOff
			}
			p, err := h.d.Repo.Photo(ctx, sh, p.ID)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return err
			}

			base := ""
			if sh.ShowFilenames {
				base = safeName(stripExt(p.Filename))
			}
			if base == "" {
				base = fmt.Sprintf("anh-%04d", n)
			}
			data, ext, err := h.readPhoto(ctx, sh, p)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				missing = append(missing, fmt.Sprintf("%d. %s", n, base))
				continue
			}
			if err := storeFile(zw, names.take(base, ext), data, h.d.Now()); err != nil {
				return err
			}
			// Đẩy từng ảnh đi ngay để khách thấy tiến độ và proxy không tưởng là treo.
			if err := zw.Flush(); err != nil {
				return err
			}
			out.flush()
		}
		if len(page) < zipPageSize {
			break
		}
	}
	if len(missing) > 0 {
		h.d.Log.Warn("album tải về thiếu ảnh", "share", sh.ID, "missing", len(missing), "err", firstErr)
		text := "Các ảnh dưới đây chưa lấy được lúc tải album. Hãy thử tải lại, hoặc báo cho nhiếp ảnh gia.\r\n\r\n" +
			strings.Join(missing, "\r\n") + "\r\n"
		if err := storeFile(zw, missingFile, []byte(text), h.d.Now()); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	out.flush()
	return out.err
}

// readPhoto đọc trọn ảnh trước khi ghi vào ZIP: hỏng giữa chừng thì ảnh được ghi vào
// danh sách thiếu, thay vì để lại một file cụt trong ZIP.
func (h *Handler) readPhoto(ctx context.Context, sh Share, p Photo) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, photoReadLimit)
	defer cancel()
	rc, err := h.openPhoto(ctx, sh, p, true)
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxPhotoBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxPhotoBytes {
		return nil, "", fmt.Errorf("ảnh lớn hơn %d byte", maxPhotoBytes)
	}
	_, ext, err := imageType(data)
	return data, ext, err
}

// storeFile ghi không nén (JPEG nén nữa chỉ tốn CPU) và ghi sẵn cỡ cùng CRC vào đầu
// mục: một số trình giải nén không đọc được mục Store để cỡ ở phía sau.
func storeFile(zw *zip.Writer, name string, data []byte, at time.Time) error {
	fh := &zip.FileHeader{
		Name: name, Method: zip.Store, Flags: flagUTF8Name,
		CreatorVersion: zipVersion2, ReaderVersion: zipVersion2,
		CRC32:            crc32.ChecksumIEEE(data),
		CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data)),
	}
	fh.SetModTime(at) // CreateRaw không tự đổi Modified sang trường ngày của ZIP.
	w, err := zw.CreateRaw(fh)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func attachment(w http.ResponseWriter, contentType, filename string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
}

// stallWriter gia hạn ghi sau mỗi đoạn nhỏ: mạng chậm vẫn tải xong được, còn kết nối
// không nhận thêm byte nào thì bị cắt.
type stallWriter struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	stall time.Duration
	err   error
}

func (h *Handler) stallWriter(w http.ResponseWriter) *stallWriter {
	return &stallWriter{w: w, rc: http.NewResponseController(w), stall: h.stall}
}

func (s *stallWriter) Write(b []byte) (int, error) {
	n := 0
	for len(b) > 0 && s.err == nil {
		part := b[:min(len(b), 64<<10)]
		_ = s.rc.SetWriteDeadline(time.Now().Add(s.stall))
		var m int
		m, s.err = s.w.Write(part)
		n += m
		b = b[m:]
	}
	return n, s.err
}

func (s *stallWriter) flush() {
	if s.err != nil {
		return
	}
	_ = s.rc.SetWriteDeadline(time.Now().Add(s.stall))
	if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.err = err
	}
}

// clear gỡ hạn ghi: kết nối keep-alive còn dùng cho request sau, và net/http không tự
// đặt lại khi server không có WriteTimeout. Không gọi khi bỏ dở: lúc đóng kết nối còn
// một lần ghi nữa, và nó cần hạn này.
func (s *stallWriter) clear() {
	s.flush()
	_ = s.rc.SetWriteDeadline(time.Time{})
}

// nameSet cấp tên không trùng trong một ZIP. So sánh không phân biệt hoa thường vì
// Windows và macOS sẽ đè file này lên file kia lúc giải nén.
type nameSet map[string]int

func (s nameSet) take(base, ext string) string {
	name := base + ext
	key := strings.ToLower(name)
	if n, dup := s[key]; dup {
		for {
			n++
			name = fmt.Sprintf("%s-%d%s", base, n, ext)
			if _, taken := s[strings.ToLower(name)]; !taken {
				break
			}
		}
		s[key] = n
	}
	s[strings.ToLower(name)] = 1
	return name
}

func stripExt(name string) string {
	if i := strings.LastIndexByte(name, '.'); i > 0 && len(name)-i <= 6 {
		return name[:i]
	}
	return name
}

// safeName biến chữ do người dùng nhập thành tên file dùng được trên mọi hệ điều hành,
// không có đường dẫn. Trả rỗng khi không còn gì.
func safeName(v string) string {
	v = norm.NFC.String(strings.ToValidUTF8(v, "_"))
	v = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		case strings.ContainsRune(`/\<>:"|?*`, r):
			return '_'
		}
		return r
	}, v)
	v = strings.Trim(v, " .")
	if len(v) > maxNameBytes {
		cut := maxNameBytes
		for !utf8.RuneStart(v[cut]) {
			cut--
		}
		v = strings.TrimRight(v[:cut], " .")
	}
	device, _, _ := strings.Cut(strings.ToUpper(v), ".")
	device = strings.TrimSpace(device)
	switch device {
	case "CON", "PRN", "AUX", "NUL":
		return "_" + v
	}
	if len(device) == 4 && (strings.HasPrefix(device, "COM") || strings.HasPrefix(device, "LPT")) &&
		device[3] >= '0' && device[3] <= '9' {
		return "_" + v
	}
	return v
}
