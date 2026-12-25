package auth

import (
	"net/url"
	"strings"
	"testing"
	"time"
)

// Vectơ kiểm thử RFC 6238 Phụ lục B (HMAC-SHA1), cắt còn 6 chữ số cuối.
// Bí mật ASCII "12345678901234567890" = 20 byte đúng chuẩn RFC 4226.
const (
	rfcSecret   = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	rfcSecretAs = "12345678901234567890"
)

func TestRFC6238Vectors(t *testing.T) {
	key := []byte(rfcSecretAs)
	vectors := []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	}
	for _, v := range vectors {
		if got := hotpCode(key, uint64(v.unix/30)); got != v.want {
			t.Errorf("T=%d: mã = %q, muốn %q", v.unix, got, v.want)
		}
		got, err := TOTPCode(rfcSecret, time.Unix(v.unix, 0))
		if err != nil || got != v.want {
			t.Errorf("TOTPCode T=%d = %q, %v; muốn %q", v.unix, got, err, v.want)
		}
	}
}

func TestGenerateTOTPSecret(t *testing.T) {
	seen := map[string]bool{}
	for range 20 {
		s, err := GenerateTOTPSecret()
		if err != nil {
			t.Fatalf("GenerateTOTPSecret: %v", err)
		}
		if strings.Contains(s, "=") {
			t.Errorf("bí mật có padding: %q", s)
		}
		key, err := decodeTOTPSecret(s)
		if err != nil || len(key) != 20 {
			t.Errorf("giải mã %q = %d byte, %v; muốn 20 byte", s, len(key), err)
		}
		if seen[s] {
			t.Errorf("bí mật lặp lại: %q", s)
		}
		seen[s] = true
	}
}

func TestTOTPURI(t *testing.T) {
	uri := TOTPURI("hfoto", "minh@example.com", rfcSecret)
	u, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/hfoto:minh@example.com" {
		t.Errorf("URI = %q (path %q)", uri, u.Path)
	}
	q := u.Query()
	want := map[string]string{
		"secret": rfcSecret, "issuer": "hfoto", "algorithm": "SHA1", "digits": "6", "period": "30",
	}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s = %q, muốn %q", k, q.Get(k), v)
		}
	}
	if !strings.HasPrefix(uri, "otpauth://totp/hfoto:minh@example.com?") {
		t.Errorf("URI không đúng khuôn: %q", uri)
	}
}

func TestMatchTOTPSkewAndWatermark(t *testing.T) {
	key, err := decodeTOTPSecret(rfcSecret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1111111110, 0) // bước hiện tại 37037037
	cur := now.Unix() / 30

	cases := []struct {
		name   string
		offset int64
		used   int64
		ok     bool
		step   int64
	}{
		{"bước hiện tại", 0, cur - 2, true, cur},
		{"bước -1", -1, cur - 2, true, cur - 1},
		{"bước +1", 1, cur - 2, true, cur + 1},
		{"bước -2 ngoài cửa sổ", -2, cur - 5, false, 0},
		{"bước +2 ngoài cửa sổ", 2, cur - 5, false, 0},
		{"bước hiện tại đã dùng", 0, cur, false, 0},
		{"bước cũ hơn mốc", -1, cur, false, 0},
		{"cửa sổ nhỏ nhưng đã dùng", 1, cur + 1, false, 0},
	}
	for _, c := range cases {
		code, err := TOTPCode(rfcSecret, time.Unix((cur+c.offset)*30, 0))
		if err != nil {
			t.Fatal(err)
		}
		step, ok := matchTOTP(key, code, now, c.used)
		if ok != c.ok || step != c.step {
			t.Errorf("%s: step=%d ok=%v, muốn step=%d ok=%v", c.name, step, ok, c.step, c.ok)
		}
	}

	for _, bad := range []string{"", "12345", "1234567", "abcdef", "12 345", "12345a"} {
		if _, ok := matchTOTP(key, bad, now, 0); ok {
			t.Errorf("mã dị dạng %q được chấp nhận", bad)
		}
	}
}

func TestBackupCodeFormatAndDigest(t *testing.T) {
	plain, hashes, err := generateBackupCodes("u-1")
	if err != nil {
		t.Fatalf("generateBackupCodes: %v", err)
	}
	if len(plain) != 10 || len(hashes) != 10 {
		t.Fatalf("sinh %d mã / %d hash, muốn 10", len(plain), len(hashes))
	}
	seen := map[string]bool{}
	for i, c := range plain {
		if len(normalizeBackupCode(c)) != 16 {
			t.Errorf("mã %q dài %d ký tự sau chuẩn hoá, muốn 16", c, len(normalizeBackupCode(c)))
		}
		if strings.Count(c, "-") != 3 {
			t.Errorf("mã %q không chia nhóm 4-4-4-4", c)
		}
		if seen[c] {
			t.Errorf("mã trùng: %q", c)
		}
		seen[c] = true
		if len(hashes[i].Salt) != 16 || len(hashes[i].Hash) != 32 {
			t.Errorf("salt %d, hash %d byte", len(hashes[i].Salt), len(hashes[i].Hash))
		}
		// Bản gốc không nằm trong hash.
		if strings.Contains(string(hashes[i].Hash), normalizeBackupCode(c)) {
			t.Error("hash chứa mã thô")
		}
		// Chuẩn hoá chữ thường/khoảng trắng ra cùng digest.
		loose := strings.ToLower(strings.ReplaceAll(c, "-", " "))
		if string(backupCodeDigest("u-1", hashes[i].Salt, loose)) != string(hashes[i].Hash) {
			t.Errorf("mã %q dạng chữ thường/không gạch không khớp", c)
		}
		// Gắn userID: người khác dùng cùng mã + salt ra digest khác.
		if string(backupCodeDigest("u-2", hashes[i].Salt, c)) == string(hashes[i].Hash) {
			t.Error("digest không gắn userID")
		}
	}
}
