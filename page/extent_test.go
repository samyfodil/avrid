package page

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// TestTransformedExtent checks that a page is as tall and as wide as
// Chrome 143 scrolls across (documentElement's scrollWidth and
// scrollHeight) when a scaled box holds a 12000×8000 one, with and
// without a clip around it: the transformed box's content reaches as far
// as its matrix puts it, as far as the clips around it let it.
func TestTransformedExtent(t *testing.T) {
	for _, c := range []struct {
		xf, outer, body string
		w, h            int
	}{
		{"none", "overflow:hidden", "overflow:hidden", 1280, 800},
		{"none", "overflow:hidden", "", 1280, 800},
		{"none", "", "", 12000, 8000},
		{"scale(0.3)", "overflow:hidden", "overflow:hidden", 1280, 800},
		{"scale(0.3)", "overflow:hidden", "", 1280, 800},
		{"scale(0.3)", "", "overflow:hidden", 3600, 2400},
		{"scale(0.3)", "", "", 3600, 2400},
		{"scale(0.2)", "overflow:hidden", "", 1280, 800},
		{"scale(0.2)", "", "", 2400, 1600},
	} {
		src := fmt.Sprintf(`<!doctype html><body style="margin:0;%s"><div style="position:absolute;left:0;top:0;width:1280px;height:800px;%s"><div style="position:absolute;left:0;top:0;transform-origin:0 0;transform:%s"><div style="position:absolute;left:0;top:0;width:12000px;height:8000px;background:#181b20"></div></div></div>`, c.body, c.outer, c.xf)
		p, err := Open([]byte(src), Options{Width: 1280, Height: 800, Scrolled: true, MaxMemory: 1 << 30})
		if err != nil {
			t.Fatal(err)
		}
		if b := p.Image().Bounds(); b.Dx() != c.w || b.Dy() != c.h {
			t.Errorf("%s, outer %q, body %q: page %dx%d, Chrome's %dx%d", c.xf, c.outer, c.body, b.Dx(), b.Dy(), c.w, c.h)
		}
		p.Close()
	}
}

// TestClippedTransformMemory draws a 12000×8000 box, plain and with a
// border, scaled into a 1280×800 clip, and checks that the page's memory
// is bounded by what shows: the box filled where the clip shows it, the
// bordered one's layer cut to what the clip shows of it.
func TestClippedTransformMemory(t *testing.T) {
	for _, s := range []string{"0.5", "0.3"} {
		for _, border := range []string{"", "border:40px solid #3a7;"} {
			src := `<!doctype html><body style="margin:0;overflow:hidden"><div style="position:absolute;left:0;top:0;width:1280px;height:800px;overflow:hidden"><div style="position:absolute;left:0;top:0;transform-origin:0 0;transform:scale(` + s + `)"><div style="position:absolute;left:0;top:0;width:12000px;height:8000px;` + border + `background:#181b20"></div></div></div>`
			p, err := Open([]byte(src), Options{Width: 1280, Height: 800, Scrolled: true})
			if err != nil {
				t.Fatal(err)
			}
			img := p.Image()
			if p.Stats.PageBytes > 48<<20 {
				t.Errorf("scale %s %q: %d MiB of page memory", s, border, p.Stats.PageBytes>>20)
			}
			if c := img.RGBAAt(640, 400); c.R != 0x18 || c.G != 0x1b || c.B != 0x20 {
				t.Errorf("scale %s %q: middle is %v", s, border, c)
			}
			p.Close()
		}
	}
}

