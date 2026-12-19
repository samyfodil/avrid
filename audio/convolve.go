package audio

import "math"

// fftFrame is FFTFrame over PFFFT: n/2 complex bins, DC and Nyquist
// sharing bin 0.
type fftFrame struct {
	f          *fft
	n          int
	re, im, cx []float32
}

func newFFTFrame(n int) *fftFrame {
	return &fftFrame{f: newFFT(n), n: n, re: make([]float32, n/2), im: make([]float32, n/2), cx: make([]float32, n)}
}

func (q *fftFrame) doFFT(data []float32) {
	q.f.forward(data, q.cx)
	for k := range q.re {
		q.re[k], q.im[k] = q.cx[2*k], q.cx[2*k+1]
	}
}

func (q *fftFrame) doPaddedFFT(data []float32) {
	p := make([]float32, q.n)
	copy(p, data)
	q.doFFT(p)
}

func (q *fftFrame) doInverseFFT(data []float32) {
	for k := range q.re {
		q.cx[2*k], q.cx[2*k+1] = q.re[k], q.im[k]
	}
	q.f.backward(q.cx, data)
	vsmul(data[:q.n], float32(1/float64(q.n)), data[:q.n])
}

func (q *fftFrame) multiply(o *fftFrame) {
	r0, i0 := q.re[0], q.im[0]
	zvmul(q.re, q.im, o.re, o.im, q.re, q.im)
	q.re[0] = r0 * o.re[0]
	q.im[0] = i0 * o.im[0]
}

// conv is vector_math::Conv: dst[k] is the sum, in filter order, of
// kernel[K-1-m]*src[k+m].
func conv(src, kernel, dst []float32) {
	n := len(kernel)
	for k := range dst {
		var s float32
		for m := range n {
			s += float32(kernel[n-1-m] * src[k+m])
		}
		dst[k] = s
	}
}

// directConvolver is DirectConvolver.
type directConvolver struct {
	block  int
	buf    []float32
	kernel []float32
}

func newDirectConvolver(block int, kernel []float32) *directConvolver {
	return &directConvolver{block: block, buf: make([]float32, 2*block), kernel: kernel}
}

func (d *directConvolver) process(src, dst []float32) {
	in := d.buf[d.block:]
	copy(in, src)
	k := len(d.kernel)
	conv(d.buf[d.block-k+1:], d.kernel, dst[:len(src)])
	copy(d.buf, in[:len(src)])
}

func (d *directConvolver) reset() { clear(d.buf) }

// simpleFFTConvolver is SimpleFFTConvolver.
type simpleFFTConvolver struct {
	kernelSize       int
	kernel, frame    *fftFrame
	in, out, overlap []float32
}

func newSimpleFFTConvolver(block int, kernel []float32) *simpleFFTConvolver {
	s := &simpleFFTConvolver{
		kernelSize: len(kernel),
		kernel:     newFFTFrame(2 * block),
		frame:      newFFTFrame(2 * block),
		in:         make([]float32, 2*block),
		out:        make([]float32, 2*block),
		overlap:    make([]float32, block),
	}
	s.kernel.doPaddedFFT(kernel)
	return s
}

func (s *simpleFFTConvolver) process(src, dst []float32) {
	half := len(s.in) / 2
	copy(s.in[:half], src)
	s.frame.doFFT(s.in)
	s.frame.multiply(s.kernel)
	s.frame.doInverseFFT(s.out)
	vadd(s.out[:half], s.overlap, dst[:half])
	copy(s.overlap, s.out[half:])
}

func (s *simpleFFTConvolver) reset() { clear(s.overlap) }

type blockConvolver interface {
	process(src, dst []float32)
	reset()
}

func blackmanSinc(i, n int, offset, scale float64) float64 {
	s := scale * math.Pi * (float64(i-n/2) - offset)
	sinc := 1.0
	if s != 0 {
		sinc = fdSin(s) / s
	}
	return sinc
}

func blackman(x float64) float64 {
	const alpha = 0.16
	a0, a1, a2 := 0.5*(1-alpha), 0.5, 0.5*alpha
	return a0 - float64(a1*fdCos(2*math.Pi*x)) + float64(a2*fdCos(2*math.Pi*2*x))
}

// upSampler is UpSampler.
type upSampler struct {
	conv blockConvolver
	half int
	tmp  []float32
	in   []float32
}

func newUpSampler(block int) *upSampler {
	const size = 128
	k := make([]float32, size)
	for i := range k {
		k[i] = float32(blackmanSinc(i, size, -0.5, 1) * blackman((float64(i)+0.5)/size))
	}
	u := &upSampler{half: size / 2, tmp: make([]float32, block), in: make([]float32, 2*block)}
	if block <= 128 {
		u.conv = newDirectConvolver(block, k)
	} else {
		u.conv = newSimpleFFTConvolver(block, k)
	}
	return u
}

func (u *upSampler) latency() int { return u.half }

func (u *upSampler) process(src, dst []float32) {
	n := len(src)
	in := u.in[n:]
	copy(in, src)
	for i := range n {
		dst[2*i] = u.in[n-u.half+i]
	}
	u.conv.process(src, u.tmp[:n])
	for i := range n {
		dst[2*i+1] = u.tmp[i]
	}
	copy(u.in, in[:n])
}

func (u *upSampler) reset() {
	u.conv.reset()
	clear(u.in)
}

// downSampler is DownSampler.
type downSampler struct {
	conv *simpleFFTConvolver
	tmp  []float32
	in   []float32
}

func newDownSampler(block int) *downSampler {
	const size = 256
	k := make([]float32, size/2)
	for i := 1; i < size; i += 2 {
		sinc := blackmanSinc(i, size, 0, 0.5) * 0.5
		k[(i-1)/2] = float32(sinc * blackman(float64(i)/size))
	}
	return &downSampler{conv: newSimpleFFTConvolver(block/2, k), tmp: make([]float32, block/2), in: make([]float32, 2*block)}
}

func (d *downSampler) latency() int { return d.conv.kernelSize / 2 }

func (d *downSampler) process(src, dst []float32) {
	n := len(src)
	half := n / 2
	in := d.in[n:]
	copy(in, src)
	for i := range half {
		d.tmp[i] = d.in[n-1+2*i]
	}
	d.conv.process(d.tmp[:half], dst[:half])
	for i := range half {
		dst[i] = float32(float64(dst[i]) + 0.5*float64(d.in[n-128+2*i]))
	}
	copy(d.in, in[:n])
}

func (d *downSampler) reset() {
	d.conv.reset()
	clear(d.in)
}
