package tags

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

type goldenCase struct {
	Name  string   `json:"name"`
	In    []string `json:"in"`
	Want  []string `json:"want,omitempty"`
	Error bool     `json:"error,omitempty"`
}

func loadGolden(t *testing.T) []goldenCase {
	t.Helper()
	body, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatalf("đọc golden: %v", err)
	}
	var cases []goldenCase
	if err := json.Unmarshal(body, &cases); err != nil {
		t.Fatalf("giải mã golden: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("golden rỗng")
	}
	return cases
}

// TestGolden là nguồn luật chuẩn: bản TypeScript (preview/tags-test.ts) đọc
// ĐÚNG file này và phải ra cùng kết quả. Thêm ca ở đây thì cả hai bên cùng kiểm.
func TestGolden(t *testing.T) {
	for _, tc := range loadGolden(t) {
		t.Run(tc.Name, func(t *testing.T) {
			got, err := Normalize(tc.In)
			if tc.Error {
				if err == nil {
					t.Fatalf("nhận %v, muốn lỗi", got)
				}
				if err.Error() == "" {
					t.Fatal("lỗi không có thông báo")
				}
				return
			}
			if err != nil {
				t.Fatalf("lỗi bất ngờ: %v", err)
			}
			want := tc.Want
			if want == nil {
				want = []string{}
			}
			if got == nil {
				got = []string{}
			}
			if len(got) != len(want) {
				t.Fatalf("nhận %v, muốn %v", got, want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("nhận %v, muốn %v", got, want)
				}
			}
		})
	}
}

func TestErrorsAreClear(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want string
	}{
		{"rỗng", []string{""}, "rỗng"},
		{"chỉ khoảng trắng", []string{"   "}, "rỗng"},
		{"quá dài", []string{strings.Repeat("a", MaxRunes+1)}, "dài quá"},
		{"ký tự lạ", []string{"cưới/ảnh"}, "ký tự"},
		{"điều khiển", []string{"a\tb"}, "ký tự"},
		{"quá nhiều", manyTags(MaxPerImage + 1), "16"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Normalize(tc.in)
			if err == nil {
				t.Fatal("muốn lỗi")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("lỗi = %q, muốn chứa %q", err, tc.want)
			}
		})
	}
}

func TestEqualIgnoresOrderAndNil(t *testing.T) {
	if !Equal(nil, []string{}) || !Equal([]string{"b", "a"}, []string{"a", "b"}) {
		t.Error("cùng tập thẻ phải bằng nhau")
	}
	if Equal([]string{"a"}, []string{"a", "b"}) || Equal([]string{"a"}, []string{"b"}) {
		t.Error("tập thẻ khác nhau không được bằng nhau")
	}
}

func TestLimitsAreNotOffByOne(t *testing.T) {
	// 32 rune (kể cả chữ có dấu) hợp lệ; 33 thì không.
	long := strings.Repeat("ướ", MaxRunes/2)
	if utf8Len(long) != MaxRunes {
		t.Fatalf("ca thử dài %d rune, muốn %d", utf8Len(long), MaxRunes)
	}
	if got, err := Normalize([]string{long}); err != nil || len(got) != 1 {
		t.Fatalf("đúng %d rune phải hợp lệ: %v %v", MaxRunes, got, err)
	}
	if _, err := Normalize([]string{long + "a"}); err == nil {
		t.Fatal("quá một rune phải bị từ chối")
	}
	// Đúng 16 thẻ khác nhau hợp lệ; 17 thì không.
	if got, err := Normalize(manyTags(MaxPerImage)); err != nil || len(got) != MaxPerImage {
		t.Fatalf("đúng %d thẻ phải hợp lệ: %v %v", MaxPerImage, got, err)
	}
	if _, err := Normalize(manyTags(MaxPerImage + 1)); err == nil {
		t.Fatal("quá một thẻ phải bị từ chối")
	}
}

func utf8Len(s string) int {
	n := 0
	for range s {
		n++
	}
	return n
}

func manyTags(n int) []string {
	out := make([]string, n)
	for i := range out {
		// t00, t01... — khác nhau và không trùng sau chuẩn hoá.
		out[i] = "t" + string(rune('a'+i/26)) + string(rune('a'+i%26))
	}
	return out
}
