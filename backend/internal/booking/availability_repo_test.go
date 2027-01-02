package booking

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

func sampleAvailability() Availability {
	return Availability{
		Timezone: "Asia/Ho_Chi_Minh", StepMinutes: 30, Capacity: 3, HoldHours: 24, DaysAhead: 14, SlotsEnabled: true,
		WorkingHours: []WorkingHour{
			{ID: ids.New(), Weekday: 1, StartMinute: 9 * 60, EndMinute: 12 * 60},
			{ID: ids.New(), Weekday: 2, StartMinute: 13*60 + 30, EndMinute: 17 * 60},
		},
		Blackouts: []Blackout{
			{ID: ids.New(), Date: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), WholeDay: true, Reason: "Tết", CreatedAt: t0},
			{ID: ids.New(), Date: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), StartMinute: 10 * 60, EndMinute: 11 * 60, Reason: "Họp", CreatedAt: t0},
		},
		UpdatedAt: t0,
	}
}

func slotRequest(link BookingLink, key, code string, start, end time.Time) BookingRequest {
	r := sampleRequest(link, key)
	r.Code = code
	st, en := start.UTC(), end.UTC()
	r.SlotStart, r.SlotEnd, r.SlotTimezone = &st, &en, "Asia/Ho_Chi_Minh"
	hold := r.CreatedAt.Add(24 * time.Hour)
	r.HoldExpiresAt = &hold
	return r
}

func TestRepoAvailability(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		owner, other := f.user(t), f.user(t)
		if _, err := f.repo().Availability(ctx, owner); !errors.Is(err, ErrNotFound) {
			t.Fatalf("chưa cấu hình phải ErrNotFound: %v", err)
		}
		a := sampleAvailability()
		if err := f.repo().PutAvailability(ctx, owner, a); err != nil {
			t.Fatal(err)
		}
		got, err := f.repo().Availability(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		if got.Timezone != a.Timezone || got.StepMinutes != a.StepMinutes || got.Capacity != a.Capacity ||
			got.HoldHours != a.HoldHours || got.DaysAhead != a.DaysAhead || !got.SlotsEnabled || !got.UpdatedAt.Equal(a.UpdatedAt) {
			t.Errorf("cấu hình lưu/đọc sai: %+v", got)
		}
		if len(got.WorkingHours) != 2 || got.WorkingHours[0].ID != a.WorkingHours[0].ID || got.WorkingHours[0].Weekday != 1 ||
			got.WorkingHours[0].StartMinute != 540 || got.WorkingHours[0].EndMinute != 720 ||
			got.WorkingHours[1].StartMinute != 13*60+30 || got.WorkingHours[1].EndMinute != 1020 {
			t.Errorf("khoảng làm việc sai: %+v", got.WorkingHours)
		}
		if len(got.Blackouts) != 2 || !got.Blackouts[0].WholeDay || got.Blackouts[0].Reason != "Tết" ||
			got.Blackouts[0].Date.Format(dateLayout) != "2027-01-01" || got.Blackouts[1].WholeDay ||
			got.Blackouts[1].StartMinute != 600 || got.Blackouts[1].EndMinute != 660 || got.Blackouts[1].Reason != "Họp" {
			t.Errorf("ngày nghỉ sai: %+v", got.Blackouts)
		}
		// Người khác không thấy cấu hình.
		if _, err := f.repo().Availability(ctx, other); !errors.Is(err, ErrNotFound) {
			t.Errorf("cấu hình người khác phải ErrNotFound: %v", err)
		}
		// Ghi đè thay thế toàn bộ khoảng giờ và ngày nghỉ.
		a2 := Availability{
			Timezone: "UTC", StepMinutes: 60, Capacity: 1, HoldHours: 12, DaysAhead: 7, SlotsEnabled: false,
			WorkingHours: []WorkingHour{{ID: ids.New(), Weekday: 7, StartMinute: 8 * 60, EndMinute: 10 * 60}},
			Blackouts:    []Blackout{}, UpdatedAt: t0.Add(time.Hour),
		}
		if err := f.repo().PutAvailability(ctx, owner, a2); err != nil {
			t.Fatal(err)
		}
		got2, err := f.repo().Availability(ctx, owner)
		if err != nil || got2.Timezone != "UTC" || got2.Capacity != 1 || got2.SlotsEnabled || len(got2.WorkingHours) != 1 ||
			got2.WorkingHours[0].Weekday != 7 || len(got2.Blackouts) != 0 || !got2.UpdatedAt.Equal(t0.Add(time.Hour)) {
			t.Errorf("ghi đè cấu hình sai: %+v %v", got2, err)
		}
	})
}

