package albumlayout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

const mmPerInch = 25.4
const ptPerMm = 72.0 / mmPerInch

// DocSlot là một ảnh (hoặc khung giữ chỗ khi JPEG rỗng) trên trang PDF.
type DocSlot struct {
	Frame Rect
	// JPEG đã kết xuất đúng tỉ lệ và cỡ khung; rỗng nghĩa là khung giữ chỗ.
	JPEG  []byte
	Label string
}

// DocPage có kích thước trim tính bằng mm; bleed cộng thêm ở Doc.
type DocPage struct {
	WidthMm  float64
	HeightMm float64
	Slots    []DocSlot
}

// Doc là đầu vào của WritePDF. Không có thời gian hay id ngẫu nhiên nên cùng đầu
// vào cho ra đúng từng byte PDF.
type Doc struct {
	BleedMm float64
	Pages   []DocPage
}

// WritePDF ghi PDF 1.4 đơn giản: ảnh nhúng dạng JPEG DCTDecode, không nén content
// stream, không thêm dependency. Mỗi trang có MediaBox phủ cả bleed, TrimBox là
// vùng cắt và BleedBox bằng MediaBox.
func WritePDF(ctx context.Context, w io.Writer, doc Doc) error {
	if len(doc.Pages) == 0 {
		return errors.New("PDF cần ít nhất một trang")
	}
	if doc.BleedMm < 0 {
		return errors.New("bleed không hợp lệ")
	}
	type slotInfo struct {
		width, height, comps int
	}
	type pageNums struct {
		page, content int
		imgs          []int // -1 khi là khung giữ chỗ
	}
	infos := make([][]slotInfo, len(doc.Pages))
	for pi, pg := range doc.Pages {
		if pg.WidthMm <= 0 || pg.HeightMm <= 0 {
			return errors.New("kích thước trang không hợp lệ")
		}
		infos[pi] = make([]slotInfo, len(pg.Slots))
		for si, sl := range pg.Slots {
			f := sl.Frame
			if f.W <= 0 || f.H <= 0 ||
				f.X < -1e-6 || f.Y < -1e-6 ||
				f.X+f.W > pg.WidthMm+1e-6 || f.Y+f.H > pg.HeightMm+1e-6 {
				return fmt.Errorf("khung ảnh nằm ngoài trang %d", pi+1)
			}
			if len(sl.JPEG) == 0 {
				continue
			}
			jw, jh, comps, err := jpegInfo(sl.JPEG)
			if err != nil {
				return fmt.Errorf("trang %d khung %d: %w", pi+1, si+1, err)
			}
			infos[pi][si] = slotInfo{jw, jh, comps}
		}
	}

	// Đánh số đối tượng theo thứ tự cố định: Catalog, Pages, Font, rồi từng trang.
	next := 4
	nums := make([]pageNums, len(doc.Pages))
	for pi, pg := range doc.Pages {
		pn := pageNums{page: next, content: next + 1}
		next += 2
		pn.imgs = make([]int, len(pg.Slots))
		for si, sl := range pg.Slots {
			if len(sl.JPEG) == 0 {
				pn.imgs[si] = -1
				continue
			}
			pn.imgs[si] = next
			next++
		}
		nums[pi] = pn
	}
	total := next - 1
	bodies := make([][]byte, total+1)

	bodies[1] = []byte("<< /Type /Catalog /Pages 2 0 R >>\n")
	kids := make([]string, len(doc.Pages))
	for i, pn := range nums {
		kids[i] = strconv.Itoa(pn.page) + " 0 R"
	}
	bodies[2] = []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>\n",
		strings.Join(kids, " "), len(doc.Pages)))
	bodies[3] = []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>\n")

	for pi, pg := range doc.Pages {
		if err := ctx.Err(); err != nil {
			return err
		}
		pn := nums[pi]
		bleed := doc.BleedMm * ptPerMm
		tw := pg.WidthMm * ptPerMm
		th := pg.HeightMm * ptPerMm
		mw := tw + 2*bleed
		mh := th + 2*bleed

		var content bytes.Buffer
		fmt.Fprintf(&content, "q 1 1 1 rg 0 0 %.4f %.4f re f Q\n", mw, mh)
		var xobj []string
		for si, sl := range pg.Slots {
			f := sl.Frame
			fx := bleed + f.X*ptPerMm
			fy := bleed + (pg.HeightMm-f.Y-f.H)*ptPerMm
			fw := f.W * ptPerMm
			fh := f.H * ptPerMm
			if len(sl.JPEG) == 0 {
				fmt.Fprintf(&content,
					"q 0.93 0.93 0.93 rg %.4f %.4f %.4f %.4f re f "+
						"0.6 0.6 0.6 RG 1 w %.4f %.4f %.4f %.4f re S Q\n",
					fx, fy, fw, fh, fx, fy, fw, fh)
				label := "THIEU ANH"
				if clean := pdfASCII(sl.Label, 32); clean != "" {
					label += " - " + clean
				}
				size := math.Min(11, math.Max(5, fh*0.12))
				if byWidth := (fw - 8) / (0.55 * float64(len(label))); byWidth < size {
					size = math.Max(4, byWidth)
				}
				tx := fx + 4
				ty := fy + fh/2 - size*0.35
				fmt.Fprintf(&content,
					"BT /F1 %.2f Tf 0.2 0.2 0.2 rg 1 0 0 1 %.4f %.4f Tm (%s) Tj ET\n",
					size, tx, ty, pdfEscape(label))
				continue
			}
			name := fmt.Sprintf("Im%d", si)
			xobj = append(xobj, fmt.Sprintf("/%s %d 0 R", name, pn.imgs[si]))
			// Clip đúng khung rồi đặt ảnh; ảnh đã được kết xuất đúng tỉ lệ khung.
			fmt.Fprintf(&content,
				"q %.4f %.4f %.4f %.4f re W n %.4f 0 0 %.4f %.4f %.4f cm /%s Do Q\n",
				fx, fy, fw, fh, fw, fh, fx, fy, name)

			info := infos[pi][si]
			cs := "DeviceRGB"
			if info.comps == 1 {
				cs = "DeviceGray"
			}
			dict := fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /%s /BitsPerComponent 8 /Filter /DCTDecode",
				info.width, info.height, cs)
			bodies[pn.imgs[si]] = streamBody(dict, sl.JPEG)
		}

		res := "<< /ProcSet [/PDF /ImageC]"
		if len(xobj) > 0 {
			res += " /XObject << " + strings.Join(xobj, " ") + " >>"
		}
		res += " /Font << /F1 3 0 R >> >>"
		bodies[pn.page] = []byte(fmt.Sprintf(
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.4f %.4f] /CropBox [0 0 %.4f %.4f] "+
				"/BleedBox [0 0 %.4f %.4f] /TrimBox [%.4f %.4f %.4f %.4f] "+
				"/Resources %s /Contents %d 0 R >>\n",
			mw, mh, mw, mh, mw, mh,
			bleed, bleed, bleed+tw, bleed+th, res, pn.content))
		bodies[pn.content] = streamBody("", content.Bytes())
	}

	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	offsets := make([]int, total+1)
	for n := 1; n <= total; n++ {
		offsets[n] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", n)
		out.Write(bodies[n])
		out.WriteString("endobj\n")
	}
	xrefAt := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", total+1)
	out.WriteString("0000000000 65535 f \n")
	for n := 1; n <= total; n++ {
		fmt.Fprintf(&out, "%010d 00000 n \n", offsets[n])
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", total+1, xrefAt)
	_, err := w.Write(out.Bytes())
	return err
}

