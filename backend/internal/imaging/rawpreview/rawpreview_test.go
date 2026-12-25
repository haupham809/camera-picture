package rawpreview

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"testing"
)

var wide = Limits{MaxBytes: 80 << 20, MaxPixels: 64_000_000}

func jpegOf(t testing.TB, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withSOF đổi loại khung của JPEG: 0xC3 là JPEG lossless, thứ RAW dùng cho cảm biến.
func withSOF(j []byte, marker byte) []byte {
	out := bytes.Clone(j)
	out[bytes.Index(out, []byte{0xFF, 0xC0})+1] = marker
	return out
}

type order interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

type entry struct {
	tag, typ uint16
	vals     []uint32
}

func long(tag uint16, v ...uint32) entry  { return entry{tag, 4, v} }
func short(tag uint16, v ...uint32) entry { return entry{tag, 3, v} }

// tiffFile ghép một file TIFF; IFD và khối dữ liệu trỏ nhau bằng offset trả về.
type tiffFile struct {
	bo order
	b  []byte
}

func newTIFF(bo order) *tiffFile {
	b := []byte("II")
	if bo == order(binary.BigEndian) {
		b = []byte("MM")
	}
	return &tiffFile{bo, bo.AppendUint32(bo.AppendUint16(b, 42), 0)}
}

func (f *tiffFile) blob(data []byte) uint32 {
	at := len(f.b)
	f.b = append(f.b, data...)
	return uint32(at)
}

func (f *tiffFile) ifd(next uint32, entries ...entry) uint32 {
	var body []byte
	for _, e := range entries {
		var v []byte
		for _, x := range e.vals {
			if e.typ == 3 {
				v = f.bo.AppendUint16(v, uint16(x))
			} else {
				v = f.bo.AppendUint32(v, x)
			}
		}
		if len(v) > 4 {
			v = f.bo.AppendUint32(nil, f.blob(v))
		}
		body = f.bo.AppendUint16(body, e.tag)
		body = f.bo.AppendUint16(body, e.typ)
		body = f.bo.AppendUint32(body, uint32(len(e.vals)))
		body = append(body, append(v, 0, 0, 0, 0)[:4]...)
	}
	at := f.blob(f.bo.AppendUint16(nil, uint16(len(entries))))
	f.blob(body)
	f.blob(f.bo.AppendUint32(nil, next))
	return at
}

func (f *tiffFile) done(first uint32) []byte {
	f.bo.PutUint32(f.b[4:], first)
	return f.b
}

// nef: IFD0 giữ hướng ảnh, các JPEG và dữ liệu cảm biến nằm trong SubIFD.
func nef(bo order, small, full, sensor []byte) []byte {
	f := newTIFF(bo)
	f.blob(make([]byte, 100_000)) // đẩy ảnh sang trang đọc khác với header
	a := f.ifd(0, long(tagJPEGOffset, f.blob(small)), long(tagJPEGLength, uint32(len(small))))
	b := f.ifd(0, long(tagJPEGOffset, f.blob(full)), long(tagJPEGLength, uint32(len(full))))
	c := f.ifd(0, short(tagCompression, 7), short(tagPhotometric, photometricCFA),
		long(tagStripOffsets, f.blob(sensor)), long(tagStripByteCounts, uint32(len(sensor))))
	return f.done(f.ifd(0, short(tagOrientation, 6), long(tagSubIFDs, a, b, c)))
}

func bx(kind string, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(b)+8)), kind...), b...)
}

