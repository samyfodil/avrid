package page

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

// All per-page working state lives in page memory, so the Go heap a load
// touches must not grow with the page.
func TestGoHeapIndependentOfPageSize(t *testing.T) {
	if underRace {
		t.Skip("allocations are not counted under the race detector")
	}
	small := []byte(`<p style="color:red">hello <b>world</b></p>`)
	large := []byte(`<style>p::first-letter { float: left; font-size: 2em } h2::first-letter { color: red } p::first-line { color: blue; font-weight: bold; text-transform: uppercase; background: #eee }</style>` +
		strings.Repeat(`<div style="color:#333; margin-left: 4px"><h2 style="transform: rotate(2deg); opacity: .9; filter: drop-shadow(1px 1px 2px #000) blur(.5px) sepia(.5)">Title</h2>`+
			`<p>hello <b>world</b> &amp; <i>more</i> text that wraps across the line</p>`+
			`<ul><li>x<li>y<ol><li>z</ol></ul><pre>  keep  this</pre></div>`+
			`<table border=1 cellpadding=2><tr><th>a<th colspan=2>b<tr><td rowspan=2>c<td>d<td>e`+
			`<tr><td><table><tr><td>nested</table><td>f</table>`+
			`<form><input value=v> <input type=checkbox checked> <select><option>o<option selected>p</select>`+
			`<textarea>t</textarea><button>b</button><progress value=.5></progress>`+
			`<input type=date><input type=date value=2024-05-01><input type=time value=13:30><input type=range value=30 style="accent-color:red"><input type=color disabled>`+
			`<fieldset><legend>l</legend>x</fieldset></form>`+
			`<div style="display:grid;grid-template-columns:repeat(auto-fill,minmax(50px,1fr)) [e];grid-template-areas:'a b';gap:4px">`+
			`<p style="grid-area:b">g</p><p style="grid-column:span 2/e">h</p><p>i</p></div>`+
			`<p dir=rtl>שלום (world) 123 <span style="padding:0 3px;border-left:1px solid">עולם x</span>, the end.</p>`+
			`<svg width=60 height=30 viewBox="0 0 6 3" fill="teal"><g opacity=.5 transform="translate(1 0)"><rect width=3 height=2 rx=.5 stroke=red stroke-width=.2 /></g><circle cx=5 cy=2 r=1 style="fill:blue" /><path d="M0 0q3 3 6 0a2 1 30 0 1-6 0z" stroke=#333 stroke-width=.3 stroke-linejoin=round transform="rotate(10 3 1.5)" /><symbol id=s viewBox="0 0 2 2"><circle cx=1 cy=1 r=1 /></symbol><use href="#s" x=4 width=2 height=2 fill=red /><linearGradient id=g><stop offset=0 stop-color=red /><stop offset=1 style="stop-color:blue" /></linearGradient><rect width=6 height=1 fill="url(#g)" /><text x=1 y=2 font-size=1 text-anchor=middle stroke=red stroke-width=.05>a <tspan dy=-.2 fill="url(#g)">b</tspan></text><clipPath id=c><circle cx=3 cy=1.5 r=1 /></clipPath><g clip-path="url(#c)"><rect width=6 height=3 fill=gold /></g></svg>`, 300))
	load := func(src []byte) {
		p, err := Load(src, Options{Width: 800, Workers: 4})
		if err != nil {
			t.Fatal(err)
		}
		p.Close()
	}
	load(small) // warm the process-wide glyph cache
	load(large)
	styled := cssPage(3000, 3000)
	load(styled)
	floats := floatPage(400)
	load(floats)
	a := testing.AllocsPerRun(5, func() { load(small) })
	b := testing.AllocsPerRun(5, func() { load(large) })
	c := testing.AllocsPerRun(5, func() { load(styled) })
	f := testing.AllocsPerRun(5, func() { load(floats) })
	t.Logf("Go heap allocations per load: small page %v, large page (%d bytes) %v, large style sheet (%d bytes) %v, floats and positions (%d bytes) %v",
		a, len(large), b, len(styled), c, len(floats), f)
	if b > a {
		t.Errorf("a large page allocates more on the Go heap (%v) than a small one (%v)", b, a)
	}
	if c > a {
		t.Errorf("a large style sheet allocates more on the Go heap (%v) than a small page (%v)", c, a)
	}
	if f > a {
		t.Errorf("a float- and position-heavy page allocates more on the Go heap (%v) than a small page (%v)", f, a)
	}
}

