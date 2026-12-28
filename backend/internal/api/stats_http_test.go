package api

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/protocol"
)

func statsBatch(t *testing.T, c *testClient, sessionID string, images []protocol.ImageInput) protocol.BatchImagesResponse {
	t.Helper()
	rec := c.do(t, "POST", "/v1/sessions/"+sessionID+"/images/batch",
		protocol.BatchImagesRequest{Images: images})
	if rec.Code != http.StatusOK {
		t.Fatalf("đẩy ảnh: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.BatchImagesResponse](t, rec)
}

func getStats(t *testing.T, c *testClient, sessionID string) protocol.SessionStats {
	t.Helper()
	rec := c.do(t, "GET", "/v1/sessions/"+sessionID+"/stats", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET stats: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.SessionStats](t, rec)
}

// TestSessionStatsRolesAndIsolation: route qua authz dùng chung — chủ, editor,
// viewer đều đọc được; người ngoài nhận 404 trông giống hệt id không tồn tại.
func TestSessionStatsRolesAndIsolation(t *testing.T) {
	env := newStudioEnv(t)
	r := env.withRoles(t)
	sid := studioSession(t, r.owner, "Thống kê")

	batch := statsBatch(t, r.editor, sid, []protocol.ImageInput{{
		ClientID: "c1", Filename: "a.NEF", Format: protocol.FormatNEF, ByteSize: 1024,
		CapturedAt: time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC), IsRaw: true,
		EXIF: map[string]any{"iso": 400},
	}})
	if rec := r.owner.do(t, "PUT", "/v1/images/"+batch.IDs["c1"]+"/edit",
		protocol.PutEditRequest{Rejected: true}); rec.Code != http.StatusOK {
		t.Fatalf("đánh dấu loại: %d %s", rec.Code, rec.Body.String())
	}

	want := getStats(t, r.owner, sid)
	if want.Total != 1 || want.Rejected != 1 || want.Kept != 0 || want.KeepRate != 0 {
		t.Fatalf("chủ: thống kê = %+v", want)
	}
	for name, c := range map[string]*testClient{"editor": r.editor, "viewer": r.viewer} {
		rec := c.do(t, "GET", "/v1/sessions/"+sid+"/stats", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s đọc thống kê: %d %s", name, rec.Code, rec.Body.String())
		}
		got := decodeInto[protocol.SessionStats](t, rec)
		if got.Total != 1 || got.Kept != 0 || got.Rejected != 1 {
			t.Errorf("%s: thống kê = %+v", name, got)
		}
	}

	// Người ngoài không được phân biệt id thật với id không tồn tại.
	foreign := r.outsider.do(t, "GET", "/v1/sessions/"+sid+"/stats", nil)
	missing := r.outsider.do(t, "GET", "/v1/sessions/khong-ton-tai/stats", nil)
	if foreign.Code != http.StatusNotFound {
		t.Errorf("người ngoài: %d %s, muốn 404", foreign.Code, foreign.Body.String())
	}
	if foreign.Code != missing.Code || foreign.Body.String() != missing.Body.String() {
		t.Errorf("lộ id có thật:\n  thật: %d %s\n  thiếu: %d %s",
			foreign.Code, foreign.Body.String(), missing.Code, missing.Body.String())
	}
	if body := decodeInto[protocol.ErrorResponse](t, foreign); body.Code != protocol.ErrCodeNotFound {
		t.Errorf("mã lỗi = %q, muốn not_found", body.Code)
	}
	if rec := do(t, env.h, "GET", "/v1/sessions/"+sid+"/stats", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("thiếu token: %d, muốn 401", rec.Code)
	}
	// Route thật sự đi qua authz.ActionRead, không mở quyền ghi cho viewer.
	if authz.Allowed(authz.RoleViewer, authz.ActionRead) != true ||
		authz.Allowed(authz.RoleViewer, authz.ActionWrite) != false {
		t.Fatal("ma trận quyền thay đổi ngoài dự kiến")
	}
}

// TestSessionStatsEmptyAndMissingEXIF: dữ liệu rỗng vẫn có khung mảng đầy đủ;
// ảnh thiếu hoặc sai kiểu EXIF vào Missing, không đoán.
func TestSessionStatsEmptyAndMissingEXIF(t *testing.T) {
	c := newAuthed(t)
	sid := mkSession(t, c)

	rec := c.do(t, "GET", "/v1/sessions/"+sid+"/stats", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("thống kê rỗng: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"byLens":[]`, `"byFocal":[]`, `"byISO":[]`, `"byShutter":[]`} {
		if !strings.Contains(body, want) {
			t.Errorf("mảng rỗng trong JSON phải là [] chứ không phải null: thiếu %s (%s)", want, body)
		}
	}
	empty := decodeInto[protocol.SessionStats](t, rec)
	if empty.SessionID != sid || empty.Total != 0 || empty.KeepRate != 0 ||
		len(empty.ByHour) != 24 || len(empty.ByRating) != 6 || empty.Missing != (protocol.MissingStats{}) {
		t.Errorf("thống kê rỗng = %+v", empty)
	}

	at := func(h, m int) time.Time { return time.Date(2026, 8, 24, h, m, 0, 0, time.UTC) }
	batch := statsBatch(t, c, sid, []protocol.ImageInput{
		{
			ClientID: "c1", Filename: "a.NEF", Format: protocol.FormatNEF, ByteSize: 1024,
			CapturedAt: at(9, 10), IsRaw: true,
			EXIF: map[string]any{"lens": "L1", "focal": "50mm", "iso": 400, "shutter": "1/250"},
		},
		{
			ClientID: "c2", Filename: "b.NEF", Format: protocol.FormatNEF, ByteSize: 1024,
			CapturedAt: at(10, 20), IsRaw: true,
		},
		{
			ClientID: "c3", Filename: "c.NEF", Format: protocol.FormatNEF, ByteSize: 1024,
			CapturedAt: at(9, 50), IsRaw: true,
			// Sai kiểu/rỗng: không được tự sửa thành số hay chuỗi.
			EXIF: map[string]any{"lens": 7, "focal": "", "iso": "400", "shutter": "1/250"},
		},
		{
			ClientID: "c4", Filename: "d.NEF", Format: protocol.FormatNEF, ByteSize: 1024,
			CapturedAt: at(11, 0), IsRaw: true,
			EXIF: map[string]any{"lens": "L1", "focal": "50mm", "iso": 800, "shutter": "1/250"},
		},
	})
	for id, req := range map[string]protocol.PutEditRequest{
		batch.IDs["c1"]: {Rating: 4, Flagged: true},
		batch.IDs["c4"]: {Rejected: true},
	} {
		if rec := c.do(t, "PUT", "/v1/images/"+id+"/edit", req); rec.Code != http.StatusOK {
			t.Fatalf("PutEdit: %d %s", rec.Code, rec.Body.String())
		}
	}

	got := getStats(t, c, sid)
	if got.Total != 4 || got.Kept != 3 || got.Rejected != 1 || got.Flagged != 1 || got.KeepRate != 0.75 {
		t.Errorf("tổng quan = %+v", got)
	}
	wantMissing := protocol.MissingStats{NoEXIF: 1, Lens: 2, Focal: 2, ISO: 2, Shutter: 1}
	if got.Missing != wantMissing {
		t.Errorf("missing = %+v, muốn %+v", got.Missing, wantMissing)
	}
	if len(got.ByHour) != 24 || got.ByHour[9].Count != 2 || got.ByHour[10].Count != 1 || got.ByHour[11].Count != 1 {
		t.Errorf("byHour = %+v", got.ByHour)
	}
	wantRating := []protocol.StatBucket{
		{Value: "0", Count: 3}, {Value: "1", Count: 0}, {Value: "2", Count: 0},
		{Value: "3", Count: 0}, {Value: "4", Count: 1}, {Value: "5", Count: 0},
	}
	if !reflect.DeepEqual(got.ByRating, wantRating) {
		t.Errorf("byRating = %+v, muốn %+v", got.ByRating, wantRating)
	}
	if len(got.ByLens) != 1 || got.ByLens[0] != (protocol.StatBucket{Value: "L1", Count: 2}) {
		t.Errorf("byLens = %+v", got.ByLens)
	}
	if len(got.ByISO) != 2 || got.ByISO[0] != (protocol.StatBucket{Value: "400", Count: 1}) ||
		got.ByISO[1] != (protocol.StatBucket{Value: "800", Count: 1}) {
		t.Errorf("byISO = %+v", got.ByISO)
	}
	if len(got.ByFocal) != 1 || got.ByFocal[0] != (protocol.StatBucket{Value: "50mm", Count: 2}) {
		t.Errorf("byFocal = %+v", got.ByFocal)
	}
	if len(got.ByShutter) != 1 || got.ByShutter[0] != (protocol.StatBucket{Value: "1/250", Count: 3}) {
		t.Errorf("byShutter = %+v", got.ByShutter)
	}
}

// TestSessionStats5000Images: handler phải trả đủ và đúng trên buổi 5.000 ảnh.
func TestSessionStats5000Images(t *testing.T) {
	c := newAuthed(t)
	sid := mkSession(t, c)

	base := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	images := make([]protocol.ImageInput, 5000)
	for i := range images {
		in := protocol.ImageInput{
			ClientID: fmt.Sprintf("big-%05d", i), Filename: fmt.Sprintf("DSC_%05d.NEF", i),
			Format: protocol.FormatNEF, ByteSize: 1024,
			CapturedAt: base.Add(time.Duration(i) * time.Second), IsRaw: true,
		}
		if i%5 != 0 {
			lens := "L1"
			if i%2 == 1 {
				lens = "L2"
			}
			in.EXIF = map[string]any{"lens": lens, "focal": "50mm", "iso": 400, "shutter": "1/250"}
		}
		images[i] = in
	}
	batch := statsBatch(t, c, sid, images)
	if batch.Created != 5000 {
		t.Fatalf("created = %d, muốn 5000", batch.Created)
	}

	got := getStats(t, c, sid)
	if got.Total != 5000 || got.Kept != 5000 || got.Rejected != 0 || got.KeepRate != 1 {
		t.Errorf("tổng quan = total %d kept %d rejected %d rate %v", got.Total, got.Kept, got.Rejected, got.KeepRate)
	}
	if got.Missing != (protocol.MissingStats{NoEXIF: 1000, Lens: 1000, Focal: 1000, ISO: 1000, Shutter: 1000}) {
		t.Errorf("missing = %+v", got.Missing)
	}
	if len(got.ByHour) != 24 || got.ByHour[9].Count != 3600 || got.ByHour[10].Count != 1400 {
		t.Errorf("byHour = %+v", got.ByHour)
	}
	if len(got.ByLens) != 2 || got.ByLens[0] != (protocol.StatBucket{Value: "L1", Count: 2000}) ||
		got.ByLens[1] != (protocol.StatBucket{Value: "L2", Count: 2000}) {
		t.Errorf("byLens = %+v", got.ByLens)
	}
	if len(got.ByISO) != 1 || got.ByISO[0] != (protocol.StatBucket{Value: "400", Count: 4000}) {
		t.Errorf("byISO = %+v", got.ByISO)
	}
	if sum := bucketSum(got.ByRating); sum != 5000 {
		t.Errorf("tổng byRating = %d, muốn 5000", sum)
	}
	if sum := bucketSum(got.ByFocal); sum != 4000 {
		t.Errorf("tổng byFocal = %d, muốn 4000", sum)
	}
}

func bucketSum(b []protocol.StatBucket) int {
	total := 0
	for _, x := range b {
		total += x.Count
	}
	return total
}
