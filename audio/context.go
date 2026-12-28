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
	events   []ProcessEvent
	// held is whether an offline render stopped inside its last quantum
	// for audioprocess events, as Chrome's waits for them.
	held     bool
	waves    [4]*PeriodicWave
	listener *Listener
	// mix is the destination's input mixed to the rendered channels, as
	// AudioBus::CopyFrom does when their counts differ.
	mix *bus
	// counts is updateChannels' scratch.
	counts []int
}

// NewOffline is an OfflineAudioContext's rendering side: channels of
// length frames at rate.
func NewOffline(channels, length int, rate float32) *Context {
	c := newContext(channels, rate)
	c.length = length
	c.out = make([][]float32, channels)
	return c
}

// NewRealtime is an AudioContext's rendering side: its destination of
// channels at rate, which a Destination renders a quantum at a time.
func NewRealtime(channels int, rate float32) *Context {
	return newContext(channels, rate)
}

func newContext(channels int, rate float32) *Context {
	c := &Context{rate: rate, suspends: map[int]bool{}}
	c.mix = newBus(channels, quantum)
	c.dest = c.newNode(&destination{}, []int{1}, nil)
	c.dest.count = channels
	c.dest.mode = ModeExplicit
	c.listener = newListener(c)
	return c
}

// SampleRate is the context's sample rate.
func (c *Context) SampleRate() float32 { return c.rate }

// Frame is the frame the next render quantum starts at, or of the
// quantum whose audioprocess events an offline render waits for.
func (c *Context) Frame() int {
	if c.held {
		return c.frame - quantum
	}
	return c.frame
}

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
	RenderProcess
)

// Render renders up to quanta render quanta of an offline context, and
// reports why it stopped: its end, a suspend, the quanta were used up, or
// audioprocess events, which Events gives, are to fire before it goes on.
func (c *Context) Render(quanta int) int {
	if c.out[0] == nil {
		for i := range c.out {
			c.out[i] = make([]float32, c.length)
		}
	}
	c.held = false
	for ; c.done < c.length; quanta-- {
		if quanta <= 0 {
			return RenderPaused
		}
		if c.preRender() {
			delete(c.suspends, c.frame)
			return RenderSuspended
		}
		c.renderQuantum(c.out, c.done, min(quantum, c.length-c.done))
		c.done += min(quantum, c.length-c.done)
		if len(c.events) > 0 {
			c.held = true
			return RenderProcess
		}
	}
	return RenderEnded
}

// renderQuantum renders a quantum, its pre-render tasks done, into the
// first n frames from at of each of out's channels.
func (c *Context) renderQuantum(out [][]float32, at, n int) {
	in := c.dest.inputs[0].pull(quantum)
	if in.channels() != len(out) {
		if c.mix.channels() != len(out) {
			c.mix = newBus(len(out), quantum)
		}
		c.mix.copyFrom(in, false)
		in = c.mix
	}
	for ch, dst := range out {
		src := in.ch[ch]
		if src.silent {
			clear(dst[at : at+n])
		} else {
			copy(dst[at:at+n], src.data[:n])
		}
	}
	c.postRender()
	c.frame += quantum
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
				outs := c.counts[:0]
				for _, o := range n.outputs {
					outs = append(outs, o.bus.channels())
				}
				c.counts = outs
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
