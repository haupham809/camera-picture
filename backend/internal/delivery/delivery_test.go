package delivery_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/delivery/deliverytest"
	"github.com/hauph/camera/backend/internal/ids"
)

func TestMemRepoConformance(t *testing.T) {
	deliverytest.Run(t, func(*testing.T) (delivery.Repo, func() string) {
		return delivery.NewMemRepo(), ids.New
	})
}

func TestNormalizeTrimsAndAccepts(t *testing.T) {
	in := delivery.Profile{
		Creator:    "  Nguyễn Văn Ảnh  ",
		Copyright:  `© 2026 Studio "Ảnh" & <Bạn>`,
		Credit:     "Ảnh: Studio Việt",
		Email:      " anh@studio.vn ",
		Website:    "https://studio.vn/portfolio?x=1&y=2",
		UsageTerms: "Chỉ dùng cho mục đích cá nhân — không chỉnh sửa.",
		LicenseURL: "http://creativecommons.org/licenses/by-nc/4.0/",
		Caption:    "Ảnh cưới Đà Lạt 😀",
	}
	got, err := delivery.Normalize(in)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	want := in
	want.Creator, want.Email = "Nguyễn Văn Ảnh", "anh@studio.vn"
	if got != want {
		t.Errorf("Normalize = %+v\nmuốn %+v", got, want)
	}
	// Mọi trường rỗng là hợp lệ: người dùng bấm lưu sau khi xoá hết.
	empty, err := delivery.Normalize(delivery.Profile{})
	if err != nil || !empty.IsEmpty() {
		t.Errorf("rỗng: %+v, %v", empty, err)
	}
	// Chuỗi toàn khoảng trắng thành rỗng.
	spaces, err := delivery.Normalize(delivery.Profile{Creator: "   \t  "})
	if err != nil || !spaces.IsEmpty() {
		t.Errorf("toàn khoảng trắng: %+v, %v", spaces, err)
	}
	// Cờ chữ ký giữ nguyên khi chuẩn hoá và không làm hồ sơ thành "có trường chữ".
	prov, err := delivery.Normalize(delivery.Profile{Provenance: true})
	if err != nil || !prov.Provenance || !prov.IsEmpty() {
		t.Errorf("chỉ bật chữ ký: %+v, %v", prov, err)
	}
}

func TestNormalizeRuneLimits(t *testing.T) {
	// Chữ có dấu tốn nhiều byte nhưng giới hạn tính theo ký tự người dùng thấy.
	for _, tc := range []struct {
		name  string
		limit int
		label string
		set   func(p *delivery.Profile, s string)
	}{
		{"creator", delivery.MaxCreator, "Tác giả", func(p *delivery.Profile, s string) { p.Creator = s }},
		{"copyright", delivery.MaxCopyright, "Bản quyền", func(p *delivery.Profile, s string) { p.Copyright = s }},
		{"credit", delivery.MaxCredit, "Credit", func(p *delivery.Profile, s string) { p.Credit = s }},
		{"email", delivery.MaxEmail, "Email liên hệ", func(p *delivery.Profile, s string) { p.Email = s }},
		{"website", delivery.MaxWebsite, "Website", func(p *delivery.Profile, s string) { p.Website = s }},
		{"usageTerms", delivery.MaxUsageTerms, "Điều khoản sử dụng", func(p *delivery.Profile, s string) { p.UsageTerms = s }},
		{"licenseUrl", delivery.MaxLicenseURL, "Đường dẫn giấy phép", func(p *delivery.Profile, s string) { p.LicenseURL = s }},
		{"caption", delivery.MaxCaption, "Mô tả ngắn", func(p *delivery.Profile, s string) { p.Caption = s }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			atLimit := strings.Repeat("ệ", tc.limit)
			overLimit := strings.Repeat("ệ", tc.limit+1)
			switch tc.name {
			case "email":
				atLimit = strings.Repeat("a", 64) + "@" + strings.Repeat("d", 186) + ".vn" // 254 ký tự
				overLimit = "x" + atLimit
			case "website", "licenseUrl":
				const base = "https://studio.vn/"
				atLimit = base + strings.Repeat("a", tc.limit-len(base))
				overLimit = base + strings.Repeat("a", tc.limit+1-len(base))
			}
			var p delivery.Profile
			tc.set(&p, atLimit)
			if _, err := delivery.Normalize(p); err != nil {
				t.Fatalf("đúng %d ký tự phải nhận: %v", tc.limit, err)
			}
			var over delivery.Profile
			tc.set(&over, overLimit)
			_, err := delivery.Normalize(over)
			if !errors.Is(err, delivery.ErrInvalid) {
				t.Fatalf("quá %d ký tự: err = %v, muốn ErrInvalid", tc.limit, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.label) || !strings.Contains(msg, "tối đa") {
				t.Errorf("câu lỗi không nói rõ trường và giới hạn: %q", msg)
			}
		})
	}
}

