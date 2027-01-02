package booking

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func localSlotTimes(slots []Slot) []string {
	out := make([]string, 0, len(slots))
	for _, s := range slots {
		out = append(out, s.Date+" "+s.StartTime+"-"+s.EndTime)
	}
	return out
}

func TestValidateAvailability(t *testing.T) {
	ok := AvailabilityInput{
		Timezone: " Asia/Ho_Chi_Minh ", StepMinutes: 30, Capacity: 2, HoldHours: 24, DaysAhead: 14, SlotsEnabled: true,
		WorkingHours: []WorkingHourInput{
			{Weekday: 1, StartTime: "13:30", EndTime: "17:30"},
			{Weekday: 1, StartTime: "09:00", EndTime: "12:00"},
			{Weekday: 7, StartTime: "09:00", EndTime: "11:00"},
		},
		Blackouts: []BlackoutInput{
			{Date: "2027-01-02", Reason: " Tết "},
			{Date: "2027-01-01", StartTime: "12:00", EndTime: "13:00", Reason: "Họp"},
		},
	}
	a, err := ValidateAvailability(ok)
	if err != nil {
		t.Fatalf("cấu hình hợp lệ bị từ chối: %v", err)
	}
	if a.Timezone != "Asia/Ho_Chi_Minh" || a.StepMinutes != 30 || a.Capacity != 2 || !a.SlotsEnabled || a.HoldHours != 24 || a.DaysAhead != 14 {
		t.Errorf("chuẩn hoá sai: %+v", a)
	}
	// Khoảng giờ sắp xếp lại theo thứ rồi giờ bắt đầu; hai khoảng kề nhau (12:00 = 13:30? không kề) hợp lệ.
	sortCheck := AvailabilityInput{
		Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7,
		WorkingHours: []WorkingHourInput{
			{Weekday: 2, StartTime: "13:00", EndTime: "17:00"},
			{Weekday: 2, StartTime: "09:00", EndTime: "12:00"},
		},
	}
	a2, err := ValidateAvailability(sortCheck)
	if err != nil || len(a2.WorkingHours) != 2 || a2.WorkingHours[0].StartMinute != 9*60 || a2.WorkingHours[1].StartMinute != 13*60 {
		t.Errorf("sắp xếp khoảng giờ sai: %+v %v", a2.WorkingHours, err)
	}
	if len(a.Blackouts) != 2 || a.Blackouts[0].Date.Format(dateLayout) != "2027-01-01" || a.Blackouts[0].WholeDay ||
		a.Blackouts[0].Reason != "Họp" || !a.Blackouts[1].WholeDay || a.Blackouts[1].Reason != "Tết" {
		t.Errorf("chuẩn hoá ngày nghỉ sai: %+v", a.Blackouts)
	}
	// Trường hợp sai.
	bad := map[string]AvailabilityInput{
		"thiếu múi giờ":      {StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7},
		"múi giờ lạ":         {Timezone: "Mars/Olympus", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7},
		"múi giờ Local":      {Timezone: "Local", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7},
		"múi giờ quá dài":    {Timezone: strings.Repeat("a", maxTimezoneLength+1), StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7},
		"bước 10":            {Timezone: "UTC", StepMinutes: 10, Capacity: 1, HoldHours: 24, DaysAhead: 7},
		"bước 245":           {Timezone: "UTC", StepMinutes: 245, Capacity: 1, HoldHours: 24, DaysAhead: 7},
		"bước lệch 20":       {Timezone: "UTC", StepMinutes: 20, Capacity: 1, HoldHours: 24, DaysAhead: 7},
		"sức chứa 0":         {Timezone: "UTC", StepMinutes: 60, Capacity: 0, HoldHours: 24, DaysAhead: 7},
		"sức chứa 21":        {Timezone: "UTC", StepMinutes: 60, Capacity: 21, HoldHours: 24, DaysAhead: 7},
		"giữ chỗ 0":          {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 0, DaysAhead: 7},
		"giữ chỗ 169":        {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 169, DaysAhead: 7},
		"số ngày 0":          {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 0},
		"số ngày 61":         {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 61},
		"thứ 0":              {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, WorkingHours: []WorkingHourInput{{Weekday: 0, StartTime: "09:00", EndTime: "10:00"}}},
		"thứ 8":              {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, WorkingHours: []WorkingHourInput{{Weekday: 8, StartTime: "09:00", EndTime: "10:00"}}},
		"giờ bắt đầu sai":    {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, WorkingHours: []WorkingHourInput{{Weekday: 1, StartTime: "9h", EndTime: "10:00"}}},
		"kết thúc ≤ bắt đầu": {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, WorkingHours: []WorkingHourInput{{Weekday: 1, StartTime: "10:00", EndTime: "10:00"}}},
		"chồng khoảng giờ": {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, WorkingHours: []WorkingHourInput{
			{Weekday: 1, StartTime: "09:00", EndTime: "12:00"}, {Weekday: 1, StartTime: "11:30", EndTime: "13:00"},
		}},
		"ngày nghỉ sai":       {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, Blackouts: []BlackoutInput{{Date: "01/02/2027"}}},
		"nghỉ thiếu giờ":      {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, Blackouts: []BlackoutInput{{Date: "2027-01-02", StartTime: "09:00"}}},
		"nghỉ kết thúc trước": {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, Blackouts: []BlackoutInput{{Date: "2027-01-02", StartTime: "12:00", EndTime: "09:00"}}},
		"lý do quá dài":       {Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, Blackouts: []BlackoutInput{{Date: "2027-01-02", Reason: strings.Repeat("x", maxBlackoutReason+1)}}},
	}
	for name, in := range bad {
		if _, err := ValidateAvailability(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: muốn ErrInvalid, nhận %v", name, err)
		}
	}
}

