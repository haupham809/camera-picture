package xmp

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

var shotAt = time.Date(2026, 8, 24, 10, 0, 0, 0, time.UTC)

func photo(id, name string, raw bool) Photo {
	return Photo{ID: id, Filename: name, IsRaw: raw, CapturedAt: shotAt, Edited: true,
		EditedAt: shotAt.Add(time.Hour), Adjustments: adjust.Neutral()}
}

// parse đọc sidecar bằng bộ phân tích XML thật, trả thuộc tính theo "namespace tên".
func parse(t *testing.T, doc string) map[string]string {
	t.Helper()
	out := map[string]string{}
	d := xml.NewDecoder(strings.NewReader(doc))
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("XML hỏng: %v\n%s", err, doc)
		}
		if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "Description" {
			for _, a := range el.Attr {
				if _, dup := out[a.Name.Space+" "+a.Name.Local]; dup {
					t.Errorf("thuộc tính lặp: %v", a.Name)
				}
				out[a.Name.Space+" "+a.Name.Local] = a.Value
			}
		}
	}
}

const (
	nsXMP = "http://ns.adobe.com/xap/1.0/ "
	nsDM  = "http://ns.adobe.com/xmp/1.0/DynamicMedia/ "
	nsPS  = "http://ns.adobe.com/photoshop/1.0/ "
	nsCRS = "http://ns.adobe.com/camera-raw-settings/1.0/ "
)

func TestRatingAndFlag(t *testing.T) {
	cases := []struct {
		name                      string
		rating                    int
		flagged, rejected         bool
		wantRating, pick          string
		wantLabel, wantGoodOrNone string
	}{
		{"chỉ có sao", 4, false, false, "4", "0", "", ""},
		{"có cờ", 3, true, false, "3", "1", PickLabel, "True"},
		{"bị loại", 5, false, true, "-1", "-1", "", "False"},
		{"loại thắng cờ", 2, true, true, "-1", "-1", "", "False"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := photo("a", "DSC_1.nef", true)
			p.Rating, p.Flagged, p.Rejected = c.rating, c.flagged, c.rejected
			p.Adjustments.Exposure = 1
			got := parse(t, sidecar(p, Options{}))
			for key, want := range map[string]string{
				nsXMP + "Rating": c.wantRating, nsXMP + "Label": c.wantLabel,
				nsDM + "pick": c.pick, nsDM + "good": c.wantGoodOrNone,
				nsPS + "SidecarForExtension": "NEF",
			} {
				if got[key] != want {
					t.Errorf("%s = %q, muốn %q", key, got[key], want)
				}
			}
			for key := range got {
				if strings.HasPrefix(key, nsCRS) {
					t.Errorf("ghi %s dù chưa bật adjustments", key)
				}
			}
		})
	}
}

func TestAdjustments(t *testing.T) {
	p := photo("a", "DSC_1.NEF", true)
	p.Adjustments = adjust.Adjustments{Amount: 1, Exposure: -0.505, Contrast: 0.2, Highlights: -1,
		Shadows: 0.333, Saturation: -0.001, Temperature: 0.5, Tint: -0.25}
	on := Options{Adjustments: true}

	raw := parse(t, sidecar(p, on))
	for name, want := range map[string]string{
		"Exposure2012": "-0.51", "Contrast2012": "+20", "Highlights2012": "-100",
		"Shadows2012": "+33", "Saturation": "0", "ProcessVersion": "11.0", "HasSettings": "True",
	} {
		if raw[nsCRS+name] != want {
			t.Errorf("%s = %q, muốn %q", name, raw[nsCRS+name], want)
		}
	}
	// Không có giá trị as-shot thì mọi con số cân bằng trắng cho RAW đều là bịa.
	for _, name := range []string{"WhiteBalance", "Temperature", "Tint", "IncrementalTemperature", "IncrementalTint"} {
		if v, ok := raw[nsCRS+name]; ok {
			t.Errorf("RAW không được có %s, lại ghi %q", name, v)
		}
	}

	p.IsRaw, p.Filename = false, "DSC_1.JPG"
	jpeg := parse(t, sidecar(p, on))
	if jpeg[nsCRS+"IncrementalTemperature"] != "+50" || jpeg[nsCRS+"IncrementalTint"] != "-25" ||
		jpeg[nsCRS+"WhiteBalance"] != "Custom" {
		t.Errorf("cân bằng trắng của JPEG sai: %v", jpeg)
	}
	if _, ok := jpeg[nsCRS+"Temperature"]; ok {
		t.Error("JPEG không được có số Kelvin")
	}

	// RAW chỉ chỉnh cân bằng trắng thì không có gì ghi được: đừng ghi một bộ số 0 rồi
	// xoá mất cài đặt mặc định của người dùng trong Lightroom.
	p.IsRaw, p.Adjustments = true, adjust.Adjustments{Amount: 1, Temperature: 1}
	if s := sidecar(p, on); strings.Contains(s, "HasSettings") {
		t.Errorf("ghi crs dù không có gì để ghi:\n%s", s)
	}
}

