package host

import "github.com/samyfodil/avrid/audio"

// AudioDevice is the machine's default audio output, for
// audio.SetDevice: PulseAudio's native protocol on Linux (which PipeWire
// serves too), CoreAudio on macOS and WASAPI on Windows; nil where there
// is none.
func AudioDevice() audio.Device { return audioDevice() }
