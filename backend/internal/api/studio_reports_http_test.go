package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/reports"
)

func seedReportFixture(t *testing.T, repo *reports.MemRepo, ownerID string) {
	t.Helper()
	day := func(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }
	paidAt := day(10)
	paidAmount := int64(100000)
	repo.AddOrder(ownerID, reports.MemOrder{
		CreatedAt: day(9), Status: "confirmed", Total: 80000,
		Paid: true, PaidAt: &paidAt, PaidAmount: &paidAmount,
		Items: []reports.MemOrderItem{
			{Kind: "print", SizeKey: "10x15", SizeLabel: "10×15 cm", WidthMM: 100, HeightMM: 150, Quantity: 2, LineTotal: 30000},
			{Kind: "digital", Quantity: 1, LineTotal: 50000},
		},
	})
	repo.AddOrder(ownerID, reports.MemOrder{
		CreatedAt: day(11), Status: "pending", Total: 25000,
		Items: []reports.MemOrderItem{
			{Kind: "print", SizeKey: "13x18", SizeLabel: "13×18 cm", WidthMM: 130, HeightMM: 180, Quantity: 1, LineTotal: 25000},
		},
	})
	paidBooking := day(12)
	repo.AddBooking(ownerID, reports.MemBooking{
		CreatedAt: day(8), Status: "confirmed", Price: 3000000, Deposit: 500000,
		DepositPaid: true, DepositPaidAt: &paidBooking, PackageName: "Cưới căn bản",
	})
}

func reportOwnerID(t *testing.T, c *testClient) string {
	t.Helper()
	rec := c.do(t, "GET", "/v1/me", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("đọc hồ sơ: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[struct {
		ID string `json:"id"`
	}](t, rec).ID
}

func TestStudioReportsRolesAndCSV(t *testing.T) {
	env := newStudioEnv(t)
	repo := reports.NewMemRepo()
	if err := env.srv.SetReports(repo); err != nil {
		t.Fatal(err)
	}
	env.h = env.srv.Routes()
	roles := env.withRoles(t)
	ownerID := reportOwnerID(t, roles.owner)
	seedReportFixture(t, repo, ownerID)

	q := "?from=2026-12-01&to=2026-12-31&groupBy=day"
	path := "/v1/studios/" + ownerID + "/reports"

	// Chủ studio xem được JSON đúng số liệu, không có liên hệ khách.
	rec := roles.owner.do(t, "GET", path+q, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner xem báo cáo: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("thiếu Cache-Control: no-store: %q", rec.Header().Get("Cache-Control"))
	}
	rep := decodeInto[reports.Report](t, rec)
	if rep.From.Format(time.RFC3339) != "2026-12-01T00:00:00Z" || rep.To.Format("2006-01-02") != "2027-01-01" ||
		rep.GroupBy != "day" || rep.Timezone != "UTC" || rep.Currency != "VND" || rep.GeneratedAt.IsZero() {
		t.Errorf("phần đầu báo cáo sai: %+v", rep)
	}
	if rep.Summary.RevenueReceived != 100000 || rep.Summary.RevenueOrders != 1 ||
		rep.Summary.NewOrders != 2 || rep.Summary.NewOrderValue != 105000 || rep.Summary.AvgOrderValue != 52500 ||
		rep.Summary.UnpaidOrders != 1 || rep.Summary.UnpaidNotPaid != 1 || rep.Summary.AmountDue != 25000 ||
		rep.Summary.DepositsReceived != 500000 || rep.Summary.DepositsCount != 1 ||
		rep.Summary.BookingExpectedRemaining != 2500000 || rep.Summary.BookingRequests != 1 {
		t.Errorf("tổng quan sai: %+v", rep.Summary)
	}
	if len(rep.Series) != 31 || len(rep.BySize) != 2 || len(rep.ByService) != 2 || len(rep.ByPackage) != 1 {
		t.Errorf("chi tiết sai kích thước: series=%d size=%d service=%d package=%d",
			len(rep.Series), len(rep.BySize), len(rep.ByService), len(rep.ByPackage))
	}
	if rep.BySize[0].Key != "10x15" || rep.BySize[0].Quantity != 2 || rep.ByPackage[0].Name != "Cưới căn bản" {
		t.Errorf("breakdown sai: %+v %+v", rep.BySize, rep.ByPackage)
	}
	if strings.Contains(rec.Body.String(), "@example") || strings.Contains(rec.Body.String(), "0900") {
		t.Error("báo cáo tổng hợp không được chứa liên hệ khách")
	}

	// CSV: đúng bộ lọc, BOM UTF-8, đính kèm file.
	csvRec := roles.owner.do(t, "GET", path+".csv"+q, nil)
	if csvRec.Code != http.StatusOK {
		t.Fatalf("owner tải CSV: %d %s", csvRec.Code, csvRec.Body.String())
	}
	if ct := csvRec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type CSV sai: %q", ct)
	}
	if cd := csvRec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="bao-cao-doanh-thu-`) {
		t.Errorf("Content-Disposition CSV sai: %q", cd)
	}
	body := csvRec.Body.String()
	if !strings.HasPrefix(body, "\xEF\xBB\xBF") {
		t.Error("CSV thiếu BOM UTF-8")
	}
	for _, want := range []string{
		"Nhóm,Mục,Kỳ,Số lượng,Số tiền (VND)",
		"Tổng quan,Doanh thu đã thu,,1,100000",
		"Theo ngày,Doanh thu đã thu,2026-12-10,1,100000",
		"Theo cỡ in,10×15 cm,,2,30000",
		"Theo gói,Cưới căn bản,,1,3000000",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("CSV thiếu dòng %q", want)
		}
	}
	if strings.Contains(body, "@example") || strings.Contains(body, "0900") {
		t.Error("CSV không được chứa liên hệ khách")
	}

	// Editor và viewer là thành viên thật nhưng không phải chủ: 403 forbidden.
	for name, c := range map[string]*testClient{"editor": roles.editor, "viewer": roles.viewer} {
		for _, p := range []string{path + q, path + ".csv" + q} {
			rec := c.do(t, "GET", p, nil)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s đọc %s: %d %s, muốn 403", name, p, rec.Code, rec.Body.String())
				continue
			}
			if code := decodeInto[map[string]any](t, rec)["code"]; code != "forbidden" {
				t.Errorf("%s đọc %s: mã lỗi %v, muốn forbidden", name, p, code)
			}
		}
	}

	// Người ngoài và studio không tồn tại: 404 not_found, không lộ có hay không.
	outsiderPaths := []string{
		path + q,
		path + ".csv" + q,
		"/v1/studios/00000000-0000-0000-0000-000000000000/reports" + q,
		"/v1/studios/khong-phai-uuid/reports" + q,
	}
	for _, p := range outsiderPaths {
		rec := roles.outsider.do(t, "GET", p, nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("người ngoài đọc %s: %d %s, muốn 404", p, rec.Code, rec.Body.String())
			continue
		}
		if code := decodeInto[map[string]any](t, rec)["code"]; code != "not_found" {
			t.Errorf("người ngoài đọc %s: mã lỗi %v, muốn not_found", p, code)
		}
	}

	// Thiếu đăng nhập: 401.
	if rec := do(t, env.h, "GET", path+q, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("thiếu token: %d, muốn 401", rec.Code)
	}
}

