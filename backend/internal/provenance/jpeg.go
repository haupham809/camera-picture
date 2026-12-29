package provenance

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
)

// IsJPEG nhận dạng theo magic SOI. File có magic đúng nhưng phần sau hỏng vẫn
// được coi là "ảnh hỏng" (lý do corrupt), không phải "sai định dạng".
func IsJPEG(data []byte) bool {
	return len(data) >= 2 && data[0] == 0xFF && data[1] == 0xD8
}

// walkHeader duyệt các đoạn trước dữ liệu nén, dừng ở SOS hoặc EOI. Cùng quy
// tắc với backend/internal/imaging/jpegmeta: byte đệm 0xFF bị bỏ qua, marker
// không có độ dài (TEM, RST) được nhảy qua.
func walkHeader(data []byte, fn func(marker byte, seg, body []byte) error) error {
	if !IsJPEG(data) {
		return ErrNotJPEG
	}
	i := 2
	for {
		if i >= len(data) {
			return fmt.Errorf("%w: thiếu dữ liệu ảnh", ErrCorruptJPEG)
		}
		if data[i] != 0xFF {
			return fmt.Errorf("%w: thiếu dấu đoạn", ErrCorruptJPEG)
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return fmt.Errorf("%w: thiếu marker", ErrCorruptJPEG)
		}
		start := i - 1
		marker := data[i]
		if marker == 0x00 {
			return fmt.Errorf("%w: marker rỗng", ErrCorruptJPEG)
		}
		if marker == 0xDA || marker == 0xD9 {
			return nil
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			i++
			continue
		}
		if i+3 > len(data) {
			return fmt.Errorf("%w: thiếu độ dài đoạn", ErrCorruptJPEG)
		}
		n := int(binary.BigEndian.Uint16(data[i+1:]))
		if n < 2 || i+1+n > len(data) {
			return fmt.Errorf("%w: đoạn dài quá file", ErrCorruptJPEG)
		}
		seg := data[start : i+1+n]
		if err := fn(marker, seg, seg[4:]); err != nil {
			return err
		}
		i += 1 + n
	}
}

func isProvenanceSegment(marker byte, body []byte) bool {
	return marker == SegmentMarker && bytes.HasPrefix(body, []byte(SegmentPrefix))
}

// Embed chèn manifest vào một đoạn APP3 ngay trước dữ liệu nén, sau mọi đoạn
// metadata hiện có: APP0 JFIF vẫn đứng đầu, còn dữ liệu nén không đổi byte nào.
// Nếu file đã có manifest của ta thì nó bị thay thế, nên gọi lại cho ra cùng một file.
func Embed(data []byte, m Manifest) ([]byte, error) {
	raw, err := marshalManifest(m)
	if err != nil {
		return nil, err
	}
	payload := append([]byte(SegmentPrefix), raw...)
	if len(payload) > 65533 {
		return nil, ErrBadManifest
	}
	var before [][]byte
	var after []byte
	i := 2
	foundSOS := false
	for {
		if i >= len(data) {
			return nil, fmt.Errorf("%w: thiếu dữ liệu ảnh", ErrCorruptJPEG)
		}
		if data[i] != 0xFF {
			return nil, fmt.Errorf("%w: thiếu dấu đoạn", ErrCorruptJPEG)
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			return nil, fmt.Errorf("%w: thiếu marker", ErrCorruptJPEG)
		}
		start := i - 1
		marker := data[i]
		if marker == 0x00 {
			return nil, fmt.Errorf("%w: marker rỗng", ErrCorruptJPEG)
		}
		if marker == 0xDA || marker == 0xD9 {
			after = data[start:]
			foundSOS = true
			break
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			before = append(before, data[start:i+1])
			i++
			continue
		}
		if i+3 > len(data) {
			return nil, fmt.Errorf("%w: thiếu độ dài đoạn", ErrCorruptJPEG)
		}
		n := int(binary.BigEndian.Uint16(data[i+1:]))
		if n < 2 || i+1+n > len(data) {
			return nil, fmt.Errorf("%w: đoạn dài quá file", ErrCorruptJPEG)
		}
		seg := data[start : i+1+n]
		if !isProvenanceSegment(marker, seg[4:]) {
			before = append(before, seg)
		}
		i += 1 + n
	}
	if !foundSOS {
		return nil, fmt.Errorf("%w: thiếu dữ liệu nén", ErrCorruptJPEG)
	}

	seg := make([]byte, 0, 4+len(payload))
	seg = append(seg, 0xFF, SegmentMarker)
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(payload)+2))
	seg = append(seg, payload...)

	size := 2 + len(seg) + len(after)
	for _, s := range before {
		size += len(s)
	}
	out := make([]byte, 0, size)
	out = append(out, 0xFF, 0xD8)
	for _, s := range before {
		out = append(out, s...)
	}
	out = append(out, seg...)
	out = append(out, after...)
	return out, nil
}

// Extract đọc manifest của ta từ phần đầu JPEG. found=false khi không có đoạn
// nào; nhiều đoạn hoặc JSON hỏng là ErrBadManifest (sửa/cắt metadata phải thấy được).
func Extract(data []byte) (Manifest, bool, error) {
	var found [][]byte
	err := walkHeader(data, func(marker byte, _, body []byte) error {
		if isProvenanceSegment(marker, body) {
			found = append(found, body[len(SegmentPrefix):])
		}
		return nil
	})
	if err != nil {
		return Manifest{}, false, err
	}
	if len(found) == 0 {
		return Manifest{}, false, nil
	}
	if len(found) > 1 {
		return Manifest{}, true, fmt.Errorf("%w: có nhiều hơn một manifest", ErrBadManifest)
	}
	var m Manifest
	if err := json.Unmarshal(found[0], &m); err != nil {
		return Manifest{}, true, fmt.Errorf("%w: %v", ErrBadManifest, err)
	}
	return m, true, nil
}

func marshalManifest(m Manifest) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadManifest, err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
