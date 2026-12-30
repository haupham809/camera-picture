package booking

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)

func TestValidatePackage(t *testing.T) {
	ok := PackageInput{Name: "  Cưới   căn bản ", Description: " 2 giờ chụp\nngoài trời ", DurationMinutes: 120, Price: 3_000_000, Deposit: 500_000, Active: true}
	p, err := ValidatePackage(ok)
	if err != nil {
		t.Fatalf("gói hợp lệ bị từ chối: %v", err)
	}
	if p.Name != "Cưới   căn bản" || p.Description != "2 giờ chụp\nngoài trời" || p.Price != 3_000_000 || p.Deposit != 500_000 || !p.Active {
		t.Errorf("chuẩn hoá gói sai: %+v", p)
	}
	// Giá 0, cọc 0 và gói tắt hợp lệ.
	if _, err := ValidatePackage(PackageInput{Name: "Miễn phí", DurationMinutes: 30, Price: 0, Deposit: 0}); err != nil {
		t.Errorf("gói giá 0 bị từ chối: %v", err)
	}
	bad := []PackageInput{
		{Name: "", DurationMinutes: 60, Price: 100, Deposit: 0},
		{Name: "A", DurationMinutes: 0, Price: 100, Deposit: 0},
		{Name: "A", DurationMinutes: 1441, Price: 100, Deposit: 0},
		{Name: "A", DurationMinutes: 60, Price: -1, Deposit: 0},
		{Name: "A", DurationMinutes: 60, Price: 100, Deposit: -1},
		{Name: "A", DurationMinutes: 60, Price: 100, Deposit: 101},
		{Name: "A", DurationMinutes: 60, Price: maxPriceVND + 1, Deposit: 0},
		{Name: strings.Repeat("a", maxPackageName+1), DurationMinutes: 60, Price: 100},
		{Name: "A\x00", DurationMinutes: 60, Price: 100},
	}
	for i, in := range bad {
		if _, err := ValidatePackage(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("trường hợp sai %d: muốn ErrInvalid, nhận %v", i, err)
		}
	}
}

func TestValidateSettings(t *testing.T) {
	// Tắt/trống hợp lệ.
	if s, err := ValidateSettings(SettingsInput{}); err != nil || s.Complete() {
		t.Errorf("cấu hình trống phải hợp lệ và chưa đủ: %+v %v", s, err)
	}
	s, err := ValidateSettings(SettingsInput{
		BankBIN: " 970436 ", BankAccount: "0123456789", BankAccountName: " Nguyễn Văn Anh ", Message: " Ghi mã yêu cầu ",
	})
	if err != nil || !s.Complete() || s.BankBIN != "970436" || s.BankAccountName != "Nguyễn Văn Anh" || s.Message != "Ghi mã yêu cầu" {
		t.Errorf("cấu hình hợp lệ bị chuẩn hoá sai: %+v %v", s, err)
	}
	for _, in := range []SettingsInput{
		{BankBIN: "12345", BankAccount: "0123456789", BankAccountName: "A"},
		{BankBIN: "970436"},
		{BankBIN: "970436", BankAccount: "12ab", BankAccountName: "A"},
		{BankBIN: "970436", BankAccount: "0123456789", BankAccountName: ""},
		{BankBIN: "000000", BankAccount: "0123456789", BankAccountName: "A"},
		{BankAccountName: "A"},
		{BankBIN: "970436", BankAccount: "0123456789", BankAccountName: "A", Message: strings.Repeat("m", maxBookingMessage+1)},
	} {
		if _, err := ValidateSettings(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("cấu hình xấu %+v: muốn ErrInvalid, nhận %v", in, err)
		}
	}
}

