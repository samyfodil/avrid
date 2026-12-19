package audio

import "math"

// stereoPanner is StereoPannerHandler with the platform StereoPanner.
type stereoPanner struct {
	base
	pan    *Param
	values []float32
}

// NewStereoPanner is a StereoPannerNode and its pan.
func (c *Context) NewStereoPanner() (*Node, *Param) {
	s := &stereoPanner{pan: c.newParam("StereoPanner.pan", 0, -1, 1, true, false), values: make([]float32, quantum)}
	n := c.newNode(s, []int{1}, []int{2})
	n.mode = ModeClampedMax
	return n, s.pan
}

func (s *stereoPanner) processOnlyParams(n *Node, frames int) {
	s.pan.sampleAccurateValues(s.values[:frames])
}

func (s *stereoPanner) process(n *Node, frames int) {
	out := n.outputs[0].bus
	if !n.connectedInput(0) {
		out.zero()
		return
	}
	in := n.inputs[0].bus()
	if s.pan.hasSampleAccurateValues() && s.pan.audioRate {
		v := s.values[:frames]
		s.pan.sampleAccurateValues(v)
		panFrames(in, out, v, frames)
		return
	}
	var p float32
	if s.pan.hasSampleAccurateValues() {
		p = s.pan.finalValue()
	} else {
		p = s.pan.audioValue()
	}
	panFrames(in, out, []float32{p}, frames)
}

// panFrames is StereoPanner's PanWithSampleAccurateValues, or with one
// value PanToTargetValue.
func panFrames(in, out *bus, pans []float32, frames int) {
	srcL := in.ch[0].data
	srcR := srcL
	if in.channels() > 1 {
		srcR = in.ch[1].data
	}
	dl, dr := out.ch[0].mutable(), out.ch[1].mutable()
	mono := in.channels() == 1
	var gl, gr, pan float64
	for k := range frames {
		if k < len(pans) {
			if len(pans) == 1 {
				pan = float64(float32(clamp64(float64(pans[0]), -1, 1)))
			} else {
				pan = clamp64(float64(pans[k]), -1, 1)
			}
			var rad float64
			switch {
			case mono:
				rad = float64(pan*0.5+0.5) * (math.Pi / 2)
			case pan <= 0:
				rad = (pan + 1) * (math.Pi / 2)
			default:
				rad = pan * (math.Pi / 2)
			}
			gl, gr = fdCos(rad), fdSin(rad)
		}
		l := float64(srcL[k])
		if mono {
			dl[k] = float32(l * gl)
			dr[k] = float32(l * gr)
			continue
		}
		r := float64(srcR[k])
		if pan <= 0 {
			dl[k] = float32(l + float64(r*gl))
			dr[k] = float32(r * gr)
		} else {
			dl[k] = float32(l * gl)
			dr[k] = float32(r + float64(l*gr))
		}
	}
}

// splitter is ChannelSplitterHandler.
type splitter struct{ base }

// NewSplitter is a ChannelSplitterNode with outputs outputs.
func (c *Context) NewSplitter(outputs int) *Node {
	outs := make([]int, outputs)
	for i := range outs {
		outs[i] = 1
	}
	n := c.newNode(&splitter{}, []int{1}, outs)
	n.count, n.mode, n.discrete = outputs, ModeExplicit, true
	return n
}

func (*splitter) process(n *Node, frames int) {
	src := n.inputs[0].bus()
	for i, o := range n.outputs {
		if i < src.channels() {
			o.bus.ch[0].copyFrom(src.ch[i])
		} else if o.connected() {
			o.bus.zero()
		}
	}
}

// merger is ChannelMergerHandler.
type merger struct{ base }

// NewMerger is a ChannelMergerNode with inputs inputs.
func (c *Context) NewMerger(inputs int) *Node {
	ins := make([]int, inputs)
	n := c.newNode(&merger{}, ins, []int{inputs})
	n.count, n.mode = 1, ModeExplicit
	return n
}

func (*merger) process(n *Node, frames int) {
	out := n.outputs[0].bus
	for i, c := range out.ch {
		if n.connectedInput(i) {
			c.copyFrom(n.inputs[i].bus().ch[0])
		} else {
			c.zero()
		}
	}
}
