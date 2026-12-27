package audio

import (
	"runtime"
	"testing"
	"time"
)

// TestBufferFrames checks the callback sizes of contexts on Chrome's fake
// output, from their baseLatency in Chrome 143 on Linux.
func TestBufferFrames(t *testing.T) {
	for _, c := range []struct {
		hint Latency
		rate int
		want int
	}{
		{Latency{}, 44100, 441},
		{Latency{Category: LatencyBalanced}, 44100, 441},
		{Latency{Category: LatencyPlayback}, 44100, 1024},
		{Latency{LatencyExact, 0.05}, 44100, 2304},
		{Latency{LatencyExact, 0.001}, 44100, 128},
		{Latency{LatencyExact, 1}, 44100, 8192},
		{Latency{}, 22050, 221},
		{Latency{}, 96000, 961},
	} {
		if runtime.GOOS == "windows" && (c.hint.Category == LatencyPlayback || c.hint.Category == LatencyExact && c.hint.Seconds == 0.05) {
			continue
		}
		if got := BufferFrames(c.hint, c.rate, FakeParams); got != c.want {
			t.Errorf("%+v at %d: %d frames, want %d", c.hint, c.rate, got, c.want)
		}
	}
}

// TestDestination checks a realtime context renders as Chrome's
// AudioDestination does for 441-frame buffers: a buffer late, in whole
// quanta, and where its output is.
func TestDestination(t *testing.T) {
	c := NewRealtime(2, 44100)
	n, _ := c.NewConstantSource()
	n.Connect(0, c.Destination(), 0)
	if err := n.Start(0); err != nil {
		t.Fatal(err)
	}
	d := NewDestination(c, 2, 441)
	out := make([]float32, 2*441)
	at := time.Unix(100, 0)
	for k := 1; k <= 5; k++ {
		d.Render(out, 20*time.Millisecond, at)
		if want := 128 * ((441*k + 127) / 128); c.Frame() != want {
			t.Fatalf("after %d buffers at frame %d, want %d", k, c.Frame(), want)
		}
		want := float32(1)
		if k == 1 {
			want = 0
		}
		for i, v := range out {
			if v != want {
				t.Fatalf("buffer %d sample %d is %v, want %v", k, i, v, want)
			}
		}
		pos, stamp, lat := d.Position()
		if wantPos := max(0, float64(441*(k-1))/44100-0.03); pos < wantPos-1e-9 || pos > wantPos+1e-9 || !stamp.Equal(at) || lat != 0.03 {
			t.Fatalf("buffer %d: position %v at %v latency %v, want %v", k, pos, stamp, lat, wantPos)
		}
	}
	if a := testing.AllocsPerRun(100, func() { d.Render(out, 0, at) }); a != 0 {
		t.Errorf("%v allocations a buffer", a)
	}
}
