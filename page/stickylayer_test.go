package page

import (
	"image"
	"slices"
	"testing"

	"github.com/samyfodil/avrid/compose"
)

// TestStickyLayersOverStickyHero checks, as docker.com has them, a sticky
// header whose bar filters its backdrop and a fixed cookie banner over a
// sticky hero the page scrolls over: as Chrome composites them, the hero,
// the header and the banner are drawn on layers of their own, which a
// compositor places as it scrolls the page, and what is painted after the
// hero over it on one over it, the bar filtering what is under it.
func TestStickyLayersOverStickyHero(t *testing.T) {
	const src = `<!doctype html><html style="scrollbar-width:none"><body style="margin:0;font:16px sans-serif;background:#f4f1ec">
<header style="position:sticky;top:0;z-index:19;padding:12px 16px 0">
<div style="position:relative;z-index:1;height:56px;border-radius:8px;background:rgba(250,248,244,.7);backdrop-filter:blur(24px) saturate(1.2);display:flex;align-items:center;padding:0 16px;gap:24px">
<b>logo</b><span>Products</span><span>Solutions</span><span style="margin-left:auto;background:#3d5afe;color:#fff;padding:8px 12px">Contact sales</span></div></header>
<section style="position:sticky;top:0;height:500px;background:#111;color:#fff;font-size:40px;padding:120px 40px;box-sizing:border-box">Hero text</section>
<main style="position:relative;background:#f4f1ec">
<div style="height:300px;margin:40px;background:linear-gradient(90deg,#e33,#33e)"></div>
<div style="height:300px;margin:40px;background:#222;color:#fff;font-size:30px;padding:20px">Dark card with text</div>
<div style="height:300px;margin:40px;background:repeating-linear-gradient(45deg,#fc0 0 20px,#09f 20px 40px)"></div>
<div style="height:900px"></div>
</main>
<div style="position:fixed;left:0;right:0;bottom:0;z-index:99;background:#fff;box-shadow:0 -2px 8px rgba(0,0,0,.2);padding:20px;display:flex;gap:16px"><span>We use cookies.</span><button>Accept</button></div>
</body></html>`
	type px struct {
		x, y int
		want uint32
	}
	// Chrome's pixels.
	for _, c := range []struct {
		scroll int
		pxs    []px
	}{
		{400, []px{{8, 40, 0x111111}, {300, 30, 0xb4b3b0}, {640, 60, 0xb4b3b0}, {1000, 25, 0xb4b3b0}, {640, 300, 0x903390}, {640, 600, 0x222222}, {300, 770, 0xffffff}, {1000, 770, 0xffffff}}},
		{700, []px{{8, 40, 0xf4f1ec}, {640, 100, 0x903390}, {640, 500, 0x222222}, {300, 770, 0xffffff}, {1000, 770, 0xffffff}}},
	} {
		p := openScrolled(t, src, 1280, 800)
		p.ScrollTo(0, float64(c.scroll))
		img := viewport(p)
		var ids []uint64
		for _, l := range p.ViewportLayers(image.Point{}, nil) {
			ids = append(ids, l.ID)
			// The header's bar filters what scrolls under it as a
			// compositor draws it, its pixels keeping their versions.
			if l.ID == LayerPlane+1 && (l.Backdrop == nil || len(l.Bands) == 0 || slices.Contains(l.Bands, 0)) {
				t.Errorf("scrolled to %d: the header's layer has backdrop %v and band versions %v", c.scroll, l.Backdrop, l.Bands)
			}
		}
		// The page, the hero, what scrolls over it, the header, the banner.
		want := []uint64{LayerContent, LayerPlane, LayerFader, LayerPlane + 1, LayerPlane + 2}
		if !slices.Equal(ids, want) {
			t.Errorf("scrolled to %d: layers %v, want %v", c.scroll, ids, want)
		}
		// A compositor scrolling the layers it keeps places the sticky ones
		// where the page scrolled that far does.
		var placed []compose.Layer
		for _, l := range p.ViewportLayers(image.Point{}, nil) {
			if l.Place != nil {
				if l.Src, l.At, _ = l.Place(150); !l.Src.Empty() {
					placed = append(placed, l)
				}
			}
		}
		p.ScrollTo(0, float64(c.scroll+150))
		k := 0
		for _, l := range p.ViewportLayers(image.Point{}, nil) {
			if l.Place == nil || l.Src.Empty() {
				continue
			}
			if k >= len(placed) || placed[k].Src != l.Src || placed[k].At != l.At {
				t.Errorf("scrolled to %d and 150 further: sticky layer %d at %v from %v, placed at %v", c.scroll, l.ID, l.At, l.Src, placed)
			}
			k++
		}
		if k != len(placed) || k == 0 {
			t.Errorf("scrolled to %d and 150 further: %d sticky layers in view, %d placed", c.scroll, k, len(placed))
		}
		p.ScrollTo(0, float64(c.scroll))
		for _, q := range c.pxs {
			i := img.PixOffset(q.x, q.y)
			got := uint32(img.Pix[i])<<16 | uint32(img.Pix[i+1])<<8 | uint32(img.Pix[i+2])
			d := 0
			for s := 0; s < 24; s += 8 {
				e := int(got>>s&0xff) - int(q.want>>s&0xff)
				d = max(d, e, -e)
			}
			if d > 2 {
				t.Errorf("scrolled to %d: (%d, %d) = %06x, want %06x", c.scroll, q.x, q.y, got, q.want)
			}
		}
	}
}

