package audio

import (
	"sync/atomic"
	"time"
)

// Params is the format of an output stream, as Chrome's
// media::AudioParameters has it.
type Params struct {
	// Rate is the sample rate, in frames a second.
	Rate int
	// Channels is how many channels a frame interleaves.
	Channels int
	// Frames is how many frames each buffer the stream renders holds.
	Frames int
	// MinFrames and MaxFrames, where not 0, bound the buffer sizes the
	// device takes, as AudioParameters::HardwareCapabilities does.
	MinFrames, MaxFrames int
}

// FakeParams is AudioParameters::UnavailableDeviceParams, the format
// Chrome's audio plays at where there is no output device: to a fake
// stream, 10 ms buffers at 44.1 kHz.
var FakeParams = Params{Rate: 44100, Channels: 2, Frames: 441}

// A Device is a machine's audio output, which a host sets with SetDevice.
type Device interface {
	// Preferred is the format the default output prefers, as Chrome's
	// AudioManager::GetPreferredOutputStreamParameters gives it on the
	// system, or an error where there is no output.
	Preferred() (Params, error)
	// Open makes a stream to the default output that plays p's format,
	// resampled by the system where p.Rate is not the output's. It
	// renders nothing until started.
	Open(p Params, r Renderer) (Stream, error)
}

// A Renderer gives a Stream what it plays.
type Renderer interface {
	// Render fills out, p.Frames frames of p.Channels interleaved
	// samples, with what plays next; its first frame plays delay after
	// at. A stream calls it on a goroutine or thread of its own, one call
	// at a time; it must not block.
	Render(out []float32, delay time.Duration, at time.Time)
	// Failed tells that the stream failed, as a device that went away
	// does, and renders no more.
	Failed(err error)
}

// A Stream plays what its Renderer renders.
type Stream interface {
	// Start starts rendering, or resumes it after Stop.
	Start() error
	// Stop stops rendering and keeps the stream open: once it returns,
	// Render is not running and is not called again until Start.
	Stop() error
	// Close stops the stream and frees it.
	Close() error
}

var device atomic.Pointer[Device]

// SetDevice has pages play their audio on d; nil leaves them to fake
// streams, as Chrome has where there is no output device.
func SetDevice(d Device) {
	if d == nil {
		device.Store(nil)
		return
	}
	device.Store(&d)
}

// CurrentDevice is the device SetDevice set, or nil.
func CurrentDevice() Device {
	if d := device.Load(); d != nil {
		return *d
	}
	return nil
}
