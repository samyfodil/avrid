package browser

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"
)

// lcpPNG is a PNG w by h, of noise, or of one color if solid, in a
// few bytes.
func lcpPNG(w, h int, solid bool) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	seed := uint32(w*7919 + h)
	for i := 0; i < len(img.Pix); i += 4 {
		seed = seed*1664525 + 1013904223
		c := color.NRGBA{uint8(seed >> 24), uint8(seed >> 16), uint8(seed >> 8), 255}
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	var b bytes.Buffer
	if solid {
		png.Encode(&b, image.NewPaletted(img.Rect, color.Palette{color.NRGBA{40, 120, 200, 255}}))
	} else {
		png.Encode(&b, img)
	}
	return b.Bytes()
}

// paintServer serves page name, the largest contentful paint frames, the
// test font and images, each after the delay its query asks, and takes
// its result.
func paintServer(t *testing.T, name string, result chan<- string) http.Handler {
	page, err := os.ReadFile("testdata/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	font, err := os.ReadFile("../testdata/render/fonts/Ahem.ttf")
	if err != nil {
		t.Skip("no test font:", err)
	}
	files := map[string]struct {
		typ  string
		body []byte
	}{
		"/f/ahem.ttf":  {"font/ttf", font},
		"/i/ahem.ttf":  {"font/ttf", font},
		"/i/photo.png": {"image/png", lcpPNG(200, 150, false)},
		"/i/small.png": {"image/png", lcpPNG(20, 15, false)},
		"/i/solid.png": {"image/png", lcpPNG(240, 160, true)},
		"/i/bg.png":    {"image/png", lcpPNG(250, 180, false)},
		"/i/full.png":  {"image/png", lcpPNG(100, 100, false)},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("/f/{name}", func(w http.ResponseWriter, r *http.Request) {
		if f, ok := files[r.URL.Path]; ok {
			w.Header().Set("Content-Type", f.typ)
			w.Write(f.body)
			return
		}
		b, err := os.ReadFile("testdata/lcp/" + r.PathValue("name"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		typ := "text/html; charset=utf-8"
		if bytes.HasSuffix([]byte(r.URL.Path), []byte(".js")) {
			typ = "text/javascript"
		}
		w.Header().Set("Content-Type", typ)
		w.Write(b)
	})
	mux.HandleFunc("/i/{name}", func(w http.ResponseWriter, r *http.Request) {
		f, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if ms, err := strconv.Atoi(r.URL.Query().Get("delay")); err == nil {
			select {
			case <-time.After(time.Duration(ms) * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", f.typ)
		w.Write(f.body)
	})
	mux.HandleFunc("/result", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		select {
		case result <- string(b):
		default:
		}
	})
	return mux
}

// TestLCP checks the largest contentful paint entries of documents
// against Chrome 143's: the text and images each one paints, as large as
// they show in the viewport, and when they stop.
func TestLCP(t *testing.T) { paintTest(t, "lcp", 645, 290, 1300*time.Millisecond) }

// TestElementTiming checks the element timing entries of a document
// against Chrome 143's: the text and images of the elements it names, as
// they first paint, and what of them the viewport shows.
func TestElementTiming(t *testing.T) { paintTest(t, "elementtiming", 700, 500, 1300*time.Millisecond) }

// TestLayoutShift checks the layout shift entries of a document against
// Chrome 143's: which of its boxes and text moved, how much of the
// viewport they moved, and whether input came just before.
func TestLayoutShift(t *testing.T) { paintTest(t, "layoutshift", 700, 550, 2500*time.Millisecond) }

// TestFontFaceSet checks document.fonts and FontFace against Chrome
// 143's: the faces of the document's @font-face rules with their
// statuses, each loaded once text laid out in its family needs it or a
// script asks for it, check, load and ready, the loading, loadingdone and
// loadingerror events, and the faces scripts make from URLs and bytes.
func TestFontFaceSet(t *testing.T) { pageTest(t, "fonts", nil) }

// paintTest visits page name, clicks it at x, y as Chrome's driver does,
// wait after it loaded, and compares its result with Chrome's. Under the
// race detector frames take several times as long, so which elements
// paint in a frame of their own, and when, are no longer as in Chrome;
// the run is still checked for races, and for a result.
func paintTest(t *testing.T, name string, x, y float64, wait time.Duration) {
	got := visitResult(t, name, func(b *Tab) {
		for end := time.Now().Add(30 * time.Second); ; {
			runFor(t, b, 20*time.Millisecond)
			if v, err := b.rt.Run("loaded", "document.readyState === 'complete'"); err == nil && v.ToBoolean() {
				break
			}
			if time.Now().After(end) {
				t.Fatal("the page did not load")
			}
		}
		runFor(t, b, wait)
		step(b, click(x, y+float64(b.barH()))...)
	})
	if underRace {
		if got == "" {
			t.Error("no result")
		}
		return
	}
	compareLines(t, name, got)
}

// pageTest visits page name, does act to it unless act is nil, and
// compares its result with Chrome's.
func pageTest(t *testing.T, name string, act func(*Tab)) {
	compareLines(t, name, visitResult(t, name, act))
}

// visitResult visits page name, does act to it unless act is nil, and is
// the result the page posts.
func visitResult(t *testing.T, name string, act func(*Tab)) string {
	t.Helper()
	result := make(chan string, 1)
	srv := httptest.NewServer(paintServer(t, name, result))
	defer srv.Close()
	// The page's viewport is Chrome's, 800×600.
	b, err := New(&fakeWindow{w: 800, h: 600}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	if act != nil {
		act(b)
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); {
		select {
		case got := <-result:
			return got
		default:
		}
		runFor(t, b, 10*time.Millisecond)
	}
	t.Fatal("no result")
	return ""
}
