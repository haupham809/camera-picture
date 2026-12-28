// Package recipetest là bộ test tuân thủ dùng chung cho mọi recipe.Repo: bản
// in-memory chạy trong unit test, bản Postgres chạy production.
package recipetest

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
	"github.com/hauph/camera/backend/internal/recipe"
)

// Factory trả repo trống cùng hàm tạo người dùng (Postgres có khoá ngoại tới users).
type Factory func(t *testing.T) (repo recipe.Repo, newUser func() string)

var base = time.Date(2026, 8, 24, 10, 0, 0, 123456000, time.UTC)

func mk(user, name string, at time.Time) recipe.Recipe {
	return recipe.Recipe{
		ID: ids.New(), UserID: user, Name: name, LongEdge: 2048, Quality: 85,
		FilenamePattern: "{goc}-{so}",
		WatermarkLogo: &recipe.LogoOptions{
			Position: watermark.PosBottomLeft, Scale: 0.22, Opacity: 0.85,
		},
		CreatedAt: at, UpdatedAt: at,
	}
}

func same(a, b recipe.Recipe) bool { return reflect.DeepEqual(a, b) }

func Run(t *testing.T, f Factory) {
	ctx := context.Background()
	wantNotFound := func(t *testing.T, op string, err error) {
		t.Helper()
		if !errors.Is(err, recipe.ErrNotFound) {
			t.Errorf("%s trả %v, muốn ErrNotFound", op, err)
		}
	}

	t.Run("tạo rồi đọc lại nguyên vẹn", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		empty, err := r.List(ctx, u)
		if err != nil || empty == nil || len(empty) != 0 {
			t.Fatalf("List rỗng = %v, %v; muốn slice rỗng khác nil", empty, err)
		}
		late, early := mk(u, "Bản Facebook", base.Add(time.Hour)), mk(u, "Bản in", base)
		if err := r.Create(ctx, late, 100); err != nil {
			t.Fatal(err)
		}
		if err := r.Create(ctx, early, 100); err != nil {
			t.Fatal(err)
		}
		got, err := r.List(ctx, u)
		if err != nil || len(got) != 2 || !same(got[0], early) || !same(got[1], late) {
			t.Errorf("List = %+v, %v\nmuốn %+v rồi %+v", got, err, early, late)
		}
		one, err := r.Get(ctx, u, early.ID)
		if err != nil || !same(one, early) {
			t.Errorf("Get = %+v, %v; muốn %+v", one, err, early)
		}
	})

	t.Run("cập nhật giữ CreatedAt", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		p := mk(u, "Cũ", base)
		if err := r.Create(ctx, p, 100); err != nil {
			t.Fatal(err)
		}
		want := p
		want.Name = "Mới"
		want.LongEdge = 4096
		want.Quality = 95
		want.Watermark = "© Studio"
		want.FilenamePattern = "{ten}-{so}"
		want.WatermarkLogo = nil
		want.UpdatedAt = base.Add(time.Minute)
		got, err := r.Update(ctx, want)
		if err != nil || !same(got, want) {
			t.Errorf("Update = %+v, %v; muốn %+v", got, err, want)
		}
		if list, _ := r.List(ctx, u); len(list) != 1 || !same(list[0], want) {
			t.Errorf("List sau cập nhật = %+v", list)
		}
	})

	t.Run("cách ly người dùng", func(t *testing.T) {
		r, newUser := f(t)
		p := mk(newUser(), "Riêng", base)
		other := newUser()
		if err := r.Create(ctx, p, 100); err != nil {
			t.Fatal(err)
		}
		if list, err := r.List(ctx, other); err != nil || len(list) != 0 {
			t.Errorf("người khác thấy %v, %v", list, err)
		}
		_, err := r.Get(ctx, other, p.ID)
		wantNotFound(t, "Get", err)
		_, err = r.Update(ctx, recipe.Recipe{ID: p.ID, UserID: other, Name: "Cướp",
			Quality: 80, FilenamePattern: "{goc}", UpdatedAt: base})
		wantNotFound(t, "Update", err)
		wantNotFound(t, "Delete", r.Delete(ctx, other, p.ID))
		// Thao tác bị từ chối không được để lại dấu vết.
		if list, _ := r.List(ctx, p.UserID); len(list) != 1 || !same(list[0], p) {
			t.Errorf("công thức của chủ bị thay đổi: %+v", list)
		}
	})

	t.Run("xoá", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		p := mk(u, "Bỏ", base)
		if err := r.Create(ctx, p, 100); err != nil {
			t.Fatal(err)
		}
		if err := r.Delete(ctx, u, p.ID); err != nil {
			t.Fatal(err)
		}
		if list, _ := r.List(ctx, u); len(list) != 0 {
			t.Errorf("vẫn còn trong danh sách: %v", list)
		}
		wantNotFound(t, "Delete lần 2", r.Delete(ctx, u, p.ID))
		_, err := r.Get(ctx, u, p.ID)
		wantNotFound(t, "Get", err)
		_, err = r.Update(ctx, p)
		wantNotFound(t, "Update", err)
	})

	t.Run("id lạ hoặc sai định dạng", func(t *testing.T) {
		r, newUser := f(t)
		p := mk(newUser(), "X", base)
		if err := r.Create(ctx, p, 100); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"", "warm", ids.New(), "{" + p.ID + "}", "\x00"} {
			_, err := r.Get(ctx, p.UserID, id)
			wantNotFound(t, "Get "+id, err)
			_, err = r.Update(ctx, recipe.Recipe{ID: id, UserID: p.UserID, Name: "x",
				Quality: 80, FilenamePattern: "{goc}", UpdatedAt: base})
			wantNotFound(t, "Update "+id, err)
			wantNotFound(t, "Delete "+id, r.Delete(ctx, p.UserID, id))
		}
	})

	t.Run("giới hạn đúng cả khi tạo song song", func(t *testing.T) {
		r, newUser := f(t)
		u, other := newUser(), newUser()
		const limit, tries = 3, 12
		errs := make([]error, tries)
		var wg sync.WaitGroup
		for i := range tries {
			wg.Go(func() { errs[i] = r.Create(ctx, mk(u, "c", base), limit) })
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
			} else if !errors.Is(err, recipe.ErrLimit) {
				t.Errorf("lỗi lạ: %v", err)
			}
		}
		list, _ := r.List(ctx, u)
		if ok != limit || len(list) != limit {
			t.Fatalf("tạo được %d, lưu %d, muốn %d", ok, len(list), limit)
		}
		// Giới hạn tính theo từng người, và xoá thì lấy lại được chỗ.
		if err := r.Create(ctx, mk(other, "c", base), limit); err != nil {
			t.Errorf("người khác bị ảnh hưởng: %v", err)
		}
		if err := r.Delete(ctx, u, list[0].ID); err != nil {
			t.Fatal(err)
		}
		if err := r.Create(ctx, mk(u, "c", base), limit); err != nil {
			t.Errorf("sau khi xoá vẫn không tạo được: %v", err)
		}
	})
}
