package gallery

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

func testOrderSettings() OrderSettings {
	return OrderSettings{
		Enabled:         true,
		Sizes:           []PrintSize{{Key: "10x15", Label: "10×15 cm", WidthMM: 100, HeightMM: 150, Price: 15000}},
		DigitalPrice:    50000,
		BankBIN:         "970436",
		BankAccount:     "0123456789",
		BankAccountName: "Nguyễn Văn Anh",
		Message:         "Ghi mã đơn khi chuyển khoản.",
		UpdatedAt:       t0,
	}
}

func TestValidateOrderSettings(t *testing.T) {
	if _, err := ValidateOrderSettings(testOrderSettings()); err != nil {
		t.Fatalf("cấu hình hợp lệ bị từ chối: %v", err)
	}
	// Tắt thì cho phép trống; bật thì cần đủ bảng giá + ngân hàng.
	if _, err := ValidateOrderSettings(OrderSettings{}); err != nil {
		t.Errorf("cấu hình trống khi tắt phải hợp lệ: %v", err)
	}
	bad := []OrderSettings{
		{Enabled: true},
		{Enabled: true, Sizes: testOrderSettings().Sizes},
		{Enabled: true, BankBIN: "970436", BankAccount: "0123456789", BankAccountName: "A"},
	}
	for i, b := range bad {
		if _, err := ValidateOrderSettings(b); !errors.Is(err, ErrInvalid) {
			t.Errorf("trường hợp thiếu %d: muốn ErrInvalid, nhận %v", i, err)
		}
	}
	cases := []func(*OrderSettings){
		func(s *OrderSettings) { s.Sizes[0].Price = 0 },
		func(s *OrderSettings) { s.Sizes[0].Price = -5 },
		func(s *OrderSettings) { s.Sizes[0].WidthMM = 1 },
		func(s *OrderSettings) { s.Sizes[0].Key = "10x15 cm" },
		func(s *OrderSettings) { s.Sizes = append(s.Sizes, s.Sizes[0]) },
		func(s *OrderSettings) { s.Sizes[0].Label = "" },
		func(s *OrderSettings) { s.BankBIN = "12345" },
		func(s *OrderSettings) { s.BankBIN = "abcdef" },
		func(s *OrderSettings) { s.BankAccount = "12ab" },
		func(s *OrderSettings) { s.BankAccountName = "" },
		func(s *OrderSettings) { s.DigitalPrice = -1 },
		func(s *OrderSettings) {
			s.Sizes = make([]PrintSize, maxOrderSizes+1)
			for i := range s.Sizes {
				s.Sizes[i] = PrintSize{Key: fmt.Sprintf("s%d", i), Label: "x", WidthMM: 100, HeightMM: 150, Price: 1}
			}
		},
	}
	for i, mut := range cases {
		st := testOrderSettings()
		mut(&st)
		if _, err := ValidateOrderSettings(st); !errors.Is(err, ErrInvalid) {
			t.Errorf("trường hợp sai %d: muốn ErrInvalid, nhận %v", i, err)
		}
	}
	// Cỡ in nhãn được chuẩn hoá, key hạ chữ thường.
	st := testOrderSettings()
	st.Sizes[0].Key = " 10X15 "
	st.BankBIN = " 970436 "
	got, err := ValidateOrderSettings(st)
	if err != nil || got.Sizes[0].Key != "10x15" || got.BankBIN != "970436" {
		t.Errorf("chuẩn hoá sai: %+v, %v", got, err)
	}
}

func TestCleanCustomer(t *testing.T) {
	if _, err := cleanCustomer(CustomerInput{Name: "Lan", Phone: "090 123 4567"}); err != nil {
		t.Errorf("SĐT hợp lệ bị từ chối: %v", err)
	}
	c, err := cleanCustomer(CustomerInput{Name: "  Lan  ", Email: " LAN@Example.COM ", Note: " giao chiều "})
	if err != nil || c.Name != "Lan" || c.Email != "lan@example.com" || c.Note != "giao chiều" {
		t.Errorf("chuẩn hoá khách sai: %+v %v", c, err)
	}
	for _, in := range []CustomerInput{
		{Name: "", Phone: "0901234567"},
		{Name: "Lan"},
		{Name: "Lan", Phone: "123"},
		{Name: "Lan", Phone: "090abc1234"},
		{Name: "Lan", Email: "khong-phai-email"},
		{Name: "Lan", Email: "a@b"},
	} {
		if _, err := cleanCustomer(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("khách %+v: muốn ErrInvalid, nhận %v", in, err)
		}
	}
}

