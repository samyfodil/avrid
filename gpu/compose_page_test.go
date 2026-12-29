package gpu_test

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/gpu"
	"github.com/samyfodil/avrid/page"
)

// TestCompositorPages composites the reference pages' viewports, scrolled
// and restyled from frame to frame, and requires the pixels compose.Draw
// draws from the same layers.
func TestCompositorPages(t *testing.T) {
	const w, h, bar = 640, 480, 30
	c, err := gpu.NewCompositor(w, h+bar)
	if err != nil {
		t.Skip("no WebGPU device:", err)
	}
	defer c.Close()
	pages, err := filepath.Glob("../testdata/render/*.html")
	if err != nil {
		t.Fatal(err)
	}
	sticky := []byte(`<!doctype html><style>body{margin:0}#s{position:sticky;top:0;z-index:5;height:60px;background:rgba(0,90,200,.6)}
#f{position:fixed;right:10px;bottom:10px;width:90px;height:50px;background:linear-gradient(#f80c,#08f6);border-radius:9px}</style>
<div style="height:13px"></div><div id=s>stuck</div><div id=f>fixed</div><div style="height:3000px;background:repeating-linear-gradient(#fff,#cde 40px)">body</div>`)
	srcs := map[string][]byte{"sticky": sticky}
	// A table whose header, footer and first column stick.
	table, err := os.ReadFile("../page/testdata/sticky-table/pageborder.html")
	if err != nil {
		t.Fatal(err)
	}
	srcs["sticky-table"] = table
	for _, path := range pages {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		srcs[strings.TrimSuffix(filepath.Base(path), ".html")] = src
	}
	want := image.NewRGBA(image.Rect(0, 0, w, h+bar))
	got := image.NewRGBA(want.Rect)
	var layers []compose.Layer
	over, banded := 0, 0
	for name, src := range srcs {
		dir := "../testdata/render"
		p, err := page.Open(src, page.Options{Width: w, Height: h, MinHeight: h, Scrolled: true, Resources: func(url string, _ page.Kind) ([]byte, error) {
			if strings.Contains(url, "..") || strings.Contains(url, "://") {
				return nil, fmt.Errorf("refused %q", url)
			}
			return os.ReadFile(filepath.Join(dir, url))
		}})
		if err != nil {
			t.Fatal(name, err)
		}
		for frame, y := range []int{0, 300, 290, 2000, 40, 40} {
			if frame == 5 {
				if b := p.Body(); !b.IsZero() {
					if el := b.FirstChild(); !el.IsZero() && el.Type() == page.ElementNode {
						old, _ := el.Attr("style")
						el.SetAttr("style", old+";outline:3px solid #c08")
					}
				}
				if err := p.Render(); err != nil {
					t.Fatal(name, err)
				}
			}
			p.ScrollTo(0, float64(y))
			layers = append(layers[:0], compose.Layer{Src: image.Rect(0, 0, w, bar), Color: 0xffe8e8e8})
			layers = p.ViewportLayers(image.Pt(0, bar), layers)
			for _, l := range layers {
				if l.Over {
					over++
				}
				if l.Bands != nil {
					banded++
				}
			}
			compose.Draw(want, layers)
			if err := c.Draw(layers); err != nil {
				t.Fatal(name, err)
			}
			if err := c.Read(got); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < len(want.Pix); i += 4 {
				if [4]byte(got.Pix[i:]) != [4]byte(want.Pix[i:]) {
					t.Errorf("%s frame %d scrolled %d: pixel (%d, %d) %v, want %v", name, frame, y, i/4%w, i/4/w, got.Pix[i:i+4], want.Pix[i:i+4])
					break
				}
			}
		}
		p.Close()
	}
	if over == 0 || banded == 0 {
		t.Errorf("%d layers laid over, %d with band versions: the pages exercise too little", over, banded)
	}
	t.Logf("%d layers laid over, %d with band versions", over, banded)
}

// TestCompositorGrownViewport composites the viewport of a page shorter
// than it, then grows the viewport and the compositor, and requires the
// pixels compose.Draw draws from the same layers, before the page renders
// again and after: the canvas color down to the viewport's bottom.
func TestCompositorGrownViewport(t *testing.T) {
	const w, h0, h = 400, 260, 460
	c, err := gpu.NewCompositor(w, h0)
	if err != nil {
		t.Skip("no WebGPU device:", err)
	}
	defer c.Close()
	p, err := page.Open([]byte(`<!doctype html><body style="background: #ccc">hello`), page.Options{Width: w, Height: h0, MinHeight: h0, Scrolled: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var layers []compose.Layer
	for _, when := range []string{"opened", "grown", "rendered"} {
		switch when {
		case "grown":
			p.SetViewport(w, h)
			if err := c.Resize(w, h); err != nil {
				t.Fatal(err)
			}
		default:
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
		}
		vw, vh := p.Viewport()
		want := image.NewRGBA(image.Rect(0, 0, vw, vh))
		got := image.NewRGBA(want.Rect)
		layers = p.ViewportLayers(image.Point{}, layers[:0])
		compose.Draw(want, layers)
		if err := c.Draw(layers); err != nil {
			t.Fatal(err)
		}
		if err := c.Read(got); err != nil {
			t.Fatal(err)
		}
		if px := want.RGBAAt(150, vh-5); px.R != 0xcc {
			t.Errorf("%s: compose.Draw has %v at the bottom", when, px)
		}
		for i := 0; i < len(want.Pix); i += 4 {
			if [4]byte(got.Pix[i:]) != [4]byte(want.Pix[i:]) {
				t.Errorf("%s: pixel (%d, %d) %v, want %v", when, i/4%vw, i/4/vw, got.Pix[i:i+4], want.Pix[i:i+4])
				break
			}
		}
	}
}
