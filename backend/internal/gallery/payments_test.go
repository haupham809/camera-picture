package gallery

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

func TestExtractOrderCodes(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"chuyen tien DH-AB12CD34 cam on", []string{"DH-AB12CD34"}},
		{"CK dh-ab12cd34", []string{"DH-AB12CD34"}},
		{"Thanh toan dh - ab12cd34", []string{"DH-AB12CD34"}},
		{"DH.AB12CD34 thanh toan", []string{"DH-AB12CD34"}},
		{"DH_AB12CD34", []string{"DH-AB12CD34"}},
		{"DHAB12CD34", []string{"DH-AB12CD34"}},
		{"khong co ma nao", nil},
		{"DH-AB12CD34 va DH-ZZZZ9999", []string{"DH-AB12CD34", "DH-ZZZZ9999"}},
		{"DH-AB12CD34 va dh ab12cd34", []string{"DH-AB12CD34"}},
		{"DH-AB12CD345 qua dai", nil},
		{"ma DH-AB12CD34.", []string{"DH-AB12CD34"}},
	}
	for _, c := range cases {
		got := ExtractOrderCodes(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%q: nhận %v, muốn %v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%q: nhận %v, muốn %v", c.in, got, c.want)
			}
		}
	}
}

func TestParsePaymentAmount(t *testing.T) {
	ok := map[string]int64{
		"105000":          105000,
		"105,000":         105000,
		"105.000":         105000,
		"105 000":         105000,
		"1.234.567":       1234567,
		"1,234,567":       1234567,
		"1 234 567":       1234567,
		"105.000 đ":       105000,
		"105.000 VND":     105000,
		"105,000đ":        105000,
		"15000 đồng":      15000,
		"15000.00":        15000,
		"15000,00 VND":    15000,
		"1.234.567,00":    1234567,
		"1,234,567.00":    1234567,
		"+25000":          25000,
		" 105\u00a0000 ₫": 105000,
		"1.000.000 VNĐ":   1000000,
	}
	for raw, want := range ok {
		got, valid := parsePaymentAmount(raw)
		if !valid || got != want {
			t.Errorf("parsePaymentAmount(%q) = %d,%v; muốn %d,true", raw, got, valid, want)
		}
	}
	for _, raw := range []string{"", "abc", "0", "-15000", "12,5", "105.000,50", "15000.123", "1e5", "0.000", "105.0000", "999999999999999999999"} {
		if got, valid := parsePaymentAmount(raw); valid {
			t.Errorf("parsePaymentAmount(%q) = %d,true; muốn lỗi", raw, got)
		}
	}
}

