package host

import (
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/samyfodil/avrid/audio"
)

// seqRenderer fills each buffer with the index of its frames, in memory
// only, and keeps the delays it is given.
type seqRenderer struct {
	next   float32
	delays []time.Duration
}

func (r *seqRenderer) Render(out []float32, delay time.Duration, at time.Time) {
	for i := 0; i < len(out); i += 2 {
		out[i], out[i+1] = r.next, r.next
		r.next++
	}
	if len(r.delays) < cap(r.delays) {
		r.delays = append(r.delays, delay)
	}
}

func (r *seqRenderer) Failed(error) {}

func fakeStream(t *testing.T, r audio.Renderer) *caStream {
	if err := loadCA(); err != nil {
		t.Skip(err)
	}
	p := audio.Params{Rate: 48000, Channels: 2, Frames: 256}
	return &caStream{p: p, r: r, running: true, fifo: make([]float32, p.Frames*p.Channels), fifoPos: p.Frames}
}

func bufferList(out []float32) *caBufferList {
	return &caBufferList{count: 1, buffers: [1]caBuffer{{channels: 2, size: uint32(4 * len(out)), data: unsafe.Pointer(&out[0])}}}
}

// TestCoreAudioFIFO has the unit ask for other counts than p.Frames, which
// the stream pulls through its FIFO as AudioPullFifo does, each buffer's
// delay counting the frames the callback had before it.
func TestCoreAudioFIFO(t *testing.T) {
	r := &seqRenderer{delays: make([]time.Duration, 0, 16)}
	s := fakeStream(t, r)
	ts := caTimeStamp{flags: caHostTimeValid}
	var want float32
	for _, frames := range []int{256, 300, 100, 512, 256, 7, 1000} {
		ts.hostTime = ca.machTime() + uint64(10*time.Millisecond)*ca.denom/ca.numer
		out := make([]float32, 2*frames)
		if st := s.render(&ts, frames, bufferList(out)); st != 0 {
			t.Fatalf("render %d: %d", frames, st)
		}
		for i := 0; i < frames; i++ {
			if out[2*i] != want || out[2*i+1] != want {
				t.Fatalf("render %d: frame %d is %v, want %v", frames, i, out[2*i], want)
			}
			want++
		}
	}
	if !s.useFifo {
		t.Error("no FIFO")
	}
	// The second callback, of 300, rendered a buffer at its first frame
	// and another 256 frames later.
	d := r.delays
	if len(d) < 3 || d[1] > 10*time.Millisecond || d[1] < 9*time.Millisecond {
		t.Fatalf("delays %v", d)
	}
	if got := d[2] - d[1]; got < 5200*time.Microsecond || got > 5333*time.Microsecond {
		t.Errorf("256 frames later is %v later, want 5.333ms", got)
	}
}

type nopRenderer struct{}

func (nopRenderer) Render(out []float32, delay time.Duration, at time.Time) { clear(out) }
func (nopRenderer) Failed(error)                                            {}

func TestCoreAudioRenderAllocs(t *testing.T) {
	s := fakeStream(t, nopRenderer{})
	ca.mu.Lock()
	ca.nextRef++
	s.ref = ca.nextRef
	ca.mu.Unlock()
	ca.streams.Store(s.ref, s)
	defer ca.streams.Delete(s.ref)
	ts := caTimeStamp{flags: caHostTimeValid, hostTime: ca.machTime()}
	out := make([]float32, 2*1024)
	for _, frames := range []uint32{256, 441, 1024} {
		list := bufferList(out[:2*frames])
		if n := testing.AllocsPerRun(100, func() { caRender(s.ref, nil, &ts, 0, frames, list) }); n != 0 {
			t.Errorf("%d frames: %v allocations a callback", frames, n)
		}
	}
}

type failRenderer struct {
	calls  atomic.Int32
	failed chan error
}

func (r *failRenderer) Render(out []float32, delay time.Duration, at time.Time) {
	clear(out)
	r.calls.Add(1)
}

func (r *failRenderer) Failed(err error) { r.failed <- err }

