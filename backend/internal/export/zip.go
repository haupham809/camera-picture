package export

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"mime"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	// maxRecipeZips giới hạn số ZIP công thức đang dựng cùng lúc trong một tiến trình:
	// thứ cần bảo vệ là RAM và bộ nhớ đệm phản hồi, không phải CPU kết xuất (đã có hàng đợi).
	maxRecipeZips = 2
	// maxVariantBytes: một bản xuất của công thức lớn hơn mức này coi như không đọc được.
	maxVariantBytes = 100 << 20
	// maxRecipeZipBytes chặn một ZIP khổng lồ giữ kết nối suốt nhiều giờ.
	maxRecipeZipBytes = 2 << 30
	// Server không có WriteTimeout cho từng mảnh; mốc này cắt kết nối khách ngừng nhận.
	recipeZipStall     = 2 * time.Minute
	recipeZipMaxDur    = 2 * time.Hour
	zipUTF8Flag        = 0x800
	zipVersion2        = 20
	missingRecipeEntry = "THIEU.txt"
)

// exportRunZip gửi ZIP mọi bản đã kết xuất của một lượt công thức xuất.
//
// Chỉ đọc các file đã có trong kho; không kết xuất gì tại đây. Việc kết xuất chạy
// trong hàng đợi export sẵn có, nên HTTP không bị giữ cho tới lúc ảnh xong.
func (h *Handler) exportRunZip(w http.ResponseWriter, r *http.Request, userID, runID string) {
	if h.d.Objects == nil {
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "xuất ảnh phía máy chủ chưa được bật")
		return
	}
	jobs, err := h.d.Repo.RunJobs(r.Context(), userID, runID)
	if err != nil {
		h.failErr(w, err, "RunJobs")
		return
	}
	if len(jobs) == 0 {
		h.failErr(w, ErrNotFound, "RunJobs")
		return
	}
	for _, j := range jobs {
		if j.Status == StatusQueued || j.Status == StatusRunning {
			fail(w, http.StatusConflict, protocol.ErrCodeConflict,
				"bản xuất theo công thức chưa xong — hãy đợi các việc hoàn tất rồi tải lại")
			return
		}
	}

	select {
	case h.zips <- struct{}{}:
		defer func() { <-h.zips }()
	default:
		w.Header().Set("Retry-After", "60")
		fail(w, http.StatusTooManyRequests, protocol.ErrCodeRateLimited,
			"đang có nhiều lượt tải ZIP cùng lúc, hãy đợi vài phút rồi thử lại")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), recipeZipMaxDur)
	defer cancel()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": "cong-thuc-xuat.zip"}))
	out := &stallWriter{w: w, rc: http.NewResponseController(w), stall: recipeZipStall}
	out.flush()
	if err := h.writeRecipeZip(ctx, out, userID, jobs); err != nil {
		if r.Context().Err() == nil {
			h.d.Log.Warn("export: ngắt ZIP công thức xuất", "err", err)
		}
		panic(http.ErrAbortHandler)
	}
	out.clear()
}

