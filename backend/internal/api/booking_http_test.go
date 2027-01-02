package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/booking"
)

// TestBookingStudioRoles kiểm ma trận quyền studio của khu đặt lịch qua đúng
// lớp authz: owner/editor quản lý, viewer chỉ đọc, thành viên thiếu quyền 403,
// người ngoài 404 như tài nguyên không tồn tại.
func TestBookingStudioRoles(t *testing.T) {
	env := newStudioEnv(t)
	repo := booking.NewMemRepo()
	if err := env.srv.SetBooking(booking.Deps{Repo: repo, PublicBaseURL: "http://book.test"}); err != nil {
		t.Fatal(err)
	}
	env.h = env.srv.Routes()
	roles := env.withRoles(t)
	owner, editor, viewer, outsider := roles.owner, roles.editor, roles.viewer, roles.outsider

	// Owner cấu hình + tạo gói + link.
	if rec := owner.do(t, "PUT", "/v1/me/booking/settings", map[string]any{
		"bankBin": "970436", "bankAccount": "0123456789", "bankAccountName": "NGUYEN VAN AN", "message": "Ghi mã",
	}); rec.Code != http.StatusOK {
		t.Fatalf("owner lưu cấu hình: %d %s", rec.Code, rec.Body.String())
	}
	pkgBody := map[string]any{"name": "Cưới căn bản", "description": "", "durationMinutes": 120, "price": 3000000, "deposit": 500000, "active": true}
	var pkg struct {
		ID string `json:"id"`
	}
	if rec := owner.do(t, "POST", "/v1/booking/packages", pkgBody); rec.Code != http.StatusCreated {
		t.Fatalf("owner tạo gói: %d %s", rec.Code, rec.Body.String())
	} else {
		pkg = decodeInto[struct {
			ID string `json:"id"`
		}](t, rec)
	}
	var link struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	if rec := owner.do(t, "POST", "/v1/booking/links", map[string]any{"title": "Đặt lịch", "expiresInDays": 7}); rec.Code != http.StatusCreated {
		t.Fatalf("owner tạo link: %d %s", rec.Code, rec.Body.String())
	} else {
		link = decodeInto[struct {
			ID    string `json:"id"`
			Token string `json:"token"`
			URL   string `json:"url"`
		}](t, rec)
	}
	if link.URL != "http://book.test/book/"+link.Token {
		t.Errorf("url link = %q", link.URL)
	}

	// Khách gửi yêu cầu qua trang công khai (không cần token đăng nhập).
	date := time.Now().UTC().AddDate(0, 0, 7).Format("2006-01-02")
	guestBody := map[string]any{
		"idempotencyKey": "api-booking-key-0001",
		"packageId":      pkg.ID,
		"customer":       map[string]any{"name": "Cô dâu Lan", "phone": "0900000001", "email": "lan@example.test", "note": "Chụp sáng"},
		"desiredDate":    date, "desiredTime": "09:30",
	}
	rec := do(t, env.h, "POST", "/book/"+link.Token+"/requests", guestBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("khách gửi yêu cầu: %d %s", rec.Code, rec.Body.String())
	}
	guest := decodeInto[struct {
		Request struct {
			Code string `json:"code"`
		} `json:"request"`
		Payment struct {
			Amount int64  `json:"amount"`
			VietQR string `json:"vietQr"`
		} `json:"payment"`
	}](t, rec)
	if guest.Request.Code == "" || guest.Payment.Amount != 500000 || guest.Payment.VietQR == "" {
		t.Fatalf("phản hồi khách thiếu mã/VietQR: %+v", guest)
	}
	rec = do(t, env.h, "GET", "/book/"+link.Token+"/requests/"+guest.Request.Code, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("khách tra cứu: %d %s", rec.Code, rec.Body.String())
	}

	var ownerList struct {
		Requests []struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		} `json:"requests"`
	}
	if rec := owner.do(t, "GET", "/v1/booking/requests", nil); rec.Code != http.StatusOK {
		t.Fatalf("owner danh sách yêu cầu: %d %s", rec.Code, rec.Body.String())
	} else {
		ownerList = decodeInto[struct {
			Requests []struct {
				ID   string `json:"id"`
				Code string `json:"code"`
			} `json:"requests"`
		}](t, rec)
	}
	if len(ownerList.Requests) != 1 || ownerList.Requests[0].Code != guest.Request.Code {
		t.Fatalf("owner không thấy yêu cầu của khách: %+v", ownerList)
	}
	reqID := ownerList.Requests[0].ID

	// Ba vai trò thành viên đều đọc được.
	for name, c := range map[string]*testClient{"owner": owner, "editor": editor, "viewer": viewer} {
		for _, path := range []string{"/v1/me/booking/settings", "/v1/me/booking/availability", "/v1/booking/packages", "/v1/booking/links", "/v1/booking/requests", "/v1/booking/requests/" + reqID} {
			if rec := c.do(t, "GET", path, nil); rec.Code != http.StatusOK {
				t.Errorf("%s đọc %s: %d %s", name, path, rec.Code, rec.Body.String())
			}
		}
	}

	// Viewer không ghi được gì: 403 forbidden.
	viewerWrites := []struct {
		method, path string
		body         any
	}{
		{"PUT", "/v1/me/booking/settings", map[string]any{"message": "x"}},
		{"PUT", "/v1/me/booking/availability", map[string]any{"timezone": "UTC", "stepMinutes": 60, "capacity": 1, "holdHours": 24, "daysAhead": 7}},
		{"POST", "/v1/booking/packages", pkgBody},
		{"PUT", "/v1/booking/packages/" + pkg.ID, pkgBody},
		{"DELETE", "/v1/booking/packages/" + pkg.ID, nil},
		{"POST", "/v1/booking/links", map[string]any{"title": "x"}},
		{"PATCH", "/v1/booking/links/" + link.ID, map[string]any{"enabled": false}},
		{"DELETE", "/v1/booking/links/" + link.ID, nil},
		{"POST", "/v1/booking/requests/" + reqID + "/status", map[string]any{"status": "confirmed"}},
		{"PUT", "/v1/booking/requests/" + reqID + "/deposit", map[string]any{"paid": true}},
		{"POST", "/v1/booking/requests/" + reqID + "/convert", nil},
	}
	for _, w := range viewerWrites {
		if rec := viewer.do(t, w.method, w.path, w.body); rec.Code != http.StatusForbidden || decodeInto[map[string]any](t, rec)["code"] != "forbidden" {
			t.Errorf("viewer %s %s: %d %s, muốn 403 forbidden", w.method, w.path, rec.Code, rec.Body.String())
		}
	}

	// Editor quản lý được gói/link/yêu cầu trong studio của owner.
	if rec := editor.do(t, "PUT", "/v1/me/booking/settings", map[string]any{
		"bankBin": "970436", "bankAccount": "0123456789", "bankAccountName": "NGUYEN VAN AN", "message": "Ghi mã yêu cầu",
	}); rec.Code != http.StatusOK {
		t.Errorf("editor sửa cấu hình: %d %s", rec.Code, rec.Body.String())
	}
	availBody := map[string]any{
		"timezone": "Asia/Ho_Chi_Minh", "stepMinutes": 30, "capacity": 2, "holdHours": 12, "daysAhead": 14,
		"slotsEnabled": true,
		"workingHours": []map[string]any{{"weekday": 1, "startTime": "09:00", "endTime": "12:00"}},
		"blackouts":    []map[string]any{{"date": "2027-01-01", "reason": "Nghỉ"}},
	}
	if rec := editor.do(t, "PUT", "/v1/me/booking/availability", availBody); rec.Code != http.StatusOK {
		t.Errorf("editor lưu lịch làm việc: %d %s", rec.Code, rec.Body.String())
	}
	if rec := owner.do(t, "GET", "/v1/me/booking/availability", nil); rec.Code != http.StatusOK {
		t.Errorf("owner đọc lịch làm việc: %d %s", rec.Code, rec.Body.String())
	} else {
		got := decodeInto[map[string]any](t, rec)
		if got["capacity"] != float64(2) || got["slotsEnabled"] != true || got["timezone"] != "Asia/Ho_Chi_Minh" {
			t.Errorf("editor ghi không vào studio owner: %v", got)
		}
	}
	if rec := editor.do(t, "POST", "/v1/booking/packages", map[string]any{
		"name": "Ngoại cảnh", "durationMinutes": 90, "price": 2000000, "deposit": 0, "active": true,
	}); rec.Code != http.StatusCreated {
		t.Errorf("editor tạo gói: %d %s", rec.Code, rec.Body.String())
	}
	if rec := editor.do(t, "POST", "/v1/booking/requests/"+reqID+"/status", map[string]any{"status": "confirmed"}); rec.Code != http.StatusOK {
		t.Errorf("editor xác nhận yêu cầu: %d %s", rec.Code, rec.Body.String())
	}
	if rec := editor.do(t, "PUT", "/v1/booking/requests/"+reqID+"/deposit", map[string]any{"paid": true}); rec.Code != http.StatusOK {
		t.Errorf("editor xác nhận cọc: %d %s", rec.Code, rec.Body.String())
	}
	if rec := editor.do(t, "POST", "/v1/booking/requests/"+reqID+"/convert", nil); rec.Code != http.StatusOK {
		t.Errorf("editor tạo khách + buổi chụp: %d %s", rec.Code, rec.Body.String())
	}
	// Viewer vẫn đọc được yêu cầu đã xác nhận.
	viewerReq := decodeInto[map[string]any](t, viewer.do(t, "GET", "/v1/booking/requests/"+reqID, nil))
	if viewerReq["status"] != "confirmed" || viewerReq["depositPaid"] != true {
		t.Errorf("viewer đọc yêu cầu sau khi editor xác nhận: %v", viewerReq)
	}

	// Editor không truy cập được dữ liệu studio khác; người ngoài thấy tất cả như
	// không tồn tại (404 not_found), kể cả danh sách chỉ rỗng.
	for _, c := range []*testClient{outsider} {
		var outsiderList struct {
			Requests []any `json:"requests"`
			Packages []any `json:"packages"`
			Links    []any `json:"links"`
		}
		outsiderList = decodeInto[struct {
			Requests []any `json:"requests"`
			Packages []any `json:"packages"`
			Links    []any `json:"links"`
		}](t, c.do(t, "GET", "/v1/booking/requests", nil))
		if len(outsiderList.Requests) != 0 {
			t.Errorf("người ngoài thấy yêu cầu studio: %+v", outsiderList)
		}
		outsiderWrites := []struct {
			method, path string
			body         any
		}{
			{"PUT", "/v1/booking/packages/" + pkg.ID, pkgBody},
			{"DELETE", "/v1/booking/packages/" + pkg.ID, nil},
			{"PATCH", "/v1/booking/links/" + link.ID, map[string]any{"enabled": false}},
			{"DELETE", "/v1/booking/links/" + link.ID, nil},
			{"GET", "/v1/booking/requests/" + reqID, nil},
			{"POST", "/v1/booking/requests/" + reqID + "/status", map[string]any{"status": "confirmed"}},
			{"PUT", "/v1/booking/requests/" + reqID + "/deposit", map[string]any{"paid": true}},
			{"POST", "/v1/booking/requests/" + reqID + "/convert", nil},
		}
		for _, w := range outsiderWrites {
			rec := c.do(t, w.method, w.path, w.body)
			if rec.Code != http.StatusNotFound {
				t.Errorf("người ngoài %s %s: %d %s, muốn 404", w.method, w.path, rec.Code, rec.Body.String())
			}
			var e map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e["code"] != "not_found" {
				t.Errorf("người ngoài %s %s mã lỗi: %s", w.method, w.path, rec.Body.String())
			}
		}
		// Không đổi được gì trong studio (viewer đọc lại thấy nguyên trạng).
		var check struct {
			Status   string `json:"status"`
			Deposit  bool   `json:"depositPaid"`
			ClientID string `json:"clientId"`
		}
		check = decodeInto[struct {
			Status   string `json:"status"`
			Deposit  bool   `json:"depositPaid"`
			ClientID string `json:"clientId"`
		}](t, viewer.do(t, "GET", "/v1/booking/requests/"+reqID, nil))
		if check.Status != "confirmed" || !check.Deposit || check.ClientID == "" {
			t.Errorf("người ngoài thay đổi được dữ liệu studio: %+v", check)
		}
	}
}
