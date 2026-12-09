package page

import (
	"image"
	"testing"
)

// TestSVGTextTransform checks text-transform on SVG text and tspans, as
// docker.com's diagram labels are set in uppercase: the text drawn and
// measured for text-anchor as Chrome draws its transformed text, with
// letter-spacing and word-spacing, capitalize seeing words across tspans.
func TestSVGTextTransform(t *testing.T) {
	const head = `<html style="scrollbar-width:none"><body style="margin:0;background:#fff">
<svg width="400" height="200" style="display:block;font:20px sans-serif">`
	const styled = head + `
<text x="200" y="40" text-anchor="middle" style="text-transform:uppercase;letter-spacing:1.3px">Ship anywhere</text>
<text x="390" y="80" text-anchor="end" style="text-transform:capitalize">hello <tspan>big</tspan>wide world</text>
<text x="10" y="120" style="text-transform:lowercase;word-spacing:6px">MIXED Case</text>
<text x="200" y="160" text-anchor="middle"><tspan style="text-transform:uppercase">up</tspan>down</text>
</svg>`
	const plain = head + `
<text x="200" y="40" text-anchor="middle" style="letter-spacing:1.3px">SHIP ANYWHERE</text>
<text x="390" y="80" text-anchor="end">Hello <tspan>Big</tspan>wide World</text>
<text x="10" y="120" style="word-spacing:6px">mixed case</text>
<text x="200" y="160" text-anchor="middle"><tspan>UP</tspan>down</text>
</svg>`
	got := viewport(openScrolled(t, styled, 400, 200))
	want := viewport(openScrolled(t, plain, 400, 200))
	if string(got.Pix) != string(want.Pix) {
		t.Error("transformed text drawn unlike its transformed source")
	}
	// The columns Chrome inks in each line.
	for i, c := range [][3]int{{40, 110, 290}, {80, 213, 389}, {120, 11, 117}, {160, 164, 237}} {
		x0, x1 := inkColumns(got, c[0]-25, c[0]+10)
		if x0 != c[1] || x1 != c[2] {
			t.Errorf("line %d inked in [%d, %d), Chrome [%d, %d)", i, x0, x1, c[1], c[2])
		}
	}
}

// inkColumns is the span of columns with a pixel whose red is darker
// than light gray in rows [y0, y1).
func inkColumns(img *image.RGBA, y0, y1 int) (int, int) {
	x0, x1 := img.Rect.Max.X, 0
	for y := y0; y < y1; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			if img.Pix[img.PixOffset(x, y)] < 200 {
				x0, x1 = min(x0, x), max(x1, x+1)
			}
		}
	}
	return x0, x1
}
