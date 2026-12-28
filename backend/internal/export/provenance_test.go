package export

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/jpegmeta"
	"github.com/hauph/camera/backend/internal/provenance"
)

func testKeyring(t *testing.T, b byte) *provenance.Keyring {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = b + byte(i)
	}
	kr, err := provenance.NewKeyring(key)
	if err != nil {
		t.Fatal(err)
	}
	return kr
}

func TestWorkerSignsExportAndVerifies(t *testing.T) {
	kr := testKeyring(t, 1)
	w := newWorld()
	im := w.add(t, Image{})
	stub := &deliveryStub{}
	stub.set(sampleDelivery(), nil)
	stub.setProvenance(true)
	cfg := w.config()
	cfg.Delivery = stub
	cfg.Provenance = kr
	_, stop := w.start(cfg)
	defer stop()

	j := w.wait(t, w.enqueue(t, im, Payload{Quality: 90, LongEdge: 32}), StatusDone)
	var res Result
	if err := json.Unmarshal(j.Result, &res); err != nil || res.ByteSize <= 0 {
		t.Fatalf("result = %s, %v", j.Result, err)
	}
	data := w.files[w.stored[0].StorageKey]
	if int64(len(data)) != res.ByteSize {
		t.Errorf("byteSize %d, file %d", res.ByteSize, len(data))
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("ảnh có chữ ký phải mở được bình thường: %v", err)
	}
	// Metadata giao ảnh vẫn còn cùng với đoạn chữ ký.
	for _, want := range []string{"Exif\x00\x00", "http://ns.adobe.com/xap/1.0/\x00", "Photoshop 3.0\x00", "Nguyễn Văn Ảnh"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("bản xuất thiếu %q", want)
		}
	}

	got := kr.VerifyImage(data)
	if !got.Valid || got.Reason != provenance.ReasonOK || got.Manifest == nil {
		t.Fatalf("xác minh bản xuất có chữ ký: %+v", got)
	}
	m := got.Manifest
	if m.Studio != sampleDelivery().Creator ||
		m.Session != provenance.PublicCode(im.SessionID) ||
		m.Image != provenance.PublicCode(im.ID) ||
		m.KeyID != kr.KeyID() || m.Algorithm != provenance.Algorithm {
		t.Errorf("manifest = %+v", m)
	}
	if _, err := time.Parse(time.RFC3339, m.ExportedAt); err != nil {
		t.Errorf("exportedAt không phải RFC3339: %q", m.ExportedAt)
	}
	// Không nhét email hay tên file vào manifest.
	if bytes.Contains([]byte(m.Studio+m.Session+m.Image), []byte("anh@studio.vn")) {
		t.Errorf("manifest lộ dữ liệu riêng: %+v", m)
	}
}

func TestWorkerProvenanceToggleAndMissingKey(t *testing.T) {
	kr := testKeyring(t, 2)
	for _, tc := range []struct {
		name   string
		toggle bool
		keys   *provenance.Keyring
	}{
		{"tắt công tắc dù có khoá", false, kr},
		{"bật công tắc nhưng máy chủ thiếu khoá", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			im := w.add(t, Image{})
			stub := &deliveryStub{}
			stub.set(sampleDelivery(), nil)
			stub.setProvenance(tc.toggle)
			cfg := w.config()
			cfg.Delivery = stub
			cfg.Provenance = tc.keys
			_, stop := w.start(cfg)
			defer stop()
			w.wait(t, w.enqueue(t, im, Payload{Quality: 90}), StatusDone)
			data := w.files[w.stored[0].StorageKey]
			if bytes.Contains(data, []byte(provenance.SegmentPrefix)) {
				t.Fatal("không được nhúng đoạn chữ ký")
			}
			if res := kr.VerifyImage(data); res.Valid || res.Reason != provenance.ReasonNoSignature {
				t.Errorf("phải báo không có chữ ký, không bịa chữ ký giả: %+v", res)
			}
		})
	}
	// Hồ sơ chỉ bật chữ ký, không có trường chữ nào: vẫn ký được (studio rỗng).
	w := newWorld()
	im := w.add(t, Image{})
	stub := &deliveryStub{}
	stub.set(nil, nil)
	stub.setProvenance(true)
	cfg := w.config()
	cfg.Delivery = stub
	cfg.Provenance = kr
	_, stop := w.start(cfg)
	defer stop()
	w.wait(t, w.enqueue(t, im, Payload{Quality: 90}), StatusDone)
	res := kr.VerifyImage(w.files[w.stored[0].StorageKey])
	if !res.Valid || res.Manifest == nil || res.Manifest.Studio != "" {
		t.Errorf("chỉ bật chữ ký: %+v", res)
	}
	if bytes.Contains(w.files[w.stored[0].StorageKey], []byte("Exif\x00\x00")) {
		t.Error("không có hồ sơ chữ thì không được thêm EXIF")
	}
}

