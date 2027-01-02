package legal

import (
	"html"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/migrations"
)

func get(t *testing.T, cfg Config, path string) *httptest.ResponseRecorder {
	t.Helper()
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestPages(t *testing.T) {
	full := Config{CompanyName: "Công ty <Thử>", CompanyAddress: "1 Đường Thử",
		SupportEmail: "hotro@example.com", DataLocation: "Nơi thử"}
	for _, name := range []string{"terms", "privacy", "support"} {
		rec := get(t, full, "/legal/"+name)
		body := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(body, "BẢN NHÁP") {
			t.Errorf("%s: %d, hoặc thiếu nhãn bản nháp", name, rec.Code)
		}
		if strings.Contains(body, "[CHƯA CÓ") {
			t.Errorf("%s: đủ cấu hình mà vẫn báo thiếu", name)
		}
		if !strings.Contains(body, "Công ty &lt;Thử&gt;") || strings.Contains(body, "<Thử>") {
			t.Errorf("%s: tên đơn vị thiếu hoặc không được escape", name)
		}
		if !strings.Contains(body, `href="mailto:hotro@example.com"`) {
			t.Errorf("%s: thiếu link email hỗ trợ", name)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "default-src 'none'") ||
			strings.Contains(csp, "unsafe") {
			t.Errorf("%s: CSP lỏng: %q", name, csp)
		}
	}
	if rec := get(t, full, "/legal/khac"); rec.Code != 404 {
		t.Errorf("trang lạ: %d", rec.Code)
	}
}

// Thiếu cấu hình phải lộ ra trên trang, không được im lặng hay tự bịa.
func TestMissingConfigIsVisible(t *testing.T) {
	cfg := Config{SupportEmail: "khong-phai-email"}
	if got := len(cfg.Missing()); got != 4 {
		t.Errorf("Missing() = %v", cfg.Missing())
	}
	body := get(t, cfg, "/legal/privacy").Body.String()
	for _, want := range []string{"tên đơn vị cung cấp", "địa chỉ đơn vị cung cấp", "email hỗ trợ", "nơi đặt máy chủ"} {
		if !strings.Contains(body, "[CHƯA CÓ: "+want+"]") {
			t.Errorf("không báo thiếu %q", want)
		}
	}
	if strings.Contains(body, "mailto:") {
		t.Error("có link mailto cho một email không hợp lệ")
	}
}

// disclosed nối mỗi bảng dữ liệu với câu nói về nó trong chính sách. Rỗng nghĩa là bảng
// không chứa dữ liệu của người dùng nào ngoài khoá nội bộ, kèm lý do.
var disclosed = map[string]string{
	"users":                     "Tài khoản:",
	"identities":                "mã định danh mà Apple hoặc Google cấp",
	"user_passwords":            "dạng băm (bcrypt)",
	"sessions_auth":             "bản băm của mã phiên",
	"auth_known_clients":        "mã băm ghép từ email và địa chỉ mạng",
	"auth_totp":                 "khoá bí mật đã mã hoá",
	"auth_totp_backup_codes":    "bản băm của mã dự phòng",
	"auth_totp_challenges":      "phiếu đăng nhập tạm",
	"auth_email_codes":          "Mã đặt lại mật khẩu và xác minh email",
	"clients":                   "Sổ khách hàng:",
	"sessions":                  "tên khách bạn nhập",
	"studio_members":            "Thành viên studio:",
	"studio_invites":            "Lời mời vào studio:",
	"images":                    "tên file, định dạng, dung lượng",
	"cameras":                   "hãng, đời máy, phiên bản firmware",
	"image_assets":              "ảnh xem trước JPEG và bản xuất",
	"image_edits":               "số sao, cờ",
	"image_edit_history":        "tối đa 50 phiên bản",
	"audit_events":              "Nhật ký hoạt động:",
	"presets":                   "thư viện preset chia sẻ trong studio",
	"ai_results":                "số đo độ nét",
	"jobs":                      "Việc xuất ảnh:",
	"export_recipes":            "Công thức xuất:",
	"album_branding":            "Thương hiệu album:",
	"delivery_profiles":         "Hồ sơ giao ảnh và logo:",
	"user_watermark_logos":      "Hồ sơ giao ảnh và logo:",
	"share_watermarks":          "Hồ sơ giao ảnh và logo:",
	"storage_links":             "mã truy cập dài hạn đã mã hoá",
	"storage_usage":             "dung lượng đã dùng",
	"entitlements":              "Giao dịch mua:",
	"gallery_shares":            "link album",
	"gallery_viewer_sessions":   "cookie mở khoá sống 4 giờ",
	"gallery_favourites":        "ảnh họ thích",
	"gallery_comments":          "tên và nhận xét họ tự nhập",
	"gallery_submissions":       "danh sách ảnh họ chốt",
	"gallery_submission_photos": "tên file của các ảnh đã chọn",
	"gallery_receipts":          "biên nhận giao ảnh",
	"photo_order_settings":      "Cấu hình bán hàng:",
	"photo_orders":              "đơn đặt ảnh",
	"photo_order_items":         "tên file và cỡ ảnh đặt in",
	"photo_payments":            "Đối soát chuyển khoản:",
	"gallery_hits":              "mã băm của địa chỉ mạng",
	"gallery_insights":          "tổng số lượt mở, lượt xem lại và tổng thời gian dừng",
	"storage_gc":                "", // hàng đợi xoá file: chỉ có khoá file và id tài khoản
	"retired_purchases":         "bản băm của mã giao dịch",
	"booking_settings":          "Cấu hình đặt lịch:",
	"booking_availability":      "Lịch làm việc:",
	"booking_working_hours":     "Khung làm việc trong tuần:",
	"booking_blackouts":         "Ngày và khung giờ nghỉ:",
	"booking_packages":          "Gói dịch vụ đặt lịch:",
	"booking_links":             "Link đặt lịch:",
	"booking_requests":          "Yêu cầu đặt lịch:",
}

// Thêm bảng mà quên chính sách là nói sai với người dùng, và không có gì khác nhắc.
func TestPrivacyCoversEveryTable(t *testing.T) {
	text := html.UnescapeString(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(
		get(t, Config{}, "/legal/privacy").Body.String(), ""))
	files, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatal("không đọc được migration", err)
	}
	create := regexp.MustCompile(`(?im)^\s*CREATE TABLE\s+(?:IF NOT EXISTS\s+)?(\w+)`)
	seen := map[string]bool{}
	for _, f := range files {
		sql, err := fs.ReadFile(migrations.FS, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range create.FindAllStringSubmatch(string(sql), -1) {
			table := m[1]
			seen[table] = true
			phrase, ok := disclosed[table]
			switch {
			case !ok:
				t.Errorf("%s tạo bảng %q mà chính sách quyền riêng tư chưa nói tới: thêm vào "+
					"web/privacy.html rồi khai trong `disclosed`; xem cả PrivacyInfo.xcprivacy", f, table)
			case !strings.Contains(text, phrase):
				t.Errorf("chính sách không còn câu %q nói về bảng %q", phrase, table)
			}
		}
	}
	for table := range disclosed {
		if !seen[table] {
			t.Errorf("`disclosed` nhắc bảng không tồn tại: %q", table)
		}
	}
}
