package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/protocol"
)

// TestEditTagsRoundTrip: thẻ đi cùng PUT edit, quay về trong phản hồi, trong
// /changes (để máy khác đồng bộ), trong lịch sử, và được khôi phục cùng trạng thái.
func TestEditTagsRoundTrip(t *testing.T) {
	c := newAuthed(t)
	sid := mkSession(t, c)
	img := mkImage(t, c, sid, "c1")

	// Đầu vào chưa chuẩn: hoa/thường, khoảng trắng thừa, trùng, thứ tự ngược.
	first := mkEdit(t, c, img, protocol.PutEditRequest{
		Rating: 3, Tags: []string{"  Cưới ", "CHỌN", "cưới"}, DeviceID: "iphone",
	})
	want := []string{"chọn", "cưới"}
	if len(first.Tags) != len(want) || first.Tags[0] != want[0] || first.Tags[1] != want[1] {
		t.Fatalf("PUT edit trả tags = %v, muốn %v", first.Tags, want)
	}

	// /changes mang theo thẻ.
	delta := decodeInto[protocol.ChangesResponse](t,
		c.do(t, "GET", "/v1/sessions/"+sid+"/changes?since=0", nil))
	found := false
	for _, e := range delta.Edits {
		if e.ImageID == img && e.Revision == first.Revision {
			found = true
			if len(e.Tags) != 2 || e.Tags[0] != "chọn" || e.Tags[1] != "cưới" {
				t.Errorf("changes tags = %v, muốn %v", e.Tags, want)
			}
		}
	}
	if !found {
		t.Fatalf("không thấy edit trong /changes: %+v", delta.Edits)
	}

	// Lịch sử có phiên bản kèm thẻ.
	entries := listHistory(t, c, img, "")
	if len(entries) != 1 || len(entries[0].Tags) != 2 || entries[0].Tags[0] != "chọn" {
		t.Fatalf("lịch sử thiếu thẻ: %+v", entries)
	}

	// Đổi trạng thái không kèm tags (client gửi trọn bản ghi, bỏ trống = xoá thẻ).
	cleared := mkEdit(t, c, img, protocol.PutEditRequest{Rating: 4, DeviceID: "ipad"})
	if len(cleared.Tags) != 0 {
		t.Errorf("bỏ tags vẫn còn thẻ: %v", cleared.Tags)
	}
	raw := c.do(t, "PUT", "/v1/images/"+img+"/edit", protocol.PutEditRequest{Rating: 4, DeviceID: "ipad"})
	if strings.Contains(raw.Body.String(), `"tags"`) {
		t.Errorf("thẻ rỗng vẫn xuất hiện trong JSON: %s", raw.Body.String())
	}

	// Khôi phục bản có thẻ: thẻ quay lại, có revision mới, vào /changes và lịch sử.
	before := decodeInto[protocol.ChangesResponse](t,
		c.do(t, "GET", "/v1/sessions/"+sid+"/changes?since=0", nil))
	rec := c.do(t, "POST", "/v1/images/"+img+"/edits/"+entries[0].ID+"/restore", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body.String())
	}
	restored := decodeInto[protocol.EditRecord](t, rec)
	if restored.Revision <= cleared.Revision || restored.Rating != 3 {
		t.Errorf("restore sai trạng thái: %+v", restored)
	}
	if len(restored.Tags) != 2 || restored.Tags[0] != "chọn" || restored.Tags[1] != "cưới" {
		t.Errorf("restore làm mất thẻ: %v", restored.Tags)
	}
	after := decodeInto[protocol.ChangesResponse](t,
		c.do(t, "GET", "/v1/sessions/"+sid+"/changes?since="+strconv.FormatInt(before.Revision, 10), nil))
	seen := false
	for _, e := range after.Edits {
		if e.Revision == restored.Revision && len(e.Tags) == 2 {
			seen = true
		}
	}
	if !seen {
		t.Errorf("bản khôi phục kèm thẻ không tới được qua /changes: %+v", after.Edits)
	}
	entries = listHistory(t, c, img, "")
	if len(entries) != 3 || len(entries[0].Tags) != 2 || len(entries[1].Tags) != 0 {
		t.Errorf("lịch sử sau khôi phục sai: %+v", entries)
	}

	// Gửi lại y hệt (kèm thẻ): revision mới, không thêm phiên bản trùng.
	replay := mkEdit(t, c, img, protocol.PutEditRequest{
		Rating: 3, Tags: []string{"cưới", "chọn"}, DeviceID: "ipad",
	})
	if replay.Revision <= restored.Revision {
		t.Errorf("revision không tăng: %d -> %d", restored.Revision, replay.Revision)
	}
	if got := listHistory(t, c, img, ""); len(got) != 3 {
		t.Errorf("gửi lại cùng thẻ tạo thêm phiên bản: %d", len(got))
	}
}

// TestEditTagsInvalidInput: thẻ sai là lỗi của client — 400 invalid_input kèm câu
// giải thích — và không được làm đổi trạng thái đang có.
func TestEditTagsInvalidInput(t *testing.T) {
	c := newAuthed(t)
	sid := mkSession(t, c)
	img := mkImage(t, c, sid, "c1")

	base := mkEdit(t, c, img, protocol.PutEditRequest{Rating: 2, Tags: []string{"cưới"}})

	long := strings.Repeat("a", 33)
	tooMany := make([]string, 17)
	for i := range tooMany {
		tooMany[i] = "thẻ" + string(rune('a'+i))
	}
	cases := []struct {
		name string
		tags []string
	}{
		{"thẻ rỗng", []string{""}},
		{"chỉ khoảng trắng", []string{"   "}},
		{"quá 32 rune", []string{long}},
		{"ký tự không hợp lệ", []string{"cưới/ảnh"}},
		{"dấu câu", []string{"ảnh!"}},
		{"ký tự điều khiển", []string{"a\tb"}},
		{"xuống dòng", []string{"a\nb"}},
		{"NUL", []string{"a\x00b"}},
		{"quá 16 thẻ", tooMany},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := c.do(t, "PUT", "/v1/images/"+img+"/edit", protocol.PutEditRequest{
				Rating: 5, Tags: tc.tags,
			})
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("code = %d, muốn 400 (body=%s)", rec.Code, rec.Body.String())
			}
			errResp := decodeInto[protocol.ErrorResponse](t, rec)
			if errResp.Code != protocol.ErrCodeInvalidInput {
				t.Errorf("mã lỗi = %q, muốn %q", errResp.Code, protocol.ErrCodeInvalidInput)
			}
			if errResp.Message == "" {
				t.Error("lỗi không có thông báo")
			}
		})
	}

	// Trạng thái cũ còn nguyên: không có lần thử nào ghi dở.
	rec := c.do(t, "GET", "/v1/images/"+img+"/edits", nil)
	entries := decodeInto[protocol.EditHistoryResponse](t, rec).Entries
	if len(entries) != 1 || entries[0].Revision != base.Revision || entries[0].Rating != 2 ||
		len(entries[0].Tags) != 1 || entries[0].Tags[0] != "cưới" {
		t.Errorf("dữ liệu bị đổi dù request lỗi: %+v", entries)
	}
}
