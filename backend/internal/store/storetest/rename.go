package storetest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

func startAt(v int) *int { return &v }

func pushIn(t *testing.T, s store.Store, sid string, files []string, base time.Time) []string {
	t.Helper()
	in := make([]protocol.ImageInput, len(files))
	for i, f := range files {
		in[i] = protocol.ImageInput{
			ClientID:   fmt.Sprintf("c%d", i),
			Filename:   f,
			Format:     protocol.FormatNEF,
			ByteSize:   1,
			CapturedAt: base.Add(time.Duration(i) * time.Second),
			IsRaw:      true,
		}
	}
	res, err := s.BatchUpsertImages(context.Background(), sid, in)
	if err != nil {
		t.Fatalf("BatchUpsertImages: %v", err)
	}
	ids := make([]string, len(files))
	for i := range in {
		ids[i] = res.IDs[in[i].ClientID]
	}
	return ids
}

// testRenameImagesPersistsAndSyncs: đổi tên phải bền, cấp revision riêng cho
// từng ảnh theo đúng thứ tự xác định, và /changes giao tên mới cho mọi thiết bị.
func testRenameImagesPersistsAndSyncs(t *testing.T, s store.Store) {
	ctx := context.Background()
	user := newUserID(t, s)
	sid := mkSessionFor(t, s, user, "Đám cưới Minh & Lan", longAgo)

	base := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	in := []protocol.ImageInput{
		{ClientID: "c0", Filename: "DSC_0004.NEF", Format: protocol.FormatNEF, ByteSize: 1, CapturedAt: base.Add(3 * time.Second), IsRaw: true},
		{ClientID: "c1", Filename: "DSC_0001.NEF", Format: protocol.FormatNEF, ByteSize: 1, CapturedAt: base, IsRaw: true},
		{ClientID: "c2", Filename: "DSC_0002.NEF", Format: protocol.FormatNEF, ByteSize: 1, CapturedAt: base.Add(time.Second), IsRaw: true},
		{ClientID: "c3", Filename: "DSC_0003.NEF", Format: protocol.FormatNEF, ByteSize: 1, CapturedAt: base.Add(2 * time.Second), IsRaw: true},
	}
	res, err := s.BatchUpsertImages(ctx, sid, in)
	if err != nil {
		t.Fatalf("BatchUpsertImages: %v", err)
	}
	before, err := s.Changes(ctx, sid, 0, 500)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}

	renamed, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "{ten}-{ngay}-{so}", Start: startAt(7),
	})
	if err != nil {
		t.Fatalf("RenameImages: %v", err)
	}
	ids := []string{res.IDs["c1"], res.IDs["c2"], res.IDs["c3"], res.IDs["c0"]}
	want := []string{
		"dam-cuoi-minh-lan-20260824-0007.NEF",
		"dam-cuoi-minh-lan-20260824-0008.NEF",
		"dam-cuoi-minh-lan-20260824-0009.NEF",
		"dam-cuoi-minh-lan-20260824-0010.NEF",
	}
	if len(renamed) != len(want) {
		t.Fatalf("đổi tên %d ảnh, muốn %d: %+v", len(renamed), len(want), renamed)
	}
	for i := range want {
		if renamed[i].ID != ids[i] || renamed[i].NewFilename != want[i] {
			t.Errorf("renamed[%d] = %+v, muốn id=%s tên=%q", i, renamed[i], ids[i], want[i])
		}
	}
	if renamed[0].OldFilename != "DSC_0001.NEF" || renamed[3].OldFilename != "DSC_0004.NEF" {
		t.Errorf("oldFilename sai: %+v", renamed)
	}

	for i, id := range ids {
		img, err := s.GetImage(ctx, id)
		if err != nil {
			t.Fatalf("GetImage %s: %v", id, err)
		}
		if img.Filename != want[i] {
			t.Errorf("ảnh %s lưu tên %q, muốn %q", id, img.Filename, want[i])
		}
		if img.Revision <= before.Revision {
			t.Errorf("ảnh %s không được cấp revision mới: %d <= %d", id, img.Revision, before.Revision)
		}
	}

	after, err := s.Changes(ctx, sid, before.Revision, 500)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(after.Images) != len(want) {
		t.Fatalf("/changes trả %d ảnh, muốn %d", len(after.Images), len(want))
	}
	var prevRev int64
	for i, img := range after.Images {
		if img.Filename != want[i] {
			t.Errorf("/changes ảnh #%d = %q, muốn %q", i, img.Filename, want[i])
		}
		if img.Revision <= prevRev {
			t.Errorf("revision không tăng nghiêm ngặt: %d sau %d", img.Revision, prevRev)
		}
		prevRev = img.Revision
	}
}

