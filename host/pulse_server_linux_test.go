package host

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/samyfodil/avrid/audio"
)

// Tests against a real server. AVRID_PULSE_TEST_SOCKET names a private
// PulseAudio's socket, with a null sink; AVRID_PULSE_TEST_START a script
// that starts one, given the socket path to listen on, which the test
// kills. AVRID_AUDIO_TEST=1 plays half a second of silence on the default
// server. None of them plays anything but zeros.

func pulseTestServer(t *testing.T) {
	sock := os.Getenv("AVRID_PULSE_TEST_SOCKET")
	if sock == "" {
		t.Skip("AVRID_PULSE_TEST_SOCKET is not set")
	}
	t.Setenv("PULSE_SERVER", "unix:"+sock)
}

func TestPulseServerPreferred(t *testing.T) {
	pulseTestServer(t)
	p, err := pulseDevice{}.Preferred()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("preferred %+v", p)
	if p.Frames != 512 || p.Rate <= 0 || p.Channels <= 0 || p.MinFrames != 0 || p.MaxFrames != 0 {
		t.Fatalf("preferred %+v", p)
	}
	if want := os.Getenv("AVRID_PULSE_TEST_RATE"); want != "" && want != strconv.Itoa(p.Rate) {
		t.Fatalf("rate %d, want %s", p.Rate, want)
	}
}

func TestPulseServerPlay(t *testing.T) {
	pulseTestServer(t)
	for _, p := range []audio.Params{
		{Rate: 44100, Channels: 2, Frames: 512},
		{Rate: 3000, Channels: 1, Frames: 128},
		{Rate: 384000, Channels: 2, Frames: 4096},
		{Rate: 768000, Channels: 2, Frames: 8192},
		{Rate: 48000, Channels: 8, Frames: 8192},
	} {
		pulsePlaySilence(t, p, 1500*time.Millisecond)
	}
}

func pulsePlaySilence(t *testing.T, p audio.Params, d time.Duration) {
	t.Helper()
	r := newPulseTestRenderer(p)
	st, err := pulseDevice{}.Open(p, r)
	if err != nil {
		t.Fatalf("%+v: %v", p, err)
	}
	defer st.Close()
	if n := r.count(); n != 0 {
		t.Fatalf("%+v: rendered %d buffers before Start", p, n)
	}
	if err := st.Start(); err != nil {
		t.Fatal(err)
	}
	// A null sink that has run idle may have rendered up to two seconds
	// ahead, which it plays out before a new stream; Chrome waits as long.
	waitFor(t, "a render", func() bool { return r.count() > 0 })
	t0, n0 := time.Now(), r.count()
	time.Sleep(d)
	if err := st.Stop(); err != nil {
		t.Fatal(err)
	}
	el := time.Since(t0)
	n := r.count()
	frames := (n - n0) * p.Frames
	played := time.Duration(frames) * time.Second / time.Duration(p.Rate)
	t.Logf("%+v: %d buffers in %v, %v of audio, delays %v..%v", p, n, el, played, r.minDelay, r.maxDelay)
	// The server's buffer holds about 3 buffers or 20 ms more than has
	// played; a loaded machine plays less than it should.
	if played > el+time.Duration(3*p.Frames)*time.Second/time.Duration(p.Rate)+250*time.Millisecond || played < el/3 {
		t.Errorf("%+v: rendered %v of audio in %v", p, played, el)
	}
	if r.maxDelay <= 0 || r.maxDelay > 2*time.Second {
		t.Errorf("%+v: delays %v..%v", p, r.minDelay, r.maxDelay)
	}
	time.Sleep(200 * time.Millisecond)
	if m := r.count(); m != n {
		t.Fatalf("%+v: rendered %d buffers after Stop", p, m-n)
	}
	if err := st.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a render after restarting", func() bool { return r.count() > n })
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	m := r.count()
	time.Sleep(100 * time.Millisecond)
	if r.count() != m || r.failed() != nil {
		t.Fatalf("%+v: rendered after Close, or failed: %v", p, r.failed())
	}
}

// TestPulseServerDies starts a server, plays to it and kills it.
func TestPulseServerDies(t *testing.T) {
	script := os.Getenv("AVRID_PULSE_TEST_START")
	if script == "" {
		t.Skip("AVRID_PULSE_TEST_START is not set")
	}
	sock := filepath.Join(t.TempDir(), "native")
	cmd := exec.Command(script, sock)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
		}
	}()
	t.Setenv("PULSE_SERVER", "unix:"+sock)
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(sock); err == nil {
			if _, err := (pulseDevice{}).Preferred(); err == nil {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the server did not start")
		}
		time.Sleep(100 * time.Millisecond)
	}
	p := audio.Params{Rate: 48000, Channels: 2, Frames: 480}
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
	cmd.Process.Kill()
	select {
	case <-playing.failedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("no Failed after the server died")
	}
	n := playing.count()
	time.Sleep(100 * time.Millisecond)
	if playing.count() != n || stopped.failed() != nil {
		t.Fatalf("rendered after failing, or a stopped stream failed: %v", stopped.failed())
	}
	if err := b.Start(); err == nil || stopped.failed() == nil {
		t.Fatalf("Start of a dead stream: %v, Failed %v", err, stopped.failed())
	}
	if err := a.Stop(); err == nil {
		t.Fatal("Stop of a dead stream gave no error")
	}
	if playing.fails.Load() != 1 || stopped.fails.Load() != 1 {
		t.Fatalf("Failed %d and %d times", playing.fails.Load(), stopped.fails.Load())
	}
}

// TestPulseDefaultSilence plays half a second of silence on the machine's
// default server, as Chrome would play to it.
func TestPulseDefaultSilence(t *testing.T) {
	if os.Getenv("AVRID_AUDIO_TEST") != "1" {
		t.Skip("AVRID_AUDIO_TEST is not 1")
	}
	p, err := pulseDevice{}.Preferred()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("preferred %+v", p)
	r := newPulseTestRenderer(p)
	st, err := pulseDevice{}.Open(p, r)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if err := st.Stop(); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d buffers, delays %v..%v", r.count(), r.minDelay, r.maxDelay)
	if r.count() == 0 || r.failed() != nil {
		t.Fatalf("rendered %d buffers, failed %v", r.count(), r.failed())
	}
}
