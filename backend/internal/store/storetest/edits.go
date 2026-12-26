package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

func testEditTagsRoundTripHistoryAndClear(t *testing.T, s store.Store) {
	ctx := context.Background()
	_, sid, imgs := userWithImages(t, s, 1)
	img := imgs[0]

	// Thẻ đi cùng bản ghi chỉnh sửa: trả về ngay, đọc lại được, thấy trong /changes
	// và có ảnh chụp trong lịch sử. Đầu vào đã được chuẩn hoá ở tầng API (internal/tags).
	tags := []string{"chọn", "cưới"}
	first, err := s.PutEdit(ctx, img, protocol.PutEditRequest{Rating: 3, Tags: tags, DeviceID: "iphone"})
	if err != nil {
		t.Fatalf("PutEdit: %v", err)
	}
	if len(first.Tags) != 2 || first.Tags[0] != "chọn" || first.Tags[1] != "cưới" {
		t.Fatalf("PutEdit trả tags = %v, muốn %v", first.Tags, tags)
	}

	got, err := s.GetEdit(ctx, img)
	if err != nil {
		t.Fatalf("GetEdit: %v", err)
	}
	if len(got.Tags) != 2 || got.Tags[0] != "chọn" || got.Tags[1] != "cưới" {
		t.Errorf("GetEdit tags = %v, muốn %v", got.Tags, tags)
	}

	// Changes phải mang theo thẻ, nếu không máy khác đồng bộ về sẽ mất thẻ.
	page, err := s.Changes(ctx, sid, 0, 500)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	found := false
	for _, e := range page.Edits {
		if e.ImageID == img && e.Revision == first.Revision {
			found = true
			if len(e.Tags) != 2 || e.Tags[0] != "chọn" || e.Tags[1] != "cưới" {
				t.Errorf("Changes tags = %v, muốn %v", e.Tags, tags)
			}
		}
	}
	if !found {
		t.Fatalf("không thấy edit trong Changes: %+v", page.Edits)
	}

	// Lịch sử là ảnh chụp trạng thái: bản này có thẻ, và tra theo id cũng có.
	hist, err := s.EditHistory(ctx, img, 0)
	if err != nil || len(hist) != 1 {
		t.Fatalf("EditHistory: %+v %v", hist, err)
	}
	if len(hist[0].Tags) != 2 || hist[0].Tags[0] != "chọn" || hist[0].Tags[1] != "cưới" {
		t.Errorf("lịch sử tags = %v, muốn %v", hist[0].Tags, tags)
	}
	one, err := s.GetEditHistoryEntry(ctx, img, hist[0].ID)
	if err != nil {
		t.Fatalf("GetEditHistoryEntry: %v", err)
	}
	if len(one.Tags) != 2 || one.Tags[0] != "chọn" || one.Tags[1] != "cưới" {
		t.Errorf("GetEditHistoryEntry tags = %v, muốn %v", one.Tags, tags)
	}

	// Gửi lại đúng trạng thái (kể cả thẻ): revision mới nhưng không thêm bản lịch sử.
	replay, err := s.PutEdit(ctx, img, protocol.PutEditRequest{Rating: 3, Tags: tags, DeviceID: "iphone"})
	if err != nil {
		t.Fatalf("put lại: %v", err)
	}
	if replay.Revision <= first.Revision {
		t.Errorf("revision không tăng khi gửi lại: %d -> %d", first.Revision, replay.Revision)
	}
	if h, _ := s.EditHistory(ctx, img, 0); len(h) != 1 {
		t.Errorf("gửi lại cùng thẻ tạo %d phiên bản, muốn 1", len(h))
	}

	// Đổi thẻ là trạng thái mới, nên có phiên bản mới.
	second, err := s.PutEdit(ctx, img, protocol.PutEditRequest{Rating: 3, Tags: []string{"gia đình"}})
	if err != nil {
		t.Fatalf("đổi thẻ: %v", err)
	}
	if h, _ := s.EditHistory(ctx, img, 0); len(h) != 2 || h[0].Revision != second.Revision {
		t.Errorf("đổi thẻ không tạo phiên bản mới: %+v", h)
	}
	if h, _ := s.EditHistory(ctx, img, 0); len(h) == 2 && (len(h[1].Tags) != 2 || h[1].Tags[0] != "chọn") {
		t.Errorf("bản lịch sử cũ bị sửa theo: %+v", h[1].Tags)
	}

	// Bỏ trống tags là xoá hết thẻ, và đó cũng là một trạng thái được ghi lịch sử.
	cleared, err := s.PutEdit(ctx, img, protocol.PutEditRequest{Rating: 3})
	if err != nil {
		t.Fatalf("xoá thẻ: %v", err)
	}
	if len(cleared.Tags) != 0 {
		t.Errorf("xoá thẻ vẫn còn %v", cleared.Tags)
	}
	got, err = s.GetEdit(ctx, img)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tags) != 0 {
		t.Errorf("GetEdit sau khi xoá thẻ còn %v", got.Tags)
	}
	h, err := s.EditHistory(ctx, img, 0)
	if err != nil || len(h) != 3 {
		t.Fatalf("lịch sử sau khi xoá thẻ: %+v %v", h, err)
	}
	if len(h[0].Tags) != 0 || h[0].Revision != cleared.Revision {
		t.Errorf("bản lịch sử xoá thẻ sai: %+v", h[0])
	}
	if len(h[1].Tags) != 1 || h[1].Tags[0] != "gia đình" {
		t.Errorf("bản lịch sử trước đó bị ảnh hưởng: %+v", h[1].Tags)
	}
}

