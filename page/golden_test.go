package page

import (
	"bytes"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/internal/refcpu"
)

var update = flag.Bool("update", false, "rewrite the golden PNGs under testdata/render/golden")

// goldenWidth is the viewport the reference pages render at.
const goldenWidth = 640

// rcpAreas are where a reference page draws with the modes Skia blends
// with the CPU's estimate of a reciprocal, which the goldens hold as an
// Intel CPU gives it and other CPUs give differently, as Chrome there does.
var rcpAreas = map[string][]image.Rectangle{
	// color-dodge and color-burn; hue, saturation, color and luminosity.
	"blend": {image.Rect(398, 8, 546, 78), image.Rect(242, 86, 546, 156)},
}

func goldenPages(t *testing.T) []string {
	pages, err := filepath.Glob("../testdata/render/*.html")
	if err != nil {
		t.Fatal(err)
	}
	return append(pages, "../testdata/sample.html")
}

// TestGolden renders each reference page and compares it pixel for pixel
// with the PNG committed under testdata/render/golden.
func TestGolden(t *testing.T) {
	for _, path := range goldenPages(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".html")
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			w := goldenWidth
			if name == "sample" {
				w = 800
			}
			p, err := Load(src, Options{Width: w, Resources: goldenResources(filepath.Dir(path))})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			golden := filepath.Join("../testdata/render/golden", name+".png")
			if *update {
				var buf bytes.Buffer
				if err := png.Encode(&buf, p.Image()); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			f, err := os.Open(golden)
			if err != nil {
				t.Fatalf("%v (run go test ./page -run TestGolden -update)", err)
			}
			defer f.Close()
			want, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			got := p.Image()
			if !refcpu.IntelRcp() {
				for _, r := range rcpAreas[name] {
					draw.Draw(got, r, want, r.Min, draw.Src)
				}
			}
			if err := samePixels(got, want); err != nil {
				out := filepath.Join(t.TempDir(), name+".png")
				if f, err := os.Create(out); err == nil {
					png.Encode(f, got)
					f.Close()
				}
				t.Errorf("%v; got %s", err, out)
			}
		})
	}
}

func samePixels(got *image.RGBA, want image.Image) error {
	if got.Rect.Size() != want.Bounds().Size() {
		return fmt.Errorf("size %v, golden %v", got.Rect.Size(), want.Bounds().Size())
	}
	diff, first := 0, image.Point{-1, -1}
	b := want.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, a := want.At(b.Min.X+x, b.Min.Y+y).RGBA()
			o := y*got.Stride + 4*x
			p := got.Pix[o : o+4 : o+4]
			if uint32(p[0]) != r>>8 || uint32(p[1]) != g>>8 || uint32(p[2]) != bl>>8 || uint32(p[3]) != a>>8 {
				if diff == 0 {
					first = image.Pt(x, y)
				}
				diff++
			}
		}
	}
	if diff > 0 {
		return fmt.Errorf("%d pixels differ, first at %v", diff, first)
	}
	return nil
}

// goldenResources loads images for the reference pages from their directory.
func goldenResources(dir string) func(url string, _ Kind) ([]byte, error) {
	return func(url string, _ Kind) ([]byte, error) {
		if strings.Contains(url, "..") || strings.Contains(url, "://") {
			return nil, fmt.Errorf("refused %q", url)
		}
		return os.ReadFile(filepath.Join(dir, url))
	}
}

