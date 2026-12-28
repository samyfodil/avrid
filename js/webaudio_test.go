package js

import "testing"

// TestScriptProcessorChrome fires ScriptProcessorNodes' audioprocess
// events on an OfflineAudioContext and on Chrome's fake output: buffer
// sizes, the double buffering, playbackTime, the buffers the events give
// and the output a buffer later.
func TestScriptProcessorChrome(t *testing.T) { chromeDrive(t, "scriptprocessor") }