func TestWorkerSignsRecipeVariant(t *testing.T) {
	kr := testKeyring(t, 3)
	w := newWorld()
	im := w.add(t, Image{Filename: "DSC_0001.NEF"})
	stub := &deliveryStub{}
	stub.set(sampleDelivery(), nil)
	stub.setProvenance(true)
	cfg := w.config()
	cfg.Delivery = stub
	cfg.Provenance = kr
	_, stop := w.start(cfg)
	defer stop()

	runID := ids.New()
	j := w.wait(t, w.enqueue(t, im, Payload{
		Quality: 80, LongEdge: 32, RunID: runID, RecipeID: "r1",
		Folder: "Bản in", OutputName: "DSC_0001.jpg",
	}), StatusDone)
	var res Result
	if err := json.Unmarshal(j.Result, &res); err != nil || res.StorageKey == "" {
		t.Fatalf("result = %s, %v", j.Result, err)
	}
	data := w.files[res.StorageKey]
	got := kr.VerifyImage(data)
	if !got.Valid || got.Manifest == nil || got.Manifest.Image != provenance.PublicCode(im.ID) ||
		got.Manifest.Session != provenance.PublicCode(im.SessionID) {
		t.Errorf("bản ZIP công thức xuất phải có chữ ký: %+v", got)
	}
}

func TestRendererProvenanceDeterministic(t *testing.T) {
	kr := testKeyring(t, 4)
	w := newWorld()
	im := w.add(t, Image{})
	stub := &deliveryStub{}
	stub.set(sampleDelivery(), nil)
	stub.setProvenance(true)
	at := time.Date(2026, 12, 28, 7, 0, 0, 0, time.UTC)
	r := Renderer{
		Objects: w, Limits: DefaultLimits(), Delivery: stub, Provenance: kr,
		Now: func() time.Time { return at },
	}
	p := Payload{Quality: 90, LongEdge: 32, ImageID: im.ID, SessionID: im.SessionID}
	a, err := r.Render(context.Background(), w.user, im.Assets["preview"], p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := r.Render(context.Background(), w.user, im.Assets["preview"], p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Data, b.Data) {
		t.Fatal("cùng ảnh, cùng khoá, cùng giờ xuất phải ra đúng từng byte")
	}
	res := kr.VerifyImage(a.Data)
	if !res.Valid || res.Manifest == nil || res.Manifest.ExportedAt != "2026-12-28T07:00:00Z" {
		t.Errorf("verify: %+v", res)
	}

	// Sửa hồ sơ chữ (không phải manifest) rồi xuất lại: chữ ký vẫn hợp lệ vì digest theo pixel.
	stub.set(&jpegmeta.Metadata{Creator: "Tên khác"}, nil)
	c, err := r.Render(context.Background(), w.user, im.Assets["preview"], p)
	if err != nil {
		t.Fatal(err)
	}
	if res := kr.VerifyImage(c.Data); !res.Valid || res.Manifest == nil || res.Manifest.Studio != "Tên khác" {
		t.Errorf("đổi hồ sơ chữ lúc kết xuất: %+v", res)
	}
}
