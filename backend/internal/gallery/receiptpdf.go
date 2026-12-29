package gallery

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"strconv"
	"strings"
	"unicode"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

// PDF biên nhận được dựng hoàn toàn bằng Go chuẩn: mỗi trang A4 là một ảnh JPEG
// raster hoá bằng phông Be Vietnam Pro nhúng sẵn của dự án (đủ tiếng Việt có
// dấu), rồi nhét vào PDF dạng XObject /DCTDecode. Không thêm dependency, không cần
// phông trong máy chạy hay trình đọc, và chữ tiếng Việt không bao giờ thành ô vuông.
const (
	receiptPageW = 1240 // 150 DPI trên khổ A4 210×297mm
	receiptPageH = 1754
	receiptA4W   = 595.28
	receiptA4H   = 841.89

	pdfMarginX     = 90
	pdfTopMargin   = 64
	pdfBottomSpace = 110
)

type receiptPDFTexts struct {
	Title      string
	Guest      string
	Time       string
	Count      string
	Note       string
	Signature  string
	Code       string
	ReceiptID  string
	Photos     string
	ColNo      string
	ColFile    string
	ColID      string
	PageOf     string
	Disclaimer string
}

func receiptTextsFor(lang string) receiptPDFTexts {
	if strings.HasPrefix(strings.ToLower(lang), "en") {
		return receiptPDFTexts{
			Title: "DELIVERY RECEIPT", Guest: "Client name", Time: "Confirmed at", Count: "Total photos",
			Note: "Note", Signature: "Client signature", Code: "Verification code", ReceiptID: "Receipt ID",
			Photos: "Delivered photos", ColNo: "No.", ColFile: "Filename", ColID: "Image ID",
			PageOf: "Page %d/%d",
			Disclaimer: "This receipt is internal evidence between the client and the photographer; " +
				"it is not a legally verified digital signature.",
		}
	}
	return receiptPDFTexts{
		Title: "BIÊN NHẬN GIAO ẢNH", Guest: "Họ và tên khách", Time: "Thời gian xác nhận", Count: "Tổng số ảnh",
		Note: "Ghi chú", Signature: "Chữ ký của khách", Code: "Mã xác thực", ReceiptID: "Mã biên nhận",
		Photos: "Danh sách ảnh đã giao", ColNo: "STT", ColFile: "Tên file", ColID: "Mã ảnh",
		PageOf: "Trang %d/%d",
		Disclaimer: "Biên nhận này là bằng chứng nội bộ giữa khách và nhiếp ảnh gia; " +
			"không phải chữ ký số hợp pháp đã được xác thực.",
	}
}

type pdfFaces struct {
	title, heading, body, small, tiny font.Face
}

func newPDFFaces() (pdfFaces, error) {
	var f pdfFaces
	var err error
	if f.title, err = watermark.NewFace(44); err != nil {
		return f, err
	}
	if f.heading, err = watermark.NewFace(30); err != nil {
		return f, err
	}
	if f.body, err = watermark.NewFace(24); err != nil {
		return f, err
	}
	if f.small, err = watermark.NewFace(19); err != nil {
		return f, err
	}
	if f.tiny, err = watermark.NewFace(15); err != nil {
		return f, err
	}
	return f, nil
}

func (f pdfFaces) close() {
	for _, face := range []font.Face{f.title, f.heading, f.body, f.small, f.tiny} {
		if c, ok := face.(interface{ Close() error }); ok {
			_ = c.Close()
		}
	}
}

var (
	pdfInk   = color.RGBA{26, 26, 26, 255}
	pdfMuted = color.RGBA{102, 102, 102, 255}
	pdfLine  = color.RGBA{205, 205, 205, 255}
	pdfWhite = color.RGBA{255, 255, 255, 255}
)

func newReceiptPage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, receiptPageW, receiptPageH))
	draw.Draw(img, img.Bounds(), image.NewUniform(pdfWhite), image.Point{}, draw.Src)
	return img
}

func fillRect(img draw.Image, r image.Rectangle, c color.Color) {
	draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src)
}

func drawText(dst draw.Image, face font.Face, x, baseline int, c color.Color, s string) int {
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, baseline)}
	d.DrawString(s)
	return font.MeasureString(face, s).Ceil()
}

