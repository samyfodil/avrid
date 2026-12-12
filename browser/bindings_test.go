package browser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/websocket"
	"github.com/samyfodil/avrid/window"
)

// spot is what a typed promise answers with, which js.Encode converts.
type spot struct{ x, y int }

// TestTabGo checks what a program running a tab in a window has to work
// with the page from Go: bindings, which the page's scripts call and get
// their results from there and then, with elements, functions and data
// going both ways, their errors and panics thrown; async bindings, which
// give promises their errors and panics reject; promises Go settles
// later, from a goroutine of its own, the page's goroutine asleep
// meanwhile, and typed ones, with what js.Encode converts; Go workers, which take and post messages;
// Parsed, which adds Go listeners to each document before its scripts
// that wait for the parser run; Do, which changes the document from
// another goroutine; Evaluate; and a Fetch that leaves the requests it
// returns ErrNetwork for to the network, streams included, answering the
// streams it keeps whole.
func TestTabGo(t *testing.T) {
	js.Encode(func(p spot) any { return js.Object{{Name: "x", Value: p.x}, {Name: "y", Value: p.y}} })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		switch r.URL.Path {
		case "/data":
			fmt.Fprint(w, "from the network")
		case "/events":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: streamed\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/ws":
			c, err := websocket.Server(w, r, nil, false)
			if err != nil {
				t.Error(err)
				return
			}
			c.WriteMessage(websocket.Text, []byte(r.URL.RequestURI()))
			c.Close()
		}
	}))
	defer srv.Close()
	release := make(chan struct{})
	waiting := make(chan struct{}, 1)
	ended := make(chan error, 1)
	// The program's store runs on one goroutine of its own, for all the
	// jobs bindings hand it.
	type job struct {
		n      int
		answer *js.Pending
	}
	jobs := make(chan job, 1)
	go func() {
		for j := range jobs {
			waiting <- struct{}{}
			<-release
			j.answer.Resolve(map[string]any{"said": "released", "got": j.n})
		}
	}()
	defer close(jobs)
	win := &wakingWindow{w: 320, h: 200, events: make(chan window.Event, 1), wakes: make(chan struct{}, 1)}
	b, err := New(win, Options{
		Fetch: func(r *Request) ([]byte, error) {
			switch r.URL {
			case "http://app.test/":
				return []byte(`<!doctype html><button id=b>press</button><p id=out></p><script type=module>
window.order = [document.getElementById('b').dataset.go];
document.addEventListener('DOMContentLoaded', () => order.push('loaded'));
</script>`), nil
			case "http://app.test/kept":
				if r.Reply != nil {
					*r.Reply = Reply{Status: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}}
				}
				return []byte("data: kept\n\n"), nil
			}
			return nil, ErrNetwork
		},
		// Socket opens the WebSockets to sock.test at the test server, and
		// leaves the others to the network.
		Socket: func(ctx context.Context, req *js.SocketRequest) (js.Socket, error) {
			u, err := url.Parse(req.URL)
			if err != nil || u.Host != "sock.test" {
				return nil, ErrNetwork
			}
			to, err := url.Parse(strings.Replace(srv.URL, "http:", "ws:", 1) + u.RequestURI())
			if err != nil {
				return nil, err
			}
			key := websocket.NewKey()
			c, _, err := websocket.Dial(ctx, &websocket.Handshake{URL: to, Key: key, Header: [][2]string{{"Host", to.Host},
				{"Connection", "Upgrade"}, {"Upgrade", "websocket"}, {"Sec-WebSocket-Version", "13"}, {"Sec-WebSocket-Key", key}}})
			if err != nil {
				return nil, err
			}
			return js.ConnSocket(c), nil
		},
		Bindings: map[string]js.Func{
			"add":  func(c *js.Call) (any, error) { return c.Arg(0).Int() + c.Arg(1).Int(), nil },
			"fail": func(*js.Call) (any, error) { return nil, errors.New("no way") },
			"boom": func(*js.Call) (any, error) { panic("oops") },
			"where": func(c *js.Call) (any, error) {
				return c.Origin + " " + c.URL, nil
			},
			// mark changes the element it is given there and then, and
			// gives back another.
			"mark": func(c *js.Call) (any, error) {
				n, ok := c.Arg(0).Node()
				if !ok {
					return nil, errors.New("mark takes an element")
				}
				n.SetAttr("data-mark", c.Arg(1).String())
				out, _ := c.Page.Document().QuerySelector("#out")
				return out, nil
			},
			"scale": func(c *js.Call) (any, error) {
				p, by := c.Arg(0), c.Arg(1).Float()
				return map[string]any{"x": p.Get("x").Float() * by, "y": p.Get("y").Float() * by, "label": p.Get("label").String() + "!"}, nil
			},
			"each": func(c *js.Call) (any, error) {
				ns, fn := c.Arg(0), c.Arg(1)
				for i := range ns.Len() {
					if _, err := fn.Call(ns.Index(i).Int()); err != nil {
						return nil, err
					}
				}
				return nil, nil
			},
			"kinds": func(c *js.Call) (any, error) {
				var out []string
				for _, a := range c.Args {
					d, err := a.Data()
					if err != nil {
						out = append(out, "error")
						continue
					}
					out = append(out, fmt.Sprintf("%T", d))
				}
				return out, nil
			},
			"echo": func(c *js.Call) (any, error) { return c.Arg(0).Data() },
			"why": func(c *js.Call) (any, error) {
				_, err := c.Arg(0).Data()
				return err.Error(), nil
			},
			// load hands its job to the program's one store goroutine,
			// which answers later.
			"load": func(c *js.Call) (any, error) {
				p := c.Pending()
				jobs <- job{n: c.Arg(0).Get("n").Int(), answer: p}
				return p, nil
			},
			"point": func(c *js.Call) (any, error) {
				p := js.NewPromise[spot](c)
				p.Resolve(spot{3, 4})
				return p, nil
			},
			"stamp": js.Async(func(c *js.Call) (any, error) {
				return 1, c.Arg(0).Set("done", true)
			}),
			"slowFail": js.Async(func(*js.Call) (any, error) { return nil, errors.New("nope") }),
			"slowBoom": js.Async(func(*js.Call) (any, error) { panic("bang") }),
		},
		Workers: map[string]js.GoWorker{
			"double": func(ctx context.Context, p *js.Port) {
				for m := range p.Messages() {
					d := m.Data.(map[string]any)
					p.Post(map[string]any{"n": d["n"].(float64) * 2, "from": p.Origin, "name": p.Name})
				}
			},
			"boom": func(ctx context.Context, p *js.Port) {
				for range p.Messages() {
					panic("bang")
				}
			},
			"watch": func(ctx context.Context, p *js.Port) {
				<-ctx.Done()
				ended <- p.Post(1)
			},
		},
		Parsed: func(p *page.Page) {
			b, err := p.Document().QuerySelector("#b")
			if err != nil || b.IsZero() {
				return
			}
			b.SetAttr("data-go", "parsed")
			b.AddEventListener("click", func(*page.Event) {
				out, _ := p.Document().QuerySelector("#out")
				out.SetText("clicked in Go")
			}, page.ListenerOptions{})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	ran := make(chan error, 1)
	go func() { ran <- b.Run("http://app.test/") }()
	defer func() {
		b.Stop()
		win.events <- window.Event{Kind: window.Close}
		<-ran
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	eval := func(src string) string {
		t.Helper()
		for {
			v, err := b.Evaluate(ctx, src, nil)
			if errors.Is(err, ErrContextDestroyed) {
				continue
			}
			if err != nil {
				t.Fatalf("%s: %v", src, err)
			}
			return string(v)
		}
	}
	for eval(`location.href + ' ' + document.readyState`) != `"http://app.test/ complete"` {
		time.Sleep(10 * time.Millisecond)
	}
	if got := eval(`order.join()`); got != `"parsed,loaded"` {
		t.Errorf("order = %s, want the attribute Parsed set before the scripts, then DOMContentLoaded", got)
	}
	for _, c := range []struct{ src, want string }{
		{`add(2, 3)`, `5`},
		{`[typeof add, add.name, Object.keys(window).includes('add')]`, `["function","add",false]`},
		{`(() => { try { fail(); } catch (e) { return e.message; } })()`, `"no way"`},
		{`(() => { try { boom(); } catch (e) { return e.message; } })()`, `"boom panicked: oops"`},
		{`where()`, `"http://app.test http://app.test/"`},
		{`(() => { const out = mark(b, 'go'); return [b.dataset.mark, out === document.getElementById('out')]; })()`, `["go",true]`},
		{`scale({x: 1, y: 2, label: 'p'}, 3)`, `{"label":"p!","x":3,"y":6}`},
		{`(() => { const seen = []; each([1, 2, 3], n => { seen.push(n * 10); }); return seen; })()`, `[10,20,30]`},
		{`(() => { try { each([1, 2], n => { if (n === 2) throw new Error('two'); }); } catch (e) { return e.message; } })()`, `"two"`},
		{`kinds(1, 'a', true, null, [1], {a: 1}, new Date(0), new Map([[1, 'x']]), new Set([1]), new Uint8Array([1]), new Float32Array([1]), 10n, new Error('e'), () => 1, document.body)`,
			`["float64","string","bool","<nil>","[]interface {}","map[string]interface {}","time.Time","map[interface {}]interface {}","[]interface {}","[]uint8","[]float32","*big.Int","*errors.errorString","error","error"]`},
		{`(v => [v.a, v.m instanceof Map && v.m.get('k'), v.b instanceof Uint8Array && [...v.b], v.d instanceof Date && v.d.getTime(), v.e instanceof Error && v.e.message])(echo({a: [1, 'x', null], m: new Map([['k', 2]]), b: new Uint8Array([3, 4]), d: new Date(5), e: new TypeError('t')}))`,
			`[[1,"x",null],2,[3,4],5,"TypeError: t"]`},
		{`why((o => (o.self = o, o))({}))`, `"[\"self\"]: it holds itself"`},
		{`slowFail().catch(e => e.message)`, `"nope"`},
		{`slowBoom().catch(e => e.message)`, `"slowBoom panicked: bang"`},
		{`(() => { const o = {}; const p = stamp(o); return [p instanceof Promise, o.done]; })()`, `[true,true]`},
		{`stamp({})`, `1`},
		{`point().then(p => [p.x, p.y])`, `[3,4]`},
		{`new Promise(r => { const s = new WebSocket('wss://sock.test/ws?q=1'); s.onmessage = e => r(e.data); })`, `"/ws?q=1"`},
		{`new Promise(r => { const s = new WebSocket('` + strings.Replace(srv.URL, "http:", "ws:", 1) + `/ws?net'); s.onmessage = e => r(e.data); })`, `"/ws?net"`},
		{`new Promise(r => { const w = new Worker('go:double', {name: 'w1'}); w.onmessage = e => { w.terminate(); r([e.data.n, e.data.from, e.data.name]); }; w.postMessage({n: 21}); })`,
			`[42,"http://app.test","w1"]`},
		{`new Promise(r => { const w = new Worker('go:boom'); w.onerror = e => r(e.message); w.postMessage(1); })`, `"Uncaught Error: boom panicked: bang"`},
		{`(() => { try { new Worker('go:nope'); } catch (e) { return e.name; } })()`, `"SecurityError"`},
		{`(() => { const w = new Worker('go:double'); try { w.postMessage(() => 1); } catch (e) { return e.name; } finally { w.terminate(); } })()`, `"DataCloneError"`},
		{`(new Worker('go:watch').terminate(), 'gone')`, `"gone"`},
	} {
		if got := eval(c.src); got != c.want {
			t.Errorf("%s = %s, want %s", c.src, got, c.want)
		}
	}
	select {
	case err := <-ended:
		if !errors.Is(err, js.ErrEnded) {
			t.Errorf("Post once a Go worker was terminated = %v, want ErrEnded", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("a terminated Go worker's context was not done")
	}
	shows, _ := win.state()
	eval(`void load({n: 7}).then(v => { document.title = v.said + ' ' + v.got; document.getElementById('out').textContent = 'settled'; })`)
	<-waiting
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, asleep := win.state(); asleep {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the page's goroutine did not sleep while Go held a promise")
		}
	}
	close(release)
	for end := time.Now().Add(5 * time.Second); eval(`document.title`) != `"released 7"`; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the promise Go held did not settle as Go resolved it")
		}
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if n, _ := win.state(); n > shows {
			break
		}
		if time.Now().After(end) {
			t.Fatal("no frame was shown after the promise Go held settled")
		}
	}
	b.Do(func(p *page.Page) {
		bt, _ := p.Document().QuerySelector("#b")
		bt.Click()
	})
	if got := eval(`document.getElementById('out').textContent`); got != `"clicked in Go"` {
		t.Errorf("after a click from Do, #out = %s, want what the Go listener wrote", got)
	}
	if got := eval(`fetch('` + srv.URL + `/data').then(r => r.text())`); got != `"from the network"` {
		t.Errorf("fetch left to the network = %s", got)
	}
	if got := eval(`new Promise(r => { const s = new EventSource('` + srv.URL + `/events'); s.onmessage = e => { s.close(); r(e.data); }; })`); got != `"streamed"` {
		t.Errorf("EventSource left to the network = %s", got)
	}
	if got := eval(`new Promise(r => { const s = new EventSource('/kept'); s.onmessage = e => { s.close(); r(e.data); }; })`); got != `"kept"` {
		t.Errorf("EventSource Fetch answers = %s", got)
	}
}
