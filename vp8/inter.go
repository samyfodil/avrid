package vp8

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
		for _, k := range [4]int{b, b + 1, b + 4, b + 5} {
			bx, by := 4*(k%4), 4*(k/4)
			d.predict(p.y.buf[yo+by*ys+bx:], ys, &ref.y, x+bx, y+by, sub[k], 4, 4)
		}
	}
	// build_4x4uvmvs: each chroma 4×4 block takes the average of the
	// vectors of the four luma blocks it covers.
	for i := range 2 {
		for j := range 2 {
			b := 8*i + 2*j
			c := mvec{
				average4(sub[b].y, sub[b+1].y, sub[b+4].y, sub[b+5].y),
				average4(sub[b].x, sub[b+1].x, sub[b+4].x, sub[b+5].x),
			}
			if d.f.full {
				c = mvec{c.y &^ 7, c.x &^ 7}
			}
			o := co + 4*i*cs + 4*j
			d.predict(p.u.buf[o:], cs, &ref.u, x/2+4*j, y/2+4*i, c, 4, 4)
			d.predict(p.v.buf[o:], cs, &ref.v, x/2+4*j, y/2+4*i, c, 4, 4)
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
// filtered with the six-tap or the bilinear filter.
func (d *Decoder) predict(dst []byte, stride int, pl *plane, x, y int, v mvec, w, h int) {
	x += int(v.x) >> 3
	y += int(v.y) >> 3
	fx, fy := int(v.x)&7, int(v.y)&7
	src, so, ss := d.source(pl, x, y, w, h)
	switch {
	case fx == 0 && fy == 0:
		for j := range h {
			copy(dst[j*stride:j*stride+w], src[so+j*ss:so+j*ss+w])
		}
	case d.f.bilinear:
		bilinearPredict(dst, stride, src, so, ss, fx, fy, w, h, &d.w.tmp)
	default:
		sixtapPredict(dst, stride, src, so, ss, fx, fy, w, h, &d.w.tmp)
	}
}

// source is where a w×h block at (x, y) of pl is read from, with the
// samples its filters take around it: the plane itself where its border
// holds them, else a copy with the edge samples repeated.
func (d *Decoder) source(pl *plane, x, y, w, h int) ([]byte, int, int) {
	b := d.border
	if x-2 >= -b && y-2 >= -b && x+w+3 <= pl.w+b && y+h+3 <= pl.h+b {
		return pl.buf, pl.off + y*pl.stride + x, pl.stride
	}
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

// sixtapPredict is vp8_sixtap_predict*_c: a horizontal pass over the rows
// the vertical pass takes, each sample rounded and clamped to 8 bits,
// then the vertical pass. A pass whose filter is the identity is skipped.
func sixtapPredict(dst []byte, ds int, src []byte, so, ss, fx, fy, w, h int, tmp *[21 * 16]byte) {
	if fy == 0 {
		sixtapH(dst, ds, src, so, ss, &sixtap[fx], w, h)
		return
	}
	if fx == 0 {
		sixtapV(dst, ds, src, so, ss, &sixtap[fy], w, h)
		return
	}
	t := tmp[:(h+5)*w]
	sixtapH(t, w, src, so-2*ss, ss, &sixtap[fx], w, h+5)
	sixtapV(dst, ds, t, 2*w, w, &sixtap[fy], w, h)
}

func sixtapH(dst []byte, ds int, src []byte, so, ss int, f *[6]int32, w, h int) {
	for j := range h {
		s := src[so+j*ss-2 : so+j*ss+w+3]
		o := dst[j*ds : j*ds+w]
		for i := range o {
			t := int32(s[i])*f[0] + int32(s[i+1])*f[1] + int32(s[i+2])*f[2] +
				int32(s[i+3])*f[3] + int32(s[i+4])*f[4] + int32(s[i+5])*f[5]
			o[i] = clip8((t + 64) >> 7)
		}
	}
}

func sixtapV(dst []byte, ds int, src []byte, so, ss int, f *[6]int32, w, h int) {
	for j := range h {
		o := dst[j*ds : j*ds+w]
		b := so + j*ss
		for i := range o {
			t := int32(src[b+i-2*ss])*f[0] + int32(src[b+i-ss])*f[1] + int32(src[b+i])*f[2] +
				int32(src[b+i+ss])*f[3] + int32(src[b+i+2*ss])*f[4] + int32(src[b+i+3*ss])*f[5]
			o[i] = clip8((t + 64) >> 7)
		}
	}
}

// bilinearPredict is vp8_bilinear_predict*_c: a horizontal pass over h+1
// rows, then a vertical one, rounding each.
func bilinearPredict(dst []byte, ds int, src []byte, so, ss, fx, fy, w, h int, tmp *[21 * 16]byte) {
	hf, vf := &bilinear[fx], &bilinear[fy]
	if fy == 0 {
		bilinearH(dst, ds, src, so, ss, hf, w, h)
		return
	}
	if fx == 0 {
		bilinearV(dst, ds, src, so, ss, vf, w, h)
		return
	}
	t := tmp[:(h+1)*w]
	bilinearH(t, w, src, so, ss, hf, w, h+1)
	bilinearV(dst, ds, t, 0, w, vf, w, h)
}

func bilinearH(dst []byte, ds int, src []byte, so, ss int, f *[2]int32, w, h int) {
	for j := range h {
		s := src[so+j*ss : so+j*ss+w+1]
		o := dst[j*ds : j*ds+w]
		for i := range o {
			o[i] = uint8((int32(s[i])*f[0] + int32(s[i+1])*f[1] + 64) >> 7)
		}
	}
}

func bilinearV(dst []byte, ds int, src []byte, so, ss int, f *[2]int32, w, h int) {
	for j := range h {
		a := src[so+j*ss : so+j*ss+w]
		b := src[so+(j+1)*ss : so+(j+1)*ss+w]
		o := dst[j*ds : j*ds+w]
		for i := range o {
			o[i] = uint8((int32(a[i])*f[0] + int32(b[i])*f[1] + 64) >> 7)
		}
	}
}
