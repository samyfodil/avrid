package browser

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// TestRouteFetchChrome has routes fetch their requests, changed or not,
// and fulfill them with what came back, changed or not, as
// testdata/route/fetch.want has Chrome 143 do through Playwright 1.58:
// zz_loc/routefetch/rf.mjs.
func TestRouteFetchChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/route/fetch.want")
	if err != nil {
		t.Fatal(err)
	}
	page0, err := os.ReadFile("testdata/route/fetch.html")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen, ev []string
	logf := func(to *[]string, s string) {
		mu.Lock()
		defer mu.Unlock()
		*to = append(*to, s)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var hs []string
		for _, k := range []string{"x-added", "cookie"} {
			if v := r.Header.Get(k); v != "" {
				hs = append(hs, k+"="+v)
			}
		}
		line := r.Method + " " + r.RequestURI + " " + strings.Join(hs, ",")
		if len(body) > 0 {
			line += " body=" + string(body)
		}
		logf(&seen, line)
		send := func(status int, ct, b string) {
			if ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			w.WriteHeader(status)
			io.WriteString(w, b)
		}
		cookie := r.Header.Get("Cookie")
		if cookie == "" {
			cookie = "-"
		}
		added := r.Header.Get("X-Added")
		if added == "" {
			added = "-"
		}
		switch r.RequestURI {
		case "/":
			send(200, "text/html", string(page0))
		case "/data":
			w.Header().Set("X-S", "1")
			send(200, "application/json", `{"a":1}`)
		case "/echo":
			send(200, "text/plain", r.Method+" "+string(body)+" "+added+" "+cookie)
		case "/redir":
			w.Header().Set("Location", "/landed")
			send(302, "", "")
		case "/missing":
			send(404, "text/plain", "no such")
		case "/setck":
			w.Header().Set("Set-Cookie", "s=1; Path=/")
			send(200, "text/plain", "set")
		case "/doc":
			send(200, "text/html", "<p>original doc</p>")
		default:
			send(200, "text/plain", "server "+r.RequestURI)
		}
	}))
	defer srv.Close()
	base := "http://localhost:" + srv.URL[strings.LastIndexByte(srv.URL, ':')+1:]
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	c, err := b.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	fetched := func(rt *Route, o ...ContinueOptions) *Response {
		res, err := rt.Fetch(o...)
		if err != nil {
			t.Errorf("fetch %s: %v", rt.Request().URL, err)
			rt.Abort("")
			return nil
		}
		return res
	}
	must(p.Route(ctx, Glob("**/data"), func(rt *Route) {
		res := fetched(rt)
		if res == nil {
			return
		}
		var j map[string]any
		if err := json.Unmarshal(res.Body, &j); err != nil {
			t.Error(err)
		}
		j["b"] = 2
		body, _ := json.Marshal(j)
		logf(&ev, "data "+strconv.Itoa(res.Status)+" "+res.Header.Get("x-s"))
		rt.Fulfill(FulfillOptions{Response: res, Body: body})
	}))
	must(p.Route(ctx, Glob("**/hdr"), func(rt *Route) {
		h := rt.Request().Header.Clone()
		h.Set("x-added", "f")
		if res := fetched(rt, ContinueOptions{URL: base + "/echo", Header: h}); res != nil {
			rt.Fulfill(FulfillOptions{Response: res})
		}
	}))
	must(p.Route(ctx, Glob("**/put"), func(rt *Route) {
		if res := fetched(rt, ContinueOptions{URL: base + "/echo", Method: "PUT", PostData: []byte("z=9")}); res != nil {
			rt.Fulfill(FulfillOptions{Response: res, Status: 203})
		}
	}))
	must(p.Route(ctx, Glob("**/redir"), func(rt *Route) {
		if res := fetched(rt); res != nil {
			logf(&ev, "redir "+strconv.Itoa(res.Status)+" "+strings.TrimPrefix(res.URL, base))
			rt.Fulfill(FulfillOptions{Response: res})
		}
	}))
	must(p.Route(ctx, Glob("**/missing"), func(rt *Route) {
		if res := fetched(rt); res != nil {
			logf(&ev, "missing "+strconv.Itoa(res.Status)+" "+res.StatusText)
			rt.Fulfill(FulfillOptions{Response: res})
		}
	}))
	must(p.Route(ctx, Glob("**/setck"), func(rt *Route) {
		if res := fetched(rt); res != nil {
			rt.Fulfill(FulfillOptions{Response: res})
		}
	}))
	must(p.Route(ctx, Glob("**/doc"), func(rt *Route) {
		if res := fetched(rt); res != nil {
			rt.Fulfill(FulfillOptions{Response: res, Body: []byte(strings.Replace(string(res.Body), "original", "changed", 1))})
		}
	}))
	must(p.Route(ctx, Glob("**/refused"), func(rt *Route) {
		_, err := rt.Fetch(ContinueOptions{URL: "http://127.0.0.1:1/"})
		var ne *NetError
		logf(&ev, "refused "+strconv.FormatBool(errors.As(err, &ne) && ne.Code == "ERR_CONNECTION_REFUSED"))
		rt.Abort("")
	}))
	var out []string
	_, err = p.Goto(ctx, base+"/", GotoOptions{})
	must(err)
	out = append(out, "fetches "+evalString(t, p, "() => go().then(o => JSON.stringify(o, null, 1))", nil))
	out = append(out, "cookie "+evalString(t, p, "() => document.cookie", nil))
	_, err = p.Goto(ctx, base+"/doc", GotoOptions{})
	must(err)
	text, err := p.Locator("p").TextContent(ctx)
	must(err)
	out = append(out, "doc "+text)
	mu.Lock()
	defer mu.Unlock()
	slices.Sort(ev)
	slices.Sort(seen)
	got := append(append(append(append([]string{"--- out"}, out...), "--- events"), ev...), "--- server")
	got = strings.Split(strings.Join(append(got, seen...), "\n"), "\n")
	w := strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	for i := range max(len(got), len(w)) {
		var a, b string
		if i < len(got) {
			a = got[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, a, b)
		}
	}
	if t.Failed() {
		t.Logf("got:\n%s", strings.Join(got, "\n"))
	}
}
