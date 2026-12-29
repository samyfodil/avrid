package host

import (
	"errors"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/samyfodil/avrid/audio"
)

// silenceRenderer renders only zeros, and counts what a stream asks of it.
type silenceRenderer struct {
	want             int
	calls            atomic.Int64
	bad, late        atomic.Int64
	stopped          atomic.Bool
	minDelay         atomic.Int64
	maxDelay, maxAge atomic.Int64
	failures         atomic.Int64
	err              atomic.Pointer[error]
}

func newSilence(p audio.Params) *silenceRenderer {
	r := &silenceRenderer{want: p.Frames * p.Channels}
	r.minDelay.Store(math.MaxInt64)
	return r
}

func (r *silenceRenderer) Render(out []float32, delay time.Duration, at time.Time) {
	if r.stopped.Load() {
		r.late.Add(1)
	}
	if len(out) != r.want {
		r.bad.Add(1)
	}
	clear(out)
	r.calls.Add(1)
	storeMin(&r.minDelay, int64(delay))
	storeMax(&r.maxDelay, int64(delay))
	storeMax(&r.maxAge, int64(time.Since(at)))
}

func (r *silenceRenderer) Failed(err error) {
	r.failures.Add(1)
	r.err.Store(&err)
}

func storeMin(v *atomic.Int64, x int64) {
	for o := v.Load(); x < o && !v.CompareAndSwap(o, x); o = v.Load() {
	}
}

func storeMax(v *atomic.Int64, x int64) {
	for o := v.Load(); x > o && !v.CompareAndSwap(o, x); o = v.Load() {
	}
}

// fakeEndpoint is an IAudioClient, IAudioRenderClient and IAudioClock
// whose engine takes a period's frames every 10 ms; it plays nothing.
type fakeEndpoint struct {
	clientObj, renderObj, clockObj struct{ vtbl *[21]uintptr }

	mu                   sync.Mutex
	mix                  waveFormatExtensible
	client3              bool
	format               waveFormatExtensible
	flags                uint32
	duration             int64
	shared               uint32 // InitializeSharedAudioStream's period
	buffer, padding      uint32
	pending              uint32
	played, consumed     uint64
	starved              int
	running, dead, quiet bool
	event                windows.Handle
	data                 []float32
	nonzero              int
	qpc, qpf             int64
	refs                 atomic.Int32

	quit chan struct{}
	done chan struct{}
}

var (
	fakeEP      *fakeEndpoint
	fakeVtables struct {
		once                  sync.Once
		client, render, clock [21]uintptr
	}
	coTaskMemAlloc = ole32.NewProc("CoTaskMemAlloc")
)

func put32(p uintptr, v uint32) { **(**uint32)(unsafe.Pointer(&p)) = v }
func put64(p uintptr, v uint64) { **(**uint64)(unsafe.Pointer(&p)) = v }
func putPtr(p, v uintptr)       { **(**uintptr)(unsafe.Pointer(&p)) = v }

func fakeGUID(p uintptr) windows.GUID { return **(**windows.GUID)(unsafe.Pointer(&p)) }
func fakeFormat(p uintptr) waveFormatExtensible {
	return **(**waveFormatExtensible)(unsafe.Pointer(&p))
}

