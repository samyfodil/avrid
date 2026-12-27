package audio

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

// Oscillator types, as OscillatorNode.type.
const (
	OscSine = iota
	OscSquare
	OscSawtooth
	OscTriangle
	OscCustom
)

const (
	interpolate2Point = 0.3
	interpolate3Point = 0.16
)

// oscillator is OscillatorHandler.
type oscillator struct {
	base
	schedule
	typ        int
	wave       *PeriodicWave
	freq       *Param
	detune     *Param
	index      float64
	increments []float32
	detunes    []float32
}

// NewOscillator is an OscillatorNode of typ, its frequency and detune.
func (c *Context) NewOscillator(typ int) (*Node, *Param, *Param) {
	nyq := c.rate / 2
	o := &oscillator{
		schedule:   schedule{end: unknownTime},
		freq:       c.newParam("Oscillator.frequency", 440, -nyq, nyq, true, false),
		detune:     c.newParam("Oscillator.detune", 0, -1200*kern.Log2f(math.MaxFloat32), 1200*kern.Log2f(math.MaxFloat32), true, false),
		increments: make([]float32, quantum),
		detunes:    make([]float32, quantum),
	}
	n := c.newNode(o, nil, []int{1})
	o.SetType(c, typ)
	return n, o.freq, o.detune
}

// Oscillator is n's oscillator settings.
func (n *Node) oscillator() *oscillator { return n.impl.(*oscillator) }

// OscType is type.
func (n *Node) OscType() int { return n.oscillator().typ }

// SetOscType sets type to one of the basic waves.
func (n *Node) SetOscType(typ int) { n.oscillator().SetType(n.ctx, typ) }

// SetPeriodicWave is setPeriodicWave.
func (n *Node) SetPeriodicWave(w *PeriodicWave) {
	o := n.oscillator()
	o.wave, o.typ = w, OscCustom
}

func (o *oscillator) SetType(c *Context, typ int) {
	o.wave = c.basicWave(typ)
	o.typ = typ
}

func (o *oscillator) propagatesSilence(*Node) bool {
	return !o.playingOrScheduled() || o.state == stateFinished || o.wave == nil
}

func detuneMultiplier(d float32) float32 { return kern.Exp2f(d / 1200) }

func clampFrequency(f []float32, nyquist float32) {
	for i, v := range f {
		if v != v {
			f[i] = nyquist
		} else {
			f[i] = clampTo(v, -nyquist, nyquist)
		}
	}
}

// doInterpolation is DoInterpolation: 2-, 3- or 5-point interpolation by
// how far the index moves per frame.
func doInterpolation(idx float64, incr float32, mask uint32, factor float32, lower, higher []float32) float32 {
	var lo, hi float64
	r0 := uint32(idx)
	switch {
	case incr >= interpolate2Point:
		r2 := (r0 + 1) & mask
		r0 &= mask
		f := float64(float32(idx) - float32(r0))
		hi = float64((1-f)*float64(higher[r0])) + float64(f*float64(higher[r2]))
		lo = float64((1-f)*float64(lower[r0])) + float64(f*float64(lower[r2]))
	case incr >= interpolate3Point:
		t := idx - float64(r0)
		a := [3]float64{float64(0.5*t) * (t - 1), 1 - float64(t*t), float64(0.5*t) * (t + 1)}
		for k := range 3 {
			i := (r0 + uint32(k) - 1) & mask
			lo += float64(a[k] * float64(lower[i]))
			hi += float64(a[k] * float64(higher[i]))
		}
	default:
		t := idx - float64(r0)
		t2 := float64(t * t)
		a := [5]float64{
			float64(float64(t*(t2-1))*(t-2)) / 24,
			float64(float64(-t*(t-1))*(t2-4)) / 6,
			float64((t2-1)*(t2-4)) / 4,
			float64(float64(-t*(t+1))*(t2-4)) / 6,
			float64(float64(t*(t2-1))*(t+2)) / 24,
		}
		for k := range 5 {
			i := (r0 + uint32(k) - 2) & mask
			lo += float64(a[k] * float64(lower[i]))
			hi += float64(a[k] * float64(higher[i]))
		}
	}
	return float32(float64(float64(1-factor)*hi) + float64(float64(factor)*lo))
}

