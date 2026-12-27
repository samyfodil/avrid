package audio

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// Biquad filter types, as BiquadFilterNode.type.
const (
	BiquadLowpass = iota
	BiquadHighpass
	BiquadBandpass
	BiquadLowshelf
	BiquadHighshelf
	BiquadPeaking
	BiquadNotch
	BiquadAllpass
)

const maxTailTime = 30.0

// biquadCoef is the platform Biquad's coefficients and state for one
// channel.
type biquadCoef struct {
	b0, b1, b2, a1, a2 [quantum]float64
	accurate           bool
	x1, x2, y1, y2     float64
}

func pow10(x float64) float64 {
	return float64(float32(fdExp(float64(float32(x * 2.30258509299404568402)))))
}

func (q *biquadCoef) set(i int, b0, b1, b2, a0, a1, a2 float64) {
	inv := 1 / a0
	q.b0[i], q.b1[i], q.b2[i] = b0*inv, b1*inv, b2*inv
	q.a1[i], q.a2[i] = a1*inv, a2*inv
}

func (q *biquadCoef) setParams(typ, i int, freq, Q, gain float64) {
	switch typ {
	case BiquadLowpass, BiquadHighpass:
		freq = clamp64(freq, 0, 1)
		if freq == 1 {
			if typ == BiquadLowpass {
				q.set(i, 1, 0, 0, 1, 0, 0)
			} else {
				q.set(i, 0, 0, 0, 1, 0, 0)
			}
			return
		}
		if !(freq > 0) {
			if typ == BiquadLowpass {
				q.set(i, 0, 0, 0, 1, 0, 0)
			} else {
				q.set(i, 1, 0, 0, 1, 0, 0)
			}
			return
		}
		res := pow10(Q / 20)
		theta := math.Pi * freq
		alpha := fdSin(theta) / (2 * res)
		cosw := fdCos(theta)
		beta := (1 - cosw) / 2
		b1 := 2 * beta
		if typ == BiquadHighpass {
			beta = (1 + cosw) / 2
			b1 = -2 * beta
		}
		q.set(i, beta, b1, beta, 1+alpha, -2*cosw, 1-alpha)
	case BiquadLowshelf, BiquadHighshelf:
		freq = clamp64(freq, 0, 1)
		a := pow10(gain / 40)
		if freq == 1 {
			if typ == BiquadLowshelf {
				q.set(i, float64(a*a), 0, 0, 1, 0, 0)
			} else {
				q.set(i, 1, 0, 0, 1, 0, 0)
			}
			return
		}
		if !(freq > 0) {
			if typ == BiquadLowshelf {
				q.set(i, 1, 0, 0, 1, 0, 0)
			} else {
				q.set(i, float64(a*a), 0, 0, 1, 0, 0)
			}
			return
		}
		w0 := math.Pi * freq
		const s = 1.0
		alpha := float64(float64(0.5*fdSin(w0)) * math.Sqrt(float64(float64(a+1/a)*(1/s-1))+2))
		k := fdCos(w0)
		k2 := float64(float64(2*math.Sqrt(a)) * alpha)
		ap, am := a+1, a-1
		if typ == BiquadLowshelf {
			q.set(i,
				a*(ap-float64(am*k)+k2),
				float64(2*a)*(am-float64(ap*k)),
				a*(ap-float64(am*k)-k2),
				ap+float64(am*k)+k2,
				-2*(am+float64(ap*k)),
				ap+float64(am*k)-k2)
		} else {
			q.set(i,
				a*(ap+float64(am*k)+k2),
				float64(-2*a)*(am+float64(ap*k)),
				a*(ap+float64(am*k)-k2),
				ap-float64(am*k)+k2,
				2*(am-float64(ap*k)),
				ap-float64(am*k)-k2)
		}
	case BiquadPeaking:
		freq = clamp64(freq, 0, 1)
		Q = max(0, Q)
		a := pow10(gain / 40)
		switch {
		case !(freq > 0 && freq < 1):
			q.set(i, 1, 0, 0, 1, 0, 0)
		case !(Q > 0):
			q.set(i, float64(a*a), 0, 0, 1, 0, 0)
		default:
			w0 := math.Pi * freq
			alpha := fdSin(w0) / (2 * Q)
			k := fdCos(w0)
			q.set(i, 1+float64(alpha*a), -2*k, 1-float64(alpha*a), 1+alpha/a, -2*k, 1-alpha/a)
		}
	case BiquadNotch, BiquadAllpass:
		freq = clamp64(freq, 0, 1)
		Q = max(0, Q)
		switch {
		case !(freq > 0 && freq < 1):
			q.set(i, 1, 0, 0, 1, 0, 0)
		case !(Q > 0):
			if typ == BiquadNotch {
				q.set(i, 0, 0, 0, 1, 0, 0)
			} else {
				q.set(i, -1, 0, 0, 1, 0, 0)
			}
		default:
			w0 := math.Pi * freq
			alpha := fdSin(w0) / (2 * Q)
			k := fdCos(w0)
			if typ == BiquadNotch {
				q.set(i, 1, -2*k, 1, 1+alpha, -2*k, 1-alpha)
			} else {
				q.set(i, 1-alpha, -2*k, 1+alpha, 1+alpha, -2*k, 1-alpha)
			}
		}
	case BiquadBandpass:
		freq = max(0, freq)
		Q = max(0, Q)
		switch {
		case !(freq > 0 && freq < 1):
			q.set(i, 0, 0, 0, 1, 0, 0)
		case !(Q > 0):
			q.set(i, 1, 0, 0, 1, 0, 0)
		default:
			w0 := math.Pi * freq
			alpha := fdSin(w0) / (2 * Q)
			k := fdCos(w0)
			q.set(i, alpha, 0, -alpha, 1+alpha, -2*k, 1-alpha)
		}
	}
}

