package storetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

func testSearchSessions(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, other := newUserID(t, s), newUserID(t, s)
	add := func(owner, name, client string, i int) {
		if _, err := s.CreateSession(ctx, owner, name, client, longAgo.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	add(user, "Tiệc cưới Minh & Lan", "", 1)
	add(user, "Kỷ yếu 12A", "Trường Đống Đa", 2)
	add(user, "Giảm 50%_sale", "", 3)
	if other != user {
		add(other, "Tiệc cưới người khác", "", 4)
	}

	for q, want := range map[string][]string{
		"":        {"Giảm 50%_sale", "Kỷ yếu 12A", "Tiệc cưới Minh & Lan"},
		"cuoi":    {"Tiệc cưới Minh & Lan"},
		"CƯỚI":    {"Tiệc cưới Minh & Lan"},
		"dong da": {"Kỷ yếu 12A"},
		"ĐỐNG":    {"Kỷ yếu 12A"},
		// Từng từ một, thứ tự bất kỳ, và được trải ra cả tên buổi lẫn tên khách.
		"lan minh":      {"Tiệc cưới Minh & Lan"},
		"  ky  truong ": {"Kỷ yếu 12A"},
		"minh truong":   {},
		// Ký tự đại diện của LIKE phải là chữ thường, không phải "khớp mọi thứ".
		"%":        {"Giảm 50%_sale"},
		"_":        {"Giảm 50%_sale"},
		"khong-co": {},
	} {
		list, err := s.ListSessions(ctx, user, q, 0, nil)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		got := []string{}
		for _, x := range list {
			got = append(got, x.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("tìm %q = %q, muốn %q", q, got, want)
		}
	}

	// Con trỏ và bộ lọc phải đi cùng nhau.
	first, err := s.ListSessions(ctx, user, "i", 1, nil)
	if err != nil || len(first) != 1 {
		t.Fatalf("trang đầu: %v %v", first, err)
	}
	rest, err := s.ListSessions(ctx, user, "i", 10,
		&store.SessionCursor{StartedAt: first[0].StartedAt, ID: first[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range rest {
		if x.ID == first[0].ID {
			t.Error("trang sau lặp lại bản ghi trang trước")
		}
	}
	if len(rest) != 1 {
		t.Errorf("trang sau có %d buổi, muốn 1", len(rest))
	}
}

func testRenameSession(t *testing.T, s store.Store) {
	ctx := context.Background()
	id := mkSession(t, s)
	got, err := s.RenameSession(ctx, id, "Tên mới", "")
	if err != nil {
		t.Fatal(err)
	}
	read, err := s.GetSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []store.Session{got, read} {
		if x.ID != id || x.Name != "Tên mới" || x.ClientName != "" {
			t.Errorf("sau khi đổi tên: %+v", x)
		}
	}
	if _, err := s.RenameSession(ctx, "khong-co", "x", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("buổi chụp không có: %v", err)
	}
}

func testDeleteSession(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, sid, imgs := userWithImages(t, s, 2)
	keep := mkSessionFor(t, s, user, "Giữ lại", longAgo)
	res, err := s.BatchUpsertImages(ctx, keep, mkImages(7, 1))
	if err != nil {
		t.Fatal(err)
	}
	var kept string
	for _, id := range res.IDs {
		kept = id
	}
	pre := "s-" + sid + "/"
	for _, a := range []struct {
		img, key string
		tier     protocol.AssetTier
	}{
		{imgs[0], pre + "a", protocol.TierThumb}, {imgs[0], pre + "b", protocol.TierPreview},
		{imgs[1], pre + "c", protocol.TierPreview}, {kept, pre + "giu", protocol.TierPreview},
	} {
		if err := s.ConfirmAsset(ctx, a.img, managed(a.tier, a.key, 100, 1000)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ConfirmAsset(ctx, imgs[1], store.AssetCommit{Tier: protocol.TierProxy,
		Provider: storage.ProviderGoogleDrive, StorageKey: pre + "drive", ByteSize: 9, QuotaBytes: -1}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutEdit(ctx, imgs[0], protocol.PutEditRequest{Rating: 3}); err != nil {
		t.Fatal(err)
	}
	wantUsed(t, s, user, 400)

	if err := s.DeleteSession(ctx, sid); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	wantUsed(t, s, user, 100)
	if _, err := s.GetSession(ctx, sid); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("buổi chụp còn đó: %v", err)
	}
	if _, err := s.GetImage(ctx, imgs[0]); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ảnh còn đó: %v", err)
	}
	if err := s.ConfirmAsset(ctx, imgs[0], managed(protocol.TierProxy, pre+"muon", 1, 1000)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("confirm vào buổi đã xoá: %v", err)
	}
	if err := s.DeleteSession(ctx, sid); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("xoá lần hai: %v", err)
	}
	if _, err := s.GetImage(ctx, kept); err != nil {
		t.Errorf("xoá lây sang buổi khác: %v", err)
	}
	// Chưa tới hạn thì chưa file nào bị xoá; lịch xoá được kiểm ở test riêng của pg.
	if got := purge(t, s); slices.Contains(got, pre+"giu") || slices.Contains(got, pre+"drive") {
		t.Errorf("dọn nhầm: %v", got)
	}
}

func testGetEdit(t *testing.T, s store.Store) {
	ctx := context.Background()
	_, _, imgs := userWithImages(t, s, 1)
	e, err := s.GetEdit(ctx, imgs[0])
	if err != nil || e.Revision != 0 || e.Rating != 0 {
		t.Errorf("ảnh chưa chỉnh: %+v %v", e, err)
	}
	want, err := s.PutEdit(ctx, imgs[0], protocol.PutEditRequest{Rating: 4, Flagged: true,
		Overrides: map[string]any{"exposure": 0.5}})
	if err != nil {
		t.Fatal(err)
	}
	e, err = s.GetEdit(ctx, imgs[0])
	if err != nil || e.Rating != 4 || !e.Flagged || e.Revision != want.Revision || e.Overrides["exposure"] != 0.5 {
		t.Errorf("GetEdit = %+v %v", e, err)
	}
	if _, err := s.GetEdit(ctx, "khong-co"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ảnh không có: %v", err)
	}
}
