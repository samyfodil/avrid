package audio

import "math"

// A channel is Chrome's AudioChannel: samples and a flag that says they
// are all zero, which lets a sum skip or copy them.
type channel struct {
	data   []float32
	silent bool
}

// mutable is the samples, about to be written, so no longer silent.
func (c *channel) mutable() []float32 {
	c.silent = false
	return c.data
}

func (c *channel) zero() {
	if c.silent {
		return
	}
	clear(c.data)
	c.silent = true
}

func (c *channel) copyFrom(src *channel) {
	if src.silent {
		c.zero()
		return
	}
	copy(c.mutable(), src.data)
}

func (c *channel) sumFrom(src *channel) {
	if src.silent {
		return
	}
	if c.silent {
		c.copyFrom(src)
		return
	}
	vadd(c.data, src.data, c.mutable())
}

func (c *channel) scale(s float32) {
	if c.silent {
		return
	}
	vsmul(c.data, s, c.mutable())
}

func (c *channel) maxAbs() float32 {
	if c.silent {
		return 0
	}
	return vmaxmgv(c.data, 0)
}

// A bus is Chrome's AudioBus: channels of one length.
type bus struct {
	ch []*channel
}

func newBus(channels, length int) *bus {
	b := &bus{ch: make([]*channel, channels)}
	for i := range b.ch {
		b.ch[i] = &channel{data: make([]float32, length), silent: true}
	}
	return b
}

func (b *bus) channels() int { return len(b.ch) }

func (b *bus) length() int {
	if len(b.ch) == 0 {
		return 0
	}
	return len(b.ch[0].data)
}

func (b *bus) zero() {
	for _, c := range b.ch {
		c.zero()
	}
}

func (b *bus) clearSilent() {
	for _, c := range b.ch {
		c.silent = false
	}
}

func (b *bus) isSilent() bool {
	for _, c := range b.ch {
		if !c.silent {
			return false
		}
	}
	return true
}

func (b *bus) scale(s float32) {
	for _, c := range b.ch {
		c.scale(s)
	}
}

func (b *bus) maxAbs() float32 {
	m := float32(0)
	for _, c := range b.ch {
		m = max(m, c.maxAbs())
	}
	return m
}

// copyFrom is AudioBus::CopyFrom: zero, then sumFrom.
func (b *bus) copyFrom(src *bus, discrete bool) {
	if src == b {
		return
	}
	b.zero()
	b.sumFrom(src, discrete)
}

// sumFrom is AudioBus::SumFrom: channel by channel for equal counts, else
// up- or down-mixed as speakers, or as discrete channels.
func (b *bus) sumFrom(src *bus, discrete bool) {
	if src == b {
		return
	}
	ns, nd := src.channels(), b.channels()
	if ns == nd {
		for i := range ns {
			b.ch[i].sumFrom(src.ch[i])
		}
		return
	}
	if discrete {
		b.discreteSumFrom(src)
		return
	}
	if ns < nd {
		b.upMix(src)
	} else {
		b.downMix(src)
	}
}

func (b *bus) discreteSumFrom(src *bus) {
	for i := range min(src.channels(), b.channels()) {
		b.ch[i].sumFrom(src.ch[i])
	}
}

func (b *bus) upMix(src *bus) {
	ns, nd := src.channels(), b.channels()
	s, d := src.ch, b.ch
	switch {
	case ns == 1 && (nd == 2 || nd == 4):
		d[0].sumFrom(s[0])
		d[1].sumFrom(s[0])
	case ns == 1 && nd == 6:
		d[2].sumFrom(s[0])
	case ns == 2 && (nd == 4 || nd == 6):
		d[0].sumFrom(s[0])
		d[1].sumFrom(s[1])
	case ns == 4 && nd == 6:
		d[0].sumFrom(s[0])
		d[1].sumFrom(s[1])
		d[4].sumFrom(s[2])
		d[5].sumFrom(s[3])
	default:
		b.discreteSumFrom(src)
	}
}

// downMix reads every source channel, silent or not, as Chrome's does.
func (b *bus) downMix(src *bus) {
	ns, nd := src.channels(), b.channels()
	s, d := src.ch, b.ch
	sqrtHalf := float32(math.Sqrt(0.5))
	sma := func(from *channel, k float32, to *channel) { vsma(from.data, k, to.mutable()) }
	add := func(from, to *channel) { vadd(from.data, to.data, to.mutable()) }
	switch {
	case ns == 2 && nd == 1:
		sma(s[0], 0.5, d[0])
		sma(s[1], 0.5, d[0])
	case ns == 4 && nd == 1:
		for i := range 4 {
			sma(s[i], 0.25, d[0])
		}
	case ns == 6 && nd == 1:
		sma(s[0], sqrtHalf, d[0])
		sma(s[1], sqrtHalf, d[0])
		add(s[2], d[0])
		sma(s[4], 0.5, d[0])
		sma(s[5], 0.5, d[0])
	case ns == 4 && nd == 2:
		sma(s[0], 0.5, d[0])
		sma(s[2], 0.5, d[0])
		sma(s[1], 0.5, d[1])
		sma(s[3], 0.5, d[1])
	case ns == 6 && nd == 2:
		add(s[0], d[0])
		sma(s[2], sqrtHalf, d[0])
		sma(s[4], sqrtHalf, d[0])
		add(s[1], d[1])
		sma(s[2], sqrtHalf, d[1])
		sma(s[5], sqrtHalf, d[1])
	case ns == 6 && nd == 4:
		add(s[0], d[0])
		sma(s[2], sqrtHalf, d[0])
		add(s[1], d[1])
		sma(s[2], sqrtHalf, d[1])
		d[2].sumFrom(s[4])
		d[3].sumFrom(s[5])
	default:
		b.discreteSumFrom(src)
	}
}
