package page

import (
	"bytes"
	"os"
	"slices"
	"testing"
)

// TestWebFontRanges checks that a face whose unicode-range leaves out the
// space is fetched only once text with a character in its range is laid
// out in its family, as Chrome fetches it, and then draws that text as a
// face drawing every character would.
func TestWebFontRanges(t *testing.T) {
	const fonts = `@font-face{font-family:F;font-weight:400;src:url(ext.ttf);unicode-range:U+0100-024F}
@font-face{font-family:F;font-weight:400;src:url(greek.ttf);unicode-range:U+0370-03FF}
@font-face{font-family:F;font-weight:400;src:url(latin.ttf);unicode-range:U+0000-00FF}
@font-face{font-family:A;font-weight:400;src:url(all.ttf)}`
	ttf, err := os.ReadFile("../font/testdata/vary/robotovf.ttf")
	if err != nil {
		t.Fatal(err)
	}
	render := func(body string) ([]byte, []string) {
		var got []string
		res := func(u string, _ Kind) ([]byte, error) {
			got = append(got, u)
			return ttf, nil
		}
		p, err := Load([]byte(`<!doctype html><style>`+fonts+`body{margin:0;background:#fff}p{margin:0;font-size:16px;line-height:20px}</style>`+body), Options{Width: 200, MinHeight: 20, Resources: res})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		return bytes.Clone(p.Image().Pix), got
	}
	_, got := render(`<p style="font-family:F">Hamburg</p>`)
	if !slices.Contains(got, "/latin.ttf") || slices.Contains(got, "/ext.ttf") || slices.Contains(got, "/greek.ttf") {
		t.Errorf("Latin text fetched %q, want latin.ttf and neither ext.ttf nor greek.ttf", got)
	}
	ranged, got := render(`<p style="font-family:F">Hamburg ā</p>`)
	if !slices.Contains(got, "/ext.ttf") || slices.Contains(got, "/greek.ttf") {
		t.Errorf("text with ā fetched %q, want ext.ttf and not greek.ttf", got)
	}
	whole, _ := render(`<p style="font-family:A">Hamburg ā</p>`)
	if !bytes.Equal(ranged, whole) {
		t.Error("ā is not drawn in the face fetched for it")
	}
}
