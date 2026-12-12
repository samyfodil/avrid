package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// TestTabGo checks what a program running a tab in a window has to work
// with the page from Go: bindings, which the page's scripts call and which
// settle their promises, rejecting them with their errors and panics, the
// page's goroutine asleep while one runs; Parsed, which adds Go listeners
// to each document before its scripts that wait for the parser run; Do,
// which changes the document from another goroutine; Evaluate; and a
// Fetch that leaves the requests it returns ErrNetwork for to the network,
// streams included, answering the streams it keeps whole.
func TestTabGo(t *testing.T) {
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
		}
	}))
	defer srv.Close()
	release := make(chan struct{})
	waiting := make(chan struct{}, 1)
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
		Bindings: map[string]js.Binding{
			"add": func(ctx context.Context, c js.BindingCall) (any, error) {
				if c.Origin != "http://app.test" || c.URL != "http://app.test/" {
					return nil, fmt.Errorf("called from %s at %s", c.Origin, c.URL)
				}
				var a, b float64
				if err := json.Unmarshal(c.Args[0], &a); err != nil {
					return nil, err
				}
				if err := json.Unmarshal(c.Args[1], &b); err != nil {
					return nil, err
				}
				return a + b, nil
			},
			"fail":  func(context.Context, js.BindingCall) (any, error) { return nil, errors.New("no way") },
			"panic": func(context.Context, js.BindingCall) (any, error) { panic("oops") },
			"hold": func(context.Context, js.BindingCall) (any, error) {
				waiting <- struct{}{}
				<-release
				return "released", nil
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
	if got := eval(`(async () => [await add(2, 3), await fail().catch(e => e.message), await panic().catch(e => e.message), typeof add, add.name, Object.keys(window).includes('add')])()`); got != `[5,"no way","oops","function","add",false]` {
		t.Errorf("bindings = %s", got)
	}
	shows, _ := win.state()
	eval(`void hold().then(v => document.title = v)`)
	<-waiting
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, asleep := win.state(); asleep {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the page's goroutine did not sleep while a binding ran")
		}
	}
	close(release)
	for end := time.Now().Add(5 * time.Second); eval(`document.title`) != `"released"`; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the promise of a binding did not settle as it returned")
		}
	}
	if n, _ := win.state(); n <= shows {
		t.Error("no frame was shown after the binding's promise settled")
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
