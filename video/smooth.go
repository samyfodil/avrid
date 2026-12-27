package video

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// Smooth converts pic to opaque RGBA rows stride apart in dst as Chrome
// converts a frame it uploads to a WebGL or WebGPU texture, on the GPU:
// chroma sampled bilinearly at each pixel's center, then a float matrix,
// rounded.
func Smooth(pic Picture, dst []byte, stride int) {
	kr, kb, full := 0.299, 0.114, false
	switch pic.Matrix {
	case &kern.YUVH709, &kern.YUVF709:
		kr, kb = 0.2126, 0.0722
	case &kern.YUV2020, &kern.YUVV2020:
		kr, kb = 0.2627, 0.0593
	}
	switch pic.Matrix {
	case &kern.YUVJPEG, &kern.YUVF709, &kern.YUVV2020:
		full = true
	}
	kg := 1 - kr - kb
	ys, yo, cs := 1.0, 0.0, 1.0
	if !full {
		ys, yo, cs = 255.0/219, 16, 255.0/224
	}
	rv, gu, gv, bu := 2*(1-kr)*cs, 2*kb*(1-kb)/kg*cs, 2*kr*(1-kr)/kg*cs, 2*(1-kb)*cs
	cw, ch := (pic.W+1)/2, (pic.H+1)/2
	// tap is a chroma row's or column's two samples and the second's
	// weight for luma position i, sampled at its center.
	tap := func(i, n int) (int, int, float64) {
		c := (float64(i)+0.5)/2 - 0.5
		f := math.Floor(c)
		a := int(f)
		return min(max(a, 0), n-1), min(max(a+1, 0), n-1), c - f
	}
	chroma := func(p []byte, x0, x1, y0, y1 int, fx, fy float64) float64 {
		top := float64(p[y0*pic.CStride+x0])*(1-fx) + float64(p[y0*pic.CStride+x1])*fx
		bot := float64(p[y1*pic.CStride+x0])*(1-fx) + float64(p[y1*pic.CStride+x1])*fx
		return top*(1-fy) + bot*fy - 128
	}
	for y := range pic.H {
		y0, y1, fy := tap(y, ch)
		out := dst[y*stride : y*stride+4*pic.W]
		for x := range pic.W {
			x0, x1, fx := tap(x, cw)
			l := (float64(pic.Y[y*pic.YStride+x]) - yo) * ys
			u := chroma(pic.U, x0, x1, y0, y1, fx, fy)
			v := chroma(pic.V, x0, x1, y0, y1, fx, fy)
			o := out[4*x : 4*x+4 : 4*x+4]
			o[0] = round255(l + rv*v)
			o[1] = round255(l - gu*u - gv*v)
			o[2] = round255(l + bu*u)
			o[3] = 255
		}
	}
}

func round255(v float64) byte {
	return byte(min(max(math.Floor(v+0.5), 0), 255))
}
