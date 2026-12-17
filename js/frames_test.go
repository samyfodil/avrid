package js

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// TestFrameWindows checks that an iframe's document runs its scripts in
// a window of its own, shown live in the frame's content box, that the
// frame element fires load, that the two windows message each other: the
// frame its parent, with a channel's end, and the parent back through it,
// each seeing the other's origin and window, and that a click in the
// frame goes to its document, at the point there.
func TestFrameWindows(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Document && strings.HasSuffix(req.URL, "/f.html") {
			return &Response{Body: []byte(`<!doctype html><body style="margin:0"><div id=d style="width:40px;height:20px;background:#f00"></div><script>
const c = new MessageChannel();
c.port1.onmessage = e => {
	console.log('frame got', e.data);
	document.getElementById('d').style.background = '#00f';
};
console.log('frame', name, parent !== window, top === parent, length);
document.addEventListener('click', e => console.log('frame click', e.clientX, e.clientY));
parent.postMessage('setup', '*', [c.port2]);
</script>`)}, nil
		}
		return &Response{Status: 404}, nil
	}
	r, err := Open([]byte(`<!doctype html><body style="margin:0"><iframe name=kid src="https://f.test/f.html" style="border:2px solid;padding:3px;width:100px;height:50px"></iframe><script>
const f = document.querySelector('iframe');
f.onload = () => console.log('loaded', f.contentWindow !== null, length);
addEventListener('message', e => {
	console.log('page got', e.data, e.origin, e.source === f.contentWindow, e.ports.length);
	e.ports[0].postMessage('hello');
});
</script>`), page.Options{Width: 200, Height: 100, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	pixel := func(x, y int) uint32 {
		img := r.Page().Image()
		i := img.PixOffset(x, y)
		return uint32(img.Pix[i])<<16 | uint32(img.Pix[i+1])<<8 | uint32(img.Pix[i+2])
	}
	for i := 0; i < 200 && !strings.Contains(strings.Join(l.out, "|"), "frame got"); i++ {
		r.Frame()
		r.Advance(time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	r.Frame()
	r.Page().MouseMove(25, 17, page.Mods{})
	r.Page().MouseDown(25, 17, 0, 1, page.Mods{})
	r.Page().MouseUp(25, 17, 0, page.Mods{})
	want := "log: frame kid true true 0|log: loaded true 1|log: page got setup https://f.test true 1|log: frame got hello|log: frame click 20 12"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	if c := pixel(15, 15); c != 0x0000ff {
		t.Errorf("frame's box at (15, 15) is %06x, want its document's blue div", c)
	}
	if c := pixel(65, 15); c != 0xffffff {
		t.Errorf("frame's box at (65, 15) is %06x, want the page's white through its transparent canvas", c)
	}
}

// TestHostFault checks that a host function that panics is reported once,
// by name and with where it panicked, and that the calls the dead runtime
// answers with the same fault after are not reported again.
func TestHostFault(t *testing.T) {
	var errs []string
	opt := Options{Error: func(err error) { errs = append(errs, err.Error()) }}
	r, err := Open([]byte(`<!doctype html>`), page.Options{Width: 100, Height: 100}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	f, err := r.vm.NewLentFunction("boom", r.lend("boom", func(wjs.FunctionCall) (wjs.Value, error) {
		var p *page.Page
		return r.val(p.URL()), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	g, err := r.vm.GlobalObject()
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Set("boom", f); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := r.Run("boom", "boom()"); err != nil {
			r.report(err)
		}
	}
	if len(errs) != 2 || !strings.Contains(errs[0], "host function boom panicked") || !strings.Contains(errs[0], "TestHostFault") || !strings.Contains(errs[1], "memory fault") {
		t.Fatalf("reported %d errors, want the panic with its stack then the fault once:\n%s", len(errs), strings.Join(errs, "\n---\n"))
	}
}

// TestWindowPostMessageOptions checks that a window's postMessage reads
// an object as its second argument as the options, moving what their
// transfer holds, and not the object even when it is an array, as Chrome
// does: reCAPTCHA's script, which runs in its worker and its windows
// alike, posts postMessage(data, [port]) meaning a worker's transfer.
func TestWindowPostMessageOptions(t *testing.T) {
	logs(t, `<script>
const got = [];
addEventListener('message', e => {
	got.push(e.data + ':' + e.ports.length);
	if (got.length === 3) console.log(got.join(' '));
});
postMessage('array', [new MessageChannel().port2]);
postMessage('opts', {transfer: [new MessageChannel().port2]});
postMessage('three', '*', [new MessageChannel().port2]);
</script>`, "log: array:0 opts:1 three:1")
}

// TestLinkTargets checks that links and forms navigate the navigable
// their targets choose: the document itself, to a fragment, with
// hashchange and the fragment scrolled to, a javascript: URL run in it,
// an iframe by name, loaded or showing about:blank, as the base target
// names, posted to, the parent from a frame and the top-level window,
// which _blank has too; that a frame's own navigation stays rather than
// going back to its src as the page is laid out again; and that a
// sandboxed frame reaches neither the top-level window nor a new one.
func TestLinkTargets(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	var mu sync.Mutex
	var went []string
	note := func(s string) {
		mu.Lock()
		went = append(went, s)
		mu.Unlock()
	}
	frame := func(name string) []byte {
		return []byte(`<!doctype html><title>` + name + `</title><a id=me href="https://e.test/m.html">me</a> <a id=up href="https://e.test/u.html" target=_parent>up</a>
<a id=top href="https://e.test/t2.html" target=_top>top</a> <a id=blank href="https://e.test/b2.html" target=_blank>blank</a><script>
console.log('loaded', document.title, location.href);
onmessage = e => document.getElementById(e.data).click();
</script>`)
	}
	opt.Fetch = func(req *Request) (*Response, error) {
		if !req.Document {
			return &Response{Status: 404}, nil
		}
		note(req.Method + " " + req.URL + " " + string(req.Body))
		name := strings.TrimSuffix(strings.TrimPrefix(req.URL, "https://e.test/"), ".html")
		return &Response{Body: frame(name)}, nil
	}
	opt.Navigate = func(u string, _ Handling, _ string) { note("navigate " + u) }
	opt.Post = func(u, typ string, body []byte) { note("post " + u) }
	r, err := Open([]byte(`<!doctype html><body style="margin:0"><base target=kid2>
<iframe name=kid src="https://e.test/f.html"></iframe><iframe name=kid2></iframe><iframe name=sb sandbox=allow-scripts src="https://e.test/s.html"></iframe>
<a id=self href="#sec" target=_self>self</a> <a id=js href="javascript:console.log('js',%20location.hash)" target=_self>js</a>
<a id=tokid href="https://e.test/g.html" target=kid>kid</a> <a id=based href="https://e.test/h.html">based</a>
<a id=top href="https://e.test/t.html" target=_top>top</a> <a id=blank href="https://e.test/b.html" target=_blank>blank</a>
<form id=post method=post action="https://e.test/post" target=kid><input name=q value=1></form>
<div id=sec style="margin-top:2000px">sec</div><script>
addEventListener('hashchange', e => console.log('hashchange', e.newURL, scrollY > 1000));
</script>`), page.Options{Width: 300, Height: 100, Scrolled: true, BaseURL: "https://e.test/p.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	pump := func(until string) {
		t.Helper()
		for i := 0; i < 400; i++ {
			if strings.Contains(strings.Join(l.out, "|"), until) {
				return
			}
			r.Frame()
			r.Advance(time.Millisecond)
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("no %q in console:\n%s", until, strings.Join(l.out, "\n"))
	}
	run := func(js string) {
		t.Helper()
		if _, err := r.Run("t", js); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	pump("loaded f https://e.test/f.html")
	pump("loaded s https://e.test/s.html")
	run(`document.getElementById('self').click(); console.log('hash', location.hash, history.length)`)
	pump("hashchange")
	run(`document.getElementById('js').click()`)
	pump("log: js #sec")
	run(`document.getElementById('tokid').click()`)
	pump("loaded g https://e.test/g.html")
	run(`document.getElementById('based').click()`)
	pump("loaded h https://e.test/h.html")
	run(`document.getElementById('post').submit()`)
	pump("loaded post https://e.test/post")
	run(`frames.kid.postMessage('me', '*')`)
	pump("loaded m https://e.test/m.html")
	for range 20 {
		r.Frame()
		r.Advance(time.Millisecond)
	}
	run(`frames.kid.postMessage('up', '*'); frames.sb.postMessage('top', '*'); frames.sb.postMessage('blank', '*')`)
	for range 50 {
		r.Frame()
		r.Advance(time.Millisecond)
	}
	run(`document.getElementById('top').click(); document.getElementById('blank').click()`)
	want := "log: loaded f https://e.test/f.html|log: loaded s https://e.test/s.html|log: hash #sec 2|log: hashchange https://e.test/p.html#sec true|" +
		"log: js #sec|log: loaded g https://e.test/g.html|log: loaded h https://e.test/h.html|log: loaded post https://e.test/post|log: loaded m https://e.test/m.html"
	// The two frames load in the order their documents come.
	out := slices.Clone(l.out)
	if len(out) > 1 {
		slices.Sort(out[:2])
	}
	if got := strings.Join(out, "|"); got != want {
		t.Errorf("console:\n%s\nwant\n%s", got, want)
	}
	mu.Lock()
	defer mu.Unlock()
	// The two frames' documents are fetched at once.
	if len(went) > 1 {
		slices.Sort(went[:2])
	}
	wantWent := "GET https://e.test/f.html |GET https://e.test/s.html |GET https://e.test/g.html |GET https://e.test/h.html |POST https://e.test/post q=1|" +
		"GET https://e.test/m.html |navigate https://e.test/u.html|navigate https://e.test/t.html|navigate https://e.test/b.html"
	if got := strings.Join(went, "|"); got != wantWent {
		t.Errorf("went:\n%s\nwant\n%s", got, wantWent)
	}
}
