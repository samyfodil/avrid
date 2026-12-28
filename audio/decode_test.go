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

// TestTrimsAACChrome decodes MP4 and ADTS files into silence of their
// packets' lengths, 1024 samples for AAC and 2048 for HE-AAC at twice the
// track's rate, and checks the lengths left against Chrome 143's
// decodeAudioData: edit lists as mov_fix_index applies them (frames
// before or between edits decoded and dropped, the start of the first
// skipped, frames past an edit's end left out), iTunSMPB's encoder delay,
// and AudioFileReader shortening AAC frames to their packets' durations.
// The lavf files are FFmpeg's, the itun, he and apple ones Apple's
// afconvert's; edit1500, edits2, editend and opusedit have edit lists
// written by hand, itunedit one besides its iTunSMPB.
func TestTrimsAACChrome(t *testing.T) {
	fixed := func(n int) func([]byte) int { return func([]byte) int { return n } }
	for _, c := range []struct {
		name   string
		n      func([]byte) int
		rate   int // the decoder's, if not the track's
		skip   int
		length int
	}{
		{"lavf44m.m4a", fixed(1024), 0, 0, 5000},
		{"lavf48s.m4a", fixed(1024), 0, 0, 7777},
		{"lavf22m.m4a", fixed(1024), 0, 0, 3333},
		{"tiny.m4a", fixed(1024), 0, 0, 500},
		{"noedit.m4a", fixed(1024), 0, 0, 6024},
		{"frag.m4a", fixed(1024), 0, 0, 6024},
		{"empty.m4a", fixed(1024), 0, 0, 10024},
		{"edit1500.m4a", fixed(1024), 0, 0, 3620},
		{"edits2.m4a", fixed(1024), 0, 0, 4048},
		{"editend.m4a", fixed(1024), 0, 0, 3072},
		{"adts.aac", fixed(1024), 0, 0, 7168},
		{"itun44m.m4a", fixed(1024), 0, 0, 5056},
		{"itun48s.m4a", fixed(1024), 0, 0, 8128},
		{"itun22m.m4a", fixed(1024), 0, 0, 4032},
		{"itunedit.m4a", fixed(1024), 0, 0, 4032},
		{"apple.mp4", fixed(1024), 0, 0, 9152},
		{"he44s.m4a", fixed(2048), 44100, 0, 12224},
		{"he48s.m4a", fixed(2048), 48000, 0, 12224},
		{"he22m.m4a", fixed(2048), 22050, 0, 8128},
		{"heapple.mp4", fixed(2048), 44100, 0, 10112},
		{"opus.mp4", opusSamples, 0, 312, 8328},
		{"opusedit.mp4", opusSamples, 0, 312, 6680},
	} {
		b, err := os.ReadFile("testdata/" + c.name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := media.Open(b)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		tr := f.Tracks[0]
		rate := tr.Rate
		if c.rate != 0 {
			rate = c.rate
		}
		d := &samplesDecoder{n: c.n, out: make([][]float32, tr.Channels)}
		out, _, ok := decodeTrack(f, 0, d, DecoderConfig{Rate: rate, Channels: tr.Channels, Skip: c.skip})
		if !ok || len(out[0]) != c.length {
			t.Errorf("%s: %d samples, want %d", c.name, len(out[0]), c.length)
		}
	}
}

// skipDecoder decodes packet p, which holds its index, into silence of
// n[p[0]] samples, 1024 if not given, and sets the decoder's skip to
// skips[p[0]] if given, as FFmpeg's aac decoder sets one on a libfaac
// fill element.
type skipDecoder struct {
	n, skips map[byte]int
	skip     int
	set      bool
	out      [][]float32
}

func (d *skipDecoder) Decode(p []byte) ([][]float32, error) {
	d.skip, d.set = d.skips[p[0]]
	n, ok := d.n[p[0]]
	if !ok {
		n = 1024
	}
	if n == 0 {
		return nil, nil
	}
	d.out[0] = make([]float32, n)
	return d.out, nil
}

func (d *skipDecoder) Reset() {}

func (d *skipDecoder) decoderSkip() (int, bool) { return d.skip, d.set }

// TestDecoderSkip checks that a skip the decoder sets while decoding a
// packet takes the place of the one left, and that the packet's trims
// take the place of it, as discard_samples reads them after the decoder
// ran: also when the packet gives no samples, and so no frame for
// discard_samples to trim.
func TestDecoderSkip(t *testing.T) {
	for _, c := range []struct {
		name     string
		n, skips map[byte]int
		trim     int // the first packet's skip, if above 0
		length   int
	}{
		{"skip", nil, map[byte]int{0: 1024}, 0, 3 * 1024},
		{"replaced", nil, map[byte]int{1: 100}, 1500, 2*1024 + 924},
		{"overridden", nil, map[byte]int{0: 1024}, 100, 4*1024 - 100},
		{"no frame", map[byte]int{0: 0}, map[byte]int{0: 1500}, 0, 1024 + 548},
	} {
		f := &media.File{Tracks: []media.Track{{Kind: media.Audio, Codec: media.MPEG4AAC, Rate: 44100, Channels: 1}}}
		for i := range 4 {
			f.Frames = append(f.Frames, media.Frame{Data: []byte{byte(i)}})
		}
		if c.trim > 0 {
			f.Frames[0].Trim, f.Frames[0].Skip = true, uint32(c.trim)
		}
		d := &skipDecoder{n: c.n, skips: c.skips, out: make([][]float32, 1)}
		out, _, ok := decodeTrack(f, 0, d, DecoderConfig{Rate: 44100, Channels: 1})
		if !ok || len(out[0]) != c.length {
			t.Errorf("%s: %d samples, want %d", c.name, len(out[0]), c.length)
		}
	}
}

// TestDecodeFLACContainers rejects FLAC in Ogg, MP4 and Matroska, which
// crash Chrome's renderer, though elements play them.
func TestDecodeFLACContainers(t *testing.T) {
	for _, f := range []string{"../js/testdata/media/audio/a.oga", "testdata/flac.mp4", "testdata/flac.mka"} {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := Decode(data, 44100); ok {
			t.Errorf("%s decoded", f)
		}
	}
}