// testImages encodes PNG (truecolor, alpha, palette, interlaced is not
// written by image/png), JPEG and GIF images of several sizes.
func testImages(t *testing.T) map[string][]byte {
	files := map[string][]byte{}
	for _, sz := range []int{8, 100, 600} {
		rgba := image.NewNRGBA(image.Rect(0, 0, sz, sz*3/4))
		pal := image.NewPaletted(rgba.Rect, color.Palette{color.Black, color.White, color.RGBA{200, 0, 0, 255}, color.Transparent})
		for i := range rgba.Pix {
			rgba.Pix[i] = byte(i * 7 / 3)
		}
		for i := range pal.Pix {
			pal.Pix[i] = byte(i / 5 % 4)
		}
		enc := func(name string, f func(*bytes.Buffer) error) {
			var buf bytes.Buffer
			if err := f(&buf); err != nil {
				t.Fatal(err)
			}
			files[fmt.Sprintf("%s%d", name, sz)] = buf.Bytes()
		}
		enc("a.png", func(b *bytes.Buffer) error { return png.Encode(b, rgba) })
		enc("p.png", func(b *bytes.Buffer) error { return png.Encode(b, pal) })
		enc("j.jpg", func(b *bytes.Buffer) error { return jpeg.Encode(b, rgba, nil) })
		enc("g.gif", func(b *bytes.Buffer) error { return gif.Encode(b, pal, nil) })
		files[fmt.Sprintf("s.svg%d", sz)] = fmt.Appendf(nil, `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="%d" viewBox="0 0 4 3"><style>.a{fill:teal}</style>`+
			`<defs><linearGradient id="g"><stop offset="0" stop-color="red"/><stop offset="1" stop-color="blue"/></linearGradient><symbol id="s"><circle cx="1" cy="1" r="1"/></symbol></defs>`+
			`<rect class="a" width="4" height="3"/><use href="#s" fill="url(#g)"/><path d="M0 0l4 3" stroke="#000" stroke-width=".1"/><text x="2" y="2" font-size="1">%d</text></svg>`, sz, sz)
	}
	return files
}

var errMissing = errors.New("missing")

// underRace is set when the tests run under the race detector, whose
// sync.Pool drops some of what it is given, so that what is pooled is
// allocated again and allocations cannot be counted.
var underRace bool

// Decoding images works in page memory too: a page with many large images
// allocates no more on the Go heap than one with a single small image.
func TestGoHeapIndependentOfImages(t *testing.T) {
	if underRace {
		t.Skip("allocations are not counted under the race detector")
	}
	files := testImages(t)
	res := func(u string, _ Kind) ([]byte, error) {
		if b, ok := files[u]; ok {
			return b, nil
		}
		return nil, errMissing
	}
	small := []byte(`<p>one <img src="a.png8"></p>`)
	var sb strings.Builder
	for i := range 20 {
		for name := range files {
			fmt.Fprintf(&sb, `<img src="./%s" width=%d> `, name, 10+i)
		}
		sb.WriteString(`<img src="missing.png" alt="gone"> <img src="a.png600#frag"><br>`)
		sb.WriteString(`<picture><source srcset="w.webp" type="image/webp"><source srcset="./a.png100 2x, bad -1x" sizes="(max-width: 9px) 10px, 50vw" media="(min-width: 1px)" type="image/png"><img src="x"></picture>`)
		sb.WriteString(`<img srcset="./j.jpg100 400w, ./g.gif8 800w, nope 1e999x" sizes="calc(1px), (orientation: landscape) 20em, 100vw"><img srcset="./p.png8 1x 2x, ./p.png100 0.5x">`)
	}
	large := []byte(sb.String())
	load := func(src []byte) {
		p, err := Load(src, Options{Width: 800, Workers: 4, Resources: res})
		if err != nil {
			t.Fatal(err)
		}
		p.Close()
	}
	load(small)
	load(large)
	a := testing.AllocsPerRun(3, func() { load(small) })
	b := testing.AllocsPerRun(3, func() { load(large) })
	t.Logf("Go heap allocations per load: 1 small image %v, %d images up to 600x450 %v", a, 21*20, b)
	// The count varies by an allocation or two from run to run; a cost
	// for each image would be hundreds.
	if b > a+2 {
		t.Errorf("a page with many images allocates more on the Go heap (%v) than one with one image (%v)", b, a)
	}
}

// Closing a page twice gives its memory back once, so no two pages opened
// after share it.
func TestCloseTwice(t *testing.T) {
	p, err := Open([]byte(`<p>a`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	p.Close()
	a, err := Open([]byte(`<p>b`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := Open([]byte(`<p>c`), Options{Width: 100, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if a.mem == b.mem {
		t.Fatal("two open pages share one memory")
	}
}
