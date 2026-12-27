package vp8

import "github.com/samyfodil/avrid/kern"

// interPredict writes an inter macroblock's prediction from its
// reference into p, as vp8_build_inter_predictors_mb. Samples beyond the
// reference's edges repeat its edge samples: what libvpx's borders and
// its clamping of the vectors that point past them give.
func (d *Decoder) interPredict(p *picture, mi *mbInfo, sub []mvec, mbx, mby int) {
	var ref *picture
	switch mi.ref {
	case refLast:
		ref = &d.pics[d.last]
	case refGolden:
		ref = &d.pics[d.golden]
	default:
		ref = &d.pics[d.altref]
	}
	ys, cs := p.y.stride, p.u.stride
	yo := p.y.off + 16*mby*ys + 16*mbx
	co := p.u.off + 8*mby*cs + 8*mbx
	x, y := 16*mbx, 16*mby
	if !mi.split {
		v := mi.mv
		d.predict(p.y.buf[yo:], ys, &ref.y, x, y, v, 16, 16)
		// The chroma vector is the luma one halved, rounded away from
		// zero, in eighths of a chroma sample.
		c := mvec{halve(v.y), halve(v.x)}
		if d.f.full {
			c = mvec{c.y &^ 7, c.x &^ 7}
		}
		d.predict(p.u.buf[co:], cs, &ref.u, x/2, y/2, c, 8, 8)
		d.predict(p.v.buf[co:], cs, &ref.v, x/2, y/2, c, 8, 8)
		return
	}
	for q := range 4 {
		b := 8*(q/2) + 2*(q%2)
		bx, by := 4*(b%4), 4*(b/4)
		if sub[b] == sub[b+1] && sub[b] == sub[b+4] && sub[b] == sub[b+5] {
			d.predict(p.y.buf[yo+by*ys+bx:], ys, &ref.y, x+bx, y+by, sub[b], 8, 8)
			continue
		}
		// Side by side blocks with one vector are one 8×4 block, as
		// build_inter_predictors2b predicts them.
		for _, k := range [2]int{b, b + 4} {
			bx, by := 4*(k%4), 4*(k/4)
			o := yo + by*ys + bx
			if sub[k] == sub[k+1] {
				d.predict(p.y.buf[o:], ys, &ref.y, x+bx, y+by, sub[k], 8, 4)
				continue
			}
			d.predict(p.y.buf[o:], ys, &ref.y, x+bx, y+by, sub[k], 4, 4)
			d.predict(p.y.buf[o+4:], ys, &ref.y, x+bx+4, y+by, sub[k+1], 4, 4)
		}
	}
	// build_4x4uvmvs: each chroma 4×4 block takes the average of the
	// vectors of the four luma blocks it covers.
	for i := range 2 {
		var c [2]mvec
		for j := range 2 {
			b := 8*i + 2*j
			c[j] = mvec{
				average4(sub[b].y, sub[b+1].y, sub[b+4].y, sub[b+5].y),
				average4(sub[b].x, sub[b+1].x, sub[b+4].x, sub[b+5].x),
			}
			if d.f.full {
				c[j] = mvec{c[j].y &^ 7, c[j].x &^ 7}
			}
		}
		o := co + 4*i*cs
		if c[0] == c[1] {
			d.predict(p.u.buf[o:], cs, &ref.u, x/2, y/2+4*i, c[0], 8, 4)
			d.predict(p.v.buf[o:], cs, &ref.v, x/2, y/2+4*i, c[0], 8, 4)
			continue
		}
		for j := range 2 {
			d.predict(p.u.buf[o+4*j:], cs, &ref.u, x/2+4*j, y/2+4*i, c[j], 4, 4)
			d.predict(p.v.buf[o+4*j:], cs, &ref.v, x/2+4*j, y/2+4*i, c[j], 4, 4)
		}
	}
}

func halve(v int16) int16 {
	if v < 0 {
		return (v - 1) / 2
	}
	return (v + 1) / 2
}

func average4(a, b, c, d int16) int16 {
	t := int(a) + int(b) + int(c) + int(d)
	if t < 0 {
		return int16((t - 4) / 8)
	}
	return int16((t + 4) / 8)
}

// predict writes the w×h block at dst, rows stride apart, predicted from
// plane pl at sample (x, y) moved by v eighths of a sample: copied, or
// filtered with the six-tap or the bilinear filter. It reads the plane
// itself where its border holds the samples the filters take around the
// block, else a copy with the edge samples repeated.
func (d *Decoder) predict(dst []byte, stride int, pl *plane, x, y int, v mvec, w, h int) {
	x += int(v.x) >> 3
	y += int(v.y) >> 3
	src, so, ss := pl.buf, pl.off+y*pl.stride+x, pl.stride
	if b := d.border; x-2 < -b || y-2 < -b || x+w+3 > pl.w+b || y+h+3 > pl.h+b {
		src, so, ss = d.emulate(pl, x, y, w, h)
	}
	if d.f.bilinear {
		kern.VP8Bilinear(dst, stride, src, so, ss, int(v.x)&7, int(v.y)&7, w, h, &d.w.tmp)
		return
	}
	kern.VP8SixTap(dst, stride, src, so, ss, int(v.x)&7, int(v.y)&7, w, h, &d.w.tmp)
}

// emulate copies the w×h block at (x, y) of pl with the samples its
// filters take around it, the samples outside pl repeating its edges.
func (d *Decoder) emulate(pl *plane, x, y, w, h int) ([]byte, int, int) {
	e := d.w.emu[:]
	es := w + 5
	for j := range h + 5 {
		sy := max(0, min(y-2+j, pl.h-1))
		row := pl.buf[pl.off+sy*pl.stride : pl.off+sy*pl.stride+pl.w]
		out := e[j*es : j*es+es]
		for i := range out {
			out[i] = row[max(0, min(x-2+i, pl.w-1))]
		}
	}
	return e, 2*es + 2, es
}