func TestGenerateSlotsWeekdayRangesTimezone(t *testing.T) {
	// 2026-12-30 00:00 UTC = thứ Tư 07:00 giờ Việt Nam.
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	a := Availability{
		Timezone: "Asia/Ho_Chi_Minh", StepMinutes: 30, Capacity: 1, HoldHours: 24, DaysAhead: 10, SlotsEnabled: true,
		WorkingHours: []WorkingHour{
			// Thứ Hai 04/01/2027: hai khoảng, khoảng sáng 09:00-10:30 (3 khung 30' cho gói 30'), chiều 13:00-14:00.
			{Weekday: 1, StartMinute: 9 * 60, EndMinute: 10*60 + 30},
			{Weekday: 1, StartMinute: 13 * 60, EndMinute: 14 * 60},
		},
	}
	slots, err := GenerateSlots(a, 30, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2027-01-04 09:00-09:30", "2027-01-04 09:30-10:00", "2027-01-04 10:00-10:30", "2027-01-04 13:00-13:30", "2027-01-04 13:30-14:00"}
	if got := localSlotTimes(slots); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("khung giờ sai:\n got %v\nwant %v", got, want)
	}
	// 09:00 giờ Việt Nam = 02:00 UTC.
	if !slots[0].Start.Equal(time.Date(2027, 1, 4, 2, 0, 0, 0, time.UTC)) || slots[0].Weekday != 1 {
		t.Errorf("đổi múi giờ sai: %+v", slots[0])
	}
	// 10 ngày từ 30/12 chỉ có một thứ Hai 04/01; không sinh khung ngày khác.
	for _, s := range slots {
		if s.Date != "2027-01-04" {
			t.Errorf("sinh khung ngoài thứ làm việc: %+v", s)
		}
	}
	if len(slots) != 5 {
		t.Errorf("muốn 5 khung, nhận %d", len(slots))
	}
}

