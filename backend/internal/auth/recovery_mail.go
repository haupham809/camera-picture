package auth

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/mail"
)

// Thư KHÔNG BAO GIỜ chứa tên người dùng: tên do người đăng ký tự gõ, mà ai cũng đăng ký
// được bằng email của người khác. Chèn tên vào là cho họ viết nội dung lừa đảo dưới danh
// nghĩa hfoto. Mã cũng không nằm ở tiêu đề, vì các máy chủ thư ghi tiêu đề vào log.

type mailBody struct {
	Title      string
	Paragraphs []string
	Code       string
	Footer     string
}

var htmlMail = template.Must(template.New("mail").Parse(`<!doctype html>
<html lang="vi"><body style="margin:0;padding:24px;font-family:-apple-system,Helvetica,Arial,sans-serif;font-size:16px;line-height:1.5;color:#1c1c1e;background:#ffffff">
<h1 style="font-size:20px;margin:0 0 16px">{{.Title}}</h1>
{{range .Paragraphs}}<p style="margin:0 0 16px">{{.}}</p>
{{end}}{{if .Code}}<p style="margin:0 0 16px;font-family:Menlo,monospace;font-size:30px;font-weight:600;letter-spacing:4px">{{.Code}}</p>
{{end}}<p style="margin:0;font-size:14px;color:#6c6c70">{{.Footer}}</p>
</body></html>
`))

func render(to, subject string, b mailBody) (*mail.Message, error) {
	parts := append([]string{b.Title}, b.Paragraphs...)
	if b.Code != "" {
		// Mã đứng riêng một dòng: dễ chép, và iOS nhận ra để tự điền.
		parts = append(parts, b.Code)
	}
	parts = append(parts, b.Footer)

	var html bytes.Buffer
	if err := htmlMail.Execute(&html, b); err != nil {
		return nil, fmt.Errorf("dựng thư: %w", err)
	}
	return &mail.Message{
		To: to, Subject: subject, Text: strings.Join(parts, "\n\n") + "\n", HTML: html.String(),
	}, nil
}

func codeMessage(p CodePurpose, to, code string) (*mail.Message, error) {
	ttl := int(EmailCodeTTL / time.Minute)
	if p == PurposeVerify {
		return render(to, "Mã xác minh email hfoto", mailBody{
			Title: "Xác minh email",
			Paragraphs: []string{fmt.Sprintf(
				"Nhập mã xác minh này vào ứng dụng hfoto. Mã có hiệu lực trong %d phút và chỉ dùng được một lần.", ttl)},
			Code: code,
			Footer: "Nếu bạn không yêu cầu, hãy bỏ qua thư này và đừng đưa mã cho bất kỳ ai: " +
				"có người đang dùng email của bạn cho tài khoản của họ.",
		})
	}
	return render(to, "Mã đặt lại mật khẩu hfoto", mailBody{
		Title: "Đặt lại mật khẩu",
		Paragraphs: []string{fmt.Sprintf(
			"Nhập mã xác minh này vào ứng dụng hfoto để đặt mật khẩu mới. Mã có hiệu lực trong %d phút và chỉ dùng được một lần.", ttl)},
		Code: code,
		Footer: "Nếu bạn không yêu cầu, hãy bỏ qua thư này: mật khẩu vẫn giữ nguyên. " +
			"Đừng đưa mã cho bất kỳ ai, kể cả người tự nhận là nhân viên hfoto.",
	})
}

func passwordChangedMessage(to string, at time.Time) (*mail.Message, error) {
	return render(to, "Mật khẩu hfoto của bạn vừa được đổi", mailBody{
		Title: "Mật khẩu đã được đổi",
		Paragraphs: []string{
			"Mật khẩu tài khoản hfoto dùng email này vừa được đổi lúc " +
				at.UTC().Format("15:04 02/01/2006") + " (giờ UTC). Các thiết bị khác đã bị đăng xuất.",
		},
		Footer: "Nếu không phải bạn đổi, hãy mở ứng dụng, chọn \"Quên mật khẩu?\" để đặt lại ngay, " +
			"và đổi cả mật khẩu của hộp thư này.",
	})
}
