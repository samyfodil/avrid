package audio

import (
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/samyfodil/avrid/media"
)

// rampWAV is a WAV of frames 16-bit stereo frames at rate, each sample
// telling its frame and channel apart.
func rampWAV(frames, rate int) []byte {
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt ")
	b = binary.LittleEndian.AppendUint32(b, 16)
	for _, v := range []uint16{1, 2} {
		b = binary.LittleEndian.AppendUint16(b, v)
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(rate))
	b = binary.LittleEndian.AppendUint32(b, uint32(rate*4))
	b = binary.LittleEndian.AppendUint16(b, 4)
	b = binary.LittleEndian.AppendUint16(b, 16)
	b = append(b, "data"...)
	b = binary.LittleEndian.AppendUint32(b, uint32(frames*4))
	for i := range frames {
		b = binary.LittleEndian.AppendUint16(b, uint16(int16(i%20000)))
		b = binary.LittleEndian.AppendUint16(b, uint16(-int16(i%20000)))
	}
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

type stubSink struct{ plays, pauses int }

func (s *stubSink) Start()            {}
func (s *stubSink) Play()             { s.plays++ }
func (s *stubSink) Pause()            { s.pauses++ }
func (s *stubSink) Stop()             {}
func (s *stubSink) SetVolume(float32) {}

// TestElementRenderer plays a WAV through a mixer as Chrome's fake output
// asks for it, 1024 frames a buffer two buffers late: the samples, faded
// in over 5 ms; the media time, which waits out the delay; the end, told
// once its last frame is heard; and no allocation per buffer.
func TestElementRenderer(t *testing.T) {
	const rate, frames, buf = 44100, 30000, 1024
	f, err := media.Open(rampWAV(frames, rate))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(0, 0)
	now := func() time.Time { return clock }
	ends := 0
	e, err := NewElementRenderer(f, 0, FakeParams, now, func(ended bool, err error) {
		if err != nil {
			t.Error(err)
		}
		if ended {
			ends++
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if p := e.Params(); p != (Params{Rate: rate, Channels: 2, Frames: 882}) {
		t.Fatalf("params %+v", p)
	}
	plays := 0
	m := NewMixer(Params{Rate: rate, Channels: 2, Frames: buf}, now, func() { plays++ }, func() {})
	e.SetSinks(NewMixerInput(e, func() *Mixer { return m }, func(*Mixer) {}), &stubSink{})
	e.StartPlaying()
	e.StartTicking()
	e.SetPlaybackRate(1)
	out := make([]float32, buf*2)
	delay := framesToTime(2*buf, rate)
	render := func() {
		m.Render(out, delay, clock)
		clock = clock.Add(framesToTime(buf, rate))
	}
	render()
	fade := int(math.Round(0.005 * rate))
	for i := range buf {
		l, r := s16Float(int16(i%20000)), s16Float(-int16(i%20000))
		if i < fade {
			l *= float32(i) * (1 / float32(fade))
			r *= float32(i) * (1 / float32(fade))
		}
		if out[2*i] != l || out[2*i+1] != r {
			t.Fatalf("frame %d: %v %v, want %v %v", i, out[2*i], out[2*i+1], l, r)
		}
	}
	// The media time waits out the two buffers' delay, as the clock's
	// silence is played out.
	for k := 2; k <= 4; k++ {
		m.Render(out, delay, clock)
		want := time.Duration(0)
		if k == 4 {
			want = time.Duration(math.Round(1024e6/rate)) * time.Microsecond
		}
		if ct := e.CurrentMediaTime(); ct != want {
			t.Fatalf("time %v at buffer %d, want %v", ct, k, want)
		}
		clock = clock.Add(framesToTime(buf, rate))
	}
	if n := testing.AllocsPerRun(10, render); n != 0 {
		t.Errorf("%v allocations per buffer", n)
	}
	got := 4 + 11
	for ends == 0 && got < 100 {
		render()
		got++
	}
	// The last frame is written in buffer 30, the end found in 31, and
	// heard two buffers on.
	if ends != 1 || got != 33 {
		t.Errorf("ended %d times after %d buffers, want once after 33", ends, got)
	}
	if ct := e.CurrentMediaTime(); ct < framesToTime(frames, rate) {
		t.Errorf("time %v at the end, before %v", ct, framesToTime(frames, rate))
	}
	render()
	if ends != 1 {
		t.Errorf("ended %d times", ends)
	}
}
