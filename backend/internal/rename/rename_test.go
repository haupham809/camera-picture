package rename

import (
	"strings"
	"testing"
	"time"
)

func at(y int, m time.Month, d, h, min, s int) time.Time {
	return time.Date(y, m, d, h, min, s, 0, time.UTC)
}

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"Đám cưới Minh & Lan":   "dam-cuoi-minh-lan",
		"Kỷ yếu 12A":            "ky-yeu-12a",
		"  Tiệc Cưới — 2026!! ": "tiec-cuoi-2026",
		"ĐỨC & HẠNH":            "duc-hanh",
		"Đà Lạt":                "da-lat",
		"___":                   "",
		"日本語":                   "",
		"Studio A--B":           "studio-a-b",
		"":                      "",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, muốn %q", in, got, want)
		}
	}
}

func TestSplitFilename(t *testing.T) {
	cases := []struct{ in, base, ext string }{
		{"DSC_0001.NEF", "DSC_0001", ".NEF"},
		{"DSC_0001", "DSC_0001", ""},
		{"a.tar.gz", "a.tar", ".gz"},
		{".hidden", ".hidden", ""},
		{"foo.", "foo.", ""},
		{"a.b", "a", ".b"},
	}
	for _, c := range cases {
		base, ext := SplitFilename(c.in)
		if base != c.base || ext != c.ext {
			t.Errorf("SplitFilename(%q) = (%q, %q), muốn (%q, %q)", c.in, base, ext, c.base, c.ext)
		}
	}
}

func TestEvalBasic(t *testing.T) {
	images := []Image{
		{ID: "b", Filename: "DSC_0002.NEF", CapturedAt: at(2026, 8, 24, 9, 0, 2)},
		{ID: "a", Filename: "DSC_0001.NEF", CapturedAt: at(2026, 8, 24, 9, 0, 1)},
	}
	Sort(images)
	start, err := NormalizeStart(nil)
	if err != nil || start != 1 {
		t.Fatalf("NormalizeStart(nil) = %d, %v", start, err)
	}
	got, err := Eval("{ten}-{ngay}-{so}", "Đám cưới Minh & Lan", start, images)
	if err != nil {
		t.Fatal(err)
	}
	want := []Change{
		{ID: "a", OldFilename: "DSC_0001.NEF", NewFilename: "dam-cuoi-minh-lan-20260824-0001.NEF"},
		{ID: "b", OldFilename: "DSC_0002.NEF", NewFilename: "dam-cuoi-minh-lan-20260824-0002.NEF"},
	}
	if len(got) != len(want) {
		t.Fatalf("nhận %d thay đổi, muốn %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("#%d = %+v, muốn %+v", i, got[i], want[i])
		}
	}
}

