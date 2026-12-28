package js

import "testing"

// TestScriptProcessorChrome fires ScriptProcessorNodes' audioprocess
// events on an OfflineAudioContext and on Chrome's fake output: buffer
// sizes, the double buffering, playbackTime, the buffers the events give
// and the output a buffer later.
func TestScriptProcessorChrome(t *testing.T) { chromeDrive(t, "scriptprocessor") }

// TestMediaStreamAudioChrome carries a MediaStreamAudioDestinationNode's
// audio to MediaStreamAudioSourceNodes of its stream, in its context to
// the frame Chrome's FIFOs give, through a disabled clone of its track,
// and to another context, at its rate or another.
func TestMediaStreamAudioChrome(t *testing.T) { chromeDrive(t, "mediastreamaudio") }
