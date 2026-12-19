package audio

import "math"

const (
	iirMaxOrder  = 19
	iirBufferLen = 32
)

// iirKernel is the platform IIRFilter for one channel.
type iirKernel struct {
	ff, fb []float64
	x, y   [iirBufferLen]float64
	idx    int
}

func (k *iirKernel) reset() {
	k.x, k.y, k.idx = [iirBufferLen]float64{}, [iirBufferLen]float64{}, 0
}

func (k *iirKernel) process(src, dst []float32) {
	ff, fb := k.ff, k.fb
	minLen := min(len(ff), len(fb))
	for n, s := range src {
		yn := ff[0] * float64(s)
		for j := 1; j < minLen; j++ {
			m := (k.idx - j) & (iirBufferLen - 1)
			yn += float64(ff[j] * k.x[m])
			yn -= float64(fb[j] * k.y[m])
		}
		for j := minLen; j < len(ff); j++ {
			yn += float64(ff[j] * k.x[(k.idx-j)&(iirBufferLen-1)])
		}
		for j := minLen; j < len(fb); j++ {
			yn -= float64(fb[j] * k.y[(k.idx-j)&(iirBufferLen-1)])
		}
		k.x[k.idx] = float64(s)
		k.y[k.idx] = yn
		k.idx = (k.idx + 1) & (iirBufferLen - 1)
		dst[n] = float32(yn)
	}
}

func evalPoly(coef []float64, z complex128) complex128 {
	var r complex128
	for k := len(coef) - 1; k >= 0; k-- {
		r = cmul(r, z) + complex(coef[k], 0)
	}
	return r
}

func (k *iirKernel) tailTime(rate float64, stable bool) float64 {
	const maxTail = 10.0
	const maxAmp = float32(1 / 32768.0)
	if !stable {
		return maxTail
	}
	blocks := int(math.Ceil(rate * maxTail / quantum))
	in, out := make([]float32, quantum), make([]float32, quantum)
	mags := make([]float32, blocks)
	in[0] = 1
	k.process(in, out)
	mags[0] = vmaxmgv(out, 0)
	in[0] = 0
	for b := 1; b < blocks; b++ {
		k.process(in, out)
		mags[b] = vmaxmgv(out, 0)
	}
	k.reset()
	idx := blocks - 1
	for b := idx; b >= 0; b-- {
		if mags[b] > maxAmp {
			idx = b
			break
		}
	}
	return float64((idx+1)*quantum) / rate
}

// iirStable is IsFilterStable: the reflection coefficients all within
// the unit circle.
func iirStable(fb []float64) bool {
	coef := append([]float64(nil), fb...)
	order := len(coef) - 1
	if coef[0] != 1 {
		for m := 1; m <= order; m++ {
			coef[m] /= coef[0]
		}
		coef[0] = 1
	}
	work := make([]float64, order+1)
	for n := order; n >= 1; n-- {
		k := coef[n]
		if math.Abs(k) >= 1 {
			return false
		}
		f := 1 - float64(k*k)
		for m := 0; m <= n; m++ {
			work[m] = (coef[m] - float64(k*coef[n-m])) / f
		}
		coef, work = work, coef
	}
	return true
}

// iir is IIRFilterHandler.
type iir struct {
	base
	ff, fb  []float64
	kernels []*iirKernel
	resp    *iirKernel
	tail    float64
	nyquist float64
	// Unstable is set when the feedback coefficients make an unstable
	// filter, which Chrome warns about in the console.
	unstable bool
}

// NewIIRFilter is createIIRFilter(feedforward, feedback).
func (c *Context) NewIIRFilter(feedforward, feedback []float64) (*Node, error) {
	if len(feedback) == 0 || len(feedback) > iirMaxOrder+1 {
		return nil, &Error{"NotSupportedError", outsideRange("number of feedback coefficients", float64(len(feedback)), 1, true, iirMaxOrder+1, true)}
	}
	if len(feedforward) == 0 || len(feedforward) > iirMaxOrder+1 {
		return nil, &Error{"NotSupportedError", outsideRange("number of feedforward coefficients", float64(len(feedforward)), 1, true, iirMaxOrder+1, true)}
	}
	if feedback[0] == 0 {
		return nil, &Error{"InvalidStateError", "First feedback coefficient cannot be zero."}
	}
	nonZero := false
	for _, v := range feedforward {
		nonZero = nonZero || v != 0
	}
	if !nonZero {
		return nil, &Error{"InvalidStateError", "At least one feedforward coefficient must be non-zero."}
	}
	stable := iirStable(feedback)
	ff := append([]float64(nil), feedforward...)
	fb := append([]float64(nil), feedback...)
	if fb[0] != 1 {
		scale := float64(float32(fb[0]))
		for k := 1; k < len(fb); k++ {
			fb[k] /= scale
		}
		for k := range ff {
			ff[k] /= scale
		}
		fb[0] = 1
	}
	f := &iir{ff: ff, fb: fb, nyquist: 0.5 * float64(c.rate), unstable: !stable}
	f.resp = &iirKernel{ff: ff, fb: fb}
	f.tail = f.resp.tailTime(float64(c.rate), stable)
	f.kernels = []*iirKernel{{ff: ff, fb: fb}}
	return c.newNode(f, []int{1}, []int{1}), nil
}

// IIRUnstable reports whether the filter's feedback is unstable.
func (n *Node) IIRUnstable() bool { return n.impl.(*iir).unstable }

func (f *iir) tailTime() float64 { return f.tail }

func (f *iir) checkInputChannels(n *Node, i int) {
	c := n.inputs[0].channels()
	if c == n.outputs[0].bus.channels() && c == len(f.kernels) {
		return
	}
	n.outputs[0].setChannels(c)
	f.kernels = make([]*iirKernel, c)
	for i := range f.kernels {
		f.kernels[i] = &iirKernel{ff: f.ff, fb: f.fb}
	}
}

func (f *iir) process(n *Node, frames int) {
	out := n.outputs[0].bus
	in := n.inputs[0].bus()
	if !n.connectedInput(0) {
		in.zero()
	}
	for i, k := range f.kernels {
		k.process(in.ch[i].data[:frames], out.ch[i].mutable()[:frames])
	}
}

// IIRResponse is IIRFilterNode.getFrequencyResponse with arrays of one
// length.
func (n *Node) IIRResponse(freq, mag, phase []float32) {
	f := n.impl.(*iir)
	for k, hz := range freq {
		v := float32(float64(hz) / f.nyquist)
		if v < 0 || v > 1 {
			mag[k], phase[k] = float32(math.NaN()), float32(math.NaN())
			continue
		}
		omega := -math.Pi * float64(v)
		z := complex(fdCos(omega), fdSin(omega))
		r := cdiv(evalPoly(f.ff, z), evalPoly(f.fb, z))
		mag[k] = float32(cabs(r))
		phase[k] = float32(fdAtan2(imag(r), real(r)))
	}
}
