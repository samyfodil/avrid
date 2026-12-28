package audio

import (
	"bytes"
	"math"
	"sync"
	"time"

	"github.com/samyfodil/avrid/media"
)

// A Sink plays an ElementRenderer, calling its Render: Chrome's
// AudioRendererSink, an AudioRendererMixerInput or a NullAudioSink.
type Sink interface {
	// Start readies it; a mixer input then has its mixer, whose output
	// starts.
	Start()
	Play()
	Pause()
	// Stop is for good.
	Stop()
	SetVolume(v float32)
}

const (
	noTime  = time.Duration(math.MinInt64)
	endless = time.Duration(math.MaxInt64)
)

// ElementRenderer is Chrome's AudioRendererImpl for a media element's
// audio track: it decodes the track's packets, trims them as
// AudioDiscardHelper does, queues them in a RendererAlgorithm, which
// stretches them for the playback rate, and renders them for its sink,
// keeping the AudioClock that gives the element's media time. It plays
// to a null sink while its volume is 0.
type ElementRenderer struct {
	mu  sync.Mutex
	now func() time.Time

	codec     media.Codec
	container string
	track     int
	dec       PacketDecoder
	cfg       DecoderConfig
	// frames are the track's frames the demuxer gave, next the one its
	// DemuxerStream reads next, and more whether more may follow.
	frames []media.Frame
	next   int
	more   bool
	// The AudioDiscardHelper: frames to drop, its timestamp helper's
	// base and frames, and Vorbis's padding, held for the next buffer.
	discard int
	base    time.Duration
	stamped int64
	delayed bool
	held    media.Frame
	// clip is whether its decoder's samples are planar float, which
	// AudioBuffer::ReadFrames clips, into clipped.
	clip    bool
	clipped [][]float32

	algo  *RendererAlgorithm
	clock *mediaClock
	p     Params

	playing, rendering, sinkPlaying, realNeedsStart bool
	rate                                            float64
	volume                                          float32
	lastRender, stopRender                          time.Time
	start, first, endedAt                           time.Duration
	eos, renderedEOS, endedPosted, decodeErr        bool
	// enough is its buffering state, BUFFERING_HAVE_ENOUGH, and changed
	// whether it changed since it was last told of.
	enough, changed bool

	sink, null Sink
	notify     func(ended bool, err error)
	buffering  func()
}

// ElementParams is the format an element's audio renders at, as
// AudioRendererImpl::Initialize picks it where its sink's output is fake
// or not optimized for the hardware: the track's own rate and channels,
// at least 20 ms in a buffer.
func ElementParams(cfg DecoderConfig, hw Params) Params {
	return Params{Rate: cfg.Rate, Channels: cfg.Channels, Frames: max(2*cfg.Rate/100, hw.Frames)}
}

// NewElementRenderer returns the renderer of track ti of f, at media
// time 0 with a playback rate of 0, or ErrCodec where no decoder here
// decodes it. more is whether more of the file's frames may follow f's,
// as Append gives them. now is the clock its renders are timed by;
// notify, which it calls outside its lock, tells of the end of the audio
// played or of a failed decode.
func NewElementRenderer(f *media.File, ti int, more bool, hw Params, now func() time.Time, notify func(ended bool, err error)) (*ElementRenderer, error) {
	dec, cfg, err := newPlaybackDecoder(f, ti, hw.Channels)
	if err != nil {
		return nil, err
	}
	if cfg.Rate <= 0 || cfg.Channels < 1 || cfg.Channels > maxChannels {
		return nil, ErrCodec
	}
	codec := f.Tracks[ti].Codec
	e := &ElementRenderer{
		now: now, codec: codec, container: f.Container, track: ti, dec: dec, cfg: cfg, p: ElementParams(cfg, hw),
		delayed: codec == media.Vorbis, clip: planarFloat(codec), more: more,
		volume: 1, realNeedsStart: true,
		algo: NewRendererAlgorithm(DefaultAlgorithmParams), notify: notify,
	}
	e.add(f.Frames)
	e.algo.Initialize(cfg.Channels, cfg.Rate, e.p.Frames, f.Tracks[ti].Encrypted)
	e.resetDecoder()
	e.setMediaTime(0)
	return e, nil
}

// Params is the format it renders at.
func (e *ElementRenderer) Params() Params { return e.p }