func textWidth(face font.Face, s string) int { return font.MeasureString(face, s).Ceil() }

// wrapText ngắt dòng theo từ nếu có dấu cách, còn tên file dài thì ngắt theo ký tự.
func wrapText(face font.Face, text string, maxW, maxLines int) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var lines []string
	truncated := false
	add := func(s string) bool {
		if maxLines > 0 && len(lines) >= maxLines {
			truncated = true
			return false
		}
		lines = append(lines, s)
		return true
	}
	paras := strings.Split(text, "\n")
outer:
	for _, para := range paras {
		if para == "" {
			if !add("") {
				break
			}
			continue
		}
		cur := []rune{}
		for _, r := range para {
			if len(cur) > 0 && textWidth(face, string(cur)+string(r)) > maxW {
				idx := -1
				for i := len(cur) - 1; i >= 0; i-- {
					if unicode.IsSpace(cur[i]) {
						idx = i
						break
					}
				}
				if idx > 0 && !unicode.IsSpace(r) {
					rest := append([]rune(nil), cur[idx+1:]...)
					if !add(strings.TrimRight(string(cur[:idx]), " ")) {
						break outer
					}
					cur = append(rest, r)
					continue
				}
				if !add(string(cur)) {
					break outer
				}
				cur = nil
				if unicode.IsSpace(r) {
					continue
				}
			}
			cur = append(cur, r)
		}
		if !add(string(cur)) {
			break
		}
	}
	if truncated && len(lines) > 0 {
		last := []rune(lines[len(lines)-1])
		for len(last) > 0 && textWidth(face, string(last)+"…") > maxW {
			last = last[:len(last)-1]
		}
		lines[len(lines)-1] = strings.TrimRight(string(last), " ") + "…"
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	return lines
}

func accentColor(b AlbumBranding) color.RGBA {
	eff, _ := ResolveAccent(b.Accent)
	r, g, bl, ok := parseHex(eff)
	if !ok {
		return color.RGBA{76, 141, 255, 255}
	}
	return color.RGBA{uint8(r), uint8(g), uint8(bl), 255}
}

func fitInto(w, h, maxW, maxH int) (int, int) {
	if w <= 0 || h <= 0 || maxW <= 0 || maxH <= 0 {
		return 0, 0
	}
	scale := 1.0
	if float64(w) > float64(maxW) || float64(h) > float64(maxH) {
		scale = min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	}
	return max(1, int(float64(w)*scale+0.5)), max(1, int(float64(h)*scale+0.5))
}

