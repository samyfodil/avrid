package pdf

import "math"

// srgbLow and srgbHigh are PDFium's sRGB encodings of linear levels in
// 1023rds: the first 192 one by one, the rest by fours (kSRGBSamples1 and
// kSRGBSamples2 in core/fpdfapi/page/cpdf_colorspace.cpp).
var srgbLow = [192]byte{
	0, 3, 6, 10, 13, 15, 18, 20, 22, 23, 25, 27, 28, 30, 31, 32,
	34, 35, 36, 37, 38, 39, 40, 41, 42, 43, 44, 45, 46, 47, 48, 49,
	49, 50, 51, 52, 53, 53, 54, 55, 56, 56, 57, 58, 58, 59, 60, 61,
	61, 62, 62, 63, 64, 64, 65, 66, 66, 67, 67, 68, 68, 69, 70, 70,
	71, 71, 72, 72, 73, 73, 74, 74, 75, 76, 76, 77, 77, 78, 78, 79,
	79, 79, 80, 80, 81, 81, 82, 82, 83, 83, 84, 84, 85, 85, 85, 86,
	86, 87, 87, 88, 88, 88, 89, 89, 90, 90, 91, 91, 91, 92, 92, 93,
	93, 93, 94, 94, 95, 95, 95, 96, 96, 97, 97, 97, 98, 98, 98, 99,
	99, 99, 100, 100, 101, 101, 101, 102, 102, 102, 103, 103, 103, 104, 104, 104,
	105, 105, 106, 106, 106, 107, 107, 107, 108, 108, 108, 109, 109, 109, 110, 110,
	110, 110, 111, 111, 111, 112, 112, 112, 113, 113, 113, 114, 114, 114, 115, 115,
	115, 115, 116, 116, 116, 117, 117, 117, 118, 118, 118, 118, 119, 119, 119, 120,
}

var srgbHigh = [208]byte{
	120, 121, 122, 124, 125, 126, 127, 128, 129, 130, 131, 132, 133, 134, 135, 136,
	137, 138, 139, 140, 141, 142, 143, 144, 145, 146, 147, 148, 148, 149, 150, 151,
	152, 153, 154, 155, 155, 156, 157, 158, 159, 159, 160, 161, 162, 163, 163, 164,
	165, 166, 167, 167, 168, 169, 170, 170, 171, 172, 173, 173, 174, 175, 175, 176,
	177, 178, 178, 179, 180, 180, 181, 182, 182, 183, 184, 185, 185, 186, 187, 187,
	188, 189, 189, 190, 190, 191, 192, 192, 193, 194, 194, 195, 196, 196, 197, 197,
	198, 199, 199, 200, 200, 201, 202, 202, 203, 203, 204, 205, 205, 206, 206, 207,
	208, 208, 209, 209, 210, 210, 211, 212, 212, 213, 213, 214, 214, 215, 215, 216,
	216, 217, 218, 218, 219, 219, 220, 220, 221, 221, 222, 222, 223, 223, 224, 224,
	225, 226, 226, 227, 227, 228, 228, 229, 229, 230, 230, 231, 231, 232, 232, 233,
	233, 234, 234, 235, 235, 236, 236, 237, 237, 238, 238, 238, 239, 239, 240, 240,
	241, 241, 242, 242, 243, 243, 244, 244, 245, 245, 246, 246, 246, 247, 247, 248,
	248, 249, 249, 250, 250, 251, 251, 251, 252, 252, 253, 253, 254, 254, 255, 255,
}

// srgbEncode is PDFium's RGB_Conversion of linear level c.
func srgbEncode(c float32) float64 {
	if c != c {
		return 0
	}
	c = min(max(c, 0), 1)
	s := int(c * 1023)
	if s < 192 {
		return float64(srgbLow[s]) / 255
	}
	return float64(srgbHigh[s/4-48]) / 255
}

// labRGB is the color of L*a*b* as CPDF_LabCS::GetRGB gives it: for a
// D65 white whatever the space's WhitePoint, through XYZ_to_sRGB.
func labRGB(l, a, bb float64) (r, g, b float64) {
	m := (float32(l) + 16) / 116
	ll := m + float32(a)/500
	n := m - float32(bb)/200
	f := func(v, k float32) float32 {
		if v < 0.2069 {
			return k * 0.12842 * (v - 0.1379)
		}
		return k * v * v * v
	}
	x, y, z := f(ll, 0.957), f(m, 1), f(n, 1.0889)
	return srgbEncode(3.2410*x - 1.5374*y - 0.4986*z),
		srgbEncode(-0.9692*x + 1.8760*y + 0.0416*z),
		srgbEncode(0.0556*x - 0.2040*y + 1.0570*z)
}

// calRGB is the color of CalRGB components v as CPDF_CalRGB::GetRGB gives
// it: through Gamma and Matrix to XYZ, then to linear sRGB under the
// space's white point (XYZ_to_sRGB_WhitePoint) and encoded.
func (cs *colorSpace) calRGB(v [3]float64) (r, g, b float64) {
	var abc [3]float32
	for i := range abc {
		abc[i] = float32(v[i])
		if cs.gamma != nil {
			abc[i] = float32(math.Pow(float64(abc[i]), float64(float32(cs.gamma[i]))))
		}
	}
	xyz := abc
	if m := cs.calMatrix; m != nil {
		for i := range 3 {
			xyz[i] = float32(m[i])*abc[0] + float32(m[3+i])*abc[1] + float32(m[6+i])*abc[2]
		}
	}
	lin := cs.toLinear.apply([3]float64{float64(xyz[0]), float64(xyz[1]), float64(xyz[2])})
	return srgbEncode(float32(lin[0])), srgbEncode(float32(lin[1])), srgbEncode(float32(lin[2]))
}

// linearFromXYZ takes XYZ to linear sRGB for white point wp: the inverse
// of the sRGB primaries' chromaticities, each column scaled so that the
// three sum to the white point.
func linearFromXYZ(wp [3]float64) mat3 {
	p := mat3{{0.64, 0.30, 0.15}, {0.33, 0.60, 0.06}, {1 - 0.64 - 0.33, 1 - 0.30 - 0.60, 1 - 0.15 - 0.06}}
	sum := p.inverse().apply(wp)
	for i := range 3 {
		for j := range 3 {
			p[i][j] *= sum[j]
		}
	}
	return p.inverse()
}

type mat3 [3][3]float64

func (m mat3) apply(v [3]float64) [3]float64 {
	var o [3]float64
	for i := range 3 {
		o[i] = m[i][0]*v[0] + m[i][1]*v[1] + m[i][2]*v[2]
	}
	return o
}

// inverse is m's inverse, zeros if it has none.
func (m mat3) inverse() mat3 {
	det := m[0][0]*(m[1][1]*m[2][2]-m[1][2]*m[2][1]) - m[0][1]*(m[1][0]*m[2][2]-m[1][2]*m[2][0]) + m[0][2]*(m[1][0]*m[2][1]-m[1][1]*m[2][0])
	var o mat3
	if det == 0 {
		return o
	}
	for i := range 3 {
		for j := range 3 {
			o[i][j] = (m[(j+1)%3][(i+1)%3]*m[(j+2)%3][(i+2)%3] - m[(j+1)%3][(i+2)%3]*m[(j+2)%3][(i+1)%3]) / det
		}
	}
	return o
}