// SetSinks gives it the sink it plays to and the null sink it plays to
// while silent, as InitializeSink does: the null sink starts.
func (e *ElementRenderer) SetSinks(sink, null Sink) {
	e.mu.Lock()
	e.sink, e.null = sink, null
	e.mu.Unlock()
	null.Start()
}

// Stop stops its sinks for good.
func (e *ElementRenderer) Stop() {
	e.mu.Lock()
	sink, null := e.sink, e.null
	e.sink, e.null = nil, nil
	e.mu.Unlock()
	if sink != nil {
		sink.Stop()
		null.Stop()
	}
}

// SetBufferingNotify has it call f, outside its lock, as its buffering
// state changes, which HaveEnough gives.
func (e *ElementRenderer) SetBufferingNotify(f func()) {
	e.mu.Lock()
	e.buffering = f
	e.mu.Unlock()
}

// add queues the frames of its track among fs, as its DemuxerStream has
// them.
func (e *ElementRenderer) add(fs []media.Frame) {
	for i := range fs {
		if fs[i].Track == e.track {
			e.frames = append(e.frames, fs[i])
		}
	}
}

// Append gives it frames fs, the next the demuxer read of a file that
// arrives as it plays, and whether more may follow, as a DemuxerStream's
// pending read is answered: it decodes on as AttemptRead_Locked does.
func (e *ElementRenderer) Append(fs []media.Frame, more bool) {
	e.mu.Lock()
	e.add(fs)
	e.more = more
	e.fill()
	e.mu.Unlock()
	e.flushNotes()
}

// Seek has it play from media time t, as RendererImpl's Flush and
// StartPlayingFrom have the audio renderer do: it stops ticking,
// flushes, takes the time and starts playing and ticking.
func (e *ElementRenderer) Seek(t time.Duration) {
	e.StopTicking()
	e.mu.Lock()
	e.flush(t)
	e.mu.Unlock()
	e.StartPlaying()
	e.StartTicking()
}

// SeekStream has it play from media time t the frames fs, as many as the
// demuxer has read where a seek had it read from, which more may follow:
// it flushes, takes the time and starts playing, and its ticking waits
// for the pipeline, which starts it once the renderers have enough. It
// must not be ticking.
func (e *ElementRenderer) SeekStream(t time.Duration, fs []media.Frame, more bool) {
	e.mu.Lock()
	e.frames = e.frames[:0]
	e.add(fs)
	e.more = more
	e.flush(t)
	e.mu.Unlock()
	e.StartPlaying()
}

// flush is Flush, then SetMediaTime(t): the decoder and queue reset, it
// reads from the frame a seek to t starts at.
func (e *ElementRenderer) flush(t time.Duration) {
	e.algo.FlushBuffers()
	e.resetDecoder()
	e.next = e.seekIndex(t)
	e.eos, e.renderedEOS, e.endedPosted, e.enough = false, false, false, false
	e.setMediaTime(t)
}

// HaveEnough is whether its buffering state is BUFFERING_HAVE_ENOUGH:
// what it decoded is enough to play from, or the stream ended.
func (e *ElementRenderer) HaveEnough() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.enough
}

// PlaybackThreshold is how much audio its queue holds before it has
// enough, which an underflow raises.
func (e *ElementRenderer) PlaybackThreshold() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return framesToTime(int64(e.algo.QueuePlaybackThreshold()), e.cfg.Rate)
}

// seekIndex is the packet a seek to t decodes from, as av_seek_frame
// with AVSEEK_FLAG_BACKWARD finds it: the last at or before t.
func (e *ElementRenderer) seekIndex(t time.Duration) int {
	// FFmpegDemuxer::SeekInternal seeks Opus its seek preroll early, the
	// 80 ms FFmpeg's Ogg demuxer sets and WebM's SeekPreRoll carries, and
	// MP3 within its first frame to the start.
	switch e.codec {
	case media.Opus:
		if e.container == "ogg" || e.container == "webm" {
			t = max(0, t-80*time.Millisecond)
		}
	case media.MP3:
		if t < framesToTime(1152, e.cfg.Rate) {
			t = 0
		}
	}
	at := 0
	for i := range e.frames {
		fr := &e.frames[i]
		if time.Duration(fr.PTS)*time.Microsecond > t {
			break
		}
		at = i
	}
	return at
}

