// Package reports tổng hợp báo cáo doanh thu & kinh doanh của studio từ dữ liệu
// đơn ảnh (TN-18), đối soát chuyển khoản (TN-20) và đặt lịch cọc (TN-22).
//
// Mọi mốc thời gian và gom nhóm dùng UTC. Báo cáo là số liệu tổng hợp nội bộ,
// không phải kế toán chính thức: chưa có thuế, phí ngân hàng, hoàn tiền hay tiền
// mặt ngoài luồng. Định nghĩa từng chỉ số ở docs/studio-reports.md.
package reports

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	CurrencyVND = "VND"
	TimezoneUTC = "UTC"

	GroupDay   = "day"
	GroupMonth = "month"

	// AccessFinance là hành động authz của route báo cáo (chỉ chủ studio).
	AccessFinance = "finance"

	// maxRangeDays giới hạn độ dài kỳ báo cáo để một lượt hỏi không sinh hàng
	// nghìn bucket và chiếm CPU máy chủ.
	maxRangeDays = 366
	defaultDays  = 30

	dateLayout = "2006-01-02"
)

var (
	ErrNotFound  = errors.New("không tìm thấy")
	ErrForbidden = errors.New("không đủ quyền")
	ErrInvalid   = errors.New("dữ liệu không hợp lệ")
)

// Query là bộ lọc đã chuẩn hoá: khoảng thời gian nửa mở [From, To) theo UTC và
// cách gom nhóm (ngày hoặc tháng). Cuối kỳ là mốc LOẠI TRỪ.
type Query struct {
	From    time.Time
	To      time.Time
	GroupBy string
}

// ParseQuery đọc from/to/groupBy của query string.
//
// from/to nhận RFC3339 (mọi múi giờ, đổi về UTC) hoặc ngày YYYY-MM-DD:
//   - ngày ở from là 00:00 UTC của đúng ngày đó;
//   - ngày ở to là 00:00 UTC của NGÀY KẾ TIẾP, để "from=2026-01-01&to=2026-01-31"
//     gồm trọn tháng 1 theo UTC.
//
// Thiếu to là thời điểm hiện tại; thiếu from là 30 ngày trước to.
func ParseQuery(fromRaw, toRaw, groupRaw string, now time.Time) (Query, error) {
	now = now.UTC()
	group := strings.TrimSpace(groupRaw)
	if group == "" {
		group = GroupDay
	}
	if group != GroupDay && group != GroupMonth {
		return Query{}, fmt.Errorf("%w: groupBy chỉ nhận day hoặc month", ErrInvalid)
	}
	var from, to time.Time
	var err error
	if raw := strings.TrimSpace(toRaw); raw == "" {
		to = now
	} else if to, err = parseInstant(raw, true); err != nil {
		return Query{}, err
	}
	if raw := strings.TrimSpace(fromRaw); raw == "" {
		from = to.AddDate(0, 0, -defaultDays)
	} else if from, err = parseInstant(raw, false); err != nil {
		return Query{}, err
	}
	if from.After(to) {
		return Query{}, fmt.Errorf("%w: from phải trước hoặc bằng to", ErrInvalid)
	}
	if to.Sub(from) > maxRangeDays*24*time.Hour {
		return Query{}, fmt.Errorf("%w: khoảng thời gian tối đa %d ngày", ErrInvalid, maxRangeDays)
	}
	return Query{From: from.UTC(), To: to.UTC(), GroupBy: group}, nil
}

func parseInstant(raw string, isEnd bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC(), nil
	}
	if d, err := time.ParseInLocation(dateLayout, raw, time.UTC); err == nil {
		if isEnd {
			d = d.AddDate(0, 0, 1)
		}
		return d.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("%w: thời gian phải theo dạng RFC3339 hoặc YYYY-MM-DD", ErrInvalid)
}