// drawFirstHeader vẽ logo/tên studio, tiêu đề, thông tin khách, chữ ký, mã xác
// thực và tiêu đề bảng ảnh. Trả về toạ độ y bắt đầu vẽ dòng ảnh đầu tiên.
func drawFirstHeader(img *image.RGBA, f pdfFaces, rc *Receipt, b AlbumBranding, logo []byte, tx receiptPDFTexts) int {
	W := receiptPageW
	accent := accentColor(b)
	fillRect(img, image.Rect(0, 0, W, 16), accent)

	y := pdfTopMargin + 22
	studio := strings.TrimSpace(b.StudioName)
	if studio == "" {
		studio = "hfoto"
	}
	studioX := pdfMarginX
	if len(logo) > 0 {
		if limg, err := png.Decode(bytes.NewReader(logo)); err == nil && limg.Bounds().Dx() > 0 && limg.Bounds().Dy() > 0 {
			lw, lh := fitInto(limg.Bounds().Dx(), limg.Bounds().Dy(), 260, 88)
			if lw > 0 && lh > 0 {
				dest := image.Rect(pdfMarginX, y, pdfMarginX+lw, y+lh)
				xdraw.ApproxBiLinear.Scale(img, dest, limg, limg.Bounds(), draw.Over, nil)
				studioX = pdfMarginX + lw + 24
			}
		}
	}
	studioBase := y + 58
	if f.heading.Metrics().Ascent.Ceil() > 60 {
		studioBase = y + f.heading.Metrics().Ascent.Ceil() + 8
	}
	drawText(img, f.heading, studioX, studioBase, pdfInk, studio)
	y += 88 + 20

	drawText(img, f.title, pdfMarginX, y+f.title.Metrics().Ascent.Ceil(), pdfInk, tx.Title)
	y += f.title.Metrics().Ascent.Ceil() + 28
	fillRect(img, image.Rect(pdfMarginX, y, W-pdfMarginX, y+3), accent)
	y += 26

	const labelW = 250
	valueX := pdfMarginX + labelW
	valueW := W - pdfMarginX - valueX
	bodyH := f.body.Metrics().Height.Ceil() + 8
	row := func(label, value string) {
		// Giữ ghi chú tối đa 10 dòng để phần đầu biên nhận luôn nằm trong một trang A4.
		lines := wrapText(f.body, value, valueW, 10)
		drawText(img, f.small, pdfMarginX, y+f.small.Metrics().Ascent.Ceil()+4, pdfMuted, label)
		base := y + f.body.Metrics().Ascent.Ceil()
		for i, line := range lines {
			drawText(img, f.body, valueX, base+i*bodyH, pdfInk, line)
		}
		y += len(lines)*bodyH + 12
	}
	row(tx.Guest, rc.Name)
	row(tx.Time, rc.ConfirmedAt.UTC().Format("2006-01-02 15:04:05 UTC"))
	row(tx.Count, strconv.Itoa(rc.Count))
	if rc.Note != "" {
		row(tx.Note, rc.Note)
	}
	y += 8

	// Khối chữ ký bên trái + mã biên nhận/mã xác thực bên phải.
	drawText(img, f.small, pdfMarginX, y+f.small.Metrics().Ascent.Ceil(), pdfMuted, tx.Signature)
	y += f.small.Metrics().Height.Ceil() + 10
	box := image.Rect(pdfMarginX, y, pdfMarginX+440, y+150)
	fillRect(img, box, pdfWhite)
	if sig, err := png.Decode(bytes.NewReader(rc.SignaturePNG)); err == nil && sig.Bounds().Dx() > 0 && sig.Bounds().Dy() > 0 {
		inner := box.Inset(10)
		sw, sh := fitInto(sig.Bounds().Dx(), sig.Bounds().Dy(), inner.Dx(), inner.Dy())
		if sw > 0 && sh > 0 {
			dest := image.Rect(inner.Min.X, inner.Min.Y+(inner.Dy()-sh)/2, inner.Min.X+sw, inner.Min.Y+(inner.Dy()-sh)/2+sh)
			xdraw.ApproxBiLinear.Scale(img, dest, sig, sig.Bounds(), draw.Over, nil)
		}
	}
	// Viền hộp chữ ký.
	border := image.NewUniform(color.RGBA{120, 120, 120, 255})
	draw.Draw(img, image.Rect(box.Min.X, box.Min.Y, box.Max.X, box.Min.Y+2), border, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(box.Min.X, box.Max.Y-2, box.Max.X, box.Max.Y), border, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(box.Min.X, box.Min.Y, box.Min.X+2, box.Max.Y), border, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(box.Max.X-2, box.Min.Y, box.Max.X, box.Max.Y), border, image.Point{}, draw.Src)

	xr := box.Max.X + 40
	rw := W - pdfMarginX - xr
	drawText(img, f.small, xr, y+f.small.Metrics().Ascent.Ceil(), pdfMuted, tx.ReceiptID)
	yl := y + f.small.Metrics().Height.Ceil() + 12
	for _, line := range wrapText(f.body, rc.ID, rw, 2) {
		drawText(img, f.body, xr, yl+f.body.Metrics().Ascent.Ceil(), pdfInk, line)
		yl += bodyH
	}
	yl += 8
	drawText(img, f.small, xr, yl+f.small.Metrics().Ascent.Ceil(), pdfMuted, tx.Code)
	codeBaseline := yl + f.small.Metrics().Height.Ceil() + f.heading.Metrics().Ascent.Ceil() + 4
	if codeBaseline < box.Max.Y {
		codeBaseline = box.Max.Y
	}
	drawText(img, f.heading, xr, codeBaseline, pdfInk, rc.Code)
	y = max(box.Max.Y, codeBaseline+f.heading.Metrics().Descent.Ceil()) + 22

	for _, line := range wrapText(f.tiny, tx.Disclaimer, W-2*pdfMarginX, 4) {
		drawText(img, f.tiny, pdfMarginX, y+f.tiny.Metrics().Ascent.Ceil(), pdfMuted, line)
		y += f.tiny.Metrics().Height.Ceil() + 4
	}
	y += 16
	drawText(img, f.heading, pdfMarginX, y+f.heading.Metrics().Ascent.Ceil(), pdfInk, fmt.Sprintf("%s (%d)", tx.Photos, rc.Count))
	y += f.heading.Metrics().Ascent.Ceil() + 20
	return drawTableHeader(img, f, tx, y)
}