func TestRepoSlotBookingsAndByKey(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		owner, other := f.user(t), f.user(t)
		a := DefaultAvailability()
		a.SlotsEnabled, a.Capacity = true, 3
		if err := f.repo().PutAvailability(ctx, owner, a); err != nil {
			t.Fatal(err)
		}
		link := sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &link, 10); err != nil {
			t.Fatal(err)
		}
		start := time.Date(2027, 1, 4, 2, 0, 0, 0, time.UTC)
		end := start.Add(2 * time.Hour)
		pending := slotRequest(link, "slot-key-0001", "BK-A1000001", start, end)
		if replayed, err := f.repo().CreateRequest(ctx, link, &pending, 100, 30); err != nil || replayed {
			t.Fatalf("tạo yêu cầu chờ: %v %v", err, replayed)
		}
		// Cùng khoá trả lại yêu cầu cũ.
		if old, err := f.repo().RequestByKey(ctx, link.ID, "slot-key-0001"); err != nil || old.ID != pending.ID || old.SlotStart == nil || !old.SlotStart.Equal(start) {
			t.Errorf("RequestByKey sai: %+v %v", old, err)
		}
		if _, err := f.repo().RequestByKey(ctx, link.ID, "slot-key-other"); !errors.Is(err, ErrNotFound) {
			t.Errorf("khoá lạ phải ErrNotFound: %v", err)
		}
		if _, err := f.repo().RequestByKey(ctx, other, "slot-key-0001"); !errors.Is(err, ErrNotFound) {
			t.Errorf("link khác phải ErrNotFound: %v", err)
		}

		// Yêu cầu chờ hết hạn giữ chỗ: không còn chiếm khung.
		past := pending.CreatedAt.Add(24*time.Hour + time.Minute)
		if list, err := f.repo().SlotBookings(ctx, owner, start.Add(-time.Hour), end.Add(time.Hour), past); err != nil || len(list) != 0 {
			t.Errorf("hết hạn giữ chỗ vẫn chiếm khung: %+v %v", list, err)
		}
		if list, err := f.repo().SlotBookings(ctx, owner, start.Add(-time.Hour), end.Add(time.Hour), pending.CreatedAt); err != nil || len(list) != 1 || !list[0].Start.Equal(start) || !list[0].End.Equal(end) {
			t.Errorf("trong hạn giữ chỗ phải chiếm khung: %+v %v", list, err)
		}
		// Đã xác nhận thì giữ khung kể cả sau hạn giữ chỗ cũ (còn chỗ vì capacity chưa đặt = mặc định 1?).
		confirmed, err := f.repo().SetRequestStatus(ctx, owner, pending.ID, StatusConfirmed, pending.CreatedAt.Add(time.Minute))
		if err != nil || confirmed.Status != StatusConfirmed {
			t.Fatalf("xác nhận: %+v %v", confirmed, err)
		}
		if list, err := f.repo().SlotBookings(ctx, owner, start.Add(-time.Hour), end.Add(time.Hour), past); err != nil || len(list) != 1 {
			t.Errorf("đã xác nhận phải giữ khung: %+v %v", list, err)
		}
		// Huỷ nhả khung.
		if _, err := f.repo().SetRequestStatus(ctx, owner, pending.ID, StatusCancelled, pending.CreatedAt.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if list, err := f.repo().SlotBookings(ctx, owner, start.Add(-time.Hour), end.Add(time.Hour), past); err != nil || len(list) != 0 {
			t.Errorf("đã huỷ phải nhả khung: %+v %v", list, err)
		}
		if list, err := f.repo().SlotBookings(ctx, other, start.Add(-time.Hour), end.Add(time.Hour), pending.CreatedAt); err != nil || len(list) != 0 {
			t.Errorf("SlotBookings người khác phải rỗng: %+v %v", list, err)
		}
	})
}

