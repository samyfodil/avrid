package audio

import (
	"bufio"
	"bytes"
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

// brokenVorbis makes the broken files of testdata/vorbis.txt from the
// clips they change: s44k_q4.ogg cut short, and s16k_q1.webm with a
// packet's type bit set, bytes of a packet changed, the end of one
// zeroed, and its setup header changed.
func brokenVorbis(t *testing.T, name string) []byte {
	if name == "b_cut.ogg" {
		b := readTestdata(t, "s44k_q4.ogg")
		return b[:len(b)*3/5]
	}
	b := readTestdata(t, "s16k_q1.webm")
	f, err := media.Open(b)
	if err != nil {
		t.Fatal(err)
	}
	at := func(p []byte) int { return bytes.Index(b, p) }
	c := bytes.Clone(b)
	switch name {
	case "b_type.webm":
		c[at(f.Frames[10].Data)] |= 1
	case "b_mid.webm":
		p := f.Frames[12].Data
		for k := len(p) / 3; k < len(p)/3+6; k++ {
			c[at(p)+k] ^= 0x5a
		}
	case "b_zero.webm":
		p := f.Frames[8].Data
		clear(c[at(p)+len(p)/4 : at(p)+len(p)])
	case "b_setup.webm":
		p := f.Tracks[0].Private
		c[at(p)+len(p)/2] ^= 0xff
	default:
		t.Fatalf("no clip %s", name)
	}
	return c
}

func readTestdata(t *testing.T, name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestVorbisChrome decodes Vorbis files from libvorbis, at q -1 to 10, of
// 1 to 8 channels at 8 to 96 kHz, in Ogg and WebM, and broken ones,
// at their own rates, and checks every sample against Chrome 143's
// decodeAudioData on x86-64: testdata/vorbis.txt holds the length and
// the SHA-256 of each channel's floats it gives, or that it fails.
func TestVorbisChrome(t *testing.T) {
	f, err := os.Open("testdata/vorbis.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		w := strings.Fields(sc.Text())
		name := w[0]
		rate, err := strconv.Atoi(w[1])
		if err != nil {
			t.Fatal(err)
		}
		var data []byte
		if strings.HasPrefix(name, "b_") {
			data = brokenVorbis(t, name)
		} else {
			data = readTestdata(t, name)
		}
		b, ok := Decode(data, float32(rate))
		if w[2] == "error" {
			if ok {
				t.Errorf("%s: decoded, want an error", name)
			}
			continue
		}
		if !ok {
			t.Errorf("%s: failed", name)
			continue
		}
		length, err1 := strconv.Atoi(w[2])
		chans, err2 := strconv.Atoi(w[3])
		if err1 != nil || err2 != nil || len(w) != 4+chans {
			t.Fatalf("bad line %q", sc.Text())
		}
		if len(b.Data) != chans || len(b.Data[0]) != length {
			t.Errorf("%s: %d channels of %d samples, want %d of %d", name, len(b.Data), len(b.Data[0]), chans, length)
			continue
		}
		for c, p := range b.Data {
			h := sha256.New()
			for _, v := range p {
				h.Write(binary.LittleEndian.AppendUint32(nil, math.Float32bits(v)))
			}
			if got := hex.EncodeToString(h.Sum(nil)); got != w[4+c] {
				t.Errorf("%s: channel %d differs from Chrome's", name, c)
			}
		}
	}
}
