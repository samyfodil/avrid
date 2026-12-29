package js

import (
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestSameOriginFrame: a frame of its parent's origin runs in the parent's
// VM, in a realm of its own: each scripts the other's document, window
// and functions directly, as in Chrome.
func TestSameOriginFrame(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document && strings.HasSuffix(req.URL, "/f.html") {
			return &Response{Body: []byte(`<!doctype html><title>kid</title><body><p id=p>child text</p><script>
var fromKid = 'k';
function kidFn(x) { return 'kid:' + x + ':' + document.title; }
console.log('kid', parent.document.title, parent.fromPage, frameElement === parent.document.querySelector('iframe'), Array !== parent.Array);
</script>`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><title>top</title><body><iframe src="/f.html"></iframe><script>
var fromPage = 'p';
const f = document.querySelector('iframe');
f.onload = () => {
	const d = f.contentDocument, w = f.contentWindow;
	console.log('doc', d === w.document, d.title, d.getElementById('p').textContent);
	console.log('win', w.fromKid, w.kidFn(1), w.parent === window, w.document.defaultView === w, w.frameElement === f);
	d.getElementById('p').textContent = 'changed';
	console.log('changed', w.document.getElementById('p').textContent);
	console.log('realms', d instanceof Document, d instanceof w.Document, w.Array !== Array);
};
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < 200 && !strings.Contains(strings.Join(l.out, "|"), "realms"); i++ {
		r.Frame()
		r.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	want := "log: kid top p true true|log: doc true kid child text|log: win k kid:1:kid true true true|log: changed changed|log: realms false true true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestSameOriginFrameModules: a frame in its parent's VM imports its own
// instance of a module the page imports too, resolved against its own
// URL, as each document has its own module map in Chrome.
func TestSameOriginFrameModules(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document && strings.HasSuffix(req.URL, "/sub/f.html") {
			return &Response{Body: []byte(`<!doctype html><title>kid</title><script type=module>
import { n, where } from './m.js';
import { n as again } from '/sub/m.js';
console.log('kid', n, where, n === again, import.meta.url);
parent.kidDone(n);
</script>`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	resources := func(u string, _ page.Kind) ([]byte, error) {
		if u == "https://e.test/sub/m.js" {
			return []byte(`globalThis.count = (globalThis.count ?? 0) + 1;
export const n = globalThis.count + ':' + document.title;
export const where = import.meta.url;`), nil
		}
		return nil, errors.New("no " + u)
	}
	opt.FrameResources = func(string, Isolation) func(string, page.Kind) ([]byte, error) { return resources }
	r, err := Open([]byte(`<!doctype html><title>top</title><body><script type=module>
import { n } from './sub/m.js';
console.log('page', n);
globalThis.mine = n;
</script><script>
function kidDone(n) { console.log('both', mine, n, count); }
</script><iframe src="/sub/f.html"></iframe>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html", Resources: resources}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < 200 && !strings.Contains(strings.Join(l.out, "|"), "both"); i++ {
		r.Frame()
		r.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	want := "log: page 1:top|log: kid 1:kid https://e.test/sub/m.js true https://e.test/sub/f.html|log: both 1:top 1:kid 1"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestSameOriginFrameRejections: a promise rejected without a handler is
// reported to the window whose realm made it, as Chrome reports it to the
// promise's creation context.
func TestSameOriginFrameRejections(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document && strings.HasSuffix(req.URL, "/f.html") {
			return &Response{Body: []byte(`<!doctype html><script>
onunhandledrejection = e => { console.log('kid heard', e.reason); e.preventDefault(); };
Promise.reject('from kid');
</script>`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><body><script>
onunhandledrejection = e => { console.log('page heard', e.reason); e.preventDefault(); };
const f = document.createElement('iframe');
f.src = '/f.html';
f.onload = () => {
	f.contentWindow.Promise.reject('kid promise, page code');
	Promise.reject('from page');
	setTimeout(() => console.log('done'), 10);
};
document.body.append(f);
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < 200 && !strings.Contains(strings.Join(l.out, "|"), "done"); i++ {
		r.Frame()
		r.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	got := strings.Join(l.out, "|")
	for _, w := range []string{"log: kid heard from kid", "log: kid heard kid promise, page code", "log: page heard from page", "log: done"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if strings.Count(got, "heard") != 3 {
		t.Errorf("reports:\n%s", got)
	}
}

// TestSameOriginFrameGone: a frame's window that leaves its parent's VM,
// by navigation or removal, leaves the VM working for the rest, and its
// realm, which the parent still reaches, no longer reaches its page, whose
// memory another page may have taken.
func TestSameOriginFrameGone(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document && strings.Contains(req.URL, "/f") {
			n := req.URL[strings.LastIndex(req.URL, "/")+1:]
			return &Response{Body: []byte(`<!doctype html><title>` + n + `</title><script>
var tick = 0;
setInterval(() => tick++, 1);
</script>`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><body><iframe id=a src="/f1"></iframe><iframe id=b src="/f2"></iframe><script>
const a = document.getElementById('a'), b = document.getElementById('b');
let step = 0;
const next = () => {
	if (++step === 2) {
		const old = a.contentWindow;
		console.log('first', a.contentDocument.title, b.contentDocument.title);
		a.onload = () => {
			let threw;
			try { old.document.body.textContent = 'x'; } catch (e) { threw = e.message; }
			console.log('navigated', a.contentDocument.title, threw);
			b.remove();
			setTimeout(() => console.log('after', a.contentDocument.title, a.contentWindow.tick > 0, b.contentWindow), 20);
		};
		a.src = '/f3';
	}
};
a.onload = b.onload = next;
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < 400 && !strings.Contains(strings.Join(l.out, "|"), "after"); i++ {
		r.Frame()
		r.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	want := "log: first f1 f2|log: navigated f3 the window's document is gone|log: after f3 true null"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestFrameSharesVM: a frame's document runs in its parent's VM when the
// two are of one origin and no sandbox gives it an opaque one.
func TestFrameSharesVM(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document {
			return &Response{Body: []byte(`<!doctype html><script>var mark = 'here';</script>`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><body>
<iframe id=same src="/f"></iframe>
<iframe id=other src="https://other.test/f"></iframe>
<iframe id=sandboxed sandbox="allow-scripts" src="/f"></iframe>
<iframe id=allowed sandbox="allow-scripts allow-same-origin" src="/f"></iframe>
<iframe id=doc srcdoc="<script>var mark = 'srcdoc';</script>"></iframe>
<script>
onload = () => {
	for (const f of document.querySelectorAll('iframe')) {
		const d = f.contentDocument;
		console.log(f.id, d !== null, d && f.contentWindow.mark);
	}
	console.log('done');
};
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < 200 && !strings.Contains(strings.Join(l.out, "|"), "done"); i++ {
		r.Frame()
		r.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	want := "log: same true here|log: other false null|log: sandboxed false null|log: allowed true here|log: doc true srcdoc|log: done"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestSameOriginFrameMessages: a message's source is the window whose
// code posted it, also when that code calls another window's postMessage
// in the VM they share, as Blink's binding finds the calling window.
func TestSameOriginFrameMessages(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document && strings.HasSuffix(req.URL, "/f.html") {
			return &Response{Body: []byte(`<!doctype html><script>
onmessage = e => {
	console.log('kid got', e.data, e.source === parent, e.source === window, e.origin);
	if (e.data === 'down') postMessage('self', '*');
};
parent.postMessage('up', '*');
try { parent.postMessage('x', 'nope'); } catch (e) { console.log('threw', e.name, e instanceof parent.DOMException); }
</script>`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><body><iframe src="/f.html"></iframe><script>
const f = document.querySelector('iframe');
console.log('fn', postMessage.name, postMessage.length, f.contentWindow === null);
onmessage = e => {
	console.log('page got', e.data, e.source === f.contentWindow, e.source === window, e.origin);
	if (e.data === 'up') f.contentWindow.postMessage('down', '*');
	if (e.data === 'down done') console.log('done');
};
f.onload = () => setTimeout(() => postMessage('down done', '*'), 10);
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < 200 && !strings.Contains(strings.Join(l.out, "|"), "done"); i++ {
		r.Frame()
		r.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	want := "log: fn postMessage 1 false|log: threw SyntaxError true|log: page got up true false https://e.test|log: kid got down true false https://e.test|log: kid got self false true https://e.test|log: page got down done false true https://e.test|log: done"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestFrameRealmsCollected: the realms of the about:blank windows of frames
// that left the document, and of the documents of the page's origin that
// frames showed, are collected once no script reaches them, though their
// documents had forms, document.all, named elements, listeners and posted
// messages.
func TestFrameRealmsCollected(t *testing.T) {
	const doc = `<form name=f><input name=i><select name=s><option>a</select></form><img name=pic>
<script>
window.addEventListener('message', () => {});
document.forms[0].elements.length, document.all.length, document.pic, document.body.classList.add('x');
postMessage('hi', '*');
</script>`
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document {
			return &Response{Body: []byte("<!doctype html>" + doc)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><body><script>
const doc = `+strings.ReplaceAll(strconv.Quote(doc), "</", `<\/`)+`;
function blanks(n) {
	for (let i = 0; i < n; i++) {
		const f = document.createElement('iframe');
		document.body.appendChild(f);
		f.contentWindow.big = new Array(1000).fill(0).map((x, i) => ({ i }));
		f.contentDocument.open();
		f.contentDocument.write(doc);
		f.contentDocument.close();
		f.remove();
	}
}
function srcs(n) {
	window.shown = [];
	for (let i = 0; i < n; i++) {
		const f = document.createElement('iframe');
		f.src = '/f.html?' + i;
		document.body.appendChild(f);
		shown.push(f);
	}
}
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	settle := func() {
		for range 50 {
			r.Frame()
			r.Advance(time.Millisecond)
			time.Sleep(time.Millisecond)
		}
	}
	realms := func() int {
		for range 6 {
			runtime.GC()
			r.vm.ReduceMemory()
		}
		return r.vm.HeapStatistics().NativeContexts
	}
	run := func(src string) {
		if _, err := r.Run("", src); err != nil {
			t.Fatal(err)
		}
		settle()
	}
	settle()
	start := realms()
	run("blanks(10)")
	if n := realms(); n != start {
		t.Errorf("after 10 about:blank frames left: %d realms, want %d", n, start)
	}
	run("srcs(5)")
	if n := realms(); n != start+5 {
		t.Errorf("with 5 frames of the page's origin shown: %d realms, want %d", n, start+5)
	}
	run("for (const f of shown) f.remove(); shown = null")
	if n := realms(); n != start {
		t.Errorf("after the 5 frames left: %d realms, want %d", n, start)
	}
}

// TestFramesReplacedPageMemory: a page that replaces its frames over and
// over, about:blank, srcdoc and of another origin, as a page that rotates
// embeds does, and one that restyles around an about:blank frame, keep
// the page memory they use bounded: what the page kept for a frame's
// document, and for each view of an about:blank one it laid out, goes as
// they go.
func TestFramesReplacedPageMemory(t *testing.T) {
	opt := Options{Error: func(error) {}}
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document {
			return &Response{Body: []byte(`<!doctype html><b>child</b>`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><style>iframe{width:40px;height:20px;border:0}</style><body><div id=fr></div><script>
function replace(g) {
	const fr = document.getElementById('fr');
	fr.textContent = '';
	for (let i = 0; i < 3; i++) {
		const f = document.createElement('iframe');
		if (i === 1) f.srcdoc = '<b>srcdoc</b>';
		else if (i === 2) f.src = 'https://other.test/f.html?' + g;
		fr.appendChild(f);
		if (i === 0) f.contentDocument.body.textContent = g;
	}
}
function restyle(g) {
	document.body.style.marginLeft = g % 7 + 'px';
}
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	used := func() uint64 {
		total, _ := r.Page().Memory().Room()
		return r.Page().Memory().Max() - total
	}
	for _, c := range []struct {
		name  string
		round func(g int) string
	}{{"replaced", func(g int) string { return "replace(" + strconv.Itoa(g) + ")" }}, {"restyled", func(g int) string { return "restyle(" + strconv.Itoa(g) + ")" }}} {
		var base uint64
		for g := range 60 {
			if g == 15 {
				base = used()
			}
			if _, err := r.Run("", c.round(g)); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				r.Frame()
				r.Advance(10 * time.Millisecond)
			}
		}
		if n := used(); n > base+3<<20 {
			t.Errorf("%s: the page uses %.1f MiB of page memory, %.1f MiB more than 45 rounds before", c.name, float64(n)/(1<<20), float64(n-base)/(1<<20))
		}
	}
}

// TestBlankFrameRealm: an about:blank frame's window leaves the page its
// document's named properties, and its CSS Typed OM and SVG DOM objects of
// its own realm, as Chrome 143 does; testdata/blankframerealm.html.
func TestBlankFrameRealm(t *testing.T) { chromePage(t, "blankframerealm") }

// TestDetachedBlank: the window and document of an about:blank frame that
// left the document, which a script kept, as Chrome 143 has them: its
// document and its nodes go on, its timers, messages and listeners do
// not; testdata/detachedblank.html.
func TestDetachedBlank(t *testing.T) { chromePage(t, "detachedblank") }

// TestFrameInitialWindow: a frame whose document is on its way shows the
// initial about:blank document, in a window of the page's origin, which a
// document of that origin takes over with the properties, event handlers
// and listeners scripts gave it, and one of another origin does not;
// either way a script that kept it posts to the frame's new document, as
// in Chrome 143.
func TestFrameInitialWindow(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document && strings.Contains(req.URL, "/inner.html") {
			return &Response{Body: []byte(`<!doctype html><p>inner</p><script>
try { parent.say('inner script: ' + typeof window.marker + ' ' + typeof onload); } catch (e) {}
onmessage = e => e.source.postMessage(e.data + ' from ' + (e.source === parent ? 'the parent' : 'elsewhere') + ' at ' + location.search, '*');
</script>
`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><body><script>
const say = s => console.log(s);
window.say = say;
let next;
onmessage = e => { say('page got ' + e.data); next(); };
function probe(name, src, then) {
	const f = document.createElement('iframe');
	f.src = src;
	document.body.appendChild(f);
	const w = f.contentWindow, d = f.contentDocument;
	say([name + ' first:', typeof w.addEventListener, w.location.href, d && d.readyState, d && d.body && d.body.outerHTML,
		w === frames[frames.length - 1], w.document === d].join(' '));
	w.marker = name;
	w.addEventListener('DOMContentLoaded', e => say(name + ' DOMContentLoaded at the first window: ' + (e.target === f.contentDocument)));
	w.onload = () => say(name + ' onload of the first window');
	d.addEventListener('DOMContentLoaded', () => say(name + ' DOMContentLoaded at the first document'));
	f.addEventListener('load', () => {
		let marker, url;
		try { marker = f.contentWindow.marker; } catch (e) { marker = e.name; }
		try { url = f.contentDocument && f.contentDocument.URL.replace(/^.*\//, ''); } catch (e) { url = e.name; }
		say([name + ' element load:', marker, url, w.closed].join(' '));
		next = then;
		w.postMessage('hi ' + name, '*');
	});
}
probe('same', '/inner.html?same', () => probe('cross', 'https://other.test/inner.html?cross', () => say('done')));
</script>
`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for i := 0; i < 200 && !strings.Contains(strings.Join(l.out, "|"), "done"); i++ {
		r.Frame()
		r.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	want := []string{
		"log: same first: function about:blank complete <body></body> true true",
		"log: inner script: string function",
		"log: same DOMContentLoaded at the first window: true",
		"log: same onload of the first window",
		"log: same element load: same inner.html?same false",
		"log: page got hi same from the parent at ?same",
		"log: cross first: function about:blank complete <body></body> true true",
		"log: cross element load: SecurityError  false",
		"log: page got hi cross from the parent at ?cross",
		"log: done",
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("console:\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

// TestFramesReplacedRealms replaces about:blank frames 30 times, each of
// whose scripts listens, observes, opens a broadcast channel and posts to
// its parent: their realms are collected once the frames are gone, and
// the script heap stays as small as the page's few windows, as Chrome's
// does.
func TestFramesReplacedRealms(t *testing.T) {
	r, err := Open([]byte(`<!doctype html><style>iframe{width:40px;height:20px;border:0}</style><body><div id=fr></div><script>
const script = [
	"const el = document.createElement('div'); el.textContent = 'x'; document.body.appendChild(el); window.kept = el;",
	"el.addEventListener('click', () => {}); addEventListener('resize', () => {}); document.addEventListener('visibilitychange', () => {});",
	"new ResizeObserver(() => {}).observe(el); new IntersectionObserver(() => {}).observe(el);",
	"new MutationObserver(() => {}).observe(document.body, { childList: true });",
	"matchMedia('(min-width: 10px)').addEventListener('change', () => {});",
	"new PerformanceObserver(() => {}).observe({ entryTypes: ['mark'] });",
	"new BroadcastChannel('c').onmessage = () => {};",
	"parent.postMessage(1, '*'); parent.postMessage(2, '*'); top.dispatchEvent(new Event('x'));",
].join('\n');
function replace() {
	const fr = document.getElementById('fr');
	fr.textContent = '';
	for (let i = 0; i < 3; i++) {
		const f = document.createElement('iframe');
		fr.appendChild(f);
		f.contentWindow.eval(script);
	}
}
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, Options{Error: func(error) {}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	collect := func() {
		for range 3 {
			runtime.GC()
			r.vm.ReduceMemory()
		}
	}
	for g := range 30 {
		if _, err := r.Run("", "replace()"); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			r.Frame()
			r.Advance(150 * time.Millisecond)
		}
		// Fewer realms than the engine numbers live between collections.
		if g%10 == 9 {
			collect()
		}
	}
	// The registries' cleanups run after a script.
	collect()
	if _, err := r.Run("", "0"); err != nil {
		t.Fatal(err)
	}
	hs := r.vm.HeapStatistics()
	if hs.NativeContexts > 6 {
		t.Errorf("%d realms live, of a page and its 3 frames", hs.NativeContexts)
	}
	if mib := float64(hs.UsedHeapSize) / (1 << 20); mib > 120 {
		t.Errorf("the script heap holds %.1f MiB", mib)
	}
	byLid, err := r.shared.Get("byLid")
	if err != nil {
		t.Fatal(err)
	}
	n, err := byLid.Get("size")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := n.ToInteger(); err != nil || n > 40 {
		t.Errorf("%d listeners known by id, %v", n, err)
	}
}

// TestClosedFrameAPIs: the broadcast channel and resize observer of an
// about:blank frame's window that closed are told nothing more, and what
// its channel posts goes nowhere, as in Chrome 143;
// testdata/closedframeapis.html.
func TestClosedFrameAPIs(t *testing.T) { chromePageFrames(t, "closedframeapis") }
