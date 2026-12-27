package av1

import "math/bits"

// msac is the symbol decoder (spec 8.2), kept as dav1d's msac.c keeps it:
// a 64-bit window of inverted bits and CDFs stored as 32768 minus the
// spec's values. Each CDF slice is the spec's array: N-1 probabilities,
// the 0 that stands for 32768, then the count.
type msac struct {
	buf    []byte
	pos    int
	dif    uint64
	rng    uint32
	cnt    int
	update bool
}

const (
	ecProbShift = 6
	ecMinProb   = 4
	ecWinSize   = 64
)

// init is dav1d_msac_init.
func (s *msac) init(data []byte, disableUpdate bool) {
	s.buf, s.pos = data, 0
	s.dif, s.rng, s.cnt = 0, 0x8000, -15
	s.update = !disableUpdate
	s.refill()
}

// refill is dav1d's ctx_refill: past the end of the data the window takes
// ones, which are the spec's padding zeros inverted.
func (s *msac) refill() {
	c := ecWinSize - s.cnt - 24
	dif := s.dif
	for {
		if s.pos >= len(s.buf) {
			dif |= ^(^uint64(0xff) << uint(c))
			break
		}
		dif |= uint64(s.buf[s.pos]^0xff) << uint(c)
		s.pos++
		c -= 8
		if c < 0 {
			break
		}
	}
	s.dif = dif
	s.cnt = ecWinSize - c - 24
}

// norm is dav1d's ctx_norm.
func (s *msac) norm(dif uint64, rng uint32) {
	d := 15 ^ (31 ^ bits.LeadingZeros32(rng))
	cnt := s.cnt
	s.dif = dif << uint(d)
	s.rng = rng << uint(d)
	s.cnt = cnt - d
	if uint(cnt) < uint(d) {
		s.refill()
	}
}

// boolEqui reads a bit of probability one half (read_bool).
func (s *msac) boolEqui() int {
	r := s.rng
	dif := s.dif
	v := ((r >> 8) << 7) + ecMinProb
	vw := uint64(v) << (ecWinSize - 16)
	ret := 0
	if dif >= vw {
		ret = 1
		dif -= vw
		v = r - v
	}
	s.norm(dif, v)
	return ret ^ 1
}

// boolProb reads a bit that is one with probability f/32768.
func (s *msac) boolProb(f uint32) int {
	r := s.rng
	dif := s.dif
	v := ((r>>8)*(f>>ecProbShift))>>(7-ecProbShift) + ecMinProb
	vw := uint64(v) << (ecWinSize - 16)
	ret := 0
	if dif >= vw {
		ret = 1
		dif -= vw
		v = r - v
	}
	s.norm(dif, v)
	return ret ^ 1
}

// literal reads n bits (read_literal).
func (s *msac) literal(n int) int {
	v := 0
	for range n {
		v = v<<1 | s.boolEqui()
	}
	return v
}

// uniform reads a value below n, dav1d_msac_decode_uniform (spec NS(n)).
func (s *msac) uniform(n int) int {
	l := bits.Len(uint(n))
	m := 1<<l - n
	v := s.literal(l - 1)
	if v < m {
		return v
	}
	return v<<1 - m + s.boolEqui()
}

// golomb is dav1d's read_golomb (spec read_golomb).
func (s *msac) golomb() int {
	n := 0
	for s.boolEqui() == 0 && n < 32 {
		n++
	}
	v := 1
	for ; n > 0; n-- {
		v = v<<1 | s.boolEqui()
	}
	return v - 1
}

// bool reads a symbol of a two-symbol CDF and adapts it.
func (s *msac) bool(cdf *[3]uint16) int {
	b := s.boolProb(uint32(cdf[0]))
	if s.update {
		count := cdf[2]
		rate := 4 + count>>4
		if b != 0 {
			cdf[0] += (32768 - cdf[0]) >> rate
		} else {
			cdf[0] -= cdf[0] >> rate
		}
		if count < 32 {
			cdf[2] = count + 1
		}
	}
	return b
}

// symbol reads a symbol of cdf, which has len(cdf)-1 symbols, and adapts
// it (dav1d_msac_decode_symbol_adapt_c).
func (s *msac) symbol(cdf []uint16) int {
	n := len(cdf) - 2
	c := uint32(s.dif >> (ecWinSize - 16))
	r := s.rng >> 8
	var u uint32
	v := s.rng
	val := -1
	for {
		val++
		u = v
		v = (r * uint32(cdf[val]>>ecProbShift)) >> (7 - ecProbShift)
		v += ecMinProb * uint32(n-val)
		if c >= v {
			break
		}
	}
	s.norm(s.dif-uint64(v)<<(ecWinSize-16), u-v)
	if s.update {
		count := cdf[n+1]
		rate := 4 + count>>4
		if n > 2 {
			rate++
		}
		i := 0
		for ; i < val; i++ {
			cdf[i] += (32768 - cdf[i]) >> rate
		}
		for ; i < n; i++ {
			cdf[i] -= cdf[i] >> rate
		}
		if count < 32 {
			cdf[n+1] = count + 1
		}
	}
	return val
}