func wrapIndex(v float64, size int) float64 {
	return v - float64(math.Floor(v*(1/float64(size)))*float64(size))
}

// sampleRateAccurate is CalculateSampleAccuratePhaseIncrements.
func (o *oscillator) phaseIncrements(n *Node, frames int) bool {
	inc := o.increments[:frames]
	accurate, freqChanges := false, false
	scale := o.wave.rateScale
	if o.freq.hasSampleAccurateValues() && o.freq.audioRate {
		accurate, freqChanges = true, true
		o.freq.sampleAccurateValues(inc)
	} else {
		scale = float32(scale * o.freq.finalValue())
	}
	if o.detune.hasSampleAccurateValues() && o.detune.audioRate {
		accurate = true
		d := inc
		if freqChanges {
			d = o.detunes[:frames]
		}
		o.detune.sampleAccurateValues(d)
		vsmul(d, float32(1.0/1200), d)
		for i, v := range d {
			d[i] = kern.Exp2f(v)
		}
		if freqChanges {
			vmul(d, inc, inc)
		}
	} else {
		scale = float32(scale * detuneMultiplier(o.detune.finalValue()))
	}
	if accurate {
		clampFrequency(inc, n.ctx.rate/2)
		vsmul(inc, scale, inc)
	}
	return accurate
}

func (o *oscillator) process(n *Node, frames int) {
	out := n.outputs[0].bus
	if o.wave == nil {
		out.zero()
		return
	}
	offset, nonSilent, startOffset := o.schedule.update(n, frames, out)
	if nonSilent == 0 {
		out.zero()
		return
	}
	dest := out.ch[0].mutable()
	idx := o.index
	rateScale := o.wave.rateScale
	accurate := o.phaseIncrements(n, frames)
	var freq float32
	if !accurate {
		freq = o.freq.finalValue()
		freq = float32(freq * detuneMultiplier(o.detune.finalValue()))
		f := []float32{freq}
		clampFrequency(f, n.ctx.rate/2)
		freq = f[0]
	}
	dest = dest[offset:]
	cnt := nonSilent
	if startOffset > 0 {
		dest = dest[1:]
		cnt--
		idx += float64(float64(float64(1-startOffset)*float64(freq)) * float64(rateScale))
	} else if startOffset < 0 {
		idx = float64(float64(-startOffset)*float64(freq)) * float64(rateScale)
	}
	if accurate {
		idx = o.processARate(cnt, dest, idx, o.increments)
	} else {
		idx = o.processKRate(n, cnt, dest, idx)
	}
	o.index = idx
	out.clearSilent()
}

// processKRate is ProcessKRate: with one frequency for the quantum.
func (o *oscillator) processKRate(n *Node, cnt int, dest []float32, idx float64) float64 {
	w := o.wave
	size := w.size()
	mask := uint32(size - 1)
	freq := o.freq.finalValue()
	freq = float32(freq * detuneMultiplier(o.detune.finalValue()))
	f := []float32{freq}
	clampFrequency(f, n.ctx.rate/2)
	freq = f[0]
	lower, higher, factor := w.waveData(freq)
	incr := float32(freq * w.rateScale)
	if incr >= interpolate2Point {
		k, v := o.kRateVector(cnt, dest, idx, incr, lower, higher, factor)
		if k < cnt {
			kRateScalar(k, cnt, dest, v, incr, size, lower, higher, factor)
		}
		idx += float64(float32(float32(cnt) * incr))
		return wrapIndex(idx, size)
	}
	for k := range cnt {
		dest[k] = doInterpolation(idx, abs32(incr), mask, factor, lower, higher)
		idx += float64(incr)
		idx = wrapIndex(idx, size)
	}
	return idx
}

