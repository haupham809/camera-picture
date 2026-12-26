package main

import (
	"maps"
	"strings"
	"testing"
)

func goodProduction() map[string]string {
	return map[string]string{
		"DATABASE_URL":       "postgres://hfoto:3f9a1c77e2b84d06a5c1@postgres:5432/hfoto?sslmode=disable",
		"STORAGE_SECRET_KEY": "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=",
		"MINIO_ENDPOINT":     "minio:9000",
		"MINIO_ACCESS_KEY":   "hfoto",
		"MINIO_SECRET_KEY":   "91be0c4d7fa2653e8b1c",
		"MINIO_PUBLIC_URL":   "https://files.example.com",
		"PUBLIC_BASE_URL":    "https://api.example.com",
		"CLIENT_IP_HEADER":   "X-Real-IP",
	}
}

func TestCheckProduction(t *testing.T) {
	check := func(m map[string]string) error { return checkProduction(func(k string) string { return m[k] }) }
	if err := check(goodProduction()); err != nil {
		t.Fatalf("cấu hình đúng bị từ chối: %v", err)
	}

	for _, tc := range []struct{ name, key, value, want string }{
		{"trong bộ nhớ", "DATABASE_URL", "", "DATABASE_URL"},
		{"mật khẩu dev", "DATABASE_URL", "postgres://camera:camera@db/camera", "DATABASE_URL"},
		{"không mật khẩu", "DATABASE_URL", "postgres://hfoto@db/hfoto", "DATABASE_URL"},
		{"dsn hỏng", "DATABASE_URL", "postgres://u:biMat123%zz@db/x", "DATABASE_URL"},
		{"thiếu khoá", "STORAGE_SECRET_KEY", "", "STORAGE_SECRET_KEY"},
		{"khoá ngắn", "STORAGE_SECRET_KEY", "YWJj", "STORAGE_SECRET_KEY"},
		{"khoá mẫu trong CI", "STORAGE_SECRET_KEY", "YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE=", "STORAGE_SECRET_KEY"},
		{"không kho file", "MINIO_ENDPOINT", "", "MINIO_ENDPOINT"},
		{"tài khoản dev", "MINIO_ACCESS_KEY", "devkey", "MINIO_ACCESS_KEY"},
		{"mật khẩu MinIO dev", "MINIO_SECRET_KEY", "devsecret123", "MINIO_SECRET_KEY"},
		{"mật khẩu MinIO lặp", "MINIO_SECRET_KEY", strings.Repeat("ab", 16), "MINIO_SECRET_KEY"},
		{"thiếu địa chỉ công khai", "MINIO_PUBLIC_URL", "", "MINIO_PUBLIC_URL"},
		{"kho file http", "MINIO_PUBLIC_URL", "http://files.example.com", "MINIO_PUBLIC_URL"},
		{"album http", "PUBLIC_BASE_URL", "http://api.example.com", "PUBLIC_BASE_URL"},
		{"thiếu PUBLIC_BASE_URL", "PUBLIC_BASE_URL", "", "PUBLIC_BASE_URL"},
		{"thiếu header địa chỉ", "CLIENT_IP_HEADER", "", "CLIENT_IP_HEADER"},
		{"hoá đơn Xcode tự ký", "APPLE_ENVIRONMENT", "Xcode", "APPLE_ENVIRONMENT"},
		{"hoá đơn Xcode chữ thường", "APPLE_ENVIRONMENT", "xcode", "APPLE_ENVIRONMENT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := maps.Clone(goodProduction())
			m[tc.key] = tc.value
			err := check(m)
			if err == nil {
				t.Fatal("được chấp nhận")
			}
			if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "\n") {
				t.Errorf("muốn đúng một lỗi nhắc tới %s, nhận: %v", tc.want, err)
			}
			if strings.Contains(err.Error(), "biMat123") {
				t.Errorf("lỗi làm lộ giá trị: %v", err)
			}
		})
	}

	// Trống trơn thì phải kể hết trong một lần.
	err := check(nil)
	for key := range goodProduction() {
		if !strings.Contains(err.Error(), key) {
			t.Errorf("không nhắc tới %s", key)
		}
	}
}

func TestAppEnv(t *testing.T) {
	for in, want := range map[string]string{"": "development", "development": "development", "production": "production"} {
		if got, err := appEnv(func(string) string { return in }); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	if _, err := appEnv(func(string) string { return "prod" }); err == nil {
		t.Error(`"prod" phải là lỗi, không được lặng lẽ thành development`)
	}
}
