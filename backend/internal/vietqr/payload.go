// Package vietqr dựng mã VietQR (EMVCo / Napas 247) và ma trận QR để trang khách
// vẽ bằng canvas. Dùng chung cho đơn ảnh (TN-18) và đặt lịch có cọc (TN-22): phần
// dùng chung chỉ gồm chuẩn TLV/CRC và bộ mã hoá QR nội bộ, không gọi dịch vụ ngoài.
package vietqr

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

var (
	bankBINRe  = regexp.MustCompile(`^[0-9]{6}$`)
	accountRe  = regexp.MustCompile(`^[0-9]{6,19}$`)
	ErrInvalid = errors.New("dữ liệu VietQR không hợp lệ")
)

// Matrix là ma trận QR đơn giản để client vẽ: mỗi hàng là chuỗi '0'/'1'.
type Matrix struct {
	Size int      `json:"size"`
	Rows []string `json:"rows"`
}

// Snapshot mã hoá payload thành ma trận QR (mức sửa lỗi M).
func Snapshot(payload string) (Matrix, error) {
	code, err := qrEncode(payload)
	if err != nil {
		return Matrix{}, err
	}
	rows := make([]string, code.Size)
	for r := range code.Modules {
		var b strings.Builder
		b.Grow(code.Size)
		for _, dark := range code.Modules[r] {
			if dark {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows[r] = b.String()
	}
	return Matrix{Size: code.Size, Rows: rows}, nil
}

// CRC16CCITT là CRC-16/CCITT-FALSE: đa thức 0x1021, khởi tạo 0xFFFF, không đảo.
func CRC16CCITT(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func tlv(id, value string) (string, error) {
	if len(value) > 99 {
		return "", fmt.Errorf("%w: trường %s dài quá 99 byte", ErrInvalid, id)
	}
	return id + fmt.Sprintf("%02d", len(value)) + value, nil
}

func mustTLV(id, value string) string {
	s, err := tlv(id, value)
	if err != nil {
		panic(err)
	}
	return s
}

// MerchantNameASCII đổi tên chủ tài khoản sang ASCII hoa tối đa 25 ký tự cho
// trường 59 của VietQR; không có tên dùng nhãn chung.
func MerchantNameASCII(name string) string {
	s := strings.NewReplacer("đ", "d", "Đ", "D").Replace(name)
	s = norm.NFD.String(s)
	var b strings.Builder
	lastSpace := false
	for _, r := range strings.ToUpper(s) {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastSpace = false
		case r == ' ':
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) > 25 {
		out = strings.TrimSpace(out[:25])
	}
	if out == "" {
		return "THANH TOAN DON HANG"
	}
	return out
}

// BuildPayload dựng chuỗi EMVCo cho VietQR Napas 247: chuyển khoản vào tài khoản
// nội địa (BIN 6 chữ số), số tiền cố định và nội dung chuyển khoản. Trả ErrInvalid
// khi thiếu thông tin ngân hàng, số tiền <= 0 hoặc nội dung quá dài.
func BuildPayload(bankBIN, bankAccount, accountName string, amount int64, content string) (string, error) {
	if !bankBINRe.MatchString(bankBIN) || bankBIN == "000000" || !accountRe.MatchString(bankAccount) {
		return "", fmt.Errorf("%w: thiếu thông tin ngân hàng", ErrInvalid)
	}
	if amount <= 0 {
		return "", fmt.Errorf("%w: số tiền phải lớn hơn 0", ErrInvalid)
	}
	// 62.05 tối đa 99 byte ở TLV; chặn sớm cho nội dung do ta sinh (mã yêu cầu).
	if content == "" || len(content) > 50 {
		return "", fmt.Errorf("%w: nội dung chuyển khoản không hợp lệ", ErrInvalid)
	}
	beneficiary, err := tlv("00", bankBIN)
	if err != nil {
		return "", err
	}
	acct, err := tlv("01", bankAccount)
	if err != nil {
		return "", err
	}
	// Hoá đơn 38.01 không vượt 99 byte: 4 + 2 + 4 + 2 + BIN(6) + account(≤19) = 37.
	merchantAccount, err := tlv("38", mustTLV("00", "A000000727")+mustTLV("01", beneficiary+acct)+mustTLV("02", "QRIBFTTA"))
	if err != nil {
		return "", err
	}
	additional, err := tlv("62", mustTLV("05", content))
	if err != nil {
		return "", err
	}
	body := mustTLV("00", "01") +
		mustTLV("01", "12") +
		merchantAccount +
		mustTLV("53", "704") +
		mustTLV("54", strconv.FormatInt(amount, 10)) +
		mustTLV("58", "VN") +
		mustTLV("59", MerchantNameASCII(accountName)) +
		additional +
		"6304"
	crc := CRC16CCITT([]byte(body))
	return body + fmt.Sprintf("%04X", crc), nil
}