// kRateVector is the SSE2 ProcessKRateVector: four frames at a time with
// the index in floats.
func (o *oscillator) kRateVector(cnt int, dest []float32, idx float64, incr float32, lower, higher []float32, factor float32) (int, float64) {
	size := o.wave.size()
	mask := int32(size - 1)
	wsize := float32(size)
	inv := float32(1) / wsize
	wrap := func(x v4) v4 {
		for l, v := range x {
			r := float32(v * inv)
			f := int32(r)
			if r < float32(f) {
				f--
			}
			x[l] = v - float32(float32(f)*wsize)
		}
		return x
	}
	v := v4{
		float32(idx), float32(idx + float64(incr)),
		float32(idx + float64(float32(2*incr))), float32(idx + float64(float32(3*incr))),
	}
	v = wrap(v)
	step := float32(4 * incr)
	k := 0
	for ; k+4 <= cnt; k += 4 {
		for l := range 4 {
			r0 := int32(v[l]) & mask
			r1 := (r0 + 1) & mask
			f := v[l] - float32(r0)
			s1l, s2l := lower[r0], lower[r1]
			s1h, s2h := higher[r0], higher[r1]
			sh := s1h + float32(f*(s2h-s1h))
			sl := s1l + float32(f*(s2l-s1l))
			dest[k+l] = sh + float32(factor*(sl-sh))
		}
		for l := range v {
			v[l] += step
		}
		v = wrap(v)
	}
	idx += float64(float32(float32(k) * incr))
	return k, wrapIndex(idx, size)
}

func kRateScalar(start, cnt int, dest []float32, idx float64, incr float32, size int, lower, higher []float32, factor float32) float64 {
	mask := uint32(size - 1)
	for k := start; k < cnt; k++ {
		r0 := uint32(idx) & mask
		r1 := (r0 + 1) & mask
		f := float32(idx) - float32(r0)
		sh := higher[r0] + float32(f*(higher[r1]-higher[r0]))
		sl := lower[r0] + float32(f*(lower[r1]-lower[r0]))
		dest[k] = sh + float32(factor*(sl-sh))
		idx += float64(incr)
		idx = wrapIndex(idx, size)
	}
	return idx
}

// processARate is ProcessARate: a frequency per frame.
func (o *oscillator) processARate(cnt int, dest []float32, idx float64, inc []float32) float64 {
	w := o.wave
	size := w.size()
	mask := uint32(size - 1)
	invRate := 1 / w.rateScale
	k := 0
	for ; k+4 <= cnt; k += 4 {
		big := true
		var freq [4]float32
		for m := range 4 {
			big = big && abs32(inc[k+m]) >= interpolate2Point
			freq[m] = float32(invRate * inc[k+m])
		}
		lower, higher, factor := w.waveData4(freq)
		if big {
			idx = aRateKernel(dest[k:k+4], idx, inc[k:k+4], size, lower, higher, factor)
			continue
		}
		for m := range 4 {
			dest[k+m] = doInterpolation(idx, abs32(inc[k+m]), mask, factor[m], lower[m], higher[m])
			idx += float64(inc[k+m])
			idx = wrapIndex(idx, size)
		}
	}
	for ; k < cnt; k++ {
		incr := inc[k]
		lower, higher, factor := w.waveData(float32(invRate * incr))
		dest[k] = doInterpolation(idx, abs32(incr), mask, factor, lower, higher)
		idx += float64(incr)
		idx = wrapIndex(idx, size)
	}
	return idx
}

// aRateKernel is the SSE2 ProcessARateVectorKernel: four frames, the
// indices in doubles.
func aRateKernel(dest []float32, idx float64, inc []float32, size int, lower, higher [4][]float32, factor [4]float32) float64 {
	mask := int32(size - 1)
	inv := 1 / float64(size)
	var sum [4]float64
	sum[0] = float64(inc[0])
	for m := 1; m < 4; m++ {
		sum[m] = sum[m-1] + float64(inc[m])
	}
	vi := [4]float64{idx, idx + sum[0], idx + sum[1], idx + sum[2]}
	for m, v := range vi {
		r := float64(v * inv)
		f := int32(r)
		if r < float64(f) {
			f--
		}
		vi[m] = v - float64(float64(f)*float64(size))
	}
	for m := range 4 {
		r0 := int32(vi[m])
		r1 := (r0 + 1) & mask
		r0 &= mask
		f := float32(vi[m]) - float32(r0)
		lo, hi := lower[m], higher[m]
		sh := hi[r0] + float32(f*(hi[r1]-hi[r0]))
		sl := lo[r0] + float32(f*(lo[r1]-lo[r0]))
		dest[m] = sh + float32(factor[m]*(sl-sh))
	}
	idx += sum[3]
	return wrapIndex(idx, size)
}
