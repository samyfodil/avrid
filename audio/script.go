package audio

import "math"

// A ProcessEvent is a ScriptProcessorNode's buffer filled: the node and
// the index of the double buffer its audioprocess event takes.
type ProcessEvent struct {
	Node  *Node
	Index int
}

// scriptProcessor is ScriptProcessorHandler: its input fills one of two
// buffers of size frames while its output plays the other, and as one
// fills, the page's audioprocess event reads it and writes what plays
// once the other has filled in turn.
type scriptProcessor struct {
	base
	size, ins, outs int
	in, out         [2][][]float32
	at, index       int
}

// NewScriptProcessor is a ScriptProcessorNode of buffers of size frames,
// ins input channels and outs output channels, one of which may be 0.
func (c *Context) NewScriptProcessor(size, ins, outs int) *Node {
	s := &scriptProcessor{size: size, ins: ins, outs: outs}
	for i := range 2 {
		s.in[i] = planes(ins, size)
		s.out[i] = planes(outs, size)
	}
	n := c.newNode(s, []int{1}, []int{max(outs, 1)})
	n.count = max(ins, 1)
	n.mode = ModeExplicit
	return n
}

func planes(channels, frames int) [][]float32 {
	p := make([][]float32, channels)
	for i := range p {
		p[i] = make([]float32, frames)
	}
	return p
}

// tailTime and latencyTime are infinite, so it never propagates silence.
func (*scriptProcessor) tailTime() float64    { return math.Inf(1) }
func (*scriptProcessor) latencyTime() float64 { return math.Inf(1) }

func (s *scriptProcessor) process(n *Node, frames int) {
	in := n.inputs[0].bus()
	for ch, b := range s.in[s.index] {
		dst := b[s.at : s.at+frames]
		if src := in.ch[ch]; src.silent {
			clear(dst)
		} else {
			copy(dst, src.data[:frames])
		}
	}
	out := n.outputs[0].bus
	for ch, c := range out.ch {
		if ch >= s.outs {
			c.zero()
			continue
		}
		copy(c.mutable()[:frames], s.out[s.index][ch][s.at:s.at+frames])
	}
	s.at = (s.at + frames) % s.size
	if s.at == 0 {
		n.ctx.events = append(n.ctx.events, ProcessEvent{n, s.index})
		s.index = 1 - s.index
	}
}

// ProcessorInput copies a ScriptProcessorNode's input buffer index into
// in, as ScriptProcessorNode::DispatchEvent does before the event, and
// clears out.
func (n *Node) ProcessorInput(index int, in, out [][]float32) {
	s, ok := n.impl.(*scriptProcessor)
	if !ok || index < 0 || index > 1 {
		return
	}
	for ch, b := range s.in[index] {
		if ch < len(in) {
			copy(in[ch], b)
		}
	}
	for _, b := range out {
		clear(b)
	}
}

// ProcessorOutput copies out, what the audioprocess event wrote, into a
// ScriptProcessorNode's output buffer index.
func (n *Node) ProcessorOutput(index int, out [][]float32) {
	s, ok := n.impl.(*scriptProcessor)
	if !ok || index < 0 || index > 1 {
		return
	}
	for ch, b := range s.out[index] {
		if ch < len(out) {
			copy(b, out[ch])
		}
	}
}

// Events is the audioprocess events due since the last call.
func (c *Context) Events() []ProcessEvent {
	e := c.events
	c.events = c.events[:0]
	return e
}
