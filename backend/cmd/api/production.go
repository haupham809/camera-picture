package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/hauph/camera/backend/internal/billing/appstore"
)

const (
	envDevelopment = "development"
	envProduction  = "production"
)

// appEnv đọc APP_ENV. Giá trị lạ là lỗi chứ không lùi về development: gõ "prod" mà
// server lặng lẽ bỏ qua mọi phép kiểm thì tệ hơn là không có phép kiểm nào.
func appEnv(getenv func(string) string) (string, error) {
	switch v := strings.TrimSpace(getenv("APP_ENV")); v {
	case "", envDevelopment:
		return envDevelopment, nil
	case envProduction:
		return envProduction, nil
	default:
		return "", fmt.Errorf("APP_ENV=%q không hợp lệ, chỉ nhận %q hoặc %q", v, envDevelopment, envProduction)
	}
}

// checkProduction từ chối những cấu hình chỉ chấp nhận được trên máy phát triển.
//
// Ở development, thiếu cấu hình thì tính năng tự tắt. Ở production, cùng cách đó nghĩa là
// dữ liệu nằm trong RAM hoặc kho ảnh mở bằng mật khẩu in trong repo công khai.
//
// Trả về MỌI lỗi một lần để không phải sửa rồi khởi động lại từng lỗi. Thông báo chỉ nêu
// tên biến, không bao giờ nêu giá trị.
func checkProduction(getenv func(string) string) error {
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if dsn := get("DATABASE_URL"); dsn == "" {
		bad("thiếu DATABASE_URL: dữ liệu sẽ nằm trong bộ nhớ và mất khi tắt")
	} else if cfg, err := pgconn.ParseConfig(dsn); err != nil {
		bad("DATABASE_URL không hợp lệ")
	} else if weakSecret(cfg.Password) {
		bad("mật khẩu trong DATABASE_URL trống, quá ngắn hoặc là mật khẩu mẫu")
	}

	if key, err := base64.StdEncoding.DecodeString(get("STORAGE_SECRET_KEY")); err != nil || len(key) != 32 {
		bad("STORAGE_SECRET_KEY phải là base64 của đúng 32 byte (openssl rand -base64 32)")
	} else if distinct(string(key)) < 16 {
		// 32 byte ngẫu nhiên gần như không bao giờ có ít hơn 16 giá trị khác nhau; khoá
		// mẫu trong CI thì chỉ có một.
		bad("STORAGE_SECRET_KEY không ngẫu nhiên, hãy sinh bằng openssl rand -base64 32")
	}

	if get("MINIO_ENDPOINT") == "" {
		bad("thiếu MINIO_ENDPOINT: không có nơi lưu ảnh, xuất ảnh và album cho khách")
	}
	if u := get("MINIO_ACCESS_KEY"); u == "" || u == "devkey" || u == "minioadmin" {
		bad("MINIO_ACCESS_KEY trống hoặc là tên mẫu")
	}
	if weakSecret(get("MINIO_SECRET_KEY")) {
		bad("MINIO_SECRET_KEY trống, quá ngắn hoặc là mật khẩu mẫu")
	}
	// Điện thoại và trình duyệt của khách mở thẳng URL kho file; http thì ảnh đi trần
	// trên mạng, và trang album https bị trình duyệt chặn ảnh http.
	if pub := get("MINIO_PUBLIC_URL"); pub != "" {
		if !isHTTPS(pub) {
			bad("MINIO_PUBLIC_URL phải là https://")
		}
	} else if get("MINIO_USE_SSL") != "true" {
		bad("thiếu MINIO_PUBLIC_URL: URL tải ảnh sẽ trỏ tới địa chỉ nội bộ mà điện thoại không mở được")
	}

	if !isHTTPS(get("PUBLIC_BASE_URL")) {
		bad("PUBLIC_BASE_URL phải là https://")
	}
	if get("CLIENT_IP_HEADER") == "" {
		bad("thiếu CLIENT_IP_HEADER: mọi người dùng bị tính chung địa chỉ của proxy, một người gõ sai mật khẩu sẽ khoá tất cả")
	}
	if strings.EqualFold(get("APPLE_ENVIRONMENT"), appstore.EnvironmentXcode) {
		bad("APPLE_ENVIRONMENT không được là Xcode: hoá đơn do máy phát triển tự ký sẽ được chấp nhận")
	}
	return errors.Join(errs...)
}

func isHTTPS(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

func weakSecret(v string) bool {
	low := strings.ToLower(v)
	for _, s := range []string{"devsecret", "minioadmin", "changeme", "change-me", "password", "example"} {
		if strings.Contains(low, s) {
			return true
		}
	}
	return len(v) < 16 || distinct(v) < 8
}

func distinct(s string) int {
	seen := map[byte]bool{}
	for i := range len(s) {
		seen[s[i]] = true
	}
	return len(seen)
}
