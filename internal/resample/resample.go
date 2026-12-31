// Package resample scales pictures as Chromium's skia::ImageOperations
// does: a separable convolution of premultiplied pixels, its filter
// weights in 14-bit fixed point, as BGRAConvolve2D applies them.
package resample

import (
	"image"
	"math"
)

// A Method is the filter a picture is resampled with.
type Method int

const (
	// Hamming1 is RESIZE_HAMMING1, which RESIZE_GOOD and RESIZE_BETTER
	// resample with.
	Hamming1 Method = iota
	// Lanczos3 is RESIZE_LANCZOS3, which RESIZE_BEST resamples with.
	Lanczos3
)

const shift = 14

// support is how far the filter reaches from its centre, in pixels of
// the destination: ResizeFilter::GetFilterSupport.
func (m Method) support() float32 {
	if m == Lanczos3 {
		return 3
	}
	return 1
}

// eval is the filter's value at x, as EvalHamming and EvalLanczos have
// it.
func (m Method) eval(x float32) float32 {
	size := m.support()
	if x <= -size || x >= size {
		return 0
	}
	const eps = 1.1920929e-07
	if x > -eps && x < eps {
		return 1
	}
	xpi := x * math.Pi
	sinc := float32(math.Sin(float64(xpi))) / xpi
	if m == Lanczos3 {
		return sinc * float32(math.Sin(float64(xpi/size))) / (xpi / size)
	}
	return sinc * (0.54 + 0.46*float32(math.Cos(float64(xpi/size))))
}

// A filter is the weights of each destination pixel of a row or column:
// the first source pixel each weighs, and the weights.
type filter struct {
	start   []int
	weights [][]int16
}

// filters are the weights of a resampling of src pixels to dst, as
// ResizeFilter::ComputeFilters makes them: normalized, in fixed point,
// the rounding left over added to the middle one.
func (m Method) filters(src, dst int) filter {
	scale := float32(dst) / float32(src)
	clamped := min(1, scale)
	support := m.support() / clamped
	inv := 1 / scale
	f := filter{start: make([]int, dst), weights: make([][]int16, dst)}
	var vals []float32
	for i := range dst {
		center := (float32(i) + 0.5) * inv
		begin := max(0, int(math.Floor(float64(center-support))))
		end := min(src-1, int(math.Ceil(float64(center+support))))
		vals = vals[:0]
		var sum float32
		for p := begin; p <= end; p++ {
			v := m.eval(((float32(p) + 0.5) - center) * clamped)
			vals = append(vals, v)
			sum += v
		}
		w := make([]int16, len(vals))
		var fixed int16
		for j, v := range vals {
			w[j] = int16(v / sum * (1 << shift))
			fixed += w[j]
		}
		w[len(w)/2] += 1<<shift - fixed
		f.start[i], f.weights[i] = begin, w
	}
	return f
}

func clamp8(a int32) uint8 {
	if uint32(a) < 256 {
		return uint8(a)
	}
	if a < 0 {
		return 0
	}
	return 255
}

// Resize is src, premultiplied, resampled to w×h with m, as
// skia::ImageOperations::Resize has it: rows first, each kept to 8 bits,
// then columns; alpha resampled only where src has some, and kept no
// less than the colours, as ConvolveVertically keeps it.
func Resize(src *image.RGBA, m Method, w, h int) *image.RGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if sw < 1 || sh < 1 || w < 1 || h < 1 {
		return dst
	}
	alpha := false
	for y := range sh {
		row := src.Pix[src.PixOffset(src.Rect.Min.X, src.Rect.Min.Y+y):][:4*sw]
		for x := 3; x < len(row); x += 4 {
			if row[x] != 255 {
				alpha = true
			}
		}
	}
	fx, fy := m.filters(sw, w), m.filters(sh, h)
	rows := make([]uint8, 4*w*sh)
	for y := range sh {
		in := src.Pix[src.PixOffset(src.Rect.Min.X, src.Rect.Min.Y+y):]
		out := rows[4*w*y:]
		for x := range w {
			var acc [4]int32
			p := in[4*fx.start[x]:]
			for j, c := range fx.weights[x] {
				for k := range 4 {
					acc[k] += int32(c) * int32(p[4*j+k])
				}
			}
			for k := range 4 {
				out[4*x+k] = clamp8(acc[k] >> shift)
			}
		}
	}
	for y := range h {
		out := dst.Pix[dst.PixOffset(0, y):]
		for x := range w {
			var acc [4]int32
			for j, c := range fy.weights[y] {
				p := rows[4*(w*(fy.start[y]+j)+x):]
				for k := range 4 {
					acc[k] += int32(c) * int32(p[k])
				}
			}
			o := out[4*x:]
			for k := range 3 {
				o[k] = clamp8(acc[k] >> shift)
			}
			if !alpha {
				o[3] = 255
				continue
			}
			o[3] = max(clamp8(acc[3]>>shift), o[0], o[1], o[2])
		}
	}
	return dst
}

// Premultiplied is img with its colours premultiplied by its alpha,
// rounded, as Blink's image decoders give it.
func Premultiplied(img *image.NRGBA) *image.RGBA {
	b := img.Rect
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		in, o := img.Pix[img.PixOffset(b.Min.X, b.Min.Y+y):][:4*b.Dx()], out.Pix[out.PixOffset(0, y):]
		for x := 0; x < len(in); x += 4 {
			a := uint32(in[x+3])
			for k := range 3 {
				o[x+k] = uint8((uint32(in[x+k])*a + 127) / 255)
			}
			o[x+3] = in[x+3]
		}
	}
	return out
}

// Unpremultiplied is img with its colours divided by its alpha, rounded.
func Unpremultiplied(img *image.RGBA) *image.NRGBA {
	b := img.Rect
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		in, o := img.Pix[img.PixOffset(b.Min.X, b.Min.Y+y):][:4*b.Dx()], out.Pix[out.PixOffset(0, y):]
		for x := 0; x < len(in); x += 4 {
			a := uint32(in[x+3])
			if a != 0 {
				for k := range 3 {
					o[x+k] = uint8(min((uint32(in[x+k])*255+a/2)/a, 255))
				}
			}
			o[x+3] = in[x+3]
		}
	}
	return out
}

// Fit is the size Chrome scales a w×h picture down to so that it fits
// in fw×fh, keeping its shape, as ThreadedIconLoader's
// DecodeAndResizeImage and NotificationPlatformBridgeLinux's
// ResizeImageToFdoMaxSize size it; ok is false if it fits as it is.
func Fit(w, h, fw, fh int) (int, int, bool) {
	if w <= fw && h <= fh {
		return w, h, false
	}
	s := min(float64(fw)/float64(w), float64(fh)/float64(h))
	return min(max(int(s*float64(w)), 1), fw), min(max(int(s*float64(h)), 1), fh), true
}
