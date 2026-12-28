package gallery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image/color"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestValidateAccent(t *testing.T) {
	for in, want := range map[string]string{
		"":          "",
		"  ":        "",
		"#4c8dff":   "#4c8dff",
		" #4C8DFF ": "#4c8dff",
		"#000000":   "#000000",
		"#FFFFFF":   "#ffffff",
	} {
		got, err := ValidateAccent(in)
		if err != nil || got != want {
			t.Errorf("ValidateAccent(%q) = %q, %v; muốn %q", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"#fff", "#12345", "#1234567", "red", "rgb(0,0,0)", "#gggggg",
		"#123456; background:red", "#12 3456", "#12345z", "##12345", "123456",
	} {
		if _, err := ValidateAccent(bad); err == nil {
			t.Errorf("ValidateAccent(%q) chấp nhận màu không phải #rrggbb", bad)
		}
	}
}

func TestResolveAccentContrast(t *testing.T) {
	if got := ContrastRatio("#000000", "#ffffff"); math.Abs(got-21) > 1e-9 {
		t.Errorf("tương phản đen/trắng = %v, muốn 21", got)
	}
	inputs := []string{
		"", "#4c8dff", "#ffffff", "#ffff00", "#000000", "#050505", "#1a1a1a",
		"#232327", "#777777", "#ff0000", "#00ff00", "#0000ff", "#ff00ff", "#00ffff",
		"#ff8800", "#bada55", "không phải màu",
	}
	surface := luminosity(accentSurface)
	for _, in := range inputs {
		eff, ink := ResolveAccent(in)
		if _, _, _, ok := parseHex(eff); !ok {
			t.Errorf("ResolveAccent(%q): màu trả về không phải hex: %q", in, eff)
			continue
		}
		if ink != "#000000" && ink != "#ffffff" {
			t.Errorf("ResolveAccent(%q): màu chữ lạ %q", in, ink)
		}
		if r := contrast(luminosity(eff), surface); r < minAccentContrast-1e-9 {
			t.Errorf("ResolveAccent(%q) = %s: tương phản với nền %v < %v", in, eff, r, minAccentContrast)
		}
		if r := ContrastRatio(eff, ink); r < 4.5-1e-9 {
			t.Errorf("ResolveAccent(%q) = %s/%s: tương phản chữ %v < 4.5", in, eff, ink, r)
		}
	}
	// Màu xấu cụ thể: vàng nhạt và trắng dùng chữ đen; đen phải được kéo sáng.
	for _, in := range []string{"#ffff00", "#ffffff"} {
		eff, ink := ResolveAccent(in)
		if eff != in || ink != "#000000" {
			t.Errorf("ResolveAccent(%q) = %s/%s, muốn giữ nguyên và chữ đen", in, eff, ink)
		}
	}
	eff, ink := ResolveAccent("#000000")
	if eff == "#000000" {
		t.Error("màu đen không được kéo sáng để đọc được trên nền tối")
	}
	if ContrastRatio(eff, "#000000") < 4.5 || ContrastRatio(eff, ink) < 4.5 {
		t.Errorf("màu đen điều chỉnh %s/%s vẫn chưa đủ tương phản", eff, ink)
	}
	if eff, ink = ResolveAccent(""); eff != DefaultAccent || ink != "#000000" {
		t.Errorf("mặc định = %s/%s, muốn %s/#000000", eff, ink, DefaultAccent)
	}
	// Ví dụ biết trước để phát hiện trôi công thức với bản mobile.
	for in, want := range map[string][2]string{
		"#4c8dff": {DefaultAccent, "#000000"},
		"#ffff00": {"#ffff00", "#000000"},
		"#ffffff": {"#ffffff", "#000000"},
		"#000000": {"#8a8a8a", "#000000"},
	} {
		eff, ink := ResolveAccent(in)
		if eff != want[0] || ink != want[1] {
			t.Errorf("ResolveAccent(%q) = %s/%s, muốn %s/%s", in, eff, ink, want[0], want[1])
		}
	}
}

func testBrandingImage(seed byte, size, w, h int, at time.Time) BrandingImage {
	raw := bytes.Repeat([]byte{seed}, size)
	sum := sha256.Sum256(raw)
	return BrandingImage{PNG: raw, SHA256: sum[:], Width: w, Height: h, UpdatedAt: at}
}

// Trang khách nhúng thương hiệu nhưng mọi chữ đi qua textContent, màu chỉ qua
// biến CSS đặt bằng CSSOM; HTML không có style inline hay script ngoài.
func TestBrandingPageSecurity(t *testing.T) {
	doc := string(pageHTML)
	for _, needle := range []string{
		`id="brand"`, `id="brand-name"`, `id="brand-logo"`, `id="brand-cover"`,
		`id="brand-cover-wrap"`, `id="brand-greeting"`,
	} {
		if !strings.Contains(doc, needle) {
			t.Errorf("trang thiếu %s", needle)
		}
	}
	if regexp.MustCompile(`(?i)\sstyle=`).MatchString(doc) {
		t.Error("trang có thuộc tính style inline")
	}
	for _, forbidden := range []string{".innerHTML", "innerHTML =", "insertAdjacentHTML", "document.write", ".cssText", "style.cssText"} {
		if strings.Contains(appJS, forbidden) {
			t.Errorf("mã trang dùng %s", forbidden)
		}
	}
	for _, want := range []string{
		`name.textContent = b.studioName`, `greeting.textContent = b.greeting`,
		`setProperty('--accent', b.accent)`, `setProperty('--accent-ink', b.accentInk)`,
		`branding.parse(raw)`,
	} {
		if !strings.Contains(appJS, want) {
			t.Errorf("app.js thiếu cách gán an toàn %q", want)
		}
	}
	csp := pageCSP(nil)
	if !strings.Contains(csp, cspHash(appJS)) || !strings.Contains(csp, cspHash(appCSS)) {
		t.Error("CSP không khớp hash script/style hiện tại của trang có thương hiệu")
	}
	if !strings.Contains(csp, "require-trusted-types-for 'script'") || !strings.Contains(csp, "trusted-types 'none'") ||
		strings.Contains(csp, "unsafe") {
		t.Errorf("CSP mất Trusted Types hoặc lỏng: %s", csp)
	}
}

func TestRepoAlbumBranding(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u, other := f.repo(), f.user(t), f.user(t)
		if _, err := r.AlbumBranding(ctx, u); !errors.Is(err, ErrNotFound) {
			t.Errorf("chưa đặt thương hiệu: %v, muốn ErrNotFound", err)
		}
		if _, err := r.AlbumBrandingImage(ctx, u, BrandingLogoKind); !errors.Is(err, ErrNotFound) {
			t.Errorf("chưa có logo: %v", err)
		}
		for _, bad := range []string{"rac", ""} {
			if _, err := r.AlbumBranding(ctx, bad); !errors.Is(err, ErrNotFound) {
				t.Errorf("id rác %q: %v", bad, err)
			}
			if err := r.PutAlbumBranding(ctx, bad, AlbumBranding{StudioName: "x", UpdatedAt: t0}); !errors.Is(err, ErrNotFound) {
				t.Errorf("đặt thương hiệu cho id rác %q: %v", bad, err)
			}
			if err := r.PutAlbumBrandingImage(ctx, bad, BrandingLogoKind, testBrandingImage(1, 10, 1, 1, t0), 1000); !errors.Is(err, ErrNotFound) {
				t.Errorf("đặt ảnh cho id rác %q: %v", bad, err)
			}
			if _, err := r.AlbumBrandingImage(ctx, u, "khác"); !errors.Is(err, ErrNotFound) {
				t.Errorf("loại ảnh lạ: %v", err)
			}
		}

		b := AlbumBranding{StudioName: "Studio A", Accent: "#ff8800", Greeting: "Chào mừng", UpdatedAt: t0}
		if err := r.PutAlbumBranding(ctx, u, b); err != nil {
			t.Fatal(err)
		}
		got, err := r.AlbumBranding(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		if got.StudioName != b.StudioName || got.Accent != b.Accent || got.Greeting != b.Greeting ||
			!got.UpdatedAt.Equal(t0) || got.Logo != nil || got.Cover != nil {
			t.Errorf("đọc lại sai: %+v", got)
		}

		logo := testBrandingImage(2, 48, 16, 8, t0.Add(time.Minute))
		cover := testBrandingImage(3, 64, 32, 12, t0.Add(2*time.Minute))
		if err := r.PutAlbumBrandingImage(ctx, u, BrandingLogoKind, logo, 1000); err != nil {
			t.Fatal(err)
		}
		if err := r.PutAlbumBrandingImage(ctx, u, BrandingCoverKind, cover, 1000); err != nil {
			t.Fatal(err)
		}
		got, err = r.AlbumBranding(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		if got.StudioName != b.StudioName || got.Logo == nil || got.Cover == nil {
			t.Fatalf("metadata ảnh: %+v", got)
		}
		if got.Logo.PNG != nil || got.Cover.PNG != nil {
			t.Error("AlbumBranding kéo theo PNG; trang khách không được nhận byte ảnh ở đây")
		}
		if got.Logo.Width != 16 || got.Logo.Height != 8 || !bytes.Equal(got.Logo.SHA256, logo.SHA256) ||
			got.Cover.Width != 32 || got.Cover.Height != 12 || !bytes.Equal(got.Cover.SHA256, cover.SHA256) {
			t.Errorf("metadata ảnh sai: logo=%+v cover=%+v", got.Logo, got.Cover)
		}
		gotLogo, err := r.AlbumBrandingImage(ctx, u, BrandingLogoKind)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotLogo.PNG, logo.PNG) || !bytes.Equal(gotLogo.SHA256, logo.SHA256) ||
			gotLogo.Width != 16 || gotLogo.Height != 8 || !gotLogo.UpdatedAt.Equal(logo.UpdatedAt) {
			t.Errorf("đọc logo sai: %+v", gotLogo)
		}
		gotLogo.PNG[0] ^= 0xff
		again, err := r.AlbumBrandingImage(ctx, u, BrandingLogoKind)
		if err != nil || again.PNG[0] == gotLogo.PNG[0] {
			t.Error("trả về con trỏ vào dữ liệu nội bộ")
		}

		// Ghi chữ không được xoá ảnh đang có.
		b2 := AlbumBranding{StudioName: "Studio B", Accent: "#00aa88", Greeting: "Lời chào mới", UpdatedAt: t0.Add(3 * time.Minute)}
		if err := r.PutAlbumBranding(ctx, u, b2); err != nil {
			t.Fatal(err)
		}
		got, err = r.AlbumBranding(ctx, u)
		if err != nil || got.StudioName != "Studio B" || got.Logo == nil || got.Cover == nil ||
			!got.UpdatedAt.Equal(b2.UpdatedAt) {
			t.Errorf("ghi chữ làm mất ảnh: %+v %v", got, err)
		}

		// Người khác không thấy gì và không đụng tới được.
		if _, err := r.AlbumBranding(ctx, other); !errors.Is(err, ErrNotFound) {
			t.Errorf("người lạ đọc được thương hiệu: %v", err)
		}
		if err := r.DeleteAlbumBranding(ctx, other); err != nil {
			t.Fatal(err)
		}
		if err := r.DeleteAlbumBrandingImage(ctx, other, BrandingLogoKind); err != nil {
			t.Fatal(err)
		}
		if _, err := r.AlbumBranding(ctx, u); err != nil {
			t.Errorf("người lạ xoá mất thương hiệu: %v", err)
		}

		// Trần tổng byte của hai ảnh: vượt thì giữ nguyên ảnh cũ.
		small := testBrandingImage(4, 20, 4, 4, t0.Add(4*time.Minute))
		if err := r.PutAlbumBrandingImage(ctx, u, BrandingLogoKind, small, 96); err != nil {
			t.Fatalf("thay ảnh nhỏ hơn trong trần: %v", err)
		}
		// Tổng hiện tại = 20 (logo) + 64 (cover) = 84 ≤ 96. Thay bìa bằng 80
		// byte thì 20+80 = 100 > 96.
		if err := r.PutAlbumBrandingImage(ctx, u, BrandingCoverKind, testBrandingImage(5, 80, 4, 4, t0), 96); !errors.Is(err, ErrLimit) {
			t.Errorf("vượt trần: %v, muốn ErrLimit", err)
		}
		if got, err := r.AlbumBrandingImage(ctx, u, BrandingCoverKind); err != nil || !bytes.Equal(got.PNG, cover.PNG) {
			t.Errorf("vượt trần vẫn ghi đè ảnh bìa: %v", err)
		}

		if err := r.DeleteAlbumBrandingImage(ctx, u, BrandingLogoKind); err != nil {
			t.Fatal(err)
		}
		if err := r.DeleteAlbumBrandingImage(ctx, u, BrandingLogoKind); err != nil {
			t.Fatalf("xoá ảnh phải idempotent: %v", err)
		}
		if _, err := r.AlbumBrandingImage(ctx, u, BrandingLogoKind); !errors.Is(err, ErrNotFound) {
			t.Errorf("sau khi xoá logo vẫn còn: %v", err)
		}
		if got, err := r.AlbumBranding(ctx, u); err != nil || got.Logo != nil || got.Cover == nil {
			t.Errorf("sau khi xoá logo: %+v %v", got, err)
		}
		for range 2 {
			if err := r.DeleteAlbumBranding(ctx, u); err != nil {
				t.Fatalf("xoá thương hiệu phải idempotent: %v", err)
			}
		}
		if _, err := r.AlbumBranding(ctx, u); !errors.Is(err, ErrNotFound) {
			t.Errorf("sau khi xoá vẫn còn: %v", err)
		}
	})
}

