package audio

import "math"

// A StreamSource is a WebAudioMediaStreamSource: the source of the audio
// track a MediaStreamAudioDestinationNode gives, which it rebuffers into
// 10 ms buffers, as its AudioPushFifo does, for its tracks.
type StreamSource struct {
	channels, rate, frames int
	queue                  [][]float32
	queued                 int
	tracks                 []*StreamTrack
}

// setFormat is SetFormat: the queue starts again, and the tracks' sinks
// take the format with their next buffer.
func (s *StreamSource) setFormat(channels int, rate float32) {
	s.channels, s.rate = channels, int(rate)
	s.frames = int(rate / 100)
	s.queue = planes(channels, s.frames)
	s.queued = 0
	for _, t := range s.tracks {
		for _, k := range t.sinks {
			k.pending = true
		}
	}
}

// consume is ConsumeAudio and AudioPushFifo::Push.
func (s *StreamSource) consume(in *bus, frames int) {
	for at := 0; at < frames; {
		n := min(frames-at, s.frames-s.queued)
		for ch, q := range s.queue {
			if src := in.ch[ch]; src.silent {
				clear(q[s.queued : s.queued+n])
			} else {
				copy(q[s.queued:], src.data[at:at+n])
			}
		}
		s.queued += n
		at += n
		if s.queued == s.frames {
			for _, t := range s.tracks {
				t.onData(s.queue)
			}
			s.queued = 0
		}
	}
}

// NewTrack is a track of the source: a MediaStreamComponent's
// MediaStreamAudioTrack, enabled.
func (s *StreamSource) NewTrack() *StreamTrack {
	t := &StreamTrack{src: s, enabled: true}
	s.tracks = append(s.tracks, t)
	return t
}

// A StreamTrack is a MediaStreamAudioTrack of a StreamSource, which
// delivers its audio to the track's sinks, or silence while it is
// disabled.
type StreamTrack struct {
	src     *StreamSource
	enabled bool
	sinks   []*StreamSink
	silence [][]float32
}

// SetEnabled is SetEnabled.
func (t *StreamTrack) SetEnabled(on bool) { t.enabled = on }

// Stop is Stop: the track takes no more audio.
func (t *StreamTrack) Stop() {
	if t.src != nil {
		t.src.tracks = remove(t.src.tracks, t)
		t.src = nil
	}
}

// onData is OnData and MediaStreamAudioDeliverer::OnData: the sinks added
// since the format was set take it first.
func (t *StreamTrack) onData(data [][]float32) {
	if !t.enabled {
		if len(t.silence) != len(data) || len(t.silence[0]) != len(data[0]) {
			t.silence = planes(len(data), len(data[0]))
		}
		data = t.silence
	}
	for _, k := range t.sinks {
		if k.pending {
			k.onSetFormat(t.src.channels, t.src.rate, t.src.frames)
		}
		k.onData(data)
	}
}

// A StreamSink is a WebAudioMediaStreamAudioSink: what a
// MediaStreamAudioSourceNode takes from its track, in a FIFO of a few of
// the context's buffers, converted to stereo at the context's rate a
// render quantum at a time.
type StreamSink struct {
	rate     int
	platform float64
	pending  bool
	enabled  bool
	conv     *converter
	fifo     [][]float32
	read     int
	frames   int
}

// NewStreamSink is the sink of a node of a context at rate whose output
// takes buffers of platform seconds, added to t, which may be nil.
func NewStreamSink(t *StreamTrack, rate float32, platform float64) *StreamSink {
	k := &StreamSink{rate: int(rate), platform: platform, pending: true}
	if t != nil && t.src != nil {
		t.sinks = append(t.sinks, k)
	}
	return k
}

// onSetFormat is OnSetFormat: a converter from the track's format, and a
// FIFO of five times the source's buffers that make a platform buffer.
func (k *StreamSink) onSetFormat(channels, rate, frames int) {
	k.pending = false
	k.conv = newConverter(channels, rate, frames, 2, k.rate, k)
	k.conv.prime()
	source := float64(int64(float64(frames) * 1e6 / float64(float32(rate))))
	platform := float64(int64(k.platform * 1e6))
	batches := int(math.Ceil(platform / source))
	k.fifo = planes(channels, 5*batches*frames)
	k.read, k.frames = 0, 0
}

