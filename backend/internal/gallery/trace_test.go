package gallery

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/trace"
	"github.com/hauph/camera/backend/internal/protocol"
)

var traceTestKey = []byte("khoa-truy-vet-thu-nghiem-32-byte")

// tracedJPEG tạo JPEG như đường dựng ảnh album: nhúng mã rồi nén q85.
func tracedJPEG(t *testing.T, code trace.Code, traced bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 400, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 400; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(60 + x/4), uint8(80 + y/5), uint8(100 + (x+y)%50), 255})
		}
	}
	if traced {
		if !trace.Embed(img, code) {
			t.Fatal("Embed từ chối ảnh thử")
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func traceBody(t *testing.T, jpg []byte) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"imageBase64": base64.StdEncoding.EncodeToString(jpg)})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestSharesOfOwner(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r := f.repo()
		a, b := f.user(t), f.user(t)
		sa, sb := f.session(t, a), f.session(t, b)
		live := mustCreate(t, r, newShare(a, sa))
		otherSession := mustCreate(t, r, newShare(a, f.session(t, a)))
		revoked := newShare(a, sa)
		revoked.RevokedAt = ptrTime(t0.Add(time.Hour))
		mustCreate(t, r, revoked)
		foreign := mustCreate(t, r, newShare(b, sb))

		list, err := r.SharesOfOwner(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, s := range list {
			got[s.ID] = true
		}
		for _, want := range []string{live.ID, otherSession.ID, revoked.ID} {
			if !got[want] {
				t.Errorf("thiếu link %s của chủ", want)
			}
		}
		if got[foreign.ID] || len(got) != 3 {
			t.Errorf("lẫn link người khác hoặc thừa: %v", got)
		}
		if _, err := r.SharesOfOwner(ctx, "khong-phai-uuid"); !errors.Is(err, ErrNotFound) {
			t.Errorf("chủ sai: %v, muốn ErrNotFound", err)
		}
	})
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestTraceImage(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		e.h.d.TraceKey = traceTestKey
		owner := e.as(e.owner)

		// Tạo ba link cùng chủ ở ba trạng thái sau khi đồng hồ chạy qua hạn 1 ngày.
		active := e.share(`{"expiresInDays":30,"title":"Link còn sống"}`)
		revoked := e.share(`{"expiresInDays":30,"title":"Link đã thu hồi"}`)
		expired := e.share(`{"expiresInDays":1,"title":"Link hết hạn"}`)
		owner.want(204, "DELETE", "/v1/shares/"+revoked.ID, "")
		e.clock.add(48 * time.Hour)
		// Link cùng chủ nhưng buổi khác để chắc response mang đúng session.
		otherSess := f.session(t, e.owner)
		otherResp := owner.want(201, "POST", "/v1/sessions/"+otherSess+"/shares",
			`{"expiresInDays":30,"title":"Buổi khác"}`)
		var otherShare createResponse
		otherResp.into(t, &otherShare)

		// Chủ khác có link riêng.
		strangerID := f.user(t)
		strangerSess := f.session(t, strangerID)
		stranger := e.as(strangerID)
		var strangerShare createResponse
		stranger.want(201, "POST", "/v1/sessions/"+strangerSess+"/shares",
			`{"expiresInDays":30,"title":"Của người khác"}`).into(t, &strangerShare)

		verify := func(c *client, jpg []byte) traceResponse {
			t.Helper()
			var out traceResponse
			c.want(200, "POST", "/v1/leak-trace", traceBody(t, jpg)).into(t, &out)
			return out
		}

		// Tìm đúng link + mang đủ id, buổi, tiêu đề, trạng thái.
		for _, c := range []struct {
			cr     createResponse
			status string
			title  string
			sess   string
		}{
			{active, "active", "Link còn sống", e.sess},
			{revoked, "revoked", "Link đã thu hồi", e.sess},
			{expired, "expired", "Link hết hạn", e.sess},
			{otherShare, "active", "Buổi khác", otherSess},
		} {
			out := verify(owner, tracedJPEG(t, trace.Derive(traceTestKey, c.cr.ID), true))
			if !out.Found || out.Share == nil {
				t.Fatalf("không khớp link %s: %+v", c.title, out)
			}
			if out.Share.ID != c.cr.ID || out.Share.SessionID != c.sess || out.Share.Title != c.title || out.Share.Status != c.status {
				t.Errorf("khớp sai: %+v, muốn id=%s sess=%s title=%s status=%s",
					out.Share, c.cr.ID, c.sess, c.title, c.status)
			}
		}

		// Ảnh không có dấu: trả "không tìm thấy dấu" rõ ràng, không lỗi.
		out := verify(owner, tracedJPEG(t, trace.Code{}, false))
		if out.Found || out.Share != nil || out.Message != traceNotFoundMessage {
			t.Errorf("ảnh không dấu: %+v", out)
		}

		// Ảnh mang mã link của CHỦ KHÁC: không lộ, chỉ báo không tìm thấy.
		foreign := tracedJPEG(t, trace.Derive(traceTestKey, strangerShare.ID), true)
		if out := verify(owner, foreign); out.Found || out.Share != nil || out.Message != traceNotFoundMessage {
			t.Errorf("lộ link người khác: %+v", out)
		}
		// Và chủ khác cũng không thấy link của chủ này.
		own := tracedJPEG(t, trace.Derive(traceTestKey, active.ID), true)
		if out := verify(stranger, own); out.Found || out.Share != nil {
			t.Errorf("người khác thấy link không phải của mình: %+v", out)
		}
		// Chính chủ khác thấy link của mình.
		if out := verify(stranger, foreign); !out.Found || out.Share == nil || out.Share.ID != strangerShare.ID {
			t.Errorf("chủ không thấy link mình: %+v", out)
		}

		// Không ghi log mã hay nội dung ảnh.
		if strings.Contains(e.logs.String(), trace.Derive(traceTestKey, active.ID).String()) || e.logs.Len() != 0 {
			t.Errorf("log bất ngờ: %s", e.logs)
		}
	})
}