// TestStickyBackdropBlurs checks that a sticky header's bar, on a layer of
// its own, blurs the lines scrolling under it as Chrome does, rather than
// laying its color over them sharp.
func TestStickyBackdropBlurs(t *testing.T) {
	const src = `<!doctype html><html style="scrollbar-width:none"><body style="margin:0;font:16px sans-serif;background:#f4f1ec">
<header style="position:sticky;top:0;z-index:19;padding:12px 16px 0">
<div style="position:relative;z-index:1;height:56px;border-radius:8px;background:rgba(250,248,244,.7);backdrop-filter:blur(24px) saturate(1.2);display:flex;align-items:center;padding:0 16px;gap:24px">
<b>logo</b><span>Products</span></div></header>
<main style="position:relative;margin-top:-68px;height:3000px;background:repeating-linear-gradient(90deg,#000 0 1px,#f4f1ec 1px 200px)"></main>
</body></html>`
	// Chrome's red, unscrolled; the lines run the page's height, so
	// scrolled the same.
	xs := []int{170, 190, 199, 200, 201, 210, 300}
	want := map[int][]uint8{
		5:  {244, 244, 244, 0, 244, 244, 244},
		20: {248, 247, 247, 247, 247, 247, 248},
		40: {248, 247, 247, 247, 247, 247, 248},
		66: {248, 247, 247, 247, 247, 247, 248},
		75: {244, 244, 244, 0, 244, 244, 244},
	}
	for _, scroll := range []int{0, 400} {
		p := openScrolled(t, src, 1280, 800)
		p.ScrollTo(0, float64(scroll))
		img := viewport(p)
		for y, row := range want {
			for i, x := range xs {
				if got := img.Pix[img.PixOffset(x, y)]; max(got, row[i])-min(got, row[i]) > 2 {
					t.Errorf("scrolled to %d: (%d, %d) red %d, want %d", scroll, x, y, got, row[i])
				}
			}
		}
	}
}