func (h *Handler) writeRecipeZip(ctx context.Context, out *stallWriter, userID string, jobs []Job) error {
	ordered := append([]Job(nil), jobs...)
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if a.Payload.Folder != b.Payload.Folder {
			return a.Payload.Folder < b.Payload.Folder
		}
		if a.Payload.OutputName != b.Payload.OutputName {
			return a.Payload.OutputName < b.Payload.OutputName
		}
		if a.ImageID != b.ImageID {
			return a.ImageID < b.ImageID
		}
		return a.ID < b.ID
	})

	seen := map[string]bool{}
	zw := zip.NewWriter(out)
	var missing []string
	var total int64
	for _, j := range ordered {
		folder := j.Payload.Folder
		if folder == "" {
			folder = "cong-thuc"
		}
		name := j.Payload.OutputName
		if name == "" {
			suffix := j.ImageID
			if len(suffix) > 8 {
				suffix = suffix[len(suffix)-8:]
			}
			if suffix == "" {
				suffix = "anh"
			}
			name = "anh-" + suffix + ".jpg"
		}
		name = zipSafeName(name)
		path := takeZipName(seen, folder+"/"+name)
		if j.Status != StatusDone {
			reason := j.Error
			if reason == "" {
				reason = "chưa hoàn tất"
			}
			missing = append(missing, path+" — "+reason)
			continue
		}
		var res Result
		if err := json.Unmarshal(j.Result, &res); err != nil || res.StorageKey == "" {
			missing = append(missing, path+" — thiếu vị trí file đã xuất")
			continue
		}
		data, err := h.readVariant(ctx, userID, res.StorageKey)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			h.d.Log.Warn("export: không đọc được bản công thức xuất", "job", j.ID, "err", err)
			missing = append(missing, path+" — không đọc được file đã xuất")
			continue
		}
		total += int64(len(data))
		if total > maxRecipeZipBytes {
			return fmt.Errorf("ZIP vượt quá %d GB", maxRecipeZipBytes>>30)
		}
		if err := storeZipFile(zw, path, data, time.Now().UTC()); err != nil {
			return err
		}
		if err := zw.Flush(); err != nil {
			return err
		}
		out.flush()
		if out.err != nil {
			return out.err
		}
	}
	if len(missing) > 0 {
		text := "Các bản dưới đây chưa có trong ZIP. Hãy xuất lại hoặc báo nhiếp ảnh gia.\r\n\r\n" +
			strings.Join(missing, "\r\n") + "\r\n"
		name := takeZipName(seen, missingRecipeEntry)
		if err := storeZipFile(zw, name, []byte(text), time.Now().UTC()); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	out.flush()
	return out.err
}

func (h *Handler) readVariant(ctx context.Context, userID, storageKey string) ([]byte, error) {
	rc, err := h.d.Objects.Open(ctx, userID, storageKey)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxVariantBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxVariantBytes {
		return nil, errors.New("file quá lớn")
	}
	return data, nil
}

// storeZipFile ghi không nén và ghi sẵn cỡ cùng CRC ở đầu mục, như ZIP của album.
func storeZipFile(zw *zip.Writer, name string, data []byte, at time.Time) error {
	fh := &zip.FileHeader{
		Name: name, Method: zip.Store, Flags: zipUTF8Flag,
		CreatorVersion: zipVersion2, ReaderVersion: zipVersion2,
		CRC32:            crc32.ChecksumIEEE(data),
		CompressedSize64: uint64(len(data)), UncompressedSize64: uint64(len(data)),
	}
	fh.SetModTime(at)
	w, err := zw.CreateRaw(fh)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// takeZipName cấp đường dẫn không trùng trong ZIP, so không phân biệt hoa thường
// vì Windows/macOS sẽ ghi đè nhau lúc giải nén.
func takeZipName(seen map[string]bool, full string) string {
	if !seen[strings.ToLower(full)] {
		seen[strings.ToLower(full)] = true
		return full
	}
	dir, base := "", full
	if i := strings.LastIndexByte(full, '/'); i >= 0 {
		dir, base = full[:i+1], full[i+1:]
	}
	stem, ext := base, ""
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		stem, ext = base[:i], base[i:]
	}
	for n := 2; ; n++ {
		name := fmt.Sprintf("%s%s-%d%s", dir, stem, n, ext)
		if !seen[strings.ToLower(name)] {
			seen[strings.ToLower(name)] = true
			return name
		}
	}
}

// zipSafeName bỏ đường dẫn và ký tự điều khiển khỏi tên file trong ZIP.
func zipSafeName(v string) string {
	v = strings.ToValidUTF8(v, "_")
	v = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		case r == '/' || r == '\\':
			return '_'
		}
		return r
	}, v)
	v = strings.Trim(v, " .")
	if v == "" {
		return "anh.jpg"
	}
	return v
}

// stallWriter gia hạn ghi sau mỗi mảnh nhỏ như ZIP album: mạng chậm vẫn tải xong
// được, còn kết nối không nhận thêm byte nào thì bị cắt.
type stallWriter struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	stall time.Duration
	err   error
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

func (s *stallWriter) clear() {
	s.flush()
	_ = s.rc.SetWriteDeadline(time.Time{})
}
