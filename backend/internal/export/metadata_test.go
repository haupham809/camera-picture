package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/jpeg"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/jpegmeta"
)

type deliveryStub struct {
	mu   sync.Mutex
	meta *jpegmeta.Metadata
	prov bool
	err  error
	gets int
}

func (d *deliveryStub) DeliveryProfile(context.Context, string) (*Delivery, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.gets++
	if d.err != nil {
		return nil, d.err
	}
	if d.meta == nil && !d.prov {
		return nil, nil
	}
	return &Delivery{Meta: d.meta, Provenance: d.prov}, nil
}

func (d *deliveryStub) set(m *jpegmeta.Metadata, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.meta, d.err = m, err
}

func (d *deliveryStub) setProvenance(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.prov = on
}

func sampleDelivery() *jpegmeta.Metadata {
	return &jpegmeta.Metadata{
		Creator:    "Nguyễn Văn Ảnh",
		Copyright:  "© 2026 Studio Ảnh Việt",
		Credit:     "Ảnh: Studio Ảnh Việt",
		Email:      "anh@studio.vn",
		Website:    "https://studio.vn",
		UsageTerms: "Chỉ dùng cho mục đích cá nhân",
		LicenseURL: "https://creativecommons.org/licenses/by-nc/4.0/",
		Caption:    "Ảnh cưới Đà Lạt",
	}
}

type memObjects map[string][]byte

func (m memObjects) Open(_ context.Context, _, key string) (io.ReadCloser, error) {
	b, ok := m[key]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m memObjects) Put(_ context.Context, _, key, _ string, data []byte) (string, error) {
	m[key] = data
	return key, nil
}

func TestRenderEmbedsDeliveryProfile(t *testing.T) {
	iccBody := make([]byte, 128)
	copy(iccBody[16:], "RGB ")
	icc := segment(0xE2, append([]byte("ICC_PROFILE\x00\x01\x01"), iccBody...))
	src := insertSegments(encodeJPEG(t, solid(64, 48, color.RGBA{120, 90, 60, 255})), icc)
	objs := memObjects{"src.jpg": src}
	stub := &deliveryStub{}

	render := func() Rendered {
		t.Helper()
		out, err := (Renderer{Objects: objs, Limits: DefaultLimits(), Delivery: stub}).Render(
			context.Background(), "u1", "src.jpg", Payload{Quality: 90})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Chưa đặt hồ sơ: y hệt như không có tính năng.
	stub.set(nil, nil)
	base := render()
	if stub.gets == 0 {
		t.Error("không đọc hồ sơ giao ảnh")
	}
	// Hồ sơ đã lưu nhưng rỗng: vẫn y hệt từng byte.
	stub.set(&jpegmeta.Metadata{}, nil)
	if empty := render(); !bytes.Equal(empty.Data, base.Data) {
		t.Error("hồ sơ rỗng phải cho ra file y hệt như trước")
	}
	if _, err := jpeg.Decode(bytes.NewReader(base.Data)); err != nil {
		t.Fatalf("bản xuất không có metadata hỏng: %v", err)
	}
	if bytes.Contains(base.Data, []byte("http://ns.adobe.com/xap/1.0/")) {
		t.Fatal("bản xuất không có hồ sơ lại chứa XMP")
	}

	// Có hồ sơ: đủ ba khối, ICC vẫn còn và nằm sau metadata.
	m := sampleDelivery()
	stub.set(m, nil)
	out := render()
	if !bytes.Contains(out.Data, []byte("http://ns.adobe.com/xap/1.0/\x00")) {
		t.Error("thiếu APP1 XMP")
	}
	if !bytes.Contains(out.Data, []byte("Photoshop 3.0\x00")) {
		t.Error("thiếu APP13 IPTC")
	}
	if !bytes.Contains(out.Data, []byte("Exif\x00\x00")) {
		t.Error("thiếu APP1 Exif")
	}
	for _, want := range []string{m.Creator, m.Copyright, m.Email, m.Website, m.LicenseURL} {
		if !bytes.Contains(out.Data, []byte(want)) {
			t.Errorf("file xuất thiếu %q", want)
		}
	}
	if bytes.Count(out.Data, []byte("ICC_PROFILE\x00")) != 1 {
		t.Errorf("ICC profile bị mất hoặc nhân đôi")
	}
	exifAt := bytes.Index(out.Data, []byte("Exif\x00\x00"))
	xmpAt := bytes.Index(out.Data, []byte("http://ns.adobe.com/xap/1.0/\x00"))
	iptcAt := bytes.Index(out.Data, []byte("Photoshop 3.0\x00"))
	iccAt := bytes.Index(out.Data, []byte("ICC_PROFILE\x00"))
	if !(2 < exifAt && exifAt < xmpAt && xmpAt < iptcAt && iptcAt < iccAt) {
		t.Errorf("thứ tự đoạn sai: exif=%d xmp=%d iptc=%d icc=%d", exifAt, xmpAt, iptcAt, iccAt)
	}

	// Ảnh vẫn giải mã được và từng pixel giống hệt bản không metadata.
	before, err := jpeg.Decode(bytes.NewReader(base.Data))
	if err != nil {
		t.Fatal(err)
	}
	after, err := jpeg.Decode(bytes.NewReader(out.Data))
	if err != nil {
		t.Fatalf("bản xuất có metadata không giải mã được: %v", err)
	}
	if before.Bounds() != after.Bounds() {
		t.Fatalf("kích thước đổi: %v → %v", before.Bounds(), after.Bounds())
	}
	for y := 0; y < out.Height; y++ {
		for x := 0; x < out.Width; x++ {
			if before.At(x, y) != after.At(x, y) {
				t.Fatalf("pixel (%d,%d) đổi: %v → %v", x, y, before.At(x, y), after.At(x, y))
			}
		}
	}
}

// Hồ sơ được đọc lúc kết xuất, không phải lúc xếp hàng: sửa hồ sơ trong lúc việc
// đang chờ đọc file thì file nhận được là hồ sơ mới.
func TestWorkerReadsLatestDeliveryProfile(t *testing.T) {
	w := newWorld()
	stub := &deliveryStub{}
	stub.set(nil, nil)
	im := w.add(t, Image{})

	entered := make(chan struct{}, 4)
	gate := make(chan struct{})
	var once sync.Once
	w.open = func(context.Context) error {
		once.Do(func() { entered <- struct{}{} })
		<-gate
		return nil
	}

	cfg := w.config()
	cfg.Delivery = stub
	_, stop := w.start(cfg)
	defer stop()

	id := w.enqueue(t, im, Payload{})
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("worker chưa bắt đầu đọc file")
	}
	m := sampleDelivery()
	stub.set(m, nil)
	close(gate)
	j := w.wait(t, id, StatusDone)
	var res Result
	if err := json.Unmarshal(j.Result, &res); err != nil {
		t.Fatal(err)
	}
	data := w.files[w.stored[0].StorageKey]
	if int64(len(data)) != res.ByteSize {
		t.Errorf("byteSize ghi nhận %d, file %d", res.ByteSize, len(data))
	}
	for _, want := range []string{"http://ns.adobe.com/xap/1.0/\x00", "Photoshop 3.0\x00", m.Email} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("bản xuất thiếu %q — hồ sơ phải được đọc lúc kết xuất", want)
		}
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("bản xuất hỏng: %v", err)
	}
}

