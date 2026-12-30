package desktop

import (
	"context"
	"fmt"
	"image"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/desktop/internal/gen"
	"github.com/samyfodil/avrid/desktop/internal/testbind"
	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// fakeWindow is a window no one sees. Poll waits for what is sent on evs
// as a window waits for the user, as long as it is asked to or until Wake.
type fakeWindow struct {
	evs   chan host.Event
	wakes chan struct{}

	mu     sync.Mutex
	titles []string
	shown  int
	polls  int
}

func newFakeWindow() *fakeWindow {
	return &fakeWindow{evs: make(chan host.Event, 16), wakes: make(chan struct{}, 1)}
}

func (w *fakeWindow) Wake() {
	select {
	case w.wakes <- struct{}{}:
	default:
	}
}

func (w *fakeWindow) Poll(timeout time.Duration) []host.Event {
	w.mu.Lock()
	w.polls++
	w.mu.Unlock()
	select {
	case e := <-w.evs:
		return []host.Event{e}
	default:
	}
	if timeout == 0 {
		return nil
	}
	var wait <-chan time.Time
	if timeout >= 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		wait = t.C
	}
	select {
	case e := <-w.evs:
		return []host.Event{e}
	case <-w.wakes:
		return nil
	case <-wait:
		return nil
	}
}

func (w *fakeWindow) Show(*image.RGBA, image.Point) error {
	w.mu.Lock()
	w.shown++
	w.mu.Unlock()
	return nil
}

func (w *fakeWindow) SetTitle(t string) error {
	w.mu.Lock()
	w.titles = append(w.titles, t)
	w.mu.Unlock()
	return nil
}

func (w *fakeWindow) SetCursor(string) error { return nil }
func (w *fakeWindow) Size() (int, int)       { return 640, 400 }

// Probe is bound for the test's pages to report what they saw.
type Probe struct{ lines chan []string }

func (p *Probe) Report(lines []string) { p.lines <- lines }

// start runs an app with opt in a fake window, its pages reporting to the
// probe it gives, and stop quits it and is what Run returned.
func start(t *testing.T, opt Options) (a *App, w *fakeWindow, p *Probe, stop func() error) {
	t.Helper()
	p = &Probe{lines: make(chan []string, 4)}
	opt.Bind = append(opt.Bind, p)
	opt.Browser.Console = func(level, msg string) { t.Logf("console %s: %s", level, msg) }
	a, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	w = newFakeWindow()
	done := make(chan error, 1)
	go func() { done <- a.run(w, false) }()
	stop = sync.OnceValue(func() error {
		a.Quit()
		select {
		case err := <-done:
			return err
		case <-time.After(10 * time.Second):
			t.Fatal("Quit did not end Run")
		}
		return nil
	})
	t.Cleanup(func() { stop() })
	return a, w, p, stop
}

func report(t *testing.T, p *Probe) []string {
	t.Helper()
	select {
	case lines := <-p.lines:
		return lines
	case <-time.After(30 * time.Second):
		t.Fatal("the page reported nothing")
	}
	return nil
}

