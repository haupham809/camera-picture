package export

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/trace"
)

// Render nhúng mã vào ảnh trước lần mã hoá JPEG duy nhất; không có Trace thì ảnh
// giữ nguyên hành vi cũ.
func TestRenderTrace(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for y := 0; y < 600; y++ {
		for x := 0; x < 800; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(80 + x/8), uint8(90 + y/6), uint8(100 + (x+y)%40), 255})
		}
	}
	var src bytes.Buffer
	if err := jpeg.Encode(&src, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	code := trace.Derive([]byte("khoa-export-32-byte-day-du-000000"), "share-export")
	plain, err := Render(context.Background(), src.Bytes(), RenderOptions{Quality: 85}, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := trace.DecodeBytes(plain.Data); err != nil || ok {
		t.Errorf("ảnh không yêu cầu truy vết lại có dấu: %v %v", ok, err)
	}
	out, err := Render(context.Background(), src.Bytes(), RenderOptions{Quality: 85, Trace: code[:]}, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := trace.DecodeBytes(out.Data)
	if err != nil || !ok || got != code {
		t.Errorf("Render mang dấu: %s, %v, %v", got, ok, err)
	}
	if out.Width != 800 || out.Height != 600 || bytes.Equal(out.Data, plain.Data) {
		t.Errorf("ảnh đổi kích thước hoặc không khác: %dx%d", out.Width, out.Height)
	}
	if !(Payload{Quality: 85, Trace: code[:]}).Changes() {
		t.Error("Payload có Trace phải tính là đã thay đổi")
	}
	if _, err := Render(context.Background(), src.Bytes(), RenderOptions{Quality: 85, Trace: []byte{1, 2}}, DefaultLimits()); err == nil {
		t.Error("mã truy vết sai độ dài được chấp nhận")
	}
}
