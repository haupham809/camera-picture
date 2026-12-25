package culling

import (
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 5, 2, 9, 0, 0, 0, time.UTC)

// bitsHash trả băm có n bit thấp bật, nên khoảng cách giữa hai băm là |a-b|.
func bitsHash(n int) uint64 { return 1<<n - 1 }

func good() Metrics {
	return Metrics{Sharpness: 0.8, HasDetail: true, StdDev: 50, Mean: 0.5, P95: 0.9}
}

func shot(id string, at time.Duration, hash int, edit ...func(*Metrics)) Shot {
	m := good()
	m.Hash = bitsHash(hash)
	for _, f := range edit {
		f(&m)
	}
	return Shot{ImageID: id, CapturedAt: t0.Add(at), Metrics: m}
}

func sharp(v float64) func(*Metrics) { return func(m *Metrics) { m.Sharpness = v } }

func groupIDs(gs []Group) [][]string {
	out := [][]string{}
	for _, g := range gs {
		out = append(out, g.ImageIDs)
	}
	return out
}

func assertGroups(t *testing.T, got []Group, want ...[]string) {
	t.Helper()
	if !slices.EqualFunc(groupIDs(got), want, slices.Equal) {
		t.Errorf("nhóm %v, muốn %v", groupIDs(got), want)
	}
}

func TestGroupBurst(t *testing.T) {
	assertGroups(t, GroupShots([]Shot{
		shot("c", 2*time.Second, 4), // cố ý đưa vào sai thứ tự
		shot("a", 0, 0),
		shot("b", time.Second, 2),
		shot("khác cảnh", 3*time.Second, 50),
		shot("cùng cảnh, giờ sau", time.Hour, 0),
	}), []string{"a", "b", "c"})
}

// Máy lia chậm: tấm nào cũng giống tấm liền trước (khoảng cách 8), nhưng đầu và cuối
// hoàn toàn khác nhau. Gom bắc cầu sẽ cho một nhóm 6 ảnh.
func TestGroupingDoesNotChain(t *testing.T) {
	var shots []Shot
	for i := range 6 {
		shots = append(shots, shot(string(rune('a'+i)), time.Duration(i)*500*time.Millisecond, i*8))
	}
	gs := GroupShots(shots)
	assertGroups(t, gs, []string{"a", "b"}, []string{"c", "d"}, []string{"e", "f"})
}

// Chuỗi theo thời gian cũng không được bắc cầu: ảnh giống hệt nhau mỗi phút một tấm.
func TestGroupSpanIsBounded(t *testing.T) {
	var shots []Shot
	for i := range 6 {
		shots = append(shots, shot(string(rune('a'+i)), time.Duration(i)*time.Minute, 0))
	}
	assertGroups(t, GroupShots(shots), []string{"a", "b", "c"}, []string{"d", "e", "f"})
}

func TestFartherInTimeNeedsCloserHash(t *testing.T) {
	near := GroupShots([]Shot{shot("a", 0, 0), shot("b", time.Second, 12)})
	far := GroupShots([]Shot{shot("a", 0, 0), shot("b", time.Minute, 12)})
	if len(near) != 1 || len(far) != 0 {
		t.Errorf("gần %v, xa %v", groupIDs(near), groupIDs(far))
	}
}

func TestInterleavedScenesStaySeparate(t *testing.T) {
	assertGroups(t, GroupShots([]Shot{
		shot("a1", 0, 0), shot("b1", time.Second, 40),
		shot("a2", 2*time.Second, 1), shot("b2", 3*time.Second, 41),
	}), []string{"a1", "a2"}, []string{"b1", "b2"})
}

func TestUnreliableTimeIsNotGrouped(t *testing.T) {
	a, b := shot("a", 0, 0), shot("b", 0, 0)
	a.CameraID, b.CameraID = "may-1", "may-2"
	assertGroups(t, GroupShots([]Shot{a, b}))
	a, b = shot("a", 0, 0), shot("b", 0, 0)
	a.CapturedAt, b.CapturedAt = time.Time{}, time.Time{}
	assertGroups(t, GroupShots([]Shot{a, b}))
}

func TestBestFrame(t *testing.T) {
	blown := func(m *Metrics) { m.ClippedHighlights = 0.4 }
	for _, tc := range []struct {
		name  string
		shots []Shot
		best  string
		says  string
	}{
		{"nét nhất", []Shot{shot("a", 0, 0, sharp(0.5)), shot("b", 1, 0, sharp(0.9)), shot("c", 2, 0, sharp(0.7))},
			"b", "Nét nhất trong 3 ảnh (độ nét 90%, ảnh kế tiếp 70%)"},
		{"cháy sáng", []Shot{shot("a", 0, 0, sharp(0.85), blown), shot("b", 1, 0, sharp(0.75))},
			"b", "Phơi sáng ổn, trong khi 1 ảnh khác"},
		{"ngang nhau", []Shot{shot("a", 0, 0, sharp(0.80)), shot("b", 1, 0, sharp(0.81))},
			"a", "gần như ngang nhau"},
		{"tất cả đều mờ", []Shot{shot("a", 0, 0, sharp(0.1)), shot("b", 1, 0, sharp(0.2))},
			"b", "cũng có vẻ mờ"},
	} {
		gs := GroupShots(tc.shots)
		if len(gs) != 1 {
			t.Fatalf("%s: %d nhóm", tc.name, len(gs))
		}
		if gs[0].BestImageID != tc.best || !strings.Contains(strings.Join(gs[0].Reasons, "\n"), tc.says) {
			t.Errorf("%s: chọn %s vì %q", tc.name, gs[0].BestImageID, gs[0].Reasons)
		}
	}
}
