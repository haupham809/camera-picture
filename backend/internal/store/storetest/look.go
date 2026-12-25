package storetest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

func testSessionLook(t *testing.T, s store.Store) {
	ctx := context.Background()
	user, sid, before := userWithImages(t, s, 1)
	other := mkSessionFor(t, s, user, "Buổi khác", longAgo)

	set := func(l *protocol.Look) store.Session {
		t.Helper()
		sess, err := s.SetSessionLook(ctx, sid, l)
		if err != nil {
			t.Fatalf("SetSessionLook: %v", err)
		}
		if !reflect.DeepEqual(sess.Look, l) {
			t.Fatalf("trả về màu %+v, muốn %+v", sess.Look, l)
		}
		return sess
	}
	add := func(session string, in []protocol.ImageInput) (store.BatchResult, string) {
		t.Helper()
		res, err := s.BatchUpsertImages(ctx, session, in)
		if err != nil {
			t.Fatal(err)
		}
		return res, res.IDs[in[0].ClientID]
	}
	wantImage := func(what, id string, want *protocol.Look) {
		t.Helper()
		im, err := s.GetImage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(im.Look, want) {
			t.Errorf("%s: màu %+v, muốn %+v", what, im.Look, want)
		}
	}

	was, err := s.GetSession(ctx, sid)
	if err != nil || was.Look != nil {
		t.Fatalf("buổi mới: %+v %v", was.Look, err)
	}
	film := &protocol.Look{PresetID: ids.New(), Overrides: map[string]any{"amount": 0.5, "exposure": 0.0}}
	warm := &protocol.Look{Overrides: map[string]any{"temperature": 0.3}}

	if got := set(film); got.Revision != was.Revision {
		t.Errorf("đặt màu đẩy revision %d -> %d: client nhảy con trỏ vô ích", was.Revision, got.Revision)
	}
	first := mkImages(1, 1)
	res, a := add(sid, first)
	set(warm)
	_, b := add(sid, mkImages(2, 1))
	// Retry mù của lô đầu, khi màu đã đổi: vẫn là no-op và giữ màu cũ.
	again, _ := add(sid, first)
	if again.Updated != 0 || again.Created != 0 || again.Revision != res.Revision+1 {
		t.Errorf("gửi lại lô cũ không phải no-op: %+v", again)
	}
	first[0].ByteSize++
	if up, _ := add(sid, first); up.Updated != 1 {
		t.Errorf("cập nhật metadata: %+v", up)
	}
	_, elsewhere := add(other, mkImages(1, 1))

	wantImage("ảnh có từ trước", before[0], nil)
	wantImage("ảnh chụp với màu đầu", a, film)
	wantImage("ảnh chụp sau khi đổi", b, warm)
	wantImage("ảnh của buổi khác", elsewhere, nil)

	// Chấm sao không đụng tới màu, và đổi tên buổi không làm mất nó.
	if _, err := s.PutEdit(ctx, a, protocol.PutEditRequest{Rating: 5}); err != nil {
		t.Fatal(err)
	}
	wantImage("sau khi chấm sao", a, film)
	if sess, err := s.RenameSession(ctx, sid, "Tên khác", ""); err != nil || !reflect.DeepEqual(sess.Look, warm) {
		t.Errorf("sau khi đổi tên: %+v %v", sess.Look, err)
	}
	list, err := s.ListSessions(ctx, user, "Tên khác", 0, nil)
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Look, warm) {
		t.Errorf("danh sách: %+v %v", list, err)
	}

	page, err := s.Changes(ctx, sid, 0, 0)
	if err != nil || !reflect.DeepEqual(page.SessionLook, warm) {
		t.Fatalf("Changes: màu buổi %+v %v", page.SessionLook, err)
	}
	seen := map[string]*protocol.Look{}
	for _, im := range page.Images {
		seen[im.ID] = im.Look
	}
	if want := map[string]*protocol.Look{before[0]: nil, a: film, b: warm}; !reflect.DeepEqual(seen, want) {
		t.Errorf("Changes: màu từng ảnh %+v, muốn %+v", seen, want)
	}

	set(nil)
	// Máy khác đang đứng ở đầu hàng đợi, không có gì mới, vẫn phải biết màu đã tắt.
	if page, err = s.Changes(ctx, sid, page.Revision, 0); err != nil || page.SessionLook != nil || len(page.Images) != 0 {
		t.Errorf("sau khi tắt: %+v %v", page, err)
	}
	_, c := add(sid, mkImages(3, 1))
	wantImage("ảnh chụp sau khi tắt", c, nil)
	wantImage("tắt không đổi ảnh đã chụp", a, film)

	if _, err := s.SetSessionLook(ctx, "khong-co", film); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("buổi chụp không có: %v", err)
	}
}
