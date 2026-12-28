package provenance_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/jpegmeta"
	"github.com/hauph/camera/backend/internal/provenance"
)

// Khoá giả cho test — không phải khoá thật, chỉ là 32 byte cố định.
func fakeKey(b byte) []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = b + byte(i)
	}
	return k
}

func gradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(30 + x*5), uint8(60 + y*7), uint8(100 + (x+y)%80), 255})
		}
	}
	return img
}

func encode(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var fixedTime = time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)

func signed(t *testing.T, kr *provenance.Keyring, jpg []byte, studio, sessionID, imageID string) []byte {
	t.Helper()
	digest, err := provenance.DigestJPEG(jpg)
	if err != nil {
		t.Fatal(err)
	}
	m, err := kr.Build(studio, sessionID, imageID, fixedTime, digest)
	if err != nil {
		t.Fatal(err)
	}
	out, err := provenance.Embed(jpg, m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSignVerifyAndDeterministic(t *testing.T) {
	kr, err := provenance.NewKeyring(fakeKey(1))
	if err != nil {
		t.Fatal(err)
	}
	if !kr.Active() || len(kr.KeyID()) != 8 {
		t.Fatalf("keyring không hoạt động: %q", kr.KeyID())
	}
	plain := encode(t, gradient(32, 24))
	signedBytes := signed(t, kr, plain, "Studio Ảnh Việt", "sess-id-1", "image-id-1")

	// Digest không phụ thuộc metadata: file gốc và file đã chèn manifest cùng digest.
	d1, err := provenance.DigestJPEG(plain)
	if err != nil {
		t.Fatal(err)
	}
	d2, err := provenance.DigestJPEG(signedBytes)
	if err != nil {
		t.Fatal(err)
	}
	if d1 != d2 || len(d1) != 64 || d1 != strings.ToLower(d1) {
		t.Errorf("digest không ổn định hoặc sai dạng: %q vs %q", d1, d2)
	}

	res := kr.VerifyImage(signedBytes)
	if !res.Valid || res.Reason != provenance.ReasonOK || res.Manifest == nil {
		t.Fatalf("ảnh có chữ ký phải hợp lệ: %+v", res)
	}
	m := res.Manifest
	if m.Version != provenance.Version || m.Algorithm != provenance.Algorithm ||
		m.KeyID != kr.KeyID() || m.Studio != "Studio Ảnh Việt" ||
		m.Session != provenance.PublicCode("sess-id-1") || m.Image != provenance.PublicCode("image-id-1") ||
		m.Digest != d1 || m.ExportedAt != "2026-12-28T09:30:00Z" || m.DigestKind != provenance.DigestKind {
		t.Errorf("manifest công khai = %+v", m)
	}
	// Không trả chữ ký hay thông tin nội bộ trong manifest công khai.
	if strings.Contains(strings.ToLower(m.Studio), "email") {
		t.Errorf("studio lạ: %q", m.Studio)
	}

	// Cùng đầu vào + cùng khoá + cùng thời điểm → cùng manifest và cùng từng byte.
	again := signed(t, kr, plain, "Studio Ảnh Việt", "sess-id-1", "image-id-1")
	if !bytes.Equal(signedBytes, again) {
		t.Error("ký lại cùng đầu vào phải ra đúng từng byte")
	}
	rawA, foundA, err := provenance.Extract(signedBytes)
	if err != nil || !foundA {
		t.Fatalf("Extract: %v found=%v", err, foundA)
	}
	rawB, _, err := provenance.Extract(again)
	if err != nil || rawA != rawB {
		t.Errorf("manifest không tất định: %+v vs %+v (%v)", rawA, rawB, err)
	}

	// Chèn lại lên chính file đã ký vẫn ra cùng file (thay đoạn cũ, không cộng dồn).
	reembedded, err := provenance.Embed(signedBytes, rawA)
	if err != nil || !bytes.Equal(reembedded, signedBytes) {
		t.Errorf("Embed lần hai phải thay đoạn cũ: %v", err)
	}

	// Ghi lại metadata giao ảnh (EXIF/XMP/IPTC) không làm mất hiệu lực.
	withMeta, err := jpegmeta.Insert(signedBytes, jpegmeta.Metadata{
		Creator: "Nguyễn Văn Ảnh", Copyright: "© 2026", Email: "anh@studio.vn",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res := kr.VerifyImage(withMeta); !res.Valid || res.Manifest == nil || res.Manifest.Digest != d1 {
		t.Errorf("ghi thêm metadata làm hỏng chữ ký: %+v", res)
	}
	// Đổi thứ tự đoạn (chèn manifest lại sau metadata) vẫn hợp lệ vì digest theo pixel.
	withMeta2 := signed(t, kr, withMeta, "Studio Ảnh Việt", "sess-id-1", "image-id-1")
	if res := kr.VerifyImage(withMeta2); !res.Valid {
		t.Errorf("chèn lại manifest sau metadata: %+v", res)
	}
}

func TestDetectModifiedPixel(t *testing.T) {
	kr, _ := provenance.NewKeyring(fakeKey(2))
	src := gradient(32, 24)
	plain := encode(t, src)
	signedBytes := signed(t, kr, plain, "Studio", "s", "i")
	raw, found, err := provenance.Extract(signedBytes)
	if err != nil || !found {
		t.Fatalf("Extract: %v %v", err, found)
	}

	// Sửa đúng một pixel rồi giữ nguyên manifest cũ: chữ ký còn, digest không còn khớp.
	changed := gradient(32, 24)
	changed.SetRGBA(7, 5, color.RGBA{1, 2, 3, 255})
	edited := encode(t, changed)
	tampered, err := provenance.Embed(edited, raw)
	if err != nil {
		t.Fatal(err)
	}
	if res := kr.VerifyImage(tampered); res.Valid || res.Reason != provenance.ReasonModified || res.Manifest != nil {
		t.Errorf("sửa 1 pixel phải báo modified: %+v", res)
	}
	// Sửa manifest cho digest khớp ảnh mới nhưng không có khoá thì chữ ký sai.
	if err := kr.Sign(&raw); err != nil {
		t.Fatal(err)
	}
	raw.Digest, _ = provenance.DigestJPEG(edited)
	resigned, _ := provenance.Embed(edited, raw)
	if res := kr.VerifyImage(resigned); res.Valid || res.Reason != provenance.ReasonBadSignature {
		t.Errorf("đổi digest mà không ký lại phải bad_signature: %+v", res)
	}
}

func TestDetectNoSignatureAndCorrupt(t *testing.T) {
	kr, _ := provenance.NewKeyring(fakeKey(3))
	plain := encode(t, gradient(24, 16))
	res := kr.VerifyImage(plain)
	if res.Valid || res.Reason != provenance.ReasonNoSignature || res.Manifest != nil {
		t.Errorf("ảnh không dấu: %+v", res)
	}
	if res := kr.VerifyImage([]byte("GIF89a-không-phải-jpeg")); res.Valid || res.Reason != provenance.ReasonCorrupt {
		t.Errorf("không phải JPEG: %+v", res)
	}
	if res := kr.VerifyImage([]byte{0xFF, 0xD8, 0xFF, 0x00, 0x01}); res.Valid || res.Reason != provenance.ReasonCorrupt {
		t.Errorf("JPEG hỏng: %+v", res)
	}
	signedBytes := signed(t, kr, plain, "Studio", "s", "i")
	truncated := signedBytes[:len(signedBytes)/2]
	if res := kr.VerifyImage(truncated); res.Valid || res.Reason != provenance.ReasonCorrupt {
		t.Errorf("JPEG cụt phải corrupt: %+v", res)
	}
}

func TestDetectMetadataTamper(t *testing.T) {
	kr, _ := provenance.NewKeyring(fakeKey(4))
	plain := encode(t, gradient(24, 16))
	signedBytes := signed(t, kr, plain, "Studio Ảnh", "s", "i")

	// Sửa năm xuất trong manifest: JSON vẫn đọc được, chữ ký không còn khớp.
	tampered := bytes.Replace(signedBytes, []byte(`"exportedAt":"2026-12-28T09:30:00Z"`),
		[]byte(`"exportedAt":"2025-12-28T09:30:00Z"`), 1)
	if bytes.Equal(tampered, signedBytes) {
		t.Fatal("không tìm thấy exportedAt trong manifest để sửa")
	}
	if res := kr.VerifyImage(tampered); res.Valid || res.Reason != provenance.ReasonBadSignature {
		t.Errorf("sửa manifest phải bad_signature: %+v", res)
	}
	// Sửa studio (cùng độ dài) cũng phải bị bắt.
	tampered = bytes.Replace(signedBytes, []byte("Studio Ảnh"), []byte("Studjo Ảnh"), 1)
	if res := kr.VerifyImage(tampered); res.Valid || res.Reason != provenance.ReasonBadSignature {
		t.Errorf("sửa studio phải bad_signature: %+v", res)
	}
	// Manifest hỏng cú pháp JSON (cùng độ dài để không lệch đoạn phía sau).
	corruptManifest := bytes.Replace(signedBytes, []byte(`"Studio Ảnh"`), []byte(`""tudio Ảnh"`), 1)
	if bytes.Equal(corruptManifest, signedBytes) {
		t.Fatal("không tìm thấy studio trong manifest để sửa")
	}
	if res := kr.VerifyImage(corruptManifest); res.Valid || res.Reason != provenance.ReasonBadManifest {
		t.Errorf("manifest hỏng: %+v", res)
	}
	// Phiên bản lạ.
	raw, _, err := provenance.Extract(signedBytes)
	if err != nil {
		t.Fatal(err)
	}
	raw.Version = 2
	badVer, _ := provenance.Embed(plain, raw)
	if res := kr.VerifyImage(badVer); res.Valid || res.Reason != provenance.ReasonBadManifest {
		t.Errorf("phiên bản lạ: %+v", res)
	}
	// Hai đoạn manifest trong cùng phần đầu: không đoán bản nào đúng.
	at := bytes.Index(signedBytes, []byte(provenance.SegmentPrefix))
	if at < 4 {
		t.Fatal("không tìm thấy đoạn manifest")
	}
	segStart := at - 4 // FF E3 + 2 byte độ dài
	n := int(signedBytes[segStart+2])<<8 | int(signedBytes[segStart+3])
	seg := signedBytes[segStart : segStart+2+n]
	dup := append([]byte{}, signedBytes[:2]...)
	dup = append(dup, seg...)
	dup = append(dup, signedBytes[2:]...)
	if res := kr.VerifyImage(dup); res.Valid || res.Reason != provenance.ReasonBadManifest {
		t.Errorf("hai manifest phải bad_manifest: %+v", res)
	}
}

func TestWrongKeyAndRotation(t *testing.T) {
	oldKey, _ := provenance.NewKeyring(fakeKey(10))
	newKey := fakeKey(20)
	plain := encode(t, gradient(16, 16))
	oldSigned := signed(t, oldKey, plain, "Studio", "s", "i")

	// Khoá khác không giả được chữ ký.
	wrong, _ := provenance.NewKeyring(fakeKey(30))
	if res := wrong.VerifyImage(oldSigned); res.Valid || res.Reason != provenance.ReasonBadSignature {
		t.Errorf("khoá khác phải bad_signature: %+v", res)
	}
	// Xoay khoá: khoá mới ký ảnh mới, khoá cũ vẫn xác minh được ảnh cũ.
	rotated, err := provenance.NewKeyring(newKey, fakeKey(10))
	if err != nil {
		t.Fatal(err)
	}
	if rotated.KeyID() == oldKey.KeyID() {
		t.Fatal("kid của khoá mới không được trùng khoá cũ")
	}
	if res := rotated.VerifyImage(oldSigned); !res.Valid || res.Manifest == nil || res.Manifest.KeyID != oldKey.KeyID() {
		t.Errorf("khoá cũ trong Previous phải xác minh được: %+v", res)
	}
	newSigned := signed(t, rotated, plain, "Studio", "s", "i")
	raw, _, _ := provenance.Extract(newSigned)
	if raw.KeyID != rotated.KeyID() {
		t.Errorf("ảnh mới phải ký bằng khoá hiện tại: %q vs %q", raw.KeyID, rotated.KeyID())
	}
	if res := rotated.VerifyImage(newSigned); !res.Valid || res.Manifest == nil || res.Manifest.KeyID != rotated.KeyID() {
		t.Errorf("ảnh ký bằng khoá mới: %+v", res)
	}
	// Bỏ khoá cũ thì ảnh cũ không còn xác minh được.
	newOnly, _ := provenance.NewKeyring(newKey)
	if res := newOnly.VerifyImage(oldSigned); res.Valid || res.Reason != provenance.ReasonBadSignature {
		t.Errorf("bỏ khoá cũ phải bad_signature: %+v", res)
	}
}

func TestKeyParsingAndHelpers(t *testing.T) {
	key := fakeKey(5)
	b64 := base64.StdEncoding.EncodeToString(key)
	got, err := provenance.ParseKey(" " + b64 + " ")
	if err != nil || !bytes.Equal(got, key) {
		t.Errorf("ParseKey: %v %x", err, got)
	}
	if _, err := provenance.ParseKey(""); err == nil {
		t.Error("khoá rỗng phải lỗi")
	}
	if _, err := provenance.ParseKey(base64.StdEncoding.EncodeToString(key[:16])); err == nil {
		t.Error("khoá ngắn phải lỗi")
	}
	if _, err := provenance.NewKeyring(key[:31]); err == nil {
		t.Error("NewKeyring phải từ chối khoá sai độ dài")
	}
	k2 := fakeKey(6)
	list, err := provenance.ParseKeyList(b64 + " , " + base64.StdEncoding.EncodeToString(k2))
	if err != nil || len(list) != 2 || !bytes.Equal(list[1], k2) {
		t.Errorf("ParseKeyList: %v %d", err, len(list))
	}
	if list, err := provenance.ParseKeyList(" , "); err != nil || len(list) != 0 {
		t.Errorf("danh sách rỗng: %v %d", err, len(list))
	}

	var nilRing *provenance.Keyring
	if nilRing.Active() || nilRing.KeyID() != "" {
		t.Error("Keyring nil phải không hoạt động")
	}
	if _, err := nilRing.Build("a", "b", "c", fixedTime, strings.Repeat("0", 64)); err == nil {
		t.Error("Build không có khoá phải lỗi")
	}

	c1, c2 := provenance.PublicCode("session-uuid-1"), provenance.PublicCode("session-uuid-2")
	if len(c1) != 8 || c1 == c2 || c1 != provenance.PublicCode("session-uuid-1") {
		t.Errorf("PublicCode: %q %q", c1, c2)
	}
	if _, err := hex.DecodeString(c1); err != nil {
		t.Errorf("PublicCode không phải hex: %v", err)
	}
	if provenance.PublicCode("") != "" {
		t.Error("PublicCode rỗng phải rỗng")
	}

	if got := provenance.CleanStudio("  Studio\u0000 Ảnh\n "); got != "Studio Ảnh" {
		t.Errorf("CleanStudio = %q", got)
	}
	if got := provenance.CleanStudio(strings.Repeat("ệ", 150)); len([]rune(got)) != 100 {
		t.Errorf("CleanStudio phải cắt còn 100 ký tự: %d", len([]rune(got)))
	}

	// Ảnh không phải JPEG bị từ chối ở DigestJPEG/Extract.
	if _, err := provenance.DigestJPEG([]byte("không phải ảnh")); err == nil {
		t.Error("DigestJPEG phải từ chối dữ liệu lạ")
	}
	if _, _, err := provenance.Extract([]byte("không phải ảnh")); err == nil {
		t.Error("Extract phải từ chối dữ liệu lạ")
	}
	// JPEG khai kích thước khổng lồ bị chặn trước khi giải mã.
	bomb := []byte{
		0xFF, 0xD8,
		0xFF, 0xC0, 0x00, 0x11, 0x08, 0xFF, 0xFF, 0xFF, 0xFF, 0x03,
		0x01, 0x11, 0x00, 0x02, 0x11, 0x00, 0x03, 0x11, 0x00,
		0xFF, 0xDA, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3F, 0x00,
	}
	if _, err := provenance.DigestJPEG(bomb); err == nil {
		t.Error("bom giải nén phải bị từ chối")
	}
}
