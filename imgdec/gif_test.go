package imgdec

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

func checkGIF(t *testing.T, name string, src []byte) {
	t.Helper()
	want, err := gifOracle(src)
	if err != nil {
		t.Fatalf("%s: image/gif: %v", name, err)
	}
	got, err := ours(t, src, true)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if d, at := maxDiff(got, want); d != 0 {
		t.Errorf("%s: differs from image/gif: %s", name, at)
	}
}

func TestGIFCorpus(t *testing.T) {
	files, _ := filepath.Glob("../testdata/images/gif/*.gif")
	if len(files) == 0 {
		t.Fatal("no corpus")
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		checkGIF(t, filepath.Base(f), src)
	}
}

func randomPalette(r *rand.Rand, n int) color.Palette {
	p := make(color.Palette, n)
	for i := range p {
		p[i] = color.RGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), 255}
	}
	return p
}

// TestGIFEncoded checks GIFs written by image/gif: palette sizes, sizes that
// make every LZW code width appear, transparency, local color tables and
// frames offset inside a larger screen.
func TestGIFEncoded(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, n := range []int{2, 3, 4, 16, 100, 256} {
		for _, sz := range [][2]int{{1, 1}, {17, 9}, {64, 64}, {300, 200}} {
			pal := randomPalette(r, n)
			trans := -1
			if n > 2 && r.IntN(2) == 0 {
				trans = r.IntN(n)
				pal[trans] = color.RGBA{}
			}
			frame := image.NewPaletted(image.Rect(0, 0, sz[0], sz[1]), pal)
			for i := range frame.Pix {
				// Runs and noise, so the LZW table fills and resets.
				if r.IntN(4) == 0 {
					frame.Pix[i] = uint8(r.IntN(n))
				} else if i > 0 {
					frame.Pix[i] = frame.Pix[i-1]
				}
			}
			g := &gif.GIF{Image: []*image.Paletted{frame}, Delay: []int{0}}
			if trans >= 0 {
				g.Disposal = []byte{gif.DisposalNone}
			}
			if n == 16 {
				// A frame inside a bigger screen, with its own palette.
				frame.Rect = frame.Rect.Add(image.Pt(5, 3))
				g.Config = image.Config{ColorModel: randomPalette(r, 8), Width: sz[0] + 9, Height: sz[1] + 4}
			}
			var buf bytes.Buffer
			if err := gif.EncodeAll(&buf, g); err != nil {
				t.Fatal(err)
			}
			checkGIF(t, "encoded", buf.Bytes())
		}
	}
}
