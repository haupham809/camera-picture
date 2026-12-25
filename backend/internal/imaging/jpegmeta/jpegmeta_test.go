package jpegmeta

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

// --- khung đọc JPEG độc lập với code đang kiểm ---

type parsedSeg struct {
	marker  byte
	payload []byte
	raw     []byte
}

// parseHeader đọc các đoạn trước SOS. Tự đi lại từng byte để bắt lỗi độ dài đoạn:
// một length lệch cũng làm bước nhảy sai và test đổ ngay tại đây.
func parseHeader(t *testing.T, j []byte) (segs []parsedSeg, rest []byte) {
	t.Helper()
	if len(j) < 4 || j[0] != 0xFF || j[1] != 0xD8 {
		t.Fatalf("không bắt đầu bằng SOI")
	}
	i := 2
	for {
		if i+2 > len(j) || j[i] != 0xFF {
			t.Fatalf("mất đồng bộ tại offset %d", i)
		}
		marker := j[i+1]
		if marker == 0xDA || marker == 0xD9 {
			return segs, j[i:]
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			segs = append(segs, parsedSeg{marker: marker, raw: j[i : i+2]})
			i += 2
			continue
		}
		if i+4 > len(j) {
			t.Fatalf("đoạn %02x cụt ở offset %d", marker, i)
		}
		n := int(binary.BigEndian.Uint16(j[i+2:]))
		if n < 2 || i+2+n > len(j) {
			t.Fatalf("đoạn %02x khai length %d quá file (offset %d)", marker, n, i)
		}
		raw := j[i : i+2+n]
		segs = append(segs, parsedSeg{marker: marker, payload: raw[4:], raw: raw})
		i += 2 + n
	}
}

func findSegs(segs []parsedSeg, marker byte, prefix string) []parsedSeg {
	var out []parsedSeg
	for _, s := range segs {
		if s.marker == marker && bytes.HasPrefix(s.payload, []byte(prefix)) {
			out = append(out, s)
		}
	}
	return out
}

func plainBaseJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 24, 16))
	for y := range 16 {
		for x := range 24 {
			img.SetRGBA(x, y, color.RGBA{uint8(x * 9), uint8(y * 13), uint8((x + y) * 5), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	// image/jpeg không ghi APP0 JFIF; máy ảnh và bộ mã hoá trên máy thì có. Thêm vào
	// để test cả việc giữ APP0 và xếp nó trước metadata.
	j := b.Bytes()
	jfif := segmentBytes(0xE0, []byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01\x00\x00"))
	return append(append(append([]byte{}, j[:2]...), jfif...), j[2:]...)
}

func segmentBytes(marker byte, payload []byte) []byte {
	n := len(payload) + 2
	return append([]byte{0xFF, marker, byte(n >> 8), byte(n)}, payload...)
}

func fakeICC() []byte {
	p := make([]byte, 128)
	copy(p[16:], "RGB ")
	return segmentBytes(0xE2, append([]byte("ICC_PROFILE\x00\x01\x01"), p...))
}

// --- đọc lại EXIF ---

type exifEntry struct {
	tag   uint16
	typ   uint16
	count uint32
	value []byte
}

func parseExif(t *testing.T, payload []byte) map[uint16]exifEntry {
	t.Helper()
	if !bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
		t.Fatalf("thiếu header Exif")
	}
	tiff := payload[6:]
	if len(tiff) < 8 || string(tiff[:2]) != "II" || binary.LittleEndian.Uint16(tiff[2:]) != 42 {
		t.Fatalf("header TIFF sai: % x", tiff[:8])
	}
	bo := binary.LittleEndian
	off := int(bo.Uint32(tiff[4:]))
	if off != 8 || off+2 > len(tiff) {
		t.Fatalf("offset IFD0 = %d", off)
	}
	n := int(bo.Uint16(tiff[off:]))
	out := map[uint16]exifEntry{}
	for k := range n {
		e := off + 2 + k*12
		if e+12 > len(tiff) {
			t.Fatalf("IFD0 cụt")
		}
		ent := exifEntry{tag: bo.Uint16(tiff[e:]), typ: bo.Uint16(tiff[e+2:]), count: bo.Uint32(tiff[e+4:])}
		if ent.typ != 2 {
			t.Fatalf("thẻ %04x không phải ASCII: %d", ent.tag, ent.typ)
		}
		if ent.count <= 4 {
			ent.value = tiff[e+8 : e+8+int(ent.count)]
		} else {
			voff := uint64(bo.Uint32(tiff[e+8:]))
			if voff%2 != 0 || voff+uint64(ent.count) > uint64(len(tiff)) {
				t.Fatalf("thẻ %04x trỏ ra ngoài: offset %d count %d len %d", ent.tag, voff, ent.count, len(tiff))
			}
			ent.value = tiff[voff : voff+uint64(ent.count)]
		}
		if len(ent.value) == 0 || ent.value[len(ent.value)-1] != 0 {
			t.Fatalf("thẻ %04x thiếu NUL cuối", ent.tag)
		}
		out[ent.tag] = ent
	}
	if bo.Uint32(tiff[off+2+n*12:]) != 0 {
		t.Fatalf("phải không có IFD kế tiếp")
	}
	return out
}

// --- đọc lại XMP ---

type xmpDoc struct {
	XMLName xml.Name `xml:"xmpmeta"`
	RDF     struct {
		Description struct {
			Creator struct {
				Seq struct {
					Li []string `xml:"li"`
				} `xml:"Seq"`
			} `xml:"creator"`
			Rights struct {
				Alt struct {
					Li []string `xml:"li"`
				} `xml:"Alt"`
			} `xml:"rights"`
			Description struct {
				Alt struct {
					Li []string `xml:"li"`
				} `xml:"Alt"`
			} `xml:"description"`
			Credit     string `xml:"Credit"`
			UsageTerms struct {
				Alt struct {
					Li []string `xml:"li"`
				} `xml:"Alt"`
			} `xml:"UsageTerms"`
			WebStatement string `xml:"WebStatement"`
			Contact      struct {
				Email string `xml:"CiEmailWork"`
				URL   string `xml:"CiUrlWork"`
			} `xml:"CreatorContactInfo"`
		} `xml:"Description"`
	} `xml:"RDF"`
}

func parseXMP(t *testing.T, payload []byte) (xmpDoc, string) {
	t.Helper()
	rest, ok := bytes.CutPrefix(payload, []byte(xmpNamespace))
	if !ok {
		t.Fatalf("thiếu header XMP: %q", payload[:min(40, len(payload))])
	}
	var doc xmpDoc
	if err := xml.Unmarshal(rest, &doc); err != nil {
		t.Fatalf("XMP không phải XML hợp lệ: %v\n%s", err, rest)
	}
	return doc, string(rest)
}

// --- đọc lại IPTC ---

type iptcDataset struct {
	record, dataset byte
	data            []byte
}

func parseIPTC(t *testing.T, payload []byte) []iptcDataset {
	t.Helper()
	rest, ok := bytes.CutPrefix(payload, []byte("Photoshop 3.0\x00"))
	if !ok {
		t.Fatalf("thiếu header Photoshop")
	}
	if len(rest) < 4+2+2+4 || string(rest[:4]) != "8BIM" {
		t.Fatalf("thiếu 8BIM: % x", rest[:min(12, len(rest))])
	}
	if id := binary.BigEndian.Uint16(rest[4:]); id != 0x0404 {
		t.Fatalf("resource id = %04x, muốn 0404", id)
	}
	nameLen := int(rest[6])
	nameTotal := 1 + nameLen
	if nameTotal%2 == 1 {
		nameTotal++
	}
	if nameLen != 0 || nameTotal != 2 || rest[7] != 0 {
		t.Fatalf("Pascal name rỗng mong đợi 00 00, nhận % x", rest[6:8])
	}
	size := int(binary.BigEndian.Uint32(rest[8:]))
	body := rest[12:]
	if size > len(body) {
		t.Fatalf("resource khai %d byte, còn %d", size, len(body))
	}
	if len(body) < size+size%2 {
		t.Fatalf("thiếu byte đệm chẵn sau resource")
	}
	if size%2 == 1 && body[size] != 0 {
		t.Fatalf("byte đệm phải là 0")
	}
	iptc := body[:size]
	var out []iptcDataset
	for i := 0; i < len(iptc); {
		if i+5 > len(iptc) || iptc[i] != 0x1C {
			t.Fatalf("dataset hỏng tại %d: % x", i, iptc[i:min(i+8, len(iptc))])
		}
		n := int(binary.BigEndian.Uint16(iptc[i+3:]))
		if i+5+n > len(iptc) {
			t.Fatalf("dataset %d:%d khai %d byte, vượt phần còn lại", iptc[i+1], iptc[i+2], n)
		}
		out = append(out, iptcDataset{iptc[i+1], iptc[i+2], iptc[i+5 : i+5+n]})
		i += 5 + n
	}
	return out
}

func iptcMap(ds []iptcDataset) map[[2]byte][]byte {
	m := map[[2]byte][]byte{}
	for _, d := range ds {
		m[[2]byte{d.record, d.dataset}] = d.data
	}
	return m
}

func sampleMeta() Metadata {
	return Metadata{
		Creator:    "Nguyễn Văn Ảnh & <Studio>",
		Copyright:  `© 2026 "Studio" 'Ảnh' <A&B>`,
		Credit:     "Ảnh: Studio Việt",
		Email:      "anh@studio.vn",
		Website:    "https://studio.vn/portfolio?x=1&y=2",
		UsageTerms: "Chỉ dùng cho mục đích cá nhân, không chỉnh sửa",
		LicenseURL: "https://creativecommons.org/licenses/by-nc/4.0/",
		Caption:    "Ảnh cưới tại Đà Lạt — mô tả & <ghi chú>",
	}
}

func TestInsertNoopWhenEmpty(t *testing.T) {
	base := plainBaseJPEG(t)
	for name, m := range map[string]Metadata{
		"rỗng":                 {},
		"chỉ ký tự điều khiển": {Creator: "\x00\x01\n", Caption: "\xff\xfe"},
	} {
		out, err := Insert(base, m)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(out, base) {
			t.Errorf("%s: hồ sơ rỗng phải trả lại đúng từng byte", name)
		}
	}
}

func TestInsertSegmentsOrderAndContent(t *testing.T) {
	base := plainBaseJPEG(t)
	icc := fakeICC()
	withICC := append(append([]byte{}, base[:2]...), append(icc, base[2:]...)...)
	m := sampleMeta()

	out, err := Insert(withICC, m)
	if err != nil {
		t.Fatal(err)
	}
	segs, rest := parseHeader(t, out)

	// SOI, APP0 JFIF, APP1 Exif, APP1 XMP, APP13 IPTC, APP2 ICC, rồi phần ảnh.
	if len(segs) < 6 {
		t.Fatalf("quá ít đoạn: %d", len(segs))
	}
	if segs[0].marker != 0xE0 || !bytes.HasPrefix(segs[0].payload, []byte("JFIF\x00")) {
		t.Errorf("đoạn đầu phải là APP0 JFIF: %02x", segs[0].marker)
	}
	if segs[1].marker != 0xE1 || !bytes.HasPrefix(segs[1].payload, []byte("Exif\x00\x00")) {
		t.Errorf("đoạn 1 phải là APP1 Exif: %02x %q", segs[1].marker, segs[1].payload[:min(6, len(segs[1].payload))])
	}
	if segs[2].marker != 0xE1 || !bytes.HasPrefix(segs[2].payload, []byte(xmpNamespace)) {
		t.Errorf("đoạn 2 phải là APP1 XMP: %02x", segs[2].marker)
	}
	if segs[3].marker != 0xED || !bytes.HasPrefix(segs[3].payload, []byte("Photoshop 3.0\x00")) {
		t.Errorf("đoạn 3 phải là APP13 IPTC: %02x", segs[3].marker)
	}
	if segs[4].marker != 0xE2 || !bytes.Equal(segs[4].raw, icc) {
		t.Errorf("đoạn 4 phải là APP2 ICC nguyên vẹn")
	}
	if segs[5].marker != 0xDB {
		t.Errorf("đoạn 5 phải là DQT, nhận %02x", segs[5].marker)
	}
	// Không đoạn APP nào khác chen giữa ICC và DQT.
	for i := 5; i < len(segs); i++ {
		if segs[i].marker >= 0xE0 && segs[i].marker <= 0xEF {
			t.Errorf("đoạn APP lạ tại vị trí %d: %02x", i, segs[i].marker)
		}
	}
	if len(rest) == 0 || rest[0] != 0xFF || rest[1] != 0xDA {
		t.Errorf("phần còn lại phải bắt đầu bằng SOS")
	}
	// Mọi đoạn phải khai đúng độ dài của chính nó.
	for i, s := range segs {
		if len(s.raw) < 4 || len(s.raw) > 2+0xFFFF {
			t.Fatalf("đoạn %d dài %d", i, len(s.raw))
		}
		if got := int(binary.BigEndian.Uint16(s.raw[2:])); got != len(s.raw)-2 {
			t.Errorf("đoạn %d khai %d, thật %d", i, got, len(s.raw)-2)
		}
		if len(s.payload) > maxSegmentPayload {
			t.Errorf("đoạn %d vượt 65533 byte", i)
		}
	}

	if len(findSegs(segs, 0xE1, "Exif\x00\x00")) != 1 ||
		len(findSegs(segs, 0xE1, xmpNamespace)) != 1 ||
		len(findSegs(segs, 0xED, "Photoshop 3.0\x00")) != 1 {
		t.Fatalf("mỗi loại phải có đúng một đoạn")
	}

	// EXIF: ba thẻ đúng giá trị, đúng thứ tự tăng dần.
	exif := parseExif(t, segs[1].payload)
	if len(exif) != 3 {
		t.Fatalf("EXIF có %d thẻ, muốn 3", len(exif))
	}
	wantExif := map[uint16]string{0x010E: m.Caption, 0x013B: m.Creator, 0x8298: m.Copyright}
	prev := uint16(0)
	for _, tag := range []uint16{0x010E, 0x013B, 0x8298} {
		e := exif[tag]
		if tag <= prev {
			t.Fatalf("EXIF không tăng dần tại %04x", tag)
		}
		prev = tag
		if got := string(e.value[:len(e.value)-1]); got != wantExif[tag] {
			t.Errorf("EXIF %04x = %q, muốn %q", tag, got, wantExif[tag])
		}
		if int(e.count) != len(e.value) {
			t.Errorf("EXIF %04x count = %d, value %d byte", tag, e.count, len(e.value))
		}
	}

	// XMP: XML hợp lệ, đủ mọi trường, giải mã entity về đúng chữ gốc.
	doc, rawXML := parseXMP(t, segs[2].payload)
	d := doc.RDF.Description
	if len(d.Creator.Seq.Li) != 1 || d.Creator.Seq.Li[0] != m.Creator {
		t.Errorf("dc:creator = %v", d.Creator.Seq.Li)
	}
	if len(d.Rights.Alt.Li) != 1 || d.Rights.Alt.Li[0] != m.Copyright {
		t.Errorf("dc:rights = %v", d.Rights.Alt.Li)
	}
	if len(d.Description.Alt.Li) != 1 || d.Description.Alt.Li[0] != m.Caption {
		t.Errorf("dc:description = %v", d.Description.Alt.Li)
	}
	if d.Credit != m.Credit {
		t.Errorf("photoshop:Credit = %q", d.Credit)
	}
	if len(d.UsageTerms.Alt.Li) != 1 || d.UsageTerms.Alt.Li[0] != m.UsageTerms {
		t.Errorf("xmpRights:UsageTerms = %v", d.UsageTerms.Alt.Li)
	}
	if d.WebStatement != m.LicenseURL {
		t.Errorf("xmpRights:WebStatement = %q", d.WebStatement)
	}
	if d.Contact.Email != m.Email || d.Contact.URL != m.Website {
		t.Errorf("CreatorContactInfo = %+v", d.Contact)
	}
	if !strings.HasPrefix(rawXML, "<?xpacket begin=\"\uFEFF\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n") {
		t.Errorf("thiếu xpacket mở: %q", rawXML[:min(80, len(rawXML))])
	}
	if !strings.HasSuffix(rawXML, "<?xpacket end=\"w\"?>") {
		t.Errorf("thiếu xpacket đóng")
	}
	for _, frag := range []string{
		`<dc:creator><rdf:Seq><rdf:li>Nguyễn Văn Ảnh &amp; &lt;Studio&gt;</rdf:li></rdf:Seq></dc:creator>`,
		`<dc:rights><rdf:Alt><rdf:li xml:lang="x-default">© 2026 &quot;Studio&quot; &apos;Ảnh&apos; &lt;A&amp;B&gt;</rdf:li></rdf:Alt></dc:rights>`,
		`<photoshop:Credit>Ảnh: Studio Việt</photoshop:Credit>`,
		`<xmpRights:WebStatement>https://creativecommons.org/licenses/by-nc/4.0/</xmpRights:WebStatement>`,
		`<Iptc4xmpCore:CreatorContactInfo rdf:parseType="Resource">`,
		`<Iptc4xmpCore:CiEmailWork>anh@studio.vn</Iptc4xmpCore:CiEmailWork>`,
		`<Iptc4xmpCore:CiUrlWork>https://studio.vn/portfolio?x=1&amp;y=2</Iptc4xmpCore:CiUrlWork>`,
	} {
		if !strings.Contains(rawXML, frag) {
			t.Errorf("XMP thiếu %q", frag)
		}
	}

	// IPTC: mã hoá ký tự UTF-8 khai báo trước, rồi bốn dataset đúng thứ tự.
	ds := parseIPTC(t, segs[3].payload)
	if len(ds) != 5 {
		t.Fatalf("IPTC có %d dataset, muốn 5", len(ds))
	}
	if ds[0].record != 1 || ds[0].dataset != 90 || !bytes.Equal(ds[0].data, []byte{0x1B, 0x25, 0x47}) {
		t.Errorf("dataset đầu phải là 1:90 ESC %% G: %d:%d % x", ds[0].record, ds[0].dataset, ds[0].data)
	}
	wantOrder := []byte{80, 110, 116, 120}
	wantData := map[byte]string{80: m.Creator, 110: m.Credit, 116: m.Copyright, 120: m.Caption}
	for i, name := range wantOrder {
		got := ds[i+1]
		if got.record != 2 || got.dataset != name {
			t.Errorf("dataset %d = %d:%d, muốn 2:%d", i+1, got.record, got.dataset, name)
			continue
		}
		if string(got.data) != wantData[name] {
			t.Errorf("IPTC 2:%d = %q, muốn %q", name, got.data, wantData[name])
		}
		if !utf8.Valid(got.data) {
			t.Errorf("IPTC 2:%d không phải UTF-8", name)
		}
	}

	// Ảnh vẫn giải mã được và giống hệt từng pixel bản chưa nhúng.
	before, err := jpeg.Decode(bytes.NewReader(withICC))
	if err != nil {
		t.Fatal(err)
	}
	after, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("ảnh sau khi nhúng không giải mã được: %v", err)
	}
	if before.Bounds() != after.Bounds() {
		t.Fatalf("kích thước đổi: %v → %v", before.Bounds(), after.Bounds())
	}
	b := before.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if before.At(x, y) != after.At(x, y) {
				t.Fatalf("pixel (%d,%d) đổi: %v → %v", x, y, before.At(x, y), after.At(x, y))
			}
		}
	}

	// Gọi lại lần nữa không nhân đôi đoạn và cho ra đúng từng byte như lần đầu.
	twice, err := Insert(out, m)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(twice, out) {
		t.Errorf("chèn hai lần phải cho ra file y hệt")
	}
	segs2, _ := parseHeader(t, twice)
	if len(findSegs(segs2, 0xE1, "Exif\x00\x00")) != 1 ||
		len(findSegs(segs2, 0xE1, xmpNamespace)) != 1 ||
		len(findSegs(segs2, 0xED, "Photoshop 3.0\x00")) != 1 ||
		len(findSegs(segs2, 0xE2, "ICC_PROFILE\x00")) != 1 {
		t.Errorf("sau hai lần chèn có đoạn bị nhân đôi")
	}

	// Chèn hồ sơ khác thì thay chứ không cộng dồn.
	other := Metadata{Creator: "Người khác"}
	replaced, err := Insert(out, other)
	if err != nil {
		t.Fatal(err)
	}
	segs3, _ := parseHeader(t, replaced)
	xmp3 := findSegs(segs3, 0xE1, xmpNamespace)
	if len(xmp3) != 1 {
		t.Fatalf("XMP sau khi thay: %d đoạn", len(xmp3))
	}
	doc3, raw3 := parseXMP(t, xmp3[0].payload)
	if strings.Join(doc3.RDF.Description.Creator.Seq.Li, "") != "Người khác" || strings.Contains(raw3, "anh@studio.vn") {
		t.Errorf("XMP cũ còn sót sau khi thay hồ sơ")
	}
	app13 := findSegs(segs3, 0xED, "Photoshop 3.0\x00")
	if len(app13) != 1 {
		t.Fatalf("thiếu APP13 cho tác giả")
	}
	if ds := iptcMap(parseIPTC(t, app13[0].payload)); len(ds) != 2 || string(ds[[2]byte{2, 80}]) != "Người khác" {
		t.Errorf("IPTC sau khi thay hồ sơ = %v, chỉ nên còn 1:90 và By-line mới", ds)
	}
	if len(findSegs(segs3, 0xE1, "Exif\x00\x00")) != 1 {
		t.Errorf("vẫn phải có EXIF cho tác giả")
	}
	// Chỉ email: không EXIF, không IPTC.
	emailOnly, err := Insert(base, Metadata{Email: "a@b.vn"})
	if err != nil {
		t.Fatal(err)
	}
	segs4, _ := parseHeader(t, emailOnly)
	if len(findSegs(segs4, 0xED, "Photoshop 3.0\x00")) != 0 {
		t.Errorf("chỉ email không nên có APP13")
	}
	if len(findSegs(segs4, 0xE1, "Exif\x00\x00")) != 0 {
		t.Errorf("chỉ email không nên có EXIF")
	}
}

