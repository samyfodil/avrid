package kern

const adlerMod = 65521

// adlerMax is the most bytes adler32Blocks sums at once: 173 blocks of 32,
// so that no running sum it keeps overflows.
const adlerMax = 173 * 32

// Adler32 continues zlib's checksum adler (1 to start) over b.
func Adler32(adler uint32, b []byte) uint32 {
	if adlerAsm {
		s1, s2 := uint64(adler&0xffff), uint64(adler>>16)
		for len(b) >= 32 {
			n := min(len(b), adlerMax) &^ 31
			var sums [3]uint32
			adler32Blocks(&b[0], n/32, &sums)
			s2 = (s2 + uint64(n)*s1 + 32*uint64(sums[1]) + uint64(sums[2])) % adlerMod
			s1 = (s1 + uint64(sums[0])) % adlerMod
			b = b[n:]
		}
		adler = uint32(s2)<<16 | uint32(s1)
	}
	return adler32Ref(adler, b)
}

func adler32Ref(adler uint32, b []byte) uint32 {
	s1, s2 := adler&0xffff, adler>>16
	for len(b) > 0 {
		n := min(len(b), 5552)
		p := b[:n]
		b = b[n:]
		for len(p) >= 8 {
			s1 += uint32(p[0])
			s2 += s1
			s1 += uint32(p[1])
			s2 += s1
			s1 += uint32(p[2])
			s2 += s1
			s1 += uint32(p[3])
			s2 += s1
			s1 += uint32(p[4])
			s2 += s1
			s1 += uint32(p[5])
			s2 += s1
			s1 += uint32(p[6])
			s2 += s1
			s1 += uint32(p[7])
			s2 += s1
			p = p[8:]
		}
		for _, c := range p {
			s1 += uint32(c)
			s2 += s1
		}
		s1 %= adlerMod
		s2 %= adlerMod
	}
	return s2<<16 | s1
}
