package api

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/trace"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

// Album có bật truy vết: ảnh preview khách nhận phải mang mã của ĐÚNG link, mỗi
// link một ảnh dựng riêng, thumbnail không bị dựng lại, và chữ đóng dấu còn nguyên.
func TestGalleryRenderTrace(t *testing.T) {
	ctx := context.Background()
	key := []byte("khoa-truy-vet-api-32-byte-day-du!!")
	st := memory.New(ids.New, time.Now)
	sess, _ := st.CreateSession(ctx, "chu", "Cưới", "", time.Now())
	res, err := st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{
		{ClientID: "a", Filename: "a.NEF", Format: "NEF", IsRaw: true}})
	if err != nil {
		t.Fatal(err)
	}
	id := res.IDs["a"]
	if err := st.ConfirmAsset(ctx, id, store.AssetCommit{Tier: protocol.TierPreview, Provider: storage.ProviderManaged,
		StorageKey: "k", ByteSize: 1, QuotaBytes: -1}); err != nil {
		t.Fatal(err)
	}
	src := image.NewRGBA(image.Rect(0, 0, 800, 600))
	draw.Draw(src, src.Rect, image.NewUniform(color.RGBA{110, 110, 110, 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	files := &fakeFiles{data: buf.Bytes()}
	g := newGalleryRenderer(st, managedRef, files, noLUTs{})
	g.traceKey = key
	render := func(r gallery.RenderRequest) []byte {
		t.Helper()
		b, err := g.render(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	base := gallery.RenderRequest{OwnerID: "chu", ImageID: id, Tier: protocol.TierPreview, ShareID: "link-a"}

	// Link không chỉnh màu, không đóng dấu vẫn phải dựng để có dấu chìm.
	a := render(base)
	if len(a) == 0 {
		t.Fatal("link thường không được dựng kèm dấu chìm")
	}
	gotA, ok, err := trace.DecodeBytes(a)
	if err != nil || !ok || gotA != trace.Derive(key, "link-a") {
		t.Errorf("mã link-a: %s, %v, %v", gotA, ok, err)
	}
	// Lần hai cùng link: lấy từ cache, không đọc lại file.
	if again := render(base); !bytes.Equal(again, a) || files.opens.Load() != 1 {
		t.Errorf("cache link-a: opens=%d", files.opens.Load())
	}
	// Link khác: ảnh khác và mang mã khác.
	bReq := base
	bReq.ShareID = "link-b"
	b := render(bReq)
	gotB, ok, err := trace.DecodeBytes(b)
	if err != nil || !ok || gotB != trace.Derive(key, "link-b") || gotB == gotA {
		t.Errorf("mã link-b: %s, %v, %v", gotB, ok, err)
	}
	if bytes.Equal(a, b) || files.opens.Load() != 2 {
		t.Errorf("hai link dùng chung ảnh hoặc cache: opens=%d", files.opens.Load())
	}
	// Thumbnail bỏ qua dấu: không có gì để áp thì trả nil để handler chuyển hướng.
	thumb := base
	thumb.Tier = protocol.TierThumb
	if data := render(thumb); data != nil {
		t.Errorf("thumbnail bị dựng lại: %d byte", len(data))
	}
	// Chữ đóng dấu vẫn hiện rõ trên ảnh có dấu chìm, và dấu chìm vẫn đọc được.
	marked := base
	marked.Watermark = "© Ảnh Việt"
	m := render(marked)
	if c, ok, err := trace.DecodeBytes(m); err != nil || !ok || c != trace.Derive(key, "link-a") {
		t.Errorf("ảnh có chữ: mã %s, %v, %v", c, ok, err)
	}
	im, err := jpeg.Decode(bytes.NewReader(m))
	if err != nil {
		t.Fatal(err)
	}
	bright := false
	for y := im.Bounds().Dy() / 2; y < im.Bounds().Dy() && !bright; y++ {
		for x := im.Bounds().Dx() / 2; x < im.Bounds().Dx(); x++ {
			c := color.RGBAModel.Convert(im.At(x, y)).(color.RGBA)
			if c.R > 190 && c.G > 190 && c.B > 190 {
				bright = true
				break
			}
		}
	}
	if !bright {
		t.Error("chữ đóng dấu không còn ở góc phải dưới sau khi nhúng dấu chìm")
	}
}
