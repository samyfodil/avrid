package audio

import "math"

// sincResampler is Blink's SincResampler with its defaults, a kernel of
// 32 taps at 32 sub-sample offsets, summing as its SSE path does on x86:
// the samples before an input address aligned to 16 bytes one by one,
// then four lanes, then the rest one by one.
type sincResampler struct {
	scale  float64
	kernel []float32
	// buf is the input buffer, its region r1 at 0; virt is the virtual
	// source index.
	buf    []float32
	virt   float64
	src    []float32
	primed bool
}

const (
	sincKernel  = 32
	sincOffsets = 32
	sincBlock   = 512
)

func newSincResampler(scale float64) *sincResampler {
	s := &sincResampler{scale: scale, kernel: make([]float32, sincKernel*(sincOffsets+1)), buf: make([]float32, sincBlock+sincKernel)}
	const alpha = 0.16
	a0, a1, a2 := 0.5*(1.0-alpha), 0.5, 0.5*alpha
	cut := 1.0
	if scale > 1 {
		cut = 1.0 / scale
	}
	cut *= 0.9
	n, half := sincKernel, sincKernel/2
	for o := 0; o <= sincOffsets; o++ {
		sub := float64(o) / sincOffsets
		for i := range n {
			x := cut * math.Pi * (float64(i-half) - sub)
			sinc := 1.0
			if x != 0 {
				sinc = fdSin(x) / x
			}
			sinc *= cut
			w := (float64(i) - sub) / float64(n)
			win := a0 - float64(a1*fdCos(2*math.Pi*w)) + float64(a2*fdCos(2*math.Pi*2.0*w))
			s.kernel[i+o*n] = float32(sinc * win)
		}
	}
	return s
}

// consume copies the next n samples of the source to dst, zeros past its
// end, as BufferSourceProvider does.
func (s *sincResampler) consume(dst []float32) {
	k := copy(dst, s.src)
	clear(dst[k:])
	s.src = s.src[k:]
}

// process resamples src into dst, as SincResampler::Process over an
// in-memory buffer does, dst being as long as src's length over the
// scale.
func (s *sincResampler) process(src, dst []float32) {
	s.src = src
	for len(dst) > 0 {
		n := min(len(dst), sincBlock)
		s.block(dst[:n])
		dst = dst[n:]
	}
}

func (s *sincResampler) block(dst []float32) {
	half := sincKernel / 2
	r0 := half
	r3 := r0 + sincBlock - half
	r4 := r0 + sincBlock
	r5 := r0 + half
	if !s.primed {
		s.consume(s.buf[r0 : r0+sincBlock+half])
		s.primed = true
	}
	for {
		for s.virt < sincBlock {
			idx := int(s.virt)
			rem := s.virt - float64(idx)
			voff := rem * sincOffsets
			off := int(voff)
			k1 := s.kernel[off*sincKernel : (off+1)*sincKernel]
			k2 := s.kernel[(off+1)*sincKernel : (off+2)*sincKernel]
			in := s.buf[idx : idx+sincKernel]
			f := voff - float64(off)
			sum1, sum2 := convolve(in, k1, k2, idx)
			dst[0] = float32(float64((1.0-f)*float64(sum1)) + float64(f*float64(sum2)))
			dst = dst[1:]
			s.virt += s.scale
			if len(dst) == 0 {
				return
			}
		}
		s.virt -= sincBlock
		copy(s.buf[:half], s.buf[r3:r3+half])
		copy(s.buf[r0:r0+half], s.buf[r4:r4+half])
		s.consume(s.buf[r5 : r5+sincBlock])
	}
}

// convolve is the two dot products of in with k1 and k2, in at index idx
// of an aligned buffer.
func convolve(in, k1, k2 []float32, idx int) (sum1, sum2 float32) {
	i := 0
	for ; (idx+i)&3 != 0 && i < len(in); i++ {
		sum1 += float32(in[i] * k1[i])
		sum2 += float32(in[i] * k2[i])
	}
	end := i + (len(in)-i)/4*4
	var l1, l2 [4]float32
	for ; i < end; i += 4 {
		for j := range 4 {
			l1[j] += float32(in[i+j] * k1[i+j])
			l2[j] += float32(in[i+j] * k2[i+j])
		}
	}
	sum1 += float32(float32(l1[0]+l1[1])+l1[2]) + l1[3]
	sum2 += float32(float32(l2[0]+l2[1])+l2[2]) + l2[3]
	for ; i < len(in); i++ {
		sum1 += float32(in[i] * k1[i])
		sum2 += float32(in[i] * k2[i])
	}
	return sum1, sum2
}