func u32(v ...uint32) (b []byte) {
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

func cr3Track(off, size uint32, table bool) []byte {
	stsz := u32(0, size, 1)
	if table {
		stsz = u32(0, 0, 1, size)
	}
	return bx("trak", bx("tkhd", u32(0)), bx("mdia", bx("minf", bx("stbl",
		bx("stsd", u32(0, 0)), bx("stsz", stsz), bx("co64", u32(0, 1, 0, off))))))
}

func cr3(prvw, full, sensor []byte) []byte {
	cmt := newTIFF(binary.LittleEndian)
	cmt1 := cmt.done(cmt.ifd(0, short(tagOrientation, 8)))
	build := func(base uint32) []byte {
		return bytes.Join([][]byte{
			bx("ftyp", []byte("crx \x00\x00\x00\x01crx isom")),
			bx("moov", bx("uuid", []byte(uuidCanon), bx("CNCV", []byte("x")), bx("CMT1", cmt1)),
				cr3Track(base, uint32(len(full)), false),
				cr3Track(base+uint32(len(full)), uint32(len(sensor)), true)),
			bx("uuid", []byte(uuidPreview), make([]byte, 8),
				bx("PRVW", u32(0, 0x00010000, 1, uint32(len(prvw))), prvw)),
		}, nil)
	}
	head := build(0)
	// mdat dùng kích thước 64 bit, như file thật.
	mdat := append(u32(1), "mdat"...)
	mdat = append(mdat, u32(0, uint32(16+len(full)+len(sensor)))...)
	return bytes.Join([][]byte{build(uint32(len(head) + 16)), mdat, full, sensor}, nil)
}

func raf(j []byte) []byte {
	b := append([]byte("FUJIFILMCCD-RAW "), make([]byte, 144)...)
	binary.BigEndian.PutUint32(b[84:], uint32(len(b)))
	binary.BigEndian.PutUint32(b[88:], uint32(len(j)))
	return append(b, j...)
}

func find(b []byte, lim Limits) (Preview, error) {
	return Find(bytes.NewReader(b), int64(len(b)), lim)
}

func TestFindLargest(t *testing.T) {
	small, full := jpegOf(t, 160, 120), jpegOf(t, 640, 424)
	sensor := withSOF(jpegOf(t, 900, 600), 0xC3)
	lossy := jpegOf(t, 800, 600) // giải mã được, nhưng là dữ liệu cảm biến

	cr2 := newTIFF(binary.LittleEndian)
	sensorIFD := cr2.ifd(0, short(tagCompression, 6), long(tagStripOffsets, cr2.blob(sensor)), long(tagStripByteCounts, uint32(len(sensor))))
	thumbIFD := cr2.ifd(sensorIFD, long(tagJPEGOffset, cr2.blob(small)), long(tagJPEGLength, uint32(len(small))))
	cr2File := cr2.done(cr2.ifd(thumbIFD, short(tagCompression, 6), short(tagOrientation, 3),
		long(tagStripOffsets, cr2.blob(full)), long(tagStripByteCounts, uint32(len(full)))))

	for name, c := range map[string]struct {
		file        []byte
		orientation int
	}{
		"NEF little-endian":   {nef(binary.LittleEndian, small, full, lossy), 6},
		"NEF big-endian":      {nef(binary.BigEndian, small, full, lossy), 6},
		"JPEG lớn đứng trước": {nef(binary.LittleEndian, full, small, sensor), 6},
		"CR2":                 {cr2File, 3},
		"CR3":                 {cr3(small, full, sensor), 8},
		"RAF":                 {raf(full), 0},
	} {
		p, err := find(c.file, wide)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if p.Width != 640 || p.Height != 424 || p.Orientation != c.orientation {
			t.Errorf("%s: %+v", name, p)
		}
		if got := c.file[p.Offset : p.Offset+p.Length]; !bytes.Equal(got, full) {
			t.Errorf("%s: vùng trả về không phải tấm JPEG", name)
		}
	}

	// Bản trong PRVW được dùng khi track JPEG không dùng được.
	if p, err := find(cr3(small, sensor, sensor), wide); err != nil || p.Width != 160 {
		t.Errorf("PRVW: %+v %v", p, err)
	}
	// Bản lớn vượt giới hạn thì lấy bản nhỏ hơn, không bỏ cả file.
	n := nef(binary.LittleEndian, small, full, lossy)
	for _, lim := range []Limits{{MaxBytes: 80 << 20, MaxPixels: 100_000}, {MaxBytes: int64(len(full)) - 1, MaxPixels: 1 << 30}} {
		if p, err := find(n, lim); err != nil || p.Width != 160 {
			t.Errorf("%+v: %+v %v", lim, p, err)
		}
	}
}

func TestFindRejects(t *testing.T) {
	small := jpegOf(t, 160, 120)
	le := binary.LittleEndian
	one := func(off, length uint32) []byte {
		f := newTIFF(le)
		f.blob(small)
		return f.done(f.ifd(0, long(tagJPEGOffset, off), long(tagJPEGLength, length)))
	}
	if _, err := find(one(8, uint32(len(small))), wide); err != nil {
		t.Fatalf("mẫu đối chứng phải đọc được: %v", err)
	}
	loop := newTIFF(le)
	at := uint32(len(loop.b))
	loop.ifd(at, long(tagSubIFDs, at))
	outside := newTIFF(le)
	outside.blob(make([]byte, 16))

	for name, c := range map[string]struct {
		file []byte
		want error
	}{
		"rỗng":                {nil, ErrUnsupported},
		"JPEG thường":         {small, ErrUnsupported},
		"HEIF":                {bx("ftyp", []byte("heic\x00\x00\x00\x00mif1heic")), ErrUnsupported},
		"offset ngoài file":   {one(0xFFFFFFF0, 100), ErrNoPreview},
		"dài quá cuối file":   {one(8, 0xFFFFFFFF), ErrNoPreview},
		"không trỏ vào JPEG":  {one(20, 100), ErrNoPreview},
		"IFD trỏ vòng":        {loop.done(at), ErrNoPreview},
		"IFD ngoài file":      {outside.done(0xFFFFFFFE), ErrNoPreview},
		"chỉ có cảm biến":     {nef(le, small[:40], small[:40], withSOF(small, 0xC3)), ErrNoPreview},
		"CR3 cụt giữa moov":   {cr3(small, small, small)[:60], ErrNoPreview},
		"RAF không có header": {[]byte("FUJIFILMCCD-RAW "), ErrNoPreview},
	} {
		if _, err := find(c.file, wide); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, muốn %v", name, err, c.want)
		}
	}
}

