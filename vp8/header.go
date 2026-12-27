package vp8

// headers parses the frame header in the first partition, first, and
// sets up the token partitions in rest (RFC 6386 sections 9 and 19.2).
func (d *Decoder) headers(first, rest []byte) error {
	f, fp := &d.f, &d.fp
	if len(first) == 0 && !d.WebP {
		return ErrTruncated
	}
	fp.init(first)
	if f.key {
		d.hdr.ColorSpace = bit01(fp.bit(128))
		d.hdr.Clamping = bit01(fp.bit(128))
		// init_frame: a key frame starts the probabilities and deltas over.
		d.fc.coef = defaultCoefProb
		d.fc.ymode = defaultYModeProb
		d.fc.uvmode = defaultUVModeProb
		d.fc.mv = defaultMVProb
		d.seg.absDelta = false
		d.seg.quant, d.seg.lf = [4]int{}, [4]int{}
		d.lfDelta.ref, d.lfDelta.mode = [4]int{}, [4]int{}
		d.signBias = [4]bool{}
	}
	s := &d.seg
	s.updateMap = false
	if s.enabled = fp.bit(128); s.enabled {
		s.updateMap = fp.bit(128)
		if fp.bit(128) {
			s.absDelta = fp.bit(128)
			for i := range s.quant {
				s.quant[i] = fp.opt(7)
			}
			for i := range s.lf {
				s.lf[i] = fp.opt(6)
			}
		}
		if s.updateMap {
			for i := range s.prob {
				s.prob[i] = 255
				if fp.bit(128) {
					s.prob[i] = uint8(fp.lit(8))
				}
			}
		}
	}
	f.simple = fp.bit(128)
	f.level = fp.lit(6)
	d.sharp = fp.lit(3)
	l := &d.lfDelta
	if l.enabled = fp.bit(128); l.enabled && fp.bit(128) {
		for i := range l.ref {
			if fp.bit(128) {
				l.ref[i] = fp.lit(6)
				if fp.bit(128) {
					l.ref[i] = -l.ref[i]
				}
			}
		}
		for i := range l.mode {
			if fp.bit(128) {
				l.mode[i] = fp.lit(6)
				if fp.bit(128) {
					l.mode[i] = -l.mode[i]
				}
			}
		}
	}
	if err := d.partitions(rest); err != nil {
		return err
	}
	d.quantizers()
	if !f.key {
		f.refreshGolden = fp.bit(128)
		f.refreshAlt = fp.bit(128)
		if !f.refreshGolden {
			f.copyGolden = fp.lit(2)
		}
		if !f.refreshAlt {
			f.copyAlt = fp.lit(2)
		}
		if f.copyGolden == 3 || f.copyAlt == 3 {
			return ErrFormat
		}
		d.signBias[refGolden] = fp.bit(128)
		d.signBias[refAlt] = fp.bit(128)
	}
	f.refreshEntropy = fp.bit(128)
	if !f.refreshEntropy {
		d.saved = d.fc
	}
	f.refreshLast = f.key || fp.bit(128)
	c := &d.fc.coef
	for i := range c {
		for j := range c[i] {
			for k := range c[i][j] {
				for m := range c[i][j][k] {
					if fp.bit(coefUpdateProb[i][j][k][m]) {
						c[i][j][k][m] = uint8(fp.lit(8))
					}
				}
			}
		}
	}
	if f.useSkip = fp.bit(128); f.useSkip {
		f.skipProb = uint8(fp.lit(8))
	}
	if !f.key {
		f.intraProb = uint8(fp.lit(8))
		f.lastProb = uint8(fp.lit(8))
		f.goldenProb = uint8(fp.lit(8))
		if fp.bit(128) {
			for i := range d.fc.ymode {
				d.fc.ymode[i] = uint8(fp.lit(8))
			}
		}
		if fp.bit(128) {
			for i := range d.fc.uvmode {
				d.fc.uvmode[i] = uint8(fp.lit(8))
			}
		}
		for i := range d.fc.mv {
			for j := range d.fc.mv[i] {
				if fp.bit(mvUpdateProb[i][j]) {
					if x := fp.lit(7); x != 0 {
						d.fc.mv[i][j] = uint8(x << 1)
					} else {
						d.fc.mv[i][j] = 1
					}
				}
			}
		}
	}
	if fp.eof() && d.WebP {
		return ErrTruncated
	}
	if f.level != 0 {
		d.filterParams()
	}
	return nil
}