func TestXMLInvalidCharsRemoved(t *testing.T) {
	base := plainBaseJPEG(t)
	m := Metadata{
		Creator: "A\x00B\x01C\x0BD\uFFFE\uFFFFE & <F> \"G\" 'H' 😀",
		Credit:  "\u0085\x7f",
	}
	out, err := Insert(base, m)
	if err != nil {
		t.Fatal(err)
	}
	segs, _ := parseHeader(t, out)
	xmp := findSegs(segs, 0xE1, xmpNamespace)
	if len(xmp) != 1 {
		t.Fatal("thiếu XMP")
	}
	// xml.Unmarshal ở parseXMP sẽ tự đổ nếu còn ký tự không hợp lệ trong XML 1.0.
	doc, raw := parseXMP(t, xmp[0].payload)
	if got, want := doc.RDF.Description.Creator.Seq.Li[0], "ABCDE & <F> \"G\" 'H' 😀"; got != want {
		t.Errorf("creator = %q, muốn %q", got, want)
	}
	for _, bad := range []string{"\x00", "\x01", "\x0b", "\uFFFE", "\uFFFF", "\u0085", "\x7f"} {
		if strings.Contains(raw, bad) {
			t.Errorf("XMP còn ký tự cấm %q", bad)
		}
	}
	// Credit chỉ toàn ký tự điều khiển: bị bỏ chứ không thành thẻ rỗng.
	if strings.Contains(raw, "photoshop:Credit") {
		t.Errorf("Credit rỗng sau khi lọc không được xuất hiện")
	}
	// EXIF/IPTC cũng không mang ký tự điều khiển.
	exif := parseExif(t, segs[1].payload)
	artist := string(exif[0x013B].value[:len(exif[0x013B].value)-1])
	if strings.ContainsAny(artist, "\x00\x01\x0b\x7f\uFFFE\uFFFF") {
		t.Errorf("EXIF còn ký tự điều khiển: %q", artist)
	}
	app13 := findSegs(segs, 0xED, "Photoshop 3.0\x00")
	if len(app13) != 1 {
		t.Fatalf("thiếu APP13 cho tác giả")
	}
	if ds := iptcMap(parseIPTC(t, app13[0].payload)); len(ds) != 2 || ds[[2]byte{2, 110}] != nil {
		t.Errorf("Credit toàn ký tự cấm không được thành dataset: %v", ds)
	}
}

