package jpegmeta

import (
	"bytes"
	"encoding/binary"
	"errors"
)

var errNotJPEG = errors.New("không phải file JPEG hợp lệ")

// splitJPEG tách phần đầu file thành các đoạn (cả marker) cho tới khi gặp SOS
// hoặc EOI; rest bắt đầu từ marker đó. Chỉ đọc phần đầu, không đụng dữ liệu nén.
func splitJPEG(j []byte) (segs [][]byte, rest []byte, err error) {
	if len(j) < 4 || j[0] != 0xFF || j[1] != 0xD8 {
		return nil, nil, errNotJPEG
	}
	i := 2
	for {
		if i >= len(j) {
			return nil, nil, errors.New("JPEG cụt: thiếu dữ liệu ảnh")
		}
		if j[i] != 0xFF {
			return nil, nil, errors.New("JPEG hỏng: thiếu dấu đoạn")
		}
		// Bỏ byte đệm 0xFF trước marker.
		for i < len(j) && j[i] == 0xFF {
			i++
		}
		if i >= len(j) {
			return nil, nil, errors.New("JPEG cụt: thiếu marker")
		}
		start := i - 1 // byte 0xFF ngay trước marker
		marker := j[i]
		if marker == 0x00 {
			return nil, nil, errors.New("JPEG hỏng: marker rỗng")
		}
		if marker == 0xDA || marker == 0xD9 { // SOS, EOI
			return segs, j[start:], nil
		}
		// Marker không có trường độ dài: TEM và các RST (bình thường chỉ nằm trong
		// dữ liệu nén, nhưng gặp ở đầu thì giữ nguyên).
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			segs = append(segs, j[start:i+1])
			i++
			continue
		}
		if i+3 > len(j) {
			return nil, nil, errors.New("JPEG cụt: thiếu độ dài đoạn")
		}
		n := int(binary.BigEndian.Uint16(j[i+1:]))
		if n < 2 || i+1+n > len(j) {
			return nil, nil, errors.New("JPEG hỏng: đoạn dài quá file")
		}
		segs = append(segs, j[start:i+1+n])
		i += 1 + n
	}
}

func body(seg []byte) []byte {
	if len(seg) < 4 {
		return nil
	}
	return seg[4:]
}

func isAPP0(seg []byte) bool { return len(seg) >= 4 && seg[1] == 0xE0 }

func isExif(seg []byte) bool {
	return len(seg) >= 4 && seg[1] == 0xE1 && bytes.HasPrefix(body(seg), []byte("Exif\x00\x00"))
}

func isXMP(seg []byte) bool {
	return len(seg) >= 4 && seg[1] == 0xE1 && bytes.HasPrefix(body(seg), []byte(xmpNamespace))
}

func isExtendedXMP(seg []byte) bool {
	return len(seg) >= 4 && seg[1] == 0xE1 &&
		bytes.HasPrefix(body(seg), []byte("http://ns.adobe.com/xmp/extension/\x00"))
}

func isAdobeAPP13(seg []byte) bool {
	return len(seg) >= 4 && seg[1] == 0xED && bytes.HasPrefix(body(seg), []byte("Photoshop 3.0\x00"))
}
