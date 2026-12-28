package gallery

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

func testPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(im, im.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// withPNGText chèn chú thích vào PNG để chắc chắn server bỏ hết chunk phụ.
func withPNGText(t *testing.T, data []byte, text string) []byte {
	t.Helper()
	payload := []byte("Comment\x00" + text)
	out := append([]byte{}, data[:len(data)-12]...)
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[:4], uint32(len(payload)))
	copy(hdr[4:], "tEXt")
	out = append(out, hdr[:]...)
	out = append(out, payload...)
	var tail [4]byte
	binary.BigEndian.PutUint32(tail[:], crc32.ChecksumIEEE(append([]byte("tEXt"), payload...)))
	return append(append(out, tail[:]...), data[len(data)-12:]...)
}

func pngHeaderOnly(w, h uint32) []byte {
	ihdr := make([]byte, 25)
	binary.BigEndian.PutUint32(ihdr[0:4], 13)
	copy(ihdr[4:8], "IHDR")
	binary.BigEndian.PutUint32(ihdr[8:12], w)
	binary.BigEndian.PutUint32(ihdr[12:16], h)
	ihdr[16], ihdr[17] = 8, 6
	binary.BigEndian.PutUint32(ihdr[21:25], crc32.ChecksumIEEE(ihdr[4:21]))
	return append([]byte("\x89PNG\r\n\x1a\n"), ihdr...)
}