func TestGenerateSlotsPastBlackoutHorizonDuration(t *testing.T) {
	// Thứ Hai 04/01/2027: now = 09:40 giờ Việt Nam (02:40 UTC): khung 09:00, 09:30 đã qua; 10:00 còn.
	now := time.Date(2027, 1, 4, 2, 40, 0, 0, time.UTC)
	base := Availability{
		Timezone: "Asia/Ho_Chi_Minh", StepMinutes: 30, Capacity: 1, HoldHours: 24, DaysAhead: 2, SlotsEnabled: true,
		WorkingHours: []WorkingHour{{Weekday: 1, StartMinute: 9 * 60, EndMinute: 12 * 60}},
	}
	slots, err := GenerateSlots(base, 60, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	// Gói 60': 09:00-10:00 (bắt đầu trước now → loại), 09:30-10:30 (loại), 10:00-11:00, 10:30-11:30, 11:00-12:00.
	want := []string{"2027-01-04 10:00-11:00", "2027-01-04 10:30-11:30", "2027-01-04 11:00-12:00"}
	if got := localSlotTimes(slots); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("lọc quá khứ/độ dài gói sai:\n got %v\nwant %v", got, want)
	}
	// Blackout cả ngày và khoảng giờ.
	withBlack := base
	withBlack.Blackouts = []Blackout{
		{Date: time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC), WholeDay: false, StartMinute: 10*60 + 30, EndMinute: 11 * 60},
	}
	slots, _ = GenerateSlots(withBlack, 30, nil, now)
	wantB := []string{"2027-01-04 10:00-10:30", "2027-01-04 11:00-11:30", "2027-01-04 11:30-12:00"}
	if got := localSlotTimes(slots); fmt.Sprint(got) != fmt.Sprint(wantB) {
		t.Errorf("blackout theo khung giờ sai:\n got %v\nwant %v", got, wantB)
	}
	fullDay := base
	fullDay.Blackouts = []Blackout{{Date: time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC), WholeDay: true}}
	if slots, _ := GenerateSlots(fullDay, 30, nil, now); len(slots) != 0 {
		t.Errorf("blackout cả ngày vẫn còn khung: %v", localSlotTimes(slots))
	}
	// Ngoài số ngày nhận trước: DaysAhead=1 chỉ còn ngày hôm nay; với now thứ Ba 05/01 thì thứ Hai không còn.
	tuesday := time.Date(2027, 1, 5, 1, 0, 0, 0, time.UTC)
	oneDay := base
	oneDay.DaysAhead = 1
	if slots, _ := GenerateSlots(oneDay, 30, nil, tuesday); len(slots) != 0 {
		t.Errorf("khung ngoài DaysAhead vẫn hiện: %v", localSlotTimes(slots))
	}
	// Gói dài hơn khoảng làm việc: không có khung.
	if slots, _ := GenerateSlots(base, 200, nil, now); len(slots) != 0 {
		t.Errorf("gói dài hơn khoảng làm việc vẫn có khung: %v", localSlotTimes(slots))
	}
}

func TestGenerateSlotsCapacityAndOverlap(t *testing.T) {
	now := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC) // 07:00 giờ VN thứ Hai
	a := Availability{
		Timezone: "Asia/Ho_Chi_Minh", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 1, SlotsEnabled: true,
		WorkingHours: []WorkingHour{{Weekday: 1, StartMinute: 8 * 60, EndMinute: 14 * 60}},
	}
	booked := []SlotBooking{{
		Start: time.Date(2027, 1, 4, 2, 0, 0, 0, time.UTC), // 09:00
		End:   time.Date(2027, 1, 4, 4, 0, 0, 0, time.UTC), // 11:00
	}}
	// Gói 120': các khung 08-10, 09-11, 10-12 chồng lấn; 11-13 và 12-14 trống.
	slots, err := GenerateSlots(a, 120, booked, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2027-01-04 11:00-13:00", "2027-01-04 12:00-14:00"}
	if got := localSlotTimes(slots); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("sức chứa 1 sai:\n got %v\nwant %v", got, want)
	}
	// Sức chứa 2: một yêu cầu đang chiếm vẫn còn chỗ.
	a.Capacity = 2
	slots, _ = GenerateSlots(a, 60, booked, now)
	if len(slots) != 6 {
		t.Errorf("sức chứa 2 với 1 yêu cầu: muốn đủ 6 khung, nhận %v", localSlotTimes(slots))
	}
}