func TestIPTCTruncatesOnRuneBoundary(t *testing.T) {
	base := plainBaseJPEG(t)
	cases := []struct {
		name  string
		meta  Metadata
		ds    byte
		limit int
		want  string
		unit  string
	}{
		{"By-line tiếng Việt", Metadata{Creator: strings.Repeat("ệ", 200)}, 80, iptcMaxCreator, "", "ệ"},
		{"By-line emoji", Metadata{Creator: strings.Repeat("😀", 100)}, 80, iptcMaxCreator, "", "😀"},
		{"Credit", Metadata{Credit: strings.Repeat("ệ", 200)}, 110, iptcMaxCredit, "", "ệ"},
		{"Copyright", Metadata{Copyright: strings.Repeat("ệ", 300)}, 116, iptcMaxCopyright, "", "ệ"},
		{"Caption", Metadata{Caption: strings.Repeat("ệ", 1500)}, 120, iptcMaxCaption, "", "ệ"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Insert(base, tc.meta)
			if err != nil {
				t.Fatal(err)
			}
			segs, _ := parseHeader(t, out)
			app13 := findSegs(segs, 0xED, "Photoshop 3.0\x00")
			if len(app13) != 1 {
				t.Fatal("thiếu APP13")
			}
			got := iptcMap(parseIPTC(t, app13[0].payload))[[2]byte{2, tc.ds}]
			if len(got) > tc.limit {
				t.Fatalf("2:%d dài %d byte, vượt %d", tc.ds, len(got), tc.limit)
			}
			// Cắt tối đa: thêm một ký tự nữa là vượt trần.
			unitBytes := len(tc.unit)
			if len(got) != (tc.limit/unitBytes)*unitBytes {
				t.Errorf("2:%d dài %d byte, muốn %d", tc.ds, len(got), (tc.limit/unitBytes)*unitBytes)
			}
			if !utf8.Valid(got) {
				t.Fatalf("cắt giữa ký tự: % x", got[len(got)-4:])
			}
			runeCount := utf8.RuneCount(got)
			if string(got) != strings.Repeat(tc.unit, runeCount) {
				t.Errorf("nội dung không phải tiền tố nguyên ký tự")
			}
		})
	}
}

