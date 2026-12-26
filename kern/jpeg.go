package kern

import "encoding/binary"

// JPEGLookBits is how many bits of a JPEG Huffman code JPEGTable.Look
// decodes in one step.
const JPEGLookBits = 9

// A JPEGTable decodes a JPEG Huffman table's codes, MSB first. Look[the
// next JPEGLookBits bits] is a code of up to JPEGLookBits bits as its
// length<<8 | its symbol, or 0 for a longer one; such a code of length l
// is the next l bits as a number c if c <= MaxCode[l], and its symbol is
// Vals[uint8(c+Delta[l])]. MaxCode[l] is -1 where no code is l bits long.
// Fast[the next JPEGLookBits bits] is, where they hold an AC code of a
// coefficient and all its bits, the coefficient<<16 | the run of zeros
// before it<<8 | the bits they take, and 0 elsewhere.
type JPEGTable struct {
	Look    [1 << JPEGLookBits]uint16
	Fast    [1 << JPEGLookBits]int32
	MaxCode [18]int32
	Delta   [17]int32
	Vals    [256]uint8
}

// Build makes t the table of the canonical code with counts[l-1] codes of
// each length l for vals, in order, as a DHT segment gives them. It
// reports false where the counts give more codes of a length than fit.
func (t *JPEGTable) Build(counts *[16]uint8, vals []uint8) bool {
	clear(t.Look[:])
	clear(t.Fast[:])
	copy(t.Vals[:], vals)
	code, k := int32(0), int32(0)
	for l := 1; l <= 16; l++ {
		n := int32(counts[l-1])
		t.Delta[l] = k - code
		if code+n > 1<<l {
			return false
		}
		t.MaxCode[l] = -1
		if n > 0 {
			t.MaxCode[l] = code + n - 1
		}
		for i := range n {
			if l > JPEGLookBits {
				break
			}
			c, rs := code+i, vals[k+i]
			shift := JPEGLookBits - l
			for f := c << shift; f < (c+1)<<shift; f++ {
				t.Look[f] = uint16(l)<<8 | uint16(rs)
				if m := int(rs & 15); m != 0 && l+m <= JPEGLookBits {
					v := f >> (shift - m) & (1<<m - 1)
					if v < 1<<(m-1) {
						v += -1<<m + 1
					}
					t.Fast[f] = v<<16 | int32(rs>>4)<<8 | int32(l+m)
				}
			}
		}
		code = (code + n) << 1
		k += n
	}
	t.MaxCode[17] = 1<<31 - 1
	return true
}

// JPEGBits is the position of a reader of a JPEG scan's entropy-coded
// data: Bits holds NB bits of it at the top, MSB first, zeros below them,
// and Pos is where the bytes after them start.
type JPEGBits struct {
	Bits uint64
	NB   uint
	Pos  int
}

