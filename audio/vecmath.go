package audio

import "math"

// The vector operations of Chrome's platform/audio/vector_math.cc as an
// x86-64 CPU with AVX runs them. An element-wise operation gives each
// element the bits a scalar loop gives it; a sum over a vector does not,
// so vsvesq and conv add in the lanes AVX adds in. Products are rounded
// before they are added, as Chrome's build does not fuse them.

func vadd(a, b, dst []float32) {
	for i := range dst {
		dst[i] = a[i] + b[i]
	}
}

func vsub(a, b, dst []float32) {
	for i := range dst {
		dst[i] = a[i] - b[i]
	}
}

func vmul(a, b, dst []float32) {
	for i := range dst {
		dst[i] = a[i] * b[i]
	}
}

// vsma is dst += src*scale.
func vsma(src []float32, scale float32, dst []float32) {
	for i := range dst {
		dst[i] += float32(src[i] * scale)
	}
}

func vsmul(src []float32, scale float32, dst []float32) {
	for i := range dst {
		dst[i] = src[i] * scale
	}
}

func vsadd(src []float32, addend float32, dst []float32) {
	for i := range dst {
		dst[i] = src[i] + addend
	}
}

// clampTo is WTF's ClampTo: hi for v >= hi, else lo for v <= lo.
func clampTo(v, lo, hi float32) float32 {
	if v >= hi {
		return hi
	}
	if v <= lo {
		return lo
	}
	return v
}

// vclip clamps src, starting offset floats past a 32-byte boundary,
// to [lo, hi]: its scalar steps as clampTo does, its vector steps as
// max(lo, min(hi, v)), which lets NaN and -0 through.
func vclip(src []float32, offset int, lo, hi float32, dst []float32) {
	sa, ssa, avx, sse, _ := laneSplit(offset, len(dst))
	vec := sa + ssa + avx + sse
	for i := range dst {
		v := src[i]
		if i < sa || i >= vec {
			dst[i] = clampTo(v, lo, hi)
			continue
		}
		if hi < v {
			v = hi
		}
		if lo > v {
			v = lo
		}
		dst[i] = v
	}
}

// vmaxmgv is the largest magnitude of src, at least max.
func vmaxmgv(src []float32, max float32) float32 {
	for _, v := range src {
		a := float32(math.Abs(float64(v)))
		if a > max {
			max = a
		}
	}
	return max
}

// laneSplit is how Chrome's SplitFramesToProcess splits n frames from a
// pointer offset floats past a 32-byte boundary: scalars up to a 16-byte
// boundary, an SSE step up to a 32-byte one, AVX, SSE, then scalars.
func laneSplit(offset, n int) (scalarAlign, sseAlign, avx, sse, scalar int) {
	total := (8 - offset&7) & 7
	scalarAlign = total & 3
	sseAlign = total &^ 3
	if n >= scalarAlign+sseAlign+8 {
		n -= scalarAlign + sseAlign
		avx = n &^ 7
		n -= avx
		sse = n &^ 3
		n -= sse
		return scalarAlign, sseAlign, avx, sse, n
	}
	if n >= scalarAlign+4 {
		n -= scalarAlign
		sse = n &^ 3
		n -= sse
		return scalarAlign, 0, 0, sse, n
	}
	return 0, 0, 0, 0, n
}

// vsvesq adds the squares of src to sum, src starting offset floats past
// a 32-byte boundary.
func vsvesq(src []float32, offset int, sum float32) float32 {
	sa, ssa, avx, sse, sc := laneSplit(offset, len(src))
	i := 0
	scalar := func(n int) {
		for range n {
			sum += float32(src[i] * src[i])
			i++
		}
	}
	lanes := func(w, n int) {
		var acc [8]float32
		for k := 0; k < n; k += w {
			for l := range w {
				acc[l] += float32(src[i+k+l] * src[i+k+l])
			}
		}
		i += n
		for l := range w {
			sum += acc[l]
		}
	}
	scalar(sa)
	if ssa > 0 {
		lanes(4, ssa)
	}
	if avx > 0 {
		lanes(8, avx)
	}
	if sse > 0 {
		lanes(4, sse)
	}
	scalar(sc)
	return sum
}

// zvmul multiplies complex vectors element-wise.
func zvmul(re1, im1, re2, im2, reDst, imDst []float32) {
	for i := range reDst {
		r := float32(re1[i]*re2[i]) - float32(im1[i]*im2[i])
		im := float32(re1[i]*im2[i]) + float32(im1[i]*re2[i])
		reDst[i] = r
		imDst[i] = im
	}
}
