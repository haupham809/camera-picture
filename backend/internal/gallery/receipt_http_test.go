package gallery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
)

func receiptBody(t *testing.T, name, note string, sig []byte) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{
		"name": name, "note": note, "signaturePngBase64": b64(sig),
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func validReceiptBody(t *testing.T, name string) string {
	return receiptBody(t, name, "đã nhận đủ ảnh", makeSignaturePNG(t, false))
}

type guestInfoReceipt struct {
	Receipt          bool
	ReceiptConfirmed *guestReceiptPayload
}

func TestReceiptRules(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{name: "BI_MAT.NEF"})
		old := e.share("")
		g := e.guest()
		info := g.want(200, "GET", old.URL+"/info", "").body
		if strings.Contains(info, "receipt") {
			t.Errorf("link cũ lộ khoá receipt: %s", info)
		}
		g.want(404, "POST", old.URL+"/receipt", validReceiptBody(t, "Lan"))
		g.want(404, "GET", old.URL+"/receipt/pdf", "")
		if l := e.as(e.owner).want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").body; strings.Contains(l, "receipt") {
			t.Errorf("danh sách có link cũ: %s", l)
		}
		for _, body := range []string{`{"receipt":"x"}`, `{"receipt":1}`} {
			if c := e.as(e.owner).want(400, "POST", "/v1/sessions/"+e.sess+"/shares", body).code(t); c != protocol.ErrCodeInvalidInput {
				t.Errorf("%s: mã %q", body, c)
			}
		}

		sh := e.share(`{"receipt":true,"title":"Có biên nhận"}`)
		var gi guestInfoReceipt
		g.want(200, "GET", sh.URL+"/info", "").into(t, &gi)
		if !gi.Receipt || gi.ReceiptConfirmed != nil {
			t.Errorf("info ban đầu: %+v", gi)
		}
		var list struct {
			Shares []sharePayload `json:"shares"`
		}
		e.as(e.owner).want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").into(t, &list)
		found := false
		for _, v := range list.Shares {
			if v.ID == sh.ID {
				found = true
				if !v.Receipt || v.ReceiptSummary != nil {
					t.Errorf("danh sách link chưa có biên nhận: %+v", v)
				}
			}
		}
		if !found {
			t.Fatal("không thấy link trong danh sách")
		}

		// Liên kết có mật khẩu: chưa mở khoá thì không xác nhận hay tải PDF được.
		pw := e.share(`{"receipt":true,"password":"hoa-hong-2026"}`)
		pg := e.guest()
		if r := pg.want(200, "GET", pw.URL+"/info", ""); r.body != "{\"locked\":true}\n" {
			t.Errorf("info khi khoá: %s", r.body)
		}
		for _, rt := range [][3]string{
			{"POST", "/receipt", validReceiptBody(t, "Lan")},
			{"GET", "/receipt/pdf", ""},
		} {
			if c := pg.want(401, rt[0], pw.URL+rt[1], rt[2]).code(t); c != codePasswordRequired {
				t.Errorf("khoá %s %s: mã %q", rt[0], rt[1], c)
			}
		}
		pg.want(204, "POST", pw.URL+"/unlock", `{"password":"hoa-hong-2026"}`)
		pg.want(201, "POST", pw.URL+"/receipt", validReceiptBody(t, "Lan"))
		pg.want(200, "GET", pw.URL+"/receipt/pdf", "")

		// Kiểm dữ liệu công khai; các lượt hỏng không được tạo biên nhận.
		badSig := b64(makeSignaturePNG(t, true))
		for _, body := range []string{
			``, `{}`, `{"name":"","signaturePngBase64":"` + badSig + `"}`,
			`{"name":"` + strings.Repeat("a", 61) + `","signaturePngBase64":"` + badSig + `"}`,
			`{"name":"Lan","note":"` + strings.Repeat("ă", 1001) + `","signaturePngBase64":"` + badSig + `"}`,
			`{"name":"Lan","note":"\u0000","signaturePngBase64":"` + badSig + `"}`,
			`{"name":"Lan","signaturePngBase64":"không-phải-base64"}`,
			`{"name":"Lan","signaturePngBase64":"` + badSig + `"}`,
			`{"name":"Lan","signaturePngBase64":"` + b64([]byte("khong phai png")) + `"}`,
			`{"name":"Lan","signaturePngBase64":"` + b64(makeSignaturePNG(t, false)) + `","x":1}`,
			`{"name":"Lan","note":"a","signaturePngBase64":"` + b64(makeSignaturePNG(t, false)) + `","signaturePngBase64":"x"}`,
			`{"name":"Lan","note":"` + strings.Repeat("a", maxReceiptBodyBytes) + `","signaturePngBase64":"` + b64(makeSignaturePNG(t, false)) + `"}`,
		} {
			r := g.want(400, "POST", sh.URL+"/receipt", body)
			if c := r.code(t); c != protocol.ErrCodeInvalidInput {
				t.Errorf("%.40s: mã %q", body, c)
			}
		}
		g.want(400, "POST", sh.URL+"/receipt", validReceiptBody(t, "Lan"), "Content-Type", "text/plain")
		g.want(403, "POST", sh.URL+"/receipt", validReceiptBody(t, "Lan"), "Origin", "https://la.example")
		var receipts struct {
			Receipts []receiptPayload `json:"receipts"`
		}
		e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/receipts", "").into(t, &receipts)
		if len(receipts.Receipts) != 0 {
			t.Errorf("các lượt hỏng vẫn tạo biên nhận: %+v", receipts.Receipts)
		}

		// Giới hạn tốc độ: 20 lượt mỗi cửa sổ; lượt đầu thành công, 19 lượt sau trùng.
		g.want(201, "POST", sh.URL+"/receipt", validReceiptBody(t, "Lan"))
		for i := 2; i <= maxReceiptsClient; i++ {
			if c := g.want(409, "POST", sh.URL+"/receipt", validReceiptBody(t, "Lan")).code(t); c != codeReceiptExists {
				t.Errorf("lượt %d: mã %q", i, c)
			}
		}
		r := g.want(429, "POST", sh.URL+"/receipt", validReceiptBody(t, "Lan"))
		if r.header.Get("Retry-After") == "" || r.code(t) != codeRateLimited {
			t.Errorf("lượt quá trần: %v %s", r.header, r.body)
		}

		if img == "" {
			t.Fatal("thiếu ảnh")
		}
		stranger := e.as(f.user(t))
		e.guest().want(401, "GET", "/v1/shares/"+sh.ID+"/receipts", "")
		e.guest().want(401, "GET", "/v1/shares/"+sh.ID+"/receipt/pdf", "")
		for _, rt := range [][2]string{
			{"GET", "/v1/shares/" + sh.ID + "/receipts"},
			{"GET", "/v1/shares/" + sh.ID + "/receipt/pdf"},
			{"POST", "/v1/shares/" + sh.ID + "/receipts/" + ids.New() + "/reopen"},
		} {
			if c := stranger.want(404, rt[0], rt[1], "").code(t); c != protocol.ErrCodeNotFound {
				t.Errorf("%v người ngoài: mã %q", rt, c)
			}
		}
		if e.logs.Len() > 0 {
			t.Errorf("log lỗi bất ngờ: %s", e.logs)
		}
	})
}