func TestPriceOrderServerSide(t *testing.T) {
	st := testOrderSettings()
	st.Sizes = append(st.Sizes, PrintSize{Key: "13x18", Label: "13×18 cm", WidthMM: 130, HeightMM: 180, Price: 25000})
	photos := map[string]Photo{
		"img1": {ID: "img1", Filename: "DSC_0001.NEF"},
		"img2": {ID: "img2", Filename: "DSC_0002.NEF"},
	}
	lookup := func(id string) (Photo, error) {
		if p, ok := photos[id]; ok {
			return p, nil
		}
		return Photo{}, ErrNotFound
	}
	q, err := priceOrder(st, []OrderItemRequest{
		{ImageID: "img1", Kind: OrderKindPrint, SizeKey: "10x15", Quantity: 2},
		{ImageID: "img2", Kind: OrderKindPrint, SizeKey: "13x18", Quantity: 1},
		{ImageID: "img1", Kind: OrderKindDigital, Quantity: 1},
	}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	// 2×15000 + 1×25000 + 50000 = 105000; giá lấy từ bảng studio, không từ client.
	if q.Total != 105000 || len(q.Items) != 3 || q.Currency != CurrencyVND {
		t.Errorf("tổng/tính tiền sai: %+v", q)
	}
	if q.Items[0].Filename != "DSC_0001.NEF" || q.Items[0].UnitPrice != 15000 || q.Items[0].LineTotal != 30000 ||
		q.Items[0].WidthMM != 100 || q.Items[0].SizeLabel != "10×15 cm" {
		t.Errorf("dòng đơn đầu sai: %+v", q.Items[0])
	}
	if q.Items[2].UnitPrice != 50000 || q.Items[2].SizeKey != "" {
		t.Errorf("bản số sai: %+v", q.Items[2])
	}

	bad := [][]OrderItemRequest{
		{},
		{{ImageID: "khong-co", Kind: OrderKindPrint, SizeKey: "10x15", Quantity: 1}},
		{{ImageID: "img1", Kind: OrderKindPrint, SizeKey: "99x99", Quantity: 1}},
		{{ImageID: "img1", Kind: OrderKindPrint, SizeKey: "10x15", Quantity: 0}},
		{{ImageID: "img1", Kind: OrderKindPrint, SizeKey: "10x15", Quantity: maxOrderQuantity + 1}},
		{{ImageID: "img1", Kind: OrderKindDigital, Quantity: 2}},
		{{ImageID: "img1", Kind: OrderKindDigital, SizeKey: "10x15", Quantity: 1}},
		{{ImageID: "img1", Kind: "khac", Quantity: 1}},
		{{ImageID: "img1", Kind: OrderKindPrint, SizeKey: "10x15", Quantity: 1}, {ImageID: "img1", Kind: OrderKindPrint, SizeKey: "10x15", Quantity: 1}},
	}
	for i, items := range bad {
		if _, err := priceOrder(st, items, lookup); !errors.Is(err, ErrInvalid) {
			t.Errorf("yêu cầu sai %d: muốn ErrInvalid, nhận %v", i, err)
		}
	}
	// Tắt cấu hình thì không bán được.
	off := st
	off.Enabled = false
	if _, err := priceOrder(off, []OrderItemRequest{{ImageID: "img1", Kind: OrderKindDigital, Quantity: 1}}, lookup); !errors.Is(err, ErrOrdersClosed) {
		t.Errorf("đang tắt: muốn ErrOrdersClosed, nhận %v", err)
	}
	// Không bán bản số khi giá 0.
	noDigital := st
	noDigital.DigitalPrice = 0
	if _, err := priceOrder(noDigital, []OrderItemRequest{{ImageID: "img1", Kind: OrderKindDigital, Quantity: 1}}, lookup); !errors.Is(err, ErrInvalid) {
		t.Errorf("không có giá bản số: muốn ErrInvalid, nhận %v", err)
	}
}

func TestCRC16CCITT(t *testing.T) {
	if got := CRC16CCITT([]byte("123456789")); got != 0x29B1 {
		t.Fatalf("CRC16-CCITT('123456789') = %04X, muốn 29B1", got)
	}
	if got := CRC16CCITT(nil); got != 0xFFFF {
		t.Errorf("CRC rỗng = %04X, muốn FFFF", got)
	}
}

// parseTLV tách trường EMVCo thành map id→giá trị; trả lỗi nếu độ dài không khớp.
func parseTLV(t *testing.T, s string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for len(s) > 0 {
		if len(s) < 4 {
			t.Fatalf("TLV cụt: %q", s)
		}
		id := s[:2]
		var n int
		if _, err := fmt.Sscanf(s[2:4], "%02d", &n); err != nil {
			t.Fatalf("độ dài TLV sai: %q", s)
		}
		if len(s) < 4+n {
			t.Fatalf("TLV %s dài %d nhưng thiếu dữ liệu: %q", id, n, s)
		}
		out[id] = s[4 : 4+n]
		s = s[4+n:]
	}
	return out
}

func TestVietQRPayload(t *testing.T) {
	st := testOrderSettings()
	payload, err := VietQRPayload(st, 123000, "DH-AB12CD34")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(payload, "000201") || !strings.Contains(payload, "6304") {
		t.Fatalf("payload thiếu đầu/CRC: %q", payload)
	}
	body, crc := payload[:len(payload)-4], payload[len(payload)-4:]
	if want := fmt.Sprintf("%04X", CRC16CCITT([]byte(body))); crc != want {
		t.Errorf("CRC trong payload %s khác tính lại %s", crc, want)
	}
	top := parseTLV(t, payload[:len(payload)-8])
	want := map[string]string{"00": "01", "01": "12", "53": "704", "54": "123000", "58": "VN", "59": "NGUYEN VAN ANH"}
	for id, v := range want {
		if top[id] != v {
			t.Errorf("trường %s = %q, muốn %q", id, top[id], v)
		}
	}
	merchant := parseTLV(t, top["38"])
	if merchant["00"] != "A000000727" || merchant["02"] != "QRIBFTTA" {
		t.Errorf("merchant account sai: %+v", merchant)
	}
	ben := parseTLV(t, merchant["01"])
	if ben["00"] != "970436" || ben["01"] != "0123456789" {
		t.Errorf("người nhận sai: %+v", ben)
	}
	add := parseTLV(t, top["62"])
	if add["05"] != "DH-AB12CD34" {
		t.Errorf("nội dung chuyển khoản = %q, muốn mã đơn", add["05"])
	}
	// Số tiền khác và tên không dấu/tiếng Việt khác vẫn ra ASCII hoa ≤ 25 ký tự.
	st.BankAccountName = "Đặng Thị Bích-Hoà (Studio Ảnh)"
	p2, err := VietQRPayload(st, 5000, "DH-ZZZZ9999")
	if err != nil {
		t.Fatal(err)
	}
	if top2 := parseTLV(t, p2[:len(p2)-8]); len(top2["59"]) > 25 || strings.ContainsAny(top2["59"], "Đđ") || top2["54"] != "5000" {
		t.Errorf("tên merchant %q hoặc số tiền sai", top2["59"])
	}
	for _, bad := range []struct {
		s     OrderSettings
		amt   int64
		ctent string
	}{
		{OrderSettings{Enabled: true}, 1000, "DH-AAAAAAAA"},
		{testOrderSettings(), 0, "DH-AAAAAAAA"},
		{testOrderSettings(), -1, "DH-AAAAAAAA"},
		{testOrderSettings(), 1000, ""},
		{testOrderSettings(), 1000, strings.Repeat("x", 60)},
	} {
		if _, err := VietQRPayload(bad.s, bad.amt, bad.ctent); !errors.Is(err, ErrInvalid) {
			t.Errorf("VietQR với %+v/%d/%q: muốn ErrInvalid, nhận %v", bad.s, bad.amt, bad.ctent, err)
		}
	}
}

func TestQRCodeBasic(t *testing.T) {
	code, err := qrEncode("HELLO")
	if err != nil {
		t.Fatal(err)
	}
	if code.Version != 1 || code.Size != 21 || code.Mask < 0 || code.Mask > 7 {
		t.Fatalf("QR 'HELLO' sai: v%d size %d mask %d", code.Version, code.Size, code.Mask)
	}
	// Ba mẫu định vị ở ba góc phải là ô đen ở tâm và viền 7×7.
	for _, c := range [][2]int{{0, 0}, {0, 14}, {14, 0}} {
		if !code.Modules[c[0]][c[1]] || !code.Modules[c[0]+3][c[1]+3] {
			t.Errorf("mẫu định vị tại %v không đúng", c)
		}
	}
	again, _ := qrEncode("HELLO")
	if again.Mask != code.Mask || fmt.Sprint(again.Modules) != fmt.Sprint(code.Modules) {
		t.Error("QR không tất định")
	}
	// Payload VietQR thật (~150 byte) vẫn vừa.
	st := testOrderSettings()
	payload, _ := VietQRPayload(st, 123000, "DH-AB12CD34")
	big, err := qrEncode(payload)
	if err != nil {
		t.Fatalf("QR cho VietQR lỗi: %v", err)
	}
	if big.Size != big.Version*4+17 || big.Version < 5 || len(big.Modules) != big.Size {
		t.Errorf("QR VietQR kích thước lạ: %+v", big.Version)
	}
	if _, err := qrEncode(strings.Repeat("x", 3000)); err == nil {
		t.Error("nội dung quá dài phải trả lỗi")
	}
	snap, err := encodeVietQRSnapshot(payload)
	if err != nil || snap.Size != big.Size || len(snap.Rows) != snap.Size || len(snap.Rows[0]) != snap.Size {
		t.Errorf("snapshot QR sai: %v %d", err, snap.Size)
	}
}

func TestUnsignedOrderState(t *testing.T) {
	if canTransition(OrderDelivered, OrderCancelled) || canTransition(OrderCancelled, OrderPending) || canTransition(OrderPending, OrderDelivered) {
		t.Error("bảng chuyển trạng thái cho phép bước không hợp lệ")
	}
	for _, s := range []OrderStatus{OrderPending, OrderConfirmed, OrderPreparing, OrderDelivered, OrderCancelled} {
		if _, ok := validOrderStatus(string(s)); !ok {
			t.Errorf("trạng thái %q không hợp lệ", s)
		}
	}
	if _, ok := validOrderStatus("shipped"); ok {
		t.Error("trạng thái lạ được chấp nhận")
	}
	if orderCodeRe.MatchString("DH-abc12345") || !orderCodeRe.MatchString("DH-ABCD2345") {
		t.Error("regex mã đơn sai")
	}
}

func TestRepoPhotoOrders(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		sess := f.session(t, u)
		if _, err := r.OrderSettings(ctx, u); !errors.Is(err, ErrNotFound) {
			t.Fatalf("chưa đặt cấu hình: muốn ErrNotFound, nhận %v", err)
		}
		st := testOrderSettings()
		if err := r.PutOrderSettings(ctx, u, st); err != nil {
			t.Fatal(err)
		}
		if err := r.PutOrderSettings(ctx, u, st); err != nil {
			t.Fatalf("ghi đè cấu hình lỗi: %v", err)
		}
		got, err := r.OrderSettings(ctx, u)
		if err != nil || !got.Enabled || len(got.Sizes) != 1 || got.Sizes[0].Price != 15000 || got.DigitalPrice != 50000 ||
			got.BankBIN != "970436" || got.BankAccount != "0123456789" || got.BankAccountName != "Nguyễn Văn Anh" {
			t.Errorf("đọc lại cấu hình sai: %+v %v", got, err)
		}
		other := f.user(t)
		if _, err := r.OrderSettings(ctx, other); !errors.Is(err, ErrNotFound) {
			t.Error("người khác thấy cấu hình của studio khác")
		}

		sh := newShare(u, sess)
		sh.Orders = true
		mustCreate(t, r, sh)
		photoID := f.photo(t, sess, photoSpec{})
		mk := func(idem, code string) PhotoOrder {
			return PhotoOrder{
				ID: ids.New(), Code: code, IdempotencyKey: idem,
				CustomerName: "Cô dâu Lan", CustomerPhone: "0900000001", CustomerEmail: "lan@example.test",
				CustomerNote: "Giao trước lễ",
				Items: []PhotoOrderItem{{
					ID: ids.New(), ImageID: photoID, Filename: "DSC_0001.NEF", Kind: OrderKindPrint,
					SizeKey: "10x15", SizeLabel: "10×15 cm", WidthMM: 100, HeightMM: 150,
					Quantity: 2, UnitPrice: 15000, LineTotal: 30000,
				}},
				Total: 30000, Status: OrderPending,
				History:   []OrderHistoryEntry{{Status: OrderPending, At: t0}},
				CreatedAt: t0, UpdatedAt: t0,
			}
		}
		o1 := mk("key-11111111", "DH-AAAA1111")
		replayed, err := r.CreatePhotoOrder(ctx, sh, &o1, 100)
		if err != nil || replayed {
			t.Fatalf("tạo đơn: replayed=%v err=%v", replayed, err)
		}
		if o1.ShareID != sh.ID || o1.OwnerID != u || o1.SessionID != sess {
			t.Errorf("đơn thiếu chủ/link/buổi: %+v", o1)
		}
		// Cùng khoá idempotency: trả lại đơn cũ, không tạo đơn thứ hai.
		dup := mk("key-11111111", "DH-BBBB2222")
		replayed, err = r.CreatePhotoOrder(ctx, sh, &dup, 100)
		if err != nil || !replayed || dup.ID != o1.ID || dup.Code != "DH-AAAA1111" || len(dup.Items) != 1 {
			t.Errorf("gửi lại phải trả đơn cũ: replayed=%v err=%v id=%s code=%s", replayed, err, dup.ID, dup.Code)
		}
		list, err := r.PhotoOrdersOfShare(ctx, u, sh.ID)
		if err != nil || len(list) != 1 || len(list[0].Items) != 1 || list[0].Items[0].LineTotal != 30000 {
			t.Fatalf("danh sách đơn theo link sai: %+v %v", list, err)
		}
		sl, err := r.PhotoOrdersOfSession(ctx, u, sess)
		if err != nil || len(sl) != 1 || sl[0].ID != o1.ID {
			t.Errorf("danh sách đơn theo buổi sai: %+v %v", sl, err)
		}
		if _, err := r.PhotoOrdersOfShare(ctx, other, sh.ID); !errors.Is(err, ErrNotFound) {
			t.Error("người ngoài đọc được đơn của link")
		}
		if _, err := r.PhotoOrdersOfSession(ctx, other, sess); !errors.Is(err, ErrNotFound) {
			t.Error("người ngoài đọc được đơn của buổi")
		}
		if _, err := r.PhotoOrder(ctx, other, sh.ID, o1.ID); !errors.Is(err, ErrNotFound) {
			t.Error("người ngoài đọc được chi tiết đơn")
		}
		if _, err := r.SetPhotoOrderStatus(ctx, other, sh.ID, o1.ID, OrderConfirmed, t0); !errors.Is(err, ErrNotFound) {
			t.Error("người ngoài đổi được trạng thái đơn")
		}
		byCode, err := r.PhotoOrderByCode(ctx, sh, o1.Code)
		if err != nil || byCode.ID != o1.ID || len(byCode.Items) != 1 {
			t.Errorf("khách tra mã đơn sai: %+v %v", byCode, err)
		}
		if _, err := r.PhotoOrderByCode(ctx, sh, "DH-ZZZZ9999"); !errors.Is(err, ErrNotFound) {
			t.Error("mã đơn sai không trả ErrNotFound")
		}
		if _, err := r.PhotoOrderByCode(ctx, sh, "rac"); !errors.Is(err, ErrNotFound) {
			t.Error("mã đơn rác không trả ErrNotFound")
		}

		// Chuyển trạng thái: chỉ bước hợp lệ, cùng trạng thái là idempotent.
		if _, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o1.ID, OrderDelivered, t0.Add(time.Minute)); !errors.Is(err, ErrOrderState) {
			t.Errorf("pending→delivered phải bị chặn: %v", err)
		}
		t1 := t0.Add(2 * time.Minute)
		o2, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o1.ID, OrderConfirmed, t1)
		if err != nil || o2.Status != OrderConfirmed || len(o2.History) != 2 || !o2.History[1].At.Equal(t1) {
			t.Fatalf("pending→confirmed sai: %+v %v", o2, err)
		}
		t2 := t0.Add(3 * time.Minute)
		o3, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o1.ID, OrderConfirmed, t2)
		if err != nil || o3.Status != OrderConfirmed || len(o3.History) != 2 || !o3.UpdatedAt.Equal(t1) {
			t.Errorf("confirmed lặp lại phải idempotent: %+v %v", o3, err)
		}
		t3 := t0.Add(4 * time.Minute)
		if o4, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o1.ID, OrderPreparing, t3); err != nil || o4.Status != OrderPreparing || len(o4.History) != 3 {
			t.Errorf("confirmed→preparing sai: %+v %v", o4, err)
		}
		if o5, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o1.ID, OrderDelivered, t3.Add(time.Minute)); err != nil || o5.Status != OrderDelivered {
			t.Errorf("preparing→delivered sai: %+v %v", o5, err)
		}
		if _, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o1.ID, OrderCancelled, t3.Add(2*time.Minute)); !errors.Is(err, ErrOrderState) {
			t.Error("đơn đã giao vẫn huỷ được")
		}
		// Xác nhận nhận tiền thủ công: idempotent, giữ thời điểm đầu.
		t4 := t3.Add(3 * time.Minute)
		p1, err := r.SetPhotoOrderPaid(ctx, u, sh.ID, o1.ID, true, t4)
		if err != nil || !p1.Paid || p1.PaidAt == nil || !p1.PaidAt.Equal(t4) {
			t.Fatalf("đánh dấu đã nhận tiền sai: %+v %v", p1, err)
		}
		p2, err := r.SetPhotoOrderPaid(ctx, u, sh.ID, o1.ID, true, t4.Add(time.Minute))
		if err != nil || !p2.Paid || p2.PaidAt == nil || !p2.PaidAt.Equal(t4) {
			t.Errorf("đánh dấu lần hai phải giữ thời điểm đầu: %+v %v", p2, err)
		}
		p3, err := r.SetPhotoOrderPaid(ctx, u, sh.ID, o1.ID, false, t4.Add(2*time.Minute))
		if err != nil || p3.Paid || p3.PaidAt != nil {
			t.Errorf("bỏ đánh dấu nhận tiền sai: %+v %v", p3, err)
		}
		if _, err := r.SetPhotoOrderPaid(ctx, other, sh.ID, o1.ID, true, t4); !errors.Is(err, ErrNotFound) {
			t.Error("người ngoài đánh dấu nhận tiền được")
		}

		// Link không bật cờ đặt ảnh: không tạo được đơn.
		sh2 := newShare(u, sess)
		mustCreate(t, r, sh2)
		o2x := mk("key-22222222", "DH-CCCC3333")
		if _, err := r.CreatePhotoOrder(ctx, sh2, &o2x, 100); !errors.Is(err, ErrNotFound) {
			t.Errorf("link không bật đặt ảnh vẫn tạo đơn: %v", err)
		}
		// Trần số đơn mỗi link.
		o3x := mk("key-33333333", "DH-DDDD4444")
		if _, err := r.CreatePhotoOrder(ctx, sh, &o3x, 1); !errors.Is(err, ErrLimit) {
			t.Errorf("vượt trần đơn: muốn ErrLimit, nhận %v", err)
		}
		// Huỷ đơn đang chờ được, huỷ lần hai idempotent.
		o3x.Items[0].ID = ids.New()
		o3x.ID = ids.New()
		o3x.CreatedAt = t0.Add(time.Minute)
		if _, err := r.CreatePhotoOrder(ctx, sh, &o3x, 100); err != nil {
			t.Fatalf("tạo đơn thứ hai: %v", err)
		}
		c1, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o3x.ID, OrderCancelled, t4)
		if err != nil || c1.Status != OrderCancelled {
			t.Fatalf("huỷ đơn sai: %+v %v", c1, err)
		}
		c2, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o3x.ID, OrderCancelled, t4.Add(time.Minute))
		if err != nil || len(c2.History) != 2 {
			t.Errorf("huỷ lần hai phải idempotent: %+v %v", c2, err)
		}
		if _, err := r.SetPhotoOrderStatus(ctx, u, sh.ID, o3x.ID, OrderConfirmed, t4); !errors.Is(err, ErrOrderState) {
			t.Error("đơn đã huỷ vẫn xác nhận được")
		}
		// Danh sách mới nhất trước.
		list2, err := r.PhotoOrdersOfShare(ctx, u, sh.ID)
		if err != nil || len(list2) != 2 || list2[0].ID != o3x.ID || list2[1].ID != o1.ID {
			t.Errorf("thứ tự danh sách đơn sai: %+v %v", list2, err)
		}
	})
}

