package gallery

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
)

// jpegOf trả byte bắt đầu như một JPEG, đủ cho phép nhận dạng nội dung.
func jpegOf(s string) []byte { return append([]byte("\xff\xd8\xff\xe0"), s...) }

func unzip(t *testing.T, body string) (names []string, files map[string]string) {
	t.Helper()
	zr, err := zip.NewReader(strings.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatalf("ZIP hỏng: %v", err)
	}
	files = map[string]string{}
	for _, f := range zr.File {
		if f.Method != zip.Store || f.Flags&0x8 != 0 {
			t.Errorf("%s: method %d flags %x, muốn Store có cỡ ghi trước", f.Name, f.Method, f.Flags)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc) // kiểm luôn CRC
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		names = append(names, f.Name)
		files[f.Name] = string(b)
	}
	return names, files
}

func TestDownloadIsOptIn(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		off, on := e.share(`{}`), e.share(`{"allowDownload":true,"password":"mat-khau-dai"}`)
		paths := []string{"/download", "/photos/" + img + "/download"}
		g := e.guest()
		for _, p := range paths {
			if c := g.want(403, "GET", off.URL+p, "").code(t); c != "forbidden" {
				t.Errorf("%s: mã %q", p, c)
			}
			g.want(403, "HEAD", off.URL+p, "")
			g.want(401, "GET", on.URL+p, "")
		}
		if b := g.want(200, "GET", off.URL+"/info", "").body; !strings.Contains(b, `"download":false`) {
			t.Errorf("info: %s", b)
		}
		g.want(204, "POST", on.URL+"/unlock", `{"password":"mat-khau-dai"}`)
		if b := g.want(200, "GET", on.URL+"/info", "").body; !strings.Contains(b, `"download":true`) {
			t.Errorf("info: %s", b)
		}
		for _, p := range paths {
			g.want(200, "GET", on.URL+p, "")
		}
		var list struct{ Shares []sharePayload }
		e.as(e.owner).want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").into(t, &list)
		for _, s := range list.Shares {
			if s.AllowDownload != (s.ID == on.ID) {
				t.Errorf("danh sách link: %+v", s)
			}
		}

		expired := e.share(`{"allowDownload":true,"expiresInDays":1}`)
		e.as(e.owner).want(204, "DELETE", "/v1/shares/"+on.ID, "")
		e.clock.add(24 * time.Hour)
		for _, p := range paths {
			g.want(404, "GET", on.URL+p, "")
			g.want(404, "GET", expired.URL+p, "")
		}
	})
}

