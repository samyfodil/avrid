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
	// YUVGBR marks planes that hold green, blue and red, which
	// PaintCanvasVideoRenderer merges with libyuv's MergeARGBPlane when
	// they are 8-bit 4:4:4, and converts as BT.601 otherwise.
	YUVGBR = YUVI601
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

// VideoToRGBA converts the w×h picture y, u, v, rows yStride and cStride
// bytes apart, into opaque RGBA rows dstStride apart, as
// PaintCanvasVideoRenderer::ConvertVideoFrameToRGBPixels does with libyuv.
// chroma is 1 for 4:2:0, 2 for 4:2:2 and 3 for 4:4:4; samples deeper
// than 8 bits are little-endian 16-bit words. 9-bit samples convert as
// 10-bit ones, as Chrome takes FFmpeg's 9-bit formats for 10-bit
// (AVPixelFormatToVideoPixelFormat); 12-bit 4:2:2 and 4:4:4 are shifted
// down to 8 bits first (DownShiftHighbitVideoFrame).
func VideoToRGBA(dst []byte, dstStride int, y, u, v []byte, yStride, cStride, w, h, chroma, depth int, m *YUVMatrix) {
	if chroma == 3 && depth == 8 && m == &YUVGBR {
		for r := range h {
			out := dst[r*dstStride : r*dstStride+4*w]
			yr, ur, vr := y[r*yStride:], u[r*cStride:], v[r*cStride:]
			for x := range w {
				o := out[4*x : 4*x+4 : 4*x+4]
				o[0], o[1], o[2], o[3] = vr[x], yr[x], ur[x], 255
			}
		}
		return
	}
	shift := 0
	if depth == 12 && chroma != 1 {
		depth, shift = 8, 4
	}
	for r := range h {
		cr := r / 2
		if chroma != 1 {
			cr = r
		}
		out := dst[r*dstStride : r*dstStride+4*w]
		yr, ur, vr := y[r*yStride:], u[cr*cStride:], v[cr*cStride:]
		for x := range w {
			cx := x >> 1
			if chroma == 3 {
				cx = x
			}
			var y32 uint32
			var uu, vv int32
			switch {
			case shift != 0:
				// libyuv's Convert16To8Plane at scale 1<<(24-12).
				y32 = uint32(clampU8(int32(le16(yr, x))>>shift)) * 0x0101
				uu, vv = clampU8(int32(le16(ur, cx))>>shift), clampU8(int32(le16(vr, cx))>>shift)
			case depth == 8:
				y32 = uint32(yr[x]) * 0x0101
				uu, vv = int32(ur[cx]), int32(vr[cx])
			case depth == 12:
				s := uint32(le16(yr, x))
				y32 = s<<4 | s>>8
				uu, vv = clampU8(int32(le16(ur, cx))>>4), clampU8(int32(le16(vr, cx))>>4)
			default:
				s := uint32(le16(yr, x))
				y32 = s<<6 | s>>4
				uu, vv = clampU8(int32(le16(ur, cx))>>2), clampU8(int32(le16(vr, cx))>>2)
			}
			uu, vv = uu-128, vv-128
			y1 := int32(y32*uint32(m.YG)>>16) + m.YB
			o := out[4*x : 4*x+4 : 4*x+4]
			o[0] = clampShift6(y1 + m.VR*vv)
			o[1] = clampShift6(y1 - m.UG*uu - m.VG*vv)
			o[2] = clampShift6(y1 + m.UB*uu)
			o[3] = 255
		}
	}
}

func le16(b []byte, i int) uint16 { return uint16(b[2*i]) | uint16(b[2*i+1])<<8 }

func clampU8(v int32) int32 { return min(max(v, 0), 255) }

// VideoAlpha gives the RGBA rows dstStride apart that VideoToRGBA wrote
// the w×h alpha plane a, rows aStride apart, premultiplying them as
// libyuv's I420AlphaToARGBMatrix does with attenuation
// (ARGBAttenuateRow).
func VideoAlpha(dst []byte, dstStride int, a []byte, aStride, w, h int) {
	for r := range h {
		out := dst[r*dstStride : r*dstStride+4*w]
		ar := a[r*aStride : r*aStride+w]
		for x, av := range ar {
			o := out[4*x : 4*x+4 : 4*x+4]
			k := uint32(av)
			o[0] = byte((uint32(o[0])*k + 255) >> 8)
			o[1] = byte((uint32(o[1])*k + 255) >> 8)
			o[2] = byte((uint32(o[2])*k + 255) >> 8)
			o[3] = av
		}
	}
}
