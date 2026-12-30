package jbig2

// qe is T.88 Table E.1: a probability estimate, the next states after an
// MPS and an LPS, and whether an LPS switches the MPS.
type qe struct {
	qe         uint32
	nmps, nlps uint8
	sw         bool
}

var qeTable = [47]qe{
	{0x5601, 1, 1, true}, {0x3401, 2, 6, false}, {0x1801, 3, 9, false},
	{0x0AC1, 4, 12, false}, {0x0521, 5, 29, false}, {0x0221, 38, 33, false},
	{0x5601, 7, 6, true}, {0x5401, 8, 14, false}, {0x4801, 9, 14, false},
	{0x3801, 10, 14, false}, {0x3001, 11, 17, false}, {0x2401, 12, 18, false},
	{0x1C01, 13, 20, false}, {0x1601, 29, 21, false}, {0x5601, 15, 14, true},
	{0x5401, 16, 14, false}, {0x5101, 17, 15, false}, {0x4801, 18, 16, false},
	{0x3801, 19, 17, false}, {0x3401, 20, 18, false}, {0x3001, 21, 19, false},
	{0x2801, 22, 19, false}, {0x2401, 23, 20, false}, {0x2201, 24, 21, false},
	{0x1C01, 25, 22, false}, {0x1801, 26, 23, false}, {0x1601, 27, 24, false},
	{0x1401, 28, 25, false}, {0x1201, 29, 26, false}, {0x1101, 30, 27, false},
	{0x0AC1, 31, 28, false}, {0x09C1, 32, 29, false}, {0x08A1, 33, 30, false},
	{0x0521, 34, 31, false}, {0x0441, 35, 32, false}, {0x02A1, 36, 33, false},
	{0x0221, 37, 34, false}, {0x0141, 38, 35, false}, {0x0111, 39, 36, false},
	{0x0085, 40, 37, false}, {0x0049, 41, 38, false}, {0x0025, 42, 39, false},
	{0x0015, 43, 40, false}, {0x0009, 44, 41, false}, {0x0005, 45, 42, false},
	{0x0001, 45, 43, false}, {0x5601, 46, 46, false},
}

// cx is an arithmetic coding context: its state index and MPS in bit 7.
type cx uint8

// arith is the MQ decoder of T.88 Annex E.3, reading s from its position
// and moving it as it reads bytes. Past the data it reads 0xFF bytes; done
// is set once it has gone past the end, which PDFium's CJBig2_ArithDecoder
// calls complete and decoders check before each decision.
type arith struct {
	s     *stream
	b     uint32
	c, a  uint32
	ct    int
	done  bool
	count int // decisions, against the work budget
}

func (s *stream) byteAt(i int) uint32 {
	if i >= 0 && i < len(s.b) {
		return uint32(s.b[i])
	}
	return 0xff
}

func newArith(s *stream) *arith {
	d := &arith{s: s}
	d.b = s.byteAt(s.i)
	d.c = (d.b ^ 0xff) << 16
	d.byteIn()
	d.c <<= 7
	d.ct -= 7
	d.a = 0x8000
	return d
}

// byteIn is T.88 Figure E.19, with marker codes (0xFF then a byte above
// 0x8F) read as ones.
func (d *arith) byteIn() {
	if d.b == 0xff {
		b1 := d.s.byteAt(d.s.i + 1)
		if b1 > 0x8f {
			d.ct = 8
		} else {
			d.s.skip(1)
			d.b = b1
			d.c += 0xfe00 - d.b<<9
			d.ct = 7
		}
	} else {
		d.s.skip(1)
		d.b = d.s.byteAt(d.s.i)
		d.c += 0xff00 - d.b<<8
		d.ct = 8
	}
	if d.s.i >= len(d.s.b) {
		d.done = true
	}
}

// decode is T.88 Figure E.15, DECODE.
func (d *arith) decode(c *cx) int {
	d.count++
	st := &qeTable[*c&0x7f]
	mps := int(*c >> 7)
	d.a -= st.qe
	if d.c>>16 < d.a {
		if d.a&0x8000 != 0 {
			return mps
		}
		var v int
		if d.a < st.qe {
			v = 1 - mps
			if st.sw {
				mps = 1 - mps
			}
			*c = cx(mps<<7) | cx(st.nlps)
		} else {
			v = mps
			*c = cx(mps<<7) | cx(st.nmps)
		}
		d.renorm()
		return v
	}
	d.c -= d.a << 16
	var v int
	if d.a < st.qe {
		v = mps
		*c = cx(mps<<7) | cx(st.nmps)
	} else {
		v = 1 - mps
		if st.sw {
			mps = 1 - mps
		}
		*c = cx(mps<<7) | cx(st.nlps)
	}
	d.a = st.qe
	d.renorm()
	return v
}

func (d *arith) renorm() {
	for {
		if d.ct == 0 {
			d.byteIn()
		}
		d.a <<= 1
		d.c <<= 1
		d.ct--
		if d.a&0x8000 != 0 {
			return
		}
	}
}

// intDecoder is an arithmetic integer decoder's contexts (T.88 Annex A.2).
type intDecoder [512]cx

// decode decodes an integer; false for OOB, or for a value that does not
// fit 32 bits, as PDFium's CJBig2_ArithIntDecoder.
func (t *intDecoder) decode(d *arith) (int, bool) {
	prev := 1
	bit := func() int {
		v := d.decode(&t[prev])
		if prev < 256 {
			prev = prev<<1 | v
		} else {
			prev = (prev<<1|v)&511 | 256
		}
		return v
	}
	s := bit()
	var n, base int
	switch {
	case bit() == 0:
		n, base = 2, 0
	case bit() == 0:
		n, base = 4, 4
	case bit() == 0:
		n, base = 6, 20
	case bit() == 0:
		n, base = 8, 84
	case bit() == 0:
		n, base = 12, 340
	default:
		n, base = 32, 4436
	}
	var v int32
	for range n {
		v = v<<1 | int32(bit())
	}
	val := int64(base) + int64(v)
	if val > 1<<31-1 {
		return 0, false
	}
	if s == 1 && val > 0 {
		val = -val
	}
	return int(val), s != 1 || val != 0
}

// idDecoder is the IAID decoder of T.88 Annex A.3 for codes of n bits.
type idDecoder struct {
	n  int
	cx []cx
}

func newIDDecoder(n int) *idDecoder { return &idDecoder{n: n, cx: make([]cx, 1<<n)} }

func (t *idDecoder) decode(d *arith) int {
	prev := 1
	for range t.n {
		prev = prev<<1 | d.decode(&t.cx[prev])
	}
	return prev - 1<<t.n
}