const testOrderSettingsBody = `{
  "enabled": true,
  "sizes": [
    {"key":"10x15","label":"10×15 cm","widthMm":100,"heightMm":150,"price":15000},
    {"key":"13x18","label":"13×18 cm","widthMm":130,"heightMm":180,"price":25000}
  ],
  "digitalPrice": 50000,
  "bankBin": "970436",
  "bankAccount": "0123456789",
  "bankAccountName": "NGUYEN VAN AN",
  "message": "Ghi mã đơn khi chuyển khoản"
}`

func TestPhotoOrdersHTTP(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		owner := e.as(e.owner)
		guest := e.guest()
		p1 := f.photo(t, e.sess, photoSpec{name: "DSC_0001.NEF"})
		p2 := f.photo(t, e.sess, photoSpec{name: "DSC_0002.NEF"})
		hidden := f.photo(t, e.sess, photoSpec{name: "DSC_0003.NEF", rejected: true})
		e.printFn = func(req PrintRequest) ([]byte, error) {
			return jpegOf(fmt.Sprintf("in %s %dx%d", req.ImageID, req.WidthMM, req.HeightMM)), nil
		}

		// Chưa cấu hình bán hàng: không tạo được link bật đặt ảnh; đọc cấu hình trả mặc định.
		e.as(e.owner).want(400, "POST", "/v1/sessions/"+e.sess+"/shares", `{"orders":true}`)
		var def map[string]any
		owner.want(200, "GET", "/v1/me/photo-orders", "").into(t, &def)
		if def["enabled"] != false || len(def["sizes"].([]any)) != 0 {
			t.Errorf("mặc định cấu hình sai: %v", def)
		}
		// Link không bật cờ: /info không có orders, route đơn trả 404.
		plain := e.share("")
		info0 := guest.want(200, "GET", "/g/"+plain.Token+"/info", "")
		if strings.Contains(info0.body, `"orders"`) {
			t.Error("link không bật đặt ảnh vẫn lộ cấu hình bán")
		}
		guest.want(404, "POST", "/g/"+plain.Token+"/orders/quote", `{"items":[]}`)
		guest.want(404, "POST", "/g/"+plain.Token+"/orders", `{}`)

		// Validate chặt cấu hình studio.
		for _, bad := range []string{
			`{"enabled":true,"sizes":[],"digitalPrice":0,"bankBin":"970436","bankAccount":"0123456789","bankAccountName":"A"}`,
			`{"enabled":true,"sizes":[{"key":"10x15","label":"10×15","widthMm":100,"heightMm":150,"price":0}],"bankBin":"970436","bankAccount":"0123456789","bankAccountName":"A"}`,
			`{"enabled":true,"sizes":[{"key":"10x15","label":"10×15","widthMm":100,"heightMm":150,"price":15000}],"bankBin":"12","bankAccount":"0123456789","bankAccountName":"A"}`,
			`{"enabled":true,"sizes":[{"key":"10x15","label":"10×15","widthMm":100,"heightMm":150,"price":15000}],"bankBin":"970436","bankAccount":"0123456789","bankAccountName":"A","extra":1}`,
		} {
			r := owner.do("PUT", "/v1/me/photo-orders", bad)
			if r.status != 400 || r.code(t) != "invalid_input" {
				t.Errorf("cấu hình xấu %s: %d %s", bad, r.status, r.body)
			}
		}
		var saved map[string]any
		owner.want(200, "PUT", "/v1/me/photo-orders", testOrderSettingsBody).into(t, &saved)
		if saved["enabled"] != true || saved["bankBin"] != "970436" || saved["updatedAt"] == nil {
			t.Errorf("lưu cấu hình trả sai: %v", saved)
		}
		var sh createResponse
		owner.want(201, "POST", "/v1/sessions/"+e.sess+"/shares", `{"title":"Đặt ảnh","orders":true,"showFilenames":true}`).into(t, &sh)
		var listed struct {
			Shares []sharePayload `json:"shares"`
		}
		owner.want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "").into(t, &listed)
		foundOrders := false
		for _, x := range listed.Shares {
			if x.ID == sh.ID {
				foundOrders = x.Orders && x.ShowFilenames
			} else if x.Orders {
				t.Errorf("link không bật đặt ảnh lại có cờ orders: %+v", x)
			}
		}
		if !foundOrders {
			t.Errorf("danh sách link không hiện cờ orders: %+v", listed.Shares)
		}
		base := "/g/" + sh.Token

		var info struct {
			Orders *guestOrderConfig `json:"orders"`
		}
		guest.want(200, "GET", base+"/info", "").into(t, &info)
		if info.Orders == nil || len(info.Orders.Sizes) != 2 || info.Orders.DigitalPrice != 50000 ||
			info.Orders.Bank.BIN != "970436" || info.Orders.Bank.Account != "0123456789" ||
			info.Orders.Message != "Ghi mã đơn khi chuyển khoản" || info.Orders.Currency != "VND" {
			t.Fatalf("/info thiếu cấu hình bán: %s", guest.do("GET", base+"/info", "").body)
		}

		// Tạm tính do server tính; client gửi kèm giá/tổng bị từ chối vì không có trường đó.
		quoteBody := fmt.Sprintf(`{"items":[
			{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":2},
			{"imageId":%q,"kind":"print","sizeKey":"13x18","quantity":1},
			{"imageId":%q,"kind":"digital","quantity":1}]}`, p1, p2, p1)
		var quote struct {
			Items    []orderItemPayload `json:"items"`
			Total    int64              `json:"total"`
			Currency string             `json:"currency"`
		}
		guest.want(200, "POST", base+"/orders/quote", quoteBody).into(t, &quote)
		if quote.Total != 2*15000+25000+50000 || len(quote.Items) != 3 || quote.Currency != "VND" {
			t.Errorf("tạm tính sai: %+v", quote)
		}
		if quote.Items[0].Filename != "DSC_0001.NEF" || quote.Items[0].LineTotal != 30000 || quote.Items[2].UnitPrice != 50000 {
			t.Errorf("dòng tạm tính sai: %+v", quote.Items)
		}
		for _, bad := range []string{
			fmt.Sprintf(`{"items":[{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":1,"price":1}]}`, p1),
			fmt.Sprintf(`{"items":[{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":1}],"total":1}`, p1),
			fmt.Sprintf(`{"items":[{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":1}]}`, hidden),
			fmt.Sprintf(`{"items":[{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":999}]}`, p1),
			fmt.Sprintf(`{"items":[{"imageId":%q,"kind":"print","sizeKey":"99x99","quantity":1}]}`, p1),
			`{"items":[]}`,
		} {
			r := guest.do("POST", base+"/orders/quote", bad)
			if r.status != 400 || r.code(t) != "invalid_input" {
				t.Errorf("tạm tính xấu %s: %d %s", bad, r.status, r.body)
			}
		}

		orderBody := func(key, name, phone, email string) string {
			return fmt.Sprintf(`{"idempotencyKey":%q,"customer":{"name":%q,"phone":%q,"email":%q,"note":"Giao trước lễ"},
				"items":[{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":2},
				         {"imageId":%q,"kind":"digital","quantity":1}]}`, key, name, phone, email, p1, p2)
		}
		// Thiếu/sai dữ liệu khách hoặc khoá idempotency.
		for _, bad := range []string{
			orderBody("", "Lan", "0900000001", ""),
			orderBody("short", "Lan", "0900000001", ""),
			orderBody("key-aaaaaaaa", "", "0900000001", ""),
			orderBody("key-aaaaaaaa", "Lan", "", ""),
			orderBody("key-aaaaaaaa", "Lan", "123", ""),
			orderBody("key-aaaaaaaa", "Lan", "", "khong-phai-email"),
			fmt.Sprintf(`{"idempotencyKey":"key-aaaaaaaa","customer":{"name":"Lan","phone":"0900000001"},"items":[{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":1}],"total":1}`, p1),
		} {
			r := guest.do("POST", base+"/orders", bad)
			if r.status != 400 || r.code(t) != "invalid_input" {
				t.Errorf("đơn xấu %s: %d %s", bad, r.status, r.body)
			}
		}
		var created struct {
			Order   guestOrderPayload    `json:"order"`
			Payment *orderPaymentPayload `json:"payment"`
		}
		guest.want(201, "POST", base+"/orders", orderBody("key-11111111", "Cô dâu Lan", "090 000 0001", "")).into(t, &created)
		if !orderCodeRe.MatchString(created.Order.Code) || created.Order.Status != OrderPending || created.Order.Total != 80000 ||
			len(created.Order.Items) != 2 || created.Order.Paid {
			t.Fatalf("đơn tạo ra sai: %+v", created.Order)
		}
		if created.Payment == nil || created.Payment.Amount != 80000 || created.Payment.Content != created.Order.Code ||
			created.Payment.BankBIN != "970436" || created.Payment.BankAccount != "0123456789" ||
			created.Payment.QR.Size < 21 || len(created.Payment.QR.Rows) != created.Payment.QR.Size {
			t.Fatalf("thông tin thanh toán sai: %+v", created.Payment)
		}
		code := created.Order.Code
		pay := created.Payment
		if !strings.HasSuffix(pay.VietQR[:len(pay.VietQR)-4], "6304") {
			t.Errorf("VietQR thiếu trường CRC: %q", pay.VietQR)
		}
		top := parseTLV(t, pay.VietQR[:len(pay.VietQR)-8])
		if top["54"] != "80000" || parseTLV(t, top["62"])["05"] != code || parseTLV(t, parseTLV(t, top["38"])["01"])["00"] != "970436" {
			t.Errorf("nội dung VietQR sai: %+v", top)
		}
		if want := fmt.Sprintf("%04X", CRC16CCITT([]byte(pay.VietQR[:len(pay.VietQR)-4]))); pay.VietQR[len(pay.VietQR)-4:] != want {
			t.Errorf("CRC VietQR sai: %s != %s", pay.VietQR[len(pay.VietQR)-4:], want)
		}

		// Bấm gửi lại cùng khoá: trả đúng đơn cũ (200), không tạo thêm đơn.
		var again struct {
			Order guestOrderPayload `json:"order"`
		}
		guest.want(200, "POST", base+"/orders", orderBody("key-11111111", "Cô dâu Lan", "0900000001", "")).into(t, &again)
		if again.Order.Code != code {
			t.Errorf("gửi trùng tạo đơn mới: %s != %s", again.Order.Code, code)
		}
		// Khách tra trạng thái bằng mã đơn.
		var gotOrder struct {
			Order   guestOrderPayload    `json:"order"`
			Payment *orderPaymentPayload `json:"payment"`
		}
		guest.want(200, "GET", base+"/orders/"+code, "").into(t, &gotOrder)
		if gotOrder.Order.Code != code || gotOrder.Payment == nil || gotOrder.Payment.Content != code {
			t.Errorf("tra đơn theo mã sai: %+v", gotOrder.Order)
		}
		if r := guest.do("GET", base+"/orders/DH-ZZZZ9999", ""); r.status != 404 {
			t.Errorf("mã đơn sai: %d", r.status)
		}
		if r := e.guest().do("GET", "/g/"+plain.Token+"/orders/"+code, ""); r.status != 404 {
			t.Errorf("mã đơn của link khác lọt sang link này: %d", r.status)
		}

		// Phía studio: danh sách theo link/buổi, chi tiết, người ngoài 404.
		var ownerList struct {
			Orders []ownerOrderPayload `json:"orders"`
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders", "").into(t, &ownerList)
		if len(ownerList.Orders) != 1 || ownerList.Orders[0].Code != code || ownerList.Orders[0].Customer.Name != "Cô dâu Lan" ||
			ownerList.Orders[0].Customer.Phone != "0900000001" || ownerList.Orders[0].Customer.Note != "Giao trước lễ" ||
			len(ownerList.Orders[0].Items) != 2 || ownerList.Orders[0].Items[0].Filename != "DSC_0001.NEF" {
			t.Fatalf("chủ album đọc đơn sai: %+v", ownerList.Orders)
		}
		owner.want(200, "GET", "/v1/sessions/"+e.sess+"/photo-orders", "")
		orderID := ownerList.Orders[0].ID
		var detail ownerOrderPayload
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID, "").into(t, &detail)
		if detail.ID != orderID || len(detail.History) != 1 || detail.History[0].Status != OrderPending {
			t.Errorf("chi tiết đơn sai: %+v", detail)
		}
		outsider := e.as(f.user(t))
		for _, c := range []struct{ method, path, body string }{
			{"GET", "/v1/shares/" + sh.ID + "/photo-orders", ""},
			{"GET", "/v1/shares/" + sh.ID + "/photo-orders/" + orderID, ""},
			{"POST", "/v1/shares/" + sh.ID + "/photo-orders/" + orderID + "/status", `{"status":"confirmed"}`},
			{"PUT", "/v1/shares/" + sh.ID + "/photo-orders/" + orderID + "/paid", `{"paid":true}`},
			{"GET", "/v1/shares/" + sh.ID + "/photo-orders/" + orderID + "/lab.zip", ""},
			{"GET", "/v1/shares/" + sh.ID + "/photo-orders/" + orderID + "/sheet.csv", ""},
			{"GET", "/v1/shares/" + sh.ID + "/photo-orders/" + orderID + "/sheet.pdf", ""},
			{"GET", "/v1/sessions/" + e.sess + "/photo-orders", ""},
		} {
			if r := outsider.do(c.method, c.path, c.body); r.status != 404 || r.code(t) != "not_found" {
				t.Errorf("người ngoài %s %s = %d %s, muốn 404", c.method, c.path, r.status, r.body)
			}
		}

		// Trạng thái: không nhảy cóc, hợp lệ thì đi, lặp lại không đổi lịch sử.
		if r := owner.do("POST", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/status", `{"status":"delivered"}`); r.status != 409 || r.code(t) != "order_state" {
			t.Errorf("pending→delivered: %d %s", r.status, r.body)
		}
		if r := owner.do("POST", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/status", `{"status":"shipped"}`); r.status != 400 || r.code(t) != "invalid_input" {
			t.Errorf("trạng thái lạ: %d %s", r.status, r.body)
		}
		var st1, st2, st3 ownerOrderPayload
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/status", `{"status":"confirmed"}`).into(t, &st1)
		e.clock.add(time.Minute)
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/status", `{"status":"confirmed"}`).into(t, &st2)
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/status", `{"status":"preparing"}`).into(t, &st3)
		if st1.Status != OrderConfirmed || len(st1.History) != 2 || len(st2.History) != 2 || !st2.UpdatedAt.Equal(st1.UpdatedAt) ||
			st3.Status != OrderPreparing || len(st3.History) != 3 {
			t.Errorf("chuyển trạng thái sai: %+v / %+v / %+v", st1, st2, st3)
		}
		// Xác nhận nhận tiền thủ công.
		var paid1, paid2 ownerOrderPayload
		owner.want(200, "PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/paid", `{"paid":true}`).into(t, &paid1)
		e.clock.add(time.Minute)
		owner.want(200, "PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/paid", `{"paid":true}`).into(t, &paid2)
		if !paid1.Paid || paid1.PaidAt == nil || paid2.PaidAt == nil || !paid2.PaidAt.Equal(*paid1.PaidAt) {
			t.Errorf("đánh dấu nhận tiền sai: %+v / %+v", paid1, paid2)
		}
		if r := owner.do("PUT", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/paid", `{}`); r.status != 400 {
			t.Errorf("thiếu paid: %d", r.status)
		}
		// Khách thấy trạng thái mới.
		guest.want(200, "GET", base+"/orders/"+code, "").into(t, &gotOrder)
		if gotOrder.Order.Status != OrderPreparing || !gotOrder.Order.Paid {
			t.Errorf("khách không thấy trạng thái/thanh toán mới: %+v", gotOrder.Order)
		}

		// Gói lab: ZIP ảnh in (không gồm bản số), đúng số bản in.
		zipRes := owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/lab.zip", "")
		if ct := zipRes.header.Get("Content-Type"); ct != "application/zip" {
			t.Errorf("Content-Type gói lab = %q", ct)
		}
		zr, err := zip.NewReader(strings.NewReader(zipRes.body), int64(len(zipRes.body)))
		if err != nil {
			t.Fatalf("gói lab không phải ZIP: %v", err)
		}
		if len(zr.File) != 2 {
			t.Errorf("gói lab có %d file, muốn 2 bản in: %v", len(zr.File), zr.File)
		}
		for _, f := range zr.File {
			if !strings.HasPrefix(f.Name, code+"/01-DSC_0001-100x150mm-") || !strings.HasSuffix(f.Name, ".jpg") {
				t.Errorf("tên file gói lab sai: %s", f.Name)
			}
			rc, _ := f.Open()
			data, _ := io.ReadAll(rc)
			rc.Close()
			if !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
				t.Errorf("file trong gói lab không phải JPEG: %s", f.Name)
			}
		}

		// Phiếu đơn CSV (vi/en) và PDF.
		csvVi := owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/sheet.csv", "")
		if !strings.Contains(csvVi.body, code) || !strings.Contains(csvVi.body, "TỔNG CỘNG") ||
			!strings.Contains(csvVi.body, "80000") || !strings.Contains(csvVi.body, "Cô dâu Lan") ||
			!strings.Contains(csvVi.body, "DSC_0001.NEF") || !strings.Contains(csvVi.body, "Đang chuẩn bị") || !strings.Contains(csvVi.body, "Có") {
			t.Errorf("CSV phiếu đơn thiếu nội dung: %s", csvVi.body)
		}
		csvEn := owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/sheet.csv", "", "Accept-Language", "en-US")
		if !strings.Contains(csvEn.body, "TOTAL") || !strings.Contains(csvEn.body, "Preparing") || strings.Contains(csvEn.body, "TỔNG CỘNG") {
			t.Errorf("CSV tiếng Anh sai: %s", csvEn.body)
		}
		pdf := owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders/"+orderID+"/sheet.pdf", "", "Accept-Language", "en-US")
		if ct := pdf.header.Get("Content-Type"); ct != "application/pdf" || !strings.HasPrefix(pdf.body, "%PDF-1.4") ||
			!strings.Contains(pdf.body, "%%EOF") || len(pdf.body) < 2000 {
			t.Errorf("PDF phiếu đơn hỏng: %q %d byte", ct, len(pdf.body))
		}

		// Đơn thứ hai (chỉ bản số) không có ảnh in; huỷ rồi thì không xuất gói lab.
		var second struct {
			Order guestOrderPayload `json:"order"`
		}
		guest.want(201, "POST", base+"/orders", fmt.Sprintf(`{"idempotencyKey":"key-22222222","customer":{"name":"Anh","email":"anh@example.test"},"items":[{"imageId":%q,"kind":"digital","quantity":1}]}`, p2)).into(t, &second)
		var list2 struct {
			Orders []ownerOrderPayload `json:"orders"`
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders", "").into(t, &list2)
		var id2 string
		for _, o := range list2.Orders {
			if o.Code == second.Order.Code {
				id2 = o.ID
			}
		}
		if id2 == "" {
			t.Fatal("không thấy đơn thứ hai")
		}
		if r := owner.do("GET", "/v1/shares/"+sh.ID+"/photo-orders/"+id2+"/lab.zip", ""); r.status != 400 || r.code(t) != "invalid_input" {
			t.Errorf("đơn chỉ bản số xuất gói lab: %d %s", r.status, r.body)
		}
		owner.want(200, "POST", "/v1/shares/"+sh.ID+"/photo-orders/"+id2+"/status", `{"status":"cancelled"}`)
		if r := owner.do("GET", "/v1/shares/"+sh.ID+"/photo-orders/"+id2+"/lab.zip", ""); r.status != 409 || r.code(t) != "order_state" {
			t.Errorf("đơn đã huỷ vẫn xuất gói lab: %d %s", r.status, r.body)
		}
		// Gửi lại cùng khoá sau khi đơn đã huỷ vẫn trả đơn cũ, không tạo mới.
		var replay2 struct {
			Order guestOrderPayload `json:"order"`
		}
		guest.want(200, "POST", base+"/orders", fmt.Sprintf(`{"idempotencyKey":"key-22222222","customer":{"name":"Anh","email":"anh@example.test"},"items":[{"imageId":%q,"kind":"digital","quantity":1}]}`, p2)).into(t, &replay2)
		if replay2.Order.Code != second.Order.Code || replay2.Order.Status != OrderCancelled {
			t.Errorf("replay sau huỷ sai: %+v", replay2.Order)
		}

		// Studio tắt nhận đơn: /info không còn orders, khách đặt bị chặn orders_closed.
		owner.want(200, "PUT", "/v1/me/photo-orders", strings.Replace(testOrderSettingsBody, `"enabled": true`, `"enabled": false`, 1))
		var infoOff struct {
			Orders *guestOrderConfig `json:"orders"`
		}
		guest.want(200, "GET", base+"/info", "").into(t, &infoOff)
		if infoOff.Orders != nil {
			t.Error("studio tắt nhận đơn mà /info vẫn lộ cấu hình")
		}
		if r := guest.do("POST", base+"/orders/quote", quoteBody); r.status != 409 || r.code(t) != "orders_closed" {
			t.Errorf("đặt khi tắt: %d %s", r.status, r.body)
		}
		owner.want(200, "PUT", "/v1/me/photo-orders", testOrderSettingsBody)

		// Link có mật khẩu chưa mở khoá: 401 password_required; mở rồi thì đặt được.
		pw := e.share(`{"password":"mat-khau-dai-12","orders":true}`)
		lockedGuest := e.guest()
		if r := lockedGuest.do("POST", "/g/"+pw.Token+"/orders/quote", quoteBody); r.status != 401 || r.code(t) != "password_required" {
			t.Errorf("link khoá chưa mở: %d %s", r.status, r.body)
		}
		lockedGuest.want(204, "POST", "/g/"+pw.Token+"/unlock", `{"password":"mat-khau-dai-12"}`)
		lockedGuest.want(200, "POST", "/g/"+pw.Token+"/orders/quote", quoteBody)

		// Thu hồi link: khách không còn đặt/tra được; chủ vẫn thấy đơn cũ.
		owner.want(204, "DELETE", "/v1/shares/"+sh.ID, "")
		for _, c := range []struct{ method, path, body string }{
			{"POST", base + "/orders/quote", quoteBody},
			{"POST", base + "/orders", orderBody("key-33333333", "Lan", "0900000001", "")},
			{"GET", base + "/orders/" + code, ""},
		} {
			if r := guest.do(c.method, c.path, c.body); r.status != 404 {
				t.Errorf("link thu hồi %s %s = %d, muốn 404", c.method, c.path, r.status)
			}
		}
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/photo-orders", "")
	})
}