func TestReceiptFlow(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		owner := e.as(e.owner)
		imgA := f.photo(t, e.sess, photoSpec{name: "A.NEF", at: t0.Add(-2 * time.Minute)})
		imgB := f.photo(t, e.sess, photoSpec{name: "B.NEF", at: t0.Add(-time.Minute)})
		sh := e.share(`{"receipt":true,"title":"Album biên nhận"}`)
		g := e.guest()
		var gi guestInfoReceipt
		g.want(200, "GET", sh.URL+"/info", "").into(t, &gi)
		if !gi.Receipt || gi.ReceiptConfirmed != nil {
			t.Fatalf("info ban đầu: %+v", gi)
		}

		bad := receiptBody(t, "<b>Cô dâu</b>", "ghi chú", makeSignaturePNG(t, true))
		g.want(400, "POST", sh.URL+"/receipt", bad)
		note := `Đã nhận đủ <script>alert(1)</script>`
		var made guestReceiptPayload
		g.want(201, "POST", sh.URL+"/receipt", receiptBody(t, " <b>Cô dâu</b> ", note, makeSignaturePNG(t, false))).into(t, &made)
		if made.ID == "" || made.Name != "<b>Cô dâu</b>" || made.Note != note || made.Count != 2 ||
			!made.ConfirmedAt.Equal(t0) || !regexp.MustCompile(`^[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}$`).MatchString(made.Code) {
			t.Fatalf("biên nhận vừa xác nhận: %+v", made)
		}
		if c := g.want(409, "POST", sh.URL+"/receipt", validReceiptBody(t, "Người khác")).code(t); c != codeReceiptExists {
			t.Errorf("xác nhận trùng: mã %q", c)
		}
		g.want(200, "GET", sh.URL+"/info", "").into(t, &gi)
		if gi.ReceiptConfirmed == nil || gi.ReceiptConfirmed.ID != made.ID || gi.ReceiptConfirmed.Name != "<b>Cô dâu</b>" ||
			gi.ReceiptConfirmed.Count != 2 || gi.ReceiptConfirmed.Code != made.Code {
			t.Errorf("info sau xác nhận: %+v", gi.ReceiptConfirmed)
		}
		if raw := g.want(200, "GET", sh.URL+"/info", "").body; strings.Contains(raw, "script") {
			t.Errorf("info lộ ghi chú/HTML: %s", raw)
		}

		// Bản chụp ổn định: loại, xoá, thêm ảnh sau đó không đổi biên nhận cũ.
		f.update(t, imgA, photoSpec{name: "A.NEF", rejected: true, at: t0.Add(-2 * time.Minute)})
		f.update(t, imgB, photoSpec{name: "B.NEF", deleted: true, at: t0.Add(-time.Minute)})
		f.photo(t, e.sess, photoSpec{name: "MOI.NEF", at: t0})

		var got struct {
			Receipts []receiptPayload `json:"receipts"`
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipts", "").into(t, &got)
		if len(got.Receipts) != 1 {
			t.Fatalf("owner đọc biên nhận: %+v", got.Receipts)
		}
		rc := got.Receipts[0]
		wantPhotos := []receiptPhotoPayload{{imgA, "A.NEF"}, {imgB, "B.NEF"}}
		if rc.ID != made.ID || rc.ShareID != sh.ID || rc.Name != "<b>Cô dâu</b>" || rc.Note != note ||
			rc.Count != 2 || fmt.Sprint(rc.Photos) != fmt.Sprint(wantPhotos) || !rc.Verified || rc.Code != made.Code ||
			rc.ReopenedAt != nil || rc.SignaturePngBase64 == "" {
			t.Fatalf("biên nhận đã lưu: %+v", rc)
		}
		if raw, err := base64.StdEncoding.DecodeString(rc.SignaturePngBase64); err != nil || !signatureHasInk(raw) {
			t.Errorf("chữ ký lưu không phải PNG có nét: %v", err)
		}

		// Danh sách link có trạng thái biên nhận hiện hành.
		var list struct {
			Shares []sharePayload `json:"shares"`
		}
		owner.want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").into(t, &list)
		var sum *receiptSummary
		for _, v := range list.Shares {
			if v.ID == sh.ID {
				sum = v.ReceiptSummary
			}
		}
		if sum == nil || sum.ID != made.ID || sum.Name != "<b>Cô dâu</b>" || sum.Count != 2 || !sum.ConfirmedAt.Equal(t0) {
			t.Errorf("tóm tắt biên nhận trong danh sách: %+v", sum)
		}

		// PDF: khách tải qua token, chủ tải qua API, cả hai đều hợp lệ.
		gpdf := g.want(200, "GET", sh.URL+"/receipt/pdf", "")
		if gpdf.header.Get("Content-Type") != "application/pdf" ||
			!strings.Contains(gpdf.header.Get("Content-Disposition"), ".pdf") {
			t.Errorf("header PDF khách: %v", gpdf.header)
		}
		parseReceiptPDF(t, []byte(gpdf.body))
		opdf := owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipt/pdf", "")
		parseReceiptPDF(t, []byte(opdf.body))
		enpdf := owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipt/pdf", "", "Accept-Language", "en-US")
		if enpdf.body == opdf.body {
			t.Error("PDF theo Accept-Language en giống bản vi")
		}
		parseReceiptPDF(t, []byte(enpdf.body))

		// Người ngoài không thấy gì.
		stranger := e.as(f.user(t))
		for _, rt := range [][2]string{
			{"GET", "/v1/shares/" + sh.ID + "/receipts"},
			{"GET", "/v1/shares/" + sh.ID + "/receipt/pdf"},
			{"POST", "/v1/shares/" + sh.ID + "/receipts/" + made.ID + "/reopen"},
		} {
			if c := stranger.want(404, rt[0], rt[1], "").code(t); c != protocol.ErrCodeNotFound {
				t.Errorf("%v: mã %q", rt, c)
			}
		}

		// Mở lại: khách xác nhận lại được, bản cũ thành lịch sử; mở lại lặp lại không đổi.
		for range 2 {
			owner.want(204, "POST", "/v1/shares/"+sh.ID+"/receipts/"+made.ID+"/reopen", "")
		}
		var gi2 guestInfoReceipt
		g.want(200, "GET", sh.URL+"/info", "").into(t, &gi2)
		if gi2.ReceiptConfirmed != nil {
			t.Errorf("mở lại rồi vẫn báo đã xác nhận: %+v", gi2.ReceiptConfirmed)
		}
		g.want(404, "GET", sh.URL+"/receipt/pdf", "")
		var second guestReceiptPayload
		e.clock.add(time.Minute)
		g.want(201, "POST", sh.URL+"/receipt", validReceiptBody(t, "Khách hai")).into(t, &second)
		if second.ID == made.ID || second.Name != "Khách hai" || second.Count != 1 {
			t.Errorf("xác nhận lại: %+v", second)
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipts", "").into(t, &got)
		if len(got.Receipts) != 2 || got.Receipts[0].ID != second.ID || got.Receipts[0].ReopenedAt != nil ||
			got.Receipts[0].Count != 1 || got.Receipts[0].Photos[0].Filename != "MOI.NEF" ||
			got.Receipts[1].ID != made.ID || got.Receipts[1].ReopenedAt == nil ||
			!got.Receipts[1].ReopenedAt.Equal(t0) || fmt.Sprint(got.Receipts[1].Photos) != fmt.Sprint(wantPhotos) {
			t.Errorf("lịch sử biên nhận HTTP: %+v", got.Receipts)
		}
		oldPDF := owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipt/pdf?id="+made.ID, "")
		parseReceiptPDF(t, []byte(oldPDF.body))

		// Thu hồi: khách 404, chủ vẫn xem được biên nhận đã có.
		owner.want(204, "DELETE", "/v1/shares/"+sh.ID, "")
		g.want(404, "POST", sh.URL+"/receipt", validReceiptBody(t, "Sau thu hồi"))
		g.want(404, "GET", sh.URL+"/receipt/pdf", "")
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipts", "")
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipt/pdf", "")

		if e.logs.Len() > 0 {
			t.Errorf("log lỗi bất ngờ: %s", e.logs)
		}
	})
}