func TestAlbumBrandingHTTP(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		owner := e.as(e.owner)
		otherID := f.user(t)
		other := e.as(otherID)
		guest := e.guest()

		for _, rt := range [][2]string{
			{"GET", "/v1/me/album-branding"}, {"PUT", "/v1/me/album-branding"}, {"DELETE", "/v1/me/album-branding"},
			{"PUT", "/v1/me/album-branding/logo"}, {"DELETE", "/v1/me/album-branding/logo"},
			{"PUT", "/v1/me/album-branding/cover"}, {"DELETE", "/v1/me/album-branding/cover"},
		} {
			guest.want(401, rt[0], rt[1], "")
		}

		var empty brandingPayload
		owner.want(200, "GET", "/v1/me/album-branding", "").into(t, &empty)
		if empty.StudioName != "" || empty.Accent != "" || empty.ResolvedAccent != DefaultAccent ||
			empty.AccentInk != "#000000" || empty.Logo != nil || empty.Cover != nil {
			t.Errorf("mặc định: %+v", empty)
		}

		goodPNG := testPNG(t, 8, 4, color.NRGBA{200, 30, 30, 255})
		withMeta := withPNGText(t, goodPNG, "bi-mat-studio")
		badCases := []struct {
			name, path, body string
		}{
			{"rỗng", "/v1/me/album-branding", ``},
			{"không phải JSON", "/v1/me/album-branding", `{`},
			{"trường lạ", "/v1/me/album-branding", `{"studioName":"x","extra":1}`},
			{"thừa JSON", "/v1/me/album-branding", `{"studioName":"x"} {}`},
			{"tên quá dài", "/v1/me/album-branding", `{"studioName":"` + strings.Repeat("ă", 81) + `"}`},
			{"tên có điều khiển", "/v1/me/album-branding", `{"studioName":"a\u0000b"}`},
			{"lời chào quá dài", "/v1/me/album-branding", `{"greeting":"` + strings.Repeat("ă", 301) + `"}`},
			{"màu chữ", "/v1/me/album-branding", `{"accent":"red"}`},
			{"màu #rgb", "/v1/me/album-branding", `{"accent":"#fff"}`},
			{"màu alpha", "/v1/me/album-branding", `{"accent":"#4c8dff80"}`},
			{"màu chèn CSS", "/v1/me/album-branding", `{"accent":"#4c8dff; background: url(https://x)"}`},
			{"logo rỗng", "/v1/me/album-branding/logo", ``},
			{"logo thiếu pngBase64", "/v1/me/album-branding/logo", `{}`},
			{"logo base64 rác", "/v1/me/album-branding/logo", `{"pngBase64":"@@@"}`},
			{"logo không phải ảnh", "/v1/me/album-branding/logo", `{"pngBase64":"` + b64([]byte("khong phai anh")) + `"}`},
			{"logo GIF", "/v1/me/album-branding/logo", `{"pngBase64":"` + b64([]byte("GIF89a\x01\x00\x01\x00")) + `"}`},
			{"logo cạnh quá lớn", "/v1/me/album-branding/logo", `{"pngBase64":"` + b64(testPNG(t, 2049, 1, color.NRGBA{255, 255, 255, 255})) + `"}`},
			{"logo trường lạ", "/v1/me/album-branding/logo", `{"pngBase64":"` + b64(goodPNG) + `","extra":1}`},
			{"logo quá 2MB", "/v1/me/album-branding/logo", `{"pngBase64":"` + strings.Repeat("A", 3<<20) + `"}`},
			{"bìa không phải ảnh", "/v1/me/album-branding/cover", `{"pngBase64":"` + b64([]byte("khong phai anh")) + `"}`},
			{"bìa PNG cắt cụt", "/v1/me/album-branding/cover", `{"pngBase64":"` + b64(goodPNG[:len(goodPNG)-12]) + `"}`},
		}
		for _, tc := range badCases {
			if c := owner.want(400, "PUT", tc.path, tc.body).code(t); c != "invalid_input" {
				t.Errorf("%s: mã %q", tc.name, c)
			}
		}
		owner.want(400, "PUT", "/v1/me/album-branding", `{"studioName":"x"}`, "Content-Type", "text/plain")
		owner.want(400, "PUT", "/v1/me/album-branding/logo", `{"pngBase64":"`+b64(goodPNG)+`"}`, "Content-Type", "text/plain")

		// Lưu chữ + màu; màu được chuẩn hoá chữ thường; chữ HTML/script giữ
		// nguyên là dữ liệu (trang ghép bằng textContent, không phải escape ở đây).
		var saved brandingPayload
		owner.want(200, "PUT", "/v1/me/album-branding",
			`{"studioName":"  Studio <b>M&B</b>  ","accent":"#FFFF00","greeting":"Chào bạn\n<script>alert(1)</script>"}`).into(t, &saved)
		if saved.StudioName != "Studio <b>M&B</b>" || saved.Accent != "#ffff00" ||
			saved.ResolvedAccent != "#ffff00" || saved.AccentInk != "#000000" ||
			saved.Greeting != "Chào bạn\n<script>alert(1)</script>" {
			t.Errorf("lưu thương hiệu: %+v", saved)
		}
		var readBack brandingPayload
		owner.want(200, "GET", "/v1/me/album-branding", "").into(t, &readBack)
		if readBack.StudioName != saved.StudioName || readBack.Accent != saved.Accent ||
			readBack.Greeting != saved.Greeting {
			t.Errorf("đọc lại: %+v", readBack)
		}

		// Logo và ảnh bìa được chuẩn hoá như logo đóng dấu.
		var logoOut, coverOut brandingImagePayload
		owner.want(200, "PUT", "/v1/me/album-branding/logo", `{"pngBase64":"`+b64(withMeta)+`"}`).into(t, &logoOut)
		logoPNG, err := base64.StdEncoding.DecodeString(logoOut.PNGBase64)
		if err != nil {
			t.Fatal(err)
		}
		if logoOut.Width != 8 || logoOut.Height != 4 || logoOut.ByteSize != len(logoPNG) ||
			!bytes.HasPrefix(logoPNG, []byte("\x89PNG")) || bytes.Contains(logoPNG, []byte("bi-mat-studio")) ||
			logoOut.UpdatedAt != t0 {
			t.Errorf("logo chuẩn hoá: %+v", logoOut)
		}
		sum := sha256.Sum256(logoPNG)
		if logoOut.SHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("sha logo %q, muốn %x", logoOut.SHA256, sum)
		}
		coverPNG := testPNG(t, 12, 6, color.NRGBA{255, 255, 255, 255})
		owner.want(200, "PUT", "/v1/me/album-branding/cover", `{"pngBase64":"`+b64(coverPNG)+`"}`).into(t, &coverOut)
		if coverOut.Width != 12 || coverOut.Height != 6 || coverOut.ByteSize == 0 {
			t.Errorf("ảnh bìa: %+v", coverOut)
		}
		owner.want(200, "GET", "/v1/me/album-branding", "").into(t, &readBack)
		if readBack.Logo == nil || readBack.Logo.SHA256 != logoOut.SHA256 || readBack.Cover == nil ||
			readBack.Cover.SHA256 != coverOut.SHA256 {
			t.Errorf("GET thiếu ảnh: %+v", readBack)
		}

		// Người khác có thương hiệu riêng, không thấy của owner.
		var otherRead brandingPayload
		other.want(200, "GET", "/v1/me/album-branding", "").into(t, &otherRead)
		if otherRead.StudioName != "" || otherRead.Logo != nil {
			t.Errorf("người khác thấy dữ liệu của owner: %+v", otherRead)
		}
		other.want(200, "PUT", "/v1/me/album-branding", `{"studioName":"Studio Khác","accent":"#000000"}`).into(t, &otherRead)
		if otherRead.ResolvedAccent == "#000000" || ContrastRatio(otherRead.ResolvedAccent, "#000000") < 0 {
			t.Errorf("màu đen không được điều chỉnh: %+v", otherRead)
		}
		owner.want(200, "GET", "/v1/me/album-branding", "").into(t, &readBack)
		if readBack.StudioName != "Studio <b>M&B</b>" || readBack.Accent != "#ffff00" {
			t.Errorf("thương hiệu của người khác đè lên owner: %+v", readBack)
		}

		// Trang khách: /info mang thương hiệu của đúng chủ link; ảnh đi qua route
		// công khai có kiểm token.
		sh := e.share(`{"password":"hoa-hong-2026"}`)
		g := e.guest()
		if c := g.want(401, "GET", sh.URL+"/branding/logo", "").code(t); c != codePasswordRequired {
			t.Errorf("chưa mở khoá: mã %q", c)
		}
		g.want(401, "GET", sh.URL+"/branding/cover", "")
		g.want(204, "POST", sh.URL+"/unlock", `{"password":"hoa-hong-2026"}`)
		var info struct {
			Locked   bool                  `json:"locked"`
			Branding brandingPublicPayload `json:"branding"`
		}
		infoRes := g.want(200, "GET", sh.URL+"/info", "")
		infoRes.into(t, &info)
		if info.Locked || info.Branding.StudioName != "Studio <b>M&B</b>" ||
			info.Branding.Greeting != "Chào bạn\n<script>alert(1)</script>" ||
			info.Branding.Accent != "#ffff00" || info.Branding.AccentInk != "#000000" ||
			!info.Branding.HasLogo || !info.Branding.HasCover {
			t.Errorf("/info thiếu thương hiệu: %+v", info)
		}
		pubLogo := g.want(200, "GET", sh.URL+"/branding/logo", "")
		if pubLogo.header.Get("Content-Type") != "image/png" || !bytes.Equal([]byte(pubLogo.body), logoPNG) ||
			pubLogo.header.Get("Cache-Control") != "no-store" {
			t.Errorf("logo công khai: %s %v", pubLogo.header.Get("Content-Type"), pubLogo.header)
		}
		pubCover := g.want(200, "GET", sh.URL+"/branding/cover", "")
		if pubCover.header.Get("Content-Type") != "image/png" || len(pubCover.body) == 0 {
			t.Errorf("bìa công khai: %v", pubCover.header)
		}
		for _, secret := range []string{"bi-mat-studio", "hoa-hong-2026", e.owner, e.sess} {
			if strings.Contains(infoRes.body, secret) {
				t.Errorf("lộ %q trong /info", secret)
			}
		}

		// Đổi thương hiệu sau khi tạo link: link cũ (còn hiệu lực) thấy bản mới.
		newLogo := withPNGText(t, testPNG(t, 5, 5, color.NRGBA{255, 255, 255, 255}), "moi")
		var newOut brandingImagePayload
		owner.want(200, "PUT", "/v1/me/album-branding/logo", `{"pngBase64":"`+b64(newLogo)+`"}`).into(t, &newOut)
		owner.want(200, "PUT", "/v1/me/album-branding", `{"studioName":"Studio Mới","accent":"#ffffff","greeting":"Chào mới"}`)
		g.want(200, "GET", sh.URL+"/info", "").into(t, &info)
		if info.Branding.StudioName != "Studio Mới" || info.Branding.Accent != "#ffffff" ||
			info.Branding.AccentInk != "#000000" {
			t.Errorf("link cũ không theo thương hiệu mới: %+v", info.Branding)
		}
		newPNG, _ := base64.StdEncoding.DecodeString(newOut.PNGBase64)
		if b := g.want(200, "GET", sh.URL+"/branding/logo", ""); !bytes.Equal([]byte(b.body), newPNG) {
			t.Error("link cũ không trả logo mới")
		}

		// Xoá ảnh một cách idempotent; 404 khi chưa có.
		owner.want(204, "DELETE", "/v1/me/album-branding/cover", "")
		owner.want(204, "DELETE", "/v1/me/album-branding/cover", "")
		g.want(404, "GET", sh.URL+"/branding/cover", "")
		g.want(200, "GET", sh.URL+"/info", "").into(t, &info)
		if info.Branding.HasCover || !info.Branding.HasLogo {
			t.Errorf("cờ ảnh sau khi xoá bìa: %+v", info.Branding)
		}

		// Thu hồi link: ảnh thương hiệu cũng 404 như mọi tài nguyên dưới /g/.
		owner.want(204, "DELETE", "/v1/shares/"+sh.ID, "")
		g.want(404, "GET", sh.URL+"/branding/logo", "")
		g.want(404, "GET", sh.URL+"/branding/cover", "")
		g.want(404, "GET", sh.URL+"/info", "")

		// Xoá thương hiệu: GET trả mặc định; link mới không còn tên/logo.
		sh2 := e.share("{}")
		g2 := e.guest()
		owner.want(204, "DELETE", "/v1/me/album-branding/logo", "")
		owner.want(204, "DELETE", "/v1/me/album-branding", "")
		owner.want(200, "GET", "/v1/me/album-branding", "").into(t, &readBack)
		if readBack.StudioName != "" || readBack.Accent != "" || readBack.Logo != nil || readBack.Cover != nil {
			t.Errorf("sau khi xoá: %+v", readBack)
		}
		var info2 struct {
			Branding brandingPublicPayload `json:"branding"`
		}
		g2.want(200, "GET", sh2.URL+"/info", "").into(t, &info2)
		if info2.Branding.StudioName != "" || info2.Branding.HasLogo || info2.Branding.HasCover ||
			info2.Branding.Accent != DefaultAccent {
			t.Errorf("/info sau khi xoá: %+v", info2.Branding)
		}
		g2.want(404, "GET", sh2.URL+"/branding/logo", "")

		// Kiểm chéo: thương hiệu của người khác không lọt vào link này.
		if r := g2.want(200, "GET", sh2.URL+"/info", ""); strings.Contains(r.body, "Studio Khác") {
			t.Error("link của owner lộ thương hiệu người khác")
		}
	})
}
