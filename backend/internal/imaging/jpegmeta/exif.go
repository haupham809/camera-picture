package jpegmeta

import "encoding/binary"

// buildExifSegment dựng APP1 Exif tối thiểu: TIFF little-endian, IFD0 chỉ có các
// thẻ chữ cần ghi. Không chép EXIF của nguồn vì bản xuất là file gửi khách và EXIF
// nguồn có thể chứa toạ độ GPS; Render cũng đã bỏ nó từ trước.
//
// Kiểu ASCII của EXIF vốn là 7-bit, nhưng mọi trình đọc phổ biến hiểu UTF-8 ở đây,
// và phần chữ có dấu đầy đủ luôn nằm trong XMP/IPTC.
func buildExifSegment(m Metadata) ([]byte, error) {
	type field struct {
		tag  uint16
		text string
	}
	// Thẻ phải xếp tăng dần theo mã: 0x010E, 0x013B, 0x8298.
	var fields []field
	if m.Caption != "" {
		fields = append(fields, field{0x010E, m.Caption}) // ImageDescription
	}
	if m.Creator != "" {
		fields = append(fields, field{0x013B, m.Creator}) // Artist
	}
	if m.Copyright != "" {
		fields = append(fields, field{0x8298, m.Copyright}) // Copyright
	}
	if len(fields) == 0 {
		return nil, nil
	}

	// Header TIFF (8) + số thẻ (2) + mỗi thẻ 12 + offset IFD kế tiếp (4).
	dataStart := 8 + 2 + 12*len(fields) + 4
	tiff := make([]byte, 0, dataStart+64)
	tiff = append(tiff, 'I', 'I')
	tiff = binary.LittleEndian.AppendUint16(tiff, 42)
	tiff = binary.LittleEndian.AppendUint32(tiff, 8)
	tiff = binary.LittleEndian.AppendUint16(tiff, uint16(len(fields)))

	var extra []byte
	for _, f := range fields {
		// Chuỗi ASCII kết thúc bằng NUL; độ dài đếm cả NUL.
		v := append([]byte(f.text), 0)
		tiff = binary.LittleEndian.AppendUint16(tiff, f.tag)
		tiff = binary.LittleEndian.AppendUint16(tiff, 2)
		tiff = binary.LittleEndian.AppendUint32(tiff, uint32(len(v)))
		var inline [4]byte
		if len(v) <= len(inline) {
			copy(inline[:], v)
			tiff = append(tiff, inline[:]...)
			continue
		}
		off := uint32(dataStart + len(extra))
		binary.LittleEndian.PutUint32(inline[:], off)
		tiff = append(tiff, inline[:]...)
		extra = append(extra, v...)
		if len(extra)%2 == 1 {
			// Offset phải chẵn; byte đệm không được tính vào count ở trên.
			extra = append(extra, 0)
		}
	}
	tiff = binary.LittleEndian.AppendUint32(tiff, 0) // không có IFD kế tiếp
	tiff = append(tiff, extra...)

	payload := make([]byte, 0, len("Exif\x00\x00")+len(tiff))
	payload = append(payload, "Exif\x00\x00"...)
	payload = append(payload, tiff...)
	return segment(0xE1, payload)
}
