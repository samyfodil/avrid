package js

import (
	"slices"
	"time"

	wjs "github.com/samyfodil/warp/js"

	"github.com/samyfodil/avrid/audio"
	"github.com/samyfodil/avrid/internal/mono"
	"github.com/samyfodil/avrid/media"
)

// A fakeStream is Chrome's fake output on the page's clock, run on the
// page's goroutine: its FakeAudioWorker renders a buffer at once as it
// starts, then one each buffer's time on, with no drift, catching up
// when late. A FakeAudioOutputStream delays each two buffers and as
// late as the page is; a NullAudioSink, null, two buffers, stamped with
// the time it was due.
type fakeStream struct {
	r       *Runtime
	p       audio.Params
	null    bool
	render  func(delay time.Duration, at time.Time)
	gen     int
	start   time.Duration
	elapsed int
	on      bool
}

func (s *fakeStream) Start() error {
	if s.on {
		return nil
	}
	s.on = true
	s.gen++
	s.start, s.elapsed = s.r.now, 0
	gen := s.gen
	s.r.queueTask(func() { s.tick(gen) })
	return nil
}

func (s *fakeStream) Stop() error {
	s.on = false
	s.gen++
	return nil
}

func (s *fakeStream) Close() error { return s.Stop() }

func (s *fakeStream) tick(gen int) {
	if gen != s.gen {
		return
	}
	p := s.p
	read := s.start + framesTime(s.elapsed, p.Rate)
	s.elapsed += p.Frames
	next := s.start + framesTime(s.elapsed, p.Rate)
	now := s.r.now
	delay, at := framesTime(2*p.Frames, p.Rate), fakeEpoch.Add(now)
	if s.null {
		at = fakeEpoch.Add(read)
	} else {
		delay += max(0, read-now)
	}
	s.render(delay, at)
	if gen != s.gen {
		return
	}
	if next <= now {
		s.elapsed = (int(int64(now-s.start)*int64(p.Rate)/int64(time.Second))/p.Frames + 1) * p.Frames
		next = s.start + framesTime(s.elapsed, p.Rate)
	}
	s.r.queueTaskIn(next-now, func() { s.tick(gen) })
}

// elementAudio is a media element's audio renderer and what it reports
// to playback.js.
type elementAudio struct {
	r        *Runtime
	e        *audio.ElementRenderer
	provider *audio.SourceProvider
	fake     bool
	report   wjs.Value
	// net is the load of a file arriving whose frames it plays as they
	// are demuxed, nil for a file fetched whole.
	net *mediaNet
	// node is the MediaElementAudioSourceNode that takes the audio,
	// guarded by the graphs' lock.
	node *audio.Node
}

// nullSink is a NullAudioSink: a fake output on the page's clock that
// renders an element's audio for nothing, while it is silent.
type nullSink struct {
	s   *fakeStream
	bus [][]float32
}

func (n *nullSink) Start()            {}
func (n *nullSink) Play()             { n.s.Start() }
func (n *nullSink) Pause()            { n.s.Stop() }
func (n *nullSink) Stop()             { n.s.Stop() }
func (n *nullSink) SetVolume(float32) {}

// mixerOut is a mixer of the page's and the output it renders.
type mixerOut struct {
	m      *audio.Mixer
	stream audio.Stream
	refs   int
	failed bool
}

// mediaClock is the clock element audio is timed by: the device's,
// where there is one, or the page's.
func (r *Runtime) mediaClock(dev audio.Device) func() time.Time {
	if dev != nil {
		return mono.Now
	}
	return func() time.Time { return fakeEpoch.Add(r.now) }
}