func newFakeEndpoint(t *testing.T, client3 bool) uintptr {
	fakeVtables.once.Do(func() {
		cb := windows.NewCallback
		unknown := [3]uintptr{
			cb(func(this, iid, ppv uintptr) uintptr {
				if fakeEP.client3 && fakeGUID(iid) == iidIAudioClient3 {
					fakeEP.refs.Add(1)
					putPtr(ppv, this)
					return 0
				}
				putPtr(ppv, 0)
				return 0x80004002
			}),
			cb(func(this uintptr) uintptr { return uintptr(fakeEP.refs.Add(1)) }),
			cb(func(this uintptr) uintptr {
				n := fakeEP.refs.Add(-1)
				if n == 0 {
					fakeEP.mu.Lock()
					fakeEP.event = 0
					fakeEP.mu.Unlock()
				}
				return uintptr(n)
			}),
		}
		c := &fakeVtables.client
		copy(c[:], unknown[:])
		c[clientInitialize] = cb(func(this, mode, flags, duration, period, format, guid uintptr) uintptr {
			e := fakeEP
			e.mu.Lock()
			defer e.mu.Unlock()
			e.format, e.flags, e.duration = fakeFormat(format), uint32(flags), int64(duration)
			e.buffer = e.format.samplesPerSec * 22 / 1000
			if duration != 0 {
				e.buffer = uint32((uint64(duration)*uint64(e.format.samplesPerSec) + 9_999_999) / 10_000_000)
			}
			e.data = make([]float32, int(e.buffer)*int(e.format.channels))
			return 0
		})
		c[clientGetBufferSize] = cb(func(this, p uintptr) uintptr {
			fakeEP.mu.Lock()
			defer fakeEP.mu.Unlock()
			put32(p, fakeEP.buffer)
			return 0
		})
		c[clientGetCurrentPadding] = cb(func(this, p uintptr) uintptr {
			fakeEP.mu.Lock()
			defer fakeEP.mu.Unlock()
			if fakeEP.dead {
				return 0x88890004
			}
			put32(p, fakeEP.padding)
			return 0
		})
		c[clientIsFormatSupported] = cb(func(this, mode, format, closest uintptr) uintptr {
			putPtr(closest, 0)
			f := fakeFormat(format)
			if f.samplesPerSec == fakeEP.mix.samplesPerSec && f.channels == fakeEP.mix.channels {
				return 0
			}
			return 1
		})
		c[clientGetMixFormat] = cb(func(this, pp uintptr) uintptr {
			m, _, _ := coTaskMemAlloc.Call(unsafe.Sizeof(waveFormatExtensible{}))
			**(**waveFormatExtensible)(unsafe.Pointer(&m)) = fakeEP.mix
			putPtr(pp, m)
			return 0
		})
		c[clientGetDevicePeriod] = cb(func(this, def, lo uintptr) uintptr {
			put64(def, 100000)
			put64(lo, 30000)
			return 0
		})
		c[clientStart] = cb(func(this uintptr) uintptr {
			fakeEP.mu.Lock()
			defer fakeEP.mu.Unlock()
			fakeEP.running = true
			return 0
		})
		c[clientStop] = cb(func(this uintptr) uintptr {
			fakeEP.mu.Lock()
			defer fakeEP.mu.Unlock()
			fakeEP.running = false
			return 0
		})
		c[clientReset] = cb(func(this uintptr) uintptr {
			fakeEP.mu.Lock()
			defer fakeEP.mu.Unlock()
			fakeEP.padding, fakeEP.played = 0, 0
			return 0
		})
		c[clientSetEventHandle] = cb(func(this, h uintptr) uintptr {
			fakeEP.mu.Lock()
			defer fakeEP.mu.Unlock()
			fakeEP.event = windows.Handle(h)
			return 0
		})
		c[clientGetService] = cb(func(this, iid, ppv uintptr) uintptr {
			switch fakeGUID(iid) {
			case iidIAudioRenderClient:
				putPtr(ppv, uintptr(unsafe.Pointer(&fakeEP.renderObj)))
			case iidIAudioClock:
				putPtr(ppv, uintptr(unsafe.Pointer(&fakeEP.clockObj)))
			default:
				putPtr(ppv, 0)
				return 0x80004002
			}
			fakeEP.refs.Add(1)
			return 0
		})
		c[client3GetSharedModeEnginePeriod] = cb(func(this, format, def, fund, lo, hi uintptr) uintptr {
			put32(def, 480)
			put32(fund, 32)
			put32(lo, 128)
			put32(hi, 480)
			return 0
		})
		c[client3InitializeSharedAudioStream] = cb(func(this, flags, period, format, guid uintptr) uintptr {
			e := fakeEP
			e.mu.Lock()
			defer e.mu.Unlock()
			e.format, e.flags, e.shared = fakeFormat(format), uint32(flags), uint32(period)
			e.buffer = 2 * uint32(period)
			e.data = make([]float32, int(e.buffer)*int(e.format.channels))
			return 0
		})
		r := &fakeVtables.render
		copy(r[:], unknown[:])
		r[renderGetBuffer] = cb(func(this, n, pp uintptr) uintptr {
			e := fakeEP
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.dead {
				return 0x88890004
			}
			if uint32(n) > e.buffer-e.padding {
				return 0x88890006
			}
			e.pending = uint32(n)
			putPtr(pp, uintptr(unsafe.Pointer(&e.data[0])))
			return 0
		})
		r[renderReleaseBuffer] = cb(func(this, n, flags uintptr) uintptr {
			e := fakeEP
			e.mu.Lock()
			defer e.mu.Unlock()
			if uint32(n) != e.pending {
				return 0x88890011
			}
			e.pending = 0
			if flags&bufferFlagsSilent == 0 {
				for _, v := range e.data[:int(n)*int(e.format.channels)] {
					if v != 0 {
						e.nonzero++
					}
				}
			}
			e.padding += uint32(n)
			return 0
		})
		k := &fakeVtables.clock
		copy(k[:], unknown[:])
		k[clockGetFrequency] = cb(func(this, p uintptr) uintptr {
			put64(p, uint64(fakeEP.format.avgBytesPerSec))
			return 0
		})
		k[clockGetPosition] = cb(func(this, pos, qpc uintptr) uintptr {
			e := fakeEP
			e.mu.Lock()
			defer e.mu.Unlock()
			put64(pos, e.played*uint64(e.format.blockAlign))
			syscall.SyscallN(queryPerformanceCounter.Addr(), uintptr(unsafe.Pointer(&e.qpc)))
			put64(qpc, uint64(float64(e.qpc)*1e7/float64(e.qpf)))
			return 0
		})
	})
	e := &fakeEndpoint{
		client3: client3,
		mix: waveFormatExtensible{
			formatTag: waveFormatExtended, channels: 2, samplesPerSec: 48000, avgBytesPerSec: 48000 * 8,
			blockAlign: 8, bitsPerSample: 32, size: 22, validBitsPerSample: 32, channelMask: 3, subFormat: ksSubtypeFloat,
		},
		quit: make(chan struct{}),
		done: make(chan struct{}),
	}
	e.clientObj.vtbl = &fakeVtables.client
	e.renderObj.vtbl = &fakeVtables.render
	e.clockObj.vtbl = &fakeVtables.clock
	e.refs.Store(1)
	queryPerformanceFrequency.Call(uintptr(unsafe.Pointer(&e.qpf)))
	// The last fake's engine would signal whatever event now has the
	// handle its stream closed.
	stopFake()
	fakeEP = e
	go e.engine()
	t.Cleanup(stopFake)
	return uintptr(unsafe.Pointer(&e.clientObj))
}

