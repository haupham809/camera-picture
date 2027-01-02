package booking

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	// Nhúng cơ sở dữ liệu múi giờ vào binary để LoadLocation chạy được cả trên
	// máy chủ thiếu zoneinfo (container tối giản).
	_ "time/tzdata"
)

// Lịch làm việc + khung giờ + giữ chỗ (TN-25). Mọi thời điểm lưu trong DB là UTC;
// giờ làm việc, ngày nghỉ và giờ hiển thị cho khách hiểu theo múi giờ IANA của
// studio. Sức chứa tính theo số yêu cầu còn hiệu lực chồng lấn lên khoảng giờ.
const (
	DefaultTimezone = "Asia/Ho_Chi_Minh"

	defaultStepMinutes = 60
	defaultCapacity    = 1
	defaultHoldHours   = 24
	defaultDaysAhead   = 14

	minStepMinutes    = 15
	maxStepMinutes    = 240
	minCapacity       = 1
	maxCapacity       = 20
	minHoldHours      = 1
	maxHoldHours      = 168
	minDaysAhead      = 1
	maxDaysAhead      = 60
	maxWorkingHours   = 50
	maxBlackouts      = 200
	maxBlackoutReason = 120
	maxTimezoneLength = 64

	codeSlotFull        = "slot_full"
	codeSlotUnavailable = "slot_unavailable"
)

var (
	// ErrSlotFull: khung giờ đã đủ sức chứa (hoặc vừa có người khác đặt).
	ErrSlotFull = errors.New("khung giờ đã đầy")
	// ErrSlotUnavailable: khung giờ không thuộc lịch làm việc, đã qua, vào ngày nghỉ
	// hoặc ngoài số ngày nhận đặt trước.
	ErrSlotUnavailable = errors.New("khung giờ không còn trống")
)

// WorkingHour là một khoảng làm việc trong ngày (ISO weekday 1 = thứ Hai … 7 = Chủ nhật).
type WorkingHour struct {
	ID          string
	Weekday     int
	StartMinute int
	EndMinute   int
}

// Blackout là ngày hoặc khoảng giờ nghỉ theo múi giờ studio. WholeDay=true bỏ qua
// StartMinute/EndMinute.
type Blackout struct {
	ID          string
	Date        time.Time // 00:00 UTC của ngày theo lịch studio
	WholeDay    bool
	StartMinute int
	EndMinute   int
	Reason      string
	CreatedAt   time.Time
}

// Availability là cấu hình lịch của studio.
type Availability struct {
	Timezone     string
	StepMinutes  int
	Capacity     int
	HoldHours    int
	DaysAhead    int
	SlotsEnabled bool
	WorkingHours []WorkingHour
	Blackouts    []Blackout
	UpdatedAt    time.Time
}

// AvailabilityInput là thân PUT /v1/me/booking/availability; giờ dạng "HH:MM".
type AvailabilityInput struct {
	Timezone     string             `json:"timezone"`
	StepMinutes  int                `json:"stepMinutes"`
	Capacity     int                `json:"capacity"`
	HoldHours    int                `json:"holdHours"`
	DaysAhead    int                `json:"daysAhead"`
	SlotsEnabled bool               `json:"slotsEnabled"`
	WorkingHours []WorkingHourInput `json:"workingHours"`
	Blackouts    []BlackoutInput    `json:"blackouts"`
}

type WorkingHourInput struct {
	Weekday   int    `json:"weekday"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
}

type BlackoutInput struct {
	Date      string `json:"date"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	Reason    string `json:"reason"`
}

// SlotBooking là một yêu cầu đang chiếm khung giờ (đã xác nhận hoặc chờ còn hạn giữ chỗ).
type SlotBooking struct {
	Start time.Time
	End   time.Time
}

// Slot là một khung giờ còn trống; Start/End là UTC, các trường chữ theo múi giờ studio.
type Slot struct {
	Start     time.Time
	End       time.Time
	Date      string
	StartTime string
	EndTime   string
	Weekday   int
}

// DefaultAvailability: chưa cấu hình gì thì studio ở chế độ tự do (flexible) như
// TN-22, múi giờ Việt Nam, giữ chỗ 24 giờ, chưa có khoảng làm việc nào.
func DefaultAvailability() Availability {
	return Availability{
		Timezone: DefaultTimezone, StepMinutes: defaultStepMinutes, Capacity: defaultCapacity,
		HoldHours: defaultHoldHours, DaysAhead: defaultDaysAhead,
		WorkingHours: []WorkingHour{}, Blackouts: []Blackout{},
	}
}

func parseClockMinutes(s string) (int, error) {
	s = strings.TrimSpace(s)
	if !timeRe.MatchString(s) {
		return 0, fmt.Errorf("%w: giờ phải theo dạng HH:MM", ErrInvalid)
	}
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil {
		return 0, fmt.Errorf("%w: giờ phải theo dạng HH:MM", ErrInvalid)
	}
	return h*60 + m, nil
}

