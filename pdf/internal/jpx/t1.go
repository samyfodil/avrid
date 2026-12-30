package jpx

// Tier-1: the embedded block coding of code-blocks (T.800 Annex D).

// Coefficient state bits. The low 8 say which neighbours are significant,
// the next 4 which of the four direct ones are negative.
const (
	fN     = 1
	fS     = 2
	fW     = 4
	fE     = 8
	fNW    = 16
	fNE    = 32
	fSW    = 64
	fSE    = 128
	fNneg  = 256
	fSneg  = 512
	fWneg  = 1024
	fEneg  = 2048
	fSig   = 4096
	fVisit = 8192
	fRef   = 16384
	fNeg   = 32768

	fNbr   = 0xff
	fSouth = fS | fSW | fSE | fSneg // masked in vertically causal mode
)

// Contexts (T.800 Table D.7 numbering: 0-8 ZC, 9-13 SC, 14-16 MR).
const (
	ctxRL  = 17
	ctxUni = 18
)

// zcLUT is T.800 Table D.1 by band orientation and neighbour bits.
var zcLUT = func() (t [4][256]uint8) {
	for o := range 4 {
		for m := range 256 {
			bit := func(f int) int {
				if m&f != 0 {
					return 1
				}
				return 0
			}
			h := bit(fW) + bit(fE)
			v := bit(fN) + bit(fS)
			dg := bit(fNW) + bit(fNE) + bit(fSW) + bit(fSE)
			if o == 1 {
				h, v = v, h
			}
			var c int
			if o == 3 {
				hv := h + v
				switch {
				case dg >= 3:
					c = 8
				case dg == 2 && hv >= 1:
					c = 7
				case dg == 2:
					c = 6
				case dg == 1 && hv >= 2:
					c = 5
				case dg == 1 && hv == 1:
					c = 4
				case dg == 1:
					c = 3
				case hv >= 2:
					c = 2
				case hv == 1:
					c = 1
				}
			} else {
				switch {
				case h == 2:
					c = 8
				case h == 1 && v >= 1:
					c = 7
				case h == 1 && dg >= 1:
					c = 6
				case h == 1:
					c = 5
				case v == 2:
					c = 4
				case v == 1:
					c = 3
				case dg >= 2:
					c = 2
				case dg == 1:
					c = 1
				}
			}
			t[o][m] = uint8(c)
		}
	}
	return
}()

// scLUT is T.800 Table D.3: by the significance (low nibble N S W E) and
// negativity (high nibble) of the direct neighbours, the context and the
// bit the decoded symbol is XORed with, as ctx | xor<<7.
var scLUT = func() (t [256]uint8) {
	for i := range 256 {
		contrib := func(sig, neg int) int {
			if i&sig == 0 {
				return 0
			}
			if i&neg != 0 {
				return -1
			}
			return 1
		}
		h := max(-1, min(1, contrib(4, 64)+contrib(8, 128)))
		v := max(-1, min(1, contrib(1, 16)+contrib(2, 32)))
		x := 0
		if h < 0 || h == 0 && v < 0 {
			h, v, x = -h, -v, 1
		}
		var c int
		switch {
		case h == 1 && v == 1:
			c = 13
		case h == 1 && v == 0:
			c = 12
		case h == 1:
			c = 11
		case v == 1:
			c = 10
		default:
			c = 9
		}
		t[i] = uint8(c | x<<7)
	}
	return
}()

// t1 decodes one code-block at a time; its buffers are reused.
type t1 struct {
	w, h    int
	fstride int
	data    []int32  // magnitudes ×2, rows of w
	flags   []uint16 // by stripe: (w+2) columns of 4
	ctx     [19]uint8
	mq      mqDec
	raw     rawDec
	zc      *[256]uint8
	vsc     bool
}

func (t *t1) resetCtx() {
	t.ctx = [19]uint8{}
	t.ctx[0] = 4 << 1
	t.ctx[ctxRL] = 3 << 1
	t.ctx[ctxUni] = 46 << 1
}

func (t *t1) setup(w, h int, orient int, vsc bool) {
	t.w, t.h = w, h
	t.fstride = (w + 2) * 4
	n := ((h+3)/4 + 2) * t.fstride
	if cap(t.flags) < n {
		t.flags = make([]uint16, n)
	}
	t.flags = t.flags[:n]
	clear(t.flags)
	if cap(t.data) < w*h {
		t.data = make([]int32, w*h)
	}
	t.data = t.data[:w*h]
	clear(t.data)
	t.zc = &zcLUT[orient]
	t.vsc = vsc
	t.resetCtx()
}

// setSig marks the coefficient at flag index i, row r of its stripe,
// significant and tells its neighbours.
func (t *t1) setSig(i, r int, neg bool) {
	f := t.flags
	n, s := i-1, i+1
	if r == 0 {
		n = i - t.fstride + 3
	}
	if r == 3 {
		s = i + t.fstride - 3
	}
	if neg {
		f[i] |= fSig | fNeg
		f[n] |= fS | fSneg
		f[s] |= fN | fNneg
		f[i-4] |= fE | fEneg
		f[i+4] |= fW | fWneg
	} else {
		f[i] |= fSig
		f[n] |= fS
		f[s] |= fN
		f[i-4] |= fE
		f[i+4] |= fW
	}
	f[n-4] |= fSE
	f[n+4] |= fSW
	f[s-4] |= fNE
	f[s+4] |= fNW
}

