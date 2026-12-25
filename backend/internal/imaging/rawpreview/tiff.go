package rawpreview

import "encoding/binary"

const (
	tagCompression     = 0x0103
	tagPhotometric     = 0x0106
	tagStripOffsets    = 0x0111
	tagOrientation     = 0x0112
	tagStripByteCounts = 0x0117
	tagSubIFDs         = 0x014A
	tagJPEGOffset      = 0x0201
	tagJPEGLength      = 0x0202

	photometricCFA       = 32803
	photometricLinearRaw = 34892
)

// tiff duyệt cây IFD của khối TIFF bắt đầu tại base. Trả false nếu đó không phải TIFF.
//
// images=false chỉ lấy hướng ảnh: khối CMT1 của CR3 là TIFF nhưng không chứa ảnh.
func (s *scanner) tiff(base, size int64, images bool) bool {
	h, ok := s.read(base, 8)
	if !ok || size < 8 {
		return false
	}
	var bo binary.ByteOrder
	switch string(h[:4]) {
	case "II*\x00":
		bo = binary.LittleEndian
	case "MM\x00*":
		bo = binary.BigEndian
	default:
		return false
	}

	first := int64(bo.Uint32(h[4:]))
	queue := []int64{first}
	// seen chỉ tăng khi một IFD thực sự được đọc: IFD vòng hoặc trùng nhau phải tốn
	// hết hàng đợi, không được nạp lại chính nó mãi.
	seen := map[int64]bool{}
	for len(queue) > 0 && len(seen) < maxIFDs {
		off := queue[0]
		queue = queue[1:]
		if off < 8 || off >= size || seen[off] {
			continue
		}
		seen[off] = true
		d, ok := s.ifd(bo, base, off)
		if !ok {
			continue
		}
		if off == first {
			if o := d.one(tagOrientation); o >= 1 && o <= 8 {
				s.orientation = int(o)
			}
		}
		if !images {
			break
		}
		s.considerIFD(base, d)
		if len(queue) < maxIFDs {
			queue = append(queue, d.values(tagSubIFDs, maxSubIFDs)...)
			queue = append(queue, d.next)
		}
	}
	return true
}

func (s *scanner) considerIFD(base int64, d ifd) {
	if off := d.one(tagJPEGOffset); off > 0 {
		s.consider(base+off, d.one(tagJPEGLength))
	}
	// DNG nén mất dữ liệu giữ cả ảnh cảm biến dưới dạng JPEG 8 bit; nó giải mã được
	// nhưng ra màu sai hoàn toàn.
	if p := d.one(tagPhotometric); p == photometricCFA || p == photometricLinearRaw {
		return
	}
	// Ảnh chia nhiều dải thì mỗi dải là một JPEG riêng, không ghép lại thành file được.
	if c := d.one(tagCompression); c == 6 || c == 7 {
		if off := d.one(tagStripOffsets); off > 0 {
			s.consider(base+off, d.one(tagStripByteCounts))
		}
	}
}

type ifd struct {
	s       *scanner
	bo      binary.ByteOrder
	base    int64
	entries []byte
	next    int64
}

func (s *scanner) ifd(bo binary.ByteOrder, base, off int64) (ifd, bool) {
	b, ok := s.read(base+off, 2)
	if !ok {
		return ifd{}, false
	}
	n := int64(bo.Uint16(b))
	if n == 0 || n > maxIFDEntries {
		return ifd{}, false
	}
	entries, ok := s.read(base+off+2, n*12)
	if !ok {
		return ifd{}, false
	}
	d := ifd{s: s, bo: bo, base: base, entries: entries}
	// Thiếu con trỏ kế tiếp ở cuối file thì IFD này vẫn dùng được.
	if b, ok := s.read(base+off+2+n*12, 4); ok {
		d.next = int64(bo.Uint32(b))
	}
	return d, true
}

// one trả giá trị của thẻ có đúng một phần tử, 0 nếu thiếu hoặc có nhiều hơn.
func (d ifd) one(tag uint16) int64 {
	if v := d.values(tag, 1); len(v) == 1 {
		return v[0]
	}
	return 0
}

// values trả các số nguyên của thẻ, nil nếu thiếu, sai kiểu hoặc quá limit phần tử.
func (d ifd) values(tag uint16, limit int64) []int64 {
	for e := d.entries; len(e) >= 12; e = e[12:] {
		if d.bo.Uint16(e) != tag {
			continue
		}
		var width int64
		switch d.bo.Uint16(e[2:]) {
		case 3: // SHORT
			width = 2
		case 4, 13: // LONG, IFD
			width = 4
		default:
			return nil
		}
		count := int64(d.bo.Uint32(e[4:]))
		if count == 0 || count > limit {
			return nil
		}
		data := e[8:12]
		if count*width > 4 {
			var ok bool
			if data, ok = d.s.read(d.base+int64(d.bo.Uint32(data)), count*width); !ok {
				return nil
			}
		}
		out := make([]int64, count)
		for i := range out {
			if width == 2 {
				out[i] = int64(d.bo.Uint16(data[i*2:]))
			} else {
				out[i] = int64(d.bo.Uint32(data[i*4:]))
			}
		}
		return out
	}
	return nil
}
