package gallery

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"strconv"
	"strings"
)

// Phiếu đơn PDF dùng lại bộ raster hoá của biên nhận giao ảnh (phông Be Vietnam
// Pro nhúng sẵn, mỗi trang A4 một ảnh JPEG /DCTDecode) nên tiếng Việt đủ dấu và
// không cần thêm dependency hay phông trong máy chạy.

type orderSheetTexts struct {
	Title, Status, Paid, Unpaid, CreatedAt, Customer, Note, Total, PageOf, Disclaimer string
	ColNo, ColItem, ColSize, ColQty, ColUnit, ColLine, Digital, Print                 string
}

func orderSheetTextsFor(lang string) orderSheetTexts {
	if lang == "en" {
		return orderSheetTexts{
			Title: "ORDER SHEET", Status: "Status", Paid: "Paid", Unpaid: "Not paid", CreatedAt: "Created at",
			Customer: "Customer", Note: "Note", Total: "TOTAL", PageOf: "Page %d/%d",
			Disclaimer: "The studio is responsible for collecting payment and delivering the goods; " +
				"the app only records the order and does not reconcile bank transfers.",
			ColNo: "No.", ColItem: "Photo", ColSize: "Size", ColQty: "Qty", ColUnit: "Unit price (VND)",
			ColLine: "Line total (VND)", Digital: "Digital", Print: "Print",
		}
	}
	return orderSheetTexts{
		Title: "PHIẾU ĐƠN HÀNG", Status: "Trạng thái", Paid: "Đã nhận tiền", Unpaid: "Chưa nhận tiền",
		CreatedAt: "Ngày tạo", Customer: "Khách hàng", Note: "Ghi chú", Total: "TỔNG CỘNG", PageOf: "Trang %d/%d",
		Disclaimer: "Studio tự chịu trách nhiệm thu tiền và giao hàng; ứng dụng chỉ ghi nhận đơn, " +
			"không tự đối soát ngân hàng.",
		ColNo: "STT", ColItem: "Ảnh", ColSize: "Cỡ", ColQty: "SL", ColUnit: "Đơn giá (VND)",
		ColLine: "Thành tiền (VND)", Digital: "Bản số", Print: "Bản in",
	}
}

