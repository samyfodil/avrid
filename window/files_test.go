package window

import (
	"fmt"
	"testing"
)

func TestFileFilter(t *testing.T) {
	for _, c := range []struct{ accept, want string }{
		{"", "[] [] true Accepted files"},
		{"image/*", "[] [image] false Images"},
		{" image/* , .TXT,.txt", "[txt] [image] false Accepted files"},
		{"application/pdf", "[pdf] [] false Accepted files"},
		{"application/x-unknown-thing, .png", "[] [] true Accepted files"},
		{"font/*", "[] [] true Accepted files"},
	} {
		f := fileFilter(c.accept)
		if got := fmt.Sprint(f.exts, " ", f.kinds, " ", f.all(), " ", f.name()); got != c.want {
			t.Errorf("%q: %s, want %s", c.accept, got, c.want)
		}
	}
	if got := fmt.Sprint(fileFilter("video/*,.mp4,.x").allExts()); got != "[avi m4v mkv mov mp4 ogv webm x]" {
		t.Errorf("allExts %s", got)
	}
}