func TestXMLEscaping(t *testing.T) {
	p := photo("a", `DSC_1.N"&'x`, true)
	got := parse(t, sidecar(p, Options{}))
	if got[nsPS+"SidecarForExtension"] != `N_&'X` {
		t.Errorf("extension = %q", got[nsPS+"SidecarForExtension"])
	}
}

func TestSidecarNames(t *testing.T) {
	z8 := func(id, name string, raw bool) Photo {
		p := photo(id, name, raw)
		p.Camera = "Z 8"
		return p
	}
	unedited := photo("u", "DSC_4.NEF", true)
	unedited.Edited = false

	cases := []struct {
		name   string
		photos []Photo
		want   []string
	}{
		{"bình thường", []Photo{photo("a", "DSC_4001.NEF", true), photo("b", "IMG.JPG", false)},
			[]string{"DSC_4001.xmp", "IMG.xmp"}},
		{"hai thân máy", []Photo{z8("a", "DSC_1.NEF", true), photo("b", "dsc_1.nef", true), z8("c", "DSC_1.NEF", true)},
			[]string{"trung-ten/Z 8/DSC_1.xmp", "trung-ten/khong-ro-may/dsc_1.xmp", "trung-ten/Z 8-2/DSC_1.xmp"}},
		{"trùng với ảnh chưa chỉnh", []Photo{unedited, z8("b", "DSC_4.NEF", true)},
			[]string{"", "trung-ten/Z 8/DSC_4.xmp"}},
		{"RAW kèm JPEG", []Photo{photo("a", "DSC_1.JPG", false), photo("b", "DSC_1.NEF", true)},
			[]string{"DSC_1.JPG.xmp", "DSC_1.xmp"}},
		{"đường dẫn", []Photo{photo("a", "../../etc/x.NEF", true), photo("b", `C:\dcim\y.NEF`, true), photo("c", "a/..", true)},
			[]string{"x.xmp", "y.xmp", "anh-c.xmp"}},
		{"ký tự cấm", []Photo{photo("a", "a:b\n?.NEF", true)}, []string{"a_b__.xmp"}},
		{"tên giả làm cặp RAW+JPEG", []Photo{photo("a", "X.JPG.NEF", true), photo("b", "X.JPG", false), photo("c", "X.NEF", true)},
			[]string{"X.JPG.xmp", "trung-ten/khong-ro-may/X.JPG.xmp", "X.xmp"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sidecarNames(c.photos); !slices.Equal(got, c.want) {
				t.Errorf("got  %q\nmuốn %q", got, c.want)
			}
		})
	}

	long := sidecarNames([]Photo{photo("a", strings.Repeat("ế", 5000)+".NEF", true)})[0]
	if len(long) > 255 || strings.ContainsRune(long, '\uFFFD') {
		t.Errorf("tên dài không được cắt đúng: %d byte", len(long))
	}
}

func TestManyDuplicatesStayUnique(t *testing.T) {
	photos := make([]Photo, 20000)
	for i := range photos {
		photos[i] = photo(fmt.Sprint(i), "DSC_1.NEF", true)
	}
	seen := map[string]bool{}
	for _, n := range sidecarNames(photos) {
		if seen[n] {
			t.Fatalf("lặp %s", n)
		}
		seen[n] = true
	}
}

func unzip(t *testing.T, data []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("ZIP hỏng: %v", err)
	}
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatal(err)
		}
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestCSV(t *testing.T) {
	evil := photo("a", "=HYPERLINK(\"http://x\";\"y\").NEF", true)
	evil.Camera = " @SUM(1)"
	evil.Rating, evil.Rejected, evil.HasPreset = 4, true, true
	evil.Adjustments.Exposure, evil.Adjustments.Temperature = -0.5, 0.3
	sneaky := photo("b", "a;=cmd().JPG", false)

	var buf bytes.Buffer
	if err := Write(&buf, []Photo{evil, sneaky}, Options{Adjustments: true}); err != nil {
		t.Fatal(err)
	}
	text := unzip(t, buf.Bytes())[CSVName]
	if !strings.HasPrefix(text, "\ufeff") {
		t.Error("thiếu BOM")
	}
	if !strings.Contains(text, `"a;=cmd().JPG"`) {
		t.Error("ô phải nằm trong ngoặc kép kể cả khi không có dấu phẩy")
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\ufeff"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("có %d dòng, muốn 3", len(rows))
	}
	row := map[string]string{}
	for i, h := range rows[0] {
		row[h] = rows[1][i]
	}
	for _, col := range []string{"ten_file", "may_anh"} {
		if !strings.HasPrefix(row[col], "'") {
			t.Errorf("%s = %q còn chạy được như công thức", col, row[col])
		}
	}
	// Số sao của ảnh bị loại chỉ còn sống ở đây.
	if row["sao"] != "4" || row["loai"] != "x" || row["phoi_sang_ev"] != "-0.5" || row["nhiet_do"] != "0.3" {
		t.Errorf("giá trị gốc sai: %v", row)
	}
	for _, want := range []string{"gần đúng", "Cân bằng trắng của RAW", "Preset"} {
		if !strings.Contains(row["ghi_chu"], want) {
			t.Errorf("ghi chú thiếu %q: %s", want, row["ghi_chu"])
		}
	}
}