// testRenameImagesSubsetAndIsolation: chỉ đổi ảnh được chỉ định, thứ tự vẫn xác
// định, ảnh không chọn và buổi chụp khác không bị đụng tới.
func testRenameImagesSubsetAndIsolation(t *testing.T, s store.Store) {
	ctx := context.Background()
	user := newUserID(t, s)
	sid := mkSessionFor(t, s, user, "Kỷ yếu 12A", longAgo)
	base := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	in := []protocol.ImageInput{
		{ClientID: "c0", Filename: "DSC_0001.NEF", Format: protocol.FormatNEF, ByteSize: 1, CapturedAt: base, IsRaw: true},
		{ClientID: "c1", Filename: "DSC_0002.JPG", Format: protocol.FormatJPEG, ByteSize: 1, CapturedAt: base.Add(time.Second)},
		{ClientID: "c2", Filename: "DSC_0003.NEF", Format: protocol.FormatNEF, ByteSize: 1, CapturedAt: base.Add(2 * time.Second), IsRaw: true},
		{ClientID: "c3", Filename: "DSC_0004", Format: protocol.FormatNEF, ByteSize: 1, CapturedAt: base.Add(3 * time.Second), IsRaw: true},
	}
	res, err := s.BatchUpsertImages(ctx, sid, in)
	if err != nil {
		t.Fatalf("BatchUpsertImages: %v", err)
	}
	otherSID := mkSessionFor(t, s, user, "Buổi khác", longAgo)
	otherIDs := pushIn(t, s, otherSID, []string{"DSC_0002.JPG"}, longAgo)

	before, _ := s.Changes(ctx, sid, 0, 500)
	pick := []string{res.IDs["c3"], res.IDs["c1"]} // cố ý không theo thứ tự
	renamed, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "{ten}-{so}", Start: startAt(98), ImageIDs: pick,
	})
	if err != nil {
		t.Fatalf("RenameImages: %v", err)
	}
	want := []struct{ id, name string }{
		{res.IDs["c1"], "ky-yeu-12a-0098.JPG"},
		{res.IDs["c3"], "ky-yeu-12a-0099"},
	}
	if len(renamed) != 2 || renamed[0].ID != want[0].id || renamed[0].NewFilename != want[0].name ||
		renamed[1].ID != want[1].id || renamed[1].NewFilename != want[1].name {
		t.Fatalf("đổi tên tập con sai: %+v", renamed)
	}
	for _, keep := range []string{res.IDs["c0"], res.IDs["c2"]} {
		img, err := s.GetImage(ctx, keep)
		if err != nil {
			t.Fatal(err)
		}
		wantName := "DSC_0001.NEF"
		if keep == res.IDs["c2"] {
			wantName = "DSC_0003.NEF"
		}
		if img.Filename != wantName {
			t.Errorf("ảnh ngoài tập con bị đổi tên: %q", img.Filename)
		}
	}
	otherImg, err := s.GetImage(ctx, otherIDs[0])
	if err != nil || otherImg.Filename != "DSC_0002.JPG" {
		t.Errorf("buổi chụp khác bị đụng tới: %q %v", otherImg.Filename, err)
	}
	after, _ := s.Changes(ctx, sid, before.Revision, 500)
	if len(after.Images) != 2 {
		t.Errorf("/changes trả %d ảnh, muốn đúng 2 ảnh được đổi tên", len(after.Images))
	}

	// imageIds rỗng (khác nil) nghĩa là cả buổi chụp; {goc} trả đúng tên hiện tại -> no-op.
	rev := sessionRevision(t, s, sid)
	noop, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "{goc}", ImageIDs: []string{},
	})
	if err != nil {
		t.Fatalf("RenameImages {goc}: %v", err)
	}
	if len(noop) != 0 {
		t.Errorf("{goc} trên tên hiện tại phải là no-op, nhận %+v", noop)
	}
	if got := sessionRevision(t, s, sid); got != rev {
		t.Errorf("no-op không được đẩy revision: %d -> %d", rev, got)
	}

	// Id không thuộc buổi / đã xoá / của người khác đều bị từ chối, không đổi gì.
	if _, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "{so}", ImageIDs: []string{otherIDs[0]},
	}); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("id của buổi khác: nhận %v, muốn ErrInvalidInput", err)
	}
	if _, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "{so}", ImageIDs: []string{"khong-ton-tai"},
	}); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("id lạ: nhận %v, muốn ErrInvalidInput", err)
	}
	if err := s.SoftDeleteImage(ctx, res.IDs["c0"]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "{so}", ImageIDs: []string{res.IDs["c0"]},
	}); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("id đã xoá: nhận %v, muốn ErrInvalidInput", err)
	}
	if _, err := s.RenameImages(ctx, "00000000-0000-7000-8000-000000000000", protocol.RenameImagesRequest{
		Pattern: "{so}",
	}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("buổi chụp không tồn tại: nhận %v, muốn ErrNotFound", err)
	}
}

