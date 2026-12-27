package host

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/samyfodil/avrid/audio"
)

// pulseTestRenderer renders silence and checks how it is called.
type pulseTestRenderer struct {
	p        audio.Params
	inRender atomic.Int32
	fails    atomic.Int32
	failedCh chan struct{}

	mu                 sync.Mutex
	n                  int
	minDelay, maxDelay time.Duration
	err                error
	bad                string
}

func newPulseTestRenderer(p audio.Params) *pulseTestRenderer {
	return &pulseTestRenderer{p: p, failedCh: make(chan struct{}, 1), minDelay: time.Hour}
}

func (r *pulseTestRenderer) Render(out []float32, delay time.Duration, at time.Time) {
	if r.inRender.Add(1) != 1 {
		r.violation("Render called concurrently")
	}
	if len(out) != r.p.Frames*r.p.Channels {
		r.violation("Render given a buffer of the wrong size")
	}
	if delay < 0 || at.IsZero() {
		r.violation("Render given a negative delay or no time")
	}
	clear(out)
	r.mu.Lock()
	r.n++
	r.minDelay = min(r.minDelay, delay)
	r.maxDelay = max(r.maxDelay, delay)
	r.mu.Unlock()
	r.inRender.Add(-1)
}

func (r *pulseTestRenderer) Failed(err error) {
	r.mu.Lock()
	r.err = err
	r.mu.Unlock()
	r.fails.Add(1)
	select {
	case r.failedCh <- struct{}{}:
	default:
	}
}

func (r *pulseTestRenderer) violation(s string) {
	r.mu.Lock()
	if r.bad == "" {
		r.bad = s
	}
	r.mu.Unlock()
}

func (r *pulseTestRenderer) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.bad != "" {
		panic(r.bad)
	}
	return r.n
}

func (r *pulseTestRenderer) failed() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func TestPulseTagstruct(t *testing.T) {
	var w paTagWriter
	w.begin(paCmdReply, 9)
	w.u32(0xdeadbeef)
	w.u8(7)
	w.u64(1 << 40)
	w.s64(-5)
	w.usec(12345)
	w.boolean(true)
	w.boolean(false)
	w.str("hi")
	w.str("")
	w.null()
	w.arbitrary([]byte{1, 2, 3})
	w.sampleSpec(5, 2, 44100)
	w.channelMap([]uint8{1, 2})
	w.cvolume(2, paVolumeNorm)
	tv := time.Unix(1700000000, 123456000)
	w.timeval(tv)
	w.proplist("a.b", "c")
	p := w.packet()
	if binary.BigEndian.Uint32(p) != uint32(len(p)-paDescriptorSize) || binary.BigEndian.Uint32(p[4:]) != paControlChannel {
		t.Fatalf("descriptor % x", p[:paDescriptorSize])
	}
	r := paTagReader{b: p[paDescriptorSize:]}
	if r.u32() != paCmdReply || r.u32() != 9 || r.u32() != 0xdeadbeef || r.u8() != 7 || r.u64() != 1<<40 || r.s64() != -5 || r.usec() != 12345 {
		t.Fatal("integers")
	}
	if !r.boolean() || r.boolean() || string(r.str()) != "hi" || r.str() == nil || r.str() != nil {
		t.Fatal("booleans or strings")
	}
	if string(r.arbitrary(3)) != "\x01\x02\x03" {
		t.Fatal("arbitrary")
	}
	if f, c, rate := r.sampleSpec(); f != 5 || c != 2 || rate != 44100 {
		t.Fatal("sample spec")
	}
	if m := r.channelMap(); len(m) != 2 || m[0] != 1 || m[1] != 2 || r.cvolume() != 2 || !r.timeval().Equal(tv) {
		t.Fatal("channel map, volume or timeval")
	}
	props := map[string]string{}
	r.proplist(func(k, v []byte) { props[string(k)] = string(v) })
	if props["a.b"] != "c\x00" || !r.eof() {
		t.Fatalf("proplist %q, eof %v", props, r.eof())
	}
	r = paTagReader{b: []byte{paTagU32, 0, 0}}
	if r.u32(); !r.bad || r.eof() {
		t.Fatal("a short u32 read")
	}
}