// flushFloat is DenormalDisabler::FlushDenormalFloatToZero.
func flushFloat(v float64) float64 {
	f := float32(v)
	if abs32(f) < math.SmallestNonzeroFloat32*(1<<23) {
		return 0
	}
	return float64(f)
}

// process is Biquad::Process, as Chrome's non-Mac build runs it.
func (q *biquadCoef) process(src, dst []float32) {
	x1, x2, y1, y2 := q.x1, q.x2, q.y1, q.y2
	for k, xf := range src {
		i := 0
		if q.accurate {
			i = k
		}
		x := float64(xf)
		y := float32(float64(float64(float64(q.b0[i]*x)+float64(q.b1[i]*x1))+float64(q.b2[i]*x2)) - float64(q.a1[i]*y1) - float64(q.a2[i]*y2))
		dst[k] = y
		x2, x1 = x1, x
		y2, y1 = y1, float64(y)
	}
	q.x1, q.x2, q.y1, q.y2 = flushFloat(x1), flushFloat(x2), flushFloat(y1), flushFloat(y2)
}

func (q *biquadCoef) reset() { q.x1, q.x2, q.y1, q.y2 = 0, 0, 0, 0 }

// response is Biquad::GetFrequencyResponse over frequencies normalized
// to Nyquist.
func (q *biquadCoef) response(freq, mag, phase []float32) {
	b0, b1, b2, a1, a2 := q.b0[0], q.b1[0], q.b2[0], q.a1[0], q.a2[0]
	for k, f := range freq {
		if f < 0 || f > 1 {
			mag[k], phase[k] = float32(math.NaN()), float32(math.NaN())
			continue
		}
		omega := -math.Pi * float64(f)
		z := complex(fdCos(omega), fdSin(omega))
		num := complex(b0, 0) + cmul(complex(b1, 0)+complex(float64(b2*real(z)), float64(b2*imag(z))), z)
		den := complex(1, 0) + cmul(complex(a1, 0)+complex(float64(a2*real(z)), float64(a2*imag(z))), z)
		r := cdiv(num, den)
		mag[k] = float32(cabs(r))
		phase[k] = float32(fdAtan2(imag(r), real(r)))
	}
}

func repeatedRootResponse(n, c1, c2, r, logEps float64) float64 {
	return float64((n-2)*fdLog(r)) + fdLog(math.Abs(float64(float64(float64(c1*(n+1))*r)*r)+c2)) - logEps
}

func rootFinder(low, high, logEps, c1, c2, r float64) float64 {
	side := 0
	root := 0.0
	fLow := repeatedRootResponse(low, c1, c2, r, logEps)
	fHigh := repeatedRootResponse(high, c1, c2, r, logEps)
	for range 10 {
		root = (float64(fLow*high) - float64(fHigh*low)) / (fLow - fHigh)
		if math.Abs(high-low) < 0.5*math.Abs(high+low) {
			break
		}
		fr := repeatedRootResponse(root, c1, c2, r, logEps)
		if fr*fHigh > 0 {
			high, fHigh, side = root, fr, -1
		} else if fLow*fr > 0 {
			low, fLow = root, fr
			if side == 1 {
				fHigh /= 2
			}
			side = 1
		} else {
			break
		}
	}
	return root
}

