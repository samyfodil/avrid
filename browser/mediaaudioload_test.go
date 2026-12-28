package browser

import (
	"os"
	"testing"
	"time"
)

// TestMediaAudioLoad checks an audio element's audio as its file arrives
// against Chrome 143 on the same server: the audio renderer plays what has
// come, underflows where it runs out, so that the element waits with its
// clock stopped, and plays on as the rest comes; a seek past what came
// flushes it and plays from the time sought. What it plays is recorded
// through a MediaElementAudioSourceNode.
func TestMediaAudioLoad(t *testing.T) {
	s, a, o := startMediaServersOn(t, "mediaaudioload.html")
	defer a.Close()
	defer o.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	u, want := a.URL+"/", "mediaaudioload"
	if v := os.Getenv("ONLY"); v != "" {
		u, want = u+"?only="+v, "zz_mediaaudioload_"+v
	}
	b.visit(u)
	// The audio plays only after a user activation, which a click on the
	// page once it is there gives.
	clicked := false
	for end := time.Now().Add(180 * time.Second); time.Now().Before(end); {
		select {
		case got := <-s.result:
			compareLines(t, want, got)
			return
		default:
		}
		if !clicked {
			if v, err := b.rt.Run("ready", "typeof scenarios === 'object'"); err == nil && v.ToBoolean() {
				step(b, click(10, barHeight+10)...)
				clicked = true
			}
		}
		step(b)
		b.poll()
		if b.rt.WantsFrame() {
			if err := b.rt.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		b.rt.Advance(4 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	v, err := b.rt.Run("out", "out.join('\\n')")
	t.Fatalf("no result; so far:\n%s %v", v.String(), err)
}