// Summary là các chỉ số tổng quan của kỳ báo cáo.
type Summary struct {
	// Doanh thu đã thu từ đơn ảnh (đơn đã nhận tiền, paid_at trong kỳ, không huỷ).
	RevenueReceived int64 `json:"revenueReceived"`
	RevenueOrders   int   `json:"revenueOrders"`
	// Đơn tạo mới trong kỳ (không huỷ) và tổng giá trị lúc đặt.
	NewOrders     int   `json:"newOrders"`
	NewOrderValue int64 `json:"newOrderValue"`
	// Giá trị trung bình mỗi đơn tạo mới, làm tròn tới đồng; 0 khi không có đơn.
	AvgOrderValue int64 `json:"avgOrderValue"`
	// Đơn còn mở (pending/confirmed/preparing) tạo trong kỳ chưa thu đủ: gồm đơn
	// chưa trả và đơn đã nhận nhưng thiếu. AmountDue là tổng còn nợ.
	UnpaidOrders  int   `json:"unpaidOrders"`
	UnpaidNotPaid int   `json:"unpaidNotPaid"`
	UnpaidPartial int   `json:"unpaidPartial"`
	AmountDue     int64 `json:"amountDue"`
	// Cọc đặt lịch đã nhận trong kỳ (deposit_paid_at trong kỳ, yêu cầu không huỷ).
	DepositsCount    int   `json:"depositsCount"`
	DepositsReceived int64 `json:"depositsReceived"`
	// Giá trị dự kiến còn phải thu của yêu cầu đặt lịch còn mở tạo trong kỳ.
	BookingExpectedRemaining int64 `json:"bookingExpectedRemaining"`
	BookingRequests          int   `json:"bookingRequests"`
}

// Bucket là một mốc gom nhóm (ngày "YYYY-MM-DD" hoặc tháng "YYYY-MM", UTC).
type Bucket struct {
	Bucket        string `json:"bucket"`
	Revenue       int64  `json:"revenue"`
	RevenueOrders int    `json:"revenueOrders"`
	NewOrders     int    `json:"newOrders"`
	NewOrderValue int64  `json:"newOrderValue"`
	Deposits      int64  `json:"deposits"`
	DepositCount  int    `json:"depositCount"`
}

// BookingStatusCounts đếm yêu cầu đặt lịch tạo trong kỳ theo trạng thái.
type BookingStatusCounts struct {
	Pending   int `json:"pending"`
	Confirmed int `json:"confirmed"`
	Completed int `json:"completed"`
	Cancelled int `json:"cancelled"`
	Total     int `json:"total"`
}

// DepositStats là cọc đặt lịch đã nhận trong kỳ.
type DepositStats struct {
	Count  int   `json:"count"`
	Amount int64 `json:"amount"`
}

// Bookings là phần đặt lịch của báo cáo.
type Bookings struct {
	ByStatus          BookingStatusCounts `json:"byStatus"`
	Deposits          DepositStats        `json:"deposits"`
	ExpectedRemaining int64               `json:"expectedRemaining"`
}

// SizeRow gom các dòng in đã bán theo cỡ in chụp lúc đặt (snapshot).
type SizeRow struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	WidthMM  int    `json:"widthMm"`
	HeightMM int    `json:"heightMm"`
	Quantity int    `json:"quantity"`
	Amount   int64  `json:"amount"`
}

// ServiceRow gom theo loại hàng: bản in hay bản số.
type ServiceRow struct {
	Kind     string `json:"kind"`
	Quantity int    `json:"quantity"`
	Amount   int64  `json:"amount"`
}

// PackageRow gom yêu cầu đặt lịch theo tên gói đã chụp vào yêu cầu (snapshot).
type PackageRow struct {
	Name     string `json:"name"`
	Requests int    `json:"requests"`
	Value    int64  `json:"value"`
}

// Report là toàn bộ báo cáo của một studio trong một kỳ. Không chứa tên, email
// hay số điện thoại khách: chỉ số tổng hợp.
type Report struct {
	From        time.Time    `json:"from"`
	To          time.Time    `json:"to"`
	GroupBy     string       `json:"groupBy"`
	Timezone    string       `json:"timezone"`
	Currency    string       `json:"currency"`
	GeneratedAt time.Time    `json:"generatedAt"`
	Summary     Summary      `json:"summary"`
	Series      []Bucket     `json:"series"`
	Bookings    Bookings     `json:"bookings"`
	BySize      []SizeRow    `json:"bySize"`
	ByService   []ServiceRow `json:"byService"`
	ByPackage   []PackageRow `json:"byPackage"`
}

// bucketKey trả khoá gom nhóm của một mốc thời gian theo UTC.
func bucketKey(t time.Time, group string) string {
	t = t.UTC()
	if group == GroupMonth {
		return t.Format("2006-01")
	}
	return t.Format(dateLayout)
}