// TestStreamedPaint renders each reference page again with a tall block
// appended, which makes its framebuffer big enough for paint to stream bands
// out instead of painting in place, and requires the same pixels on top.
func TestStreamedPaint(t *testing.T) {
	for _, path := range goldenPages(t) {
		name := strings.TrimSuffix(filepath.Base(path), ".html")
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			opt := Options{Width: goldenWidth, Resources: goldenResources(filepath.Dir(path))}
			small, err := Load(src, opt)
			if err != nil {
				t.Fatal(err)
			}
			defer small.Close()
			tall, err := Load(append(src, `<div style="height: 30000px"></div>`...), opt)
			if err != nil {
				t.Fatal(err)
			}
			defer tall.Close()
			if len(tall.Image().Pix) <= 16<<20 {
				if bytes.Contains(src, []byte("<plaintext>")) {
					t.Skip("the appended block is plaintext")
				}
				t.Fatalf("tall page is only %d bytes", len(tall.Image().Pix))
			}
			top := tall.Image().SubImage(small.Image().Rect).(*image.RGBA)
			if err := samePixels(top, small.Image()); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestConcurrentLoads renders a page with web fonts from several goroutines
// at once: they share the glyph cache, and must all get the same pixels.
func TestConcurrentLoads(t *testing.T) {
	src, err := os.ReadFile("../testdata/render/webfonts.html")
	if err != nil {
		t.Fatal(err)
	}
	opt := Options{Width: goldenWidth, Resources: goldenResources("../testdata/render")}
	pix := make([][]byte, 8)
	errs := make(chan error, len(pix))
	for i := range pix {
		go func() {
			p, err := Load(src, opt)
			if err == nil {
				pix[i] = bytes.Clone(p.Image().Pix)
				p.Close()
			}
			errs <- err
		}()
	}
	for range pix {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	for i := range pix {
		if !bytes.Equal(pix[i], pix[0]) {
			t.Fatalf("load %d painted different pixels", i)
		}
	}
}

// TestSVGBackgroundTile checks pixels of an SVG background image Chrome
// repeats, drawing its tile through Skia's raster pipeline, against
// Chrome's.
func TestSVGBackgroundTile(t *testing.T) {
	src, err := os.ReadFile("../testdata/render/svg-images.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: goldenWidth, Resources: goldenResources("../testdata/render")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{{151, 355, 14, 92, 135}, {149, 357, 3, 108, 129}, {211, 355, 14, 92, 135}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestSVGPathBlits checks pixels of SVG paths against Chrome's where
// Skia's filler drew them with blitAntiH2, which blends unlike the rest.
func TestSVGPathBlits(t *testing.T) {
	src, err := os.ReadFile("../testdata/render/svg-paths.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: goldenWidth, Resources: goldenResources("../testdata/render")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{{65, 124, 255, 19, 0}, {70, 124, 255, 19, 0}, {359, 124, 254, 249, 250}, {362, 127, 254, 249, 250}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}

// TestSVGIcons checks pixels of SVG icons against Chrome's: an inline
// root of a fractional width drawn at its size rather than scaled to the
// pixels it covers, one of a fractional height cut to layout units,
// roots placed at a fraction of a pixel in a block, a line and a flex box
// clipped to their box snapped where they end up, rectangles filled as
// Skia's drawRect covers them, and strokes with vector-effect:
// non-scaling-stroke drawn as wide on the page as stroke-width says.
// TestSVGRectFill checks that a square-cornered rect along the axes is
// filled as Skia's drawRect covers it, with a non-scaling stroke too.
func TestSVGRectFill(t *testing.T) {
	p, err := Load([]byte(`<!DOCTYPE html><style>body{margin:0}svg{display:block}</style><svg width=200 height=40>
<rect x=10.3 y=10 width=.4 height=20 /><rect x=30.3 y=10 width=.4 height=20 vector-effect="non-scaling-stroke"/></svg>`), Options{Width: 200, Height: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	// As Chrome draws them.
	for _, x := range []int{10, 30} {
		for _, y := range []int{10, 29} {
			if got := img.RGBAAt(x, y); got.R != 154 || got.G != 154 || got.B != 154 {
				t.Errorf("(%d, %d) is %d,%d,%d, want 154,154,154", x, y, got.R, got.G, got.B)
			}
		}
	}
}

func TestSVGIcons(t *testing.T) {
	src, err := os.ReadFile("../testdata/render/svg-icons.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: goldenWidth, Resources: goldenResources("../testdata/render")})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b byte
	}{{120, 30, 134, 146, 158}, {64, 20, 78, 91, 103}, {400, 76, 1, 1, 1}, {548, 95, 255, 255, 255},
		{251, 154, 255, 255, 255}, {542, 133, 255, 170, 15}, {155, 19, 139, 139, 139}, {227, 45, 70, 83, 96},
		{33, 282, 255, 255, 255}, {178, 282, 255, 255, 255}, {309, 282, 255, 255, 255}, {178, 281, 171, 171, 171},
		{440, 259, 154, 154, 154}, {440, 225, 50, 153, 153}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("(%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}
