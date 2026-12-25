package export

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/hauph/camera/backend/internal/protocol"
)

// rawWith dựng vỏ TIFF tối thiểu như NEF, với JPEG nhúng và hướng ảnh trong IFD0.
func rawWith(j []byte, orientation uint16) []byte {
	le := binary.LittleEndian
	b := []byte("II*\x00\x08\x00\x00\x00\x03\x00")
	const head = 8 + 2 + 3*12 + 4
	for _, e := range [][3]uint32{{0x0112, 3, uint32(orientation)}, {0x0201, 4, head}, {0x0202, 4, uint32(len(j))}} {
		b = le.AppendUint16(b, uint16(e[0]))
		b = le.AppendUint16(b, uint16(e[1]))
		b = le.AppendUint32(b, 1)
		b = le.AppendUint32(b, e[2])
	}
	return append(append(b, 0, 0, 0, 0), j...)
}

// halves có nửa trái đỏ, nửa phải xanh: xoay sai chiều là thấy.
func halves(t testing.TB, w, h int) []byte {
	im := solid(w, h, color.RGBA{30, 30, 220, 255})
	for y := range h {
		for x := range w / 2 {
			im.SetRGBA(x, y, color.RGBA{220, 30, 30, 255})
		}
	}
	return encodeJPEG(t, im)
}

func (w *world) addRAW(t testing.TB, format protocol.ImageFormat, raw, preview []byte) Image {
	t.Helper()
	assets := map[protocol.AssetTier]string{protocol.TierOriginal: "raw-" + string(rune('a'+len(w.images)))}
	if preview != nil {
		assets[protocol.TierPreview] = assets[protocol.TierOriginal] + "-preview"
	}
	im := w.add(t, Image{IsRaw: true, Format: format, Assets: assets})
	w.mu.Lock()
	defer w.mu.Unlock()
	w.files[assets[protocol.TierOriginal]] = raw
	if preview != nil {
		w.files[assets[protocol.TierPreview]] = preview
	}
	return im
}

func (w *world) exported(t testing.TB, im Image) (Result, image.Image) {
	t.Helper()
	j := w.wait(t, w.enqueue(t, im, Payload{}), StatusDone)
	var res Result
	if err := json.Unmarshal(j.Result, &res); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	out, err := jpeg.Decode(bytes.NewReader(w.files[w.user+"/"+im.SessionID+"/"+im.ID+"/export.jpg"]))
	if err != nil {
		t.Fatal(err)
	}
	return res, out
}

func TestExportFromEmbeddedJPEG(t *testing.T) {
	red, blue := color.RGBA{220, 30, 30, 255}, color.RGBA{30, 30, 220, 255}
	for _, ranged := range []bool{false, true} {
		w := newWorld()
		w.ranged = ranged
		_, stop := w.start(w.config())

		// Máy cầm dọc: hướng chỉ có trong RAW. Orientation 6 đưa cạnh trái lên trên.
		big := halves(t, 200, 120)
		for _, im := range []Image{
			w.addRAW(t, protocol.FormatNEF, rawWith(big, 6), nil),
			w.addRAW(t, protocol.FormatUnknown, rawWith(big, 6), halves(t, 100, 60)),
		} {
			res, out := w.exported(t, im)
			if res.SourceTier != SourceEmbedded || res.Width != 120 || res.Height != 200 {
				t.Errorf("ranged=%v: %+v", ranged, res)
				continue
			}
			if !near(out.At(60, 40), red, 12) || !near(out.At(60, 160), blue, 12) {
				t.Errorf("ranged=%v: xoay sai: %v %v", ranged, out.At(60, 40), out.At(60, 160))
			}
		}

		// JPEG nhúng tự ghi hướng thì thẻ của nó thắng, không xoay hai lần.
		own := insertSegments(big, exifSegment(binary.LittleEndian, 1))
		if res, _ := w.exported(t, w.addRAW(t, protocol.FormatNEF, rawWith(own, 6), nil)); res.Width != 200 {
			t.Errorf("ranged=%v: %+v", ranged, res)
		}

		// Không hơn preview thì dùng preview.
		for name, c := range map[string][]byte{
			"nhỏ hơn":             rawWith(halves(t, 50, 30), 1),
			"bằng nhau":           rawWith(big, 6),
			"RAW lạ":              []byte("một định dạng chưa từng thấy bao giờ"),
			"JPEG nhúng bị cụt":   rawWith(halves(t, 400, 240)[:900], 1),
			"không có JPEG nhúng": rawWith(nil, 1),
		} {
			res, _ := w.exported(t, w.addRAW(t, protocol.FormatNEF, c, big))
			if res.SourceTier != protocol.TierPreview || res.Width != 200 {
				t.Errorf("ranged=%v, %s: %+v", ranged, name, res)
			}
		}
		stop()
	}
}