func formatVND(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func renderOrderSheetPDF(o PhotoOrder, branding AlbumBranding, logoPNG []byte, lang string) ([]byte, error) {
	tx := orderSheetTextsFor(lang)
	f, err := newPDFFaces()
	if err != nil {
		return nil, err
	}
	defer f.close()
	accent := accentColor(branding)
	studio := branding.StudioName
	if studio == "" {
		studio = "hfoto"
	}

	const (
		marginX   = pdfMarginX
		right     = receiptPageW - pdfMarginX
		bottomPad = receiptPageH - pdfBottomSpace
		rowH      = 58
		tableY1   = 470 // bắt đầu dòng sau bảng ở trang đầu
		tableY2   = 150 // ở trang tiếp
	)
	colNo, colItem, colSize, colQty, colUnit := marginX, marginX+66, 560, 760, 850

	drawTableHeader := func(img *image.RGBA, y int) int {
		fillRect(img, image.Rect(marginX, y-30, right, y-26), pdfLine)
		drawText(img, f.small, colNo, y, pdfMuted, tx.ColNo)
		drawText(img, f.small, colItem, y, pdfMuted, tx.ColItem)
		drawText(img, f.small, colSize, y, pdfMuted, tx.ColSize)
		drawText(img, f.small, colQty, y, pdfMuted, tx.ColQty)
		drawText(img, f.small, colUnit, y, pdfMuted, tx.ColUnit)
		w := textWidth(f.small, tx.ColLine)
		drawText(img, f.small, right-w, y, pdfMuted, tx.ColLine)
		fillRect(img, image.Rect(marginX, y+8, right, y+12), pdfLine)
		return y + 12 + rowH
	}

	drawHeader := func(img *image.RGBA) int {
		drawText(img, f.small, marginX, pdfTopMargin+16, pdfMuted, studio)
		drawText(img, f.title, marginX, pdfTopMargin+78, accent, tx.Title)
		codeW := textWidth(f.heading, o.Code)
		drawText(img, f.heading, right-codeW, pdfTopMargin+78, pdfInk, o.Code)
		y := pdfTopMargin + 126
		status := orderStatusText(o.Status, lang) + " · "
		if o.Paid {
			status += tx.Paid
		} else {
			status += tx.Unpaid
		}
		drawText(img, f.body, marginX, y, pdfInk, tx.Status+": "+status)
		y += 38
		when := o.CreatedAt.UTC().Format("02/01/2006 15:04 UTC")
		drawText(img, f.body, marginX, y, pdfInk, tx.CreatedAt+": "+when)
		y += 38
		contact := o.CustomerName
		if o.CustomerPhone != "" {
			contact += " · " + o.CustomerPhone
		}
		if o.CustomerEmail != "" {
			contact += " · " + o.CustomerEmail
		}
		drawText(img, f.body, marginX, y, pdfInk, truncateRunes(tx.Customer+": "+contact, 78))
		y += 38
		if o.CustomerNote != "" {
			for i, line := range wrapText(f.small, tx.Note+": "+o.CustomerNote, right-marginX, 2) {
				drawText(img, f.small, marginX, y+i*26, pdfMuted, line)
			}
			y += 26*min(2, len([]rune(o.CustomerNote))/60+1) + 10
		}
		return tableY1
	}

	// Chia dòng vào trang trước khi vẽ để footer biết tổng số trang.
	var pages [][]int
	firstCap := max(1, (bottomPad-tableY1)/rowH)
	for i := 0; i < len(o.Items); {
		n := firstCap
		if len(pages) > 0 {
			n = max(1, (bottomPad-tableY2)/rowH)
		}
		end := min(len(o.Items), i+n)
		pages = append(pages, rangeInts(i, end))
		i = end
	}
	if len(pages) == 0 {
		pages = append(pages, nil)
	}
	total := len(pages)

	var jpegs [][]byte
	for pi, idxs := range pages {
		img := newReceiptPage()
		var y int
		if pi == 0 {
			y = drawHeader(img)
		} else {
			drawText(img, f.small, marginX, pdfTopMargin+16, pdfMuted, studio)
			drawText(img, f.heading, marginX, pdfTopMargin+70, accent, tx.Title)
			codeW := textWidth(f.body, o.Code)
			drawText(img, f.body, right-codeW, pdfTopMargin+70, pdfInk, o.Code)
			y = tableY2
		}
		y = drawTableHeader(img, y)
		for _, idx := range idxs {
			it := o.Items[idx]
			rowTop := y - rowH + 12
			drawText(img, f.small, colNo, rowTop+30, pdfInk, strconv.Itoa(idx+1))
			nameLines := wrapText(f.small, it.Filename, colSize-marginX-90, 1)
			if len(nameLines) > 0 {
				drawText(img, f.small, colItem, rowTop+22, pdfInk, nameLines[0])
			}
			kind := tx.Print
			if it.Kind == OrderKindDigital {
				kind = tx.Digital
			}
			sub := kind
			if it.SizeLabel != "" {
				sub += " · " + it.SizeLabel
			}
			drawText(img, f.tiny, colItem, rowTop+44, pdfMuted, truncateRunes(sub, 46))
			if it.Kind == OrderKindPrint {
				drawText(img, f.small, colSize, rowTop+30, pdfInk, fmt.Sprintf("%d×%d mm", it.WidthMM, it.HeightMM))
			} else {
				drawText(img, f.small, colSize, rowTop+30, pdfMuted, "—")
			}
			drawText(img, f.small, colQty, rowTop+30, pdfInk, strconv.Itoa(it.Quantity))
			u := formatVND(it.UnitPrice)
			drawText(img, f.small, colUnit, rowTop+30, pdfInk, u)
			lt := formatVND(it.LineTotal)
			drawText(img, f.small, right-textWidth(f.small, lt), rowTop+30, pdfInk, lt)
			fillRect(img, image.Rect(marginX, y+8, right, y+9), pdfLine)
			y += rowH
		}
		totalText := tx.Total + ": " + formatVND(o.Total) + " đ"
		ty := min(bottomPad-8, y+56)
		fillRect(img, image.Rect(marginX, ty-34, right, ty-32), pdfLine)
		tw := textWidth(f.heading, totalText)
		drawText(img, f.heading, right-tw, ty, pdfInk, totalText)

		// Chân trang: ghi chú trách nhiệm và số trang.
		disclaimer := wrapText(f.tiny, tx.Disclaimer, right-marginX, 2)
		for i, line := range disclaimer {
			drawText(img, f.tiny, marginX, receiptPageH-78+i*22, pdfMuted, line)
		}
		pg := fmt.Sprintf(tx.PageOf, pi+1, total)
		drawText(img, f.tiny, right-textWidth(f.tiny, pg), receiptPageH-34, pdfMuted, pg)

		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
			return nil, fmt.Errorf("nén trang phiếu đơn: %w", err)
		}
		jpegs = append(jpegs, buf.Bytes())
	}
	return assembleReceiptPDF(jpegs), nil
}

func rangeInts(from, to int) []int {
	out := make([]int, 0, max(0, to-from))
	for i := from; i < to; i++ {
		out = append(out, i)
	}
	return out
}
