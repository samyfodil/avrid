package browser

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// perfServer serves testdata/perftiming.html and the resources it
// fetches, and takes its result.
func perfServer(t *testing.T, result chan<- string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/", pageServer(t, "perftiming", result))
	font, err := os.ReadFile("../testdata/render/fonts/Ahem.ttf")
	if err != nil {
		t.Skip("no test font:", err)
	}
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82")
	var gz bytes.Buffer
	z := gzip.NewWriter(&gz)
	io.WriteString(z, "window.gz = '"+strings.Repeat("compressed ", 200)+"';")
	z.Close()
	files := map[string]struct{ typ, body string }{
		"/p/style.css": {"text/css", `@import "/p/imp.css"; @font-face { font-family: F; src: url(/p/font.ttf) } #f { font-family: F }
#bg { width: 10px; height: 10px; background: url(/p/bg.png) }`},
		"/p/imp.css":       {"text/css", "#f { color: green }"},
		"/p/print.css":     {"text/css", "p { color: red }"},
		"/p/body.css":      {"text/css", "p { margin: 1px }"},
		"/p/head.js":       {"text/javascript", "window.head = 1;"},
		"/p/body.js":       {"text/javascript", "window.body = 1;"},
		"/p/mod.mjs":       {"text/javascript", "import { x } from '/p/dep.mjs'; window.mod = x;"},
		"/p/dep.mjs":       {"text/javascript", "export const x = 1;"},
		"/p/font.ttf":      {"font/ttf", string(font)},
		"/p/img.png":       {"image/png", string(png)},
		"/p/bg.png":        {"image/png", string(png)},
		"/p/frame-img.png": {"image/png", string(png)},
		"/p/data.json":     {"application/json", `{"a":1}`},
		"/p/frame.html": {"text/html", `<!doctype html><p>frame <img src="/p/frame-img.png" width=5 height=5>
<script>onload = () => { const res = performance.getEntriesByType('resource').map(e => e.initiatorType + ' ' + e.name.replace(/^.*\//, '')).join();
setTimeout(() => { const n = performance.getEntriesByType('navigation')[0];
parent.postMessage('frame ' + n.initiatorType + ' ' + n.nextHopProtocol + ' ' + n.responseStatus + ' ' + (n.transferSize > 300) + ' ' + (n.responseEnd > 0) + ' ' + res, '*'); }, 100); };</script>`},
	}
	for p, f := range files {
		mux.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", f.typ)
			io.WriteString(w, f.body)
		})
	}
	mux.HandleFunc("/p/gz.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(gz.Bytes())
	})
	mux.HandleFunc("/p/missing.png", http.NotFound)
	mux.HandleFunc("/p/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/p/data.json?redirected", http.StatusFound)
	})
	mux.HandleFunc("/p/beacon", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/p/cross.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(png)
	})
	mux.HandleFunc("/p/tao.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Timing-Allow-Origin", "*")
		w.Write(png)
	})
	return mux
}

// TestPerformanceTiming checks the page's performance timeline against
// Chrome 143's: the entry types it supports and observe's errors, the
// navigation's entry and a resource entry for each fetch, with what
// fetched it, whether it blocked rendering, its timing, sizes, protocol
// and status, a cross-origin one's as its Timing-Allow-Origin shares
// them, redirects and content codings, the frames' (in a frame's
// timeline by its load event), workers' and beacons', the first paints
// and the visibility state, the resource timing buffer and its full
// event, and the observers told of each.
func TestPerformanceTiming(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(perfServer(t, result))
	defer srv.Close()
	got := pageResult(t, srv.URL+"/", result)
	compareLines(t, "perftiming", got)
}
