// Package deliverytest là bộ test tuân thủ dùng chung cho mọi delivery.Repo: bản
// in-memory chạy trong unit test, bản Postgres chạy production.
package deliverytest

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/ids"
)

// Factory trả repo trống cùng hàm tạo người dùng (Postgres có khoá ngoại tới users).
type Factory func(t *testing.T) (repo delivery.Repo, newUser func() string)

func sample() delivery.Profile {
	return delivery.Profile{
		Creator:    "Nguyễn Văn Ảnh",
		Copyright:  "© 2026 Studio Ảnh Việt",
		Credit:     "Ảnh: Studio Ảnh Việt",
		Email:      "anh@studio.vn",
		Website:    "https://studio.vn",
		UsageTerms: "Chỉ dùng cho mục đích cá nhân",
		LicenseURL: "https://creativecommons.org/licenses/by-nc/4.0/",
		Caption:    "Ảnh cưới Đà Lạt",
	}
}

func Run(t *testing.T, f Factory) {
	ctx := context.Background()

	t.Run("chưa lưu là ErrNotFound", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		if _, err := r.Get(ctx, u); !errors.Is(err, delivery.ErrNotFound) {
			t.Fatalf("Get = %v, muốn ErrNotFound", err)
		}
		// Người lạ không thấy của người khác và không có hồ sơ mặc định.
		if _, err := r.Get(ctx, ids.New()); !errors.Is(err, delivery.ErrNotFound) {
			t.Fatalf("Get người lạ = %v, muốn ErrNotFound", err)
		}
	})

	t.Run("lưu rồi đọc lại nguyên vẹn", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		want := sample()
		if err := r.Put(ctx, u, want); err != nil {
			t.Fatal(err)
		}
		got, err := r.Get(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("Get = %+v\nmuốn %+v", got, want)
		}
	})

	t.Run("ghi đè", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		if err := r.Put(ctx, u, sample()); err != nil {
			t.Fatal(err)
		}
		next := delivery.Profile{Creator: "Tác giả mới", Email: "moi@studio.vn"}
		if err := r.Put(ctx, u, next); err != nil {
			t.Fatal(err)
		}
		got, err := r.Get(ctx, u)
		if err != nil || got != next {
			t.Errorf("Get = %+v, %v; muốn %+v", got, err, next)
		}
	})

	t.Run("hồ sơ rỗng đã lưu khác chưa từng lưu", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		if err := r.Put(ctx, u, delivery.Profile{}); err != nil {
			t.Fatal(err)
		}
		got, err := r.Get(ctx, u)
		if err != nil || got != (delivery.Profile{}) {
			t.Errorf("Get = %+v, %v; muốn Profile rỗng, không lỗi", got, err)
		}
	})

	t.Run("cách ly người dùng", func(t *testing.T) {
		r, newUser := f(t)
		a, b := newUser(), newUser()
		pa := sample()
		if err := r.Put(ctx, a, pa); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Get(ctx, b); !errors.Is(err, delivery.ErrNotFound) {
			t.Errorf("b đọc được hồ sơ của a: %v", err)
		}
		pb := delivery.Profile{Creator: "B"}
		if err := r.Put(ctx, b, pb); err != nil {
			t.Fatal(err)
		}
		ga, err := r.Get(ctx, a)
		if err != nil || ga != pa {
			t.Errorf("hồ sơ của a bị đổi: %+v %v", ga, err)
		}
		gb, err := r.Get(ctx, b)
		if err != nil || gb != pb {
			t.Errorf("hồ sơ của b = %+v %v", gb, err)
		}
	})

	t.Run("ghi song song không lỗi", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		profiles := []delivery.Profile{sample(), {Creator: "A"}, {Creator: "B", Credit: "C"}}
		const workers = 12
		errs := make([]error, workers)
		var wg sync.WaitGroup
		for i := range workers {
			wg.Go(func() { errs[i] = r.Put(ctx, u, profiles[i%len(profiles)]) })
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("Put thứ %d: %v", i, err)
			}
		}
		got, err := r.Get(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		ok := false
		for _, p := range profiles {
			if got == p {
				ok = true
			}
		}
		if !ok {
			t.Errorf("kết quả không phải lần ghi nào: %+v", got)
		}
	})
}
