package rawpreview

import (
	"encoding/binary"
	"math"
)

// Hai box uuid của Canon. Cấu trúc CR3 không có tài liệu chính thức; phần dùng ở đây
// theo mô tả của cộng đồng tại github.com/lclevy/canon_cr3.
const (
	uuidCanon   = "\x85\xc0\xb6\x87\x82\x0f\x11\xe0\x81\x11\xf4\xce\x46\x2b\x6a\x48"
	uuidPreview = "\xea\xf4\x2b\x5e\x1c\x98\x4b\x88\xb9\xfb\xb7\xdc\x40\x6e\x4d\x16"
)

// box là phần thân của một box ISO-BMFF, không gồm header.
type box struct {
	kind     string
	off, end int64
}

// walk gọi visit cho từng box con trong [off, end).
func (s *scanner) walk(off, end int64, visit func(box)) {
	for end-off >= 8 && s.boxes < maxBoxes {
		s.boxes++
		h, ok := s.read(off, 8)
		if !ok {
			return
		}
		header, n := int64(8), int64(binary.BigEndian.Uint32(h))
		switch n {
		case 0: // kéo dài tới hết box cha
			n = end - off
		case 1:
			big, ok := s.read(off+8, 8)
			if !ok {
				return
			}
			v := binary.BigEndian.Uint64(big)
			if v > math.MaxInt64 {
				return
			}
			header, n = 16, int64(v)
		}
		if n < header || n > end-off {
			return
		}
		visit(box{string(h[4:8]), off + header, off + n})
		off += n
	}
}

func (s *scanner) cr3Top(b box) {
	switch b.kind {
	case "moov":
		s.walk(b.off, b.end, s.cr3Moov)
	case "uuid":
		if id, ok := s.read(b.off, 16); ok && string(id) == uuidPreview {
			// 8 byte không rõ nghĩa đứng giữa uuid và box PRVW.
			s.walk(b.off+24, b.end, func(p box) {
				if p.kind != "PRVW" {
					return
				}
				if n, ok := s.read(p.off+12, 4); ok {
					if length := int64(binary.BigEndian.Uint32(n)); length <= p.end-p.off-16 {
						s.consider(p.off+16, length)
					}
				}
			})
		}
	}
}

func (s *scanner) cr3Moov(b box) {
	switch b.kind {
	case "uuid":
		if id, ok := s.read(b.off, 16); ok && string(id) == uuidCanon {
			s.walk(b.off+16, b.end, func(c box) {
				if c.kind == "CMT1" {
					s.tiff(c.off, c.end-c.off, false)
				}
			})
		}
	case "trak":
		// JPEG nguyên cỡ là một track như dữ liệu cảm biến; consider phân biệt hai thứ
		// bằng nội dung.
		var off, length int64
		s.walk(b.off, b.end, func(c box) { s.cr3Track(c, &off, &length) })
		s.consider(off, length)
	}
}

// cr3Track lấy vị trí mẫu đầu tiên của track.
func (s *scanner) cr3Track(b box, off, length *int64) {
	switch b.kind {
	case "mdia", "minf", "stbl":
		s.walk(b.off, b.end, func(c box) { s.cr3Track(c, off, length) })
	case "stsz":
		h, ok := s.read(b.off, min(16, b.end-b.off))
		if !ok || len(h) < 12 || binary.BigEndian.Uint32(h[8:]) == 0 {
			return
		}
		*length = int64(binary.BigEndian.Uint32(h[4:]))
		// 0 nghĩa là mỗi mẫu một cỡ, ghi trong bảng ngay sau đó.
		if *length == 0 && len(h) == 16 {
			*length = int64(binary.BigEndian.Uint32(h[12:]))
		}
	case "stco":
		if h, ok := s.read(b.off, min(12, b.end-b.off)); ok && len(h) == 12 && binary.BigEndian.Uint32(h[4:]) > 0 {
			*off = int64(binary.BigEndian.Uint32(h[8:]))
		}
	case "co64":
		if h, ok := s.read(b.off, min(16, b.end-b.off)); ok && len(h) == 16 && binary.BigEndian.Uint32(h[4:]) > 0 {
			if v := binary.BigEndian.Uint64(h[8:]); v <= math.MaxInt64 {
				*off = int64(v)
			}
		}
	}
}
