package desktop

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/page"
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
		{"/", page.KindDocument, 200, "text/html; charset=utf-8", "<!DOCTYPE html>" + runtimeTag + "\n<title>app</title><script src=main.js></script>"},
		{"/index.html", page.KindDocument, 200, "text/html; charset=utf-8", "<!DOCTYPE html>" + runtimeTag + "\n<title>app</title>"},
		{"/main.js", page.KindScript, 200, "text/javascript; charset=utf-8", "console.log(1)"},
		{"/lib/mod.mjs", page.KindModule, 200, "text/javascript; charset=utf-8", "export {}"},
		{"/style.css?v=2", page.KindStyle, 200, "text/css; charset=utf-8", "body{}"},
		{"/data.json", page.KindOther, 200, "application/json", "{}"},
		{"/app.wasm", page.KindOther, 200, "application/wasm", "\x00asm"},
		{"/logo.svg", page.KindImage, 200, "image/svg+xml", "<svg/>"},
		{"/font.woff2", page.KindFont, 200, "font/woff2", "wOF2"},
		{"/blob", page.KindImage, 200, "image/png", "\x89PNG"},
		{"/docs/", page.KindDocument, 200, "text/html; charset=utf-8", runtimeTag + "<p>docs"},
		{"/bom.html", page.KindDocument, 200, "text/html; charset=utf-8", "\xef\xbb\xbf  <!doctype html>" + runtimeTag + "<p>x"},
		{"/comment.html", page.KindDocument, 200, "text/html; charset=utf-8", "<!-- a -->\n<!-- b --><!DocType html>" + runtimeTag + "<p>x"},
		{"/nodoctype.html", page.KindDocument, 200, "text/html; charset=utf-8", runtimeTag + "<!-- a --><p>x"},
		// A route of the app's own is its index.html; a missing file
		// is not.
		{"/settings/profile", page.KindDocument, 200, "text/html; charset=utf-8", "<!DOCTYPE html>" + runtimeTag},
		{"/missing.js", page.KindOther, 404, "text/plain; charset=utf-8", "Not Found"},
		{"/../../etc/passwd", page.KindOther, 404, "", ""},
		{"/__desktop/runtime.js", page.KindScript, 200, "text/javascript; charset=utf-8", "(() => {\n'use strict';\nconst bindings = {};"},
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
	if body, rep, err := get(t, a, Origin+"/", page.KindDocument); err != nil || rep.Status != 200 || body != "<!doctype html>"+runtimeTag+"<script type=module src=/src/main.ts></script>" || rep.URL != Origin+"/" {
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
	// Other origins are the network's.
	if body, rep, err := get(t, a, dev.URL+"/src/main.ts?x", page.KindOther); err != nil || rep.Status != 200 || body != `export const q = "x"` || rep.URL != dev.URL+"/src/main.ts?x" {
		t.Errorf("GET %s/src/main.ts: %d %q %v", dev.URL, rep.Status, body, err)
	}
	if _, err := a.fetch(&browser.Request{URL: dev.URL + "/nothing", Kind: page.KindImage}); err == nil {
		t.Error("an image the network has not loaded")
	}
	if _, err := New(Options{DevServer: "localhost:5173"}); err == nil {
		t.Error("a DevServer with no scheme was taken")
	}
}

// TestBridgeOrigin checks that only the app's own pages reach Go.
func TestBridgeOrigin(t *testing.T) {
	a, err := New(Options{Assets: frontend, Bind: []any{&Calc{}}})
	if err != nil {
		t.Fatal(err)
	}
	call := []byte(`{"method":"desktop.Calc.Add","args":[1,2]}`)
	for _, c := range []struct {
		from, method string
		status       int
		body         string
	}{
		{Origin + "/", "POST", 200, `{"result":3}`},
		{Origin + "/deep/page?q", "POST", 200, `{"result":3}`},
		{"https://example.com/", "POST", 403, "Forbidden"},
		{"https://app.localhost.example.com/", "POST", 403, "Forbidden"},
		{"", "POST", 403, "Forbidden"},
		{Origin + "/", "GET", 405, "Method Not Allowed"},
	} {
		var rep browser.Reply
		b, err := a.fetch(&browser.Request{URL: Origin + "/__desktop/call", Method: c.method, Body: call, Referrer: c.from, Reply: &rep})
		if err != nil || rep.Status != c.status || string(b) != c.body {
			t.Errorf("%s from %q: %d %q %v, want %d %q", c.method, c.from, rep.Status, b, err, c.status, c.body)
		}
	}
}
