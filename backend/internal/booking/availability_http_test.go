package booking

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

type whJSON struct {
	Weekday   int    `json:"weekday"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
}

type blackoutJSON struct {
	Date      string `json:"date"`
	StartTime string `json:"startTime,omitempty"`
	EndTime   string `json:"endTime,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type availJSON struct {
	Timezone     string         `json:"timezone"`
	StepMinutes  int            `json:"stepMinutes"`
	Capacity     int            `json:"capacity"`
	HoldHours    int            `json:"holdHours"`
	DaysAhead    int            `json:"daysAhead"`
	SlotsEnabled bool           `json:"slotsEnabled"`
	WorkingHours []whJSON       `json:"workingHours"`
	Blackouts    []blackoutJSON `json:"blackouts"`
}

func fullWeek(hours ...string) []whJSON {
	out := []whJSON{}
	for day := 1; day <= 7; day++ {
		for i := 0; i+1 < len(hours); i += 2 {
			out = append(out, whJSON{Weekday: day, StartTime: hours[i], EndTime: hours[i+1]})
		}
	}
	return out
}

func marshalBody(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type slotReqResp struct {
	ID               string     `json:"id"`
	Code             string     `json:"code"`
	Status           string     `json:"status"`
	DesiredDate      string     `json:"desiredDate"`
	DesiredTime      string     `json:"desiredTime"`
	SlotStart        *time.Time `json:"slotStart"`
	SlotEnd          *time.Time `json:"slotEnd"`
	SlotTimezone     string     `json:"slotTimezone"`
	HoldExpiresAt    *time.Time `json:"holdExpiresAt"`
	HoldExpiresLocal string     `json:"holdExpiresLocal"`
	HoldState        string     `json:"holdState"`
	ClientID         string     `json:"clientId"`
	SessionID        string     `json:"sessionId"`
}

type slotsResp struct {
	Enabled     bool   `json:"enabled"`
	Timezone    string `json:"timezone"`
	DaysAhead   int    `json:"daysAhead"`
	HoldHours   int    `json:"holdHours"`
	StepMinutes int    `json:"stepMinutes"`
	Slots       []struct {
		Start     time.Time `json:"start"`
		End       time.Time `json:"end"`
		Date      string    `json:"date"`
		StartTime string    `json:"startTime"`
		EndTime   string    `json:"endTime"`
		Weekday   int       `json:"weekday"`
	} `json:"slots"`
}

func (r slotsResp) has(date, startTime string) bool {
	for _, s := range r.Slots {
		if s.Date == date && s.StartTime == startTime {
			return true
		}
	}
	return false
}

func (e *bookEnv) requestIDByCode(owner, code string) string {
	e.t.Helper()
	var list struct {
		Requests []slotReqResp `json:"requests"`
	}
	e.as(owner, "GET", "/v1/booking/requests", "").want(e.t, 200).into(e.t, &list)
	for _, r := range list.Requests {
		if r.Code == code {
			return r.ID
		}
	}
	e.t.Fatalf("không thấy yêu cầu %s trong danh sách studio", code)
	return ""
}

func slotBody(key, pkgID, slotStart string) string {
	return fmt.Sprintf(`{"idempotencyKey":%q,"packageId":%q,"customer":{"name":"Cô dâu Lan","phone":"0900000001","email":"lan@example.test","note":"Chụp"},"slotStart":%q}`,
		key, pkgID, slotStart)
}

// enableSlots bật chế độ chọn khung: cả tuần 08:00–20:00, bước 60', sức chứa 1, giữ chỗ 24h.
func (e *bookEnv) enableSlots(owner string) availJSON {
	e.t.Helper()
	in := availJSON{
		Timezone: "Asia/Ho_Chi_Minh", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 14, SlotsEnabled: true,
		WorkingHours: fullWeek("08:00", "20:00"),
		Blackouts:    []blackoutJSON{},
	}
	e.as(owner, "PUT", "/v1/me/booking/availability", marshalBody(e.t, in)).want(e.t, 200)
	return in
}

func TestBookingAvailabilityConfig(t *testing.T) {
	e := newBookEnv(t)
	owner, other := ids.New(), ids.New()

	// Chưa cấu hình: trả mặc định (chế độ tự do), không lỗi.
	var def availJSON
	e.as(owner, "GET", "/v1/me/booking/availability", "").want(t, 200).into(t, &def)
	if def.Timezone != DefaultTimezone || def.StepMinutes != 60 || def.Capacity != 1 || def.HoldHours != 24 ||
		def.DaysAhead != 14 || def.SlotsEnabled || len(def.WorkingHours) != 0 || len(def.Blackouts) != 0 {
		t.Errorf("cấu hình mặc định sai: %+v", def)
	}
	// Mọi trường sai bị từ chối 400 invalid_input.
	mut := func(fn func(*availJSON)) string {
		in := availJSON{Timezone: "Asia/Ho_Chi_Minh", StepMinutes: 30, Capacity: 1, HoldHours: 24, DaysAhead: 14,
			WorkingHours: fullWeek("09:00", "12:00")}
		fn(&in)
		return marshalBody(t, in)
	}
	for name, body := range map[string]string{
		"múi giờ lạ":    mut(func(a *availJSON) { a.Timezone = "Mars/Olympus" }),
		"múi giờ Local": mut(func(a *availJSON) { a.Timezone = "Local" }),
		"múi giờ rỗng":  mut(func(a *availJSON) { a.Timezone = "" }),
		"bước 20":       mut(func(a *availJSON) { a.StepMinutes = 20 }),
		"sức chứa 0":    mut(func(a *availJSON) { a.Capacity = 0 }),
		"giữ chỗ 0":     mut(func(a *availJSON) { a.HoldHours = 0 }),
		"số ngày 0":     mut(func(a *availJSON) { a.DaysAhead = 0 }),
		"chồng khoảng giờ": mut(func(a *availJSON) {
			a.WorkingHours = []whJSON{{Weekday: 1, StartTime: "09:00", EndTime: "12:00"}, {Weekday: 1, StartTime: "11:00", EndTime: "13:00"}}
		}),
		"thứ sai":        mut(func(a *availJSON) { a.WorkingHours = []whJSON{{Weekday: 9, StartTime: "09:00", EndTime: "12:00"}} }),
		"ngày nghỉ sai":  mut(func(a *availJSON) { a.Blackouts = []blackoutJSON{{Date: "2027-13-40"}} }),
		"nghỉ thiếu giờ": mut(func(a *availJSON) { a.Blackouts = []blackoutJSON{{Date: "2027-01-02", StartTime: "09:00"}} }),
		"trường lạ":      strings.Replace(mut(func(a *availJSON) {}), `}`, `,"extra":1}`, 1),
	} {
		r := e.as(owner, "PUT", "/v1/me/booking/availability", body)
		if r.status != 400 || r.code(t) != "invalid_input" {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}

	// Lưu hợp lệ: có ID cho khoảng giờ/ngày nghỉ, giờ sắp xếp, trả lại khi đọc.
	in := availJSON{
		Timezone: " Asia/Ho_Chi_Minh ", StepMinutes: 30, Capacity: 2, HoldHours: 24, DaysAhead: 14, SlotsEnabled: true,
		WorkingHours: []whJSON{
			{Weekday: 3, StartTime: "13:30", EndTime: "17:30"},
			{Weekday: 1, StartTime: "09:00", EndTime: "12:00"},
			{Weekday: 1, StartTime: "13:30", EndTime: "17:30"},
		},
		Blackouts: []blackoutJSON{
			{Date: "2027-01-02", Reason: "Nghỉ Tết"},
			{Date: "2027-01-01", StartTime: "12:00", EndTime: "13:00", Reason: "Họp"},
		},
	}
	var saved struct {
		availJSON
		WorkingHours []struct {
			ID        string `json:"id"`
			Weekday   int    `json:"weekday"`
			StartTime string `json:"startTime"`
			EndTime   string `json:"endTime"`
		} `json:"workingHours"`
		Blackouts []struct {
			ID        string `json:"id"`
			Date      string `json:"date"`
			StartTime string `json:"startTime"`
			EndTime   string `json:"endTime"`
			Reason    string `json:"reason"`
		} `json:"blackouts"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	e.as(owner, "PUT", "/v1/me/booking/availability", marshalBody(t, in)).want(t, 200).into(t, &saved)
	if saved.Timezone != "Asia/Ho_Chi_Minh" || saved.StepMinutes != 30 || saved.Capacity != 2 || !saved.SlotsEnabled || saved.UpdatedAt.IsZero() {
		t.Errorf("lưu cấu hình sai: %+v", saved)
	}
	if len(saved.WorkingHours) != 3 || saved.WorkingHours[0].ID == "" || saved.WorkingHours[0].Weekday != 1 ||
		saved.WorkingHours[0].StartTime != "09:00" || saved.WorkingHours[1].StartTime != "13:30" || saved.WorkingHours[2].Weekday != 3 {
		t.Errorf("khoảng giờ chuẩn hoá sai: %+v", saved.WorkingHours)
	}
	if len(saved.Blackouts) != 2 || saved.Blackouts[0].ID == "" || saved.Blackouts[0].Date != "2027-01-01" ||
		saved.Blackouts[0].StartTime != "12:00" || saved.Blackouts[1].Date != "2027-01-02" || saved.Blackouts[1].StartTime != "" || saved.Blackouts[1].Reason != "Nghỉ Tết" {
		t.Errorf("ngày nghỉ chuẩn hoá sai: %+v", saved.Blackouts)
	}
	var got availJSON
	e.as(owner, "GET", "/v1/me/booking/availability", "").want(t, 200).into(t, &got)
	if got.Timezone != "Asia/Ho_Chi_Minh" || got.Capacity != 2 || len(got.WorkingHours) != 3 || len(got.Blackouts) != 2 ||
		got.Blackouts[0].Date != "2027-01-01" || got.Blackouts[1].Reason != "Nghỉ Tết" {
		t.Errorf("đọc lại cấu hình sai: %+v", got)
	}
	// Studio khác chưa cấu hình vẫn thấy mặc định; không sửa được cấu hình người khác.
	var otherDef availJSON
	e.as(other, "GET", "/v1/me/booking/availability", "").want(t, 200).into(t, &otherDef)
	if otherDef.SlotsEnabled || otherDef.Capacity != 1 || len(otherDef.WorkingHours) != 0 {
		t.Errorf("người khác thấy cấu hình studio khác: %+v", otherDef)
	}
	if r := e.as(other, "PUT", "/v1/me/booking/availability", marshalBody(t, availJSON{
		Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7,
	})); r.status != 200 {
		t.Errorf("người khác lưu cấu hình riêng phải 200: %d %s", r.status, r.body)
	}
	e.as(owner, "GET", "/v1/me/booking/availability", "").want(t, 200).into(t, &got)
	if got.Capacity != 2 || len(got.WorkingHours) != 3 {
		t.Errorf("cấu hình chủ bị người khác ghi đè: %+v", got)
	}
}

func TestBookingSlotsFlow(t *testing.T) {
	e := newBookEnv(t)
	owner := ids.New()
	pkg, link := e.setupStudio(owner) // gói 120 phút; t0 = 2026-12-30 09:00 UTC = 16:00 giờ VN
	// Gói 30 phút để kiểm độ dài gói ảnh hưởng danh sách khung.
	var pkgShort pkgResp
	e.as(owner, "POST", "/v1/booking/packages", `{"name":"Chụp thử","durationMinutes":30,"price":500000,"deposit":0,"active":true}`).want(t, 201).into(t, &pkgShort)
	base := "/book/" + link.Token

	// Có cấu hình nhưng slotsEnabled=false: link cũ vẫn chạy chế độ tự do như TN-22.
	in := availJSON{Timezone: "Asia/Ho_Chi_Minh", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 14,
		WorkingHours: fullWeek("08:00", "20:00"), Blackouts: []blackoutJSON{}}
	e.as(owner, "PUT", "/v1/me/booking/availability", marshalBody(t, in)).want(t, 200)
	var infoFlex struct {
		Slots struct {
			Enabled   bool   `json:"enabled"`
			Timezone  string `json:"timezone"`
			DaysAhead int    `json:"daysAhead"`
		} `json:"slots"`
	}
	e.do("GET", base+"/info", "").want(t, 200).into(t, &infoFlex)
	if infoFlex.Slots.Enabled || infoFlex.Slots.Timezone != "Asia/Ho_Chi_Minh" {
		t.Errorf("chế độ tự do /info sai: %+v", infoFlex)
	}
	var slotsOff slotsResp
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &slotsOff)
	if slotsOff.Enabled || len(slotsOff.Slots) != 0 {
		t.Errorf("slots khi chưa bật phải rỗng: %+v", slotsOff)
	}
	flexDate := e.clock.now().AddDate(0, 0, 5).UTC().Format(dateLayout)
	bodyFlex := fmt.Sprintf(`{"idempotencyKey":"flex-key-0001","packageId":%q,"customer":{"name":"Lan","phone":"0900000001"},"desiredDate":%q,"desiredTime":"09:30"}`, pkg.ID, flexDate)
	e.do("POST", base+"/requests", bodyFlex, "X-IP", "203.0.113.10").want(t, 201).into(t, &struct{}{})
	if r := e.do("POST", base+"/requests", slotBody("flex-key-0002", pkg.ID, "2027-01-06T02:00:00Z"), "X-IP", "203.0.113.11"); r.status != 400 || r.code(t) != "invalid_input" {
		t.Errorf("chế độ tự do không nhận slotStart: %d %s", r.status, r.body)
	}

	// Bật chế độ chọn khung + blackout cả ngày 04/01 và khung 10:00–12:00 ngày 05/01.
	in.SlotsEnabled = true
	in.Blackouts = []blackoutJSON{
		{Date: "2027-01-04", Reason: "Nghỉ"},
		{Date: "2027-01-05", StartTime: "10:00", EndTime: "12:00", Reason: "Họp"},
	}
	e.as(owner, "PUT", "/v1/me/booking/availability", marshalBody(t, in)).want(t, 200)
	e.do("GET", base+"/info", "").want(t, 200).into(t, &infoFlex)
	if !infoFlex.Slots.Enabled || infoFlex.Slots.DaysAhead != 14 {
		t.Errorf("bật slots /info sai: %+v", infoFlex)
	}

	// Trang công khai: có khối chọn khung, CSP hash vẫn khớp, bản en không sót chữ Việt.
	pageEN := e.do("GET", base, "", "Accept-Language", "en-US")
	if !strings.Contains(pageEN.body, `id="slots-box"`) || !strings.Contains(pageEN.body, "Choose an available time slot") ||
		!strings.Contains(pageEN.body, "No available time slots") {
		t.Error("trang en thiếu khối chọn khung giờ")
	}
	for _, tag := range []string{"style", "script"} {
		m := regexp.MustCompile(`(?s)<` + tag + `>(.*?)</` + tag + `>`).FindStringSubmatch(pageEN.body)
		if m == nil || !strings.Contains(pageEN.header.Get("Content-Security-Policy"), cspHash(m[1])) {
			t.Errorf("khối <%s> không khớp hash CSP sau khi thêm khung giờ", tag)
		}
	}
	// Khung giờ trả về theo múi giờ studio (09:00 VN = 02:00 UTC), đúng lưới, loại blackout.
	var list slotsResp
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &list)
	if !list.Enabled || list.Timezone != "Asia/Ho_Chi_Minh" || list.DaysAhead != 14 || list.HoldHours != 24 || list.StepMinutes != 60 {
		t.Fatalf("phản hồi slots sai: %+v", list)
	}
	if !list.has("2027-01-06", "09:00") || list.has("2027-01-04", "09:00") {
		t.Errorf("khung 06/01 09:00 phải có, ngày blackout 04/01 không được có")
	}
	if list.has("2027-01-05", "09:00") || !list.has("2027-01-05", "12:00") {
		t.Errorf("blackout 10:00–12:00 ngày 05/01 phải loại khung 09:00–11:00 (gói 120') nhưng giữ 12:00–14:00")
	}
	for _, sl := range list.Slots {
		if sl.Date == "2027-01-06" && sl.StartTime == "09:00" {
			if !sl.Start.Equal(time.Date(2027, 1, 6, 2, 0, 0, 0, time.UTC)) || !sl.End.Equal(time.Date(2027, 1, 6, 4, 0, 0, 0, time.UTC)) ||
				sl.EndTime != "11:00" || sl.Weekday != 3 {
				t.Errorf("khung 06/01 sai chi tiết: %+v", sl)
			}
		}
	}
	// Gói 30': 09:00–09:30 ngày 05/01 không chồng blackout 10:00–12:00 nên có mặt.
	var shortList slotsResp
	e.do("GET", base+"/slots?packageId="+pkgShort.ID, "").want(t, 200).into(t, &shortList)
	if !shortList.has("2027-01-05", "09:00") || shortList.has("2027-01-05", "10:00") || shortList.has("2027-01-04", "08:00") {
		t.Errorf("khung gói 30' theo độ dài gói/blackout sai: 09:00 ngày 05/01 phải có, 10:00 (blackout) và 04/01 (nghỉ cả ngày) phải vắng")
	}
	// Gói/đường dẫn sai.
	if r := e.do("GET", base+"/slots?packageId=khong-co", ""); r.status != 400 || r.code(t) != "invalid_input" {
		t.Errorf("packageId rác: %d %s", r.status, r.body)
	}
	if r := e.do("GET", "/book/rac/slots?packageId="+pkg.ID, ""); r.status != 404 || r.code(t) != "not_found" {
		t.Errorf("link sai /slots phải 404: %d %s", r.status, r.body)
	}

	// ---- từ chối khung không hợp lệ / không thuộc lịch / quá khứ / blackout ----
	post := func(ip, body string) reply { return e.do("POST", base+"/requests", body, "X-IP", ip) }
	for name, c := range map[string]struct {
		body   string
		status int
		code   string
	}{
		"thiếu slotStart":    {fmt.Sprintf(`{"idempotencyKey":"bad-slot-0001","packageId":%q,"customer":{"name":"Lan","phone":"0900000001"},"desiredDate":"2027-01-06","desiredTime":"09:00"}`, pkg.ID), 400, "invalid_input"},
		"slotStart sai dạng": {slotBody("bad-slot-0002", pkg.ID, "06/01/2027 09:00"), 400, "invalid_input"},
		"lệch lưới":          {slotBody("bad-slot-0003", pkg.ID, "2027-01-06T02:15:00Z"), 409, "slot_unavailable"},
		"ngoài giờ làm":      {slotBody("bad-slot-0004", pkg.ID, "2027-01-06T00:00:00Z"), 409, "slot_unavailable"}, // 07:00 VN
		"ngày blackout":      {slotBody("bad-slot-0005", pkg.ID, "2027-01-04T02:00:00Z"), 409, "slot_unavailable"},
		"giờ blackout":       {slotBody("bad-slot-0006", pkg.ID, "2027-01-05T02:00:00Z"), 409, "slot_unavailable"}, // 09:00–11:00 chồng 10:00–12:00
		"quá khứ":            {slotBody("bad-slot-0007", pkg.ID, "2026-12-30T08:00:00Z"), 409, "slot_unavailable"}, // 15:00 VN trước 16:00
		"ngoài horizon":      {slotBody("bad-slot-0008", pkg.ID, "2027-01-13T02:00:00Z"), 409, "slot_unavailable"},
		"tràn cuối khoảng":   {slotBody("bad-slot-0009", pkg.ID, "2027-01-06T12:00:00Z"), 409, "slot_unavailable"}, // 19:00–21:00
	} {
		r := post("203.0.113.20", c.body)
		if r.status != c.status || r.code(t) != c.code {
			t.Errorf("%s: %d %s, muốn %d %s", name, r.status, r.body, c.status, c.code)
		}
	}

	// ---- đặt khung hợp lệ: 06/01 09:00–11:00 giờ VN (02:00–04:00 UTC) ----
	createBody := slotBody("slot-good-0001", pkg.ID, "2027-01-06T02:00:00Z")
	var created struct {
		Request slotReqResp `json:"request"`
		Payment payResp     `json:"payment"`
	}
	post("203.0.113.30", createBody).want(t, 201).into(t, &created)
	req := created.Request
	if !bookingCodeRe.MatchString(req.Code) || req.Status != "pending" || req.DesiredDate != "2027-01-06" || req.DesiredTime != "09:00" ||
		req.SlotStart == nil || !req.SlotStart.Equal(time.Date(2027, 1, 6, 2, 0, 0, 0, time.UTC)) ||
		req.SlotEnd == nil || !req.SlotEnd.Equal(time.Date(2027, 1, 6, 4, 0, 0, 0, time.UTC)) ||
		req.SlotTimezone != "Asia/Ho_Chi_Minh" || req.HoldState != "held" || req.HoldExpiresAt == nil ||
		!req.HoldExpiresAt.Equal(t0.Add(24*time.Hour)) || req.HoldExpiresLocal != "2026-12-31 16:00" {
		t.Fatalf("yêu cầu theo khung sai: %+v", req)
	}
	if created.Payment.Amount != 500000 || created.Payment.Content != req.Code || created.Payment.VietQR == "" {
		t.Errorf("VietQR cọc giữ như TN-22 sai: %+v", created.Payment)
	}
	// Khung vừa đặt (và các khung chồng lấn 08:00, 10:00) biến mất khỏi danh sách; 11:00 vẫn còn.
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &list)
	if list.has("2027-01-06", "09:00") || list.has("2027-01-06", "08:00") || list.has("2027-01-06", "10:00") || !list.has("2027-01-06", "11:00") {
		t.Errorf("khung đã đặt/khung chồng lấn chưa bị loại khỏi /slots")
	}

	// ---- hai khách tranh khung cuối (07/01 09:00 giờ VN) ----
	raceStart := "2027-01-07T02:00:00Z"
	type raceResult struct {
		idx    int
		status int
		code   string
		body   string
	}
	results := make(chan raceResult, 2)
	for i := 0; i < 2; i++ {
		go func(i int) {
			body := slotBody(fmt.Sprintf("slot-race-guest-%d", i+1), pkg.ID, raceStart)
			req, _ := http.NewRequest("POST", e.srv.URL+base+"/requests", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-IP", fmt.Sprintf("198.51.100.%d", 40+i))
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				results <- raceResult{idx: i, status: -1, body: err.Error()}
				return
			}
			defer res.Body.Close()
			raw, _ := io.ReadAll(res.Body)
			var ebody struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(raw, &ebody)
			results <- raceResult{idx: i, status: res.StatusCode, code: ebody.Code, body: string(raw)}
		}(i)
	}
	var winner, loser raceResult
	for i := 0; i < 2; i++ {
		r := <-results
		switch r.status {
		case 201:
			winner = r
		case 409:
			loser = r
		}
	}
	if winner.status != 201 || loser.status != 409 || loser.code != "slot_full" {
		t.Fatalf("tranh khung cuối: muốn 1×201 và 1×409 slot_full, nhận %+v / %+v", winner, loser)
	}
	var raceReq slotReqResp
	if err := json.Unmarshal([]byte(winner.body), &struct {
		Request *slotReqResp `json:"request"`
	}{Request: &raceReq}); err != nil || raceReq.Code == "" {
		t.Fatalf("đọc yêu cầu thắng: %v %s", err, winner.body)
	}
	// Phản hồi khách không lộ id nội bộ; chủ studio lấy id theo mã.
	raceReq.ID = e.requestIDByCode(owner, raceReq.Code)
	var raceList slotsResp
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &raceList)
	if raceList.has("2027-01-07", "09:00") {
		t.Error("khung tranh xong vẫn hiện trống")
	}
	// Chủ xác nhận: giữ chỗ đến khi huỷ/hoàn tất (quá 24h vẫn không nhả).
	var conf slotReqResp
	e.as(owner, "POST", "/v1/booking/requests/"+raceReq.ID+"/status", `{"status":"confirmed"}`).want(t, 200).into(t, &conf)
	if conf.Status != "confirmed" || conf.HoldState != "confirmed" {
		t.Errorf("xác nhận khung sai: %+v", conf)
	}
	e.clock.add(30 * time.Hour)
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &raceList)
	if raceList.has("2027-01-07", "09:00") {
		t.Error("đã xác nhận quá hạn giữ chỗ vẫn phải giữ khung")
	}
	// Tạo khách + buổi chụp: StartedAt = đúng thời điểm khung (UTC), bấm lại idempotent.
	var conv struct {
		Request slotReqResp `json:"request"`
		Session struct {
			ID        string    `json:"ID"`
			StartedAt time.Time `json:"StartedAt"`
		} `json:"session"`
		Client struct {
			ID string `json:"ID"`
		} `json:"client"`
		Created bool `json:"created"`
	}
	e.as(owner, "POST", "/v1/booking/requests/"+raceReq.ID+"/convert", "").want(t, 200).into(t, &conv)
	if !conv.Created || !conv.Session.StartedAt.Equal(time.Date(2027, 1, 7, 2, 0, 0, 0, time.UTC)) || conv.Client.ID == "" {
		t.Errorf("buổi chụp tạo từ khung sai giờ: %+v", conv)
	}
	var conv2 struct {
		Session struct {
			ID string `json:"ID"`
		} `json:"session"`
		Created bool `json:"created"`
	}
	e.as(owner, "POST", "/v1/booking/requests/"+raceReq.ID+"/convert", "").want(t, 200).into(t, &conv2)
	if conv2.Created || conv2.Session.ID != conv.Session.ID {
		t.Errorf("convert lần hai nhân bản: %+v", conv2)
	}
	// Huỷ mở lại khung: danh sách có lại, khách thua đặt được.
	e.as(owner, "POST", "/v1/booking/requests/"+raceReq.ID+"/status", `{"status":"cancelled"}`).want(t, 200)
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &raceList)
	if !raceList.has("2027-01-07", "09:00") {
		t.Error("huỷ yêu cầu phải mở lại khung")
	}
	loserBody := slotBody(fmt.Sprintf("slot-race-guest-%d", loser.idx+1), pkg.ID, raceStart)
	post("198.51.100.50", loserBody).want(t, 201)

	// ---- hết hạn giữ chỗ tự giải phóng khung (08/01 09:00 giờ VN) ----
	expStart := "2027-01-08T02:00:00Z"
	var expReq slotReqResp
	post("203.0.113.60", slotBody("slot-expire-0001", pkg.ID, expStart)).want(t, 201).into(t, &struct {
		Request *slotReqResp `json:"request"`
	}{Request: &expReq})
	expReq.ID = e.requestIDByCode(owner, expReq.Code)
	// Replay cùng khoá khi còn hạn: 200 cùng yêu cầu.
	post("203.0.113.60", slotBody("slot-expire-0001", pkg.ID, expStart)).want(t, 200)
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &raceList)
	if raceList.has("2027-01-08", "09:00") {
		t.Error("trong hạn giữ chỗ khung không được hiện trống")
	}
	e.clock.add(25 * time.Hour) // quá hạn 24h
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &raceList)
	if !raceList.has("2027-01-08", "09:00") {
		t.Error("hết hạn giữ chỗ phải tự mở lại khung")
	}
	// Khách khác đặt được; khách cũ tra cứu thấy expired, gửi lại cùng khoá vẫn trả yêu cầu cũ.
	var expGuest map[string]any
	e.do("GET", base+"/requests/"+expReq.Code, "").want(t, 200).into(t, &expGuest)
	if expGuest["request"].(map[string]any)["holdState"] != "expired" {
		t.Errorf("khách cũ phải thấy holdState=expired: %v", expGuest)
	}
	var replay struct {
		Request slotReqResp `json:"request"`
	}
	post("203.0.113.61", slotBody("slot-expire-0001", pkg.ID, expStart)).want(t, 200).into(t, &replay)
	if replay.Request.Code != expReq.Code || replay.Request.HoldState != "expired" {
		t.Errorf("gửi lại cùng khoá sau hết hạn phải trả yêu cầu cũ: %+v", replay.Request)
	}
	var otherWinner struct {
		Request slotReqResp `json:"request"`
	}
	post("203.0.113.62", slotBody("slot-expire-0002", pkg.ID, expStart)).want(t, 201).into(t, &otherWinner)
	otherWinner.Request.ID = e.requestIDByCode(owner, otherWinner.Request.Code)
	// Chủ xác nhận yêu cầu đã hết hạn khi khung đầy → 409 slot_full.
	if r := e.as(owner, "POST", "/v1/booking/requests/"+expReq.ID+"/status", `{"status":"confirmed"}`); r.status != 409 || r.code(t) != "slot_full" {
		t.Errorf("xác nhận hết hạn khi khung đầy phải 409 slot_full: %d %s", r.status, r.body)
	}
	// Huỷ người mới → xác nhận người cũ thành công, giữ chỗ vĩnh viễn; gửi lại cùng khoá vẫn 200.
	e.as(owner, "POST", "/v1/booking/requests/"+otherWinner.Request.ID+"/status", `{"status":"cancelled"}`).want(t, 200)
	var confExp slotReqResp
	e.as(owner, "POST", "/v1/booking/requests/"+expReq.ID+"/status", `{"status":"confirmed"}`).want(t, 200).into(t, &confExp)
	if confExp.Status != "confirmed" || confExp.HoldState != "confirmed" {
		t.Errorf("xác nhận sau khi khung trống sai: %+v", confExp)
	}
	// Danh sách studio hiện khung giờ + trạng thái giữ chỗ.
	var ownerList struct {
		Requests []slotReqResp `json:"requests"`
	}
	e.as(owner, "GET", "/v1/booking/requests", "").want(t, 200).into(t, &ownerList)
	seenConfirmed, seenHeld := false, false
	for _, r := range ownerList.Requests {
		if r.ID == expReq.ID && r.SlotStart != nil && r.SlotTimezone == "Asia/Ho_Chi_Minh" && r.HoldState == "confirmed" && r.HoldExpiresLocal != "" {
			seenConfirmed = true
		}
		if r.ID == otherWinner.Request.ID && r.HoldState == "released" {
			seenHeld = true
		}
	}
	if !seenConfirmed || !seenHeld {
		t.Errorf("danh sách yêu cầu studio thiếu khung giờ/trạng thái giữ chỗ: confirmed=%v released=%v", seenConfirmed, seenHeld)
	}
}

// Studio ở múi giờ khác (America/New_York): khung giờ và hạn giữ chỗ hiển thị theo múi giờ studio.
func TestBookingSlotsTimezoneStudio(t *testing.T) {
	e := newBookEnv(t)
	owner := ids.New()
	pkg, link := e.setupStudio(owner)
	in := availJSON{
		Timezone: "America/New_York", StepMinutes: 60, Capacity: 1, HoldHours: 12, DaysAhead: 7, SlotsEnabled: true,
		WorkingHours: fullWeek("08:00", "20:00"), Blackouts: []blackoutJSON{},
	}
	e.as(owner, "PUT", "/v1/me/booking/availability", marshalBody(t, in)).want(t, 200)
	base := "/book/" + link.Token
	var list slotsResp
	e.do("GET", base+"/slots?packageId="+pkg.ID, "").want(t, 200).into(t, &list)
	if list.Timezone != "America/New_York" || !list.has("2027-01-05", "09:00") {
		t.Fatalf("khung theo múi giờ New York sai: %+v", list)
	}
	// 09:00 giờ New York mùa đông (EST, UTC-5) = 14:00 UTC.
	var created struct {
		Request slotReqResp `json:"request"`
	}
	e.do("POST", base+"/requests", slotBody("ny-slot-000001", pkg.ID, "2027-01-05T14:00:00Z"), "X-IP", "203.0.113.70").want(t, 201).into(t, &created)
	if created.Request.DesiredDate != "2027-01-05" || created.Request.DesiredTime != "09:00" || created.Request.SlotTimezone != "America/New_York" {
		t.Errorf("giờ địa phương studio sai: %+v", created.Request)
	}
	// Hạn giữ chỗ 12h từ t0=09:00 UTC = 04:00 EST → 16:00 cùng ngày giờ New York.
	if created.Request.HoldExpiresLocal != "2026-12-30 16:00" {
		t.Errorf("hạn giữ chỗ theo múi giờ studio sai: %q", created.Request.HoldExpiresLocal)
	}
}

func TestBookingSlotsRateLimit(t *testing.T) {
	e := newBookEnv(t)
	owner := ids.New()
	pkg, link := e.setupStudio(owner)
	e.enableSlots(owner)
	base := "/book/" + link.Token
	for i := 0; i < maxLookupPerWindow; i++ {
		r := e.do("GET", base+"/slots?packageId="+pkg.ID, "", "X-IP", "198.51.100.9")
		if r.status != 200 {
			t.Fatalf("lượt slots %d: %d %s", i+1, r.status, r.body)
		}
	}
	if r := e.do("GET", base+"/slots?packageId="+pkg.ID, "", "X-IP", "198.51.100.9"); r.status != 429 || r.code(t) != "rate_limited" || r.header.Get("Retry-After") == "" {
		t.Errorf("rate limit slots: %d %s", r.status, r.body)
	}
	// IP khác vẫn xem được.
	if r := e.do("GET", base+"/slots?packageId="+pkg.ID, "", "X-IP", "198.51.100.10"); r.status != 200 {
		t.Errorf("IP khác phải xem được slots: %d", r.status)
	}
}