// onData is OnData: the buffer queued once the node has asked for audio,
// unless the FIFO is full.
func (k *StreamSink) onData(data [][]float32) {
	if !k.enabled {
		return
	}
	n := len(data[0])
	size := len(k.fifo[0])
	if k.frames+n > size {
		return
	}
	w := (k.read + k.frames) % size
	for ch, f := range k.fifo {
		m := copy(f[w:], data[ch])
		copy(f, data[ch][m:])
	}
	k.frames += n
}

// provide is ProvideInput: a quantum of the converted audio, or nothing
// before the track's format is known.
func (k *StreamSink) provide(out [][]float32) bool {
	if k.conv == nil {
		return false
	}
	k.enabled = true
	k.conv.convert(out)
	return true
}

// input is the converter's ProvideInput: a buffer from the FIFO, or
// silence where it has not got one.
func (k *StreamSink) input(dest [][]float32) {
	n := len(dest[0])
	if k.frames < n {
		for _, d := range dest {
			clear(d)
		}
		return
	}
	size := len(k.fifo[0])
	for ch, f := range k.fifo {
		m := copy(dest[ch], f[k.read:])
		copy(dest[ch][m:], f)
	}
	k.read = (k.read + n) % size
	k.frames -= n
}

// A converter is media's AudioConverter with one input: it mixes the
// input's channels to the output's, resamples where their rates differ
// and rebuffers where their buffers do.
type converter struct {
	in       interface{ input(dest [][]float32) }
	inCh     int
	matrix   [][]float32
	remap    bool
	early    bool
	resample *mediaResampler
	// The AudioPullFifo, its buffer and how much of it has been read.
	fifo    [][]float32
	fifoAt  int
	unmixed [][]float32
}

func newConverter(inCh, inRate, inFrames, outCh, outRate int, in interface{ input(dest [][]float32) }) *converter {
	c := &converter{in: in, inCh: inCh}
	if inCh != outCh {
		c.matrix, c.remap = mixingMatrix(inCh, outCh)
		c.early = inCh > outCh
	}
	ch := inCh
	if c.early {
		ch = outCh
	}
	if inRate != outRate {
		c.resample = &mediaResampler{}
		c.resample.init(ch, float64(inRate)/float64(outRate), inFrames, false)
		return c
	}
	if inFrames != quantum {
		c.fifo = planes(ch, inFrames)
		c.fifoAt = inFrames
	}
	return c
}

// prime is PrimeWithSilence.
func (c *converter) prime() {
	if c.resample != nil {
		c.resample.regions(true)
	}
}

// convert is Convert.
func (c *converter) convert(dest [][]float32) {
	temp := dest
	mix := c.matrix != nil && !c.early
	if mix {
		temp = c.scratch(len(dest[0]))
	}
	switch {
	case c.resample != nil:
		c.resample.resample(temp, 0, len(temp[0]), c)
	case c.fifo != nil:
		c.consume(temp)
	default:
		c.source(temp)
	}
	if mix {
		c.transform(temp, dest)
	}
}

// onResamplerRead is ProvideInput, the resampler's.
func (c *converter) onResamplerRead(dest [][]float32) { c.source(dest) }

// consume is AudioPullFifo::Consume.
func (c *converter) consume(dest [][]float32) {
	size := len(c.fifo[0])
	for at, n := 0, len(dest[0]); at < n; {
		if c.fifoAt == size {
			c.fifoAt = 0
			c.source(c.fifo)
		}
		m := min(n-at, size-c.fifoAt)
		for ch, d := range dest {
			copy(d[at:at+m], c.fifo[ch][c.fifoAt:])
		}
		c.fifoAt += m
		at += m
	}
}

// source is SourceCallback.
func (c *converter) source(dest [][]float32) {
	if c.matrix == nil || !c.early {
		c.in.input(dest)
		return
	}
	temp := c.scratch(len(dest[0]))
	c.in.input(temp)
	c.transform(temp, dest)
}

