// Package audio renders Web Audio graphs as Chrome 143 does, sample for
// sample: the nodes, their AudioParam timelines, the mixing of channels and
// the render quanta of modules/webaudio and platform/audio, with the
// floating-point steps of an x86-64 CPU with AVX.
package audio

// quantum is the frames of a render quantum.
const quantum = 128

// maxChannels is the most channels a node or buffer takes.
const maxChannels = 32

// Mode is a node's channelCountMode.
type Mode uint8

const (
	ModeMax Mode = iota
	ModeClampedMax
	ModeExplicit
)

// impl is what a kind of node does. Each method is the AudioHandler
// method of its name.
type impl interface {
	process(n *Node, frames int)
	processOnlyParams(n *Node, frames int)
	tailTime() float64
	latencyTime() float64
	propagatesSilence(n *Node) bool
	// checkInputChannels sets output channel counts from input i's.
	checkInputChannels(n *Node, i int)
}

// base is an impl's defaults.
type base struct{}

func (base) processOnlyParams(*Node, int)      {}
func (base) tailTime() float64                 { return 0 }
func (base) latencyTime() float64              { return 0 }
func (base) propagatesSilence(n *Node) bool    { return n.silenceDone() }
func (base) checkInputChannels(n *Node, i int) {}

// A Node is an AudioNode's handler in a Context's graph.
type Node struct {
	ctx      *Context
	impl     impl
	inputs   []*input
	outputs  []*output
	count    int
	mode     Mode
	discrete bool

	lastProcessing float64
	lastNonSilent  float64
}

// input is an AudioNodeInput: the outputs connected to it, summed.
type input struct {
	node  *Node
	conns []*output
	sum   *bus
}

// output is an AudioNodeOutput.
type output struct {
	node   *Node
	bus    *bus
	inputs []*input
	params []*Param
}

func (c *Context) newNode(im impl, inputs, outputs []int) *Node {
	n := &Node{ctx: c, impl: im, count: 2, lastProcessing: -1}
	for range inputs {
		n.inputs = append(n.inputs, &input{node: n, sum: newBus(1, quantum)})
	}
	for _, ch := range outputs {
		n.outputs = append(n.outputs, &output{node: n, bus: newBus(ch, quantum)})
	}
	c.nodes = append(c.nodes, n)
	return n
}

// Inputs is the number of the node's inputs.
func (n *Node) Inputs() int { return len(n.inputs) }

// Outputs is the number of the node's outputs.
func (n *Node) Outputs() int { return len(n.outputs) }

// ChannelCount is the node's channelCount.
func (n *Node) ChannelCount() int { return n.count }

// SetChannelCount sets channelCount, which the caller has checked.
func (n *Node) SetChannelCount(c int) { n.count = c }

// Mode is the node's channelCountMode.
func (n *Node) Mode() Mode { return n.mode }

// Discrete reports whether channelInterpretation is discrete.
func (n *Node) Discrete() bool { return n.discrete }

// Context is the node's context.
func (n *Node) Context() *Context { return n.ctx }

// SetMode sets channelCountMode.
func (n *Node) SetMode(m Mode) { n.mode = m }

// SetDiscrete sets channelInterpretation: discrete or speakers.
func (n *Node) SetDiscrete(d bool) { n.discrete = d }

// Connect connects output o to input i of dst, unless it already is.
func (n *Node) Connect(o int, dst *Node, i int) {
	out, in := n.outputs[o], dst.inputs[i]
	for _, c := range in.conns {
		if c == out {
			return
		}
	}
	in.conns = append(in.conns, out)
	out.inputs = append(out.inputs, in)
}

// ConnectParam connects output o to p.
func (n *Node) ConnectParam(o int, p *Param) {
	out := n.outputs[o]
	for _, c := range p.conns {
		if c == out {
			return
		}
	}
	p.conns = append(p.conns, out)
	out.params = append(out.params, p)
}

// Disconnect disconnects output o (every output for o < 0) from input i of
// dst (every input for i < 0; every node for a nil dst), and reports
// whether there was a connection to break.
func (n *Node) Disconnect(o int, dst *Node, i int) bool {
	found := false
	for k, out := range n.outputs {
		if o >= 0 && k != o {
			continue
		}
		keep := out.inputs[:0]
		for _, in := range out.inputs {
			if (dst == nil || in.node == dst) && (i < 0 || dst.inputs[i] == in) {
				in.conns = remove(in.conns, out)
				found = true
				continue
			}
			keep = append(keep, in)
		}
		out.inputs = keep
		if dst == nil {
			for _, p := range out.params {
				p.conns = remove(p.conns, out)
				found = true
			}
			out.params = nil
		}
	}
	return found
}