// TestCoreAudioFailed has the stream's device go away: the renderer is
// told once, and not called again.
func TestCoreAudioFailed(t *testing.T) {
	r := &failRenderer{failed: make(chan error, 2)}
	s := fakeStream(t, r)
	s.device = 0x7fffffff
	ca.mu.Lock()
	ca.nextRef++
	s.ref = ca.nextRef
	ca.mu.Unlock()
	ca.streams.Store(s.ref, s)
	defer ca.streams.Delete(s.ref)
	ts := caTimeStamp{flags: caHostTimeValid, hostTime: ca.machTime()}
	out := make([]float32, 2*256)
	list := bufferList(out)
	caRender(s.ref, nil, &ts, 0, 256, list)
	caListen(s.device, 1, &caAddress{caDeviceIsAlive, caScopeGlobal, 0}, s.ref)
	caListen(s.device, 1, &caAddress{caDeviceIsAlive, caScopeGlobal, 0}, s.ref)
	select {
	case err := <-r.failed:
		t.Log(err)
	case <-time.After(5 * time.Second):
		t.Fatal("not failed")
	}
	out[0] = 1
	if st := caRender(s.ref, nil, &ts, 0, 256, list); st == 0 || out[0] != 0 {
		t.Errorf("rendered after failing: %d, %v", st, out[0])
	}
	time.Sleep(50 * time.Millisecond)
	if len(r.failed) != 0 || r.calls.Load() != 1 {
		t.Errorf("failed %d more times, rendered %d times", len(r.failed), r.calls.Load())
	}
}

func TestCoreAudioBadParams(t *testing.T) {
	d := AudioDevice()
	if d == nil {
		t.Skip("no CoreAudio")
	}
	for _, p := range []audio.Params{
		{Rate: 2999, Channels: 2, Frames: 256},
		{Rate: 768001, Channels: 2, Frames: 256},
		{Rate: 48000, Channels: 0, Frames: 256},
		{Rate: 48000, Channels: 33, Frames: 256},
		{Rate: 48000, Channels: 2, Frames: 0},
	} {
		if s, err := d.Open(p, nopRenderer{}); err == nil {
			s.Close()
			t.Errorf("%+v opened", p)
		}
	}
}

// silentRenderer renders only silence, and checks its calls.
type silentRenderer struct {
	samples int
	inside  atomic.Int32
	calls   atomic.Int64
	failed  atomic.Bool

	mu                 sync.Mutex
	bad, overlap, back int
	minDelay, maxDelay time.Duration
	last               time.Time
}

func (r *silentRenderer) Render(out []float32, delay time.Duration, at time.Time) {
	if r.inside.Add(1) != 1 {
		r.mu.Lock()
		r.overlap++
		r.mu.Unlock()
	}
	clear(out)
	r.mu.Lock()
	if len(out) != r.samples {
		r.bad++
	}
	if at.Before(r.last) {
		r.back++
	}
	r.last = at
	if r.calls.Load() == 0 || delay < r.minDelay {
		r.minDelay = delay
	}
	r.maxDelay = max(r.maxDelay, delay)
	r.mu.Unlock()
	r.calls.Add(1)
	r.inside.Add(-1)
}

func (r *silentRenderer) Failed(error) { r.failed.Store(true) }

// TestCoreAudioDevice plays silence on the default output, only with
// AVRID_AUDIO_TEST set: the frames rendered keep up with the time, each
// call is p.Frames, delays are sane, and no call runs once Stop returns.
func TestCoreAudioDevice(t *testing.T) {
	if os.Getenv("AVRID_AUDIO_TEST") == "" {
		t.Skip("AVRID_AUDIO_TEST not set")
	}
	d := AudioDevice()
	if d == nil {
		t.Fatal("no CoreAudio")
	}
	pref, err := d.Preferred()
	if err != nil {
		t.Logf("no output: %v", err)
		if s, err := d.Open(audio.FakeParams, &silentRenderer{}); err == nil {
			s.Close()
			t.Fatal("opened a stream with no output")
		}
		return
	}
	t.Logf("preferred %+v", pref)
	if pref.Frames != minBufferSize(256, pref.Rate) || pref.MinFrames != minBufferSize(128, pref.Rate) || pref.MaxFrames != 4096 || pref.Channels < 1 {
		t.Errorf("preferred %+v", pref)
	}
	for _, c := range []struct {
		p    audio.Params
		play time.Duration
	}{
		{pref, 800 * time.Millisecond},
		{audio.Params{Rate: 44100, Channels: 2, Frames: 441}, 400 * time.Millisecond},
		{audio.Params{Rate: 3000, Channels: 1, Frames: 30}, 400 * time.Millisecond},
		{audio.Params{Rate: 768000, Channels: 2, Frames: 7680}, 400 * time.Millisecond},
		{audio.Params{Rate: 48000, Channels: 6, Frames: 128}, 400 * time.Millisecond},
	} {
		playSilence(t, d, c.p, c.play)
	}
}