func b64(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

func uploadLogo(t *testing.T, e *env, who *client, raw []byte) watermarkLogoPayload {
	t.Helper()
	var out watermarkLogoPayload
	who.want(200, "PUT", "/v1/me/watermark-logo", `{"pngBase64":"`+b64(raw)+`"}`).into(t, &out)
	return out
}

func TestWatermarkLogoHTTP(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		owner, other, guest := e.as(e.owner), e.as(f.user(t)), e.guest()
		for _, rt := range [][2]string{{"GET", ""}, {"PUT", ""}, {"DELETE", ""}} {
			guest.want(401, rt[0], "/v1/me/watermark-logo", "")
		}
		if c := owner.want(404, "GET", "/v1/me/watermark-logo", "").code(t); c != "not_found" {
			t.Errorf("chưa có logo: mã %q", c)
		}

		good := testPNG(t, 8, 4, color.NRGBA{200, 30, 30, 200})
		withMeta := withPNGText(t, good, "bi-mat-studio")
		jpegLike := append([]byte("\xff\xd8\xff\xe0"), make([]byte, 100)...)
		for name, body := range map[string]string{
			"rỗng":             ``,
			"không phải JSON":  `{`,
			"thiếu pngBase64":  `{}`,
			"base64 rác":       `{"pngBase64":"@@@"}`,
			"không phải ảnh":   `{"pngBase64":"` + b64([]byte("khong phai anh")) + `"}`,
			"GIF":              `{"pngBase64":"` + b64([]byte("GIF89a\x01\x00\x01\x00")) + `"}`,
			"JPEG cắt cụt":     `{"pngBase64":"` + b64(jpegLike) + `"}`,
			"PNG cắt cụt":      `{"pngBase64":"` + b64(good[:len(good)-12]) + `"}`,
			"cạnh quá lớn":     `{"pngBase64":"` + b64(testPNG(t, 2049, 1, color.NRGBA{255, 255, 255, 255})) + `"}`,
			"quá nhiều pixel":  `{"pngBase64":"` + b64(pngHeaderOnly(2001, 2001)) + `"}`,
			"trường lạ":        `{"pngBase64":"` + b64(good) + `","extra":1}`,
			"thừa sau JSON":    `{"pngBase64":"` + b64(good) + `"} {}`,
			"logo lớn hơn 2MB": `{"pngBase64":"` + strings.Repeat("A", 3<<20) + `"}`,
		} {
			if c := owner.want(400, "PUT", "/v1/me/watermark-logo", body).code(t); c != "invalid_input" {
				t.Errorf("%s: mã %q", name, c)
			}
		}
		owner.want(400, "PUT", "/v1/me/watermark-logo", `{"pngBase64":"`+b64(good)+`"}`, "Content-Type", "text/plain")
		owner.want(404, "GET", "/v1/me/watermark-logo", "")

		// Nội dung được chuẩn hoá lại: chunk chú thích biến mất, ảnh là PNG NRGBA.
		var got watermarkLogoPayload
		r := owner.want(200, "PUT", "/v1/me/watermark-logo", `{"pngBase64":"`+b64(withMeta)+`"}`)
		r.into(t, &got)
		stored, err := base64.StdEncoding.DecodeString(got.PNGBase64)
		if err != nil {
			t.Fatal(err)
		}
		if got.Width != 8 || got.Height != 4 || got.ByteSize != len(stored) || got.UpdatedAt != t0 {
			t.Errorf("metadata: %+v", got)
		}
		sum := sha256.Sum256(stored)
		if got.SHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("sha %q, muốn %x", got.SHA256, sum)
		}
		if bytes.Contains(stored, []byte("bi-mat-studio")) || !bytes.HasPrefix(stored, []byte("\x89PNG")) {
			t.Error("chú thích còn sót trong logo đã lưu")
		}
		im, err := png.Decode(bytes.NewReader(stored))
		if err != nil {
			t.Fatal(err)
		}
		if n, ok := im.(*image.NRGBA); !ok || n.NRGBAAt(7, 3) != (color.NRGBA{200, 30, 30, 200}) {
			t.Errorf("logo lưu sau khi giải mã: %T %+v", im, im.At(7, 3))
		}

		var again watermarkLogoPayload
		owner.want(200, "GET", "/v1/me/watermark-logo", "").into(t, &again)
		if again != got {
			t.Errorf("GET khác PUT: %+v vs %+v", again, got)
		}

		// Người khác: không đọc, không ghi đè, xoá cũng không đụng tới logo của chủ.
		other.want(404, "GET", "/v1/me/watermark-logo", "")
		otherLogo := uploadLogo(t, e, other, testPNG(t, 3, 3, color.NRGBA{0, 0, 255, 255}))
		if otherLogo.Width != 3 || otherLogo.SHA256 == got.SHA256 {
			t.Errorf("logo của người khác: %+v", otherLogo)
		}
		if b := owner.want(200, "GET", "/v1/me/watermark-logo", "").body; !strings.Contains(b, got.SHA256) {
			t.Errorf("người khác ghi đè logo của chủ: %s", b)
		}
		other.want(204, "DELETE", "/v1/me/watermark-logo", "")
		other.want(404, "GET", "/v1/me/watermark-logo", "")
		owner.want(200, "GET", "/v1/me/watermark-logo", "")

		// Thay logo: sha và thời điểm đổi.
		e.clock.add(time.Minute)
		replaced := uploadLogo(t, e, owner, testPNG(t, 6, 6, color.NRGBA{0, 200, 0, 255}))
		if replaced.SHA256 == got.SHA256 || replaced.Width != 6 || replaced.UpdatedAt != t0.Add(time.Minute) {
			t.Errorf("thay logo: %+v", replaced)
		}
		owner.want(204, "DELETE", "/v1/me/watermark-logo", "")
		owner.want(404, "GET", "/v1/me/watermark-logo", "")
		owner.want(204, "DELETE", "/v1/me/watermark-logo", "")
		if e.logs.Len() > 0 {
			t.Errorf("log lỗi bất ngờ: %s", e.logs)
		}
	})
}

