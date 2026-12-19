package audio

// A Context is a BaseAudioContext's rendering side: its graph, its clock
// in sample frames, and for an OfflineAudioContext the buffer it renders
// into.
type Context struct {
	rate   float32
	frame  int
	length int
	out    [][]float32
	done   int

	dest     *Node
	nodes    []*Node
	sources  []*Node
	pulled   []*Node
	suspends map[int]bool
	ended    []*Node
	waves    [4]*PeriodicWave
	listener *Listener
	// mix is the destination's input mixed to the rendered channels, as
	// AudioBus::CopyFrom does when their counts differ.
	mix *bus
}

// NewOffline is an OfflineAudioContext's rendering side: channels of
// length frames at rate.
func NewOffline(channels, length int, rate float32) *Context {
	c := &Context{rate: rate, length: length, suspends: map[int]bool{}}
	c.out = make([][]float32, channels)
	c.mix = newBus(channels, quantum)
	c.dest = c.newNode(&destination{}, []int{1}, nil)
	c.dest.count = channels
	c.dest.mode = ModeExplicit
	c.listener = newListener(c)
	return c
}

// SampleRate is the context's sample rate.
func (c *Context) SampleRate() float32 { return c.rate }

// Frame is the frame the next render quantum starts at.
func (c *Context) Frame() int { return c.frame }

// CurrentTime is currentTime: the start of the next render quantum.
func (c *Context) CurrentTime() float64 { return float64(c.frame) / float64(c.rate) }

// Destination is the context's destination node.
func (c *Context) Destination() *Node { return c.dest }

// Listener is the context's AudioListener.
func (c *Context) Listener() *Listener { return c.listener }

// Length is an offline context's length in frames.
func (c *Context) Length() int { return c.length }

// Rendered is what an offline context has rendered, channel by channel,
// once it has started rendering.
func (c *Context) Rendered() [][]float32 { return c.out }

// Suspend asks an offline context to stop before rendering frame, which
// is a multiple of the quantum.
func (c *Context) Suspend(frame int) { c.suspends[frame] = true }

// Ended is the scheduled sources that have finished since the last call,
// whose ended events are due.
func (c *Context) Ended() []*Node {
	e := c.ended
	c.ended = nil
	return e
}

// What stopped a Render.
const (
	RenderEnded = iota
	RenderSuspended
	RenderPaused
)

// Render renders up to quanta render quanta of an offline context, and
// reports why it stopped: its end, a suspend, or the quanta were used up.
func (c *Context) Render(quanta int) int {
	if c.out[0] == nil {
		for i := range c.out {
			c.out[i] = make([]float32, c.length)
		}
	}
	for ; c.done < c.length; quanta-- {
		if quanta <= 0 {
			return RenderPaused
		}
		if c.preRender() {
			delete(c.suspends, c.frame)
			return RenderSuspended
		}
		in := c.dest.inputs[0].pull(quantum)
		if in.channels() != len(c.out) {
			c.mix.copyFrom(in, false)
			in = c.mix
		}
		n := min(quantum, c.length-c.done)
		for ch, dst := range c.out {
			src := in.ch[ch]
			if src.silent {
				clear(dst[c.done : c.done+n])
			} else {
				copy(dst[c.done:c.done+n], src.data)
			}
		}
		c.postRender()
		c.done += n
		c.frame += quantum
	}
	return RenderEnded
}

// Suspended reports whether a suspend is scheduled at frame.
func (c *Context) Suspended(frame int) bool { return c.suspends[frame] }

// preRender is HandlePreRenderTasks: deferred graph changes, the listener,
// sources that stop, and whether to suspend here.
func (c *Context) preRender() bool {
	c.updateChannels()
	c.listener.update()
	for _, s := range c.sources {
		if st, ok := s.impl.(stoppable); ok {
			st.handleStoppable(s)
		}
	}
	return c.suspends[c.frame]
}

// postRender pulls nodes nothing pulls, as analysers, and drops finished
// sources.
func (c *Context) postRender() {
	for _, n := range c.pulled {
		if n.autoPulled() {
			n.processIfNecessary(quantum)
		}
	}
	keep := c.sources[:0]
	for _, s := range c.sources {
		if src, ok := s.impl.(scheduled); ok && src.sched().state == stateFinished {
			continue
		}
		keep = append(keep, s)
	}
	c.sources = keep
}

// updateChannels settles every input's channel count and the output
// counts that follow it, as Chrome's deferred tasks do after a change.
func (c *Context) updateChannels() {
	for range len(c.nodes) + 1 {
		changed := false
		for _, n := range c.nodes {
			for i, in := range n.inputs {
				was := in.sum.channels()
				outs := make([]int, len(n.outputs))
				for k, o := range n.outputs {
					outs[k] = o.bus.channels()
				}
				in.update()
				n.impl.checkInputChannels(n, i)
				if in.sum.channels() != was {
					changed = true
				}
				for k, o := range n.outputs {
					if o.bus.channels() != outs[k] {
						changed = true
					}
				}
			}
		}
		if !changed {
			return
		}
	}
}

// autoPulled is UpdatePullStatusIfNeeded's test: no output connected, and
// an input with connections.
func (n *Node) autoPulled() bool {
	for _, o := range n.outputs {
		if o.connected() {
			return false
		}
	}
	for i := range n.inputs {
		if n.connectedInput(i) {
			return true
		}
	}
	return false
}

// AutoPull has the context pull n every quantum, as Chrome does for an
// analyser or script processor with nothing to pull it.
func (c *Context) AutoPull(n *Node) {
	for _, m := range c.pulled {
		if m == n {
			return
		}
	}
	c.pulled = append(c.pulled, n)
}

// destination is an AudioDestinationNode, whose input the context pulls.
type destination struct{ base }

func (*destination) process(*Node, int) {}
