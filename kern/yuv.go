package kern

// YUVMatrix is one of libyuv's YuvConstants: the Y scale and bias and
// the U and V weights, in 6 bits of fraction, it converts a pixel with.
type YUVMatrix struct {
	YG, YB         int32
	UB, UG, VG, VR int32
}

// libyuv's constants, as row_common.cc makes them for x86, where UB is
// at most 128.
var (
	YUVI601  = YUVMatrix{18997, -1160, 128, 25, 52, 102}
	YUVJPEG  = YUVMatrix{16320, 32, 113, 22, 46, 90}
	YUVH709  = YUVMatrix{18997, -1160, 128, 14, 34, 115}
	YUVF709  = YUVMatrix{16320, 32, 119, 12, 30, 101}
	YUV2020  = YUVMatrix{19003, -1160, 128, 12, 42, 107}
	YUVV2020 = YUVMatrix{16320, 32, 120, 11, 37, 94}
)

// I420ToRGBA converts the w×h 4:2:0 picture y, u, v, rows yStride and
// cStride apart, into opaque RGBA rows dstStride apart, as libyuv's
// I420ToARGBMatrix does: each pair of pixels takes the chroma sample
// it shares.
func I420ToRGBA(dst []byte, dstStride int, y, u, v []byte, yStride, cStride, w, h int, m *YUVMatrix) {
	for r := range h {
		yr := y[r*yStride : r*yStride+w]
		cw := (w + 1) / 2
		ur := u[(r/2)*cStride : (r/2)*cStride+cw]
		vr := v[(r/2)*cStride : (r/2)*cStride+cw]
		out := dst[r*dstStride : r*dstStride+4*w]
		yuvRow(out, yr, ur, vr, m)
	}
}

func yuvRow(out, y, u, v []byte, m *YUVMatrix) {
	for x := range y {
		uu, vv := int32(u[x>>1])-128, int32(v[x>>1])-128
		y1 := int32(uint32(y[x]) * 0x0101 * uint32(m.YG) >> 16)
		o := out[4*x : 4*x+4 : 4*x+4]
		o[0] = clampShift6(y1 + m.VR*vv + m.YB)
		o[1] = clampShift6(y1 - m.UG*uu - m.VG*vv + m.YB)
		o[2] = clampShift6(y1 + m.UB*uu + m.YB)
		o[3] = 255
	}
}

func clampShift6(v int32) byte {
	v >>= 6
	if uint32(v) > 255 {
		if v < 0 {
			return 0
		}
		return 255
	}
	return byte(v)
}
