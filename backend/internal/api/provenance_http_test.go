package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/provenance"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func testProvenanceKeyring(t *testing.T, b byte) *provenance.Keyring {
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

func tinyProvenanceJPEG(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			im.SetRGBA(x, y, color.RGBA{uint8(40 + x*4), uint8(60 + y*5), 120, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, im, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func signTinyJPEG(t *testing.T, kr *provenance.Keyring, jpg []byte, studio string) []byte {
	t.Helper()
	digest, err := provenance.DigestJPEG(jpg)
	if err != nil {
		t.Fatal(err)
	}
	m, err := kr.Build(studio, ids.New(), ids.New(), time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC), digest)
	if err != nil {
		t.Fatal(err)
	}
	out, err := provenance.Embed(jpg, m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newProvenanceServer(t *testing.T, kr *provenance.Keyring, logBuf *bytes.Buffer) (http.Handler, *Server) {
	t.Helper()
	var log *slog.Logger
	if logBuf != nil {
		log = slog.New(slog.NewTextHandler(logBuf, nil))
	} else {
		log = slog.New(slog.DiscardHandler)
	}
	s := New(memory.New(ids.New, time.Now),
		auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{}, time.Now),
		StorageDeps{}, log)
	if kr != nil {
		s.SetProvenance(kr)
	}
	return s.Routes(), s
}

func verifyBody(jpg []byte) map[string]any {
	return map[string]any{"imageBase64": base64.StdEncoding.EncodeToString(jpg)}
}

func TestVerifyProvenanceHTTP(t *testing.T) {
	kr := testProvenanceKeyring(t, 7)
	var logs bytes.Buffer
	h, _ := newProvenanceServer(t, kr, &logs)
	a := signUpAs(t, h, "a@example.com")
	b := signUpAs(t, h, "b@example.com")
	logs.Reset() // bỏ log đăng ký; chỉ kiểm những gì endpoint xác minh ghi

	signed := signTinyJPEG(t, kr, tinyProvenanceJPEG(t), "Studio Ảnh Việt")
	unsigned := tinyProvenanceJPEG(t)

	// Chưa đăng nhập: 401.
	if rec := do(t, h, "POST", "/v1/provenance/verify", verifyBody(signed)); rec.Code != http.StatusUnauthorized {
		t.Errorf("không token: %d, muốn 401", rec.Code)
	}
	// Thiếu khoá cấu hình: 501 not_configured.
	off, _ := newProvenanceServer(t, nil, nil)
	offUser := signUpAs(t, off, "off@example.com")
	if rec := offUser.do(t, "POST", "/v1/provenance/verify", verifyBody(signed)); rec.Code != http.StatusNotImplemented {
		t.Errorf("chưa cấu hình: %d %s, muốn 501", rec.Code, rec.Body.String())
	} else if got := decodeInto[protocol.ErrorResponse](t, rec); got.Code != protocol.ErrCodeNotConfigured {
		t.Errorf("chưa cấu hình: mã %q", got.Code)
	}

	// Hợp lệ: trả đúng thông tin công khai trong manifest, không có chữ ký hay dữ liệu khác.
	rec := a.do(t, "POST", "/v1/provenance/verify", verifyBody(signed))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("verify: %d %s", rec.Code, rec.Body.String())
	}
	res := decodeInto[provenance.VerifyResult](t, rec)
	if !res.Valid || res.Reason != provenance.ReasonOK || res.Message == "" || res.Manifest == nil {
		t.Fatalf("kết quả: %+v", res)
	}
	if res.Manifest.Studio != "Studio Ảnh Việt" || res.Manifest.ExportedAt != "2026-12-28T08:00:00Z" ||
		len(res.Manifest.Session) != 8 || len(res.Manifest.Image) != 8 || res.Manifest.KeyID != kr.KeyID() {
		t.Errorf("manifest công khai: %+v", res.Manifest)
	}
	body := rec.Body.String()
	for _, unwanted := range []string{`"sig"`, `"email"`, "a@example.com"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("phản hồi lộ %q: %s", unwanted, body)
		}
	}
	// Người dùng khác xác minh cùng ảnh: cùng kết quả công khai, không lộ dữ liệu tài khoản a.
	recB := b.do(t, "POST", "/v1/provenance/verify", verifyBody(signed))
	if recB.Code != http.StatusOK || recB.Body.String() != body {
		t.Errorf("kết quả khác theo tài khoản hoặc lộ dữ liệu: %d %s", recB.Code, recB.Body.String())
	}

	// Ảnh không có chữ ký.
	if got := decodeInto[provenance.VerifyResult](t, a.do(t, "POST", "/v1/provenance/verify", verifyBody(unsigned))); got.Valid || got.Reason != provenance.ReasonNoSignature || got.Message == "" || got.Manifest != nil {
		t.Errorf("không dấu: %+v", got)
	}
	// Sửa metadata manifest: chữ ký sai.
	tampered := bytes.Replace(signed, []byte(`"exportedAt":"2026-12-28T08:00:00Z"`),
		[]byte(`"exportedAt":"2025-12-28T08:00:00Z"`), 1)
	if bytes.Equal(tampered, signed) {
		t.Fatal("không tìm thấy exportedAt để sửa")
	}
	if got := decodeInto[provenance.VerifyResult](t, a.do(t, "POST", "/v1/provenance/verify", verifyBody(tampered))); got.Valid || got.Reason != provenance.ReasonBadSignature {
		t.Errorf("sửa manifest: %+v", got)
	}
	// Sửa pixel rồi giữ manifest cũ: digest không khớp.
	raw, found, err := provenance.Extract(signed)
	if err != nil || !found {
		t.Fatalf("Extract: %v %v", err, found)
	}
	im := image.NewRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			im.SetRGBA(x, y, color.RGBA{uint8(40 + x*4), uint8(60 + y*5), 120, 255})
		}
	}
	im.SetRGBA(1, 1, color.RGBA{250, 250, 250, 255})
	var changed bytes.Buffer
	if err := jpeg.Encode(&changed, im, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	modified, err := provenance.Embed(changed.Bytes(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeInto[provenance.VerifyResult](t, a.do(t, "POST", "/v1/provenance/verify", verifyBody(modified))); got.Valid || got.Reason != provenance.ReasonModified {
		t.Errorf("sửa pixel: %+v", got)
	}
	// Ảnh hỏng: 200 valid=false reason corrupt (JPEG magic đúng nhưng không giải mã được).
	if got := decodeInto[provenance.VerifyResult](t, a.do(t, "POST", "/v1/provenance/verify", verifyBody([]byte{0xFF, 0xD8, 0xFF, 0x00, 0x11}))); got.Valid || got.Reason != provenance.ReasonCorrupt {
		t.Errorf("ảnh hỏng: %+v", got)
	}

	// Đầu vào sai: 400.
	for name, body := range map[string]string{
		"thiếu imageBase64": `{}`,
		"base64 hỏng":       `{"imageBase64":"***"}`,
		"trường lạ":         `{"imageBase64":"x","x":1}`,
		"thừa dữ liệu":      `{"imageBase64":"x"}{}`,
		"sai định dạng":     `{"imageBase64":"` + base64.StdEncoding.EncodeToString([]byte("GIF89a")) + `"}`,
	} {
		r := doRaw(t, a, "POST", "/v1/provenance/verify", body)
		if r.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, muốn 400", name, r.Code, r.Body.String())
			continue
		}
		if got := decodeInto[protocol.ErrorResponse](t, r); got.Code != protocol.ErrCodeInvalidInput {
			t.Errorf("%s: mã %q", name, got.Code)
		}
	}
	// Sai Content-Type: 400.
	if rec := doRawCT(t, a, "POST", "/v1/provenance/verify",
		`{"imageBase64":"`+base64.StdEncoding.EncodeToString(signed)+`"}`, "text/plain"); rec.Code != http.StatusBadRequest {
		t.Errorf("sai Content-Type: %d %s, muốn 400", rec.Code, rec.Body.String())
	}

	// Không ghi log ảnh, chữ ký hay nội dung manifest.
	if logs.Len() != 0 {
		t.Errorf("log không được có nội dung ảnh/chữ ký: %s", logs.String())
	}
}

func TestVerifyProvenanceLimitsAndRate(t *testing.T) {
	kr := testProvenanceKeyring(t, 9)
	h, srv := newProvenanceServer(t, kr, nil)
	a := signUpAs(t, h, "limit@example.com")
	b := signUpAs(t, h, "other@example.com")
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	srv.provGate.now = func() time.Time { return now }

	// Body quá lớn: 413.
	hugeBody := `{"imageBase64":"` + strings.Repeat("A", provenanceMaxBodyBytes+10) + `"}`
	r := doRaw(t, a, "POST", "/v1/provenance/verify", hugeBody)
	if r.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("body quá lớn: %d %s, muốn 413", r.Code, r.Body.String())
	}
	// Ảnh giải mã vượt 32 MB: 413 (chặn theo độ dài base64 trước khi giải).
	tooBig := base64.StdEncoding.EncodeToString(make([]byte, provenance.MaxImageBytes+8))
	r = a.do(t, "POST", "/v1/provenance/verify", map[string]any{"imageBase64": tooBig})
	if r.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("ảnh > 32 MB: %d %s, muốn 413", r.Code, r.Body.String())
	}

	// Hết lượt trong cửa sổ: 429 kèm Retry-After; tài khoản khác không bị khoá lây.
	// hai lượt 413 ở trên đã bị tính vào bộ đếm (chặn trước khi giải mã là chủ ý).
	for i := 2; i < provenanceMaxPerOwner; i++ {
		a.do(t, "POST", "/v1/provenance/verify", map[string]any{})
	}
	r = doRaw(t, a, "POST", "/v1/provenance/verify", `{}`)
	if r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" {
		t.Errorf("rate limit: %d %q %s", r.Code, r.Header().Get("Retry-After"), r.Body.String())
	} else if got := decodeInto[protocol.ErrorResponse](t, r); got.Code != protocol.ErrCodeRateLimited {
		t.Errorf("mã rate limit: %q", got.Code)
	}
	if rec := b.do(t, "POST", "/v1/provenance/verify", map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Errorf("tài khoản khác bị khoá lây: %d", rec.Code)
	}
	now = now.Add(provenanceWindow + time.Second)
	if rec := a.do(t, "POST", "/v1/provenance/verify", map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Errorf("hết cửa sổ phải thử lại được: %d", rec.Code)
	}

	// Đầy chỗ giải mã đồng thời: 429, không xếp hàng vô hạn.
	for i := 0; i < provenanceConcurrency; i++ {
		srv.provGate.slots <- struct{}{}
	}
	defer func() {
		for i := 0; i < provenanceConcurrency; i++ {
			<-srv.provGate.slots
		}
	}()
	c := signUpAs(t, h, "busy@example.com")
	r = doRaw(t, c, "POST", "/v1/provenance/verify",
		`{"imageBase64":"`+base64.StdEncoding.EncodeToString(tinyProvenanceJPEG(t))+`"}`)
	if r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" {
		t.Errorf("đầy chỗ: %d %q %s", r.Code, r.Header().Get("Retry-After"), r.Body.String())
	}
}