// setMediaTime is SetMediaTime.
func (e *ElementRenderer) setMediaTime(t time.Duration) {
	e.start = t
	e.endedAt = endless
	e.lastRender, e.stopRender = time.Time{}, time.Time{}
	e.first = noTime
	e.clock = newMediaClock(t, e.p.Rate)
}

// StartPlaying is StartPlaying: it decodes till the queue is full.
func (e *ElementRenderer) StartPlaying() {
	e.mu.Lock()
	e.playing = true
	e.fill()
	e.mu.Unlock()
	e.flushNotes()
}

// StartTicking is StartTicking.
func (e *ElementRenderer) StartTicking() {
	e.mu.Lock()
	e.rendering = true
	if e.rate == 0 {
		e.mu.Unlock()
		return
	}
	e.startRendering()
}

// StopTicking is StopTicking.
func (e *ElementRenderer) StopTicking() {
	e.mu.Lock()
	e.rendering = false
	if e.rate == 0 {
		e.mu.Unlock()
		return
	}
	e.stopRendering()
}

// SetPlaybackRate is SetPlaybackRate: a media element pauses its
// pipeline at rate 0.
func (e *ElementRenderer) SetPlaybackRate(rate float64) {
	e.mu.Lock()
	was := e.rate
	e.rate = rate
	switch {
	case e.rendering && was == 0 && rate != 0:
		e.startRendering()
	case e.rendering && was != 0 && rate == 0:
		e.stopRendering()
	default:
		e.mu.Unlock()
	}
}

// SetPreservesPitch is SetPreservesPitch.
func (e *ElementRenderer) SetPreservesPitch(keep bool) {
	e.mu.Lock()
	e.algo.SetPreservesPitch(keep)
	e.mu.Unlock()
}

// SetVolume is SetVolume: at 0 it plays to the null sink, as it does
// while it does not render muted audio.
func (e *ElementRenderer) SetVolume(v float32) {
	e.mu.Lock()
	sink, null, was := e.sink, e.null, e.volume
	start := sink != nil && v != 0 && (was == 0 || e.realNeedsStart)
	suspend := sink != nil && was != 0 && v == 0
	e.volume = v
	e.mu.Unlock()
	if sink == nil {
		return
	}
	sink.SetVolume(v)
	null.SetVolume(v)
	switch {
	case start:
		e.maybeStartRealSink()
	case suspend:
		e.suspendRealSink()
	}
}

// startRendering is StartRendering_Locked, called with e.mu held, which
// it releases.
func (e *ElementRenderer) startRendering() {
	e.sinkPlaying = true
	vol, null := e.volume, e.null
	e.mu.Unlock()
	switch {
	case null == nil:
	case vol != 0:
		e.maybeStartRealSink()
	default:
		null.Play()
	}
}

// stopRendering is StopRendering_Locked, called with e.mu held, which it
// releases.
func (e *ElementRenderer) stopRendering() {
	e.sinkPlaying = false
	vol, sink, null := e.volume, e.sink, e.null
	e.mu.Unlock()
	switch {
	case sink == nil:
	case vol != 0:
		sink.Pause()
	default:
		null.Pause()
	}
	e.mu.Lock()
	e.stopRender = e.lastRender
	e.mu.Unlock()
}

// maybeStartRealSink is MaybeStartRealSink.
func (e *ElementRenderer) maybeStartRealSink() {
	e.mu.Lock()
	sink, null, start := e.sink, e.null, e.realNeedsStart
	e.realNeedsStart = e.realNeedsStart && sink == nil
	e.mu.Unlock()
	if sink == nil {
		return
	}
	null.Pause()
	if start {
		sink.Start()
	}
	e.mu.Lock()
	playing := e.sinkPlaying
	e.mu.Unlock()
	if playing {
		sink.Play()
	}
}

// suspendRealSink is SuspendRealSink: the real sink pauses and the null
// sink plays in its place.
func (e *ElementRenderer) suspendRealSink() {
	e.mu.Lock()
	sink, null, playing := e.sink, e.null, e.sinkPlaying
	e.mu.Unlock()
	sink.Pause()
	if playing {
		null.Play()
	}
}