// FormatMinutes đổi số phút từ 0h sang "HH:MM" (1440 → "24:00" dùng cho mốc kết thúc).
func formatMinutes(min int) string {
	if min < 0 {
		min = 0
	}
	return fmt.Sprintf("%02d:%02d", min/60, min%60)
}

func validTimezone(tz string) error {
	if tz == "" {
		return fmt.Errorf("%w: hãy nhập múi giờ IANA, ví dụ Asia/Ho_Chi_Minh", ErrInvalid)
	}
	if len(tz) > maxTimezoneLength {
		return fmt.Errorf("%w: tên múi giờ dài quá %d ký tự", ErrInvalid, maxTimezoneLength)
	}
	if strings.EqualFold(tz, "Local") {
		return fmt.Errorf("%w: múi giờ phải là tên IANA, không dùng Local", ErrInvalid)
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("%w: múi giờ %q không hợp lệ (dùng tên IANA, ví dụ Asia/Ho_Chi_Minh)", ErrInvalid, tz)
	}
	return nil
}

// ValidateAvailability kiểm toàn bộ cấu hình lịch và chuẩn hoá (sắp xếp khoảng giờ,
// ngày nghỉ). ID do service sinh; ở đây để rỗng.
func ValidateAvailability(in AvailabilityInput) (Availability, error) {
	tz := strings.TrimSpace(in.Timezone)
	if err := validTimezone(tz); err != nil {
		return Availability{}, err
	}
	if in.StepMinutes < minStepMinutes || in.StepMinutes > maxStepMinutes || in.StepMinutes%15 != 0 {
		return Availability{}, fmt.Errorf("%w: bước giờ phải là bội của 15 trong khoảng %d..%d phút", ErrInvalid, minStepMinutes, maxStepMinutes)
	}
	if in.Capacity < minCapacity || in.Capacity > maxCapacity {
		return Availability{}, fmt.Errorf("%w: sức chứa mỗi khung giờ phải trong khoảng %d..%d", ErrInvalid, minCapacity, maxCapacity)
	}
	if in.HoldHours < minHoldHours || in.HoldHours > maxHoldHours {
		return Availability{}, fmt.Errorf("%w: thời gian giữ chỗ phải trong khoảng %d..%d giờ", ErrInvalid, minHoldHours, maxHoldHours)
	}
	if in.DaysAhead < minDaysAhead || in.DaysAhead > maxDaysAhead {
		return Availability{}, fmt.Errorf("%w: số ngày nhận đặt trước phải trong khoảng %d..%d", ErrInvalid, minDaysAhead, maxDaysAhead)
	}
	if len(in.WorkingHours) > maxWorkingHours {
		return Availability{}, fmt.Errorf("%w: tối đa %d khoảng làm việc mỗi tuần", ErrInvalid, maxWorkingHours)
	}
	hours := make([]WorkingHour, 0, len(in.WorkingHours))
	for _, wh := range in.WorkingHours {
		if wh.Weekday < 1 || wh.Weekday > 7 {
			return Availability{}, fmt.Errorf("%w: thứ trong tuần phải từ 1 (thứ Hai) đến 7 (Chủ nhật)", ErrInvalid)
		}
		start, err := parseClockMinutes(wh.StartTime)
		if err != nil {
			return Availability{}, fmt.Errorf("%w: giờ bắt đầu", err)
		}
		end, err := parseClockMinutes(wh.EndTime)
		if err != nil {
			return Availability{}, fmt.Errorf("%w: giờ kết thúc", err)
		}
		if start >= end {
			return Availability{}, fmt.Errorf("%w: giờ kết thúc phải sau giờ bắt đầu", ErrInvalid)
		}
		hours = append(hours, WorkingHour{Weekday: wh.Weekday, StartMinute: start, EndMinute: end})
	}
	sort.SliceStable(hours, func(i, j int) bool {
		if hours[i].Weekday != hours[j].Weekday {
			return hours[i].Weekday < hours[j].Weekday
		}
		if hours[i].StartMinute != hours[j].StartMinute {
			return hours[i].StartMinute < hours[j].StartMinute
		}
		return hours[i].EndMinute < hours[j].EndMinute
	})
	for i := 1; i < len(hours); i++ {
		if hours[i].Weekday == hours[i-1].Weekday && hours[i].StartMinute < hours[i-1].EndMinute {
			return Availability{}, fmt.Errorf("%w: các khoảng giờ trong cùng ngày không được chồng nhau", ErrInvalid)
		}
	}
	if len(in.Blackouts) > maxBlackouts {
		return Availability{}, fmt.Errorf("%w: tối đa %d ngày/khung giờ nghỉ", ErrInvalid, maxBlackouts)
	}
	blackouts := make([]Blackout, 0, len(in.Blackouts))
	for _, b := range in.Blackouts {
		day, err := time.ParseInLocation(dateLayout, strings.TrimSpace(b.Date), time.UTC)
		if err != nil {
			return Availability{}, fmt.Errorf("%w: ngày nghỉ phải theo dạng YYYY-MM-DD", ErrInvalid)
		}
		st, en := strings.TrimSpace(b.StartTime), strings.TrimSpace(b.EndTime)
		out := Blackout{Date: day}
		switch {
		case st == "" && en == "":
			out.WholeDay = true
		case st == "" || en == "":
			return Availability{}, fmt.Errorf("%w: khung giờ nghỉ cần đủ giờ bắt đầu và kết thúc (hoặc để trống cả hai cho cả ngày)", ErrInvalid)
		default:
			start, err := parseClockMinutes(st)
			if err != nil {
				return Availability{}, fmt.Errorf("%w: giờ nghỉ bắt đầu", err)
			}
			end, err := parseClockMinutes(en)
			if err != nil {
				return Availability{}, fmt.Errorf("%w: giờ nghỉ kết thúc", err)
			}
			if start >= end {
				return Availability{}, fmt.Errorf("%w: giờ nghỉ kết thúc phải sau giờ bắt đầu", ErrInvalid)
			}
			out.StartMinute, out.EndMinute = start, end
		}
		reason, err := cleanText("lý do nghỉ", b.Reason, maxBlackoutReason, false)
		if err != nil {
			return Availability{}, err
		}
		out.Reason = reason
		blackouts = append(blackouts, out)
	}
	sort.SliceStable(blackouts, func(i, j int) bool {
		if c := blackouts[i].Date.Compare(blackouts[j].Date); c != 0 {
			return c < 0
		}
		if blackouts[i].WholeDay != blackouts[j].WholeDay {
			return blackouts[i].WholeDay
		}
		if blackouts[i].StartMinute != blackouts[j].StartMinute {
			return blackouts[i].StartMinute < blackouts[j].StartMinute
		}
		return blackouts[i].EndMinute < blackouts[j].EndMinute
	})
	return Availability{
		Timezone: tz, StepMinutes: in.StepMinutes, Capacity: in.Capacity,
		HoldHours: in.HoldHours, DaysAhead: in.DaysAhead, SlotsEnabled: in.SlotsEnabled,
		WorkingHours: hours, Blackouts: blackouts,
	}, nil
}