func stopFake() {
	if e := fakeEP; e != nil && e.quit != nil {
		close(e.quit)
		<-e.done
		e.quit = nil
	}
}

// engine plays 10 ms of the stream's frames every 10 ms, and signals the
// stream's event.
func (e *fakeEndpoint) engine() {
	defer close(e.done)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-e.quit:
			return
		case <-tick.C:
		}
		e.mu.Lock()
		if e.running && !e.dead {
			n := e.format.samplesPerSec / 100
			if e.padding < n {
				e.starved++
				n = e.padding
			}
			e.padding -= n
			e.played += uint64(n)
			e.consumed += uint64(n)
		}
		ev, quiet := e.event, e.dead && e.quiet
		e.mu.Unlock()
		if ev != 0 && !quiet {
			windows.SetEvent(ev)
		}
	}
}

func (e *fakeEndpoint) lock() func() {
	e.mu.Lock()
	return e.mu.Unlock
}

func fakeClient(c uintptr) func() (uintptr, error) {
	return func() (uintptr, error) { return c, nil }
}

func TestWASAPIPreferredFake(t *testing.T) {
	for _, c3 := range []bool{false, true} {
		c := newFakeEndpoint(t, c3)
		p, err := wasapiPreferred(c)
		if err != nil {
			t.Fatal(err)
		}
		// GetPreferredAudioParametersInternal: the engine's periods from
		// IAudioClient3, else the device period's frames.
		want := audio.Params{Rate: 48000, Channels: 2, Frames: 480}
		if c3 {
			want.MinFrames, want.MaxFrames = 128, 480
		}
		if p != want {
			t.Errorf("IAudioClient3 %v: Preferred = %+v, want %+v", c3, p, want)
		}
	}
}

