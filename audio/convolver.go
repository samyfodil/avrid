package audio

// convolver is ConvolverHandler.
type convolver struct {
	base
	normalize bool
	buf       *Buffer
	rev       *reverb
}

// NewConvolver is a ConvolverNode, normalize true.
func (c *Context) NewConvolver() *Node {
	n := c.newNode(&convolver{normalize: true}, []int{1}, []int{1})
	n.count, n.mode = 2, ModeClampedMax
	return n
}

func (n *Node) convolver() *convolver { return n.impl.(*convolver) }

// Normalize and SetNormalize are normalize.
func (n *Node) Normalize() bool { return n.convolver().normalize }

func (n *Node) SetNormalize(v bool) { n.convolver().normalize = v }

// ConvolverBuffer is buffer.
func (n *Node) ConvolverBuffer() *Buffer { return n.convolver().buf }

// SetConvolverBuffer is the buffer setter. A nil buffer, or one with an
// empty (detached) channel, clears it.
func (n *Node) SetConvolverBuffer(b *Buffer) error {
	k := n.convolver()
	if b == nil {
		k.rev, k.buf = nil, nil
		return nil
	}
	if b.Rate != n.ctx.rate {
		return &Error{"NotSupportedError", "The buffer sample rate of " + NumberString(float64(b.Rate), 6) + " does not match the context rate of " + NumberString(float64(n.ctx.rate), 6) + " Hz."}
	}
	if c := len(b.Data); c != 1 && c != 2 && c != 4 {
		return &Error{"NotSupportedError", "The buffer must have 1, 2, or 4 channels, not " + itoa(c)}
	}
	for _, d := range b.Data {
		if len(d) == 0 {
			k.rev, k.buf = nil, nil
			return nil
		}
	}
	k.rev = newReverb(b, k.normalize)
	k.buf = b
	n.outputs[0].setChannels(convolverOutputs(n.inputs[0].channels(), len(b.Data)))
	return nil
}

func convolverOutputs(in, resp int) int { return min(max(in, resp, 1), 2) }

func (k *convolver) tailTime() float64 {
	if k.rev == nil {
		return 0
	}
	return float64(k.rev.length) / float64(k.buf.Rate)
}

func (k *convolver) checkInputChannels(n *Node, i int) {
	if k.buf == nil {
		return
	}
	n.outputs[0].setChannels(convolverOutputs(n.inputs[0].channels(), len(k.buf.Data)))
}

func (k *convolver) process(n *Node, frames int) {
	out := n.outputs[0].bus
	if k.rev == nil {
		out.zero()
		return
	}
	k.rev.process(n.inputs[0].bus(), out, frames)
}