func TestParsePaymentDate(t *testing.T) {
	cases := map[string]string{
		"2026-01-02":                "2026-01-02T00:00:00Z",
		"2026-01-02 09:30:00":       "2026-01-02T09:30:00Z",
		"2026-01-02 09:30":          "2026-01-02T09:30:00Z",
		"02/01/2026":                "2026-01-02T00:00:00Z",
		"2/1/2026 09:30:15":         "2026-01-02T09:30:15Z",
		"02-01-2026":                "2026-01-02T00:00:00Z",
		"2026/01/02 10:00":          "2026-01-02T10:00:00Z",
		"2026-01-02T09:30:00+07:00": "2026-01-02T02:30:00Z",
	}
	for raw, want := range cases {
		got, ok := parsePaymentDate(raw)
		if !ok || got.Format(time.RFC3339) != want {
			t.Errorf("parsePaymentDate(%q) = %v,%v; muốn %s", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "31/02/2026", "hôm nay", "2026-13-01", "01/13/2026"} {
		if _, ok := parsePaymentDate(raw); ok {
			t.Errorf("parsePaymentDate(%q) đi qua; muốn lỗi", raw)
		}
	}
}

func TestParsePaymentCSV(t *testing.T) {
	// UTF-8 có BOM, dấu phân cách chấm phẩy, tiêu đề tiếng Việt có dấu, nội dung
	// trong ngoặc có dấu phẩy và xuống dòng.
	csvText := "\xEF\xBB\xBFNgày giao dịch;Số tiền;Nội dung chuyển khoản;Mã giao dịch\r\n" +
		"02/01/2026 09:30:00;105.000 đ;\"Chuyen tien DH-AB12CD34, cam on\";FT-001\r\n" +
		"03/01/2026;50,000 VND;\"Nhieu dong\nDH-ZZZZ9999\";FT-002\r\n"
	res, err := ParsePaymentCSV([]byte(csvText))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 || len(res.Rows) != 2 {
		t.Fatalf("rows=%d errors=%+v", len(res.Rows), res.Errors)
	}
	r0 := res.Rows[0]
	if r0.Line != 2 || r0.ExternalID != "FT-001" || r0.Amount != 105000 || r0.Content != "Chuyen tien DH-AB12CD34, cam on" ||
		r0.OccurredAt.Format(time.RFC3339) != "2026-01-02T09:30:00Z" {
		t.Errorf("dòng 1 sai: %+v", r0)
	}
	r1 := res.Rows[1]
	if r1.Line != 3 || r1.ExternalID != "FT-002" || r1.Amount != 50000 || !strings.Contains(r1.Content, "DH-ZZZZ9999") {
		t.Errorf("dòng 2 sai: %+v", r1)
	}

	// Tiêu đề tiếng Anh, thứ tự cột khác, cột lạ bị bỏ qua.
	en := "Reference,Extra,Description,Amount,Transaction Date\n" +
		"TX-9,bo qua,Thanh toan DH-ABCD2345,\"1,234,567 VND\",2026-01-05\n"
	res, err = ParsePaymentCSV([]byte(en))
	if err != nil || len(res.Rows) != 1 || len(res.Errors) != 0 {
		t.Fatalf("tiêu đề en: %+v %v", res, err)
	}
	if res.Rows[0].ExternalID != "TX-9" || res.Rows[0].Amount != 1234567 || res.Rows[0].Content != "Thanh toan DH-ABCD2345" {
		t.Errorf("tiêu đề en sai: %+v", res.Rows[0])
	}

	// Dấu tab và tiêu đề không dấu + đơn vị trong tên cột.
	tab := "Ma GD\tNoi dung\tSo tien (VND)\tThoi gian\n" +
		"T1\tDH-AAAA2222\t30000\t02/01/2026\n"
	res, err = ParsePaymentCSV([]byte(tab))
	if err != nil || len(res.Rows) != 1 || res.Rows[0].Amount != 30000 || res.Rows[0].ExternalID != "T1" {
		t.Errorf("tiêu đề tab: %+v %v", res, err)
	}

	// Dòng lỗi báo rõ số dòng + lý do, dòng lành vẫn đọc được.
	mixed := "Ngày,Số tiền,Nội dung,Mã giao dịch\n" +
		"02/01/2026,10000,DH-AAAA2222,OK-1\n" +
		",10000,DH-AAAA2222,NO-DATE\n" +
		"02/01/2026,abc,DH-AAAA2222,BAD-AMOUNT\n" +
		"02/01/2026,0,DH-AAAA2222,ZERO\n" +
		"99/99/2026,10000,DH-AAAA2222,BAD-DATE\n" +
		"02/01/2026,10000,DH-AAAA2222,\n" +
		"02/01/2026,10000," + strings.Repeat("a", maxPaymentContentRunes+1) + ",LONG-CONTENT\n"
	res, err = ParsePaymentCSV([]byte(mixed))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 1 || res.Rows[0].ExternalID != "OK-1" || len(res.Errors) != 6 {
		t.Fatalf("mixed: rows=%+v errors=%+v", res.Rows, res.Errors)
	}
	wantReasons := map[int]string{
		3: "missing_date", 4: "bad_amount", 5: "bad_amount", 6: "bad_date", 7: "missing_external_id", 8: "bad_content",
	}
	for _, e := range res.Errors {
		if wantReasons[e.Line] != e.Reason {
			t.Errorf("dòng %d: reason %q, muốn %q (%s)", e.Line, e.Reason, wantReasons[e.Line], e.Message)
		}
		delete(wantReasons, e.Line)
	}
	if len(wantReasons) != 0 {
		t.Errorf("thiếu lỗi cho các dòng %v", wantReasons)
	}

	// Lỗi cả tệp: trống, thiếu cột, không phải UTF-8, quá nhiều dòng.
	for name, bad := range map[string]string{
		"trống":       "  \n\n",
		"thiếu cột":   "Ngày,Số tiền,Nội dung\n02/01/2026,10000,DH-AAAA2222\n",
		"tiêu đề rác": "A,B,C,D\n1,2,3,4\n",
	} {
		if _, err := ParsePaymentCSV([]byte(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: muốn ErrInvalid, nhận %v", name, err)
		}
	}
	if _, err := ParsePaymentCSV([]byte{0xff, 0xfe, 0x00}); !errors.Is(err, ErrInvalid) {
		t.Errorf("không phải UTF-8: muốn ErrInvalid, nhận %v", err)
	}
	var many strings.Builder
	many.WriteString("Ngày,Số tiền,Nội dung,Mã giao dịch\n")
	for i := 0; i <= maxPaymentCSVRows; i++ {
		fmt.Fprintf(&many, "02/01/2026,10000,DH-AAAA2222,%d\n", i)
	}
	if _, err := ParsePaymentCSV([]byte(many.String())); !errors.Is(err, ErrInvalid) {
		t.Errorf("quá nhiều dòng: muốn ErrInvalid, nhận %v", err)
	}
}

func mkPayOrder(t *testing.T, r Repo, owner, sess, code string, total int64) (PhotoOrder, Share) {
	t.Helper()
	sh := newShare(owner, sess)
	sh.Orders = true
	if err := r.CreateShare(context.Background(), sh, 100); err != nil {
		t.Fatalf("tạo link: %v", err)
	}
	o := PhotoOrder{
		ID: ids.New(), Code: code, IdempotencyKey: "idem-" + code,
		CustomerName: "Khách đặt", CustomerPhone: "0900000001",
		Items: []PhotoOrderItem{{
			ID: ids.New(), ImageID: ids.New(), Filename: "DSC_0001.NEF", Kind: OrderKindDigital,
			Quantity: 1, UnitPrice: total, LineTotal: total,
		}},
		Total: total, Status: OrderPending,
		History:   []OrderHistoryEntry{{Status: OrderPending, At: t0}},
		CreatedAt: t0, UpdatedAt: t0,
	}
	if _, err := r.CreatePhotoOrder(context.Background(), sh, &o, 100); err != nil {
		t.Fatalf("tạo đơn %s: %v", code, err)
	}
	return o, sh
}

func payRow(line int, ext string, amount int64, content string, at time.Time) PaymentRowInput {
	return PaymentRowInput{Line: line, ExternalID: ext, Amount: amount, Content: content, OccurredAt: at}
}

func statusesOf(rows []PaymentResultRow) []PaymentOutcome {
	out := make([]PaymentOutcome, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Status)
	}
	return out
}

func findPayment(t *testing.T, r Repo, owner string, filter PaymentFilter) []PaymentTransaction {
	t.Helper()
	list, err := r.PaymentTransactions(context.Background(), owner, filter, 0)
	if err != nil {
		t.Fatalf("liệt kê giao dịch: %v", err)
	}
	return list
}

func TestRepoPaymentReconcile(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r := f.repo()
		owner, other := f.user(t), f.user(t)
		sess, otherSess := f.session(t, owner), f.session(t, other)
		a, shA := mkPayOrder(t, r, owner, sess, "DH-AAAA2222", 105000)
		b, _ := mkPayOrder(t, r, owner, sess, "DH-BBBB3333", 60000)
		otherOrder, _ := mkPayOrder(t, r, other, otherSess, "DH-CCCC4444", 20000)

		now := t0.Add(time.Hour)
		rows := []PaymentRowInput{
			payRow(2, "FT-1", 105000, "chuyen khoan dh - aaaa2222 cam on", t0.Add(1*time.Minute)),
			payRow(3, "FT-2", 50000, "DH-BBBB3333 thieu", t0.Add(2*time.Minute)),
			payRow(4, "FT-3", 20000, "DH-BBBB3333 DH-AAAA2222 nhieu ma", t0.Add(3*time.Minute)),
			payRow(5, "FT-4", 20000, "DH-CCCC4444 cua studio khac", t0.Add(4*time.Minute)),
			payRow(6, "FT-5", 10000, "khong co ma", t0.Add(5*time.Minute)),
		}

		// Xem trước không ghi gì và không đổi đơn.
		prev, err := r.ReconcilePayments(ctx, owner, PaymentSourceCSV, rows, false, now)
		if err != nil {
			t.Fatal(err)
		}
		wantStatus := []PaymentOutcome{PaymentOutcomeMatched, PaymentOutcomeUnderpaid, PaymentOutcomeAmbiguous, PaymentOutcomeNotFound, PaymentOutcomeNotFound}
		if got := statusesOf(prev.Rows); fmt.Sprint(got) != fmt.Sprint(wantStatus) {
			t.Fatalf("trạng thái xem trước: %v, muốn %v", got, wantStatus)
		}
		if prev.Rows[0].OrderCode != "DH-AAAA2222" || prev.Rows[0].OrderTotal != 105000 || !prev.Rows[0].WouldImport ||
			prev.Rows[1].OrderCode != "DH-BBBB3333" || prev.Rows[2].Reason != reasonMultipleCodes ||
			prev.Rows[3].Reason != reasonOrderNotFound || prev.Rows[4].Reason != reasonNoCode {
			t.Errorf("chi tiết xem trước sai: %+v", prev.Rows)
		}
		if prev.Imported != 0 || prev.Rows[0].Inserted {
			t.Errorf("xem trước đã ghi: imported=%d inserted=%v", prev.Imported, prev.Rows[0].Inserted)
		}
		if list := findPayment(t, r, owner, PaymentFilterAll); len(list) != 0 {
			t.Errorf("xem trước tạo giao dịch: %+v", list)
		}
		if o, err := r.PhotoOrder(ctx, owner, shA.ID, a.ID); err != nil || o.Paid || o.Status != OrderPending {
			t.Errorf("xem trước đổi đơn: %+v %v", o, err)
		}

		// Áp dụng: khớp đơn A, đánh dấu đã nhận tiền + số tiền thực nhận + chuyển confirmed.
		app, err := r.ReconcilePayments(ctx, owner, PaymentSourceCSV, rows, true, now)
		if err != nil {
			t.Fatal(err)
		}
		if app.Imported != 5 || !app.Rows[0].Inserted || app.Rows[0].PaymentID == "" {
			t.Fatalf("áp dụng sai: %+v", app)
		}
		oa, err := r.PhotoOrder(ctx, owner, shA.ID, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !oa.Paid || oa.PaidAt == nil || !oa.PaidAt.Equal(now) || oa.PaidAmount == nil || *oa.PaidAmount != 105000 ||
			oa.Status != OrderConfirmed || len(oa.History) != 2 || oa.History[1].Status != OrderConfirmed || !oa.History[1].At.Equal(now) {
			t.Errorf("đơn A sau khớp sai: %+v", oa)
		}

		// Nhập lại cùng tệp: idempotent, không nhân bản, không đổi đơn thêm.
		again, err := r.ReconcilePayments(ctx, owner, PaymentSourceCSV, rows, true, now.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if again.Imported != 0 {
			t.Errorf("nhập lại ghi thêm %d giao dịch", again.Imported)
		}
		for _, row := range again.Rows {
			if row.Status != PaymentOutcomeDuplicate || row.Reason != reasonAlreadyImported || row.Inserted || row.WouldImport {
				t.Errorf("nhập lại dòng %d: %+v", row.Line, row)
			}
		}
		if oa2, _ := r.PhotoOrder(ctx, owner, shA.ID, a.ID); len(oa2.History) != 2 || !oa2.UpdatedAt.Equal(now) {
			t.Errorf("nhập lại đổi đơn A: %+v", oa2)
		}
		if len(findPayment(t, r, owner, PaymentFilterAll)) != 5 {
			t.Errorf("số giao dịch sau nhập lại khác 5")
		}

		matched := findPayment(t, r, owner, PaymentFilterMatched)
		if len(matched) != 1 || matched[0].ExternalID != "FT-1" || matched[0].OrderID != a.ID ||
			matched[0].OrderCode != "DH-AAAA2222" || matched[0].MatchMethod != "auto" || matched[0].MatchedAt == nil {
			t.Errorf("danh sách đã khớp sai: %+v", matched)
		}
		if unmatched := findPayment(t, r, owner, PaymentFilterUnmatched); len(unmatched) != 4 {
			t.Errorf("danh sách chưa khớp: %d, muốn 4", len(unmatched))
		}
		if dup := findPayment(t, r, owner, PaymentFilterDuplicate); len(dup) != 0 {
			t.Errorf("danh sách trùng: %+v", dup)
		}
		if otherList := findPayment(t, r, other, PaymentFilterAll); len(otherList) != 0 {
			t.Errorf("studio khác thấy giao dịch của người này: %+v", otherList)
		}
		if _, err := r.PaymentTransactions(ctx, owner, PaymentFilter("rac"), 0); !errors.Is(err, ErrInvalid) {
			t.Errorf("bộ lọc rác: muốn ErrInvalid, nhận %v", err)
		}
		if _, err := r.ReconcilePayments(ctx, ids.New(), PaymentSourceCSV, []PaymentRowInput{rows[0]}, false, now); !errors.Is(err, ErrNotFound) {
			t.Errorf("studio lạ: muốn ErrNotFound, nhận %v", err)
		}

		// Hai giao dịch cùng một đơn trong một lượt: chỉ giao dịch đầu tự gán.
		before := t0.Add(time.Hour + 10*time.Minute)
		d, shD := mkPayOrder(t, r, owner, sess, "DH-DDDD5555", 30000)
		two := []PaymentRowInput{
			payRow(2, "FT-6", 30000, "DH-DDDD5555", before),
			payRow(3, "FT-7", 30000, "DH-DDDD5555", before.Add(time.Second)),
		}
		res2, err := r.ReconcilePayments(ctx, owner, PaymentSourceCSV, two, true, now.Add(2*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if len(res2.Rows) != 2 || res2.Rows[0].Status != PaymentOutcomeMatched || res2.Rows[1].Status != PaymentOutcomeNotFound ||
			res2.Rows[1].Reason != reasonOrderClaimed {
			t.Fatalf("hai dòng cùng đơn: %+v", res2.Rows)
		}
		if od, _ := r.PhotoOrder(ctx, owner, shD.ID, d.ID); !od.Paid || od.PaidAmount == nil || *od.PaidAmount != 30000 {
			t.Errorf("đơn D sau khớp: %+v", od)
		}
		if m := findPayment(t, r, owner, PaymentFilterMatched); len(m) != 2 {
			t.Errorf("số giao dịch khớp: %d, muốn 2", len(m))
		}

		// Giao dịch khác mã nhưng cùng tiền/nội dung/thời điểm: nghi trùng, không tự gán.
		dupSame := payRow(2, "FT-8", 30000, "DH-DDDD5555", before)
		resDup, err := r.ReconcilePayments(ctx, owner, PaymentSourceCSV, []PaymentRowInput{dupSame}, true, now.Add(3*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if len(resDup.Rows) != 1 || resDup.Rows[0].Status != PaymentOutcomeDuplicate || resDup.Rows[0].Reason != reasonSuspectedDup ||
			!resDup.Rows[0].Inserted {
			t.Errorf("nghi trùng: %+v", resDup.Rows)
		}
		// Cùng mã giao dịch nhưng nguồn khác (webhook): nghi trùng theo nguồn.
		resSrc, err := r.ReconcilePayments(ctx, owner, PaymentSourceWebhook,
			[]PaymentRowInput{payRow(0, "FT-1", 105000, "khac noi dung", before.Add(time.Hour))}, true, now.Add(4*time.Minute))
		if err != nil || len(resSrc.Rows) != 1 || resSrc.Rows[0].Status != PaymentOutcomeDuplicate || resSrc.Rows[0].Reason != reasonOtherSource {
			t.Errorf("trùng khác nguồn: %+v %v", resSrc.Rows, err)
		}
		if dup := findPayment(t, r, owner, PaymentFilterDuplicate); len(dup) != 2 {
			t.Errorf("danh sách trùng: %d, muốn 2", len(dup))
		}

		// Gắn thủ công: giao dịch FT-5 (10.000 đ) vào đơn B (50.000 đ) — studio chủ
		// động chấp nhận, ghi số tiền thực nhận.
		var ft5 PaymentTransaction
		for _, p := range findPayment(t, r, owner, PaymentFilterUnmatched) {
			if p.ExternalID == "FT-5" {
				ft5 = p
			}
		}
		if ft5.ID == "" {
			t.Fatal("không tìm thấy giao dịch FT-5")
		}
		pm, ob, err := r.MatchPaymentManual(ctx, owner, ft5.ID, b.ID, now.Add(5*time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if pm.MatchStatus != PaymentMatched || pm.MatchMethod != "manual" || pm.OrderID != b.ID || pm.OrderCode != "DH-BBBB3333" ||
			!ob.Paid || ob.PaidAmount == nil || *ob.PaidAmount != 10000 || ob.Status != OrderConfirmed || len(ob.History) != 2 {
			t.Errorf("gắn thủ công sai: pay=%+v order=%+v", pm, ob)
		}
		if _, _, err := r.MatchPaymentManual(ctx, owner, ft5.ID, a.ID, now); !errors.Is(err, ErrPaymentState) {
			t.Errorf("gắn giao dịch đã khớp: muốn ErrPaymentState, nhận %v", err)
		}
		// Giao dịch nghi trùng không được gắn thủ công.
		dupPay := findPayment(t, r, owner, PaymentFilterDuplicate)[0]
		if _, _, err := r.MatchPaymentManual(ctx, owner, dupPay.ID, a.ID, now); !errors.Is(err, ErrPaymentState) {
			t.Errorf("gắn giao dịch nghi trùng: muốn ErrPaymentState, nhận %v", err)
		}
		// Giao dịch/đơn của người khác: 404.
		otherRes, err := r.ReconcilePayments(ctx, other, PaymentSourceCSV,
			[]PaymentRowInput{payRow(2, "FT-KHAC", 20000, "DH-CCCC4444", t0.Add(time.Minute))}, true, now)
		if err != nil || len(otherRes.Rows) != 1 || otherRes.Rows[0].Status != PaymentOutcomeMatched {
			t.Fatalf("studio khác khớp đơn của mình: %+v %v", otherRes.Rows, err)
		}
		var otherPay PaymentTransaction
		for _, p := range findPayment(t, r, other, PaymentFilterMatched) {
			if p.ExternalID == "FT-KHAC" {
				otherPay = p
			}
		}
		if otherPay.ID == "" {
			t.Fatal("không tìm thấy giao dịch studio khác")
		}
		if _, _, err := r.MatchPaymentManual(ctx, owner, otherPay.ID, a.ID, now); !errors.Is(err, ErrNotFound) {
			t.Errorf("gắn giao dịch studio khác: muốn ErrNotFound, nhận %v", err)
		}
		if _, _, err := r.MatchPaymentManual(ctx, owner, ft5.ID, otherOrder.ID, now); !errors.Is(err, ErrNotFound) {
			t.Errorf("gắn vào đơn studio khác: muốn ErrNotFound, nhận %v", err)
		}
		if _, _, err := r.MatchPaymentManual(ctx, owner, ids.New(), a.ID, now); !errors.Is(err, ErrNotFound) {
			t.Errorf("giao dịch không tồn tại: muốn ErrNotFound, nhận %v", err)
		}
		_ = otherSess

		// Bỏ xác nhận nhận tiền thủ công gỡ luôn giao dịch đã gắn.
		unpaid, err := r.SetPhotoOrderPaid(ctx, owner, shA.ID, a.ID, false, now.Add(6*time.Minute))
		if err != nil || unpaid.Paid || unpaid.PaidAt != nil || unpaid.PaidAmount != nil {
			t.Fatalf("bỏ xác nhận nhận tiền: %+v %v", unpaid, err)
		}
		if m := findPayment(t, r, owner, PaymentFilterMatched); len(m) != 2 {
			t.Errorf("sau khi gỡ, giao dịch khớp còn %d, muốn 2", len(m))
		}
		for _, p := range findPayment(t, r, owner, PaymentFilterUnmatched) {
			if p.ExternalID == "FT-1" && (p.MatchStatus != PaymentUnmatched || p.OrderID != "" || p.MatchMethod != "" || p.MatchedAt != nil) {
				t.Errorf("giao dịch FT-1 chưa gỡ hẳn: %+v", p)
			}
		}
		// Đơn chờ thanh toán: A (vừa gỡ) còn B/D đã trả.
		awaiting, err := r.PhotoOrdersAwaitingPayment(ctx, owner, 0)
		if err != nil || len(awaiting) != 1 || awaiting[0].ID != a.ID {
			t.Errorf("đơn chờ thanh toán: %+v %v", awaiting, err)
		}
		if awaitingOther, err := r.PhotoOrdersAwaitingPayment(ctx, other, 0); err != nil || len(awaitingOther) != 0 {
			t.Errorf("đơn chờ của studio khác: %+v %v", awaitingOther, err)
		}

		// Xoá link (kéo theo đơn) xoá giao dịch đã gắn với đơn đó; giao dịch chưa gắn
		// còn lại của studio không bị đụng.
		beforeCount := len(findPayment(t, r, owner, PaymentFilterAll))
		f.deleteShare(t, shD.ID)
		after := findPayment(t, r, owner, PaymentFilterAll)
		if len(after) != beforeCount-1 {
			t.Errorf("xoá đơn không xoá giao dịch đi kèm: %d -> %d", beforeCount, len(after))
		}
		for _, p := range after {
			if p.ExternalID == "FT-6" {
				t.Errorf("giao dịch FT-6 còn sau khi xoá đơn")
			}
		}
	})
}

func paymentWebhookReqBody(studioID, txID string, amount int64, content string, at time.Time) string {
	b, _ := json.Marshal(map[string]any{
		"studioId": studioID, "transactionId": txID, "amount": amount, "content": content,
		"occurredAt": at.Format(time.RFC3339),
	})
	return string(b)
}

func signPaymentBody(key []byte, body string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestPaymentWebhookHTTP(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		order, _ := mkPayOrder(t, f.repo(), e.owner, e.sess, "DH-AAAA2222", 70000)
		key := []byte("khoa-webhook-thanh-toan-thu-0123456789")
		body := paymentWebhookReqBody(e.owner, "WH-1", 70000, "Thanh toan DH-AAAA2222", t0.Add(time.Minute))

		// Thiếu khoá: 501 not_configured, không nhận bừa.
		r := e.guest().do("POST", "/v1/payment-webhook", body, "X-Payment-Signature", signPaymentBody(key, body))
		if r.status != 501 || r.code(t) != "not_configured" {
			t.Fatalf("thiếu khoá: %d %s", r.status, r.body)
		}
		e.h.d.WebhookKey = key

		// Thiếu/sai chữ ký: 401 invalid_signature.
		if r := e.guest().do("POST", "/v1/payment-webhook", body); r.status != 401 || r.code(t) != "invalid_signature" {
			t.Errorf("thiếu chữ ký: %d %s", r.status, r.body)
		}
		if r := e.guest().do("POST", "/v1/payment-webhook", body, "X-Payment-Signature", signPaymentBody([]byte("khoa-sai-khoa-sai"), body)); r.status != 401 {
			t.Errorf("sai chữ ký: %d %s", r.status, r.body)
		}
		if r := e.guest().do("POST", "/v1/payment-webhook", body+" ", "X-Payment-Signature", signPaymentBody(key, body)); r.status != 401 {
			t.Errorf("thân đổi sau khi ký: %d %s", r.status, r.body)
		}
		// Chữ ký có tiền tố sha256= vẫn nhận (kiểm ở lượt hợp lệ bên dưới).
		sig := signPaymentBody(key, body)

		// Body quá lớn: 413 payload_too_large (kiểm trước chữ ký).
		big := strings.Repeat("x", maxPaymentWebhookBodyBytes+10)
		if r := e.guest().do("POST", "/v1/payment-webhook", big, "X-Payment-Signature", sig); r.status != 413 || r.code(t) != "payload_too_large" {
			t.Errorf("body lớn: %d %s", r.status, r.body)
		}

		// JSON hỏng/trường lạ: 400 invalid_input.
		badBody := `{"studioId":"` + e.owner + `","transactionId":"WH-BAD","amount":1000,"content":"x","occurredAt":"2026-01-01T00:00:00Z","extra":1}`
		if r := e.guest().do("POST", "/v1/payment-webhook", badBody, "X-Payment-Signature", signPaymentBody(key, badBody)); r.status != 400 || r.code(t) != "invalid_input" {
			t.Errorf("trường lạ: %d %s", r.status, r.body)
		}

		// Studio không tồn tại: 404, không lộ gì.
		unknown := paymentWebhookReqBody(ids.New(), "WH-X", 70000, "DH-AAAA2222", t0.Add(time.Minute))
		if r := e.guest().do("POST", "/v1/payment-webhook", unknown, "X-Payment-Signature", signPaymentBody(key, unknown)); r.status != 404 {
			t.Errorf("studio lạ: %d %s", r.status, r.body)
		}

		// Chữ ký đúng: tạo giao dịch, khớp đơn, đánh dấu đã nhận tiền.
		r = e.guest().do("POST", "/v1/payment-webhook", body, "X-Payment-Signature", "sha256="+sig)
		if r.status != 201 {
			t.Fatalf("webhook hợp lệ: %d %s", r.status, r.body)
		}
		var out paymentWebhookResponse
		r.into(t, &out)
		if !out.Accepted || out.Duplicate || out.Status != PaymentOutcomeMatched || out.OrderCode != "DH-AAAA2222" || out.PaymentID == "" {
			t.Errorf("kết quả webhook sai: %+v", out)
		}
		got, err := f.repo().PhotoOrder(context.Background(), e.owner, order.ShareID, order.ID)
		if err != nil || !got.Paid || got.PaidAmount == nil || *got.PaidAmount != 70000 || got.Status != OrderConfirmed {
			t.Errorf("đơn sau webhook: %+v %v", got, err)
		}
		// Phát lại cùng payload: 200 duplicate, không nhân bản, không đổi đơn.
		r = e.guest().do("POST", "/v1/payment-webhook", body, "X-Payment-Signature", sig)
		if r.status != 200 {
			t.Fatalf("phát lại webhook: %d %s", r.status, r.body)
		}
		var replay paymentWebhookResponse
		r.into(t, &replay)
		if !replay.Accepted || !replay.Duplicate || replay.Reason != reasonAlreadyImported {
			t.Errorf("phát lại sai: %+v", replay)
		}
		if got2, _ := f.repo().PhotoOrder(context.Background(), e.owner, order.ShareID, order.ID); len(got2.History) != 2 {
			t.Errorf("phát lại thêm lịch sử: %+v", got2.History)
		}
		if list := findPayment(t, f.repo(), e.owner, PaymentFilterAll); len(list) != 1 {
			t.Errorf("phát lại nhân bản giao dịch: %d", len(list))
		}
		// Đơn đã trả: webhook khác mã cho cùng đơn ghi unmatched, không gán lần nữa.
		body2 := paymentWebhookReqBody(e.owner, "WH-2", 70000, "DH-AAAA2222 lan hai", t0.Add(2*time.Minute))
		r = e.guest().do("POST", "/v1/payment-webhook", body2, "X-Payment-Signature", signPaymentBody(key, body2))
		if r.status != 201 {
			t.Fatalf("webhook đơn đã trả: %d %s", r.status, r.body)
		}
		r.into(t, &out)
		if out.Status != PaymentOutcomeNotFound || out.Reason != reasonOrderAlreadyPaid || out.OrderCode != "DH-AAAA2222" {
			t.Errorf("webhook đơn đã trả sai: %+v", out)
		}

		// Giới hạn tần suất: sau maxPaymentWebhookPerWindow lượt thì 429 có Retry-After.
		limited := false
		for i := 0; i < maxPaymentWebhookPerWindow+2; i++ {
			rr := e.guest().do("POST", "/v1/payment-webhook", body, "X-Payment-Signature", sig)
			if rr.status == 429 {
				limited = rr.header.Get("Retry-After") != "" && rr.code(t) == "rate_limited"
				break
			}
		}
		if !limited {
			t.Errorf("webhook không bị giới hạn tần suất")
		}
	})
}

func TestPhotoPaymentsHTTP(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		owner := e.as(e.owner)
		other := e.as(f.user(t))
		// Thiếu đăng nhập: 401.
		if r := e.guest().do("GET", "/v1/me/photo-payments", ""); r.status != 401 {
			t.Errorf("thiếu đăng nhập: %d", r.status)
		}
		a, shA := mkPayOrder(t, f.repo(), e.owner, e.sess, "DH-AAAA2222", 105000)
		b, _ := mkPayOrder(t, f.repo(), e.owner, e.sess, "DH-BBBB3333", 60000)
		d, _ := mkPayOrder(t, f.repo(), e.owner, e.sess, "DH-DDDD5555", 30000)
		otherOwner := f.user(t)
		otherOrder, _ := mkPayOrder(t, f.repo(), otherOwner, f.session(t, otherOwner), "DH-CCCC4444", 20000)
		_ = otherOrder

		csv := "Ngày giao dịch,Số tiền,Nội dung,Mã giao dịch\n" +
			"02/01/2026 09:00:00,\"105.000 đ\",\"Chuyen khoan dh - aaaa2222\",FT-001\n" +
			"02/01/2026 09:01:00,50000,DH-BBBB3333 thieu,FT-002\n" +
			"02/01/2026 09:02:00,20000,DH-CCCC4444 studio khac,FT-003\n" +
			"02/01/2026 09:03:00,abc,DH-AAAA2222,FT-BAD\n"
		body, _ := json.Marshal(map[string]any{"csv": csv, "apply": false})

		var prev paymentImportPayload
		owner.want(200, "POST", "/v1/me/photo-payments/import", string(body)).into(t, &prev)
		if !prev.DryRun || prev.Applied || prev.Total != 4 || prev.Matched != 1 || prev.Underpaid != 1 || prev.NotFound != 1 || prev.Invalid != 1 ||
			prev.Imported != 0 || len(prev.Rows) != 4 {
			t.Errorf("xem trước HTTP sai: %+v", prev)
		}
		if prev.Rows[0].Line != 2 || prev.Rows[0].Status != PaymentOutcomeMatched || prev.Rows[0].OrderCode != "DH-AAAA2222" || !prev.Rows[0].WouldImport {
			t.Errorf("dòng xem trước 1 sai: %+v", prev.Rows[0])
		}
		if prev.Rows[3].Status != PaymentOutcomeInvalid || prev.Rows[3].Reason != "bad_amount" || prev.Rows[3].Line != 5 {
			t.Errorf("dòng lỗi sai: %+v", prev.Rows[3])
		}
		if o, _ := f.repo().PhotoOrder(context.Background(), e.owner, shA.ID, a.ID); o.Paid {
			t.Error("xem trước đã đánh dấu đơn đã trả")
		}

		// Áp dụng.
		body, _ = json.Marshal(map[string]any{"csv": csv, "apply": true})
		var app paymentImportPayload
		owner.want(200, "POST", "/v1/me/photo-payments/import", string(body)).into(t, &app)
		if !app.Applied || app.DryRun || app.Matched != 1 || app.Imported != 3 || app.Invalid != 1 {
			t.Errorf("áp dụng HTTP sai: %+v", app)
		}
		if o, _ := f.repo().PhotoOrder(context.Background(), e.owner, shA.ID, a.ID); !o.Paid || o.PaidAmount == nil || *o.PaidAmount != 105000 || o.Status != OrderConfirmed {
			t.Errorf("đơn A sau áp dụng: %+v", o)
		}
		// Nhập lại cùng tệp: không ghi thêm, trùng đã nhập bị bỏ qua.
		var again paymentImportPayload
		owner.want(200, "POST", "/v1/me/photo-payments/import", string(body)).into(t, &again)
		if again.Imported != 0 || again.Duplicate != 3 || again.Skipped != 3 || again.Matched != 0 {
			t.Errorf("nhập lại HTTP sai: %+v", again)
		}

		// Danh sách + bộ lọc.
		var list struct {
			Payments []paymentPayload `json:"payments"`
		}
		owner.want(200, "GET", "/v1/me/photo-payments", "").into(t, &list)
		if len(list.Payments) != 3 {
			t.Fatalf("danh sách tất cả: %d", len(list.Payments))
		}
		var matchedList struct {
			Payments []paymentPayload `json:"payments"`
		}
		owner.want(200, "GET", "/v1/me/photo-payments?status=matched", "").into(t, &matchedList)
		if len(matchedList.Payments) != 1 || matchedList.Payments[0].ExternalID != "FT-001" || matchedList.Payments[0].OrderCode != "DH-AAAA2222" {
			t.Errorf("lọc đã khớp: %+v", matchedList.Payments)
		}
		if strings.Contains(owner.want(200, "GET", "/v1/me/photo-payments", "").body, e.owner) {
			t.Error("danh sách lộ ownerID")
		}
		var unmatchedList struct {
			Payments []paymentPayload `json:"payments"`
		}
		owner.want(200, "GET", "/v1/me/photo-payments?status=unmatched", "").into(t, &unmatchedList)
		if len(unmatchedList.Payments) != 2 {
			t.Errorf("lọc chưa khớp: %d", len(unmatchedList.Payments))
		}
		var dupList struct {
			Payments []paymentPayload `json:"payments"`
		}
		owner.want(200, "GET", "/v1/me/photo-payments?status=duplicate", "").into(t, &dupList)
		if len(dupList.Payments) != 0 {
			t.Errorf("lọc trùng: %d", len(dupList.Payments))
		}
		owner.want(400, "GET", "/v1/me/photo-payments?status=rac", "")
		owner.want(400, "GET", "/v1/me/photo-payments?limit=-1", "")

		// Người khác chỉ thấy studio của họ (rỗng).
		var otherList struct {
			Payments []paymentPayload `json:"payments"`
		}
		other.want(200, "GET", "/v1/me/photo-payments", "").into(t, &otherList)
		if len(otherList.Payments) != 0 {
			t.Errorf("người khác thấy giao dịch của studio: %+v", otherList.Payments)
		}

		// Đơn chờ thanh toán của studio.
		var awaiting struct {
			Orders []awaitingOrderPayload `json:"orders"`
		}
		owner.want(200, "GET", "/v1/me/photo-payments/orders", "").into(t, &awaiting)
		if len(awaiting.Orders) != 2 {
			t.Errorf("đơn chờ thanh toán: %+v", awaiting.Orders)
		}
		for _, ao := range awaiting.Orders {
			if ao.ID == a.ID {
				t.Errorf("đơn đã trả vẫn nằm trong danh sách chờ: %+v", ao)
			}
		}

		// Gắn thủ công giao dịch FT-003 (20.000 đ, chưa khớp) vào đơn B.
		var ft3 paymentPayload
		for _, p := range unmatchedList.Payments {
			if p.ExternalID == "FT-003" {
				ft3 = p
			}
		}
		if ft3.ID == "" {
			t.Fatal("thiếu giao dịch FT-003")
		}
		var matched struct {
			Payment paymentPayload    `json:"payment"`
			Order   ownerOrderPayload `json:"order"`
		}
		if r := owner.do("POST", "/v1/me/photo-payments/"+ft3.ID+"/match", fmt.Sprintf(`{"orderId":%q}`, b.ID)); r.status != 200 {
			t.Fatalf("gắn thủ công: %d %s\nlog: %s", r.status, r.body, e.logs.String())
		} else {
			r.into(t, &matched)
		}
		if matched.Payment.MatchStatus != PaymentMatched || matched.Payment.MatchMethod != "manual" || matched.Order.ID != b.ID ||
			!matched.Order.Paid || matched.Order.PaidAmount == nil || *matched.Order.PaidAmount != 20000 {
			t.Errorf("gắn thủ công HTTP sai: %+v", matched)
		}
		// Gắn lần hai / đơn đã có giao dịch: 409 payment_state.
		if r := owner.do("POST", "/v1/me/photo-payments/"+ft3.ID+"/match", fmt.Sprintf(`{"orderId":%q}`, d.ID)); r.status != 409 || r.code(t) != "payment_state" {
			t.Errorf("gắn lại: %d %s", r.status, r.body)
		}
		// Thiếu orderId: 400. Người khác gắn giao dịch của studio: 404.
		owner.want(400, "POST", "/v1/me/photo-payments/"+ft3.ID+"/match", `{}`)
		if r := other.do("POST", "/v1/me/photo-payments/"+ft3.ID+"/match", fmt.Sprintf(`{"orderId":%q}`, otherOrder.ID)); r.status != 404 {
			t.Errorf("người khác gắn giao dịch: %d %s", r.status, r.body)
		}
		if r := other.do("POST", "/v1/me/photo-payments/"+ft3.ID+"/match", fmt.Sprintf(`{"orderId":%q}`, d.ID)); r.status != 404 {
			t.Errorf("người khác gắn đơn: %d %s", r.status, r.body)
		}

		// CSV rỗng / thiếu / body quá lớn / trường lạ: 400 invalid_input.
		for _, bad := range []string{
			`{"csv":"","apply":true}`,
			`{"csv":"   ","apply":false}`,
			`{"csv":"a","apply":false,"extra":1}`,
			`{"csv":"` + strings.Repeat("x", maxPaymentImportBodyBytes) + `","apply":false}`,
			`{}`,
		} {
			if r := owner.do("POST", "/v1/me/photo-payments/import", bad); r.status != 400 || r.code(t) != "invalid_input" {
				t.Errorf("import xấu: %d %s", r.status, r.body)
			}
		}
		owner.want(400, "POST", "/v1/me/photo-payments/import", `{"csv":"x"}`, "Content-Type", "text/plain")

		// Bỏ xác nhận nhận tiền trên đơn B gỡ giao dịch khỏi trạng thái đã khớp.
		owner.want(200, "PUT", "/v1/shares/"+b.ShareID+"/photo-orders/"+b.ID+"/paid", `{"paid":false}`)
		var afterMatched struct {
			Payments []paymentPayload `json:"payments"`
		}
		owner.want(200, "GET", "/v1/me/photo-payments?status=matched", "").into(t, &afterMatched)
		if len(afterMatched.Payments) != 1 || afterMatched.Payments[0].ExternalID != "FT-001" {
			t.Errorf("sau khi bỏ xác nhận: %+v", afterMatched.Payments)
		}
	})
}
