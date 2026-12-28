package js

import (
	"encoding/binary"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestMediaChrome runs the pages of testdata/media.
func TestMediaChrome(t *testing.T) {
	stunServers(t)
	servedPages(t, "media", "events", "play", "wav", "mp4", "audio", "mse", "webaudio", "webaudio2", "webrtc", "webrtc2", "webrtc3", "webrtc4", "decode", "ts", "tracks", "cues", "streams", "srcobject", "capture", "webrtc5", "glcapture", "offcapture", "webrtc6", "webrtc7")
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

// stunServers serves STUN on 127.0.0.1 as testdata/media/webrtc6 asks:
// at port 3478 answering each binding request with the address it came
// from, at 3477 with 400 Bad Request.
func stunServers(t *testing.T) {
	for port, ok := range map[int]bool{3478: true, 3477: false} {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		go func() {
			buf := make([]byte, 1500)
			for {
				n, from, err := conn.ReadFromUDPAddrPort(buf)
				if err != nil {
					return
				}
				if n < 20 || binary.BigEndian.Uint16(buf) != 0x0001 {
					continue
				}
				res := binary.BigEndian.AppendUint16(nil, 0x0101)
				attr := binary.BigEndian.AppendUint16(nil, 0x0020)
				attr = binary.BigEndian.AppendUint16(attr, 8)
				attr = append(attr, 0, 1)
				attr = binary.BigEndian.AppendUint16(attr, from.Port()^0x2112)
				ip := from.Addr().Unmap().As4()
				for i, m := range []byte{0x21, 0x12, 0xa4, 0x42} {
					attr = append(attr, ip[i]^m)
				}
				if !ok {
					res[1] = 0x11
					attr = append(binary.BigEndian.AppendUint16(nil, 0x0009), 0, 15, 0, 0, 4, 0)
					attr = append(attr, "Bad Request\x00"...)
				}
				res = binary.BigEndian.AppendUint16(res, uint16(len(attr)))
				res = append(append(res, buf[4:20]...), attr...)
				conn.WriteToUDPAddrPort(res, from)
			}
		}()
	}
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
			if name == "webrtc6" && runtime.GOOS == "windows" {
				// Windows does not deliver what a socket bound to the
				// default route's address sends to 127.0.0.1, where the
				// test's STUN servers are.
				t.Skip("no loopback from a LAN address on Windows")
			}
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
			realtime := name == "webrtc3" || name == "webrtc4" || name == "webrtc7"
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

// TestAudioContextChrome runs AudioContexts on the fake output Chrome has
// with no device, as the page's clock drives it: their autoplay, states,
// events, latencies, clock and output timestamps, and samples.
func TestAudioContextChrome(t *testing.T) { chromeDrive(t, "audiocontext") }

// TestMediaAudioChrome plays media elements' audio on Chrome's fake
// output: the time the audio clock gives, held back by the output's
// delay, through pause, rate changes, seeks, the end, loops and muting.
func TestMediaAudioChrome(t *testing.T) { chromeDrive(t, "mediaaudio") }

func TestMediaCodecsChrome(t *testing.T) { chromeDrive(t, "mediacodecs") }
