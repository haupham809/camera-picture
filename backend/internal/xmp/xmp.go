// Package xmp đưa kết quả chọn ảnh và chỉnh màu sang Lightroom và Capture One bằng file
// sidecar .xmp, kèm một bảng CSV cho người đọc.
//
// Ánh xạ từng trường, và chỗ nào chỉ là gần đúng: docs/xmp-sidecar.md.
package xmp

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
)

const (
	// CSVName là tên bảng tóm tắt trong ZIP.
	CSVName = "hfoto.csv"
	// PickLabel là nhãn màu của ảnh có cờ. Lightroom so nhãn theo CHỮ, và đây là chữ
	// của bộ nhãn mặc định tiếng Anh.
	PickLabel = "Green"
)

type Options struct {
	// Adjustments ghi thêm các giá trị crs:*. Mặc định tắt: công thức màu của Adobe
	// khác của hfoto, nên đây chỉ là điểm xuất phát chứ không phải cùng một màu.
	Adjustments bool
}

// Write ghi ZIP ra w từng file một, không dựng cả gói trong bộ nhớ.
func Write(w io.Writer, photos []Photo, opts Options) error {
	names := sidecarNames(photos)
	zw := zip.NewWriter(w)

	f, err := zw.Create(CSVName)
	if err != nil {
		return err
	}
	if err := writeCSV(f, photos, names, opts); err != nil {
		return err
	}
	for i, p := range photos {
		if !p.Edited {
			continue
		}
		f, err := zw.CreateHeader(&zip.FileHeader{
			Name: names[i], Method: zip.Deflate, Modified: p.EditedAt.UTC(),
		})
		if err != nil {
			return err
		}
		if _, err := io.WriteString(f, sidecar(p, opts)); err != nil {
			return err
		}
	}
	return zw.Close()
}

type property struct{ name, value string }

// sidecar dựng nội dung .xmp của một ảnh.
func sidecar(p Photo, opts Options) string {
	props := []property{
		{"xmp:Rating", strconv.Itoa(xmpRating(p))},
		{"xmp:MetadataDate", p.EditedAt.UTC().Format(time.RFC3339)},
	}
	pick := "0"
	switch {
	case p.Rejected:
		pick = "-1"
		props = append(props, property{"xmpDM:good", "False"})
	case p.Flagged:
		pick = "1"
		props = append(props, property{"xmpDM:good", "True"}, property{"xmp:Label", PickLabel})
	}
	props = append(props, property{"xmpDM:pick", pick})
	if _, ext := splitName(p); p.IsRaw && ext != "" {
		props = append(props, property{"photoshop:SidecarForExtension", strings.ToUpper(ext[1:])})
	}
	if opts.Adjustments {
		if mapped := cameraRaw(p.Adjustments, p.IsRaw); len(mapped) > 0 {
			props = append(props,
				property{"crs:ProcessVersion", processVersion},
				property{"crs:HasSettings", "True"},
			)
			props = append(props, mapped...)
		}
	}

	var b strings.Builder
	b.WriteString("<?xpacket begin=\"\ufeff\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n" +
		`<x:xmpmeta xmlns:x="adobe:ns:meta/" x:xmptk="hfoto">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about=""
    xmlns:xmp="http://ns.adobe.com/xap/1.0/"
    xmlns:xmpDM="http://ns.adobe.com/xmp/1.0/DynamicMedia/"
    xmlns:photoshop="http://ns.adobe.com/photoshop/1.0/"
    xmlns:crs="http://ns.adobe.com/camera-raw-settings/1.0/"`)
	for _, a := range props {
		b.WriteString("\n   " + a.name + `="`)
		// strings.Builder không bao giờ trả lỗi ghi.
		_ = xml.EscapeText(&b, []byte(a.value))
		b.WriteByte('"')
	}
	b.WriteString("/>\n </rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>\n")
	return b.String()
}

// xmpRating: -1 là "loại" theo quy ước của xmp:Rating. Số sao cũ khi đó chỉ còn trong CSV.
func xmpRating(p Photo) int {
	if p.Rejected {
		return -1
	}
	return p.Rating
}

// processVersion: các trường ...2012 chỉ có nghĩa từ process version 6.7. 11.0 là bản mà
// mọi Lightroom Classic từ 2018 đều đọc được.
const processVersion = "11.0"

// cameraRaw quy đổi các thanh chỉnh sang crs:*, nil khi không có gì để ghi.
//
// Ảnh RAW KHÔNG có cân bằng trắng ở đây: crs:Temperature là số Kelvin tuyệt đối, còn
// hfoto chỉ biết độ lệch so với giá trị máy ảnh đã chọn, mà giá trị đó ta không có. Ghi
// một số Kelvin tự đoán sẽ làm sai màu cả buổi chụp.
func cameraRaw(a adjust.Adjustments, isRaw bool) []property {
	tone := []property{
		{"crs:Exposure2012", signedEV(a.Exposure)},
		{"crs:Contrast2012", signedPercent(a.Contrast)},
		{"crs:Highlights2012", signedPercent(a.Highlights)},
		{"crs:Shadows2012", signedPercent(a.Shadows)},
		{"crs:Saturation", signedPercent(a.Saturation)},
	}
	if !isRaw && hasWhiteBalance(a) {
		tone = append(tone,
			property{"crs:WhiteBalance", "Custom"},
			property{"crs:IncrementalTemperature", signedPercent(a.Temperature)},
			property{"crs:IncrementalTint", signedPercent(a.Tint)},
		)
	}
	for _, f := range tone {
		if f.value != "0" {
			return tone
		}
	}
	return nil
}

func hasWhiteBalance(a adjust.Adjustments) bool { return a.Temperature != 0 || a.Tint != 0 }

func signedEV(v float64) string {
	v = math.Round(v*100) / 100
	if v == 0 {
		return "0"
	}
	return fmt.Sprintf("%+.2f", v)
}

func signedPercent(v float64) string {
	n := int(math.Round(v * 100))
	if n == 0 {
		return "0"
	}
	return fmt.Sprintf("%+d", n)
}
