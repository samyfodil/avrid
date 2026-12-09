package cookies

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

// script is how a top-level document's scripts reach its cookies.
func script(u *url.URL) Access {
	return Access{Context: ContextStrict, Partition: Partition{Top: Site(u)}, Script: true}
}

// describe gives c as the Chrome probes print a cookieStore item: name,
// value, path, domain, secure, SameSite and days to expiry, rounded.
func describe(c Cookie, now time.Time) string {
	domain := "null"
	if !c.HostOnly() {
		domain = c.Domain[1:]
	}
	site := map[SameSite]string{SameSiteUnspecified: "lax", SameSiteNone: "none", SameSiteLax: "lax", SameSiteStrict: "strict"}[c.SameSite]
	days := "null"
	if !c.Expires.IsZero() {
		days = fmt.Sprint(int((c.Expires.Sub(now) + 12*time.Hour) / (24 * time.Hour)))
	}
	p := ""
	if c.Partition != (Partition{}) {
		p = " partitioned"
	}
	return fmt.Sprintf("%s=%s %s %s %v %s %s%s", c.Name, c.Value, c.Path, domain, c.Secure, site, days, p)
}

// TestDocumentCookie checks what assigning document.cookie at
// http://127.0.0.1:48777/zz_dc.html keeps, against Chrome 143.
func TestDocumentCookie(t *testing.T) {
	u := mustURL("http://127.0.0.1:48777/zz_dc.html")
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	exp := func(d time.Duration) string { return now.Add(d).Format(http1123) }
	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		{"plain", []string{"a=1"}, "a=1 / null false lax null"},
		{"two in one", []string{"a=1; b=2"}, "a=1 / null false lax null"},
		{"no eq", []string{"novalue"}, "=novalue / null false lax null"},
		{"eq first", []string{"=v"}, "=v / null false lax null"},
		{"empty", []string{""}, ""},
		{"eq only", []string{"="}, ""},
		{"spaces", []string{"  a  =  b c  "}, "a=b c / null false lax null"},
		{"quoted", []string{`q="x y"`}, `q="x y" / null false lax null`},
		{"nonascii", []string{"u=é"}, "u=é / null false lax null"},
		{"tab", []string{"tb=a\tb"}, ""},
		{"ctl", []string{"c=1\x01"}, ""},
		{"del", []string{"d=\x7f"}, ""},
		{"nul", []string{"n=a\x00b"}, ""},
		{"nl", []string{"n=a\nb"}, ""},
		{"cr", []string{"n=a\rb"}, ""},
		{"samesite none insecure", []string{"x=1; SameSite=None"}, ""},
		{"samesite none secure", []string{"x=1; SameSite=None; Secure"}, "x=1 / null true none null"},
		{"samesite bogus", []string{"x=1; SameSite=bogus"}, "x=1 / null false lax null"},
		{"samesite lax", []string{"x=1; samesite=LAX"}, "x=1 / null false lax null"},
		{"samesite strict", []string{"x=1; SameSite=Strict"}, "x=1 / null false strict null"},
		{"secure", []string{"s=1; Secure"}, "s=1 / null true lax null"},
		{"host ok", []string{"__Host-a=1; Secure; Path=/"}, "__Host-a=1 / null true lax null"},
		{"host nosecure", []string{"__Host-a=1; Path=/"}, ""},
		{"host nopath", []string{"__Host-a=1; Secure"}, ""},
		{"host lower nosecure", []string{"__host-b=1; Path=/"}, ""},
		{"host domain", []string{"__Host-a=1; Secure; Path=/; Domain=127.0.0.1"}, "__Host-a=1 / null true lax null"},
		{"secure prefix", []string{"__Secure-c=1"}, ""},
		{"secure prefix ok", []string{"__Secure-c=1; Secure"}, "__Secure-c=1 / null true lax null"},
		{"secure lower", []string{"__secure-c=1"}, ""},
		{"hidden prefix", []string{"=__Secure-c; Secure"}, ""},
		{"expired", []string{"e=1; expires=Thu, 01 Jan 1970 00:00:00 GMT"}, ""},
		{"maxage0", []string{"e=1; max-age=0"}, ""},
		{"maxage neg", []string{"e=1; max-age=-5"}, ""},
		{"maxage junk", []string{"e=1; max-age=abc"}, "e=1 / null false lax null"},
		{"maxage plus", []string{"e=1; max-age=+100"}, "e=1 / null false lax 0"},
		{"expires junk", []string{"e=1; expires=garbage"}, "e=1 / null false lax null"},
		{"maxage beats expires", []string{"e=1; max-age=86400; expires=Thu, 01 Jan 1970 00:00:00 GMT"}, "e=1 / null false lax 1"},
		{"expires day", []string{"e=1; expires=" + exp(3*24*time.Hour)}, "e=1 / null false lax 3"},
		{"expires odd format", []string{"e=1; expires=Wed, 09-Jun-2077 10:18:14 GMT"}, "e=1 / null false lax 400"},
		{"expires two-digit year", []string{"e=1; expires=Wed, 09-Jun-77 10:18:14 GMT"}, ""},
		{"expires 69", []string{"e=1; expires=09 Jun 69 10:18:14"}, "e=1 / null false lax 400"},
		{"expires feb 30", []string{"e=1; expires=30 Feb 2027 10:18:14"}, "e=1 / null false lax null"},
		{"cap 400", []string{"e=1; max-age=99999999999"}, "e=1 / null false lax 400"},
		{"cap overflow", []string{"e=1; max-age=99999999999999999999999"}, "e=1 / null false lax 400"},
		{"path", []string{"p=1; path=/ck"}, ""},
		{"path rel", []string{"p=1; path=ck"}, "p=1 / null false lax null"},
		{"path long", []string{"p=1; path=/" + strings.Repeat("x", 1030)}, "p=1 / null false lax null"},
		{"path empty", []string{"p=1; path="}, "p=1 / null false lax null"},
		{"domain ip", []string{"dm=1; domain=127.0.0.1"}, "dm=1 / null false lax null"},
		{"domain other", []string{"dm=1; domain=example.com"}, ""},
		{"domain dot ip", []string{"dm=1; domain=.127.0.0.1"}, "dm=1 / null false lax null"},
		{"size ok", []string{"big=" + strings.Repeat("x", 4093)}, "big=" + strings.Repeat("x", 4093) + " / null false lax null"},
		{"size over", []string{"big=" + strings.Repeat("x", 4094)}, ""},
		{"attr junk", []string{"a=1; foo; bar=baz; ;; secure=no"}, "a=1 / null true lax null"},
		{"overwrite order", []string{"a=1", "b=2", "a=3"}, "b=2 / null false lax null, a=3 / null false lax null"},
		{"same value keeps place", []string{"a=1", "b=2", "a=1"}, "a=1 / null false lax null, b=2 / null false lax null"},
		{"path order", []string{"a=1", "a=2; path=/ck", "b=3; path=/"}, "a=1 / null false lax null, b=3 / null false lax null"},
		{"httponly", []string{"h=1; HttpOnly"}, ""},
		{"partitioned", []string{"pt=1; Partitioned; Secure"}, "pt=1 / null true lax null partitioned"},
		{"partitioned nosecure", []string{"pt=1; Partitioned"}, ""},
	}
	for _, tc := range cases {
		j := New()
		clock := now
		j.Now = func() time.Time { return clock }
		for _, l := range tc.lines {
			j.SetLine(u, l, script(u), time.Time{})
			clock = clock.Add(time.Millisecond)
		}
		var got []string
		for _, c := range j.Cookies(u, script(u)) {
			got = append(got, describe(c, now))
		}
		if g := strings.Join(got, ", "); g != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, g, tc.want)
		}
	}
}

