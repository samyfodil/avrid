package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/websocket"
)

var frontend = fstest.MapFS{
	"index.html":      {Data: []byte("<!DOCTYPE html>\n<title>app</title><script src=main.js></script>")},
	"main.js":         {Data: []byte("console.log(1)")},
	"lib/mod.mjs":     {Data: []byte("export {}")},
	"style.css":       {Data: []byte("body{}")},
	"data.json":       {Data: []byte("{}")},
	"app.wasm":        {Data: []byte("\x00asm")},
	"logo.svg":        {Data: []byte("<svg/>")},
	"font.woff2":      {Data: []byte("wOF2")},
	"docs/index.html": {Data: []byte("<p>docs")},
	"blob":            {Data: []byte("\x89PNG\r\n\x1a\n")},
	"bom.html":        {Data: []byte("\xef\xbb\xbf  <!doctype html><p>x")},
	"comment.html":    {Data: []byte("<!-- a -->\n<!-- b --><!DocType html><p>x")},
	"nodoctype.html":  {Data: []byte("<!-- a --><p>x")},
}

// get fetches u from a as the browser would, a request of kind.
func get(t *testing.T, a *App, u string, kind page.Kind) (string, browser.Reply, error) {
	t.Helper()
	var rep browser.Reply
	b, err := a.fetch(&browser.Request{URL: u, Kind: kind, Reply: &rep})
	return string(b), rep, err
}

func TestAssets(t *testing.T) {
	a, err := New(Options{Assets: frontend})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		path   string
		kind   page.Kind
		status int
		typ    string
		body   string
	}{
		{"/", page.KindDocument, 200, "text/html; charset=utf-8", "<!DOCTYPE html>\n<title>app</title><script src=main.js></script>"},
		{"/index.html", page.KindDocument, 200, "text/html; charset=utf-8", "<!DOCTYPE html>\n<title>app</title>"},
		{"/main.js", page.KindScript, 200, "text/javascript; charset=utf-8", "console.log(1)"},
		{"/lib/mod.mjs", page.KindModule, 200, "text/javascript; charset=utf-8", "export {}"},
		{"/style.css?v=2", page.KindStyle, 200, "text/css; charset=utf-8", "body{}"},
		{"/data.json", page.KindOther, 200, "application/json", "{}"},
		{"/app.wasm", page.KindOther, 200, "application/wasm", "\x00asm"},
		{"/logo.svg", page.KindImage, 200, "image/svg+xml", "<svg/>"},
		{"/font.woff2", page.KindFont, 200, "font/woff2", "wOF2"},
		{"/blob", page.KindImage, 200, "image/png", "\x89PNG"},
		{"/docs/", page.KindDocument, 200, "text/html; charset=utf-8", "<p>docs"},
		{"/bom.html", page.KindDocument, 200, "text/html; charset=utf-8", "\xef\xbb\xbf  <!doctype html><p>x"},
		{"/comment.html", page.KindDocument, 200, "text/html; charset=utf-8", "<!-- a -->\n<!-- b --><!DocType html><p>x"},
		{"/nodoctype.html", page.KindDocument, 200, "text/html; charset=utf-8", "<!-- a --><p>x"},
		// A route of the app's own is its index.html; a missing file
		// is not.
		{"/settings/profile", page.KindDocument, 200, "text/html; charset=utf-8", "<!DOCTYPE html>"},
		{"/missing.js", page.KindOther, 404, "text/plain; charset=utf-8", "Not Found"},
		{"/../../etc/passwd", page.KindOther, 404, "", ""},
	} {
		body, rep, err := get(t, a, Origin+c.path, c.kind)
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		if rep.Status != c.status || c.typ != "" && rep.Header.Get("Content-Type") != c.typ || !strings.HasPrefix(body, c.body) || rep.URL != Origin+c.path {
			t.Errorf("%s: got %d %q %q from %s, want %d %q %q", c.path, rep.Status, rep.Header.Get("Content-Type"), body, rep.URL, c.status, c.typ, c.body)
		}
	}
	// Without a Reply, as the page's subresources are loaded, a missing
	// file fails, and a module needs a JavaScript MIME type.
	if _, err := a.fetch(&browser.Request{URL: Origin + "/missing.js", Kind: page.KindScript}); err == nil {
		t.Error("a missing script loaded")
	}
	if _, err := a.fetch(&browser.Request{URL: Origin + "/style.css", Kind: page.KindModule}); err == nil {
		t.Error("a style sheet loaded as a module")
	}
}

