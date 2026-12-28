package storetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// testSessionStats khoá hành vi thống kê ở cả hai bản store. Trọng tâm là ranh
// giới "thiếu thì đếm riêng, không đoán": chuỗi rỗng, sai kiểu, số 0, số lẻ đều
// phải vào Missing thay vì thành bucket.
func testSessionStats(t *testing.T, s store.Store) {
	ctx := context.Background()
	user := newUserID(t, s)
	sid := mkSessionFor(t, s, user, "Thống kê", longAgo)

	if _, err := s.SessionStats(ctx, "khong-ton-tai"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("buổi chụp không tồn tại: err = %v, muốn ErrNotFound", err)
	}

	// Buổi rỗng: vẫn có đủ khung 24 giờ và 6 mức sao để biểu đồ không vỡ.
	empty, err := s.SessionStats(ctx, sid)
	if err != nil {
		t.Fatalf("SessionStats rỗng: %v", err)
	}
	if empty.SessionID != sid || empty.Total != 0 || empty.Kept != 0 || empty.Rejected != 0 ||
		empty.Flagged != 0 || empty.KeepRate != 0 {
		t.Errorf("thống kê rỗng: %+v", empty)
	}
	if len(empty.ByHour) != 24 || len(empty.ByRating) != 6 {
		t.Fatalf("khung rỗng: byHour=%d byRating=%d, muốn 24/6", len(empty.ByHour), len(empty.ByRating))
	}
	for i, b := range empty.ByHour {
		if b.Value != fmt.Sprintf("%02d", i) || b.Count != 0 {
			t.Errorf("byHour[%d] = %+v", i, b)
		}
	}
	for i, b := range empty.ByRating {
		if b.Value != fmt.Sprintf("%d", i) || b.Count != 0 {
			t.Errorf("byRating[%d] = %+v", i, b)
		}
	}
	if len(empty.ByLens) != 0 || len(empty.ByFocal) != 0 || len(empty.ByISO) != 0 || len(empty.ByShutter) != 0 {
		t.Errorf("thống kê rỗng có bucket: lens=%v focal=%v iso=%v shutter=%v",
			empty.ByLens, empty.ByFocal, empty.ByISO, empty.ByShutter)
	}
	if empty.Missing != (protocol.MissingStats{}) {
		t.Errorf("missing rỗng = %+v", empty.Missing)
	}

	const (
		lens85 = "NIKKOR Z 85mm f/1.8 S"
		lens50 = "NIKKOR Z 50mm f/1.8 S"
	)
	at := func(h, m int) time.Time { return time.Date(2026, 8, 24, h, m, 0, 0, time.UTC) }
	full := func(lens, focal string, iso int, shutter string) map[string]any {
		return map[string]any{"lens": lens, "focal": focal, "iso": iso, "shutter": shutter}
	}
	img := func(clientID string, when time.Time, exif map[string]any) protocol.ImageInput {
		return protocol.ImageInput{
			ClientID: clientID, Filename: clientID + ".NEF", Format: protocol.FormatNEF,
			ByteSize: 1024, CapturedAt: when, IsRaw: true, EXIF: exif,
		}
	}
	in := []protocol.ImageInput{
		img("c1", at(9, 15), full(lens85, "85mm", 400, "1/250")),
		img("c2", at(9, 45), full(lens85, "85mm", 400, "1/250")),
		img("c3", at(10, 5), full(lens50, "50mm", 800, "1/500")),
		img("c4", at(23, 59), map[string]any{"iso": 1600}),
		img("c5", at(9, 30), nil),
		// Giá trị sai kiểu/rỗng phải vào Missing, không được đoán thành số hay chuỗi.
		img("c6", at(9, 0), map[string]any{"lens": 42, "focal": "", "iso": "400", "shutter": ""}),
		img("c7", at(9, 20), map[string]any{"lens": lens85, "focal": "85mm", "iso": 0, "shutter": "1/125"}),
		img("c8", at(9, 40), map[string]any{"lens": lens85, "focal": "85mm", "iso": 400.5, "shutter": "1/125"}),
		img("c10", at(9, 10), full(lens50, "50mm", 3200, "1/1000")),
	}
	res, err := s.BatchUpsertImages(ctx, sid, in)
	if err != nil {
		t.Fatalf("đẩy ảnh: %v", err)
	}
	for _, e := range []struct {
		clientID string
		req      protocol.PutEditRequest
	}{
		{"c1", protocol.PutEditRequest{Rating: 5, Flagged: true}},
		{"c2", protocol.PutEditRequest{Rating: 4}},
		{"c3", protocol.PutEditRequest{Rejected: true}},
		{"c5", protocol.PutEditRequest{Rating: 2, Flagged: true}},
	} {
		if _, err := s.PutEdit(ctx, res.IDs[e.clientID], e.req); err != nil {
			t.Fatalf("PutEdit %s: %v", e.clientID, err)
		}
	}
	if err := s.SoftDeleteImage(ctx, res.IDs["c10"]); err != nil {
		t.Fatalf("xoá mềm: %v", err)
	}
	// Buổi khác không được lẫn vào thống kê này.
	other := mkSessionFor(t, s, user, "Buổi khác", longAgo)
	if _, err := s.BatchUpsertImages(ctx, other, []protocol.ImageInput{
		img("o1", at(9, 0), full(lens50, "50mm", 800, "1/500")),
	}); err != nil {
		t.Fatalf("ảnh buổi khác: %v", err)
	}

	got, err := s.SessionStats(ctx, sid)
	if err != nil {
		t.Fatalf("SessionStats: %v", err)
	}
	if got.SessionID != sid || got.Total != 8 || got.Kept != 7 || got.Rejected != 1 ||
		got.Flagged != 2 || got.KeepRate != 7.0/8.0 {
		t.Errorf("tổng quan = %+v, muốn total=8 kept=7 rejected=1 flagged=2 keepRate=0.875", got)
	}
	wantMissing := protocol.MissingStats{NoEXIF: 1, Lens: 3, Focal: 3, ISO: 4, Shutter: 3}
	if got.Missing != wantMissing {
		t.Errorf("missing = %+v, muốn %+v", got.Missing, wantMissing)
	}

	wantHour := make([]protocol.StatBucket, 24)
	for i := range wantHour {
		wantHour[i] = protocol.StatBucket{Value: fmt.Sprintf("%02d", i)}
	}
	wantHour[9].Count = 6
	wantHour[10].Count = 1
	wantHour[23].Count = 1
	if !reflect.DeepEqual(got.ByHour, wantHour) {
		t.Errorf("byHour = %+v, muốn %+v", got.ByHour, wantHour)
	}

	wantRating := []protocol.StatBucket{
		{Value: "0", Count: 5}, {Value: "1", Count: 0}, {Value: "2", Count: 1},
		{Value: "3", Count: 0}, {Value: "4", Count: 1}, {Value: "5", Count: 1},
	}
	if !reflect.DeepEqual(got.ByRating, wantRating) {
		t.Errorf("byRating = %+v, muốn %+v", got.ByRating, wantRating)
	}

	wantLens := []protocol.StatBucket{{Value: lens85, Count: 4}, {Value: lens50, Count: 1}}
	if !reflect.DeepEqual(got.ByLens, wantLens) {
		t.Errorf("byLens = %+v, muốn %+v", got.ByLens, wantLens)
	}
	wantFocal := []protocol.StatBucket{{Value: "85mm", Count: 4}, {Value: "50mm", Count: 1}}
	if !reflect.DeepEqual(got.ByFocal, wantFocal) {
		t.Errorf("byFocal = %+v, muốn %+v", got.ByFocal, wantFocal)
	}
	// Hoà count sắp theo value tăng dần (thứ tự byte), giống nhau ở hai bản.
	wantISO := []protocol.StatBucket{
		{Value: "400", Count: 2}, {Value: "1600", Count: 1}, {Value: "800", Count: 1},
	}
	if !reflect.DeepEqual(got.ByISO, wantISO) {
		t.Errorf("byISO = %+v, muốn %+v", got.ByISO, wantISO)
	}
	wantShutter := []protocol.StatBucket{
		{Value: "1/125", Count: 2}, {Value: "1/250", Count: 2}, {Value: "1/500", Count: 1},
	}
	if !reflect.DeepEqual(got.ByShutter, wantShutter) {
		t.Errorf("byShutter = %+v, muốn %+v", got.ByShutter, wantShutter)
	}
}