// mixer is AudioRendererMixerManager::GetMixer for inputs of format in:
// the page's mixer of the output's format GetMixerOutputParams gives,
// made and started as it is first asked for.
func (r *Runtime) mixer(in audio.Params) *mixerOut {
	h := &r.audio
	hw, dev := r.outputParams()
	pref := 0
	if dev != nil {
		pref = hw.Frames
	}
	p := audio.Params{Rate: in.Rate, Channels: in.Channels, Frames: audio.PlaybackFrames(in.Rate, pref)}
	if mo := h.mixers[p]; mo != nil {
		mo.refs++
		return mo
	}
	mo := &mixerOut{refs: 1}
	var fake *fakeStream
	buf := make([]float32, p.Frames*p.Channels)
	startFake := func() {
		fake = &fakeStream{r: r, p: p}
		fake.render = func(delay time.Duration, at time.Time) { mo.m.Render(buf, delay, at) }
		mo.stream = fake
		fake.Start()
	}
	play := func() {
		if mo.stream != nil {
			mo.stream.Start()
		}
	}
	pause := func() {
		r.toMail(func() {
			if !mo.m.Playing() && mo.stream != nil {
				mo.stream.Stop()
			}
		})
	}
	mo.m = audio.NewMixer(p, r.mediaClock(dev), play, pause)
	if h.mixers == nil {
		h.mixers = map[audio.Params]*mixerOut{}
	}
	h.mixers[p] = mo
	if dev != nil {
		s, err := dev.Open(p, &mixerDevice{r: r, mo: mo, startFake: startFake})
		if err == nil && s.Start() == nil {
			mo.stream = s
			return mo
		}
		if s != nil {
			s.Close()
		}
	}
	startFake()
	return mo
}

// mixerDevice renders a mixer on the device, and moves it to the fake
// output as the device fails, as Chrome's audio service does.
type mixerDevice struct {
	r         *Runtime
	mo        *mixerOut
	startFake func()
}

func (d *mixerDevice) Render(out []float32, delay time.Duration, at time.Time) {
	d.mo.m.Render(out, delay, at)
}

func (d *mixerDevice) Failed(error) {
	d.r.toMail(func() {
		mo := d.mo
		if mo.failed || mo.refs == 0 {
			return
		}
		mo.failed = true
		mo.stream.Close()
		mo.stream = nil
		d.startFake()
	})
}

// returnMixer is ReturnMixer: the last input gone, the mixer goes.
func (r *Runtime) returnMixer(mo *mixerOut) {
	if mo.refs--; mo.refs > 0 {
		return
	}
	for p, m := range r.audio.mixers {
		if m == mo {
			delete(r.audio.mixers, p)
		}
	}
	if mo.stream != nil {
		mo.stream.Close()
		mo.stream = nil
	}
}

// newElementAudio is the renderer of the first audio track of mf, as
// RendererImpl makes it for the stream the demuxer gives, with its
// sinks; nil where no decoder here decodes it. That of a file arriving
// plays its frames as they are demuxed.
func (r *Runtime) newElementAudio(mf *mediaFile, volume float32, report wjs.Value) *elementAudio {
	f := mf.f
	ti := slices.IndexFunc(f.Tracks, func(t media.Track) bool { return t.Kind == media.Audio && t.Codec.Plays() })
	if ti < 0 {
		return nil
	}
	hw, dev := r.outputParams()
	ea := &elementAudio{r: r, report: report, fake: dev == nil, net: mf.net}
	more := mf.net != nil && !mf.net.p.Done
	e, err := audio.NewElementRenderer(f, ti, more, hw, r.mediaClock(dev), ea.notify)
	if err != nil {
		return nil
	}
	ea.e = e
	p := e.Params()
	var mo *mixerOut
	sink := audio.NewMixerInput(e, func() *audio.Mixer {
		mo = r.mixer(p)
		return mo.m
	}, func(*audio.Mixer) { r.returnMixer(mo) })
	bus := make([][]float32, p.Channels)
	for c := range bus {
		bus[c] = make([]float32, p.Frames)
	}
	null := &nullSink{bus: bus, s: &fakeStream{r: r, p: p, null: true}}
	null.s.render = func(delay time.Duration, _ time.Time) { e.Render(bus, delay) }
	// The element's volume is the player's before its pipeline starts,
	// which SetVolume only keeps; InitializeSink gives it the sink.
	ea.provider = audio.NewSourceProvider(e, sink)
	e.SetVolume(volume)
	ea.provider.SetVolume(volume)
	e.SetSinks(ea.provider, null)
	e.StartPlaying()
	if ea.net != nil {
		ea.net.listen(ea)
		return ea
	}
	e.StartTicking()
	return ea
}

// notify tells playback.js, on the page's goroutine, that the audio
// played to its end or failed to decode.
func (ea *elementAudio) notify(ended bool, err error) {
	task := func() {
		if ea.e == nil {
			return
		}
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		ea.r.call(ea.report, ea.r.val(ended), ea.r.val(msg))
	}
	if ea.fake {
		ea.r.queueTask(task)
		return
	}
	ea.r.toMail(task)
}

