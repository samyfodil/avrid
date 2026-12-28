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
	e, err := NewElementRenderer(f, 0, false, FakeParams, now, func(ended bool, err error) {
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

// TestElementStream plays a WAV whose packets come as it plays, as
// AudioRendererImpl plays a file still arriving: it has enough once its
// queue holds 200 ms, underflows where the packets run out, every frame
// that came played, doubling its threshold, has enough again once more
// come and plays on from the next frame; a seek into packets given anew
// plays from the frame sought.
func TestElementStream(t *testing.T) {
	const rate, frames = 44100, 30000
	f, err := media.Open(rampWAV(frames, rate))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.Frames[0].Data); n != 4096 {
		t.Fatalf("packets of %d bytes, want wav_read_packet's 4096", n)
	}
	part := *f
	part.Frames = f.Frames[:12]
	clock := time.Unix(0, 0)
	ends, changes := 0, 0
	e, err := NewElementRenderer(&part, 0, true, FakeParams, func() time.Time { return clock }, func(ended bool, err error) {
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
	e.SetBufferingNotify(func() { changes++ })
	e.SetSinks(&stubSink{}, &stubSink{})
	e.StartPlaying()
	if !e.HaveEnough() || changes != 1 {
		t.Fatalf("enough %v after %d changes, want true after 1", e.HaveEnough(), changes)
	}
	e.StartTicking()
	e.SetPlaybackRate(1)
	bus := [][]float32{make([]float32, e.Params().Frames), make([]float32, e.Params().Frames)}
	next := 0
	// play renders a buffer and checks it goes on from frame next.
	play := func() int {
		n := e.Render(bus, 0)
		for i := range n {
			if want := s16Float(int16(next % 20000)); bus[0][i] != want {
				t.Fatalf("frame %d: %v, want %v", next, bus[0][i], want)
			}
			next++
		}
		clock = clock.Add(framesToTime(int64(len(bus[0])), rate))
		return n
	}
	for play() == len(bus[0]) {
	}
	if next != 12*1024 || e.HaveEnough() || changes != 2 {
		t.Fatalf("underflowed after %d frames, enough %v, %d changes; want %d, false, 2", next, e.HaveEnough(), changes, 12*1024)
	}
	if th := e.PlaybackThreshold(); th != 400*time.Millisecond {
		t.Errorf("threshold %v after the underflow, want 400ms", th)
	}
	if play() != 0 || changes != 2 {
		t.Errorf("an underflowed renderer played on or changed again")
	}
	e.Append(f.Frames[12:20], true)
	if e.HaveEnough() {
		t.Errorf("enough with less than its threshold")
	}
	e.Append(f.Frames[20:], false)
	if !e.HaveEnough() || changes != 3 {
		t.Fatalf("enough %v after %d changes, want true after 3", e.HaveEnough(), changes)
	}
	for ends == 0 && next < 2*frames {
		play()
	}
	if next != frames || ends != 1 {
		t.Errorf("played %d frames, ended %d times; want %d, once", next, ends, frames)
	}
	e.StopTicking()
	e.SeekStream(300*time.Millisecond, f.Frames[10:], false)
	e.StartTicking()
	next = 13230
	play()
	if next <= 13230 {
		t.Errorf("nothing played after the seek")
	}
}
