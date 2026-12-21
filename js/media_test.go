package js

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestMediaChrome runs the pages of testdata/media.
func TestMediaChrome(t *testing.T) {
	servedPages(t, "media", "events", "play", "wav", "mp4", "audio", "mse", "webaudio", "webaudio2", "webrtc", "webrtc2", "webrtc3", "webrtc4", "decode", "ts", "tracks", "cues", "streams", "srcobject", "capture", "webrtc5", "glcapture", "offcapture")
}

// TestPaymentChrome runs the pages of testdata/payment, as
// TestMediaChrome does.
func TestPaymentChrome(t *testing.T) {
	servedPages(t, "payment", "basics", "abort", "methods", "manifest")
}

// TestFrameUnloadChrome runs the pages of testdata/frames.
func TestFrameUnloadChrome(t *testing.T) {
	servedPages(t, "frames", "unload")
}

// crossOrigin makes the responses fetch gives to no-cors requests for a
// host other than host opaque, as the browser's CORS checks do.
func crossOrigin(fetch func(*Request) (*Response, error), host string) func(*Request) (*Response, error) {
	return func(req *Request) (*Response, error) {
		resp, err := fetch(req)
		if u, perr := url.Parse(req.URL); err == nil && perr == nil && u.Host != host && req.Mode == "no-cors" {
			resp.Type = "opaque"
		}
		return resp, err
	}
}

// servedPages runs the pages of testdata/<group>, each with the files of
// its directory, and checks what they log against what Chrome logged.
func servedPages(t *testing.T, group string, names ...string) {
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", group, name)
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
			opt.Fetch = crossOrigin(swServe(dir), "127.0.0.1:8792")
			r, err := Open(src, page.Options{Width: 320, Height: 200, BaseURL: "http://127.0.0.1:8792/index.html"}, opt)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			// A frame every 16 ms, as the intersection observers that start
			// muted autoplay need.
			// A page that connects over the network keeps to real time.
			realtime := name == "webrtc3" || name == "webrtc4"
			// What Chrome logged is the page's console.log; the warnings
			// and errors the browser adds are not compared.
			logged := func() []string {
				var out []string
				for _, o := range l.out {
					if strings.HasPrefix(o, "log: ") {
						out = append(out, o)
					}
				}
				return out
			}
			for i, end := 0, time.Now().Add(time.Minute); len(logged()) == 0 && time.Now().Before(end); i++ {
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
			out := logged()
			if len(out) != 1 {
				t.Fatalf("console: %q", l.out)
			}
			got := strings.Split(strings.TrimPrefix(out[0], "log: "), "\n")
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