// TestExportSignsAndVerifyEndToEnd đi trọn HTTP → worker → file ghi lên Drive →
// endpoint xác minh, với công tắc bật trong hồ sơ giao ảnh.
func TestExportSignsAndVerifyEndToEnd(t *testing.T) {
	kr := testProvenanceKeyring(t, 11)
	d := newDriveWorld(t, kr)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.export.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	d.brighten()
	p := fullProfile()
	p.Provenance = true
	if rec := d.owner.do(t, "PUT", "/v1/me/delivery-profile", p); rec.Code != http.StatusOK {
		t.Fatalf("PUT hồ sơ: %d %s", rec.Code, rec.Body.String())
	}
	// Công tắc được lưu đọc lại.
	if got := decodeInto[delivery.Profile](t, d.owner.do(t, "GET", "/v1/me/delivery-profile", nil)); !got.Provenance || got.Creator != p.Creator {
		t.Fatalf("hồ sơ đọc lại: %+v", got)
	}
	if status, msg := d.runExport(); status != "done" {
		t.Fatalf("xuất hỏng: %s", msg)
	}
	data := d.objects["ban-xuat"]
	rec := d.owner.do(t, "POST", "/v1/provenance/verify", verifyBody(data))
	if rec.Code != http.StatusOK {
		t.Fatalf("verify: %d %s", rec.Code, rec.Body.String())
	}
	res := decodeInto[provenance.VerifyResult](t, rec)
	if !res.Valid || res.Manifest == nil || res.Manifest.Studio != p.Creator {
		t.Fatalf("bản xuất phải xác minh được: %+v", res)
	}
	if res.Manifest.Session != provenance.PublicCode(d.sess) || res.Manifest.Image != provenance.PublicCode(d.image) {
		t.Errorf("mã buổi/ảnh: %+v", res.Manifest)
	}
	// Ảnh gốc (preview chưa xuất) không có chữ ký.
	orig := d.owner.do(t, "POST", "/v1/provenance/verify", verifyBody(d.objects["anh-xem-truoc"]))
	origRes := decodeInto[provenance.VerifyResult](t, orig)
	if origRes.Valid || origRes.Reason != provenance.ReasonNoSignature {
		t.Errorf("ảnh gốc: %+v", origRes)
	}
	// Công tắc mặc định tắt ở thế giới mới: bản xuất không mang chữ ký dù có khoá.
	d2 := newDriveWorld(t, kr)
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() { d2.export.Run(ctx2); close(done2) }()
	t.Cleanup(func() { cancel2(); <-done2 })
	d2.brighten()
	if rec := d2.owner.do(t, "PUT", "/v1/me/delivery-profile", fullProfile()); rec.Code != http.StatusOK {
		t.Fatalf("PUT hồ sơ mặc định: %d %s", rec.Code, rec.Body.String())
	}
	if status, msg := d2.runExport(); status != "done" {
		t.Fatalf("xuất mặc định hỏng: %s", msg)
	}
	if got := decodeInto[provenance.VerifyResult](t, d2.owner.do(t, "POST", "/v1/provenance/verify", verifyBody(d2.objects["ban-xuat"]))); got.Valid || got.Reason != provenance.ReasonNoSignature {
		t.Errorf("mặc định tắt phải không ký: %+v", got)
	}
}

func doRawCT(t *testing.T, c *testClient, method, path, body, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", contentType)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}
