package browser

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// jsonModulesServer serves the JSON modules page and modules of JSON and
// JavaScript under /j/, with JSON, JavaScript and other MIME types, and
// gives at /j/heads how the page asked for each: its destination, mode
// and Accept header.
func jsonModulesServer(t *testing.T, result chan<- string) http.Handler {
	page, err := os.ReadFile("testdata/jsonmodules.html")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][2]string{
		"ok.json":        {"application/json", `{"n": 3, "s": "x"}`},
		"vnd.json":       {"application/vnd.api+json", `{"v": 1}`},
		"text.json":      {"text/json", `{"t": 1}`},
		"plain.json":     {"text/plain", `{"p": 1}`},
		"js.json":        {"text/javascript", `{"j": 1}`},
		"bad.json":       {"application/json", `{bad}`},
		"array.json":     {"application/json; charset=utf-8", `[1, 2]`},
		"mod.js":         {"text/javascript", `export default 'js';`},
		"js-as-plain.js": {"text/plain", `export default 'plain';`},
		"js-as-json.js":  {"application/json", `export default 'json';`},
		"js-none.js":     {"", `export default 'none';`},
		"js-ecma.js":     {"application/ecmascript", `export default 'ecma';`},
		"s.css":          {"text/css", "@import url(other.css);\nb { color: red }\n"},
		"plain.css":      {"text/plain", "i { color: blue }"},
	}
	var mu sync.Mutex
	heads := map[string]bool{}
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("/j/heads", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var lines []string
		for h := range heads {
			lines = append(lines, h)
		}
		slices.Sort(lines)
		io.WriteString(w, strings.Join(lines, "\n"))
	})
	mux.HandleFunc("/j/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/j/")
		mu.Lock()
		heads[fmt.Sprintf("%s dest %s mode %s accept %s", name, r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Mode"), r.Header.Get("Accept"))] = true
		mu.Unlock()
		f, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if f[0] == "" {
			w.Header()["Content-Type"] = nil
		} else {
			w.Header().Set("Content-Type", f[0])
		}
		io.WriteString(w, f[1])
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

// TestJSONModules checks against Chrome 143 JSON modules, imported
// statically and by import(), the MIME types a JSON module and a
// JavaScript module must have, the import attributes taken, and the
// destination, mode and Accept header of their requests.
func TestJSONModules(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(jsonModulesServer(t, result))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); {
		select {
		case got := <-result:
			compareLines(t, "jsonmodules", got)
			return
		default:
		}
		step(b)
		b.poll()
		b.rt.Advance(0)
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no result")
}
