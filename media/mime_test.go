package media

import (
	"os"
	"strings"
	"testing"
)

// TestCanPlayTypeChrome holds CanPlayType to what Chrome 143 answers for
// each type in testdata/canplay.chrome: the type, then video's and
// audio's canPlayType.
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
	}
}
