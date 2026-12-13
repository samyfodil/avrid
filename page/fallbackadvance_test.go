package page

import (
	"strings"
	"testing"
)

// TestFallbackAdvances lays out runs of characters Liberation Sans lacks,
// which fallback draws in Noto Sans Arabic, Noto Sans, Noto Sans Math and
// DejaVu Sans, and bold monospace's in DejaVu Sans Mono, and checks each
// glyph's advance against Chrome 143's: the fonts' own widths, not whole
// pixels.
func TestFallbackAdvances(t *testing.T) {
	cases := []struct {
		id, c, font string
		want        float64
	}{
		{"dejavu", "❤", "16px 'Liberation Sans'", 13.40625},
		{"arabic", "٠", "16px 'Liberation Sans'", 4.7203125},
		{"letterlike", "℃", "16px 'Liberation Sans'", 15.9203125},
		{"math", "∰", "16px 'Liberation Sans'", 17.7765625},
		{"alnum", "\U0001d49c", "16px 'Liberation Sans'", 11.45625},
		{"arrow", "⇉", "16px 'Liberation Sans'", 12.7046875},
		{"mono", "☃", "bold 16px monospace", 9.6328125},
	}
	var b strings.Builder
	b.WriteString(`<body style="margin:0">`)
	for _, c := range cases {
		b.WriteString(`<div><span id=` + c.id + ` style="font:` + c.font + `">` + strings.Repeat(c.c, 10) + `</span></div>`)
	}
	p, err := Open([]byte(b.String()), Options{Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, c := range cases {
		if _, _, w, _, ok := p.ElementByID(c.id).Bounds(); !ok || w != 10*c.want {
			t.Errorf("%s: %v wide, want %v", c.id, w, 10*c.want)
		}
	}
}