func playSilence(t *testing.T, d audio.Device, p audio.Params, play time.Duration) {
	r := &silentRenderer{samples: p.Frames * p.Channels}
	s, err := d.Open(p, r)
	if err != nil {
		t.Errorf("%+v: %v", p, err)
		return
	}
	defer s.Close()
	if r.calls.Load() != 0 {
		t.Errorf("%+v: rendered before Start", p)
	}
	if err := s.Start(); err != nil {
		t.Fatalf("%+v: %v", p, err)
	}
	t0 := time.Now()
	time.Sleep(play / 2)
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	c0 := r.calls.Load()
	time.Sleep(play / 2)
	runtime.ReadMemStats(&m1)
	c1 := r.calls.Load()
	if err := s.Stop(); err != nil {
		t.Errorf("%+v: Stop: %v", p, err)
	}
	elapsed := time.Since(t0)
	if r.inside.Load() != 0 {
		t.Errorf("%+v: Render running after Stop returned", p)
	}
	n := r.calls.Load()
	time.Sleep(100 * time.Millisecond)
	if r.calls.Load() != n {
		t.Errorf("%+v: %d calls after Stop", p, r.calls.Load()-n)
	}
	rendered := time.Duration(n) * time.Duration(p.Frames) * time.Second / time.Duration(p.Rate)
	// The unit pulls a device buffer at a time, each as many buffers of
	// the stream as cover it.
	var ioFrames uint32
	size := uint32(4)
	ca.getProperty(s.(*caStream).unit, caBufferFrameSize, auScopeGlobal, 0, unsafe.Pointer(&ioFrames), &size)
	ioRate := caNominalRate(s.(*caStream).device)
	slack := 60*time.Millisecond + 2*time.Duration(ioFrames)*time.Second/time.Duration(ioRate) + 2*time.Duration(p.Frames)*time.Second/time.Duration(p.Rate)
	r.mu.Lock()
	t.Logf("%+v: IO buffer %d at %d Hz; %d calls, %v rendered in %v; delays %v to %v; %.2f allocations a call", p, ioFrames, ioRate, n, rendered, elapsed, r.minDelay, r.maxDelay, float64(m1.Mallocs-m0.Mallocs)/float64(max(c1-c0, 1)))
	if rendered < elapsed-slack || rendered > elapsed+slack {
		t.Errorf("%+v: %v rendered in %v", p, rendered, elapsed)
	}
	if r.bad != 0 || r.overlap != 0 || r.back != 0 {
		t.Errorf("%+v: %d calls of other sizes, %d overlapping, %d going back in time", p, r.bad, r.overlap, r.back)
	}
	if r.minDelay <= 0 || r.maxDelay > 200*time.Millisecond {
		t.Errorf("%+v: delays %v to %v", p, r.minDelay, r.maxDelay)
	}
	r.mu.Unlock()

	if err := s.Start(); err != nil {
		t.Fatalf("%+v: restart: %v", p, err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := s.Stop(); err != nil {
		t.Errorf("%+v: Stop: %v", p, err)
	}
	if r.calls.Load() == n {
		t.Errorf("%+v: no calls after restart", p)
	}
	if err := s.Close(); err != nil {
		t.Errorf("%+v: Close: %v", p, err)
	}
	if s.Start() == nil {
		t.Errorf("%+v: started after Close", p)
	}
	if r.failed.Load() {
		t.Errorf("%+v: failed", p)
	}
}