// tailFrame is Biquad::TailFrame.
func (q *biquadCoef) tailFrame(i int, maxFrame float64) float64 {
	const maxAmp = 1 / 32768.0
	a1, a2, b0, b1, b2 := q.a1[i], q.a2[i], q.b0[i], q.b1[i], q.b2[i]
	discrim := float64(a1*a1) - float64(4*a2)
	switch {
	case discrim > 0:
		rp := (-a1 + math.Sqrt(discrim)) / 2
		rm := (-a1 - math.Sqrt(discrim)) / 2
		r1 := rm
		if math.Abs(rp) >= math.Abs(rm) {
			r1 = rp
		}
		r2 := a2 / r1
		c1 := (float64(float64(b0*r1)*r1) + float64(b1*r1) + b2) / (r2 - r1)
		c2 := (float64(float64(b0*r2)*r2) + float64(b1*r2) + b2) / (r2 - r1)
		return clamp64(1+fdLog(maxAmp/(math.Abs(c1)+math.Abs(c2)))/fdLog(math.Abs(r1)), 0, math.MaxFloat64)
	case discrim < 0:
		x := -a1 / 2
		y := math.Sqrt(-discrim) / 2
		r1, r2 := complex(x, y), complex(x, -y)
		r := hypot(x, y)
		if r == 1 {
			return maxFrame
		}
		poly := func(z complex128) complex128 {
			bz := complex(float64(b0*real(z)), float64(b0*imag(z)))
			return cmul(bz, z) + complex(float64(b1*real(z)), float64(b1*imag(z))) + complex(b2, 0)
		}
		c1 := cabs(cdiv(poly(r1), r2-r1))
		c2 := cabs(cdiv(poly(r2), r2-r1))
		if c1 == 0 && c2 == 0 {
			return 0
		}
		return 1 + fdLog(maxAmp/(c1+c2))/fdLog(r)
	}
	r := -a1 / 2
	switch {
	case r == 0:
		return 2
	case math.Abs(r) >= 1:
		return math.Inf(1)
	}
	c1 := (float64(float64(b0*r)*r) + float64(b1*r) + b2) / float64(r*r)
	c2 := float64(b1*r) + 2*b2
	if c1 == 0 && c2 == 0 {
		return 0
	}
	low := clamp64(-(1+fdLog(r))/fdLog(r), 1, maxFrame-1)
	return rootFinder(low, maxFrame, fdLog(maxAmp), c1, c2, r)
}

// biquad is BiquadFilterHandler with its BiquadProcessor.
type biquad struct {
	base
	typ                     int
	freq, q, gain, detune   *Param
	kernels                 []*biquadCoef
	dirty, accurate, aRate  bool
	justReset               bool
	prev                    [4]float32
	tail                    float64
	vf, vq, vg, vd, scratch []float32
}

// NewBiquad is a BiquadFilterNode: its frequency, Q, gain and detune.
func (c *Context) NewBiquad() (*Node, [4]*Param) {
	nyq := c.rate / 2
	b := &biquad{
		freq:      c.newParam("BiquadFilter.frequency", 350, 0, nyq, true, false),
		q:         c.newParam("BiquadFilter.Q", 1, -maxFloat, maxFloat, true, false),
		gain:      c.newParam("BiquadFilter.gain", 0, -maxFloat, float32(40*math.Log10(maxFloat)), true, false),
		detune:    c.newParam("BiquadFilter.detune", 0, -1200*kern.Log2f(maxFloat), 1200*kern.Log2f(maxFloat), true, false),
		kernels:   []*biquadCoef{{}},
		justReset: true,
		tail:      math.Inf(1),
		vf:        make([]float32, quantum),
		vq:        make([]float32, quantum),
		vg:        make([]float32, quantum),
		vd:        make([]float32, quantum),
		scratch:   make([]float32, quantum),
	}
	for _, k := range b.kernels {
		k.set(0, 1, 0, 0, 1, 0, 0)
	}
	return c.newNode(b, []int{1}, []int{1}), [4]*Param{b.freq, b.q, b.gain, b.detune}
}

func (n *Node) biquad() *biquad { return n.impl.(*biquad) }

// BiquadType is type.
func (n *Node) BiquadType() int { return n.biquad().typ }

// SetBiquadType sets type, resetting the filters' state on a change.
func (n *Node) SetBiquadType(t int) {
	b := n.biquad()
	if t == b.typ {
		return
	}
	b.typ = t
	for _, k := range b.kernels {
		k.reset()
	}
	b.justReset = true
}

