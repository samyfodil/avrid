package audio

import (
	"math"
	"sync"
	"time"
)

// mixerPauseDelay is kPauseDelay: how long a mixer's output plays on
// with no input playing.
const mixerPauseDelay = 10 * time.Second

// fadeIn is kFadeInDuration, over which an input that starts to play
// fades in.
const fadeIn = 5 * time.Millisecond

// Mixer is Chrome's AudioRendererMixer: the output that media elements
// whose audio has one format play to, adding up what each renders at
// its volume. It renders an output's buffers; its output pauses once no
// input has played for 10 s, and plays again as one does.
type Mixer struct {
	mu       sync.Mutex
	p        Params
	now      func() time.Time
	inputs   []*MixerInput
	bus, in  [][]float32
	lastPlay time.Time
	playing  bool
	// play starts its output; pause stops it, called from Render, so it
	// must not wait for Render to return.
	play, pause func()
}

// NewMixer returns a mixer of format p, timed by now, whose output is
// playing. play and pause start and stop the output.
func NewMixer(p Params, now func() time.Time, play, pause func()) *Mixer {
	m := &Mixer{p: p, now: now, lastPlay: now(), playing: true, play: play, pause: pause}
	m.bus, m.in = make([][]float32, p.Channels), make([][]float32, p.Channels)
	for c := range m.bus {
		m.bus[c], m.in[c] = make([]float32, p.Frames), make([]float32, p.Frames)
	}
	return m
}

// Playing is whether its output should be playing.
func (m *Mixer) Playing() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.playing
}

// Render renders a buffer of its output, interleaved, as Render and its
// AudioConverter do with inputs of the output's format: each renders
// the whole buffer with the output's delay.
func (m *Mixer) Render(out []float32, delay time.Duration, at time.Time) {
	m.mu.Lock()
	now := m.now()
	pause := false
	if len(m.inputs) > 0 {
		m.lastPlay = now
	} else if m.playing && now.Sub(m.lastPlay) >= mixerPauseDelay {
		m.playing, pause = false, true
	}
	frames := int64(math.Round(float64(max(delay, 0).Microseconds()) * float64(m.p.Rate) / 1e6))
	delay = framesToTime(frames, m.p.Rate)
	for c := range m.bus {
		clear(m.bus[c])
	}
	for i, in := range m.inputs {
		dst := m.in
		if i == 0 {
			dst = m.bus
		}
		n := in.r.Render(dst, delay)
		for _, c := range dst {
			clear(c[n:])
		}
		in.fade(dst)
		vol := in.Volume()
		if n == 0 {
			vol = 0
		}
		if i == 0 && vol == 1 {
			continue
		}
		if i == 0 {
			for c := range m.bus {
				copy(m.in[c], m.bus[c])
				clear(m.bus[c])
			}
		}
		if vol > 0 {
			for c := range m.bus {
				for j, v := range m.in[c] {
					m.bus[c][j] += v * vol
				}
			}
		}
	}
	ch := m.p.Channels
	for c, s := range m.bus {
		for j, v := range s {
			out[j*ch+c] = v
		}
	}
	m.mu.Unlock()
	if pause {
		m.pause()
	}
}

// Failed is the output's failure, which the mixer's owner handles.
func (m *Mixer) Failed(error) {}

func (m *Mixer) add(in *MixerInput) {
	m.mu.Lock()
	play := !m.playing
	if play {
		m.playing, m.lastPlay = true, m.now()
	}
	m.inputs = append(m.inputs, in)
	m.mu.Unlock()
	if play {
		m.play()
	}
}

func (m *Mixer) remove(in *MixerInput) {
	m.mu.Lock()
	for i, x := range m.inputs {
		if x == in {
			m.inputs = append(m.inputs[:i], m.inputs[i+1:]...)
			break
		}
	}
	m.mu.Unlock()
}

// MixerInput is AudioRendererMixerInput: an element renderer's sink,
// which plays it to the mixer a pool gives it as it starts.
type MixerInput struct {
	r       *ElementRenderer
	get     func() *Mixer
	put     func(*Mixer)
	m       *Mixer
	playing bool
	// Guarded by the mixer's lock: the volume and the fade in left.
	volume          float32
	fadeLeft, fades int
}

// NewMixerInput returns r's sink, which takes its mixer from get as it
// starts and gives it back to put as it stops.
func NewMixerInput(r *ElementRenderer, get func() *Mixer, put func(*Mixer)) *MixerInput {
	return &MixerInput{r: r, get: get, put: put, volume: 1,
		fades: int(math.Round(fadeIn.Seconds() * float64(r.p.Rate)))}
}

func (in *MixerInput) Start() {
	if in.m == nil {
		in.m = in.get()
	}
}

func (in *MixerInput) Play() {
	if in.playing || in.m == nil {
		return
	}
	in.m.mu.Lock()
	in.fadeLeft = in.fades
	in.m.mu.Unlock()
	in.m.add(in)
	in.playing = true
}

func (in *MixerInput) Pause() {
	if !in.playing || in.m == nil {
		return
	}
	in.m.remove(in)
	in.playing = false
}

func (in *MixerInput) Stop() {
	in.Pause()
	if in.m != nil {
		in.put(in.m)
		in.m = nil
	}
}

func (in *MixerInput) SetVolume(v float32) {
	if in.m == nil {
		in.volume = v
		return
	}
	in.m.mu.Lock()
	in.volume = v
	in.m.mu.Unlock()
}

// Volume is its volume, read with the mixer's lock held.
func (in *MixerInput) Volume() float32 { return in.volume }

// fade fades in the start of what it plays, as ProvideInput does.
func (in *MixerInput) fade(bus [][]float32) {
	if in.fadeLeft == 0 {
		return
	}
	n := min(in.fadeLeft, len(bus[0]))
	from := in.fades - in.fadeLeft
	step := 1 / float32(in.fades)
	for _, c := range bus {
		for i := range n {
			c[i] *= float32(from+i) * step
		}
	}
	in.fadeLeft -= n
}