// TestCollect đi qua nhiều trang: sửa ảnh sau khi chỉnh đẩy ảnh và chỉnh sửa của nó về
// hai trang khác nhau, theo thứ tự ngược.
func TestCollect(t *testing.T) {
	ctx := context.Background()
	n := 0
	st := memory.New(func() string { n++; return fmt.Sprintf("id-%05d", n) }, func() time.Time { return shotAt })
	sess, err := st.CreateSession(ctx, "u", "Buổi", "", shotAt)
	if err != nil {
		t.Fatal(err)
	}
	cam, err := st.RegisterCamera(ctx, "u", protocol.RegisterCameraRequest{Manufacturer: "Nikon", Model: "Z 8", Transport: "usb"})
	if err != nil {
		t.Fatal(err)
	}

	const total = 2*pageSize + 7
	var in []protocol.ImageInput
	for i := range total {
		in = append(in, protocol.ImageInput{ClientID: fmt.Sprint(i), Filename: fmt.Sprintf("DSC_%04d.NEF", i),
			IsRaw: true, CameraID: cam.ID, CapturedAt: shotAt.Add(time.Duration(i) * time.Second)})
	}
	res, err := st.BatchUpsertImages(ctx, sess.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	for i := range total - 1 {
		if _, err := st.PutEdit(ctx, res.IDs[fmt.Sprint(i)], protocol.PutEditRequest{Rating: i % 6}); err != nil {
			t.Fatal(err)
		}
	}
	in[1].Filename = "DOI_TEN.NEF"
	if _, err := st.BatchUpsertImages(ctx, sess.ID, in[1:2]); err != nil {
		t.Fatal(err)
	}
	if err := st.SoftDeleteImage(ctx, res.IDs["3"]); err != nil {
		t.Fatal(err)
	}

	photos, err := Collect(ctx, st, sess.ID, "u")
	if err != nil {
		t.Fatal(err)
	}
	if len(photos) != total-1 {
		t.Fatalf("có %d ảnh, muốn %d", len(photos), total-1)
	}
	if p := photos[1]; p.Filename != "DOI_TEN.NEF" || p.Rating != 1 || !p.Edited || p.Camera != "Z 8" {
		t.Errorf("ảnh đổi tên ghép sai: %+v", p)
	}
	if photos[len(photos)-1].Edited {
		t.Error("ảnh chưa chỉnh lại bị coi là đã chỉnh")
	}

	var buf bytes.Buffer
	if err := Write(&buf, photos, Options{}); err != nil {
		t.Fatal(err)
	}
	files := unzip(t, buf.Bytes())
	if len(files) != total-2+1 {
		t.Errorf("ZIP có %d file, muốn %d sidecar và một CSV", len(files), total-2)
	}
	if _, ok := files["DSC_0003.xmp"]; ok {
		t.Error("ảnh đã xoá vẫn có sidecar")
	}
	if got := parse(t, files["DSC_0005.xmp"]); got[nsXMP+"Rating"] != "5" {
		t.Errorf("Rating = %q", got[nsXMP+"Rating"])
	}
}

type stuck struct{ Source }

func (stuck) Changes(context.Context, string, int64, int) (protocol.ChangesResponse, error) {
	return protocol.ChangesResponse{HasMore: true}, nil
}
func (stuck) GetCamera(context.Context, string) (store.Camera, error) { return store.Camera{}, nil }

func TestCollectStopsWhenCursorIsStuck(t *testing.T) {
	if _, err := Collect(context.Background(), stuck{}, "s", "u"); err == nil {
		t.Error("con trỏ đứng yên phải là lỗi, không phải vòng lặp vô tận hay gói thiếu ảnh")
	}
}

// onePhoto trả đúng một ảnh trỏ tới máy ảnh cam.
type onePhoto struct{ cam store.Camera }

func (onePhoto) Changes(context.Context, string, int64, int) (protocol.ChangesResponse, error) {
	return protocol.ChangesResponse{Images: []protocol.ImageRecord{
		{ID: "a", Filename: "DSC_1.NEF", IsRaw: true, CameraID: "cam", CapturedAt: shotAt},
	}}, nil
}
func (s onePhoto) GetCamera(context.Context, string) (store.Camera, error) { return s.cam, nil }

func TestCollectOnlyNamesCameraOfOwner(t *testing.T) {
	src := onePhoto{store.Camera{ID: "cam", UserID: "nguoi-khac", Model: "Z 8"}}
	other, err := Collect(context.Background(), src, "s", "chu-buoi")
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 1 || other[0].Camera != "" {
		t.Errorf("lộ model máy của người khác: %+v", other)
	}
	own, err := Collect(context.Background(), src, "s", "nguoi-khac")
	if err != nil {
		t.Fatal(err)
	}
	if len(own) != 1 || own[0].Camera != "Z 8" {
		t.Errorf("máy của chính chủ: %+v", own)
	}
}