func compare(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("page reported\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestBridge checks the bound methods as the page calls them: their
// results, their errors and panics as rejections, and the arguments they
// take; and that the app's hooks run in order.
func TestBridge(t *testing.T) {
	var mu sync.Mutex
	var hooks []string
	hook := func(name string) func(context.Context) {
		return func(ctx context.Context) {
			mu.Lock()
			defer mu.Unlock()
			if FromContext(ctx) == nil {
				name += " without the app"
			}
			hooks = append(hooks, name)
		}
	}
	src := `<!doctype html><title>page</title><script>
const lines = [];
const log = s => lines.push(String(s));
log(Object.keys(avrid).join() + ' ' + Object.keys(avrid.Calc).join() + ' ' + typeof window.go);
log(avrid.internal.testbind.Box.Open(3).n);
log(avrid.Calc.Add(2, 3));
log(JSON.stringify(avrid.Calc.Sum([1, 2])));
for (const call of [() => avrid.Calc.Div(1, 0), () => avrid.Calc.Crash(), () => avrid.Calc.Add('a', 1)]) {
	try {
		log('returned ' + call());
	} catch (e) {
		log(e.constructor.name + ' ' + e.message.split(':').slice(0, 2).join(':'));
	}
}
log(avrid.Calc.Add(1));
const b = document.createElement('b');
log((avrid.Doc.Mark(b, 'go') === b) + ' ' + b.dataset.mark);
const seen = [];
avrid.Doc.Each([1, 2], n => seen.push(n * 10));
log(seen.join());
log(Object.keys(window).filter(k => k.includes('.')).join() || 'none left');
log(Object.keys(avrid.Folks.One()).join());
(async () => {
	const p = avrid.Doc.Later(21);
	log(p instanceof Promise);
	log(await p);
	log((await avrid.Folks.Some(2)).map(p => p.name).join());
	avrid.Probe.Report(lines);
})();
</script>`
	_, _, p, stop := start(t, Options{
		Assets:     fstest.MapFS{"index.html": {Data: []byte(src)}},
		Bind:       []any{&Calc{base: 100}, &Doc{}, &Folks{}, &testbind.Box{}},
		OnStartup:  hook("startup"),
		OnDomReady: func(ctx context.Context, _ *page.Page) { hook("domready")(ctx) },
		OnShutdown: hook("shutdown"),
	})
	compare(t, report(t, p), []string{
		"Calc,Doc,Folks,Probe,internal Add,Crash,Div,Sum undefined",
		"3",
		"105",
		`{"total":3,"terms":[1,2],"note":null}`,
		"Error division by zero",
		"Error avrid.Calc.Crash panicked: boom",
		"TypeError avrid.Calc.Add: argument 1",
		"101",
		"true go",
		"10,20",
		"none left",
		"id,name,Age,color,friends,tags,byYear,avatar,born,extra,any,point,created,-,with space",
		"true",
		"42",
		"n0,n1",
	})
	if err := stop(); err != nil {
		t.Error(err)
	}
	mu.Lock()
	got := strings.Join(hooks, ", ")
	mu.Unlock()
	if got != "startup, domready, shutdown" {
		t.Errorf("hooks: %s", got)
	}
}

// Doc is bound for its methods that work with the document and with
// functions of the page.
type Doc struct{}

// Mark marks el, which it gives back.
func (Doc) Mark(el page.Node, text string) page.Node {
	el.SetAttr("data-mark", text)
	return el
}

// Each calls fn with each of ns.
func (Doc) Each(ns []int, fn func(int)) {
	for _, n := range ns {
		fn(n)
	}
}

// Later answers with n doubled, as Go settles the promise it gives the
// page: here and now, the page awaiting it until its next task.
func (Doc) Later(c *js.Call, n int) *js.Pending {
	p := c.Pending()
	p.Resolve(n * 2)
	return p
}

// TestEvents checks events both ways: those Go emits reaching the page's
// listeners, those emitted before the page listens too, and those the
// page emits reaching Go's listeners and its own; and the window's title,
// the page's own title not changing it.
func TestEvents(t *testing.T) {
	src := `<!doctype html><title>the page's title</title><script>
const lines = [];
const log = s => lines.push(String(s));
runtime.EventsOn('early', d => log('early ' + JSON.stringify(d)));
runtime.EventsOnce('ping', d => log('page heard its own ping ' + d));
const off = runtime.EventsOn('pong', d => {
	log('pong ' + JSON.stringify(d));
	if (d.n < 3) {
		runtime.EventsEmit('ping', d.n + 1);
		return;
	}
	off();
	runtime.EventsOnMultiple('tick', d => {
		log('tick ' + d);
		if (d === 1) {
			runtime.WindowSetTitle('set by the page');
			avrid.Probe.Report(lines);
		}
	}, 2);
	runtime.EventsEmit('ticks');
});
runtime.EventsEmit('ping', 1);
</script>`
	var pings []string
	a, w, p, _ := start(t, Options{
		Title:  "app",
		Assets: fstest.MapFS{"index.html": {Data: []byte(src)}},
		OnStartup: func(ctx context.Context) {
			a := FromContext(ctx)
			a.On("ping", func(data any) {
				n, ok := data.(float64)
				if !ok {
					t.Errorf("ping with %T", data)
				}
				pings = append(pings, fmt.Sprint(data))
				a.Emit("pong", map[string]int{"n": int(n)})
			})
			a.On("ticks", func(any) {
				for i := range 4 {
					a.Emit("tick", i)
				}
			})
			a.Emit("early", map[string]int{"x": 1})
		},
	})
	compare(t, report(t, p), []string{
		"page heard its own ping 1",
		`early {"x":1}`,
		`pong {"n":1}`,
		`pong {"n":2}`,
		`pong {"n":3}`,
		"tick 0",
		"tick 1",
	})
	if got := strings.Join(pings, " "); got != "1 2 3" {
		t.Errorf("Go heard pings %s", got)
	}
	waitTitle(t, w, "set by the page")
	a.SetTitle("set by Go")
	waitTitle(t, w, "set by the page, set by Go")
}

// redWindow is a fake window that calls red once, as it first shows a
// page whose top left pixel is red.
type redWindow struct {
	*fakeWindow
	once sync.Once
	red  func()
}

func (w *redWindow) Show(img *image.RGBA, at image.Point) error {
	if c := img.RGBAAt(img.Rect.Min.X, img.Rect.Min.Y); c.R == 255 && c.G == 0 && c.B == 0 {
		w.once.Do(w.red)
	}
	return w.fakeWindow.Show(img, at)
}

// TestEventsWhileNavigating checks that an event emitted as the window
// goes to another document, once the one that took events has closed and
// before the next is parsed, waits for the next rather than going to the
// one closed.
func TestEventsWhileNavigating(t *testing.T) {
	assets := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><script>
addEventListener('load', () => { location.href = '/next.html'; });
</script>`)},
		"next.html": {Data: []byte(`<!doctype html><style>html { background: #f00 }</style><script>
runtime.EventsOn('ping', d => avrid.Probe.Report(['ping ' + d.length]));
</script>`)},
	}
	p := &Probe{lines: make(chan []string, 4)}
	errs := make(chan error, 16)
	a, err := New(Options{Assets: assets, Bind: []any{p}, Browser: browser.Options{
		Console: func(level, msg string) { t.Logf("console %s: %s", level, msg) },
		Error: func(err error) {
			select {
			case errs <- err:
			default:
			}
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	w := &redWindow{fakeWindow: newFakeWindow(), red: func() { a.Emit("ping", strings.Repeat("x", 1<<20)) }}
	done := make(chan error, 1)
	go func() { done <- a.run(w, false) }()
	defer func() {
		a.Quit()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Quit did not end Run")
		}
	}()
	select {
	case lines := <-p.lines:
		compare(t, lines, []string{"ping 1048576"})
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(30 * time.Second):
		t.Fatal("the next document did not get the event")
	}
}

// waitTitle waits for the window to have had the titles want, which the
// app sets on the window's goroutine.
func waitTitle(t *testing.T, w *fakeWindow, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; {
		w.mu.Lock()
		got := strings.Join(w.titles, ", ")
		w.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("window titles: %s, want %s", got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestQuit checks that the page's Quit ends Run, and Go's too while the
// window has no events and the page waits for none.
func TestQuit(t *testing.T) {
	quit := `<!doctype html><script>runtime.Quit()</script>`
	shut := make(chan bool, 1)
	_, _, _, stop := start(t, Options{
		Assets:     fstest.MapFS{"index.html": {Data: []byte(quit)}},
		OnShutdown: func(context.Context) { shut <- true },
	})
	select {
	case <-shut:
	case <-time.After(30 * time.Second):
		t.Fatal("the page's Quit did not end Run")
	}
	if err := stop(); err != nil {
		t.Error(err)
	}
	// Go's Quit ends Run at once while the window waits for events and
	// the page for nothing.
	text := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("idle"))
	})
	_, w, _, stop := start(t, Options{Handler: text})
	for end := time.Now().Add(30 * time.Second); ; {
		w.mu.Lock()
		shown := w.shown
		w.mu.Unlock()
		if shown > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("nothing shown")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	began := time.Now()
	if err := stop(); err != nil {
		t.Error(err)
	}
	if d := time.Since(began); d > 100*time.Millisecond {
		t.Errorf("Quit took %v to end Run", d)
	}
}

// TestGeneratedModules checks that the bindings generated as modules call
// Go from the page, as a frontend imports them.
func TestGeneratedModules(t *testing.T) {
	g, err := gen.Generate(gen.Options{Tests: true})
	if err != nil {
		t.Fatal(err)
	}
	assets := fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><script type=module>
import {Add, Div} from './bindings/Calc.js';
import {Report} from './bindings/Probe.js';
import * as runtime from './bindings/runtime.js';
const lines = [String(Add(1, 2))];
try {
	Div(1, 0);
} catch (e) {
	lines.push(e.message);
}
runtime.EventsOnce('local', d => lines.push('local ' + d));
runtime.EventsEmit('local', 7);
lines.push(Object.keys(runtime).sort().join());
Report(lines);
</script>`)}}
	for name, src := range g.Modules {
		assets["bindings/"+name] = &fstest.MapFile{Data: []byte(src)}
	}
	_, _, p, _ := start(t, Options{Assets: assets, Bind: []any{&Calc{base: 1}}})
	compare(t, report(t, p), []string{
		"4",
		"division by zero",
		"local 7",
		"EventsEmit,EventsOff,EventsOn,EventsOnMultiple,EventsOnce,MessageDialog,OnDrop,OpenDirectoryDialog,OpenFileDialog,OpenMultipleFilesDialog,OpenURL,Quit,SaveFileDialog,WindowCenter,WindowClose,WindowGetPosition,WindowGetSize,WindowMinimize,WindowSetMaxSize,WindowSetMinSize,WindowSetPosition,WindowSetSize,WindowSetTitle,WindowStartMove,WindowStartResize,WindowToggleMaximize",
	})
}

