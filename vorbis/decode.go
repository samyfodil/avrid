package vorbis

import "math"

// audio decodes an audio packet as vorbis_parse_audio_packet does, into
// d.planes, and gives the number of samples it completes.
func (d *Decoder) audio(r *reader) (int, bool) {
	if r.bit() {
		return 0, false
	}
	mn := 0
	if len(d.modes) > 1 {
		mn = int(r.bits(ilog(uint32(len(d.modes) - 1))))
		if mn >= len(d.modes) {
			return 0, false
		}
	}
	md := &d.modes[mn]
	mp := &d.mappings[md.mapping]
	bf := 0
	if md.long {
		bf = 1
	}
	bs := d.bs[bf]
	vlen := bs / 2
	prev := d.prev
	if bf == 1 {
		// FFmpeg takes the next window's flag for the previous one's.
		if code := r.bits(2); prev < 0 {
			prev = int(code >> 1)
		}
	} else if prev < 0 {
		prev = 0
	}
	clear(d.res[:d.ch*vlen])
	for _, c := range d.chans {
		clear(c[:vlen])
	}

	var noResidue [255]bool
	for i := range d.ch {
		f := &d.floors[mp.floor[0]]
		if mp.submaps > 1 {
			f = &d.floors[mp.floor[mp.mux[i]]]
		}
		var unused, ok bool
		if f.typ == 1 {
			unused, ok = d.floor1(r, f, d.chans[i])
		} else {
			unused, ok = d.floor0(r, f, d.chans[i], bf)
		}
		if !ok {
			return 0, false
		}
		noResidue[i] = unused
	}
	for i := mp.steps - 1; i >= 0; i-- {
		m, a := mp.magnitude[i], mp.angle[i]
		if !(noResidue[m] && noResidue[a]) {
			noResidue[m], noResidue[a] = false, false
		}
	}

	var resChan [255]uint8
	var skip [255]bool
	at, left, slot := 0, d.ch, 0
	for i := range mp.submaps {
		ch := 0
		for j := range d.ch {
			if mp.submaps == 1 || i == int(mp.mux[j]) {
				resChan[j] = uint8(slot)
				skip[ch] = noResidue[j]
				ch++
				slot++
			}
		}
		if left < ch {
			return 0, false
		}
		if ch > 0 && !d.residue(r, &d.residues[mp.residue[i]], ch, skip[:ch], d.res[at:], vlen, left) {
			return 0, false
		}
		at += ch * vlen
		left -= ch
	}
	if left > 0 {
		return 0, false
	}

	for i := mp.steps - 1; i >= 0; i-- {
		m := int(resChan[mp.magnitude[i]]) * vlen
		a := int(resChan[mp.angle[i]]) * vlen
		couple(d.res[m:m+vlen], d.res[a:a+vlen])
	}

	for j := d.ch - 1; j >= 0; j-- {
		res := d.res[int(resChan[j])*vlen:][:vlen]
		f := d.chans[j][:vlen]
		for k := range f {
			f[k] = float32(f[k] * res[k])
		}
		d.mdct[bf].transform(res, f)
	}

	n := (bs + d.bs[prev]) / 4
	bs0, bs1 := d.bs[0], d.bs[1]
	win := d.win[bf&prev]
	for j := range d.ch {
		buf := d.res[int(resChan[j])*vlen:][:vlen]
		saved := d.saved[j*bs1/4:][:bs1/4]
		out := d.chans[j]
		switch {
		case bf == prev:
			overlap(out, saved, buf, win, bs/4)
		case bf > prev:
			overlap(out, saved, buf, win, bs0/4)
			copy(out[bs0/2:], buf[bs0/4:][:(bs1-bs0)/4])
		default:
			copy(out, saved[:(bs1-bs0)/4])
			overlap(out[(bs1-bs0)/4:], saved[(bs1-bs0)/4:], buf, win, bs0/4)
		}
		copy(saved, buf[bs/4:bs/2])
	}
	d.prev = bf
	return n, true
}

