package media

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestCanPlayTypeChrome holds CanPlayType to what Chrome 143 answers for
// each type in testdata/canplay.chrome: the type, then video's and
// audio's canPlayType, and IsTypeSupported to MediaSource.isTypeSupported.
func TestCanPlayTypeChrome(t *testing.T) {
	b, err := os.ReadFile("testdata/canplay.chrome")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		f := strings.Split(line, " | ")
		if got := CanPlayType(f[0]).String(); got != f[1] {
			t.Errorf("CanPlayType(%q) = %q, Chrome %q", f[0], got, f[1])
		}
		if got := IsTypeSupported(f[0]); strconv.FormatBool(got) != f[3] {
			t.Errorf("IsTypeSupported(%q) = %v, Chrome %s", f[0], got, f[3])
		}
	}
}

// TestCanPlayHEVC checks HEVC is played where the hardware decodes its
// profile, as Chrome's supported profiles cache has it, and not where it
// does not.
func TestCanPlayHEVC(t *testing.T) {
	main := func(c Codec, profile int) bool { return c == HEVC && profile == 1 }
	for _, c := range []struct {
		typ      string
		hw       Platform
		can, mse bool
	}{
		{`video/mp4; codecs="hvc1.1.6.L93.B0"`, nil, false, false},
		{`video/mp4; codecs="hvc1.1.6.L93.B0"`, main, true, true},
		{`video/mp4; codecs="hev1.1.6.L93.B0, mp4a.40.2"`, main, true, true},
		{`video/mp4; codecs="hvc1.2.4.L120.B0"`, main, false, false},
		{`video/mp4; codecs="hvc1"`, main, false, false},
		{`video/mp4; codecs="hvc1.1.6.X93.B0"`, main, false, false},
		{`video/webm; codecs="hvc1.1.6.L93.B0"`, main, false, false},
	} {
		if got := CanPlayTypeOn(c.typ, c.hw) == Probably; got != c.can {
			t.Errorf("CanPlayTypeOn(%q) probably = %v, want %v", c.typ, got, c.can)
		}
		if got := IsTypeSupportedOn(c.typ, c.hw); got != c.mse {
			t.Errorf("IsTypeSupportedOn(%q) = %v, want %v", c.typ, got, c.mse)
		}
	}
}