func TestInsertTooLarge(t *testing.T) {
	base := plainBaseJPEG(t)
	if _, err := Insert(base, Metadata{Creator: strings.Repeat("a", 70000)}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("XMP khổng lồ: err = %v, muốn ErrTooLarge", err)
	}
	// Hồ sơ lớn nhưng vẫn vừa một đoạn APP: phải nhúng được và giải mã bình thường.
	big := Metadata{Creator: strings.Repeat("a", 10000), Caption: strings.Repeat("b", 20000)}
	out, err := Insert(base, big)
	if err != nil {
		t.Fatalf("hồ sơ 30KB phải vừa: %v", err)
	}
	segs, _ := parseHeader(t, out)
	if len(findSegs(segs, 0xE1, xmpNamespace)) != 1 {
		t.Fatal("thiếu XMP")
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("giải mã hỏng: %v", err)
	}
}

func TestFieldsWithoutIPTCOrExif(t *testing.T) {
	base := plainBaseJPEG(t)
	for name, m := range map[string]struct {
		meta             Metadata
		exif, iptc       bool
		xmpHas, xmpLacks []string
	}{
		"chỉ email":   {Metadata{Email: "a@b.vn"}, false, false, []string{"<Iptc4xmpCore:CiEmailWork>a@b.vn</Iptc4xmpCore:CiEmailWork>"}, []string{"CiUrlWork", "dc:creator"}},
		"chỉ website": {Metadata{Website: "https://a.vn"}, false, false, []string{"<Iptc4xmpCore:CiUrlWork>https://a.vn</Iptc4xmpCore:CiUrlWork>"}, []string{"CiEmailWork"}},
		"chỉ credit":  {Metadata{Credit: "Studio"}, false, true, []string{"<photoshop:Credit>Studio</photoshop:Credit>"}, []string{"dc:creator", "CreatorContactInfo"}},
		"chỉ caption": {Metadata{Caption: "Mô tả"}, true, true, []string{"<dc:description>"}, []string{"CiEmailWork", "CreatorContactInfo"}},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := Insert(base, m.meta)
			if err != nil {
				t.Fatal(err)
			}
			segs, _ := parseHeader(t, out)
			if got := len(findSegs(segs, 0xE1, "Exif\x00\x00")) == 1; got != m.exif {
				t.Errorf("có EXIF = %v, muốn %v", got, m.exif)
			}
			if got := len(findSegs(segs, 0xED, "Photoshop 3.0\x00")) == 1; got != m.iptc {
				t.Errorf("có APP13 = %v, muốn %v", got, m.iptc)
			}
			_, raw := parseXMP(t, findSegs(segs, 0xE1, xmpNamespace)[0].payload)
			for _, s := range m.xmpHas {
				if !strings.Contains(raw, s) {
					t.Errorf("XMP thiếu %q", s)
				}
			}
			for _, s := range m.xmpLacks {
				if strings.Contains(raw, s) {
					t.Errorf("XMP không được có %q", s)
				}
			}
		})
	}
}