func TestTraceImageAuthAndValidation(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		// Chưa cấu hình khoá: tính năng tắt rõ ràng.
		owner := e.as(e.owner)
		if c := owner.want(http.StatusNotImplemented, "POST", "/v1/leak-trace",
			traceBody(t, tracedJPEG(t, trace.Code{}, false))).code(t); c != protocol.ErrCodeNotConfigured {
			t.Errorf("chưa cấu hình: mã %q", c)
		}
		e.h.d.TraceKey = traceTestKey

		// Chưa đăng nhập: 401 (RequireAuth của tầng api).
		e.guest().want(401, "POST", "/v1/leak-trace", `{}`)
		// Chủ khác không có lượt nào bị tiêu ở đây vì tất cả dưới là lỗi đầu vào.
		bad := tracedJPEG(t, trace.Code{}, false)
		for name, body := range map[string]string{
			"thiếu imageBase64": `{}`,
			"base64 hỏng":       `{"imageBase64":"***"}`,
			"trường lạ":         `{"imageBase64":"` + base64.StdEncoding.EncodeToString(bad) + `","x":1}`,
			"không phải ảnh":    `{"imageBase64":"` + base64.StdEncoding.EncodeToString([]byte("khong phai anh")) + `"}`,
			"nội dung không phải JSON ảnh": `{"imageBase64":"` +
				base64.StdEncoding.EncodeToString([]byte("GIF89a")) + `"}`,
		} {
			r := owner.want(400, "POST", "/v1/leak-trace", body)
			if c := r.code(t); c != protocol.ErrCodeInvalidInput {
				t.Errorf("%s: mã %q", name, c)
			}
		}
		r := owner.want(400, "POST", "/v1/leak-trace", `{"imageBase64":"`+
			base64.StdEncoding.EncodeToString(bad)+`"}`,
			"Content-Type", "text/plain")
		if c := r.code(t); c != protocol.ErrCodeInvalidInput {
			t.Errorf("sai Content-Type: %q", c)
		}

		// Quá dung lượng: chặn trước khi giải ảnh.
		huge := base64.StdEncoding.EncodeToString(make([]byte, trace.MaxBytes+100))
		if c := owner.want(400, "POST", "/v1/leak-trace",
			`{"imageBase64":"`+huge+`"}`).code(t); c != protocol.ErrCodeInvalidInput {
			t.Errorf("quá cỡ: %q", c)
		}
	})
}

func TestTraceRateLimit(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		e.h.d.TraceKey = traceTestKey
		owner := e.as(e.owner)
		// Lượt đầu vào lỗi vẫn bị đếm: chặn trước khi giải mã là chủ ý.
		for i := 0; i < traceMaxPerOwner; i++ {
			owner.want(400, "POST", "/v1/leak-trace", `{}`)
		}
		r := owner.want(429, "POST", "/v1/leak-trace", `{}`)
		if r.header.Get("Retry-After") == "" || r.code(t) != "rate_limited" {
			t.Errorf("429 thiếu Retry-After hoặc sai mã: %v %s", r.header, r.body)
		}
		// Tài khoản khác không bị khoá lây.
		e.as(f.user(t)).want(400, "POST", "/v1/leak-trace", `{}`)
		// Hết cửa sổ thì thử lại được.
		e.clock.add(traceWindow + time.Second)
		owner.want(400, "POST", "/v1/leak-trace", `{}`)
	})
}

