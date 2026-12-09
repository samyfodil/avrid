package js

import (
	"fmt"
	"image"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestNavigatorObjects checks testdata/navigator.html's log against Chrome
// 143's in a secure and an insecure context, Chrome set to download PDFs
// rather than show them: navigator's plugin and MIME type arrays, network
// information, permissions, user activation, notifications, the screen
// and its orientation, window.chrome and performance.memory, their
// interfaces, the states and names of permissions and the errors each
// gives. The page holds its load event with an image from /slow, which
// Chrome's server answered once the script was done.
func TestNavigatorObjects(t *testing.T) {
	compareWithChrome(t, "navigator")
}

// TestWindowObjects checks the window's members against Chrome 143's in
// secure and insecure contexts: how each is defined, the event handlers of
// the window, elements, documents and the body, what the window's bars,
// external, styleMedia and visualViewport give, its operations' lengths
// and argument checks, find, open, NodeFilter, the body's handlers that
// are the window's, window.event during and after a dispatch and in a
// shadow tree, and what writing or deleting its attributes does.
func TestWindowObjects(t *testing.T) {
	compareWithChrome(t, "window")
}

// compareWithChrome opens testdata/name.html at a secure and an insecure
// URL and compares what it logs with what Chrome 143 logged for it,
// testdata/name-secure.want and name-insecure.want.
func compareWithChrome(t *testing.T, name string) {
	t.Helper()
	src, err := os.ReadFile("testdata/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"secure", "insecure"} {
		want, err := os.ReadFile("testdata/" + name + "-" + c + ".want")
		if err != nil {
			t.Fatal(err)
		}
		u := "https://x.test/" + name + ".html"
		if c == "insecure" {
			u = "http://x.test/" + name + ".html"
		}
		l := &logger{t: t}
		r, err := Open(src, page.Options{Width: 780, Height: 493, BaseURL: u}, l.opt())
		if err != nil {
			t.Fatal(err)
		}
		for range 20 {
			r.Advance(100 * time.Millisecond)
		}
		r.Close()
		got := strings.TrimPrefix(strings.Join(l.out, "\n"), "log: ")
		if w := strings.TrimSpace(string(want)); got != w {
			gl, wl := strings.Split(got, "\n"), strings.Split(w, "\n")
			for i := range max(len(gl), len(wl)) {
				var g, w string
				if i < len(gl) {
					g = gl[i]
				}
				if i < len(wl) {
					w = wl[i]
				}
				if g != w {
					t.Errorf("%s: line %d:\n%s\nwant\n%s", c, i+1, g, w)
				}
			}
		}
	}
}

// TestDeviceValues checks the values navigator, screen, the window and
// performance.memory give: the device's processors and memory, the
// network's quality with the page's host's noise, the screen and window
// the page is shown in, which device media features match too, and the
// heap in Chrome's buckets; then those of a screen that turns portrait,
// and a window attribute a script replaces.
func TestDeviceValues(t *testing.T) {
	src := `<script>
const log = () => console.log(navigator.hardwareConcurrency, navigator.deviceMemory, navigator.connection.effectiveType, navigator.connection.rtt,
	navigator.connection.downlink, screen.width, screen.height, screen.availLeft, screen.availTop, screen.availWidth, screen.availHeight,
	screenX, screenY, screenLeft, screenTop, outerWidth, outerHeight, innerWidth, innerHeight, screen.orientation.type,
	matchMedia('(device-width: 1920px) and (device-height: 1080px)').matches, performance.memory.usedJSHeapSize, performance.memory.totalJSHeapSize);
log();
setTimeout(() => {
	log();
	screenX = 5;
	const d = Object.getOwnPropertyDescriptor(window, 'screenX');
	console.log(screenX, d.value, d.writable, d.enumerable);
}, 100);
</script>`
	l := &logger{t: t}
	scr := page.Screen{Size: image.Pt(1920, 1080), Avail: image.Rect(0, 25, 1920, 1080), Window: image.Rect(100, 50, 900, 650)}
	r, err := Open([]byte(src), page.Options{Width: 800, Height: 560, BaseURL: "https://x.test/", Screen: scr}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Page().SetScreen(page.Screen{Size: image.Pt(1080, 1920), Window: image.Rect(0, 0, 800, 600)})
	for range 3 {
		r.Advance(100 * time.Millisecond)
	}
	ect, rtt, downlink := NetworkQuality("x.test")
	device := fmt.Sprintf("%d %s %s %d %s", runtime.NumCPU(), strconv.FormatFloat(DeviceMemory(), 'f', -1, 64), ect, rtt, strconv.FormatFloat(downlink, 'f', -1, 64))
	want := []string{
		"log: " + device + " 1920 1080 0 25 1920 1055 100 50 100 50 800 600 800 560 landscape-primary true 10000000 10000000",
		"log: " + device + " 1080 1920 0 0 1080 1920 0 0 0 0 800 600 800 560 portrait-primary false 10000000 10000000",
		"log: 5 5 true true",
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

// TestDeviceMemory checks memory rounded as Chrome rounds it: to the
// nearer power of two, the lower when halfway, at most 8 GiB; and that the
// system says how much it has.
func TestDeviceMemory(t *testing.T) {
	for mb, want := range map[uint64]float64{512: 0.5, 768: 0.5, 1000: 1, 1600: 2, 3072: 2, 3500: 4, 6144: 4, 7900: 8, 16384: 8, 65536: 8} {
		if got := deviceMemory(mb); got != want {
			t.Errorf("%d MiB: %v, want %v", mb, got, want)
		}
	}
	switch runtime.GOOS {
	case "linux", "darwin", "windows":
		if m := physicalMemory(); m < 256<<20 {
			t.Errorf("physical memory: %d bytes", m)
		}
	}
}

// TestQuantizeMemory checks heap sizes put in Chrome's buckets.
func TestQuantizeMemory(t *testing.T) {
	for size, want := range map[int]int{0: 10000000, 2 << 20: 10000000, 10000000: 10000000, 10000001: 10600000,
		19000000: 19300000, 500000000: 521000000, 3700000000: 3760000000, 5000000000: 3760000000} {
		if got := quantizeMemory(size); got != want {
			t.Errorf("%d: %d, want %d", size, got, want)
		}
	}
}

// TestNetworkQuality checks the network's quality as Chrome gives it for
// a connection of a type it does not know: its effective type, its round
// trip time and downlink rounded with up to 10% of noise, the same for a
// host each time, and not the same for every host.
func TestNetworkQuality(t *testing.T) {
	rtts := map[int]bool{}
	for i := range 50 {
		host := fmt.Sprintf("h%d.test", i)
		ect, rtt, downlink := NetworkQuality(host)
		if ect != "4g" || rtt%50 != 0 || rtt < 100 || rtt > 150 || downlink < 1.75 || downlink > 2.15 {
			t.Errorf("%s: %s %d %v", host, ect, rtt, downlink)
		}
		if kbps := int(downlink*1000 + 0.5); kbps%50 != 0 {
			t.Errorf("%s: downlink %v not a multiple of 50 kbps", host, downlink)
		}
		if e, r, d := NetworkQuality(host); e != ect || r != rtt || d != downlink {
			t.Errorf("%s: %s %d %v then %s %d %v", host, ect, rtt, downlink, e, r, d)
		}
		rtts[rtt] = true
	}
	if len(rtts) < 2 {
		t.Errorf("one rtt for 50 hosts: %v", rtts)
	}
}