type meter struct {
	io.ReaderAt
	calls, bytes int
	err          error
}

func (m *meter) ReadAt(p []byte, off int64) (int, error) {
	if m.err != nil {
		return 0, m.err
	}
	m.calls++
	m.bytes += len(p)
	return m.ReaderAt.ReadAt(p, off)
}

func TestReadsAreBounded(t *testing.T) {
	// Mỗi IFD nằm ở một trang riêng và trỏ tới một ứng viên ở trang riêng khác.
	le := binary.LittleEndian
	f := newTIFF(le)
	j := jpegOf(t, 16, 16)
	next := uint32(0)
	for range 300 {
		f.blob(make([]byte, pageSize))
		at := f.blob(j)
		f.blob(make([]byte, pageSize))
		next = f.ifd(next, long(tagJPEGOffset, at), long(tagJPEGLength, uint32(len(j))))
	}
	m := &meter{ReaderAt: bytes.NewReader(f.done(next))}
	if p, err := Find(m, int64(len(f.b)), wide); err != nil || p.Width != 16 {
		t.Errorf("hết ngân sách đọc thì vẫn trả thứ đã tìm được: %+v %v", p, err)
	}
	if m.calls > maxPages {
		t.Errorf("đọc %d lần", m.calls)
	}

	// File bình thường: không kéo cả tấm ảnh về chỉ để tìm nó.
	full := append(jpegOf(t, 640, 424), make([]byte, 5<<20)...)
	file := nef(le, j, full, j)
	m = &meter{ReaderAt: bytes.NewReader(file)}
	if _, err := Find(m, int64(len(file)), wide); err != nil {
		t.Fatal(err)
	}
	if m.bytes > 6*pageSize {
		t.Errorf("đọc %d byte trong file %d byte", m.bytes, len(file))
	}
}

func TestReadErrorIsNotNoPreview(t *testing.T) {
	down := errors.New("mất kết nối")
	_, err := Find(&meter{err: down}, 1<<20, wide)
	if !errors.Is(err, down) || errors.Is(err, ErrNoPreview) || errors.Is(err, ErrUnsupported) {
		t.Errorf("lỗi đọc phải giữ nguyên để còn thử lại: %v", err)
	}
	// Kích thước khai lớn hơn file thật cũng là lỗi đọc.
	b := nef(binary.LittleEndian, nil, nil, nil)
	if _, err := Find(bytes.NewReader(b[:50_000]), int64(len(b)), wide); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("file ngắn hơn đã khai: %v", err)
	}
}

func FuzzFind(f *testing.F) {
	a, b := jpegOf(f, 16, 16), jpegOf(f, 48, 32)
	small := newTIFF(binary.BigEndian)
	sub := small.ifd(0, long(tagJPEGOffset, small.blob(a)), long(tagJPEGLength, uint32(len(a))))
	f.Add(small.done(small.ifd(0, short(tagOrientation, 6), long(tagSubIFDs, sub, sub))))
	f.Add(cr3(a, b, a))
	f.Add(raf(a))
	f.Add([]byte("II*\x00\x08\x00\x00\x00\xff\xff"))
	f.Fuzz(func(t *testing.T, data []byte) {
		m := &meter{ReaderAt: bytes.NewReader(data)}
		p, err := Find(m, int64(len(data)), wide)
		if m.calls > maxPages {
			t.Fatalf("đọc %d lần", m.calls)
		}
		if err != nil {
			if !errors.Is(err, ErrNoPreview) && !errors.Is(err, ErrUnsupported) {
				t.Fatalf("file trong bộ nhớ không thể có lỗi đọc: %v", err)
			}
			return
		}
		if p.Offset <= 0 || p.Length <= 0 || p.Offset+p.Length > int64(len(data)) {
			t.Fatalf("vùng ngoài file: %+v", p)
		}
		if p.Pixels() <= 0 || p.Pixels() > wide.MaxPixels || p.Orientation < 0 || p.Orientation > 8 {
			t.Fatalf("%+v", p)
		}
		if !bytes.HasPrefix(data[p.Offset:], []byte("\xff\xd8\xff")) {
			t.Fatal("không phải JPEG")
		}
	})
}