func TestReceiptKeyMissingAndRotation(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		// Thiếu khoá: tạo link bật biên nhận bị từ chối rõ ràng, không bịa chữ ký.
		e := newEnvWithKey(t, f, nil)
		if c := e.as(e.owner).want(400, "POST", "/v1/sessions/"+e.sess+"/shares", `{"receipt":true}`).code(t); c != protocol.ErrCodeInvalidInput {
			t.Errorf("tạo link khi thiếu khoá: mã %q", c)
		}
		tok, _ := newToken()
		s := Share{
			ID: ids.New(), OwnerID: e.owner, SessionID: e.sess, TokenHash: hashToken(tok),
			Receipt: true, CreatedAt: t0, ExpiresAt: t0.Add(24 * time.Hour),
		}
		mustCreate(t, f.repo(), s)
		url := e.srv.URL + "/g/" + tok
		g := e.guest()
		if r := g.want(501, "POST", url+"/receipt", validReceiptBody(t, "Lan")); r.code(t) != protocol.ErrCodeNotConfigured {
			t.Errorf("xác nhận thiếu khoá: %s", r.body)
		}
		if r := g.want(501, "GET", url+"/receipt/pdf", ""); r.code(t) != protocol.ErrCodeNotConfigured {
			t.Errorf("PDF khách thiếu khoá: %s", r.body)
		}
		if r := e.as(e.owner).want(501, "GET", "/v1/shares/"+s.ID+"/receipts", ""); r.code(t) != protocol.ErrCodeNotConfigured {
			t.Errorf("chủ đọc thiếu khoá: %s", r.body)
		}
		if r := e.as(e.owner).want(501, "GET", "/v1/shares/"+s.ID+"/receipt/pdf", ""); r.code(t) != protocol.ErrCodeNotConfigured {
			t.Errorf("PDF chủ thiếu khoá: %s", r.body)
		}
	})
}