// bucketKeys liệt kê đủ mọi bucket (kể cả rỗng) phủ khoảng [from, to).
func bucketKeys(from, to time.Time, group string) []string {
	from, to = from.UTC(), to.UTC()
	out := []string{}
	if !from.Before(to) {
		return out
	}
	var t time.Time
	if group == GroupMonth {
		t = time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC)
	} else {
		t = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	}
	for t.Before(to) {
		out = append(out, bucketKey(t, group))
		if group == GroupMonth {
			t = t.AddDate(0, 1, 0)
		} else {
			t = t.AddDate(0, 0, 1)
		}
	}
	return out
}

// finishReport áp dụng chung cho cả hai bản lưu trữ: điền bucket rỗng theo đúng
// thứ tự thời gian, sắp xếp bảng breakdown, tính giá trị trung bình và đồng bộ
// phần tổng quan với phần đặt lịch. Nhờ vậy bản bộ nhớ và Postgres không thể
// lệch nhau ở các bước trình bày.
func finishReport(rep *Report) {
	rep.Timezone = TimezoneUTC
	rep.Currency = CurrencyVND
	if rep.Summary.NewOrders > 0 {
		// Làm tròn nửa lên bằng số nguyên, không đi qua float.
		n := int64(rep.Summary.NewOrders)
		rep.Summary.AvgOrderValue = (rep.Summary.NewOrderValue + n/2) / n
	} else {
		rep.Summary.AvgOrderValue = 0
	}
	rep.Summary.BookingRequests = rep.Bookings.ByStatus.Total
	rep.Summary.DepositsCount = rep.Bookings.Deposits.Count
	rep.Summary.DepositsReceived = rep.Bookings.Deposits.Amount
	rep.Summary.BookingExpectedRemaining = rep.Bookings.ExpectedRemaining

	have := make(map[string]Bucket, len(rep.Series))
	for _, b := range rep.Series {
		have[b.Bucket] = b
	}
	series := make([]Bucket, 0, len(rep.Series))
	for _, k := range bucketKeys(rep.From, rep.To, rep.GroupBy) {
		b, ok := have[k]
		if !ok {
			b = Bucket{Bucket: k}
		}
		series = append(series, b)
	}
	rep.Series = series

	rep.BySize = slices.Clone(rep.BySize)
	if rep.BySize == nil {
		rep.BySize = []SizeRow{}
	}
	slices.SortStableFunc(rep.BySize, func(a, b SizeRow) int {
		return cmp.Or(cmp.Compare(b.Amount, a.Amount), cmp.Compare(a.Key, b.Key),
			cmp.Compare(a.Label, b.Label), cmp.Compare(a.WidthMM, b.WidthMM), cmp.Compare(a.HeightMM, b.HeightMM))
	})

	rep.ByService = slices.Clone(rep.ByService)
	if rep.ByService == nil {
		rep.ByService = []ServiceRow{}
	}
	slices.SortStableFunc(rep.ByService, func(a, b ServiceRow) int {
		return cmp.Or(cmp.Compare(b.Amount, a.Amount), cmp.Compare(a.Kind, b.Kind))
	})

	rep.ByPackage = slices.Clone(rep.ByPackage)
	if rep.ByPackage == nil {
		rep.ByPackage = []PackageRow{}
	}
	slices.SortStableFunc(rep.ByPackage, func(a, b PackageRow) int {
		return cmp.Or(cmp.Compare(b.Value, a.Value), cmp.Compare(a.Name, b.Name))
	})
}

// validUUID kiểm nhanh id dạng chuỗi UUID chữ thường; id sai không bao giờ chạm
// cơ sở dữ liệu (Postgres sẽ báo lỗi cú pháp thay vì "không tìm thấy").
func validUUID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// inRange: khoảng nửa mở [from, to) theo UTC.
func inRange(t, from, to time.Time) bool {
	t = t.UTC()
	return !t.Before(from) && t.Before(to)
}

// openOrderStatus: đơn còn mở, chưa giao và chưa huỷ — cùng định nghĩa "còn chờ
// thanh toán" của TN-20.
func openOrderStatus(status string) bool {
	return status == "pending" || status == "confirmed" || status == "preparing"
}
