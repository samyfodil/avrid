package browser

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// moduleGraphServer serves the module graph page and two module graphs,
// under /m/ and /d/, of a main module importing four that each import a
// fifth, answering each module request 150 ms late; it counts each
// graph's requests and the most it had at once, and takes the result.
func moduleGraphServer(t *testing.T, result chan<- string) http.Handler {
	page, err := os.ReadFile("testdata/modulegraph.html")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	requests, open, most := map[string]int{}, map[string]int{}, map[string]int{}
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	module := func(w http.ResponseWriter, r *http.Request) {
		g, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		name = strings.TrimSuffix(name, ".js")
		mu.Lock()
		requests[g]++
		open[g]++
		most[g] = max(most[g], open[g])
		mu.Unlock()
		defer func() {
			mu.Lock()
			open[g]--
			mu.Unlock()
		}()
		select {
		case <-time.After(150 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		var src string
		switch name {
		case "main":
			src = "import './a.js';\nimport './b.js';\nimport './c.js';\nimport './d.js';\n"
		case "e":
		default:
			src = "import './e.js';\n"
		}
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprintf(w, "%sorder.%s.push('%s');\n", src, g, name)
	}
	mux.HandleFunc("/m/", module)
	mux.HandleFunc("/d/", module)
	mux.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
		g := r.URL.Query().Get("p")
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(w, "requests %d, at most %d at once", requests[g], most[g])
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

// TestModuleGraph checks against Chrome 143 that the modules of a module
// script's graph and of import()'s are fetched each once, those a module
// imports all at once as it comes, and run in the graph's order.
func TestModuleGraph(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(moduleGraphServer(t, result))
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
			compareLines(t, "modulegraph", got)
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
