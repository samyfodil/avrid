package audio

import (
	"math"
	"runtime"
	"time"
)

// A Latency is an AudioContext's latencyHint: a category, or Seconds for
// LatencyExact.
type Latency struct {
	Category int
	Seconds  float64
}

// The latency categories of AudioContextLatencyCategory, and an exact
// number of seconds.
const (
	LatencyInteractive = iota
	LatencyBalanced
	LatencyPlayback
	LatencyExact
)

// The bounds of a context's callback buffer, media::limits'
// kMinWebAudioBufferSize and kMaxWebAudioBufferSize.
const (
	minBufferFrames = 128
	maxBufferFrames = 8192
)

// GOOS is the system whose AudioLatency rules size buffers. Tests whose
// references Chrome gave on another system set it to that system's.
var GOOS = runtime.GOOS

// BufferFrames is RendererWebAudioDeviceImpl::GetOutputBufferSize: the
// frames of each buffer a context at rate asks of an output of format hw,
// as its latency hint has it.
func BufferFrames(hint Latency, rate int, hw Params) int {
	scale := float32(rate) / float32(hw.Rate)
	lo := minBufferFrames
	if hw.MinFrames != 0 {
		lo = max(minBufferFrames, int(math.Ceil(float64(float32(hw.MinFrames)*scale))))
	}
	hi := maxBufferFrames
	if hw.MaxFrames != 0 {
		hi = min(maxBufferFrames, int(math.Ceil(float64(float32(hw.MaxFrames)*scale))))
	}
	hi = max(lo, hi)
	frames := min(max(int(math.Ceil(float64(float32(hw.Frames)*scale))), lo), hi)
	switch hint.Category {
	case LatencyBalanced:
		return rtcBufferSize(rate, frames)
	case LatencyPlayback:
		return highLatencyBufferSize(rate, frames)
	case LatencyExact:
		return exactBufferSize(hint.Seconds, rate, frames, lo, hi, maxBufferFrames)
	}
	// AudioLatency::GetInteractiveBufferSize, but on Android.
	return frames
}

// rtcBufferSize is AudioLatency::GetRtcBufferSize.
func rtcBufferSize(rate, hw int) int {
	if hw == 0 || GOOS != "windows" {
		return rate / 100
	}
	return hw
}

// highLatencyBufferSize is AudioLatency::GetHighLatencyBufferSize: 20 ms
// rounded up to a power of two, or on Windows to a multiple of the
// preferred size.
func highLatencyBufferSize(rate, preferred int) int {
	twenty := 2.0 * float64(rate) / 100
	if GOOS == "windows" {
		preferred = max(preferred, 1)
		return max(preferred, int(math.Ceil(twenty/float64(preferred)))*preferred)
	}
	v := uint32(twenty) - 1
	v |= v >> 1
	v |= v >> 2
	v |= v >> 4
	v |= v >> 8
	v |= v >> 16
	return max(preferred, int(v+1))
}

// PlaybackFrames is AudioLatency::GetHighLatencyBufferSize: the buffer
// of an output for playback at rate, preferred frames or more, where
// preferred is 0 for none.
func PlaybackFrames(rate, preferred int) int { return highLatencyBufferSize(rate, preferred) }

// exactBufferSize is AudioLatency::GetExactBufferSize.
func exactBufferSize(seconds float64, rate, hw, minHW, maxHW, maxAllowed int) int {
	want := int(math.Round(seconds * float64(rate)))
	if minHW != 0 && want <= minHW {
		return minHW
	}
	if want <= hw {
		return hw
	}
	mult := hw
	if GOOS != "windows" && minHW > 0 {
		mult = minHW
	}
	size := int(math.Ceil(float64(want)/float64(mult))) * mult
	if maxHW != 0 && size >= maxHW {
		size = int(math.Ceil(float64(want)/float64(maxHW))) * maxHW
	}
	top := maxAllowed / mult * mult
	if maxHW != 0 && maxHW <= maxAllowed {
		top = maxAllowed / maxHW * maxHW
	}
	return min(size, top)
}

// fifoFrames is AudioDestination's kFIFOSize.
const fifoFrames = 128 * 128

// A Destination is a realtime context's AudioDestination: it renders the
// context's quanta into the buffers its output stream asks for, through a
// FIFO, and keeps where the output is.
type Destination struct {
	c        *Context
	frames   int
	channels int
	rate     float64

	fifo               [][]float32
	read, write, avail int
	quanta             [][]float32
	elapsed            int

	position, latency float64
	stamp             time.Time
}

// NewDestination is c's destination for an output of channels taking
// buffers of frames.
func NewDestination(c *Context, channels, frames int) *Destination {
	d := &Destination{c: c, frames: frames, channels: channels, rate: float64(c.rate)}
	n := max(fifoFrames, frames+quantum)
	d.fifo = make([][]float32, channels)
	d.quanta = make([][]float32, channels)
	for i := range d.fifo {
		d.fifo[i] = make([]float32, n)
		d.quanta[i] = make([]float32, quantum)
	}
	return d
}

// Frames is the frames of each buffer the destination renders.
func (d *Destination) Frames() int { return d.frames }

// Render is AudioDestination::Render, rendering on the output's thread:
// it pulls the buffer out from the FIFO, then renders the quanta that
// fill the FIFO for the next, as RequestRender does. out interleaves the
// destination's channels.
func (d *Destination) Render(out []float32, delay time.Duration, at time.Time) {
	n, chs, size := d.frames, d.channels, len(d.fifo[0])
	// PushPullFIFO::Pull
	fill := min(d.avail, n)
	for ch, f := range d.fifo {
		for i := range fill {
			out[i*chs+ch] = f[(d.read+i)%size]
		}
	}
	clear(out[fill*chs : n*chs])
	d.read = (d.read + fill) % size
	if n > fill {
		d.write = d.read
	}
	d.avail -= fill
	render := 0
	if n > d.avail {
		render = n - d.avail
	}
	delay = (delay + d.framesTime(n)).Truncate(time.Microsecond)
	// RequestRender
	d.latency = delay.Seconds()
	d.stamp = at
	pos := float64(d.elapsed)/d.rate - delay.Seconds()
	for pushed := 0; pushed < render; pushed += quantum {
		pos = max(pos, 0)
		d.c.preRender()
		// AudioContext::HandlePreRenderTasks keeps the position no later
		// than currentTime.
		d.position = min(pos, d.c.CurrentTime())
		d.c.renderQuantum(d.quanta, 0, quantum)
		for ch, f := range d.fifo {
			q := d.quanta[ch]
			for i := range quantum {
				f[(d.write+i)%size] = q[i]
			}
		}
		d.write = (d.write + quantum) % size
		d.avail += quantum
	}
	d.elapsed += n
}

func (d *Destination) framesTime(n int) time.Duration {
	return time.Duration(float64(n) / d.rate * float64(time.Second))
}

// Position is where the output is, as AudioContext's output_position_
// has it: the context time playing at at, and the latency of the output.
func (d *Destination) Position() (contextTime float64, at time.Time, latency float64) {
	return d.position, d.stamp, d.latency
}