func TestWASAPIChannels(t *testing.T) {
	for _, c := range []struct {
		ext      bool
		channels uint16
		mask     uint32
		want     int
	}{
		{true, 2, 0x3, 2},
		{true, 6, 0x3f, 6},
		{true, 6, 0x60f, 6},
		{true, 8, 0x63f, 8},
		{true, 4, 0, 4},
		{true, 2, 0x1, 2},
		{true, 12, 0x1, 0},
		{true, 10, 0x1, 6},
		{false, 2, 0, 2},
		{false, 1, 0, 1},
	} {
		f := waveFormatExtensible{formatTag: waveFormatFloat, channels: c.channels}
		if c.ext {
			f.formatTag, f.size, f.channelMask = waveFormatExtended, 22, c.mask
		}
		if got := wasapiChannels(&f); got != c.want {
			t.Errorf("%d channels, mask %#x, extensible %v: %d, want %d", c.channels, c.mask, c.ext, got, c.want)
		}
	}
	for _, c := range []struct {
		period int64
		rate   int
		want   int
	}{{100000, 48000, 480}, {100000, 44100, 441}, {101587, 44100, 448}, {30000, 48000, 144}, {100000, 96000, 960}} {
		if got := wasapiPeriodFrames(c.period, c.rate); got != c.want {
			t.Errorf("wasapiPeriodFrames(%d, %d) = %d, want %d", c.period, c.rate, got, c.want)
		}
	}
}

// playSilence starts s, lets it render for d, and stops it, checking that
// it rendered about as many frames as d holds, with sane delays, and
// nothing once Stop returned.
func playSilence(t *testing.T, s audio.Stream, r *silenceRenderer, p audio.Params, d time.Duration, bound time.Duration) {
	t.Helper()
	r.stopped.Store(false)
	r.late.Store(0)
	calls := r.calls.Load()
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	time.Sleep(d)
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	r.stopped.Store(true)
	n := r.calls.Load() - calls
	time.Sleep(50 * time.Millisecond)
	if r.late.Load() != 0 || r.calls.Load()-calls != n {
		t.Errorf("%d renders after Stop returned", r.calls.Load()-calls-n)
	}
	if r.bad.Load() != 0 {
		t.Errorf("%d renders of other than %d samples", r.bad.Load(), r.want)
	}
	frames := float64(n) * float64(p.Frames)
	want := took.Seconds() * float64(p.Rate)
	t.Logf("%d Hz, %d frames: %d renders, %.0f frames in %v (%.0f%% of wall time); delay %v..%v, age up to %v",
		p.Rate, p.Frames, n, frames, took.Round(time.Millisecond), 100*frames/want,
		time.Duration(r.minDelay.Load()), time.Duration(r.maxDelay.Load()), time.Duration(r.maxAge.Load()))
	if frames < 0.7*want-float64(2*p.Frames) || frames > 1.1*want+float64(2*p.Frames) {
		t.Errorf("rendered %.0f frames in %v, want about %.0f", frames, took, want)
	}
	if r.minDelay.Load() < 0 || time.Duration(r.maxDelay.Load()) > bound {
		t.Errorf("delays %v..%v, want within 0..%v", time.Duration(r.minDelay.Load()), time.Duration(r.maxDelay.Load()), bound)
	}
	if age := time.Duration(r.maxAge.Load()); age < 0 || age > 50*time.Millisecond {
		t.Errorf("delay measured up to %v before Render", age)
	}
}