func TestStudioReportsValidationAndErrors(t *testing.T) {
	env := newStudioEnv(t)
	repo := reports.NewMemRepo()
	if err := env.srv.SetReports(repo); err != nil {
		t.Fatal(err)
	}
	env.h = env.srv.Routes()
	roles := env.withRoles(t)
	ownerID := reportOwnerID(t, roles.owner)
	path := "/v1/studios/" + ownerID + "/reports"

	bad := []string{
		"?from=2026-12-10&to=2026-12-01",
		"?from=2020-01-01&to=2026-01-01",
		"?from=2026-12-01&to=2026-12-02&groupBy=week",
		"?from=05/12/2026&to=2026-12-31",
		"?from=2026-12-01&to=2026-12-31T00:00:00",
	}
	for _, q := range bad {
		rec := roles.owner.do(t, "GET", path+q, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("khoảng ngày sai %s: %d %s, muốn 400", q, rec.Code, rec.Body.String())
			continue
		}
		if code := decodeInto[map[string]any](t, rec)["code"]; code != "invalid_input" {
			t.Errorf("khoảng ngày sai %s: mã %v, muốn invalid_input", q, code)
		}
	}
	// Thiếu from/to vẫn hợp lệ (30 ngày gần nhất tới hiện tại) và groupBy tháng hợp lệ.
	for _, q := range []string{"", "?from=2026-12-01&to=2026-12-31&groupBy=month", "?to=2026-12-31"} {
		if rec := roles.owner.do(t, "GET", path+q, nil); rec.Code != http.StatusOK {
			t.Errorf("bộ lọc hợp lệ %q: %d %s", q, rec.Code, rec.Body.String())
		}
	}

	// Chưa bật báo cáo trên server: 501 not_configured (không phải 404).
	off := newStudioEnv(t)
	offRoles := off.withRoles(t)
	offID := reportOwnerID(t, offRoles.owner)
	rec := offRoles.owner.do(t, "GET", "/v1/studios/"+offID+"/reports", nil)
	if rec.Code != http.StatusNotImplemented || decodeInto[map[string]any](t, rec)["code"] != "not_configured" {
		t.Errorf("chưa bật báo cáo: %d %s, muốn 501 not_configured", rec.Code, rec.Body.String())
	}
}

func TestStudioReportsRateLimited(t *testing.T) {
	env := newStudioEnv(t)
	repo := reports.NewMemRepo()
	if err := env.srv.SetReports(repo); err != nil {
		t.Fatal(err)
	}
	env.h = env.srv.Routes()
	roles := env.withRoles(t)
	ownerID := reportOwnerID(t, roles.owner)
	path := "/v1/studios/" + ownerID + "/reports?from=2026-12-01&to=2026-12-31"
	limited := false
	for i := 0; i < 200; i++ {
		rec := roles.owner.do(t, "GET", path, nil)
		if rec.Code == http.StatusTooManyRequests {
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != "rate_limited" {
				t.Fatalf("429 phải là rate_limited: %s", rec.Body.String())
			}
			if rec.Header().Get("Retry-After") == "" {
				t.Error("429 thiếu Retry-After")
			}
			limited = true
			break
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("lượt %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if !limited {
		t.Fatal("gọi liên tục quá ngưỡng phải bị hạn tốc độ")
	}
}
