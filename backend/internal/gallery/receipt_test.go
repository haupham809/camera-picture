package gallery

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

var (
	testReceiptKey    = bytes.Repeat([]byte{0x5a}, 32)
	testReceiptOldKey = bytes.Repeat([]byte{0x3c}, 32)
)

// makeSignaturePNG vẽ một nét đen trên nền trắng; blank trả ảnh trắng trơn.
func makeSignaturePNG(t *testing.T, blank bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 120, 40))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	if !blank {
		for x := 10; x < 110; x++ {
			y := 20 + (x-10)/10%8 - 4
			for d := -1; d <= 1; d++ {
				if y+d >= 0 && y+d < 40 {
					img.SetNRGBA(x, y+d, color.NRGBA{R: 17, G: 17, B: 17, A: 255})
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func receiptShare(owner, session string) Share {
	s := newShare(owner, session)
	s.Receipt = true
	return s
}

func TestRepoReceiptSnapshot(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u, stranger := f.repo(), f.user(t), f.user(t)
		sess := f.session(t, u)
		at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }
		a := f.photo(t, sess, photoSpec{name: "A.NEF", rating: 3, at: at(1)})
		b := f.photo(t, sess, photoSpec{name: "B.NEF", rating: 4, at: at(2)})
		f.photo(t, sess, photoSpec{name: "C.NEF", rating: 1, at: at(3)})
		s := receiptShare(u, sess)
		s.MinRating = 3
		mustCreate(t, r, s)
		if got, err := r.ActiveShare(ctx, s.TokenHash, t0); err != nil || !got.Receipt {
			t.Fatalf("đọc lại link: %+v %v", got, err)
		}
		plain := mustCreate(t, r, newShare(u, sess))
		if got, _ := r.ActiveShare(ctx, plain.TokenHash, t0); got.Receipt {
			t.Error("link không bật cờ lại có Receipt")
		}

		sig := makeSignaturePNG(t, false)
		confirm := func(name string, at time.Time) Receipt {
			t.Helper()
			rc := Receipt{ID: ids.New(), Name: name, Note: "đã nhận đủ", SignaturePNG: sig, ConfirmedAt: at}
			if err := r.ConfirmReceipt(ctx, s, &rc, 10, func(x *Receipt) error { return SignReceipt(testReceiptKey, x) }); err != nil {
				t.Fatalf("ConfirmReceipt: %v", err)
			}
			return rc
		}
		first := confirm("Cô dâu Lan", at(10))
		wantPhotos := []ReceiptPhoto{{a, "A.NEF"}, {b, "B.NEF"}}
		if first.ShareID != s.ID || first.OwnerID != u || first.SessionID != sess || first.Count != 2 ||
			!slices.Equal(first.Photos, wantPhotos) || first.Code == "" || len(first.CodeHash) != 32 ||
			len(first.Signature) != 32 || first.KeyID != ReceiptKeyID(testReceiptKey) {
			t.Fatalf("biên nhận vừa tạo: %+v", first)
		}
		if !VerifyReceipt(&first, [][]byte{testReceiptKey}) {
			t.Error("chữ ký vừa tạo không kiểm được")
		}
		if VerifyReceipt(&first, [][]byte{testReceiptOldKey}) {
			t.Error("khoá khác vẫn kiểm được chữ ký")
		}
		if err := r.ConfirmReceipt(ctx, s, &Receipt{ID: ids.New(), Name: "x", SignaturePNG: sig, ConfirmedAt: at(11)},
			10, func(x *Receipt) error { return SignReceipt(testReceiptKey, x) }); !errors.Is(err, ErrReceiptExists) {
			t.Errorf("xác nhận lần hai: %v, muốn ErrReceiptExists", err)
		}

		// Ảnh bị loại/xoá/đổi tên hay ảnh mới thêm sau đó không đổi bản chụp cũ.
		f.update(t, a, photoSpec{name: "A.NEF", rating: 1, rejected: true, at: at(1)})
		f.update(t, b, photoSpec{name: "DOI_TEN.NEF", rating: 5, deleted: true, at: at(2)})
		f.photo(t, sess, photoSpec{name: "MOI.NEF", rating: 5, at: at(4)})
		cur, err := r.CurrentReceipt(ctx, u, s.ID)
		if err != nil || cur.ID != first.ID || cur.Name != "Cô dâu Lan" || cur.Note != "đã nhận đủ" ||
			cur.Count != 2 || !slices.Equal(cur.Photos, wantPhotos) || !cur.ConfirmedAt.Equal(at(10)) {
			t.Fatalf("bản chụp đổi theo ảnh: %+v %v", cur, err)
		}
		if !VerifyReceipt(&cur, [][]byte{testReceiptKey}) {
			t.Error("biên nhận đọc lại không kiểm được")
		}
		cur.Photos[0].Filename = "SỬA"
		again, _ := r.CurrentReceipt(ctx, u, s.ID)
		if again.Photos[0].Filename != "A.NEF" {
			t.Error("trả về con trỏ vào dữ liệu nội bộ")
		}
		if _, err := r.CurrentReceipt(ctx, stranger, s.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("người khác đọc biên nhận: %v", err)
		}
		if _, err := r.Receipts(ctx, stranger, s.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("người khác liệt kê biên nhận: %v", err)
		}
		if err := r.ReopenReceipt(ctx, stranger, s.ID, first.ID, at(12)); !errors.Is(err, ErrNotFound) {
			t.Errorf("người khác mở lại biên nhận: %v", err)
		}

		shares, err := r.SharesOfSession(ctx, u, sess)
		if err != nil {
			t.Fatal(err)
		}
		var sum *ReceiptSummary
		for _, v := range shares {
			if v.ID == s.ID {
				sum = v.ReceiptSummary
			}
			if v.ID == plain.ID && v.ReceiptSummary != nil {
				t.Errorf("link không bật cờ có tóm tắt biên nhận: %+v", v.ReceiptSummary)
			}
		}
		if sum == nil || sum.ID != first.ID || sum.Name != "Cô dâu Lan" || sum.Count != 2 || !sum.ConfirmedAt.Equal(at(10)) {
			t.Errorf("danh sách link thiếu tóm tắt biên nhận: %+v", sum)
		}

		// Mở lại giữ lịch sử; lặp lại không đổi thời điểm.
		for _, m := range []int{20, 30} {
			if err := r.ReopenReceipt(ctx, u, s.ID, first.ID, at(m)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.CurrentReceipt(ctx, u, s.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("sau khi mở lại vẫn có biên nhận hiện hành: %v", err)
		}
		if shares, _ = r.SharesOfSession(ctx, u, sess); shares != nil {
			for _, v := range shares {
				if v.ID == s.ID && v.ReceiptSummary != nil {
					t.Errorf("mở lại rồi vẫn báo có biên nhận: %+v", v.ReceiptSummary)
				}
			}
		}
		second := confirm("Chú rể Minh", at(40))
		list, err := r.Receipts(ctx, u, s.ID)
		if err != nil || len(list) != 2 || list[0].ID != second.ID || list[0].ReopenedAt != nil ||
			list[1].ID != first.ID || list[1].ReopenedAt == nil || !list[1].ReopenedAt.Equal(at(20)) ||
			!slices.Equal(list[1].Photos, wantPhotos) {
			t.Fatalf("lịch sử biên nhận: %+v %v", list, err)
		}
		// Mở lại lần nữa bằng id cũ không huỷ bản mới.
		if err := r.ReopenReceipt(ctx, u, s.ID, first.ID, at(50)); err != nil {
			t.Fatal(err)
		}
		if cur, err := r.CurrentReceipt(ctx, u, s.ID); err != nil || cur.ID != second.ID {
			t.Errorf("mở lại id cũ ảnh hưởng bản mới: %+v %v", cur, err)
		}

		// Xoá link thì biên nhận đi theo (ON DELETE CASCADE ở Postgres; cùng bản ghi ở bộ nhớ).
		f.deleteShare(t, s.ID)
		if n := f.receiptRowCount(t, s.ID); n != 0 {
			t.Errorf("còn %d biên nhận mồ côi sau khi xoá link", n)
		}
		if _, err := r.CurrentReceipt(ctx, u, s.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("link đã xoá vẫn đọc được biên nhận: %v", err)
		}
	})
}

func TestReceiptSigningAndValidation(t *testing.T) {
	sig := makeSignaturePNG(t, false)
	rc := Receipt{
		ID: ids.New(), ShareID: ids.New(), SessionID: ids.New(), OwnerID: ids.New(),
		Name: "Lan", Note: "ok", Photos: []ReceiptPhoto{{ids.New(), "A.NEF"}}, Count: 1,
		SignaturePNG: sig, ConfirmedAt: time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC),
	}
	if err := SignReceipt(testReceiptKey, &rc); err != nil {
		t.Fatal(err)
	}
	if !VerifyReceipt(&rc, [][]byte{testReceiptKey}) {
		t.Fatal("chữ ký hợp lệ bị từ chối")
	}
	if rc.Code != ReceiptCode(rc.ID, rc.Signature) || len(rc.Code) != 14 {
		t.Errorf("mã xác nhận: %q", rc.Code)
	}
	if !bytes.Equal(rc.CodeHash, ReceiptCodeHash(rc.Code)) {
		t.Error("code_hash không khớp mã")
	}
	for name, mutate := range map[string]func(*Receipt){
		"đổi tên":        func(r *Receipt) { r.Name = "Kẻ khác" },
		"đổi ghi chú":    func(r *Receipt) { r.Note = "sửa" },
		"đổi thời gian":  func(r *Receipt) { r.ConfirmedAt = r.ConfirmedAt.Add(time.Second) },
		"đổi ảnh":        func(r *Receipt) { r.Photos = []ReceiptPhoto{{r.Photos[0].ImageID, "B.NEF"}} },
		"đổi tên file":   func(r *Receipt) { r.Photos[0].Filename = "khac.NEF" },
		"đổi chữ ký ảnh": func(r *Receipt) { r.SignaturePNG = makeSignaturePNG(t, true) },
		"đổi chữ ký hmac": func(r *Receipt) {
			r.Signature = bytes.Clone(r.Signature)
			r.Signature[0] ^= 0xff
		},
		"đổi mã": func(r *Receipt) {
			r.CodeHash = bytes.Clone(r.CodeHash)
			r.CodeHash[0] ^= 0xff
		},
		"sai số ảnh": func(r *Receipt) { r.Count = 2 },
	} {
		bad := rc
		bad.Photos = slices.Clone(rc.Photos)
		bad.Signature = bytes.Clone(rc.Signature)
		bad.CodeHash = bytes.Clone(rc.CodeHash)
		mutate(&bad)
		if VerifyReceipt(&bad, [][]byte{testReceiptKey}) {
			t.Errorf("%s: bản sửa vẫn qua kiểm chữ ký", name)
		}
	}
	// Xoay khoá: biên nhận ký bằng khoá cũ vẫn kiểm được khi khoá cũ còn trong danh sách.
	oldRC := rc
	if err := SignReceipt(testReceiptOldKey, &oldRC); err != nil {
		t.Fatal(err)
	}
	if oldRC.KeyID != ReceiptKeyID(testReceiptOldKey) {
		t.Error("key_id không theo khoá ký")
	}
	if VerifyReceipt(&oldRC, [][]byte{testReceiptKey}) {
		t.Error("chỉ có khoá mới mà vẫn kiểm được biên nhận khoá cũ")
	}
	if !VerifyReceipt(&oldRC, [][]byte{testReceiptKey, testReceiptOldKey}) {
		t.Error("khoá cũ trong danh sách không kiểm được biên nhận cũ")
	}

	// Chữ ký rỗng/trắng/cắt cụt bị từ chối.
	if _, err := decodeReceiptSignature(""); !errors.Is(err, ErrInvalid) {
		t.Errorf("thiếu chữ ký: %v", err)
	}
	if _, err := decodeReceiptSignature("không-phải-base64!!"); !errors.Is(err, ErrInvalid) {
		t.Errorf("base64 rác: %v", err)
	}
	if _, err := decodeReceiptSignature(b64(makeSignaturePNG(t, true))); !errors.Is(err, ErrInvalid) {
		t.Errorf("chữ ký trắng trơn phải bị từ chối: %v", err)
	}
	if _, err := decodeReceiptSignature(b64([]byte("PNG hỏng"))); !errors.Is(err, ErrInvalid) {
		t.Errorf("ảnh hỏng phải bị từ chối: %v", err)
	}
	got, err := decodeReceiptSignature(b64(sig))
	if err != nil || !signatureHasInk(got) {
		t.Errorf("chữ ký hợp lệ bị từ chối: %v", err)
	}
}

// ---- PDF ----

type pdfParsed struct {
	pages  int
	images []image.Image
	media  string
}

func parseReceiptPDF(t *testing.T, data []byte) pdfParsed {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("%PDF-1.4\n")) || !bytes.HasSuffix(data, []byte("%%EOF\n")) {
		t.Fatalf("PDF thiếu đầu/cuối chuẩn (%d byte)", len(data))
	}
	start := regexp.MustCompile(`startxref\n(\d+)\n%%EOF\n$`).FindSubmatch(data)
	if start == nil {
		t.Fatal("PDF thiếu startxref")
	}
	off, _ := strconv.Atoi(string(start[1]))
	if off < 0 || off >= len(data) || !bytes.HasPrefix(data[off:], []byte("xref\n")) {
		t.Fatalf("startxref = %d không trỏ tới bảng xref", off)
	}
	xref := data[off:]
	xrefEnd := bytes.Index(xref, []byte("\ntrailer\n"))
	if xrefEnd < 0 {
		t.Fatal("PDF thiếu trailer")
	}
	body := strings.Split(string(xref[:xrefEnd]), "\n")
	if len(body) < 3 || body[0] != "xref" {
		t.Fatalf("xref quá ngắn hoặc hỏng: %q", body)
	}
	head := strings.Fields(body[1])
	if len(head) != 2 || head[0] != "0" {
		t.Fatalf("dòng đầu xref hỏng: %q", body[1])
	}
	count, err := strconv.Atoi(head[1])
	if err != nil {
		t.Fatalf("số đối tượng xref: %v", err)
	}
	if len(body) != count+2 {
		t.Fatalf("xref có %d dòng, muốn %d", len(body), count+2)
	}
	for i := 1; i < count; i++ {
		fields := strings.Fields(body[i+2])
		if len(fields) != 3 || fields[2] != "n" {
			t.Fatalf("dòng xref %d: %q", i, body[i+1])
		}
		objOff, _ := strconv.Atoi(fields[0])
		if objOff < 0 || objOff >= len(data) || !bytes.HasPrefix(data[objOff:], []byte(strconv.Itoa(i)+" 0 obj\n")) {
			t.Fatalf("offset đối tượng %d = %d sai", i, objOff)
		}
	}
	var out pdfParsed
	if m := regexp.MustCompile(`/MediaBox \[0 0 ([0-9.]+) ([0-9.]+)\]`).FindSubmatch(data); m == nil {
		t.Error("PDF thiếu MediaBox A4")
	} else {
		out.media = string(m[1]) + "x" + string(m[2])
	}
	m := regexp.MustCompile(`/Count (\d+)`).FindSubmatch(data)
	if m == nil {
		t.Fatal("PDF thiếu /Count")
	}
	out.pages, _ = strconv.Atoi(string(m[1]))
	if pages := regexp.MustCompile(`/Type /Page\b`).FindAll(data, -1); len(pages) != out.pages {
		t.Errorf("có %d đối tượng /Page nhưng /Count = %d", len(pages), out.pages)
	}
	imgs := regexp.MustCompile(`(?s)/Subtype /Image /Width (\d+) /Height (\d+) /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length (\d+) >>\nstream\n`)
	locs := imgs.FindAllSubmatchIndex(data, -1)
	if len(locs) != out.pages {
		t.Errorf("có %d ảnh JPEG, muốn %d", len(locs), out.pages)
	}
	for i, loc := range locs {
		w, _ := strconv.Atoi(string(data[loc[2]:loc[3]]))
		h, _ := strconv.Atoi(string(data[loc[4]:loc[5]]))
		n, _ := strconv.Atoi(string(data[loc[6]:loc[7]]))
		start := loc[1]
		if start+n > len(data) {
			t.Fatalf("trang %d: stream cắt cụt", i+1)
		}
		img, err := jpeg.Decode(bytes.NewReader(data[start : start+n]))
		if err != nil {
			t.Fatalf("trang %d: JPEG giải mã hỏng: %v", i+1, err)
		}
		if img.Bounds().Dx() != w || img.Bounds().Dy() != h || w != receiptPageW || h != receiptPageH {
			t.Errorf("trang %d: %dx%d khác khai %dx%d", i+1, img.Bounds().Dx(), img.Bounds().Dy(), w, h)
		}
		out.images = append(out.images, img)
	}
	return out
}

func nonWhitePixels(img image.Image) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 4 {
		for x := b.Min.X; x < b.Max.X; x += 4 {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r>>8 < 240 || g>>8 < 240 || bl>>8 < 240 {
				n++
			}
		}
	}
	return n
}

