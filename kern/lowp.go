package kern

import "math"

// LowpCoord is coordinate c in 16.16, moved half a pixel up, as Skia's
// lowp bilerp_clamp_8888 stage takes it: the pixel it falls in and its
// fraction there in Q15, from -1.
func LowpCoord(c float32) (int, int16) {
	qc := int32(math.Floor(float64(float32(65536*c)+0.5))) - 32768
	return int(qc >> 16), int16(qc ^ 0x8000)
}

func mulhrs(a, b int16) int16 { return int16((int32(a)*int32(b) + 1<<14) >> 15) }

// LowpLerpX is that stage's lerp of channel values l and r by fraction t
// (see LowpCoord), in 9.7 fixed point.
func LowpLerpX(l, r uint16, t int16) uint16 {
	return (uint16(mulhrs(t, int16((int32(r)-int32(l))<<7))) + (r+l)<<7 + 1) >> 1
}

// LowpLerpY is that stage's lerp of LowpLerpX's results top and bot by
// fraction t, back to 8 bits.
func LowpLerpY(top, bot uint16, t int16) uint16 {
	return (uint16(mulhrs(t, int16(int32(bot)-int32(top)))) + bot + top + 0x80) >> 8
}
