package desktop

import (
	"encoding/json"
	"sync"
	"time"
)

// An event is one the page has yet to take: its number, counted from 1,
// its name and its data as JSON.
type event struct {
	ID   int64           `json:"id"`
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

// maxQueued is how many events wait for the page at most; past that the
// oldest are dropped.
const maxQueued = 1024

// events carries events between Go and the page: Go's listeners are
// called as an event is emitted, on either side, and the page takes those
// Go emits, as it asks for them, until it says it has them.
type events struct {
	mu        sync.Mutex
	listeners map[string][]*listener
	queue     []event
	last      int64
	// ready is closed as an event is queued, for the page waiting for one.
	ready chan struct{}
}

type listener struct{ fn func(json.RawMessage) }

func newEvents() *events {
	return &events{listeners: map[string][]*listener{}, ready: make(chan struct{})}
}

func (e *events) on(name string, fn func(json.RawMessage)) func() {
	l := &listener{fn}
	e.mu.Lock()
	e.listeners[name] = append(e.listeners[name], l)
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		ls := e.listeners[name]
		for i, m := range ls {
			if m == l {
				e.listeners[name] = append(ls[:i:i], ls[i+1:]...)
				break
			}
		}
		if len(e.listeners[name]) == 0 {
			delete(e.listeners, name)
		}
	}
}

// notify calls Go's listeners of the event name with data.
func (e *events) notify(name string, data json.RawMessage) {
	e.mu.Lock()
	ls := e.listeners[name]
	e.mu.Unlock()
	for _, l := range ls {
		l.fn(data)
	}
}

// emit notifies Go's listeners of the event and queues it for the page.
func (e *events) emit(name string, data json.RawMessage) {
	e.mu.Lock()
	e.last++
	e.queue = append(e.queue, event{ID: e.last, Name: name, Data: data})
	if n := len(e.queue) - maxQueued; n > 0 {
		e.queue = append(e.queue[:0], e.queue[n:]...)
	}
	close(e.ready)
	e.ready = make(chan struct{})
	e.mu.Unlock()
	e.notify(name, data)
}

// take is the events queued after the one numbered after, which the page
// has, waiting up to wait for one if there are none, or until done is
// closed.
func (e *events) take(after int64, wait time.Duration, done <-chan struct{}) []event {
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		e.mu.Lock()
		i := 0
		for i < len(e.queue) && e.queue[i].ID <= after {
			i++
		}
		e.queue = e.queue[i:]
		if len(e.queue) > 0 {
			evs := append([]event(nil), e.queue...)
			e.mu.Unlock()
			return evs
		}
		ready := e.ready
		e.mu.Unlock()
		select {
		case <-ready:
		case <-t.C:
			return nil
		case <-done:
			return nil
		}
	}
}