// overlap is vector_fmul_window: the n samples of a and the first n of b
// crossfaded by the 2n of w into 2n of out, products rounded singly.
func overlap(out, a, b, w []float32, n int) {
	out, a, b, w = out[:2*n], a[:n], b[:n], w[:2*n]
	for i := range n {
		s0, s1 := a[i], b[n-1-i]
		wi, wj := w[i], w[2*n-1-i]
		out[i] = float32(s0*wj) - float32(s1*wi)
		out[2*n-1-i] = float32(s0*wi) + float32(s1*wj)
	}
}

// couple undoes square polar coupling as ff_vorbis_inverse_coupling_sse
// does, whose signed zeros differ from the C version's.
func couple(mag, ang []float32) {
	ang = ang[:len(mag)]
	for i, m := range mag {
		a := ang[i]
		t := a
		if 0 <= m {
			t = -a
		}
		var add, sub float32
		if 0 <= a {
			add = t
		} else {
			sub = t
		}
		ang[i] = add + m
		mag[i] = m - sub
	}
}

var floor1Range = [4]uint32{256, 128, 86, 64}

// floor1 decodes a floor 1 curve into vec as vorbis_floor1_decode does,
// and reports whether the channel is unused.
func (d *Decoder) floor1(r *reader, f *floor, vec []float32) (unused, ok bool) {
	if !r.bit() {
		return true, true
	}
	rng := floor1Range[f.mult-1]
	var ys, final [258]uint16
	var flag [258]bool
	nb := ilog(rng - 1)
	ys[0], ys[1] = uint16(r.bits(nb)), uint16(r.bits(nb))
	at := 2
	for _, cl := range f.partClass[:f.partitions] {
		dim := int(f.classDims[cl])
		cbits := f.classSubs[cl]
		csub := uint32(1)<<cbits - 1
		var cval uint32
		if cbits != 0 {
			// An invalid codeword's -1 picks books unchecked, as in FFmpeg.
			cval = uint32(int32(r.vlc(&d.books[f.classBook[cl]])))
		}
		for j := range dim {
			b := f.subBooks[cl][cval&csub]
			cval >>= cbits
			ys[at+j] = 0
			if b > -1 {
				v := r.vlc(&d.books[b])
				if v < 0 {
					return false, false
				}
				ys[at+j] = uint16(v)
			}
		}
		at += dim
	}

	flag[0], flag[1] = true, true
	final[0], final[1] = ys[0], ys[1]
	for i := 2; i < len(f.list); i++ {
		lo, hi := f.list[i].low, f.list[i].high
		dy := int(final[hi]) - int(final[lo])
		adx := int(f.list[hi].x) - int(f.list[lo].x)
		off := abs(dy) * (int(f.list[i].x) - int(f.list[lo].x)) / adx
		pred := int(final[lo]) + off
		if dy < 0 {
			pred = int(final[lo]) - off
		}
		val := uint32(ys[i])
		high, low := rng-uint32(pred), uint32(pred)
		room := low * 2
		if high < low {
			room = high * 2
		}
		if val == 0 {
			flag[i] = false
			final[i] = clipUint16(int32(pred))
			continue
		}
		flag[lo], flag[hi], flag[i] = true, true, true
		var y uint32
		switch {
		case val >= room && high > low:
			y = val - low + uint32(pred)
		case val >= room:
			y = uint32(pred) - val + high - 1
		case val&1 != 0:
			y = uint32(pred) - (val+1)/2
		default:
			y = uint32(pred) + val/2
		}
		final[i] = clipUint16(int32(y))
	}
	renderList(f.list, final[:], flag[:], f.mult, vec, int(f.list[1].x))
	return false, true
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clipUint16(a int32) uint16 {
	if a&^0xffff != 0 {
		return uint16(^a >> 31)
	}
	return uint16(a)
}

func dB(y int) float32 {
	return inverseDB[min(max(y, 0), 255)]
}

// renderList draws the floor's line segments, as
// ff_vorbis_floor1_render_list does.
func renderList(l []point, y []uint16, flag []bool, mult int, out []float32, n int) {
	lx, ly := 0, int(y[0])*mult
	for i := 1; i < len(l); i++ {
		p := l[i].sort
		if flag[p] {
			x1, y1 := int(l[p].x), int(y[p])*mult
			if lx < n {
				renderLine(lx, ly, min(x1, n), y1, out)
			}
			lx, ly = x1, y1
		}
		if lx >= n {
			break
		}
	}
	if lx < n {
		renderLine(lx, ly, n, ly, out)
	}
}

// renderLine is vorbis.c's render_line with render_line_unrolled.
func renderLine(x0, y0, x1, y1 int, buf []float32) {
	dy, adx := y1-y0, x1-x0
	ady := abs(dy)
	sy := 1
	if dy < 0 {
		sy = -1
	}
	buf[x0] = dB(y0)
	if ady*2 <= adx {
		err, y := -adx, y0
		base := x1 - 1
		x := x0 - base
		for {
			if x++; x >= 0 {
				break
			}
			err += ady
			if err >= 0 {
				err += ady - adx
				y += sy
				buf[base+x] = dB(y)
				x++
			}
			buf[base+x] = dB(y)
		}
		if x <= 0 {
			if err+ady >= 0 {
				y += sy
			}
			buf[base+x] = dB(y)
		}
		return
	}
	step := dy / adx
	err, y := -adx, y0
	ady -= abs(step) * adx
	for x := x0 + 1; x < x1; x++ {
		y += step
		err += ady
		if err >= 0 {
			err -= adx
			y += sy
		}
		buf[x] = dB(y)
	}
}

// floor0 decodes a floor 0 curve into vec as vorbis_floor0_decode does,
// and reports whether the channel is unused. Go's math stands in for
// libm's double cos and exp, and may differ from glibc's in a double's
// last bit, which rounding to float hides in all but at most about one
// value in 2^29.
func (d *Decoder) floor0(r *reader, f *floor, vec []float32, bf int) (unused, ok bool) {
	if f.ampBits == 0 {
		return true, true
	}
	amp := r.bits64(f.ampBits)
	if amp == 0 {
		return true, true
	}
	bi := r.bits(ilog(uint32(len(f.books))))
	if bi >= uint32(len(f.books)) {
		bi = 0
	}
	b := &d.books[f.books[bi]]
	if b.vectors == nil {
		return false, false
	}
	lsp := f.lsp
	var last float32
	for n := 0; n < f.order; n += b.dims {
		v := r.vlc(b)
		if v < 0 {
			return false, false
		}
		v *= b.dims
		for k := range b.dims {
			lsp[n+k] = b.vectors[v+k] + last
		}
		last = lsp[n+b.dims-1]
	}
	wstep := float32(math.Pi / float64(f.barkSize))
	for i := range f.order {
		lsp[i] = float32(2 * math.Cos(float64(lsp[i])))
	}
	m := f.barkMap[bf]
	for i := 0; i < len(m)-1; {
		at := m[i]
		p, q := float32(0.5), float32(0.5)
		w := float32(2 * math.Cos(float64(wstep*float32(at))))
		j := 0
		for ; j+1 < f.order; j += 2 {
			q *= lsp[j] - w
			p *= lsp[j+1] - w
		}
		// The products are rounded before p+q, which may not fuse them.
		if j == f.order {
			p = float32(p * (p * (2 - w)))
			q = float32(q * (q * (2 + w)))
		} else {
			q *= w - lsp[j]
			p = float32(p * (p * (4 - float32(w*w))))
			q = float32(q * q)
		}
		if p+q == 0 {
			return false, false
		}
		scale := float64(uint64(1)<<f.ampBits - 1)
		e := float64(amp*uint64(f.ampOffset)) / float64(scale*math.Sqrt(float64(p+q)))
		v := float32(math.Exp((e - float64(f.ampOffset)) * float64(float32(0.11512925))))
		for {
			vec[i] = v
			if i++; m[i] != at {
				break
			}
		}
	}
	return false, true
}

// residue decodes residue vectors into vec, a block of vlen per channel,
// as vorbis_residue_decode_internal does.
func (d *Decoder) residue(r *reader, s *residue, ch int, skip []bool, vec []float32, vlen, left int) bool {
	if s.typ > 2 {
		return false
	}
	cpc := d.books[s.classBook].dims
	maxOut := uint32(ch-1) * uint32(vlen)
	ptns := s.partitions
	bug := false
	used := ch
	if s.typ == 2 {
		for j := 1; j < ch; j++ {
			skip[0] = skip[0] && skip[j]
		}
		if skip[0] {
			return true
		}
		used = 1
		maxOut += s.end / uint32(ch)
	} else {
		maxOut += s.end
	}
	room := uint32(left) * uint32(vlen)
	if maxOut > room {
		if maxOut > room+s.partSize*uint32(used)/uint32(ch) {
			return false
		}
		// libvorbis writes residues one partition past the block.
		ptns--
		bug = true
	}
	if s.classifs == nil {
		s.classifs = make([]uint8, s.partitions*d.ch)
	}

	for pass := 0; pass <= s.maxPass; pass++ {
		voff := int(s.begin)
		for pc := 0; pc < ptns; {
			if pass == 0 && !d.classify(r, s, skip[:used], pc, ptns) {
				return false
			}
			for i := 0; i < cpc && pc < ptns; i++ {
				for j := range used {
					if skip[j] {
						continue
					}
					bi := s.books[s.classifs[j*ptns+pc]][pass]
					if bi < 0 || d.books[bi].vectors == nil {
						continue
					}
					b := &d.books[bi]
					dim := b.dims
					step := int(s.partSize) / dim
					if r.left() < 0 {
						return true
					}
					if !residueVectors(r, b, s.typ, vec, voff, j, ch, vlen, step) {
						return false
					}
				}
				pc++
				voff += int(s.partSize)
			}
		}
		if bug && pass == 0 {
			for j := range used {
				if !skip[j] {
					r.vlc(&d.books[s.classBook])
				}
			}
		}
	}
	return true
}

// residueVectors adds a partition's step vectors of b for channel j,
// laid out as residue type typ lays them.
func residueVectors(r *reader, b *book, typ uint16, vec []float32, voff, j, ch, vlen, step int) bool {
	dim := b.dims
	switch typ {
	case 0:
		at := voff + j*vlen
		for k := range step {
			c := r.vlc(b)
			if c < 0 {
				return false
			}
			v := b.vectors[c*dim:][:dim]
			for l, x := range v {
				vec[at+k+l*step] += x
			}
		}
	case 1:
		at := voff + j*vlen
		for range step {
			c := r.vlc(b)
			if c < 0 {
				return false
			}
			for _, x := range b.vectors[c*dim:][:dim] {
				vec[at] += x
				at++
			}
		}
	default:
		div, mod := voff/ch, voff%ch
		for range step {
			c := r.vlc(b)
			if c < 0 {
				return false
			}
			for _, x := range b.vectors[c*dim:][:dim] {
				vec[div+mod*vlen] += x
				if mod++; mod == ch {
					div++
					mod = 0
				}
			}
		}
	}
	return true
}

// classify reads the classes of the partitions from pc on, for each
// channel decoded, as setup_classifs does.
func (d *Decoder) classify(r *reader, s *residue, skip []bool, pc, ptns int) bool {
	b := &d.books[s.classBook]
	for j, sk := range skip {
		if sk {
			continue
		}
		t := r.vlc(b)
		if t < 0 {
			return false
		}
		for i := pc + b.dims - 1; i >= pc; i-- {
			q := t / s.classes
			if i < ptns {
				s.classifs[j*ptns+i] = uint8(t - q*s.classes)
			}
			t = q
		}
	}
	return true
}