func TestReplaceExistingAdobeSegments(t *testing.T) {
	base := plainBaseJPEG(t)
	old := func(marker byte, payload string) []byte { return segmentBytes(marker, []byte(payload)) }
	// APP1 lạ (không phải Exif/XMP) phải được giữ.
	custom := old(0xE1, "http://example.test/custom\x00giữ")
	src := append([]byte{}, base[:2]...)
	src = append(src, custom...)
	src = append(src, segmentBytes(0xE1, []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x00\x00"))...)
	src = append(src, segmentBytes(0xE1, []byte(xmpNamespace+"<old/>"))...)
	src = append(src, segmentBytes(0xE1, []byte("http://ns.adobe.com/xmp/extension/\x00old"))...)
	src = append(src, segmentBytes(0xED, []byte("Photoshop 3.0\x00cũ"))...)
	src = append(src, base[2:]...)

	out, err := Insert(src, sampleMeta())
	if err != nil {
		t.Fatal(err)
	}
	segs, _ := parseHeader(t, out)
	if len(findSegs(segs, 0xE1, "Exif\x00\x00")) != 1 || len(findSegs(segs, 0xE1, xmpNamespace)) != 1 ||
		len(findSegs(segs, 0xED, "Photoshop 3.0\x00")) != 1 {
		t.Fatalf("đoạn Adobe cũ phải bị thay, không chồng thêm")
	}
	if len(findSegs(segs, 0xE1, "http://ns.adobe.com/xmp/extension/\x00")) != 0 {
		t.Errorf("extended XMP cũ còn sót")
	}
	intact := false
	for _, s := range segs {
		if s.marker == 0xE1 && bytes.HasPrefix(s.payload, []byte("http://example.test/custom\x00")) {
			intact = bytes.HasSuffix(s.payload, []byte("giữ"))
		}
	}
	if !intact {
		t.Errorf("APP1 lạ bị mất")
	}
	// Gốc chỉ có một APP0, ở cuối phần chèn tay; vẫn phải đứng đầu.
	if segs[0].marker != 0xE0 {
		t.Errorf("APP0 phải đứng đầu, nhận %02x", segs[0].marker)
	}
}

func TestInsertRejectsBrokenJPEG(t *testing.T) {
	base := plainBaseJPEG(t)
	for name, j := range map[string][]byte{
		"rỗng":          nil,
		"không JPEG":    []byte("không phải ảnh"),
		"chỉ SOI":       {0xFF, 0xD8},
		"cụt giữa đoạn": base[:len(base)/2],
		"đoạn dài quá":  append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}, 1, 2, 3),
		"marker hỏng":   {0xFF, 0xD8, 0x00, 0x00, 0xFF, 0xD9},
	} {
		if _, err := Insert(j, Metadata{Creator: "x"}); err == nil {
			t.Errorf("%s: phải trả lỗi", name)
		}
	}
}

