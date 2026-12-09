package font

import "math"

// Chrome on Linux has Skia correct a glyph's coverage for the luminance of
// the text's color, as SkTMaskGamma does with Chromium's SK_GAMMA_CONTRAST
// 0.2 and SK_GAMMA_EXPONENT 1.2, which Skia keeps in 6 fractional bits:
// 1.1875. Coverage is raised for dark text and lowered for light text, each
// color channel cut to 3 bits.
const (
	gammaContrast = 0.2
	gammaExponent = 1.1875
	lumBits       = 3
)

// MaskGamma holds the corrected coverage for each of the 8 luminances.
var MaskGamma = func() (t [1 << lumBits][256]uint8) {
	for i := range t {
		buildGammaLUT(&t[i], uint8(i<<5|i<<2|i>>1))
	}
	return t
}()

// buildGammaLUT matches SkTMaskGamma_build_correcting_lut for text of
// luminance srcI, the paint and device gammas both gammaExponent.
func buildGammaLUT(t *[256]uint8, srcI uint8) {
	pow := func(a, b float32) float32 { return float32(math.Pow(float64(a), float64(b))) }
	src := float32(srcI) / 255
	linSrc := pow(src, gammaExponent)
	dst := 1 - src
	linDst := pow(dst, gammaExponent)
	contrast := mul(gammaContrast, linDst)
	near := math.Abs(float64(src-dst)) < 1.0/256
	for i := range t {
		a := float32(i) / 255
		srca := a + mul(mul(1-a, contrast), a)
		var v float32
		if near {
			v = srca
		} else {
			lin := mul(linSrc, srca) + mul(1-srca, linDst)
			out := pow(lin, 1/float32(gammaExponent))
			v = (out - dst) / (src - dst)
		}
		t[i] = uint8(math.Floor(float64(mul(255, v)) + 0.5))
	}
}

// Luminance is the index into MaskGamma of grayscale text of color c
// (RGBA, red in the low byte), as SkComputeLuminance gives it.
func Luminance(c uint32) int {
	r, g, b := c&0xff, c>>8&0xff, c>>16&0xff
	return int((r*54 + g*183 + b*19) >> 8 >> (8 - lumBits))
}

// LCDScales fills s with the weights 0..32 that LCD text of color c (RGBA,
// red in the low byte) blends with for each channel's coverage, as Skia's
// blend_lcd16 derives them: the coverage corrected for that channel's
// luminance, cut to 5 bits as RGB565 keeps it, scaled to 0..32, then by the
// color's alpha.
func LCDScales(s *[3][256]uint8, c uint32) {
	a := c>>24 + 1
	for ch := range 3 {
		t := &MaskGamma[c>>(8*ch)&0xff>>(8-lumBits)]
		for i, v := range t {
			m := uint32(v >> 3)
			m += m >> 4
			s[ch][i] = uint8(m * a >> 8)
		}
	}
}
