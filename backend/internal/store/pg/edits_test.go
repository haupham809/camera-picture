package pg_test

import (
	"context"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
)

// TestEditHistoryRowsCascadeOnSessionDelete: lịch sử phải bị xoá theo ảnh/buổi chụp ở
// tầng cơ sở dữ liệu, không trông vào việc tầng Go nhớ dọn. Chỉ Postgres thật mới
// chứng minh được ràng buộc ON DELETE CASCADE.
func TestEditHistoryRowsCascadeOnSessionDelete(t *testing.T) {
	ctx := context.Background()
	st := newStore(t).(*pgStore)
	user := st.TestUserID(t)

	sess, err := st.CreateSession(ctx, user, "Đám cưới", "", time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	batch, err := st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{
		{ClientID: "c1", Filename: "a.NEF", Format: protocol.FormatNEF, CapturedAt: time.Now().UTC()},
	})
	if err != nil {
		t.Fatal(err)
	}
	img := batch.IDs["c1"]
	if _, err := st.PutEdit(ctx, img, protocol.PutEditRequest{Rating: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutEdit(ctx, img, protocol.PutEditRequest{Rating: 5}); err != nil {
		t.Fatal(err)
	}

	count := func() int {
		t.Helper()
		var n int
		if err := st.pool.QueryRow(ctx,
			`SELECT count(*) FROM image_edit_history WHERE image_id = $1`, img).Scan(&n); err != nil {
			t.Fatalf("đếm lịch sử: %v", err)
		}
		return n
	}
	if n := count(); n != 2 {
		t.Fatalf("có %d dòng lịch sử, muốn 2", n)
	}

	if err := st.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Errorf("còn %d dòng lịch sử sau khi xoá buổi chụp, muốn 0", n)
	}
}
