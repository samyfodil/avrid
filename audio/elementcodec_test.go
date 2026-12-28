package audio

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/media"
)

// playElement plays clip data through an ElementRenderer to an output
// with hw's channels, 128 frames a render as createMediaElementSource
// pulls them, till it ends: the frames from the first that is not silent
// to the last.
func playElement(t *testing.T, data []byte, hw Params) [][]float32 {
	t.Helper()
	f, err := media.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	ti := slices.IndexFunc(f.Tracks, func(t media.Track) bool { return t.Kind == media.Audio })
	clock := time.Unix(0, 0)
	ended := false
	e, err := NewElementRenderer(f, ti, false, hw, func() time.Time { return clock }, func(end bool, err error) {
		if err != nil {
			t.Error(err)
		}
		ended = ended || end
	})
	if err != nil {
		t.Fatal(err)
	}
	e.SetSinks(&stubSink{}, &stubSink{})
	e.StartPlaying()
	e.StartTicking()
	e.SetPlaybackRate(1)
	p := e.Params()
	out := make([][]float32, p.Channels)
	bus := newPlanes(p.Channels, 128)
	for i := 0; !ended && i < 100000; i++ {
		n := e.Render(bus, 0)
		for c := range out {
			clear(bus[c][n:])
			out[c] = append(out[c], bus[c]...)
		}
		clock = clock.Add(framesToTime(128, p.Rate))
	}
	if !ended {
		t.Fatal("never ended")
	}
	first, last := len(out[0]), -1
	for i := range out[0] {
		for c := range out {
			if out[c][i] != 0 {
				first, last = min(first, i), i
				break
			}
		}
	}
	for c := range out {
		out[c] = out[c][first : last+1]
	}
	return out
}

// TestElementCodecsChrome plays a clip of each codec and container an
// element plays, through the decoder, AudioDiscardHelper's trims and the
// renderer's queue, to Chrome 143's samples from createMediaElementSource:
// every frame is equal.
func TestElementCodecsChrome(t *testing.T) {
	ref, err := os.ReadFile("testdata/element.txt")
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(bytes.NewReader(ref))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		t.Run(f[0], func(t *testing.T) {
			data, err := os.ReadFile(f[0])
			if err != nil {
				t.Fatal(err)
			}
			got := playElement(t, data, FakeParams)
			var b bytes.Buffer
			for _, c := range got {
				binary.Write(&b, binary.LittleEndian, c)
			}
			rate, _ := strconv.Atoi(f[1])
			if s := fmt.Sprintf("%d %d %d %x", rate, len(got), len(got[0]), sha256.Sum256(b.Bytes())); s != strings.Join(f[1:], " ") {
				t.Errorf("got %s\nwant %s", s, strings.Join(f[1:], " "))
			}
		})
	}
}

// TestElementOpusMonoOutput decodes stereo Opus for a mono output with
// phase inversion off, as FFmpegAudioDecoder opens libopus for one.
func TestElementOpusMonoOutput(t *testing.T) {
	data, err := os.ReadFile("testdata/st.opus")
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	stereo, _, err := newPlaybackDecoder(f, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	mono, _, _ := newPlaybackDecoder(f, 0, 1)
	want, _, _ := openOpus(&f.Tracks[0])
	want.DisablePhaseInversion(true)
	differ := false
	for _, fr := range f.Frames {
		s, err := stereo.Decode(fr.Data)
		if err != nil {
			t.Fatal(err)
		}
		s = [][]float32{slices.Clone(s[0]), slices.Clone(s[1])}
		m, _ := mono.Decode(fr.Data)
		w, _ := want.DecodeFloat(fr.Data)
		for c := range w {
			if !slices.Equal(m[c], w[c]) {
				t.Fatalf("packet at %d: channel %d differs from libopus without phase inversion", fr.PTS, c)
			}
			differ = differ || !slices.Equal(m[c], s[c])
		}
	}
	if !differ {
		t.Error("a mono output decodes as a stereo one")
	}
}

// failingDecoder fails packet partial after half its frames, and packet
// fatal before any.
type failingDecoder struct {
	PacketDecoder
	n, partial, fatal int
}

func (d *failingDecoder) Decode(pkt []byte) ([][]float32, error) {
	d.n++
	planes, err := d.PacketDecoder.Decode(pkt)
	switch d.n - 1 {
	case d.partial:
		for c := range planes {
			planes[c] = planes[c][:len(planes[c])/2]
		}
		return planes, ErrDecode
	case d.fatal:
		return nil, ErrDecode
	}
	return planes, err
}

// TestElementDecodeErrors goes on past a packet that fails after it gave
// frames, as FFmpegDecodingLoop does for avcodec_receive_frame's error,
// and stops at one that fails before, as avcodec_send_packet's error
// fails FFmpegAudioDecoder.
func TestElementDecodeErrors(t *testing.T) {
	f, err := media.Open(rampWAV(20000, 44100))
	if err != nil {
		t.Fatal(err)
	}
	var sizes []int
	for _, fr := range f.Frames {
		sizes = append(sizes, len(fr.Data)/4)
	}
	if len(sizes) < 4 {
		t.Fatalf("%d packets", len(sizes))
	}
	clock := time.Unix(0, 0)
	var errs []error
	e, err := NewElementRenderer(f, 0, false, FakeParams, func() time.Time { return clock }, func(_ bool, err error) {
		errs = append(errs, err)
	})
	if err != nil {
		t.Fatal(err)
	}
	e.dec = &failingDecoder{PacketDecoder: e.dec, partial: 1, fatal: 3}
	e.SetSinks(&stubSink{}, &stubSink{})
	e.StartPlaying()
	e.StartTicking()
	e.SetPlaybackRate(1)
	bus := newPlanes(2, 128)
	got := 0
	for range 1000 {
		got += e.Render(bus, 0)
		clock = clock.Add(framesToTime(128, 44100))
	}
	if want := sizes[0] + sizes[1]/2 + sizes[2]; got != want {
		t.Errorf("%d frames, want %d", got, want)
	}
	if !slices.Contains(errs, ErrDecode) {
		t.Errorf("notes %v, want ErrDecode", errs)
	}
}