// testRenameImagesReRunIsStable: chạy lại cùng mẫu cho ra đúng tập tên đang có,
// nên không cấp revision mới và không làm các thiết bị đồng bộ lại vô ích.
func testRenameImagesReRunIsStable(t *testing.T, s store.Store) {
	ctx := context.Background()
	user := newUserID(t, s)
	sid := mkSessionFor(t, s, user, "Tiệc cưới", longAgo)
	base := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	ids := pushIn(t, s, sid, []string{"DSC_0001.NEF", "IMG_0002.NEF"}, base)

	// {goc} trên tên gốc là no-op.
	rev := sessionRevision(t, s, sid)
	if got, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{Pattern: "{goc}"}); err != nil || len(got) != 0 {
		t.Fatalf("{goc} lần đầu: %+v %v", got, err)
	}
	if sessionRevision(t, s, sid) != rev {
		t.Error("{goc} no-op không được đẩy revision")
	}

	// {ngay}-{so} đổi tên một lần...
	first, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{Pattern: "{ngay}-{so}"})
	if err != nil || len(first) != 2 {
		t.Fatalf("lần đầu: %+v %v", first, err)
	}
	firstRev := sessionRevision(t, s, sid)

	// ...chạy lại y hệt thì ổn định: không đổi gì, không tốn revision.
	again, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{Pattern: "{ngay}-{so}"})
	if err != nil {
		t.Fatalf("lần hai: %v", err)
	}
	if len(again) != 0 {
		t.Errorf("chạy lại cùng mẫu phải no-op, nhận %+v", again)
	}
	if got := sessionRevision(t, s, sid); got != firstRev {
		t.Errorf("chạy lại không được đẩy revision: %d -> %d", firstRev, got)
	}

	// {goc} sau khi đổi tên lấy tên gốc của file HIỆN TẠI, nên cũng là no-op.
	if got, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{Pattern: "{goc}"}); err != nil || len(got) != 0 {
		t.Errorf("{goc} sau đổi tên: %+v %v", got, err)
	}

	// {so} bỏ tên gốc đã đổi -> đổi thật một lần, rồi ổn định.
	third, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{Pattern: "{so}", Start: startAt(1)})
	if err != nil || len(third) != 2 {
		t.Fatalf("{so}: %+v %v", third, err)
	}
	for i, id := range ids {
		img, err := s.GetImage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("%04d.NEF", i+1)
		if img.Filename != want {
			t.Errorf("ảnh %s = %q, muốn %q", id, img.Filename, want)
		}
	}
	finalRev := sessionRevision(t, s, sid)
	if got, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{Pattern: "{so}", Start: startAt(1)}); err != nil || len(got) != 0 {
		t.Errorf("{so} chạy lại: %+v %v", got, err)
	}
	if sessionRevision(t, s, sid) != finalRev {
		t.Error("{so} chạy lại không được đẩy revision")
	}
}

