// Package audittest là bộ test tuân thủ dùng chung cho mọi audit.Repo: bản
// in-memory chạy trong unit test, bản Postgres chạy production. Hành vi phân
// trang, thứ tự và cách ly người dùng phải giống hệt nhau ở cả hai.
package audittest

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/audit"
)

// Factory trả repo trống cùng hàm tạo người dùng (Postgres có khoá ngoại tới users).
type Factory func(t *testing.T) (repo audit.Repo, newUser func() string)

var base = time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)

func fixedID(n int) string {
	return fmt.Sprintf("00000000-0000-7000-8000-%012d", n)
}

func event(userID string, action audit.Action, at time.Time, id string) audit.Event {
	return audit.Event{
		ID: id, UserID: userID, Action: action,
		TargetKind: "user", TargetID: userID,
		CreatedAt: at.UTC().Truncate(time.Microsecond),
	}
}

func sameEvent(a, b audit.Event) bool {
	return a.ID == b.ID && a.UserID == b.UserID && a.Action == b.Action &&
		a.TargetKind == b.TargetKind && a.TargetID == b.TargetID &&
		a.CreatedAt.Equal(b.CreatedAt) && reflect.DeepEqual(a.Metadata, b.Metadata)
}

func Run(t *testing.T, f Factory) {
	ctx := context.Background()

	t.Run("ghi rồi đọc lại nguyên vẹn", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		want := event(u, audit.ActionSignInOIDC, base, fixedID(1))
		want.Metadata = map[string]string{"provider": "google"}
		if err := r.Add(ctx, want); err != nil {
			t.Fatal(err)
		}
		got, err := r.List(ctx, u, 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || !sameEvent(got[0], want) {
			t.Fatalf("List = %+v\nmuốn [%+v]", got, want)
		}
	})

	t.Run("metadata rỗng đọc lại là nil", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		ev := event(u, audit.ActionSignIn, base, fixedID(2))
		if err := r.Add(ctx, ev); err != nil {
			t.Fatal(err)
		}
		got, err := r.List(ctx, u, 10, nil)
		if err != nil || len(got) != 1 {
			t.Fatalf("List = %+v, %v", got, err)
		}
		if got[0].Metadata != nil {
			t.Errorf("Metadata = %#v, muốn nil", got[0].Metadata)
		}
	})

	t.Run("mới nhất trước", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		for i := 1; i <= 3; i++ {
			ev := event(u, audit.ActionSignIn, base.Add(time.Duration(i)*time.Minute), fixedID(i))
			if err := r.Add(ctx, ev); err != nil {
				t.Fatal(err)
			}
		}
		got, err := r.List(ctx, u, 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantIDs := []string{fixedID(3), fixedID(2), fixedID(1)}
		if gotIDs := eventIDs(got); !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Errorf("thứ tự = %v, muốn %v", gotIDs, wantIDs)
		}
	})

	t.Run("trùng giờ phân định bằng id", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		// Cố ý chèn id nhỏ trước để thứ tự chèn không quyết định kết quả.
		for _, n := range []int{1, 2} {
			ev := event(u, audit.ActionSignIn, base, fixedID(n))
			if err := r.Add(ctx, ev); err != nil {
				t.Fatal(err)
			}
		}
		got, err := r.List(ctx, u, 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantIDs := []string{fixedID(2), fixedID(1)}
		if gotIDs := eventIDs(got); !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Errorf("thứ tự trùng giờ = %v, muốn %v", gotIDs, wantIDs)
		}
	})

	t.Run("phân trang không lặp không sót", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		// 7 sự kiện, có hai sự kiện trùng giờ để ép dùng khoá (thời điểm, id).
		times := []time.Time{
			base,
			base.Add(1 * time.Second),
			base.Add(2 * time.Second),
			base.Add(2 * time.Second),
			base.Add(3 * time.Second),
			base.Add(4 * time.Second),
			base.Add(5 * time.Second),
		}
		for i, at := range times {
			ev := event(u, audit.ActionImageDelete, at, fixedID(i+1))
			if err := r.Add(ctx, ev); err != nil {
				t.Fatal(err)
			}
		}
		wantIDs := []string{fixedID(7), fixedID(6), fixedID(5), fixedID(4), fixedID(3), fixedID(2), fixedID(1)}

		var gotIDs []string
		var before *audit.Cursor
		sizes := []int{}
		for round := 0; round < 10; round++ {
			page, err := r.List(ctx, u, 3, before)
			if err != nil {
				t.Fatal(err)
			}
			sizes = append(sizes, len(page))
			if len(page) == 0 {
				break
			}
			for _, ev := range page {
				gotIDs = append(gotIDs, ev.ID)
			}
			last := page[len(page)-1]
			before = &audit.Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
			if len(page) < 3 {
				break
			}
		}
		if !reflect.DeepEqual(gotIDs, wantIDs) {
			t.Errorf("phân trang = %v\nmuốn %v", gotIDs, wantIDs)
		}
		if !reflect.DeepEqual(sizes, []int{3, 3, 1}) {
			t.Errorf("cỡ trang = %v, muốn [3 3 1]", sizes)
		}

		// Con trỏ loại đúng sự kiện cuối trang trước, không trả lại nó.
		boundary := &audit.Cursor{CreatedAt: base.Add(3 * time.Second), ID: fixedID(5)}
		rest, err := r.List(ctx, u, 10, boundary)
		if err != nil {
			t.Fatal(err)
		}
		wantRest := []string{fixedID(4), fixedID(3), fixedID(2), fixedID(1)}
		if got := eventIDs(rest); !reflect.DeepEqual(got, wantRest) {
			t.Errorf("sau con trỏ = %v, muốn %v", got, wantRest)
		}
	})

	t.Run("cách ly người dùng", func(t *testing.T) {
		r, newUser := f(t)
		a, b, c := newUser(), newUser(), newUser()
		for i := 1; i <= 2; i++ {
			if err := r.Add(ctx, event(a, audit.ActionSignIn, base.Add(time.Duration(i)*time.Second), fixedID(i))); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Add(ctx, event(b, audit.ActionSignUp, base.Add(3*time.Second), fixedID(3))); err != nil {
			t.Fatal(err)
		}
		la, err := r.List(ctx, a, 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		lb, err := r.List(ctx, b, 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		lc, err := r.List(ctx, c, 10, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(la) != 2 || len(lb) != 1 || len(lc) != 0 {
			t.Fatalf("số sự kiện = a:%d b:%d c:%d, muốn 2, 1, 0", len(la), len(lb), len(lc))
		}
		if lb[0].UserID != b || lb[0].Action != audit.ActionSignUp {
			t.Errorf("b đọc được sự kiện của người khác: %+v", lb[0])
		}
		if la[0].UserID != a || la[1].UserID != a {
			t.Errorf("a thấy sự kiện không phải của mình: %+v", la)
		}
	})

	t.Run("kẹp limit mặc định và trần", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		for i := 1; i <= 105; i++ {
			ev := event(u, audit.ActionSignIn, base.Add(time.Duration(i)*time.Millisecond), fixedID(i))
			if err := r.Add(ctx, ev); err != nil {
				t.Fatalf("Add thứ %d: %v", i, err)
			}
		}
		if got, err := r.List(ctx, u, 0, nil); err != nil || len(got) != audit.DefaultLimit {
			t.Errorf("limit 0: %d sự kiện, %v; muốn %d", len(got), err, audit.DefaultLimit)
		}
		if got, err := r.List(ctx, u, -5, nil); err != nil || len(got) != audit.DefaultLimit {
			t.Errorf("limit âm: %d sự kiện, %v; muốn %d", len(got), err, audit.DefaultLimit)
		}
		if got, err := r.List(ctx, u, 500, nil); err != nil || len(got) != audit.MaxLimit {
			t.Errorf("limit 500: %d sự kiện, %v; muốn %d", len(got), err, audit.MaxLimit)
		}
		if got, err := r.List(ctx, u, 7, nil); err != nil || len(got) != 7 {
			t.Errorf("limit 7: %d sự kiện, %v; muốn 7", len(got), err)
		}
	})

	t.Run("ghi song song không lỗi", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		const workers = 16
		errs := make([]error, workers)
		var wg sync.WaitGroup
		for i := range workers {
			wg.Go(func() {
				ev := event(u, audit.ActionSignIn, base.Add(time.Duration(i)*time.Second), fixedID(i+1))
				errs[i] = r.Add(ctx, ev)
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("Add thứ %d: %v", i, err)
			}
		}
		got, err := r.List(ctx, u, 100, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != workers {
			t.Errorf("nhận %d sự kiện, muốn %d", len(got), workers)
		}
	})

	t.Run("metadata không đổi sau khi ghi", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		ev := event(u, audit.ActionPresetCreate, base, fixedID(1))
		meta := map[string]string{"kind": "lut"}
		ev.Metadata = meta
		if err := r.Add(ctx, ev); err != nil {
			t.Fatal(err)
		}
		meta["kind"] = "người gọi sửa sau khi ghi"
		got, err := r.List(ctx, u, 10, nil)
		if err != nil || len(got) != 1 {
			t.Fatalf("List = %+v, %v", got, err)
		}
		if got[0].Metadata["kind"] != "lut" {
			t.Errorf("metadata đổi theo map của người gọi: %v", got[0].Metadata)
		}
	})

	t.Run("id rỗng bị từ chối", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		ev := event(u, audit.ActionSignIn, base, "")
		if err := r.Add(ctx, ev); err == nil {
			t.Error("chấp nhận sự kiện không có id")
		}
	})
}

func eventIDs(events []audit.Event) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = ev.ID
	}
	return out
}