func TestTraceBusySlot(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		e.h.d.TraceKey = traceTestKey
		for i := 0; i < traceConcurrency; i++ {
			e.h.traceSlots <- struct{}{}
		}
		defer func() {
			for i := 0; i < traceConcurrency; i++ {
				<-e.h.traceSlots
			}
		}()
		r := e.as(e.owner).want(429, "POST", "/v1/leak-trace",
			traceBody(t, tracedJPEG(t, trace.Code{}, false)))
		if r.code(t) != "rate_limited" {
			t.Errorf("bận: mã %q", r.code(t))
		}
	})
}

// Trace bật thì ảnh preview phải luôn đi qua Render (kể cả link không chỉnh màu,
// không đóng dấu) để có dấu chìm; thumbnail thì bỏ qua cho nhẹ lưới album.
func TestTraceForcesPreviewRender(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		e.h.d.TraceKey = traceTestKey
		img := f.photo(t, e.sess, photoSpec{})
		sh := e.share(`{"allowDownload":true}`)
		var got []RenderRequest
		e.render = func(r RenderRequest) ([]byte, error) {
			got = append(got, r)
			return tracedJPEG(t, trace.Derive(traceTestKey, r.ShareID), true), nil
		}
		g := e.guest()
		r := g.want(200, "GET", sh.URL+"/photos/"+img+"/image/preview", "")
		if body := r.body; len(body) == 0 || len(got) != 1 || got[0].ShareID != sh.ID || got[0].Tier != protocol.TierPreview {
			t.Fatalf("preview không được dựng kèm ShareID: %+v", got)
		}
		if out, ok, err := trace.DecodeBytes([]byte(r.body)); err != nil || !ok || out != trace.Derive(traceTestKey, sh.ID) {
			t.Errorf("ảnh preview trả về không mang mã link: %s %v %v", out, ok, err)
		}
		// Bản tải về đi cùng đường preview nên cũng có dấu.
		if r := g.want(200, "GET", sh.URL+"/photos/"+img+"/download", ""); len(r.body) == 0 || got[len(got)-1].ShareID != sh.ID {
			t.Errorf("download không được dựng kèm ShareID: %+v", got)
		}
		// Thumbnail: không gọi Render, vẫn chuyển hướng ảnh nguồn.
		got = nil
		g.want(302, "GET", sh.URL+"/photos/"+img+"/image/thumb", "")
		if len(got) != 0 {
			t.Errorf("thumbnail bị dựng lại: %+v", got)
		}
		// Link KHÁC có mã khác nên ảnh dựng lại, không dùng chung cache.
		sh2 := e.share(`{"title":"link 2"}`)
		g.want(200, "GET", sh2.URL+"/photos/"+img+"/image/preview", "")
		if len(got) != 1 || got[0].ShareID != sh2.ID {
			t.Errorf("link thứ hai dùng nhầm ảnh: %+v", got)
		}
	})
}

// Render trả nil (không dựng) khi đang bật truy vết phải thành lỗi, không được
// lặng lẽ chuyển hướng ảnh gốc chưa có dấu.
func TestTraceMissingRenderIsError(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		e.h.d.TraceKey = traceTestKey
		img := f.photo(t, e.sess, photoSpec{})
		sh := e.share(`{}`)
		e.render = func(RenderRequest) ([]byte, error) { return nil, nil }
		g := e.guest()
		if r := g.do("GET", sh.URL+"/photos/"+img+"/image/preview", ""); r.status != 500 || r.header.Get("Location") != "" {
			t.Errorf("Render nil: %d %q", r.status, r.header.Get("Location"))
		}
		// Thiếu hẳn đường dựng (bản triển khai không có kho đọc được): từ chối ảnh.
		e.h.d.Render = nil
		if r := g.do("GET", sh.URL+"/photos/"+img+"/image/preview", ""); r.status != 404 || r.header.Get("Location") != "" {
			t.Errorf("thiếu Render: %d %q", r.status, r.header.Get("Location"))
		}
	})
}

func TestNewRejectsShortTraceKey(t *testing.T) {
	d := Deps{
		Repo: NewMemRepo(nil), PublicBaseURL: "https://anh.example",
		DownloadURL: func(context.Context, string, string, protocol.AssetTier) (string, error) { return "", nil },
		RequireAuth: func(h http.HandlerFunc) http.HandlerFunc { return h },
		UserID:      func(context.Context) (string, bool) { return "", false },
		TraceKey:    []byte("ngan"),
	}
	if _, err := New(d); err == nil {
		t.Error("TraceKey ngắn được chấp nhận")
	}
	d.TraceKey = traceTestKey
	if _, err := New(d); err != nil {
		t.Errorf("TraceKey hợp lệ bị từ chối: %v", err)
	}
}