// partitions sets up the token partitions: libvpx takes none empty or
// running past the data, libwebp cuts them to the data.
func (d *Decoder) partitions(rest []byte) error {
	f := &d.f
	f.nPart = 1 << d.fp.lit(2)
	n := 3 * (f.nPart - 1)
	if len(rest) < n {
		return ErrTruncated
	}
	sizes, data := rest[:n], rest[n:]
	for i := range f.nPart - 1 {
		ps := int(sizes[3*i]) | int(sizes[3*i+1])<<8 | int(sizes[3*i+2])<<16
		if ps > len(data) || ps == 0 && !d.WebP {
			if !d.WebP {
				return ErrTruncated
			}
			ps = len(data)
		}
		d.op[i].init(data[:ps])
		data = data[ps:]
	}
	if len(data) == 0 {
		return ErrTruncated
	}
	d.op[f.nPart-1].init(data)
	return nil
}

// quantizers reads the quantizer indices and sets each segment's
// factors, as vp8cx_init_de_quantizer and vp8_mb_init_dequantizer do;
// libvpx clamps a segment's index before adding the deltas, libwebp only
// after.
func (d *Decoder) quantizers() {
	fp, f := &d.fp, &d.f
	base := fp.lit(7)
	var dq [5]int // Y1 DC, Y2 DC, Y2 AC, UV DC, UV AC
	for i := range dq {
		dq[i] = fp.opt(4)
	}
	for s := range f.quant {
		q := base
		if d.seg.enabled {
			q = d.seg.quant[s]
			if !d.seg.absDelta {
				q += base
			}
			if !d.WebP {
				q = max(0, min(q, 127))
			}
		}
		at := func(t *[128]uint16, i int) int32 { return int32(t[max(0, min(q+i, 127))]) }
		m := &f.quant[s]
		m[0] = [2]int32{at(&dcQ, dq[0]), at(&acQ, 0)}
		m[1] = [2]int32{2 * at(&dcQ, dq[1]), max(8, at(&acQ, dq[2])*101581>>16)}
		m[2] = [2]int32{min(at(&dcQ, dq[3]), 132), at(&acQ, dq[4])}
	}
}

// filterParams sets the loop filter's thresholds for each segment,
// reference and mode, as vp8_loop_filter_frame_init: libvpx clamps a
// segment's level before adding the deltas, libwebp only after.
func (d *Decoder) filterParams() {
	f := &d.f
	for s := range f.filters {
		lvSeg := f.level
		if d.seg.enabled {
			lvSeg = d.seg.lf[s]
			if !d.seg.absDelta {
				lvSeg += f.level
			}
			if !d.WebP {
				lvSeg = max(0, min(lvSeg, 63))
			}
		}
		for ref := range 4 {
			for mode := range 4 {
				lv := lvSeg
				if d.lfDelta.enabled {
					lv += d.lfDelta.ref[ref]
					if ref != refIntra || mode == 0 {
						lv += d.lfDelta.mode[mode]
					}
				}
				f.filters[s][ref][mode] = d.thresholds(max(0, min(lv, 63)))
			}
		}
	}
}

// thresholds are the loop filter's limits for level lv, as
// vp8_loop_filter_update_sharpness and the high edge variance thresholds
// of lf_init give them; limit is the inner edges' edge limit.
func (d *Decoder) thresholds(lv int) filterParams {
	if lv == 0 {
		return filterParams{}
	}
	il := lv
	if d.sharp > 0 {
		if d.sharp > 4 {
			il >>= 2
		} else {
			il >>= 1
		}
		il = min(il, 9-d.sharp)
	}
	il = max(il, 1)
	p := filterParams{limit: uint8(2*lv + il), ilevel: uint8(il)}
	switch {
	case d.f.key && lv >= 40:
		p.hev = 2
	case d.f.key && lv >= 15:
		p.hev = 1
	case lv >= 40:
		p.hev = 3
	case lv >= 20:
		p.hev = 2
	case lv >= 15:
		p.hev = 1
	}
	return p
}