// effectiveAvailability điền mặc định cho cấu hình đọc từ DB (dữ liệu cũ/thiếu).
func effectiveAvailability(a Availability) Availability {
	if strings.TrimSpace(a.Timezone) == "" {
		a.Timezone = DefaultTimezone
	}
	if a.StepMinutes < minStepMinutes || a.StepMinutes > maxStepMinutes {
		a.StepMinutes = defaultStepMinutes
	}
	if a.Capacity < minCapacity || a.Capacity > maxCapacity {
		a.Capacity = defaultCapacity
	}
	if a.HoldHours < minHoldHours || a.HoldHours > maxHoldHours {
		a.HoldHours = defaultHoldHours
	}
	if a.DaysAhead < minDaysAhead || a.DaysAhead > maxDaysAhead {
		a.DaysAhead = defaultDaysAhead
	}
	if a.WorkingHours == nil {
		a.WorkingHours = []WorkingHour{}
	}
	if a.Blackouts == nil {
		a.Blackouts = []Blackout{}
	}
	return a
}

func (a Availability) location() (*time.Location, error) {
	tz := strings.TrimSpace(a.Timezone)
	if tz == "" {
		tz = DefaultTimezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("%w: múi giờ %q không hợp lệ", ErrInvalid, tz)
	}
	return loc, nil
}

func isoWeekday(w time.Weekday) int {
	if w == time.Sunday {
		return 7
	}
	return int(w)
}

func blackoutInterval(b Blackout, loc *time.Location) (time.Time, time.Time) {
	d := b.Date.UTC()
	if b.WholeDay {
		return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc),
			time.Date(d.Year(), d.Month(), d.Day()+1, 0, 0, 0, 0, loc)
	}
	return time.Date(d.Year(), d.Month(), d.Day(), b.StartMinute/60, b.StartMinute%60, 0, 0, loc),
		time.Date(d.Year(), d.Month(), d.Day(), b.EndMinute/60, b.EndMinute%60, 0, 0, loc)
}

func blackoutOverlaps(blackouts []Blackout, loc *time.Location, start, end time.Time) bool {
	for _, b := range blackouts {
		bs, be := blackoutInterval(b, loc)
		if bs.Before(end) && be.After(start) {
			return true
		}
	}
	return false
}