func TestHandler(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"hello":"`+r.URL.Query().Get("name")+`"}`)
	})
	mux.HandleFunc("POST /main.js", func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusCreated)
		w.Write(b)
	})
	a, err := New(Options{Assets: frontend, Handler: mux})
	if err != nil {
		t.Fatal(err)
	}
	if body, rep, err := get(t, a, Origin+"/api/hello?name=go", page.KindOther); err != nil || rep.Status != 200 || body != `{"hello":"go"}` {
		t.Errorf("GET /api/hello: %d %q %v", rep.Status, body, err)
	}
	// Assets answer GET and HEAD alone.
	var rep browser.Reply
	b, err := a.fetch(&browser.Request{URL: Origin + "/main.js", Method: "POST", Body: []byte("posted"), Reply: &rep})
	if err != nil || rep.Status != 201 || string(b) != "posted" {
		t.Errorf("POST /main.js: %d %q %v", rep.Status, b, err)
	}
	if body, _, err := get(t, a, Origin+"/main.js", page.KindScript); err != nil || body != "console.log(1)" {
		t.Errorf("GET /main.js: %q %v", body, err)
	}
	if body, rep, err := get(t, a, Origin+"/nowhere", page.KindDocument); err != nil || rep.Status != 200 || !strings.Contains(body, "<title>app</title>") {
		t.Errorf("GET /nowhere: %d %q %v", rep.Status, body, err)
	}
}

func TestDevServerAndNetwork(t *testing.T) {
	var accepts []string
	dev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accepts = append(accepts, r.Header.Get("Accept"))
		switch r.URL.Path {
		case "/src/main.ts":
			w.Header().Set("Content-Type", "text/javascript")
			io.WriteString(w, "export const q = "+`"`+r.URL.RawQuery+`"`)
		case "/hmr":
			c, err := websocket.Server(w, r, func(p string) bool { return p == "vite-hmr" }, false)
			if err != nil {
				t.Error(err)
				return
			}
			c.WriteMessage(websocket.Text, []byte(r.URL.RequestURI()+" "+r.Header.Get("Sec-WebSocket-Protocol")+" "+r.Header.Get("Origin")))
			c.Close()
			return
		case "/@vite/client", "/":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "<!doctype html><script type=module src=/src/main.ts></script>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer dev.Close()
	a, err := New(Options{DevServer: dev.URL + "/"})
	if err != nil {
		t.Fatal(err)
	}
	if body, rep, err := get(t, a, Origin+"/", page.KindDocument); err != nil || rep.Status != 200 || body != "<!doctype html><script type=module src=/src/main.ts></script>" || rep.URL != Origin+"/" {
		t.Errorf("GET /: %d %q from %s, %v", rep.Status, body, rep.URL, err)
	}
	if body, _, err := get(t, a, Origin+"/src/main.ts?t=1", page.KindModule); err != nil || body != `export const q = "t=1"` {
		t.Errorf("GET /src/main.ts: %q %v", body, err)
	}
	if body, rep, err := get(t, a, Origin+"/route", page.KindDocument); err != nil || rep.Status != 200 || !strings.Contains(body, "main.ts") {
		t.Errorf("GET /route: %d %q %v", rep.Status, body, err)
	}
	if len(accepts) < 2 || !strings.HasPrefix(accepts[0], "text/html") || accepts[1] != "*/*" {
		t.Errorf("Accept headers sent: %q", accepts)
	}
	// Vite's WebSocket for hot module replacement goes to the server.
	s, err := a.socket(context.Background(), &js.SocketRequest{URL: "wss://app.localhost/hmr?token=x", Protocols: []string{"vite-hmr"}})
	if err != nil {
		t.Fatal(err)
	}
	if p, _, _ := s.Opened(); p != "vite-hmr" {
		t.Errorf("protocol %q", p)
	}
	if _, msg, err := s.ReadMessage(); err != nil || string(msg) != "/hmr?token=x vite-hmr "+Origin {
		t.Errorf("message %q, %v", msg, err)
	}
	s.Close()
	if _, err := a.socket(context.Background(), &js.SocketRequest{URL: "wss://example.com/hmr"}); !errors.Is(err, browser.ErrNetwork) {
		t.Errorf("a WebSocket to another origin: %v, want it left to the network", err)
	}
	// Other origins are left to the browser's network.
	if _, err := a.fetch(&browser.Request{URL: dev.URL + "/src/main.ts?x", Kind: page.KindOther}); !errors.Is(err, browser.ErrNetwork) {
		t.Errorf("a request to another origin: %v, want it left to the network", err)
	}
	if _, err := New(Options{DevServer: "localhost:5173"}); err == nil {
		t.Error("a DevServer with no scheme was taken")
	}
}

// TestBridgeOrigin checks that only the app's own documents reach Go,
// through bound methods and the runtime's operations alike.
func TestBridgeOrigin(t *testing.T) {
	a, err := New(Options{Assets: frontend, Bind: []any{&Calc{}}})
	if err != nil {
		t.Fatal(err)
	}
	bs := a.bindings(a.main)
	for _, c := range []struct {
		origin string
		want   string
	}{
		{"https://example.com", "desktop: https://example.com is not the app's, desktop: https://example.com is not the app's"},
		{"https://app.localhost.example.com", "desktop: https://app.localhost.example.com is not the app's, desktop: https://app.localhost.example.com is not the app's"},
		{"null", "desktop: null is not the app's, desktop: null is not the app's"},
	} {
		call := &js.Call{Origin: c.origin}
		_, add := bs["avrid.desktop.Calc.Add"](call)
		_, title := bs[opPrefix+"title"](call)
		if got := fmt.Sprintf("%v, %v", add, title); got != c.want {
			t.Errorf("from %s: %s, want %s", c.origin, got, c.want)
		}
	}
}
