package pg_test

import (
	"context"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/events/eventstest"
	"github.com/hauph/camera/backend/internal/protocol"
)

// Hai server cùng một cơ sở dữ liệu: ghi ở bên này, app nối vào bên kia vẫn được nhắc.
func TestWritesReachAnotherProcess(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*pgStore)
	sess, err := s.CreateSession(ctx, s.TestUserID(t), "Đám cưới", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sub := eventstest.Watch(t, s.pool.Config().ConnConfig, sess.ID)
	want := func(what string, rev int64) {
		t.Helper()
		if p := eventstest.Next(t, sub); p.Revision != rev {
			t.Errorf("%s: %+v, muốn revision %d", what, p, rev)
		}
	}

	in := []protocol.ImageInput{
		{ClientID: "a", Filename: "a.NEF", Format: "NEF", CapturedAt: time.Now().UTC().Truncate(time.Second)},
		{ClientID: "b", Filename: "b.NEF", Format: "NEF", CapturedAt: time.Now().UTC().Truncate(time.Second)},
	}
	res, err := s.BatchUpsertImages(ctx, sess.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	want("lô ảnh", 2)
	if _, err := s.BatchUpsertImages(ctx, sess.ID, in); err != nil {
		t.Fatal(err)
	}
	eventstest.Quiet(t, sub) // gửi lại mù không đổi gì thì không nhắc gì

	if _, err := s.PutEdit(ctx, res.IDs["a"], protocol.PutEditRequest{Rating: 5}); err != nil {
		t.Fatal(err)
	}
	want("chấm sao", 3)
	if err := s.SoftDeleteImage(ctx, res.IDs["b"]); err != nil {
		t.Fatal(err)
	}
	want("xoá ảnh", 4)
}
