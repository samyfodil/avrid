package page

import (
	"image"
	"os"
	"testing"
)

// ink counts the pixels of r in img that are not white.
func ink(img *image.RGBA, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if c := img.RGBAAt(x, y); c.R != 255 || c.G != 255 || c.B != 255 {
				n++
			}
		}
	}
	return n
}

func TestCJKFallback(t *testing.T) {
	reg, err := os.ReadFile("/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc")
	if err != nil {
		t.Skip("no Noto Sans CJK:", err)
	}
	src := []byte(`<body style="margin:0;font:20px sans-serif">漢字かな<b>漢字</b>`)
	area := image.Rect(0, 0, 160, 30)
	// Without the font, the face's missing glyph boxes take the glyphs'
	// places.
	blank, err := Load(src, Options{Width: 200, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer blank.Close()
	boxes := ink(blank.Image(), area)
	for range 2 {
		p, err := Load(src, Options{Width: 200, Height: 40, CJKFonts: [2][]byte{reg}})
		if err != nil {
			t.Fatal(err)
		}
		n := ink(p.Image(), area)
		same := string(p.Image().Pix) == string(blank.Image().Pix)
		p.Close()
		if same || n <= boxes {
			t.Fatalf("with the font, %d pixels drawn, %d without", n, boxes)
		}
	}
}