func TestRepoSlotCapacityConcurrent(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		owner := f.user(t)
		a := DefaultAvailability()
		a.SlotsEnabled, a.Capacity = true, 1
		if err := f.repo().PutAvailability(ctx, owner, a); err != nil {
			t.Fatal(err)
		}
		// Hai link khác nhau của cùng studio để chứng minh khoá theo studio chứ không chỉ theo link.
		linkA, linkB := sampleLink(owner), sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &linkA, 10); err != nil {
			t.Fatal(err)
		}
		if err := f.repo().CreateLink(ctx, owner, &linkB, 10); err != nil {
			t.Fatal(err)
		}
		start := time.Date(2027, 1, 5, 2, 0, 0, 0, time.UTC)
		end := start.Add(2 * time.Hour)
		reqA := slotRequest(linkA, "race-key-a1", "BK-B1000001", start, end)
		reqB := slotRequest(linkB, "race-key-b1", "BK-B1000002", start, end)
		reqA.CreatedAt, reqA.UpdatedAt, reqA.History[0].At = t0, t0, t0
		reqA.HoldExpiresAt = func() *time.Time { t := t0.Add(24 * time.Hour); return &t }()
		reqB.CreatedAt, reqB.UpdatedAt, reqB.History[0].At = t0, t0, t0
		reqB.HoldExpiresAt = func() *time.Time { t := t0.Add(24 * time.Hour); return &t }()

		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, req := range []*BookingRequest{&reqA, &reqB} {
			wg.Add(1)
			go func(i int, req *BookingRequest) {
				defer wg.Done()
				link := []BookingLink{linkA, linkB}[i]
				_, errs[i] = f.repo().CreateRequest(ctx, link, req, 100, 30)
			}(i, req)
		}
		wg.Wait()
		okCount, fullCount := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				okCount++
			case errors.Is(err, ErrSlotFull):
				fullCount++
			default:
				t.Fatalf("lỗi ngoài dự kiến: %v", err)
			}
		}
		if okCount != 1 || fullCount != 1 {
			t.Fatalf("tranh khung cuối: muốn 1 thắng 1 đầy, nhận ok=%d full=%d errs=%v", okCount, fullCount, errs)
		}
		// Gửi lại cùng khoá của người thắng vẫn trả yêu cầu cũ dù khung đã đầy.
		winnerLink, winner := linkA, &reqA
		if errs[0] != nil {
			winnerLink, winner = linkB, &reqB
		}
		again := slotRequest(winnerLink, winner.IdempotencyKey, "BK-B1000003", start, end)
		again.ID = ids.New()
		if replayed, err := f.repo().CreateRequest(ctx, winnerLink, &again, 100, 30); err != nil || !replayed || again.ID != winner.ID {
			t.Errorf("gửi lại cùng khoá khi khung đầy phải trả cũ: replayed=%v err=%v", replayed, err)
		}

		// Sức chứa 2: hai yêu cầu cùng lúc đều được.
		owner2 := f.user(t)
		a.Capacity = 2
		if err := f.repo().PutAvailability(ctx, owner2, a); err != nil {
			t.Fatal(err)
		}
		linkC, linkD := sampleLink(owner2), sampleLink(owner2)
		if err := f.repo().CreateLink(ctx, owner2, &linkC, 10); err != nil {
			t.Fatal(err)
		}
		if err := f.repo().CreateLink(ctx, owner2, &linkD, 10); err != nil {
			t.Fatal(err)
		}
		reqC := slotRequest(linkC, "cap2-key-c1", "BK-C1000001", start, end)
		reqD := slotRequest(linkD, "cap2-key-d1", "BK-C1000002", start, end)
		errs2 := make([]error, 2)
		for i, req := range []*BookingRequest{&reqC, &reqD} {
			wg.Add(1)
			go func(i int, req *BookingRequest) {
				defer wg.Done()
				link := []BookingLink{linkC, linkD}[i]
				_, errs2[i] = f.repo().CreateRequest(ctx, link, req, 100, 30)
			}(i, req)
		}
		wg.Wait()
		if errs2[0] != nil || errs2[1] != nil {
			t.Errorf("sức chứa 2 phải nhận cả hai: %v", errs2)
		}
	})
}

