package gallery

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestGuestLang(t *testing.T) {
	cases := []struct{ header, want string }{
		{"", "vi"},
		{"vi", "vi"},
		{"vi-VN,vi;q=0.9,en-US;q=0.8", "vi"},
		{"en-US,en;q=0.9", "en"},
		{"en", "en"},
		{"fr-FR,fr;q=0.9,vi;q=0.8", "en"},
		{"en;q=0.5,vi;q=0.9", "vi"},
		{"vi;q=0, en;q=0.8", "en"},
		{"de-DE", "en"},
		{"*", "vi"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/g/x", nil)
		if c.header != "" {
			r.Header.Set("Accept-Language", c.header)
		}
		if got := guestLang(r); got != c.want {
			t.Errorf("Accept-Language %q: nhận %q, muốn %q", c.header, got, c.want)
		}
	}
}

func TestPageLanguageVariants(t *testing.T) {
	cases := []struct {
		name, doc, lang, title, label string
	}{
		{"index-vi", string(pageHTML), "vi", "Album ảnh", "Tất cả"},
		{"index-en", string(pageEN), "en", "Photo album", "All"},
		{"404-vi", string(notFoundHTML), "vi", "Không mở được album", "Đường link này"},
		{"404-en", string(notFoundEN), "en", "Could not open album", "This link is incorrect"},
	}
	for _, c := range cases {
		if !strings.Contains(c.doc, `<html lang="`+c.lang+`">`) {
			t.Errorf("%s: thiếu thẻ lang=%s", c.name, c.lang)
		}
		if !strings.Contains(c.doc, c.title) || !strings.Contains(c.doc, c.label) {
			t.Errorf("%s: thiếu câu chữ %q / %q", c.name, c.title, c.label)
		}
		if strings.Contains(c.doc, "{{") || strings.Contains(c.doc, "}}") {
			t.Errorf("%s: còn token chưa thay", c.name)
		}
		if c.lang == "en" {
			// Phần HTML tĩnh phải sạch chữ Việt; khối <style>/<script> nhúng CSS có chú
			// thích Việt và từ điển hai ngôn ngữ.
			static := regexp.MustCompile(`(?s)<(style|script)>.*?</(style|script)>`).ReplaceAllString(c.doc, "")
			if regexp.MustCompile(`[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐ]`).MatchString(static) {
				t.Errorf("%s: phần HTML tĩnh của bản en còn chữ Việt", c.name)
			}
		}
	}
}

// Cả hai bản ngôn ngữ dùng cùng một CSS và JS nên cùng hash CSP, và mọi khối
// nhúng phải khớp hash (không 'unsafe-inline').
func TestPageLanguageCSP(t *testing.T) {
	csp := pageCSP(nil)
	for name, doc := range map[string]string{
		"index-vi": string(pageHTML), "index-en": string(pageEN),
		"404-vi": string(notFoundHTML), "404-en": string(notFoundEN),
	} {
		for _, tag := range []string{"style", "script"} {
			for _, m := range regexp.MustCompile(`(?s)<`+tag+`>(.*?)</`+tag+`>`).FindAllStringSubmatch(doc, -1) {
				if !strings.Contains(csp, cspHash(m[1])) {
					t.Errorf("%s: khối <%s> không khớp hash CSP", name, tag)
				}
			}
		}
	}
	if !strings.Contains(pageCSP(nil), cspHash(appJS)) {
		t.Error("CSP thiếu hash của appJS (gồm i18n.js)")
	}
}

func TestPageServesByAcceptLanguage(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		sh := e.share("")
		g := e.guest()

		r := g.want(200, "GET", sh.URL, "")
		if r.header.Get("Content-Language") != "vi" || !strings.Contains(r.header.Get("Vary"), "Accept-Language") {
			t.Errorf("mặc định: Content-Language %q Vary %q", r.header.Get("Content-Language"), r.header.Get("Vary"))
		}
		if !strings.Contains(r.body, `<html lang="vi">`) || !strings.Contains(r.body, "Album ảnh") {
			t.Error("mặc định không phải bản tiếng Việt")
		}

		r = g.want(200, "GET", sh.URL, "", "Accept-Language", "en-US,en;q=0.9")
		if r.header.Get("Content-Language") != "en" {
			t.Errorf("en: Content-Language %q", r.header.Get("Content-Language"))
		}
		if !strings.Contains(r.body, `<html lang="en">`) || !strings.Contains(r.body, "<title>Photo album</title>") ||
			!strings.Contains(r.body, `id="filter-all" class="btn" type="button" aria-pressed="true">All</button>`) {
			t.Error("Accept-Language en không trả bản tiếng Anh")
		}
		if csp := r.header.Get("Content-Security-Policy"); !strings.Contains(csp, cspHash(appJS)) {
			t.Errorf("trang en thiếu hash CSP: %s", csp)
		}

		r = g.want(200, "GET", sh.URL, "", "Accept-Language", "vi-VN,vi;q=0.9,en;q=0.8")
		if r.header.Get("Content-Language") != "vi" || !strings.Contains(r.body, "<title>Album ảnh</title>") {
			t.Error("Accept-Language vi-VN không trả bản tiếng Việt")
		}

		r = g.want(200, "GET", sh.URL, "", "Accept-Language", "fr-FR,fr;q=0.9")
		if r.header.Get("Content-Language") != "en" || !strings.Contains(r.body, "<title>Photo album</title>") {
			t.Error("ngôn ngữ khác không rơi về tiếng Anh")
		}
	})
}

func TestNotFoundPageByAcceptLanguage(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		g := e.guest()
		r := g.want(404, "GET", e.srv.URL+"/g/rac", "", "Accept", "text/html", "Accept-Language", "en-US")
		if r.header.Get("Content-Language") != "en" || !strings.Contains(r.body, "Could not open album") {
			t.Errorf("404 en: %q %q", r.header.Get("Content-Language"), r.body)
		}
		r = g.want(404, "GET", e.srv.URL+"/g/rac", "", "Accept", "text/html")
		if r.header.Get("Content-Language") != "vi" || !strings.Contains(r.body, "Không mở được album") {
			t.Errorf("404 vi: %q %q", r.header.Get("Content-Language"), r.body)
		}
	})
}