func TestNormalizeRejectsUnsafeChars(t *testing.T) {
	for name, bad := range map[string]string{
		"NUL":        "Nguyễn\x00Văn",
		"xuống dòng": "dòng 1\ndòng 2",
		"CR":         "dòng 1\rdòng 2",
		"tab":        "a\tb",
		"chuông BEL": "a\x07b",
		"DEL":        "a\x7fb",
		"C1 NEL":     "a\u0085b",
		"U+2028":     "a\u2028b",
		"U+FFFE":     "a\uFFFEB",
		"UTF-8 hỏng": "a\xffb",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := delivery.Normalize(delivery.Profile{Caption: bad})
			if !errors.Is(err, delivery.ErrInvalid) {
				t.Fatalf("err = %v, muốn ErrInvalid", err)
			}
			if !strings.Contains(err.Error(), "Mô tả ngắn") {
				t.Errorf("câu lỗi không nói trường nào: %q", err.Error())
			}
		})
	}
	// Đủ mọi trường đều bị kiểm, không chỉ trường đầu tiên.
	fields := map[string]func(*delivery.Profile){
		"creator":    func(p *delivery.Profile) { p.Creator = "a\nb" },
		"copyright":  func(p *delivery.Profile) { p.Copyright = "a\nb" },
		"credit":     func(p *delivery.Profile) { p.Credit = "a\nb" },
		"email":      func(p *delivery.Profile) { p.Email = "a\nb" },
		"website":    func(p *delivery.Profile) { p.Website = "a\nb" },
		"usageTerms": func(p *delivery.Profile) { p.UsageTerms = "a\nb" },
		"licenseUrl": func(p *delivery.Profile) { p.LicenseURL = "a\nb" },
		"caption":    func(p *delivery.Profile) { p.Caption = "a\nb" },
	}
	for name, set := range fields {
		var p delivery.Profile
		set(&p)
		if _, err := delivery.Normalize(p); !errors.Is(err, delivery.ErrInvalid) {
			t.Errorf("%s có xuống dòng phải bị từ chối, nhận %v", name, err)
		}
	}
}

func TestNormalizeFormats(t *testing.T) {
	okEmails := []string{"a@b.vn", "ten.mau+anh@studio-anh.example.com", "x@y.co"}
	for _, e := range okEmails {
		if _, err := delivery.Normalize(delivery.Profile{Email: e}); err != nil {
			t.Errorf("email %q bị từ chối: %v", e, err)
		}
	}
	for _, e := range []string{"khong-phai-email", "@studio.vn", "a@", "a@b", "a@@b.vn", "a b@c.vn", "a@.vn", "a@b..vn", "a@b.vn.", ".a@b.vn", "a..b@c.vn", "<a@b.vn>"} {
		_, err := delivery.Normalize(delivery.Profile{Email: e})
		if !errors.Is(err, delivery.ErrInvalid) || !strings.Contains(err.Error(), "Email liên hệ") {
			t.Errorf("email %q: err = %v, muốn ErrInvalid kèm tên trường", e, err)
		}
	}
	for _, u := range []string{"http://studio.vn", "https://studio.vn/portfolio?x=1&y=2", "HTTPS://Studio.VN/a"} {
		if _, err := delivery.Normalize(delivery.Profile{Website: u}); err != nil {
			t.Errorf("website %q bị từ chối: %v", u, err)
		}
	}
	for _, u := range []string{"studio.vn", "ftp://studio.vn", "javascript:alert(1)", "https://", "https://studio vn", "//studio.vn"} {
		_, err := delivery.Normalize(delivery.Profile{Website: u})
		if !errors.Is(err, delivery.ErrInvalid) || !strings.Contains(err.Error(), "Website") {
			t.Errorf("website %q: err = %v", u, err)
		}
	}
	_, err := delivery.Normalize(delivery.Profile{LicenseURL: "creativecommons.org/licenses/by/4.0"})
	if !errors.Is(err, delivery.ErrInvalid) || !strings.Contains(err.Error(), "Đường dẫn giấy phép") {
		t.Errorf("licenseUrl thiếu scheme: err = %v", err)
	}
	// Lỗi không được lặp lại nội dung người dùng đã nhập.
	secret := "day-la-dia-chi-bi-mat@example.com"
	_, err = delivery.Normalize(delivery.Profile{Email: secret + " khong hop le"})
	if err != nil && strings.Contains(err.Error(), secret) {
		t.Errorf("câu lỗi lộ nội dung người dùng: %q", err.Error())
	}
}