func testEditTagsRestore(t *testing.T, s store.Store) {
	ctx := context.Background()
	_, sid, imgs := userWithImages(t, s, 1)
	img := imgs[0]

	withTags, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		Rating: 2, Tags: []string{"cưới", "chọn"}, DeviceID: "iphone",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutEdit(ctx, img, protocol.PutEditRequest{Rating: 5, DeviceID: "iphone"}); err != nil {
		t.Fatal(err)
	}
	history, err := s.EditHistory(ctx, img, 0)
	if err != nil || len(history) != 2 {
		t.Fatalf("lịch sử: %+v %v", history, err)
	}
	snapshot, err := s.GetEditHistoryEntry(ctx, img, history[1].ID)
	if err != nil {
		t.Fatalf("lấy bản cũ: %v", err)
	}
	before, err := s.Changes(ctx, sid, 0, 500)
	if err != nil {
		t.Fatal(err)
	}

	// Khôi phục = PutEdit với đúng các trường của ảnh chụp cũ, kể cả tags.
	restored, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		PresetID: snapshot.PresetID, Overrides: snapshot.Overrides,
		Rating: snapshot.Rating, Flagged: snapshot.Flagged, Rejected: snapshot.Rejected,
		Tags: snapshot.Tags, DeviceID: "ipad",
	})
	if err != nil {
		t.Fatalf("PutEdit khôi phục: %v", err)
	}
	if restored.Revision <= withTags.Revision {
		t.Errorf("khôi phục revision %d không lớn hơn %d", restored.Revision, withTags.Revision)
	}
	if len(restored.Tags) != 2 || restored.Tags[0] != "cưới" || restored.Tags[1] != "chọn" {
		t.Errorf("khôi phục làm mất thẻ: %v", restored.Tags)
	}

	// Bản khôi phục tới mọi máy qua /changes, kèm thẻ.
	after, err := s.Changes(ctx, sid, before.Revision, 500)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range after.Edits {
		if e.ImageID == img && e.Revision == restored.Revision {
			found = true
			if len(e.Tags) != 2 || e.Tags[0] != "cưới" || e.Tags[1] != "chọn" {
				t.Errorf("Changes sau khôi phục tags = %v", e.Tags)
			}
		}
	}
	if !found {
		t.Errorf("khôi phục không xuất hiện trong Changes: %+v", after.Edits)
	}

	// Khôi phục cũng là một bản lịch sử, mang thẻ, còn bản cũ giữ nguyên.
	h, err := s.EditHistory(ctx, img, 0)
	if err != nil || len(h) != 3 {
		t.Fatalf("lịch sử sau khôi phục: %+v %v", h, err)
	}
	if h[0].Revision != restored.Revision || len(h[0].Tags) != 2 || h[0].Tags[0] != "cưới" {
		t.Errorf("bản lịch sử khôi phục sai: %+v", h[0])
	}
	if len(h[2].Tags) != 2 || h[2].Tags[0] != "cưới" || h[2].Revision != withTags.Revision {
		t.Errorf("bản cũ bị sửa: %+v", h[2])
	}
}

