package page

import "testing"

// TestSVGMaskBigTextComposited checks text too big for glyph masks, under
// the scale that fits an SVG root of a fractional height to its pixels,
// cut out of a mask in a composited layer, as docker.com's footer cuts its
// wordmark: drawn, as a path, and all of it, though the mask's layer
// starts below the composited one's top.
func TestSVGMaskBigTextComposited(t *testing.T) {
	const src = `<html style="scrollbar-width:none"><body style="margin:0;background:#101010">
<div style="height:60px"></div>
<div style="position:relative;height:19.5vw;overflow:hidden">
<div style="position:absolute;inset:0;background:#36f"></div>
<div style="position:absolute;left:0;right:0;top:calc(-100% - 2px);bottom:-2px;will-change:transform">
<svg style="display:block;width:100%;height:100%;overflow:visible"><defs><mask id="m" maskUnits="userSpaceOnUse" x="0" y="0" width="100%" height="100%"><rect width="100%" height="100%" fill="#fff"/><text x="50%" y="100%" dy="0.12em" text-anchor="middle" fill="#000" style="font:30vw sans-serif;letter-spacing:-0.04em">docker</text></mask></defs><rect width="100%" height="100%" mask="url(#m)" fill="#101010"/></svg>
</div></div>
<div style="height:200px;background:#1c1c1c"></div>`
	img := viewport(openScrolled(t, src, 1280, 500))
	// Chrome's pixels.
	const blue, ether = 0xff3366ff, 0xff101010
	for _, c := range []struct {
		x, y int
		want uint32
	}{
		{269, 77, ether}, {269, 81, blue}, {269, 109, blue}, {269, 200, blue}, {720, 100, blue},
		{244, 109, ether}, {20, 200, ether}, {400, 200, ether},
	} {
		i := img.PixOffset(c.x, c.y)
		px := img.Pix[i : i+4]
		got := uint32(px[3])<<24 | uint32(px[0])<<16 | uint32(px[1])<<8 | uint32(px[2])
		if got != c.want {
			t.Errorf("(%d, %d) = %08x, want %08x", c.x, c.y, got, c.want)
		}
	}
}
