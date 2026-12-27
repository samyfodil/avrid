package audio

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"os"
	"testing"

	"github.com/samyfodil/avrid/media"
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

// samplesDecoder decodes a packet into silence of the length n gives it.
type samplesDecoder struct {
	n   func([]byte) int
	out [][]float32
}

func (d *samplesDecoder) Decode(p []byte) ([][]float32, error) {
	for c := range d.out {
		d.out[c] = make([]float32, d.n(p))
	}
	return d.out, nil
}

func (d *samplesDecoder) Reset() {}

// opusSamples is how many samples Opus packet p holds, by its TOC byte.
func opusSamples(p []byte) int {
	c := int(p[0] >> 3)
	size := 120 << (c & 3)
	switch {
	case c < 12:
		size = max(480, 960*(c&3))
	case c < 16:
		size = 480 << (c & 1)
	}
	switch p[0] & 3 {
	case 1, 2:
		return 2 * size
	case 3:
		return int(p[1]&63) * size
	}
	return size
}

// TestTrimsChrome decodes files into silence of their packets' lengths,
// and checks what the trims their demuxers give leave against the
// lengths of Chrome 143's decodeAudioData: LAME's delay and padding in
// MP3 files, Ogg Opus's pre-skip and end trimming, WebM's
// DiscardPadding, and the MP3 packets AudioFileReader drops. Chrome
// rejects one.mp3, a single frame, and free.mp3, of free format.
func TestTrimsChrome(t *testing.T) {
	mp3 := func(n int) func([]byte) int { return func([]byte) int { return n } }
	for _, c := range []struct {
		name   string
		n      func([]byte) int
		skip   int
		length int
	}{
		{"st128.mp3", mp3(1152), 0, 26460},
		{"m22.mp3", mp3(576), 0, 13230},
		{"s8.mp3", mp3(576), 0, 4800},
		{"noxing.mp3", mp3(1152), 0, 14976},
		{"short.mp3", mp3(1152), 0, 542},
		{"cut.mp3", mp3(1152), 0, 1199},
		{"two.mp3", mp3(1152), 0, 2304},
		{"junk.mp3", mp3(1152), 0, 13824},
		{"one.mp3", mp3(1152), 0, 0},
		{"free.mp3", mp3(1152), 0, 0},
		{"st.opus", opusSamples, 312, 28800},
		{"short.opus", opusSamples, 312, 17760},
		{"stopus.webm", opusSamples, 312, 28800},
	} {
		b, err := os.ReadFile("testdata/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := media.Open(b)
		if err != nil {
			if c.length != 0 {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		tr := f.Tracks[0]
		d := &samplesDecoder{n: c.n, out: make([][]float32, tr.Channels)}
		out, _, ok := decodeTrack(f, 0, d, DecoderConfig{Rate: tr.Rate, Channels: tr.Channels, Skip: c.skip})
		if !ok || len(out[0]) != c.length {
			t.Errorf("%s: %d samples, want %d", c.name, len(out[0]), c.length)
		}
	}
}

// TestOpusChrome checks decodeAudioData's samples of Opus files against
// Chrome 143's: planar float32, hashed.
func TestOpusChrome(t *testing.T) {
	for _, c := range []struct {
		name string
		n    int
		hash uint32
	}{
		{"st.opus", 57600, 0xd3f3c96b},
		{"short.opus", 17760, 0xa0596db6},
		{"stopus.webm", 57600, 0xd3f3c96b},
	} {
		b, err := os.ReadFile("testdata/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		buf, ok := Decode(b, 48000)
		if !ok {
			t.Errorf("%s: not decoded", c.name)
			continue
		}
		h := fnv.New32a()
		var w [4]byte
		n := 0
		for _, ch := range buf.Data {
			for _, v := range ch {
				binary.LittleEndian.PutUint32(w[:], math.Float32bits(v))
				h.Write(w[:])
				n++
			}
		}
		if n != c.n || h.Sum32() != c.hash {
			t.Errorf("%s: %d samples hashing to %08x, want %d and %08x", c.name, n, h.Sum32(), c.n, c.hash)
		}
	}
}
