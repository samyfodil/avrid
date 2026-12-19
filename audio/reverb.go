package audio

import "math"

// accBuffer is ReverbAccumulationBuffer.
type accBuffer struct {
	buf  []float32
	read int
}

func (a *accBuffer) readAndClear(dst []float32) {
	n := len(dst)
	k := min(n, len(a.buf)-a.read)
	copy(dst, a.buf[a.read:a.read+k])
	clear(a.buf[a.read : a.read+k])
	if n > k {
		copy(dst[k:], a.buf[:n-k])
		clear(a.buf[:n-k])
	}
	a.read = (a.read + n) % len(a.buf)
}

func (a *accBuffer) accumulate(src []float32, read *int, delay int) {
	n, l := len(src), len(a.buf)
	w := (*read + delay) % l
	*read = (*read + n) % l
	k := min(n, l-w)
	vadd(src[:k], a.buf[w:w+k], a.buf[w:w+k])
	if n > k {
		vadd(src[k:], a.buf[:n-k], a.buf[:n-k])
	}
}

// fftConvolver is FFTConvolver.
type fftConvolver struct {
	frame            *fftFrame
	rw               int
	in, out, overlap []float32
}

func newFFTConvolver(n int) *fftConvolver {
	return &fftConvolver{frame: newFFTFrame(n), in: make([]float32, n), out: make([]float32, n), overlap: make([]float32, n/2)}
}

func (f *fftConvolver) process(kernel *fftFrame, src, dst []float32) {
	half := len(f.in) / 2
	frames := len(src)
	divs, size := 1, frames
	if half <= frames {
		divs, size = frames/half, half
	}
	for i := range divs {
		s, d := src[i*size:(i+1)*size], dst[i*size:(i+1)*size]
		copy(f.in[f.rw:], s)
		copy(d, f.out[f.rw:f.rw+size])
		f.rw += size
		if f.rw == half {
			f.frame.doFFT(f.in)
			f.frame.multiply(kernel)
			f.frame.doInverseFFT(f.out)
			vadd(f.out[:half], f.overlap, f.out[:half])
			copy(f.overlap, f.out[half:])
			f.rw = 0
		}
	}
}

// reverbStage is ReverbConvolverStage, always on the render thread.
type reverbStage struct {
	acc              *accBuffer
	accRead          int
	direct           *directConvolver
	fft              *fftConvolver
	kernel           *fftFrame
	tmp, pre         []float32
	preLen, postLen  int
	preRW, processed int
}

func newReverbStage(ir []float32, offset, length, fftSize, phase int, acc *accBuffer, scale float32, direct bool) *reverbStage {
	s := &reverbStage{acc: acc}
	if !direct {
		s.kernel = newFFTFrame(fftSize)
		s.kernel.doPaddedFFT(ir[offset : offset+length])
		if scale != 1 {
			vsmul(s.kernel.re, scale, s.kernel.re)
			vsmul(s.kernel.im, scale, s.kernel.im)
		}
		s.fft = newFFTConvolver(fftSize)
	} else {
		k := make([]float32, fftSize/2)
		copy(k, ir[:length])
		if scale != 1 {
			vsmul(k[:length], scale, k[:length])
		}
		s.direct = newDirectConvolver(quantum, k)
	}
	s.tmp = make([]float32, quantum)
	total := offset
	half := fftSize / 2
	if !direct && total >= half {
		total -= half
	}
	if total > 0 {
		s.preLen = phase % min(half, total)
	}
	s.postLen = total - s.preLen
	n := fftSize
	if s.preLen >= fftSize {
		n = s.preLen
	}
	s.pre = make([]float32, max(n, quantum))
	return s
}

