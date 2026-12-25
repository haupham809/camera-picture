package jpegmeta

import (
	"encoding/binary"
	"unicode/utf8"
)

// Giới hạn byte của từng dataset IPTC-IIM. Khuyến nghị gốc của IPTC tính theo
// ký tự 7-bit (By-line 32, Credit 32, Copyright 128, Caption 2000); tiếng Việt
// UTF-8 tốn 2–3 byte mỗi chữ nên nới các trường ngắn ra, còn Caption giữ 2000.
// Phần vượt bị cắt ở ranh giới ký tự; toàn bộ chữ vẫn còn nguyên trong XMP.
const (
	iptcMaxCreator   = 256
	iptcMaxCredit    = 256
	iptcMaxCopyright = 512
	iptcMaxCaption   = 2000
)

// ESC % G: IPTC-IIM record 1, dataset 90 — mọi dataset sau đây là UTF-8.
var iptcUTF8 = []byte{0x1B, 0x25, 0x47}

// buildIPTCSegment dựng APP13 chứa một resource Photoshop 3.0 id 0x0404 (IPTC-NAA).
func buildIPTCSegment(m Metadata) ([]byte, error) {
	creator := truncateUTF8(m.Creator, iptcMaxCreator)
	credit := truncateUTF8(m.Credit, iptcMaxCredit)
	copyright := truncateUTF8(m.Copyright, iptcMaxCopyright)
	caption := truncateUTF8(m.Caption, iptcMaxCaption)
	if creator == "" && credit == "" && copyright == "" && caption == "" {
		return nil, nil
	}

	iptc := make([]byte, 0, 96+len(creator)+len(credit)+len(copyright)+len(caption))
	iptc = append(iptc, 0x1C, 1, 90, 0, byte(len(iptcUTF8)))
	iptc = append(iptc, iptcUTF8...)
	add := func(dataset byte, v string) {
		if v == "" {
			return
		}
		n := len(v)
		iptc = append(iptc, 0x1C, 2, dataset, byte(n>>8), byte(n))
		iptc = append(iptc, v...)
	}
	// Tăng dần theo dataset cho giống thứ tự mọi trình ghi IPTC.
	add(80, creator)    // By-line
	add(110, credit)    // Credit
	add(116, copyright) // Copyright Notice
	add(120, caption)   // Caption/Abstract

	// "Photoshop 3.0\0" + 8BIM + id 0x0404 + tên resource rỗng (Pascal, đệm chẵn)
	// + kích thước 4 byte + dữ liệu (đệm chẵn nếu lẻ).
	payload := make([]byte, 0, 14+4+2+2+4+len(iptc)+1)
	payload = append(payload, "Photoshop 3.0\x00"...)
	payload = append(payload, "8BIM"...)
	payload = append(payload, 0x04, 0x04)
	payload = append(payload, 0x00, 0x00)
	payload = binary.BigEndian.AppendUint32(payload, uint32(len(iptc)))
	payload = append(payload, iptc...)
	if len(iptc)%2 == 1 {
		payload = append(payload, 0)
	}
	return segment(0xED, payload)
}

// truncateUTF8 cắt theo số byte nhưng không bao giờ cắt giữa một ký tự.
func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := 0
	for i, r := range s {
		size := utf8.RuneLen(r)
		if size < 0 {
			size = 1
		}
		if i+size > maxBytes {
			break
		}
		end = i + size
	}
	return s[:end]
}
