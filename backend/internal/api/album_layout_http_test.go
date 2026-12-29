package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/albumlayout"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store/memory"
)

type albumEnv struct {
	h       http.Handler
	srv     *Server
	objs    *recipeObjects
	repo    *albumlayout.MemRepo
	st      *memory.Store
	advance func(d time.Duration)
}

func newAlbumEnv(t *testing.T) *albumEnv {
	t.Helper()
	var mu sync.Mutex
	offset := time.Duration(0)
	st := memory.New(ids.New, func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Add(offset)
	})
	objs := &recipeObjects{data: map[string][]byte{}}
	authSvc := auth.NewService(memrepo.New(time.Now), nil, time.Now)
	srv := New(st, authSvc, StorageDeps{Registry: storage.NewRegistry(objs)}, slog.New(slog.DiscardHandler))
	repo := albumlayout.NewMemRepo(time.Now)
	w := srv.SetAlbumLayout(repo, objs)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("worker album layout không dừng")
		}
	})
	return &albumEnv{
		h: srv.Routes(), srv: srv, objs: objs, repo: repo, st: st,
		advance: func(d time.Duration) {
			mu.Lock()
			offset += d
			mu.Unlock()
		},
	}
}

func albumJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	im := image.NewGray(image.Rect(0, 0, w, h))
	for i := range im.Pix {
		im.Pix[i] = uint8((i * 7) % 256)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func albumUploadPreview(t *testing.T, c *testClient, env *albumEnv, imageID string, data []byte, w, h int) {
	t.Helper()
	rec := c.do(t, "POST", "/v1/images/"+imageID+"/assets/upload-url",
		protocol.UploadURLRequest{Tier: protocol.TierPreview, ByteSize: int64(len(data))})
	if rec.Code != 200 {
		t.Fatalf("upload-url: %d %s", rec.Code, rec.Body.String())
	}
	ticket := decodeInto[protocol.AssetURLResponse](t, rec)
	env.objs.mu.Lock()
	env.objs.data[ticket.StorageKey] = data
	env.objs.mu.Unlock()
	rec = c.do(t, "POST", "/v1/images/"+imageID+"/assets/confirm", protocol.ConfirmAssetRequest{
		Tier: protocol.TierPreview, StorageKey: ticket.StorageKey,
		ByteSize: int64(len(data)), Width: w, Height: h,
	})
	if rec.Code != 204 {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
}

func inviteStudio(t *testing.T, inviter, invitee *testClient, role string) {
	t.Helper()
	rec := inviter.do(t, "POST", "/v1/studio/invites", map[string]any{"role": role, "maxUses": 1})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo lời mời: %d %s", rec.Code, rec.Body.String())
	}
	token := decodeInto[struct {
		Token string `json:"token"`
	}](t, rec).Token
	rec = invitee.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": token})
	if rec.Code != http.StatusOK {
		t.Fatalf("nhận lời mời: %d %s", rec.Code, rec.Body.String())
	}
}

var pdfLenRe = regexp.MustCompile(`/Length (\d+)`)

// pdfEmbeddedJPEG lấy mọi stream DCTDecode trong PDF để test giải mã thật.
func pdfEmbeddedJPEG(t *testing.T, pdf []byte) [][]byte {
	t.Helper()
	var out [][]byte
	rest := pdf
	for {
		i := bytes.Index(rest, []byte("/DCTDecode"))
		if i < 0 {
			break
		}
		rest = rest[i:]
		// /Length nằm trong cùng dict, sau /Filter /DCTDecode.
		si := bytes.Index(rest, []byte("stream\n"))
		if si < 0 {
			t.Fatal("DCTDecode thiếu stream")
		}
		// Length nằm trong cùng dict (trước stream).
		matches := pdfLenRe.FindAllSubmatch(rest[:si], -1)
		if len(matches) == 0 {
			t.Fatal("DCTDecode thiếu Length")
		}
		n, _ := strconv.Atoi(string(matches[len(matches)-1][1]))
		start := si + len("stream\n")
		if start+n > len(rest) {
			t.Fatalf("stream JPEG vượt file: %d", n)
		}
		out = append(out, rest[start:start+n])
		rest = rest[start+n:]
	}
	return out
}

func pdfPageCount(pdf []byte) int {
	return bytes.Count(pdf, []byte("/Type /Page "))
}

func pdfContainsText(pdf []byte, text string) bool {
	return bytes.Contains(pdf, []byte("("+text)) || bytes.Contains(pdf, []byte(text))
}

func TestAlbumLayoutEndToEnd(t *testing.T) {
	env := newAlbumEnv(t)
	owner := signUpAs(t, env.h, "chu-album@example.com")
	other := signUpAs(t, env.h, "nguoi-ngoai@example.com")
	if rec := owner.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "managed"}); rec.Code != 200 {
		t.Fatalf("chọn managed: %d %s", rec.Code, rec.Body.String())
	}
	sess := mkSession(t, owner)
	t0 := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	rec := owner.do(t, "POST", "/v1/sessions/"+sess+"/images/batch", protocol.BatchImagesRequest{Images: []protocol.ImageInput{
		{ClientID: "a", Filename: "a.jpg", Format: protocol.FormatJPEG, CapturedAt: t0},
		{ClientID: "b", Filename: "b.jpg", Format: protocol.FormatJPEG, CapturedAt: t0.Add(time.Second)},
		{ClientID: "c", Filename: "c.jpg", Format: protocol.FormatJPEG, CapturedAt: t0.Add(2 * time.Second)},
		{ClientID: "d", Filename: "d.jpg", Format: protocol.FormatJPEG, CapturedAt: t0.Add(3 * time.Second)},
		{ClientID: "e", Filename: "e.jpg", Format: protocol.FormatJPEG, CapturedAt: t0.Add(4 * time.Second)},
	}})
	if rec.Code != 200 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	made := decodeInto[protocol.BatchImagesResponse](t, rec)
	id := func(k string) string { return made.IDs[k] }

	// Ảnh đủ lớn để kiểm DPI thật (khung bìa 184mm ở 100dpi cần 725px; ảnh a cắt
	// vuông còn 800px); c và d không có preview (c thiếu, d bị loại).
	albumUploadPreview(t, owner, env, id("a"), albumJPEG(t, 1200, 800), 1200, 800)
	albumUploadPreview(t, owner, env, id("b"), albumJPEG(t, 800, 1200), 800, 1200)
	albumUploadPreview(t, owner, env, id("e"), albumJPEG(t, 900, 900), 900, 900)
	for imageID, body := range map[string]protocol.PutEditRequest{
		id("d"): {Rejected: true},
		id("b"): {Rating: 4},
		id("e"): {Rating: 5, Flagged: true},
	} {
		if rec := owner.do(t, "PUT", "/v1/images/"+imageID+"/edit", body); rec.Code != 200 {
			t.Fatalf("edit: %d %s", rec.Code, rec.Body.String())
		}
	}

	// --- xem trước: tóm tắt, ảnh thiếu, cảnh báo crop, tất định ---
	rec = owner.do(t, "POST", "/v1/sessions/"+sess+"/album-layout/preview", nil)
	if rec.Code != 200 {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	var sum albumlayout.Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.PhotoCount != 4 || sum.Excluded != 1 || sum.PageCount == 0 || sum.Size != "20x20" {
		t.Fatalf("tóm tắt sai: %+v", sum)
	}
	if len(sum.Missing) != 1 || sum.Missing[0].ImageID != id("c") || sum.Missing[0].Code != albumlayout.MissingNoSource {
		t.Errorf("missing = %+v", sum.Missing)
	}
	if again := owner.do(t, "POST", "/v1/sessions/"+sess+"/album-layout/preview", nil); again.Body.String() != rec.Body.String() {
		t.Error("preview không tất định")
	}

	// Bộ lọc sao/cờ.
	rec = owner.do(t, "POST", "/v1/sessions/"+sess+"/album-layout/preview", map[string]any{"minRating": 4})
	var byRating albumlayout.Summary
	_ = json.Unmarshal(rec.Body.Bytes(), &byRating)
	if byRating.PhotoCount != 2 || byRating.Excluded != 3 {
		t.Errorf("lọc sao: %+v", byRating)
	}
	rec = owner.do(t, "POST", "/v1/sessions/"+sess+"/album-layout/preview", map[string]any{"flaggedOnly": true})
	var byFlag albumlayout.Summary
	_ = json.Unmarshal(rec.Body.Bytes(), &byFlag)
	if byFlag.PhotoCount != 1 || byFlag.Excluded != 4 {
		t.Errorf("lọc cờ: %+v", byFlag)
	}

	// Tham số sai.
	for name, body := range map[string]any{
		"size lạ":         map[string]any{"size": "50x50"},
		"perPage":         map[string]any{"perPage": 9},
		"margin":          map[string]any{"marginMm": 99},
		"order":           map[string]any{"order": "x"},
		"coverImageId lạ": map[string]any{"cover": true, "coverImageId": "khong-co"},
		"imageIds lạ":     map[string]any{"imageIds": []string{ids.New()}},
		"trường lạ":       `{"khac":1}`,
	} {
		rec := owner.do(t, "POST", "/v1/sessions/"+sess+"/album-layout/preview", body)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_input") {
			t.Errorf("%s: %d %s, muốn 400 invalid_input", name, rec.Code, rec.Body.String())
		}
	}

	// Buổi chụp chỉ có ảnh bị loại → preview rỗng, tạo 409.
	emptySess := mkSession(t, owner)
	rec = owner.do(t, "POST", "/v1/sessions/"+emptySess+"/images/batch", protocol.BatchImagesRequest{Images: []protocol.ImageInput{
		{ClientID: "x", Filename: "x.jpg", Format: protocol.FormatJPEG, CapturedAt: t0},
	}})
	onlyID := decodeInto[protocol.BatchImagesResponse](t, rec).IDs["x"]
	if rec := owner.do(t, "PUT", "/v1/images/"+onlyID+"/edit", protocol.PutEditRequest{Rejected: true}); rec.Code != 200 {
		t.Fatalf("reject: %d", rec.Code)
	}
	if rec := owner.do(t, "POST", "/v1/sessions/"+emptySess+"/album-layout/preview", nil); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"photoCount":0`) {
		t.Errorf("preview rỗng: %d %s", rec.Code, rec.Body.String())
	}
	if rec := owner.do(t, "POST", "/v1/sessions/"+emptySess+"/album-layout", nil); rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "conflict") {
		t.Errorf("tạo rỗng: %d %s", rec.Code, rec.Body.String())
	}

	// --- tạo việc thật: 20x20, bìa, 2 ảnh/trang, 100 dpi để kiểm ảnh nhúng ---
	rec = owner.do(t, "POST", "/v1/sessions/"+sess+"/album-layout", map[string]any{
		"cover": true, "perPage": 2, "dpi": 100,
	})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("tạo album: %d %s", rec.Code, rec.Body.String())
	}
	var madeJob struct {
		albumlayout.Summary
		JobID  string             `json:"jobId"`
		Status albumlayout.Status `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &madeJob); err != nil {
		t.Fatal(err)
	}
	if madeJob.JobID == "" || madeJob.Status != albumlayout.StatusQueued || madeJob.PhotoCount != 4 ||
		madeJob.PageCount != 3 || madeJob.PhysicalPages != 3 || madeJob.PerPage != 2 {
		t.Fatalf("phản hồi tạo việc sai: %+v", madeJob)
	}
	sawCoverWarning := false
	for _, w := range madeJob.Warnings {
		if w.ImageID == id("a") && w.Page == 1 && w.CropPercent >= 30 {
			sawCoverWarning = true
		}
	}
	if !sawCoverWarning {
		t.Errorf("thiếu cảnh báo crop ảnh bìa: %+v", madeJob.Warnings)
	}

	// Theo dõi tới lúc xong qua route riêng của tính năng.
	deadline := time.Now().Add(60 * time.Second)
	var jobStatus struct {
		ID     string             `json:"id"`
		Kind   string             `json:"kind"`
		Status albumlayout.Status `json:"status"`
		Error  string             `json:"error"`
		Result json.RawMessage    `json:"result"`
	}
	for {
		rec := owner.do(t, "GET", "/v1/album-layouts/"+madeJob.JobID, nil)
		if rec.Code != 200 {
			t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &jobStatus)
		if jobStatus.Status == albumlayout.StatusDone || jobStatus.Status == albumlayout.StatusFailed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("việc chưa xong: %+v", jobStatus)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if jobStatus.Status != albumlayout.StatusDone || jobStatus.Kind != albumlayout.Kind {
		t.Fatalf("việc hỏng: %+v", jobStatus)
	}
	var res albumlayout.Result
	if err := json.Unmarshal(jobStatus.Result, &res); err != nil {
		t.Fatalf("result: %v", err)
	}
	if res.PageCount != 3 || res.PhysicalPages != 3 || res.StorageKey == "" || res.ByteSize == 0 {
		t.Fatalf("kết quả sai: %+v", res)
	}
	if len(res.Missing) != 1 || res.Missing[0].ImageID != id("c") {
		t.Errorf("result missing = %+v", res.Missing)
	}

	// Tải PDF: magic, trang, ảnh nhúng giải mã được, dpi khung bìa ≈ 100.
	rec = owner.do(t, "GET", "/v1/album-layouts/"+madeJob.JobID+"/pdf", nil)
	if rec.Code != 200 {
		t.Fatalf("tải PDF: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/pdf" ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), ".pdf\"") ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("header PDF sai: %v", rec.Header())
	}
	pdf := rec.Body.Bytes()
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4")) || !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Fatal("không phải PDF hợp lệ (header/EOF)")
	}
	if got := pdfPageCount(pdf); got != 3 {
		t.Errorf("số trang PDF = %d, muốn 3", got)
	}
	if !pdfContainsText(pdf, "THIEU ANH") {
		t.Error("PDF thiếu khung giữ chỗ cho ảnh thiếu")
	}
	imgs := pdfEmbeddedJPEG(t, pdf)
	if len(imgs) != 3 {
		t.Fatalf("số ảnh JPEG nhúng = %d, muốn 3", len(imgs))
	}
	coverDPI := 0.0
	for _, data := range imgs {
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("ảnh nhúng không giải mã được: %v", err)
		}
		if cfg.Width == 725 && cfg.Height == 725 {
			// Khung bìa 20x20cm lề 8mm → 184mm vuông; 725px / (184/25.4 in) ≈ 100dpi.
			coverDPI = float64(cfg.Width) / (184.0 / 25.4)
		}
	}
	if coverDPI < 98 || coverDPI > 102 {
		t.Errorf("dpi ảnh bìa = %.2f, muốn ≈100", coverDPI)
	}

	// --- quyền: owner/editor tạo, viewer chỉ đọc, người ngoài 404 ---
	editor := signUpAs(t, env.h, "bien-tap-album@example.com")
	viewer := signUpAs(t, env.h, "xem-album@example.com")
	inviteStudio(t, owner, editor, "editor")
	inviteStudio(t, owner, viewer, "viewer")
	for name, c := range map[string]*testClient{"editor": editor, "viewer": viewer, "người ngoài": other} {
		rec := c.do(t, "POST", "/v1/sessions/"+sess+"/album-layout/preview", nil)
		switch name {
		case "người ngoài":
			if rec.Code != 404 {
				t.Errorf("%s preview: %d %s, muốn 404", name, rec.Code, rec.Body.String())
			}
		default:
			if rec.Code != 200 {
				t.Errorf("%s preview: %d %s, muốn 200", name, rec.Code, rec.Body.String())
			}
		}
	}
	if rec := viewer.do(t, "POST", "/v1/sessions/"+sess+"/album-layout", nil); rec.Code != 403 ||
		!strings.Contains(rec.Body.String(), "forbidden") {
		t.Errorf("viewer tạo: %d %s, muốn 403", rec.Code, rec.Body.String())
	}
	rec = editor.do(t, "POST", "/v1/sessions/"+sess+"/album-layout", map[string]any{"perPage": 2, "dpi": 100})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("editor tạo: %d %s", rec.Code, rec.Body.String())
	}
	editorJob := decodeInto[struct {
		JobID string `json:"jobId"`
	}](t, rec).JobID
	for name, c := range map[string]*testClient{"người ngoài": other} {
		if rec := c.do(t, "GET", "/v1/album-layouts/"+madeJob.JobID, nil); rec.Code != 404 {
			t.Errorf("%s xem trạng thái: %d", name, rec.Code)
		}
		if rec := c.do(t, "GET", "/v1/album-layouts/"+madeJob.JobID+"/pdf", nil); rec.Code != 404 {
			t.Errorf("%s tải PDF: %d", name, rec.Code)
		}
		if rec := c.do(t, "POST", "/v1/sessions/"+sess+"/album-layout", nil); rec.Code != 404 {
			t.Errorf("%s tạo: %d", name, rec.Code)
		}
	}
	if rec := viewer.do(t, "GET", "/v1/album-layouts/"+madeJob.JobID+"/pdf", nil); rec.Code != 200 {
		t.Errorf("viewer tải PDF: %d %s", rec.Code, rec.Body.String())
	}
	// Chờ việc của editor xong để chắc owner đọc được job do editor xếp.
	deadline = time.Now().Add(60 * time.Second)
	for {
		rec := owner.do(t, "GET", "/v1/album-layouts/"+editorJob, nil)
		if rec.Code == 200 && bytes.Contains(rec.Body.Bytes(), []byte(`"status":"done"`)) {
			break
		}
		if rec.Code != 200 || time.Now().After(deadline) {
			t.Fatalf("việc editor: %d %s", rec.Code, rec.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// --- TTL: file PDF bị dọn sau 24 giờ; tải lại 404 ---
	env.advance(25 * time.Hour)
	objs := env.objs
	n, err := env.st.PurgeObjects(context.Background(), 10, func(_ context.Context, _ storage.ProviderID, _ string, key string) error {
		objs.mu.Lock()
		defer objs.mu.Unlock()
		delete(objs.data, key)
		return nil
	})
	if err != nil || n == 0 {
		t.Fatalf("PurgeObjects: %d %v", n, err)
	}
	if rec := owner.do(t, "GET", "/v1/album-layouts/"+madeJob.JobID+"/pdf", nil); rec.Code != 404 {
		t.Errorf("tải PDF sau khi hết hạn: %d %s, muốn 404", rec.Code, rec.Body.String())
	}
}

func TestAlbumLayoutLimitsThroughAPI(t *testing.T) {
	env := newAlbumEnv(t)
	owner := signUpAs(t, env.h, "gioi-han-album@example.com")
	sess := mkSession(t, owner)
	// 151 ảnh metadata (không cần file vì bị chặn trước khi kế hoạch).
	imgs := make([]protocol.ImageInput, albumlayout.MaxImages+1)
	for i := range imgs {
		imgs[i] = protocol.ImageInput{
			ClientID: "b" + strconv.Itoa(i), Filename: "b" + strconv.Itoa(i) + ".jpg",
			Format: protocol.FormatJPEG, CapturedAt: time.Date(2026, 8, 24, 9, 0, 0, i, time.UTC),
		}
	}
	if rec := owner.do(t, "POST", "/v1/sessions/"+sess+"/images/batch",
		protocol.BatchImagesRequest{Images: imgs}); rec.Code != 200 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	rec := owner.do(t, "POST", "/v1/sessions/"+sess+"/album-layout", map[string]any{"perPage": 1})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), strconv.Itoa(albumlayout.MaxImages)) {
		t.Errorf("quá %d ảnh: %d %s", albumlayout.MaxImages, rec.Code, rec.Body.String())
	}
	// Id ảnh không thuộc buổi chụp → 400.
	rec = owner.do(t, "POST", "/v1/sessions/"+sess+"/album-layout/preview",
		map[string]any{"imageIds": []string{ids.New()}})
	if rec.Code != 400 {
		t.Errorf("imageIds lạ: %d %s", rec.Code, rec.Body.String())
	}
}