func TestReceiptPDFValidAndBranded(t *testing.T) {
	sig := makeSignaturePNG(t, false)
	photos := []ReceiptPhoto{
		{ids.New(), "DSC_0001.NEF"},
		{ids.New(), "DSC_0002 với tên rất dài để thử ngắt dòng trong bảng danh sách ảnh đã giao cho khách.jpg"},
	}
	rc := Receipt{
		ID: ids.New(), ShareID: ids.New(), SessionID: ids.New(), OwnerID: ids.New(),
		Name: "Nguyễn Thị Ánh Dương", Note: "Đã nhận đủ ảnh, cảm ơn anh nhiều!\nHẹn lần sau.",
		Photos: photos, Count: len(photos), SignaturePNG: sig,
		ConfirmedAt: time.Date(2026, 12, 29, 9, 30, 0, 0, time.UTC),
	}
	if err := SignReceipt(testReceiptKey, &rc); err != nil {
		t.Fatal(err)
	}

	// Logo PNG nhỏ để kiểm nhánh có logo.
	logo := image.NewNRGBA(image.Rect(0, 0, 80, 40))
	for i := range logo.Pix {
		logo.Pix[i] = 0xff
	}
	for x := 4; x < 76; x++ {
		for y := 4; y < 36; y++ {
			logo.SetNRGBA(x, y, color.NRGBA{R: 20, G: 80, B: 200, A: 255})
		}
	}
	var logoBuf bytes.Buffer
	if err := png.Encode(&logoBuf, logo); err != nil {
		t.Fatal(err)
	}

	branding := AlbumBranding{StudioName: "Studio Ánh Dương", Accent: "#ff8800"}
	for _, tc := range []struct {
		name   string
		brand  AlbumBranding
		logo   []byte
		lang   string
		accent [3]uint8
	}{
		{"vi có thương hiệu và logo", branding, logoBuf.Bytes(), "vi", [3]uint8{255, 136, 0}},
		{"en không thương hiệu", AlbumBranding{}, nil, "en", [3]uint8{76, 141, 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pdf, err := renderReceiptPDF(&rc, tc.brand, tc.logo, tc.lang)
			if err != nil {
				t.Fatal(err)
			}
			parsed := parseReceiptPDF(t, pdf)
			if parsed.media != "595.28x841.89" || parsed.pages != 1 || len(parsed.images) != 1 {
				t.Fatalf("PDF A4 1 trang: %+v", pdfParsed{pages: parsed.pages, media: parsed.media})
			}
			img := parsed.images[0]
			if nonWhitePixels(img) < 500 {
				t.Error("trang PDF gần như trắng")
			}
			// Dải màu nhấn trên đầu trang đúng màu thương hiệu (JPEG sai số nhỏ).
			r, g, b, _ := img.At(20, 8).RGBA()
			r8, g8, b8 := int(r>>8), int(g>>8), int(b>>8)
			if absInt(r8-int(tc.accent[0])) > 45 || absInt(g8-int(tc.accent[1])) > 45 || absInt(b8-int(tc.accent[2])) > 45 {
				t.Errorf("dải màu nhấn = (%d,%d,%d), muốn %v", r8, g8, b8, tc.accent)
			}
		})
	}
	vi, _ := renderReceiptPDF(&rc, branding, logoBuf.Bytes(), "vi")
	en, _ := renderReceiptPDF(&rc, branding, logoBuf.Bytes(), "en")
	if bytes.Equal(vi, en) {
		t.Error("PDF tiếng Việt và tiếng Anh giống hệt nhau — nhãn chưa đổi")
	}
}