// free stops the renderer for good, and takes it from the node that took
// its audio.
func (ea *elementAudio) free() {
	h := &ea.r.audio
	h.mu.Lock()
	if ea.node != nil {
		ea.node.DropElementProvider(ea.provider)
	}
	h.mu.Unlock()
	ea.e.Stop()
	ea.e = nil
	if ea.net != nil && ea.net.ea == ea {
		ea.net.ea = nil
	}
}

// elementAudioHost gives playback.js media elements' audio renderers.
func (r *Runtime) elementAudioHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	h := &r.audio
	none := wjs.Value{}
	num := func(c wjs.FunctionCall, i int) float64 {
		f, _ := c.Argument(i).ToNumber()
		return f
	}
	el := func(c wjs.FunctionCall) *audio.ElementRenderer {
		if ea := h.elements[int(num(c, 0))]; ea != nil {
			return ea.e
		}
		return nil
	}
	secs := func(s float64) time.Duration { return time.Duration(s*1e6) * time.Microsecond }
	// mediaAudio(file, volume, report) is the id of a renderer of the
	// audio of file, a media element's, at volume, 0 for none;
	// report(ended, error) tells of the end of the audio heard and of a
	// failed decode.
	set("mediaAudio", func(c wjs.FunctionCall) (wjs.Value, error) {
		mf := r.media[int(num(c, 0))]
		if mf == nil {
			return r.val(0), nil
		}
		ea := r.newElementAudio(mf, float32(num(c, 1)), c.Argument(2).Keep())
		if ea == nil {
			return r.val(0), nil
		}
		if h.elements == nil {
			h.elements = map[int]*elementAudio{}
		}
		h.elementID++
		h.elements[h.elementID] = ea
		return r.val(h.elementID), nil
	})
	set("mediaAudioFree", func(c wjs.FunctionCall) (wjs.Value, error) {
		id := int(num(c, 0))
		if ea := h.elements[id]; ea != nil {
			delete(h.elements, id)
			ea.free()
		}
		return none, nil
	})
	// mediaAudioClient(id, node, tainted) has MediaElementAudioSourceNode
	// node take the element's audio, as HTMLMediaElement's
	// AudioSourceProviderImpl::SetClient does: the element's sink stops,
	// and the node takes the format in a task, as OnSetFormat is posted.
	set("mediaAudioClient", func(c wjs.FunctionCall) (wjs.Value, error) {
		ea := h.elements[int(num(c, 0))]
		h.mu.Lock()
		n, _ := h.objs[int(num(c, 1))].(*audio.Node)
		if ea != nil && n != nil {
			ea.node = n
			n.SetElementProvider(ea.provider)
		}
		h.mu.Unlock()
		if ea == nil || n == nil {
			return none, nil
		}
		channels, rate := ea.provider.SetClient()
		tainted := c.Argument(2).ToBoolean()
		r.queueTask(func() {
			h.mu.Lock()
			n.SetElementFormat(channels, float32(rate), tainted)
			h.mu.Unlock()
		})
		return none, nil
	})
	set("mediaAudioRate", func(c wjs.FunctionCall) (wjs.Value, error) {
		if e := el(c); e != nil {
			e.SetPlaybackRate(num(c, 1))
		}
		return none, nil
	})
	set("mediaAudioSeek", func(c wjs.FunctionCall) (wjs.Value, error) {
		if e := el(c); e != nil {
			e.Seek(secs(num(c, 1)))
		}
		return none, nil
	})
	set("mediaAudioVolume", func(c wjs.FunctionCall) (wjs.Value, error) {
		if e := el(c); e != nil {
			e.SetVolume(float32(num(c, 1)))
		}
		return none, nil
	})
	set("mediaAudioPitch", func(c wjs.FunctionCall) (wjs.Value, error) {
		if e := el(c); e != nil {
			e.SetPreservesPitch(c.Argument(1).ToBoolean())
		}
		return none, nil
	})
	// mediaAudioTime is where the audio heard is, in seconds.
	set("mediaAudioTime", func(c wjs.FunctionCall) (wjs.Value, error) {
		if e := el(c); e != nil {
			return r.val(e.CurrentMediaTime().Seconds()), nil
		}
		return r.val(0), nil
	})
}

// closeElements stops the page's media elements' audio and its mixers.
func (h *audioHandles) closeElements() {
	for id, ea := range h.elements {
		delete(h.elements, id)
		ea.free()
	}
	for p, mo := range h.mixers {
		delete(h.mixers, p)
		if mo.stream != nil {
			mo.stream.Close()
		}
	}
}
