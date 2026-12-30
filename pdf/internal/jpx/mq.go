package jpx

import "math/bits"

// The MQ arithmetic decoder (T.800 Annex C).

type mqState struct {
	qe         uint32
	nmps, nlps uint8 // next states, each state<<1 | mps
}

// mqTable is T.800 Table C.2 expanded for both values of MPS: entry
// state<<1 | mps.
var mqTable = func() (t [94]mqState) {
	qe := [47]uint32{
		0x5601, 0x3401, 0x1801, 0x0ac1, 0x0521, 0x0221, 0x5601, 0x5401, 0x4801, 0x3801,
		0x3001, 0x2401, 0x1c01, 0x1601, 0x5601, 0x5401, 0x5101, 0x4801, 0x3801, 0x3401,
		0x3001, 0x2801, 0x2401, 0x2201, 0x1c01, 0x1801, 0x1601, 0x1401, 0x1201, 0x1101,
		0x0ac1, 0x09c1, 0x08a1, 0x0521, 0x0441, 0x02a1, 0x0221, 0x0141, 0x0111, 0x0085,
		0x0049, 0x0025, 0x0015, 0x0009, 0x0005, 0x0001, 0x5601,
	}
	nmps := [47]uint8{
		1, 2, 3, 4, 5, 38, 7, 8, 9, 10, 11, 12, 13, 29, 15, 16, 17, 18, 19, 20,
		21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40,
		41, 42, 43, 44, 45, 45, 46,
	}
	nlps := [47]uint8{
		1, 6, 9, 12, 29, 33, 6, 14, 14, 14, 17, 18, 20, 21, 14, 14, 15, 16, 17, 18,
		19, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37,
		38, 39, 40, 41, 42, 43, 46,
	}
	for i := range 47 {
		sw := uint8(0)
		if i == 0 || i == 6 || i == 14 {
			sw = 1
		}
		for mps := range uint8(2) {
			t[i<<1|int(mps)] = mqState{qe[i], nmps[i]<<1 | mps, nlps[i]<<1 | (mps ^ sw)}
		}
	}
	return
}()

var mqQe = func() (t [94]uint32) {
	for i := range t {
		t[i] = mqTable[i].qe
	}
	return
}()

type mqDec struct {
	data []byte
	pos  int
	c, a uint32
	ct   int
}

// at is the byte at i, or 0xFF past the end: a terminated segment reads as
// if followed by 0xFF bytes (T.800 C.3.4).
func (m *mqDec) at(i int) uint32 {
	if i < len(m.data) {
		return uint32(m.data[i])
	}
	return 0xff
}

// init is INITDEC (C.3.5).
func (m *mqDec) init(data []byte) {
	m.data, m.pos = data, 0
	m.c = m.at(0) << 16
	m.bytein()
	m.c <<= 7
	m.ct -= 7
	m.a = 0x8000
}

// bytein is BYTEIN (C.3.4).
func (m *mqDec) bytein() {
	if m.at(m.pos) == 0xff {
		if b1 := m.at(m.pos + 1); b1 > 0x8f {
			m.c += 0xff00
			m.ct = 8
		} else {
			m.pos++
			m.c += b1 << 9
			m.ct = 7
		}
		return
	}
	m.pos++
	m.c += m.at(m.pos) << 8
	m.ct = 8
}

// decode is DECODE (C.3.2) in context cx: the LPS sub-interval is the
// lower Qe of the interval.
func (m *mqDec) decode(cx *uint8) int {
	if d := m.fast(cx); d >= 0 {
		return d
	}
	return m.decodeSlow(cx)
}

// fast decodes the common case, an MPS needing no renormalization, small
// enough to inline: -1 means decodeSlow must decode the symbol.
func (m *mqDec) fast(cx *uint8) int {
	qe := mqQe[*cx]
	if a := m.a - qe; m.c>>16 >= qe && a&0x8000 != 0 {
		m.a = a
		m.c -= qe << 16
		return int(*cx & 1)
	}
	return -1
}

func (m *mqDec) decodeSlow(cx *uint8) int {
	st := &mqTable[*cx]
	mps := int(*cx & 1)
	m.a -= st.qe
	var d int
	if m.c>>16 < st.qe {
		if m.a < st.qe {
			d = mps
			*cx = st.nmps
		} else {
			d = 1 - mps
			*cx = st.nlps
		}
		m.a = st.qe
	} else {
		m.c -= st.qe << 16
		if m.a&0x8000 != 0 {
			return mps
		}
		if m.a < st.qe {
			d = 1 - mps
			*cx = st.nlps
		} else {
			d = mps
			*cx = st.nmps
		}
	}
	// RENORMD (C.3.3), as many shifts at a time as CT allows.
	for n := bits.LeadingZeros32(m.a) - 16; n > 0; {
		if m.ct == 0 {
			m.bytein()
		}
		k := min(n, m.ct)
		m.a <<= k
		m.c <<= k
		m.ct -= k
		n -= k
	}
	return d
}

// rawDec reads the raw bits of passes in selective arithmetic coding
// bypass: a byte after 0xFF carries only 7 (T.800 D.6).
type rawDec struct {
	data []byte
	pos  int
	c    uint32
	ct   int
}

func (r *rawDec) init(data []byte) { *r = rawDec{data: data} }

func (r *rawDec) bit() int {
	if r.ct == 0 {
		prev := r.c
		r.c = 0xff
		if r.pos < len(r.data) {
			r.c = uint32(r.data[r.pos])
			r.pos++
		}
		r.ct = 8
		if prev == 0xff {
			r.ct = 7
		}
	}
	r.ct--
	return int(r.c>>r.ct) & 1
}