func (s *reverbStage) process(src []float32) {
	frames := len(src)
	from, tmp := src, s.pre
	if s.preLen > 0 {
		if s.preRW+frames > len(s.pre) {
			return
		}
		from, tmp = s.pre[s.preRW:s.preRW+frames], s.tmp
	}
	tmp = tmp[:frames]
	if s.processed < s.preLen {
		s.accRead = (s.accRead + frames) % len(s.acc.buf)
	} else {
		if s.direct != nil {
			s.direct.process(from, tmp)
		} else {
			s.fft.process(s.kernel, from, tmp)
		}
		s.acc.accumulate(tmp, &s.accRead, s.postLen)
	}
	if s.preLen > 0 {
		copy(s.pre[s.preRW:], src)
		s.preRW += frames
		if s.preRW >= s.preLen {
			s.preRW = 0
		}
	}
	s.processed += frames
}

// reverbConvolver is ReverbConvolver without background threads.
type reverbConvolver struct {
	acc    *accBuffer
	stages []*reverbStage
}

func newReverbConvolver(ir []float32, phase int, scale float32) *reverbConvolver {
	const maxFFT = 32768
	r := &reverbConvolver{acc: &accBuffer{buf: make([]float32, len(ir)+quantum)}}
	offset, fftSize := 0, 128
	for i := 0; offset < len(ir); i++ {
		size := min(fftSize/2, len(ir)-offset)
		direct := offset == 0
		r.stages = append(r.stages, newReverbStage(ir, offset, size, fftSize, phase+i*quantum, r.acc, scale, direct))
		offset += size
		if !direct {
			fftSize = min(fftSize*2, maxFFT)
		}
	}
	return r
}

func (r *reverbConvolver) process(src, dst []float32) {
	for _, s := range r.stages {
		s.process(src)
	}
	r.acc.readAndClear(dst)
}

// reverbScale is CalculateNormalizationScale.
func reverbScale(ir *Buffer) float32 {
	const minPower = float32(0.000125)
	var power float32
	for _, d := range ir.Data {
		power += vsvesq(d, 0, 0)
	}
	power = float32(math.Sqrt(float64(power / float32(len(ir.Data)*ir.length()))))
	if math.IsInf(float64(power), 0) || power != power || power < minPower {
		power = minPower
	}
	scale := 1 / power
	scale *= float32(fdPow(10, float64(float32(-58*float32(0.05)))))
	if ir.Rate != 0 {
		scale *= 44100 / ir.Rate
	}
	if len(ir.Data) == 4 {
		scale *= 0.5
	}
	return scale
}

// reverb is the platform Reverb.
type reverb struct {
	length, channels int
	convs            []*reverbConvolver
	tmp              *bus
}

func newReverb(ir *Buffer, normalize bool) *reverb {
	scale := float32(1)
	if normalize {
		scale = reverbScale(ir)
	}
	r := &reverb{length: ir.length(), channels: len(ir.Data)}
	for i := range max(r.channels, 2) {
		r.convs = append(r.convs, newReverbConvolver(ir.Data[min(i, r.channels-1)], i*quantum, scale))
	}
	if r.channels == 4 {
		r.tmp = newBus(2, quantum)
	}
	return r
}

func (r *reverb) process(src, dst *bus, frames int) {
	if dst.channels() > 2 {
		dst.zero()
		return
	}
	in, out := src.channels(), dst.channels()
	l := src.ch[0].data[:frames]
	dl := dst.ch[0].mutable()[:frames]
	switch {
	case in == 2 && (r.channels == 1 || r.channels == 2) && out == 2:
		r.convs[0].process(l, dl)
		r.convs[1].process(src.ch[1].data[:frames], dst.ch[1].mutable()[:frames])
	case in == 1 && out == 2 && r.channels == 2:
		r.convs[0].process(l, dl)
		r.convs[1].process(l, dst.ch[1].mutable()[:frames])
	case in == 1 && r.channels == 1:
		r.convs[0].process(l, dl)
	case r.channels == 4 && out == 2 && (in == 1 || in == 2):
		rr := l
		if in == 2 {
			rr = src.ch[1].data[:frames]
		}
		r.convs[0].process(l, dl)
		r.convs[1].process(l, dst.ch[1].mutable()[:frames])
		r.convs[2].process(rr, r.tmp.ch[0].mutable()[:frames])
		r.convs[3].process(rr, r.tmp.ch[1].mutable()[:frames])
		dst.sumFrom(r.tmp, false)
	default:
		dst.zero()
	}
}