func TestWASAPIFakeStream(t *testing.T) {
	c := newFakeEndpoint(t, false)
	p := audio.Params{Rate: 48000, Channels: 2, Frames: 480}
	r := newSilence(p)
	s, err := openWASAPI(p, r, fakeClient(c))
	if err != nil {
		t.Fatal(err)
	}
	e := fakeEP
	func() {
		defer e.lock()()
		// WASAPIAudioOutputStream::Open: the mix format's rate and
		// channels as they are, and the engine's own buffer size.
		if e.flags != streamFlagsEventCallback || e.duration != 0 || e.format.samplesPerSec != 48000 || e.format.channels != 2 ||
			e.format.channelMask != 3 || e.format.subFormat != ksSubtypeFloat || e.format.blockAlign != 8 {
			t.Errorf("Initialize(%#x, %d, %+v)", e.flags, e.duration, e.format)
		}
	}()
	// The endpoint buffer and a buffer more, after the silence Start
	// writes.
	bound := time.Duration(1056+480) * time.Second / 48000
	playSilence(t, s, r, p, 600*time.Millisecond, bound)

	// No allocation per buffer, which would come to n or more. The
	// runtime's own, for the fake engine's timer and the threads it
	// starts, come to a few a second, and to about one in five buffers on
	// GitHub's Windows runners.
	r.stopped.Store(false)
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	calls := r.calls.Load()
	time.Sleep(500 * time.Millisecond)
	runtime.ReadMemStats(&m1)
	n := r.calls.Load() - calls
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d allocations over %d buffers", m1.Mallocs-m0.Mallocs, n)
	if n < 40 || m1.Mallocs-m0.Mallocs > uint64(n/2) {
		t.Errorf("%d allocations over %d buffers", m1.Mallocs-m0.Mallocs, n)
	}

	playSilence(t, s, r, p, 200*time.Millisecond, bound)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if err := s.Start(); err == nil {
		t.Errorf("Start after Close succeeded")
	}
	defer e.lock()()
	if e.refs.Load() != 0 || e.nonzero != 0 || r.failures.Load() != 0 {
		t.Errorf("after Close: %d references, %d samples not zero, %d failures", e.refs.Load(), e.nonzero, r.failures.Load())
	}
	t.Logf("engine starved %d times", e.starved)
}