func (c *converter) scratch(frames int) [][]float32 {
	if len(c.unmixed) == 0 || cap(c.unmixed[0]) < frames {
		c.unmixed = planes(c.inCh, frames)
	}
	for i := range c.unmixed {
		c.unmixed[i] = c.unmixed[i][:frames]
	}
	return c.unmixed
}

// transform is ChannelMixer::Transform.
func (c *converter) transform(in, out [][]float32) {
	for o, d := range out {
		clear(d)
		for i, k := range c.matrix[o] {
			if k <= 0 {
				continue
			}
			if c.remap {
				copy(d, in[i])
				break
			}
			for f, v := range in[i] {
				d[f] += float32(v * k)
			}
		}
	}
}

// stereoMix is, for GuessChannelLayout's layouts of 3 to 8 channels
// (SURROUND, QUAD, 5_0, 5_1, 6_1 and 7_1), the channels that mix into
// both sides and the left ones that mix into the left side, their right
// ones, which follow them, into the right.
var stereoMix = [9]struct{ both, left []int }{
	3: {both: []int{2}},
	4: {left: []int{2}},
	5: {both: []int{2}, left: []int{3}},
	6: {both: []int{2, 3}, left: []int{4}},
	7: {both: []int{2, 3, 4}, left: []int{5}},
	8: {both: []int{2, 3}, left: []int{4, 6}},
}

// mixingMatrix is ChannelMixingMatrix::CreateTransformationMatrix from
// GuessChannelLayout's layout of in channels, 1 to 8, to stereo, and
// whether it only remaps.
func mixingMatrix(in, out int) ([][]float32, bool) {
	const half = float32(0.707106781186547524401)
	m := planes(out, in)
	if in == 1 {
		m[0][0], m[1][0] = 1, 1
		return m, true
	}
	m[0][0], m[1][1] = 1, 1
	for _, i := range stereoMix[in].both {
		m[0][i], m[1][i] = half, half
	}
	for _, i := range stereoMix[in].left {
		m[0][i], m[1][i+1] = half, half
	}
	return m, false
}

// streamDestination is MediaStreamAudioDestinationHandler: it gives its
// input, mixed to its channel count, to its source.
type streamDestination struct {
	base
	src *StreamSource
	mix *bus
}

// NewStreamDestination is a MediaStreamAudioDestinationNode of channels
// and the source of its stream's track.
func (c *Context) NewStreamDestination(channels int) (*Node, *StreamSource) {
	d := &streamDestination{src: &StreamSource{}, mix: newBus(channels, quantum)}
	d.src.setFormat(channels, c.rate)
	n := c.newNode(d, []int{1}, nil)
	n.count = channels
	n.mode = ModeExplicit
	c.AutoPull(n)
	return n, d.src
}

func (*streamDestination) propagatesSilence(*Node) bool { return false }

func (d *streamDestination) process(n *Node, frames int) {
	if n.count != d.mix.channels() {
		d.mix = newBus(n.count, quantum)
		d.src.setFormat(n.count, n.ctx.rate)
	}
	in := n.inputs[0].bus()
	if in.channels() != d.mix.channels() {
		d.mix.copyFrom(in, n.discrete)
		in = d.mix
	}
	d.src.consume(in, frames)
}

// streamSource is MediaStreamAudioSourceHandler, stereo at the context's
// rate.
type streamSource struct {
	base
	sink *StreamSink
	out  [][]float32
}

// NewStreamSourceNode is a MediaStreamAudioSourceNode taking its audio
// from sink.
func (c *Context) NewStreamSourceNode(sink *StreamSink) *Node {
	return c.newNode(&streamSource{sink: sink, out: make([][]float32, 2)}, nil, []int{2})
}

func (*streamSource) propagatesSilence(*Node) bool { return false }

func (s *streamSource) process(n *Node, frames int) {
	out := n.outputs[0].bus
	for ch, c := range out.ch {
		s.out[ch] = c.mutable()[:frames]
	}
	if !s.sink.provide(s.out) {
		out.zero()
	}
}

// StreamSource is the source a MediaStreamAudioDestinationNode gives its
// stream's track, nil for another node.
func (n *Node) StreamSource() *StreamSource {
	if d, ok := n.impl.(*streamDestination); ok {
		return d.src
	}
	return nil
}