func drawTableHeader(img *image.RGBA, f pdfFaces, tx receiptPDFTexts, y int) int {
	const noX = pdfMarginX
	const fileX = pdfMarginX + 72
	const fileW = 630
	const idX = fileX + fileW + 24
	base := y + f.small.Metrics().Ascent.Ceil()
	drawText(img, f.small, noX, base, pdfMuted, tx.ColNo)
	drawText(img, f.small, fileX, base, pdfMuted, tx.ColFile)
	drawText(img, f.small, idX, base, pdfMuted, tx.ColID)
	y += f.small.Metrics().Height.Ceil() + 8
	fillRect(img, image.Rect(pdfMarginX, y, receiptPageW-pdfMarginX, y+2), pdfLine)
	return y + 14
}

func drawContHeader(img *image.RGBA, f pdfFaces, tx receiptPDFTexts, studio string) int {
	y := pdfTopMargin + 18
	if studio == "" {
		studio = "hfoto"
	}
	drawText(img, f.body, pdfMarginX, y+f.body.Metrics().Ascent.Ceil(), pdfMuted, tx.Title+" · "+studio)
	y += f.body.Metrics().Height.Ceil() + 16
	return drawTableHeader(img, f, tx, y)
}

type receiptRow struct {
	no        string
	fileLines []string
	idLines   []string
	height    int
}

func planReceiptRows(f pdfFaces, photos []ReceiptPhoto) []receiptRow {
	const fileW = 630
	const idW = receiptPageW - pdfMarginX - (pdfMarginX + 72 + fileW + 24)
	rowH := max(f.small.Metrics().Height.Ceil(), f.tiny.Metrics().Height.Ceil()) + 2
	rows := make([]receiptRow, 0, len(photos))
	for i, p := range photos {
		fileLines := wrapText(f.small, p.Filename, fileW, 4)
		idLines := wrapText(f.tiny, p.ImageID, idW, 2)
		h := max(len(fileLines), len(idLines))*rowH + 12
		rows = append(rows, receiptRow{no: strconv.Itoa(i + 1), fileLines: fileLines, idLines: idLines, height: h})
	}
	return rows
}

func drawReceiptRow(img *image.RGBA, f pdfFaces, row receiptRow, y int) {
	const noX = pdfMarginX
	const fileX = pdfMarginX + 72
	const fileW = 630
	const idX = fileX + fileW + 24
	smallBase := y + f.small.Metrics().Ascent.Ceil() + 4
	drawText(img, f.small, noX, smallBase, pdfMuted, row.no)
	for i, line := range row.fileLines {
		drawText(img, f.small, fileX, smallBase+i*f.small.Metrics().Height.Ceil(), pdfInk, line)
	}
	tinyBase := y + f.tiny.Metrics().Ascent.Ceil() + 6
	for i, line := range row.idLines {
		drawText(img, f.tiny, idX, tinyBase+i*f.tiny.Metrics().Height.Ceil(), pdfMuted, line)
	}
	fillRect(img, image.Rect(pdfMarginX, y+row.height-4, receiptPageW-pdfMarginX, y+row.height-3), pdfLine)
}

func drawFooter(img *image.RGBA, f pdfFaces, tx receiptPDFTexts, rc Receipt, page, total int) {
	y := receiptPageH - 58
	fillRect(img, image.Rect(pdfMarginX, y, receiptPageW-pdfMarginX, y+1), pdfLine)
	base := y + 12 + f.tiny.Metrics().Ascent.Ceil()
	drawText(img, f.tiny, pdfMarginX, base, pdfMuted, tx.ReceiptID+": "+rc.ID)
	pageText := fmt.Sprintf(tx.PageOf, page, total)
	drawText(img, f.tiny, receiptPageW-pdfMarginX-textWidth(f.tiny, pageText), base, pdfMuted, pageText)
}