func TestDownloadZip(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Second) }
		specs := []string{"DSC_1.NEF", "dsc_1.JPG", "../../etc/x:y.NEF", "HONG.NEF", "DSC_1-2.NEF"}
		var ids []string
		for i, name := range specs {
			ids = append(ids, f.photo(t, e.sess, photoSpec{name: name, at: at(i)}))
		}
		f.photo(t, e.sess, photoSpec{name: "LOAI.NEF", rejected: true})
		e.render = func(r RenderRequest) ([]byte, error) {
			if !r.Bulk || r.Tier != protocol.TierPreview || !r.Graded || r.Watermark != "© Việt" {
				t.Errorf("yêu cầu dựng: %+v", r)
			}
			if r.ImageID == ids[3] {
				return nil, errors.New("hỏng")
			}
			return jpegOf(r.ImageID), nil
		}
		sh := e.share(`{"allowDownload":true,"showFilenames":true,"graded":true,"watermark":"© Việt","title":"Cưới: Minh/Lan"}`)
		g := e.guest()
		r := g.want(200, "GET", sh.URL+"/download", "")
		if _, p, err := mime.ParseMediaType(r.header.Get("Content-Disposition")); err != nil || p["filename"] != "Cưới_ Minh_Lan.zip" {
			t.Errorf("Content-Disposition %q: %v", r.header.Get("Content-Disposition"), err)
		}
		names, files := unzip(t, r.body)
		if want := "[DSC_1.jpg dsc_1-2.jpg _.._etc_x_y.jpg DSC_1-2-2.jpg ANH-THIEU.txt]"; fmt.Sprint(names) != want {
			t.Errorf("tên = %v, muốn %v", names, want)
		}
		if files["DSC_1.jpg"] != string(jpegOf(ids[0])) || files["DSC_1-2-2.jpg"] != string(jpegOf(ids[4])) {
			t.Error("nội dung không phải ảnh đã dựng")
		}
		if !strings.Contains(files["ANH-THIEU.txt"], "4. HONG\r\n") {
			t.Errorf("danh sách thiếu: %q", files["ANH-THIEU.txt"])
		}
		if len(e.urls)+e.opens != 0 {
			t.Error("dựng hỏng mà vẫn đọc file gốc")
		}

		// Không trả ảnh cho link có đóng dấu cũng phải là lỗi, không phải "dùng ảnh gốc".
		e.render = nil
		_, files = unzip(t, g.want(200, "GET", sh.URL+"/download", "").body)
		if len(files) != 1 || e.opens != 0 {
			t.Errorf("phát ảnh chưa đóng dấu: %d mục, đọc gốc %d lần", len(files), e.opens)
		}

		// Tên file không được lộ khi chủ album không bật; ảnh không có gì để áp thì
		// giống hệt file album đang hiện.
		plain := e.share(`{"allowDownload":true}`)
		r = g.want(200, "GET", plain.URL+"/download", "")
		names, files = unzip(t, r.body)
		if fmt.Sprint(names) != "[anh-0001.jpg anh-0002.jpg anh-0003.jpg anh-0004.jpg anh-0005.jpg]" ||
			strings.Contains(r.body, "DSC") || files["anh-0002.jpg"] != string(jpegOf("gốc "+ids[1]+" preview")) {
			t.Errorf("album thường: %v", names)
		}

		// Chỉ ảnh của CHÍNH người này.
		g.want(200, "GET", plain.URL+"/info", "")
		other := e.guest()
		other.want(200, "GET", plain.URL+"/info", "")
		g.want(204, "PUT", plain.URL+"/photos/"+ids[2]+"/favourite", "")
		other.want(204, "PUT", plain.URL+"/photos/"+ids[1]+"/favourite", "")
		_, files = unzip(t, g.want(200, "GET", plain.URL+"/download?favourites=1", "").body)
		if len(files) != 1 || files["anh-0001.jpg"] != string(jpegOf("gốc "+ids[2]+" preview")) {
			t.Errorf("yêu thích: %v", files)
		}
		e.guest().want(400, "GET", plain.URL+"/download?favourites=1", "")

		opens := e.opens
		if r := g.want(200, "HEAD", plain.URL+"/download", ""); r.body != "" || e.opens != opens {
			t.Error("HEAD không được dựng ZIP")
		}
	})
}

func TestDownloadZipPages(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		for range zipPageSize + 3 { // cùng thời điểm chụp: con trỏ phải phân biệt bằng id
			f.photo(t, e.sess, photoSpec{})
		}
		names, _ := unzip(t, e.guest().want(200, "GET", e.share(`{"allowDownload":true}`).URL+"/download", "").body)
		if len(names) != zipPageSize+3 {
			t.Errorf("%d ảnh, muốn %d", len(names), zipPageSize+3)
		}
	})
}

