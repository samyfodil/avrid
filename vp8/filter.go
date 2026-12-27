package vp8

import "github.com/samyfodil/avrid/kern"

// loopFilter filters the frame's macroblock edges in raster order, as
// vp8_loop_filter_frame: the normal filter on all three planes, or the
// simple one on luma alone.
func (d *Decoder) loopFilter() {
	p := &d.pics[d.cur]
	ys, cs := p.y.stride, p.u.stride
	for mby := range d.mbh {
		for mbx := range d.mbw {
			mi := &d.mbs[(mby+1)*(d.mbw+1)+mbx+1]
			f := mi.lf
			if f.limit == 0 {
				continue
			}
			l, il, hl := int(f.limit), int(f.ilevel), int(f.hev)
			yi := p.y.off + 16*mby*ys + 16*mbx
			e := 0
			if mbx > 0 {
				e |= kern.VP8Left
			}
			if mby > 0 {
				e |= kern.VP8Top
			}
			if mi.inner {
				e |= kern.VP8Inner
			}
			if d.f.simple {
				kern.VP8SimpleFilter(p.y.buf, yi, ys, e, l)
				continue
			}
			kern.VP8FilterLuma(p.y.buf, yi, ys, e, l, il, hl)
			ci := p.u.off + 8*mby*cs + 8*mbx
			kern.VP8FilterChroma(p.u.buf, p.v.buf, ci, cs, e, l, il, hl)
		}
	}
}
