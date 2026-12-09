package html

import (
	"strings"
	"testing"

	"github.com/samyfodil/avrid/charset"
	"github.com/samyfodil/avrid/pagemem"
)

func TestDetectEncoding(t *testing.T) {
	m, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	scratch := pagemem.NewArena(m)
	pad := strings.Repeat("x", 1100)
	const meta = "<meta charset=windows-1251>"
	for _, c := range []struct {
		src, label string
		want       charset.Encoding
		bom        int
	}{
		{"\xef\xbb\xbf<meta charset=koi8-r>\xe9", "koi8-r", charset.UTF8, 3},
		{"\xff\xfe<\x00", "", charset.UTF16LE, 2},
		{"\xfe\xff\x00<", "", charset.UTF16BE, 2},
		{meta, "KOI8-R", charset.KOI8R, 0},
		{meta, "bogus", charset.Windows1251, 0},
		{meta, "", charset.Windows1251, 0},
		{"<!doctype html><html><head>" + meta, "", charset.Windows1251, 0},
		{`<meta charset=" windows-1251 ">`, "", charset.Windows1251, 0},
		{`<meta charset='&#x77;indows-1251'>`, "", charset.Windows1251, 0},
		{`<META CHARSET=windows-1251>`, "", charset.Windows1251, 0},
		{`<meta http-equiv=Content-Type content="text/html; charset=windows-1251">`, "", charset.Windows1251, 0},
		{`<meta content="text/html;charset = 'windows-1251'" http-equiv="content-type">`, "", charset.Windows1251, 0},
		{`<meta content="text/html; charset=windows-1251">`, "", charset.UTF8, 0},
		{`<meta http-equiv=refresh content="text/html; charset=windows-1251">`, "", charset.UTF8, 0},
		{`<meta charset content="charset=windows-1251">`, "", charset.UTF8, 0},
		{`<meta charset content="charset=windows-1251" http-equiv=content-type>`, "", charset.Windows1251, 0},
		{`<meta charset=bogus><meta charset=windows-1251>`, "", charset.Windows1251, 0},
		{`<meta charset=utf-16>` + "\xe9", "", charset.UTF8, 0},
		{`<meta charset=utf-16be>`, "", charset.UTF8, 0},
		{`<meta charset=x-user-defined>`, "", charset.Windows1252, 0},
		{`<meta charset=iso-2022-kr>`, "", charset.Replacement, 0},
		{"<title>" + pad + "</title>" + meta, "", charset.Windows1251, 0},
		{"<style>" + pad + "</style>" + meta, "", charset.Windows1251, 0},
		{"<!--" + pad + "-->" + meta, "", charset.Windows1251, 0},
		{pad + meta, "", charset.Windows1251, 0},
		{"<p>hi</p>" + meta, "", charset.Windows1251, 0},
		{"<noscript>" + meta + "</noscript>", "", charset.Windows1251, 0},
		{"<body><p>" + pad + "</p>" + meta, "", charset.UTF8, 0},
		{"<div>" + pad + "</div><title>x</title>" + meta, "", charset.UTF8, 0},
		{"<head></head>" + pad + meta, "", charset.UTF8, 0},
		{"<!-- " + meta + " -->", "", charset.UTF8, 0},
		{"<script>'" + meta + "'</script>", "", charset.UTF8, 0},
		{"<title>" + meta + "</title>", "", charset.UTF8, 0},
		{"<textarea>" + meta + "</textarea>", "", charset.UTF8, 0},
		{"<noembed>" + meta + "</noembed>", "", charset.UTF8, 0},
		{"<plaintext>" + meta, "", charset.UTF8, 0},
		{"caf\xc3\xa9", "", charset.UTF8, 0},
		{"caf\xe9", "", charset.Windows1252, 0},
		{"\r\n<meta\r\ncharset=windows-1251>", "", charset.Windows1251, 0},
	} {
		e, rest := DetectEncoding([]byte(c.src), c.label, scratch)
		if e != c.want || len(rest) != len(c.src)-c.bom {
			t.Errorf("DetectEncoding(%.60q, %q) = %v, %d bytes; want %v, %d", c.src, c.label, e, len(rest), c.want, len(c.src)-c.bom)
		}
	}
}

func TestContentCharset(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"text/html; charset=utf-8", "utf-8"},
		{"text/html;CHARSET=\"koi8-r\" x", "koi8-r"},
		{"charset='a b'", "a b"},
		{"charset='unclosed", ""},
		{"charsetx; charset=big5;", "big5"},
		{"charset", ""},
		{"charset=", ""},
		{"text/html", ""},
	} {
		if got := string(contentCharset([]byte(c.in))); got != c.want {
			t.Errorf("contentCharset(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}
