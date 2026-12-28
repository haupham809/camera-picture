// Package clients chuẩn hoá dữ liệu sổ khách hàng trước khi lưu.
//
// Luật nằm ở đây chứ trong handler để mọi nơi ghi khách (HTTP hôm nay, đường nhập
// sau này) lưu cùng một dạng. Điện thoại cũng có bản kiểm tra nhẹ trước khi gửi,
// nhưng server mới là bên phán quyết.
package clients

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxNameRunes  = 120
	MaxPhoneRunes = 40
	MaxEmailRunes = 254
	MaxNoteRunes  = 2000
)

// Input là dữ liệu đã chuẩn hoá để lưu. Trường vắng để chuỗi rỗng.
type Input struct {
	Name  string
	Phone string
	Email string
	Note  string
}

// Normalize kiểm tra và chuẩn hoá một bản ghi khách. Ghi chú và liên hệ có thể
// rỗng; tên thì bắt buộc. Không cắt HTML vì đây là văn bản thuần: giao diện dùng
// Text (không render HTML), còn API luôn trả JSON kèm nosniff.
func Normalize(name, phone, email, note string) (Input, error) {
	for _, v := range []string{name, phone, email, note} {
		if !utf8.ValidString(v) || strings.ContainsRune(v, 0) {
			return Input{}, errors.New("dữ liệu chứa ký tự không hợp lệ")
		}
	}

	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return Input{}, errors.New("tên khách không được rỗng")
	}
	if utf8.RuneCountInString(name) > MaxNameRunes {
		return Input{}, fmt.Errorf("tên khách dài tối đa %d ký tự", MaxNameRunes)
	}

	phone, err := normalizePhone(phone)
	if err != nil {
		return Input{}, err
	}

	email, err = normalizeEmail(email)
	if err != nil {
		return Input{}, err
	}

	note = strings.ReplaceAll(note, "\r\n", "\n")
	note = strings.ReplaceAll(note, "\r", "\n")
	note = strings.TrimSpace(note)
	if err := checkNote(note); err != nil {
		return Input{}, err
	}
	if utf8.RuneCountInString(note) > MaxNoteRunes {
		return Input{}, fmt.Errorf("ghi chú dài tối đa %d ký tự", MaxNoteRunes)
	}

	return Input{Name: name, Phone: phone, Email: email, Note: note}, nil
}

// normalizePhone nhận các cách ghi phổ biến của Việt Nam và quốc tế:
// "+84 912 345 678", "0912.345.678", "(028) 3822 1234", "090-123-4567".
// Lưu dạng gọn không khoảng trắng/dấu ngăn để tìm kiếm ổn định; vẫn giữ số 0
// đầu và dấu + quốc tế, không tự thay +84 thành 0 (đổi số của người dùng).
func normalizePhone(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if utf8.RuneCountInString(raw) > MaxPhoneRunes {
		return "", errors.New("số điện thoại quá dài")
	}
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+':
			b.WriteRune(r)
		case r == '-' || r == ' ' || r == '.' || r == '(' || r == ')':
			// Định dạng hiển thị phổ biến, bỏ khi lưu.
		default:
			return "", errors.New("số điện thoại chỉ gồm chữ số và các dấu + - . ( )")
		}
	}
	out := b.String()
	if strings.HasPrefix(out, "+") {
		rest := out[1:]
		if rest == "" || strings.Contains(rest, "+") {
			return "", errors.New("số điện thoại không hợp lệ")
		}
		out = "+" + rest
	} else if strings.Contains(out, "+") {
		return "", errors.New("số điện thoại không hợp lệ")
	}
	digits := strings.TrimPrefix(out, "+")
	if len(digits) < 7 || len(digits) > 15 {
		return "", errors.New("số điện thoại phải có từ 7 đến 15 chữ số")
	}
	return out, nil
}

func normalizeEmail(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return "", nil
	}
	if len(raw) > MaxEmailRunes {
		return "", errors.New("email quá dài")
	}
	if strings.ContainsAny(raw, " \t\r\n<>(),;:") {
		return "", errors.New("email không hợp lệ")
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil || addr.Name != "" || addr.Address != raw {
		return "", errors.New("email không hợp lệ")
	}
	at := strings.LastIndexByte(raw, '@')
	if at <= 0 || at == len(raw)-1 {
		return "", errors.New("email không hợp lệ")
	}
	domain := raw[at+1:]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", errors.New("email không hợp lệ")
	}
	return raw, nil
}

func checkNote(note string) error {
	for _, r := range note {
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) {
			return errors.New("ghi chú chứa ký tự điều khiển không hợp lệ")
		}
	}
	return nil
}
