package audio

import (
	"math"

	"github.com/samyfodil/avrid/kern"
)

const (
	meteringReleaseTC = float32(0.325)
	preDelay          = float32(0.006)
	satReleaseTime    = float32(0.0025)
	maxPreDelayFrames = 1024
	piOverTwoFloat    = float32(math.Pi / 2)
)

// The release curve's coefficients, folded in floats as Chrome's
// constexprs are.
var releaseBase = func() [5]float32 {
	z := [4]float32{0.09, 0.16, 0.42, 0.98}
	c := [5][4]float32{
		{0.9999999999999998, 1.8432219684323923e-16, -1.9373394351676423e-16, 8.824516011816245e-18},
		{-1.5788320352845888, 2.3305837032074286, -0.9141194204840429, 0.1623677525612032},
		{0.5334142869106424, -1.272736789213631, 0.9258856042207512, -0.18656310191776226},
		{0.08783463138207234, -0.1694162967925622, 0.08588057951595272, -0.00429891410546283},
		{-0.042416883008123074, 0.1115693827987602, -0.09764676325265872, 0.028494263462021576},
	}
	var out [5]float32
	for i, k := range c {
		s := float32(k[0] * z[0])
		for j := 1; j < 4; j++ {
			s += float32(k[j] * z[j])
		}
		out[i] = s
	}
	return out
}()

func decibelsToLinear(db float32) float32 { return kern.Powf(10, float32(0.05*db)) }

func linearToDecibels(v float32) float32 { return float32(20 * log10f(v)) }

func finiteOr(x, def float32) float32 {
	if math.IsInf(float64(x), 0) || x != x {
		return def
	}
	return x
}

// compressor is DynamicsCompressorHandler with the platform
// DynamicsCompressor.
type compressor struct {
	threshold, knee, ratio, attack, release *Param
	reduction                               float32
	scratch                                 []float32

	rate                                                     float32
	params                                                   [5]float32
	ratioV, slope, linThreshold, dbThreshold, dbKnee         float32
	kneeThreshold, dbKneeThreshold, dbYKneeThreshold, kneeV  float32
	meteringReleaseK                                         float32
	delay                                                    [2][maxPreDelayFrames]float32
	readIdx, writeIdx                                        int
	lastPreDelay                                             int
	detectorAverage, compressorGain, meteringGain, maxAttack float32
}

// NewCompressor is a DynamicsCompressorNode: its threshold, knee, ratio,
// attack and release.
func (c *Context) NewCompressor() (*Node, [5]*Param) {
	const u = -1
	k := &compressor{
		threshold: c.newParam("DynamicsCompressor.threshold", -24, -100, 0, false, true),
		knee:      c.newParam("DynamicsCompressor.knee", 30, 0, 40, false, true),
		ratio:     c.newParam("DynamicsCompressor.ratio", 12, 1, 20, false, true),
		attack:    c.newParam("DynamicsCompressor.attack", 0.003, 0, 1, false, true),
		release:   c.newParam("DynamicsCompressor.release", 0.25, 0, 1, false, true),
		scratch:   make([]float32, quantum),
		rate:      c.rate,
		ratioV:    u, slope: u, linThreshold: u, dbThreshold: u, dbKnee: u,
		kneeThreshold: u, dbKneeThreshold: u, dbYKneeThreshold: u, kneeV: u,
		lastPreDelay: 256,
	}
	k.reset()
	k.meteringReleaseK = float32(discreteTimeConstant(float64(meteringReleaseTC), float64(c.rate)))
	k.params = [5]float32{-24, 30, 12, 0.003, 0.25}
	n := c.newNode(k, []int{1}, []int{2})
	n.mode = ModeClampedMax
	return n, [5]*Param{k.threshold, k.knee, k.ratio, k.attack, k.release}
}

// Reduction is reduction: the gain the compressor last took off, in dB.
func (n *Node) Reduction() float32 { return n.impl.(*compressor).reduction }