// CurrentMediaTime is CurrentMediaTime: where the audio heard now is.
func (e *ElementRenderer) CurrentMediaTime() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.clock.frontTime()
	if !e.lastRender.IsZero() {
		d := float64(e.now().Sub(e.lastRender).Microseconds()) * e.rate
		t = min(t+time.Duration(math.Round(d))*time.Microsecond, e.clock.backTime())
	}
	return t
}

// Render is Render: it fills bus, planar at its params' rate and
// channels, with the audio heard delay from now, and is the frames it
// filled.
func (e *ElementRenderer) Render(bus [][]float32, delay time.Duration) int {
	requested := len(bus[0])
	e.mu.Lock()
	delay = max(delay, 0)
	e.lastRender = e.now()
	delayed := int(math.Round(float64(delay.Microseconds()) * float64(e.p.Rate) / 1e6))
	if !e.stopRender.IsZero() {
		e.clock.compensate(e.lastRender.Sub(e.stopRender), delayed)
		e.stopRender = time.Time{}
	}
	if e.rate == 0 || !e.playing {
		e.clock.wrote(0, requested, delayed, e.rate)
		e.mu.Unlock()
		return 0
	}
	written, effective := 0, e.rate
	if e.algo.BufferedFrames() > 0 {
		if wait := e.first - e.clock.backTime(); wait > 0 {
			written = requested
			if wait.Seconds() <= float64(requested)/float64(e.p.Rate) {
				written = int(wait.Seconds() * float64(e.p.Rate))
			}
			for _, c := range bus {
				clear(c[:written])
			}
		}
		if written < requested {
			written += e.algo.FillBuffer(bus, written, requested-written, e.rate)
			effective = e.algo.EffectivePlaybackRate()
		}
	}
	after := 0
	switch {
	case written == 0 && e.eos:
		if e.endedAt == endless {
			e.endedAt = e.clock.backTime()
		}
		after = requested
	case written < requested && !e.eos && e.enough:
		// Not enough to fill the buffer, an underflow: the queue grows to
		// refill.
		e.algo.IncreasePlaybackThreshold()
		e.enough, e.changed = false, true
	}
	e.clock.wrote(written+after, requested, delayed, effective)
	e.fill()
	if e.clock.frontTime() >= e.endedAt {
		e.renderedEOS = true
	}
	e.mu.Unlock()
	e.flushNotes()
	return written
}

// flushNotes tells, outside the lock, of the end once it is heard and of
// a decode that failed.
func (e *ElementRenderer) flushNotes() {
	e.mu.Lock()
	ended := e.renderedEOS && !e.endedPosted
	e.endedPosted = e.endedPosted || ended
	failed := e.decodeErr
	e.decodeErr = false
	buffering := e.buffering
	if !e.changed {
		buffering = nil
	}
	e.changed = false
	e.mu.Unlock()
	if buffering != nil {
		buffering()
	}
	if failed {
		e.notify(false, ErrDecode)
	}
	if ended {
		e.notify(true, nil)
	}
}

// resetDecoder resets the decoder and its discard helper.
func (e *ElementRenderer) resetDecoder() {
	e.dec.Reset()
	e.discard = e.cfg.Skip
	e.base = noTime
	e.stamped = 0
	e.held = media.Frame{}
}

// fill is AttemptRead_Locked with a decoder that keeps up: it decodes
// packets into the queue till the queue is full, the stream ends or its
// frames run out till more come; then it has enough, as
// HandleDecodedBuffer_Locked says, if the stream ended or the queue holds
// its threshold.
func (e *ElementRenderer) fill() {
	for e.playing && !e.eos && !e.algo.IsQueueFull() && e.decodeNext() {
	}
	if e.playing && !e.enough && (e.eos || e.algo.IsQueueAdequateForPlayback()) {
		e.enough, e.changed = true, true
	}
}

