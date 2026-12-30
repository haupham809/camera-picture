// Package presettest là bộ test tuân thủ dùng chung cho mọi preset.Repo.
//
// Cùng lý do với storetest: tầng HTTP được test bằng bản in-memory còn production
// chạy Postgres. Hai bản hành xử khác nhau thì test xanh mà production vẫn sai.
package presettest

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
)

// Factory trả repo trống cùng hàm tạo người dùng (Postgres có khoá ngoại tới users).
type Factory func(t *testing.T) (repo preset.Repo, newUser func() string)

var base = time.Date(2026, 8, 24, 10, 0, 0, 123456000, time.UTC)

func mk(user, name string, at time.Time) preset.Preset {
	return preset.Preset{ID: ids.New(), UserID: user, Scope: preset.ScopePersonal, Name: name, Version: 1, CreatedAt: at, UpdatedAt: at}
}

func same(a, b preset.Preset) bool { return reflect.DeepEqual(a, b) }

func Run(t *testing.T, f Factory) {
	ctx := context.Background()
	lut := preset.LUT{PNG: []byte{0x89, 0, 1, 2}, SHA256: "abc"}

	create := func(t *testing.T, r preset.Repo, p preset.Preset) {
		t.Helper()
		if err := r.Create(ctx, p, lut, 100); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	wantNotFound := func(t *testing.T, op string, err error) {
		t.Helper()
		if !errors.Is(err, preset.ErrNotFound) {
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
		// Chèn ngược thứ tự thời gian để chứng minh List có sắp xếp.
		late, early := mk(u, "Sau", base.Add(time.Hour)), mk(u, "Da ấm", base)
		create(t, r, late)
		create(t, r, early)

		got, err := r.List(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || !same(got[0], early) || !same(got[1], late) {
			t.Errorf("List = %+v\nmuốn %+v", got, []preset.Preset{early, late})
		}
		l, err := r.LUT(ctx, u, early.ID)
		if err != nil || !bytes.Equal(l.PNG, lut.PNG) || l.SHA256 != lut.SHA256 {
			t.Errorf("LUT = %+v, %v", l, err)
		}
		if tag, err := r.LUTTag(ctx, u, early.ID); err != nil || tag != lut.SHA256 {
			t.Errorf("LUTTag = %q, %v", tag, err)
		}
	})

	t.Run("preset thanh chỉnh", func(t *testing.T) {
		r, newUser := f(t)
		p := mk(newUser(), "Cưới ấm", base)
		p.Basic = map[string]float64{"exposure": 0.2, "temperature": 0.35}
		if err := r.Create(ctx, p, preset.LUT{}, 100); err != nil {
			t.Fatalf("Create: %v", err)
		}
		if list, err := r.List(ctx, p.UserID); err != nil || len(list) != 1 || !same(list[0], p) {
			t.Errorf("List = %+v, %v", list, err)
		}
		if _, err := r.LUT(ctx, p.UserID, p.ID); !errors.Is(err, preset.ErrNoLUT) {
			t.Errorf("LUT = %v, muốn ErrNoLUT", err)
		}
		if _, err := r.LUTTag(ctx, p.UserID, p.ID); !errors.Is(err, preset.ErrNoLUT) {
			t.Errorf("LUTTag = %v, muốn ErrNoLUT", err)
		}
		if err := r.Delete(ctx, p.UserID, p.ID, base); err != nil {
			t.Fatal(err)
		}
		// Đã xoá thì không còn là "không có LUT" nữa.
		if _, err := r.LUT(ctx, p.UserID, p.ID); errors.Is(err, preset.ErrNoLUT) || !errors.Is(err, preset.ErrNotFound) {
			t.Errorf("LUT sau xoá = %v", err)
		}
	})

	t.Run("preset đường cong", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		curveOnly := mk(u, "Chỉ cong", base)
		curveOnly.ToneCurve = [][2]float64{{0, 0}, {0.25, 0.18}, {0.75, 0.82}, {1, 1}}
		curveOnly.ToneCurveRed = [][2]float64{{0, 0.05}, {1, 0.95}}
		if err := r.Create(ctx, curveOnly, preset.LUT{}, 100); err != nil {
			t.Fatalf("Create: %v", err)
		}
		both := mk(u, "Thanh và cong", base.Add(time.Second))
		both.Basic = map[string]float64{"exposure": 0.3}
		both.ToneCurveBlue = [][2]float64{{0, 0}, {0.5, 0.6}, {1, 1}}
		create(t, r, both)
		list, err := r.List(ctx, u)
		if err != nil || len(list) != 2 || !same(list[0], curveOnly) || !same(list[1], both) {
			t.Errorf("List = %+v, %v\nmuốn %+v và %+v", list, err, curveOnly, both)
		}
		if _, err := r.LUT(ctx, u, curveOnly.ID); !errors.Is(err, preset.ErrNoLUT) {
			t.Errorf("LUT của preset chỉ đường cong = %v, muốn ErrNoLUT", err)
		}
		if _, err := r.LUTTag(ctx, u, both.ID); !errors.Is(err, preset.ErrNoLUT) {
			t.Errorf("LUTTag của preset thanh + cong = %v, muốn ErrNoLUT", err)
		}
	})

	t.Run("đổi tên", func(t *testing.T) {
		r, newUser := f(t)
		p := mk(newUser(), "Cũ", base)
		create(t, r, p)
		want := p
		want.Name, want.UpdatedAt = "Mới", base.Add(time.Minute)
		got, err := r.Rename(ctx, p.UserID, p.ID, "Mới", want.UpdatedAt)
		if err != nil || !same(got, want) {
			t.Errorf("Rename = %+v, %v; muốn %+v", got, err, want)
		}
		if list, _ := r.List(ctx, p.UserID); len(list) != 1 || !same(list[0], want) {
			t.Errorf("List sau đổi tên = %+v", list)
		}
	})

	t.Run("cách ly người dùng", func(t *testing.T) {
		r, newUser := f(t)
		p := mk(newUser(), "Riêng", base)
		other := newUser()
		create(t, r, p)

		if list, err := r.List(ctx, other); err != nil || len(list) != 0 {
			t.Errorf("người khác thấy %v, %v", list, err)
		}
		_, err := r.Rename(ctx, other, p.ID, "Cướp", base)
		wantNotFound(t, "Rename", err)
		wantNotFound(t, "Delete", r.Delete(ctx, other, p.ID, base))
		_, err = r.LUT(ctx, other, p.ID)
		wantNotFound(t, "LUT", err)
		_, err = r.LUTTag(ctx, other, p.ID)
		wantNotFound(t, "LUTTag", err)
		if ok, err := r.Owns(ctx, other, p.ID); ok || err != nil {
			t.Errorf("Owns người khác = %v, %v", ok, err)
		}
		// Thao tác bị từ chối không được để lại dấu vết.
		if list, _ := r.List(ctx, p.UserID); len(list) != 1 || !same(list[0], p) {
			t.Errorf("preset của chủ bị thay đổi: %+v", list)
		}
	})

	t.Run("xoá mềm", func(t *testing.T) {
		r, newUser := f(t)
		p := mk(newUser(), "Bỏ", base)
		create(t, r, p)
		if err := r.Delete(ctx, p.UserID, p.ID, base); err != nil {
			t.Fatal(err)
		}
		if list, _ := r.List(ctx, p.UserID); len(list) != 0 {
			t.Errorf("vẫn còn trong danh sách: %v", list)
		}
		wantNotFound(t, "Delete lần 2", r.Delete(ctx, p.UserID, p.ID, base))
		_, err := r.Rename(ctx, p.UserID, p.ID, "x", base)
		wantNotFound(t, "Rename", err)
		_, err = r.LUT(ctx, p.UserID, p.ID)
		wantNotFound(t, "LUT", err)
		_, err = r.LUTTag(ctx, p.UserID, p.ID)
		wantNotFound(t, "LUTTag", err)
		// Vẫn thuộc về chủ: ảnh cũ còn tham chiếu tới nó. Xem Repo.Owns.
		if ok, err := r.Owns(ctx, p.UserID, p.ID); !ok || err != nil {
			t.Errorf("Owns sau xoá = %v, %v; muốn true", ok, err)
		}
	})

	t.Run("id lạ hoặc sai định dạng", func(t *testing.T) {
		r, newUser := f(t)
		p := mk(newUser(), "X", base)
		create(t, r, p)
		upper := bytes.ToUpper([]byte(p.ID))
		for _, id := range []string{"", "warm", ids.New(), "{" + p.ID + "}", string(upper), "\x00"} {
			_, err := r.LUT(ctx, p.UserID, id)
			wantNotFound(t, "LUT "+id, err)
			_, err = r.LUTTag(ctx, p.UserID, id)
			wantNotFound(t, "LUTTag "+id, err)
			_, err = r.Rename(ctx, p.UserID, id, "x", base)
			wantNotFound(t, "Rename "+id, err)
			wantNotFound(t, "Delete "+id, r.Delete(ctx, p.UserID, id, base))
			if ok, err := r.Owns(ctx, p.UserID, id); ok || err != nil {
				t.Errorf("Owns(%q) = %v, %v", id, ok, err)
			}
		}
	})

	t.Run("giới hạn đúng cả khi tạo song song", func(t *testing.T) {
		r, newUser := f(t)
		u, other := newUser(), newUser()
		const limit, tries = 3, 12
		errs := make([]error, tries)
		var wg sync.WaitGroup
		for i := range tries {
			wg.Go(func() { errs[i] = r.Create(ctx, mk(u, "p", base), lut, limit) })
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
			} else if !errors.Is(err, preset.ErrLimit) {
				t.Errorf("lỗi lạ: %v", err)
			}
		}
		list, _ := r.List(ctx, u)
		if ok != limit || len(list) != limit {
			t.Fatalf("tạo được %d, lưu %d, muốn %d", ok, len(list), limit)
		}
		// Giới hạn tính theo từng người, và xoá thì lấy lại được chỗ.
		if err := r.Create(ctx, mk(other, "p", base), lut, limit); err != nil {
			t.Errorf("người khác bị ảnh hưởng: %v", err)
		}
		if err := r.Delete(ctx, u, list[0].ID, base); err != nil {
			t.Fatal(err)
		}
		if err := r.Create(ctx, mk(u, "p", base), lut, limit); err != nil {
			t.Errorf("sau khi xoá vẫn không tạo được: %v", err)
		}
	})
}
