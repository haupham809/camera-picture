// Package jpegmeta nhúng thông tin giao ảnh của nhiếp ảnh gia vào JPEG: EXIF, XMP
// và IPTC-IIM.
//
// Thuần Go, không phụ thuộc package nào khác của dự án. Cùng một hồ sơ được ghi
// vào ba khối chuẩn để Lightroom, Capture One, Finder và các trang xem ảnh đều
// đọc được. Người dùng nhập tiếng Việt nên cả ba khối đều ghi UTF-8; IPTC khai
// báo điều đó bằng dataset 1:90 (ESC % G).
//
// Thứ tự đoạn sau khi chèn: SOI, APP0 JFIF (nếu có), APP1 Exif, APP1 XMP, APP13
// IPTC, rồi các đoạn còn lại (APP2 ICC nằm trong số đó) giữ nguyên thứ tự cũ,
// cuối cùng là dữ liệu ảnh.
package jpegmeta

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Metadata là những gì được nhúng vào file xuất. Tên trường khớp hồ sơ giao ảnh.
type Metadata struct {
	Creator    string // tác giả: EXIF Artist, XMP dc:creator, IPTC 2:80 By-line
	Copyright  string // XMP dc:rights, IPTC 2:116 Copyright Notice, EXIF Copyright
	Credit     string // XMP photoshop:Credit, IPTC 2:110 Credit
	Email      string // XMP Iptc4xmpCore:CreatorContactInfo/CiEmailWork
	Website    string // XMP Iptc4xmpCore:CreatorContactInfo/CiUrlWork
	UsageTerms string // XMP xmpRights:UsageTerms
	LicenseURL string // XMP xmpRights:WebStatement
	Caption    string // EXIF ImageDescription, XMP dc:description, IPTC 2:120 Caption/Abstract
}

// ErrTooLarge: hồ sơ dài tới mức không nhét vừa một đoạn APP của JPEG. Hồ sơ
// hợp lệ qua API không bao giờ tới đây; giới hạn này chặn người gọi trực tiếp.
var ErrTooLarge = errors.New("hồ sơ giao ảnh quá dài để nhúng vào JPEG")

const (
	// Độ dài đoạn JPEG gồm cả hai byte đếm chính nó: 65535 - 2.
	maxSegmentPayload = 65533
	// Chừa chỗ cho header APP1 (29 byte) trong giới hạn đoạn.
	maxXMPPacketBytes = maxSegmentPayload - 29
)

// Insert trả bản sao của jpeg có thêm các đoạn metadata. Metadata rỗng (hoặc chỉ
// có ký tự điều khiển) trả lại đúng từng byte của đầu vào.
//
// Đoạn EXIF/XMP/IPTC đã có trong đầu vào bị thay thế chứ không chồng thêm, nên
// gọi Insert hai lần cho ra cùng một file. Các đoạn APP khác — APP0 JFIF, APP2
// ICC, APP1 lạ — được giữ nguyên.
func Insert(jpeg []byte, m Metadata) ([]byte, error) {
	m = m.clean()
	if m.isZero() {
		return jpeg, nil
	}

	segs, rest, err := splitJPEG(jpeg)
	if err != nil {
		return nil, err
	}
	exif, err := buildExifSegment(m)
	if err != nil {
		return nil, err
	}
	xmp, err := buildXMPSegment(m)
	if err != nil {
		return nil, err
	}
	iptc, err := buildIPTCSegment(m)
	if err != nil {
		return nil, err
	}

	var app0, others [][]byte
	for _, s := range segs {
		switch {
		case isAPP0(s):
			app0 = append(app0, s)
		case isExif(s), isXMP(s), isExtendedXMP(s), isAdobeAPP13(s):
			// Thay bằng bản mới dựng từ hồ sơ hiện tại.
		default:
			others = append(others, s)
		}
	}

	size := 2 + len(rest)
	for _, s := range app0 {
		size += len(s)
	}
	for _, s := range others {
		size += len(s)
	}
	for _, s := range [][]byte{exif, xmp, iptc} {
		size += len(s)
	}

	out := make([]byte, 0, size)
	out = append(out, 0xFF, 0xD8)
	for _, s := range app0 {
		out = append(out, s...)
	}
	for _, s := range [][]byte{exif, xmp, iptc} {
		out = append(out, s...)
	}
	for _, s := range others {
		out = append(out, s...)
	}
	out = append(out, rest...)
	return out, nil
}

// IsEmpty báo không có gì để nhúng.
func (m Metadata) IsEmpty() bool { return m.clean().isZero() }

func (m Metadata) isZero() bool {
	return m.Creator == "" && m.Copyright == "" && m.Credit == "" && m.Email == "" &&
		m.Website == "" && m.UsageTerms == "" && m.LicenseURL == "" && m.Caption == ""
}

// clean bỏ ký tự điều khiển, ký tự ngoài XML 1.0 và byte UTF-8 hỏng khỏi mọi
// trường. Hồ sơ qua API đã bị từ chối những thứ này; ở đây để người gọi trực tiếp
// không bao giờ sinh ra file hỏng.
func (m Metadata) clean() Metadata {
	return Metadata{
		Creator:    cleanText(m.Creator),
		Copyright:  cleanText(m.Copyright),
		Credit:     cleanText(m.Credit),
		Email:      cleanText(m.Email),
		Website:    cleanText(m.Website),
		UsageTerms: cleanText(m.UsageTerms),
		LicenseURL: cleanText(m.LicenseURL),
		Caption:    cleanText(m.Caption),
	}
}

func cleanText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			continue // byte không phải UTF-8
		}
		if !safeRune(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// safeRune: ký tự hợp lệ theo XML 1.0, và không phải ký tự điều khiển C0/C1 mà
// EXIF/IPTC không an toàn. U+FFFE/U+FFFF cũng không hợp lệ trong XML.
func safeRune(r rune) bool {
	switch {
	case r < 0x20, r >= 0x7F && r <= 0x9F:
		return false
	case r == 0xFFFE || r == 0xFFFF, r >= 0xD800 && r <= 0xDFFF:
		return false
	case r > 0x10FFFF:
		return false
	}
	return true
}

func xmlEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !safeRune(r) {
			continue
		}
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func segment(marker byte, payload []byte) ([]byte, error) {
	if len(payload) > maxSegmentPayload {
		return nil, fmt.Errorf("%w (đoạn %d byte, tối đa %d)", ErrTooLarge, len(payload), maxSegmentPayload)
	}
	n := len(payload) + 2
	out := make([]byte, 0, n+2)
	out = append(out, 0xFF, marker, byte(n>>8), byte(n))
	out = append(out, payload...)
	return out, nil
}