func TestDownloadOnePhoto(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img, rejected := f.photo(t, e.sess, photoSpec{name: "BI_MAT.NEF"}), f.photo(t, e.sess, photoSpec{rejected: true})
		plain := e.share(`{"allowDownload":true}`)
		named := e.share(`{"allowDownload":true,"showFilenames":true,"watermark":"x"}`)
		g := e.guest()
		path := "/photos/" + img + "/download"

		r := g.want(200, "GET", plain.URL+path, "")
		if r.body != string(jpegOf("gốc "+img+" preview")) || r.header.Get("Content-Type") != "image/jpeg" ||
			r.header.Get("Content-Disposition") != "attachment; filename=anh-"+img[28:]+".jpg" {
			t.Errorf("%q %v", r.body, r.header)
		}
		g.want(404, "GET", plain.URL+"/photos/"+rejected+"/download", "")
		opens := e.opens

		e.render = func(r RenderRequest) ([]byte, error) {
			if r.Bulk {
				t.Error("tải một ảnh phải dùng chung cache với lúc xem")
			}
			return jpegOf("dấu"), nil
		}
		r = g.want(200, "GET", named.URL+path, "")
		if r.body != string(jpegOf("dấu")) || r.header.Get("Content-Disposition") != "attachment; filename=BI_MAT.jpg" {
			t.Errorf("%q %v", r.body, r.header)
		}
		e.render = func(RenderRequest) ([]byte, error) { return nil, ErrUnavailable }
		g.want(404, "GET", named.URL+path, "")
		e.render = nil
		g.want(500, "GET", named.URL+path, "")
		if e.opens != opens {
			t.Error("dựng hỏng mà vẫn đọc file gốc")
		}

		e.open = func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("<script>")), nil }
		g.want(404, "GET", plain.URL+path, "")
	})
}

// slowZip mở một lượt tải bị giữ lại ở ảnh thứ hai cho tới khi gate đóng.
func slowZip(t *testing.T, e *env) (gate chan struct{}, started chan struct{}, stopped chan error) {
	gate, started, stopped = make(chan struct{}), make(chan struct{}, 64), make(chan error, 64)
	e.renderCtx = func(ctx context.Context, r RenderRequest) ([]byte, error) {
		started <- struct{}{}
		select {
		case <-gate:
			return jpegOf(r.ImageID), nil
		case <-ctx.Done():
			stopped <- ctx.Err()
			return nil, ctx.Err()
		}
	}
	return gate, started, stopped
}

func waitFor[T any](t *testing.T, c <-chan T, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatalf("chờ mãi không thấy: %s", what)
	}
}

func TestDownloadLimitsAndDisconnect(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		f.photo(t, e.sess, photoSpec{})
		gate, started, stopped := slowZip(t, e)
		const body = `{"allowDownload":true,"graded":true}`
		shares := []createResponse{e.share(body), e.share(body), e.share(body)}
		start := func(u string) *http.Response {
			t.Helper()
			res, err := http.Get(u + "/download")
			if err != nil || res.StatusCode != 200 {
				t.Fatalf("mở lượt tải: %v %v", res, err)
			}
			waitFor(t, started, "bắt đầu dựng")
			return res
		}
		busy := func(u string) {
			t.Helper()
			r := e.guest().want(429, "GET", u+"/download", "")
			if r.code(t) != codeDownloadBusy || r.header.Get("Retry-After") == "" {
				t.Errorf("%s %v", r.body, r.header)
			}
			e.guest().want(429, "HEAD", u+"/download", "")
		}
		a1, a2 := start(shares[0].URL), start(shares[0].URL)
		busy(shares[0].URL)
		b1, b2 := start(shares[1].URL), start(shares[1].URL)
		busy(shares[2].URL) // link này chưa tải gì nhưng cả server đã đầy

		// Khách đóng tab: việc đang dựng phải dừng và trả lại suất.
		a1.Body.Close()
		waitFor(t, stopped, "dừng dựng khi khách ngắt")
		for i := 0; ; i++ {
			if e.guest().do("HEAD", shares[2].URL+"/download", "").status == 200 {
				break
			}
			if i > 200 {
				t.Fatal("suất không được trả lại")
			}
			time.Sleep(10 * time.Millisecond)
		}

		close(gate)
		for _, res := range []*http.Response{a2, b1, b2} {
			b, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			unzip(t, string(b))
		}
	})
}