func testEditHistoryOrderAndFields(t *testing.T, s store.Store) {
	ctx := context.Background()
	_, _, imgs := userWithImages(t, s, 1)
	img := imgs[0]

	empty, err := s.EditHistory(ctx, img, 0)
	if err != nil {
		t.Fatalf("EditHistory ảnh chưa chỉnh: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("ảnh chưa chỉnh trả %d phiên bản, muốn 0", len(empty))
	}

	in := []protocol.PutEditRequest{
		{Rating: 3, Flagged: true, Overrides: map[string]any{"exposure": 0.4, "amount": 0.8}, DeviceID: "iphone"},
		{Rating: 5, Rejected: true, Overrides: map[string]any{"exposure": -0.5}, DeviceID: "ipad"},
		{DeviceID: "may-cu"},
	}
	edits := make([]protocol.EditRecord, len(in))
	for i, req := range in {
		e, err := s.PutEdit(ctx, img, req)
		if err != nil {
			t.Fatalf("PutEdit %d: %v", i, err)
		}
		edits[i] = e
	}

	got, err := s.EditHistory(ctx, img, 0)
	if err != nil {
		t.Fatalf("EditHistory: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("có %d phiên bản, muốn 3", len(got))
	}
	ids := map[string]bool{}
	for i := range got {
		h := got[i]
		want := edits[len(edits)-1-i]
		if h.ImageID != img {
			t.Errorf("phiên bản %d: imageId = %q, muốn %q", i, h.ImageID, img)
		}
		if h.Revision != want.Revision {
			t.Errorf("phiên bản %d: revision = %d, muốn %d (mới nhất trước)", i, h.Revision, want.Revision)
		}
		if h.PresetID != want.PresetID || h.Rating != want.Rating ||
			h.Flagged != want.Flagged || h.Rejected != want.Rejected ||
			h.UpdatedByDevice != want.UpdatedByDevice {
			t.Errorf("phiên bản %d: %+v, muốn khớp %+v", i, h, want)
		}
		if h.RecordedAt.IsZero() {
			t.Errorf("phiên bản %d: recordedAt rỗng", i)
		}
		if h.ID == "" || ids[h.ID] {
			t.Fatalf("phiên bản %d: id rỗng hoặc trùng: %q", i, h.ID)
		}
		ids[h.ID] = true
		if len(want.Overrides) == 0 {
			if len(h.Overrides) != 0 {
				t.Errorf("phiên bản %d: overrides = %v, muốn rỗng", i, h.Overrides)
			}
		} else if fmt.Sprint(h.Overrides) != fmt.Sprint(want.Overrides) {
			t.Errorf("phiên bản %d: overrides = %v, muốn %v", i, h.Overrides, want.Overrides)
		}
	}

	// limit cắt bớt nhưng vẫn mới nhất trước; quá giới hạn/âm thì kẹp như mặc định.
	for _, tc := range []struct {
		limit, want int
	}{{1, 1}, {2, 2}, {0, 3}, {99, 3}, {-1, 3}} {
		list, err := s.EditHistory(ctx, img, tc.limit)
		if err != nil {
			t.Fatalf("EditHistory(limit=%d): %v", tc.limit, err)
		}
		if len(list) != tc.want {
			t.Errorf("limit=%d trả %d, muốn %d", tc.limit, len(list), tc.want)
		}
	}

	// Lấy đúng một phiên bản, và chỉ của đúng ảnh đó.
	one, err := s.GetEditHistoryEntry(ctx, img, got[1].ID)
	if err != nil {
		t.Fatalf("GetEditHistoryEntry: %v", err)
	}
	if one.ID != got[1].ID || one.Revision != got[1].Revision || one.Rating != got[1].Rating {
		t.Errorf("GetEditHistoryEntry = %+v, muốn %+v", one, got[1])
	}
	_, _, others := userWithImages(t, s, 1)
	if _, err := s.GetEditHistoryEntry(ctx, others[0], got[1].ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("phiên bản của ảnh khác: nhận %v, muốn ErrNotFound", err)
	}
	if _, err := s.GetEditHistoryEntry(ctx, img, "khong-co"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("phiên bản không có: nhận %v, muốn ErrNotFound", err)
	}
	const missing = "00000000-0000-7000-8000-000000000000"
	if _, err := s.EditHistory(ctx, missing, 0); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ảnh không có: nhận %v, muốn ErrNotFound", err)
	}
}

func testEditHistorySkipsIdenticalState(t *testing.T, s store.Store) {
	ctx := context.Background()
	_, _, imgs := userWithImages(t, s, 1)
	img := imgs[0]

	first, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		Rating: 4, Overrides: map[string]any{"exposure": 0.5, "contrast": 0.1}, DeviceID: "iphone",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Gửi lại y hệt (retry mù): vẫn nhận revision mới, nhưng không đẻ phiên bản trùng.
	replay, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		Rating: 4, Overrides: map[string]any{"exposure": 0.5, "contrast": 0.1}, DeviceID: "iphone",
	})
	if err != nil {
		t.Fatal(err)
	}
	if replay.Revision <= first.Revision {
		t.Errorf("revision không tăng khi gửi lại: %d -> %d", first.Revision, replay.Revision)
	}
	// Cùng trạng thái nhưng khác thiết bị, khác thứ tự khoá trong overrides: vẫn là
	// một trạng thái.
	if _, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		Rating: 4, Overrides: map[string]any{"contrast": 0.1, "exposure": 0.5}, DeviceID: "ipad",
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.EditHistory(ctx, img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("gửi lại trạng thái y hệt tạo %d phiên bản, muốn 1: %+v", len(got), got)
	}
	if got[0].Revision != first.Revision {
		t.Errorf("phiên bản mang revision %d, muốn revision của lần ghi đầu %d", got[0].Revision, first.Revision)
	}

	// Trạng thái khác thì là phiên bản mới.
	second, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		Rating: 5, Overrides: map[string]any{"exposure": 0.5, "contrast": 0.1},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Quay lại trạng thái cũ (khôi phục) cũng khác bản hiện tại nên thành phiên bản mới.
	third, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		Rating: 4, Overrides: map[string]any{"exposure": 0.5, "contrast": 0.1},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err = s.EditHistory(ctx, img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("có %d phiên bản, muốn 3", len(got))
	}
	wantRevs := []int64{third.Revision, second.Revision, first.Revision}
	for i, want := range wantRevs {
		if got[i].Revision != want {
			t.Errorf("phiên bản %d: revision = %d, muốn %d", i, got[i].Revision, want)
		}
	}
}

