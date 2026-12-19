package js

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestMediaChrome runs the pages of testdata/media, each with the files
// of its directory, and checks what they log against what Chrome logged.
func TestMediaChrome(t *testing.T) {
	for _, name := range []string{"events", "play", "wav", "mp4", "audio", "mse", "webaudio", "webaudio2", "webrtc", "webrtc2", "webrtc3", "webrtc4"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", "media", name)
			src, err := os.ReadFile(filepath.Join(dir, "index.html"))
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(dir + ".chrome")
			if err != nil {
				t.Fatal(err)
			}
			l := &logger{t: t}
			opt := l.opt()
			opt.Fetch = swServe(dir)
			r, err := Open(src, page.Options{Width: 320, Height: 200, BaseURL: "http://127.0.0.1:8792/index.html"}, opt)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			// A frame every 16 ms, as the intersection observers that start
			// muted autoplay need.
			// A page that connects over the network keeps to real time.
			realtime := name == "webrtc3" || name == "webrtc4"
			for i, end := 0, time.Now().Add(time.Minute); len(l.out) == 0 && time.Now().Before(end); i++ {
				if realtime {
					time.Sleep(4 * time.Millisecond)
				}
				r.Advance(4 * time.Millisecond)
				if i%4 == 3 {
					if err := r.Frame(); err != nil {
						t.Fatal(err)
					}
				}
			}
			if len(l.out) != 1 {
				t.Fatalf("console: %q", l.out)
			}
			got := strings.Split(strings.TrimPrefix(l.out[0], "log: "), "\n")
			if os.Getenv("MEDIA_DUMP") != "" {
				os.WriteFile(os.Getenv("MEDIA_DUMP"), []byte(strings.Join(got, "\n")+"\n"), 0o644)
			}
			ws := strings.Split(strings.TrimSuffix(string(want), "\n"), "\n")
			for i, w := range ws {
				if i >= len(got) {
					t.Fatalf("missing from %q on", w)
				}
				if got[i] != w {
					t.Errorf("line %d\ngot  %s\nwant %s", i+1, got[i], w)
				}
			}
			if len(got) > len(ws) {
				t.Errorf("extra: %q", got[len(ws):])
			}
		})
	}
}