func TestWorkerDeliveryProfileErrors(t *testing.T) {
	t.Run("lỗi đọc hồ sơ là lỗi tạm thời", func(t *testing.T) {
		w := newWorld()
		stub := &deliveryStub{}
		stub.set(nil, errors.New("db tạm thời quá tải"))
		im := w.add(t, Image{})
		cfg := w.config()
		cfg.Delivery = stub
		cfg.MaxAttempts = 1
		_, stop := w.start(cfg)
		defer stop()
		j := w.wait(t, w.enqueue(t, im, Payload{}), StatusFailed)
		if !strings.Contains(j.Error, "thử lại sau") || strings.Contains(j.Error, "quá tải") {
			t.Errorf("error = %q, muốn câu tạm thời và không lộ chi tiết", j.Error)
		}
		if len(w.stored) != 0 {
			t.Errorf("không được ghi asset khi chưa đọc được hồ sơ")
		}
	})
	t.Run("hồ sơ quá dài là lỗi vĩnh viễn có cách sửa", func(t *testing.T) {
		w := newWorld()
		stub := &deliveryStub{}
		stub.set(&jpegmeta.Metadata{Creator: strings.Repeat("a", 70000)}, nil)
		im := w.add(t, Image{})
		cfg := w.config()
		cfg.Delivery = stub
		_, stop := w.start(cfg)
		defer stop()
		j := w.wait(t, w.enqueue(t, im, Payload{}), StatusFailed)
		if j.Attempts != 1 || !strings.Contains(j.Error, "quá dài") || !strings.Contains(j.Error, "Cài đặt") {
			t.Errorf("attempts=%d error=%q", j.Attempts, j.Error)
		}
		if len(w.stored) != 0 {
			t.Errorf("không được ghi asset hỏng")
		}
	})
}
