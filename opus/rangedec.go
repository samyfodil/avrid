package opus

import "math/bits"

// rangeDecoder is libopus's ec_dec: the range decoder of RFC 6716
// section 4.1, with raw bits read from the end of the frame.
type rangeDecoder struct {
	buf       []byte
	storage   uint32
	endOffs   uint32
	endWindow uint32
	nendBits  int
	nbitsTot  int
	offs      uint32
	rng       uint32
	val       uint32
	ext       uint32
	rem       int
	err       bool
}

const (
	ecSymBits  = 8
	ecCodeBits = 32
	ecSymMax   = 1<<ecSymBits - 1
	ecCodeTop  = 1 << (ecCodeBits - 1)
	ecCodeBot  = ecCodeTop >> ecSymBits
	ecCodeExt  = (ecCodeBits-2)%ecSymBits + 1
	ecUintBits = 8
	bitRes     = 3
)

func ilog(x uint32) int { return bits.Len32(x) }

func (d *rangeDecoder) readByte() int {
	if d.offs < d.storage {
		b := d.buf[d.offs]
		d.offs++
		return int(b)
	}
	return 0
}

func (d *rangeDecoder) readByteFromEnd() int {
	if d.endOffs < d.storage {
		d.endOffs++
		return int(d.buf[d.storage-d.endOffs])
	}
	return 0
}

func (d *rangeDecoder) normalize() {
	for d.rng <= ecCodeBot {
		d.nbitsTot += ecSymBits
		d.rng <<= ecSymBits
		sym := d.rem
		d.rem = d.readByte()
		sym = (sym<<ecSymBits | d.rem) >> (ecSymBits - ecCodeExt)
		d.val = ((d.val << ecSymBits) + (ecSymMax &^ uint32(sym))) & (ecCodeTop - 1)
	}
}

// init is ec_dec_init.
func (d *rangeDecoder) init(buf []byte) {
	*d = rangeDecoder{buf: buf, storage: uint32(len(buf))}
	d.nbitsTot = ecCodeBits + 1 - ((ecCodeBits-ecCodeExt)/ecSymBits)*ecSymBits
	d.rng = 1 << ecCodeExt
	d.rem = d.readByte()
	d.val = d.rng - 1 - uint32(d.rem>>(ecSymBits-ecCodeExt))
	d.normalize()
}

// decode is ec_decode.
func (d *rangeDecoder) decode(ft uint32) uint32 {
	d.ext = d.rng / ft
	s := d.val / d.ext
	return ft - min(s+1, ft)
}

// decodeBin is ec_decode_bin.
func (d *rangeDecoder) decodeBin(b uint) uint32 {
	d.ext = d.rng >> b
	s := d.val / d.ext
	return 1<<b - min(s+1, 1<<b)
}

// update is ec_dec_update.
func (d *rangeDecoder) update(fl, fh, ft uint32) {
	s := d.ext * (ft - fh)
	d.val -= s
	if fl > 0 {
		d.rng = d.ext * (fh - fl)
	} else {
		d.rng -= s
	}
	d.normalize()
}

// bitLogp is ec_dec_bit_logp: a bit that is 1 with probability 1/2^logp.
func (d *rangeDecoder) bitLogp(logp uint) bool {
	r := d.rng
	v := d.val
	s := r >> logp
	ret := v < s
	if ret {
		d.rng = s
	} else {
		d.val = v - s
		d.rng = r - s
	}
	d.normalize()
	return ret
}

// icdf is ec_dec_icdf, the symbol of an inverse cumulative table of
// total 1<<ftb.
func (d *rangeDecoder) icdf(icdf []uint8, ftb uint) int {
	s := d.rng
	v := d.val
	r := s >> ftb
	ret := -1
	var t uint32
	for {
		t = s
		ret++
		s = r * uint32(icdf[ret])
		if v >= s {
			break
		}
	}
	d.val = v - s
	d.rng = t - s
	d.normalize()
	return ret
}

// icdf16 is ec_dec_icdf16.
func (d *rangeDecoder) icdf16(icdf []uint16, ftb uint) int {
	s := d.rng
	v := d.val
	r := s >> ftb
	ret := -1
	var t uint32
	for {
		t = s
		ret++
		s = r * uint32(icdf[ret])
		if v >= s {
			break
		}
	}
	d.val = v - s
	d.rng = t - s
	d.normalize()
	return ret
}

// uint is ec_dec_uint: a value uniform in [0, ft).
func (d *rangeDecoder) uint(ft uint32) uint32 {
	ft--
	ftb := ilog(ft)
	if ftb > ecUintBits {
		ftb -= ecUintBits
		f := ft>>uint(ftb) + 1
		s := d.decode(f)
		d.update(s, s+1, f)
		t := s<<uint(ftb) | d.bits(uint(ftb))
		if t <= ft {
			return t
		}
		d.err = true
		return ft
	}
	ft++
	s := d.decode(ft)
	d.update(s, s+1, ft)
	return s
}

// bits is ec_dec_bits: raw bits from the end of the frame.
func (d *rangeDecoder) bits(n uint) uint32 {
	window := d.endWindow
	avail := d.nendBits
	if uint(avail) < n {
		for {
			window |= uint32(d.readByteFromEnd()) << uint(avail)
			avail += ecSymBits
			if avail > 32-ecSymBits {
				break
			}
		}
	}
	ret := window & (1<<n - 1)
	window >>= n
	avail -= int(n)
	d.endWindow = window
	d.nendBits = avail
	d.nbitsTot += int(n)
	return ret
}

// tell is ec_tell: the bits used so far, rounded up.
func (d *rangeDecoder) tell() int { return d.nbitsTot - ilog(d.rng) }

// tellFrac is ec_tell_frac, in eighths of a bit.
func (d *rangeDecoder) tellFrac() uint32 {
	nbits := uint32(d.nbitsTot) << bitRes
	l := ilog(d.rng)
	r := d.rng >> uint(l-16)
	for i := bitRes; i > 0; i-- {
		r = r * r >> 15
		b := int(r >> 16)
		l = l<<1 | b
		r >>= uint(b)
	}
	return nbits - uint32(l)
}
