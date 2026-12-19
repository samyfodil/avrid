package audio

import "math"

// Oversample values, as WaveShaperNode.oversample.
const (
	OversampleNone = iota
	Oversample2x
	Oversample4x
)

type shaperKernel struct {
	tmp, tmp2   []float32
	up, up2     *upSampler
	down, down2 *downSampler
}

func (k *shaperKernel) init() {
	if k.tmp != nil {
		return
	}
	k.tmp = make([]float32, 2*quantum)
	k.tmp2 = make([]float32, 4*quantum)
	k.up = newUpSampler(quantum)
	k.down = newDownSampler(2 * quantum)
	k.up2 = newUpSampler(2 * quantum)
	k.down2 = newDownSampler(4 * quantum)
}

// shaper is WaveShaperHandler.
type shaper struct {
	base
	curve              []float32
	oversample         int
	kernels            []*shaperKernel
	tail, lat          float64
	rate               float32
	vi, idx, v1, v2, f []float32
}

// NewWaveShaper is a WaveShaperNode.
func (c *Context) NewWaveShaper() *Node {
	s := &shaper{
		rate:    c.rate,
		kernels: []*shaperKernel{{}},
		vi:      make([]float32, 4*quantum),
		idx:     make([]float32, 4*quantum),
		v1:      make([]float32, 4*quantum),
		v2:      make([]float32, 4*quantum),
		f:       make([]float32, 4*quantum),
	}
	return c.newNode(s, []int{1}, []int{1})
}

func (n *Node) shaper() *shaper { return n.impl.(*shaper) }

func shaperCurveValue(in float32, curve []float32) float64 {
	n := len(curve)
	vi := float64(0.5 * float64(in+1) * float64(n-1))
	switch {
	case vi < 0:
		return float64(curve[0])
	case vi >= float64(n-1):
		return float64(curve[n-1])
	}
	i1 := int(uint32(vi))
	f := vi - float64(i1)
	return float64((1-f)*float64(curve[i1])) + float64(f*float64(curve[i1+1]))
}

// SetCurve sets curve; nil or empty clears it.
func (n *Node) SetCurve(c []float32) {
	s := n.shaper()
	if len(c) == 0 {
		s.curve, s.tail = nil, 0
		return
	}
	s.curve = append([]float32(nil), c...)
	s.tail = 0
	if shaperCurveValue(0, s.curve) != 0 {
		s.tail = math.Inf(1)
	}
}

// Curve is curve.
func (n *Node) Curve() []float32 { return n.shaper().curve }

// Oversample is oversample.
func (n *Node) Oversample() int { return n.shaper().oversample }

// SetOversample sets oversample.
func (n *Node) SetOversample(o int) {
	s := n.shaper()
	s.oversample = o
	for _, k := range s.kernels {
		switch o {
		case OversampleNone:
			if k.tmp != nil {
				k.up.reset()
				k.down.reset()
				k.up2.reset()
				k.down2.reset()
			}
		case Oversample2x:
			k.init()
			k.up2.reset()
			k.down2.reset()
		case Oversample4x:
			k.init()
		}
	}
	s.updateLatency()
}

func (s *shaper) updateLatency() {
	s.lat = 0
	if len(s.kernels) == 0 || s.kernels[0].tmp == nil {
		return
	}
	k := s.kernels[0]
	switch s.oversample {
	case Oversample2x:
		s.lat = float64(k.up.latency()+k.down.latency()) / float64(s.rate)
	case Oversample4x:
		l := k.up.latency() + k.down.latency() + (k.up2.latency()+k.down2.latency())/2
		s.lat = float64(l) / float64(s.rate)
	}
}

func (s *shaper) tailTime() float64    { return s.tail }
func (s *shaper) latencyTime() float64 { return s.lat }

func (s *shaper) checkInputChannels(n *Node, i int) {
	c := n.inputs[0].channels()
	if c == n.outputs[0].bus.channels() && c == len(s.kernels) {
		return
	}
	n.outputs[0].setChannels(c)
	s.kernels = make([]*shaperKernel, c)
	for i := range s.kernels {
		s.kernels[i] = &shaperKernel{}
		if s.oversample != OversampleNone {
			s.kernels[i].init()
		}
	}
}

func (s *shaper) process(n *Node, frames int) {
	out := n.outputs[0].bus
	in := n.inputs[0].bus()
	if !n.connectedInput(0) {
		in.zero()
	}
	for i, k := range s.kernels {
		src, dst := in.ch[i].data[:frames], out.ch[i].mutable()[:frames]
		if len(s.curve) == 0 {
			copy(dst, src)
			continue
		}
		switch s.oversample {
		case OversampleNone:
			s.curveValues(dst, src)
		case Oversample2x:
			t := k.tmp[:2*frames]
			k.up.process(src, t)
			s.curveValues(t, t)
			k.down.process(t, dst)
		case Oversample4x:
			t, t2 := k.tmp[:2*frames], k.tmp2[:4*frames]
			k.up.process(src, t)
			k.up2.process(t, t2)
			s.curveValues(t2, t2)
			k.down2.process(t2, t)
			k.down.process(t, dst)
		}
	}
}

// curveValues is WaveShaperCurveValues on x86.
func (s *shaper) curveValues(dst, src []float32) {
	frames := len(src)
	curve := s.curve
	maxIdx := len(curve) - 1
	vi, idx, v1, v2, f := s.vi[:frames], s.idx[:frames], s.v1[:frames], s.v2[:frames], s.f[:frames]
	vsadd(src, 1, vi)
	vsmul(vi, float32(0.5*float64(maxIdx)), vi)
	vclip(vi, 0, 0, float32(maxIdx), vi)
	clampIdx := func(i int32) int { return int(min(max(i, 0), int32(maxIdx))) }
	k := 0
	for ; k < frames/4*4; k++ {
		i1 := cvtt(vi[k])
		idx[k] = float32(i1)
		v1[k] = curve[clampIdx(i1)]
		v2[k] = curve[clampIdx(i1+1)]
	}
	for ; k < frames; k++ {
		i1 := min(int(uint32(vi[k])), maxIdx)
		i2 := min(i1+1, maxIdx)
		idx[k] = float32(i1)
		v1[k], v2[k] = curve[i1], curve[i2]
	}
	vsub(vi, idx, f)
	vsub(v2, v1, v2)
	vmul(f, v2, v2)
	vadd(v2, v1, dst)
}

// cvtt is cvttps2dq: truncation, with 0x80000000 for NaN and out of
// range.
func cvtt(v float32) int32 {
	if v != v || v >= 2147483648 || v < -2147483648 {
		return math.MinInt32
	}
	return int32(v)
}