const http1123 = "Mon, 02 Jan 2006 15:04:05 GMT"

// TestDefaultPath checks the paths cookies set at
// /ck/deep/zz_dc2.html get, and their order, against Chrome 143.
func TestDefaultPath(t *testing.T) {
	u := mustURL("http://127.0.0.1:48777/ck/deep/zz_dc2.html")
	j := New()
	for _, l := range []string{"dp=1", "dp2=1; path=/ck/deep/zz_dc2.html", "dp3=1; path=/ck/", "dp4=1; path=/c"} {
		j.SetLine(u, l, script(u), time.Time{})
	}
	var got []string
	for _, c := range j.Cookies(u, script(u)) {
		got = append(got, c.Name+" "+c.Path)
	}
	if g := strings.Join(got, ", "); g != "dp2 /ck/deep/zz_dc2.html, dp /ck/deep, dp3 /ck/" {
		t.Errorf("got %q", g)
	}
}

// TestEviction checks which of a domain's cookies Chrome 143 evicts once
// it has more than 180.
func TestEviction(t *testing.T) {
	u := mustURL("http://127.0.0.1:48777/zz_gc.html")
	a := script(u)
	clock := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	run := func(lines []string) string {
		j := New()
		j.Now = func() time.Time { clock = clock.Add(time.Millisecond); return clock }
		for _, l := range lines {
			j.SetLine(u, l, a, time.Time{})
		}
		cs := j.Cookies(u, a)
		highs := 0
		for _, c := range cs {
			if c.Priority == PriorityHigh {
				highs++
			}
		}
		return fmt.Sprintf("%d %s..%s high %d", len(cs), cs[0].Name, cs[len(cs)-1].Name, highs)
	}
	n := func(prefix string, from, to int, attrs string) []string {
		var out []string
		for i := from; i < to; i++ {
			out = append(out, fmt.Sprintf("%s%d=1%s", prefix, i, attrs))
		}
		return out
	}
	cat := func(ls ...[]string) []string {
		var out []string
		for _, l := range ls {
			out = append(out, l...)
		}
		return out
	}
	for _, tc := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"180", n("a", 0, 180, ""), "180 a0..a179 high 0"},
		{"181", n("a", 0, 181, ""), "150 a31..a180 high 0"},
		{"200", n("b", 0, 200, ""), "169 b31..b199 high 0"},
		{"secure", cat([]string{"s0=1; Secure"}, n("c", 0, 180, "")), "150 s0..c179 high 0"},
		{"high", cat(n("h", 0, 40, "; priority=high"), n("d", 0, 141, "")), "150 h0..d140 high 40"},
		{"hidden", cat(n("f", 0, 175, ""), []string{"g=1; path=/zz"}, n("f", 175, 181, "")), "150 f31..f180 high 0"},
	} {
		if got := run(tc.lines); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestEvictAll checks that once the jar has more than 3300 cookies it
// evicts, as Chrome does, the least recently used of those not used for
// 30 days, down to 3000, and none used more recently.
func TestEvictAll(t *testing.T) {
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	j := New()
	j.Now = func() time.Time { clock = clock.Add(time.Millisecond); return clock }
	add := func(n int, at string) {
		for i := range n {
			u := mustURL(fmt.Sprintf("https://%s%d.example/", at, i))
			if err := j.SetLine(u, "c=1; max-age=99999999", Access{Context: ContextStrict}, time.Time{}); err != nil {
				t.Fatal(err)
			}
		}
	}
	count := func(at string) int {
		n := 0
		for _, m := range j.parts {
			for k, l := range m {
				if strings.HasPrefix(k, at) {
					n += len(l)
				}
			}
		}
		return n
	}
	add(3000, "old")
	clock = clock.Add(31 * 24 * time.Hour)
	add(300, "new")
	if count("old") != 3000 {
		t.Fatalf("evicted at 3300: %d old left", count("old"))
	}
	add(1, "last")
	if o, n := count("old"), count("new"); o != 2699 || n != 300 {
		t.Errorf("at 3301: %d old, %d new left", o, n)
	}
	if got := Line(j.Cookies(mustURL("https://old0.example/"), Access{Context: ContextStrict})); got != "" {
		t.Errorf("least recently used kept: %q", got)
	}
}

// TestSameSite checks which cookies requests in each context send, and
// which responses keep, as Chrome 143 does for a page on one site
// fetching from another.
func TestSameSite(t *testing.T) {
	b := mustURL("http://localhost:48781/echo")
	j := New()
	top := Access{Context: ContextStrict, Partition: Partition{Top: "http://localhost"}}
	for _, l := range []string{"bn=1; SameSite=None; Secure", "bl=1; SameSite=Lax", "bs=1; SameSite=Strict", "bu=1", "bh=1; HttpOnly; SameSite=None; Secure"} {
		if err := j.SetLine(b, l, top, time.Time{}); err != nil {
			t.Fatalf("%s: %v", l, err)
		}
	}
	cross := Access{Context: ContextCrossSite, Partition: Partition{Top: "http://127.0.0.1", CrossSite: true}}
	for _, tc := range []struct {
		name string
		a    Access
		want string
	}{
		{"same-site", top, "bn=1; bl=1; bs=1; bu=1; bh=1"},
		{"same-site script", Access{Context: ContextStrict, Script: true}, "bn=1; bl=1; bs=1; bu=1"},
		{"cross-site", cross, "bn=1; bh=1"},
		{"cross-site script", Access{Context: ContextCrossSite, Script: true}, "bn=1"},
		{"top-level navigation", Access{Context: ContextLax}, "bn=1; bl=1; bu=1; bh=1"},
		{"top-level POST", Access{Context: ContextLaxUnsafe}, "bn=1; bu=1; bh=1"},
	} {
		if got := Line(j.Cookies(b, tc.a)); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	for _, l := range []string{"sn=1; SameSite=None; Secure", "sl=1; SameSite=Lax", "su=1", "sp=1; SameSite=None; Secure; Partitioned"} {
		j.SetLine(b, l, cross, time.Time{})
	}
	if got := Line(j.Cookies(b, cross)); got != "bn=1; bh=1; sn=1; sp=1" {
		t.Errorf("cross-site after responses: %q", got)
	}
	if got := Line(j.Cookies(b, top)); got != "bn=1; bl=1; bs=1; bu=1; bh=1; sn=1" {
		t.Errorf("same-site after cross-site responses: %q", got)
	}
}

// TestOverwrite checks that a script can neither replace an HttpOnly
// cookie nor, from an insecure URL, a Secure one, and that a change is
// told of only when a cookie changes.
func TestOverwrite(t *testing.T) {
	j := New()
	s := mustURL("https://www.example.com/")
	in := mustURL("http://www.example.com/")
	var told []string
	j.Watch(func(c Change) { told = append(told, fmt.Sprintf("%s=%s %v", c.Cookie.Name, c.Cookie.Value, c.Deleted)) })
	http := Access{Context: ContextStrict}
	j.SetLine(s, "sid=1; HttpOnly; Domain=example.com", http, time.Time{})
	j.SetLine(s, "tok=1; Secure", http, time.Time{})
	if err := j.SetLine(s, "sid=2; Domain=example.com", Access{Context: ContextStrict, Script: true}, time.Time{}); err != ErrRefused {
		t.Errorf("script replacing an HttpOnly cookie: %v", err)
	}
	if err := j.SetLine(in, "tok=2", http, time.Time{}); err != ErrRefused {
		t.Errorf("insecure URL replacing a Secure cookie: %v", err)
	}
	if err := j.SetLine(s, "tok=1; Secure", http, time.Time{}); err != nil {
		t.Error(err)
	}
	j.SetLine(s, "tok=; Secure; max-age=0", http, time.Time{})
	if got := strings.Join(told, ", "); got != "sid=1 false, tok=1 false, tok=1 true" {
		t.Errorf("told %q", got)
	}
	if got := Line(j.Cookies(mustURL("https://mail.example.com/"), http)); got != "sid=1" {
		t.Errorf("mail gets %q", got)
	}
}

// TestDomains checks the Domain attributes a host may set, as Chrome's
// registrable domains have them, *.localhost hosts' included.
func TestDomains(t *testing.T) {
	for _, tc := range []struct {
		url, domain, want string
	}{
		{"https://www.example.com/", "example.com", ".example.com"},
		{"https://www.example.com/", ".EXAMPLE.com", ".example.com"},
		{"https://www.example.com/", "www.example.com", ".www.example.com"},
		{"https://www.example.com/", "com", ""},
		{"https://www.example.com/", "other.com", ""},
		{"https://www.example.com/", "ample.com", ""},
		{"https://example.com/", "www.example.com", ""},
		{"https://foo.github.io/", "github.io", ""},
		{"http://x.a.localhost/", "a.localhost", ".a.localhost"},
		{"http://localhost/", "localhost", "localhost"},
		{"http://127.0.0.1/", "127.0.0.1", "127.0.0.1"},
		{"http://[::1]/", "::1", "::1"},
	} {
		got, ok := domainFor(mustURL(tc.url), tc.domain)
		if !ok {
			got = ""
		}
		if got != tc.want {
			t.Errorf("%s with Domain=%s: %q, want %q", tc.url, tc.domain, got, tc.want)
		}
	}
	for u, want := range map[string]string{
		"https://www.example.com:8443/x": "https://example.com",
		"wss://a.b.github.io/":           "https://b.github.io",
		"http://x.a.localhost:48781/":    "http://a.localhost",
		"http://localhost/":              "http://localhost",
		"http://127.0.0.1:48781/":        "http://127.0.0.1",
		"http://[::1]:8080/":             "http://[::1]",
		"about:blank":                    "",
	} {
		if got := Site(mustURL(u)); got != want {
			t.Errorf("Site(%s) = %q, want %q", u, got, want)
		}
	}
}
