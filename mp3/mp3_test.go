package mp3

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestTables holds the tables computed in double to those FFmpeg's
// computes with glibc's cbrt, exp2, sin and cos on x86-64, which Chrome
// computes at startup.
func TestTables(t *testing.T) {
	var b strings.Builder
	line := func(name string, vals ...func(func(int64))) {
		b.WriteString(name)
		for _, each := range vals {
			each(func(v int64) { fmt.Fprintf(&b, " %d", v) })
		}
		b.WriteString("\n")
	}
	line("t43v", func(f func(int64)) {
		for _, v := range table43Value {
			f(int64(v))
		}
	})
	line("t43e", func(f func(int64)) {
		for _, v := range table43Exp {
			f(int64(v))
		}
	})
	line("expval", func(f func(int64)) {
		for _, r := range expvalTable {
			for _, v := range r {
				f(int64(v))
			}
		}
	})
	line("mdctwin", func(f func(int64)) {
		for _, r := range mdctWin {
			for _, v := range r {
				f(int64(v))
			}
		}
	})
	line("islsf", func(f func(int64)) {
		for _, a := range isTableLSF {
			for _, r := range a {
				for _, v := range r {
					f(int64(v))
				}
			}
		}
	})
	line("sfmult", func(f func(int64)) {
		for _, r := range scaleFactorMult {
			for _, v := range r {
				f(int64(v))
			}
		}
	})
	line("sfmult2", func(f func(int64)) {
		for _, r := range scaleFactorMult2 {
			for _, v := range r {
				f(int64(v))
			}
		}
	})
	sum := sha256.Sum256([]byte(b.String()))
	if got, want := hex.EncodeToString(sum[:]), "267ca15b54a413a74b15ca49d2e1348ee5b329c7e4a028c8ff8e74d6e1b6b55d"; got != want {
		t.Errorf("tables hash %s, want %s", got, want)
	}
}

// TestHuffmanComplete checks every code of the Huffman tables decodes,
// so no lookup gives FFmpeg's -1 for a code it lacks.
func TestHuffmanComplete(t *testing.T) {
	for i, tab := range append(huffVLC[1:], quadVLC[:]...) {
		for j, e := range tab {
			if e.len == 0 {
				t.Errorf("table %d entry %d has no code", i, j)
			}
		}
	}
}

func testFrames(t testing.TB, path string) [][]byte {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var frames [][]byte
	for p := 0; p+4 <= len(data); {
		var d Decoder
		h := uint32(data[p])<<24 | uint32(data[p+1])<<16 | uint32(data[p+2])<<8 | uint32(data[p+3])
		if d.decodeHeader(h) != 0 {
			p++
			continue
		}
		end := min(p+d.frameSize, len(data))
		frames = append(frames, data[p:end])
		p = end
	}
	return frames
}

// TestDecodeAllocs checks decoding allocates nothing once its buffers
// have grown.
func TestDecodeAllocs(t *testing.T) {
	frames := testFrames(t, "../audio/testdata/st128.mp3")
	d := NewDecoder()
	for _, f := range frames {
		d.Decode(f)
	}
	i := 0
	if n := testing.AllocsPerRun(200, func() {
		d.Decode(frames[i%len(frames)])
		i++
	}); n != 0 {
		t.Errorf("%v allocations a packet", n)
	}
}

// FuzzDecode checks broken packets never panic.
func FuzzDecode(f *testing.F) {
	for _, p := range []string{"../audio/testdata/st128.mp3", "../audio/testdata/mp3/r3.mp3", "../audio/testdata/mp3/mix.mp3", "../audio/testdata/mp3/r4.mp3"} {
		for i, fr := range testFrames(f, p) {
			if i%5 == 0 {
				f.Add(fr)
			}
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		d := NewDecoder()
		for len(b) > 0 {
			n := min(len(b), 1+int(b[0])*8)
			d.Decode(b[:n])
			b = b[n:]
		}
	})
}
