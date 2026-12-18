package js

import (
	"image"
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestDynamicUse draws the <use> elements a script adds, points elsewhere
// and whose targets it changes as it draws the same markup written in the
// page, which the golden svg-use test checks against Chrome.
func TestDynamicUse(t *testing.T) {
	const defs = `<defs><rect id="r" width="40" height="40" fill="green"/><g id="g"><circle cx="20" cy="20" r="15" fill="blue"/></g></defs>`
	want := useFrames(t, `<!doctype html><body style="margin:0"><svg width="200" height="100">`+defs+
		`<use href="#r" x="10" y="10"/><use href="#g" x="60" y="10"/><use href="#r" x="110" y="50" fill="red"/>`+
		`<use href="#g" x="150" y="50"/></svg>`, "")
	got := useFrames(t, `<!doctype html><body style="margin:0"><svg width="200" height="100">`+
		`<defs><rect id="r" width="40" height="40" fill="orange"/><g id="g"><circle cx="20" cy="20" r="5" fill="blue"/></g></defs>`+
		`<use id="a" href="#g" x="10" y="10"/></svg>
<script>
const s = document.querySelector('svg'), ns = 'http://www.w3.org/2000/svg';
const use = (href, x, y) => { const u = document.createElementNS(ns, 'use'); u.setAttribute('href', href); u.setAttribute('x', x); u.setAttribute('y', y); s.append(u); return u; };
use('#g', 60, 10);
use('#none', 110, 50).setAttribute('fill', 'red');
</script>`, `
document.getElementById('a').setAttribute('href', '#r');
document.querySelector('rect').setAttribute('fill', 'green');
document.querySelector('circle').setAttribute('r', '15');
document.querySelectorAll('svg > use')[2].setAttribute('href', '#r');
const u = document.createElementNS('http://www.w3.org/2000/svg', 'use');
u.setAttributeNS('http://www.w3.org/1999/xlink', 'xlink:href', '#g');
u.setAttribute('x', 150);
u.setAttribute('y', 50);
document.querySelector('svg').append(u);
`)
	for _, c := range []struct {
		x, y    int
		r, g, b uint8
	}{{30, 30, 0, 128, 0}, {80, 30, 0, 0, 255}, {130, 70, 0, 128, 0}, {170, 70, 0, 0, 255}, {5, 5, 255, 255, 255}} {
		if p := want.RGBAAt(c.x, c.y); p.R != c.r || p.G != c.g || p.B != c.b {
			t.Fatalf("static page at %d,%d is %v", c.x, c.y, p)
		}
	}
	bad := 0
	for y := range 100 {
		for x := range 200 {
			if got.RGBAAt(x, y) != want.RGBAAt(x, y) {
				bad++
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d pixels unlike the static page's", bad)
	}
}

// useFrames draws src, runs then after its first frame if set, and draws it
// again.
func useFrames(t *testing.T, src, then string) *image.RGBA {
	t.Helper()
	r, err := Open([]byte(src), page.Options{Width: 200, Height: 100, BaseURL: "http://x/"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if then != "" {
		if _, err := r.Run("then", then); err != nil {
			t.Fatal(err)
		}
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	img := *r.Page().Image()
	img.Pix = append([]uint8(nil), img.Pix...)
	return &img
}