func streamBody(dict string, data []byte) []byte {
	var b bytes.Buffer
	b.WriteString("<< ")
	if dict != "" {
		b.WriteString(dict)
		b.WriteByte(' ')
	}
	fmt.Fprintf(&b, "/Length %d >>\nstream\n", len(data))
	b.Write(data)
	b.WriteString("\nendstream\n")
	return b.Bytes()
}

func pdfASCII(s string, max int) string {
	var b strings.Builder
	runes := []rune(s)
	for _, r := range runes {
		if b.Len() >= max {
			break
		}
		if r >= 0x20 && r <= 0x7e {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
	}
	return b.String()
}

func pdfEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '(', ')':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			if r >= 0x20 && r <= 0x7e {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

func be16(b []byte) int { return int(b[0])<<8 | int(b[1]) }

// jpegInfo đọc kích thước và số thành phần màu từ SOF. Go chỉ sinh JPEG một
// thành phần (xám) hoặc ba thành phần (RGB) nên các loại khác bị từ chối.
func jpegInfo(data []byte) (width, height, comps int, err error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 0, 0, 0, errors.New("không phải JPEG")
	}
	i := 2
	for i+1 < len(data) {
		if data[i] != 0xFF {
			return 0, 0, 0, errors.New("JPEG hỏng: thiếu dấu marker")
		}
		for i < len(data) && data[i] == 0xFF {
			i++
		}
		if i >= len(data) {
			break
		}
		m := data[i]
		i++
		if m == 0xD8 || m == 0xD9 || m == 0x01 || (m >= 0xD0 && m <= 0xD7) {
			continue
		}
		if i+2 > len(data) {
			return 0, 0, 0, errors.New("JPEG hỏng: thiếu độ dài đoạn")
		}
		segLen := be16(data[i : i+2])
		if segLen < 2 || i+segLen > len(data) {
			return 0, 0, 0, errors.New("JPEG hỏng: độ dài đoạn vượt file")
		}
		if (m >= 0xC0 && m <= 0xC3) || (m >= 0xC5 && m <= 0xC7) ||
			(m >= 0xC9 && m <= 0xCB) || (m >= 0xCD && m <= 0xCF) {
			if segLen < 8 {
				return 0, 0, 0, errors.New("JPEG hỏng: SOF quá ngắn")
			}
			precision := data[i+2]
			height = be16(data[i+3 : i+5])
			width = be16(data[i+5 : i+7])
			comps = int(data[i+7])
			if precision != 8 || width <= 0 || height <= 0 {
				return 0, 0, 0, errors.New("JPEG không hợp lệ")
			}
			if comps != 1 && comps != 3 {
				return 0, 0, 0, fmt.Errorf("JPEG có %d thành phần màu, chỉ nhận ảnh xám hoặc RGB", comps)
			}
			return width, height, comps, nil
		}
		if m == 0xDA {
			break
		}
		i += segLen
	}
	return 0, 0, 0, errors.New("JPEG hỏng: không có SOF")
}
