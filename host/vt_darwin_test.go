package host

import (
	"path/filepath"
	"testing"

	"github.com/samyfodil/avrid/video"
)

// TestVTResize decodes and plays, on VideoToolbox, clips whose coded size
// changes at a key frame, which the session takes in a new format
// description.
func TestVTResize(t *testing.T) {
	acc := VideoAccelerator()
	if acc == nil {
		t.Skip("no VideoToolbox")
	}
	clips, _ := filepath.Glob("testdata/resize/*.*[4m]")
	if len(clips) == 0 {
		t.Fatal("no clips in testdata/resize")
	}
	for _, clip := range clips {
		decodeClip(t, acc, clip)
	}
	video.SetAccelerator(acc)
	defer video.SetAccelerator(nil)
	for _, clip := range clips {
		playClip(t, acc, clip)
	}
}
