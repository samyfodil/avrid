package browser

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// underRace is set when the tests run under the race detector, which
// slows what they time several times over.
var underRace bool

// workersServer serves the workers page, the scripts it starts workers
// with, good and bad, and takes its result.
func workersServer(t *testing.T, result chan<- string) http.Handler {
	page, err := os.ReadFile("testdata/workers.html")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	serve := func(path, typ, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if typ == "" {
				w.Header()["Content-Type"] = nil
			} else {
				w.Header().Set("Content-Type", typ)
			}
			io.WriteString(w, body)
		})
	}
	const echo = "onmessage = e => postMessage('echo ' + e.data); postMessage('started');"
	serve("/{$}", "text/html; charset=utf-8", string(page))
	serve("/w.js", "text/javascript", echo)
	serve("/plain.js", "text/plain", "postMessage('plain ran');")
	serve("/html.js", "text/html", "postMessage('html ran');")
	serve("/nomime.js", "", "postMessage('nomime ran');")
	serve("/syntax.js", "text/javascript", "postMessage('a';\n")
	serve("/throw.js", "text/javascript", "postMessage('before');\nthrow new Error('boom');\n")
	serve("/mod.js", "text/javascript", "import { n } from './dep.js';\npostMessage('module ' + n);\n")
	serve("/dep.js", "text/javascript", "export const n = 7;\n")
	serve("/modjson.js", "text/javascript", "import d from './d.json' with { type: 'json' };\npostMessage('json ' + d.n);\nimport('./d.json').catch(e => postMessage(e.name + ' ' + e.message.replace(location.origin, 'ORIGIN')));\n")
	serve("/d.json", "application/json", `{"n": 4}`)
	serve("/moddep404.js", "text/javascript", "import './missing.js';\npostMessage('ran');\n")
	serve("/modthrow.js", "text/javascript", "import { n } from './dep.js';\npostMessage('module ' + n);\nthrow new Error('mod');\n")
	serve("/late.js", "text/javascript", "setTimeout(() => {\n\tthrow new Error('late');\n});\n")
	serve("/handled.js", "text/javascript", "self.onerror = (m, f, l) => { postMessage('handled ' + m + ' ' + l); return true; };\nsetTimeout(() => {\n\tthrow new Error('late');\n});\n")
	mux.HandleFunc("/slow-w.js", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/javascript")
		io.WriteString(w, echo)
	})
	mux.HandleFunc("/500.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		w.WriteHeader(500)
		io.WriteString(w, "postMessage('500 ran');")
	})
	mux.HandleFunc("/redirect.js", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/w.js", http.StatusFound)
	})
	mux.HandleFunc("/xredirect.js", func(w http.ResponseWriter, r *http.Request) {
		_, port, _ := net.SplitHostPort(r.Host)
		http.Redirect(w, r, "http://localhost:"+port+"/w.js", http.StatusFound)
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

// TestWorkers checks workers started from good and bad scripts against
// Chrome 143: that constructing one does not wait for its script, the
// errors constructing one throws, the error events of one whose script
// fails to load or to run, and the messages of one that runs.
func TestWorkers(t *testing.T) {
	result := make(chan string, 1)
	srv := httptest.NewServer(workersServer(t, result))
	defer srv.Close()
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	// Under the race detector a worker takes longer to start than the
	// page waits for one to say something.
	if underRace {
		b.visit(srv.URL + "/?still=1500")
	} else {
		b.visit(srv.URL + "/")
	}
	for end := time.Now().Add(120 * time.Second); time.Now().Before(end); {
		select {
		case got := <-result:
			compareLines(t, "workers", got)
			return
		default:
		}
		// The page's clock keeps to the real one, which a slow script's
		// server delay is measured against.
		step(b)
		b.poll()
		b.rt.Advance(0)
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no result")
}

// TestBlobWorkerModuleCORS checks that a module worker started from a blob
// URL imports a module of another origin, statically and with import(),
// from a server that allows only the page's origin, and that it asks with
// the page's origin, the origin of the URL the blob URL holds, and its
// site, as Chrome 143 does.
func TestBlobWorkerModuleCORS(t *testing.T) {
	var s sentHeaders
	var pageOrigin string
	mods := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(r)
		if r.Header.Get("Origin") == pageOrigin {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Content-Type", "text/javascript")
		io.WriteString(w, "export const x = 1;")
	}))
	defer mods.Close()
	result := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/result" {
			b, _ := io.ReadAll(r.Body)
			result <- string(b)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<!doctype html><script>
const mods = "`+mods.URL+`";
function run(src) {
	return new Promise(res => {
		const w = new Worker(URL.createObjectURL(new Blob([src], {type: "application/javascript"})), {type: "module"});
		w.onmessage = e => res(e.data);
		w.onerror = e => res("error " + e.type);
	});
}
(async () => {
	const d = await run("try { await import('" + mods + "/mod.js?d'); postMessage('ok'); } catch (e) { postMessage(e.name + ': ' + e.message); }");
	const s = await run("import '" + mods + "/mod.js?s'; postMessage('ok');");
	fetch("/result", {method: "POST", body: "dynamic: " + d + "\nstatic: " + s});
})();
</script>`)
	}))
	defer srv.Close()
	pageOrigin = srv.URL
	b, err := New(&fakeWindow{w: 640, h: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.visit(srv.URL + "/")
	var got string
	for end := time.Now().Add(60 * time.Second); got == "" && time.Now().Before(end); {
		select {
		case got = <-result:
		default:
			step(b)
			b.poll()
			b.rt.Advance(0)
			time.Sleep(time.Millisecond)
		}
	}
	if want := "dynamic: ok\nstatic: ok"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	for path, dest := range map[string]string{"/mod.js?d": "script", "/mod.js?s": "worker"} {
		h := s.get(path)
		if len(h) != 1 {
			t.Errorf("%s: %d requests", path, len(h))
			continue
		}
		for k, v := range map[string]string{"Origin": pageOrigin, "Sec-Fetch-Site": "same-site", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": dest} {
			if g := h[0].Get(k); g != v {
				t.Errorf("%s: %s is %q, want %q", path, k, g, v)
			}
		}
	}
}