func overlapCount(booked []SlotBooking, start, end time.Time) int {
	n := 0
	for _, b := range booked {
		if b.Start.Before(end) && b.End.After(start) {
			n++
		}
	}
	return n
}

// GenerateSlots sinh các khung giờ còn trống trong DaysAhead ngày (tính từ hôm nay
// theo múi giờ studio). Khung bắt đầu từ đầu mỗi khoảng làm việc rồi cộng dần
// StepMinutes theo thời gian thực (qua DST, giờ tường bị nhảy có thể thiếu/lặp);
// cả buổi (DurationMinutes) phải nằm trọn trong khoảng làm việc, không chồng
// blackout, không ở quá khứ và còn sức chứa (đếm yêu cầu đang chiếm khung).
func GenerateSlots(a Availability, durationMinutes int, booked []SlotBooking, now time.Time) ([]Slot, error) {
	a = effectiveAvailability(a)
	loc, err := a.location()
	if err != nil {
		return nil, err
	}
	if durationMinutes <= 0 {
		durationMinutes = 1
	}
	dur := time.Duration(durationMinutes) * time.Minute
	step := time.Duration(a.StepMinutes) * time.Minute
	byWeekday := map[int][]WorkingHour{}
	for _, wh := range a.WorkingHours {
		byWeekday[wh.Weekday] = append(byWeekday[wh.Weekday], wh)
	}
	for k := range byWeekday {
		sort.SliceStable(byWeekday[k], func(i, j int) bool { return byWeekday[k][i].StartMinute < byWeekday[k][j].StartMinute })
	}
	nowLocal := now.In(loc)
	today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	out := []Slot{}
	for d := 0; d < a.DaysAhead; d++ {
		day := today.AddDate(0, 0, d)
		wd := isoWeekday(day.Weekday())
		for _, wh := range byWeekday[wd] {
			rangeStart := time.Date(day.Year(), day.Month(), day.Day(), wh.StartMinute/60, wh.StartMinute%60, 0, 0, loc)
			rangeEnd := time.Date(day.Year(), day.Month(), day.Day(), wh.EndMinute/60, wh.EndMinute%60, 0, 0, loc)
			for t := rangeStart; !t.Add(dur).After(rangeEnd); t = t.Add(step) {
				if t.Before(now) {
					continue
				}
				slotEnd := t.Add(dur)
				if blackoutOverlaps(a.Blackouts, loc, t, slotEnd) {
					continue
				}
				if overlapCount(booked, t, slotEnd) >= a.Capacity {
					continue
				}
				out = append(out, Slot{
					Start: t.UTC(), End: slotEnd.UTC(), Date: day.Format(dateLayout),
					StartTime: t.In(loc).Format("15:04"), EndTime: slotEnd.In(loc).Format("15:04"), Weekday: wd,
				})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}

// SlotInSchedule kiểm khung start (UTC) có đúng là một khung của lịch (kể cả đã
// trừ blackout/quá khứ/ngoài số ngày nhận trước) cho gói dài durationMinutes.
func SlotInSchedule(a Availability, start time.Time, durationMinutes int, now time.Time) (Slot, bool, error) {
	slots, err := GenerateSlots(a, durationMinutes, nil, now)
	if err != nil {
		return Slot{}, false, err
	}
	want := start.UTC()
	for _, sl := range slots {
		if sl.Start.Equal(want) {
			return sl, true, nil
		}
	}
	return Slot{}, false, nil
}

// localAt đổi thời điểm sang giờ tường theo tz (rơi về UTC nếu tz hỏng, chỉ để hiển thị).
func localAt(t time.Time, tz string) time.Time {
	loc, err := time.LoadLocation(strings.TrimSpace(tz))
	if err != nil {
		return t.UTC()
	}
	return t.In(loc)
}

// HoldsSlot: yêu cầu còn chiếm khung giờ tại thời điểm now — đã xác nhận thì giữ
// đến khi huỷ/hoàn tất; chờ xác nhận chỉ giữ tới hạn hold_expires_at.
func (r BookingRequest) HoldsSlot(now time.Time) bool {
	if r.SlotStart == nil || r.SlotEnd == nil {
		return false
	}
	switch r.Status {
	case StatusConfirmed:
		return true
	case StatusPending:
		return r.HoldExpiresAt != nil && now.Before(*r.HoldExpiresAt)
	}
	return false
}

// HoldState mô tả trạng thái giữ chỗ cho giao diện: held/expired/confirmed/released;
// yêu cầu tự do (không có khung) trả rỗng.
func (r BookingRequest) HoldState(now time.Time) string {
	if r.SlotStart == nil {
		return ""
	}
	switch r.Status {
	case StatusConfirmed:
		return "confirmed"
	case StatusPending:
		if r.HoldExpiresAt != nil && now.Before(*r.HoldExpiresAt) {
			return "held"
		}
		return "expired"
	default:
		return "released"
	}
}
