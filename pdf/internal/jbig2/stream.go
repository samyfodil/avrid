package jbig2

// stream reads a JBIG2 stream's bytes and bits, MSB first. Its position
// may go past the end, where reads fail, as PDFium's CJBig2_BitStream.
type stream struct {
	b   []byte
	i   int // byte
	bit int // bit within b[i], 0 the most significant
}

func (s *stream) left() int { return max(len(s.b)-s.i, 0) }

func (s *stream) setOffset(o int) { s.i, s.bit = min(max(o, 0), len(s.b)), 0 }

func (s *stream) skip(n int) { s.i = min(s.i+n, len(s.b)) }

func (s *stream) align() {
	if s.bit != 0 {
		s.skip(1)
		s.bit = 0
	}
}

func (s *stream) u8() (int, bool) {
	if s.i >= len(s.b) {
		return 0, false
	}
	s.i++
	return int(s.b[s.i-1]), true
}

func (s *stream) u16() (int, bool) {
	if s.i+2 > len(s.b) {
		return 0, false
	}
	s.i += 2
	return int(s.b[s.i-2])<<8 | int(s.b[s.i-1]), true
}

func (s *stream) u32() (uint32, bool) {
	if s.i+4 > len(s.b) {
		return 0, false
	}
	s.i += 4
	return uint32(s.b[s.i-4])<<24 | uint32(s.b[s.i-3])<<16 | uint32(s.b[s.i-2])<<8 | uint32(s.b[s.i-1]), true
}

func (s *stream) i8() (int, bool) {
	v, ok := s.u8()
	return int(int8(v)), ok
}

func (s *stream) readBit() (int, bool) {
	if s.i >= len(s.b) {
		return 0, false
	}
	v := int(s.b[s.i]>>(7-s.bit)) & 1
	s.bit++
	if s.bit == 8 {
		s.i++
		s.bit = 0
	}
	return v, true
}

// bits reads n bits, or as many as are left: PDFium's readNBits.
func (s *stream) bits(n int) (int, bool) {
	if s.i >= len(s.b) {
		return 0, false
	}
	n = min(n, 8*(len(s.b)-s.i)-s.bit)
	v := 0
	for range n {
		b, _ := s.readBit()
		v = v<<1 | b
	}
	return v, true
}

func (s *stream) bitPos() int { return 8*s.i + s.bit }

func (s *stream) setBitPos(p int) { s.i, s.bit = p>>3, p&7 }