// TestDeliveryGolden khoá đúng từng byte của gói XMP và đoạn APP13 cho một hồ sơ
// mẫu. Bản TypeScript (mobile/src/export/jpegMeta.ts) so với CÙNG file golden này:
// ảnh xuất trên máy và ảnh máy chủ kết xuất phải mang metadata giống hệt nhau.
// Đổi khuôn XMP/IPTC thì cập nhật file golden và bản TypeScript trong cùng commit.
func TestDeliveryGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/delivery_golden.json")
	if err != nil {
		t.Fatal(err)
	}
	type entry struct {
		Profile        Metadata `json:"profile"`
		XMPPacket      string   `json:"xmpPacket"`
		IPTCSegmentHex string   `json:"iptcSegmentHex"`
	}
	var doc struct {
		Full      entry `json:"full"`
		Truncated entry `json:"truncated"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for name, e := range map[string]entry{"full": doc.Full, "truncated": doc.Truncated} {
		if got := string(buildXMPPacket(e.Profile.clean())); got != e.XMPPacket {
			t.Errorf("%s: gói XMP khác golden (dài %d, golden %d)", name, len(got), len(e.XMPPacket))
		}
		seg, err := buildIPTCSegment(e.Profile.clean())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := hex.EncodeToString(seg); got != e.IPTCSegmentHex {
			t.Errorf("%s: đoạn APP13 khác golden", name)
		}
	}
}
