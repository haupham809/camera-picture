package api

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

type fakeFiles struct {
	data  []byte
	opens atomic.Int32
	gate  chan struct{}
}

func (f *fakeFiles) Open(context.Context, string, string) (io.ReadCloser, error) {
	f.opens.Add(1)
	if f.gate != nil {
		<-f.gate
	}
	return io.NopCloser(bytes.NewReader(f.data)), nil
}
func (f *fakeFiles) Put(context.Context, string, string, string, []byte) (string, error) {
	return "", errors.New("album không được ghi file")
}

func managedRef(provider, key string) (string, bool) { return key, provider == "managed" }

type noLUTs struct{}

func (noLUTs) HaldPNG(context.Context, string, string) ([]byte, error) {
	return nil, export.ErrNotFound
}

func meanGray(t *testing.T, data []byte) float64 {
	t.Helper()
	im, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	var sum, n float64
	for y := 0; y < im.Bounds().Dy()/2; y++ { // nửa trên: không dính chữ đóng dấu
		for x := 0; x < im.Bounds().Dx(); x++ {
			r, _, _, _ := im.At(x, y).RGBA()
			sum, n = sum+float64(r>>8), n+1
		}
	}
	return sum / n
}

func TestGalleryRender(t *testing.T) {
	ctx := context.Background()
	st := memory.New(ids.New, time.Now)
	sess, _ := st.CreateSession(ctx, "chu", "Cưới", "", time.Now())
	res, err := st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{{ClientID: "a", Filename: "a.NEF", Format: "NEF", IsRaw: true}})
	if err != nil {
		t.Fatal(err)
	}
	id := res.IDs["a"]
	put := func(p storage.ProviderID) {
		if err := st.ConfirmAsset(ctx, id, store.AssetCommit{Tier: protocol.TierPreview, Provider: p,
			StorageKey: "k", ByteSize: 1, QuotaBytes: -1}); err != nil {
			t.Fatal(err)
		}
	}
	edit := func(e protocol.PutEditRequest) {
		if _, err := st.PutEdit(ctx, id, e); err != nil {
			t.Fatal(err)
		}
	}
	put(storage.ProviderManaged)

	src := image.NewRGBA(image.Rect(0, 0, 300, 200))
	draw.Draw(src, src.Rect, image.NewUniform(color.Gray{100}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, nil); err != nil {
		t.Fatal(err)
	}
	files := &fakeFiles{data: buf.Bytes()}
	g := newGalleryRenderer(st, managedRef, files, noLUTs{})
	req := gallery.RenderRequest{OwnerID: "chu", ImageID: id, Tier: protocol.TierPreview, Graded: true}
	must := func(r gallery.RenderRequest) []byte {
		t.Helper()
		b, err := g.render(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	if b := must(req); b != nil {
		t.Error("ảnh chưa chỉnh gì thì không cần dựng")
	}

	edit(protocol.PutEditRequest{Overrides: map[string]any{"exposure": 1.0}})
	bright := must(req)
	if m := meanGray(t, bright); m < 120 {
		t.Errorf("chưa áp phơi sáng: %v", m)
	}
	must(req)
	if n := files.opens.Load(); n != 1 {
		t.Errorf("đọc file %d lần, lần hai phải lấy từ cache", n)
	}

	// Chủ album kéo slider tiếp thì khách phải thấy bản mới.
	edit(protocol.PutEditRequest{Overrides: map[string]any{"exposure": -1.0}})
	if m := meanGray(t, must(req)); m > 90 {
		t.Errorf("vẫn trả bản cũ: %v", m)
	}

	// Chỉ đóng dấu: giữ màu gốc dù ảnh đã được chỉnh.
	only := req
	only.Graded, only.Watermark = false, "© Ảnh Việt"
	marked := must(only)
	if m := meanGray(t, marked); m < 97 || m > 103 {
		t.Errorf("đóng dấu làm đổi màu: %v", m)
	}
	im, _ := jpeg.Decode(bytes.NewReader(marked))
	hit := false
	for x := 150; x < 300 && !hit; x++ {
		for y := 180; y < 200; y++ {
			if r, _, _, _ := im.At(x, y).RGBA(); r>>8 > 170 {
				hit = true
			}
		}
	}
	if !hit {
		t.Error("không thấy chữ đóng dấu ở góc phải dưới")
	}

	edit(protocol.PutEditRequest{PresetID: ids.New(), Overrides: map[string]any{"exposure": 1.0}})
	if m := meanGray(t, must(req)); m < 120 {
		t.Errorf("preset đã xoá: phải còn phần chỉnh màu, độ sáng %v", m)
	}

	// Chỉ cắt: vẫn phải tính là "đã chỉnh" và ra đúng kích thước đã cắt.
	edit(protocol.PutEditRequest{Overrides: map[string]any{"crop": map[string]any{
		"x": 0.0, "y": 0.0, "w": 0.5, "h": 0.5, "angle": 0.0,
	}}})
	cut := must(req)
	if cut == nil {
		t.Fatal("ảnh chỉ cắt bị album coi là chưa chỉnh")
	}
	if im, err := jpeg.Decode(bytes.NewReader(cut)); err != nil || im.Bounds().Dx() != 150 || im.Bounds().Dy() != 100 {
		t.Errorf("album không cắt đúng: %v %v", err, im.Bounds())
	}

	// Ảnh chụp khi buổi có màu sẵn: khách thấy màu đó dù chưa ai mở tấm ảnh ra chỉnh.
	if _, err := st.SetSessionLook(ctx, sess.ID, &protocol.Look{Overrides: map[string]any{"exposure": 1.0}}); err != nil {
		t.Fatal(err)
	}
	res, err = st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{{ClientID: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	old := id
	id = res.IDs["b"]
	put(storage.ProviderManaged)
	fresh := req
	fresh.ImageID = id
	if m := meanGray(t, must(fresh)); m < 120 {
		t.Errorf("album bỏ qua màu của buổi chụp: %v", m)
	}
	edit(protocol.PutEditRequest{Overrides: map[string]any{"amount": 1.0}})
	if b := must(fresh); b != nil {
		t.Error("ảnh chủ ý để màu gốc vẫn bị phủ màu của buổi chụp")
	}
	id = old

	put(storage.ProviderICloud)
	if _, err := g.render(ctx, only); !errors.Is(err, gallery.ErrUnavailable) {
		t.Errorf("file trên iCloud: %v, muốn ErrUnavailable", err)
	}
}

// Khách không bao giờ được nhận gì dựng từ file gốc, kể cả khi bản xuất dùng được nó.
func TestGalleryNeverTouchesOriginal(t *testing.T) {
	ctx := context.Background()
	st := memory.New(ids.New, time.Now)
	sess, _ := st.CreateSession(ctx, "chu", "Cưới", "", time.Now())
	res, err := st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{{ClientID: "a", Filename: "a.NEF", Format: "NEF", IsRaw: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ConfirmAsset(ctx, res.IDs["a"], store.AssetCommit{Tier: protocol.TierOriginal,
		Provider: storage.ProviderManaged, StorageKey: "k", ByteSize: 1, QuotaBytes: -1}); err != nil {
		t.Fatal(err)
	}
	files := &fakeFiles{}
	g := newGalleryRenderer(st, managedRef, files, noLUTs{})
	for _, tier := range []protocol.AssetTier{protocol.TierThumb, protocol.TierPreview} {
		_, err := g.render(ctx, gallery.RenderRequest{OwnerID: "chu", ImageID: res.IDs["a"], Tier: tier, Watermark: "x"})
		if !errors.Is(err, gallery.ErrUnavailable) {
			t.Errorf("%s: %v, muốn ErrUnavailable", tier, err)
		}
	}
	if files.opens.Load() != 0 {
		t.Error("album đã mở file gốc")
	}
}

func TestGalleryRenderCache(t *testing.T) {
	g := newGalleryRenderer(nil, nil, nil, nil)
	g.maxBytes = 100
	ctx := context.Background()

	// Nhiều người mở cùng lúc: một lần dựng, và người đầu tiên bỏ đi không làm hỏng.
	var calls atomic.Int32
	gate := make(chan struct{})
	slow := func(c context.Context) ([]byte, error) {
		calls.Add(1)
		<-gate
		return make([]byte, 60), c.Err()
	}
	first, cancel := context.WithCancel(ctx)
	quit := make(chan error, 1)
	go func() { _, err := g.once(first, "a", slow); quit <- err }()
	for calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-quit; !errors.Is(err, context.Canceled) {
		t.Errorf("người bỏ đi: %v", err)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if b, err := g.once(ctx, "a", slow); err != nil || len(b) != 60 {
				t.Errorf("người chờ: %d %v", len(b), err)
			}
		})
	}
	close(gate)
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Errorf("dựng %d lần, muốn 1", n)
	}

	sized := func(n int) func(context.Context) ([]byte, error) {
		return func(context.Context) ([]byte, error) { calls.Add(1); return make([]byte, n), nil }
	}
	_, _ = g.once(ctx, "b", sized(60)) // đẩy "a" ra
	_, _ = g.once(ctx, "to", sized(500))
	if g.bytes != 60 || len(g.entries) != 1 || g.entries["b"] == nil {
		t.Errorf("cache giữ %d byte, %d mục", g.bytes, len(g.entries))
	}

	// Lỗi không được giữ lại, và panic không được kéo sập server hay làm kẹt slot.
	for range galleryRenderers + 1 {
		if _, err := g.once(ctx, "loi", func(context.Context) ([]byte, error) { panic("x") }); err == nil {
			t.Error("panic phải thành lỗi")
		}
	}
	if b, err := g.once(ctx, "loi", sized(5)); err != nil || len(b) != 5 {
		t.Errorf("sau lỗi phải thử lại được: %v", err)
	}
}

func solidLogo(t *testing.T, w, h int, c color.NRGBA) watermark.LogoImage {
	t.Helper()
	im := nrgbaLogoForTest(w, h, c)
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	logo, err := watermark.NormalizeLogo(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return logo
}

func nrgbaLogoForTest(w, h int, c color.NRGBA) *image.NRGBA {
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(im, im.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	return im
}

func pixel(jpegData []byte, x, y int) (r, g, b uint8) {
	im, err := jpeg.Decode(bytes.NewReader(jpegData))
	if err != nil {
		return 0, 0, 0
	}
	c := color.RGBAModel.Convert(im.At(x, y)).(color.RGBA)
	return c.R, c.G, c.B
}

// Album đóng cả chữ lẫn logo; đổi logo hoặc tham số phải ra ảnh mới, cùng logo
// thì lấy từ cache và không đọc lại PNG từ cơ sở dữ liệu.
func TestGalleryRenderLogo(t *testing.T) {
	ctx := context.Background()
	st := memory.New(ids.New, time.Now)
	sess, _ := st.CreateSession(ctx, "chu", "Cưới", "", time.Now())
	res, err := st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{{ClientID: "a", Filename: "a.NEF", Format: "NEF", IsRaw: true}})
	if err != nil {
		t.Fatal(err)
	}
	id := res.IDs["a"]
	if err := st.ConfirmAsset(ctx, id, store.AssetCommit{Tier: protocol.TierPreview, Provider: storage.ProviderManaged,
		StorageKey: "k", ByteSize: 1, QuotaBytes: -1}); err != nil {
		t.Fatal(err)
	}
	src := image.NewRGBA(image.Rect(0, 0, 300, 200))
	draw.Draw(src, src.Rect, image.NewUniform(color.Gray{100}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, nil); err != nil {
		t.Fatal(err)
	}
	red, blue := solidLogo(t, 60, 30, color.NRGBA{255, 0, 0, 255}), solidLogo(t, 60, 30, color.NRGBA{0, 0, 255, 255})
	snaps := map[string]gallery.ShareLogo{
		"s1": {PNG: red.PNG, SHA256: red.SHA256, Position: watermark.PosBottomLeft, Scale: 0.5, Opacity: 0.85},
		"s2": {PNG: blue.PNG, SHA256: blue.SHA256, Position: watermark.PosBottomLeft, Scale: 0.5, Opacity: 0.85},
		"s3": {PNG: red.PNG, SHA256: red.SHA256},
	}
	var loads atomic.Int32
	g := newGalleryRenderer(st, managedRef, &fakeFiles{data: buf.Bytes()}, noLUTs{})
	g.logo = func(_ context.Context, shareID string) (gallery.ShareLogo, error) {
		loads.Add(1)
		snap, ok := snaps[shareID]
		if !ok {
			return gallery.ShareLogo{}, gallery.ErrNotFound
		}
		return snap, nil
	}
	base := gallery.RenderRequest{
		OwnerID: "chu", ImageID: id, Tier: protocol.TierPreview, Watermark: "© Ảnh Việt", ShareID: "s1",
		Logo: &gallery.ShareLogo{Position: watermark.PosBottomLeft, Scale: 0.5, Opacity: 0.85, SHA256: red.SHA256},
	}
	render := func(r gallery.RenderRequest) []byte {
		t.Helper()
		b, err := g.render(ctx, r)
		if err != nil {
			t.Fatalf("render: %v", err)
		}
		if len(b) == 0 {
			t.Fatal("không có ảnh dựng")
		}
		return b
	}

	first := render(base)
	// Logo 100×50 ở góc trái dưới (lề 6, cạnh ngắn 200, scale 0.5); chữ ở góc phải dưới.
	r, gr, b := pixel(first, 56, 169)
	if r < 180 || gr > 60 || b > 60 {
		t.Errorf("logo đỏ ở góc trái dưới: %d,%d,%d", r, gr, b)
	}
	withText, _ := jpeg.Decode(bytes.NewReader(first))
	textSeen := false
	for x := 150; x < 300 && !textSeen; x++ {
		for y := 180; y < 200; y++ {
			if r, _, _, _ := withText.At(x, y).RGBA(); r>>8 > 170 {
				textSeen = true
			}
		}
	}
	if !textSeen {
		t.Error("chữ đóng dấu không còn ở góc phải dưới")
	}
	if r, gr, b := pixel(first, 150, 40); gr < 90 || gr > 110 || r < 90 || r > 110 {
		t.Errorf("nền bị đổi: %d,%d,%d", r, gr, b)
	}
	render(base)
	if n := loads.Load(); n != 1 {
		t.Errorf("đọc logo %d lần, lần hai phải lấy ảnh trong cache", n)
	}

	// Đổi ảnh logo (SHA khác) → khoá cache đổi, ảnh mới có logo xanh.
	blueReq := base
	blueReq.ShareID = "s2"
	blueReq.Logo = &gallery.ShareLogo{Position: watermark.PosBottomLeft, Scale: 0.5, Opacity: 0.85, SHA256: blue.SHA256}
	second := render(blueReq)
	if r, gr, b := pixel(second, 56, 169); b < 180 || r > 60 || gr > 60 {
		t.Errorf("logo xanh ở góc trái dưới: %d,%d,%d", r, gr, b)
	}
	if bytes.Equal(first, second) || loads.Load() != 2 {
		t.Errorf("đổi logo không dựng lại: loads=%d", loads.Load())
	}

	// Đổi vị trí (cùng ảnh) → góc phải trên, góc trái dưới trở lại nền xám.
	top := base
	top.Logo = &gallery.ShareLogo{Position: watermark.PosTopRight, Scale: 0.5, Opacity: 0.85, SHA256: red.SHA256}
	third := render(top)
	if r, gr, b := pixel(third, 240, 30); r < 180 || gr > 60 || b > 60 {
		t.Errorf("logo đỏ ở góc phải trên: %d,%d,%d", r, gr, b)
	}
	if r, gr, b := pixel(third, 56, 169); r < 90 || r > 110 || gr < 90 || gr > 110 || b < 90 || b > 110 {
		t.Errorf("góc trái dưới còn logo cũ: %d,%d,%d", r, gr, b)
	}
	if loads.Load() != 3 {
		t.Errorf("đổi vị trí không dựng lại: loads=%d", loads.Load())
	}

	// Đổi độ rõ → ảnh khác (đỏ nhạt hơn).
	faint := base
	faint.Logo = &gallery.ShareLogo{Position: watermark.PosBottomLeft, Scale: 0.5, Opacity: 0.2, SHA256: red.SHA256}
	fourth := render(faint)
	r1, _, _ := pixel(first, 56, 169)
	r2, _, _ := pixel(fourth, 56, 169)
	if r2 >= r1-30 || bytes.Equal(fourth, first) || loads.Load() != 4 {
		t.Errorf("đổi độ rõ: đỏ %d vs %d, loads=%d", r2, r1, loads.Load())
	}

	// Thiếu ảnh logo, ảnh rỗng, hay lệch SHA: lỗi, không bao giờ trả ảnh không logo.
	missing := base
	missing.ShareID = "khong-co"
	missing.Logo = &gallery.ShareLogo{Position: watermark.PosBottomLeft, Scale: 0.5, Opacity: 0.85, SHA256: []byte{1, 2, 3}}
	if b, err := g.render(ctx, missing); err == nil || b != nil {
		t.Errorf("thiếu logo: %d byte, %v", len(b), err)
	}
	empty := base
	empty.ShareID = "s3"
	empty.Logo = &gallery.ShareLogo{Position: watermark.PosBottomLeft, Scale: 0.5, Opacity: 0.85}
	if b, err := g.render(ctx, empty); err == nil || b != nil {
		t.Errorf("logo lệch SHA: %d byte, %v", len(b), err)
	}
	// Ảnh logo rỗng dù SHA khớp cũng là lỗi.
	snaps["s4"] = gallery.ShareLogo{PNG: nil, SHA256: []byte{9, 9, 9}}
	noPNG := base
	noPNG.ShareID = "s4"
	noPNG.Logo = &gallery.ShareLogo{Position: watermark.PosBottomLeft, Scale: 0.5, Opacity: 0.85, SHA256: []byte{9, 9, 9}}
	if b, err := g.render(ctx, noPNG); err == nil || b != nil {
		t.Errorf("logo rỗng: %d byte, %v", len(b), err)
	}
	if b, err := g.render(ctx, base); err != nil || b == nil {
		t.Errorf("cache bị hỏng sau lỗi: %v", err)
	}
}
