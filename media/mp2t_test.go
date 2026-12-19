package media

import (
	"os"
	"testing"
)

// TestTSHostile appends MPEG-2 TS streams cut short, with bytes changed
// and in odd pieces: appends may fail, but nothing panics.
func TestTSHostile(t *testing.T) {
	var files [][]byte
	for _, f := range []string{"seg0.ts", "sar.ts", "mp3.ts", "aac.ts", "big.ts"} {
		b, err := os.ReadFile("../js/testdata/media/ts/" + f)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, b)
	}
	const typ = `video/mp2t; codecs="avc1.64000d,mp4a.40.2,mp4a.6B"`
	run := func(b []byte, piece int) {
		d := NewDemuxer()
		sb := d.Add(typ)
		for len(b) > 0 {
			n := min(piece, len(b))
			if !sb.Append(b[:n]).OK {
				return
			}
			b = b[n:]
		}
		sb.Abort()
	}
	x := uint32(1)
	rnd := func() int {
		x = x*1103515245 + 12345
		return int(x >> 8)
	}
	for _, f := range files {
		for n := 0; n < len(f); n += 1 + n/8 {
			run(f[:n], len(f))
		}
		for range 200 {
			b := append([]byte(nil), f...)
			for range 1 + rnd()%12 {
				b[rnd()%len(b)] = byte(rnd())
			}
			run(b, 1+rnd()%4000)
		}
	}
}
