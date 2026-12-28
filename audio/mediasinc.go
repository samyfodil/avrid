package audio

import "math"

// mediaResampler is media's MultiChannelResampler over its SincResampler
// with a kernel of 64 taps, for requests of more than 96 frames,
// convolving as SincResampler::Convolve_AVX2 does. Its channels share one
// source index, as the per-channel resamplers advance in step.
type mediaResampler struct {
	ratio   float64
	kernel  [mrKernel * (mrOffsets + 1)]float32
	preSinc [mrKernel * (mrOffsets + 1)]float32
	window  [mrKernel * (mrOffsets + 1)]float32
	buf     [][]float32
	views   [][]float32
	virt    float64
	primed  bool
	request int
	// r0 is where a request is read to, block the frames between two.
	r0, block, chunk int
}

// resamplerInput fills a resampler's request, a buffer of frames for each
// channel.
type resamplerInput interface {
	onResamplerRead(dest [][]float32)
}

const (
	mrKernel  = 64
	mrOffsets = 32
	mrRequest = 512
)

func sincScaleFactor(ratio float64) float64 {
	f := 1.0
	if ratio > 1 {
		f = 1 / ratio
	}
	return f * 0.92
}

// reset is the constructor of requests of 512 frames with Flush and
// PrimeWithSilence, as AudioRendererAlgorithm makes it.
func (r *mediaResampler) reset(channels int, ratio float64) {
	r.init(channels, ratio, mrRequest, true)
}

// init is the constructor of requests of request frames, with Flush and,
// for prime, PrimeWithSilence.
func (r *mediaResampler) init(channels int, ratio float64, request int, prime bool) {
	if len(r.buf) != channels || r.request != request {
		r.buf = make([][]float32, channels)
		r.views = make([][]float32, channels)
		for c := range r.buf {
			r.buf[c] = make([]float32, request+mrKernel)
		}
	}
	for _, b := range r.buf {
		clear(b)
	}
	r.request = request
	r.virt = 0
	r.primed = false
	r.ratio = ratio
	r.regions(prime)
	r.initKernel()
}

// regions is UpdateRegions.
func (r *mediaResampler) regions(second bool) {
	r.r0 = mrKernel / 2
	if second {
		r.r0 = mrKernel
	}
	r.block = r.r0 + r.request - mrKernel/2 - mrKernel/2
	r.chunk = int(float64(r.block) / r.ratio)
	for c, b := range r.buf {
		r.views[c] = b[r.r0 : r.r0+r.request]
	}
}

// initKernel is SincResampler::InitializeKernel.
func (r *mediaResampler) initKernel() {
	const a0, a1, a2 = 0.42, 0.5, 0.08
	scale := sincScaleFactor(r.ratio)
	for o := 0; o <= mrOffsets; o++ {
		sub := float32(o) / mrOffsets
		for i := range mrKernel {
			idx := i + o*mrKernel
			pre := float32(math.Pi) * (float32(i-mrKernel/2) - sub)
			r.preSinc[idx] = pre
			x := float64((float32(i) - sub) / mrKernel)
			r.window[idx] = float32(float64(a0-float64(a1*fdCos(2*math.Pi*x))) + float64(a2*fdCos(4*math.Pi*x)))
		}
	}
	r.fillKernel(scale)
}

func (r *mediaResampler) fillKernel(scale float64) {
	for idx, pre := range r.preSinc {
		s := scale
		if pre != 0 {
			s = fdSin(scale*float64(pre)) / float64(pre)
		}
		r.kernel[idx] = float32(float64(r.window[idx]) * s)
	}
}

// setRatio is SincResampler::SetRatio.
func (r *mediaResampler) setRatio(ratio float64) {
	if math.Abs(r.ratio-ratio) < 0x1p-52 {
		return
	}
	r.ratio = ratio
	r.chunk = int(float64(r.block) / ratio)
	r.fillKernel(sincScaleFactor(ratio))
}

// maxInputFramesRequested is GetMaxInputFramesRequested.
func (r *mediaResampler) maxInputFramesRequested(frames int) int {
	return int(math.Ceil(float64(float32(frames)/float32(r.chunk)))) * r.request
}

// bufferedFrames is BufferedFrames.
func (r *mediaResampler) bufferedFrames() float64 {
	if !r.primed {
		return 0
	}
	return float64(r.request) - r.virt
}

// resample is SincResampler::Resample on every channel, writing frames
// frames to dest at off and asking src for each request of input.
func (r *mediaResampler) resample(dest [][]float32, off, frames int, src resamplerInput) {
	if frames == 0 {
		return
	}
	if !r.primed {
		src.onResamplerRead(r.views)
		r.primed = true
	}
	for {
		for r.virt < float64(r.block) {
			idx := int(r.virt)
			voff := (r.virt - float64(idx)) * mrOffsets
			k := int(voff)
			f := voff - float64(k)
			k1 := r.kernel[k*mrKernel : (k+1)*mrKernel]
			k2 := r.kernel[(k+1)*mrKernel : (k+2)*mrKernel]
			for c, b := range r.buf {
				dest[c][off] = convolveAVX2(b[idx:idx+mrKernel], k1, k2, f)
			}
			off++
			r.virt += r.ratio
			if frames--; frames == 0 {
				return
			}
		}
		r.virt -= float64(r.block)
		r3 := r.r0 + r.request - mrKernel
		for _, b := range r.buf {
			copy(b[:mrKernel], b[r3:r3+mrKernel])
		}
		if r.r0 == mrKernel/2 {
			r.regions(true)
		}
		src.onResamplerRead(r.views)
	}
}

// convolveAVX2 is SincResampler::Convolve_AVX2 over 64 taps: eight lanes
// of fused multiply-adds for each kernel, the halves added, weighted, and
// reduced as _mm_movehl_ps and _mm_shuffle_ps reduce them.
func convolveAVX2(in, k1, k2 []float32, f float64) float32 {
	in = in[:mrKernel]
	k1 = k1[:mrKernel]
	k2 = k2[:mrKernel]
	var s1, s2 [8]float32
	for i := 0; i < mrKernel; i += 8 {
		fmaLanes(&s1, in[i:], k1[i:])
		fmaLanes(&s2, in[i:], k2[i:])
	}
	w1, w2 := float32(1.0-f), float32(f)
	var t [4]float32
	for j := range 4 {
		t[j] = float32(float32(s1[j]+s1[j+4])*w1) + float32(float32(s2[j]+s2[j+4])*w2)
	}
	return float32(t[0]+t[2]) + float32(t[1]+t[3])
}
