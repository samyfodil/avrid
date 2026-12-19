package audio

import "math"

const maxFloat = math.MaxFloat32

// gain is GainHandler.
type gain struct {
	base
	gain   *Param
	values []float32
}

// NewGain is a GainNode and its gain.
func (c *Context) NewGain() (*Node, *Param) {
	g := &gain{gain: c.newParam("Gain.gain", 1, -maxFloat, maxFloat, true, false), values: make([]float32, quantum)}
	return c.newNode(g, []int{1}, []int{1}), g.gain
}

func (g *gain) process(n *Node, frames int) {
	out := n.outputs[0].bus
	if !n.connectedInput(0) {
		out.zero()
		return
	}
	in := n.inputs[0].bus()
	if g.gain.hasSampleAccurateValues() && g.gain.audioRate {
		v := g.values[:frames]
		g.gain.sampleAccurateValues(v)
		copyWithGains(out, in, v)
		return
	}
	var k float32
	if g.gain.hasSampleAccurateValues() {
		k = g.gain.finalValue()
	} else {
		k = g.gain.audioValue()
	}
	if k == 0 {
		out.zero()
		return
	}
	copyWithGain(out, in, k)
}

func (g *gain) processOnlyParams(n *Node, frames int) {
	g.gain.sampleAccurateValues(g.values[:frames])
}

func (g *gain) checkInputChannels(n *Node, i int) {
	n.outputs[0].setChannels(n.inputs[0].channels())
}

// copyWithGain is AudioBus::CopyWithGainFrom.
func copyWithGain(dst, src *bus, k float32) {
	if src.isSilent() {
		dst.zero()
		return
	}
	for i, c := range dst.ch {
		s := src.ch[i].data
		d := c.mutable()
		switch k {
		case 1:
			copy(d, s)
		case 0:
			clear(d)
		default:
			vsmul(s, k, d)
		}
	}
}

// copyWithGains is AudioBus::CopyWithSampleAccurateGainValuesFrom.
func copyWithGains(dst, src *bus, gains []float32) {
	if src.length() == len(gains) && src.isSilent() {
		dst.zero()
		return
	}
	s := src.ch[0].data
	for i, c := range dst.ch {
		if src.channels() == dst.channels() {
			s = src.ch[i].data
		}
		vmul(s[:len(gains)], gains, c.mutable()[:len(gains)])
	}
}

// constant is ConstantSourceHandler.
type constant struct {
	base
	schedule
	offset *Param
	values []float32
}

// NewConstantSource is a ConstantSourceNode and its offset.
func (c *Context) NewConstantSource() (*Node, *Param) {
	k := &constant{
		schedule: schedule{end: unknownTime},
		offset:   c.newParam("ConstantSource.offset", 1, -maxFloat, maxFloat, true, false),
		values:   make([]float32, quantum),
	}
	return c.newNode(k, nil, []int{1}), k.offset
}

func (k *constant) propagatesSilence(*Node) bool {
	return !k.playingOrScheduled() || k.state == stateFinished
}

func (k *constant) process(n *Node, frames int) {
	out := n.outputs[0].bus
	offset, nonSilent, _ := k.schedule.update(n, frames, out)
	if nonSilent == 0 {
		out.zero()
		return
	}
	accurate := k.offset.hasSampleAccurateValues()
	if accurate && k.offset.audioRate {
		v := k.values[:frames]
		k.offset.sampleAccurateValues(v)
		copy(out.ch[0].mutable()[offset:offset+nonSilent], v[offset:])
		return
	}
	var v float32
	if accurate {
		v = k.offset.finalValue()
	} else {
		v = k.offset.audioValue()
	}
	if v == 0 {
		out.zero()
		return
	}
	d := out.ch[0].mutable()[offset : offset+nonSilent]
	for i := range d {
		d[i] = v
	}
}

// silence is a node whose outputs are silent: what a
// MediaElementAudioSourceNode or ScriptProcessorNode gives without the
// media or script behind it.
type silence struct{ base }

func (*silence) process(n *Node, frames int) {
	for _, o := range n.outputs {
		o.bus.zero()
	}
}

// NewSilence is a node of inputs inputs and outputs outputs of channels
// channels, every one silent.
func (c *Context) NewSilence(inputs, outputs, channels int) *Node {
	ins := make([]int, inputs)
	outs := make([]int, outputs)
	for i := range outs {
		outs[i] = channels
	}
	n := c.newNode(&silence{}, ins, outs)
	if outputs == 0 && inputs > 0 {
		c.AutoPull(n)
	}
	return n
}