func TestPulseServers(t *testing.T) {
	t.Setenv("PULSE_SERVER", "unix:/a  tcp:b\n/c")
	if got := paServers(); strings.Join(got, ",") != "unix:/a,tcp:b,/c" {
		t.Fatal(got)
	}
	os.Unsetenv("PULSE_SERVER")
	t.Setenv("PULSE_RUNTIME_PATH", "/r")
	if got := paServers(); strings.Join(got, ",") != "/r/native,/var/run/pulse/native" {
		t.Fatal(got)
	}
	os.Unsetenv("PULSE_RUNTIME_PATH")
	d := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", d)
	if got := paServers(); strings.Join(got, ",") != d+"/pulse/native,/var/run/pulse/native" {
		t.Fatal(got)
	}
	os.Unsetenv("XDG_RUNTIME_DIR")
	if got := paServers(); strings.Join(got, ",") != fmt.Sprintf("/run/user/%d/pulse/native,/var/run/pulse/native", os.Getuid()) {
		t.Fatal(got)
	}
}

func TestPulseDial(t *testing.T) {
	if _, err := paDial("{not-this-machine}unix:/x"); err == nil {
		t.Fatal("dialed another machine's server")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	for _, s := range []string{"tcp:127.0.0.1:" + port, "tcp4:127.0.0.1:" + port, "[127.0.0.1]:" + port, "{" + paMachineID() + "}127.0.0.1:" + port} {
		c, err := paDial(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		c.Close()
	}
	f := newFakePulse(t)
	for _, s := range []string{f.path, "unix:" + f.path} {
		c, err := paDial(s)
		if err != nil {
			t.Fatalf("%s: %v", s, err)
		}
		c.Close()
	}
}

func TestPulseCookie(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PULSE_COOKIE", "")
	fill := func(path string, b byte, n int) {
		os.MkdirAll(filepath.Dir(path), 0o700)
		if err := os.WriteFile(path, bytes.Repeat([]byte{b}, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want byte) {
		t.Helper()
		if c := paCookie(); len(c) != paCookieLength || !bytes.Equal(c, bytes.Repeat([]byte{want}, paCookieLength)) {
			t.Fatalf("cookie % x..., want %d", c[:4], want)
		}
	}
	check(0)
	fill(filepath.Join(home, ".pulse-cookie"), 2, 300)
	check(2)
	fill(filepath.Join(home, ".config", "pulse", "cookie"), 1, 256)
	check(1)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "x"))
	check(2)
	fill(filepath.Join(home, "x", "pulse", "c"), 4, 256)
	t.Setenv("PULSE_COOKIE", "c")
	check(4)
	fill(filepath.Join(home, "abs"), 3, 256)
	t.Setenv("PULSE_COOKIE", filepath.Join(home, "abs"))
	check(3)
	fill(filepath.Join(home, "abs"), 3, 255)
	check(2)
}

func TestPulseFakeAuth(t *testing.T) {
	f := newFakePulse(t)
	f.cookie = bytes.Repeat([]byte{9}, paCookieLength)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PULSE_COOKIE", filepath.Join(home, "cookie"))
	if _, err := (pulseDevice{}).Preferred(); err != paError(1) {
		t.Fatalf("no cookie: %v", err)
	}
	os.WriteFile(filepath.Join(home, "cookie"), f.cookie, 0o600)
	if _, err := (pulseDevice{}).Preferred(); err != nil {
		t.Fatal(err)
	}
}

func TestPulseFakePreferred(t *testing.T) {
	f := newFakePulse(t)
	p, err := pulseDevice{}.Preferred()
	if err != nil || p != (audio.Params{Rate: 44100, Channels: 2, Frames: 512}) {
		t.Fatalf("%+v %v", p, err)
	}
	f.rate, f.channels = 0, 0
	if p, err := (pulseDevice{}).Preferred(); err != nil || p != (audio.Params{Rate: 48000, Channels: 2, Frames: 512}) {
		t.Fatalf("%+v %v", p, err)
	}
	f.rate, f.channels = 96000, 6
	if p, err := (pulseDevice{}).Preferred(); err != nil || p != (audio.Params{Rate: 96000, Channels: 6, Frames: 512}) {
		t.Fatalf("%+v %v", p, err)
	}
	f.sinks = false
	if _, err := (pulseDevice{}).Preferred(); err != errPulseNoOutput {
		t.Fatal(err)
	}
	t.Setenv("PULSE_SERVER", "unix:"+filepath.Join(t.TempDir(), "none"))
	if _, err := (pulseDevice{}).Preferred(); err == nil {
		t.Fatal("no error without a server")
	}
}

func TestPulseOpenInvalid(t *testing.T) {
	t.Setenv("PULSE_SERVER", "unix:"+filepath.Join(t.TempDir(), "none"))
	for _, p := range []audio.Params{{Rate: 2999, Channels: 2, Frames: 128}, {Rate: 768001, Channels: 2, Frames: 128},
		{Rate: 48000, Channels: 0, Frames: 128}, {Rate: 48000, Channels: 9, Frames: 128}, {Rate: 48000, Channels: 2}} {
		if _, err := (pulseDevice{}).Open(p, newPulseTestRenderer(p)); err == nil || strings.Contains(err.Error(), "none") {
			t.Fatalf("%+v: %v", p, err)
		}
	}
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !f(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited 10 s for %s", what)
		}
	}
}

func TestPulseFakePlay(t *testing.T) {
	f := newFakePulse(t)
	p := audio.Params{Rate: 48000, Channels: 2, Frames: 480}
	r := newPulseTestRenderer(p)
	st, err := pulseDevice{}.Open(p, r)
	if err != nil {
		t.Fatal(err)
	}
	s := <-f.created
	buf := uint32(p.Frames * 8)
	if s.format != paSampleFloat32LE || s.channels != 2 || s.rate != 48000 || string(s.cmap) != "\x01\x02" ||
		s.maxlength != paInvalidIndex || s.tlength != 3*buf || s.minreq != buf/2 || !s.corkedReq || !s.adjust ||
		s.props["media.name"] != "Playback\x00" || s.props["application.icon_name"] != "avrid\x00" {
		t.Fatalf("created %+v", *s)
	}
	waitFor(t, "the first request filled", func() bool { return f.snapshot(s).writeIndex == int64(3*buf) })
	if r.count() != 0 {
		t.Fatal("rendered while corked")
	}
	if err := st.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a render", func() bool { return r.count() > 0 })
	t0, n0 := time.Now(), r.count()
	time.Sleep(time.Second)
	if err := st.Stop(); err != nil {
		t.Fatal(err)
	}
	el, n := time.Since(t0), r.count()-n0
	played := time.Duration(n*p.Frames) * time.Second / 48000
	t.Logf("%d buffers, %v in %v, delays %v..%v", n, played, el, r.minDelay, r.maxDelay)
	if played < el/3 || played > el+50*time.Millisecond {
		t.Errorf("rendered %v in %v", played, el)
	}
	if r.maxDelay <= 10*time.Millisecond || r.maxDelay > 200*time.Millisecond {
		t.Errorf("delays %v..%v", r.minDelay, r.maxDelay)
	}
	if c := f.snapshot(s).commands; len(c) < 3 || c[len(c)-2] != paCmdFlushPlaybackStream || c[len(c)-1] != paCmdCorkPlaybackStream {
		t.Fatalf("commands %v", c)
	}
	m := r.count()
	time.Sleep(100 * time.Millisecond)
	if r.count() != m {
		t.Fatal("rendered after Stop")
	}
	if err := st.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a render after restarting", func() bool { return r.count() > m })
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stream deleted", func() bool { return f.snapshot(s).deleted })
	c := f.snapshot(s).commands
	if c[len(c)-2] != paCmdFlushPlaybackStream || c[len(c)-1] != paCmdDeletePlaybackStream {
		t.Fatalf("commands %v", c)
	}
	if bad := f.snapshot(s).bad; bad != "" || r.failed() != nil || st.Start() == nil {
		t.Fatalf("%s, %v", bad, r.failed())
	}
}

func TestPulseFakeKilled(t *testing.T) {
	f := newFakePulse(t)
	p := audio.Params{Rate: 44100, Channels: 2, Frames: 512}
	r := newPulseTestRenderer(p)
	st, err := pulseDevice{}.Open(p, r)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := <-f.created
	if err := st.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a render", func() bool { return r.count() > 0 })
	f.kill(t, s.index+100)
	waitFor(t, "Failed", func() bool { return r.fails.Load() == 1 })
	if r.failed() != paErrKilled {
		t.Fatal(r.failed())
	}
	n := r.count()
	time.Sleep(100 * time.Millisecond)
	if r.count() != n || st.Start() == nil || st.Stop() == nil || r.fails.Load() != 1 {
		t.Fatalf("after the kill: rendered %d, failed %d times", r.count()-n, r.fails.Load())
	}
}

func TestPulseFakeServerGone(t *testing.T) {
	f := newFakePulse(t)
	p := audio.Params{Rate: 44100, Channels: 2, Frames: 512}
	playing, stopped := newPulseTestRenderer(p), newPulseTestRenderer(p)
	a, err := pulseDevice{}.Open(p, playing)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := pulseDevice{}.Open(p, stopped)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a render", func() bool { return playing.count() > 0 })
	f.dropAll()
	waitFor(t, "Failed", func() bool { return playing.fails.Load() == 1 })
	time.Sleep(100 * time.Millisecond)
	if stopped.fails.Load() != 0 {
		t.Fatal("a stopped stream failed before it was started")
	}
	if b.Start() == nil || a.Stop() == nil || a.Start() == nil {
		t.Fatal("no error from a dead stream")
	}
	if playing.fails.Load() != 1 || stopped.fails.Load() != 1 {
		t.Fatalf("failed %d and %d times", playing.fails.Load(), stopped.fails.Load())
	}
}

func TestPulseFakeRates(t *testing.T) {
	f := newFakePulse(t)
	for _, c := range []struct{ rate, frames, server int }{{3000, 128, 3000}, {384000, 4096, 384000}, {500000, 4096, 384000}, {768000, 4096, 384000}} {
		p := audio.Params{Rate: c.rate, Channels: 2, Frames: c.frames}
		r := newPulseTestRenderer(p)
		st, err := pulseDevice{}.Open(p, r)
		if err != nil {
			t.Fatal(err)
		}
		s := <-f.created
		if int(s.rate) != c.server {
			t.Fatalf("%d Hz played at %d", c.rate, s.rate)
		}
		if err := st.Start(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "renders", func() bool { return r.count() > 5 })
		st.Close()
		if bad := f.snapshot(s).bad; bad != "" {
			t.Fatal(bad)
		}
	}
}

func TestPulseResample(t *testing.T) {
	for _, rate := range []int{768000, 500000, 384001} {
		p := audio.Params{Rate: rate, Channels: 2, Frames: 100}
		s := newPaStream(nil, p, nil)
		var got []float32
		for b := range 50 {
			for i := range p.Frames {
				s.out[2*i] = float32(b*p.Frames + i)
				s.out[2*i+1] = -s.out[2*i]
			}
			got = append(got, s.resample()...)
		}
		want := 50 * p.Frames * paRateMax / rate
		if n := len(got) / 2; n < want || n > want+1 {
			t.Fatalf("%d Hz: %d frames, want %d", rate, n, want)
		}
		for j := range len(got) / 2 {
			x := max(0, float64(j)*float64(rate)/paRateMax-1)
			if math.Abs(float64(got[2*j])-x) > 1e-3*max(1, x) || got[2*j+1] != -got[2*j] {
				t.Fatalf("%d Hz: frame %d is %v, want %v", rate, j, got[2*j:2*j+2], x)
			}
		}
	}
}

func TestPulseSmoother(t *testing.T) {
	var s paSmoother
	s.window = paSmootherHistory
	t0 := uint64(1 << 32)
	s.reset(t0)
	s.setSampleSpec(t0, 8, 48000)
	for i := range 400 {
		s.put(t0+uint64(i)*10000, int64(i)*480*8)
	}
	last := t0 + 399*10000
	want := uint64(399*10000 + 5000)
	if got := s.get(last + 5000); got+200 < want || got > want+200 {
		t.Fatalf("time %d, want %d", got, want)
	}
	s.pause(last)
	if a, b := s.get(last+1000), s.get(last+50000); a != b {
		t.Fatalf("paused, time ran from %d to %d", a, b)
	}
}

// TestPulseAllocs checks that a stream's requests and timing updates, which
// come once a buffer, allocate nothing.
func TestPulseAllocs(t *testing.T) {
	for _, p := range []audio.Params{{Rate: 48000, Channels: 2, Frames: 480}, {Rate: 768000, Channels: 2, Frames: 8192}} {
		fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		f0, f1 := os.NewFile(uintptr(fds[0]), "a"), os.NewFile(uintptr(fds[1]), "b")
		nc, err := net.FileConn(f0)
		f0.Close()
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			b := make([]byte, 1<<16)
			for {
				if _, err := f1.Read(b); err != nil {
					return
				}
			}
		}()
		c := &paConn{conn: nc, done: make(chan struct{}), version: paProtocolVersion}
		r := newPulseTestRenderer(p)
		s := newPaStream(c, p, r)
		c.stream = s
		go s.timerLoop()
		var w paTagWriter
		w.begin(paCmdReply, 0)
		w.u32(5)
		w.u32(6)
		w.u32(uint32(3 * s.bufBytes))
		for _, v := range []uint32{4 << 20, uint32(3 * s.bufBytes), uint32(2 * s.bufBytes), uint32(s.bufBytes / 2)} {
			w.u32(v)
		}
		w.sampleSpec(paSampleFloat32LE, uint8(p.Channels), uint32(s.rate))
		w.channelMap(s.cmap)
		w.u32(0)
		w.str("null")
		w.boolean(false)
		w.usec(10000)
		w.b = append(w.b, paTagFormatInfo)
		w.u8(1)
		w.proplist()
		c.mu.Lock()
		err = s.created(paCmdReply, &paTagReader{b: w.b[paDescriptorSize+10:]})
		s.started, s.corked = true, false
		c.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		var read int64
		step := func() {
			c.mu.Lock()
			w.begin(paCmdRequest, paInvalidIndex)
			w.u32(s.channel)
			w.u32(uint32(s.bufBytes))
			if err := c.dispatch(w.b[paDescriptorSize:]); err != nil {
				t.Fatal(err)
			}
			read += int64(s.bufBytes)
			for i := range s.corr {
				if s.corr[i].valid {
					now := time.Now()
					w.begin(paCmdReply, s.corr[i].tag)
					w.usec(10000)
					w.usec(0)
					w.boolean(true)
					w.timeval(now)
					w.timeval(now)
					w.s64(read + int64(2*s.bufBytes))
					w.s64(read)
					w.u64(0)
					w.u64(uint64(read))
					if err := c.dispatch(w.b[paDescriptorSize:]); err != nil {
						t.Fatal(err)
					}
					break
				}
			}
			c.mu.Unlock()
		}
		for range 100 {
			step()
		}
		if a := testing.AllocsPerRun(200, step); a != 0 {
			t.Errorf("%+v: %v allocations a buffer", p, a)
		}
		if r.count() < 300 || r.maxDelay <= 0 {
			t.Fatalf("%+v: rendered %d, delays %v..%v", p, r.count(), r.minDelay, r.maxDelay)
		}
		c.close()
		close(c.done)
		f1.Close()
	}
}
