// Package delivery giữ hồ sơ giao ảnh của nhiếp ảnh gia: tên tác giả, dòng bản
// quyền, credit, liên hệ, điều khoản và giấy phép.
//
// Hồ sơ được nhúng vào mọi bản xuất JPEG (xem imaging/jpegmeta). Không có hồ sơ
// nghĩa là ảnh xuất ra giữ nguyên như trước, nên mọi trường đều tuỳ chọn.
package delivery

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrNotFound: người dùng chưa lưu hồ sơ nào. Tách khỏi hồ sơ rỗng đã lưu để
// phân biệt "chưa từng đặt" với "đặt rồi rồi xoá hết" khi cần.
var ErrNotFound = errors.New("chưa có hồ sơ giao ảnh")

// ErrInvalid bọc mọi lỗi nhập liệu. Câu trong lỗi hiển thị thẳng cho người dùng.
var ErrInvalid = errors.New("hồ sơ giao ảnh không hợp lệ")

// Giới hạn số KÝ TỰ (rune) mỗi trường. Đủ rộng cho tên studio và câu điều khoản
// thật, nhưng chặn body khổng lồ và bảo đảm XMP + IPTC luôn vừa một đoạn APP.
const (
	MaxCreator    = 100
	MaxCopyright  = 200
	MaxCredit     = 100
	MaxEmail      = 254 // độ dài địa chỉ email tối đa theo RFC 5321
	MaxWebsite    = 300
	MaxUsageTerms = 500
	MaxLicenseURL = 300
	MaxCaption    = 400
)

// Profile là hồ sơ giao ảnh của một người dùng. Tên trường JSON khớp với
// mobile/src/export/jpegMeta.ts và backend/internal/imaging/jpegmeta.Metadata.
type Profile struct {
	Creator    string `json:"creator"`
	Copyright  string `json:"copyright"`
	Credit     string `json:"credit"`
	Email      string `json:"email"`
	Website    string `json:"website"`
	UsageTerms string `json:"usageTerms"`
	LicenseURL string `json:"licenseUrl"`
	Caption    string `json:"caption"`
	// Provenance bật chữ ký nguồn gốc cho bản xuất phía máy chủ. Mặc định tắt
	// để ảnh xuất giữ nguyên từng byte như trước và để không ký khi chưa chủ ý.
	Provenance bool `json:"provenance"`
}

// IsEmpty báo mọi trường CHỮ đều rỗng. Cờ Provenance không tính: hồ sơ chỉ bật
// chữ ký vẫn chưa có gì để nhúng vào EXIF/XMP/IPTC.
func (p Profile) IsEmpty() bool {
	return p.Creator == "" && p.Copyright == "" && p.Credit == "" && p.Email == "" &&
		p.Website == "" && p.UsageTerms == "" && p.LicenseURL == "" && p.Caption == ""
}

type invalidError struct{ msg string }

func (e *invalidError) Error() string        { return e.msg }
func (e *invalidError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, args ...any) error {
	return &invalidError{msg: fmt.Sprintf(format, args...)}
}

// Normalize cắt khoảng trắng hai đầu rồi kiểm từng trường. Trả lỗi kèm câu nói
// rõ trường nào và sửa thế nào; không bao giờ chứa nội dung hồ sơ.
func Normalize(p Profile) (Profile, error) {
	p = Profile{
		Creator:    strings.TrimSpace(p.Creator),
		Copyright:  strings.TrimSpace(p.Copyright),
		Credit:     strings.TrimSpace(p.Credit),
		Email:      strings.TrimSpace(p.Email),
		Website:    strings.TrimSpace(p.Website),
		UsageTerms: strings.TrimSpace(p.UsageTerms),
		LicenseURL: strings.TrimSpace(p.LicenseURL),
		Caption:    strings.TrimSpace(p.Caption),
		Provenance: p.Provenance,
	}
	for _, f := range []struct {
		label string
		value string
		max   int
	}{
		{"Tác giả", p.Creator, MaxCreator},
		{"Bản quyền", p.Copyright, MaxCopyright},
		{"Credit", p.Credit, MaxCredit},
		{"Email liên hệ", p.Email, MaxEmail},
		{"Website", p.Website, MaxWebsite},
		{"Điều khoản sử dụng", p.UsageTerms, MaxUsageTerms},
		{"Đường dẫn giấy phép", p.LicenseURL, MaxLicenseURL},
		{"Mô tả ngắn", p.Caption, MaxCaption},
	} {
		if err := checkText(f.label, f.value, f.max); err != nil {
			return Profile{}, err
		}
	}
	if p.Email != "" && !validEmail(p.Email) {
		return Profile{}, invalid("Email liên hệ không đúng định dạng — ví dụ ten@studio.vn.")
	}
	if p.Website != "" && !validURL(p.Website) {
		return Profile{}, invalid("Website phải là địa chỉ đầy đủ bắt đầu bằng http:// hoặc https://.")
	}
	if p.LicenseURL != "" && !validURL(p.LicenseURL) {
		return Profile{}, invalid("Đường dẫn giấy phép phải là địa chỉ đầy đủ bắt đầu bằng http:// hoặc https://.")
	}
	return p, nil
}

func checkText(label, v string, maxRunes int) error {
	if v == "" {
		return nil
	}
	if !utf8.ValidString(v) {
		return invalid("%s chứa dữ liệu không phải UTF-8 hợp lệ.", label)
	}
	for _, r := range v {
		// Ký tự điều khiển, NUL và xuống dòng làm hỏng XMP/IPTC/EXIF hoặc làm rối
		// bố cục khi trình xem ảnh hiện chúng; U+FFFE/U+FFFF không hợp lệ trong XML.
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r == '\uFFFE' || r == '\uFFFF' {
			return invalid("%s không được chứa ký tự điều khiển hay xuống dòng.", label)
		}
	}
	if n := utf8.RuneCountInString(v); n > maxRunes {
		return invalid("%s tối đa %d ký tự (đang có %d).", label, maxRunes, n)
	}
	return nil
}

func validEmail(s string) bool {
	at := strings.IndexByte(s, '@')
	if at <= 0 || at != strings.LastIndexByte(s, '@') || at == len(s)-1 {
		return false
	}
	local, domain := s[:at], s[at+1:]
	if len(local) > 64 || len(domain) > 253 || !strings.Contains(domain, ".") {
		return false
	}
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return false
	}
	return !strings.ContainsAny(s, " \t<>\"'(),;:\\")
}

func validURL(s string) bool {
	if strings.ContainsAny(s, " \t") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

// Repo lưu hồ sơ giao ảnh. Mọi hàm nhận userID để không có đường nào đọc hay ghi
// mà quên chủ sở hữu.
type Repo interface {
	// Get trả ErrNotFound khi người dùng chưa lưu hồ sơ.
	Get(ctx context.Context, userID string) (Profile, error)
	// Put ghi đè hoặc tạo mới (upsert).
	Put(ctx context.Context, userID string, p Profile) error
}
