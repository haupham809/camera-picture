package api

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"io"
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
	"github.com/hauph/camera/backend/internal/imaging/jpegmeta"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func newDeliveryServer(repo delivery.Repo) (http.Handler, *Server) {
	s := New(memory.New(ids.New, time.Now),
		auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{}, time.Now),
		StorageDeps{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if repo != nil {
		s.SetDeliveryProfiles(repo)
	}
	return s.Routes(), s
}

func fullProfile() delivery.Profile {
	return delivery.Profile{
		Creator:    "Nguyễn Văn Ảnh",
		Copyright:  "© 2026 Studio Ảnh Việt",
		Credit:     "Ảnh: Studio Ảnh Việt",
		Email:      "anh@studio.vn",
		Website:    "https://studio.vn/portfolio",
		UsageTerms: "Chỉ dùng cho mục đích cá nhân, không chỉnh sửa.",
		LicenseURL: "https://creativecommons.org/licenses/by-nc/4.0/",
		Caption:    "Ảnh cưới Đà Lạt",
	}
}

func TestDeliveryProfileHTTP(t *testing.T) {
	h, _ := newDeliveryServer(delivery.NewMemRepo())
	a := signUpAs(t, h, "a@example.com")
	b := signUpAs(t, h, "b@example.com")

	// Chưa đặt: 200 với hồ sơ rỗng, đủ khoá để form không bị undefined.
	rec := a.do(t, "GET", "/v1/me/delivery-profile", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET mặc định: %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	empty := decodeInto[map[string]any](t, rec)
	for _, k := range []string{"creator", "copyright", "credit", "email", "website", "usageTerms", "licenseUrl", "caption"} {
		if v, ok := empty[k]; !ok || v != "" {
			t.Errorf("khoá %q = %v (có=%v), muốn chuỗi rỗng", k, v, ok)
		}
	}

	p := fullProfile()
	rec = a.do(t, "PUT", "/v1/me/delivery-profile", map[string]any{
		"creator": "  " + p.Creator + " ", "copyright": p.Copyright, "credit": p.Credit,
		"email": " " + p.Email, "website": p.Website, "usageTerms": p.UsageTerms,
		"licenseUrl": p.LicenseURL, "caption": p.Caption,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body.String())
	}
	saved := decodeInto[delivery.Profile](t, rec)
	if saved != p {
		t.Errorf("PUT trả %+v, muốn %+v (đã cắt khoảng trắng)", saved, p)
	}
	if got := decodeInto[delivery.Profile](t, a.do(t, "GET", "/v1/me/delivery-profile", nil)); got != p {
		t.Errorf("GET sau PUT = %+v", got)
	}

	// Người khác không thấy hồ sơ của a; lưu của b không đụng của a.
	if got := decodeInto[delivery.Profile](t, b.do(t, "GET", "/v1/me/delivery-profile", nil)); !got.IsEmpty() {
		t.Errorf("b thấy hồ sơ của a: %+v", got)
	}
	pb := delivery.Profile{Creator: "B Studio", Email: "b@studio.vn"}
	if rec := b.do(t, "PUT", "/v1/me/delivery-profile", pb); rec.Code != http.StatusOK {
		t.Fatalf("PUT b: %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeInto[delivery.Profile](t, a.do(t, "GET", "/v1/me/delivery-profile", nil)); got != p {
		t.Errorf("hồ sơ của a bị đổi: %+v", got)
	}

	// Nhập liệu sai: 400, mã invalid_input, câu nói rõ trường và cách sửa; hồ sơ cũ còn nguyên.
	longCreator := strings.Repeat("ệ", delivery.MaxCreator+1)
	longCaption := strings.Repeat("a", delivery.MaxCaption+1)
	bigBody := `{"creator":"` + strings.Repeat("a", maxProfileBodyBytes) + `"}`
	for name, tc := range map[string]struct{ body, want string }{
		"tác giả quá dài":       {`{"creator":"` + longCreator + `"}`, "Tác giả tối đa 100 ký tự"},
		"bản quyền xuống dòng":  {`{"copyright":"dòng 1\ndòng 2"}`, "Bản quyền không được chứa ký tự điều khiển"},
		"NUL trong credit":      {`{"credit":"a\u0000b"}`, "Credit không được chứa ký tự điều khiển"},
		"email sai":             {`{"email":"khong-phai-email"}`, "Email liên hệ không đúng định dạng"},
		"website thiếu scheme":  {`{"website":"studio.vn"}`, "Website phải là địa chỉ đầy đủ bắt đầu bằng http:// hoặc https://"},
		"licenseUrl sai scheme": {`{"licenseUrl":"ftp://studio.vn"}`, "Đường dẫn giấy phép phải là địa chỉ đầy đủ"},
		"mô tả quá dài":         {`{"caption":"` + longCaption + `"}`, "Mô tả ngắn tối đa 400 ký tự"},
		"trường lạ":             {`{"websiteUrl":"https://studio.vn"}`, "unknown field"},
		"không phải JSON":       {`<html>`, "không đọc được"},
		"thừa dữ liệu":          {`{} {}`, "một đối tượng JSON"},
		"body quá lớn":          {bigBody, "quá lớn"},
	} {
		rec := doRaw(t, a, "PUT", "/v1/me/delivery-profile", tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: code = %d %s, muốn 400", name, rec.Code, rec.Body.String())
			continue
		}
		got := decodeInto[struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}](t, rec)
		if got.Code != "invalid_input" || !strings.Contains(got.Message, tc.want) {
			t.Errorf("%s: %+v, muốn code invalid_input và message chứa %q", name, got, tc.want)
		}
		if got := decodeInto[delivery.Profile](t, a.do(t, "GET", "/v1/me/delivery-profile", nil)); got != p {
			t.Errorf("%s: PUT hỏng mà hồ sơ bị đổi thành %+v", name, got)
		}
	}

	// Xoá hết: lưu hồ sơ rỗng thành công và đọc lại rỗng.
	if rec := a.do(t, "PUT", "/v1/me/delivery-profile", delivery.Profile{}); rec.Code != http.StatusOK {
		t.Fatalf("PUT rỗng: %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeInto[delivery.Profile](t, a.do(t, "GET", "/v1/me/delivery-profile", nil)); !got.IsEmpty() {
		t.Errorf("sau khi xoá hết: %+v", got)
	}

	// Thiếu token: 401.
	for _, m := range []string{"GET", "PUT"} {
		if rec := do(t, h, m, "/v1/me/delivery-profile", map[string]any{}); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s không token: %d, muốn 401", m, rec.Code)
		}
	}
	// Chưa bật trên server: 501 not_configured để app ẩn phần này đi.
	hOff, _ := newDeliveryServer(nil)
	cOff := signUpAs(t, hOff, "off@example.com")
	for _, m := range []string{"GET", "PUT"} {
		rec := cOff.do(t, m, "/v1/me/delivery-profile", map[string]any{})
		if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "not_configured") {
			t.Errorf("%s khi chưa bật: %d %s, muốn 501 not_configured", m, rec.Code, rec.Body.String())
		}
	}
}

func doRaw(t *testing.T, c *testClient, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+c.token)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

type failingDeliveryRepo struct{ err error }

func (f failingDeliveryRepo) Get(context.Context, string) (delivery.Profile, error) {
	return delivery.Profile{}, f.err
}
func (f failingDeliveryRepo) Put(context.Context, string, delivery.Profile) error { return f.err }

func TestExportDeliveryMapping(t *testing.T) {
	ctx := context.Background()
	repo := delivery.NewMemRepo()
	_, srv := newDeliveryServer(repo)
	u := ids.New()

	d := exportDelivery{srv}
	if m, err := d.DeliveryProfile(ctx, u); m != nil || err != nil {
		t.Fatalf("chưa có hồ sơ: %v, %v", m, err)
	}
	p := fullProfile()
	p.Provenance = true
	if err := repo.Put(ctx, u, p); err != nil {
		t.Fatal(err)
	}
	got, err := d.DeliveryProfile(ctx, u)
	if err != nil || got == nil || got.Meta == nil {
		t.Fatalf("có hồ sơ: %+v, %v", got, err)
	}
	want := jpegmeta.Metadata{
		Creator: p.Creator, Copyright: p.Copyright, Credit: p.Credit,
		Email: p.Email, Website: p.Website, UsageTerms: p.UsageTerms,
		LicenseURL: p.LicenseURL, Caption: p.Caption,
	}
	if *got.Meta != want || !got.Provenance {
		t.Errorf("delivery = %+v / %+v\nmuốn metadata %+v, provenance=true", got.Meta, got.Provenance, want)
	}
	// Hồ sơ rỗng đã lưu cũng là "không nhúng gì".
	if err := repo.Put(ctx, u, delivery.Profile{}); err != nil {
		t.Fatal(err)
	}
	if m, err := d.DeliveryProfile(ctx, u); m != nil || err != nil {
		t.Errorf("hồ sơ rỗng: %v, %v", m, err)
	}
	// Chỉ bật chữ ký, không có trường chữ nào: vẫn trả công tắc để bản xuất được ký.
	if err := repo.Put(ctx, u, delivery.Profile{Provenance: true}); err != nil {
		t.Fatal(err)
	}
	if got, err := d.DeliveryProfile(ctx, u); err != nil || got == nil || got.Meta != nil || !got.Provenance {
		t.Errorf("chỉ bật chữ ký: %+v, %v", got, err)
	}
	// Repo chưa bật: không nhúng gì, không lỗi.
	srv.SetDeliveryProfiles(nil)
	if m, err := d.DeliveryProfile(ctx, u); m != nil || err != nil {
		t.Errorf("chưa bật repo: %v, %v", m, err)
	}
	// Lỗi repo phải nổi lên để worker thử lại thay vì xuất ảnh thiếu thông tin.
	boom := errors.New("db sập")
	srv.SetDeliveryProfiles(failingDeliveryRepo{boom})
	if _, err := d.DeliveryProfile(ctx, u); !errors.Is(err, boom) {
		t.Errorf("lỗi repo: %v, muốn %v", err, boom)
	}
}

// TestExportEmbedsDeliveryProfileEndToEnd đi trọn đường HTTP → worker → file ghi
// lên nơi lưu trữ, và khẳng định ảnh xem trước trong album cho khách KHÔNG mang
// thông tin liên hệ.
func TestExportEmbedsDeliveryProfileEndToEnd(t *testing.T) {
	d := newDriveWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.export.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	d.brighten()
	p := fullProfile()
	if rec := d.owner.do(t, "PUT", "/v1/me/delivery-profile", p); rec.Code != http.StatusOK {
		t.Fatalf("PUT hồ sơ: %d %s", rec.Code, rec.Body.String())
	}
	if status, msg := d.runExport(); status != "done" {
		t.Fatalf("xuất hỏng: %s", msg)
	}
	data := d.objects["ban-xuat"]
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("bản xuất không giải mã được: %v", err)
	}
	for _, want := range []string{
		"Exif\x00\x00", "http://ns.adobe.com/xap/1.0/\x00", "Photoshop 3.0\x00",
		p.Creator, p.Copyright, p.Email, p.Website, p.LicenseURL, p.Caption,
	} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("bản xuất thiếu %q", want)
		}
	}

	// Album cho khách: bản xem trước có màu và đóng dấu vẫn không chứa hồ sơ.
	marked := d.share(map[string]any{"graded": true, "watermark": "© Ảnh Việt"})
	rec := marked()
	if rec.Code != http.StatusOK {
		t.Fatalf("ảnh album: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := jpeg.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("ảnh album không giải mã được: %v", err)
	}
	for _, unwanted := range []string{p.Email, p.Creator, "http://ns.adobe.com/xap/1.0/", "Photoshop 3.0\x00"} {
		if bytes.Contains(rec.Body.Bytes(), []byte(unwanted)) {
			t.Errorf("ảnh album cho khách lộ %q", unwanted)
		}
	}

	// Sửa hồ sơ (bỏ bớt trường) rồi xuất ở một thế giới mới: file chỉ mang
	// đúng những trường còn lại.
	d2 := newDriveWorld(t)
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() { d2.export.Run(ctx2); close(done2) }()
	t.Cleanup(func() { cancel2(); <-done2 })
	d2.brighten()
	p2 := delivery.Profile{Creator: p.Creator, Copyright: p.Copyright, Email: "moi@studio.vn"}
	if rec := d2.owner.do(t, "PUT", "/v1/me/delivery-profile", p2); rec.Code != http.StatusOK {
		t.Fatalf("PUT hồ sơ mới: %d %s", rec.Code, rec.Body.String())
	}
	if status, msg := d2.runExport(); status != "done" {
		t.Fatalf("xuất lại hỏng: %s", msg)
	}
	data2 := d2.objects["ban-xuat"]
	if !bytes.Contains(data2, []byte("moi@studio.vn")) || !bytes.Contains(data2, []byte(p.Creator)) {
		t.Errorf("bản xuất thiếu hồ sơ mới")
	}
	if bytes.Contains(data2, []byte(p.LicenseURL)) || bytes.Contains(data2, []byte(p.Website)) {
		t.Errorf("trường đã xoá của hồ sơ cũ còn sót")
	}
}
