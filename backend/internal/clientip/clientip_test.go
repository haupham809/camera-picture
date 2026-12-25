package clientip

import "testing"

func TestBucket(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.1":             "192.0.2.1",
		"::ffff:192.0.2.1":      "192.0.2.1",
		"2001:db8:0:1::1":       "2001:db8:0:1::/64",
		"2001:db8:0:1:ff::2":    "2001:db8:0:1::/64",
		"2001:db8:0:2::1":       "2001:db8:0:2::/64",
		"fe80::1%en0":           "fe80::/64",
		"khong-phai-dia-chi-ip": "khong-phai-dia-chi-ip",
	} {
		if got := Bucket(in); got != want {
			t.Errorf("Bucket(%q) = %q, muốn %q", in, got, want)
		}
	}
}
