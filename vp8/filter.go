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
			if d.f.simple {
				if mbx > 0 {
					simpleFilter(p.y.buf, l+4, yi, ys, 1)
				}
				if mi.inner {
					for k := 4; k < 16; k += 4 {
						simpleFilter(p.y.buf, l, yi+k, ys, 1)
					}
				}
				if mby > 0 {
					simpleFilter(p.y.buf, l+4, yi, 1, ys)
				}
				if mi.inner {
					for k := 4; k < 16; k += 4 {
						simpleFilter(p.y.buf, l, yi+k*ys, 1, ys)
					}
				}
				continue
			}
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
			kern.VP8FilterLuma(p.y.buf, yi, ys, e, l, il, hl)
			ci := p.u.off + 8*mby*cs + 8*mbx
			kern.VP8FilterChroma(p.u.buf, p.v.buf, ci, cs, e, l, il, hl)
		}
	}
}

func iabs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func sclamp(x, lo, hi int) int { return max(lo, min(x, hi)) }

func clamp255(x int) uint8 { return uint8(max(0, min(x, 255))) }

// simpleFilter is the simple filter across the 16 edge pixels from index,
// iStep apart, with jStep across the edge.
func simpleFilter(pix []byte, limit, index, iStep, jStep int) {
	for n := 16; n > 0; n, index = n-1, index+iStep {
		p1, p0 := int(pix[index-2*jStep]), int(pix[index-jStep])
		q0, q1 := int(pix[index]), int(pix[index+jStep])
		if 4*iabs(p0-q0)+iabs(p1-q1) > 2*limit+1 {
			continue
		}
		a := 3*(q0-p0) + sclamp(p1-q1, -128, 127)
		a1, a2 := sclamp((a+4)>>3, -16, 15), sclamp((a+3)>>3, -16, 15)
		pix[index-jStep] = clamp255(p0 + a2)
		pix[index] = clamp255(q0 - a1)
	}
}
