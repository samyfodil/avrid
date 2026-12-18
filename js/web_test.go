package js

import (
	"errors"
	"fmt"
	"image/color"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/internal/refcpu"
	"github.com/samyfodil/avrid/page"
)

func logs(t *testing.T, src, want string) {
	t.Helper()
	r, l := open(t, src)
	for range 3 {
		r.Advance(0)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestPlatform(t *testing.T) {
	logs(t, `<script>
const u = new URL('../a?b=1#c', 'https://x.com/p/q');
console.log(u.href, u.searchParams.get('b'), new URLSearchParams({k: 'v w'}).toString());
console.log(new TextDecoder().decode(new TextEncoder().encode('héllo')), btoa('hi'), atob(' aGk= '), atob('aGk'));
try { btoa('é€'); } catch (e) { console.log(e.name); }
try { atob('a'); } catch (e) { console.log(e.name); }
const id = crypto.randomUUID();
console.log(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(id), crypto.getRandomValues(new Uint32Array(4)).length);
try { crypto.getRandomValues(new Float32Array(1)); } catch (e) { console.log(e.name); }
const c = structuredClone({a: [1, new Date(0)], m: new Map([[1, 2]])});
console.log(c.a[1] instanceof Date, c.m.get(1));
try { structuredClone(() => 1); } catch (e) { console.log(e.name); }
try { structuredClone(document.documentElement); } catch (e) { console.log(e.name); }
new Blob(['ab', 'c']).text().then(s => console.log('blob', s));
new Response('{"x":1}').json().then(j => console.log('json', j.x));
crypto.subtle.digest('SHA-256', new TextEncoder().encode('abc')).then(d => console.log('sha', new Uint8Array(d)[0]));
console.log(typeof WebAssembly.Module, new Headers({A: '1'}).get('a'), new File(['x'], 'f.txt').name, typeof ReadableStream);
console.log(typeof require, typeof process, typeof Buffer, typeof global);
const sh = new CSSStyleSheet();
console.log(new URLSearchParams(null).toString(), new URLSearchParams().toString(), new URLSearchParams('?').size, sh instanceof CSSStyleSheet, sh instanceof StyleSheet, sh.cssRules.length, typeof sh.replace);
</script>`, "log: https://x.com/a?b=1#c 1 k=v+w|log: héllo aGk= hi hi|log: InvalidCharacterError|log: InvalidCharacterError|"+
		"log: true 4|log: TypeMismatchError|log: true 2|log: DataCloneError|log: DataCloneError|"+
		"log: function 1 f.txt function|log: undefined undefined undefined undefined|log: null=  0 true true 0 function|log: blob abc|log: sha 186|log: json 1")
}

// TestPlatformChrome runs scripts over URL, encoding, Blob, streams,
// fetch's classes, crypto.subtle and WebAssembly, how the platform's
// functions print, and the canvas 2D context, and compares what they log with what HeadlessChrome
// 145 logged for them, and over the shapes of interfaces and of objects
// with unforgeable members, with what Chrome 143 logged.
func TestPlatformChrome(t *testing.T) {
	for _, name := range []string{"platform/basic", "platform/edge", "platform/native", "platform/shape", "canvas/api", "canvas/offscreen", "canvas/offscreenworker", "urlpattern", "typedom/numeric", "typedom/maps", "computedlist", "svgdom/attrs", "svgdom/ops", "svgdom/survey", "svgdom/geometry", "attrns", "sharedworker/basics"} {
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile("testdata/" + name + ".js")
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile("testdata/" + name + ".chrome")
			if err != nil {
				t.Fatal(err)
			}
			l := &logger{t: t}
			r, err := Open([]byte(`<!doctype html><meta charset="utf-8"><body><script>`+string(src)+`</script>`),
				page.Options{Width: 320, Height: 200, BaseURL: "http://127.0.0.1:8791/"}, l.opt())
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			// A worker the page starts answers in real time.
			for end := time.Now().Add(time.Minute); len(l.out) == 0 && time.Now().Before(end); {
				r.Advance(5 * time.Millisecond)
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
				time.Sleep(time.Millisecond)
			}
			if len(l.out) != 1 {
				t.Fatalf("console: %q", l.out)
			}
			got := strings.Split(strings.TrimPrefix(l.out[0], "log: "), "\n")
			for i, w := range strings.Split(strings.TrimSuffix(string(want), "\n"), "\n") {
				if i >= len(got) {
					t.Fatalf("missing from %q on", w)
				}
				// Skia blends these modes with the CPU's reciprocal estimate,
				// whose last bits only the Intel CPU Chrome ran on gives.
				if !refcpu.IntelRcp() && strings.HasPrefix(w, "srcops ") {
					got[i], w = rcpOps.ReplaceAllString(got[i], ""), rcpOps.ReplaceAllString(w, "")
				}
				if got[i] != w {
					t.Errorf("got  %s\nwant %s", got[i], w)
				}
			}
		})
	}
}

var rcpOps = regexp.MustCompile(`"(color-dodge|color-burn|luminosity):[^"]*",?`)

