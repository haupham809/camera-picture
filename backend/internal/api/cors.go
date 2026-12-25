package api

import (
	"net/http"
	"slices"
)

// CORS cho phép các origin trong danh sách gọi API từ trình duyệt.
//
// Mặc định không origin nào: app mobile không chịu ràng buộc CORS, chỉ bản xem thử
// trên web cần. Không hỗ trợ "*" — dấu đó trong danh sách chỉ là một chuỗi không
// khớp với origin nào.
//
// Không gửi Access-Control-Allow-Credentials: xác thực bằng Bearer token, không có
// cookie nào để trình duyệt đính kèm.
func CORS(origins []string, next http.Handler) http.Handler {
	if len(origins) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Đặt cả khi origin không được phép: thiếu nó, proxy có thể đem phản hồi đã
		// cache của origin này trả cho origin kia.
		w.Header().Add("Vary", "Origin")

		origin := r.Header.Get("Origin")
		if origin == "" || !slices.Contains(origins, origin) {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Expose-Headers", "ETag")

		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