// Thu hồi giữa chừng: khách phải thấy tải HỎNG, không phải một ZIP trông như đủ.
func TestDownloadStopsWhenRevoked(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		for i := range 3 {
			f.photo(t, e.sess, photoSpec{at: t0.Add(time.Duration(i) * time.Second)})
		}
		gate, started, _ := slowZip(t, e)
		sh := e.share(`{"allowDownload":true,"graded":true}`)
		res, err := http.Get(sh.URL + "/download")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		waitFor(t, started, "bắt đầu dựng")
		e.as(e.owner).want(204, "DELETE", "/v1/shares/"+sh.ID, "")
		close(gate)
		if b, err := io.ReadAll(res.Body); err == nil {
			t.Errorf("nhận trọn %d byte dù link đã thu hồi", len(b))
		}
		if n := len(started); n != 0 {
			t.Errorf("vẫn dựng thêm %d ảnh sau khi thu hồi", n)
		}
	})
}

// Ảnh bị loại trong lúc ZIP đang dựng thì không được gửi nữa.
func TestDownloadSkipsRejectedMidway(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		f.photo(t, e.sess, photoSpec{at: t0})
		second := f.photo(t, e.sess, photoSpec{at: t0.Add(time.Second)})
		gate, started, _ := slowZip(t, e)
		sh := e.share(`{"allowDownload":true,"graded":true}`)
		res, err := http.Get(sh.URL + "/download")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		waitFor(t, started, "bắt đầu dựng ảnh đầu")
		f.update(t, second, photoSpec{rejected: true})
		close(gate)
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		names, _ := unzip(t, string(b))
		if len(names) != 1 || len(started) != 0 {
			t.Errorf("%v, dựng thêm %d ảnh", names, len(started))
		}
	})
}

// Khách ngừng nhận mà không ngắt kết nối thì lượt tải phải tự kết thúc.
func TestDownloadStalledClient(t *testing.T) {
	f := memOnly()
	e := newEnv(t, f)
	e.h.stall = 200 * time.Millisecond
	f.photo(t, e.sess, photoSpec{})
	big := jpegOf(strings.Repeat("x", 30<<20)) // lớn hơn mọi bộ đệm TCP
	e.open = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(big)), nil }
	sh := e.share(`{"allowDownload":true}`)
	u, _ := url.Parse(sh.URL)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "GET %s/download HTTP/1.1\r\nHost: %s\r\n\r\n", u.Path, u.Host)
	total := func() int { e.h.zips.mu.Lock(); defer e.h.zips.mu.Unlock(); return e.h.zips.total }
	for _, want := range []int{1, 0} {
		for i := 0; total() != want; i++ {
			if i > 1000 {
				t.Fatalf("số lượt tải mãi không về %d", want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// Hạn ghi của lượt tải không được dính lại trên kết nối keep-alive.
func TestDownloadLeavesConnectionUsable(t *testing.T) {
	f := memOnly()
	e := newEnv(t, f)
	e.h.stall = 100 * time.Millisecond
	f.photo(t, e.sess, photoSpec{})
	sh := e.share(`{"allowDownload":true}`)
	g := e.guest()
	g.want(200, "GET", sh.URL+"/download", "")
	time.Sleep(200 * time.Millisecond)
	// PUT chứ không GET: Transport tự thử lại GET trên kết nối mới và che mất lỗi.
	g.want(400, "POST", sh.URL+"/unlock", `{"password":"x"}`)
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"DSC_1": "DSC_1", "../../a": "_.._a", `C:\x`: "C__x", "": "", " .. ": "", "a\x00\nb": "ab",
		"con": "_con", "Lpt1.x": "_Lpt1.x", "COM10": "COM10", "\u202egpj": "gpj", "a\xffb": "a_b",
		"e\u0302": "ê", strings.Repeat("ă", 100): strings.Repeat("ă", 75),
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, muốn %q", in, got, want)
		}
	}
}
