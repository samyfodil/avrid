package webrtc

import (
	"os"
	"strings"
	"testing"
)

func TestSDPRoundTrip(t *testing.T) {
	for _, name := range []string{"chrome-dc-offer.sdp", "chrome-av-offer.sdp"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		s, _, perr := Parse(string(b))
		if perr != nil {
			t.Fatalf("%s: %v", name, perr)
		}
		got := s.Serialize()
		if got != string(b) {
			g, w := strings.Split(got, "\r\n"), strings.Split(string(b), "\r\n")
			for i := range min(len(g), len(w)) {
				if g[i] != w[i] {
					t.Fatalf("%s line %d: got %q want %q", name, i, g[i], w[i])
				}
			}
			t.Fatalf("%s: %d lines, want %d", name, len(g), len(w))
		}
	}
}

func TestSDPErrors(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"garbage", "garbage Expect line: v="},
		{"", " Expect line: v="},
		{"v=0", "v=0 Expect line: v="},
	} {
		_, _, err := Parse(c.in)
		if err == nil || err.Error() != c.want {
			t.Errorf("%q: got %v, want %q", c.in, err, c.want)
		}
	}
}
