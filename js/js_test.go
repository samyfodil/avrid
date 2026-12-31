package js

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/audio"
	"github.com/samyfodil/avrid/gpu"
	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

const style = `<style>body{margin:8px;font:16px sans-serif} button{font:inherit}</style>`

type logger struct {
	t   *testing.T
	out []string
}

func (l *logger) opt() Options {
	return Options{
		Console: func(level, msg string) { l.out = append(l.out, level+": "+msg) },
		Error:   func(err error) { l.t.Errorf("script error: %v", err) },
		// The same in any locale the tests run in.
		Languages: []string{"en-US", "en"},
	}
}

func open(t *testing.T, src string) (*Runtime, *logger) {
	t.Helper()
	l := &logger{t: t}
	r, err := Open([]byte(src), page.Options{Width: 320, Height: 200}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r, l
}

// rendersAs checks that the page, rendered now, looks as html loaded
// statically does.
func rendersAs(t *testing.T, r *Runtime, html string) {
	t.Helper()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	w, h := r.Page().Viewport()
	want, err := page.Load([]byte(html), page.Options{Width: w, Height: h})
	if err != nil {
		t.Fatal(err)
	}
	defer want.Close()
	a, b := r.Page().Image(), want.Image()
	if a.Rect != b.Rect || !bytes.Equal(a.Pix, b.Pix) {
		t.Fatalf("renders unlike %s\nits body: %s", html, r.Page().Body().InnerHTML())
	}
}

func TestScriptBuildsDOM(t *testing.T) {
	r, l := open(t, style+`<body><div id=app></div><script>
const app = document.getElementById('app');
const ul = document.createElement('ul');
for (const s of ['one', 'two', 'three']) {
	const li = document.createElement('li');
	li.textContent = s;
	li.className = 'item';
	ul.appendChild(li);
}
app.append(ul, 'tail');
ul.children[1].style.color = 'red';
ul.lastElementChild.classList.add('last');
document.title = 'built';
console.log('items', document.querySelectorAll('li.item').length, ul.firstChild.nodeName, app.contains(ul));
</script></body>`)
	if got := strings.Join(l.out, "|"); got != "log: items 3 LI true" {
		t.Fatalf("console: %q", got)
	}
	s, _ := r.Page().Body().QuerySelector("script")
	s.Remove()
	rendersAs(t, r, style+`<body><div id=app><ul><li class=item>one</li><li class=item style="color: red;">two</li><li class="item last">three</li></ul>tail</div></body>`)
	if v, err := r.Run("t", "document.title + document.body.firstElementChild.firstElementChild.children.length"); err != nil || v.String() != "built3" {
		t.Fatalf("got %v %v", v, err)
	}
}

func TestEventsBothWays(t *testing.T) {
	r, l := open(t, style+`<body><div id=wrap><button id=b>count: 0</button></div><script>
let n = 0;
const b = document.querySelector('#b');
b.addEventListener('click', e => {
	n++;
	b.textContent = 'count: ' + n;
	console.log(e.type, e.isTrusted, e.target === b, e.currentTarget === b, e.eventPhase, e instanceof MouseEvent, e.clientX > 0);
	document.dispatchEvent(new CustomEvent('counted', { detail: n, bubbles: true }));
});
document.getElementById('wrap').addEventListener('click', e => console.log('wrap', e.target.id, e.eventPhase), true);
window.addEventListener('go', e => { console.log('from go', e.type); e.preventDefault(); });
</script></body>`)
	p := r.Page()
	var counted []int64
	p.Document().AddEventListener("counted", func(e *page.Event) {
		d, err := e.Data.(wjs.Value).Get("detail")
		if err != nil {
			t.Fatal(err)
		}
		n, err := d.ToInteger()
		if err != nil {
			t.Fatal(err)
		}
		counted = append(counted, n)
	}, page.ListenerOptions{})
	b := p.ElementByID("b")
	x, y, w, h, ok := b.Bounds()
	if !ok {
		t.Fatal("no button box")
	}
	p.Click(x+w/2, y+h/2, page.Mods{})
	p.Click(x+w/2, y+h/2, page.Mods{})
	want := "log: wrap b 1|log: click true true true 2 true true|log: wrap b 1|log: click true true true 2 true true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	if len(counted) != 2 || counted[1] != 2 {
		t.Fatalf("Go saw %v", counted)
	}
	if b.Text() != "count: 2" {
		t.Fatalf("button says %q", b.Text())
	}
	l.out = nil
	if p.Window().Dispatch(&page.Event{Type: "go", Cancelable: true}) || l.out[0] != "log: from go go" {
		t.Fatalf("a script did not cancel the Go event: %v", l.out)
	}
	s, _ := p.Body().QuerySelector("script")
	s.Remove()
	// Off b, which would look hovered.
	p.MouseMove(x+w+40, y+h/2, page.Mods{})
	rendersAs(t, r, style+`<body><div id=wrap><button id=b>count: 2</button></div></body>`)
}

func TestStopFromScript(t *testing.T) {
	r, _ := open(t, `<body><p id=p><span id=s>x</span></p><script>
document.getElementById('s').addEventListener('click', e => e.stopPropagation());
</script></body>`)
	p := r.Page()
	reached := false
	p.ElementByID("p").AddEventListener("click", func(*page.Event) { reached = true }, page.ListenerOptions{})
	p.ElementByID("s").Click()
	if reached {
		t.Fatal("stopPropagation in a script did not stop the event")
	}
}

// TestNoscript checks that a page whose scripts run shows nothing of its
// noscript elements.
func TestNoscript(t *testing.T) {
	r, _ := open(t, `<body>a<noscript><iframe src=x></iframe></noscript>b<div><noscript>c</noscript></div>`)
	rendersAs(t, r, `<body>ab<div></div>`)
}

// TestTimeout runs a timer that never ends, which its bound stops, and
// checks the page's scripts run on after it.
func TestTimeout(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	var errs []error
	opt.Error = func(err error) { errs = append(errs, err) }
	opt.Timeout = 200 * time.Millisecond
	r, err := Open([]byte(`<body><script>
setTimeout(() => { for (;;) {} }, 10);
setTimeout(() => { console.log('after'); Promise.resolve().then(() => console.log('micro')); }, 20);
</script></body>`), page.Options{Width: 320, Height: 200}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	start := time.Now()
	r.Advance(50 * time.Millisecond)
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("the endless timer ran %v", d)
	}
	if len(errs) != 1 {
		t.Fatalf("errors %v, want the endless timer's", errs)
	}
	if got := strings.Join(l.out, "|"); got != "log: after|log: micro" {
		t.Fatalf("after the endless timer: %q", got)
	}
}

func TestTimersAndFrames(t *testing.T) {
	r, l := open(t, `<body><script>
setTimeout(() => console.log('t50'), 50);
setTimeout(() => console.log('t10'), 10);
const iv = setInterval(() => { console.log('iv', performance.now()); }, 20);
setTimeout(() => clearInterval(iv), 65);
setTimeout(() => { console.log('t0'); Promise.resolve().then(() => console.log('micro')); }, 0);
requestAnimationFrame(ts => console.log('frame', ts));
queueMicrotask(() => console.log('queued'));
</script></body>`)
	if got := strings.Join(l.out, "|"); got != "log: queued" {
		t.Fatalf("before time moved: %q", got)
	}
	l.out = nil
	r.Advance(100 * time.Millisecond)
	want := "log: t0|log: micro|log: t10|log: iv 20|log: iv 40|log: t50|log: iv 60"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("timers:\n%s\nwant\n%s", got, want)
	}
	if _, ok := r.NextTimer(); ok {
		t.Fatal("a timer is left")
	}
	l.out = nil
	if !r.WantsFrame() {
		t.Fatal("no frame wanted")
	}
	r.Frame()
	if got := strings.Join(l.out, "|"); got != "log: frame 100" {
		t.Fatalf("frame: %q", got)
	}
}

// A page whose heap a collection left grown is due a wake for the
// engine's memory reducer, though it set no timer.
func TestMemoryReducerWakes(t *testing.T) {
	r, _ := open(t, `<script>
globalThis.keep = Array.from({length: 300000}, (_, i) => ({i}));
for (let i = 0; i < 2000000; i++) ({i});
</script>`)
	r.Advance(0)
	d, ok := r.NextTimer()
	if !ok || d > 8*time.Second {
		t.Fatalf("next wake %v %v, want the memory reducer's within 8s", d, ok)
	}
}

