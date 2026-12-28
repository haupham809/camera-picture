package clients

import (
	"strings"
	"testing"
)

func TestNormalizeAcceptsCommonFormats(t *testing.T) {
	got, err := Normalize("  Chị   Lan ", "+84 912 345 678", " Lan.Nguyen@Example.COM ", "  Gọi trước 1 giờ\r\nMang 2 váy  ")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Chị Lan" || got.Phone != "+84912345678" || got.Email != "lan.nguyen@example.com" ||
		got.Note != "Gọi trước 1 giờ\nMang 2 váy" {
		t.Errorf("chuẩn hoá sai: %+v", got)
	}
	for _, phone := range []string{"0912345678", "0912.345.678", "090-123-4567", "(028) 3822 1234", "+1 415 555 0100"} {
		if _, err := Normalize("A", phone, "", ""); err != nil {
			t.Errorf("từ chối số hợp lệ %q: %v", phone, err)
		}
	}
	for _, email := range []string{"", "a@example.com", "a.b+c@sub.example.vn"} {
		if _, err := Normalize("A", "", email, ""); err != nil {
			t.Errorf("từ chối email hợp lệ %q: %v", email, err)
		}
	}
}

func TestNormalizeRejectsBadInput(t *testing.T) {
	longName := strings.Repeat("a", MaxNameRunes+1)
	longNote := strings.Repeat("a", MaxNoteRunes+1)
	cases := []struct {
		name, phone, email, note string
	}{
		{"", "", "", ""},
		{"   ", "", "", ""},
		{longName, "", "", ""},
		{"A", "abc", "", ""},
		{"A", "123", "", ""},
		{"A", "+", "", ""},
		{"A", "12+3456789", "", ""},
		{"A", "+84 1234 5678 9012 3456", "", ""},
		{"A", "", "khong-phai-email", ""},
		{"A", "", "a@b", ""},
		{"A", "", "A <a@example.com>", ""},
		{"A", "", "", "x\x00y"},
		{"A", "", "", "x\x07y"},
		{"A", "", "", longNote},
	}
	for _, tc := range cases {
		if _, err := Normalize(tc.name, tc.phone, tc.email, tc.note); err == nil {
			t.Errorf("chấp nhận dữ liệu hỏng: %+v", tc)
		}
	}
}