// TestStayHome checks that the window does not leave the app's origin.
func TestStayHome(t *testing.T) {
	page := `<!doctype html><script>
addEventListener('load', async () => {
	if (sessionStorage.been) {
		await avrid.Probe.Report(['came back to ' + location.href]);
		return;
	}
	sessionStorage.been = 1;
	location.href = 'https://example.com/';
	setTimeout(() => avrid.Probe.Report(['stayed at ' + location.href]), 100);
});
</script>`
	_, _, p, _ := start(t, Options{Assets: fstest.MapFS{"index.html": {Data: []byte(page)}}})
	compare(t, report(t, p), []string{"stayed at https://app.localhost/"})
}

// TestGoAlone checks an app with no JavaScript: OnDomReady adds Go
// listeners to the document, a click calls Go, which changes the
// document, App.Do changes it from another goroutine, and neither the
// window's goroutine nor the page's wakes while nothing happens.
func TestGoAlone(t *testing.T) {
	doc := `<!doctype html><title>go</title><button id=add>add</button><output id=n>0</output><ul id=log></ul>`
	var clicks int
	a, w, _, stop := start(t, Options{
		Assets: fstest.MapFS{"index.html": {Data: []byte(doc)}},
		OnDomReady: func(ctx context.Context, p *page.Page) {
			add, err := p.Document().QuerySelector("#add")
			if err != nil || add.IsZero() {
				t.Errorf("OnDomReady: no #add: %v", err)
				return
			}
			add.AddEventListener("click", func(*page.Event) {
				clicks++
				n, _ := p.Document().QuerySelector("#n")
				n.SetText(strconv.Itoa(clicks))
			}, page.ListenerOptions{})
		},
	})
	defer stop()
	do := func(fn func(p *page.Page)) {
		t.Helper()
		done := make(chan struct{})
		a.Do(func(p *page.Page) {
			defer close(done)
			fn(p)
		})
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("App.Do did not run")
		}
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var loaded bool
		do(func(p *page.Page) {
			n, _ := p.Document().QuerySelector("#n")
			loaded = p.URL() == Origin+"/" && !n.IsZero()
		})
		if loaded {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the app's document did not load")
		}
	}
	var got string
	do(func(p *page.Page) {
		add, _ := p.Document().QuerySelector("#add")
		add.Click()
		add.Click()
		n, _ := p.Document().QuerySelector("#n")
		got = n.Text()
	})
	if got != "2" {
		t.Errorf("after two clicks #n is %q, want 2", got)
	}
	go a.Do(func(p *page.Page) {
		li, err := p.CreateElement("li")
		if err != nil {
			t.Error(err)
			return
		}
		li.SetText("from another goroutine")
		ul, _ := p.Document().QuerySelector("#log")
		ul.AppendChild(li)
	})
	for end := time.Now().Add(10 * time.Second); got != "from another goroutine"; time.Sleep(10 * time.Millisecond) {
		do(func(p *page.Page) {
			ul, _ := p.Document().QuerySelector("#log")
			got = ul.Text()
		})
		if time.Now().After(end) {
			t.Fatalf("#log is %q", got)
		}
	}
	time.Sleep(200 * time.Millisecond)
	w.mu.Lock()
	before := w.polls
	w.mu.Unlock()
	time.Sleep(500 * time.Millisecond)
	w.mu.Lock()
	after := w.polls
	w.mu.Unlock()
	if after-before > 1 {
		t.Errorf("the window was polled %d times in 500ms with nothing happening", after-before)
	}
}