func TestPhotoOrdersBodyLimitAndRateLimit(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		e.as(e.owner).want(200, "PUT", "/v1/me/photo-orders", testOrderSettingsBody)
		sh := e.share(`{"orders":true}`)
		base := "/g/" + sh.Token
		g := e.guest()
		p := f.photo(t, e.sess, photoSpec{})
		quote := fmt.Sprintf(`{"items":[{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":1}]}`, p)
		g.want(200, "POST", base+"/orders/quote", quote)
		// Thân quá 32KB bị từ chối.
		huge := `{"items":[` + strings.Repeat(`{"imageId":"`+p+`","kind":"print","sizeKey":"10x15","quantity":1},`, 600) + `]}`
		if r := g.do("POST", base+"/orders/quote", huge); r.status != 400 {
			t.Errorf("thân quá lớn: %d", r.status)
		}
		// Rate limit tạo đơn: 20 lượt/15 phút/địa chỉ+link; lượt 21 bị 429.
		body := func(i int) string {
			return fmt.Sprintf(`{"idempotencyKey":"key-%08d","customer":{"name":"Lan","phone":"0900000001"},"items":[{"imageId":%q,"kind":"print","sizeKey":"10x15","quantity":1}]}`, i, p)
		}
		for i := 0; i < maxOrdersClient; i++ {
			g.want(201, "POST", base+"/orders", body(i))
		}
		if r := g.do("POST", base+"/orders", body(99)); r.status != 429 || r.code(t) != "rate_limited" {
			t.Errorf("vượt rate limit tạo đơn: %d %s", r.status, r.body)
		}
	})
}

