package notify

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"

	"github.com/hauph/camera/backend/internal/mail"
)

type kv struct {
	Label, Value string
}

type paymentDoc struct {
	Title  string
	Rows   []kv
	VietQR string
}

// doc là một lá thư dựng từ cùng dữ liệu cho cả bản chữ và bản HTML. Mọi nội dung
// người dùng nhập chỉ đi vào các trường dưới dạng chuỗi thường để html/template
// tự escape; không trường nào là template.HTML.
type doc struct {
	Lang       string
	Subject    string
	Title      string
	Intro      []string
	Code       string
	Rows       []kv
	ItemsTitle string
	Items      []string
	Payment    *paymentDoc
	NoteLabel  string
	Note       string
	Footer     string
}

var htmlMail = template.Must(template.New("notify").Parse(`<!doctype html>
<html lang="{{.Lang}}"><body style="margin:0;padding:24px;font-family:-apple-system,Helvetica,Arial,sans-serif;font-size:16px;line-height:1.5;color:#1c1c1e;background:#ffffff">
<h1 style="font-size:20px;margin:0 0 16px">{{.Title}}</h1>
{{range .Intro}}<p style="margin:0 0 16px">{{.}}</p>
{{end}}{{if .Code}}<p style="margin:0 0 16px;font-family:Menlo,monospace;font-size:22px;font-weight:600;letter-spacing:2px">{{.Code}}</p>
{{end}}{{if .Rows}}<table style="border-collapse:collapse;margin:0 0 16px;width:100%">{{range .Rows}}<tr><td style="padding:4px 12px 4px 0;color:#6c6c70;vertical-align:top;white-space:pre-line">{{.Label}}</td><td style="padding:4px 0;white-space:pre-line">{{.Value}}</td></tr>{{end}}</table>
{{end}}{{if .Items}}<p style="margin:0 0 8px;font-weight:600">{{.ItemsTitle}}</p>
<ul style="margin:0 0 16px;padding-left:20px">{{range .Items}}<li>{{.}}</li>{{end}}</ul>
{{end}}{{if .Payment}}<div style="margin:0 0 16px;padding:12px 16px;background:#f5f5f7;border-radius:8px">
<p style="margin:0 0 8px;font-weight:600">{{.Payment.Title}}</p>
<table style="border-collapse:collapse;width:100%">{{range .Payment.Rows}}<tr><td style="padding:2px 12px 2px 0;color:#6c6c70;vertical-align:top;white-space:pre-line">{{.Label}}</td><td style="padding:2px 0;white-space:pre-line">{{.Value}}</td></tr>{{end}}</table>
{{if .Payment.VietQR}}<p style="margin:8px 0 0;word-break:break-all;font-family:Menlo,monospace;font-size:12px">VietQR (EMVCo): {{.Payment.VietQR}}</p>
{{end}}</div>
{{end}}{{if .Note}}<p style="margin:0 0 16px"><strong>{{.NoteLabel}}</strong> <span style="white-space:pre-line">{{.Note}}</span></p>
{{end}}{{if .Footer}}<p style="margin:0;font-size:14px;color:#6c6c70;white-space:pre-line">{{.Footer}}</p>
{{end}}</body></html>
`))

func (d doc) text() string {
	parts := []string{d.Title}
	if len(d.Intro) > 0 {
		parts = append(parts, strings.Join(d.Intro, "\n"))
	}
	if d.Code != "" {
		parts = append(parts, d.Code)
	}
	if len(d.Rows) > 0 {
		var b strings.Builder
		for i, r := range d.Rows {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(r.Label + ": " + r.Value)
		}
		parts = append(parts, b.String())
	}
	if len(d.Items) > 0 {
		parts = append(parts, d.ItemsTitle+"\n- "+strings.Join(d.Items, "\n- "))
	}
	if d.Payment != nil {
		var b strings.Builder
		b.WriteString(d.Payment.Title)
		for _, r := range d.Payment.Rows {
			b.WriteString("\n" + r.Label + ": " + r.Value)
		}
		if d.Payment.VietQR != "" {
			b.WriteString("\nVietQR (EMVCo): " + d.Payment.VietQR)
		}
		parts = append(parts, b.String())
	}
	if d.Note != "" {
		parts = append(parts, d.NoteLabel+": "+d.Note)
	}
	if d.Footer != "" {
		parts = append(parts, d.Footer)
	}
	return strings.Join(parts, "\n\n") + "\n"
}

func (d doc) message(to string) (*mail.Message, error) {
	if d.Lang != "en" {
		d.Lang = "vi"
	}
	var html bytes.Buffer
	if err := htmlMail.Execute(&html, d); err != nil {
		return nil, fmt.Errorf("dựng thư: %w", err)
	}
	return &mail.Message{To: to, Subject: cleanSubject(d.Subject), Text: d.text(), HTML: html.String()}, nil
}