func testEditHistoryPruneLimit(t *testing.T, s store.Store) {
	ctx := context.Background()
	_, _, imgs := userWithImages(t, s, 2)
	img, other := imgs[0], imgs[1]

	keep := store.EditHistoryKeep
	total := keep + 7
	revs := make([]int64, total)
	prunedID := ""
	for i := 0; i < total; i++ {
		e, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
			Rating: i % 6, Flagged: i%2 == 0, Overrides: map[string]any{"step": i},
		})
		if err != nil {
			t.Fatalf("PutEdit %d: %v", i, err)
		}
		revs[i] = e.Revision
		if i == 0 {
			list, err := s.EditHistory(ctx, img, 0)
			if err != nil || len(list) != 1 {
				t.Fatalf("lịch sử sau lần ghi đầu: %+v %v", list, err)
			}
			prunedID = list[0].ID
		}
	}
	if _, err := s.PutEdit(ctx, other, protocol.PutEditRequest{Rating: 2}); err != nil {
		t.Fatal(err)
	}

	got, err := s.EditHistory(ctx, img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != keep {
		t.Fatalf("giữ %d phiên bản, muốn %d", len(got), keep)
	}
	for i := 0; i < keep; i++ {
		want := revs[total-1-i]
		if got[i].Revision != want {
			t.Fatalf("phiên bản %d: revision = %d, muốn %d", i, got[i].Revision, want)
		}
		if i > 0 && got[i].Revision >= got[i-1].Revision {
			t.Fatalf("không giảm dần ở %d: %d rồi %d", i, got[i-1].Revision, got[i].Revision)
		}
	}
	// Bản cũ nhất còn lại là lần ghi thứ total-keep; các bản trước đó đã bị dọn.
	if got[keep-1].Revision != revs[total-keep] {
		t.Errorf("bản cũ nhất còn lại là revision %d, muốn %d", got[keep-1].Revision, revs[total-keep])
	}
	if full, err := s.EditHistory(ctx, img, keep); err != nil || len(full) != keep {
		t.Fatalf("limit=keep: %d %v", len(full), err)
	}
	// Phiên bản cũ nhất đã bị dọn thì không tra được nữa.
	if _, err := s.GetEditHistoryEntry(ctx, img, prunedID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("phiên bản đã bị dọn vẫn tra được: %v", err)
	}
	// Ảnh khác không bị ảnh hưởng.
	otherList, err := s.EditHistory(ctx, other, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(otherList) != 1 || otherList[0].Rating != 2 {
		t.Errorf("lịch sử ảnh khác bị ảnh hưởng: %+v", otherList)
	}
}

func testEditHistoryRestoreIsNewPut(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, sid, imgs := userWithImages(t, s, 1)
	_ = user
	img := imgs[0]

	old, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		Rating: 2, Flagged: true, Overrides: map[string]any{"exposure": 0.25}, DeviceID: "iphone",
	})
	if err != nil {
		t.Fatal(err)
	}
	newer, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		Rating: 5, Overrides: map[string]any{"exposure": -1.0}, DeviceID: "iphone",
	})
	if err != nil {
		t.Fatal(err)
	}

	history, err := s.EditHistory(ctx, img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 {
		t.Fatalf("có %d phiên bản, muốn 2", len(history))
	}
	snapshot, err := s.GetEditHistoryEntry(ctx, img, history[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Changes(ctx, sid, 0, 500)
	if err != nil {
		t.Fatal(err)
	}

	// Khôi phục = đọc ảnh chụp cũ rồi ghi lại bằng PutEdit, KHÔNG sửa bản ghi cũ.
	restored, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
		PresetID: snapshot.PresetID, Overrides: snapshot.Overrides,
		Rating: snapshot.Rating, Flagged: snapshot.Flagged, Rejected: snapshot.Rejected,
		DeviceID: "ipad",
	})
	if err != nil {
		t.Fatalf("PutEdit khôi phục: %v", err)
	}
	if restored.Revision <= newer.Revision {
		t.Errorf("khôi phục dùng revision %d, phải lớn hơn %d", restored.Revision, newer.Revision)
	}
	if restored.Rating != 2 || !restored.Flagged || restored.Overrides["exposure"] != 0.25 {
		t.Errorf("trạng thái khôi phục sai: %+v", restored)
	}

	// Bản mới đi được tới mọi máy khác qua /changes.
	after, err := s.Changes(ctx, sid, before.Revision, 500)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range after.Edits {
		if e.ImageID == img && e.Revision == restored.Revision && e.Rating == 2 {
			found = true
		}
	}
	if !found {
		t.Errorf("khôi phục không xuất hiện trong Changes (rev %d): %+v", restored.Revision, after.Edits)
	}

	// Khôi phục cũng là một phiên bản lịch sử, và bản ghi cũ còn nguyên.
	history, err = s.EditHistory(ctx, img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 {
		t.Fatalf("sau khôi phục có %d phiên bản, muốn 3", len(history))
	}
	if history[0].Revision != restored.Revision || history[0].Rating != 2 ||
		history[0].Flagged != true || history[0].UpdatedByDevice != "ipad" {
		t.Errorf("phiên bản mới nhất sau khôi phục sai: %+v", history[0])
	}
	stillOld, err := s.GetEditHistoryEntry(ctx, img, snapshot.ID)
	if err != nil {
		t.Fatalf("bản ghi cũ biến mất sau khôi phục: %v", err)
	}
	if stillOld.Revision != old.Revision || stillOld.Rating != 2 {
		t.Errorf("bản ghi cũ bị sửa: %+v", stillOld)
	}
}

func testEditHistoryConcurrentPuts(t *testing.T, s store.Store) {
	ctx := context.Background()
	_, _, imgs := userWithImages(t, s, 1)
	img := imgs[0]

	const workers, rounds = 8, 4
	var wg sync.WaitGroup
	errCh := make(chan error, workers*rounds)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				if _, err := s.PutEdit(ctx, img, protocol.PutEditRequest{
					Rating:    (w + i) % 6,
					Overrides: map[string]any{"worker": w, "round": i},
					DeviceID:  fmt.Sprintf("may-%d", w),
				}); err != nil {
					errCh <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("PutEdit đồng thời lỗi: %v", err)
	}

	got, err := s.EditHistory(ctx, img, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != workers*rounds {
		t.Fatalf("có %d phiên bản, muốn %d — ghi đồng thời làm mất hoặc trùng lịch sử",
			len(got), workers*rounds)
	}
	seenID := map[string]bool{}
	seenRev := map[int64]bool{}
	for i, h := range got {
		if seenID[h.ID] {
			t.Errorf("id trùng: %q", h.ID)
		}
		seenID[h.ID] = true
		if seenRev[h.Revision] {
			t.Errorf("revision trùng trong lịch sử: %d", h.Revision)
		}
		seenRev[h.Revision] = true
		if i > 0 && h.Revision >= got[i-1].Revision {
			t.Errorf("lịch sử không giảm dần ở %d: %d rồi %d", i, got[i-1].Revision, h.Revision)
		}
		if len(h.Overrides) != 2 {
			t.Errorf("phiên bản %d mất overrides: %+v", i, h.Overrides)
		}
	}
	// Bản ghi hiện tại phải là phiên bản mới nhất trong lịch sử: cùng một giao dịch,
	// cùng revision.
	cur, err := s.GetEdit(ctx, img)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Revision != got[0].Revision || cur.Rating != got[0].Rating {
		t.Errorf("bản hiện tại (rev %d, rating %d) lệch lịch sử mới nhất (rev %d, rating %d)",
			cur.Revision, cur.Rating, got[0].Revision, got[0].Rating)
	}
	mid, err := s.GetEditHistoryEntry(ctx, img, got[len(got)/2].ID)
	if err != nil || mid.Revision != got[len(got)/2].Revision {
		t.Errorf("GetEditHistoryEntry giữa lịch sử: %+v %v", mid, err)
	}
}

func testEditHistoryDeletedWithSession(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, sid, imgs := userWithImages(t, s, 1)
	keepSID := mkSessionFor(t, s, user, "Giữ lại", longAgo)
	res, err := s.BatchUpsertImages(ctx, keepSID, mkImages(9, 1))
	if err != nil {
		t.Fatal(err)
	}
	kept := res.IDs["DSC_900000"]

	if _, err := s.PutEdit(ctx, imgs[0], protocol.PutEditRequest{Rating: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutEdit(ctx, kept, protocol.PutEditRequest{Rating: 4}); err != nil {
		t.Fatal(err)
	}
	entry, err := s.EditHistory(ctx, imgs[0], 0)
	if err != nil || len(entry) != 1 {
		t.Fatalf("lịch sử trước khi xoá: %+v %v", entry, err)
	}

	if err := s.DeleteSession(ctx, sid); err != nil {
		t.Fatal(err)
	}
	// Xoá buổi chụp là xoá hẳn ảnh và lịch sử của nó.
	if _, err := s.EditHistory(ctx, imgs[0], 0); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("lịch sử ảnh của buổi đã xoá: nhận %v, muốn ErrNotFound", err)
	}
	if _, err := s.GetEditHistoryEntry(ctx, imgs[0], entry[0].ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("phiên bản của ảnh đã xoá: nhận %v, muốn ErrNotFound", err)
	}

	// Buổi khác không bị đụng tới.
	other, err := s.EditHistory(ctx, kept, 0)
	if err != nil || len(other) != 1 || other[0].Rating != 4 {
		t.Errorf("lịch sử buổi khác bị ảnh hưởng: %+v %v", other, err)
	}
}