func TestLocationHistory(t *testing.T) {
	var went []string
	l := &logger{t: t}
	opt := l.opt()
	opt.Navigate = func(u string, _ Handling, _ string) { went = append(went, u) }
	r, err := Open([]byte(`<script>
addEventListener('hashchange', e => console.log('hashchange', e.oldURL, e.newURL));
addEventListener('popstate', e => console.log('popstate', JSON.stringify(e.state), location.href));
console.log(location.href, location.origin, location.pathname, location.search, document.location === location);
location.hash = 'top';
console.log(location.href, history.length);
history.pushState({n: 1}, '', '/next?q=1');
console.log(location.href, location.search, history.state.n, history.length, document.URL);
try { history.pushState(null, '', 'https://other.org/'); } catch (e) { console.log(e.name); }
history.back();
location.href = 'https://x.com/elsewhere';
location.assign('/b');
</script>`), page.Options{Width: 100, Height: 100, BaseURL: "https://x.com/dir/page.html?a=1"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(0)
	r.Advance(0)
	want := "log: https://x.com/dir/page.html?a=1 https://x.com /dir/page.html ?a=1 true|" +
		"log: popstate null https://x.com/dir/page.html?a=1#top|log: https://x.com/dir/page.html?a=1#top 2|log: https://x.com/next?q=1 ?q=1 1 3 https://x.com/next?q=1|log: SecurityError|" +
		"log: hashchange https://x.com/dir/page.html?a=1 https://x.com/dir/page.html?a=1#top|" +
		"log: popstate null https://x.com/dir/page.html?a=1#top"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	if got := strings.Join(went, " "); got != "https://x.com/elsewhere https://x.com/b" {
		t.Fatalf("navigated to %s", got)
	}
}

func TestStorageCookiesMedia(t *testing.T) {
	origins := NewOrigins()
	origins.Local("https://x.test").Set("kept", "yes")
	origins.Local("https://y.test").Set("other", "no")
	l := &logger{t: t}
	opt := l.opt()
	opt.Origins = origins
	r, err := Open([]byte(`<script>
localStorage.setItem('a', 1);
localStorage.b = 'two';
console.log(localStorage.getItem('a'), localStorage.b, localStorage.kept, localStorage.length, Object.keys(localStorage).join(), 'a' in localStorage, localStorage.other);
delete localStorage.a;
console.log(localStorage.getItem('a'), localStorage.key(1), sessionStorage.length, typeof localStorage.setItem);
try { localStorage.setItem('big', 'x'.repeat(3 << 20)); } catch (e) { console.log(e.name); }
try { new Storage(); } catch (e) { console.log(e.name); }
document.cookie = 'x=1';
document.cookie = 'y=2; path=/; max-age=60';
document.cookie = 'x=; expires=Thu, 01 Jan 1970 00:00:00 GMT';
document.cookie = 'h=3; HttpOnly';
console.log(document.cookie, navigator.cookieEnabled, navigator.language);
const wide = matchMedia('(min-width: 500px)');
console.log(matchMedia('(max-width: 400px)').matches, wide.matches, matchMedia('(prefers-color-scheme: dark)').matches, matchMedia('').matches);
wide.addEventListener('change', e => console.log('change', e.matches, e.media));
addEventListener('resize', () => console.log('resize', innerWidth));
</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Page().SetViewport(800, 600)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	want := "log: 1 two yes 3 kept,a,b true undefined|log: null b 0 function|log: QuotaExceededError|log: TypeError|" +
		"log: y=2 true en-US|log: true false false true|log: resize 800|log: change true (min-width: 500px)"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	if local := origins.Local("https://x.test"); local.Len() != 2 {
		t.Fatalf("storage %v", local.Keys())
	} else if v, _ := local.Get("b"); v != "two" {
		t.Fatalf("storage %v", local.Keys())
	}
}

func TestFetch(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	var seen []string
	opt.Fetch = func(req *Request) (*Response, error) {
		seen = append(seen, req.Method+" "+req.URL+" "+req.Header.Get("Content-Type")+" "+req.Header.Get("X-A")+" "+string(req.Body))
		switch {
		case strings.HasSuffix(req.URL, "/fail"):
			return nil, fmt.Errorf("refused")
		case strings.HasSuffix(req.URL, "/missing"):
			return &Response{Status: 404, Body: []byte("no")}, nil
		}
		return &Response{Header: http.Header{"Content-Type": {"application/json"}, "X-B": {"1", "2"}},
			Body: []byte(`{"ok":true}`), URL: req.URL + "?final"}, nil
	}
	r, err := Open([]byte(`<script>
(async () => {
	const r = await fetch('/api', {method: 'post', body: JSON.stringify({a: 1}), headers: {'X-A': 'v'}});
	console.log(r.ok, r.status, r.url, r.redirected, r.headers.get('x-b'), (await r.json()).ok);
	const m = await fetch(new Request('/missing'));
	console.log(m.ok, m.status, m.statusText, await m.text());
	await fetch('/fail').catch(e => console.log(e.name, e.message));
	const c = new AbortController();
	const p = fetch('/api', {signal: c.signal});
	c.abort();
	await p.catch(e => console.log(e.name));
	await fetch('/form', {method: 'POST', body: new URLSearchParams({q: 'a b'})});
	const d = await fetch('data:text/plain;base64,aGk=');
	console.log(d.headers.get('content-type'), await d.text());
	const x = new XMLHttpRequest();
	const states = [];
	x.onreadystatechange = () => states.push(x.readyState);
	x.onload = e => console.log('xhr', x.status, x.responseText, x.getResponseHeader('X-B'), x.responseURL, e.loaded, states.join(''));
	x.open('GET', '/x');
	x.setRequestHeader('X-A', 'w');
	x.send();
	const s = new XMLHttpRequest();
	s.open('PUT', '/sync', false);
	s.responseType = '';
	s.send('body');
	console.log('sync', s.status, s.readyState, JSON.parse(s.response).ok);
	const j = new XMLHttpRequest();
	j.responseType = 'json';
	j.onloadend = () => console.log('json', j.response.ok);
	j.open('GET', '/j');
	j.send();
	const e = new XMLHttpRequest();
	e.onerror = () => console.log('xhr error', e.status, e.readyState);
	e.open('GET', '/fail');
	e.send();
})().catch(e => console.log('ERR', e.stack));
</script>`), page.Options{Width: 100, Height: 100, BaseURL: "https://x.com/dir/"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 20 {
		r.Advance(time.Millisecond)
	}
	want := "log: true 200 https://x.com/api?final true 1, 2 true|log: false 404 Not Found no|log: TypeError Failed to fetch|" +
		"log: AbortError|log: text/plain hi|log: sync 200 4 true|log: xhr 200 {\"ok\":true} 1, 2 https://x.com/x?final 11 1234|" +
		"log: json true|log: xhr error 0 4"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	wantSeen := "POST https://x.com/api text/plain;charset=UTF-8 v {\"a\":1}|GET https://x.com/missing   |GET https://x.com/fail   |" +
		"POST https://x.com/form application/x-www-form-urlencoded;charset=UTF-8  q=a+b|PUT https://x.com/sync text/plain;charset=UTF-8  body|" +
		"GET https://x.com/x  w |GET https://x.com/j   |GET https://x.com/fail   "
	if got := strings.Join(seen, "|"); got != wantSeen {
		t.Fatalf("requests:\n%s\nwant\n%s", got, wantSeen)
	}
}

func TestMutationObserver(t *testing.T) {
	logs(t, `<div id=a><p id=p>x</p></div><script>
const a = document.getElementById('a'), p = document.getElementById('p');
const show = n => n ? (n.id || n.nodeName) : '-';
const list = ns => Array.from(ns, show).join('+') || '-';
const log = rs => { for (const r of rs) console.log(r.type, show(r.target), list(r.addedNodes), list(r.removedNodes), show(r.previousSibling), show(r.nextSibling), r.attributeName, r.oldValue); };
const mo = new MutationObserver((rs, o) => { console.log('cb', o === mo, rs.length); log(rs); });
mo.observe(a, { childList: true, subtree: true, attributeOldValue: true, characterDataOldValue: true });
const s = document.createElement('span');
s.id = 's';
a.appendChild(s);
p.setAttribute('class', 'k');
p.className = 'm';
p.firstChild.data = 'y';
a.removeChild(s);
console.log('sync');
setTimeout(() => {
	a.innerHTML = '<b id=b></b>';
	log(mo.takeRecords());
	const f = new MutationObserver(log);
	f.observe(a, { attributeFilter: ['title'], subtree: true });
	const b = document.getElementById('b');
	b.id = 'c';
	b.title = 't';
	mo.disconnect();
	b.textContent = 'z';
	try { mo.observe(a, {}); } catch (e) { console.log(e.name); }
});
</script>`, "log: sync|log: cb true 5|log: childList a s - p - null null|log: attributes p - - - - class null|"+
		"log: attributes p - - - - class k|log: characterData #text - - - - null x|log: childList a - s p - null null|"+
		"log: childList a b p - - null null|log: TypeError|log: attributes c - - - - title null")
}

func TestIntersectionResizeObserver(t *testing.T) {
	r, l := open(t, `<style>body{margin:0} #t{height:100px;margin-top:150px} #r{width:50px;padding:5px;border:2px solid}</style>
<div id=t></div><div id=r></div><script>
const t = document.getElementById('t'), r = document.getElementById('r');
new IntersectionObserver(es => {
	for (const e of es) console.log('io', e.isIntersecting, e.intersectionRatio, e.intersectionRect.height, e.rootBounds.height, e.target.id);
}, { threshold: [0, 0.5, 1] }).observe(t);
new ResizeObserver(es => {
	for (const e of es) console.log('ro', e.contentRect.width, e.contentRect.x, e.borderBoxSize[0].inlineSize, e.contentBoxSize[0].blockSize);
}).observe(r);
setTimeout(() => { t.style.marginTop = '0px'; r.style.width = '80px'; }, 10);
try { new IntersectionObserver(() => {}, { rootMargin: '5em' }); } catch (e) { console.log(e.name); }
try { new IntersectionObserver(() => {}, { threshold: 2 }); } catch (e) { console.log(e.name); }
</script>`)
	frame := func() {
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	frame()
	frame()
	r.Advance(10 * time.Millisecond)
	frame()
	// The observers of intersections are told in a task of their own.
	r.Advance(0)
	want := "log: SyntaxError|log: RangeError|log: ro 50 5 64 0|log: io true 0.5 50 200 t|log: ro 80 5 94 0|log: io true 1 100 200 t"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestMessages(t *testing.T) {
	r, l := open(t, `<script>
const c = new MessageChannel();
c.port2.onmessage = e => console.log('port', e.data.n, e.ports.length);
c.port1.postMessage({ n: 1 });
const q = new MessageChannel();
q.port1.addEventListener('message', e => console.log('late', e.data));
q.port2.postMessage('x');
setTimeout(() => q.port1.start(), 5);
addEventListener('message', e => console.log('window', e.data, e.origin, e.source === window));
postMessage('hi', '*');
postMessage('no', 'https://other.example');
const b1 = new BroadcastChannel('n'), b2 = new BroadcastChannel('n');
b2.onmessage = e => console.log('bc', e.data.join('+'));
b1.postMessage([1, 2]);
try { postMessage(() => 1, '*'); } catch (e) { console.log(e.name); }
try { new MessagePort(); } catch (e) { console.log(e.name); }
console.log('sync');
</script>`)
	for range 10 {
		r.Advance(time.Millisecond)
	}
	want := "log: DataCloneError|log: TypeError|log: sync|log: port 1 0|log: window hi null true|log: bc 1+2|log: late x"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestElementURLs(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<a id=a href="../x?y=1#z">x</a><img id=i src="p.png"><canvas id=c></canvas><script>
const a = document.getElementById('a');
console.log(a.href, a.pathname, a.search, a.hash, a.host, a.origin, String(a));
a.hash = 'w';
console.log(a.getAttribute('href'), document.getElementById('i').src, document.createElement('img').src === '');
const c = document.getElementById('c');
console.log(c instanceof HTMLCanvasElement, String(c.getContext('2d')), c.getContext('webgl'), c.width, c.height);
</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://e.test/d/p.html"}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want := "log: https://e.test/x?y=1#z /x ?y=1 #z e.test https://e.test https://e.test/x?y=1#z|" +
		"log: https://e.test/x?y=1#w https://e.test/d/p.png true|log: true [object CanvasRenderingContext2D] null 300 150"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestCSSSupports checks CSS.supports against Chrome, for features both
// have, among them those YouTube tests to pick how it styles its pages.
func TestCSSSupports(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<script>
const two = [['box-shadow', '0 0 0 var(--foo)'], ['mask-composite', 'exclude'], ['clip-path', 'inset(0 0 0 0)'], ['-webkit-mask-composite', 'xor'],
	['display', 'grid'], ['display', 'gird'], ['color', 'red !important'], ['--x', 'any thing'], [' color', 'red'], ['color', ' red '],
	['color', 'red; x: y'], ['COLOR', 'Red'], ['width', '1px) or (color: red'], ['aspect-ratio', '16 / 9'], ['color', 'color-mix(in srgb, red, blue)']];
const one = ['(width: min(0px, 1px))', 'display: flex', '(display: flex) and (not (display: inline-grid))', 'not (foo: bar)', '(foo: bar) or (color: red)',
	'foo(bar)', 'selector(:has(a))', '(display:flex)and (color:red)', '', 'color: red !important', '(--x: 1)'];
console.log(two.map(([p, v]) => +CSS.supports(p, v)).join('') + ' ' + one.map(c => +CSS.supports(c)).join(''));
try { CSS.supports(); } catch (e) { console.log(e.name); }
</script>`), page.Options{Width: 100, Height: 100}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, want := strings.Join(l.out, "|"), "log: 111110010101011 11011011011|log: TypeError"; got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestTokenLists checks the token lists that have supported tokens, an
// iframe's sandbox, which Google's sign-in page adds the tokens it
// supports to, and the link types, and their iterators, which walk the
// list as it is when they step, against Chrome.
func TestTokenLists(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<script>
const f = document.createElement('iframe');
f.setAttribute('sandbox', '');
for (const t of ['allow-scripts', 'allow-same-origin', 'allow-bogus']) f.sandbox.supports && !f.sandbox.supports(t) || f.sandbox.add(t);
console.log(f.getAttribute('sandbox'), f.sandbox === f.sandbox, f.sandbox.supports('ALLOW-FORMS'), f.sandbox.supports(' allow-forms'), f.sandbox.length);
f.sandbox = 'allow-popups';
const a = document.createElement('a'), l = document.createElement('link');
console.log(f.getAttribute('sandbox'), a.relList.supports('noopener'), l.relList.supports('stylesheet'), l.relList === l.relList);
try { document.documentElement.classList.supports('x'); } catch (e) { console.log(e.name, e.message); }
const d = document.createElement('div'), cl = d.classList, P = DOMTokenList.prototype;
d.className = 'a b a  c';
console.log(typeof cl.values, typeof cl.keys, typeof cl.entries, P.values === P[Symbol.iterator], P.values.name, P.keys.name, P.entries.name, P.values.length);
console.log([...cl.values()].join(','), [...cl.keys()].join(','), JSON.stringify([...cl.entries()]), Object.prototype.toString.call(cl.values()), [...cl].join(','), new Set(cl.values()).size);
const it = cl.values(); cl.add('z'); console.log([...it].join(','));
</script>`), page.Options{Width: 100, Height: 100}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want := "log: allow-scripts allow-same-origin true true false 2|log: allow-popups true true true|log: TypeError Failed to execute 'supports' on 'DOMTokenList': DOMTokenList has no supported tokens.|log: function function function true values keys entries 0|log: a,b,c 0,1,2 [[0,\"a\"],[1,\"b\"],[2,\"c\"]] [object Array Iterator] a,b,c 3|log: a,b,c,z"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestMediaSVGImages checks the media elements, which play nothing, their
// videos 0 by 0 as with no data loaded, the SVG element interfaces, and an image that loads once its file, on its
// way when it is asked for, arrives.
func TestMediaSVGImages(t *testing.T) {
	asked := 0
	l := &logger{t: t}
	r, err := Open([]byte(`<svg><a id=l href="/x" target="_top"><text>t</text></a><path id=p /></svg><video id=v muted></video><script>
const a = document.getElementById('l');
console.log(a instanceof SVGAElement, a instanceof SVGGraphicsElement, a instanceof HTMLAnchorElement, a.href.baseVal, a.target.baseVal,
	document.getElementById('p') instanceof SVGGeometryElement, document.querySelector('svg') instanceof SVGSVGElement);
const v = document.getElementById('v');
console.log(v instanceof HTMLMediaElement, v instanceof HTMLVideoElement, v.paused, v.muted, isNaN(v.duration), v.canPlayType('video/mp4') === '', v.readyState, v.videoWidth, v.videoHeight);
v.play().catch(e => console.log('play', e.name));
console.log(new Audio('s.mp3') instanceof HTMLAudioElement);
const img = new Image();
img.onload = () => console.log('img', img.naturalWidth, img.naturalHeight, img.complete);
img.onerror = () => console.log('img error');
img.src = 'n.svg';
</script>`), page.Options{Width: 320, Height: 200, Resources: func(u string, _ page.Kind) ([]byte, error) {
		if !strings.HasSuffix(u, "n.svg") {
			return nil, errors.New("no such file")
		}
		if asked++; asked < 3 {
			return nil, page.ErrPending
		}
		return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20" fill="red"/></svg>`), nil
	}}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 10 {
		r.Advance(40 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	want := "log: true true false /x _top true true|log: true true true true true true 0 0 0|log: true|log: play NotSupportedError|log: img 40 20 true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	if asked < 3 {
		t.Errorf("image asked for %d times", asked)
	}
}

// TestWindowAgent checks what a top level page's window refers to and
// the user agent scripts see.
func TestWindowAgent(t *testing.T) {
	logs(t, `<script>
console.log(top === window, parent === window, frames === window, opener, frameElement, length, typeof top.location);
console.log(navigator.userAgent === `+"`"+UserAgent+"`"+`, navigator.appVersion === navigator.userAgent.slice(8), navigator.platform, navigator.language, navigator.languages.join());
</script>`, "log: true true true null null 0 object|log: true true "+Platform()+" en-US en-US,en")
}

// TestInsertedScriptRunsLater runs an external script a script inserts
// from a task even when its file is there at once, as Chrome does, after
// the inserting script and its microtasks, and an inline one at once.
func TestInsertedScriptRunsLater(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<script>
const s = document.createElement('script');
s.src = 'a.js';
s.onload = () => console.log('loaded');
document.head.append(s);
const i = document.createElement('script');
i.textContent = "console.log('inline')";
document.head.append(i);
Promise.resolve().then(() => console.log('microtask'));
console.log('inserted');
</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/", Resources: func(u string, kind page.Kind) ([]byte, error) {
		if u == "https://x.test/a.js" {
			return []byte(`console.log('a.js')`), nil
		}
		return nil, errors.New("no such file")
	}}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(10 * time.Millisecond)
	want := "log: inline|log: inserted|log: microtask|log: a.js|log: loaded"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestScriptsOnTheirWay runs a script inserted, and a module imported,
// whose files are on their way when they are asked for, once they arrive.
func TestScriptsOnTheirWay(t *testing.T) {
	asked := map[string]int{}
	l := &logger{t: t}
	r, err := Open([]byte(`<script>
const s = document.createElement('script');
s.src = 'late.js';
s.onload = () => console.log('loaded', window.lateRan);
document.head.append(s);
import('./mod.js').then(m => console.log('module', m.v));
</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/", Resources: func(u string, kind page.Kind) ([]byte, error) {
		if kind != map[string]page.Kind{"https://x.test/late.js": page.KindScript, "https://x.test/mod.js": page.KindModule}[u] {
			return nil, errors.New("not fetched as the script it is")
		}
		if asked[u]++; asked[u] < 3 {
			return nil, page.ErrPending
		}
		switch u {
		case "https://x.test/late.js":
			return []byte(`window.lateRan = true; console.log('late');`), nil
		case "https://x.test/mod.js":
			return []byte(`export const v = 7;`), nil
		}
		return nil, errors.New("no such file")
	}}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 5 {
		if d, ok := r.NextTimer(); !ok || d > 10*time.Millisecond {
			break
		}
		r.Advance(10 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	want := "log: module 7|log: late|log: loaded true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestCanvasClearRect checks that clearRect leaves transparent black the
// pixels a translated rectangle covers, rounded to whole pixels, within
// a rectangle clip, and nothing else.
// TestOffscreenPlaceholderPaints checks that what an OffscreenCanvas a
// canvas transferred its control to draws shows in the page.
func TestOffscreenPlaceholderPaints(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<body style="margin:0"><canvas id=c width=20 height=10></canvas><script>
const x = document.getElementById('c').transferControlToOffscreen().getContext('2d');
x.fillStyle = '#f80';
x.fillRect(0, 0, 20, 10);
</script>`), page.Options{Width: 40, Height: 20}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	img := r.Page().Image()
	for _, p := range [][2]int{{5, 5}, {19, 9}, {25, 5}} {
		want := color.RGBA{255, 136, 0, 255}
		if p[0] >= 20 {
			want = color.RGBA{255, 255, 255, 255}
		}
		if got := img.RGBAAt(p[0], p[1]); got != want {
			t.Errorf("at %v: %v, want %v", p, got, want)
		}
	}
	if len(l.out) > 0 {
		t.Errorf("console: %q", l.out)
	}
}

func TestCanvasClearRect(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<canvas id=c width=20 height=20></canvas><script>
const x = document.getElementById('c').getContext('2d');
const cleared = () => {
	const d = x.getImageData(0, 0, 20, 20).data, at = [];
	for (let i = 0; i < 400; i++) {
		if (d[4*i+3] === 0 && d[4*i] + d[4*i+1] + d[4*i+2] === 0) at.push(i % 20 + ',' + Math.floor(i / 20));
		else if (d[4*i] !== 255 || d[4*i+3] !== 255) return 'bad ' + i;
	}
	return at.length + ' ' + at[0] + ' ' + at[at.length - 1];
};
x.fillStyle = 'red';
x.fillRect(0, 0, 20, 20);
x.translate(2.4, 1.6);
x.clearRect(1, 1, 5, 5);
console.log(cleared());
x.setTransform(1, 0, 0, 1, 0, 0);
x.fillRect(0, 0, 20, 20);
x.save();
x.beginPath();
x.rect(0, 0, 5, 20);
x.clip();
x.clearRect(3, 3, 10, 5);
x.restore();
console.log(cleared());
</script>`), page.Options{Width: 320, Height: 200}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want := "log: 25 3,3 7,7|log: 10 3,3 4,7"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestStyleSheetLinks checks that a style sheet link fires load once its
// file, on its way when it is asked for, arrives, whatever its media, and
// has a sheet from then on, so that a sheet loaded for print and switched
// to all media when it loads, as google.com does, styles the page; and
// that one inserted fires load, and one that fails, error.
func TestStyleSheetLinks(t *testing.T) {
	asked := 0
	l := &logger{t: t}
	r, err := Open([]byte(`<link id=l href="s.css" media=print rel=stylesheet><script>
{const l = document.getElementById('l'); l.onload = () => { l.media = 'all'; console.log('load', l.sheet !== null); }; if (l.sheet) l.media = 'all'; console.log(l.sheet, l.media);}
const n = document.createElement('link');
n.rel = 'stylesheet';
n.href = 'none.css';
n.onerror = () => console.log('error', n.sheet);
document.head.append(n);
</script><div id=d>x</div>`), page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/", Resources: func(u string, kind page.Kind) ([]byte, error) {
		if u != "https://x.test/s.css" || kind != page.KindStyle {
			return nil, errors.New("no such file")
		}
		if asked++; asked < 4 {
			return nil, page.ErrPending
		}
		return []byte(`#d { display: none }`), nil
	}}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 10 {
		r.Advance(40 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Run("check", `console.log(getComputedStyle(document.getElementById('d')).display, document.getElementById('l').media)`); err != nil {
		t.Fatal(err)
	}
	want := "log: null print|log: error null|log: load true|log: none all"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestPerformance checks the page's user timing, its observers and its
// navigation entry against Chrome's: google.com reads entries by type
// and clears its measures.
func TestPerformance(t *testing.T) {
	logs(t, `<script>
const seen = [];
new PerformanceObserver(l => seen.push(...l.getEntries().map(e => e.entryType + ':' + e.name))).observe({ entryTypes: ['mark', 'measure'] });
performance.mark('a', { startTime: 5, detail: { k: 1 } });
performance.mark('b', { startTime: 12 });
const m = performance.measure('ab', 'a', 'b');
const o = performance.measure('od', { start: 'a', duration: 3, detail: 'x' });
const out = [];
out.push(m.duration, m.startTime, o.duration, o.detail, performance.getEntriesByName('a')[0].detail.k);
out.push(performance.getEntriesByType('mark').map(e => e.name).join(), performance.getEntriesByType('measure').map(e => e.name + e.duration).join());
const nav = performance.getEntriesByType('navigation');
out.push(nav.length, nav[0].type, nav[0].entryType, nav[0].startTime);
performance.clearMarks('a');
performance.clearMeasures();
out.push(performance.getEntriesByType('mark').map(e => e.name).join(), performance.getEntriesByType('measure').length);
try { performance.measure('x', 'nope'); } catch (e) { out.push(e.name); }
out.push(typeof performance.timing.navigationStart, performance.navigation.type, PerformanceObserver.supportedEntryTypes.includes('mark'));
out.push(performance instanceof EventTarget, typeof performance.timeOrigin, performance.getEntries()[0].entryType);
console.log(out.join(' '));
setTimeout(() => console.log(seen.join()), 0);
</script>`, "log: 7 5 3 x 1 a,b ab7,od3 1 navigate navigation 0 b 0 SyntaxError number 0 true true number navigation|log: mark:a,measure:ab,measure:od,mark:b")
}

// TestFonts checks a document's FontFaceSet and the FontFace scripts
// make against Chrome's: google.com loads its fonts through
// document.fonts.load.
func TestFonts(t *testing.T) {
	r, l := open(t, `<script>
const out = [typeof FontFaceSet, typeof FontFaceSetLoadEvent, typeof FontFace, document.fonts.status, document.fonts.check('12px nothing')];
const f = new FontFace('Mine', 'local(nothing-at-all)', { weight: '700' });
out.push(f.family, f.weight, f.style, f.status);
document.fonts.add(f);
out.push(document.fonts.has(f), [...document.fonts].includes(f), typeof document.fonts.onloadingdone, document.fonts.size);
Promise.all([
	document.fonts.ready.then(s => out.push(s === document.fonts)),
	document.fonts.load('400 10pt "Google Sans"').then(fs => out.push(fs.length)),
	f.load().catch(e => out.push(e.name, f.status)),
]).then(() => { document.fonts.delete(f); out.push(document.fonts.has(f), document.fonts.size); console.log(out.join(' ')); });
</script>`)
	// The document's FontFaceSet settles its loads from tasks they queue.
	for range 5 {
		r.Advance(2 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := strings.Join(l.out, "|"), "log: undefined function function loaded true Mine 700 normal unloaded true true object 1 0 NetworkError error true false 0"; got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestStyleSheets checks document.styleSheets and the sheets of style
// elements and style sheet links against Chrome's: google.com counts the
// sheets before and after it adds its late CSS.
func TestStyleSheets(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<style id=a media="screen, print" title=t>p{}</style><style type="text/plain">x</style><link id=l rel=stylesheet href="s.css"><script>
const out = [];
const show = () => out.push(document.styleSheets.length + ':' + [...document.styleSheets].map(s => (s.ownerNode.id || s.ownerNode.localName) + (s.href ? '@' + s.href.split('/').pop() : '')).join(','));
show();
const a = document.getElementById('a');
out.push(a.sheet === document.styleSheets[0], a.sheet.media.mediaText, a.sheet.media.length, a.sheet.title, a.sheet.href, a.sheet instanceof CSSStyleSheet, document.styleSheets.item(0) === a.sheet, document.styleSheets.item(9));
const d = document.createElement('style');
out.push(d.sheet);
d.textContent = 'i{}';
document.head.append(d);
show();
out.push(d.sheet.ownerNode === d);
d.remove();
out.push(d.sheet);
addEventListener('load', () => { show(); console.log(out.join(' ')); });
</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/", Resources: func(u string, kind page.Kind) ([]byte, error) {
		if u != "https://x.test/s.css" {
			return nil, errors.New("no such file")
		}
		return []byte("b{color:red}"), nil
	}}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	// The load event waits for the link's sheet.
	for i := 0; i < 10 && !r.Loaded(); i++ {
		r.Advance(10 * time.Millisecond)
	}
	want := "log: 2:a,l@s.css true screen, print 2 t  true true   3:a,l@s.css,style true  2:a,l@s.css"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestFormSubmitScripts checks the form submission scripts start: submit
// without a submit event, requestSubmit with one whose submitter is the
// button, which a listener may cancel, and a control's form by its form
// attribute.
func TestFormSubmitScripts(t *testing.T) {
	l := &logger{t: t}
	var went []string
	opt := l.opt()
	opt.Navigate = func(u string, _ Handling, _ string) { went = append(went, u) }
	r, err := Open([]byte(`<form id=f action="/s"><input name=q value="x y"><button id=b name=b value=1>Go</button></form><input id=o form=f name=o value=2>`),
		page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := r.Run("t", `
const f = document.getElementById('f'), b = document.getElementById('b');
let cancel = false;
f.addEventListener('submit', e => { console.log('submit', e instanceof SubmitEvent, e.submitter && e.submitter.id, e.isTrusted); if (cancel) e.preventDefault(); });
console.log(document.getElementById('o').form === f, b.form === f, document.createElement('input').form);
f.submit();
f.requestSubmit();
f.requestSubmit(b);
cancel = true;
f.requestSubmit(b);
try { f.requestSubmit(document.getElementById('o')); } catch (e) { console.log(e.name); }
`); err != nil {
		t.Fatal(err)
	}
	want := "log: true true null|log: submit true null true|log: submit true b true|log: submit true b true|log: TypeError"
	if got := strings.Join(l.out, "|"); got != want {
		t.Errorf("console:\n%s\nwant\n%s", got, want)
	}
	// Each submission plans the form's navigation in place of the one
	// before.
	r.Advance(0)
	wantWent := []string{"https://x.test/s?q=x+y&b=1&o=2"}
	if strings.Join(went, " ") != strings.Join(wantWent, " ") {
		t.Errorf("went to %q, want %q", went, wantWent)
	}
}

// TestImageCurrentSrc checks an image element's currentSrc against what
// Chrome 143 gives: empty until the element starts loading, then the URL
// of the picture source, srcset candidate or src it loads, and empty again
// as soon as it has none.
func TestImageCurrentSrc(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<img id=parsed src="a.png"><picture id=pp><source srcset="v.avif" type="image/avif"><source srcset="b.webp 1x, c.webp 2x" type="image/webp"><img src="d.png"></picture><img id=ss srcset="e.png 1x, f.png 2x" src="g.png"><script>
const out = [];
const i = new Image(); i.src = 'x.png';
const k = new Image(); k.srcset = 'y.png';
const p = document.createElement('picture'); p.innerHTML = '<source srcset="z.webp" type="image/webp"><img src="w.png">';
const pi = p.querySelector('img');
const e = new Image(); e.src = '';
const f = new Image(); f.src = ' ';
const rel = s => s.replace('https://x.test/p/', '/');
const $ = id => document.getElementById(id);
const snap = tag => out.push(tag + ': ' + [$('parsed').currentSrc, $('pp').querySelector('img').currentSrc, $('ss').currentSrc, i.currentSrc, k.currentSrc, pi.currentSrc, e.currentSrc, f.currentSrc].map(rel).join(','));
snap('sync');
queueMicrotask(() => {
	snap('micro');
	setTimeout(() => {
		snap('later');
		i.removeAttribute('src');
		snap('removed');
		console.log(out.join(' | '));
	}, 200);
});
</script>`), page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/p/", Resources: func(u string, _ page.Kind) ([]byte, error) {
		return nil, errors.New("no such file")
	}}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 10 {
		r.Advance(40 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	want := "log: sync: ,,,,,,, | micro: ,,,,,,, | later: /a.png,/b.webp,/e.png,/x.png,/y.png,/z.webp,, | removed: /a.png,/b.webp,/e.png,,/y.png,/z.webp,,"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestParsedImagesLoad checks that the image elements the parser makes
// load as those whose source a script sets do: in the page's markup, an
// element's innerHTML even out of the document, and a template's contents
// once they are put in the document, but not while they are a template's
// contents, firing one load or error each.
func TestParsedImagesLoad(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<img id=a src=a.svg onload="seen('markup', this)"><template id=t><img src=t.svg onload="seen('template', this)"></template><script>
const out = [];
function seen(what, img) { out.push(what + ' ' + img.naturalWidth); }
const d = document.createElement('div');
d.innerHTML = '<img src=b.svg>';
d.firstChild.onload = () => seen('detached', d.firstChild);
document.body.insertAdjacentHTML('beforeend', '<p><img id=c src=c.svg></p>');
document.getElementById('c').onload = e => seen('adjacent', e.target);
d.insertAdjacentHTML('beforeend', '<img src=missing.png>');
d.lastChild.onerror = () => out.push('error');
const e = document.createElement('div');
e.innerHTML = '<img src=e.svg>';
e.firstChild.addEventListener('load', () => seen('reset', e.firstChild));
e.firstChild.src = 'e.svg';
setTimeout(() => console.log(out.sort().join(', ')), 300);
</script>`), page.Options{Width: 320, Height: 200, Resources: func(u string, _ page.Kind) ([]byte, error) {
		if !strings.HasSuffix(u, ".svg") {
			return nil, errors.New("no such file")
		}
		return []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20" fill="red"/></svg>`), nil
	}}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 10 {
		r.Advance(40 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	want := "log: adjacent 40, detached 40, error, markup 40, reset 40"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}