func TestSequencePaddingAndWidening(t *testing.T) {
	images := []Image{
		{ID: "1", Filename: "a.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 1)},
		{ID: "2", Filename: "b.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 2)},
		{ID: "3", Filename: "c.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 3)},
	}
	check := func(start int, want ...string) {
		t.Helper()
		got, err := Eval("{so}", "x", start, images)
		if err != nil {
			t.Fatal(err)
		}
		for i, w := range want {
			if got[i].NewFilename != w {
				t.Errorf("start=%d ảnh %d = %q, muốn %q", start, i, got[i].NewFilename, w)
			}
		}
	}
	check(98, "0098.NEF", "0099.NEF", "0100.NEF")
	check(9999, "9999.NEF", "10000.NEF", "10001.NEF")
	check(1, "0001.NEF", "0002.NEF", "0003.NEF")
}

func TestOriginalAndExtensions(t *testing.T) {
	images := []Image{
		{ID: "1", Filename: "IMG_1234.CR3", CapturedAt: at(2026, 1, 1, 0, 0, 1)},
		{ID: "2", Filename: "DSC_0002", CapturedAt: at(2026, 1, 1, 0, 0, 2)},
	}
	got, err := Eval("{ten}_{goc}", "Đà Lạt", 1, images)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].NewFilename != "da-lat_IMG_1234.CR3" {
		t.Errorf("giữ tên gốc + phần mở rộng: %q", got[0].NewFilename)
	}
	if got[1].NewFilename != "da-lat_DSC_0002" {
		t.Errorf("file không có mở rộng: %q", got[1].NewFilename)
	}

	// Luôn giữ phần mở rộng gốc, kể cả khi mẫu có vẻ đã có đuôi khác.
	got, err = Eval("{goc}.jpg", "x", 1, images[:1])
	if err != nil {
		t.Fatal(err)
	}
	if got[0].NewFilename != "IMG_1234.jpg.CR3" {
		t.Errorf("phần mở rộng luôn lấy từ file gốc, nhận %q", got[0].NewFilename)
	}
}

func TestUTCAndOrdering(t *testing.T) {
	// 23:30 giờ -04:00 là 03:30 UTC ngày hôm sau.
	zone := time.FixedZone("EDT", -4*3600)
	images := []Image{
		{ID: "z", Filename: "b.NEF", CapturedAt: time.Date(2026, 8, 24, 23, 30, 0, 0, zone)},
		{ID: "y", Filename: "a.NEF", CapturedAt: time.Date(2026, 8, 25, 3, 30, 0, 0, time.UTC)},
		{ID: "x", Filename: "a.NEF", CapturedAt: time.Date(2026, 8, 25, 3, 30, 0, 0, time.UTC)},
	}
	Sort(images)
	// Cùng thời điểm: xếp theo Filename rồi ID -> (a, x), (a, y), (b, z).
	got, err := Eval("{goc}-{ngay}-{so}", "s", 1, images)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a-20260825-0001.NEF", "a-20260825-0002.NEF", "b-20260825-0003.NEF"}
	ids := []string{"x", "y", "z"}
	for i, w := range want {
		if got[i].ID != ids[i] || got[i].NewFilename != w {
			t.Errorf("#%d = %+v, muốn id=%s tên=%q", i, got[i], ids[i], w)
		}
	}
}

func TestLiteralBraces(t *testing.T) {
	images := []Image{{ID: "1", Filename: "a.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 0)}}
	cases := map[string]string{
		"{{ten}}-{so}": "{ten}-0001.NEF",
		"a}}b":         "a}b.NEF",
		"{{{so}}}":     "{0001}.NEF",
		"{{{{":         "{{.NEF",
	}
	for pat, want := range cases {
		got, err := Eval(pat, "x", 1, images)
		if err != nil {
			t.Errorf("%q: %v", pat, err)
			continue
		}
		if got[0].NewFilename != want {
			t.Errorf("%q -> %q, muốn %q", pat, got[0].NewFilename, want)
		}
	}
}

func TestPatternErrors(t *testing.T) {
	images := []Image{{ID: "1", Filename: "a.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 0)}}
	bad := []string{
		"{tacgia}", // placeholder lạ
		"{TEN}",    // phân biệt hoa thường
		"{ten",     // thiếu ngoặc đóng
		"ten}",     // ngoặc đóng lẻ
		"{}",       // placeholder rỗng
		"{a{b}",    // lồng
		"",         // rỗng
		"   ",      // chỉ khoảng trắng
		"a/b",      // dấu phân cách đường dẫn
		`a\b`,      // dấu phân cách kiểu Windows
		"a\x00b",   // NUL
		"a\x01b",   // ký tự điều khiển
		"a\u0085b", // điều khiển C1
		"a/" + "{ten}",
	}
	for _, pat := range bad {
		if _, err := Eval(pat, "x", 1, images); err == nil {
			t.Errorf("mẫu %q phải bị từ chối", pat)
		}
	}
	// Tên buổi chụp không có ký tự ASCII -> {ten} cho ra rỗng.
	if _, err := Eval("{ten}", "日本語", 1, images); err == nil {
		t.Error("mẫu cho ra tên rỗng phải bị từ chối")
	}
	// File không có tên gốc (tên rỗng) -> {goc} rỗng.
	if _, err := Eval("{goc}", "x", 1, []Image{{ID: "1", Filename: "", CapturedAt: at(2026, 1, 1, 0, 0, 0)}}); err == nil {
		t.Error("{goc} rỗng phải bị từ chối")
	}
}

func TestLengthLimitCountsRunes(t *testing.T) {
	images := []Image{{ID: "1", Filename: "x", CapturedAt: at(2026, 1, 1, 0, 0, 0)}}
	ok := strings.Repeat("ệ", MaxNameLength) // 200 rune nhưng 600 byte
	if _, err := Eval(ok, "x", 1, images); err != nil {
		t.Errorf("200 ký tự (nhiều byte) phải hợp lệ: %v", err)
	}
	if _, err := Eval(strings.Repeat("ệ", MaxNameLength+1), "x", 1, images); err == nil {
		t.Error("201 ký tự phải bị từ chối")
	}
	// Phần mở rộng cũng tính vào độ dài cuối cùng.
	if _, err := Eval(strings.Repeat("a", MaxNameLength), "x", 1, images[:0]); err != nil {
		t.Errorf("200 ký tự phải hợp lệ: %v", err)
	}
	withExt := []Image{{ID: "1", Filename: "x.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 0)}}
	if _, err := Eval(strings.Repeat("a", MaxNameLength), "x", 1, withExt); err == nil {
		t.Error("200 ký tự + .NEF vượt giới hạn phải bị từ chối")
	}
}

func TestDuplicates(t *testing.T) {
	images := []Image{
		{ID: "1", Filename: "A.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 1)},
		{ID: "2", Filename: "B.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 2)},
	}
	if _, err := Eval("cung-ten", "x", 1, images); err == nil {
		t.Error("hai ảnh ra cùng tên phải bị từ chối")
	}
	// Cùng tên gốc -> {goc} trùng.
	same := []Image{
		{ID: "1", Filename: "A.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 1)},
		{ID: "2", Filename: "A.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 2)},
	}
	if _, err := Eval("{goc}", "x", 1, same); err == nil {
		t.Error("{goc} trùng tên phải bị từ chối")
	}
	// Khác phần mở rộng thì không trùng.
	diff := []Image{
		{ID: "1", Filename: "A.NEF", CapturedAt: at(2026, 1, 1, 0, 0, 1)},
		{ID: "2", Filename: "A.JPG", CapturedAt: at(2026, 1, 1, 0, 0, 2)},
	}
	if got, err := Eval("cung-ten", "x", 1, diff); err != nil || got[0].NewFilename != "cung-ten.NEF" || got[1].NewFilename != "cung-ten.JPG" {
		t.Errorf("khác đuôi phải khác tên: %+v %v", got, err)
	}
}

func TestStartValidation(t *testing.T) {
	one := new(int)
	*one = 1
	if got, err := NormalizeStart(one); err != nil || got != 1 {
		t.Errorf("start=1: %d %v", got, err)
	}
	for _, bad := range []int{0, -1, MaxStart + 1} {
		v := bad
		if _, err := NormalizeStart(&v); err == nil {
			t.Errorf("start=%d phải bị từ chối", bad)
		}
		if _, err := Eval("{so}", "x", bad, nil); err == nil {
			t.Errorf("Eval start=%d phải bị từ chối", bad)
		}
	}
	// Không có ảnh vẫn phải kiểm mẫu.
	if _, err := Eval("{tacgia}", "x", 1, nil); err == nil {
		t.Error("mẫu sai phải báo lỗi kể cả khi chưa có ảnh")
	}
	if got, err := Eval("{ten}-{so}", "x", 1, nil); err != nil || len(got) != 0 {
		t.Errorf("mẫu đúng, chưa có ảnh: %v %v", got, err)
	}
}
