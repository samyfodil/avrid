package audio

import "sync"

// A SourceProvider is WebAudioSourceProviderImpl: the sink an element's
// renderer plays to, which passes it on to the real sink until a
// MediaElementAudioSourceNode takes the element's audio, which then
// pulls it, scaled by the element's volume, while the renderer plays.
type SourceProvider struct {
	mu      sync.Mutex
	e       *ElementRenderer
	sink    Sink
	client  bool
	playing bool
	volume  float32
}

// NewSourceProvider is the provider of e's audio, which plays to sink.
func NewSourceProvider(e *ElementRenderer, sink Sink) *SourceProvider {
	return &SourceProvider{e: e, sink: sink, volume: 1}
}

// real is the sink calls go on to: none once a client takes the audio.
func (p *SourceProvider) real(playing bool) Sink {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.playing = playing
	return p.sink
}

func (p *SourceProvider) Start() {
	if s := p.real(false); s != nil {
		s.Start()
	}
}

func (p *SourceProvider) Play() {
	if s := p.real(true); s != nil {
		s.Play()
	}
}

func (p *SourceProvider) Pause() {
	if s := p.real(false); s != nil {
		s.Pause()
	}
}

func (p *SourceProvider) Stop() {
	if s := p.real(false); s != nil {
		s.Stop()
	}
}

func (p *SourceProvider) SetVolume(v float32) {
	p.mu.Lock()
	p.volume = v
	s := p.sink
	p.mu.Unlock()
	if s != nil {
		s.SetVolume(v)
	}
}

// SetClient is SetClient: the real sink stops for good, and the client
// is to take the format, the channels and rate, it gives.
func (p *SourceProvider) SetClient() (channels, rate int) {
	p.mu.Lock()
	s := p.sink
	p.sink, p.client = nil, true
	p.mu.Unlock()
	if s != nil {
		s.Stop()
	}
	return p.e.p.Channels, p.e.p.Rate
}

// ProvideInput is ProvideInput: bus filled with the element's audio heard
// now, or silence where the provider is busy, the renderer does not play
// or bus has other channels.
func (p *SourceProvider) ProvideInput(bus [][]float32) {
	if !p.mu.TryLock() {
		clearFrom(bus, 0)
		return
	}
	defer p.mu.Unlock()
	if !p.playing || len(bus) != p.e.p.Channels {
		clearFrom(bus, 0)
		return
	}
	n := p.e.Render(bus, 0)
	clearFrom(bus, n)
	// AudioBus::Scale
	switch v := p.volume; {
	case v == 0:
		clearFrom(bus, 0)
	case v > 0 && v != 1:
		for _, c := range bus {
			vsmul(c, v, c)
		}
	}
}

func clearFrom(bus [][]float32, from int) {
	for _, c := range bus {
		clear(c[from:])
	}
}

// elementSource is MediaElementAudioSourceHandler: it takes the audio its
// element's provider gives, resampled to the context's rate, in the
// format the provider gave, or silence where the element's media is
// another origin's.
type elementSource struct {
	base
	provider *SourceProvider
	channels int
	rate     float32
	tainted  bool
	resample *mediaResampler
	out      [][]float32
}

// NewElementSource is a MediaElementAudioSourceNode.
func (c *Context) NewElementSource() *Node {
	return c.newNode(&elementSource{}, nil, []int{2})
}

func (*elementSource) propagatesSilence(*Node) bool { return false }

// SetElementProvider gives a MediaElementAudioSourceNode the provider of
// its element's audio, nil for none.
func (n *Node) SetElementProvider(p *SourceProvider) {
	if s, ok := n.impl.(*elementSource); ok {
		s.provider = p
	}
}

// DropElementProvider takes p from a MediaElementAudioSourceNode that has
// it.
func (n *Node) DropElementProvider(p *SourceProvider) {
	if s, ok := n.impl.(*elementSource); ok && s.provider == p {
		s.provider = nil
	}
}

// SetElementFormat is SetFormat: the channels and rate of the element's
// audio, and whether it is another origin's.
func (n *Node) SetElementFormat(channels int, rate float32, tainted bool) {
	s, ok := n.impl.(*elementSource)
	if !ok {
		return
	}
	s.tainted = tainted
	if channels == s.channels && rate == s.rate {
		return
	}
	if channels < 1 || channels > maxChannels || rate < 3000 || rate > 768000 {
		s.channels, s.rate = 0, 0
		return
	}
	s.channels, s.rate = channels, rate
	s.resample = nil
	if rate != n.ctx.rate {
		s.resample = &mediaResampler{}
		s.resample.init(channels, float64(rate)/float64(n.ctx.rate), quantum, false)
	}
	n.outputs[0].setChannels(channels)
}

func (s *elementSource) process(n *Node, frames int) {
	out := n.outputs[0].bus
	if s.provider == nil || s.rate == 0 || s.channels != out.channels() {
		out.zero()
		return
	}
	if len(s.out) != out.channels() {
		s.out = make([][]float32, out.channels())
	}
	for ch, c := range out.ch {
		s.out[ch] = c.mutable()[:frames]
	}
	if s.resample != nil {
		s.resample.resample(s.out, 0, frames, s)
	} else {
		s.provider.ProvideInput(s.out)
	}
	if s.tainted {
		out.zero()
	}
}

// onResamplerRead is ProvideResamplerInput.
func (s *elementSource) onResamplerRead(dest [][]float32) {
	if s.provider == nil {
		clearFrom(dest, 0)
		return
	}
	s.provider.ProvideInput(dest)
}
