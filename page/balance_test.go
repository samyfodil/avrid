package page

import (
	"bytes"
	"strings"
	"testing"
)

// TestTextWrapBalance checks that text-wrap: balance breaks lines where
// Chrome does: as many as wrapping takes, their room left over as even as
// can be, with more than one word on the last if it can, and up to six of
// them; and that text-wrap: nowrap does not wrap.
func TestTextWrapBalance(t *testing.T) {
	const words = "The quick brown fox jumps over the lazy dog while seven wizards quietly hex a jovial frog near ancient"
	seven := strings.Repeat("The quick brown fox jumps over the lazy dog ", 7)
	const balance = "text-wrap:balance;"
	cases := []struct{ name, wrap, style, balanced, broken string }{
		{"even room", balance, "", words, "The quick brown fox jumps over<br>the lazy dog while seven wizards<br>quietly hex a jovial frog near ancient"},
		{"no lone last word", balance, "font-size:30px;line-height:34px;letter-spacing:-1px",
			"The trusted foundation for the most innovative organizations",
			"The trusted foundation<br>for the most<br>innovative organizations"},
		{"centered", balance, "text-align:center", words, "The quick brown fox jumps over<br>the lazy dog while seven wizards<br>quietly hex a jovial frog near ancient"},
		{"more than six lines", balance, "width:150px", seven, seven},
		{"nowrap", "text-wrap:nowrap;", "", words, words},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			render := func(wrap, text string) []byte {
				src := `<body style="margin:0;font:16px/20px sans-serif"><div style="width:300px;` + wrap + c.style + `">` + text + `</div>`
				p, err := Load([]byte(src), Options{Width: 400, Height: 300})
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				return bytes.Clone(p.Image().Pix)
			}
			want := ""
			if c.name == "nowrap" {
				want = "white-space:nowrap;"
			}
			if !bytes.Equal(render(c.wrap, c.balanced), render(want, c.broken)) {
				t.Error("lines broken elsewhere")
			}
		})
	}
}
