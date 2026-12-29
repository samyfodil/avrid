package browser

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// pdfServer serves testdata/pdf/hello.pdf, the PDF of issue #31, as
// application/pdf, as itself with no type, and pages that show it in an
// iframe, an embed and an object.
func pdfServer(t *testing.T) *httptest.Server {
	pdf, err := os.ReadFile("testdata/pdf/hello.pdf")
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hello.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Write(pdf)
		case "/untyped":
			w.Header()["Content-Type"] = nil
			w.Write(pdf)
		case "/frame.html":
			w.Write([]byte(`<!doctype html><body><iframe id=f src="hello.pdf" width="500" height="250"></iframe>`))
		case "/embed.html":
			w.Write([]byte(`<!doctype html><body><embed id=e src="hello.pdf" type="application/pdf" width="500" height="250">` +
				`<object id=o data="hello.pdf" type="application/pdf" width="500" height="250"></object>`))
		default:
			http.NotFound(w, r)
		}
	}))
}

// pdfGUID is the random name Chrome gives a PDF document's embed.
var pdfGUID = regexp.MustCompile(`[0-9A-F]{32}`)

// TestPDFDocumentChrome goes to a PDF, with its type and without, and has
// one in an iframe, and compares what scripts see of the document Chrome
// shows it in with what Chrome 143 gives (pdf-notes/tools/cdp.mjs).
func TestPDFDocumentChrome(t *testing.T) {
	srv := pdfServer(t)
	defer srv.Close()
	p := newAutomatedOn(t, ContextOptions{Width: 800, Height: 600}, srv)
	ctx := context.Background()
	const html = `"<html><head></head><body style=\"height: 100%; width: 100%; overflow: hidden; margin:0px; background-color: rgb(38, 38, 38);\">` +
		`<embed name=\"GUID\" style=\"position:absolute; left: 0; top: 0;\" width=\"100%\" height=\"100%\" src=\"about:blank\" type=\"application/pdf\" internalid=\"GUID\"></body></html>"`
	for _, path := range []string{"/hello.pdf", "/untyped"} {
		if _, err := p.Goto(ctx, srv.URL+path, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		for _, c := range [][2]string{
			{"document.contentType", `"application/pdf"`},
			{"document.title", `""`},
			{"document.body.innerText", `""`},
			{"document.documentElement.outerHTML", html},
			{"[document.characterSet, document.compatMode, document.doctype.name, document.embeds.length, window.length].join()", `"windows-1252,CSS1Compat,html,1,1"`},
		} {
			got := pdfGUID.ReplaceAllString(eval(t, p, c[0]), "GUID")
			if got != c[1] {
				t.Errorf("%s: %s = %s, want %s", path, c[0], got, c[1])
			}
		}
	}
	if _, err := p.Goto(ctx, srv.URL+"/frame.html", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{
		{"f.contentDocument.contentType", `"application/pdf"`},
		{"f.contentDocument.documentElement.outerHTML", html},
		{"[f.contentWindow.length, f.contentWindow.location.href === f.src, f.contentDocument.readyState, f.contentDocument.embeds.length, " +
			"f.contentDocument.plugins.length, f.contentDocument.body.innerText, f.contentDocument.characterSet, f.contentDocument.compatMode, " +
			"f.contentDocument.body.firstChild.constructor.name, typeof f.contentDocument.body.firstChild.postMessage, f.contentWindow[0] === undefined, " +
			"(() => { try { return f.contentWindow[0].document } catch (e) { return e.name } })()].join()",
			`"1,true,complete,1,1,,windows-1252,CSS1Compat,HTMLEmbedElement,function,false,SecurityError"`},
	} {
		got := pdfGUID.ReplaceAllString(eval(t, p, c[0]), "GUID")
		if got != c[1] {
			t.Errorf("%s = %s, want %s", c[0], got, c[1])
		}
	}
	// An embed's and an object's PDF show on the viewer's dark page, where
	// Chrome 143's is rgb(40, 40, 40), as is the iframe's around its page.
	for _, path := range []string{"/embed.html", "/frame.html"} {
		if _, err := p.Goto(ctx, srv.URL+path, GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		shot, err := p.Screenshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(shot))
		if err != nil {
			t.Fatal(err)
		}
		pts := []image.Point{{12, 12}, {500, 240}, {20, 250}}
		if path == "/embed.html" {
			pts = append(pts, image.Pt(12, 266), image.Pt(400, 400))
		}
		for _, pt := range pts {
			if r, g, b, _ := img.At(pt.X, pt.Y).RGBA(); r>>8 != 40 || g>>8 != 40 || b>>8 != 40 {
				t.Errorf("%s: pixel %v is %d,%d,%d, want 40,40,40", path, pt, r>>8, g>>8, b>>8)
			}
		}
	}
	// Without a renderer, the viewer offers the file to download: its
	// button saves the PDF under the name its URL gives it.
	var mu sync.Mutex
	var got []*Download
	if err := p.OnDownload(func(d *Download) {
		mu.Lock()
		got = append(got, d)
		mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.Mouse().Click(ctx, 260, 199); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		mu.Lock()
		n := len(got)
		mu.Unlock()
		if n > 0 {
			break
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("%d downloads, want 1", len(got))
	}
	at, err := got[0].Path()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile("testdata/pdf/hello.pdf")
	if name := got[0].SuggestedFilename(); name != "hello.pdf" || !bytes.Equal(b, want) {
		t.Errorf("downloaded %q, %d bytes, want hello.pdf, %d bytes", name, len(b), len(want))
	}
}

// TestPDFHook has an embedder take the PDFs a tab shows: it is offered
// the one in a frame, once, and the viewer's frame stays empty, the
// document's dark page showing; without it, the viewer shows.
func TestPDFHook(t *testing.T) {
	pdf, err := os.ReadFile("testdata/pdf/hello.pdf")
	if err != nil {
		t.Fatal(err)
	}
	for _, take := range []bool{true, false} {
		var mu sync.Mutex
		var offered []string
		opt := Options{Fetch: func(r *Request) ([]byte, error) {
			if strings.HasSuffix(r.URL, ".pdf") {
				return pdf, nil
			}
			return []byte(`<!doctype html><body style="margin:0"><iframe src="hello.pdf" style="border:0; display:block" width="400" height="200"></iframe>` +
				`<script>onload = () => document.title = 'loaded'</script>`), nil
		}}
		opt.PDF = func(u string, body []byte) bool {
			mu.Lock()
			offered = append(offered, fmt.Sprintf("%s %d", u, len(body)))
			mu.Unlock()
			return take
		}
		b, err := NewHeadless(400, 200, opt)
		if err != nil {
			t.Fatal(err)
		}
		h := b.win.(*headless)
		done := make(chan error, 1)
		go func() { done <- b.Run("http://test/") }()
		// The viewer's page is dark but for what it shows: the frame
		// is all the document's background if the embedder took it.
		var lit int
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			h.mu.Lock()
			title := h.title
			h.mu.Unlock()
			f := h.shown()
			if title != "loaded" || f == nil || f.RGBAAt(5, 5) != (color.RGBA{38, 38, 38, 255}) && f.RGBAAt(5, 5) != (color.RGBA{40, 40, 40, 255}) {
				continue
			}
			lit = 0
			for y := range 200 {
				for x := range 400 {
					if c := f.RGBAAt(x, y); c.R > 100 {
						lit++
					}
				}
			}
			if take || lit > 0 {
				break
			}
		}
		b.Stop()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		b.Close()
		mu.Lock()
		if want := []string{"http://test/hello.pdf 579"}; !slices.Equal(offered, want) {
			t.Errorf("take %v: offered %q, want %q", take, offered, want)
		}
		mu.Unlock()
		if take != (lit == 0) {
			t.Errorf("take %v: %d light pixels in the frame", take, lit)
		}
	}
}
