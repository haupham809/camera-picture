package main

import (
	"net/http/httptest"
	"testing"
)

func TestClientIP(t *testing.T) {
	for _, tc := range []struct{ header, want string }{
		{"", "192.0.2.1"},
		{"203.0.113.9", "203.0.113.9"},
		// Phần trước do người gọi tự khai: tin nó là cho họ đổi địa chỉ mỗi lần thử mật khẩu.
		{"1.1.1.1, 203.0.113.9", "203.0.113.9"},
		{"rac", "192.0.2.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil) // RemoteAddr = 192.0.2.1:1234
		if tc.header != "" {
			r.Header.Set("X-Forwarded-For", tc.header)
		}
		if got := clientIP(r, "X-Forwarded-For"); got != tc.want {
			t.Errorf("%q: %q, muốn %q", tc.header, got, tc.want)
		}
	}
}