// TestClippedLayerMoves pans a plane of bordered boxes with shadowed
// text, drawn through a
// layer cut to the clip around it, and checks that moving the layer
// paints and hit tests what laying out from scratch does, the layer cut
// again to show what the move brings into the clip. A moved layer of
// rounded boxes draws a pixel of each a level off a fresh one, as it did
// before layers were cut.
func TestClippedLayerMoves(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!doctype html><body style="margin:0"><div style="position:absolute;left:20px;top:10px;width:600px;height:400px;overflow:hidden"><div id=plane style="position:absolute;left:0;top:0;transform-origin:0 0;transform:translate(0,0) scale(0.3)">`)
	for i := range 12 {
		for j := range 9 {
			fmt.Fprintf(&b, `<div style="position:absolute;left:%dpx;top:%dpx;width:260px;height:240px;border:9px solid hsl(%d 60%% 45%%);border-radius:14px;background:hsl(%d 50%% 85%%);font:40px sans-serif;text-shadow:0 0 4px #000">box %d</div>`, 20+i*330, 20+j*330, i*29, j*37, i*9+j)
		}
	}
	b.WriteString(`</div></div>`)
	opt := Options{Width: 700, Height: 500}
	p, err := Open([]byte(b.String()), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(b.String()), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	r := rand.New(rand.NewPCG(3, 9))
	moved := 0
	const steps = 24
	for step := range steps {
		s := fmt.Sprintf("position:absolute;left:0;top:0;transform-origin:0 0;transform:translate(%dpx,%dpx) scale(0.3)", -r.IntN(900), -r.IntN(700))
		for _, pg := range []*Page{p, q} {
			pg.ElementByID("plane").SetAttr("style", s)
			if err := pg.Render(); err != nil {
				t.Fatal(err)
			}
		}
		if p.Stats.Moved {
			moved++
		}
		got, want := p.Image(), q.Image()
		if got.Rect != want.Rect {
			t.Fatalf("step %d (%s): %v, from scratch %v", step, s, got.Rect, want.Rect)
		}
		for i := range got.Pix {
			if d := int(got.Pix[i]) - int(want.Pix[i]); d > 1 || d < -1 {
				w := 4 * want.Rect.Dx()
				t.Fatalf("step %d (%s, moved %v): differs from scratch at (%d, %d)", step, s, p.Stats.Moved, i%w/4, i/w)
			}
		}
		for range 8 {
			x, y := 20+r.Float64()*600, 10+r.Float64()*400
			if a, b := index(p, p.ElementAt(x, y)), index(q, q.ElementAt(x, y)); a != b {
				t.Fatalf("step %d: (%.1f, %.1f) hits element %d, from scratch %d", step, x, y, a, b)
			}
		}
	}
	if moved < steps/2 {
		t.Errorf("moved the layer in %d of %d steps", moved, steps)
	}
}

// TestClippedLayerExact checks that a layer cut to the clip around it
// draws what shows of it as the whole layer does: a plane of bordered
// boxes with shadowed text, which only a layer draws, scaled, turned and
// panned, through a clip that shows part of it and one as far up and
// left that shows the rest. Turned half round, the clip cuts the
// layer's left and top.
func TestClippedLayerExact(t *testing.T) {
	plane := func(size, xf string) string {
		var b strings.Builder
		fmt.Fprintf(&b, `<!doctype html><body style="margin:0"><div style="position:absolute;left:20px;top:10px;%s;overflow:hidden"><div style="position:absolute;left:0;top:0;transform-origin:0 0;transform:%s">`, size, xf)
		for i := range 12 {
			for j := range 9 {
				fmt.Fprintf(&b, `<div style="position:absolute;left:%dpx;top:%dpx;width:260px;height:240px;border:9px solid hsl(%d 60%% 45%%);border-radius:14px;background:hsl(%d 50%% 85%%);font:40px sans-serif;text-shadow:0 0 4px #000">box %d</div>`, 20+i*330, 20+j*330, i*29, j*37, i*9+j)
			}
		}
		b.WriteString(`</div></div>`)
		return b.String()
	}
	for _, xf := range []string{"translate(-137px,-91px) scale(0.3) rotate(3deg)", "translate(1100px,900px) scale(0.3) rotate(183deg)"} {
		var imgs [2][]byte
		var strides [2]int
		for k, size := range []string{"width:600px;height:400px", "width:1400px;height:1200px"} {
			p, err := Open([]byte(plane(size, xf)), Options{Width: 1450, Height: 1250})
			if err != nil {
				t.Fatal(err)
			}
			img := p.Image()
			imgs[k], strides[k] = append([]byte(nil), img.Pix...), img.Stride
			p.Close()
		}
		for y := 10; y < 410; y++ {
			a, b := imgs[0][y*strides[0]+4*20:y*strides[0]+4*620], imgs[1][y*strides[1]+4*20:y*strides[1]+4*620]
			for i := range a {
				if a[i] != b[i] {
					t.Fatalf("%s: (%d, %d) cut %v, whole %v", xf, 20+i/4, y, a[i/4*4:i/4*4+4], b[i/4*4:i/4*4+4])
				}
			}
		}
	}
}