func (b *biquad) tailTime() float64    { return b.tail }
func (b *biquad) latencyTime() float64 { return 0 }

func (b *biquad) checkInputChannels(n *Node, i int) {
	c := n.inputs[0].channels()
	if c == len(b.kernels) {
		return
	}
	n.outputs[0].setChannels(c)
	b.kernels = make([]*biquadCoef, c)
	for i := range b.kernels {
		k := &biquadCoef{}
		k.set(0, 1, 0, 0, 1, 0, 0)
		b.kernels[i] = k
	}
	b.justReset = true
}

func (b *biquad) params() [4]*Param { return [4]*Param{b.freq, b.q, b.gain, b.detune} }

// checkDirty is CheckForDirtyCoefficients.
func (b *biquad) checkDirty() {
	b.dirty, b.accurate = false, false
	ps := b.params()
	for _, p := range ps {
		if p.hasSampleAccurateValues() {
			b.dirty, b.accurate = true, true
			b.aRate = ps[0].audioRate || ps[1].audioRate || ps[2].audioRate || ps[3].audioRate
			return
		}
	}
	if b.justReset {
		nan := float32(math.NaN())
		b.prev = [4]float32{nan, nan, nan, nan}
		b.dirty, b.justReset = true, false
		return
	}
	var v [4]float32
	for i, p := range ps {
		v[i] = p.finalValue()
	}
	if v != b.prev {
		b.dirty = true
		b.prev = v
	}
}

func constantValues(v []float32) bool {
	for _, x := range v {
		if x != v[0] {
			return false
		}
	}
	return true
}

func normalizeFrequency(f float32, nyquist float64, detune float32) float64 {
	nf := float64(f) / nyquist
	if detune != 0 {
		return nf * float64(kern.Exp2f(detune/1200))
	}
	return nf
}

func (b *biquad) updateCoefficients(k *biquadCoef, n int, rate float64) {
	k.accurate = n > 1
	nyq := 0.5 * rate
	for i := range n {
		k.setParams(b.typ, i, normalizeFrequency(b.vf[i], nyq, b.vd[i]), float64(b.vq[i]), float64(b.vg[i]))
	}
	tail := k.tailFrame(n-1, maxTailTime*rate) / rate
	b.tail = clamp64(tail, 0, maxTailTime)
}

func (b *biquad) process(n *Node, frames int) {
	out := n.outputs[0].bus
	if len(b.kernels) != out.channels() {
		out.zero()
		return
	}
	in := n.inputs[0].bus()
	if !n.connectedInput(0) {
		in.zero()
	}
	b.checkDirty()
	rate := float64(n.ctx.rate)
	for i, k := range b.kernels {
		if b.dirty {
			if b.accurate && b.aRate {
				b.freq.sampleAccurateValues(b.vf[:frames])
				b.q.sampleAccurateValues(b.vq[:frames])
				b.gain.sampleAccurateValues(b.vg[:frames])
				b.detune.sampleAccurateValues(b.vd[:frames])
				cnt := frames
				if constantValues(b.vf[:frames]) && constantValues(b.vq[:frames]) && constantValues(b.vg[:frames]) && constantValues(b.vd[:frames]) {
					cnt = 1
				}
				b.updateCoefficients(k, cnt, rate)
			} else {
				b.vf[0] = b.freq.finalValue()
				b.vq[0] = b.q.finalValue()
				b.vg[0] = b.gain.finalValue()
				b.vd[0] = b.detune.finalValue()
				b.updateCoefficients(k, 1, rate)
			}
		}
		k.process(in.ch[i].data[:frames], out.ch[i].mutable()[:frames])
	}
}

func (b *biquad) processOnlyParams(n *Node, frames int) {
	for _, p := range b.params() {
		p.sampleAccurateValues(b.scratch[:frames])
	}
}

// FrequencyResponse is getFrequencyResponse, with arrays of one length.
func (n *Node) FrequencyResponse(freq, mag, phase []float32) {
	b := n.biquad()
	k := &biquadCoef{}
	nyq := 0.5 * float64(n.ctx.rate)
	k.setParams(b.typ, 0, normalizeFrequency(b.freq.value, nyq, b.detune.value), float64(b.q.value), float64(b.gain.value))
	f := make([]float32, len(freq))
	for i, v := range freq {
		f[i] = float32(float64(v) / nyq)
	}
	k.response(f, mag, phase)
}