func TestReceiptPDFMultiPage(t *testing.T) {
	sig := makeSignaturePNG(t, false)
	photos := make([]ReceiptPhoto, 120)
	for i := range photos {
		photos[i] = ReceiptPhoto{ids.New(), "ANH_" + strconv.Itoa(i+1) + "_ten_kha_dai_de_kiem_ngat_dong.NEF"}
	}
	rc := Receipt{
		ID: ids.New(), ShareID: ids.New(), SessionID: ids.New(), OwnerID: ids.New(),
		Name: "Khách", Photos: photos, Count: len(photos), SignaturePNG: sig,
		ConfirmedAt: time.Date(2026, 12, 29, 9, 30, 0, 0, time.UTC),
	}
	if err := SignReceipt(testReceiptKey, &rc); err != nil {
		t.Fatal(err)
	}
	pdf, err := renderReceiptPDF(&rc, AlbumBranding{StudioName: "Studio Nhiều Ảnh"}, nil, "vi")
	if err != nil {
		t.Fatal(err)
	}
	parsed := parseReceiptPDF(t, pdf)
	if parsed.pages < 2 {
		t.Errorf("120 ảnh phải ra nhiều trang, đang có %d", parsed.pages)
	}
	for i, img := range parsed.images {
		if nonWhitePixels(img) < 100 {
			t.Errorf("trang %d trắng trơn", i+1)
		}
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