func (k *compressor) reset() {
	k.detectorAverage = 0
	k.compressorGain = 1
	k.meteringGain = 1
	k.delay = [2][maxPreDelayFrames]float32{}
	k.readIdx = 0
	k.writeIdx = 256
	k.maxAttack = -1
}

func (k *compressor) tailTime() float64 { return 5 * float64(meteringReleaseTC) }

func (k *compressor) latencyTime() float64 { return float64(k.lastPreDelay) / float64(k.rate) }

func (k *compressor) propagatesSilence(n *Node) bool { return n.silenceDone() }

func (k *compressor) checkInputChannels(*Node, int) {}

func (k *compressor) processOnlyParams(n *Node, frames int) {
	for _, p := range []*Param{k.threshold, k.knee, k.ratio, k.attack, k.release} {
		p.sampleAccurateValues(k.scratch[:frames])
	}
}

func (k *compressor) process(n *Node, frames int) {
	k.params[0] = k.threshold.finalValue()
	k.params[1] = k.knee.finalValue()
	k.params[2] = k.ratio.finalValue()
	k.params[3] = k.attack.finalValue()
	k.params[4] = k.release.finalValue()
	k.run(n.inputs[0].bus(), n.outputs[0].bus, frames)
	k.reduction = k.meteringGain
}

func (k *compressor) kneeCurve(x, kk float32) float32 {
	if x < k.linThreshold {
		return x
	}
	e := float32(math.Exp(float64(-kk * (x - k.linThreshold))))
	return k.linThreshold + (1-e)/kk
}

func (k *compressor) saturate(x, kk float32) float32 {
	if x < k.kneeThreshold {
		return k.kneeCurve(x, kk)
	}
	dbx := linearToDecibels(x)
	dby := k.dbYKneeThreshold + float32(k.slope*(dbx-k.dbKneeThreshold))
	return decibelsToLinear(dby)
}

func (k *compressor) kAtSlope(desired float32) float32 {
	dbx := k.dbThreshold + k.dbKnee
	x := decibelsToLinear(dbx)
	x2, dbx2 := float32(1), float32(0)
	if !(x < k.linThreshold) {
		x2 = float32(float64(x) * 1.001)
		dbx2 = linearToDecibels(x2)
	}
	minK, maxK, kk, slope := float32(0.1), float32(10000), float32(5), float32(1)
	for range 15 {
		if !(x < k.linThreshold) {
			dby := linearToDecibels(k.kneeCurve(x, kk))
			dby2 := linearToDecibels(k.kneeCurve(x2, kk))
			slope = (dby2 - dby) / (dbx2 - dbx)
		}
		if slope < desired {
			maxK = kk
		} else {
			minK = kk
		}
		kk = float32(math.Sqrt(float64(float32(minK * maxK))))
	}
	return kk
}

func (k *compressor) updateCurve(dbThreshold, dbKnee, ratio float32) float32 {
	if dbThreshold != k.dbThreshold || dbKnee != k.dbKnee || ratio != k.ratioV {
		k.dbThreshold = dbThreshold
		k.linThreshold = decibelsToLinear(dbThreshold)
		k.dbKnee = dbKnee
		k.ratioV = ratio
		k.slope = 1 / ratio
		kk := k.kAtSlope(1 / ratio)
		k.dbKneeThreshold = dbThreshold + dbKnee
		k.kneeThreshold = decibelsToLinear(k.dbKneeThreshold)
		k.dbYKneeThreshold = linearToDecibels(k.kneeCurve(k.kneeThreshold, kk))
		k.kneeV = kk
	}
	return k.kneeV
}

func (k *compressor) setPreDelay(t float32) {
	frames := int(uint32(t * k.rate))
	frames = min(frames, maxPreDelayFrames-1)
	if k.lastPreDelay != frames {
		k.lastPreDelay = frames
		k.delay = [2][maxPreDelayFrames]float32{}
		k.readIdx = 0
		k.writeIdx = frames
	}
}