func renderReceiptPDF(rc *Receipt, branding AlbumBranding, logoPNG []byte, lang string) ([]byte, error) {
	if rc == nil {
		return nil, fmt.Errorf("thiếu biên nhận")
	}
	tx := receiptTextsFor(lang)
	f, err := newPDFFaces()
	if err != nil {
		return nil, err
	}
	defer f.close()

	first := newReceiptPage()
	firstY := drawFirstHeader(first, f, rc, branding, logoPNG, tx)

	scratch := newReceiptPage()
	contY := drawContHeader(scratch, f, tx, branding.StudioName)

	rows := planReceiptRows(f, rc.Photos)
	bottom := receiptPageH - pdfBottomSpace

	// Chia dòng ảnh vào trang: trang đầu có phần đầu biên nhận, các trang sau lặp lại tiêu đề bảng.
	var pages [][]int
	var cur []int
	used, avail := 0, bottom-firstY
	for i := range rows {
		if len(cur) > 0 && used+rows[i].height > avail {
			pages = append(pages, cur)
			cur, used, avail = nil, 0, bottom-contY
		}
		cur = append(cur, i)
		used += rows[i].height
	}
	if len(cur) > 0 || len(pages) == 0 {
		pages = append(pages, cur)
	}
	total := len(pages)

	var jpegs [][]byte
	for pi, pageRows := range pages {
		var img *image.RGBA
		var y int
		if pi == 0 {
			img, y = first, firstY
		} else {
			img = newReceiptPage()
			y = drawContHeader(img, f, tx, branding.StudioName)
		}
		for _, idx := range pageRows {
			row := rows[idx]
			if y+row.height > bottom {
				break
			}
			drawReceiptRow(img, f, row, y)
			y += row.height
		}
		drawFooter(img, f, tx, *rc, pi+1, total)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
			return nil, fmt.Errorf("nén trang PDF: %w", err)
		}
		jpegs = append(jpegs, buf.Bytes())
	}
	return assembleReceiptPDF(jpegs), nil
}

// assembleReceiptPDF viết PDF 1.4 tối giản: mỗi trang A4 một ảnh JPEG /DCTDecode.
func assembleReceiptPDF(jpegs [][]byte) []byte {
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := []int{0}

	writeObj := func(num int, parts ...[]byte) {
		for len(offsets) <= num {
			offsets = append(offsets, 0)
		}
		offsets[num] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", num)
		for _, p := range parts {
			out.Write(p)
		}
		out.WriteString("\nendobj\n")
	}

	// 1 catalog, 2 pages; mỗi trang 3 vật thể: page, content, image.
	kids := make([]string, 0, len(jpegs))
	for i := range jpegs {
		kids = append(kids, fmt.Sprintf("%d 0 R", 3+i*3))
	}
	writeObj(1, []byte("<< /Type /Catalog /Pages 2 0 R >>"))
	writeObj(2, []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(jpegs))))

	for i, jpg := range jpegs {
		base := 3 + i*3
		pageDict := fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] "+
			"/Resources << /XObject << /Im0 %d 0 R >> >> /Contents %d 0 R >>",
			receiptA4W, receiptA4H, base+2, base+1)
		writeObj(base, []byte(pageDict))

		content := fmt.Sprintf("q %.2f 0 0 %.2f 0 0 cm /Im0 Do Q\n", receiptA4W, receiptA4H)
		writeObj(base+1, []byte(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content)))

		header := fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB "+
			"/BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n", receiptPageW, receiptPageH, len(jpg))
		writeObj(base+2, []byte(header), jpg, []byte("\nendstream"))
	}

	xrefPos := out.Len()
	size := len(offsets)
	fmt.Fprintf(&out, "xref\n0 %d\n", size)
	out.WriteString("0000000000 65535 f \n")
	for i := 1; i < size; i++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[i])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", size, xrefPos)
	return out.Bytes()
}
