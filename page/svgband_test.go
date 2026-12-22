package page

import (
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestSVGStrokeMemory draws 40 thin strokes across a 1280×800 SVG, a box
// each covers little of, and checks that the page's memory is bounded by
// what they cover: kept as large as its box, each would take 2 MB. Each
// page asks for memory of a size of its own, which no page before it
// left resident in the pool.
func TestSVGStrokeMemory(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!doctype html><body style="margin:0"><svg width="1280" height="800">`)
	for i := range 40 {
		fmt.Fprintf(&b, `<path d="M%d 10 L%d 790" stroke="hsl(%d 60%% 40%%)" stroke-width="1.3" fill="none"/>`, 10+i*13, 1270-i*29, i*17)
	}
	b.WriteString(`</svg>`)
	for k, live := range []bool{false, true} {
		open := Load
		if live {
			open = Open
		}
		p, err := open([]byte(b.String()), Options{Width: 1280, Height: 800, MaxMemory: 3<<28 + k<<20})
		if err != nil {
			t.Fatal(err)
		}
		p.Image()
		if p.Stats.PageBytes > 24<<20 {
			t.Errorf("live %v: %d MiB of page memory", live, p.Stats.PageBytes>>20)
		}
		p.Close()
	}
}

// TestScaledSVGStrokeMemory pans and zooms a plane of 300 long curves,
// as a node graph's edges are drawn, scaled and, with hairlines, only
// moved, and checks that the page's memory is bounded by what the curves
// cover on the screen, not by the boxes around them in the plane: filled
// whole there, each would take up to 7 MB, and its mask under the
// transform up to 2 MB more.
func TestScaledSVGStrokeMemory(t *testing.T) {
	for _, c := range []struct {
		scale, width string
	}{{".5", "1.5"}, {"1", "1"}} {
		var b strings.Builder
		fmt.Fprintf(&b, `<!doctype html><body style="margin:0;overflow:hidden"><div style="position:absolute;left:0;top:0;width:1280px;height:800px;overflow:hidden"><div id=plane style="position:absolute;left:0;top:0;transform-origin:0 0;transform:scale(%s)"><svg width=2400 height=1500 style="position:absolute;left:0;top:0;overflow:visible">`, c.scale)
		r := rand.New(rand.NewPCG(5, 7))
		for range 300 {
			x0, y0, x1, y1 := r.IntN(2400), r.IntN(1500), r.IntN(2400), r.IntN(1500)
			fmt.Fprintf(&b, `<path d="M%d,%d C%d,%d %d,%d %d,%d" fill="none" stroke="#b1b1b7" stroke-width="%s"/>`, x0, y0, (x0+x1)/2, y0, (x0+x1)/2, y1, x1, y1, c.width)
		}
		b.WriteString(`</svg></div></div>`)
		p, err := Open([]byte(b.String()), Options{Width: 1280, Height: 800, MaxMemory: 1 << 30})
		if err != nil {
			t.Fatal(err)
		}
		p.Image()
		for range 6 {
			s := fmt.Sprintf("position:absolute;left:0;top:0;transform-origin:0 0;transform:translate(%.2fpx,%.2fpx) scale(%s)", -r.Float64()*300, -r.Float64()*200, c.scale)
			if c.scale != "1" {
				s = fmt.Sprintf("position:absolute;left:0;top:0;transform-origin:0 0;transform:translate(%dpx,%dpx) scale(%.2f)", -r.IntN(300), -r.IntN(200), 0.35+r.Float64()*0.3)
			}
			p.ElementByID("plane").SetAttr("style", s)
			if err := p.Render(); err != nil {
				t.Fatalf("scale %s: %v", c.scale, err)
			}
		}
		if p.Stats.PageBytes > 48<<20 {
			t.Errorf("scale %s: %d MiB of page memory", c.scale, p.Stats.PageBytes>>20)
		}
		p.Close()
	}
}

// TestSVGStrokesChrome draws long curves, each in bands, against Chrome
// 143's screenshot of testdata/shapes/svgstrokes.html: in no transform,
// in a box moved by whole pixels, and there cut by its SVG's viewport.
func TestSVGStrokesChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/shapes/svgstrokes.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(src, Options{Width: 768, Height: 256, MinHeight: 256})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	f, err := os.Open("testdata/shapes/svgstrokes.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestTransformedSVGFillAndStroke draws shapes with a fill and a stroke,
// each kept in bands, in scaled, moved and turned boxes, and checks that
// they look as a shape with the fill alone under one with the stroke
// alone does, not each painted from the other's path. The line's fill
// covers nothing.
func TestTransformedSVGFillAndStroke(t *testing.T) {
	both := `<circle cx=200 cy=200 r=150 fill=red stroke=blue stroke-width=8 /><path d="M10 380 H390" stroke=green stroke-width=6 />`
	apart := `<circle cx=200 cy=200 r=150 fill=red /><circle cx=200 cy=200 r=150 fill=none stroke=blue stroke-width=8 /><path d="M10 380 H390" fill=none stroke=green stroke-width=6 />`
	page := func(shapes string) []byte {
		var b strings.Builder
		b.WriteString(`<!doctype html><style>body{margin:0}.c{position:absolute;width:400px;height:300px;overflow:hidden}.x{position:absolute;left:0;top:0;transform-origin:0 0}svg{position:absolute;left:0;top:0;overflow:visible}</style>`)
		for i, xf := range []string{"scale(.5)", "translate(.5px,.25px)", "translate(400px,0) rotate(90deg) scale(.7)", "scale(.6) rotate(10deg)"} {
			fmt.Fprintf(&b, `<div class=c style="left:%dpx;top:%dpx"><div class=x style="transform:%s"><svg width=400 height=400>%s</svg></div></div>`, i%2*400, i/2*300, xf, shapes)
		}
		return []byte(b.String())
	}
	var imgs [2]*image.RGBA
	for i, s := range []string{both, apart} {
		p, err := Load(page(s), Options{Width: 800, Height: 600, MinHeight: 600})
		if err != nil {
			t.Fatal(err)
		}
		img := p.Image()
		imgs[i] = &image.RGBA{Pix: slices.Clone(img.Pix), Stride: img.Stride, Rect: img.Rect}
		p.Close()
	}
	if n, at := unlikePixels(imgs[0], imgs[1]); n > 0 {
		t.Errorf("%d pixels unlike, first at %v", n, at)
	}
	if c := imgs[0].RGBAAt(100, 100); c.R < 200 || c.B > 50 {
		t.Errorf("fill at (100, 100) is %v, want red", c)
	}
}

// TestMovedHugeSVGStrokes draws strokes far longer than the page in boxes
// moved by a fraction of a pixel, one over 2^17 pixels wide, and checks
// that they draw without taking page memory in proportion to their boxes,
// which would take up to 1.4 GiB.
func TestMovedHugeSVGStrokes(t *testing.T) {
	for _, c := range []struct{ w, h int }{{30000, 16000}, {200000, 16000}} {
		src := fmt.Sprintf(`<!doctype html><style>body{margin:0}</style><div style="position:absolute;width:400px;height:300px;overflow:hidden"><div style="transform:translate(.5px,0)"><svg width=%d height=%d style="overflow:visible"><path d="M0,0 L%d,%d" stroke=purple stroke-width=3 fill=none /></svg></div></div>`, c.w, c.h, c.w, c.h)
		p, err := Load([]byte(src), Options{Width: 400, Height: 300, MaxMemory: 3<<29 + c.w<<4})
		if err != nil {
			t.Fatal(err)
		}
		img := p.Image()
		if p.Stats.PageBytes > 64<<20 {
			t.Errorf("%d×%d: %d MiB of page memory", c.w, c.h, p.Stats.PageBytes>>20)
		}
		y := 100 * c.h / c.w
		if k := img.RGBAAt(100, y); k.G > 200 {
			t.Errorf("%d×%d: stroke not drawn at (100, %d): %v", c.w, c.h, y, k)
		}
		p.Close()
	}
}

// TestCutSVGStrokesInLayers draws long curves, some cut by their SVG's
// viewport, in boxes scaled and moved, some of which are drawn in layers,
// where curves whose bands were left for lowering are filled after the
// clips were cut.
func TestCutSVGStrokesInLayers(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!doctype html><style>body{margin:0}.c{position:absolute;width:400px;height:300px;overflow:hidden}.x{position:absolute;left:0;top:0;transform-origin:0 0}svg{position:absolute;left:0;top:0}</style>`)
	r := rand.New(rand.NewPCG(3, 9))
	for i, xf := range []string{"scale(.35)", "scale(.5)", "translate(-3.5px,-7.25px) scale(.7)", "translate(-120.3px,-80.6px)", "translate(-100px,-50px) scale(1.6)"} {
		fmt.Fprintf(&b, `<div class=c style="left:%dpx;top:%dpx"><div class=x style="transform:%s"><svg width=1000 height=800 style="overflow:hidden">`, i%2*400, i/2*300, xf)
		for range 60 {
			x0, y0, x1, y1 := r.IntN(1200), r.IntN(900), r.IntN(1200), r.IntN(900)
			fmt.Fprintf(&b, `<path d="M%d,%d C%d,%d %d,%d %d,%d" fill="none" stroke="teal" stroke-width="1.2"/>`, x0, y0, (x0+x1)/2, y0, (x0+x1)/2, y1, x1, y1)
		}
		b.WriteString(`</svg></div></div>`)
	}
	for _, live := range []bool{false, true} {
		open := Load
		if live {
			open = Open
		}
		p, err := open([]byte(b.String()), Options{Width: 800, Height: 900})
		if err != nil {
			t.Fatal(err)
		}
		p.Image()
		p.Close()
	}
}