// DisconnectParam disconnects output o (every output for o < 0) from p,
// and reports whether there was a connection to break.
func (n *Node) DisconnectParam(o int, p *Param) bool {
	found := false
	for k, out := range n.outputs {
		if o >= 0 && k != o {
			continue
		}
		for _, q := range out.params {
			if q == p {
				out.params = remove(out.params, p)
				p.conns = remove(p.conns, out)
				found = true
				break
			}
		}
	}
	return found
}

// ConnectedTo reports whether output o is connected to input i of dst
// (any input for i < 0).
func (n *Node) ConnectedTo(o int, dst *Node, i int) bool {
	for _, in := range n.outputs[o].inputs {
		if in.node == dst && (i < 0 || dst.inputs[i] == in) {
			return true
		}
	}
	return false
}

func remove[T comparable](s []T, x T) []T {
	for k, y := range s {
		if y == x {
			return append(s[:k], s[k+1:]...)
		}
	}
	return s
}

// channels is AudioNodeInput::NumberOfChannels.
func (in *input) channels() int {
	n := in.node
	if n.mode == ModeExplicit {
		return n.count
	}
	m := 1
	for _, o := range in.conns {
		m = max(m, o.bus.channels())
	}
	if n.mode == ModeClampedMax {
		m = min(m, n.count)
	}
	return m
}

// update is UpdateInternalBus: the summing bus to the input's channels.
func (in *input) update() {
	if c := in.channels(); c != in.sum.channels() {
		in.sum = newBus(c, quantum)
	}
}

// direct is whether the input passes its one connection's bus through.
func (in *input) direct() bool { return len(in.conns) == 1 && in.node.mode == ModeMax }

// bus is AudioNodeInput::Bus: what the last pull gave.
func (in *input) bus() *bus {
	if in.direct() {
		return in.conns[0].bus
	}
	return in.sum
}

// pull is AudioNodeInput::Pull.
func (in *input) pull(frames int) *bus {
	if in.direct() {
		return in.conns[0].pull(frames)
	}
	in.sum.zero()
	for _, o := range in.conns {
		in.sum.sumFrom(o.pull(frames), in.node.discrete)
	}
	return in.sum
}

func (o *output) pull(frames int) *bus {
	o.node.processIfNecessary(frames)
	return o.bus
}

// setChannels is AudioNodeOutput::SetNumberOfChannels.
func (o *output) setChannels(c int) {
	if c != o.bus.channels() {
		o.bus = newBus(c, quantum)
	}
}

func (o *output) connected() bool { return len(o.inputs) > 0 || len(o.params) > 0 }

// connectedInput is whether input i has a connection.
func (n *Node) connectedInput(i int) bool { return len(n.inputs[i].conns) > 0 }

// silenceDone is AudioHandler::PropagatesSilence: silent for longer than
// the node's latency and tail.
func (n *Node) silenceDone() bool {
	return n.lastNonSilent+n.impl.latencyTime()+n.impl.tailTime() < n.ctx.CurrentTime()
}

// processIfNecessary is AudioHandler::ProcessIfNecessary.
func (n *Node) processIfNecessary(frames int) {
	now := n.ctx.CurrentTime()
	if n.lastProcessing == now {
		return
	}
	n.lastProcessing = now
	for _, in := range n.inputs {
		in.pull(frames)
	}
	silent := true
	for _, in := range n.inputs {
		if !in.bus().isSilent() {
			silent = false
			break
		}
	}
	if silent && n.impl.propagatesSilence(n) {
		for _, o := range n.outputs {
			if o.connected() {
				o.bus.zero()
			}
		}
		n.impl.processOnlyParams(n, frames)
	} else {
		for _, o := range n.outputs {
			o.bus.clearSilent()
		}
		n.impl.process(n, frames)
	}
	if !silent {
		n.lastNonSilent = float64(n.ctx.frame+frames) / float64(n.ctx.rate)
	}
}
