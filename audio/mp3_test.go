package audio

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/media"
)

// chromeRef is a line of a chrome.txt: what Chrome's decodeAudioData gave
// for a file at a context rate.
type chromeRef struct {
	file          string
	rate          float32
	length, chans int
	hash          string
	bits1, bits2  uint32
	err           bool
}

func readChromeRefs(t *testing.T, path string) []chromeRef {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var refs []chromeRef
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		w := strings.Fields(sc.Text())
		if len(w) == 0 || strings.HasPrefix(w[0], "#") {
			continue
		}
		rate, _ := strconv.Atoi(w[1])
		r := chromeRef{file: w[0], rate: float32(rate)}
		if w[2] == "error" {
			r.err = true
		} else {
			r.length, _ = strconv.Atoi(w[2])
			r.chans, _ = strconv.Atoi(w[3])
			r.hash = w[4]
			b1, _ := strconv.ParseUint(w[5], 16, 32)
			b2, _ := strconv.ParseUint(w[6], 16, 32)
			r.bits1, r.bits2 = uint32(b1), uint32(b2)
		}
		refs = append(refs, r)
	}
	return refs
}

func checkChromeRef(t *testing.T, r chromeRef, b *Buffer, ok bool) {
	t.Helper()
	if r.err || !ok {
		if r.err != !ok {
			t.Errorf("%s: decoded %v, Chrome %v", r.file, ok, !r.err)
		}
		return
	}
	if len(b.Data) != r.chans || len(b.Data[0]) != r.length {
		t.Errorf("%s: %d channels of %d, Chrome %d of %d", r.file, len(b.Data), len(b.Data[0]), r.chans, r.length)
		return
	}
	h := sha256.New()
	var buf [4]byte
	for _, c := range b.Data {
		for _, v := range c {
			binary.LittleEndian.PutUint32(buf[:], math.Float32bits(v))
			h.Write(buf[:])
		}
	}
	got := hex.EncodeToString(h.Sum(nil))[:32]
	s1, s2 := math.Float32bits(b.Data[0][r.length/3]), math.Float32bits(b.Data[r.chans-1][2*r.length/3])
	if got != r.hash || s1 != r.bits1 || s2 != r.bits2 {
		t.Errorf("%s: hash %s samples %08x %08x, Chrome %s %08x %08x", r.file, got, s1, s2, r.hash, r.bits1, r.bits2)
	}
}

// TestMP3Chrome decodes MP3 files as Chrome does, sample for sample. The
// files in testdata/mp3 are libmp3lame, libshine and libtwolame encodes
// and streams made from them or from random bits: layer III frames of
// every version, mode and block type, intensity stereo turned on in
// joint stereo frames, layers II and I in a layer III stream, a change
// of rate and of channels, flipped bits, ID3v1 and APE tags, and a
// frame cut short at the end.
func TestMP3Chrome(t *testing.T) {
	for _, r := range readChromeRefs(t, "testdata/mp3/chrome.txt") {
		data, err := os.ReadFile("testdata/" + r.file)
		if err != nil {
			t.Fatal(err)
		}
		b, ok := Decode(data, r.rate)
		checkChromeRef(t, r, b, ok)
	}
}

// TestMP3DecoderAllocs checks the decoder allocates nothing a packet once
// its buffers have grown.
func TestMP3DecoderAllocs(t *testing.T) {
	data, err := os.ReadFile("testdata/st128.mp3")
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	dec, _, err := NewPacketDecoder(&f.Tracks[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, fr := range f.Frames {
		dec.Decode(fr.Data)
	}
	i := 0
	if n := testing.AllocsPerRun(100, func() {
		dec.Decode(f.Frames[i%len(f.Frames)].Data)
		i++
	}); n != 0 {
		t.Errorf("%v allocations a packet", n)
	}
}

// FuzzDecodeCompressed checks broken files never panic.
func FuzzDecodeCompressed(f *testing.F) {
	for _, r := range []string{"st128.mp3", "mp3/r1.mp3", "mp3/mix.mp3", "mp3/is2.mp3"} {
		data, err := os.ReadFile("testdata/" + r)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		Decode(b, 44100)
	})
}