func TestCleanGuestCustomer(t *testing.T) {
	c, err := cleanGuestCustomer(GuestCustomer{Name: "  Cô dâu Lan ", Phone: "090 123 4567", Email: " LAN@Example.COM ", Note: " giao chiều "})
	if err != nil || c.Name != "Cô dâu Lan" || c.Phone != "0901234567" || c.Email != "lan@example.com" || c.Note != "giao chiều" {
		t.Errorf("chuẩn hoá khách sai: %+v %v", c, err)
	}
	// Email tuỳ chọn; SĐT bắt buộc.
	if _, err := cleanGuestCustomer(GuestCustomer{Name: "Lan", Phone: "+84 912.345.678"}); err != nil {
		t.Errorf("khách không email bị từ chối: %v", err)
	}
	for _, in := range []GuestCustomer{
		{Name: "", Phone: "0901234567"},
		{Name: "Lan"},
		{Name: "Lan", Phone: "123"},
		{Name: "Lan", Phone: "090abc1234"},
		{Name: "Lan", Phone: "0901234567", Email: "khong-phai-email"},
		{Name: "Lan", Phone: "0901234567", Email: "a@b"},
		{Name: "Lan", Phone: "0901234567", Note: strings.Repeat("n", maxRequestNote+1)},
	} {
		if _, err := cleanGuestCustomer(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("khách %+v: muốn ErrInvalid, nhận %v", in, err)
		}
	}
}

func TestParseDesired(t *testing.T) {
	day, clock, err := parseDesired("2027-01-15", "09:30", t0)
	if err != nil || day.Format(dateLayout) != "2027-01-15" || clock != "09:30" {
		t.Errorf("ngày giờ hợp lệ: %v %q %v", day, clock, err)
	}
	// Hôm nay hợp lệ; giờ rỗng hợp lệ.
	if _, _, err := parseDesired("2026-12-30", "", t0); err != nil {
		t.Errorf("hôm nay phải hợp lệ: %v", err)
	}
	for _, bad := range [][2]string{
		{"", ""},
		{"15/01/2027", ""},
		{"2026-12-29", ""},
		{"2028-02-01", ""},
		{"2027-01-15", "25:00"},
		{"2027-01-15", "9:5"},
		{"2027-01-15", "09:30:00"},
	} {
		if _, _, err := parseDesired(bad[0], bad[1], t0); !errors.Is(err, ErrInvalid) {
			t.Errorf("parseDesired(%q,%q): muốn ErrInvalid, nhận %v", bad[0], bad[1], err)
		}
	}
	r := BookingRequest{DesiredDate: time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), DesiredTime: "14:45"}
	if got := r.DesiredStart(); got.Format("2006-01-02 15:04") != "2027-01-15 14:45" {
		t.Errorf("DesiredStart = %v", got)
	}
	r.DesiredTime = ""
	if got := r.DesiredStart(); got.Hour() != 0 || got.Day() != 15 {
		t.Errorf("DesiredStart không giờ = %v", got)
	}
}

func TestTransitionsAndCodes(t *testing.T) {
	if !canTransition(StatusPending, StatusConfirmed) || !canTransition(StatusPending, StatusCancelled) ||
		!canTransition(StatusConfirmed, StatusCompleted) || !canTransition(StatusConfirmed, StatusCancelled) {
		t.Error("thiếu chuyển trạng thái hợp lệ")
	}
	for _, pair := range [][2]RequestStatus{
		{StatusPending, StatusCompleted}, {StatusCancelled, StatusConfirmed},
		{StatusCompleted, StatusCancelled}, {StatusCancelled, StatusCompleted},
	} {
		if canTransition(pair[0], pair[1]) {
			t.Errorf("không được chuyển %s → %s", pair[0], pair[1])
		}
	}
	for _, s := range []string{"pending", "confirmed", "cancelled", "completed"} {
		if _, ok := validStatus(s); !ok {
			t.Errorf("trạng thái hợp lệ %q bị từ chối", s)
		}
	}
	if _, ok := validStatus("preparing"); ok {
		t.Error("trạng thái lạ phải bị từ chối")
	}
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		code, err := newRequestCode()
		if err != nil {
			t.Fatal(err)
		}
		if !bookingCodeRe.MatchString(code) || seen[code] {
			t.Fatalf("mã yêu cầu sai/trùng: %q", code)
		}
		seen[code] = true
	}
	if ValidPackageID("") || ValidPackageID("Gói") || ValidPackageID("10x15 cm") || !ValidPackageID("10x15") {
		t.Error("ValidPackageID sai")
	}
}
