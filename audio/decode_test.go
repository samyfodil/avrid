package audio

import (
	"os"
	"testing"
)

// TestDecodeHostile feeds Decode files cut short and with bytes changed:
// it may fail, but never panics.
func TestDecodeHostile(t *testing.T) {
	for _, f := range []string{"s16.wav", "s24.wav", "ext.wav", "flac16.flac", "flac24.flac"} {
		data, err := os.ReadFile("../js/testdata/media/decode/" + f)
		if err != nil {
			t.Fatal(err)
		}
		for n := 0; n < len(data); n += 1 + n/16 {
			Decode(data[:n], 48000)
		}
		x := uint32(len(f))
		for range 300 {
			d := append([]byte(nil), data...)
			for range 8 {
				x = x*1103515245 + 12345
				d[int(x>>8)%len(d)] = byte(x >> 24)
			}
			Decode(d, 44100)
		}
	}
}
