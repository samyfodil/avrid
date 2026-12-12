package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCookiesChrome adds cookies to a context, has a page set more by
// header and by script and localStorage, and checks the cookies the
// context lists, those for a URL, its storage state, what clearing some
// leaves, a context started from that state, and the cookies refused,
// against what Chrome 143 gives through Playwright 1.58.
func TestCookiesChrome(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/set" {
			for _, c := range []string{"e=5; HttpOnly; Path=/", "f=6; Max-Age=3600; SameSite=Strict", "g=7; Secure; SameSite=None"} {
				w.Header().Add("Set-Cookie", c)
			}
		}
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<p>" + r.Header.Get("Cookie") + "</p>"))
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	base := "http://localhost:" + port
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
	if err := c.AddCookies(ctx, []Cookie{
		{Name: "a", Value: "1", Domain: "localhost", Path: "/"},
		{Name: "b", Value: "2", URL: base + "/x/y"},
		{Name: "c", Value: "3", Domain: ".localhost", Path: "/", Expires: 2000000000.5, HTTPOnly: true, SameSite: "Strict"},
		{Name: "h", Value: "8", Domain: "other.test", Path: "/deep/path", Secure: true, SameSite: "None"},
	}); err != nil {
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
	now := time.Now()
	marshal := func(v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return regexp.MustCompile(`"expires":[0-9.]+`).ReplaceAllStringFunc(string(b), func(s string) string {
			v, _ := strconv.ParseFloat(strings.TrimPrefix(s, `"expires":`), 64)
			for _, d := range []struct {
				name string
				at   time.Duration
			}{{"+400d", 400 * 24 * time.Hour}, {"+1h", time.Hour}} {
				if math.Abs(v-float64(now.Add(d.at).Unix())) < 120 {
					return `"expires":"` + d.name + `"`
				}
			}
			return s
		})
	}
	check := func(name, got, want string) {
		t.Helper()
		if want = strings.ReplaceAll(want, "PORT", port); got != want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want)
		}
	}
	if _, err := p.Goto(ctx, base+"/set", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	str(p, "() => { document.cookie = 'd=4; path=/x'; localStorage.setItem('k2', 'v2'); localStorage.setItem('k1', 'v1'); return ''; }")
	if _, err := p.Goto(ctx, base+"/x/z", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	check("sent", str(p, "() => document.querySelector('p').textContent"), "b=2; d=4; a=1; c=3; e=5; f=6; g=7")
	local := `{"name":"b","value":"2","domain":"localhost","path":"/x/","expires":-1,"httpOnly":false,"secure":false,"sameSite":"Lax"},` +
		`{"name":"d","value":"4","domain":"localhost","path":"/x","expires":-1,"httpOnly":false,"secure":false,"sameSite":"Lax"},` +
		`{"name":"a","value":"1","domain":"localhost","path":"/","expires":-1,"httpOnly":false,"secure":false,"sameSite":"Lax"},` +
		`{"name":"c","value":"3","domain":"localhost","path":"/","expires":"+400d","httpOnly":true,"secure":false,"sameSite":"Strict"},` +
		`{"name":"e","value":"5","domain":"localhost","path":"/","expires":-1,"httpOnly":true,"secure":false,"sameSite":"Lax"},` +
		`{"name":"f","value":"6","domain":"localhost","path":"/","expires":"+1h","httpOnly":false,"secure":false,"sameSite":"Strict"},` +
		`{"name":"g","value":"7","domain":"localhost","path":"/","expires":-1,"httpOnly":false,"secure":true,"sameSite":"None"}`
	all, err := c.Cookies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	check("all", marshal(all), `[{"name":"h","value":"8","domain":"other.test","path":"/deep/path","expires":-1,"httpOnly":false,"secure":true,"sameSite":"None"},`+local+`]`)
	some, err := c.Cookies(ctx, base+"/x/")
	if err != nil {
		t.Fatal(err)
	}
	check("for", marshal(some), `[`+local+`]`)
	st, err := c.StorageState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	check("state", marshal(st.Origins), `[{"origin":"http://localhost:PORT","localStorage":[{"name":"k2","value":"v2"},{"name":"k1","value":"v1"}]}]`)
	names := func(withDomain bool) string {
		t.Helper()
		cs, err := c.Cookies(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ns []string
		for _, k := range cs {
			if withDomain {
				ns = append(ns, k.Name+"@"+k.Domain)
			} else {
				ns = append(ns, k.Name)
			}
		}
		return strings.Join(ns, " ")
	}
	if err := c.ClearCookies(ctx, ClearCookiesOptions{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	check("cleared a", names(false), "h b d c e f g")
	if err := c.ClearCookies(ctx, ClearCookiesOptions{Domain: "localhost"}); err != nil {
		t.Fatal(err)
	}
	check("cleared domain", names(true), "h@other.test")
	c2, err := b.NewContext(ContextOptions{StorageState: st})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := c2.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Goto(ctx, base+"/x/z", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	check("restored", str(p2, "() => document.querySelector('p').textContent + ' ' + JSON.stringify(localStorage)"),
		`b=2; d=4; a=1; c=3; e=5; f=6; g=7 {"k2":"v2","k1":"v1"}`)
	for _, k := range []Cookie{{Name: "bad", Value: "1"}, {Name: "bad", Value: "1", URL: "about:blank"}} {
		if err := c.AddCookies(ctx, []Cookie{k}); err == nil {
			t.Errorf("adding %+v did not fail", k)
		}
	}
	if err := c.AddCookies(ctx, []Cookie{{Name: "bad", Value: "1", Domain: "x.test", Path: "/", SameSite: "None"}}); err != nil {
		t.Errorf("adding a cookie Chrome does not keep failed: %v", err)
	}
	check("none insecure", names(false), "h")
}

// TestIndexedDBStateChrome fills IndexedDB databases in two origins, with
// keys and values of many kinds, indexes, generated keys and key paths,
// and localStorage in a third, and checks the storage state without
// IndexedDB and with it, and what the databases of a context started from
// that state hold, and of one started from the file Playwright 1.58 wrote
// from Chrome 143, against what Chrome gives.
func TestIndexedDBStateChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/idbstate/page.html")
	if err != nil {
		t.Fatal(err)
	}
	wantB, err := os.ReadFile("testdata/idbstate/idbstate.want")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile("testdata/idbstate/state.json")
	if err != nil {
		t.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write(src)
	})
	s1, s2 := httptest.NewServer(h), httptest.NewServer(h)
	defer s1.Close()
	defer s2.Close()
	_, port, _ := net.SplitHostPort(s1.Listener.Addr().String())
	_, port2, _ := net.SplitHostPort(s2.Listener.Addr().String())
	a, b, l := "http://127.0.0.1:"+port, "http://127.0.0.1:"+port2, "http://localhost:"+port
	named := strings.NewReplacer(a, "http://127.0.0.1:PORT", b, "http://127.0.0.1:PORT2", l, "http://localhost:PORT")
	unnamed := strings.NewReplacer("http://127.0.0.1:PORT2", b, "http://127.0.0.1:PORT", a, "http://localhost:PORT", l)
	marshal := func(v any) []byte {
		t.Helper()
		var buf bytes.Buffer
		e := json.NewEncoder(&buf)
		e.SetEscapeHTML(false)
		if err := e.Encode(v); err != nil {
			t.Fatal(err)
		}
		return bytes.TrimSpace(buf.Bytes())
	}
	// norm is the JSON of a state with its origins in order, as Playwright
	// lists them in the order they were visited.
	norm := func(st []byte) string {
		t.Helper()
		var v struct {
			Cookies json.RawMessage   `json:"cookies"`
			Origins []json.RawMessage `json:"origins"`
		}
		if err := json.Unmarshal([]byte(named.Replace(string(st))), &v); err != nil {
			t.Fatal(err)
		}
		slices.SortFunc(v.Origins, func(x, y json.RawMessage) int { return bytes.Compare(x, y) })
		return string(marshal(v))
	}

	br, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	ctx := context.Background()
	str := func(p *Page, src string) string {
		t.Helper()
		v, err := p.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			t.Fatalf("%s: %s", src, v)
		}
		return s
	}
	goTo := func(p *Page, u string) {
		t.Helper()
		if _, err := p.Goto(ctx, u+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	// read is what a page of a context started from st reads back, as the
	// recording has it.
	read := func(st *StorageState) []string {
		t.Helper()
		c, err := br.NewContext(ContextOptions{StorageState: st})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		p, err := c.NewPage()
		if err != nil {
			t.Fatal(err)
		}
		goTo(p, l)
		lines := []string{"restored\n" + str(p, "() => readAll()"), "more\n" + str(p, "() => writeMore()")}
		goTo(p, a)
		lines = append(lines, "restored other\n"+str(p, "() => readAll()"))
		goTo(p, b)
		return append(lines, "restored local "+str(p, "async () => JSON.stringify(localStorage) + ' ' + JSON.stringify(await indexedDB.databases())"))
	}

	c, err := br.NewContext(ContextOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	goTo(p, a)
	lines = append(lines, "fill other "+str(p, "() => fillOther()"))
	goTo(p, b)
	str(p, "() => { localStorage.setItem('only', 'local'); return ''; }")
	goTo(p, l)
	str(p, "() => { localStorage.setItem('k', 'v'); return ''; }")
	lines = append(lines, "fill app "+str(p, "() => fillApp()"), "before\n"+str(p, "() => readAll()"))
	without, err := c.StorageState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	lines = append(lines, "without "+named.Replace(string(marshal(without))))
	st, err := c.StorageState(ctx, StorageStateOptions{IndexedDB: true})
	if err != nil {
		t.Fatal(err)
	}
	lines = append(lines, read(st)...)
	want := strings.Split(strings.TrimSuffix(string(wantB), "\n"), "\n")
	same := func(name string, got, want []string) {
		t.Helper()
		for i := range max(len(got), len(want)) {
			var g, w string
			if i < len(got) {
				g = got[i]
			}
			if i < len(want) {
				w = want[i]
			}
			if g != w {
				t.Errorf("%s, line %d:\n got %q\nwant %q", name, i+1, g, w)
			}
		}
	}
	same("avrid's state", strings.Split(strings.Join(lines, "\n"), "\n"), want)
	if got, want := norm(marshal(st)), norm(file); got != want {
		t.Errorf("state with IndexedDB:\n got %s\nwant %s", got, want)
	}

	// The file Playwright wrote loads as it is, and a context started
	// from it has what Chrome's had.
	var loaded StorageState
	if err := json.Unmarshal([]byte(unnamed.Replace(string(file))), &loaded); err != nil {
		t.Fatal(err)
	}
	if got, want := norm(marshal(&loaded)), norm(file); got != want {
		t.Errorf("Playwright's file saved again:\n got %s\nwant %s", got, want)
	}
	same("Playwright's state", strings.Split(strings.Join(read(&loaded), "\n"), "\n"), want[slices.Index(want, "restored"):])
}
