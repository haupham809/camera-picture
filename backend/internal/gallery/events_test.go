package gallery

import (
	"context"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/events/eventstest"
	"github.com/hauph/camera/backend/internal/ids"
)

func TestFeedbackNotifiesOwner(t *testing.T) {
	ctx := context.Background()
	f := newPGFixture(t).(*pgFixture)
	uid := f.user(t)
	sid := f.session(t, uid)
	photo := f.photo(t, sid, photoSpec{})
	now := time.Now().UTC()
	sh := Share{ID: ids.New(), SessionID: sid, OwnerID: uid, TokenHash: []byte(ids.New()),
		CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	if err := f.r.CreateShare(ctx, sh, 5); err != nil {
		t.Fatal(err)
	}
	sub := eventstest.Watch(t, f.pool.Config().ConnConfig, sid)
	want := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if p := eventstest.Next(t, sub); len(p.Shares) != 1 || p.Shares[0] != sh.ID {
			t.Errorf("%s: %+v", what, p)
		}
	}
	fav := func(on bool) error { return f.r.SetFavourite(ctx, sh.ID, photo, []byte("khach"), on, now, 10) }

	want("chọn ảnh", fav(true))
	if err := fav(true); err != nil {
		t.Fatal(err)
	}
	eventstest.Quiet(t, sub) // chọn lại ảnh đã chọn
	want("bỏ chọn", fav(false))
	if err := fav(false); err != nil {
		t.Fatal(err)
	}
	eventstest.Quiet(t, sub)
	want("góp ý", f.r.AddComment(ctx, sh.ID, Comment{ID: ids.New(), ImageID: photo, Author: "Lan", Text: "đẹp", CreatedAt: now}, 10))
}