// TestBackdropLayers checks a box filtering its backdrop painted over a
// sticky one, which Chrome composites on a layer of its own that starts
// with its backdrop, and a sticky header whose backdrop's filters a
// compositor does not run, which it lays out with the page.
func TestBackdropLayers(t *testing.T) {
	for _, c := range []struct {
		name, src string
		ys, xs    []int
		want      [][]uint32
		layered   bool
	}{{
		"over sticky", `<!doctype html><html style="scrollbar-width:none"><body style="margin:0;font:16px sans-serif;background:#fff">
<section style="position:sticky;top:0;height:300px;background:repeating-linear-gradient(90deg,#000 0 2px,#fc0 2px 40px)"></section>
<div style="position:relative;margin:-200px 100px 0;height:120px;background:rgba(255,255,255,.3);backdrop-filter:blur(8px) brightness(1.1)"></div>
<div style="height:2000px"></div>
</body></html>`,
		[]int{90, 110, 150, 210, 225}, []int{98, 100, 105, 120, 121, 139, 140, 141, 400, 699, 700, 702},
		[][]uint32{
			{0xffcc00, 0xffcc00, 0xffcc00, 0x000000, 0x000000, 0xffcc00, 0xffcc00, 0xffcc00, 0x000000, 0xffcc00, 0xffcc00, 0xffcc00},
			{0xffcc00, 0xffe94d, 0xffe74d, 0xfdda4d, 0xfdda4d, 0xffe84d, 0xffe84d, 0xffe84d, 0xfdda4d, 0xffe84d, 0xffcc00, 0xffcc00},
			{0xffcc00, 0xffe94d, 0xffe74d, 0xfdda4d, 0xfdda4d, 0xffe84d, 0xffe84d, 0xffe84d, 0xfdda4d, 0xffe84d, 0xffcc00, 0xffcc00},
			{0xffcc00, 0xffe94d, 0xffe74d, 0xfdda4d, 0xfdda4d, 0xffe84d, 0xffe84d, 0xffe84d, 0xfdda4d, 0xffe84d, 0xffcc00, 0xffcc00},
			{0xffcc00, 0xffcc00, 0xffcc00, 0x000000, 0x000000, 0xffcc00, 0xffcc00, 0xffcc00, 0x000000, 0xffcc00, 0xffcc00, 0xffcc00},
		}, true,
	}, {
		"drop shadow", `<!doctype html><html style="scrollbar-width:none"><body style="margin:0;font:16px sans-serif;background:#fff">
<header style="position:sticky;top:0;z-index:2;height:60px;background:rgba(255,255,255,.2);backdrop-filter:drop-shadow(4px 4px 0 #f00) blur(3px)"></header>
<main style="margin-top:-60px;height:3000px;background:repeating-linear-gradient(90deg,#000 0 2px,#4af 2px 40px)"></main>
</body></html>`,
		[]int{2, 20, 58, 62, 70}, []int{0, 1, 2, 3, 20, 38, 39, 40, 41, 42, 43, 60},
		[][]uint32{
			{0x507da3, 0x5281a9, 0x558ab5, 0x5a93c4, 0x69bbff, 0x5fa1d8, 0x5d9dd2, 0x5c9bcf, 0x5c9bcf, 0x5d9dd2, 0x5fa1d8, 0x69bbff},
			{0x507da3, 0x5281a9, 0x558ab5, 0x5a93c4, 0x69bbff, 0x5fa1d8, 0x5d9dd2, 0x5c9bcf, 0x5c9bcf, 0x5d9dd2, 0x5fa1d8, 0x69bbff},
			{0x507da3, 0x5281a9, 0x558ab5, 0x5a93c4, 0x69bbff, 0x5fa1d8, 0x5d9dd2, 0x5c9bcf, 0x5c9bcf, 0x5d9dd2, 0x5fa1d8, 0x69bbff},
			{0x000000, 0x000000, 0x44aaff, 0x44aaff, 0x44aaff, 0x44aaff, 0x44aaff, 0x000000, 0x000000, 0x44aaff, 0x44aaff, 0x44aaff},
			{0x000000, 0x000000, 0x44aaff, 0x44aaff, 0x44aaff, 0x44aaff, 0x44aaff, 0x000000, 0x000000, 0x44aaff, 0x44aaff, 0x44aaff},
		}, false,
	}} {
		p := openScrolled(t, c.src, 800, 600)
		img := viewport(p)
		l := p.list
		bd := false
		for _, q := range l.Planes.Slice() {
			bd = bd || q.Content && l.BackdropAt(q.Lo) != nil
		}
		if layered := l.FixedLayers.Len() > 0; layered != c.layered || bd != c.layered {
			t.Errorf("%s: %d fixed layers, a plane starting with a backdrop %v, want layered %v", c.name, l.FixedLayers.Len(), bd, c.layered)
		}
		for i, y := range c.ys {
			for j, x := range c.xs {
				o := img.PixOffset(x, y)
				got := uint32(img.Pix[o])<<16 | uint32(img.Pix[o+1])<<8 | uint32(img.Pix[o+2])
				d := 0
				for s := 0; s < 24; s += 8 {
					e := int(got>>s&0xff) - int(c.want[i][j]>>s&0xff)
					d = max(d, e, -e)
				}
				if d > 2 {
					t.Errorf("%s: (%d, %d) = %06x, want %06x", c.name, x, y, got, c.want[i][j])
				}
			}
		}
	}
}