func TestGenerateSlotsDST(t *testing.T) {
	// Mỹ: 2027-03-14 02:00 nhảy lên 03:00 (EDT). Chủ nhật 00:00–05:00 bước 60'.
	now := time.Date(2027, 3, 14, 0, 0, 0, 0, time.UTC) // 2027-03-13 19:00 EST, còn trước Chủ nhật
	a := Availability{
		Timezone: "America/New_York", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 2, SlotsEnabled: true,
		WorkingHours: []WorkingHour{{Weekday: 7, StartMinute: 0, EndMinute: 5 * 60}},
	}
	slots, err := GenerateSlots(a, 60, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	// Chỉ Chủ nhật 14/03 (DaysAhead 2 gồm 13/03 thứ Bảy và 14/03 Chủ nhật).
	want := []string{"2027-03-14 00:00-01:00", "2027-03-14 01:00-03:00", "2027-03-14 03:00-04:00", "2027-03-14 04:00-05:00"}
	if got := localSlotTimes(slots); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("DST mùa hè sai:\n got %v\nwant %v", got, want)
	}
	// Không có giờ tường 02:00; các thời điểm UTC cách đều 1 giờ.
	for i, sl := range slots {
		if !sl.Start.Equal(time.Date(2027, 3, 14, 5+i, 0, 0, 0, time.UTC)) {
			t.Errorf("slot %d không đúng mốc UTC qua DST: %v", i, sl.Start)
		}
	}
	// Mùa thu: 2027-11-07 02:00 lùi về 01:00; giờ 01:00 xuất hiện hai lần (hai thời điểm thật).
	nowFall := time.Date(2027, 11, 7, 4, 0, 0, 0, time.UTC) // 2027-11-07 00:00 EDT
	fall := Availability{
		Timezone: "America/New_York", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 1, SlotsEnabled: true,
		WorkingHours: []WorkingHour{{Weekday: 7, StartMinute: 0, EndMinute: 3 * 60}},
	}
	slotsFall, err := GenerateSlots(fall, 60, nil, nowFall)
	if err != nil {
		t.Fatal(err)
	}
	if len(slotsFall) != 4 {
		t.Fatalf("DST mùa thu: muốn 4 khung, nhận %v", localSlotTimes(slotsFall))
	}
	seen := map[int64]bool{}
	twice := 0
	for _, sl := range slotsFall {
		if seen[sl.Start.Unix()] {
			t.Errorf("trùng thời điểm UTC: %v", sl.Start)
		}
		seen[sl.Start.Unix()] = true
		if sl.StartTime == "01:00" {
			twice++
		}
	}
	if twice != 2 || slotsFall[0].StartTime != "00:00" || slotsFall[3].StartTime != "02:00" {
		t.Errorf("giờ lặp mùa thu sai: %v", localSlotTimes(slotsFall))
	}
}