func TestReceiptKeyRotation(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		// Biên nhận ký bằng khoá cũ vẫn kiểm được khi server giữ khoá cũ trong danh sách.
		e := newEnvWithKeys(t, f, testReceiptKey, [][]byte{testReceiptOldKey})
		img := f.photo(t, e.sess, photoSpec{name: "A.NEF"})
		sh := e.share(`{"receipt":true}`)
		s := receiptShare(e.owner, e.sess)
		s.ID = sh.ID
		s.TokenHash = hashToken(sh.Token)
		// Dùng repo của env để ký bằng khoá cũ trên chính link vừa tạo.
		rc := Receipt{ID: ids.New(), Name: "Khách cũ", SignaturePNG: makeSignaturePNG(t, false), ConfirmedAt: t0}
		if err := f.repo().ConfirmReceipt(context.Background(), s, &rc, 10, func(x *Receipt) error {
			return SignReceipt(testReceiptOldKey, x)
		}); err != nil {
			t.Fatal(err)
		}
		_ = img
		owner := e.as(e.owner)
		var got struct {
			Receipts []receiptPayload `json:"receipts"`
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipts", "").into(t, &got)
		if len(got.Receipts) != 1 || !got.Receipts[0].Verified {
			t.Fatalf("biên nhận khoá cũ: %+v", got.Receipts)
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/receipt/pdf", "")

		// Không có khoá cũ: báo không hợp lệ, không dựng PDF từ dữ liệu chưa kiểm được.
		e2 := newEnvWithKey(t, f, testReceiptKey)
		owner2 := e2.as(e.owner)
		owner2.want(200, "GET", "/v1/shares/"+sh.ID+"/receipts", "").into(t, &got)
		if len(got.Receipts) != 1 || got.Receipts[0].Verified {
			t.Fatalf("thiếu khoá cũ: %+v", got.Receipts)
		}
		if c := owner2.want(409, "GET", "/v1/shares/"+sh.ID+"/receipt/pdf", "").code(t); c != codeReceiptInvalid {
			t.Errorf("PDF không kiểm được: mã %q", c)
		}
	})
}