func TestPhotoOrdersJSONShapes(t *testing.T) {
	// Bảo đảm payload QR/settings ra JSON đúng tên trường mà trang khách đọc.
	o := PhotoOrder{
		ID: ids.New(), Code: "DH-AB12CD34", ShareID: ids.New(), OwnerID: ids.New(), SessionID: ids.New(),
		CustomerName: "Lan", Total: 30000, Status: OrderPending,
		Items:   []PhotoOrderItem{{ID: ids.New(), ImageID: ids.New(), Filename: "a.jpg", Kind: OrderKindPrint, Quantity: 1, UnitPrice: 30000, LineTotal: 30000}},
		History: []OrderHistoryEntry{{Status: OrderPending, At: t0}},
	}
	raw, err := json.Marshal(toOwnerOrderPayload(o))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"code":"DH-AB12CD34"`, `"customer":{"name":"Lan"}`, `"lineTotal":30000`, `"status":"pending"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("JSON đơn thiếu %s: %s", want, raw)
		}
	}
	hidden := guestItemPayloads(o.Items, false)
	if hidden[0].Filename != "" {
		t.Error("guestItemPayloads không ẩn tên file")
	}
	if guestItemPayloads(o.Items, true)[0].Filename != "a.jpg" {
		t.Error("guestItemPayloads xoá mất tên file khi link cho xem")
	}
}
