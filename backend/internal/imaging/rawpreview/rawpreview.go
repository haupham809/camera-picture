// Package rawpreview tìm ảnh JPEG lớn nhất mà máy ảnh đã nhúng sẵn trong file RAW.
//
// Đây KHÔNG phải giải mã RAW: dữ liệu cảm biến không hề được đụng tới. Kết quả là tấm
// JPEG máy ảnh tự dựng lúc chụp, với màu và độ nén của máy.
//
// Đọc được ba kiểu vỏ: TIFF (NEF, NRW, ARW, DNG, CR2), ISO-BMFF (CR3) và RAF. Nhận
// dạng bằng nội dung chứ không bằng tên, vì app gửi định dạng của các hãng ngoài Nikon
// là "unknown".
//
// File đến từ người dùng, nên mọi offset, số đếm và kích thước trong đó đều bị coi là
// thù địch: số IFD, số box, số ứng viên và tổng số byte đọc đều có trần.
package rawpreview

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

var (
	// ErrUnsupported: không phải loại vỏ RAW nào mà package này đọc được.
	ErrUnsupported = errors.New("không nhận ra định dạng RAW")
	// ErrNoPreview: đúng là RAW nhưng không có JPEG nhúng nào dùng được.
	ErrNoPreview = errors.New("file RAW không có ảnh JPEG nhúng dùng được")
)

const (
	pageSize = 64 << 10
	// Phần cấu trúc của file thật nằm gọn trong vài trang. Trần này giữ cho file độc
	// không biến một lần xuất thành hàng nghìn lượt gọi object storage.
	maxPages      = 128
	maxIFDs       = 64
	maxIFDEntries = 1024
	maxSubIFDs    = 16
	maxBoxes      = 1024
	maxCandidates = 64
	maxSegments   = 256
)

// Limits loại các JPEG quá lớn NGAY LÚC CHỌN, để một bản nhỏ hơn vẫn được dùng.
type Limits struct {
	MaxBytes  int64
	MaxPixels int64
}

// Preview là vị trí của tấm JPEG trong file RAW.
type Preview struct {
	Offset, Length int64
	// Width và Height đọc từ chính JPEG, không từ thẻ của file RAW.
	Width, Height int
	// Orientation theo EXIF (1..8) lấy từ file RAW, 0 nếu RAW không ghi. JPEG nhúng
	// thường không mang thẻ này; nếu có thì thẻ của JPEG mới là thẻ đúng.
	Orientation int
}

func (p Preview) Pixels() int64 { return int64(p.Width) * int64(p.Height) }

// Find trả JPEG nhúng nhiều pixel nhất trong giới hạn. Chỉ đọc phần cấu trúc, không
// đọc thân ảnh.
//
// Lỗi không phải ErrUnsupported hay ErrNoPreview là lỗi đọc của r, đáng thử lại.
func Find(r io.ReaderAt, size int64, lim Limits) (Preview, error) {
	s := &scanner{r: r, size: size, lim: lim, pages: map[int64][]byte{}, tried: map[int64]bool{}}
	known := s.scan()
	// Lỗi đọc đi trước: chưa đọc hết mà kết luận "không có" là đoán.
	if s.err != nil {
		return Preview{}, fmt.Errorf("đọc file RAW: %w", s.err)
	}
	if !known {
		return Preview{}, ErrUnsupported
	}
	if s.best.Length == 0 {
		return Preview{}, ErrNoPreview
	}
	s.best.Orientation = s.orientation
	return s.best, nil
}

type scanner struct {
	r           io.ReaderAt
	size        int64
	lim         Limits
	pages       map[int64][]byte
	err         error // lỗi đọc đầu tiên
	tried       map[int64]bool
	boxes       int
	best        Preview
	orientation int
}

func (s *scanner) scan() (known bool) {
	head, ok := s.read(0, 16)
	if !ok {
		return false
	}
	switch {
	case string(head) == "FUJIFILMCCD-RAW ":
		s.raf()
	case string(head[4:12]) == "ftypcrx ":
		s.walk(0, s.size, s.cr3Top)
	default:
		return s.tiff(0, s.size, true)
	}
	return true
}

