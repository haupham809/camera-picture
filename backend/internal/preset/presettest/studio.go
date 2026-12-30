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

func mkStudio(owner, name string, at time.Time) preset.Preset {
	return preset.Preset{
		ID: ids.New(), UserID: owner, Scope: preset.ScopeStudio, Name: name,
		Version: 1, CreatedAt: at, UpdatedAt: at,
	}
}

func sameStudio(a, b preset.Preset) bool { return reflect.DeepEqual(a, b) }

// RunStudio là bộ test tuân thủ cho thư viện preset/LUT dùng chung của studio.
// Chạy cạnh Run trên cùng Factory để memory và Postgres không trôi khỏi nhau.
func RunStudio(t *testing.T, f Factory) {
	ctx := context.Background()
	lutA := preset.LUT{PNG: []byte{0x89, 0, 1, 2, 3, 4}, SHA256: "sha-a"}
	lutB := preset.LUT{PNG: []byte{0x89, 5, 6, 7, 8}, SHA256: "sha-b"}

	createStudio := func(t *testing.T, r preset.Repo, p preset.Preset, l preset.LUT, maxCount int, maxBytes int64) {
		t.Helper()
		if err := r.CreateStudio(ctx, p, l, maxCount, maxBytes); err != nil {
			t.Fatalf("CreateStudio: %v", err)
		}
	}
	wantNotFound := func(t *testing.T, op string, err error) {
		t.Helper()
		if !errors.Is(err, preset.ErrNotFound) {
			t.Errorf("%s trả %v, muốn ErrNotFound", op, err)
		}
	}
	createPersonal := func(t *testing.T, r preset.Repo, p preset.Preset) {
		t.Helper()
		if err := r.Create(ctx, p, preset.LUT{}, 100); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}

	t.Run("studio: tạo đọc sửa xoá mềm, không lẫn thư viện cá nhân", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		empty, err := r.ListStudio(ctx, u)
		if err != nil || empty == nil || len(empty) != 0 {
			t.Fatalf("ListStudio rỗng = %v, %v; muốn slice rỗng khác nil", empty, err)
		}
		late := mkStudio(u, "Sau", base.Add(time.Hour))
		early := mkStudio(u, "Da ấm", base)
		createStudio(t, r, late, lutB, 100, 1<<20)
		createStudio(t, r, early, lutA, 100, 1<<20)

		got, err := r.ListStudio(ctx, u)
		if err != nil || len(got) != 2 || !sameStudio(got[0], early) || !sameStudio(got[1], late) {
			t.Errorf("ListStudio = %+v, %v\nmuốn %+v, %+v", got, err, early, late)
		}
		if list, err := r.List(ctx, u); err != nil || len(list) != 0 {
			t.Errorf("preset studio lọt vào danh sách cá nhân: %+v, %v", list, err)
		}
		// LUT tra được qua cả đường studio lẫn đường dùng chung cho kết xuất.
		for name, l := range map[string]func() (preset.LUT, error){
			"LUTStudio": func() (preset.LUT, error) { return r.LUTStudio(ctx, u, early.ID) },
			"LUT":       func() (preset.LUT, error) { return r.LUT(ctx, u, early.ID) },
		} {
			gotLUT, err := l()
			if err != nil || !bytes.Equal(gotLUT.PNG, lutA.PNG) || gotLUT.SHA256 != lutA.SHA256 {
				t.Errorf("%s = %+v, %v", name, gotLUT, err)
			}
		}
		if tag, err := r.LUTStudioTag(ctx, u, early.ID); err != nil || tag != lutA.SHA256 {
			t.Errorf("LUTStudioTag = %q, %v", tag, err)
		}

		// Đổi tên không thay nội dung.
		renamed, err := r.UpdateStudio(ctx, u, early.ID, "Da ấm 2", preset.Preset{}, preset.LUT{}, false, 1<<20, base.Add(time.Minute))
		want := early
		want.Name, want.UpdatedAt = "Da ấm 2", base.Add(time.Minute)
		if err != nil || !sameStudio(renamed, want) {
			t.Errorf("UpdateStudio đổi tên = %+v, %v; muốn %+v", renamed, err, want)
		}
		// Thay nội dung bằng bộ chỉnh màu: LUT cũ mất, LUTStudio trả ErrNoLUT.
		repl := preset.Preset{Version: 1, Basic: map[string]float64{"exposure": 0.4}}
		updated, err := r.UpdateStudio(ctx, u, early.ID, "Đổi màu", repl, preset.LUT{}, true, 1<<20, base.Add(2*time.Minute))
		want2 := early
		want2.Name, want2.UpdatedAt = "Đổi màu", base.Add(2*time.Minute)
		want2.Basic = map[string]float64{"exposure": 0.4}
		if err != nil || !sameStudio(updated, want2) {
			t.Errorf("UpdateStudio thay màu = %+v, %v; muốn %+v", updated, err, want2)
		}
		if _, err := r.LUTStudio(ctx, u, early.ID); !errors.Is(err, preset.ErrNoLUT) {
			t.Errorf("LUTStudio sau thay màu = %v, muốn ErrNoLUT", err)
		}
		// Thay lại bằng LUT mới.
		replLUT := preset.Preset{Version: 1}
		updated, err = r.UpdateStudio(ctx, u, early.ID, "LUT mới", replLUT, lutB, true, 1<<20, base.Add(3*time.Minute))
		if err != nil || updated.Name != "LUT mới" || updated.IsLook() {
			t.Errorf("UpdateStudio thay LUT = %+v, %v", updated, err)
		}
		if l, err := r.LUTStudio(ctx, u, early.ID); err != nil || !bytes.Equal(l.PNG, lutB.PNG) {
			t.Errorf("LUTStudio sau thay LUT = %+v, %v", l, err)
		}

		// Đường cá nhân không được đụng preset studio.
		if _, err := r.Rename(ctx, u, early.ID, "Cướp", base); !errors.Is(err, preset.ErrNotFound) {
			t.Errorf("Rename cá nhân trên preset studio = %v, muốn ErrNotFound", err)
		}
		if err := r.Delete(ctx, u, early.ID, base); !errors.Is(err, preset.ErrNotFound) {
			t.Errorf("Delete cá nhân trên preset studio = %v, muốn ErrNotFound", err)
		}

		// Xoá mềm studio: khỏi danh sách, LUT mất, nhưng vẫn thuộc chủ cho ảnh cũ.
		if err := r.DeleteStudio(ctx, u, early.ID, base); err != nil {
			t.Fatal(err)
		}
		if list, _ := r.ListStudio(ctx, u); len(list) != 1 || !sameStudio(list[0], late) {
			t.Errorf("sau xoá mềm = %+v", list)
		}
		wantNotFound(t, "DeleteStudio lần 2", r.DeleteStudio(ctx, u, early.ID, base))
		_, err = r.LUTStudio(ctx, u, early.ID)
		wantNotFound(t, "LUTStudio sau xoá", err)
		_, err = r.LUT(ctx, u, early.ID)
		wantNotFound(t, "LUT sau xoá", err)
		if _, err := r.UpdateStudio(ctx, u, early.ID, "x", preset.Preset{}, preset.LUT{}, false, 1<<20, base); !errors.Is(err, preset.ErrNotFound) {
			t.Errorf("UpdateStudio sau xoá = %v, muốn ErrNotFound", err)
		}
		if ok, err := r.Owns(ctx, u, early.ID); !ok || err != nil {
			t.Errorf("Owns sau xoá = %v, %v; muốn true", ok, err)
		}
	})

	t.Run("studio: publish và unpublish idempotent", func(t *testing.T) {
		r, newUser := f(t)
		u, other := newUser(), newUser()
		p := mk(u, "Riêng", base)
		createPersonal(t, r, p)
		// LUT mặc định lấy từ helper create (lut trong Run) — ở đây preset Basic
		// không có LUT nên publish chỉ đổi scope.
		pub, err := r.Publish(ctx, u, p.ID, base.Add(time.Minute), 10, 1<<20)
		want := p
		want.Scope, want.UpdatedAt = preset.ScopeStudio, base.Add(time.Minute)
		if err != nil || !sameStudio(pub, want) {
			t.Errorf("Publish = %+v, %v; muốn %+v", pub, err, want)
		}
		if list, _ := r.List(ctx, u); len(list) != 0 {
			t.Errorf("preset đã đăng còn trong danh sách cá nhân: %+v", list)
		}
		if list, _ := r.ListStudio(ctx, u); len(list) != 1 || !sameStudio(list[0], want) {
			t.Errorf("ListStudio sau publish = %+v", list)
		}
		// Đăng lần nữa trả nguyên, không đổi updatedAt.
		again, err := r.Publish(ctx, u, p.ID, base.Add(2*time.Minute), 10, 1<<20)
		if err != nil || !sameStudio(again, want) {
			t.Errorf("Publish lần 2 = %+v, %v; muốn %+v", again, err, want)
		}
		// Người khác không đăng/ngừng chia sẻ được.
		_, err = r.Publish(ctx, other, p.ID, base, 10, 1<<20)
		wantNotFound(t, "Publish người khác", err)
		_, err = r.Unpublish(ctx, other, p.ID, base)
		wantNotFound(t, "Unpublish người khác", err)

		unpub, err := r.Unpublish(ctx, u, p.ID, base.Add(3*time.Minute))
		wantU := want
		wantU.Scope, wantU.UpdatedAt = preset.ScopePersonal, base.Add(3*time.Minute)
		if err != nil || !sameStudio(unpub, wantU) {
			t.Errorf("Unpublish = %+v, %v; muốn %+v", unpub, err, wantU)
		}
		if list, _ := r.ListStudio(ctx, u); len(list) != 0 {
			t.Errorf("preset đã ngừng chia sẻ còn trong thư viện studio: %+v", list)
		}
		if list, _ := r.List(ctx, u); len(list) != 1 || !sameStudio(list[0], wantU) {
			t.Errorf("List cá nhân sau unpublish = %+v", list)
		}
		again, err = r.Unpublish(ctx, u, p.ID, base.Add(4*time.Minute))
		if err != nil || !sameStudio(again, wantU) {
			t.Errorf("Unpublish lần 2 = %+v, %v; muốn %+v", again, err, wantU)
		}
		// Xoá mềm rồi thì không publish/unpublish được nữa.
		if err := r.Delete(ctx, u, p.ID, base.Add(5*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Publish(ctx, u, p.ID, base, 10, 1<<20); !errors.Is(err, preset.ErrNotFound) {
			t.Errorf("Publish preset đã xoá = %v, muốn ErrNotFound", err)
		}
		if _, err := r.Unpublish(ctx, u, p.ID, base); !errors.Is(err, preset.ErrNotFound) {
			t.Errorf("Unpublish preset đã xoá = %v, muốn ErrNotFound", err)
		}
	})

	t.Run("studio: giới hạn số lượng, dung lượng và đồng thời", func(t *testing.T) {
		r, newUser := f(t)
		u, other := newUser(), newUser()

		// Trần số preset: xoá một cái thì lấy lại chỗ.
		a := mkStudio(u, "A", base)
		b := mkStudio(u, "B", base.Add(time.Second))
		createStudio(t, r, a, preset.LUT{}, 2, 1<<20)
		createStudio(t, r, b, lutA, 2, 1<<20)
		if err := r.CreateStudio(ctx, mkStudio(u, "C", base.Add(2*time.Second)), preset.LUT{}, 2, 1<<20); !errors.Is(err, preset.ErrLimit) {
			t.Errorf("vượt trần số = %v, muốn ErrLimit", err)
		}
		// Publish cũng chịu trần số của thư viện studio.
		p := mk(u, "Riêng", base.Add(3*time.Second))
		createPersonal(t, r, p)
		if _, err := r.Publish(ctx, u, p.ID, base.Add(time.Minute), 2, 1<<20); !errors.Is(err, preset.ErrLimit) {
			t.Errorf("Publish khi studio đầy = %v, muốn ErrLimit", err)
		}
		if list, _ := r.List(ctx, u); len(list) != 1 || list[0].ID != p.ID {
			t.Errorf("Publish bị từ chối vẫn đổi dữ liệu: %+v", list)
		}
		// Người khác có trần riêng.
		if err := r.CreateStudio(ctx, mkStudio(other, "C", base), preset.LUT{}, 2, 1<<20); err != nil {
			t.Errorf("người khác bị ảnh hưởng: %v", err)
		}
		if err := r.DeleteStudio(ctx, u, a.ID, base.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Publish(ctx, u, p.ID, base.Add(time.Minute), 2, 1<<20); err != nil {
			t.Errorf("sau khi xoá vẫn không đăng được: %v", err)
		}

		// Trần dung lượng PNG LUT: 6 + 5 byte > 10.
		v, _ := newUser(), newUser()
		big := mkStudio(v, "Lớn", base)
		createStudio(t, r, big, lutA, 10, 10)
		if err := r.CreateStudio(ctx, mkStudio(v, "Vừa", base.Add(time.Second)), lutB, 10, 10); !errors.Is(err, preset.ErrLimit) {
			t.Errorf("vượt trần dung lượng = %v, muốn ErrLimit", err)
		}
		// Preset chỉnh màu không tốn dung lượng LUT.
		basic := mkStudio(v, "Màu", base.Add(2*time.Second))
		basic.Basic = map[string]float64{"tint": 0.1}
		createStudio(t, r, basic, preset.LUT{}, 10, 10)
		// Đổi sang LUT vượt trần bị từ chối; đổi sang LUT nhỏ hơn vừa thì được.
		if _, err := r.UpdateStudio(ctx, v, basic.ID, "Màu", preset.Preset{Version: 1}, lutB, true, 10, base); !errors.Is(err, preset.ErrLimit) {
			t.Errorf("UpdateStudio vượt dung lượng = %v, muốn ErrLimit", err)
		}
		// Xoá LUT lớn thì còn 0 byte, đặt LUT nhỏ vừa.
		if err := r.DeleteStudio(ctx, v, big.ID, base.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.UpdateStudio(ctx, v, basic.ID, "Màu", preset.Preset{Version: 1}, lutB, true, 10, base); err != nil {
			t.Errorf("UpdateStudio sau khi xoá preset lớn: %v", err)
		}
		// Publish một preset cá nhân có LUT lớn hơn trần cũng bị chặn.
		pl := mk(v, "Riêng LUT", base.Add(3*time.Second))
		if err := r.Create(ctx, pl, lutA, 100); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Publish(ctx, v, pl.ID, base, 10, 10); !errors.Is(err, preset.ErrLimit) {
			t.Errorf("Publish vượt dung lượng = %v, muốn ErrLimit", err)
		}

		// Đồng thời: không được lọt quá trần số.
		w := newUser()
		const max, tries = 3, 12
		errs := make([]error, tries)
		var wg sync.WaitGroup
		for i := range tries {
			wg.Go(func() {
				errs[i] = r.CreateStudio(ctx, mkStudio(w, "p", base), lutA, max, 1<<20)
			})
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
		list, _ := r.ListStudio(ctx, w)
		if ok != max || len(list) != max {
			t.Fatalf("tạo được %d, lưu %d, muốn %d", ok, len(list), max)
		}
	})

	t.Run("studio: cách ly theo chủ và id sai", func(t *testing.T) {
		r, newUser := f(t)
		u, other := newUser(), newUser()
		p := mkStudio(u, "Riêng studio", base)
		createStudio(t, r, p, lutA, 100, 1<<20)

		if list, err := r.ListStudio(ctx, other); err != nil || len(list) != 0 {
			t.Errorf("người khác thấy %+v, %v", list, err)
		}
		_, err := r.UpdateStudio(ctx, other, p.ID, "Cướp", preset.Preset{}, preset.LUT{}, false, 1<<20, base)
		wantNotFound(t, "UpdateStudio", err)
		wantNotFound(t, "DeleteStudio", r.DeleteStudio(ctx, other, p.ID, base))
		_, err = r.LUTStudio(ctx, other, p.ID)
		wantNotFound(t, "LUTStudio", err)
		_, err = r.LUTStudioTag(ctx, other, p.ID)
		wantNotFound(t, "LUTStudioTag", err)
		if ok, err := r.Owns(ctx, other, p.ID); ok || err != nil {
			t.Errorf("Owns người khác = %v, %v", ok, err)
		}
		// id sai định dạng là không tìm thấy, không phải lỗi hệ thống.
		upper := bytes.ToUpper([]byte(p.ID))
		for _, id := range []string{"", "warm", ids.New(), "{" + p.ID + "}", string(upper)} {
			if _, err := r.UpdateStudio(ctx, u, id, "x", preset.Preset{}, preset.LUT{}, false, 1<<20, base); !errors.Is(err, preset.ErrNotFound) {
				t.Errorf("UpdateStudio(%q) = %v", id, err)
			}
			wantNotFound(t, "DeleteStudio "+id, r.DeleteStudio(ctx, u, id, base))
			_, err = r.LUTStudio(ctx, u, id)
			wantNotFound(t, "LUTStudio "+id, err)
			_, err = r.Publish(ctx, u, id, base, 10, 1<<20)
			wantNotFound(t, "Publish "+id, err)
			_, err = r.Unpublish(ctx, u, id, base)
			wantNotFound(t, "Unpublish "+id, err)
		}
	})
}