// decodeNext decodes the track's next packet and queues what
// HandleDecodedBuffer_Locked keeps of it, or marks the end of the
// stream; it is false if it waits for more frames. A packet that fails
// before it gives a frame fails the decoder, as avcodec_send_packet's
// error does FFmpegAudioDecoder, and ends the stream; one that fails
// later keeps the frames before, and decoding goes on, as
// FFmpegDecodingLoop does with continue_on_decoding_errors.
func (e *ElementRenderer) decodeNext() bool {
	mp3 := e.container == "mp3"
	for e.next < len(e.frames) || e.more {
		if e.next == len(e.frames) {
			return false
		}
		fr := &e.frames[e.next]
		e.next++
		pkt := fr.Data
		if mp3 {
			// FFmpegDemuxerStream::EnqueuePacket drops an MP3 packet whose
			// header MPEG1AudioStreamParser does not take, and the zeros
			// before it.
			if pkt = bytes.TrimLeft(pkt, "\x00"); !mpegFrame(pkt) {
				continue
			}
		}
		planes, err := e.dec.Decode(pkt)
		frames := 0
		if len(planes) > 0 {
			frames = len(planes[0])
		}
		if err != nil && frames == 0 || len(planes) > 0 && len(planes) != e.cfg.Channels {
			e.decodeErr = true
			break
		}
		if lo, hi, ts, ok := e.trim(fr, frames); ok {
			e.queue(planes, lo, hi, ts)
			return true
		}
	}
	e.eos = true
	e.algo.MarkEndOfStream()
	if e.first == noTime {
		e.renderedEOS = true
	}
	return true
}

// trim is AudioDiscardHelper::ProcessBuffers for a decoder with no delay
// of its own: the frames of a decoded buffer it keeps, from lo to hi,
// and their timestamp; not ok for none.
func (e *ElementRenderer) trim(fr *media.Frame, frames int) (lo, hi int, ts time.Duration, ok bool) {
	if e.base == noTime {
		e.base = max(0, time.Duration(fr.PTS)*time.Microsecond)
	}
	pad := *fr
	if e.delayed {
		pad, e.held = e.held, *fr
	}
	if frames == 0 {
		return 0, 0, 0, false
	}
	lo, hi = 0, frames
	if e.discard > 0 {
		n := min(e.discard, frames)
		e.discard -= n
		if n == frames {
			return 0, 0, 0, false
		}
		lo = n
	}
	if skip := int(int32(pad.Skip)); pad.Trim && skip > 0 {
		n := min(skip, hi-lo)
		e.discard = skip - n
		if n == hi-lo {
			return 0, 0, 0, false
		}
		lo += n
	}
	if pad.Trim && pad.Pad > 0 {
		if int(pad.Pad) >= hi-lo {
			return 0, 0, 0, false
		}
		hi -= int(pad.Pad)
	}
	ts = e.base + framesToTime(e.stamped, e.cfg.Rate)
	e.stamped += int64(hi - lo)
	return lo, hi, ts, true
}

// queue is HandleDecodedBuffer_Locked: it drops the audio before the
// time played from, and queues the rest.
func (e *ElementRenderer) queue(planes [][]float32, lo, hi int, ts time.Duration) {
	if ts+framesToTime(int64(hi-lo), e.cfg.Rate) < e.start {
		return
	}
	if cut := e.start - ts; cut > 0 {
		lo += int(math.Round(float64(cut.Microseconds()) * float64(e.cfg.Rate) / 1e6))
		ts = e.start
		if lo >= hi {
			return
		}
	}
	if e.first == noTime {
		e.first = ts
	}
	if e.clip {
		if len(e.clipped) == 0 {
			e.clipped = make([][]float32, len(planes))
		}
		for c, p := range planes {
			e.clipped[c] = clip(e.clipped[c][:0], p[lo:hi])
		}
		planes, lo, hi = e.clipped, 0, hi-lo
	} else if lo > 0 || hi < len(planes[0]) {
		cut := make([][]float32, len(planes))
		for c, p := range planes {
			cut[c] = p[lo:hi]
		}
		planes = cut
	}
	e.algo.EnqueueBuffer(planes, hi-lo, ts)
}

// planarFloat is whether FFmpeg's decoder for codec c, as Chrome builds it,
// gives planar float samples: its AAC and Vorbis.
func planarFloat(c media.Codec) bool {
	return c == media.MPEG4AAC || c == media.MPEG2AAC || c == media.Vorbis
}

// clip appends src to dst as AudioBuffer::ReadFrames reads planar float
// samples, through Float32SampleTypeTraits::FromFloat: clamped to
// [-1, 1], and NaN as 0. It leaves interleaved ones, which
// AudioBus::FromInterleavedPartial takes through ToFloat, as they are.
func clip(dst, src []float32) []float32 {
	for _, v := range src {
		switch {
		case v != v:
			v = 0
		case v > 1:
			v = 1
		case v < -1:
			v = -1
		}
		dst = append(dst, v)
	}
	return dst
}