// read trả đúng n byte tại off, hoặc ok=false khi vùng đó ra ngoài file, khi hết ngân
// sách đọc, hoặc khi r lỗi (lúc đó s.err được đặt).
func (s *scanner) read(off, n int64) (data []byte, ok bool) {
	if s.err != nil || off < 0 || n < 0 || off > s.size || n > s.size-off {
		return nil, false
	}
	out := make([]byte, 0, n)
	for int64(len(out)) < n {
		at := off + int64(len(out))
		page := s.page(at / pageSize)
		if page == nil {
			return nil, false
		}
		page = page[at%pageSize:]
		out = append(out, page[:min(int64(len(page)), n-int64(len(out)))]...)
	}
	return out, true
}

func (s *scanner) page(i int64) []byte {
	if p := s.pages[i]; p != nil {
		return p
	}
	if len(s.pages) >= maxPages {
		return nil
	}
	p := make([]byte, min(pageSize, s.size-i*pageSize))
	if n, err := s.r.ReadAt(p, i*pageSize); n < len(p) {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		s.err = err
		return nil
	}
	s.pages[i] = p
	return p
}

// consider ghi nhận một vùng được cho là JPEG nếu nó lớn hơn bản tốt nhất hiện có.
func (s *scanner) consider(off, length int64) {
	if off <= 0 || length <= 0 || off > s.size || length > s.size-off || length > s.lim.MaxBytes {
		return
	}
	if s.tried[off] || len(s.tried) >= maxCandidates {
		return
	}
	s.tried[off] = true
	w, h, ok := s.jpegSize(off, length)
	if !ok {
		return
	}
	p := Preview{Offset: off, Length: length, Width: w, Height: h}
	if px := p.Pixels(); px > 0 && px <= s.lim.MaxPixels && px > s.best.Pixels() {
		s.best = p
	}
}

// jpegSize đọc kích thước trong khung SOF.
//
// Chỉ nhận SOF0–SOF2, 8 bit: CR2, NEF và DNG giữ chính dữ liệu cảm biến dưới dạng JPEG
// lossless (SOF3), và nó thường là "JPEG" lớn nhất trong file.
func (s *scanner) jpegSize(off, length int64) (w, h int, ok bool) {
	end := off + length
	if b, ok := s.read(off, min(length, 3)); !ok || string(b) != "\xff\xd8\xff" {
		return 0, 0, false
	}
	pos := off + 2
	for range maxSegments {
		if end-pos < 4 {
			return 0, 0, false
		}
		b, ok := s.read(pos, 4)
		if !ok || b[0] != 0xFF {
			return 0, 0, false
		}
		marker, n := b[1], int64(binary.BigEndian.Uint16(b[2:]))
		switch {
		case marker == 0xFF: // byte đệm
			pos++
			continue
		case marker >= 0xC0 && marker <= 0xC2:
			if n < 8 || end-pos < 10 {
				return 0, 0, false
			}
			f, ok := s.read(pos+4, 6)
			if !ok || f[0] != 8 || (f[5] != 1 && f[5] != 3) {
				return 0, 0, false
			}
			return int(binary.BigEndian.Uint16(f[3:])), int(binary.BigEndian.Uint16(f[1:])), true
		case marker == 0xC4 || marker == 0xDB || marker == 0xDD || marker == 0xFE || marker >= 0xE0 && marker <= 0xEF:
			if n < 2 {
				return 0, 0, false
			}
			pos += 2 + n
		default: // SOF khác, SOS, EOI hoặc rác
			return 0, 0, false
		}
	}
	return 0, 0, false
}

// raf: phần đầu cố định của Fujifilm trỏ thẳng tới một JPEG đầy đủ có EXIF riêng.
func (s *scanner) raf() {
	if b, ok := s.read(84, 8); ok {
		s.consider(int64(binary.BigEndian.Uint32(b)), int64(binary.BigEndian.Uint32(b[4:])))
	}
}
