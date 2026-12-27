package av1

// bitReader reads the fixed-length and variable-length codes of AV1's
// headers (spec 4.10), most significant bit first. Reads past the end
// give zeros and set over, as dav1d's GetBits sets its error flag.
type bitReader struct {
	b    []byte
	pos  int // in bits
	over bool
}

func (r *bitReader) init(b []byte) { r.b, r.pos, r.over = b, 0, false }

func (r *bitReader) bit() int {
	p := r.pos >> 3
	if p >= len(r.b) {
		r.over = true
		return 0
	}
	v := int(r.b[p]>>(7-r.pos&7)) & 1
	r.pos++
	return v
}

func (r *bitReader) flag() bool { return r.bit() != 0 }

// f is f(n), n at most 32.
func (r *bitReader) f(n int) uint32 {
	var v uint32
	for range n {
		v = v<<1 | uint32(r.bit())
	}
	return v
}

func (r *bitReader) fi(n int) int { return int(r.f(n)) }

// su is su(1+n): n bits of magnitude and a sign, two's complement.
func (r *bitReader) su(n int) int {
	v := int(r.f(n))
	if s := 1 << (n - 1); v&s != 0 {
		v -= 2 * s
	}
	return v
}

// uvlc is uvlc() (4.10.3); dav1d_get_vlc gives UINT32_MAX for 32 leading
// zeros or more, which its callers refuse.
func (r *bitReader) uvlc() (uint32, bool) {
	n := 0
	for r.bit() == 0 {
		if r.over {
			return 0, false
		}
		n++
		if n >= 32 {
			return 0, false
		}
	}
	return r.f(n) + (1<<n - 1), true
}

// ns is ns(n) (4.10.7), dav1d_get_uniform.
func (r *bitReader) ns(n int) int {
	if n <= 1 {
		return 0
	}
	w := 0
	for x := n; x != 0; x >>= 1 {
		w++
	}
	m := 1<<w - n
	v := r.fi(w - 1)
	if v < m {
		return v
	}
	return v<<1 - m + r.bit()
}

// leb128 is leb128() (4.10.5): dav1d_get_uleb128 takes up to 8 bytes and
// refuses a value past 32 bits.
func (r *bitReader) leb128() (uint64, bool) {
	var v uint64
	for i := range 8 {
		b := r.f(8)
		v |= uint64(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			return v, !r.over && v <= 0xffffffff
		}
	}
	return 0, false
}

// byteAlign skips to the next whole byte.
func (r *bitReader) byteAlign() { r.pos = (r.pos + 7) &^ 7 }

// subexp is decode_signed_subexp_with_ref(-(1<<bits), (1<<bits)+1, ref)
// (5.9.26-5.9.28), as dav1d_get_bits_subexp reads it.
func (r *bitReader) subexp(ref, bits int) int {
	low := -(1 << bits)
	mx := 2<<bits + 1
	rr := ref - low
	v := r.subexpPlain(mx)
	if rr<<1 <= mx {
		v = inverseRecenter(rr, v)
	} else {
		v = mx - 1 - inverseRecenter(mx-1-rr, v)
	}
	return v + low
}

// subexpPlain is decode_subexp(numSyms) (5.9.28).
func (r *bitReader) subexpPlain(numSyms int) int {
	i, mk, k := 0, 0, 3
	for {
		b2 := k
		if i != 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			return r.ns(numSyms-mk) + mk
		}
		if r.bit() == 0 {
			return r.fi(b2) + mk
		}
		i++
		mk += a
		if r.over {
			return 0
		}
	}
}

// inverseRecenter is inverse_recenter (5.9.29).
func inverseRecenter(r, v int) int {
	switch {
	case v > 2*r:
		return v
	case v&1 != 0:
		return r - (v+1)>>1
	}
	return r + v>>1
}