// testRenameImagesRejectsAtomically: mọi lỗi kiểm tra xảy ra TRƯỚC khi ghi, nên
// một xung đột giữa lô không để lại nửa lô đã đổi tên.
func testRenameImagesRejectsAtomically(t *testing.T, s store.Store) {
	ctx := context.Background()
	user := newUserID(t, s)
	sid := mkSessionFor(t, s, user, "Buổi chụp", longAgo)
	base := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	ids := pushIn(t, s, sid, []string{"A.NEF", "B.NEF", "C.NEF"}, base)
	before, _ := s.Changes(ctx, sid, 0, 500)

	assertUntouched := func(label string) {
		t.Helper()
		for i, id := range ids {
			img, err := s.GetImage(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"A.NEF", "B.NEF", "C.NEF"}[i]
			if img.Filename != want || img.Revision != before.Images[i].Revision {
				// before.Images sorted by revision = input order vì cùng lô.
				t.Errorf("%s: ảnh %s đổi thành %q rev %d", label, id, img.Filename, img.Revision)
			}
		}
		page, err := s.Changes(ctx, sid, before.Revision, 500)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Images) != 0 {
			t.Errorf("%s: có %d thay đổi lọt ra", label, len(page.Images))
		}
		if got := sessionRevision(t, s, sid); got != before.Revision {
			t.Errorf("%s: revision buổi chụp %d -> %d", label, before.Revision, got)
		}
	}

	// Trùng tên ảnh KHÁC không nằm trong lô -> ErrConflict.
	if _, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "B", ImageIDs: []string{ids[0]},
	}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("trùng tên ảnh ngoài lô: nhận %v, muốn ErrConflict", err)
	}
	assertUntouched("trùng tên ảnh ngoài lô")

	// Hai ảnh trong lô ra cùng tên -> ErrInvalidInput.
	if _, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "X", ImageIDs: []string{ids[0], ids[1]},
	}); !errors.Is(err, store.ErrInvalidInput) {
		t.Errorf("trùng tên trong lô: nhận %v, muốn ErrInvalidInput", err)
	}
	assertUntouched("trùng tên trong lô")

	// Lỗi mẫu / tham số.
	badRequests := []protocol.RenameImagesRequest{
		{Pattern: "{tacgia}"},
		{Pattern: ""},
		{Pattern: "../x"},
		{Pattern: "a/b"},
		{Pattern: "a\x00b"},
		{Pattern: "{so}", Start: startAt(0)},
		{Pattern: "{so}", Start: startAt(-3)},
		{Pattern: "{ten}-{so}", ImageIDs: []string{ids[0], "khong-co"}},
	}
	for _, req := range badRequests {
		if _, err := s.RenameImages(ctx, sid, req); !errors.Is(err, store.ErrInvalidInput) {
			t.Errorf("yêu cầu hỏng %+v: nhận %v, muốn ErrInvalidInput", req, err)
		}
	}
	assertUntouched("yêu cầu hỏng")

	// Trùng tên với ảnh ĐÃ XOÁ MỀM thì được phép: tên đó không còn chiếm chỗ.
	if err := s.SoftDeleteImage(ctx, ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameImages(ctx, sid, protocol.RenameImagesRequest{
		Pattern: "B", ImageIDs: []string{ids[0]},
	}); err != nil {
		t.Errorf("trùng tên ảnh đã xoá mềm phải được phép: %v", err)
	}
}

func sessionRevision(t *testing.T, s store.Store, sid string) int64 {
	t.Helper()
	sess, err := s.GetSession(context.Background(), sid)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	return sess.Revision
}