func TestTimerNesting(t *testing.T) {
	r, l := open(t, `<body><script>
let n = 0;
const iv = setInterval(() => { console.log(performance.now()); if (++n == 8) clearInterval(iv); }, 1);
</script></body>`)
	r.Advance(time.Second)
	if got, want := strings.Join(l.out, "|"), "log: 1|log: 2|log: 3|log: 4|log: 5|log: 6|log: 10|log: 14"; got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestPass(t *testing.T) {
	r, l := open(t, `<body><script>
setInterval(() => console.log('iv', performance.now()), 10);
setTimeout(() => console.log('t50', performance.now()), 50);
setTimeout(() => console.log('t30', performance.now()), 30);
setTimeout(() => console.log('t200', performance.now()), 200);
</script></body>`)
	r.Advance(5 * time.Millisecond)
	r.Pass(100 * time.Millisecond)
	r.Advance(0)
	r.Advance(10 * time.Millisecond)
	want := "log: iv 105|log: t30 105|log: t50 105|log: iv 115"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestHidden(t *testing.T) {
	r, l := open(t, `<body><script>
document.addEventListener('visibilitychange', () => console.log(document.visibilityState, document.hidden));
requestAnimationFrame(() => console.log('frame'));
setTimeout(() => console.log('timer'), 10);
console.log(document.visibilityState, document.hidden);
</script></body>`)
	r.SetHidden(true)
	r.SetHidden(true)
	if r.WantsFrame() {
		t.Fatal("a hidden page wants a frame")
	}
	r.Advance(20 * time.Millisecond)
	r.SetHidden(false)
	if !r.WantsFrame() {
		t.Fatal("no frame wanted once shown")
	}
	r.Frame()
	want := "log: visible false|log: hidden true|log: timer|log: visible false|log: frame"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestInlineAndDynamicScripts(t *testing.T) {
	var fetched []string
	l := &logger{t: t}
	opt := page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/dir/", Resources: func(u string, _ page.Kind) ([]byte, error) {
		fetched = append(fetched, u)
		return []byte(`console.log('external', document.currentScript.src)`), nil
	}}
	r, err := Open([]byte(`<body><button id=b onclick="console.log('inline', this.id, event.type); return false">b</button><script src=a.js></script><script>
document.addEventListener('DOMContentLoaded', () => console.log('ready', document.readyState));
window.onload = () => console.log('load', document.readyState);
const s = document.createElement('script');
s.textContent = "console.log('dynamic')";
document.body.appendChild(s);
document.body.insertAdjacentHTML('beforeend', '<p>x</p>');
</script></body>`), opt, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Page().ElementByID("b").Click()
	want := "log: external https://x.test/dir/a.js|log: dynamic|log: ready interactive|log: load complete|log: inline b click"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	if len(fetched) != 1 || fetched[0] != "https://x.test/dir/a.js" {
		t.Fatalf("fetched %v", fetched)
	}
}

func TestInlineHandlers(t *testing.T) {
	_, l := open(t, `<body><div id=a onmouseenter="console.log('enter', event.type, this.id)"></div><script>
const a = document.getElementById('a');
console.log(typeof a.onmouseenter, typeof a.onmouseleave);
a.setAttribute('onclick', "console.log('set', this.id)");
a.click();
a.setAttribute('onclick', "console.log('again')");
a.click();
a.removeAttribute('onclick');
a.click();
console.log(a.onclick);
document.body.insertAdjacentHTML('beforeend', '<i id=i onclick="console.log(this.id, event.type)"></i>');
document.getElementById('i').click();
a.dispatchEvent(new MouseEvent('mouseenter'));
</script></body>`)
	want := "log: function object|log: set a|log: again|log: null|log: i click|log: enter mouseenter a"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestPointerEvents(t *testing.T) {
	r, l := open(t, `<body style="margin:0"><div id=a style="width:100px;height:100px"></div><div id=b style="width:100px;height:100px"></div><script>
const a = document.getElementById('a');
const types = ['pointerover', 'pointerenter', 'pointerdown', 'pointermove', 'pointerup', 'pointerout', 'pointerleave', 'gotpointercapture', 'lostpointercapture', 'mouseover', 'mouseenter', 'mousedown', 'mousemove', 'mouseup', 'mouseout', 'mouseleave', 'click'];
for (const t of types) for (const id of ['a', 'b']) document.getElementById(id).addEventListener(t, e => {
	console.log(id, e.type, e.constructor.name, e.pointerId, e.button, e.buttons, e.clientY, a.hasPointerCapture(1));
	if (e.type === 'pointerdown' && id === 'a') a.setPointerCapture(e.pointerId);
	if (e.type === 'pointerdown' && id === 'b') e.preventDefault();
});
</script></body>`)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	p, m := r.Page(), page.Mods{}
	p.MouseMove(50, 50, m)
	p.MouseDown(50, 50, 0, 1, m)
	p.MouseMove(50, 150, m)
	p.MouseUp(50, 150, 0, m)
	p.MouseMove(50, 160, m)
	p.MouseDown(50, 160, 0, 1, m)
	p.MouseMove(50, 170, m)
	p.MouseUp(50, 170, 0, m)
	// As Chrome logs it.
	want := `a pointerover PointerEvent 1 -1 0 50 false
a pointerenter PointerEvent 1 -1 0 50 false
a mouseover MouseEvent undefined 0 0 50 false
a mouseenter MouseEvent undefined 0 0 50 false
a pointermove PointerEvent 1 -1 0 50 false
a mousemove MouseEvent undefined 0 0 50 false
a pointerdown PointerEvent 1 0 1 50 false
a mousedown MouseEvent undefined 0 1 50 true
a gotpointercapture PointerEvent 1 -1 1 150 true
a pointermove PointerEvent 1 -1 1 150 true
a mousemove MouseEvent undefined 0 1 150 true
a pointerup PointerEvent 1 0 0 150 true
a mouseup MouseEvent undefined 0 0 150 true
a lostpointercapture PointerEvent 1 0 0 150 false
a click PointerEvent 1 0 0 150 false
a pointerout PointerEvent 1 0 0 150 false
a pointerleave PointerEvent 1 0 0 150 false
b pointerover PointerEvent 1 0 0 150 false
b pointerenter PointerEvent 1 0 0 150 false
a mouseout MouseEvent undefined 0 0 150 false
a mouseleave MouseEvent undefined 0 0 150 false
b mouseover MouseEvent undefined 0 0 150 false
b mouseenter MouseEvent undefined 0 0 150 false
b pointermove PointerEvent 1 -1 0 160 false
b mousemove MouseEvent undefined 0 0 160 false
b pointerdown PointerEvent 1 0 1 160 false
b pointermove PointerEvent 1 -1 1 170 false
b pointerup PointerEvent 1 0 0 170 false
b click PointerEvent 1 0 0 170 false`
	got := strings.ReplaceAll(strings.Join(l.out, "\n"), "log: ", "")
	if got != want {
		t.Fatalf("events:\n%s\nwant\n%s", got, want)
	}
}

// TestDragOut hands a drag of the page's out of its window, as it leaves
// for another program: dragleave where it was over, no mouse input
// while out, the window system's drags over the window moving it again,
// and dragend with the effect the drop that ended it took.
func TestDragOut(t *testing.T) {
	r, l := open(t, `<body style="margin:0"><div id=s draggable=true style="width:100px;height:50px;background:red">drag</div><div id=t style="width:100px;height:100px;background:blue"></div><script>
for (const id of ['s', 't']) for (const ty of ['mouseup', 'click', 'dragstart', 'dragenter', 'dragleave', 'dragover', 'drop', 'dragend']) document.getElementById(id).addEventListener(ty, e => {
	const d = e.dataTransfer;
	console.log(id, e.type, d ? [d.effectAllowed, d.dropEffect, d.types.join('+')].join(' ') : '');
	if (e.type === 'dragstart') { d.setData('text/plain', 'hello'); d.setData('text/uri-list', 'https://a.test/'); d.setData('x-custom', 'c'); d.effectAllowed = 'copyMove'; }
	if (id === 't' && (e.type === 'dragover' || e.type === 'dragenter')) e.preventDefault();
});
</script></body>`)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	p, m := r.Page(), page.Mods{}
	p.MouseMove(50, 25, m)
	p.MouseDown(50, 25, 0, 1, m)
	p.MouseMove(50, 40, m)
	p.MouseMove(50, 80, m)
	var items []page.DragItem
	var allowed string
	if p.DragOut(func(its []page.DragItem, _ []string, a string) error { return errors.New("no") }) {
		t.Fatal("a drag the window system refused is out")
	}
	if !p.DragOut(func(its []page.DragItem, _ []string, a string) error { items, allowed = its, a; return nil }) {
		t.Fatal("the drag was not handed out")
	}
	if p.DragOut(func([]page.DragItem, []string, string) error { return nil }) {
		t.Fatal("a drag out was handed out again")
	}
	if want := []page.DragItem{{Type: "text/plain", Data: "hello"}, {Type: "text/uri-list", Data: "https://a.test/"}}; !reflect.DeepEqual(items, want) || allowed != "copyMove" {
		t.Errorf("handed out %v %s", items, allowed)
	}
	p.MouseMove(50, 90, m)
	p.MouseUp(50, 90, 0, m)
	p.DragIn(50, 70, nil, nil, m)
	p.DragIn(50, 75, nil, nil, m)
	p.DropIn(50, 75, nil, nil, m)
	p.DragIn(50, 75, nil, nil, m)
	p.DragInLeave()
	p.DragOutEnd("copy")
	p.DragOutEnd("move")
	r.Advance(10 * time.Millisecond)
	want := []string{
		"log: s dragstart uninitialized none ",
		"log: s dragenter copyMove none text/plain+text/uri-list+x-custom",
		"log: s dragover copyMove none text/plain+text/uri-list+x-custom",
		"log: t dragenter copyMove none text/plain+text/uri-list+x-custom",
		"log: s dragleave copyMove none text/plain+text/uri-list+x-custom",
		"log: t dragleave copyMove none text/plain+text/uri-list+x-custom",
		"log: t dragenter copyMove none text/plain+text/uri-list+x-custom",
		"log: t dragover copyMove none text/plain+text/uri-list+x-custom",
		"log: t dragover copyMove none text/plain+text/uri-list+x-custom",
		"log: t drop copyMove none text/plain+text/uri-list+x-custom",
		"log: t dragenter copyMove none text/plain+text/uri-list+x-custom",
		"log: t dragleave copyMove none text/plain+text/uri-list+x-custom",
		"log: s dragend copyMove copy text/plain+text/uri-list+x-custom",
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("console:\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

func TestDragAndDrop(t *testing.T) {
	r, l := open(t, `<body style="margin:0"><div id=s draggable=true style="width:100px;height:50px;background:red">drag</div><div id=t style="width:100px;height:100px;background:blue"></div><div id=u style="width:100px;height:100px;background:green"></div><script>
const types = ['pointerdown', 'pointermove', 'pointerup', 'pointercancel', 'pointerout', 'pointerleave', 'mousedown', 'mousemove', 'mouseup', 'click', 'dragstart', 'drag', 'dragenter', 'dragleave', 'dragover', 'drop', 'dragend', 'mouseover', 'mouseout'];
for (const id of ['s', 't', 'u']) for (const ty of types) document.getElementById(id).addEventListener(ty, e => {
	const d = e.dataTransfer;
	console.log(id, e.type, e.constructor.name, e.clientX, e.clientY, e.button, e.buttons, d ? [d.effectAllowed, d.dropEffect, d.types.join('+'), JSON.stringify(d.getData('text/plain'))].join(' ') : '', e.relatedTarget ? e.relatedTarget.id : '');
	if (e.type === 'dragstart') { d.setData('text/plain', 'hello'); d.effectAllowed = 'move'; }
	if (id === 't' && (e.type === 'dragover' || e.type === 'dragenter')) e.preventDefault();
	if (e.type === 'drop') e.preventDefault();
});
</script></body>`)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	p, m := r.Page(), page.Mods{}
	p.MouseMove(50, 25, m)
	p.MouseDown(50, 25, 0, 1, m)
	for _, y := range []float64{26, 40, 80, 180, 100} {
		x := 50.0
		if y == 26 {
			x = 52
		}
		p.MouseMove(x, y, m)
	}
	p.MouseUp(50, 100, 0, m)
	// As Chrome logs it.
	want := `s mouseover MouseEvent 50 25 0 0
s pointermove PointerEvent 50 25 -1 0
s mousemove MouseEvent 50 25 0 0
s pointerdown PointerEvent 50 25 0 1
s mousedown MouseEvent 50 25 0 1
s pointermove PointerEvent 52 26 -1 1
s mousemove MouseEvent 52 26 0 1
s pointermove PointerEvent 50 40 -1 1
s mousemove MouseEvent 50 40 0 1
s dragstart DragEvent 50 25 0 1 uninitialized none  ""
s pointercancel PointerEvent 0 0 0 0
s drag DragEvent 50 40 0 1 move none text/plain ""
s dragenter DragEvent 50 40 0 1 move none text/plain ""
s dragover DragEvent 50 40 0 1 move none text/plain ""
s drag DragEvent 50 80 0 1 move none text/plain ""
t dragenter DragEvent 50 80 0 1 move none text/plain "" s
s dragleave DragEvent 50 80 0 1 move none text/plain "" t
s drag DragEvent 50 180 0 1 move none text/plain ""
u dragenter DragEvent 50 180 0 1 move none text/plain "" t
t dragleave DragEvent 50 180 0 1 move none text/plain "" u
s drag DragEvent 50 100 0 1 move none text/plain ""
t dragenter DragEvent 50 100 0 1 move none text/plain "" u
u dragleave DragEvent 50 100 0 1 move none text/plain "" t
t drop DragEvent 50 100 0 1 move none text/plain "hello"
s dragend DragEvent 50 100 0 0 move move text/plain ""`
	var got []string
	for _, s := range l.out {
		got = append(got, strings.TrimRight(strings.TrimPrefix(s, "log: "), " "))
	}
	if g := strings.Join(got, "\n"); g != want {
		t.Fatalf("events:\n%s\nwant\n%s", g, want)
	}
}

func TestDataTransfer(t *testing.T) {
	_, l := open(t, `<script>
const d = new DataTransfer();
d.setData('Text', 'a'); d.setData('URL', '#c\nhttp://x/\nhttp://y/');
console.log(d.types.join(','), d.getData('text/plain'), d.getData('url'), d.dropEffect, d.effectAllowed, d.items.length, d.files.length, String(d), String(d.files));
d.dropEffect = 'copy'; d.effectAllowed = 'copyMove'; d.clearData('text');
console.log(d.dropEffect, d.effectAllowed, d.types.join(','), typeof DragEvent, String(new DragEvent('drop').dataTransfer), new DragEvent('drop', {dataTransfer: d}).dataTransfer === d);
try { new FileList(); } catch (e) { console.log(e.name); }
</script>`)
	// As Chrome logs it.
	want := "log: text/plain,text/uri-list a http://x/ none none 2 0 [object DataTransfer] [object FileList]|log: none none text/uri-list function null true|log: TypeError"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestFileInput(t *testing.T) {
	r, l := open(t, `<body style="margin:0"><div id=z style="width:100px;height:100px">zone</div><input id=i type=file accept="image/*,.txt" style="display:none"><script>
const i = document.getElementById('i');
i.click();
console.log('init', i.files.length, i.files === i.files, JSON.stringify(i.value), String(i.files), i.files.item(0));
document.getElementById('z').addEventListener('click', () => i.click());
for (const t of ['input', 'change', 'cancel']) i.addEventListener(t, e => {
	const f = i.files[0];
	console.log(t, e.bubbles, e.composed, e.isTrusted, e.constructor.name, i.files.length, i.value, f && [f.name, f.type, f.size, f.lastModified, f instanceof File].join(' '));
	if (t === 'change') {
		const r = new FileReader();
		r.onload = () => console.log('read', r.result);
		r.readAsDataURL(f);
		try { i.value = 'x'; } catch (e) { console.log(e.name); }
		i.value = '';
		console.log('cleared', i.files.length, JSON.stringify(i.value));
	}
});
</script></body>`)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	p, m := r.Page(), page.Mods{}
	var picks []string
	var in page.Node
	p.OnPickFiles(func(n page.Node, accept string, multiple bool) bool {
		in = n
		picks = append(picks, fmt.Sprint(accept, " ", multiple))
		return true
	})
	p.MouseMove(50, 50, m)
	p.MouseDown(50, 50, 0, 1, m)
	p.MouseUp(50, 50, 0, m)
	if in.IsZero() {
		t.Fatal("no files asked for")
	}
	in.SetFiles([]page.File{{Name: "pick.txt", Type: "text/plain", Data: []byte("ab\n"), Modified: time.UnixMilli(1767323045000)}}, true)
	r.Advance(10 * time.Millisecond)
	if got := strings.Join(picks, "|"); got != "image/*,.txt false" {
		t.Fatalf("picks %q", got)
	}
	// As Chrome logs it.
	want := `init 0 true "" [object FileList] null
input true true true Event 1 C:\fakepath\pick.txt pick.txt text/plain 3 1767323045000 true
change true false true Event 1 C:\fakepath\pick.txt pick.txt text/plain 3 1767323045000 true
InvalidStateError
cleared 0 ""
read data:text/plain;base64,YWIK`
	if got := strings.ReplaceAll(strings.Join(l.out, "\n"), "log: ", ""); got != want {
		t.Fatalf("events:\n%s\nwant\n%s", got, want)
	}
}

func TestFileReader(t *testing.T) {
	r, l := open(t, `<script>
const log = (...a) => console.log(a.join(' '));
const f = new File(['hi'], 'a.txt', {type: 'Text/Plain'});
const r = new FileReader();
for (const t of ['loadstart', 'progress', 'load', 'loadend', 'abort', 'error']) r.addEventListener(t, e => log(t, e.constructor.name, r.readyState, String(r.result), e.lengthComputable, e.loaded, e.total));
r.onload = e => log('onload', e.target === r);
log('start', r.readyState, String(r.result), String(r.error), FileReader.DONE, r.LOADING, String(r));
r.readAsDataURL(f);
log('sync', r.readyState, String(r.result));
try { r.readAsText(f); } catch (e) { log('busy', e.name, e.message); }
try { new FileReader().readAsText('x'); } catch (e) { log('bad', e.name, e.message); }
const rd = (parts, how, label, opt) => new Promise(res => { const q = new FileReader(); q.onloadend = () => res(q.result); q[how](new Blob(parts, opt), label); });
setTimeout(async () => {
	log('empty', await rd([], 'readAsDataURL'));
	log('notype', await rd(['ab'], 'readAsDataURL'));
	log('svg', await rd(['ab'], 'readAsDataURL', undefined, {type: 'image/svg+xml;charset=utf-8'}));
	const t = await rd([new Uint8Array([0xef, 0xbb, 0xbf, 0x68, 0x69, 0xc3, 0xa9])], 'readAsText');
	log('bom', t.length, t.charCodeAt(2));
	const u = await rd([new Uint8Array([0xff, 0xfe, 0x68, 0, 0x69, 0])], 'readAsText', 'utf-8');
	log('utf16bom', u.length, u);
	const v = await rd([new Uint8Array([0x68, 0xe9])], 'readAsText', 'bogus');
	log('bogus', v.length, v.charCodeAt(1));
	const w = await rd([new Uint8Array([0x68, 0xe9])], 'readAsText', 'latin1');
	log('latin1', w.length, w.charCodeAt(1));
	const b = await rd([new Uint8Array([0x68, 0xe9])], 'readAsBinaryString');
	log('bin', b.length, b.charCodeAt(1));
	const a = await rd(['abc'], 'readAsArrayBuffer');
	log('buf', a.byteLength, a.constructor.name);
	const q6 = new FileReader();
	for (const t of ['loadstart', 'abort', 'loadend', 'load']) q6.addEventListener(t, () => log('q6', t, q6.readyState, String(q6.result)));
	q6.readAsText(f); q6.abort(); log('q6 after', q6.readyState, String(q6.result));
}, 50);
</script>`)
	r.Advance(time.Second)
	// As Chrome logs it.
	want := `start 0 null null 2 1 [object FileReader]
sync 1 null
busy InvalidStateError Failed to execute 'readAsText' on 'FileReader': The object is already busy reading Blobs.
bad TypeError Failed to execute 'readAsText' on 'FileReader': parameter 1 is not of type 'Blob'.
loadstart ProgressEvent 1 null true 0 2
progress ProgressEvent 1 null true 2 2
load ProgressEvent 2 data:text/plain;base64,aGk= true 2 2
onload true
loadend ProgressEvent 2 data:text/plain;base64,aGk= true 2 2
empty data:application/octet-stream;base64,
notype data:application/octet-stream;base64,YWI=
svg data:image/svg+xml;charset=utf-8;base64,YWI=
bom 3 233
utf16bom 2 hi
bogus 2 65533
latin1 2 233
bin 2 233
buf 3 ArrayBuffer
q6 abort 2 null
q6 loadend 2 null
q6 after 2 null`
	if got := strings.ReplaceAll(strings.Join(l.out, "\n"), "log: ", ""); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestTransitions(t *testing.T) {
	r, _ := open(t, `<style>:root { --d: 1s } #b { transition-property: all; transition-duration: var(--d); transition-timing-function: linear }</style>
<div id=a style="position:absolute; left:0px; width:10px; height:10px; transition: left 1s linear, opacity 2s"></div>
<div id=b style="width:100px; height:10px; background-color: rgb(0, 0, 0)"></div>
<div id=c style="width:100px; height:10px; transition: width 1s"></div>`)
	at := func(js string) string {
		t.Helper()
		v, err := r.Run("t", js)
		if err != nil {
			t.Fatal(err)
		}
		return v.String()
	}
	frame := func(d time.Duration) {
		t.Helper()
		r.Advance(d)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	frame(0)
	at(`document.getElementById('a').style.left = '100px'; document.getElementById('b').style.width = '200px';
		document.getElementById('b').style.backgroundColor = 'rgb(200, 100, 0)'; document.getElementById('c').style.width = 'auto'`)
	frame(10 * time.Millisecond)
	frame(500 * time.Millisecond)
	cs := `[...'abc'].map(id => { const s = getComputedStyle(document.getElementById(id)); return [s.left, s.width, s.backgroundColor].join(' ') }).join('|')`
	if got, want := at(cs), "50px 10px rgba(0, 0, 0, 0)|auto 150px rgb(100, 50, 0)|auto 304px rgba(0, 0, 0, 0)"; got != want {
		t.Errorf("halfway: %s, want %s", got, want)
	}
	frame(600 * time.Millisecond)
	if got, want := at(cs), "100px 10px rgba(0, 0, 0, 0)|auto 200px rgb(200, 100, 0)|auto 304px rgba(0, 0, 0, 0)"; got != want {
		t.Errorf("done: %s, want %s", got, want)
	}
	if r.Page().Animating() {
		t.Error("still animating")
	}
	// Of siblings styled alike, from the style cache or one another, the
	// one whose class changes transitions.
	at(`document.body.insertAdjacentHTML('beforeend', '<style>.x { transition: opacity 1s linear } .x.on { opacity: 0 }</style><p class=x>1</p><p class=x>2</p><p class=x>3</p>')`)
	frame(10 * time.Millisecond)
	frame(10 * time.Millisecond)
	at(`document.querySelectorAll('.x')[1].classList.add('on')`)
	frame(10 * time.Millisecond)
	frame(500 * time.Millisecond)
	if got := at(`[...document.querySelectorAll('.x')].map(e => getComputedStyle(e).opacity).join(' ')`); got != "1 0.5 1" {
		t.Errorf("siblings: %s", got)
	}
	frame(600 * time.Millisecond)
	// A change a script reads back at once starts from the next frame.
	if got := at(`const a = document.getElementById('a'); a.style.left = '0px'; getComputedStyle(a).left`); got != "100px" {
		t.Errorf("read back: %s", got)
	}
	frame(100 * time.Millisecond)
	frame(500 * time.Millisecond)
	if got := at(`getComputedStyle(document.getElementById('a')).left`); got != "50px" {
		t.Errorf("from the next frame: %s", got)
	}
}

func TestCheckVisibility(t *testing.T) {
	_, l := open(t, `<body><div id=a>a</div><div style="display:none"><p id=b>b</p></div><div id=c style="display:contents"><span id=d>d</span></div>
<div style="opacity:0"><p id=e>e</p></div><div style="visibility:hidden"><p id=f>f</p><p id=g style="visibility:visible">g</p></div>
<svg><rect id=i width=10 height=10></rect></svg><span id=j></span><script>
const out = [];
for (const id of 'abcdefgij') {
	const el = document.getElementById(id);
	out.push(id + ':' + [el.checkVisibility(), el.checkVisibility({checkOpacity: true}), el.checkVisibility({opacityProperty: true}), el.checkVisibility({checkVisibilityCSS: true}), el.checkVisibility({visibilityProperty: true}), el.checkVisibility({contentVisibilityAuto: true})].map(Number).join(''));
}
const x = document.createElement('div');
out.push('detached:' + Number(x.checkVisibility()), typeof Element.prototype.checkVisibility);
console.log(out.join(' '));
</script></body>`)
	// As Chrome logs it.
	want := "log: a:111111 b:000000 c:000000 d:111111 e:100111 f:111001 g:111111 i:111111 j:111111 detached:0 function"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestContentVisibility checks the sizes of boxes whose contents
// content-visibility skips and of what is in them, which a script still
// finds laid out, that auto shows the contents of a box near the viewport
// from the first frame, as it is scrolled to and away, a box away taking
// the size it last had, the contentvisibilityautostatechange events that
// say so, checkVisibility with contentVisibilityAuto, and the computed
// values, as Chrome logs them all.
func TestContentVisibility(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<!DOCTYPE html><style>body{margin:8px;width:300px} div{border:2px solid red}</style>
<div id=h style="content-visibility:hidden"><p id=hp style="height:50px;margin:0">inner</p></div>
<div id=hi style="content-visibility:hidden;contain-intrinsic-size:100px 40px;width:max-content"><p id=hip>x</p></div>
<div id=ha style="content-visibility:hidden;contain-intrinsic-size:auto 30px"><p>x</p></div>
<div id=hh style="content-visibility:hidden;height:60px"><p id=hhp style="height:50px;margin:0">inner</p></div>
<div id=on style="content-visibility:auto"><p id=onp style="height:20px;margin:0">on</p></div>
<div style="height:3000px"></div>
<div id=off style="content-visibility:auto"><p id=offp style="height:20px;margin:0">off</p></div>
<div id=offi style="content-visibility:auto;contain-intrinsic-size:auto 77px"><p id=offip style="height:20px;margin:0">off</p></div>
<script>
const $ = id => document.getElementById(id);
const r = id => { const b = $(id).getBoundingClientRect(); return id + ':' + [b.x, b.y, b.width, b.height, $(id).offsetHeight].join(','); };
const cv = id => id + ':' + [$(id).checkVisibility(), $(id).checkVisibility({contentVisibilityAuto: true})].map(Number).join('');
const cs = id => { const s = getComputedStyle($(id)); return id + ':' + [s.contentVisibility, s.containIntrinsicSize, s.containIntrinsicWidth, s.containIntrinsicHeight].join('|'); };
const log = (what, ids, vis) => console.log(what, ids.map(r).concat(vis.map(cv)).join(' '));
log('parsed', ['h', 'hp', 'hi', 'hip', 'ha', 'on', 'onp', 'off', 'offp', 'offi'], ['h', 'hp', 'on', 'onp']);
console.log(['h', 'hi', 'ha', 'on', 'offi'].map(cs).join(' '), document.elementFromPoint(20, 120).id);
for (const id of ['on', 'off', 'offi']) $(id).addEventListener('contentvisibilityautostatechange', e => console.log('event', id, e.skipped, e.constructor.name, e.bubbles, e.cancelable));
requestAnimationFrame(() => requestAnimationFrame(() => {
	log('framed', ['on', 'off', 'offi'], ['onp', 'offp']);
	scrollTo(0, 2500);
	requestAnimationFrame(() => requestAnimationFrame(() => {
		log('scrolled', ['on', 'off', 'offi'], ['onp', 'offp']);
		scrollTo(0, 0);
		requestAnimationFrame(() => requestAnimationFrame(() => log('back', ['on', 'off', 'offi'], ['onp', 'offp'])));
	}));
}));
</script>`), page.Options{Width: 785, Height: 513, Scrolled: true}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 8 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	want := `log: parsed h:8,8,300,4,4 hp:10,10,296,50,50 hi:8,12,104,44,44 hip:10,30,100,18,18 ha:8,56,300,34,34 on:8,154,300,4,4 onp:10,156,296,20,20 off:8,3162,300,4,4 offp:10,3164,296,20,20 offi:8,3166,300,81,81 h:11 hp:00 on:11 onp:10
log: h:hidden|none|none|none hi:hidden|100px 40px|100px|40px ha:hidden|auto 30px|auto 30px|auto 30px on:auto|auto none|auto none|auto none offi:auto|auto 77px|auto 77px|auto 77px hh
log: event on false ContentVisibilityAutoStateChangeEvent true true
log: event off true ContentVisibilityAutoStateChangeEvent true true
log: event offi true ContentVisibilityAutoStateChangeEvent true true
log: framed on:8,154,300,24,24 off:8,3182,300,4,4 offi:8,3186,300,81,81 onp:11 offp:10
log: event on true ContentVisibilityAutoStateChangeEvent true true
log: event off false ContentVisibilityAutoStateChangeEvent true true
log: event offi false ContentVisibilityAutoStateChangeEvent true true
log: scrolled on:8,-2346,300,24,24 off:8,682,300,24,24 offi:8,706,300,24,24 onp:10 offp:11
log: event on false ContentVisibilityAutoStateChangeEvent true true
log: event off true ContentVisibilityAutoStateChangeEvent true true
log: event offi true ContentVisibilityAutoStateChangeEvent true true
log: back on:8,154,300,24,24 off:8,3182,300,24,24 offi:8,3206,300,24,24 onp:11 offp:10`
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestContentVisibilityNear checks which boxes with content-visibility:
// auto lay out their contents, those within one and a half times the
// viewport's size of it and of the box scrolling them, as the page and
// that box are scrolled, as Chrome finds them.
func TestContentVisibilityNear(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{`<!DOCTYPE html><style>body{margin:0} #s{height:200px;overflow:auto;width:300px} .i{content-visibility:auto;contain-intrinsic-size:auto 100px} .i p{height:100px;margin:0}</style>
<div id=s></div>
<script>
const s = document.getElementById('s');
for (let i = 0; i < 20; i++) s.insertAdjacentHTML('beforeend', '<div class=i><p>' + i + '</p></div>');
const skipped = () => [...s.children].map(c => Number(!c.firstChild.checkVisibility({contentVisibilityAuto: true}))).join('');
requestAnimationFrame(() => requestAnimationFrame(() => {
	console.log('start', skipped());
	s.scrollTop = 1000;
	requestAnimationFrame(() => requestAnimationFrame(() => console.log('scrolled', skipped(), s.scrollTop))); setTimeout(() => console.log('later', skipped(), innerHeight), 500);
}));
</script>`, "log: start 00000000001111111111|log: scrolled 11000000000000000000 1000|log: later 11000000000000000000 513"},
		{`<!DOCTYPE html><style>body{margin:0} .i{content-visibility:auto;contain-intrinsic-size:auto 100px;height:100px} .i p{height:100px;margin:0}</style>
<div id=s></div>
<div style="position:absolute;left:1300px;top:0" class=i id=x><p>x</p></div>
<div style="position:absolute;left:1600px;top:0" class=i id=y><p>y</p></div>
<script>
const s = document.getElementById('s');
for (let i = 0; i < 30; i++) s.insertAdjacentHTML('beforeend', '<div class=i><p>' + i + '</p></div>');
const skipped = () => [...s.children].map(c => Number(!c.firstChild.checkVisibility({contentVisibilityAuto: true}))).join('') + ' x' + Number(!document.querySelector('#x p').checkVisibility({contentVisibilityAuto: true})) + ' y' + Number(!document.querySelector('#y p').checkVisibility({contentVisibilityAuto: true}));
requestAnimationFrame(() => requestAnimationFrame(() => {
	console.log('start', skipped(), innerWidth, innerHeight);
	scrollTo(0, 1000);
	setTimeout(() => console.log('later', skipped(), scrollY), 500);
}));
</script>`, "log: start 000000000000011111111111111111 x0 y0 800 513|log: later 110000000000000000000001111111 x1 y1 1000"},
	} {
		l := &logger{t: t}
		r, err := Open([]byte(c.src), page.Options{Width: 800, Height: 513, Scrolled: true}, l.opt())
		if err != nil {
			t.Fatal(err)
		}
		for range 40 {
			r.Advance(16 * time.Millisecond)
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		r.Close()
		if got := strings.Join(l.out, "|"); got != c.want {
			t.Errorf("console:\n%s\nwant\n%s", got, c.want)
		}
	}
}

func TestDOMParser(t *testing.T) {
	_, l := open(t, `<!DOCTYPE html><html><body><script>
const out = [];
const d = new DOMParser().parseFromString('<p id=a>x<b>y</b></p><script>window.ran=1<\/script>', 'text/html');
out.push(d.nodeType, d === document, d.body.innerHTML, d.getElementById('a').textContent, d.readyState, d.defaultView, typeof window.ran, d.compatMode, d.documentElement.localName, d.head.childNodes.length);
out.push(d.getElementById('a').ownerDocument === d, document.body.ownerDocument === document);
const x = new DOMParser().parseFromString('<root><item k="1">t</item></root>', 'application/xml');
out.push(x.documentElement.nodeName.toLowerCase(), x.documentElement.firstChild.getAttribute('k'));
try { new DOMParser().parseFromString('', 'text/plain'); } catch (e) { out.push(e.name); }
const h = document.implementation.createHTMLDocument('T');
out.push(h.title, h.URL, h.body.childNodes.length, h.doctype && h.doctype.name, h.querySelector('title').textContent);
const e = h.createElement('div'); e.innerHTML = '<i>q</i>'; h.body.appendChild(e);
out.push(h.body.innerHTML, document.querySelector('i'));
out.push(new XMLSerializer().serializeToString(d.getElementById('a')), String(new DOMParser()), String(document.implementation));
out.push(document.implementation === document.implementation, typeof DOMImplementation, document.implementation.hasFeature());
console.log(out.join('|'));
</script></body></html>`)
	// As Chrome logs it.
	want := "log: 9|false|<p id=\"a\">x<b>y</b></p><script>window.ran=1</script>|xy|complete||undefined|BackCompat|html|0|true|true|root|1|TypeError|T|about:blank|0|html|T|<div><i>q</i></div>||<p xmlns=\"http://www.w3.org/1999/xhtml\" id=\"a\">x<b>y</b></p>|[object DOMParser]|[object DOMImplementation]|true|function|true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestDropFiles(t *testing.T) {
	r, l := open(t, `<style>body { margin: 0 } #z { width: 200px; height: 200px; background: #ccc } #n { width: 200px; height: 100px }</style>
<div id=z></div><div id=n></div><script>
const show = e => { const d = e.dataTransfer; return [e.type, e.target.id, e.isTrusted, JSON.stringify(d.types), d.files.length, d.items.length, [...d.items].map(i => i.kind + '/' + i.type).join(','), d.effectAllowed, d.dropEffect, e.clientX, e.clientY].join(' '); };
for (const t of ['dragenter', 'dragover', 'dragleave', 'drop', 'drag', 'dragstart', 'dragend']) {
	document.addEventListener(t, e => {
		console.log(show(e));
		if (e.target.id === 'z' && (t === 'dragover' || t === 'dragenter')) e.preventDefault();
		if (t === 'drop') {
			e.preventDefault();
			for (const f of e.dataTransfer.files) f.text().then(x => console.log('file', f.name, f.type, f.size, JSON.stringify(x.slice(0, 5)), f instanceof File));
			console.log('item', e.dataTransfer.items[0].kind, e.dataTransfer.items[0].getAsFile()?.name);
		}
	});
}
</script>`)
	p := r.Page()
	mod := time.UnixMilli(1700000000000)
	files := []page.File{{Name: "a.txt", Type: "text/plain", Data: []byte("hello"), Modified: mod}, {Name: "b.png", Type: "image/png", Data: []byte("\x89PNG\r\n"), Modified: mod}}
	p.DragFiles(50, 250, files, page.Mods{})
	p.DragFiles(50, 260, files, page.Mods{})
	p.DragFiles(50, 50, files, page.Mods{})
	p.DragFiles(60, 60, files, page.Mods{})
	p.DropFiles(60, 60, files, page.Mods{})
	r.Advance(10 * time.Millisecond)
	// As Chrome logs it for files dragged in from outside.
	want := []string{
		`log: dragenter n true ["Files"] 0 2 file/text/plain,file/image/png copy none 50 250`,
		`log: dragover n true ["Files"] 0 2 file/text/plain,file/image/png copy none 50 260`,
		`log: dragenter z true ["Files"] 0 2 file/text/plain,file/image/png copy none 50 50`,
		`log: dragleave n true ["Files"] 0 2 file/text/plain,file/image/png copy none 50 50`,
		`log: dragover z true ["Files"] 0 2 file/text/plain,file/image/png copy none 60 60`,
		`log: dragover z true ["Files"] 0 2 file/text/plain,file/image/png copy none 60 60`,
		`log: drop z true ["Files"] 2 2 file/text/plain,file/image/png copy none 60 60`,
		`log: item file a.txt`,
		`log: file a.txt text/plain 5 "hello" true`,
		"log: file b.png image/png 6 \"\ufffdPNG\\r\" true",
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("console:\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
	l.out = nil
	p.DragFiles(50, 50, files[:1], page.Mods{})
	p.DragFilesLeave()
	p.DragFiles(50, 260, files[:1], page.Mods{})
	p.DropFiles(50, 260, files[:1], page.Mods{})
	want = []string{
		`log: dragenter z true ["Files"] 0 1 file/text/plain copy none 50 50`,
		`log: dragleave z true ["Files"] 0 1 file/text/plain copy none 50 50`,
		`log: dragenter n true ["Files"] 0 1 file/text/plain copy none 50 260`,
		`log: dragover n true ["Files"] 0 1 file/text/plain copy none 50 260`,
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("console:\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

// TestDropData drops data from another program, a link with its text
// and HTML, on content that takes it, and text on a textarea, which puts
// it at the point; as Chrome 143 logs drags given it through
// Input.dispatchDragEvent.
func TestDropData(t *testing.T) {
	r, l := open(t, `<style>body { margin: 0 } #z { width: 200px; height: 100px; background: #ccc } textarea { display: block; width: 200px; height: 50px; margin: 0; border: 0; padding: 0 }</style>
<div id=z></div><textarea id=t></textarea><script>
const show = e => { const d = e.dataTransfer; return [e.type, e.target.id, JSON.stringify(d.types), d.files.length, d.items.length, [...d.items].map(i => i.kind + '/' + i.type).join(','), d.effectAllowed, d.dropEffect, JSON.stringify(d.getData('text/plain')), JSON.stringify(d.getData('text/uri-list')), JSON.stringify(d.getData('URL')), JSON.stringify(d.getData('text/html'))].join(' '); };
for (const t of ['dragenter', 'dragover', 'drop', 'dragleave']) document.addEventListener(t, e => { console.log(show(e)); if (e.target.id === 'z' && t !== 'dragleave') e.preventDefault(); });
document.getElementById('t').addEventListener('input', e => console.log('input', e.inputType, JSON.stringify(e.target.value)));
</script>`)
	p := r.Page()
	link := []page.DragItem{{Type: "text/plain", Data: "Example"}, {Type: "text/uri-list", Data: "https://example.com/"}, {Type: "text/html", Data: "<a href=x>Example</a>"}}
	p.DragIn(50, 50, link, nil, page.Mods{})
	p.DragIn(60, 60, link, nil, page.Mods{})
	p.DropIn(60, 60, link, nil, page.Mods{})
	text := []page.DragItem{{Type: "text/plain", Data: "typed"}}
	p.DragIn(50, 120, text, nil, page.Mods{})
	p.DragIn(50, 125, text, nil, page.Mods{})
	p.DropIn(50, 125, text, nil, page.Mods{})
	r.Advance(10 * time.Millisecond)
	want := []string{
		`log: dragenter z ["text/plain","text/uri-list","text/html"] 0 3 string/text/plain,string/text/uri-list,string/text/html copy none "" "" "" ""`,
		`log: dragover z ["text/plain","text/uri-list","text/html"] 0 3 string/text/plain,string/text/uri-list,string/text/html copy none "" "" "" ""`,
		`log: dragover z ["text/plain","text/uri-list","text/html"] 0 3 string/text/plain,string/text/uri-list,string/text/html copy none "" "" "" ""`,
		`log: drop z ["text/plain","text/uri-list","text/html"] 0 3 string/text/plain,string/text/uri-list,string/text/html copy none "Example" "https://example.com/" "https://example.com/" "<a href=x>Example</a>"`,
		`log: dragenter t ["text/plain"] 0 1 string/text/plain copy none "" "" "" ""`,
		`log: dragover t ["text/plain"] 0 1 string/text/plain copy none "" "" "" ""`,
		`log: dragover t ["text/plain"] 0 1 string/text/plain copy none "" "" "" ""`,
		`log: drop t ["text/plain"] 0 1 string/text/plain copy none "typed" "" "" ""`,
		`log: input insertFromDrop "typed"`,
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("console:\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

// TestDropFilesInput drops files from outside on file inputs: one that
// takes them all gets them, as files picked for it, firing input and
// change, or cancel for the same files; one disabled or without multiple
// for more than one gets dragleave in place of drop; and accept does not
// keep a file out, a canceled drop keeps it, and a label does not take
// them for its control.
func TestDropFilesInput(t *testing.T) {
	r, _ := open(t, `<style>body { margin: 0 } input, div, label { display: block; width: 200px; height: 20px; margin: 0 }</style>
<input type=file id=one><input type=file id=multi multiple><input type=file id=dis disabled><input type=file id=acc accept=".png">
<input type=file id=can><div id=zone>zone</div><label id=lab for=one>label</label><script>
var log = [];
for (const t of ['dragenter', 'dragover', 'dragleave', 'drop', 'input', 'change', 'cancel', 'click']) document.addEventListener(t, e => {
	log.push(t + '@' + (e.target.id || e.target.nodeName) + (e.dataTransfer ? ' ' + e.dataTransfer.dropEffect + '/' + e.dataTransfer.effectAllowed + ' files=' + e.dataTransfer.files.length : '') + (t === 'drop' ? ' dp=' + e.defaultPrevented : ''));
	if (e.target.id === 'can' && (t === 'dragover' || t === 'drop')) e.preventDefault();
}, true);
const files = id => [...document.getElementById(id).files].map(f => f.name + ':' + f.type + ':' + f.size).join(',');
function dump() {
	const out = log.join(', ') + ' | ' + ['one', 'multi', 'dis', 'acc', 'can'].map(id => id + '=[' + files(id) + ']').join(' ');
	log = [];
	return out;
}
</script>`)
	p := r.Page()
	mod := time.UnixMilli(1700000000000)
	a := page.File{Name: "a.txt", Type: "text/plain", Data: []byte("hello"), Modified: mod, Path: "/x/a.txt"}
	b := page.File{Name: "b.png", Type: "image/png", Data: []byte("\x89PNG\r\n"), Modified: mod, Path: "/x/b.png"}
	drop := func(y float64, files ...page.File) string {
		p.DragFiles(20, y, files, page.Mods{})
		p.DragFiles(20, y+1, files, page.Mods{})
		p.DropFiles(20, y+1, files, page.Mods{})
		r.Advance(10 * time.Millisecond)
		v, err := r.Run("t", "dump()")
		if err != nil {
			t.Fatal(err)
		}
		return v.String()
	}
	// As Chrome has them for files dragged in from outside.
	for _, c := range []struct {
		name  string
		y     float64
		files []page.File
		want  string
	}{
		{"one two files", 5, []page.File{a, b}, "dragenter@one none/copy files=0, dragover@one none/copy files=0, dragover@one none/copy files=0, dragleave@one none/copy files=0 | one=[] multi=[] dis=[] acc=[] can=[]"},
		{"multi two files", 25, []page.File{a, b}, "dragenter@multi none/copy files=0, dragover@multi none/copy files=0, dragover@multi none/copy files=0, drop@multi none/copy files=2 dp=false, input@multi, change@multi | one=[] multi=[a.txt:text/plain:5,b.png:image/png:6] dis=[] acc=[] can=[]"},
		{"disabled", 45, []page.File{a}, "dragenter@dis none/copy files=0, dragover@dis none/copy files=0, dragover@dis none/copy files=0, dragleave@dis none/copy files=0 | one=[] multi=[a.txt:text/plain:5,b.png:image/png:6] dis=[] acc=[] can=[]"},
		{"accept png gets txt", 65, []page.File{a}, "dragenter@acc none/copy files=0, dragover@acc none/copy files=0, dragover@acc none/copy files=0, drop@acc none/copy files=1 dp=false, input@acc, change@acc | one=[] multi=[a.txt:text/plain:5,b.png:image/png:6] dis=[] acc=[a.txt:text/plain:5] can=[]"},
		{"canceled", 85, []page.File{a}, "dragenter@can none/copy files=0, dragover@can none/copy files=0, dragover@can none/copy files=0, drop@can none/copy files=1 dp=false | one=[] multi=[a.txt:text/plain:5,b.png:image/png:6] dis=[] acc=[a.txt:text/plain:5] can=[]"},
		{"zone", 105, []page.File{a}, "dragenter@zone none/copy files=0, dragover@zone none/copy files=0, dragover@zone none/copy files=0 | one=[] multi=[a.txt:text/plain:5,b.png:image/png:6] dis=[] acc=[a.txt:text/plain:5] can=[]"},
		{"label", 125, []page.File{a}, "dragenter@lab none/copy files=0, dragover@lab none/copy files=0, dragover@lab none/copy files=0 | one=[] multi=[a.txt:text/plain:5,b.png:image/png:6] dis=[] acc=[a.txt:text/plain:5] can=[]"},
		{"one", 5, []page.File{a}, "dragenter@one none/copy files=0, dragover@one none/copy files=0, dragover@one none/copy files=0, drop@one none/copy files=1 dp=false, input@one, change@one | one=[a.txt:text/plain:5] multi=[a.txt:text/plain:5,b.png:image/png:6] dis=[] acc=[a.txt:text/plain:5] can=[]"},
		{"one same again", 5, []page.File{a}, "dragenter@one none/copy files=0, dragover@one none/copy files=0, dragover@one none/copy files=0, drop@one none/copy files=1 dp=false, cancel@one | one=[a.txt:text/plain:5] multi=[a.txt:text/plain:5,b.png:image/png:6] dis=[] acc=[a.txt:text/plain:5] can=[]"},
	} {
		if got := drop(c.y, c.files...); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

func TestTransitionsSameChange(t *testing.T) {
	r, l := open(t, `<style>div { width: 10px; height: 10px } .hid { display: none } .fade { transition: opacity 1s linear; opacity: 0 }</style>
<div id=a></div><div id=h></div><div id=b style="background-color: rgb(0, 0, 200)"></div><div id=c></div><div id=d class=hid></div><div id=e></div><div class=hid><div id=f></div></div><script>
const $ = id => document.getElementById(id);
requestAnimationFrame(() => requestAnimationFrame(() => {
	$('h').classList.add('fade');
	$('a').style.transition = 'opacity 1s linear'; $('a').style.opacity = '0';
	$('b').style.transition = 'background-color 1s linear'; $('b').style.backgroundColor = 'rgb(200, 0, 0)';
	$('c').style.transition = 'transform 1s linear'; $('c').style.transform = 'translateX(100px)';
	$('d').style.transition = 'opacity 1s linear'; $('d').style.opacity = '0'; $('d').classList.remove('hid');
	$('f').style.transition = 'opacity 1s linear'; $('f').style.opacity = '0'; $('f').parentNode.classList.remove('hid');
	const g = document.createElement('div'); g.id = 'g'; document.body.append(g); g.style.transition = 'opacity 1s linear'; g.style.opacity = '0';
	setTimeout(() => {
		console.log([...'abcdfgh'].map(id => { const s = getComputedStyle($(id)); return id + ':' + [Math.round(s.opacity * 100) / 100, s.backgroundColor.replace(/\d+/g, x => Math.round(x / 10) * 10), s.transform.replace(/[\d.]+(?=, 0\))/, x => Math.round(x))].join(' '); }).join('|'));
	}, 500);
}));
</script>`)
	for range 60 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it.
	want := "log: a:0.5 rgba(0, 0, 0, 0) none|b:1 rgb(100, 0, 100) none|c:1 rgba(0, 0, 0, 0) matrix(1, 0, 0, 1, 50, 0)|d:0 rgba(0, 0, 0, 0) none|f:0 rgba(0, 0, 0, 0) none|g:0 rgba(0, 0, 0, 0) none|h:0.5 rgba(0, 0, 0, 0) none"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestTransitionReinserted(t *testing.T) {
	r, l := open(t, `<div id=p><div id=a style="transition: opacity 1s linear; opacity: 1">x</div></div><script>
const a = document.getElementById('a'), p = document.getElementById('p'), out = [];
a.addEventListener('transitionrun', () => out.push('run'));
let n = 0;
const step = () => {
	document.body.style.paddingTop = ++n + 'px';
	if (n < 4) return requestAnimationFrame(step);
	a.style.opacity = '0.2';
	p.appendChild(a);
	out.push(getComputedStyle(a).opacity);
	requestAnimationFrame(() => requestAnimationFrame(() => { out.push(getComputedStyle(a).opacity); console.log(out.join(' ')); }));
};
requestAnimationFrame(() => requestAnimationFrame(() => { getComputedStyle(a).opacity; a.remove(); requestAnimationFrame(step); }));
</script>`)
	for range 20 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it: an element taken out of the document keeps no
	// style to start a transition from when it is put back.
	if got, want := strings.Join(l.out, "|"), "log: 0.2 0.2"; got != want {
		t.Fatalf("console %q, want %q", got, want)
	}
}

func TestTransitionsChangedElsewhere(t *testing.T) {
	r, l := open(t, `<style>body { margin: 0; width: 200px } div { height: 10px; width: 10px } #fx { display: flex; width: 200px }
#r { position: relative; top: 0; border: 0 solid; font-size: 16px; line-height: 20px; z-index: 1 }
.panel { height: 0 } .open .panel { transition: height 1s linear; height: 100px } .on + .sib { transition: width 1s linear; width: 110px }
[data-state=open] .att { transition: margin-top 1s linear; margin-top: 40px } .z { height: 20px; color: blue; width: 50% } .allon .z { transition: all 1s linear; height: 120px }
.tr { transform: translateY(-20px) } .show .tr { transition: transform 1s linear; transform: translateY(0) }
.ready .sep { transition: height 1s linear } .go .sep { height: 110px } .pc { width: 20px } .pcon .pc { transition: width 1s linear; width: 50% }
#ih { color: rgb(0, 0, 0) } #ih.dark { color: rgb(200, 0, 0) } #ic { transition: color 1s linear } input:checked + .ck { transition: width 1s linear; width: 110px }
#ca { width: calc(50% + 20px) } #ca.on { transition: width 1s linear; width: 20px } #ma { margin-left: auto } #ma.on { transition: margin-left 1s linear; margin-left: 20px }
#ro { transform: rotate(90deg) } #ro.on { transition: transform 1s linear; transform: rotate(0deg) } #tl { translate: 40px } .tl #tl { transition: translate 1s linear; translate: 0px }
#em { font-size: 10px; width: 10em } #em.on { transition: width 1s linear; width: 100px; font-size: 20px }</style>
<div id=a></div><div id=p></div><div id=q></div><div id=r></div><div id=fx><div id=fb></div></div><div id=o1><div id=pa class=panel></div></div>
<div id=s1></div><div id=sb class=sib></div><div id=d1><div id=at class=att></div></div><div id=al><div id=z class=z></div></div>
<div id=sh><div id=tr class=tr></div></div><div id=se><div id=sep class=sep></div></div><div id=pcw style="width: 60px"><div id=pc class=pc></div></div>
<div id=ih><div id=ic>x</div></div><input type=checkbox id=cb><div id=ck class=ck></div><div id=ca></div><div id=ma></div><div id=ro></div><div id=tlw><div id=tl></div></div><div id=em></div>
<script>
const $ = id => document.getElementById(id);
const ev = [], later = [];
for (const t of ['transitionrun', 'transitionstart', 'transitionend', 'transitioncancel'])
	document.addEventListener(t, e => (e.target.id == 'sep' ? later : ev).push(e.target.id + ':' + t.slice(10) + ':' + e.propertyName));
requestAnimationFrame(() => requestAnimationFrame(() => {
	$('a').style.transition = 'width 1s linear'; $('a').style.width = '110px';
	$('p').style.transition = 'width 1s linear'; $('p').style.width = '80%';
	$('q').style.transition = 'width 1s linear'; $('q').style.width = 'auto';
	Object.assign($('r').style, { transition: 'all 1s linear', top: '20px', marginLeft: '40px', paddingTop: '20px', borderTopWidth: '10px', borderTopLeftRadius: '20px', fontSize: '36px', letterSpacing: '4px', lineHeight: '40px', zIndex: '11' });
	$('fx').style.transition = 'column-gap 1s linear'; $('fx').style.columnGap = '20px';
	$('fb').style.transition = 'flex-basis 1s linear'; $('fb').style.flexBasis = '110px';
	for (const id of ['o1', 's1', 'al', 'sh', 'se', 'pcw', 'ca', 'ma', 'ro', 'tlw', 'em']) $(id).classList.add(['o1', 's1', 'al', 'sh', 'se', 'pcw', 'tlw'].includes(id) ? {o1: 'open', s1: 'on', al: 'allon', sh: 'show', se: 'ready', pcw: 'pcon', tlw: 'tl'}[id] : 'on');
	$('d1').dataset.state = 'open';
	$('ih').classList.add('dark');
	$('cb').checked = true;
	requestAnimationFrame(() => $('se').classList.add('go'));
	setTimeout(() => {
		const out = [];
		const g = (id, ...ps) => { const s = getComputedStyle($(id)); out.push(id + ':' + ps.map(p => s[p].replace(/-?\d+\.?\d*(?:e-?\d+)?/g, x => Math.abs(x) < 1 ? Math.round(x * 10) / 10 : Math.round(x / 5) * 5)).join(' ')); };
		g('a', 'width'); g('p', 'width'); g('q', 'width');
		g('r', 'top', 'marginLeft', 'paddingTop', 'borderTopWidth', 'borderTopLeftRadius', 'fontSize', 'letterSpacing', 'lineHeight', 'zIndex');
		g('fx', 'columnGap'); g('fb', 'flexBasis'); g('pa', 'height'); g('sb', 'width'); g('at', 'marginTop');
		g('z', 'height', 'color', 'width'); g('tr', 'transform'); g('sep', 'height'); g('pc', 'width');
		g('ic', 'color'); g('ck', 'width'); g('ca', 'width'); g('ma', 'marginLeft'); g('ro', 'transform'); g('tl', 'translate'); g('em', 'width');
		console.log(out.join('|'));
		console.log(ev.join(' '));
		console.log(later.join(' '));
	}, 500);
}));
</script>`)
	for range 60 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it.
	want := "log: a:60px|p:85px|q:200px|r:10px 20px 10px 5px 10px 25px 0px 30px 5|fx:20px|fb:110px|pa:50px|sb:60px|at:20px|z:70px rgb(0, 0, 255) 5px|tr:matrix(0, 0, 0, 0, 0, -10)|sep:60px|pc:25px|ic:rgb(100, 0, 0)|ck:60px|ca:70px|ma:20px|ro:matrix(0.7, 0.7, -0.7, 0.7, 0, 0)|tl:20px|em:100px\n" +
		"log: a:run:width a:start:width p:run:width p:start:width r:run:border-top-left-radius r:start:border-top-left-radius r:run:border-top-width r:start:border-top-width r:run:font-size r:start:font-size r:run:letter-spacing r:start:letter-spacing r:run:line-height r:start:line-height r:run:margin-left r:start:margin-left r:run:padding-top r:start:padding-top r:run:top r:start:top r:run:z-index r:start:z-index pa:run:height pa:start:height sb:run:width sb:start:width at:run:margin-top at:start:margin-top z:run:height z:start:height tr:run:transform tr:start:transform pc:run:width pc:start:width ic:run:color ic:start:color ck:run:width ck:start:width ca:run:width ca:start:width ro:run:transform ro:start:transform tl:run:translate tl:start:translate\n" +
		"log: sep:run:height sep:start:height"
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestTransitionsInherited(t *testing.T) {
	r, l := open(t, `<style>#p { color: rgb(0, 0, 0); transition: color 1s linear } #p.on { color: rgb(200, 0, 0) } #c { transition: color 1s linear }</style>
<div id=p><div id=c>x</div></div><script>
const $ = id => document.getElementById(id);
const ev = [];
for (const t of ['transitionrun', 'transitionstart', 'transitionend', 'transitioncancel'])
	document.addEventListener(t, e => ev.push(e.target.id + ':' + t.slice(10)));
requestAnimationFrame(() => requestAnimationFrame(() => {
	$('p').classList.add('on');
	setTimeout(() => {
		console.log(['p', 'c'].map(id => getComputedStyle($(id)).color.replace(/\d+/g, x => Math.round(x / 10) * 10)).join(' '));
		console.log(ev.join(' '));
	}, 500);
}));
</script>`)
	for range 60 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it: the child runs once, to the color its parent's
	// transition runs to.
	want := "log: rgb(100, 0, 0) rgb(100, 0, 0)\nlog: p:run p:start c:run c:start"
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestTransitionsTransformLists(t *testing.T) {
	r, l := open(t, `<style>div { width: 10px; height: 10px }
#a { transform: translateY(-20px) scale(0.5) } .on #a { transition: transform 1s linear; transform: none }
#b { transform: translateY(-20px) scale(0.5) } .on #b { transition: transform 1s linear; transform: translateY(0) scale(1) }
#c { transform: scale(2) } .on #c { transition: transform 1s linear; transform: scale(1) }
#d { transform: translateX(30px) } .on #d { transition: transform 1s linear; transform: translateX(-10px) }
#e { transform: translate(10px, 20px) scaleX(3) } .on #e { transition: transform 1s linear; transform: translate(30px, 0px) scaleX(1) }
</style>
<div id=w><div id=a></div><div id=b></div><div id=c></div><div id=d></div><div id=e></div></div>
<script>
const ev = [];
for (const k of ['transitionrun', 'transitionstart'])
	document.addEventListener(k, e => ev.push(e.target.id + ':' + k.slice(10)));
requestAnimationFrame(() => requestAnimationFrame(() => {
	document.getElementById('w').classList.add('on');
	setTimeout(() => {
		console.log([...'abcde'].map(id => id + ':' + getComputedStyle(document.getElementById(id)).transform.replace(/-?[\d.]+/g, x => Math.abs(x) < 4 ? Math.round(x * 4) / 4 : Math.round(x))).join('|'));
		console.log(ev.join(' '));
	}, 500);
}));
</script>`)
	for range 60 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it.
	want := "log: a:matrix(0.75, 0, 0, 0.75, 0, -10)|b:matrix(0.75, 0, 0, 0.75, 0, -10)|c:matrix(1.5, 0, 0, 1.5, 0, 0)|d:matrix(1, 0, 0, 1, 10, 0)|e:matrix(2, 0, 0, 1, 20, 10)\nlog: a:run a:start b:run b:start c:run c:start d:run d:start e:run e:start"
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestTransitionsShorthands(t *testing.T) {
	r, l := open(t, `<style>div { width: 10px; height: 10px }
#a { border-radius: 0 } .on #a { transition: border-radius 1s linear; border-radius: 20px }
#b { border: 0 solid red } .on #b { transition: border-width 1s linear; border: 10px solid red }
#c { flex: 0 0 10px } .on #c { transition: flex-basis 1s linear; flex: 0 0 110px }
#d { gap: 0 } .on #d { transition: gap 1s linear; gap: 20px }
#e { outline: 0 solid; } .on #e { transition: outline 1s linear; outline: 10px solid }
#f { margin: 0 } .on #f { transition: margin 1s linear; margin: 20px 40px }
</style>
<div id=w><div id=a></div><div id=b></div><div style="display: flex; width: 200px"><div id=c></div></div><div id=d style="display: flex"></div><div id=e></div><div id=f></div></div>
<script>
const ev = [];
for (const k of ['transitionrun'])
	document.addEventListener(k, e => ev.push(e.target.id + ':' + e.propertyName));
requestAnimationFrame(() => requestAnimationFrame(() => {
	document.getElementById('w').classList.add('on');
	setTimeout(() => {
		const g = (id, ...ps) => id + ':' + ps.map(p => getComputedStyle(document.getElementById(id))[p].replace(/-?[\d.]+/g, x => Math.round(x / 5) * 5)).join(' ');
		console.log([g('a', 'borderTopLeftRadius', 'borderBottomRightRadius'), g('b', 'borderTopWidth', 'borderLeftWidth'), g('c', 'flexBasis'), g('d', 'rowGap', 'columnGap'), g('e', 'outlineWidth'), g('f', 'marginTop', 'marginLeft')].join('|'));
		console.log(ev.join(' '));
	}, 500);
}));
</script>`)
	for range 60 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it.
	want := "log: a:10px 10px|b:5px 5px|c:60px|d:10px 10px|e:5px|f:10px 20px\nlog: a:border-bottom-left-radius a:border-bottom-right-radius a:border-top-left-radius a:border-top-right-radius b:border-bottom-width b:border-left-width b:border-right-width b:border-top-width c:flex-basis d:column-gap d:row-gap e:outline-width f:margin-bottom f:margin-left f:margin-right f:margin-top"
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestTransitionsReversed(t *testing.T) {
	r, l := open(t, `<style>div { width: 10px } .p { height: 0; transition: height 0.5s linear } .open .p { height: 100px } #b { transition: height 0.5s linear 0.1s }</style>
<div id=w><div id=a class=p></div><div id=b class=p></div></div><script>
const $ = id => document.getElementById(id);
const ev = [];
for (const k of ['transitionrun', 'transitionstart', 'transitionend', 'transitioncancel'])
	$('a').addEventListener(k, e => ev.push(k.slice(10) + ':' + Math.round(e.elapsedTime * 10) / 10));
requestAnimationFrame(() => requestAnimationFrame(() => {
	$('w').classList.add('open');
	setTimeout(() => {
		$('w').classList.remove('open');
		setTimeout(() => {
			console.log([...'ab'].map(id => id + ':' + Math.round(parseFloat(getComputedStyle($(id)).height) / 20) * 20).join(' '));
			setTimeout(() => console.log(ev.join(" ")), 250);
		}, 150);
	}, 250);
}));
</script>`)
	for range 60 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it: going back halfway, a transition takes half
	// as long.
	want := "log: a:20 b:20\nlog: run:0 start:0 cancel:0.3 run:0 start:0 end:0.3"
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestTransitionsSameComputed(t *testing.T) {
	r, l := open(t, `<style>body { margin: 0 } div { height: 10px; font-size: 10px } .x { transition: all 1s linear } #a.on { padding-left: 0 } #b { width: 100px } #b.on { width: 10em }
#c { height: 0 } #c.on { height: 0px } #d { width: 20px } #d.on { width: calc(10px + 10px) } #e { color: red } #e.on { color: #f00 } #f { width: 100px } #f.on { width: 20em }</style>
<div id=a class=x></div><div id=b class=x></div><div id=c class=x></div><div id=d class=x></div><div id=e class=x></div><div id=f class=x></div>
<script>
const ev = [];
for (const t of ['transitionrun', 'transitionstart', 'transitionend', 'transitioncancel'])
	document.addEventListener(t, e => ev.push(e.target.id + ':' + t.slice(10) + ':' + e.propertyName));
requestAnimationFrame(() => requestAnimationFrame(() => {
	for (const id of 'abcdef') document.getElementById(id).classList.add('on');
	setTimeout(() => {
		console.log(getComputedStyle(document.getElementById('f')).width.replace(/[\d.]+/, x => Math.round(x / 10) * 10));
		console.log(ev.join(' '));
	}, 500);
}));
</script>`)
	for range 60 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it: values written otherwise but computed alike
	// start none.
	want := "log: 150px\nlog: f:run:width f:start:width"
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestCreateEvent checks document.createEvent's names and the legacy
// initializers of the events it makes, as the DOM standard has them.
func TestCreateEvent(t *testing.T) {
	_, l := open(t, `<script>
const out = [];
const c = document.createEvent('CustomEvent');
out.push(c.constructor.name, JSON.stringify(c.type), c.detail);
document.addEventListener('x', e => out.push(e.type, e.bubbles, e.cancelable, e.detail.a));
c.initCustomEvent('x', true, false, {a: 1});
document.documentElement.dispatchEvent(c);
for (const k of ['HTMLEvents', 'events', 'UIEvents', 'mouseevents', 'KeyboardEvent', 'FocusEvent', 'customevents', 'Bogus'])
	try { out.push(document.createEvent(k).constructor.name); } catch (e) { out.push(e.name); }
const e = document.createEvent('Event');
e.initEvent('y', true, true);
e.preventDefault();
out.push(e.defaultPrevented);
e.initEvent('y', true, true);
out.push(e.defaultPrevented);
console.log(out.join('|'));
</script>`)
	// As Chrome logs it.
	want := "log: CustomEvent|\"\"||x|true|false|1|Event|Event|UIEvent|MouseEvent|KeyboardEvent|FocusEvent|NotSupportedError|NotSupportedError|true|false"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestAttrAndNamedNodeMap checks an element's attributes as Attr nodes in a
// live NamedNodeMap, which keep their value once their element drops them.
func TestAttrAndNamedNodeMap(t *testing.T) {
	_, l := open(t, `<body><script>
const out = [];
const d = document.createElement('div');
d.setAttribute('id', 'a');
d.setAttribute('data-x', '1');
const m = d.attributes;
out.push(m === d.attributes, m instanceof NamedNodeMap, String(m), m.length, m[0].name, m.item(1).value, m.getNamedItem('ID') === m[0], m.id === m[0], m.ID, m.item(5), m[5], 0 in m, 'id' in m, 'length' in m);
const a = d.getAttributeNode('id');
out.push(a instanceof Attr, a instanceof Node, a.nodeType, a.nodeName, a.localName, a.namespaceURI, a.prefix, a.ownerElement === d, a.specified, a.parentNode, a.isConnected, a.ownerDocument === document, a.textContent, a.nodeValue);
a.value = 'b';
out.push(d.id);
d.setAttribute('id', 'c');
out.push(a.value, a === m.getNamedItem('id'));
d.removeAttribute('id');
out.push(a.ownerElement, a.value, m.length);
d.setAttribute('id', 'e');
out.push(d.getAttributeNode('id') === a);
const n = document.createAttribute('Title');
n.value = 't';
out.push(n.name, n.ownerElement, d.setAttributeNode(n), d.title, n.ownerElement === d, d.setAttributeNode(n) === n);
const o = d.setAttributeNode(document.createAttribute('title'));
out.push(o === n, n.ownerElement, n.value, JSON.stringify(d.title));
try { document.body.setAttributeNode(d.getAttributeNode('title')); } catch (e) { out.push(e.name); }
out.push(m.removeNamedItem('data-x').value, d.hasAttribute('data-x'));
try { m.removeNamedItem('zz'); } catch (e) { out.push(e.name); }
try { d.removeAttributeNode(n); } catch (e) { out.push(e.name); }
out.push([...m].map(x => x.name).join(), Object.keys(m).join(), Object.getOwnPropertyNames(m).join());
m.foo = 1;
m[0] = 5;
out.push(m.foo, m[0].name, delete m[0], Object.isExtensible(m));
out.push(Node.ATTRIBUTE_NODE, document.ATTRIBUTE_NODE, Node.DOCUMENT_POSITION_CONTAINED_BY, document.body.contains(n), Object.prototype.toString.call(a), a.cloneNode().ownerElement, a.cloneNode().value, a.isEqualNode(a.cloneNode()));
document.body.appendChild(d);
const t = d.getAttributeNode('title');
out.push(d.compareDocumentPosition(t), t.compareDocumentPosition(d), t.compareDocumentPosition(document.body), d.getAttributeNode('id').compareDocumentPosition(t));
try { new Attr(); } catch (e) { out.push(e.name); }
try { new NamedNodeMap(); } catch (e) { out.push(e.name); }
try { document.body.appendChild(n); } catch (e) { out.push(e.name); }
try { out.push(document.createAttribute('1x').name); document.createAttribute('a b'); } catch (e) { out.push(e.name); }
const ns = document.createAttributeNS('http://www.w3.org/1999/xlink', 'xlink:href');
out.push(ns.name, ns.localName, ns.prefix, ns.namespaceURI);
console.log(out.join('|'));
</script></body>`)
	// As Chrome logs it.
	want := "log: true|true|[object NamedNodeMap]|2|id|1|true|true|[object Attr]|||true|true|true|true|true|2|id|id|||true|true||false|true|a|a|b|c|true||c|1|false|title|||t|true|true|true||t|\"\"|InUseAttributeError|1|false|NotFoundError|NotFoundError|id,title|0,1|0,1,id,title|1|id|false|true|2|2|16|false|[object Attr]||c|true|20|10|10|36|TypeError|TypeError|HierarchyRequestError|1x|InvalidCharacterError|xlink:href|href|xlink|http://www.w3.org/1999/xlink"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestMetaAndTemplateContent checks that content reflects a meta element's
// attribute and is a template's fragment, which no other element has.
func TestMetaAndTemplateContent(t *testing.T) {
	_, l := open(t, `<body><script>
const out = [];
const m = document.createElement('meta');
m.name = 'viewport';
m.content = 'width=device-width';
m.httpEquiv = 'refresh';
m.media = 'print';
out.push(m.outerHTML, m.content, m.httpEquiv, m.media, m.scheme);
const d = document.createElement('div');
d.content = 5;
out.push(d.content, 'content' in HTMLElement.prototype, 'content' in HTMLMetaElement.prototype);
const t = document.createElement('template');
out.push(t.content instanceof DocumentFragment, t.content === t.content, typeof Object.getOwnPropertyDescriptor(HTMLTemplateElement.prototype, 'content').set);
console.log(out.join('|'));
</script></body>`)
	// As Chrome logs it.
	want := "log: <meta name=\"viewport\" content=\"width=device-width\" http-equiv=\"refresh\" media=\"print\">|width=device-width|refresh|print||5|false|true|true|true|undefined"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestDocumentAll checks document.all, an HTMLAllCollection: undetectable
// (typeof undefined, falsy, == null), callable, its elements by index and
// by name, and its properties' descriptors, as Chrome has them.
func TestDocumentAll(t *testing.T) {
	_, l := open(t, `<head><title>t</title></head><body><div id=a></div><img name=pic><form name=f1></form><span name=s1></span><p id=dup></p><i id=dup></i>
<script>
const all = document.all;
let ctor; try { new HTMLAllCollection(); ctor = 'made'; } catch (e) { ctor = e.constructor.name; }
let set; try { (function () { 'use strict'; all[0] = 1; })(); set = 'set'; } catch (e) { set = e.constructor.name; }
console.log([typeof all, !all, all == null, all == undefined, all === undefined, all === null, all ? 1 : 0, Boolean(all),
  all.length === document.getElementsByTagName('*').length, all[0].localName, all.item(1).localName, all('a').id,
  all.namedItem('pic').localName, all.f1.localName, all.s1, all.dup.length, all('dup').length, all(), all(''), all.item(),
  all[999], all.namedItem('none'), Object.prototype.toString.call(all), all === document.all,
  Object.getPrototypeOf(all) === HTMLAllCollection.prototype, [...all].length === all.length, 'length' in all, 0 in all,
  999 in all, 'a' in all, Object.keys(all).length === all.length, JSON.stringify(Object.getOwnPropertyDescriptor(all, 1)),
  Object.getOwnPropertyDescriptor(all, 'a').enumerable, all.item('1').localName, all.item(-1), ctor, set,
  typeof document.all.item, document.all.length > 5].join('|'));
const t = f => { try { return String(f()); } catch (e) { return e.constructor.name; } };
console.log([t(() => { all.a = 1; return all.a.id; }), t(() => { 'use strict'; all.a = 1; return all.a.id; }),
  t(() => { all.fresh = 5; return all.fresh; }), t(() => Reflect.defineProperty(all, 0, { value: 1 })),
  t(() => Reflect.defineProperty(all, 'zz', { value: 2 }) + ':' + all.zz), t(() => delete all[0]),
  t(() => { 'use strict'; return delete all[0]; }), t(() => Object.getOwnPropertyNames(all).slice(-2).join()),
  t(() => Reflect.ownKeys(all).length - all.length), t(() => all.item(0) === all[0])].join('|'));
</script></body>`)
	// As Chrome logs it.
	want := `log: undefined|true|true|true|false|false|0|false|true|html|head|a|img|form||2|2||||||[object HTMLAllCollection]|true|true|true|true|true|false|true|true|{"value":{},"writable":false,"enumerable":true,"configurable":true}|false|head||TypeError|TypeError|function|true` +
		"|log: a|TypeError|5|true|true:2|false|TypeError|f1,dup|6|true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestElementInterfaceMembers checks that an element has the members of
// its own interface and not those of others, which a custom element's
// properties of the same names would meet, with their defaults as Chrome
// has them.
func TestElementInterfaceMembers(t *testing.T) {
	_, l := open(t, `<body><script>
const out = [];
const has = (tag, p) => p in document.createElement(tag);
for (const p of ['text', 'label', 'value', 'type', 'name', 'href', 'src', 'disabled', 'selected', 'width', 'form', 'options', 'files', 'rows', 'checked', 'placeholder'])
	out.push(p + ':' + ['div', 'x-y', 'span'].filter(t => has(t, p)).length + ('slot' === p ? '' : ''));
out.push('slot' in document.createElement('div'), 'role' in document.createElementNS('http://www.w3.org/2000/svg', 'g'), 'slot' in Element.prototype);
const t = document.createElement('textarea'), i = document.createElement('input'), td = document.createElement('td'), ol = document.createElement('ol'), s = document.createElement('select');
out.push(t.rows, t.cols, t.maxLength, i.size, i.maxLength, s.size, td.colSpan, td.rowSpan, ol.start, document.createElement('li').value);
t.setAttribute('rows', '0'); i.setAttribute('size', 'x'); td.setAttribute('colspan', '3');
out.push(t.rows, i.size, td.colSpan);
const o = document.createElement('option');
o.textContent = '  a \n b  ';
out.push(JSON.stringify(o.text), JSON.stringify(o.label), JSON.stringify(o.value));
const m = document.createElement('meter');
m.setAttribute('min', '2'); m.setAttribute('max', '1'); m.setAttribute('value', '5');
out.push(m.min, m.max, m.value, m.low, m.high, m.optimum);
const pr = document.createElement('progress');
out.push(pr.max, pr.value, pr.position);
pr.value = 3;
out.push(pr.value, pr.position, pr.getAttribute('value'));
out.push(document.createElement('del') instanceof HTMLModElement, typeof HTMLTrackElement, document.createElement('track').label === '', document.createElement('blockquote').cite);
const l = document.createElement('label');
const inp = document.createElement('input');
l.append(inp);
out.push(l.control === inp, document.createElement('button').type, s.type, t.type, i.type);
console.log(out.join('|'));
</script></body>`)
	// As Chrome logs it.
	want := "log: text:0|label:0|value:0|type:0|name:0|href:0|src:0|disabled:0|selected:0|width:0|form:0|options:0|files:0|rows:0|checked:0|placeholder:0|true|true|true|2|20|-1|20|-1|0|1|1|1|0|2|20|3|\"a b\"|\"a b\"|\"a b\"|2|2|2|2|2|2|1|0|-1|1|1|3|true|function|true||true|submit|select-one|textarea|text"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestCDATAAndProcessingInstruction checks the interfaces of the nodes no
// HTML document holds, which scripts patch, as Chrome has them.
func TestCDATAAndProcessingInstruction(t *testing.T) {
	_, l := open(t, `<script>
const out = [];
for (const k of ['CDATASection', 'ProcessingInstruction']) {
	const c = window[k];
	out.push(typeof c, Object.getPrototypeOf(c.prototype).constructor.name, 'target' in c.prototype);
	try { new c(); } catch (e) { out.push(e.name); }
}
try { document.createCDATASection('x'); } catch (e) { out.push(e.name); }
console.log(out.join('|'));
</script>`)
	// As Chrome logs it.
	want := "log: function|Text|false|TypeError|function|CharacterData|true|TypeError|NotSupportedError"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestWindowPrototype checks the window's prototype chain and where its
// event methods live, as Chrome has them, and that a bare call of one is
// the window's.
func TestWindowPrototype(t *testing.T) {
	_, l := open(t, `<script>
const own = (o, k) => Object.prototype.hasOwnProperty.call(o, k);
const chain = [];
for (let p = Object.getPrototypeOf(window); p; p = Object.getPrototypeOf(p))
	chain.push(p === EventTarget.prototype ? 'ET' : p === Window.prototype ? 'W' : p === Object.prototype ? 'O' : String(p));
let got = 0;
addEventListener('x', () => got++);
dispatchEvent(new Event('x'));
window.dispatchEvent(new Event('x'));
EventTarget.prototype.dispatchEvent.call(undefined, new Event('x'));
console.log(chain.join('>'), own(EventTarget.prototype, 'addEventListener'), own(window, 'addEventListener'), window instanceof EventTarget, got);
</script>`)
	// As Chrome logs it.
	want := "log: W>[object WindowProperties]>ET>O true false true 3"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestWindowNamedProperties checks the names the document gives the
// window, as Chrome 143 gives them: elements by id, of any namespace, and
// embed, form, img and object elements by name, one by itself and more in
// a collection, none in a shadow tree or a template, hidden by the
// window's own properties, its declared variables and those of its
// prototypes, found by global code as by property reads, and gone once
// the element is.
func TestWindowNamedProperties(t *testing.T) {
	_, l := open(t, `<div id=location></div><div id=toString></div><div id=addEventListener></div><div id=declared></div><div id=dup></div><span id=dup></span><form name=fm1></form><img name=im1><embed name=em1><object name=ob1></object><a name=an1></a><input name=in1><div name=dv1></div><iframe id=fr2></iframe><svg id=sv1></svg><template><div id=intpl></div></template><div id=host></div><img id=both name=both2><script>
var declared = 5;
document.getElementById('host').attachShadow({ mode: 'open' }).innerHTML = '<div id=inshadow></div>';
const wp = Object.getPrototypeOf(Window.prototype);
const ty = s => { try { const v = (0, eval)(s); return v === null ? 'null' : typeof v === 'object' || typeof v === 'function' ? Object.prototype.toString.call(v).slice(8, -1) + (v instanceof HTMLCollection ? '(' + v.length + ')' : '') : typeof v + ':' + String(v); } catch (e) { return e.name; } };
const r = [];
for (const s of ['location', 'toString', 'addEventListener', 'declared', 'dup', 'fm1', 'im1', 'em1', 'ob1', 'an1', 'in1', 'dv1', 'fr2', 'sv1', 'intpl', 'inshadow', 'both', 'both2', 'typeof nowhere', 'typeof hasOwnProperty'])
	r.push(s + '=' + ty(s));
r.push('same=' + (dup[0] === document.getElementById('dup')) + '/' + (window.im1 === document.images[0]));
const d = Object.getOwnPropertyDescriptor(wp, 'dup');
r.push('desc=' + [typeof d.value, d.writable, d.enumerable, d.configurable].join('/'));
r.push('names=' + Object.getOwnPropertyNames(wp).join('/'));
r.push('delete=' + (delete wp.fm1) + '/' + ty('fm1'));
r.push('define=' + (() => { try { Object.defineProperty(wp, 'zz', { value: 1 }); return 'ok'; } catch (e) { return e.name + ': ' + e.message; } })());
wp.zz3 = 1;
r.push('set=' + Object.hasOwn(wp, 'zz3'));
const p = document.createElement('p'); p.id = 'later'; document.body.append(p); const before = ty('later'); p.remove();
r.push('later=' + before + '/' + ty('later'));
window.dup = 7;
r.push('assign=' + ty('dup') + '/' + Object.hasOwn(window, 'dup'));
r.push('in=' + ['em1' in window, 'nope' in window, Reflect.has(wp, 'ob1')].join('/'));
console.log(r.join(' | '));
</script>`)
	want := "log: location=Location | toString=Function | addEventListener=Function | declared=number:5 | dup=HTMLCollection(2) | fm1=HTMLFormElement | im1=HTMLImageElement | em1=HTMLEmbedElement | ob1=HTMLObjectElement | an1=ReferenceError | in1=ReferenceError | dv1=ReferenceError | fr2=HTMLIFrameElement | sv1=SVGSVGElement | intpl=ReferenceError | inshadow=ReferenceError | both=HTMLImageElement | both2=HTMLImageElement | typeof nowhere=string:undefined | typeof hasOwnProperty=string:function | same=true/true | desc=object/true/false/true | names= | delete=false/HTMLFormElement | define=TypeError: Failed to set a named property 'zz' on 'WindowProperties': Named property setter is not supported. | set=false | later=HTMLParagraphElement/ReferenceError | assign=number:7/true | in=true/false/true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestDocumentNamedProperties checks the names the document's elements
// give it, as Chrome 143 gives them: embed, form, iframe, img and object
// elements by name, objects by id and images by id if they have a name,
// own properties of the document, in tree order after location, which
// keeps its own, over the prototype's members, one by itself and more in a
// collection; gone when deleted, replaced when written, put on and taken
// off as elements come and go, and none on a document of no window.
func TestDocumentNamedProperties(t *testing.T) {
	_, l := open(t, `<form name=fm></form><img name=im><img id=imid><embed name=em><object name=ob></object><object id=obid></object><div id=dv></div><a name=an></a><form name=title></form><img name=body><form name=location></form><img name=dup><img name=dup><embed id=exid><input name=inp><img id=both name=both2><svg><circle name=sv /></svg><script>
const t = (s) => { try { const v = (0, eval)(s); return v === null ? 'null' : typeof v === 'object' || typeof v === 'function' ? Object.prototype.toString.call(v).slice(8, -1) + (v instanceof HTMLCollection ? '(' + v.length + ')' : '') : typeof v + ':' + String(v); } catch (e) { return e.name; } };
const r = [];
for (const s of ['document.fm', 'document.im', 'document.imid', 'document.em', 'document.ob', 'document.obid', 'document.dv', 'document.an', 'document.title', 'document.body', 'document.location', 'document.dup', 'document.exid', 'document.inp', 'document.both', 'document.both2', 'document.sv',
	'document.fm === document.forms[0]', 'Object.hasOwn(document, "fm")', 'Object.getOwnPropertyNames(document).join()', '"fm" in document', 'JSON.stringify(Object.getOwnPropertyDescriptor(document, "im"))', 'delete document.fm', 'document.fm === document.forms[0]', '(document.fm = 5, typeof document.fm)', '(document.later, document.body.insertAdjacentHTML("beforeend", "<form name=later></form>"), typeof document.later)', '(document.querySelector("form[name=later]").removeAttribute("name"), typeof document.later)', '(document.forms[1].id = "later", typeof document.later)', 'new DOMParser().parseFromString("<form name=x></form>", "text/html").x.localName', 'document.implementation.createHTMLDocument("").fm'])
	r.push(s + '=' + t(s));
console.log(r.join(' | '));
</script>`)
	want := "log: document.fm=HTMLFormElement | document.im=HTMLImageElement | document.imid=undefined:undefined | document.em=HTMLEmbedElement | document.ob=HTMLObjectElement | document.obid=HTMLObjectElement | document.dv=undefined:undefined | document.an=undefined:undefined | document.title=HTMLFormElement | document.body=HTMLImageElement | document.location=Location | document.dup=HTMLCollection(2) | document.exid=undefined:undefined | document.inp=undefined:undefined | document.both=HTMLImageElement | document.both2=HTMLImageElement | document.sv=undefined:undefined | document.fm === document.forms[0]=boolean:true | Object.hasOwn(document, \"fm\")=boolean:true | Object.getOwnPropertyNames(document).join()=string:location,fm,im,em,ob,obid,title,body,dup,both,both2 | \"fm\" in document=boolean:true | JSON.stringify(Object.getOwnPropertyDescriptor(document, \"im\"))=string:{\"value\":{},\"writable\":true,\"enumerable\":true,\"configurable\":true} | delete document.fm=boolean:true | document.fm === document.forms[0]=boolean:false | (document.fm = 5, typeof document.fm)=string:number | (document.later, document.body.insertAdjacentHTML(\"beforeend\", \"<form name=later></form>\"), typeof document.later)=string:object | (document.querySelector(\"form[name=later]\").removeAttribute(\"name\"), typeof document.later)=string:undefined | (document.forms[1].id = \"later\", typeof document.later)=string:undefined | new DOMParser().parseFromString(\"<form name=x></form>\", \"text/html\").x.localName=TypeError | document.implementation.createHTMLDocument(\"\").fm=undefined:undefined"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestFormControls checks a form's controls as Chrome 143 gives them: its
// indexed properties, its named properties, which come before its other
// properties, are listed nowhere and remember the element they found while
// it is the form's, its elements collection, live, with its named
// properties listed, the RadioNodeList of a name more of its controls
// have, the same for both, and its value, and what writes, defines and
// deletes of them do.
func TestFormControls(t *testing.T) {
	_, l := open(t, `<form id=f action="/go"><input name=a><input name=b><input type=radio name=r value=1 id=r1><input type=radio name=r value=2><input type=radio name=r value=3 checked><input name=action><input type=image name=ib><img name=im><fieldset name=fs><input id=c></fieldset><select name=method><option>x</select><textarea name=t></textarea></form><input form=f name=ext><script>
const t = (s) => { try { const v = (0, eval)(s); return v === null ? 'null' : typeof v === 'object' || typeof v === 'function' ? Object.prototype.toString.call(v).slice(8, -1) + (v && typeof v.length === 'number' && !(v instanceof HTMLSelectElement) && !(v instanceof HTMLFormElement) ? '(' + v.length + ')' : '') : typeof v + ':' + String(v); } catch (e) { return e.name; } };
const st = s => { try { return String((0, eval)('"use strict";' + s)); } catch (e) { return e.name + (/defineProperty/.test(s) ? ': ' + e.message : ''); } };
const r = [];
for (const s of ['f.length', 'f[0].name', 'f[1].name', 'f[5]', 'f[6].name', 'f.a', 'f.b', 'f.r', 'f.r.value', 'f.action', 'f.method', 'f.im', 'f.ib', 'f.fs', 'f.ext', 'f.c', 'f.nope', 'f.id',
	'f.elements', 'f.elements.length', 'f.elements.a', 'f.elements.r', 'f.elements.r.value', 'f.elements.im', 'f.elements.ib', 'f.elements.namedItem("r")', 'f.elements.namedItem("b").name', 'f.elements.item(2).name', 'f.elements[2].name',
	'f.elements === f.elements', 'Object.getOwnPropertyNames(f).join()', 'Object.getOwnPropertyNames(f.elements).join()', 'JSON.stringify(Object.getOwnPropertyDescriptor(f, "a"))', 'JSON.stringify(Object.getOwnPropertyDescriptor(f, "0"))', 'JSON.stringify(Object.getOwnPropertyDescriptor(f.elements, "b"))',
	'"a" in f', '0 in f', '9 in f', 'delete f.a', 'typeof f.a', '(f.zz = 1, f.zz)', '(f[0] = 5, f[0].name)', 'Object.keys(f).join()',
	'f.r instanceof RadioNodeList', 'f.r instanceof NodeList', 'Object.getPrototypeOf(f.elements) === HTMLFormControlsCollection.prototype', 'HTMLFormControlsCollection.prototype instanceof HTMLCollection',
	'(f.r.value = "2", f.r[1].checked)', 'f.r.value', '(document.getElementById("r1").remove(), f.r.length)', '(f.b.name = "b2", typeof f.b)', 'f.b.name', 'f.b2.name', 'f.elements.b2.name',
	'(f.appendChild(document.createElement("input")).name = "late", f.late.name)', 'f.length'])
	r.push(s + '=' + t(s));
for (const s of ['delete f[0]', 'delete f.elements.a', 'delete f.elements[0]', '(f.a = 5, typeof f.a)', '(f.elements.a = 5, typeof f.elements.a)', '(f.elements[0] = 5, typeof f.elements[0])', '(f.elements.zz = 5, f.elements.zz)',
	'Object.keys(document.forms).join()', 'document.forms.namedItem("f") === f',
	'Object.getOwnPropertyNames(f.r).join()', 'f.r.item(0).value', 'Object.getPrototypeOf(RadioNodeList.prototype) === NodeList.prototype', 'Object.getOwnPropertyNames(RadioNodeList.prototype).join()', 'Object.getOwnPropertyNames(HTMLFormControlsCollection.prototype).join()',
	'(() => { const l = f.r; f.insertAdjacentHTML("beforeend", "<input type=radio name=r value=9>"); return l.length; })()', '(() => { const l = f.elements; const n = l.length; f.lastChild.remove(); return n - l.length; })()',
	'f.elements.namedItem("nope")', 'f.elements.namedItem("")', 'f.elements[""]', 'f[""]', 'f.elements.length', 'Array.isArray(f.elements)', 'typeof f.r.forEach', '[...f.r].length', '[...f.elements].length',
	'(() => { const n = f.querySelector("[name=t]"); n.name = "tt"; const a = typeof f.t; n.remove(); return a + "," + typeof f.t; })()',
	'(() => { const i = document.createElement("input"); i.id = "only"; f.append(i); const x = f.only === i; i.removeAttribute("id"); return x + "," + (f.only === i); })()',
	'f.r.value = "nope"', 'f.r.value', 'f.toString === HTMLFormElement.prototype.toString'])
	r.push(s + '=' + t(s));
for (const s of ['delete f.a', 'delete f[0]', 'delete f.elements.a', 'delete f.elements[0]', '(f.elements[0] = 5)', '(f[0] = 5)', '(f.a = 5)', '(f.elements.a = 5)'])
	r.push('strict ' + s + '=' + st(s));
for (const s of ['delete f[0]', 'delete f.elements.a', 'delete f.elements[0]', '(f.elements[0] = 5)', '(f[0] = 5)', '(f.a = 5)', '(f.elements.a = 5)', 'delete f[99]', '(f.r[0] = 5)', 'delete f.r[0]',
	'Object.defineProperty(f, "a", {value: 1})', 'Object.defineProperty(f, "0", {value: 1})', 'Object.defineProperty(f, "zz2", {value: 1}).zz2', 'Object.defineProperty(f.elements, "a", {value: 1})', 'Object.defineProperty(f.elements, "zz2", {value: 1}).zz2',
	'f.r === f.r', 'f.elements.r === f.r', 'f.elements.namedItem("r") === f.elements.r', 'f.elements.item(99)', 'f.elements.item(-1)', 'f.elements.namedItem("b") === f.elements.b',
	'(() => { const d = document.createElement("form"); d.innerHTML = "<input name=x><img name=y><input type=image name=z>"; return [typeof d.x, typeof d.y, typeof d.z, d.length, d.elements.length].join(); })()',
	'(() => { const i = document.createElement("input"); i.setAttribute("form", "f"); i.name = "detached"; return [typeof f.detached, f.elements.length].join(); })()',
	'(() => { const i = document.createElement("input"); i.setAttribute("form", "nope"); i.name = "inner"; f.append(i); const x = typeof f.inner; i.remove(); return x; })()',
	'Object.getOwnPropertyNames(f.elements.r).join()', 'f.elements.r.length', 'String(Object.getOwnPropertyDescriptor(f.r, "0").enumerable)',
	])
	r.push(s + '=' + st(s));
console.log(r.join(' | '));
</script>`)
	want := "log: f.length=number:11 | f[0].name=string:a | f[1].name=string:b | f[5]=HTMLInputElement | f[6].name=string:fs | f.a=HTMLInputElement | f.b=HTMLInputElement | f.r=RadioNodeList(3) | f.r.value=string:3 | f.action=HTMLInputElement | f.method=HTMLSelectElement | f.im=HTMLImageElement | f.ib=undefined:undefined | f.fs=HTMLFieldSetElement | f.ext=HTMLInputElement | f.c=HTMLInputElement | f.nope=undefined:undefined | f.id=string:f | f.elements=HTMLFormControlsCollection(11) | f.elements.length=number:11 | f.elements.a=HTMLInputElement | f.elements.r=RadioNodeList(3) | f.elements.r.value=string:3 | f.elements.im=undefined:undefined | f.elements.ib=undefined:undefined | f.elements.namedItem(\"r\")=RadioNodeList(3) | f.elements.namedItem(\"b\").name=string:b | f.elements.item(2).name=string:r | f.elements[2].name=string:r | f.elements === f.elements=boolean:true | Object.getOwnPropertyNames(f).join()=string:0,1,2,3,4,5,6,7,8,9,10 | Object.getOwnPropertyNames(f.elements).join()=string:0,1,2,3,4,5,6,7,8,9,10,a,b,r1,r,action,fs,c,method,t,ext | JSON.stringify(Object.getOwnPropertyDescriptor(f, \"a\"))=string:{\"value\":{},\"writable\":false,\"enumerable\":false,\"configurable\":true} | JSON.stringify(Object.getOwnPropertyDescriptor(f, \"0\"))=string:{\"value\":{},\"writable\":false,\"enumerable\":true,\"configurable\":true} | JSON.stringify(Object.getOwnPropertyDescriptor(f.elements, \"b\"))=string:{\"value\":{},\"writable\":false,\"enumerable\":true,\"configurable\":true} | \"a\" in f=boolean:true | 0 in f=boolean:true | 9 in f=boolean:true | delete f.a=boolean:true | typeof f.a=string:object | (f.zz = 1, f.zz)=number:1 | (f[0] = 5, f[0].name)=string:a | Object.keys(f).join()=string:0,1,2,3,4,5,6,7,8,9,10,zz | f.r instanceof RadioNodeList=boolean:true | f.r instanceof NodeList=boolean:true | Object.getPrototypeOf(f.elements) === HTMLFormControlsCollection.prototype=boolean:true | HTMLFormControlsCollection.prototype instanceof HTMLCollection=boolean:true | (f.r.value = \"2\", f.r[1].checked)=boolean:true | f.r.value=string:2 | (document.getElementById(\"r1\").remove(), f.r.length)=number:2 | (f.b.name = \"b2\", typeof f.b)=string:object | f.b.name=string:b2 | f.b2.name=string:b2 | f.elements.b2.name=string:b2 | (f.appendChild(document.createElement(\"input\")).name = \"late\", f.late.name)=string:late | f.length=number:11 | delete f[0]=boolean:false | delete f.elements.a=boolean:false | delete f.elements[0]=boolean:false | (f.a = 5, typeof f.a)=string:object | (f.elements.a = 5, typeof f.elements.a)=string:object | (f.elements[0] = 5, typeof f.elements[0])=string:object | (f.elements.zz = 5, f.elements.zz)=number:5 | Object.keys(document.forms).join()=string:0 | document.forms.namedItem(\"f\") === f=boolean:true | Object.getOwnPropertyNames(f.r).join()=string:0,1 | f.r.item(0).value=string:2 | Object.getPrototypeOf(RadioNodeList.prototype) === NodeList.prototype=boolean:true | Object.getOwnPropertyNames(RadioNodeList.prototype).join()=string:value,constructor | Object.getOwnPropertyNames(HTMLFormControlsCollection.prototype).join()=string:namedItem,constructor | (() => { const l = f.r; f.insertAdjacentHTML(\"beforeend\", \"<input type=radio name=r value=9>\"); return l.length; })()=number:3 | (() => { const l = f.elements; const n = l.length; f.lastChild.remove(); return n - l.length; })()=number:1 | f.elements.namedItem(\"nope\")=null | f.elements.namedItem(\"\")=null | f.elements[\"\"]=undefined:undefined | f[\"\"]=undefined:undefined | f.elements.length=number:11 | Array.isArray(f.elements)=boolean:false | typeof f.r.forEach=string:function | [...f.r].length=number:2 | [...f.elements].length=number:11 | (() => { const n = f.querySelector(\"[name=t]\"); n.name = \"tt\"; const a = typeof f.t; n.remove(); return a + \",\" + typeof f.t; })()=string:undefined,undefined | (() => { const i = document.createElement(\"input\"); i.id = \"only\"; f.append(i); const x = f.only === i; i.removeAttribute(\"id\"); return x + \",\" + (f.only === i); })()=string:true,true | f.r.value = \"nope\"=string:nope | f.r.value=string:2 | f.toString === HTMLFormElement.prototype.toString=boolean:true | strict delete f.a=true | strict delete f[0]=TypeError | strict delete f.elements.a=TypeError | strict delete f.elements[0]=TypeError | strict (f.elements[0] = 5)=TypeError | strict (f[0] = 5)=TypeError | strict (f.a = 5)=TypeError | strict (f.elements.a = 5)=TypeError | delete f[0]=TypeError | delete f.elements.a=TypeError | delete f.elements[0]=TypeError | (f.elements[0] = 5)=TypeError | (f[0] = 5)=TypeError | (f.a = 5)=TypeError | (f.elements.a = 5)=TypeError | delete f[99]=true | (f.r[0] = 5)=TypeError | delete f.r[0]=TypeError | Object.defineProperty(f, \"a\", {value: 1})=TypeError: Failed to set a named property 'a' on 'HTMLFormElement': Named property setter is not supported. | Object.defineProperty(f, \"0\", {value: 1})=TypeError: Failed to set an indexed property [0] on 'HTMLFormElement': Index property setter is not supported. | Object.defineProperty(f, \"zz2\", {value: 1}).zz2=1 | Object.defineProperty(f.elements, \"a\", {value: 1})=TypeError: Failed to set a named property 'a' on 'HTMLFormControlsCollection': Named property setter is not supported. | Object.defineProperty(f.elements, \"zz2\", {value: 1}).zz2=1 | f.r === f.r=true | f.elements.r === f.r=true | f.elements.namedItem(\"r\") === f.elements.r=true | f.elements.item(99)=null | f.elements.item(-1)=null | f.elements.namedItem(\"b\") === f.elements.b=false | (() => { const d = document.createElement(\"form\"); d.innerHTML = \"<input name=x><img name=y><input type=image name=z>\"; return [typeof d.x, typeof d.y, typeof d.z, d.length, d.elements.length].join(); })()=object,object,undefined,1,1 | (() => { const i = document.createElement(\"input\"); i.setAttribute(\"form\", \"f\"); i.name = \"detached\"; return [typeof f.detached, f.elements.length].join(); })()=undefined,11 | (() => { const i = document.createElement(\"input\"); i.setAttribute(\"form\", \"nope\"); i.name = \"inner\"; f.append(i); const x = typeof f.inner; i.remove(); return x; })()=undefined | Object.getOwnPropertyNames(f.elements.r).join()=0,1 | f.elements.r.length=2 | String(Object.getOwnPropertyDescriptor(f.r, \"0\").enumerable)=true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestManyFormControls checks the names of a form of many controls,
// looked up in an index, against its elements one by one: ids alone,
// names alone, ids that are their names, and names many share, as the
// document changes.
func TestManyFormControls(t *testing.T) {
	_, l := open(t, `<form id=f></form><script>
const f = document.getElementById('f');
for (let i = 0; i < 200; i++) {
	const e = document.createElement(i % 5 ? 'input' : 'select');
	if (i % 3 === 0) e.id = 'i' + i;
	if (i % 2 === 0) e.name = 'n' + (i % 10);
	if (i % 7 === 0) e.id = e.name = 'same' + i;
	f.append(e);
}
const check = () => {
	const bad = [];
	for (const name of ['i3', 'i9', 'n0', 'n4', 'same14', 'same0', 'i199', 'n1', 'nope', 'same7']) {
		const want = [...f.elements].filter(e => e.id === name || e.getAttribute('name') === name);
		const got = f.elements.namedItem(name), viaForm = f[name];
		const list = got === null ? [] : got instanceof RadioNodeList ? [...got] : [got];
		if (list.length !== want.length || list.some((e, i) => e !== want[i]) || (want.length && viaForm !== got))
			bad.push(name + ':' + list.length + '/' + want.length);
	}
	return bad.join() || 'ok';
};
const r = [check()];
f.children[3].remove();
f.children[10].name = 'n4';
f.children[20].removeAttribute('id');
r.push(check(), f.length, f.n4.length);
console.log(r.join(' '));
</script>`)
	if got, want := strings.Join(l.out, "|"), "log: ok ok 199 18"; got != want {
		t.Fatalf("console %q, want %q", got, want)
	}
}

// TestLargeFrame checks that a function with as many locals as a bundled
// module's, whose frame is larger than warp's default stack, runs as it does
// in Chrome.
func TestLargeFrame(t *testing.T) {
	var b strings.Builder
	b.WriteString("<script>(function () {\n")
	for i := range 10000 {
		fmt.Fprintf(&b, "var v%d = %d;\n", i, i)
	}
	b.WriteString("var s = 0;\n")
	for i := range 10000 {
		fmt.Fprintf(&b, "s += v%d;\n", i)
	}
	b.WriteString("console.log(s);\n})();</script>")
	_, l := open(t, b.String())
	if got := strings.Join(l.out, "|"); got != "log: 49995000" {
		t.Fatalf("console: %s", got)
	}
}

// TestTimeoutRunsNotCompiles checks that a task's time bound counts the
// time its script runs, not the time it takes to compile, which for a
// large bundle on a busy machine can be longer than the bound. The first
// script's statements are in a function it never calls: compiling them
// takes long, running the script takes nothing.
func TestTimeoutRunsNotCompiles(t *testing.T) {
	var b strings.Builder
	b.WriteString("<script>function never(o) {\n")
	for i := range 400000 {
		fmt.Fprintf(&b, "o.p%d = o.q%d + %d;\n", i%500, i%700, i%900)
	}
	b.WriteString("}\nconsole.log(30000);</script><script>for (;;);</script><script>console.log('next')</script>")
	l := &logger{t: t}
	opt := l.opt()
	opt.Timeout = 300 * time.Millisecond
	opt.Error = func(err error) { l.out = append(l.out, "error: "+err.Error()) }
	r, err := Open([]byte(b.String()), page.Options{Width: 320, Height: 200}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// The endless loop runs past the bound, and the script after it runs.
	if got := strings.Join(l.out, "|"); !strings.HasPrefix(got, "log: 30000|") || !strings.HasSuffix(got, "|log: next") || !strings.Contains(got, "deadline") {
		t.Fatalf("console: %s", got)
	}
}

func TestAnimationEvents(t *testing.T) {
	r, l := open(t, `<style>@keyframes k { from { left: 0 } to { left: 10px } } div { position: relative; width: 10px; height: 10px }
#a { animation: k 0.1s 2 } #b { animation: k 0.1s 0.05s } #c { animation: k 1s } #d { animation: k 1s infinite } #e { animation: k 0.1s -0.25s 3 } #f { animation: k 1s }</style>
<div id=a></div><div id=b></div><div id=c></div><div id=d></div><div id=e></div><div id=f></div><script>
const out = [];
for (const id of 'abcdef') for (const ty of ['animationstart', 'animationiteration', 'animationend', 'animationcancel'])
	document.getElementById(id).addEventListener(ty, e => out.push([id, e.type, e.animationName, e.type == 'animationcancel' ? e.elapsedTime > 0.25 && e.elapsedTime < 0.4 : Math.round(e.elapsedTime * 1000) / 1000, e.pseudoElement, e.constructor.name, '' + e.bubbles + e.cancelable].join(':')));
document.body.addEventListener('animationend', e => out.push('body:' + e.target.id));
out.push('sync:' + out.length);
setTimeout(() => { document.getElementById('c').style.display = 'none'; document.getElementById('d').style.animationName = 'none'; document.getElementById('f').remove(); }, 300);
setTimeout(() => {
	const e = new AnimationEvent('animationend', {animationName: 'x', elapsedTime: 2, bubbles: true});
	out.push('ctor:' + e.animationName + e.elapsedTime + e.bubbles + (e instanceof Event), typeof AnimationEvent, String(new AnimationEvent('x').animationName));
	console.log(out.join('|'));
}, 600);
</script>`)
	for range 50 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it.
	want := "log: sync:0|a:animationstart:k:0::AnimationEvent:truetrue|c:animationstart:k:0::AnimationEvent:truetrue|d:animationstart:k:0::AnimationEvent:truetrue|e:animationstart:k:0.25::AnimationEvent:truetrue|f:animationstart:k:0::AnimationEvent:truetrue|b:animationstart:k:0::AnimationEvent:truetrue|e:animationend:k:0.3::AnimationEvent:truetrue|body:e|a:animationiteration:k:0.1::AnimationEvent:truetrue|b:animationend:k:0.1::AnimationEvent:truetrue|body:b|a:animationend:k:0.2::AnimationEvent:truetrue|body:a|f:animationcancel:k:true::AnimationEvent:truetrue|c:animationcancel:k:true::AnimationEvent:truetrue|d:animationcancel:k:true::AnimationEvent:truetrue|ctor:x2truetrue|function|"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestTransitionEvents(t *testing.T) {
	r, l := open(t, `<style>#a,#b,#c,#d{width:10px;height:10px;background:red;position:relative;left:0}</style>
<div id=a></div><div id=b></div><div id=c></div><div id=d></div><script>
const out = [], t0 = performance.now();
for (const id of 'abcd') for (const ty of ['transitionrun', 'transitionstart', 'transitionend', 'transitioncancel'])
	document.getElementById(id).addEventListener(ty, e => out.push([id, e.type, e.propertyName, e.type == 'transitioncancel' ? e.elapsedTime > 0.15 && e.elapsedTime < 0.25 : e.elapsedTime, e.pseudoElement, e.constructor.name, '' + e.bubbles + e.cancelable].join(':')));
document.body.addEventListener('transitionend', e => out.push('body:' + e.target.id));
const a = document.getElementById('a'), b = document.getElementById('b'), c = document.getElementById('c'), d = document.getElementById('d');
getComputedStyle(a).left; getComputedStyle(b).left; getComputedStyle(c).left; getComputedStyle(d).left;
a.style.transition = 'left 0.1s'; b.style.transition = 'left 0.1s 0.05s, top 0.2s -0.1s'; c.style.transition = 'left 0.3s'; d.style.transition = 'left 0.3s';
getComputedStyle(a).left; getComputedStyle(b).left; getComputedStyle(c).left; getComputedStyle(d).left;
a.style.left = '50px'; b.style.left = '50px'; b.style.top = '5px'; c.style.left = '50px'; d.style.left = '50px';
getComputedStyle(a).left;
out.push('sync:' + out.length);
setTimeout(() => { c.style.display = 'none'; d.style.left = '10px'; }, 200);
setTimeout(() => {
	const e = new TransitionEvent('transitionend', {propertyName: 'x', elapsedTime: 2, pseudoElement: '::after', bubbles: true});
	out.push('ctor:' + e.propertyName + e.elapsedTime + e.pseudoElement + e.bubbles + (e instanceof Event), typeof AnimationEvent, String(new TransitionEvent('x').propertyName));
	console.log(out.join('|'));
}, 600);
</script>`)
	for range 50 {
		r.Advance(16 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// As Chrome logs it.
	want := "log: sync:0|a:transitionrun:left:0::TransitionEvent:truetrue|a:transitionstart:left:0::TransitionEvent:truetrue|b:transitionrun:left:0::TransitionEvent:truetrue|c:transitionrun:left:0::TransitionEvent:truetrue|c:transitionstart:left:0::TransitionEvent:truetrue|d:transitionrun:left:0::TransitionEvent:truetrue|d:transitionstart:left:0::TransitionEvent:truetrue|b:transitionstart:left:0::TransitionEvent:truetrue|a:transitionend:left:0.1::TransitionEvent:truetrue|body:a|b:transitionend:left:0.1::TransitionEvent:truetrue|body:b|c:transitioncancel:left:true::TransitionEvent:truetrue|d:transitioncancel:left:true::TransitionEvent:truetrue|d:transitionrun:left:0::TransitionEvent:truetrue|d:transitionstart:left:0::TransitionEvent:truetrue|d:transitionend:left:0.3::TransitionEvent:truetrue|body:d|ctor:x2::aftertruetrue|function|"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestWindowClass(t *testing.T) {
	_, l := open(t, `<script>
let e; try { new Window(); } catch (x) { e = x.name; }
console.log(window instanceof Window, typeof Window, e, document instanceof Window, window instanceof EventTarget, String(window), document instanceof EventTarget, document.documentElement instanceof Node);
</script>`)
	// As Chrome logs it.
	want := "log: true function TypeError false true [object Window] true true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestDOMExceptions(t *testing.T) {
	_, l := open(t, `<body><div id=a></div><script>
const a = document.getElementById('a');
try { a.appendChild(document.body); } catch (e) { console.log(e.name, e instanceof DOMException); }
try { document.querySelector('a >'); } catch (e) { console.log(e.name); }
try { document.createElement('1x'); } catch (e) { console.log(e.name); }
console.log(document.body.innerHTML.length > 0, a.getBoundingClientRect().width, typeof a.style.setProperty);
</script></body>`)
	want := "log: HierarchyRequestError true|log: SyntaxError|log: InvalidCharacterError|log: true 304 function"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

func TestUncaught(t *testing.T) {
	var errs []string
	r, err := Open([]byte(`<body><script>
setTimeout(() => { throw new Error('boom') }, 1);
undefinedFunction();
</script></body>`), page.Options{}, Options{Error: func(err error) { errs = append(errs, err.Error()) }})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(time.Second)
	if len(errs) != 2 || !strings.Contains(errs[0], "undefinedFunction") || !strings.Contains(errs[1], "boom") {
		t.Fatalf("errors: %q", errs)
	}
}

// TestWindowOnerror checks that the window's onerror takes an uncaught
// error's message, file, line, column and error, and cancels its report
// returning true, as in Chrome, that an ErrorEvent keeps the fields it is
// made with, and that an error an error listener throws is reported
// without firing error again: Google's account widget reads the message
// its onerror is given as a string, and throws when it is not.
func TestWindowOnerror(t *testing.T) {
	var errs, out []string
	r, err := Open([]byte(`<body><script>
onerror = function (m, f, l, c, e) {
	console.log('onerror', arguments.length, m, f, l, c, e && e.message);
	return m.indexOf('quiet') >= 0;
};
const ev = new ErrorEvent('error', {message: 'm', filename: 'f.js', lineno: 3, colno: 4});
console.log(ev.message, ev.filename, ev.lineno, ev.colno);
setTimeout(() => { throw new Error('quiet') }, 1);
setTimeout(() => { throw new Error('loud') }, 2);
setTimeout(() => {
	onerror = null;
	addEventListener('error', () => { throw new Error('again') });
	throw new Error('first');
}, 3);
</script></body>`), page.Options{BaseURL: "https://e.test/p.html"}, Options{
		Console: func(level, msg string) { out = append(out, msg) },
		Error:   func(err error) { errs = append(errs, err.Error()) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(time.Second)
	want := "m f.js 3 4|onerror 5 Uncaught Error: quiet https://e.test/p.html 8 26 quiet|onerror 5 Uncaught Error: loud https://e.test/p.html 9 26 loud"
	if got := strings.Join(out, "|"); got != want {
		t.Errorf("console:\n%s\nwant\n%s", got, want)
	}
	if len(errs) != 3 || !strings.Contains(errs[0], "loud") || !strings.Contains(errs[1], "again") || !strings.Contains(errs[2], "first") {
		t.Errorf("errors: %q, want loud, then again and first once each", errs)
	}
}

// TestUnhandledRejection checks that a promise rejected with no handler
// fires unhandledrejection at the window, its reason reported unless a
// listener cancels it, and rejectionhandled once one is attached, as
// Chrome's do, while one handled before the task ends does neither.
func TestUnhandledRejection(t *testing.T) {
	var errs, out []string
	r, err := Open([]byte(`<body><script>
addEventListener('unhandledrejection', e => {
	console.log('unhandled', e.reason, e.promise instanceof Promise, e.cancelable, e instanceof PromiseRejectionEvent);
	if (e.reason === 'quiet') e.preventDefault();
});
addEventListener('rejectionhandled', e => console.log('handled', e.reason));
Promise.reject('loud');
Promise.reject('quiet');
Promise.reject('caught').catch(() => {});
window.late = Promise.reject('late');
</script></body>`), page.Options{}, Options{
		Console: func(level, msg string) { out = append(out, msg) },
		Error:   func(err error) { errs = append(errs, err.Error()) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(time.Millisecond)
	if _, err := r.Run("t", "late.catch(() => {})"); err != nil {
		t.Fatal(err)
	}
	r.Advance(time.Millisecond)
	want := "unhandled loud true true true|unhandled quiet true true true|unhandled late true true true|handled late"
	if got := strings.Join(out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	if len(errs) != 2 || !strings.Contains(errs[0], "uncaught (in promise) loud") || !strings.Contains(errs[1], "uncaught (in promise) late") {
		t.Fatalf("errors: %q", errs)
	}
}

func TestComputedStyle(t *testing.T) {
	r, l := open(t, `<style>body{margin:8px} #a{width:50%;padding:2px;color:#0a0;cursor:pointer} #a:hover{color:red}</style><body><div id=a>x</div><div style="display:none"><b id=b>n</b></div><script>
const a = document.getElementById('a');
const cs = getComputedStyle(a);
console.log(cs.width, cs.paddingLeft, cs.getPropertyValue('color'), cs.cursor, getComputedStyle(document.getElementById('b')).fontWeight);
a.style.width = '100px';
console.log(cs.width);
try { cs.color = 'blue'; } catch (e) { console.log(e.name); }
</script></body>`)
	want := "log: 152px 2px rgb(0, 170, 0) pointer 700|log: 100px|log: NoModificationAllowedError"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	l.out = nil
	x, y, w, h, _ := r.Page().ElementByID("a").Bounds()
	r.Page().MouseMove(x+w/2, y+h/2, page.Mods{})
	if _, err := r.Run("t", "console.log(getComputedStyle(a).color)"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(l.out, "|"); got != "log: rgb(255, 0, 0)" {
		t.Fatalf("hovered: %q", got)
	}
}

func TestParseTimeScripts(t *testing.T) {
	files := map[string]string{
		"https://x.test/d.js":       `console.log('defer', document.readyState, !!document.getElementById('end'))`,
		"https://x.test/a.js":       `console.log('async'); document.write('<b>lost</b>')`,
		"https://x.test/lib/m.js":   `import { two } from './two.js'; export const one = 1 + two - 1; export const at = import.meta.url;`,
		"https://x.test/lib/two.js": `export const two = 2;`,
		"https://x.test/w.js":       `document.write('<i id=ext>from w.js</i>')`,
	}
	l := &logger{t: t}
	opt := page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/", Resources: func(u string, _ page.Kind) ([]byte, error) {
		s, ok := files[u]
		if !ok {
			return nil, fmt.Errorf("no %s", u)
		}
		return []byte(s), nil
	}}
	r, err := Open([]byte(`<body><p id=a>a</p><script defer src=d.js></script><script async src=a.js></script><script>
console.log('inline', document.readyState, !!document.getElementById('a'), !!document.getElementById('b'));
document.write('<p id=w>written</p><scr' + 'ipt>console.log("nested", !!document.getElementById("w"))</scr' + 'ipt>');
console.log('after write', !!document.getElementById('w'), document.getElementById('w').nextElementSibling.localName);
</script><script type=module>
import { one, at } from './lib/m.js';
const { two } = await import('./lib/two.js');
console.log('module', one, two, at, document.readyState);
</script><script src=w.js></script><p id=b>b</p><p id=end></p></body>`), opt, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	want := "log: inline loading true false|log: nested true|log: after write true script|log: async|warn: document.write from a script run after parsing was ignored|log: defer interactive true|log: module 2 2 https://x.test/lib/m.js interactive"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
	var ids []string
	for _, n := range r.Page().Body().Children() {
		if id := n.ID(); id != "" {
			ids = append(ids, id)
		}
	}
	if got := strings.Join(ids, " "); got != "a w ext b end" {
		t.Fatalf("body ids %s", got)
	}
}

// TestDocumentWrite checks that document.write during parsing builds the
// tree Chrome does from testdata/write.html.
func TestDocumentWrite(t *testing.T) {
	src, err := os.ReadFile("testdata/write.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/write.want")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	r, err := Open(src, page.Options{Width: 320, Height: 200}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got := r.Page().DocumentElement().OuterHTML(); got != strings.TrimSpace(string(want)) {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// TestTreeWalker checks TreeWalker and NodeIterator against what Chrome
// logs for testdata/treewalker.html.
func TestTreeWalker(t *testing.T) {
	src, err := os.ReadFile("testdata/treewalker.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/treewalker.want")
	if err != nil {
		t.Fatal(err)
	}
	_, l := open(t, string(src))
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
}

// TestSVGLength checks getTotalLength and getPointAtLength against what
// Chrome logs for testdata/svglength.html.
func TestSVGLength(t *testing.T) {
	src, err := os.ReadFile("testdata/svglength.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/svglength.want")
	if err != nil {
		t.Fatal(err)
	}
	_, l := open(t, string(src))
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
}

// TestNodeList checks the NodeLists and HTMLCollections scripts get
// against what Chrome logs for testdata/nodelist.html.
func TestNodeList(t *testing.T) {
	src, err := os.ReadFile("testdata/nodelist.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/nodelist.want")
	if err != nil {
		t.Fatal(err)
	}
	_, l := open(t, string(src))
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
}

// TestSelect checks the options, indexed properties, collections and
// selectedness of select elements, and the Option constructor, against
// what Chrome logs for testdata/select.html and selectedness.html.
func TestSelect(t *testing.T) {
	checkLogs(t, "select", "selectedness")
}

// TestCollections checks the live HTMLCollections and NodeLists of
// documents, nodes, maps, fieldsets and datalists, and the tables'
// collections and members, against what Chrome logs for
// testdata/collections.html and tables.html.
func TestCollections(t *testing.T) {
	checkLogs(t, "collections", "tables")
}

// TestControls checks inputs' and text areas' values, checkedness,
// indeterminate state, radio groups, sanitization, clones and resets
// against what Chrome 143 logs for testdata/controls.html and radios.html.
func TestControls(t *testing.T) {
	checkLogs(t, "controls", "radios")
}

// TestElementInternals checks form-associated custom elements and their
// ElementInternals: form owners, submission values, validity, labels,
// custom states, ARIA and the callbacks, against what Chrome 143 logs for
// testdata/internals.html, internals2.html and internals3.html.
func TestElementInternals(t *testing.T) {
	checkLogs(t, "internals", "internals2", "internals3")
}

// checkLogs checks the last line each testdata page of names logs against
// the one Chrome logs, in its .want file.
func checkLogs(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		src, err := os.ReadFile("testdata/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/" + name + ".want")
		if err != nil {
			t.Fatal(err)
		}
		_, l := open(t, string(src))
		var got string
		for _, s := range l.out {
			if strings.HasPrefix(s, "log: ") {
				got = strings.TrimPrefix(s, "log: ")
			}
		}
		if w := strings.TrimSpace(string(want)); got != w {
			t.Errorf("%s: got\n%s\nwant\n%s", name, got, w)
		}
	}
}

// TestBlobURL checks the blob: URLs scripts make, load as scripts, fetch
// and revoke against what Chrome logs for testdata/bloburl.html.
func TestBlobURL(t *testing.T) {
	src, err := os.ReadFile("testdata/bloburl.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/bloburl.want")
	if err != nil {
		t.Fatal(err)
	}
	r, l := open(t, string(src))
	for range 10 {
		r.Advance(time.Millisecond)
	}
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
}

// TestImageBitmap checks createImageBitmap on a PNG blob, its options and
// its pixels drawn and uploaded as a texture against what Chrome logs for
// testdata/imagebitmap.html.
func TestImageBitmap(t *testing.T) {
	src, err := os.ReadFile("testdata/imagebitmap.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/imagebitmap.want")
	if err != nil {
		t.Fatal(err)
	}
	r, l := open(t, string(src))
	for range 10 {
		r.Advance(time.Millisecond)
	}
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
}

// TestWebGL checks a WebGL context against what Chrome logs for
// testdata/webgl.html: its objects, queries and a triangle drawn and read
// back.
func TestWebGL(t *testing.T) {
	src, err := os.ReadFile("testdata/webgl.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/webgl.want")
	if err != nil {
		t.Fatal(err)
	}
	_, l := open(t, string(src))
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
}

// TestWebGLFloat checks float and half float textures and framebuffers
// against what Chrome logs for testdata/webglfloat.html: uploads, draws,
// blends, filtering with and without the linear extensions, reads, float
// renderbuffers and the packed 16-bit types.
func TestWebGLFloat(t *testing.T) { chromePage(t, "webglfloat") }

// TestWebGLSRGB checks EXT_sRGB against what Chrome logs for
// testdata/webglsrgb.html: sRGB textures decoded when sampled, from bytes
// and from a canvas, and drawing, clearing and blending into sRGB textures
// and renderbuffers, which encode.
func TestWebGLSRGB(t *testing.T) { chromePage(t, "webglsrgb") }

// TestWebGLComposite checks how WebGL canvases cleared to a color at
// alpha 0 show over a black page, as in Chrome: a premultiplied drawing
// buffer's color adds to the page, drawn at its size or scaled, and one
// not premultiplied shows nothing.
func TestWebGLComposite(t *testing.T) {
	r, err := Open([]byte(`<!doctype html><body style="margin:0;background:#000"><style>canvas { float: left }</style>
<canvas width=20 height=20></canvas><canvas width=20 height=20 style="width:40px;height:40px"></canvas><canvas id=un width=20 height=20></canvas>
<script>
for (const c of document.querySelectorAll('canvas')) {
	const gl = c.getContext('webgl', { premultipliedAlpha: c.id != 'un' });
	gl.clearColor(0, 0.8, 1, 0);
	gl.clear(gl.COLOR_BUFFER_BIT);
}
</script>`), page.Options{Width: 120, Height: 60}, (&logger{t: t}).opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for range 3 {
		r.Advance(time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	img := r.Page().Image()
	for _, c := range []struct {
		x, y int
		want uint32
		what string
	}{{10, 10, 0x00ccff, "premultiplied"}, {40, 20, 0x00ccff, "premultiplied and scaled"}, {70, 10, 0, "not premultiplied"}} {
		i := img.PixOffset(c.x, c.y)
		if got := uint32(img.Pix[i])<<16 | uint32(img.Pix[i+1])<<8 | uint32(img.Pix[i+2]); got != c.want {
			t.Errorf("%s canvas at (%d, %d) is %06x, want %06x", c.what, c.x, c.y, got, c.want)
		}
	}
}

// TestWebGLCollect checks that the WebGL context of a canvas the page
// collects is closed with it.
func TestWebGLCollect(t *testing.T) {
	r, _ := open(t, `<body><script>
let kept = document.createElement('canvas').getContext('webgl');
function probe() { document.createElement('canvas').getContext('webgl'); }
</script></body>`)
	if _, err := r.Run("probe", "probe()"); err != nil {
		t.Fatal(err)
	}
	if len(r.gl) != 2 {
		t.Fatalf("%d contexts before collecting, want 2", len(r.gl))
	}
	// How much garbage brings on a full collection is the engine's pacing.
	for i := 0; i < 8 && len(r.gl) != 1; i++ {
		if _, err := r.Run("garbage", "for (let i = 0; i < 2e6; i++) [i, i, i, i];"); err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		r.Page().Collect()
	}
	if len(r.gl) != 1 {
		t.Fatalf("%d contexts after collecting, want the one kept", len(r.gl))
	}
	if v, err := r.Run("check", "kept.drawingBufferWidth"); err != nil || v.String() != "300" {
		t.Fatalf("kept context: %v %v", v, err)
	}
}

// TestWebGPU draws testdata/webgpu.html's triangle through navigator.gpu
// and reads it back through a 2D canvas a frame later. Headless Chrome
// gives no WebGPU adapter here, so its .want is WebGPU's answer by the
// spec.
func TestWebGPU(t *testing.T) {
	src, err := os.ReadFile("testdata/webgpu.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/webgpu.want")
	if err != nil {
		t.Fatal(err)
	}
	r, l := open(t, string(src))
	for range 5 {
		r.Advance(time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
}

// TestWebGPUCompute runs testdata/webgpucompute.html's compute passes,
// render bundles, query sets, copies and views as Chrome does on
// SwiftShader's WebGPU adapter.
func TestWebGPUCompute(t *testing.T) { chromePage(t, "webgpucompute") }

// TestShadowScripted checks the shadow trees scripts attach against what
// Chrome logs for testdata/shadow.html, and that they render as
// declarative ones do.
func TestShadowScripted(t *testing.T) {
	src, err := os.ReadFile("testdata/shadow.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/shadow.want")
	if err != nil {
		t.Fatal(err)
	}
	_, l := open(t, string(src))
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
	shadow := `<style>p{color:red} ::slotted(span){color:blue}</style><p>shadow</p><slot name=b></slot><slot>fallback</slot>`
	r, _ := open(t, style+`<body><div id=h><span slot=b>B</span><i>light</i></div><script>
document.getElementById('h').attachShadow({mode: 'open'}).innerHTML = '`+shadow+`';
</script>`)
	rendersAs(t, r, style+`<body><div id=h><template shadowrootmode=open>`+shadow+`</template><span slot=b>B</span><i>light</i></div>`)
	h := r.Page().ElementByID("h")
	if n := len(h.ChildNodes()); n != 2 {
		t.Fatalf("host has %d children after a render, want its 2", n)
	}
	b, err := r.Page().CreateElement("b")
	if err != nil {
		t.Fatal(err)
	}
	b.SetAttr("slot", "b")
	b.SetText("more")
	if err := h.AppendChild(b); err != nil {
		t.Fatal(err)
	}
	rendersAs(t, r, style+`<body><div id=h><template shadowrootmode=open>`+shadow+`</template><span slot=b>B</span><i>light</i><b slot=b>more</b></div>`)
}

// TestCustomElements checks custom element definitions, upgrades and
// reactions against what Chrome logs for testdata/custom.html.
func TestCustomElements(t *testing.T) {
	src, err := os.ReadFile("testdata/custom.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/custom.want")
	if err != nil {
		t.Fatal(err)
	}
	r, l := open(t, string(src))
	r.Advance(10 * time.Millisecond)
	if got, w := strings.Join(l.out, "\n"), "log: "+strings.TrimSpace(string(want)); got != w {
		t.Fatalf("got\n%s\nwant\n%s", got, w)
	}
}

// TestTextSelection checks the selection API of text fields against what
// Chrome logs for the same script.
func TestTextSelection(t *testing.T) {
	_, l := open(t, `<input id=a value="hello world"><input id=b value="hello world"><textarea id=t>ab
cd</textarea><input id=c value="abc"><input id=u value="a😀b"><input id=k type=checkbox><script>
const [a, b, t, c, u, k] = ['a', 'b', 't', 'c', 'u', 'k'].map(i => document.getElementById(i));
const s = e => e.id + ':' + e.selectionStart + ',' + e.selectionEnd + ',' + e.selectionDirection;
console.log('init', s(a), s(t));
a.focus(); console.log('focus', s(a));
b.value = 'xyz12'; console.log('setval', s(b));
b.setSelectionRange(1, 2); b.value = 'xyz12'; console.log('setsame', s(b));
b.setSelectionRange(1, 2); b.value = 'qq'; console.log('setdiff', s(b));
t.focus(); console.log('tfocus', s(t));
c.setSelectionRange(1, 1); c.select(); console.log('select', s(c));
c.setSelectionRange(2, 1); console.log('rev', s(c));
c.setSelectionRange(1, 2, 'backward'); console.log('back', s(c));
c.setSelectionRange(1, 9); console.log('clamp', s(c));
c.selectionStart = 3; console.log('start', s(c));
c.selectionEnd = 0; console.log('end', s(c));
u.setSelectionRange(1, 3); console.log('astral', s(u));
console.log(k.selectionStart);
try { k.setSelectionRange(0, 0); } catch (e) { console.log(e.name); }
</script>`)
	want := []string{
		"log: init a:0,0,forward t:0,0,forward",
		"log: focus a:0,0,forward",
		"log: setval b:5,5,forward",
		"log: setsame b:1,2,forward",
		"log: setdiff b:2,2,forward",
		"log: tfocus t:0,0,forward",
		"log: select c:0,3,forward",
		"log: rev c:1,1,forward",
		"log: back c:1,2,backward",
		"log: clamp c:1,3,forward",
		"log: start c:3,3,forward",
		"log: end c:0,0,forward",
		"log: astral u:1,3,forward",
		"log: null",
		"log: InvalidStateError",
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("console:\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

func TestCollect(t *testing.T) {
	r, l := open(t, `<body><div id=box></div><p id=keep>k</p><script>
const keep = document.getElementById('keep');
keep.mark = 7;
let held = document.createElement('span');
held.textContent = 'held';
held.mark = 8;
let clicks = 0;
function churn() {
	const box = document.getElementById('box');
	box.innerHTML = '<p class=a title="t">some text <b>bold</b></p>'.repeat(200);
	for (const b of box.querySelectorAll('b')) {
		b.addEventListener('click', () => { b.hit = true; clicks++; });
		b.mark = 1;
	}
}
</script></body>`)
	for range 100 {
		if _, err := r.Run("churn", "churn()"); err != nil {
			t.Fatal(err)
		}
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	// Collections of the JS heap, which garbage brings on, then of Go's
	// let go of every node the churn left.
	for range 2 {
		if _, err := r.Run("garbage", "for (let i = 0; i < 2e6; i++) [i, i, i, i];"); err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		r.Page().Collect()
	}
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if n := r.Page().Stats.Nodes; n > 2000 {
		t.Fatalf("%d nodes after collecting", n)
	}
	if _, err := r.Run("check", `
document.querySelector('#box b').click();
const b = document.querySelector('#box b');
console.log(document.getElementById('keep') === keep, keep.mark, held.mark, held.outerHTML, clicks, b.hit, b.mark,
	document.querySelectorAll('#box p').length);
document.body.append(held);
console.log(document.body.lastChild === held, held.isConnected);`); err != nil {
		t.Fatal(err)
	}
	want := "log: true 7 8 <span>held</span> 1 true 1 200|log: true true"
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestClock checks that with Options.Clock the time scripts read goes on
// as they run, so that a script waiting on it ends, and never back.
func TestClock(t *testing.T) {
	l := &logger{t: t}
	opt := l.opt()
	opt.Clock, opt.Timeout = true, 2*time.Second
	r, err := Open([]byte(`<body><script>
let t = performance.now(), last = t, back = false;
while (performance.now() - t < 20) { const n = performance.now(); back ||= n < last; last = n; }
console.log('waited', back);
setTimeout(() => console.log('later', performance.now() >= last), 0);
</script>`), page.Options{Width: 320, Height: 200}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(time.Millisecond)
	if got := strings.Join(l.out, "|"); got != "log: waited false|log: later true" {
		t.Fatalf("got %q", got)
	}
}

// TestClockTimerFromNow checks that with Options.Clock a timer waits its
// delay from when it is set, as in Chrome: one a long task sets late in its
// run, and one a script sets once the runtime went a while without
// Advance, as a frame's does while its page loads the others, rather than
// from the time the clock was last moved to, which would have it fire as
// soon as the task ends.
func TestClockTimerFromNow(t *testing.T) {
	for _, c := range []struct {
		name, run string
		idle      time.Duration
	}{
		{"long task", "setTimeout(long, 0)", 0},
		{"after idle", "wait()", 300 * time.Millisecond},
	} {
		l := &logger{t: t}
		opt := l.opt()
		opt.Clock, opt.Timeout = true, 2*time.Second
		r, err := Open([]byte(`<body><script>
globalThis.wait = () => {
	const set = performance.now();
	setTimeout(() => console.log('waited', performance.now() - set >= 100), 200);
};
globalThis.long = () => {
	const t = performance.now();
	while (performance.now() - t < 300) {}
	wait();
};
</script>`), page.Options{Width: 320, Height: 200}, opt)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		// The script runs once the clock has caught up with the time the
		// runtime took to start.
		r.Advance(time.Millisecond)
		time.Sleep(c.idle)
		if _, err := r.Run("t", c.run); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(5 * time.Second); len(l.out) == 0 && time.Now().Before(end); {
			r.Advance(time.Millisecond)
			time.Sleep(time.Millisecond)
		}
		if got := strings.Join(l.out, "|"); got != "log: waited true" {
			t.Errorf("%s: got %q", c.name, got)
		}
	}
}

func TestWindowFocus(t *testing.T) {
	r, l := open(t, `<input id=a><input id=b><script>
const a = document.getElementById('a'), b = document.getElementById('b'), log = [];
for (const t of ['focus', 'blur', 'focusin', 'focusout']) {
	addEventListener(t, e => log.push(t + ':' + (e.target === window ? 'window' : e.target.id)), true);
}
globalThis.a = a, globalThis.b = b, globalThis.st = s => console.log(s, document.hasFocus(), document.activeElement.id, a.matches(':focus'), b.matches(':focus'),
	document.body.matches(':focus-within'), log.splice(0).join(','));
</script>`)
	p := r.Page()
	eval := func(s string) {
		t.Helper()
		if _, err := r.Run("t", s); err != nil {
			t.Fatal(err)
		}
	}
	eval(`a.focus(); st('a')`)
	p.SetWindowFocus(false)
	eval(`st('off')`)
	eval(`b.focus(); st('b')`)
	p.SetWindowFocus(true)
	eval(`st('on')`)
	// As Chrome logs it with its window's focus emulated away and back.
	want := strings.Join([]string{
		"log: a true a true false true focus:a,focusin:a",
		"log: off false a false false false blur:a,focusout:a,blur:window",
		"log: b false b false false false ",
		"log: on true b false true true focus:window,focus:b,focusin:b",
	}, "|")
	if got := strings.Join(l.out, "|"); got != want {
		t.Fatalf("console\n%s\nwant\n%s", strings.ReplaceAll(got, "|", "\n"), strings.ReplaceAll(want, "|", "\n"))
	}
}

// TestValidity checks constraint validation against what Chrome 143 logs
// for testdata/validity.html: validity states, willValidate and messages
// of each kind of control, custom errors, invalid events, :valid,
// :invalid, :in-range and :out-of-range, and interactive validation
// before a form submits.
func TestValidity(t *testing.T) { checkLogs(t, "validity") }

// TestBlankFrames checks the windows of iframes that show about:blank,
// realms of the page's origin with documents of their own, as scripts
// reach and script them, against what Chrome logs for
// testdata/blankframes.html.
func TestBlankFrames(t *testing.T) {
	src, err := os.ReadFile("testdata/blankframes.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/blankframes.want")
	if err != nil {
		t.Fatal(err)
	}
	r, l := open(t, string(src))
	r.Advance(50 * time.Millisecond)
	got := ""
	for _, s := range l.out {
		if strings.HasPrefix(s, "log: ") {
			got = strings.TrimPrefix(s, "log: ")
		}
	}
	if w := strings.TrimSpace(string(want)); got != w {
		t.Errorf("got\n%s\nwant\n%s", strings.ReplaceAll(got, " || ", "\n"), strings.ReplaceAll(w, " || ", "\n"))
	}
}

// TestMarkupHandlers checks that the event handler attributes of markup
// parsed for innerHTML and insertAdjacentHTML are handlers in the page,
// detached or not, but not in a document of no window, as Chrome logs.
func TestMarkupHandlers(t *testing.T) {
	src, err := os.ReadFile("testdata/markuphandlers.html")
	if err != nil {
		t.Fatal(err)
	}
	_, l := open(t, string(src))
	if got, want := strings.Join(l.out, "|"), "log: clicked,detached clicked,adjacent clicked"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestFrameWrite checks document.open, write and close on the documents
// of iframes that show about:blank, scripts running in their realms as
// the parser closes them and the documents loading as close ends them,
// against what Chrome logs for testdata/framewrite.html at the URL it was
// served from.
func TestFrameWrite(t *testing.T) {
	src, err := os.ReadFile("testdata/framewrite.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/framewrite.want")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	r, err := Open(src, page.Options{Width: 320, Height: 200, BaseURL: "http://127.0.0.1:48777/ifw.html"}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(400 * time.Millisecond)
	got := ""
	for _, s := range l.out {
		if strings.HasPrefix(s, "log: ") {
			got = strings.ReplaceAll(strings.TrimPrefix(s, "log: "), " @@ ", "\n")
		}
	}
	if w := strings.TrimSpace(string(want)); got != w {
		t.Errorf("got\n%s\nwant\n%s", got, w)
	}
}

// TestReadiness checks the events of a document's loading, readystatechange
// as it becomes interactive and complete, DOMContentLoaded and load, all
// trusted, against what Chrome logs for testdata/readiness.html.
func TestReadiness(t *testing.T) {
	src, err := os.ReadFile("testdata/readiness.html")
	if err != nil {
		t.Fatal(err)
	}
	r, l := open(t, string(src))
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	r.Advance(100 * time.Millisecond)
	want := "log: iframe:load:true:loading:false,doc:readystatechange:true:interactive:false,handler:interactive," +
		"doc:DOMContentLoaded:true:interactive:true,win:DOMContentLoaded:true:interactive:true," +
		"doc:readystatechange:true:complete:false,handler:complete,win:load:true:complete:false"
	if got := strings.Join(l.out, "|"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestMessageTrust checks that the message events the platform fires at a
// window, a MessagePort, a BroadcastChannel and a Worker are trusted, as
// Chrome logs for testdata/messagetrust.html.
func TestMessageTrust(t *testing.T) {
	src, err := os.ReadFile("testdata/messagetrust.html")
	if err != nil {
		t.Fatal(err)
	}
	r, l := open(t, string(src))
	for range 10 {
		booted(t, r)
		r.Advance(50 * time.Millisecond)
	}
	if got, want := strings.Join(l.out, "|"), "log: bc:true,port:true,win:true,worker:true"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestClassCall checks the errors the platform's interfaces throw called
// without new, Chrome's for those with constructors and Illegal
// constructor for the others, in the realm of the interface, and those of
// a script's classes, the language's, against what Chrome logs for
// testdata/classcall.html.
func TestClassCall(t *testing.T) { logsAsChrome(t, "classcall") }

// TestElementInterfaces checks the interfaces of HTML elements of each
// name, HTMLUnknownElement for those HTML gives no other and that are no
// custom element's, the members of the interfaces of obsolete elements,
// and the names customElements.define lets a custom element extend,
// against what Chrome logs for testdata/elementiface.html.
func TestElementInterfaces(t *testing.T) { logsAsChrome(t, "elementiface") }

// TestConstruct checks what new gives for each interface the window has, a
// script's classes extending them and the arguments their constructors
// require, against what Chrome logs for testdata/construct.html.
func TestConstruct(t *testing.T) { logsAsChrome(t, "construct") }

// TestHTMLOrSVGElement checks MathMLElement, the members HTML, SVG and
// MathML elements share, the nonce of each as its attribute, scripts and
// cloning change it, and SVG elements' ancestors and className, against
// what Chrome logs for testdata/htmlorsvg.html.
func TestHTMLOrSVGElement(t *testing.T) { logsAsChrome(t, "htmlorsvg") }

// TestImportMap checks the modules import maps map specifiers to, through
// their imports, scopes and prefixes, the specifiers they block, the maps
// that are not ones, merging the maps a page adds, and import.meta.resolve,
// against what Chrome gives for testdata/importmap.html.
func TestImportMap(t *testing.T) { chromePage(t, "importmap") }

// TestImportMapErrors checks the errors of the specifiers import maps do
// not resolve, of modules whose files do not load, and of
// import.meta.resolve, against what Chrome gives for
// testdata/importmaperr.html.
func TestImportMapErrors(t *testing.T) { chromePage(t, "importmaperr") }

// TestScriptEmptySrc checks that a script whose src is empty, parsed, async,
// deferred, a module or inserted by a script, fetches nothing and fires
// error from a task, against what Chrome gives for
// testdata/scriptemptysrc.html.
func TestScriptEmptySrc(t *testing.T) { chromePage(t, "scriptemptysrc") }

// TestAdoptedStyleSheets checks the sheets documents and shadow roots
// adopt, how they style them and the errors of what they may not adopt,
// against what Chrome gives for testdata/adopted.html.
func TestAdoptedStyleSheets(t *testing.T) { chromePage(t, "adopted") }

// TestScheduler checks scheduler.postTask and scheduler.yield, the order
// they run tasks of each priority in, TaskController, TaskSignal and their
// errors against what Chrome gives for testdata/scheduler.html.
func TestScheduler(t *testing.T) { chromePage(t, "scheduler") }

// TestAbortSignalAny checks AbortSignal.any and AbortSignal.timeout against
// what Chrome gives for testdata/abortany.html.
func TestAbortSignalAny(t *testing.T) { chromePage(t, "abortany") }

// TestNavigatorOrder checks that Navigator's members are in the order
// Chrome has them, as testdata/navorder.html lists them.
func TestNavigatorOrder(t *testing.T) { chromePage(t, "navorder") }

// TestCompressionStream checks CompressionStream and DecompressionStream,
// their formats, what they make and read and their errors, against what
// Chrome gives for testdata/compress.html, which leaves out the bytes of
// data compressed, that zlib and Go's compress packages make differently.
func TestCompressionStream(t *testing.T) { chromePage(t, "compress") }

// TestIdentities checks the interfaces of crypto, an element's dataset,
// performance.eventCounts and a media element's time ranges, and the
// globals Chrome does not have, against what Chrome gives for
// testdata/identities.html.
func TestIdentities(t *testing.T) { chromePage(t, "identities") }

// TestEventTypes checks the interfaces of events whose members their init
// dictionaries give, with Touch, TouchList and UIEvent's, their members,
// conversions, errors and init methods, and the event types
// document.createEvent takes, against what Chrome gives for
// testdata/eventtypes.html.
func TestEventTypes(t *testing.T) { chromePage(t, "eventtypes") }

// TestLoadPath checks that an element's load event stops at its document,
// never reaching the window's listeners, while other events do, and the
// window's own load, against what Chrome gives for testdata/loadpath.html.
func TestLoadPath(t *testing.T) { chromePage(t, "loadpath") }

// TestLoadEvents checks the events a page fires as it loads and is first
// rendered, pageshow and pagereveal among them, against what Chrome gives
// for testdata/loadevents.html.
func TestLoadEvents(t *testing.T) { chromePageFrames(t, "loadevents") }

// TestDetails checks how details elements open and close, from their
// summaries, scripts and the others of their names, and the toggle events
// they fire, against what Chrome gives for testdata/details.html.
func TestDetails(t *testing.T) { chromePage(t, "details") }

// TestDialogs checks dialogs' and popovers' methods, events, focus, close
// requests, light dismiss and invokers against what Chrome gives for the
// same pages driven by the same steps.
func TestDialogs(t *testing.T) {
	for _, name := range []string{"dialogs", "invokers", "dialogkeys", "toplayer", "focusscroll", "closewatchers", "cwapi"} {
		t.Run(name, func(t *testing.T) { chromeDrive(t, name) })
	}
}

// TestBarPress checks the events and focus a press on a box's or the
// viewport's scroll bar gives against Chrome's, its scroll bars shown:
// pointerdown and mousedown on the scroller, mouseup with no click count,
// no click, and focus moving only to a scroller that takes it.
func TestBarPress(t *testing.T) { chromeDrive(t, "barpress") }

// TestResizeObservers checks the entries resize observers give, from the
// first for each target, whatever its size, against what Chrome gives for
// testdata/resizeobserver.html.
func TestResizeObservers(t *testing.T) { chromeDrive(t, "resizeobserver") }

// TestLayoutUnits checks that lengths are laid out in Blink's LayoutUnits,
// 64ths of a pixel cut toward zero, and that resize observers report the
// sizes layout gives, before transforms, against what Chrome gives for
// testdata/layoutunits.html.
func TestLayoutUnits(t *testing.T) { chromeDrive(t, "layoutunits") }

// TestWordBreakStyle checks overflow-wrap, its alias word-wrap, and
// word-break, as getComputedStyle, the CSSOM and CSS.supports give them,
// against Chrome 143's in testdata/wordbreakstyle.html.
func TestWordBreakStyle(t *testing.T) { chromeDrive(t, "wordbreakstyle") }

// TestRubyHiddenRt checks ruby whose rt elements are display: none, by
// the hidden attribute or a rule, on load and toggled, against Chrome
// 143's: such an rt makes no box, so the base text on either side of it
// is one base.
func TestRubyHiddenRt(t *testing.T) { chromeDrive(t, "rubyhidden") }

// TestWordBreak checks where lines break, and the min-content widths
// they give blocks, inline-blocks, flex and grid items and table cells,
// under overflow-wrap and word-break, against Chrome 143's in
// testdata/wordbreak.html.
func TestWordBreak(t *testing.T) { chromeDrive(t, "wordbreak") }

// TestWebAnimations checks the Web Animations API against Chrome's:
// animations' timing, play states, promises and events, keyframes in
// both forms, the errors of bad ones, effects' composite order, filling
// animations replaced, and the styles effects give.
func TestWebAnimations(t *testing.T) { chromeDrive(t, "webanimations") }

// TestFragmentTarget checks the element the fragment of the document's
// URL indicates, which :target matches, as the document loads, as it
// navigates to fragments and with the history API, and the scroll
// positions back and forward restore, against what Chrome gives for
// testdata/fragmenttarget.html#a.
func TestFragmentTarget(t *testing.T) { chromeDrive(t, "fragmenttarget#a") }

// TestNavigationAPI checks window.navigation: its entries, the navigate,
// currententrychange, navigatesuccess, navigateerror and dispose events
// the history API, fragments, links, forms and its own methods fire,
// intercepted navigations with their transitions, scrolling and focus, and
// its errors, against what Chrome gives for testdata/navigationapi.html.
func TestNavigationAPI(t *testing.T) { chromeDrive(t, "navigationapi") }

// TestIndexedDB checks IndexedDB: its interfaces, keys and their order,
// key ranges, upgrades, object stores, indexes, requests and their
// events, cursors, transactions as they start, commit and abort,
// versionchange and blocked events, deleting databases and the errors of
// each, against what Chrome gives for testdata/indexeddb.html.
func TestIndexedDB(t *testing.T) { chromeDrive(t, "indexeddb") }

// TestReflect checks the attributes elements and documents reflect: ARIA's
// and the elements it names, HTML's enumerated attributes and their
// keywords, those inherited, booleans, numbers, URLs and token lists,
// against what Chrome gives for testdata/reflect.html.
func TestReflect(t *testing.T) { chromeDrive(t, "reflect") }

// TestDOMExtras checks the namespace lookups, getElementsByTagNameNS,
// clientLeft and clientTop, scrollIntoViewIfNeeded, getHTML and
// setHTMLUnsafe with the shadow roots they serialize and attach,
// MessageEvent, QuotaExceededError, a style element's disabled, an
// input's valueAsNumber, valueAsDate, stepUp and stepDown, setRangeText,
// showPicker, list, and a shadow root's hit testing and style sheets
// against what Chrome gives for testdata/domextras.html.
func TestDOMExtras(t *testing.T) { chromeDrive(t, "domextras") }

// TestCacheAPI checks caches and the caches it opens: their names and
// order, put, match, matchAll, keys and delete with their options and
// Vary, add and addAll, the bodies they keep and the errors of each,
// against what Chrome gives for testdata/cacheapi.html.
func TestCacheAPI(t *testing.T) { chromeDrive(t, "cacheapi") }

// TestMediaSession checks navigator.mediaSession, the metadata, chapters
// and artwork given it, its playback state, action handlers and position
// state, and navigator.mediaCapabilities, the configurations it takes and
// refuses and its answers, in a window and a worker, against what Chrome
// gives for testdata/mediasession.html.
func TestMediaSession(t *testing.T) { chromeDrive(t, "mediasession") }

// TestMediaDevices checks Encrypted Media Extensions, which support no key
// system, navigator.mediaDevices, which finds no device to capture, the
// legacy getUserMedia, the streams scripts make, the events and errors of
// both, and the media elements' srcObject, sinkId and mediaKeys, against
// what Chrome gives for testdata/mediadevices.html on a computer with no
// camera.
func TestMediaDevices(t *testing.T) { chromeDrive(t, "mediadevices") }

// TestWebLocks checks navigator.locks: requests and the options they take
// and refuse, exclusive and shared locks granted in turn, ifAvailable,
// steal and signal, query, and a worker's locks, against what Chrome
// gives for testdata/weblocks.html.
func TestWebLocks(t *testing.T) { chromeDrive(t, "weblocks") }

// TestStorageEvents checks the storage events windows of a page's
// frames, one of about:blank and one with a document of its own, hear of
// the changes the others make to localStorage and sessionStorage, which
// the tab's frames share, against Chrome 143's.
func TestStorageEvents(t *testing.T) { chromeDrive(t, "storageevents") }

// TestSandboxStorage checks that a frame sandboxed without
// allow-same-origin is of an opaque origin, which its messages carry and
// those sent to its URL's do not reach, with no storage, cookies,
// databases, caches or locks, against Chrome 143's.
func TestSandboxStorage(t *testing.T) { chromeDrive(t, "sandboxstorage") }

// TestStorageManager checks navigator.storage, its estimate of the
// origin's usage of IndexedDB, caches and its file system, persist and
// persisted, and navigator.webkitTemporaryStorage, against Chrome 143's.
func TestStorageManager(t *testing.T) { chromeDrive(t, "storagemanager") }

// TestOPFS checks the origin private file system: handles, names,
// directories and what they list, files, writable streams and their
// locks, moving and removing, and a worker's access handles, against
// Chrome 143's.
func TestOPFS(t *testing.T) { chromeDrive(t, "opfs") }

// TestStructuredClone checks what structuredClone, postMessage to
// windows, ports and workers, history and IndexedDB clone: the platform's
// serializable objects, the others refused with Chrome's errors, and
// transferred ArrayBuffers, ports, ImageBitmaps and streams, against
// Chrome 143's.
func TestStructuredClone(t *testing.T) { chromeDrive(t, "structuredclone") }

// TestInputEvents checks the beforeinput and input events of typing in
// text fields, their inputType, data and other members, a canceled
// beforeinput, edits that change nothing, Enter in fields of one line
// with a form and without, a read-only field, and InputEvent, against
// Chrome 143's.
func TestInputEvents(t *testing.T) { chromeDrive(t, "inputevents") }

// TestDOMQuad checks DOMQuad: its members, its points, the quads fromRect
// and fromQuad make, getBounds, toJSON and its errors, against Chrome
// 143's.
func TestDOMQuad(t *testing.T) { chromeDrive(t, "domquad") }

// TestDocumentCookie checks the cookies document.cookie sets and shows in
// a page, a frame of its site, one of another site and one of its site
// in that, against Chrome 143's.
func TestDocumentCookie(t *testing.T) { chromeDrive(t, "cookie") }

// TestCookieStore checks cookieStore and CookieChangeEvent: their
// members, the cookies get and getAll list, those set and delete write,
// their errors, the change events for cookies the page and its frames
// write, and cookieStore in a frame of another site and a sandboxed one,
// against Chrome 143's.
func TestCookieStore(t *testing.T) { chromeDrive(t, "cookiestore") }

// TestInlineBlockBaselines checks that an inline-block's baseline is the
// bottom margin edge of a block scroll container in its flow rather than
// the last line in it, and that tables give it none, against what Chrome
// gives for testdata/inlineblockbaseline.html.
func TestInlineBlockBaselines(t *testing.T) { chromeDrive(t, "inlineblockbaseline") }

// TestMicrotaskCheckpoints checks that the microtasks of each animation
// frame callback, observer callback and listener of an event the browser
// fires run before the next is called, and those of a script's own
// dispatch after it, against what Chrome gives for
// testdata/microtasks.html.
func TestMicrotaskCheckpoints(t *testing.T) { chromeDrive(t, "microtasks") }

// TestPlatformEvents checks that the events the platform fires, from
// XMLHttpRequest, FileReader, history, messages, images, scripts, abort
// signals and promise rejections, are trusted, and that those it fires
// from a task have each listener's microtasks run as it returns, against
// what Chrome gives for testdata/platformevents.html.
func TestPlatformEvents(t *testing.T) { chromeDrive(t, "platformevents") }

// TestFormDataSubmit checks the formdata events of forms submitting, by
// the user and by scripts, the entries they give and the forms making
// their entry lists, against what Chrome gives for
// testdata/formsubmit.html.
func TestFormDataSubmit(t *testing.T) { chromeDrive(t, "formsubmit") }

// TestFormDataSubmitted checks that a form submits the entries its
// formdata listeners leave, against the query Chrome sent the frame the
// form of testdata/formsubmit.html targets.
func TestFormDataSubmitted(t *testing.T) {
	src, err := os.ReadFile("testdata/formsubmit.html")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	opt := l.opt()
	// The form targets its iframe, which loads what it submits.
	framed := make(chan string, 4)
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Dest == "iframe" {
			framed <- req.Method + " " + req.URL
		}
		return &Response{Body: []byte("ok")}, nil
	}
	r, err := Open(src, page.Options{Width: 800, Height: 600, BaseURL: "http://127.0.0.1:48777/formsubmit.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run("t", "inner = true; f.requestSubmit(document.getElementById('b'))"); err != nil {
		t.Fatal(err)
	}
	want := "GET http://127.0.0.1:48777/xhrdata.txt?t=x&t.dir=ltr&d=%D7%A9%D7%9C%D7%95%D7%9D&d.dir=rtl&b=bv&added=x+y"
	select {
	case got := <-framed:
		if got != want {
			t.Errorf("frame loaded %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Errorf("frame loaded nothing, want %q", want)
	}
}

// TestFormAssociatedSubmit checks the requests forms send with the
// submission values form-associated custom elements give them, strings,
// files and FormData, in a query, a urlencoded body and a multipart one,
// against those Chrome 143 sent for testdata/facesubmit.html.
func TestFormAssociatedSubmit(t *testing.T) {
	src, err := os.ReadFile("testdata/facesubmit.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/facesubmit.want")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	opt := l.opt()
	sent := make(chan string, 4)
	boundary := regexp.MustCompile(`----WebKitFormBoundary\w+`)
	opt.Fetch = func(req *Request) (*Response, error) {
		if req.Dest == "iframe" {
			s := req.Method + " " + req.URL
			if req.Method == "POST" {
				ct, _, _ := strings.Cut(req.Header.Get("Content-Type"), "boundary=")
				if ct != req.Header.Get("Content-Type") {
					ct += "boundary="
				}
				s += " " + ct + " " + strconv.Quote(boundary.ReplaceAllString(string(req.Body), "BOUNDARY"))
			}
			sent <- s
		}
		return &Response{Body: []byte("ok")}, nil
	}
	r, err := Open(src, page.Options{Width: 800, Height: 600, BaseURL: "http://127.0.0.1:48777/facesubmit.html"}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	for i, w := range strings.Split(strings.TrimSpace(string(want)), "\n") {
		if _, err := r.Run("t", []string{"f", "p", "m"}[i]+".submit()"); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-sent:
			if got != w {
				t.Errorf("sent\n%s\nwant\n%s", got, w)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("sent nothing, want %s", w)
		}
	}
}

// TestFormDataEntries checks the entries a FormData made of a form gives,
// for each submitter, with the files of its inputs and the directionality
// of the controls with a dirname, and the errors of submitters it does not
// take, against what Chrome gives for testdata/formdataentries.html.
func TestFormDataEntries(t *testing.T) { chromeDrive(t, "formdataentries") }

// TestDataTransfers checks the DataTransfers scripts make: their items,
// types, files and the file inputs given them, against what Chrome gives
// for testdata/datatransfer.html and datatransfer2.html.
func TestDataTransfers(t *testing.T) {
	for _, name := range []string{"datatransfer", "datatransfer2"} {
		t.Run(name, func(t *testing.T) { chromeDrive(t, name) })
	}
}

// testdataFetch answers the requests to origin with the files of testdata,
// as the server the pages are checked against in Chrome does: 404 for
// none, a type by extension.
func testdataFetch(origin string) func(*Request) (*Response, error) {
	types := map[string]string{".html": "text/html", ".js": "text/javascript", ".mjs": "text/javascript", ".json": "application/json",
		".css": "text/css", ".png": "image/png", ".svg": "image/svg+xml", ".txt": "text/plain", ".woff2": "font/woff2"}
	// Another site, the same files.
	other := strings.Replace(origin, "127.0.0.1", "localhost", 1)
	return func(req *Request) (*Response, error) {
		p, ok := strings.CutPrefix(req.URL, origin)
		if !ok {
			if p, ok = strings.CutPrefix(req.URL, other); !ok {
				return nil, os.ErrNotExist
			}
		}
		p, _, _ = strings.Cut(p, "#")
		p, _, _ = strings.Cut(p, "?")
		b, err := os.ReadFile("testdata/" + p)
		if err != nil {
			return &Response{Status: 404, StatusText: "File not found", Header: http.Header{"Content-Type": {"text/html;charset=utf-8"}}}, nil
		}
		h := http.Header{}
		if t, ok := types[path.Ext(p)]; ok {
			h.Set("Content-Type", t)
		}
		return &Response{Header: h, Body: b}, nil
	}
}

// chromeDrive opens testdata/name.html, runs the steps of name.steps.json
// as testdata's CDP driver runs them in Chrome, rendering every 16ms, a
// frame's document there before the time moves on, as fast as Chrome
// loads it from its local server, and checks window.result, or what it
// returns, against name.want: ["eval", js], ["key", "Enter" | "Space" |
// "Escape"], ["click", x, y], ["clickel", id] and ["wait", ms], each
// followed by 100ms.
func chromeDrive(t *testing.T, name string) {
	t.Helper()
	// Chrome gave the references on Linux, whose AudioLatency sizes
	// differ from Windows'.
	defer func(s string) { audio.GOOS = s }(audio.GOOS)
	audio.GOOS = "linux"
	name, frag, ok := strings.Cut(name, "#")
	if ok {
		frag = "#" + frag
	}
	src, err := os.ReadFile("testdata/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/" + name + ".want")
	if err != nil {
		t.Fatal(err)
	}
	stepsJSON, err := os.ReadFile("testdata/" + name + ".steps.json")
	if err != nil {
		t.Fatal(err)
	}
	var steps [][]any
	if err := json.Unmarshal(stepsJSON, &steps); err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	origin := "http://127.0.0.1:48777/"
	opt := l.opt()
	opt.Fetch = crossOrigin(testdataFetch(origin), "127.0.0.1:48777")
	r, err := Open(src, page.Options{Width: 800, Height: 600, Scrolled: true, BaseURL: origin + name + ".html" + frag, Resources: func(u string, _ page.Kind) ([]byte, error) {
		if p, ok := strings.CutPrefix(u, origin); ok {
			return os.ReadFile("testdata/" + p)
		}
		return nil, os.ErrNotExist
	}}, opt)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	run := func(d time.Duration) {
		for range d / (16 * time.Millisecond) {
			booted(t, r)
			landed(t, r)
			r.Advance(16 * time.Millisecond)
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
		}
	}
	eval := func(js string) wjs.Value {
		v, err := r.Run("step", js)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	click := func(x, y float64) {
		p := r.Page()
		p.MouseMove(x, y, page.Mods{})
		p.MouseDown(x, y, 0, 1, page.Mods{})
		p.MouseUp(x, y, 0, page.Mods{})
		r.Frame()
	}
	keys := map[string][2]string{"Enter": {"Enter", "Enter"}, "Space": {" ", "Space"}, "Escape": {"Escape", "Escape"}, "Tab": {"Tab", "Tab"},
		"Backspace": {"Backspace", "Backspace"}, "Delete": {"Delete", "Delete"}, "Home": {"Home", "Home"}, "a": {"a", "KeyA"}, "b": {"b", "KeyB"}}
	run(300 * time.Millisecond)
	for _, s := range steps {
		switch s[0] {
		case "eval":
			eval(s[1].(string))
			r.Advance(0)
		case "key":
			k := keys[s[1].(string)]
			r.Page().KeyDown(k[0], k[1], page.Mods{})
			r.Page().KeyUp(k[0], k[1], page.Mods{})
			r.Frame()
		case "click":
			click(s[1].(float64), s[2].(float64))
		case "clickel":
			var x, y float64
			if _, err := fmt.Sscan(eval(fmt.Sprintf("(r => (r.x + r.width / 2) + ' ' + (r.y + r.height / 2))(document.getElementById('%s').getBoundingClientRect())", s[1])).String(), &x, &y); err != nil {
				t.Fatal(err)
			}
			click(x, y)
		case "wait":
			run(time.Duration(s[1].(float64)) * time.Millisecond)
		case "viewport":
			r.Page().SetViewport(int(s[1].(float64)), int(s[2].(float64)))
		}
		run(100 * time.Millisecond)
	}
	got := eval("typeof window.result === 'function' ? window.result() : window.result").String()
	g, w := strings.Split(got, "\n"), strings.Split(strings.TrimRight(string(want), "\n"), "\n")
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
}

// TestKeyActivation presses Enter and the space bar at buttons, inputs,
// links, a summary and a div, checking the events they fire and what they
// click against what Chrome gives for testdata/keyact.html, driven with
// the same keys.
func TestKeyActivation(t *testing.T) {
	src, err := os.ReadFile("testdata/keyact.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/keyact.want")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	r, err := Open(src, page.Options{Width: 800, Height: 600, Scrolled: true, BaseURL: "http://127.0.0.1:48777/keyact.html"}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	keys := map[string][2]string{"Enter": {"Enter", "Enter"}, "Space": {" ", "Space"}}
	for _, step := range strings.Split("b:Enter,b:Space,sb:Enter,ib:Space,is:Enter,cb:Space,cb:Enter,rb:Space,tx:Enter,a:Enter,a:Space,s:Enter,s:Space,dv:Enter,dv:Space", ",") {
		id, key, _ := strings.Cut(step, ":")
		if _, err := r.Run("step", fmt.Sprintf("log('-- %s %s'); document.getElementById('%s').focus()", id, key, id)); err != nil {
			t.Fatal(err)
		}
		k := keys[key]
		r.Page().KeyDown(k[0], k[1], page.Mods{})
		r.Page().KeyUp(k[0], k[1], page.Mods{})
		r.Advance(100 * time.Millisecond)
	}
	v, err := r.Run("result", "window.result()")
	if err != nil {
		t.Fatal(err)
	}
	got, w := strings.Split(v.String(), "\n"), strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	for i := range max(len(got), len(w)) {
		var g, x string
		if i < len(got) {
			g = got[i]
		}
		if i < len(w) {
			x = w[i]
		}
		if g != x {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, g, x)
		}
	}
}

// TestFormDataEvent checks the formdata event a form fires as a FormData
// is made of it, against what Chrome gives for testdata/formdata.html.
func TestFormDataEvent(t *testing.T) { chromePage(t, "formdata") }

// TestDocumentDomain checks document.domain, of the documents of a window
// and of others, and the domains it may be set to, against what Chrome
// gives for testdata/domain.html served from an IP address and
// testdata/domain2.html served from a host name.
func TestDocumentDomain(t *testing.T) {
	chromePage(t, "domain")
	chromePageAt(t, "domain2", "http://a.b.example.co.uk:48777/")
}

// logsAsChrome checks that the page testdata/name.html logs last what
// testdata/name.want has, which Chrome logs.
func logsAsChrome(t *testing.T, name string) {
	t.Helper()
	src, err := os.ReadFile("testdata/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/" + name + ".want")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	r, err := Open(src, page.Options{Width: 320, Height: 200, BaseURL: "http://127.0.0.1:48777/" + name + ".html"}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got := ""
	for _, s := range l.out {
		if strings.HasPrefix(s, "log: ") {
			got = strings.TrimPrefix(s, "log: ")
		}
	}
	if w := strings.TrimSpace(string(want)); got != w {
		t.Errorf("got\n%s\nwant\n%s", got, w)
	}
}

// TestTrustedTypes checks trustedTypes, its policies and their values,
// TrustedScripts that eval, the Function constructor and timers compile,
// the types of attributes and properties, the errors, and values passed
// between windows, against what Chrome logs for testdata/trustedtypes.html.
func TestTrustedTypes(t *testing.T) {
	src, err := os.ReadFile("testdata/trustedtypes.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/trustedtypes.want")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	r, err := Open(src, page.Options{Width: 320, Height: 200, BaseURL: "http://127.0.0.1:48777/trustedtypes.html"}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Advance(300 * time.Millisecond)
	got := ""
	for _, s := range l.out {
		if strings.HasPrefix(s, "log: ") {
			got = strings.TrimPrefix(s, "log: ")
		}
	}
	if w := strings.TrimSpace(string(want)); got != w {
		t.Errorf("got\n%s\nwant\n%s", got, w)
	}
}

// TestConnected checks isConnected for nodes in the page, in documents no
// window shows and in shadow trees of both, out of any document, the
// sheet of a style element of such a document, checkVisibility there,
// and elements and a document made in the null namespace, against what
// Chrome logs for testdata/connected.html.
func TestConnected(t *testing.T) {
	src, err := os.ReadFile("testdata/connected.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/connected.want")
	if err != nil {
		t.Fatal(err)
	}
	_, l := open(t, string(src))
	got := ""
	for _, s := range l.out {
		if strings.HasPrefix(s, "log: ") {
			got = strings.TrimPrefix(s, "log: ")
		}
	}
	if w := strings.TrimSpace(string(want)); got != w {
		t.Errorf("got\n%s\nwant\n%s", got, w)
	}
}

// chromePage checks testdata page name, loaded with the files of
// testdata, its timers run, against its want, Chrome's window.result.
func chromePage(t *testing.T, name string) { chromePageAt(t, name, "http://127.0.0.1:48777/") }

// chromePageAt is chromePage for the page served from origin, ending with
// "/".
func chromePageAt(t *testing.T, name, origin string) { chromePageRun(t, name, origin, false) }

// chromePageFrames is chromePage with the page rendered every 16ms as it
// runs, as a browser renders one, for pages whose results depend on when
// frames come.
func chromePageFrames(t *testing.T, name string) {
	chromePageRun(t, name, "http://127.0.0.1:48777/", true)
}

func chromePageRun(t *testing.T, name, origin string, frames bool) {
	t.Helper()
	src, err := os.ReadFile("testdata/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/" + name + ".want")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	opt := page.Options{Width: 320, Height: 200, BaseURL: origin + name + ".html", Resources: func(u string, _ page.Kind) ([]byte, error) {
		if p, ok := strings.CutPrefix(u, origin); ok {
			return os.ReadFile("testdata/" + p)
		}
		return os.ReadFile("testdata/" + path.Base(u))
	}}
	r, err := Open(src, opt, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	if frames {
		for range time.Second / (16 * time.Millisecond) {
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			r.Advance(16 * time.Millisecond)
		}
	} else {
		r.Advance(time.Second)
	}
	v, err := r.Run("result", "window.result")
	if err != nil {
		t.Fatal(err)
	}
	got, w := strings.Split(v.String(), "\n"), strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	for i := range max(len(got), len(w)) {
		var g, x string
		if i < len(got) {
			g = got[i]
		}
		if i < len(w) {
			x = w[i]
		}
		if g != x {
			t.Errorf("line %d:\n got %q\nwant %q", i+1, g, x)
		}
	}
}

// TestCSSOM: the CSSOM of the sheets of style elements and links, of their
// @import rules and of sheets scripts construct, read, changed and guarded
// as Chrome's are.
func TestCSSOM(t *testing.T) {
	for _, name := range []string{"cssomread", "cssomedit", "cssomsheets", "cssominit"} {
		t.Run(name, func(t *testing.T) { chromePage(t, name) })
	}
}

// TestPseudoStyle: getComputedStyle(element, pseudo) reads the pseudo-element
// its argument names as Chrome reads it, the legacy forms with one colon
// or none, the element's own style for null, "" and ::-webkit- names, and
// no values for strings that name none, and gives each pseudo-element its
// style whether or not it generates a box, with the sizes and insets
// layout gave the boxes it does generate, as Chrome does.
func TestPseudoStyle(t *testing.T) { chromePage(t, "pseudostyle") }

// TestFirstLineStyle: getComputedStyle's ::first-line and ::first-letter of
// blocks whose first line is that of a block around them, as Chrome gives
// them: a block's first letter inherits from the first line it is on, and
// that block's ::first-line is then the outer block's, while without a
// first letter each inherits from the element.
func TestFirstLineStyle(t *testing.T) { chromePage(t, "firstlinestyle") }

// TestPlaceholderSize: getComputedStyle's width and height of the
// ::placeholder of text areas and inputs, as Chrome gives them: the box
// layout gave it, its lines wrapped in the text area's content box.
func TestPlaceholderSize(t *testing.T) { chromePage(t, "placeholdersize") }

// TestZoom: CSS zoom as Chrome gives it to script: computed lengths,
// shadows and transforms in unzoomed px, offset, client and scroll sizes
// divided by the effective zoom, getBoundingClientRect in rendered px, zoom
// itself computed as the element's own value, inherit compounding it,
// zero, negative and px values computing to 1, and the values Blink marks
// affected_by_zoom rescaled when inherited explicitly, the others not.
func TestZoom(t *testing.T) { chromePage(t, "zoom") }

// TestFieldSelectionAway: a focused text field reads its selection as
// none at its start while the document's selection is elsewhere, and its
// own once the selection is set in it or it is focused again, as Chrome's
// does.
func TestFieldSelectionAway(t *testing.T) { chromePage(t, "fieldselaway") }

// TestPerformanceTimingNames: measure takes the names of the legacy
// timing's attributes as marks, as Chrome does, an error for those not
// reached, and mark refuses them; mui.com measures from navigationStart.
// The document's fetch is at the time origin here, later in Chrome, so
// the page checks only that its phases are not before it.
func TestPerformanceTimingNames(t *testing.T) { chromePage(t, "perftiming") }

// TestWebkitAlign: text-align's -webkit- values, from center, align
// attributes and a th's, align block children as Chrome aligns them.
func TestWebkitAlign(t *testing.T) { chromePage(t, "webkitalign") }

// TestQuirksTable: a document in quirks mode takes Chrome's quirks.css: a
// table resets its text and font, forms keep a bottom margin and text
// fields size their border box.
func TestQuirksTable(t *testing.T) { chromePage(t, "quirkstable") }

// TestBrokenImageSize: a broken image and an image input take the size
// their style gives them, as Chrome sizes them.
func TestBrokenImageSize(t *testing.T) { chromePage(t, "brokensize") }

// TestCheckboxSize: checkboxes and radios, with and without their
// native appearance, keep a square ratio as Chrome sizes them.
func TestCheckboxSize(t *testing.T) { chromePage(t, "checkboxsize") }

// TestFlexControls: form controls and images in a flex row shrink to
// their content sizes whatever their width, a text field, menu, range or
// file input with a percentage width to nothing, a textarea, a scroll
// container, to its padding, and checkboxes and radios drop their
// padding and border, as in Chrome.
func TestFlexControls(t *testing.T) { chromePage(t, "flexcontrols") }

// TestWebkitMedia: the -webkit- device pixel ratio media features and
// -webkit-transform-3d match and serialize as Chrome's do.
func TestWebkitMedia(t *testing.T) { chromePage(t, "webkitmedia") }

// TestOverflowPair: an overflow pair computes as Blink adjusts it, visible
// beside a scrolling axis to auto, clip to hidden, and a table's to
// visible unless hidden both ways, and lays out so.
func TestOverflowPair(t *testing.T) { chromePage(t, "overflowpair") }

func TestWebGL2(t *testing.T) { chromePage(t, "webgl2") }

func TestWebGL2UniformBlocks(t *testing.T) { chromePage(t, "webgl2ubo") }

// TestWebGLMultisample: an antialiased drawing buffer and multisampled
// renderbuffers are drawn with 4 samples and resolved as Chrome's are.
func TestWebGLUniformStructs(t *testing.T) { chromePage(t, "webglstruct") }

func TestWebGLTransformFeedback(t *testing.T)      { chromePage(t, "webgl2tf") }
func TestWebGLTransformFeedbackQuery(t *testing.T) { chromePage(t, "webgl2tfquery") }

func TestWebGLUniformBlockArrays(t *testing.T) { chromePage(t, "webgl2ubo2") }
func TestWebGLStencil(t *testing.T)            { chromePage(t, "webglstencil") }
func TestWebGLCubeFramebuffers(t *testing.T)   { chromePage(t, "webglcubefb") }
func TestWebGLSamplerArrayLoops(t *testing.T)  { chromePage(t, "webglsamplerloop") }

func TestDOMGaps1(t *testing.T)             { chromePage(t, "domgaps1") }
func TestShadowInlineRects(t *testing.T)    { chromePage(t, "shadowinlinerect") }
func TestUnslottedStyle(t *testing.T)       { chromePage(t, "unslotted") }
func TestBitmapRenderer(t *testing.T)       { chromePage(t, "bitmaprenderer") }
func TestLabelsLive(t *testing.T)           { chromePage(t, "labelslive") }
func TestInternalsGaps(t *testing.T)        { chromePage(t, "internalsgaps") }
func TestCSSAnimationKept(t *testing.T)     { chromePageFrames(t, "cssanimkeep") }
func TestUseTree(t *testing.T)              { chromePage(t, "usetree") }
func TestSVGHit(t *testing.T)               { chromePage(t, "svghit") }
func TestSVGPointerEvents(t *testing.T)     { chromePage(t, "svgpointer") }
func TestSVGCSSTransform(t *testing.T)      { chromePage(t, "svgcssctm") }
func TestSVGTransformAttr(t *testing.T)     { chromePage(t, "svgxformattr") }
func TestCSSAnimTiming(t *testing.T)        { chromePage(t, "cssanimtiming") }
func TestExactMargins(t *testing.T)         { chromePage(t, "exactmargins") }
func TestSVGHitClip(t *testing.T)           { chromePage(t, "svghitclip") }
func TestSVGPresentationAttrs(t *testing.T) { chromePage(t, "svgpresattrs") }
func TestBgBlendCSS(t *testing.T)           { chromePage(t, "bgblendcss") }

func TestWebGLPixelBuffers(t *testing.T) { chromePage(t, "webgl2pbo") }

func TestWebGLMultisample(t *testing.T) {
	chromePage(t, "webgl2msaa")
	// gogpu's software rasterizer rounds resolves to nearest and has no
	// alpha to coverage.
	if !gpu.SoftwareRasterizer() {
		chromePage(t, "webgl2msaaround")
	}
}

// TestSVGClipShape: a clip-path basic shape on SVG elements cuts what
// hits them as Chrome's does, in the reference box Blink's
// SVGResources::ReferenceBoxForEffects gives it: the stroke bounding box
// by default, the object bounding box for fill-box, the viewport for
// view-box; and the shape computes with its box as Chrome serializes it.
func TestSVGClipShape(t *testing.T) { chromePage(t, "svgclipshape") }

// TestClipPathComputed: getComputedStyle gives clip-path as Chrome does:
// a basic shape with its sides, corners and radii shortened, its center
// only if given and its reference box unless border-box; rect() and
// xywh() as inset(); path() data absolute, each segment with its command,
// and invalid data making it none; and the url() of fill, stroke and the
// markers.
func TestClipPathComputed(t *testing.T) { chromePage(t, "clippathcomputed") }

// TestProcessingInstruction checks what Chrome 143 makes of the
// processing instructions scripts make, which cue text's timestamps are.
func TestProcessingInstruction(t *testing.T) {
	_, l := open(t, `<!doctype html><body><script>
const out = [];
const t = f => { try { out.push(String(f())); } catch (e) { out.push(e.name + ': ' + e.message); } };
t(() => document.createProcessingInstruction('1x', 'd'));
t(() => document.createProcessingInstruction('x', 'a?>b'));
t(() => document.createProcessingInstruction('x'));
t(() => document.createProcessingInstruction('xml-stylesheet', 'href="a"'));
const p = document.createProcessingInstruction('tgt', 'some data');
out.push([p.nodeType, p.nodeName, p.target, p.data, p.nodeValue, p.textContent, p.length, Object.prototype.toString.call(p)].join('|'));
const d = document.createElement('div'); d.append('a', p, 'b');
out.push(d.innerHTML + ' | ' + d.textContent + ' | ' + d.childNodes.length);
p.data = 'new'; out.push(d.innerHTML);
const c = p.cloneNode(); out.push(c.target + ' ' + c.data + ' ' + p.isEqualNode(c));
out.push(document.evaluate('count(//processing-instruction())', d, null, 1).numberValue);
document.body.append(d);
out.push(document.evaluate('count(//processing-instruction("tgt"))', document, null, 1).numberValue + ' ' + document.evaluate('string(//processing-instruction())', document, null, 2).stringValue + ' ' + document.evaluate('count(//processing-instruction("no"))', document, null, 1).numberValue);
d.normalize(); out.push(d.childNodes.length);
out.push(new XMLSerializer().serializeToString(p));
console.log(out.join('\n'));
</script></body>`)
	want := `log: InvalidCharacterError: Failed to execute 'createProcessingInstruction' on 'Document': The target provided ('1x') is not a valid name.
InvalidCharacterError: Failed to execute 'createProcessingInstruction' on 'Document': The data provided ('a?>b') contains '?>'.
TypeError: Failed to execute 'createProcessingInstruction' on 'Document': 2 arguments required, but only 1 present.
[object ProcessingInstruction]
7|tgt|tgt|some data|some data|some data|9|[object ProcessingInstruction]
a<?tgt some data?>b | ab | 3
a<?tgt new?>b
tgt new true
1
1 new 0
3
<?tgt new?>`
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("console:\n%s\nwant\n%s", got, want)
	}
}
