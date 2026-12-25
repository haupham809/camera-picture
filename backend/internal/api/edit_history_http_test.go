package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func mkEdit(t *testing.T, c *testClient, imgID string, req protocol.PutEditRequest) protocol.EditRecord {
	t.Helper()
	rec := c.do(t, "PUT", "/v1/images/"+imgID+"/edit", req)
	if rec.Code != http.StatusOK {
		t.Fatalf("putEdit: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.EditRecord](t, rec)
}

func listHistory(t *testing.T, c *testClient, imgID, query string) []protocol.EditHistoryEntry {
	t.Helper()
	rec := c.do(t, "GET", "/v1/images/"+imgID+"/edits"+query, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("editHistory: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.EditHistoryResponse](t, rec).Entries
}

func TestEditHistoryAndRestore(t *testing.T) {
	c := newAuthed(t)
	sid := mkSession(t, c)
	img := mkImage(t, c, sid, "c1")

	// Chưa chỉnh thì trả mảng rỗng, không phải null.
	rec := c.do(t, "GET", "/v1/images/"+img+"/edits", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"entries":[]`) {
		t.Fatalf("lịch sử rỗng: %d %s", rec.Code, rec.Body.String())
	}

	e1 := mkEdit(t, c, img, protocol.PutEditRequest{
		Rating: 3, Flagged: true, Overrides: map[string]any{"exposure": 0.5}, DeviceID: "iphone",
	})
	e2 := mkEdit(t, c, img, protocol.PutEditRequest{Rating: 5, DeviceID: "ipad"})

	rec = c.do(t, "GET", "/v1/images/"+img+"/edits", nil)
	if !strings.Contains(rec.Body.String(), `"recordedAt"`) {
		t.Errorf("thiếu recordedAt trong phản hồi: %s", rec.Body.String())
	}
	entries := decodeInto[protocol.EditHistoryResponse](t, rec).Entries
	if len(entries) != 2 {
		t.Fatalf("có %d phiên bản, muốn 2: %+v", len(entries), entries)
	}
	if entries[0].Revision != e2.Revision || entries[0].Rating != 5 || entries[0].ID == "" || entries[0].RecordedAt.IsZero() {
		t.Errorf("phiên bản mới nhất sai: %+v", entries[0])
	}
	if entries[1].Revision != e1.Revision || entries[1].Rating != 3 || !entries[1].Flagged ||
		entries[1].Overrides["exposure"] != 0.5 || entries[1].UpdatedByDevice != "iphone" {
		t.Errorf("phiên bản cũ hơn sai: %+v", entries[1])
	}
	firstEntryID := entries[1].ID

	// limit cắt bớt, vẫn mới nhất trước.
	if list := listHistory(t, c, img, "?limit=1"); len(list) != 1 || list[0].Revision != e2.Revision {
		t.Errorf("limit=1: %+v", list)
	}
	if rec := c.do(t, "GET", "/v1/images/"+img+"/edits?limit=abc", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("limit không phải số: code = %d, muốn 400", rec.Code)
	}

	// Khôi phục phiên bản đầu: thành revision mới, đi vào /changes, và tự nó là một
	// phiên bản lịch sử.
	before := decodeInto[protocol.ChangesResponse](t, c.do(t, "GET", "/v1/sessions/"+sid+"/changes?since=0", nil))
	rec = c.do(t, "POST", "/v1/images/"+img+"/edits/"+entries[1].ID+"/restore", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	restored := decodeInto[protocol.EditRecord](t, rec)
	if restored.Revision <= e2.Revision {
		t.Errorf("khôi phục dùng revision %d, phải lớn hơn %d", restored.Revision, e2.Revision)
	}
	if restored.ImageID != img || restored.Rating != 3 || !restored.Flagged || restored.Overrides["exposure"] != 0.5 {
		t.Errorf("trạng thái khôi phục sai: %+v", restored)
	}

	delta := decodeInto[protocol.ChangesResponse](t,
		c.do(t, "GET", "/v1/sessions/"+sid+"/changes?since="+strconv.FormatInt(before.Revision, 10), nil))
	found := false
	for _, e := range delta.Edits {
		if e.ImageID == img && e.Revision == restored.Revision && e.Rating == 3 {
			found = true
		}
	}
	if !found {
		t.Errorf("khôi phục không tới được client qua changes: %+v", delta.Edits)
	}

	entries = listHistory(t, c, img, "")
	if len(entries) != 3 {
		t.Fatalf("sau khôi phục có %d phiên bản, muốn 3", len(entries))
	}
	if entries[0].Revision != restored.Revision || entries[0].Rating != 3 || entries[0].ID == entries[1].ID {
		t.Errorf("phiên bản khôi phục không đứng đầu lịch sử: %+v", entries)
	}
	if entries[2].ID != firstEntryID || entries[2].Revision != e1.Revision {
		t.Errorf("bản ghi cũ bị thay đổi: %+v", entries[2])
	}

	// Khôi phục đúng trạng thái đang có: vẫn nhận revision mới nhưng không đẻ thêm
	// phiên bản trùng.
	again := decodeInto[protocol.EditRecord](t,
		c.do(t, "POST", "/v1/images/"+img+"/edits/"+entries[0].ID+"/restore", nil))
	if again.Revision <= restored.Revision {
		t.Errorf("restore lặp không tăng revision: %d -> %d", restored.Revision, again.Revision)
	}
	if got := listHistory(t, c, img, ""); len(got) != 3 {
		t.Errorf("khôi phục trạng thái y hệt tạo thêm phiên bản: %d", len(got))
	}

	// Kéo delta cho restore lặp: vẫn thấy nó.
	delta = decodeInto[protocol.ChangesResponse](t,
		c.do(t, "GET", "/v1/sessions/"+sid+"/changes?since="+strconv.FormatInt(restored.Revision, 10), nil))
	if len(delta.Edits) != 1 || delta.Edits[0].Revision != again.Revision {
		t.Errorf("restore lặp không có trong delta: %+v", delta.Edits)
	}
}

func TestEditHistoryNotFoundAndIsolation(t *testing.T) {
	h := newTestServer()
	victim := signUpAs(t, h, "nan-nhan@example.com")
	attacker := signUpAs(t, h, "ke-tan-cong@example.com")
	sid := mkSession(t, victim)
	img := mkImage(t, victim, sid, "c1")
	mkEdit(t, victim, img, protocol.PutEditRequest{Rating: 4})
	entry := listHistory(t, victim, img, "")

	other := mkImage(t, victim, sid, "c2")
	mkEdit(t, victim, other, protocol.PutEditRequest{Rating: 1})
	otherEntry := listHistory(t, victim, other, "")

	cases := []struct {
		name, method, path string
	}{
		{"ảnh không tồn tại", "GET", "/v1/images/khong-co/edits"},
		{"ảnh không tồn tại khi khôi phục", "POST", "/v1/images/khong-co/edits/bat-ky/restore"},
		{"phiên bản không tồn tại", "POST", "/v1/images/" + img + "/edits/khong-co/restore"},
		{"phiên bản của ảnh khác", "POST", "/v1/images/" + img + "/edits/" + otherEntry[0].ID + "/restore"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := victim.do(t, tc.method, tc.path, nil)
			if rec.Code != http.StatusNotFound {
				t.Errorf("code = %d, muốn 404 (body=%s)", rec.Code, rec.Body.String())
			}
		})
	}

	// Người khác: 404 và cùng thân phản hồi với id không tồn tại.
	foreign := attacker.do(t, "GET", "/v1/images/"+img+"/edits", nil)
	missing := attacker.do(t, "GET", "/v1/images/khong-co/edits", nil)
	if foreign.Code != http.StatusNotFound || missing.Code != http.StatusNotFound ||
		foreign.Body.String() != missing.Body.String() {
		t.Errorf("phân biệt được ảnh người khác với ảnh không tồn tại:\n  người khác: %d %s\n  không có: %d %s",
			foreign.Code, foreign.Body.String(), missing.Code, missing.Body.String())
	}
	rec := attacker.do(t, "POST", "/v1/images/"+img+"/edits/"+entry[0].ID+"/restore", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("khôi phục ảnh người khác: code = %d, muốn 404", rec.Code)
	}
	// Dữ liệu của nạn nhân còn nguyên.
	if got := listHistory(t, victim, img, ""); len(got) != 1 || got[0].ID != entry[0].ID {
		t.Errorf("lịch sử nạn nhân bị can thiệp: %+v", got)
	}
}

type denyOwnsRepo struct {
	preset.Repo
	deny bool
}

func (r *denyOwnsRepo) Owns(ctx context.Context, userID, id string) (bool, error) {
	if r.deny {
		return false, nil
	}
	return r.Repo.Owns(ctx, userID, id)
}

func TestRestorePresetChecks(t *testing.T) {
	repo := &denyOwnsRepo{Repo: preset.NewMemRepo()}
	c := signUpAs(t, newPresetServer(repo), "chu-preset@example.com")
	sid := mkSession(t, c)
	img := mkImage(t, c, sid, "c1")
	presetID := seedPreset(t, repo, c)

	withPreset := mkEdit(t, c, img, protocol.PutEditRequest{
		PresetID: presetID, Rating: 4, Overrides: map[string]any{"amount": 0.5},
	})
	mkEdit(t, c, img, protocol.PutEditRequest{Rating: 1})
	entry := listHistory(t, c, img, "")

	// Xoá mềm preset rồi khôi phục bản có preset: vẫn được, mất màu cũ vì dọn preset
	// là không đúng.
	if err := repo.Repo.Delete(context.Background(), userID(t, c), presetID, time.Now()); err != nil {
		t.Fatalf("xoá mềm preset: %v", err)
	}
	rec := c.do(t, "POST", "/v1/images/"+img+"/edits/"+entry[1].ID+"/restore", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("khôi phục bản có preset đã xoá mềm: %d %s", rec.Code, rec.Body.String())
	}
	restored := decodeInto[protocol.EditRecord](t, rec)
	if restored.PresetID != presetID || restored.PresetID != withPreset.PresetID ||
		restored.Rating != 4 || restored.Overrides["amount"] != 0.5 {
		t.Errorf("khôi phục mất preset: %+v", restored)
	}

	// Đổi sang trạng thái khác rồi mới thử khôi phục bản có preset khi không còn sở
	// hữu preset: phải là 400 invalid_input như putEdit, và trạng thái không đổi.
	current := mkEdit(t, c, img, protocol.PutEditRequest{Rating: 2})
	repo.deny = true
	rec = c.do(t, "POST", "/v1/images/"+img+"/edits/"+entry[1].ID+"/restore", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("preset không sở hữu: code = %d, muốn 400 (body=%s)", rec.Code, rec.Body.String())
	}
	if errResp := decodeInto[protocol.ErrorResponse](t, rec); errResp.Code != protocol.ErrCodeInvalidInput {
		t.Errorf("mã lỗi = %q, muốn %q", errResp.Code, protocol.ErrCodeInvalidInput)
	}
	if got := listHistory(t, c, img, ""); len(got) != 4 || got[0].Revision != current.Revision || got[0].Rating != 2 {
		t.Errorf("lần khôi phục bị từ chối vẫn đổi trạng thái: %+v", got)
	}
}

type failingHistoryStore struct {
	store.Store
	historyErr error
	entryErr   error
}

func (f failingHistoryStore) EditHistory(ctx context.Context, imageID string, limit int) ([]protocol.EditHistoryEntry, error) {
	if f.historyErr != nil {
		return nil, f.historyErr
	}
	return f.Store.EditHistory(ctx, imageID, limit)
}

func (f failingHistoryStore) GetEditHistoryEntry(ctx context.Context, imageID, entryID string) (protocol.EditHistoryEntry, error) {
	if f.entryErr != nil {
		return protocol.EditHistoryEntry{}, f.entryErr
	}
	return f.Store.GetEditHistoryEntry(ctx, imageID, entryID)
}

func TestEditHistoryStoreErrors(t *testing.T) {
	base := memory.New(ids.New, time.Now)
	fake := failingHistoryStore{Store: base, historyErr: store.ErrInvalidInput, entryErr: errors.New("bảng lịch sử hỏng")}
	authSvc := auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{}, time.Now)
	h := New(fake, authSvc, StorageDeps{}, slog.New(slog.NewTextHandler(io.Discard, nil))).Routes()
	c := signUpAs(t, h, "loi-lich-su@example.com")
	sid := mkSession(t, c)
	img := mkImage(t, c, sid, "c1")

	rec := c.do(t, "GET", "/v1/images/"+img+"/edits", nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("ErrInvalidInput: code = %d, muốn 400", rec.Code)
	}
	rec = c.do(t, "POST", "/v1/images/"+img+"/edits/id-001/restore", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("lỗi nội bộ: code = %d, muốn 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "bảng lịch sử hỏng") {
		t.Errorf("lộ chi tiết lỗi store: %s", rec.Body.String())
	}
}