func TestEmbeddedReadsOnlyWhatItNeeds(t *testing.T) {
	w := newWorld()
	w.ranged = true
	cfg := w.config()
	// RAW lớn hơn trần của file nguồn vẫn xuất được: chỉ tấm JPEG vào bộ nhớ.
	cfg.Limits = DefaultLimits()
	cfg.Limits.MaxBytes = 1 << 20
	_, stop := w.start(cfg)
	defer stop()
	raw := append(rawWith(halves(t, 200, 120), 1), make([]byte, 8<<20)...)
	if res, _ := w.exported(t, w.addRAW(t, protocol.FormatNEF, raw, nil)); res.SourceTier != SourceEmbedded {
		t.Errorf("%+v", res)
	}
	if n := w.rangeBytes.Load(); n > 1<<20 {
		t.Errorf("đọc %d byte trong file %d byte", n, len(raw))
	}
}

func TestRAWOnlyFailures(t *testing.T) {
	w := newWorld()
	_, stop := w.start(w.config())
	defer stop()
	for name, c := range map[string]struct {
		im       Image
		contains string
	}{
		"không có JPEG nhúng": {w.addRAW(t, protocol.FormatNRW, rawWith(nil, 1), nil), "file NRW này không có ảnh JPEG nhúng"},
		"định dạng lạ":        {w.addRAW(t, protocol.FormatUnknown, bytes.Repeat([]byte("x"), 100), nil), "không đọc được file RAW này"},
		"TIFF":                {w.addRAW(t, protocol.FormatTIFF, rawWith(halves(t, 64, 64), 1), nil), "TIFF"},
	} {
		j := w.wait(t, w.enqueue(t, c.im, Payload{}), StatusFailed)
		if j.Attempts != 1 || !strings.Contains(j.Error, c.contains) {
			t.Errorf("%s: attempts=%d %q", name, j.Attempts, j.Error)
		}
	}
}

// Mất kết nối lúc đọc RAW phải thử lại, không lặng lẽ giao bản 2MP.
func TestTransientRAWErrorIsRetried(t *testing.T) {
	w := newWorld()
	im := w.addRAW(t, protocol.FormatNEF, rawWith(halves(t, 200, 120), 1), halves(t, 100, 60))
	cfg := w.config()
	cfg.Objects = failFirstRead{w}
	_, stop := w.start(cfg)
	defer stop()
	res, _ := w.exported(t, im)
	if res.SourceTier != SourceEmbedded {
		t.Errorf("%+v", res)
	}
}

// failFirstRead làm hỏng lần mở file RAW đầu tiên.
type failFirstRead struct{ *world }

func (f failFirstRead) Open(ctx context.Context, userID, key string) (io.ReadCloser, error) {
	rc, err := f.world.Open(ctx, userID, key)
	if err == nil && strings.HasPrefix(key, "raw-") && !strings.HasSuffix(key, "-preview") && f.failed.CompareAndSwap(false, true) {
		return io.NopCloser(iotest.ErrReader(errors.New("mất kết nối"))), nil
	}
	return rc, err
}
