package av1

const (
	superresScaleBits    = 14
	superresScaleMask    = 1<<superresScaleBits - 1
	superresExtraBits    = 8
	superresFilterTaps   = 8
	superresFilterOffset = 3
)

// superresPlane is the upscaling process (7.16) for one plane: it reads the
// first rows rows of src, a plane of the frame decoded at frameWidth (luma
// FrameWidth), and writes Round2(upscaledWidth, subX) samples of each row of
// dst. Source columns clamp to the frame's MI-aligned width, which src must
// cover: (MiCols*4)>>subX with MiCols = 2*((frameWidth+7)>>3). rows is
// Round2(FrameHeight, subY). The caller applies it to CurrFrame and CdefFrame
// when use_superres is 1; the sample positions follow dav1d's resize_c.
func superresPlane[T pixel](dst []T, dstStride int, src []T, srcStride int, frameWidth, upscaledWidth, rows, subX, bitDepth int) {
	downW := (frameWidth + subX) >> subX
	upW := (upscaledWidth + subX) >> subX
	stepX := (downW<<superresScaleBits + upW/2) / upW
	err := upW*stepX - downW<<superresScaleBits
	x0 := (-((upW-downW)<<(superresScaleBits-1))+upW/2)/upW +
		1<<(superresExtraBits-1) - err/2
	x0 &= superresScaleMask
	miCols := 2 * ((frameWidth + 7) >> 3)
	maxX := (miCols>>subX)*4 - 1
	pmax := 1<<bitDepth - 1
	for y := range rows {
		in := src[y*srcStride:]
		out := dst[y*dstStride : y*dstStride+upW]
		for x := range out {
			srcX := -(1 << superresScaleBits) + x0 + x*stepX
			px := srcX >> superresScaleBits
			f := &upscaleFilter[(srcX&superresScaleMask)>>superresExtraBits]
			sum := 0
			for k := range superresFilterTaps {
				sx := min(max(px+k-superresFilterOffset, 0), maxX)
				sum += int(in[sx]) * int(f[k])
			}
			out[x] = T(min(max((sum+64)>>7, 0), pmax))
		}
	}
}