func TestWASAPIFakeConvert(t *testing.T) {
	for _, c := range []struct {
		p     audio.Params
		flags uint32
		mask  uint32
	}{
		{audio.Params{Rate: 44100, Channels: 1, Frames: 441}, streamFlagsEventCallback | streamFlagsAutoConvertPCM | streamFlagsSRCDefaultQuality, 0x4},
		{audio.Params{Rate: 3000, Channels: 6, Frames: 128}, streamFlagsEventCallback | streamFlagsAutoConvertPCM | streamFlagsSRCDefaultQuality, 0x3f},
		{audio.Params{Rate: 48000, Channels: 2, Frames: 2048}, streamFlagsEventCallback, 0x3},
	} {
		cl := newFakeEndpoint(t, false)
		r := newSilence(c.p)
		s, err := openWASAPI(c.p, r, fakeClient(cl))
		if err != nil {
			t.Fatal(err)
		}
		e := fakeEP
		var buffer uint32
		func() {
			defer e.lock()()
			buffer = e.buffer
			if e.flags != c.flags || int(e.format.samplesPerSec) != c.p.Rate || int(e.format.channels) != c.p.Channels || e.format.channelMask != c.mask {
				t.Errorf("%+v: Initialize(%#x, %d, %+v)", c.p, e.flags, e.duration, e.format)
			}
		}()
		if int(buffer) < c.p.Frames {
			t.Errorf("%+v: endpoint buffer of %d frames", c.p, buffer)
		}
		bound := time.Duration(int(buffer)+c.p.Frames) * time.Second / time.Duration(c.p.Rate)
		playSilence(t, s, r, c.p, 400*time.Millisecond, bound)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := openWASAPI(audio.Params{Rate: 2999, Channels: 2, Frames: 128}, newSilence(audio.FakeParams), fakeClient(newFakeEndpoint(t, false))); err == nil {
		t.Errorf("opened at 2999 Hz")
	}
}

func TestWASAPIFakeEnginePeriod(t *testing.T) {
	// WASAPIAudioOutputStream asks IAudioClient3 for the smallest period
	// where its buffers are that and not the default.
	for _, frames := range []int{128, 480} {
		c := newFakeEndpoint(t, true)
		p := audio.Params{Rate: 48000, Channels: 2, Frames: frames}
		s, err := openWASAPI(p, newSilence(p), fakeClient(c))
		if err != nil {
			t.Fatal(err)
		}
		e := fakeEP
		want := uint32(0)
		if frames == 128 {
			want = 128
		}
		func() {
			defer e.lock()()
			if e.shared != want {
				t.Errorf("%d frames: InitializeSharedAudioStream at %d, want %d", frames, e.shared, want)
			}
		}()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if e.refs.Load() != 0 {
			t.Errorf("%d references after Close", e.refs.Load())
		}
	}
}

func TestWASAPIFakeFailure(t *testing.T) {
	// A device that goes away fails the stream once, whether its events
	// go on or stop.
	for _, quiet := range []bool{false, true} {
		c := newFakeEndpoint(t, false)
		p := audio.Params{Rate: 48000, Channels: 2, Frames: 480}
		r := newSilence(p)
		s, err := openWASAPI(p, r, fakeClient(c))
		if err != nil {
			t.Fatal(err)
		}
		e := fakeEP
		if err := s.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		func() {
			defer e.lock()()
			e.dead, e.quiet = true, quiet
		}()
		deadline := time.Now().Add(3 * time.Second)
		for r.failures.Load() == 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		calls := r.calls.Load()
		time.Sleep(100 * time.Millisecond)
		if r.failures.Load() != 1 || r.calls.Load() != calls {
			t.Errorf("quiet %v: %d failures, %d renders after", quiet, r.failures.Load(), r.calls.Load()-calls)
		} else if err := *r.err.Load(); !strings.Contains(err.Error(), "0x88890004") {
			t.Errorf("quiet %v: failed with %v", quiet, err)
		}
		if err := s.Stop(); err != nil {
			t.Errorf("Stop after failure: %v", err)
		}
		if err := s.Start(); err == nil {
			t.Errorf("Start after failure succeeded")
		}
		if err := s.Close(); err != nil {
			t.Errorf("Close after failure: %v", err)
		}
		if r.failures.Load() != 1 {
			t.Errorf("%d failures", r.failures.Load())
		}
	}
}

// TestWASAPIDevice plays silence to the machine's default output, with
// AVRID_AUDIO_TEST set; where there is none, it checks that the device
// says so.
func TestWASAPIDevice(t *testing.T) {
	if os.Getenv("AVRID_AUDIO_TEST") == "" {
		t.Skip("set AVRID_AUDIO_TEST=1 to render silence to the default output")
	}
	d := AudioDevice()
	if d == nil {
		t.Fatal("no audio device")
	}
	p, err := d.Preferred()
	if err != nil {
		t.Logf("Preferred: %v", err)
		if !errors.Is(err, errNoAudioOutput) {
			t.Errorf("Preferred failed with %v, want %v", err, errNoAudioOutput)
		}
		s, err := d.Open(audio.FakeParams, newSilence(audio.FakeParams))
		if err == nil || s != nil {
			t.Fatalf("Open with no output = %v, %v", s, err)
		}
		t.Logf("Open: %v", err)
		return
	}
	t.Logf("Preferred: %+v", p)
	if p.Rate < 3000 || p.Rate > 768000 || p.Channels < 1 || p.Frames < 1 || p.MaxFrames != 0 && (p.Frames < p.MinFrames || p.Frames > p.MaxFrames) {
		t.Fatalf("Preferred = %+v", p)
	}
	other := p
	other.Rate, other.Frames = 44100, 441
	if p.Rate == 44100 {
		other.Rate, other.Frames = 48000, 480
	}
	for _, q := range []audio.Params{p, other} {
		r := newSilence(q)
		s, err := d.Open(q, r)
		if err != nil {
			t.Fatal(err)
		}
		bound := 200 * time.Millisecond
		playSilence(t, s, r, q, 800*time.Millisecond, bound)
		playSilence(t, s, r, q, 300*time.Millisecond, bound)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if r.failures.Load() != 0 {
			t.Errorf("%+v: failed: %v", q, *r.err.Load())
		}
	}
}
