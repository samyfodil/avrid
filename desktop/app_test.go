package desktop

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// fakeWindow is a window no one sees. Poll waits for what is sent on evs
// as a window waits for the user, as long as it is asked to or until Wake.
type fakeWindow struct {
	evs   chan window.Event
	wakes chan struct{}

	mu     sync.Mutex
	titles []string
	shown  int
	polls  int
}

func newFakeWindow() *fakeWindow {
	return &fakeWindow{evs: make(chan window.Event, 16), wakes: make(chan struct{}, 1)}
}

func (w *fakeWindow) Wake() {
	select {
	case w.wakes <- struct{}{}:
	default:
	}
}

func (w *fakeWindow) Poll(timeout time.Duration) []window.Event {
	w.mu.Lock()
	w.polls++
	w.mu.Unlock()
	var wait <-chan time.Time
	if timeout >= 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		wait = t.C
	}
	select {
	case e := <-w.evs:
		return []window.Event{e}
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
	go func() { done <- a.run(w) }()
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
log(Object.keys(go).join() + ' ' + Object.keys(go.desktop).join() + ' ' + Object.keys(go.desktop.Calc).join());
(async () => {
	log(await go.desktop.Calc.Add(2, 3));
	log(JSON.stringify(await go.desktop.Calc.Sum([1, 2])));
	for (const call of [() => go.desktop.Calc.Div(1, 0), () => go.desktop.Calc.Crash(), () => go.desktop.Calc.Add(1), () => go.desktop.Calc.Add('a', 1)]) {
		try {
			log('resolved ' + await call());
		} catch (e) {
			log((e instanceof Error) + ' ' + e.message.split('\n')[0]);
		}
	}
	const p = go.desktop.Calc.Add(1, 1);
	log(p instanceof Promise);
	log(await p);
	await go.desktop.Probe.Report(lines);
})();
</script>`
	_, _, p, stop := start(t, Options{
		Assets:     fstest.MapFS{"index.html": {Data: []byte(src)}},
		Bind:       []any{&Calc{base: 100}},
		OnStartup:  hook("startup"),
		OnDomReady: func(ctx context.Context, _ *page.Page) { hook("domready")(ctx) },
		OnShutdown: hook("shutdown"),
	})
	compare(t, report(t, p), []string{
		"desktop Calc,Probe Add,Crash,Div,Sum",
		"105",
		`{"total":3,"terms":[1,2],"note":null}`,
		"true division by zero",
		"true desktop.Calc.Crash panicked: boom",
		"true desktop.Calc.Add takes 2 arguments, not 1",
		"true desktop.Calc.Add: argument 1: json: cannot unmarshal string into Go value of type int",
		"true",
		"102",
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

// Pinger answers the page's pings with pongs, as events.
type Pinger struct{}

// TestEvents checks events both ways: those Go emits reaching the page's
// listeners, those emitted before the page listens too, and those the
// page emits reaching Go's listeners and its own; and the window's title,
// the page's own title not changing it.
func TestEvents(t *testing.T) {
	page := `<!doctype html><title>the page's title</title><script>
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
		if (d === 1) runtime.WindowSetTitle('set by the page').then(() => go.desktop.Probe.Report(lines));
	}, 2);
	runtime.EventsEmit('ticks');
});
runtime.EventsEmit('ping', 1);
</script>`
	var pings []string
	a, w, p, _ := start(t, Options{
		Title:  "app",
		Assets: fstest.MapFS{"index.html": {Data: []byte(page)}},
		OnStartup: func(ctx context.Context) {
			a := FromContext(ctx)
			a.On("ping", func(data json.RawMessage) {
				var n int
				if err := json.Unmarshal(data, &n); err != nil {
					t.Error(err)
				}
				pings = append(pings, string(data))
				a.Emit("pong", map[string]int{"n": n})
			})
			a.On("ticks", func(json.RawMessage) {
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
	bs, _, err := bindAll([]any{&Calc{base: 1}, &Probe{}})
	if err != nil {
		t.Fatal(err)
	}
	files, err := bindings(bs)
	if err != nil {
		t.Fatal(err)
	}
	assets := fstest.MapFS{"index.html": {Data: []byte(`<!doctype html><script type=module>
import {Add, Div} from './bindings/desktop/Calc.js';
import {Report} from './bindings/desktop/Probe.js';
import * as runtime from './bindings/runtime.js';
const lines = [String(await Add(1, 2))];
await Div(1, 0).catch(e => lines.push(e.message));
runtime.EventsOnce('local', d => lines.push('local ' + d));
await runtime.EventsEmit('local', 7);
lines.push(Object.keys(runtime).sort().join());
await Report(lines);
</script>`)}}
	for name, src := range files {
		assets["bindings/"+name] = &fstest.MapFile{Data: []byte(src)}
	}
	_, _, p, _ := start(t, Options{Assets: assets, Bind: []any{&Calc{base: 1}}})
	compare(t, report(t, p), []string{
		"4",
		"division by zero",
		"local 7",
		"EventsEmit,EventsOff,EventsOn,EventsOnMultiple,EventsOnce,Quit,WindowSetTitle",
	})
}

// TestStayHome checks that the window does not leave the app's origin.
func TestStayHome(t *testing.T) {
	page := `<!doctype html><script>
addEventListener('load', async () => {
	if (sessionStorage.been) {
		await go.desktop.Probe.Report(['came back to ' + location.href]);
		return;
	}
	sessionStorage.been = 1;
	location.href = 'https://example.com/';
	setTimeout(() => go.desktop.Probe.Report(['stayed at ' + location.href]), 100);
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
