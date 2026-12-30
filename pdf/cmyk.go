package pdf

import _ "embed"

//go:generate go run ./internal/gencmyk -src $PDFIUM/core/fxge/dib/cfx_cmyk_to_srgb.cpp

// cmykTable is PDFium's table of the sRGB colors of a 9×9×9×9 grid of
// CMYK colors, three bytes each, cyan the slowest axis.
//
//go:embed cmyk.bin
var cmykTable []byte

// adobeCMYK is the sRGB color of CMYK c, m, y, k as PDFium's
// AdobeCmykToStandardRgb gives it: the grid color nearest, moved along each
// axis by the difference to its neighbour that way, in 8.8 fixed point.
func adobeCMYK(c, m, y, k uint8) (uint8, uint8, uint8) {
	v := [4]int{int(c) << 8, int(m) << 8, int(y) << 8, int(k) << 8}
	var near, next [4]int
	for i, x := range v {
		near[i], next[i] = (x+4096)>>13, x>>13
		if next[i] == near[i] {
			if near[i] == 8 {
				next[i] = 7
			} else {
				next[i] = near[i] + 1
			}
		}
	}
	at := func(q [4]int) []byte {
		o := 3 * (((q[0]*9+q[1])*9+q[2])*9 + q[3])
		return cmykTable[o : o+3 : o+3]
	}
	base := at(near)
	acc := [3]int{int(base[0]) << 8, int(base[1]) << 8, int(base[2]) << 8}
	for i := range 4 {
		q := near
		q[i] = next[i]
		n := at(q)
		rate := (v[i] - near[i]<<13) * (near[i] - next[i])
		for ch := range acc {
			acc[ch] += (int(base[ch]) - int(n[ch])) * rate / 32
		}
	}
	for ch := range acc {
		acc[ch] = min(max(acc[ch], 0)>>8, 255)
	}
	return uint8(acc[0]), uint8(acc[1]), uint8(acc[2])
}

// adobeCMYKf is adobeCMYK of components 0 to 1, rounded to bytes as
// AdobeCmykToStandardRgbF rounds them.
func adobeCMYKf(c, m, y, k float64) (float64, float64, float64) {
	b := func(v float64) uint8 { return uint8(int(float32(v)*255 + 0.49999997)) }
	r, g, bb := adobeCMYK(b(c), b(m), b(y), b(k))
	return float64(r) / 255, float64(g) / 255, float64(bb) / 255
}
