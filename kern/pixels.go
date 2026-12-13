package kern

import "encoding/binary"

// Resample fills dst, w by h, with the sw by sh 8-bit mask src moved right
// and down by less than a pixel, as a bilinear filter samples it: pixel
// (x, y) is (p00*w00 + p10*w10 + p01*w01 + p11*w11 + 128) >> 8, of the
// source pixels at (x-1, y-1), (x, y-1), (x-1, y) and (x, y), zero outside
// src. w is sw or sw+1 and h is sh or sh+1.
func Resample(dst, src []byte, sw, sh, w, h int, w00, w10, w01, w11 uint32) {
	if sw <= 0 || sh <= 0 {
		return
	}
	if w < sw || w > sw+1 || h < sh || h > sh+1 || len(src) < sw*sh || len(dst) < w*h {
		panic("kern: Resample outside its buffers")
	}
	// The kernel sums in 16 bits, exact while the weights sum to 256 at most.
	wide := uint64(w00)+uint64(w10)+uint64(w01)+uint64(w11) <= 256
	for y := range h {
		// A row outside src is zeros: the other row stands in for it,
		// with no weight.
		a, b := src[max(y-1, 0)*sw:][:sw], src[min(y, sh-1)*sw:][:sw]
		k00, k10, k01, k11 := w00, w10, w01, w11
		if y == 0 {
			k00, k10 = 0, 0
		}
		if y == sh {
			k01, k11 = 0, 0
		}
		d := dst[y*w:][:w]
		d[0] = uint8((uint32(a[0])*k10 + uint32(b[0])*k11 + 128) >> 8)
		if resampleAsm && wide && sw > resampleBlock {
			for i := 0; i < sw-1; i += chunk {
				n := min(chunk, sw-1-i)
				if n < resampleBlock {
					i, n = sw-1-resampleBlock, resampleBlock
				}
				resampleRow(&d[1+i], &a[i], &b[i], n, k00|k10<<16, k01|k11<<16)
			}
		} else {
			resampleRowRef(d[1:sw], a, b, k00, k10, k01, k11)
		}
		if w > sw {
			d[sw] = uint8((uint32(a[sw-1])*k00 + uint32(b[sw-1])*k01 + 128) >> 8)
		}
	}
}

// resampleRowRef is Resample's row between the first and last pixel:
// d[x] from a[x], a[x+1], b[x] and b[x+1].
func resampleRowRef(d, a, b []byte, w00, w10, w01, w11 uint32) {
	n := len(d)
	a0, a1 := a[:n], a[1:n+1]
	b0, b1 := b[:n], b[1:n+1]
	for x := range d {
		v := uint32(a0[x])*w00 + uint32(a1[x])*w10 + uint32(b0[x])*w01 + uint32(b1[x])*w11
		d[x] = uint8((v + 128) >> 8)
	}
}

// EvenAlpha reports whether every RGBA pixel of px has the same alpha, and
// which. len(px) is a multiple of 4.
func EvenAlpha(px []byte) (uint32, bool) {
	if len(px)%4 != 0 {
		panic("kern: EvenAlpha takes whole pixels")
	}
	if len(px) < 4 {
		return 0, false
	}
	if !evenAlphaAsm || len(px) < evenAlphaBlock {
		return evenAlphaRef(px)
	}
	a := px[3]
	for i := 0; i < len(px); i += 16 * chunk {
		n := min(16*chunk, len(px)-i)
		if n < evenAlphaBlock {
			i, n = len(px)-evenAlphaBlock, evenAlphaBlock
		}
		if !evenAlpha(&px[i], n, a) {
			return 0, false
		}
	}
	return uint32(a), true
}

func evenAlphaRef(px []byte) (uint32, bool) {
	a := uint64(px[3])
	w := a<<24 | a<<56
	const m = 0xff000000ff000000
	i := 0
	for ; i+32 <= len(px); i += 32 {
		q := px[i : i+32 : i+32]
		d := (binary.LittleEndian.Uint64(q) ^ w) | (binary.LittleEndian.Uint64(q[8:]) ^ w) |
			(binary.LittleEndian.Uint64(q[16:]) ^ w) | (binary.LittleEndian.Uint64(q[24:]) ^ w)
		if d&m != 0 {
			return 0, false
		}
	}
	for ; i+8 <= len(px); i += 8 {
		if binary.LittleEndian.Uint64(px[i:])&m != w {
			return 0, false
		}
	}
	if i < len(px) && uint64(px[i+3]) != a {
		return 0, false
	}
	return uint32(a), true
}