// run is DynamicsCompressor::Process.
func (k *compressor) run(src, dst *bus, frames int) {
	in := [2][]float32{src.ch[0].data, src.ch[0].data}
	if src.channels() > 1 {
		in[1] = src.ch[1].data
	}
	out := [2][]float32{dst.ch[0].mutable(), dst.ch[1].mutable()}
	dbThreshold, dbKnee, ratio := k.params[0], k.params[1], k.params[2]
	attackTime, releaseTime := k.params[3], k.params[4]
	rate := k.rate
	kk := k.updateCurve(dbThreshold, dbKnee, ratio)
	postGain := float32(fdPow(float64(1/k.saturate(1, kk)), float64(float32(0.6))))
	attackFrames := max(float32(0.001), attackTime) * rate
	releaseFrames := rate * releaseTime
	satReleaseFrames := satReleaseTime * rate
	var rc [5]float32
	for i, b := range releaseBase {
		rc[i] = releaseFrames * b
	}
	k.setPreDelay(preDelay)
	idx := 0
	for range frames / 32 {
		k.detectorAverage = finiteOr(k.detectorAverage, 1)
		desired := k.detectorAverage
		scaled := float32(fdAsin(float64(desired))) / piOverTwoFloat
		releasing := scaled > k.compressorGain
		var diff float32
		if scaled == 0 {
			diff = 1
			if releasing {
				diff = -1
			}
		} else {
			diff = linearToDecibels(k.compressorGain / scaled)
		}
		var envRate float32
		if releasing {
			k.maxAttack = -1
			x := finiteOr(diff, -1)
			x = clampTo(x, -12, 0)
			x = 0.25 * (x + 12)
			x2 := x * x
			x3 := x2 * x
			x4 := x2 * x2
			calc := rc[0] + float32(rc[1]*x) + float32(rc[2]*x2) + float32(rc[3]*x3) + float32(rc[4]*x4)
			envRate = decibelsToLinear(5 / calc)
		} else {
			diff = finiteOr(diff, 1)
			if k.maxAttack == -1 || k.maxAttack < diff {
				k.maxAttack = diff
			}
			eff := max(float32(0.5), k.maxAttack)
			x := 0.25 / eff
			envRate = 1 - float32(fdPow(float64(x), float64(1/attackFrames)))
		}
		ri, wi := k.readIdx, k.writeIdx
		avg, gain := k.detectorAverage, k.compressorGain
		for range 32 {
			var input float32
			for j := range 2 {
				v := in[j][idx]
				k.delay[j][wi] = v
				a := v
				if !(v > 0) {
					a = -v
				}
				if input < a {
					input = a
				}
			}
			absIn := input
			if !(input > 0) {
				absIn = -input
			}
			shaped := k.saturate(absIn, kk)
			att := float32(1)
			if !(absIn <= 0.0001) {
				att = shaped / absIn
			}
			dbAtt := max(float32(2), -linearToDecibels(att))
			satRate := decibelsToLinear(dbAtt/satReleaseFrames) - 1
			r := float32(1)
			if att > avg {
				r = satRate
			}
			avg += float32((att - avg) * r)
			avg = min(1, avg)
			avg = finiteOr(avg, 1)
			if envRate < 1 {
				gain += float32((scaled - gain) * envRate)
			} else {
				gain *= envRate
				gain = min(1, gain)
			}
			warp := float32(math.Sin(float64(piOverTwoFloat * gain)))
			total := postGain * warp
			dbReal := linearToDecibels(warp)
			if dbReal < k.meteringGain {
				k.meteringGain = dbReal
			} else {
				k.meteringGain += float32((dbReal - k.meteringGain) * k.meteringReleaseK)
			}
			for j := range 2 {
				out[j][idx] = float32(k.delay[j][ri] * total)
			}
			idx++
			ri = (ri + 1) & (maxPreDelayFrames - 1)
			wi = (wi + 1) & (maxPreDelayFrames - 1)
		}
		k.readIdx, k.writeIdx = ri, wi
		k.detectorAverage = float32(flushFloat(float64(avg)))
		k.compressorGain = float32(flushFloat(float64(gain)))
	}
}
