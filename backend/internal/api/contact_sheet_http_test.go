package api

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/contactsheet"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

// sheetObjects đóng vai kho managed mà server tự đọc được, ghi lại khoá nào đã mở
// để kiểm thứ tự ưu tiên thumb → preview → proxy → ảnh gốc JPEG.
type sheetObjects struct {
	ObjectStore

	mu     sync.Mutex
	data   map[string][]byte
	opened []string
}

func (o *sheetObjects) ID() storage.ProviderID { return storage.ProviderManaged }
func (o *sheetObjects) Capabilities() []storage.Capability {
	return []storage.Capability{storage.CapServerSideRender}
}
func (o *sheetObjects) Open(_ context.Context, _, key string) (io.ReadCloser, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened = append(o.opened, key)
	b, ok := o.data[key]
	if !ok {
		return nil, storage.ErrObjectNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (o *sheetObjects) Put(context.Context, string, string, string, []byte) (string, error) {
	return "", errors.New("bảng ghép chỉ đọc")
}

type sheetWorld struct {
	srv     *Server
	st      *memory.Store
	objs    *sheetObjects
	h       http.Handler
	owner   *testClient
	ownerID string
	sess    string
}

func newSheetWorld(t *testing.T) *sheetWorld {
	t.Helper()
	st := memory.New(ids.New, time.Now)
	objs := &sheetObjects{data: map[string][]byte{}}
	srv := New(st, auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{}, time.Now),
		StorageDeps{Registry: storage.NewRegistry(objs)}, slog.New(slog.DiscardHandler))
	srv.SetContactSheet(objs)
	h := srv.Routes()
	w := &sheetWorld{srv: srv, st: st, objs: objs, h: h}
	w.owner = signUpAs(t, h, "chu@example.com")
	w.ownerID = decodeInto[userPayload](t, w.owner.do(t, "GET", "/v1/me", nil)).ID
	rec := w.owner.do(t, "POST", "/v1/sessions", map[string]any{
		"name": "Cưới", "clientName": "Minh & Lan", "startedAt": "2026-08-30T01:00:00Z",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo session: %d %s", rec.Code, rec.Body.String())
	}
	w.sess = decodeInto[store.Session](t, rec).ID
	return w
}

func (w *sheetWorld) addImage(t *testing.T, clientID, filename string, at time.Time) string {
	t.Helper()
	rec := w.owner.do(t, "POST", "/v1/sessions/"+w.sess+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: clientID, Filename: filename,
			Format: protocol.FormatNEF, IsRaw: true, CapturedAt: at}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("đẩy ảnh: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.BatchImagesResponse](t, rec).IDs[clientID]
}

func (w *sheetWorld) confirm(t *testing.T, imageID string, tier protocol.AssetTier, key string, data []byte) {
	t.Helper()
	if data != nil {
		w.objs.data[key] = data
	}
	if err := w.st.ConfirmAsset(context.Background(), imageID, store.AssetCommit{
		Tier: tier, Provider: storage.ProviderManaged, StorageKey: key, ByteSize: int64(len(data)), QuotaBytes: -1,
	}); err != nil {
		t.Fatal(err)
	}
}

func sheetJPEG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	stddraw.Draw(im, im.Rect, image.NewUniform(c), image.Point{}, stddraw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, im, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestContactSheetHappyPath(t *testing.T) {
	w := newSheetWorld(t)
	base := time.Date(2026, 8, 30, 1, 0, 0, 0, time.UTC)
	first := w.addImage(t, "c1", "DSC_4001.NEF", base)
	second := w.addImage(t, "c2", "DSC_4002.NEF", base.Add(time.Second))
	thumb := sheetJPEG(t, 200, 120, color.RGBA{40, 120, 200, 255})
	w.confirm(t, first, protocol.TierThumb, "k-thumb", thumb)
	w.confirm(t, first, protocol.TierPreview, "k-preview", sheetJPEG(t, 400, 240, color.RGBA{40, 120, 200, 255}))
	if rec := w.owner.do(t, "PUT", "/v1/images/"+first+"/edit", protocol.PutEditRequest{
		Rating: 5, Flagged: true, Rejected: false,
	}); rec.Code != http.StatusOK {
		t.Fatalf("lưu chỉnh sửa: %d %s", rec.Code, rec.Body.String())
	}
	_ = second // ảnh chưa có asset: phải là ô giữ chỗ, không làm hỏng trang

	rec := w.owner.do(t, "GET", "/v1/sessions/"+w.sess+"/contact-sheet", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d %s", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if ct := h.Get("Content-Type"); ct != "image/jpeg" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := h.Get("Content-Disposition"); cd != `attachment; filename="bang-ghep-cuoi-trang-1.jpg"` {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if cc := h.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	data := rec.Body.Bytes()
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		t.Fatalf("không phải JPEG: % x", data[:min(8, len(data))])
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	want := contactsheet.ComputeLayout(contactsheet.DefaultParams())
	if cfg.Width != want.Width || cfg.Height != want.Height {
		t.Errorf("kích thước %dx%d, muốn %dx%d", cfg.Width, cfg.Height, want.Width, want.Height)
	}
	if im, err := jpeg.Decode(bytes.NewReader(data)); err != nil || im.Bounds().Dx() != want.Width {
		t.Errorf("giải mã ảnh: %v %v", err, im)
	}
	// Ưu tiên thumb; không mở preview của cùng ảnh.
	if strings.Join(w.objs.opened, ",") != "k-thumb" {
		t.Errorf("đã mở %v, muốn chỉ k-thumb", w.objs.opened)
	}

	// Tham số tuỳ chỉnh: đúng kích thước và vẫn có tên file theo slug.
	rec = w.owner.do(t, "GET", "/v1/sessions/"+w.sess+"/contact-sheet?cols=2&cell=200&page=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("tham số hợp lệ: %d %s", rec.Code, rec.Body.String())
	}
	custom := contactsheet.ComputeLayout(contactsheet.Params{Cols: 2, Cell: 200, Page: 1})
	cfg, err = jpeg.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
	if err != nil || cfg.Width != custom.Width || cfg.Height != custom.Height {
		t.Errorf("2 cột/200px: %v %dx%d, muốn %dx%d", err, cfg.Width, cfg.Height, custom.Width, custom.Height)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "trang-1.jpg") {
		t.Errorf("Content-Disposition = %q", cd)
	}

	// Biên hợp lệ nhỏ cũng qua; biên lớn được kiểm ở parseContactSheetParams để
	// không phải mã hoá một ảnh 20MP trong test.
	if rec := w.owner.do(t, "GET", "/v1/sessions/"+w.sess+"/contact-sheet?cols=8&cell=96", nil); rec.Code != http.StatusOK {
		t.Errorf("biên hợp lệ: %d %s", rec.Code, rec.Body.String())
	}
}

func TestContactSheetPagination(t *testing.T) {
	w := newSheetWorld(t)
	base := time.Date(2026, 8, 30, 1, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		w.addImage(t, "c"+string(rune('0'+i)), "DSC_"+string(rune('0'+i))+".NEF", base.Add(time.Duration(i)*time.Second))
	}
	path := "/v1/sessions/" + w.sess + "/contact-sheet?cols=1&cell=96"
	// 1 cột × 4 hàng = 4 ô/trang, 5 ảnh → 2 trang.
	layout := contactsheet.ComputeLayout(contactsheet.Params{Cols: 1, Cell: 96, Page: 1})
	for page, wantCode := range map[string]int{"1": 200, "2": 200, "3": 400} {
		rec := w.owner.do(t, "GET", path+"&page="+page, nil)
		if rec.Code != wantCode {
			t.Errorf("trang %s: %d %s, muốn %d", page, rec.Code, rec.Body.String(), wantCode)
			continue
		}
		if wantCode == 200 {
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
			if err != nil || cfg.Width != layout.Width || cfg.Height != layout.Height {
				t.Errorf("trang %s: %v %dx%d", page, err, cfg.Width, cfg.Height)
			}
			if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "-trang-"+page+".jpg") {
				t.Errorf("trang %s: Content-Disposition = %q", page, cd)
			}
		}
	}
	// Thiếu page → trang 1.
	if rec := w.owner.do(t, "GET", "/v1/sessions/"+w.sess+"/contact-sheet?cell=96", nil); rec.Code != http.StatusOK {
		t.Errorf("mặc định trang 1: %d %s", rec.Code, rec.Body.String())
	}
}

func TestParseContactSheetParams(t *testing.T) {
	// Thiếu hết → mặc định.
	if p, bad := parseContactSheetParams(url.Values{}); bad != "" || p != contactsheet.DefaultParams() {
		t.Errorf("rỗng = %+v %q", p, bad)
	}
	for q, want := range map[string]contactsheet.Params{
		"cols=1&cell=96&page=1":   {Cols: 1, Cell: 96, Page: 1},
		"cols=8&cell=640&page=99": {Cols: 8, Cell: 640, Page: 99},
		"cols=3":                  {Cols: 3, Cell: 320, Page: 1},
		"cell=200":                {Cols: 4, Cell: 200, Page: 1},
		"page=2":                  {Cols: 4, Cell: 320, Page: 2},
	} {
		vals, err := url.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		if p, bad := parseContactSheetParams(vals); bad != "" || p != want {
			t.Errorf("%s = %+v %q, muốn %+v", q, p, bad, want)
		}
	}
	for _, q := range []string{
		"cols=0", "cols=9", "cell=95", "cell=641", "page=0", "page=x",
		"cols=2&cols=3", "cols=", "foo=1", "cols=4&foo=bar",
	} {
		vals, err := url.ParseQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		if _, bad := parseContactSheetParams(vals); bad == "" {
			t.Errorf("%s: chấp nhận tham số sai", q)
		}
	}
}

func TestContactSheetParamErrors(t *testing.T) {
	w := newSheetWorld(t)
	w.addImage(t, "c1", "a.NEF", time.Date(2026, 8, 30, 1, 0, 0, 0, time.UTC))
	for _, q := range []string{
		"?cols=0", "?cols=9", "?cols=-1", "?cols=abc", "?cols=", "?cols=2&cols=3",
		"?cell=95", "?cell=641", "?cell=x", "?cell=",
		"?page=0", "?page=-2", "?page=x", "?page=",
		"?foo=1", "?cols=4&foo=bar", "?cols=%zz",
	} {
		rec := w.owner.do(t, "GET", "/v1/sessions/"+w.sess+"/contact-sheet"+q, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: code = %d %s, muốn 400", q, rec.Code, rec.Body.String())
			continue
		}
		if errResp := decodeInto[protocol.ErrorResponse](t, rec); errResp.Code != protocol.ErrCodeInvalidInput {
			t.Errorf("%s: code = %q, muốn %q", q, errResp.Code, protocol.ErrCodeInvalidInput)
		}
	}
}

func TestContactSheetEmptySession(t *testing.T) {
	w := newSheetWorld(t)
	rec := w.owner.do(t, "GET", "/v1/sessions/"+w.sess+"/contact-sheet", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("buổi rỗng: %d %s, muốn 409", rec.Code, rec.Body.String())
	}
	errResp := decodeInto[protocol.ErrorResponse](t, rec)
	if errResp.Code != protocol.ErrCodeEmptySession {
		t.Errorf("code = %q, muốn %q", errResp.Code, protocol.ErrCodeEmptySession)
	}
}

func TestContactSheetOwnershipAndAuth(t *testing.T) {
	w := newSheetWorld(t)
	w.addImage(t, "c1", "a.NEF", time.Date(2026, 8, 30, 1, 0, 0, 0, time.UTC))
	other := signUpAs(t, w.h, "khac@example.com")
	path := "/v1/sessions/" + w.sess + "/contact-sheet"
	foreign := other.do(t, "GET", path, nil)
	missing := other.do(t, "GET", "/v1/sessions/khong-co/contact-sheet", nil)
	if foreign.Code != http.StatusNotFound || missing.Code != http.StatusNotFound ||
		foreign.Body.String() != missing.Body.String() {
		t.Errorf("buổi của người khác phải giống hệt buổi không tồn tại: %d %s / %d %s",
			foreign.Code, foreign.Body, missing.Code, missing.Body)
	}
	if rec := do(t, w.h, "GET", path, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("không token: %d, muốn 401", rec.Code)
	}
	// Server chưa bật kho lưu trữ: 501 not_configured để app ẩn nút.
	c := newAuthed(t)
	sid := mkSession(t, c)
	rec := c.do(t, "GET", "/v1/sessions/"+sid+"/contact-sheet", nil)
	if rec.Code != http.StatusNotImplemented {
		t.Errorf("chưa bật: %d %s, muốn 501", rec.Code, rec.Body.String())
	}
	wantError(t, rec, http.StatusNotImplemented, protocol.ErrCodeNotConfigured)
}

func TestContactSheetPlaceholderAndEditsChangeOutput(t *testing.T) {
	w := newSheetWorld(t)
	base := time.Date(2026, 8, 30, 1, 0, 0, 0, time.UTC)
	a := w.addImage(t, "c1", "a.NEF", base)
	w.addImage(t, "c2", "b.NEF", base.Add(time.Second))
	// Asset có trong bản ghi nhưng object không tồn tại: mở hỏng → ô giữ chỗ.
	w.confirm(t, a, protocol.TierThumb, "khong-co-that", nil)

	first := w.owner.do(t, "GET", "/v1/sessions/"+w.sess+"/contact-sheet?cell=96", nil)
	if first.Code != http.StatusOK {
		t.Fatalf("ảnh mở hỏng phải thành ô giữ chỗ: %d %s", first.Code, first.Body.String())
	}
	if _, err := jpeg.Decode(bytes.NewReader(first.Body.Bytes())); err != nil {
		t.Fatalf("JPEG hỏng: %v", err)
	}
	if rec := w.owner.do(t, "PUT", "/v1/images/"+a+"/edit", protocol.PutEditRequest{
		Rating: 4, Flagged: true, Rejected: true,
	}); rec.Code != http.StatusOK {
		t.Fatalf("lưu chỉnh sửa: %d %s", rec.Code, rec.Body.String())
	}
	second := w.owner.do(t, "GET", "/v1/sessions/"+w.sess+"/contact-sheet?cell=96", nil)
	if second.Code != http.StatusOK || bytes.Equal(first.Body.Bytes(), second.Body.Bytes()) {
		t.Errorf("đổi sao/cờ/loại phải ra bảng ghép mới (code=%d)", second.Code)
	}
}

func TestContactSheetSourcePriority(t *testing.T) {
	all := protocol.ImageRecord{
		ID: "i", Format: protocol.FormatJPEG, IsRaw: false,
		Assets: map[protocol.AssetTier]protocol.AssetRecord{
			protocol.TierThumb:    {Provider: "managed", StorageKey: "t"},
			protocol.TierPreview:  {Provider: "managed", StorageKey: "p"},
			protocol.TierProxy:    {Provider: "managed", StorageKey: "r"},
			protocol.TierOriginal: {Provider: "managed", StorageKey: "o"},
		},
	}
	if got := contactSheetSource(all, managedRef); got != "t" {
		t.Errorf("đủ cả bốn: %q, muốn thumb t", got)
	}
	all.Assets[protocol.TierThumb] = protocol.AssetRecord{Provider: "icloud", StorageKey: "t"}
	if got := contactSheetSource(all, managedRef); got != "p" {
		t.Errorf("thumb trên iCloud không đọc được: %q, muốn p", got)
	}
	delete(all.Assets, protocol.TierPreview)
	if got := contactSheetSource(all, managedRef); got != "r" {
		t.Errorf("còn proxy: %q, muốn r", got)
	}
	delete(all.Assets, protocol.TierProxy)
	if got := contactSheetSource(all, managedRef); got != "o" {
		t.Errorf("ảnh gốc JPEG: %q, muốn o", got)
	}

	raw := protocol.ImageRecord{
		ID: "r", Format: protocol.FormatNEF, IsRaw: true,
		Assets: map[protocol.AssetTier]protocol.AssetRecord{
			protocol.TierOriginal: {Provider: "managed", StorageKey: "o"},
		},
	}
	if got := contactSheetSource(raw, managedRef); got != "" {
		t.Errorf("RAW gốc không đọc được: %q, muốn rỗng", got)
	}
	noAssets := protocol.ImageRecord{ID: "n", Format: protocol.FormatJPEG}
	if got := contactSheetSource(noAssets, managedRef); got != "" {
		t.Errorf("không asset: %q, muốn rỗng", got)
	}
}

func TestSessionSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Cưới":                "cuoi",
		"  Cưới Minh & Lan  ": "cuoi-minh-lan",
		"Đà Lạt 2026":         "da-lat-2026",
		"Tiệc/đón dâu":        "tiec-don-dau",
		"!!!":                 "phien",
		"":                    "phien",
	} {
		if got := sessionSlug(in); got != want {
			t.Errorf("sessionSlug(%q) = %q, muốn %q", in, got, want)
		}
	}
	// Tên rất dài bị cắt, không để tràn Content-Disposition.
	long := sessionSlug(strings.Repeat("Cưới ", 30))
	if n := len([]rune(long)); n == 0 || n > contactSheetSlugMax || strings.Contains(long, " ") {
		t.Errorf("slug dài = %q (%d rune)", long, n)
	}
}