func TestSlotInSchedule(t *testing.T) {
	now := time.Date(2027, 1, 4, 1, 0, 0, 0, time.UTC) // 08:00 giờ VN thứ Hai
	a := Availability{
		Timezone: "Asia/Ho_Chi_Minh", StepMinutes: 60, Capacity: 1, HoldHours: 24, DaysAhead: 7, SlotsEnabled: true,
		WorkingHours: []WorkingHour{{Weekday: 1, StartMinute: 9 * 60, EndMinute: 12 * 60}, {Weekday: 2, StartMinute: 9 * 60, EndMinute: 12 * 60}},
		Blackouts:    []Blackout{{Date: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), WholeDay: false, StartMinute: 10 * 60, EndMinute: 11 * 60}},
	}
	okSlot := time.Date(2027, 1, 4, 2, 0, 0, 0, time.UTC) // 09:00 VN
	if sl, ok, err := SlotInSchedule(a, okSlot, 60, now); err != nil || !ok || sl.EndTime != "10:00" {
		t.Errorf("khung hợp lệ bị từ chối: %+v ok=%v err=%v", sl, ok, err)
	}
	for name, c := range map[string]struct {
		start time.Time
		dur   int
	}{
		"lệch lưới":     {time.Date(2027, 1, 4, 2, 15, 0, 0, time.UTC), 60},
		"quá khứ":       {time.Date(2027, 1, 4, 1, 0, 0, 0, time.UTC), 60}, // 08:00 VN trước giờ làm
		"sai thứ":       {time.Date(2027, 1, 6, 2, 0, 0, 0, time.UTC), 60}, // thứ Tư không làm việc
		"tràn khoảng":   {time.Date(2027, 1, 4, 4, 0, 0, 0, time.UTC), 90}, // 11:00 + 90' > 12:00
		"blackout":      {time.Date(2027, 1, 5, 3, 0, 0, 0, time.UTC), 60}, // thứ Ba 10:00 VN nghỉ
		"ngoài horizon": {time.Date(2027, 1, 18, 2, 0, 0, 0, time.UTC), 60},
	} {
		if _, ok, err := SlotInSchedule(a, c.start, c.dur, now); err != nil || ok {
			t.Errorf("%s: muốn không thuộc lịch, nhận ok=%v err=%v", name, ok, err)
		}
	}
	// Khung kết thúc đúng cuối khoảng làm việc vẫn hợp lệ.
	if _, ok, _ := SlotInSchedule(a, time.Date(2027, 1, 4, 3, 0, 0, 0, time.UTC), 120, now); !ok {
		t.Error("khung 10:00-12:00 sát cuối khoảng làm việc phải hợp lệ")
	}
}

func TestHoldStateAndDesiredStart(t *testing.T) {
	start := time.Date(2027, 1, 5, 2, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	hold := time.Date(2027, 1, 3, 9, 0, 0, 0, time.UTC)
	r := BookingRequest{
		DesiredDate: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), DesiredTime: "09:00",
		SlotStart: &start, SlotEnd: &end, SlotTimezone: "Asia/Ho_Chi_Minh", HoldExpiresAt: &hold, Status: StatusPending,
	}
	if r.HoldState(hold.Add(-time.Second)) != "held" || !r.HoldsSlot(hold.Add(-time.Second)) {
		t.Error("trong hạn giữ chỗ phải held")
	}
	if r.HoldState(hold.Add(time.Second)) != "expired" || r.HoldsSlot(hold.Add(time.Second)) {
		t.Error("hết hạn giữ chỗ phải expired và nhả khung")
	}
	r.Status = StatusConfirmed
	if r.HoldState(hold.Add(time.Hour)) != "confirmed" || !r.HoldsSlot(hold.Add(time.Hour)) {
		t.Error("đã xác nhận giữ khung kể cả quá hạn giữ chỗ cũ")
	}
	r.Status = StatusCancelled
	if r.HoldState(hold.Add(time.Hour)) != "released" || r.HoldsSlot(hold.Add(time.Hour)) {
		t.Error("đã huỷ phải nhả khung")
	}
	// Giờ buổi chụp theo khung đã chọn (UTC thật), không phải diễn giải giờ địa phương là UTC.
	if !r.DesiredStart().Equal(start) {
		t.Errorf("DesiredStart = %v, muốn %v", r.DesiredStart(), start)
	}
	flex := BookingRequest{DesiredDate: time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), DesiredTime: "14:45"}
	if got := flex.DesiredStart().Format("2006-01-02 15:04"); got != "2027-01-15 14:45" {
		t.Errorf("yêu cầu tự do DesiredStart = %s", got)
	}
	if flex.HoldState(hold) != "" || flex.HoldsSlot(hold) {
		t.Error("yêu cầu tự do không có trạng thái giữ chỗ")
	}
}