func TestCreateShareWithLogo(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		owner := e.as(e.owner)
		if c := owner.want(400, "POST", "/v1/sessions/"+e.sess+"/shares", `{"watermarkLogo":{}}`).code(t); c != "invalid_input" {
			t.Errorf("chưa có logo mà đòi đóng: mã %q", c)
		}

		logoA := testPNG(t, 12, 6, color.NRGBA{255, 0, 0, 255})
		infoA := uploadLogo(t, e, owner, logoA)
		for name, body := range map[string]string{
			"vị trí lạ":      `{"watermarkLogo":{"position":"top"}}`,
			"scale 0":        `{"watermarkLogo":{"scale":0}}`,
			"scale nhỏ":      `{"watermarkLogo":{"scale":0.07}}`,
			"scale lớn":      `{"watermarkLogo":{"scale":0.51}}`,
			"opacity 0":      `{"watermarkLogo":{"opacity":0}}`,
			"opacity nhỏ":    `{"watermarkLogo":{"opacity":0.05}}`,
			"opacity lớn":    `{"watermarkLogo":{"opacity":1.1}}`,
			"trường lạ":      `{"watermarkLogo":{"position":"center","xoay":90}}`,
			"không phải obj": `{"watermarkLogo":"center"}`,
		} {
			if c := owner.want(400, "POST", "/v1/sessions/"+e.sess+"/shares", body).code(t); c != "invalid_input" {
				t.Errorf("%s: mã %q", name, c)
			}
		}

		plain := e.share(`{}`)
		marked := e.share(`{"watermarkLogo":{"position":"top-right","scale":0.3,"opacity":0.7}}`)
		defaults := e.share(`{"watermarkLogo":{}}`)

		var list struct{ Shares []sharePayload }
		owner.want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").into(t, &list)
		seen := map[string]sharePayload{}
		for _, s := range list.Shares {
			seen[s.ID] = s
		}
		if seen[plain.ID].HasLogo || seen[plain.ID].WatermarkLogo != nil {
			t.Errorf("link thường có logo: %+v", seen[plain.ID])
		}
		lp := seen[marked.ID].WatermarkLogo
		if !seen[marked.ID].HasLogo || lp == nil || lp.Position != "top-right" || lp.Scale != 0.3 ||
			lp.Opacity != 0.7 || lp.SHA256 != infoA.SHA256 {
			t.Errorf("link có logo: %+v", seen[marked.ID])
		}
		if lp = seen[defaults.ID].WatermarkLogo; lp == nil || lp.Position != "bottom-left" ||
			lp.Scale != watermark.DefaultLogoScale || lp.Opacity != watermark.DefaultLogoOpacity {
			t.Errorf("mặc định logo: %+v", lp)
		}

		// Chụp logo lúc tạo: thay rồi xoá logo tài khoản, link cũ vẫn giữ logo A.
		logoB := testPNG(t, 20, 10, color.NRGBA{0, 0, 255, 255})
		infoB := uploadLogo(t, e, owner, logoB)
		later := e.share(`{"watermarkLogo":{"position":"center"}}`)
		dl := e.share(`{"allowDownload":true,"watermarkLogo":{"position":"bottom-right"}}`)
		owner.want(204, "DELETE", "/v1/me/watermark-logo", "")
		owner.want(404, "GET", "/v1/me/watermark-logo", "")
		if c := owner.want(400, "POST", "/v1/sessions/"+e.sess+"/shares", `{"watermarkLogo":{}}`).code(t); c != "invalid_input" {
			t.Errorf("xoá logo rồi vẫn tạo link đóng logo được: mã %q", c)
		}

		var reqs []RenderRequest
		e.render = func(r RenderRequest) ([]byte, error) {
			reqs = append(reqs, r)
			return jpegOf("da-dong-logo"), nil
		}
		g := e.guest()
		r := g.want(200, "GET", marked.URL+"/photos/"+img+"/image/preview", "")
		if r.body != string(jpegOf("da-dong-logo")) || len(reqs) != 1 {
			t.Fatalf("ảnh album: %d %q, dựng %d lần", r.status, r.body, len(reqs))
		}
		if reqs[0].ShareID != marked.ID || reqs[0].Logo == nil || reqs[0].Logo.SHA256 == nil ||
			hex.EncodeToString(reqs[0].Logo.SHA256) != infoA.SHA256 || reqs[0].Logo.Position != watermark.PosTopRight ||
			reqs[0].Logo.Scale != 0.3 || reqs[0].Logo.Opacity != 0.7 || reqs[0].Logo.PNG != nil {
			t.Errorf("yêu cầu dựng link cũ: %+v logo=%+v", reqs[0], reqs[0].Logo)
		}
		reqs = nil
		g.want(200, "GET", later.URL+"/photos/"+img+"/image/preview", "")
		if len(reqs) != 1 || reqs[0].Logo == nil || hex.EncodeToString(reqs[0].Logo.SHA256) != infoB.SHA256 {
			t.Errorf("yêu cầu dựng link mới: %+v", reqs)
		}

		// Trang khách không lộ metadata logo đóng dấu (hash, vị trí, cỡ, ảnh).
		if b := g.want(200, "GET", marked.URL+"/info", "").body; strings.Contains(b, infoA.SHA256) ||
			strings.Contains(b, infoB.SHA256) || strings.Contains(b, "position") ||
			strings.Contains(b, "top-right") || strings.Contains(b, "pngBase64") {
			t.Errorf("info của khách lộ logo đóng dấu: %s", b)
		}

		// Dựng hỏng hoặc trả rỗng: không bao giờ lùi về ảnh gốc.
		e.urls = nil
		for _, fail := range []func() ([]byte, error){
			func() ([]byte, error) { return nil, errors.New("hỏng") },
			func() ([]byte, error) { return nil, nil },
		} {
			e.render = func(RenderRequest) ([]byte, error) { return fail() }
			if r := g.do("GET", marked.URL+"/photos/"+img+"/image/preview", ""); r.status != 500 {
				t.Errorf("dựng hỏng cho link có logo: %d %s", r.status, r.body)
			}
		}
		if len(e.urls) != 0 {
			t.Errorf("dựng hỏng mà vẫn cấp URL ảnh gốc: %v", e.urls)
		}

		// Tải một ảnh và ZIP đi cùng đường dựng nên cũng có logo.
		e.render = func(r RenderRequest) ([]byte, error) {
			if r.Logo == nil || r.Logo.SHA256 == nil {
				t.Errorf("tải ảnh bỏ logo: %+v", r)
			}
			return jpegOf("co-logo-" + string(r.Tier)), nil
		}
		one := g.want(200, "GET", dl.URL+"/photos/"+img+"/download", "")
		if one.body != string(jpegOf("co-logo-preview")) {
			t.Errorf("tải một ảnh: %q", one.body)
		}
		z := g.want(200, "GET", dl.URL+"/download", "")
		if !bytes.Contains([]byte(z.body), jpegOf("co-logo-preview")) {
			t.Error("ZIP thiếu bản đã đóng logo")
		}
		// Link cũ vẫn còn logo trong danh sách dù tài khoản đã xoá logo.
		list.Shares = nil
		owner.want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").into(t, &list)
		for _, s := range list.Shares {
			if s.ID == marked.ID && (!s.HasLogo || s.WatermarkLogo == nil || s.WatermarkLogo.SHA256 != infoA.SHA256) {
				t.Errorf("sau khi xoá logo, link cũ đổi: %+v", s)
			}
		}
		e.logs.Reset() // hai lượt dựng hỏng ở trên là cố ý
		if e.logs.Len() > 0 {
			t.Errorf("log lỗi bất ngờ: %s", e.logs)
		}
	})
}

func TestShareNeedsRendererForLogo(t *testing.T) {
	s := &service{now: time.Now, cost: 0, repo: memOnly().repo(), canRender: false}
	in := createInput{WatermarkLogo: &watermarkLogoRequest{}}
	if _, _, err := s.createShare(t.Context(), ids.New(), ids.New(), in); !errors.Is(err, ErrInvalid) {
		t.Errorf("không có Render: %v, muốn ErrInvalid", err)
	}
}
