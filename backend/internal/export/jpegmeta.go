package export

import (
	"bytes"
	"encoding/binary"
)

type jpegMeta struct {
	// orientation theo EXIF, 1..8. Mặc định 1.
	orientation int
	progressive bool
	// icc là các đoạn APP2 nguyên vẹn (cả marker), để chép sang file xuất.
	icc []byte
}

// scanJPEG đọc phần đầu file, dừng ở dữ liệu ảnh.
//
// Tự đọc vì image/jpeg bỏ qua cả ba thứ này: orientation (ảnh dọc sẽ nằm ngang),
// ICC profile (ảnh AdobeRGB sẽ nhạt đi), và việc file có phải progressive hay
// không (tốn bộ nhớ gấp nhiều lần khi giải mã). File hỏng thì trả những gì đọc
// được; image/jpeg sẽ là bên báo lỗi.
func scanJPEG(data []byte) jpegMeta {
	m := jpegMeta{orientation: 1}
	iccOK := false
	i := 2
	for i+4 <= len(data) && data[i] == 0xFF {
		marker := data[i+1]
		if marker == 0xFF { // byte đệm
			i++
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // SOS, EOI
			break
		}
		n := int(binary.BigEndian.Uint16(data[i+2:]))
		if n < 2 || i+2+n > len(data) {
			break
		}
		seg, body := data[i:i+2+n], data[i+4:i+2+n]
		switch marker {
		case 0xC2, 0xC6, 0xCA, 0xCE:
			m.progressive = true
		case 0xE1:
			if rest, ok := bytes.CutPrefix(body, []byte("Exif\x00\x00")); ok {
				if o := tiffOrientation(rest); o != 0 {
					m.orientation = o
				}
			}
		case 0xE2:
			if rest, ok := bytes.CutPrefix(body, []byte("ICC_PROFILE\x00")); ok && len(rest) > 2 {
				// Đoạn đầu mang header của profile. Chỉ giữ profile RGB: file xuất
				// luôn là RGB, gắn profile CMYK hay xám vào sẽ ra màu sai.
				if rest[0] == 1 {
					iccOK = len(rest) >= 22 && string(rest[18:22]) == "RGB "
				}
				m.icc = append(m.icc, seg...)
			}
		}
		i += 2 + n
	}
	if !iccOK {
		m.icc = nil
	}
	return m
}

// tiffOrientation đọc thẻ 0x0112 trong IFD0, trả 0 nếu không có hoặc hỏng.
func tiffOrientation(b []byte) int {
	if len(b) < 8 {
		return 0
	}
	var bo binary.ByteOrder
	switch string(b[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 0
	}
	// So bằng uint64 để offset rác gần 2³² không tràn thành số nhỏ hợp lệ.
	off := uint64(bo.Uint32(b[4:]))
	if off+2 > uint64(len(b)) {
		return 0
	}
	count := uint64(bo.Uint16(b[off:]))
	for k := uint64(0); k < count; k++ {
		e := off + 2 + k*12
		if e+12 > uint64(len(b)) {
			return 0
		}
		if bo.Uint16(b[e:]) == 0x0112 {
			if v := int(bo.Uint16(b[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 0
		}
	}
	return 0
}