// jpegNatural is the natural order position of each coefficient in zigzag
// order.
var jpegNatural = [64]uint8{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// JPEGBlock decodes a baseline block from src at s: the DC difference with
// table dc, added to *pred and stored in blk[0], and the AC coefficients
// with table ac, stored in natural order. blk must be zeros. Before each
// code it tops s up to at least 32 bits, unstuffing each 0xFF 0x00 to
// 0xFF, while the 8 bytes from s.Pos are in src. It reports false, and
// leaves s and *pred as they were and blk with some coefficients stored,
// where the block needs what it leaves to the caller: a marker or fewer
// than 8 bytes of src to fill from, a code of more than 16 bits, a DC
// difference of more than 16 bits, an end of block with a run before it,
// or a run past the last coefficient.
func JPEGBlock(s *JPEGBits, src []byte, dc, ac *JPEGTable, pred *int32, blk *[64]int16) bool {
	if s.NB > 64 || s.Pos < 0 {
		panic("kern: bad JPEG bit state")
	}
	bits, nb, pos := s.Bits, s.NB, s.Pos
	// fill tops bits up to at least 57, or to 32 or more where src allows
	// no more bytes than that, reporting false where it cannot reach 32.
	fill := func() bool {
		for nb < 32 {
			if pos > len(src)-8 {
				return false
			}
			x := binary.BigEndian.Uint64(src[pos:])
			k := (63 - nb) >> 3
			// The 0xFF bytes of x have their top bit set in ff.
			y := ^x
			ff := (y - 0x0101010101010101) &^ y & 0x8080808080808080
			if ff>>(64-8*k) == 0 {
				bits |= x &^ (1<<(64-8*k) - 1) >> nb
				nb += 8 * k
				pos += int(k)
				continue
			}
			for nb <= 56 {
				c := src[pos]
				if c == 0xff {
					if src[pos+1] != 0 {
						return nb >= 32
					}
					pos++
				}
				pos++
				bits |= uint64(c) << (56 - nb)
				nb += 8
				if pos > len(src)-8 {
					break
				}
			}
		}
		return true
	}
	// decode is the symbol of the next code of t, false if it is longer
	// than 16 bits.
	decode := func(t *JPEGTable) (uint8, bool) {
		if e := t.Look[bits>>(64-JPEGLookBits)]; e != 0 {
			n := uint(e >> 8)
			bits <<= n
			nb -= n
			return uint8(e), true
		}
		for l := uint(JPEGLookBits + 1); l <= 16; l++ {
			if c := int32(bits >> (64 - l)); c <= t.MaxCode[l] {
				bits <<= l
				nb -= l
				return t.Vals[uint8(c+t.Delta[l])], true
			}
		}
		return 0, false
	}
	// receive is the next n bits as a coefficient of magnitude category n
	// (F.2.2.1 EXTEND).
	receive := func(n uint) int32 {
		if n == 0 {
			return 0
		}
		v := int32(bits >> (64 - n))
		bits <<= n
		nb -= n
		if v < 1<<(n-1) {
			v += -1<<n + 1
		}
		return v
	}
	if !fill() {
		return false
	}
	t, ok := decode(dc)
	if !ok || t > 16 {
		return false
	}
	p := *pred + receive(uint(t))
	blk[0] = int16(p)
	for k := 1; k < 64; k++ {
		if !fill() {
			return false
		}
		if e := ac.Fast[bits>>(64-JPEGLookBits)]; e != 0 {
			n := uint(e & 255)
			bits <<= n
			nb -= n
			if k += int(e >> 8 & 15); k > 63 {
				return false
			}
			blk[jpegNatural[k]] = int16(e >> 16)
			continue
		}
		rs, ok := decode(ac)
		if !ok {
			return false
		}
		r, n := int(rs>>4), uint(rs&15)
		if n == 0 {
			if r != 15 {
				if r != 0 {
					return false
				}
				break
			}
			k += 15
			continue
		}
		if k += r; k > 63 {
			return false
		}
		blk[jpegNatural[k]] = int16(receive(n))
	}
	s.Bits, s.NB, s.Pos = bits, nb, pos
	*pred = p
	return true
}

// jpegFill tops bits, holding nb bits of a scan's data, up from src at pos
// as JPEGBlock does, reporting false where it cannot reach 32 bits.
func jpegFill(src []byte, bits uint64, nb uint, pos int) (uint64, uint, int, bool) {
	for nb < 32 {
		if pos > len(src)-8 {
			return bits, nb, pos, false
		}
		x := binary.BigEndian.Uint64(src[pos:])
		k := (63 - nb) >> 3
		y := ^x
		ff := (y - 0x0101010101010101) &^ y & 0x8080808080808080
		if ff>>(64-8*k) == 0 {
			bits |= x &^ (1<<(64-8*k) - 1) >> nb
			nb += 8 * k
			pos += int(k)
			continue
		}
		for nb <= 56 {
			c := src[pos]
			if c == 0xff {
				if src[pos+1] != 0 {
					return bits, nb, pos, nb >= 32
				}
				pos++
			}
			pos++
			bits |= uint64(c) << (56 - nb)
			nb += 8
			if pos > len(src)-8 {
				break
			}
		}
	}
	return bits, nb, pos, true
}

// jpegLong is the symbol and length of t's code of more than JPEGLookBits
// bits at the top of bits, length 0 for one of more than 16.
func jpegLong(t *JPEGTable, bits uint64) (uint8, uint) {
	for l := uint(JPEGLookBits + 1); l <= 16; l++ {
		if c := int32(bits >> (64 - l)); c <= t.MaxCode[l] {
			return t.Vals[uint8(c+t.Delta[l])], l
		}
	}
	return 0, 0
}

func checkJPEGBits(s *JPEGBits) {
	if s.NB > 64 || s.Pos < 0 {
		panic("kern: bad JPEG bit state")
	}
}

// JPEGDCFirst decodes the DC differences of a progressive DC first scan
// with point transform al for the blocks of coef, 64 coefficients each, in
// turn, with table dc, adding each to *pred and storing it shifted in the
// block's coefficient 0. It returns how many blocks it decoded, leaving s
// and *pred after them. It stops, as JPEGBlock does, at a block that needs
// what it leaves to the caller: a marker or fewer than 8 bytes of src to
// fill from, a code of more than 16 bits or a difference of more than 16.
func JPEGDCFirst(s *JPEGBits, src []byte, dc *JPEGTable, pred *int32, al uint, coef []int16) int {
	checkJPEGBits(s)
	bits, nb, pos := s.Bits, s.NB, s.Pos
	p := *pred
	i := 0
	for ; 64*i < len(coef); i++ {
		if nb < 32 {
			var ok bool
			if bits, nb, pos, ok = jpegFill(src, bits, nb, pos); !ok {
				break
			}
		}
		t, l := uint8(0), uint(0)
		if e := dc.Look[bits>>(64-JPEGLookBits)]; e != 0 {
			t, l = uint8(e), uint(e>>8)
		} else if t, l = jpegLong(dc, bits); l == 0 {
			break
		}
		if t > 16 {
			break
		}
		bits <<= l
		nb -= l
		if m := uint(t); m != 0 {
			v := int32(bits >> (64 - m))
			bits <<= m
			nb -= m
			if v < 1<<(m-1) {
				v += -1<<m + 1
			}
			p += v
		}
		coef[64*i] = int16(p << al)
		s.Bits, s.NB, s.Pos = bits, nb, pos
		*pred = p
	}
	return i
}

// JPEGACFirst decodes the coefficients ss to se of a progressive AC first
// scan with point transform al, as libjpeg-turbo's decode_mcu_AC_first, for
// the blocks of coef, 64 coefficients each, in turn, with table ac and the
// end-of-band run *eobrun. It returns how many blocks it decoded, leaving s
// and *eobrun after them. It stops, as JPEGBlock does, at a block that needs
// what it leaves to the caller: a marker or fewer than 8 bytes of src to
// fill from, a code of more than 16 bits or a run past se. That block may
// have some coefficients stored, the ones its decode stores first.
func JPEGACFirst(s *JPEGBits, src []byte, ac *JPEGTable, coef []int16, ss, se int, al uint, eobrun *int) int {
	checkJPEGBits(s)
	bits, nb, pos := s.Bits, s.NB, s.Pos
	run := *eobrun
	n := len(coef) / 64
	i := 0
blocks:
	for i < n {
		if run > 0 {
			m := min(run, n-i)
			run -= m
			i += m
			*eobrun = run
			continue
		}
		blk := (*[64]int16)(coef[64*i:])
		for k := ss; k <= se; {
			if nb < 32 {
				var ok bool
				if bits, nb, pos, ok = jpegFill(src, bits, nb, pos); !ok {
					break blocks
				}
			}
			if e := ac.Fast[bits>>(64-JPEGLookBits)]; e != 0 {
				l := uint(e & 255)
				bits <<= l
				nb -= l
				if k += int(e >> 8 & 15); k > se {
					break blocks
				}
				blk[jpegNatural[k&63]&63] = int16(e >> 16 << al)
				k++
				continue
			}
			rs, l := uint8(0), uint(0)
			if e := ac.Look[bits>>(64-JPEGLookBits)]; e != 0 {
				rs, l = uint8(e), uint(e>>8)
			} else if rs, l = jpegLong(ac, bits); l == 0 {
				break blocks
			}
			bits <<= l
			nb -= l
			r, m := int(rs>>4), uint(rs&15)
			if m == 0 {
				if r == 15 {
					k += 16
					continue
				}
				run = 1<<r - 1
				if r > 0 {
					run += int(bits >> (64 - uint(r)))
					bits <<= uint(r)
					nb -= uint(r)
				}
				break
			}
			if k += r; k > se {
				break blocks
			}
			v := int32(bits >> (64 - m))
			bits <<= m
			nb -= m
			if v < 1<<(m-1) {
				v += -1<<m + 1
			}
			blk[jpegNatural[k&63]&63] = int16(v << al)
			k++
		}
		i++
		s.Bits, s.NB, s.Pos = bits, nb, pos
		*eobrun = run
	}
	return i
}

// JPEGACRefine decodes the coefficients ss to se of a progressive AC
// refinement scan with point transform al, as libjpeg-turbo's
// decode_mcu_AC_refine, into the blocks of coef as JPEGACFirst does. It
// stops at a block that needs a marker or fewer than 8 bytes of src to fill
// from, or has a code of more than 16 bits. That block may have some
// coefficients refined, which its decode leaves as they are.
func JPEGACRefine(s *JPEGBits, src []byte, ac *JPEGTable, coef []int16, ss, se int, al uint, eobrun *int) int {
	checkJPEGBits(s)
	bits, nb, pos := s.Bits, s.NB, s.Pos
	p1, m1 := int16(1)<<al, int16(-1)<<al
	run := *eobrun
	n := len(coef) / 64
	// placed is where the block being decoded has coefficients that were
	// zero before it, to be zeroed again where it stops.
	var placed [64]uint8
	np := 0
	i := 0
blocks:
	for ; i < n; i++ {
		blk := (*[64]int16)(coef[64*i:])
		np = 0
		k := ss
		for run == 0 && k <= se {
			if nb < 32 {
				var ok bool
				if bits, nb, pos, ok = jpegFill(src, bits, nb, pos); !ok {
					break blocks
				}
			}
			rs, l := uint8(0), uint(0)
			if e := ac.Look[bits>>(64-JPEGLookBits)]; e != 0 {
				rs, l = uint8(e), uint(e>>8)
			} else if rs, l = jpegLong(ac, bits); l == 0 {
				break blocks
			}
			bits <<= l
			nb -= l
			r, m := int(rs>>4), rs&15
			var v int16
			if m != 0 {
				v = m1
				if int64(bits) < 0 {
					v = p1
				}
				bits <<= 1
				nb--
			} else if r != 15 {
				run = 1 << r
				if r > 0 {
					run += int(bits >> (64 - uint(r)))
					bits <<= uint(r)
					nb -= uint(r)
				}
				break
			}
			for ; k <= se; k++ {
				z := jpegNatural[k&63] & 63
				c := blk[z]
				if c == 0 {
					if r == 0 {
						break
					}
					r--
					continue
				}
				if nb == 0 {
					var ok bool
					if bits, nb, pos, ok = jpegFill(src, bits, nb, pos); !ok {
						break blocks
					}
				}
				if int64(bits) < 0 && c&p1 == 0 {
					if c >= 0 {
						blk[z] = c + p1
					} else {
						blk[z] = c + m1
					}
				}
				bits <<= 1
				nb--
			}
			if m != 0 && k <= se {
				z := jpegNatural[k&63] & 63
				blk[z] = v
				placed[np&63] = z
				np++
			}
			k++
		}
		if run > 0 {
			for ; k <= se; k++ {
				z := jpegNatural[k&63] & 63
				c := blk[z]
				if c == 0 {
					continue
				}
				if nb == 0 {
					var ok bool
					if bits, nb, pos, ok = jpegFill(src, bits, nb, pos); !ok {
						break blocks
					}
				}
				if int64(bits) < 0 && c&p1 == 0 {
					if c >= 0 {
						blk[z] = c + p1
					} else {
						blk[z] = c + m1
					}
				}
				bits <<= 1
				nb--
			}
			run--
		}
		s.Bits, s.NB, s.Pos = bits, nb, pos
		*eobrun = run
	}
	if i < n {
		blk := (*[64]int16)(coef[64*i:])
		for _, z := range placed[:np] {
			blk[z&63] = 0
		}
	}
	return i
}