// nbr is a coefficient's flags as its contexts see them: in vertically
// causal mode the next stripe does not count.
func (t *t1) nbr(f uint16, r int) uint16 {
	if t.vsc && r == 3 {
		return f &^ fSouth
	}
	return f
}

func scIndex(f uint16) int { return int(f&0xf) | int(f>>8&0xf)<<4 }

func (t *t1) decodeSign(f uint16) bool {
	s := scLUT[scIndex(f)]
	return t.mq.decode(&t.ctx[s&0x7f])^int(s>>7) != 0
}

// sigPass is the significance propagation pass at bit-plane p (D.3.1).
func (t *t1) sigPass(p int, raw bool) {
	one := int32(3) << p
	f := t.flags
	for y0 := 0; y0 < t.h; y0 += 4 {
		rows := min(4, t.h-y0)
		base := t.fstride*(y0/4+1) + 4
		for x := range t.w {
			fi := base + 4*x
			for r := range rows {
				fl := t.nbr(f[fi+r], r)
				if fl&fSig != 0 || fl&fNbr == 0 {
					continue
				}
				var bit int
				if raw {
					bit = t.raw.bit()
				} else {
					bit = t.mq.decode(&t.ctx[t.zc[fl&fNbr]])
				}
				if bit != 0 {
					var neg bool
					if raw {
						neg = t.raw.bit() != 0
					} else {
						neg = t.decodeSign(fl)
					}
					t.setSig(fi+r, r, neg)
					t.data[(y0+r)*t.w+x] = one
				}
				f[fi+r] |= fVisit
			}
		}
	}
}

// refPass is the magnitude refinement pass (D.3.3).
func (t *t1) refPass(p int, raw bool) {
	d := int32(1) << p
	f := t.flags
	for y0 := 0; y0 < t.h; y0 += 4 {
		rows := min(4, t.h-y0)
		base := t.fstride*(y0/4+1) + 4
		for x := range t.w {
			fi := base + 4*x
			for r := range rows {
				fl := f[fi+r]
				if fl&(fSig|fVisit) != fSig {
					continue
				}
				var bit int
				if raw {
					bit = t.raw.bit()
				} else {
					c := 14
					if fl&fRef != 0 {
						c = 16
					} else if t.nbr(fl, r)&fNbr != 0 {
						c = 15
					}
					bit = t.mq.decode(&t.ctx[c])
				}
				o := (y0+r)*t.w + x
				if bit != 0 {
					t.data[o] += d
				} else {
					t.data[o] -= d
				}
				f[fi+r] |= fRef
			}
		}
	}
}

// cleanPass is the cleanup pass (D.3.4), which also clears the marks of
// the significance pass.
func (t *t1) cleanPass(p int, segsym bool) {
	one := int32(3) << p
	f := t.flags
	for y0 := 0; y0 < t.h; y0 += 4 {
		rows := min(4, t.h-y0)
		base := t.fstride*(y0/4+1) + 4
		for x := range t.w {
			fi := base + 4*x
			r := 0
			if rows == 4 && (f[fi]|f[fi+1]|f[fi+2]|t.nbr(f[fi+3], 3))&(fNbr|fSig|fVisit) == 0 {
				if t.mq.decode(&t.ctx[ctxRL]) == 0 {
					continue
				}
				r = t.mq.decode(&t.ctx[ctxUni]) << 1
				r |= t.mq.decode(&t.ctx[ctxUni])
				t.setSig(fi+r, r, t.decodeSign(t.nbr(f[fi+r], r)))
				t.data[(y0+r)*t.w+x] = one
				r++
			}
			for ; r < rows; r++ {
				fl := t.nbr(f[fi+r], r)
				if fl&(fSig|fVisit) == 0 && t.mq.decode(&t.ctx[t.zc[fl&fNbr]]) != 0 {
					t.setSig(fi+r, r, t.decodeSign(fl))
					t.data[(y0+r)*t.w+x] = one
				}
				f[fi+r] &^= fVisit
			}
		}
	}
	if segsym {
		for range 4 {
			t.mq.decode(&t.ctx[ctxUni])
		}
	}
}

// decode decodes the passes of a code-block whose first coded bit-plane
// is p0, from the codeword segments segs of data.
func (t *t1) decode(data []byte, segs []segment, p0 int, cbsty uint8) {
	p := p0
	kind := 2 // cleanup first
	pass := 0
	off := 0
	for _, s := range segs {
		n := min(int(s.len), len(data)-off)
		if n < 0 {
			n = 0
		}
		seg := data[off : off+n]
		off += n
		raw := cbsty&cbBypass != 0 && pass >= 10 && kind != 2
		if raw {
			t.raw.init(seg)
		} else {
			t.mq.init(seg)
		}
		for range s.passes {
			if p < 0 {
				return
			}
			switch kind {
			case 0:
				t.sigPass(p, raw)
			case 1:
				t.refPass(p, raw)
			case 2:
				t.cleanPass(p, cbsty&cbSegSym != 0)
			}
			if cbsty&cbReset != 0 {
				t.resetCtx()
			}
			pass++
			if kind == 2 {
				kind = 0
				p--
			} else {
				kind++
			}
		}
	}
}