func TestRepoConfirmExpiredSlotRechecksCapacity(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		owner := f.user(t)
		a := DefaultAvailability()
		a.SlotsEnabled, a.Capacity, a.HoldHours = true, 1, 1
		if err := f.repo().PutAvailability(ctx, owner, a); err != nil {
			t.Fatal(err)
		}
		link := sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &link, 10); err != nil {
			t.Fatal(err)
		}
		start := time.Date(2027, 1, 5, 2, 0, 0, 0, time.UTC)
		end := start.Add(2 * time.Hour)
		first := slotRequest(link, "exp-key-0001", "BK-D1000001", start, end) // giữ tới t0+24h
		first.HoldExpiresAt = func() *time.Time { t := t0.Add(time.Hour); return &t }()
		if _, err := f.repo().CreateRequest(ctx, link, &first, 100, 30); err != nil {
			t.Fatal(err)
		}
		// Hết hạn giữ chỗ: khách khác đặt được cùng khung.
		later := t0.Add(2 * time.Hour)
		second := slotRequest(link, "exp-key-0002", "BK-D1000002", start, end)
		second.CreatedAt, second.UpdatedAt, second.History[0].At = later, later, later
		second.HoldExpiresAt = func() *time.Time { t := later.Add(24 * time.Hour); return &t }()
		if _, err := f.repo().CreateRequest(ctx, link, &second, 100, 30); err != nil {
			t.Fatalf("khung sau hết hạn phải đặt được: %v", err)
		}
		// Studio xác nhận yêu cầu đã hết hạn khi người khác đang giữ khung → đầy.
		if _, err := f.repo().SetRequestStatus(ctx, owner, first.ID, StatusConfirmed, later.Add(time.Minute)); !errors.Is(err, ErrSlotFull) {
			t.Errorf("xác nhận hết hạn khi khung đầy phải ErrSlotFull: %v", err)
		}
		// Huỷ yêu cầu thứ hai rồi xác nhận lại: thành công và giữ khung.
		if _, err := f.repo().SetRequestStatus(ctx, owner, second.ID, StatusCancelled, later.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
		conf, err := f.repo().SetRequestStatus(ctx, owner, first.ID, StatusConfirmed, later.Add(3*time.Minute))
		if err != nil || conf.Status != StatusConfirmed || conf.HoldState(later.Add(48*time.Hour)) != "confirmed" || !conf.HoldsSlot(later.Add(48*time.Hour)) {
			t.Errorf("xác nhận sau khi khung trống phải giữ chỗ: %+v %v", conf, err)
		}
		if list, err := f.repo().SlotBookings(ctx, owner, start, end, later.Add(48*time.Hour)); err != nil || len(list) != 1 {
			t.Errorf("sau xác nhận phải còn 1 khung bị giữ: %+v %v", list, err)
		}
	})
}
