package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/websocket"
)

const routePage = `<!doctype html><link rel=stylesheet href=/a.css><img src=/i.png onerror="log.push('img error')" onload="log.push('img load')">
<script>window.log = [];</script><script src=/s.js></script>
<script>
async function go() {
  const out = [];
  for (const [u, o] of [['/api'], ['/gone'], ['/x', { headers: { 'x-custom': 'c' } }], ['/post', { method: 'POST', body: 'a=1' }], ['/f'], ['/r'], ['/deny'], ['/ctx'], ['/both']]) {
    try {
      const r = await fetch(u, o);
      out.push(u + ' ' + r.status + ' ' + r.statusText + ' ' + JSON.stringify([...r.headers].filter(([k]) => k !== 'date' && k !== 'keep-alive' && k !== 'connection')) + ' ' + (await r.text()));
    } catch (e) { out.push(u + ' ' + e.name + ': ' + e.message); }
  }
  return out;
}
</script>`

// TestRoutingChrome routes a page's requests and its context's, aborting,
// fulfilling, continuing and falling back, watches their events, sends
// extra headers, answers servers and proxies that ask for credentials and
// goes through proxies, as testdata/route/route.want has Chrome 143 do
// the same through Playwright 1.58: zz_loc/route/route.mjs, with the
// "page.goto: " of Playwright's errors cut.
func TestRoutingChrome(t *testing.T) {
	want, err := os.ReadFile("testdata/route/route.want")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen, out, ev []string
	logf := func(to *[]string, format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		*to = append(*to, fmt.Sprintf(format, args...))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The favicon, which route.mjs leaves out too.
		if r.RequestURI == "/favicon.ico" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var hs []string
		for _, k := range []string{"x-custom", "x-added", "x-fb", "x-ctx", "x-page", "authorization"} {
			if v := r.Header.Get(k); v != "" {
				hs = append(hs, k+"="+v)
			}
		}
		line := r.Method + " " + r.RequestURI + " " + strings.Join(hs, ",")
		if len(body) > 0 {
			line += " body=" + string(body)
		}
		logf(&seen, "%s", line)
		send := func(status int, ct, b string) {
			if ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			w.WriteHeader(status)
			io.WriteString(w, b)
		}
		u := r.RequestURI
		switch {
		case u == "/":
			send(200, "text/html", routePage)
		case u == "/r":
			w.Header().Set("Location", "/r2")
			send(302, "", "")
		case strings.HasPrefix(u, "/auth"):
			if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("u:p")) {
				w.Header().Set("WWW-Authenticate", `Basic realm="r"`)
				send(401, "text/html", "<p>denied</p>")
				return
			}
			send(200, "text/html", "<p>in "+u+"</p>")
		case strings.HasSuffix(u, ".js"):
			send(200, "text/javascript", `log.push("script ran")`)
		case strings.HasSuffix(u, ".css"):
			send(200, "text/css", "body{color:red}")
		default:
			send(200, "text/plain", "server "+u)
		}
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	base := "http://localhost:" + port
	path := func(u string) string { return strings.TrimPrefix(u, base) }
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
	str := func(p *Page, src string) string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			t.Fatalf("%s: %s", src, v)
		}
		return s
	}
	text := func(p *Page, sel string) string {
		t.Helper()
		s, err := p.Locator(sel).TextContent(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	gotoErr := func(err error) string {
		var ne *NetError
		if errors.As(err, &ne) {
			return ne.Error()
		}
		return err.Error()
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.OnRequest(func(r *Request) {
		from := ""
		if f := r.RedirectedFrom(); f != nil {
			from = path(f.URL)
		}
		m := r.Method
		if m == "" {
			m = "GET"
		}
		logf(&ev, "request %s %s %s %t %s %s", path(r.URL), r.ResourceType(), m, r.IsNavigation(), from, r.Body)
	}))
	must(p.OnResponse(func(r *Response) { logf(&ev, "response %s %d %s", path(r.URL), r.Status, r.StatusText) }))
	must(p.OnRequestFinished(func(r *Request) { logf(&ev, "finished %s", path(r.URL)) }))
	must(p.OnRequestFailed(func(r *Request, err error) { logf(&ev, "failed %s %s", path(r.URL), err) }))
	fulfill := func(o FulfillOptions) func(*Route) { return func(r *Route) { r.Fulfill(o) } }
	abort := func(code string) func(*Route) { return func(r *Route) { r.Abort(code) } }
	with := func(r *Route, k, v string) ContinueOptions {
		h := r.Request().Header.Clone()
		h.Set(k, v)
		return ContinueOptions{Header: h}
	}
	must(c.Route(ctx, Glob("**/a.css"), abort("")))
	must(p.Route(ctx, Glob("**/api"), fulfill(FulfillOptions{Status: 201, Header: http.Header{"x-a": {"1"}}, ContentType: "application/json", Body: []byte(`{"ok":1}`)})))
	must(p.Route(ctx, Glob("**/gone"), abort("accessdenied")))
	must(p.Route(ctx, Glob("**/x"), func(r *Route) {
		logf(&ev, "route x header %s", r.Request().Header.Get("x-custom"))
		r.Continue(with(r, "x-added", "yes"))
	}))
	must(p.Route(ctx, Glob("**/post"), func(r *Route) {
		logf(&ev, "route post %s %s", r.Request().Method, r.Request().Body)
		r.Continue(ContinueOptions{Method: "PUT", PostData: []byte("b=2")})
	}))
	must(p.Route(ctx, Glob("**/f"), func(r *Route) { r.Continue() }))
	must(p.Route(ctx, Glob("**/f"), func(r *Route) { r.Fallback(with(r, "x-fb", "1")) }))
	must(p.Route(ctx, Glob("**/i.png"), fulfill(FulfillOptions{Status: 404, Body: []byte("nope")})))
	must(c.Route(ctx, Glob("**/ctx"), fulfill(FulfillOptions{Body: []byte("context route")})))
	must(c.Route(ctx, Glob("**/both"), fulfill(FulfillOptions{Body: []byte("context")})))
	must(p.Route(ctx, Glob("**/both"), fulfill(FulfillOptions{Body: []byte("page")})))
	must(p.Route(ctx, URLRegexp(regexp.MustCompile(`/deny$`)), abort("connectionrefused")))
	gotoOK := func(p *Page, u string) *Response {
		t.Helper()
		res, err := p.Goto(ctx, u, GotoOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	gotoOK(p, base+"/")
	logf(&out, "fetches %s", str(p, "() => go().then(o => JSON.stringify(o, null, 1))"))
	logf(&out, "log %s", str(p, "() => JSON.stringify(log.sort())"))
	logf(&out, "css %s", str(p, "() => getComputedStyle(document.body).color"))
	must(p.Unroute(ctx, Glob("**/api")))
	logf(&out, "unrouted %s", str(p, "() => fetch('/api').then(r => r.text())"))
	must(p.Route(ctx, Glob("**/doc"), fulfill(FulfillOptions{Body: []byte("<p>fulfilled doc</p>"), ContentType: "text/html"})))
	res := gotoOK(p, base+"/doc")
	hs := map[string]string{}
	for k, vs := range res.Header {
		hs[strings.ToLower(k)] = strings.Join(vs, ", ")
	}
	hj, _ := json.Marshal(hs)
	u, err := p.URL(ctx)
	must(err)
	logf(&out, "doc %d %s %s %s", res.Status, hj, text(p, "p"), path(u))
	for _, n := range []struct{ name, path, code string }{{"nav", "/nav", ""}, {"nav2", "/nav2", "timedout"}} {
		must(p.Route(ctx, Glob("**"+n.path), abort(n.code)))
		if _, err := p.Goto(ctx, base+n.path, GotoOptions{}); err == nil {
			t.Errorf("going to %s did not fail", n.path)
		} else {
			logf(&out, "%s err %s at %s", n.name, gotoErr(err), n.path)
		}
	}
	must(p.Route(ctx, Glob("**/redir"), fulfill(FulfillOptions{Status: 302, Header: http.Header{"Location": {base + "/landed"}}})))
	must(p.Route(ctx, Glob("**/fetchredir"), fulfill(FulfillOptions{Status: 302, Header: http.Header{"Location": {base + "/landed"}}})))
	gotoOK(p, base+"/")
	logf(&out, "fetch redir %s", strings.Replace(str(p, "() => fetch('/fetchredir').then(async r => r.status + ' ' + r.url + ' ' + r.redirected + ' ' + await r.text(), e => e.message)"), base, "", 1))
	res = gotoOK(p, base+"/redir")
	u, err = p.URL(ctx)
	must(err)
	logf(&out, "redir %d %s %s", res.Status, path(u), text(p, "body"))
	logf(&seen, "--- extra")
	must(c.SetExtraHTTPHeaders(ctx, http.Header{"X-Ctx": {"c"}}))
	must(p.SetExtraHTTPHeaders(ctx, http.Header{"X-Page": {"p"}}))
	must(p.UnrouteAll(ctx))
	must(c.UnrouteAll(ctx))
	gotoOK(p, base+"/")
	str(p, "() => fetch('/extra').then(r => r.text())")
	drain(t, &p.net)
	logf(&ev, "--- extra")
	newPage := func(o ContextOptions) *Page {
		t.Helper()
		c, err := b.NewContext(o)
		must(err)
		p, err := c.NewPage()
		must(err)
		return p
	}
	pa := newPage(ContextOptions{HTTPCredentials: &HTTPCredentials{Username: "u", Password: "p"}})
	logf(&seen, "--- auth")
	res = gotoOK(pa, base+"/auth/one")
	logf(&out, "auth %d %s", res.Status, text(pa, "p"))
	logf(&out, "auth fetch %s", str(pa, "() => fetch('/auth/two').then(r => r.status + ' ' + r.headers.get('content-type'))"))
	logf(&out, "auth other dir %s", str(pa, "() => fetch('/authz').then(r => String(r.status))"))
	pw := newPage(ContextOptions{HTTPCredentials: &HTTPCredentials{Username: "u", Password: "wrong"}})
	logf(&seen, "--- wrong")
	res = gotoOK(pw, base+"/auth/one")
	logf(&out, "auth wrong %d %s", res.Status, text(pw, "p"))
	po := newPage(ContextOptions{HTTPCredentials: &HTTPCredentials{Username: "u", Password: "p", Origin: "http://elsewhere.test"}})
	logf(&seen, "--- origin")
	if _, err := po.Goto(ctx, base+"/auth/one", GotoOptions{}); err != nil {
		logf(&out, "auth origin err %s at /auth/one", gotoErr(err))
	} else {
		t.Error("credentials for another origin were sent")
	}
	px := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.RequestURI, "/favicon.ico") {
			http.NotFound(w, r)
			return
		}
		logf(&seen, "proxy %s %s %s", r.Method, strings.Replace(r.RequestURI, base, "BASE", 1), r.Header.Get("Proxy-Authorization"))
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<p>proxied answer</p>")
	}))
	defer px.Close()
	pxAddr := px.Listener.Addr().String()
	logf(&seen, "--- proxy")
	for _, x := range []struct {
		name  string
		proxy Proxy
	}{{"plain", Proxy{Server: "http://" + pxAddr}}, {"no scheme", Proxy{Server: pxAddr, Username: "pu", Password: "pp"}},
		{"bypass", Proxy{Server: "http://" + pxAddr, Bypass: "localhost"}}, {"bypass dot", Proxy{Server: "http://" + pxAddr, Bypass: ".test, *.example"}}} {
		pg := newPage(ContextOptions{Proxy: &x.proxy})
		for _, u := range []string{base + "/direct", "http://a.test/x", "http://b.example/y"} {
			name := strings.Replace(u, base, "BASE", 1)
			if _, err := pg.Goto(ctx, u, GotoOptions{}); err != nil {
				logf(&out, "proxy %s %s err %s at %s", x.name, name, gotoErr(err), name)
				continue
			}
			logf(&out, "proxy %s %s %s", x.name, name, text(pg, "body"))
		}
		must(pg.c.Close())
	}
	authed := "Basic " + base64.StdEncoding.EncodeToString([]byte("pu:pp"))
	px2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := r.Header.Get("Proxy-Authorization")
		if strings.HasSuffix(r.RequestURI, "/favicon.ico") {
			http.NotFound(w, r)
			return
		}
		logf(&seen, "proxy2 %s %s %s", r.Method, r.RequestURI, a)
		if a != authed {
			w.Header().Set("Proxy-Authenticate", `Basic realm="p"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<p>proxy authed</p>")
	}))
	defer px2.Close()
	logf(&seen, "--- proxy auth")
	for _, x := range []struct {
		name  string
		proxy Proxy
	}{{"creds", Proxy{Server: "http://" + px2.Listener.Addr().String(), Username: "pu", Password: "pp"}}, {"none", Proxy{Server: "http://" + px2.Listener.Addr().String()}}} {
		pg := newPage(ContextOptions{Proxy: &x.proxy})
		for _, u := range []string{"http://a.test/x", "http://a.test/z"} {
			res, err := pg.Goto(ctx, u, GotoOptions{})
			if err != nil {
				logf(&out, "proxy auth %s %s err %s at %s", x.name, u, gotoErr(err), u)
				continue
			}
			logf(&out, "proxy auth %s %s %d %s", x.name, u, res.Status, text(pg, "body"))
		}
		must(pg.c.Close())
	}
	drain(t, &p.net)
	mu.Lock()
	defer mu.Unlock()
	groups := map[string][]string{}
	for _, e := range ev {
		k := strings.Split(e, " ")[1]
		groups[k] = append(groups[k], e)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		out = append(out, groups[k]...)
	}
	out = append(out, "server")
	out = append(out, seen...)
	g, w := strings.Split(strings.Join(out, "\n"), "\n"), strings.Split(strings.ReplaceAll(strings.TrimRight(string(want), "\n"), "PORT", port), "\n")
	concurrent(g)
	concurrent(w)
	for i := range max(len(g), len(w)) {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, a, b)
		}
	}
	if t.Failed() {
		t.Logf("got:\n%s", strings.Join(g, "\n"))
	}
}

// drain waits until w has told its watchers of every event it has.
func drain[E any](t *testing.T, w *watchers[E]) {
	t.Helper()
	for range 500 {
		w.mu.Lock()
		done := !w.busy && len(w.queue) == 0
		w.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the page's network events were not all told")
}

// concurrent sorts each run of lines of the server's log for the
// subresources a page fetches at once, which come in any order.
func concurrent(lines []string) {
	sub := func(l string) bool {
		f := strings.Fields(l)
		return len(f) > 1 && (f[1] == "/a.css" || f[1] == "/s.js" || f[1] == "/i.png") && f[0] == "GET"
	}
	for i := 0; i < len(lines); {
		j := i
		for j < len(lines) && sub(lines[j]) {
			j++
		}
		slices.Sort(lines[i:j])
		i = max(j, i+1)
	}
}

// TestProxyTunnel loads a page through an HTTP proxy, which tunnels its
// WebSocket with a CONNECT that sends the proxy's credentials once it
// asks for them, and has a route answer its EventSource. Chrome under
// Playwright fails the socket instead (zz_loc/route/tunnel.mjs), as
// Playwright answers only the challenges of the requests it intercepts.
func TestProxyTunnel(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			c, err := websocket.Server(w, r, func(string) bool { return false }, false)
			if err != nil {
				return
			}
			defer c.Close()
			for {
				op, b, err := c.ReadMessage()
				if err != nil {
					return
				}
				c.WriteMessage(op, append([]byte("echo "), b...))
			}
		}
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, `<script>
window.got = [];
const ws = new WebSocket('ws://' + location.host + '/ws');
ws.onopen = () => ws.send('hi');
ws.onmessage = e => got.push(e.data);
ws.onerror = () => got.push('ws error');
const es = new EventSource('/events');
es.onmessage = e => { got.push('event ' + e.data); es.close(); };
es.onerror = () => got.push('es error');
</script>`)
	}))
	defer site.Close()
	authed := "Basic " + base64.StdEncoding.EncodeToString([]byte("pu:pp"))
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.Header.Get("Proxy-Authorization"))
		mu.Unlock()
		if r.Method != http.MethodConnect {
			out := r.Clone(r.Context())
			out.RequestURI = ""
			resp, err := http.DefaultTransport.RoundTrip(out)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			defer resp.Body.Close()
			for k, vs := range resp.Header {
				w.Header()[k] = vs
			}
			w.WriteHeader(resp.StatusCode)
			io.Copy(w, resp.Body)
			return
		}
		if r.Header.Get("Proxy-Authorization") != authed {
			w.Header().Set("Proxy-Authenticate", `Basic realm="p"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		dst, err := net.Dial("tcp", r.Host)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			dst.Close()
			return
		}
		io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
		go func() {
			io.Copy(dst, conn)
			dst.Close()
		}()
		io.Copy(conn, dst)
		conn.Close()
	}))
	defer proxy.Close()
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ctx := context.Background()
	c, err := b.NewContext(ContextOptions{Proxy: &Proxy{Server: proxy.URL, Username: "pu", Password: "pp"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	if err := p.OnRequest(func(r *Request) {
		mu.Lock()
		defer mu.Unlock()
		kinds = append(kinds, r.ResourceType()+" "+r.URL[len(site.URL):])
	}); err != nil {
		t.Fatal(err)
	}
	if err := p.Route(ctx, Glob("**/events"), func(r *Route) {
		r.Fulfill(FulfillOptions{ContentType: "text/event-stream", Body: []byte("data: routed\n\n")})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Goto(ctx, site.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.WaitForFunction(ctx, "() => got.length >= 2", nil); err != nil {
		t.Fatal(err)
	}
	v, err := p.Evaluate(ctx, "() => got.sort().join(', ')", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"echo hi, event routed"`; string(v) != want {
		t.Errorf("the page got %s, want %s", v, want)
	}
	drain(t, &p.net)
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"GET ", "CONNECT ", "CONNECT " + authed}; !slices.Equal(seen, want) {
		t.Errorf("the proxy saw %q, want %q", seen, want)
	}
	slices.Sort(kinds)
	if want := []string{"document /", "eventsource /events"}; !slices.Equal(kinds, want) {
		t.Errorf("the requests were %q, want %q", kinds, want)
	}
}

// TestBypass checks which URLs Chrome's proxy bypass rules keep from the
// proxy.
func TestBypass(t *testing.T) {
	for _, c := range []struct {
		rules, url string
		want       bool
	}{
		{"localhost", "http://localhost:8080/", true},
		{"localhost", "http://127.0.0.1/", false},
		{".test, *.example", "http://a.test/x", true},
		{".test", "http://test/", false},
		{".test, *.example", "http://b.example/y", true},
		{"*.example", "http://example/", false},
		{"<local>", "http://intranet/", true},
		{"<local>", "http://a.b/", false},
		{"10.0.0.0/8", "http://10.1.2.3/", true},
		{"10.0.0.0/8", "http://11.1.2.3/", false},
		{"example.com:8080", "http://example.com:8080/", true},
		{"example.com:8080", "http://example.com/", false},
		{"https://secure.test", "http://secure.test/", false},
		{"https://secure.test", "https://secure.test/", true},
		{"[::1]", "http://[::1]:3000/", true},
		{"", "http://a.test/", false},
	} {
		u, err := url.Parse(c.url)
		if err != nil {
			t.Fatal(err)
		}
		if got := bypassed(c.rules, u); got != c.want {
			t.Errorf("bypassed(%q, %s) = %t, want %t", c.rules, c.url, got, c.want)
		}
	}
}