func TestReceiptTamperPG(t *testing.T) {
	f := newPGFixture(t)
	e := newEnv(t, f)
	f.photo(t, e.sess, photoSpec{name: "A.NEF"})
	sh := e.share(`{"receipt":true}`)
	g := e.guest()
	var made guestReceiptPayload
	b, _ := json.Marshal(map[string]string{"name": "Lan", "note": "", "signaturePngBase64": b64(makeSignaturePNG(t, false))})
	g.want(201, "POST", sh.URL+"/receipt", string(b)).into(t, &made)

	pg := f.(*pgFixture)
	pg.exec(t, `UPDATE gallery_receipts SET name = 'Kẻ sửa' WHERE share_id = $1`, sh.ID)
	var got struct {
		Receipts []receiptPayload `json:"receipts"`
	}
	e.as(e.owner).want(200, "GET", "/v1/shares/"+sh.ID+"/receipts", "").into(t, &got)
	if len(got.Receipts) != 1 || got.Receipts[0].Verified || got.Receipts[0].Name != "Kẻ sửa" {
		t.Fatalf("biên nhận bị sửa phải hiện verified=false: %+v", got.Receipts)
	}
	for _, c := range []struct {
		c    *client
		path string
	}{
		{e.as(e.owner), "/v1/shares/" + sh.ID + "/receipt/pdf"},
		{g, sh.URL + "/receipt/pdf"},
	} {
		if code := c.c.want(409, "GET", c.path, "").code(t); code != codeReceiptInvalid {
			t.Errorf("%s: mã %q", c.path, code)
		}
	}
}
