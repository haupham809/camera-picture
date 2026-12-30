package vietqr

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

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
			t.Fatalf("độ dài TLV %q: %v", s, err)
		}
		if len(s) < 4+n {
			t.Fatalf("giá trị TLV %q thiếu", id)
		}
		out[id] = s[4 : 4+n]
		s = s[4+n:]
	}
	return out
}

func TestCRC16(t *testing.T) {
	if got := CRC16CCITT([]byte("123456789")); got != 0x29B1 {
		t.Errorf("CRC16CCITT(123456789) = %04X, muốn 29B1", got)
	}
}

func TestBuildPayload(t *testing.T) {
	payload, err := BuildPayload("970436", "0123456789", "Nguyễn Văn Anh", 123000, "BK-AB12CD34")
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
	for id, want := range map[string]string{"00": "01", "01": "12", "53": "704", "54": "123000", "58": "VN", "59": "NGUYEN VAN ANH"} {
		if top[id] != want {
			t.Errorf("trường %s = %q, muốn %q", id, top[id], want)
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
	if add["05"] != "BK-AB12CD34" {
		t.Errorf("nội dung chuyển khoản = %q", add["05"])
	}

	p2, err := BuildPayload("970436", "0123456789", "Đặng Thị Bích-Hoà (Studio Ảnh)", 5000, "BK-ZZZZ9999")
	if err != nil {
		t.Fatal(err)
	}
	name := parseTLV(t, p2[:len(p2)-8])["59"]
	if len(name) > 25 || strings.ContainsAny(name, "Đđ") || name == "" {
		t.Errorf("tên merchant %q không đạt ASCII ≤ 25", name)
	}

	for _, bad := range []struct {
		bin, acct, name string
		amount          int64
		content         string
	}{
		{"", "0123456789", "A", 1000, "BK-AAAAAAAA"},
		{"970436", "", "A", 1000, "BK-AAAAAAAA"},
		{"970436", "0123456789", "A", 0, "BK-AAAAAAAA"},
		{"970436", "0123456789", "A", -1, "BK-AAAAAAAA"},
		{"970436", "0123456789", "A", 1000, ""},
		{"970436", "0123456789", "A", 1000, strings.Repeat("x", 60)},
		{"000000", "0123456789", "A", 1000, "BK-AAAAAAAA"},
	} {
		if _, err := BuildPayload(bad.bin, bad.acct, bad.name, bad.amount, bad.content); !errors.Is(err, ErrInvalid) {
			t.Errorf("BuildPayload %+v: muốn ErrInvalid, nhận %v", bad, err)
		}
	}
}

func TestSnapshot(t *testing.T) {
	m, err := Snapshot("HELLO")
	if err != nil {
		t.Fatal(err)
	}
	if m.Size < 21 || len(m.Rows) != m.Size || len(m.Rows[0]) != m.Size {
		t.Errorf("ma trận QR sai kích thước: %d %d", m.Size, len(m.Rows))
	}
	again, _ := Snapshot("HELLO")
	if fmt.Sprint(m) != fmt.Sprint(again) {
		t.Error("Snapshot phải tất định")
	}
	if _, err := Snapshot(strings.Repeat("x", 3000)); err == nil {
		t.Error("nội dung quá dài phải lỗi")
	}
}
