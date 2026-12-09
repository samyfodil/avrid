package imgdec

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// decoded is an image as tests compare it: W*H premultiplied RGBA pixels.
type decoded struct {
	w, h int
	pix  []byte
}

func newArenas(t testing.TB, max int) (*pagemem.Arena, *pagemem.Arena, func()) {
	m, err := pagemem.New(max)
	if err != nil {
		t.Fatal(err)
	}
	return pagemem.NewArena(m), pagemem.NewArena(m), func() { m.Close() }
}

// ours decodes src with Decode, or with decode (which lets panics through)
// when raw is set, and checks the edge padding.
func ours(t testing.TB, src []byte, raw bool) (decoded, error) {
	out, scratch, done := newArenas(t, 1<<30)
	defer done()
	var img Image
	var err error
	if raw {
		img, err = decode(src, out, scratch, 1<<26)
	} else {
		img, err = Decode(src, out, scratch, 1<<26)
	}
	if err != nil {
		return decoded{}, err
	}
	w, h, s := int(img.W), int(img.H), img.Stride()
	all := out.Memory().Slice(img.Pix, uint32(s*(h+1)))
	pix := make([]byte, 4*w*h)
	for y := range h {
		copy(pix[4*w*y:4*w*(y+1)], all[s*y:])
		if !bytes.Equal(all[s*y+4*w:s*y+4*w+4], all[s*y+4*w-4:s*y+4*w]) {
			t.Errorf("row %d: last column not repeated", y)
		}
	}
	if !bytes.Equal(all[s*h:s*(h+1)], all[s*(h-1):s*h]) {
		t.Errorf("last row not repeated")
	}
	return decoded{w, h, pix}, nil
}

func premul(c, a uint8) uint8 { return uint8(div255(uint32(c) * uint32(a))) }

// oracle converts a standard library image to premultiplied RGBA the way
// avrid defines it: straight 8-bit color (16-bit samples cut to their high
// byte) times alpha, rounded.
func oracle(img image.Image) decoded {
	b := img.Bounds()
	d := decoded{b.Dx(), b.Dy(), make([]byte, 4*b.Dx()*b.Dy())}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			var c color.NRGBA
			switch m := img.(type) {
			case *image.NRGBA64:
				p := m.NRGBA64At(x, y)
				c = color.NRGBA{uint8(p.R >> 8), uint8(p.G >> 8), uint8(p.B >> 8), uint8(p.A >> 8)}
			case *image.Paletted:
				c = color.NRGBAModel.Convert(m.Palette[m.ColorIndexAt(x, y)]).(color.NRGBA)
			case *image.NRGBA:
				c = m.NRGBAAt(x, y)
			default:
				r, g, bl, a := img.At(x, y).RGBA()
				o := 4 * ((y-b.Min.Y)*d.w + x - b.Min.X)
				d.pix[o], d.pix[o+1], d.pix[o+2], d.pix[o+3] = uint8(r>>8), uint8(g>>8), uint8(bl>>8), uint8(a>>8)
				continue
			}
			o := 4 * ((y-b.Min.Y)*d.w + x - b.Min.X)
			d.pix[o], d.pix[o+1], d.pix[o+2], d.pix[o+3] = premul(c.R, c.A), premul(c.G, c.A), premul(c.B, c.A), c.A
		}
	}
	return d
}

// maxDiff is the largest per-channel difference, and where.
func maxDiff(a, b decoded) (int, string) {
	if a.w != b.w || a.h != b.h {
		return 256, fmt.Sprintf("size %dx%d vs %dx%d", a.w, a.h, b.w, b.h)
	}
	worst, at := 0, ""
	for i := range a.pix {
		d := int(a.pix[i]) - int(b.pix[i])
		if d < 0 {
			d = -d
		}
		if d > worst {
			worst, at = d, fmt.Sprintf("pixel (%d,%d) channel %d: %d vs %d", i/4%a.w, i/4/a.w, i%4, a.pix[i], b.pix[i])
		}
	}
	return worst, at
}

func TestPngSuite(t *testing.T) {
	files, err := filepath.Glob("../testdata/images/pngsuite/*.png")
	if err != nil || len(files) == 0 {
		t.Fatal("no PngSuite files", err)
	}
	valid, rejected := 0, 0
	for _, f := range files {
		name := filepath.Base(f)
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ours(t, src, true)
		if strings.HasPrefix(name, "x") {
			if err == nil {
				t.Errorf("%s: corrupt file decoded", name)
			} else {
				rejected++
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		std, _, err := image.Decode(bytes.NewReader(src))
		if err != nil {
			t.Errorf("%s: standard library: %v", name, err)
			continue
		}
		if d, at := maxDiff(got, oracle(std)); d != 0 {
			t.Errorf("%s: differs from image/png: %s", name, at)
			continue
		}
		valid++
	}
	t.Logf("PngSuite: %d valid images match image/png, %d corrupt images rejected", valid, rejected)
}

// gifOracle composites the standard library's first frame onto a
// transparent canvas of the logical screen size, as avrid does.
func gifOracle(src []byte) (decoded, error) {
	g, err := gif.DecodeAll(bytes.NewReader(src))
	if err != nil {
		return decoded{}, err
	}
	f := g.Image[0]
	w, h := max(g.Config.Width, f.Rect.Max.X), max(g.Config.Height, f.Rect.Max.Y)
	canvas := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(canvas, f.Rect, f, f.Rect.Min, draw.Src)
	return oracle(canvas), nil
}

// TestDecodeStraight checks that DecodeStraight gives the PngSuite images'
// colors as image/png gives them unpremultiplied, those of transparent
// pixels aside.
func TestDecodeStraight(t *testing.T) {
	files, err := filepath.Glob("../testdata/images/pngsuite/[^x]*.png")
	if err != nil || len(files) == 0 {
		t.Fatal("no PngSuite files", err)
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		std, _, err := image.Decode(bytes.NewReader(src))
		if err != nil {
			continue
		}
		out, scratch, done := newArenas(t, 1<<30)
		img, err := DecodeStraight(src, out, scratch, 1<<26)
		if err != nil {
			done()
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		pix := out.Memory().Slice(img.Pix, uint32(img.Stride()*int(img.H+1)))
		b := std.Bounds()
	rows:
		for y := range b.Dy() {
			for x := range b.Dx() {
				c := color.NRGBAModel.Convert(std.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
				p := pix[y*img.Stride()+4*x:][:4]
				if c.A == 0 && p[3] == 0 {
					continue
				}
				if p[0] != c.R || p[1] != c.G || p[2] != c.B || p[3] != c.A {
					t.Errorf("%s: pixel %d,%d is %v, image/png gives %v", filepath.Base(f), x, y, p, c)
					break rows
				}
			}
		}
		done()
	}
}
