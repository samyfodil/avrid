package desktop

import (
	"encoding/json"
	"sync"
)

// An event is one Go emitted for the page: its number, counted from 1,
// its name and its data as JSON.
type event struct {
	id   int64
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

// maxQueued is how many events wait for the page at most; past that the
// oldest are dropped.
const maxQueued = 1024

// events carries events between Go and the page: Go's listeners are
// called as an event is emitted, on either side, and those Go emits wait
// in queue until the page takes them.
type events struct {
	mu        sync.Mutex
	listeners map[string][]*listener
	queue     []event
	last      int64
	// kick wakes the goroutine handing the queue to the page, as an event
	// is queued or the page comes to take them.
	kick chan struct{}
}

type listener struct{ fn func(json.RawMessage) }

func newEvents() *events {
	return &events{listeners: map[string][]*listener{}, kick: make(chan struct{}, 1)}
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
	e.queue = append(e.queue, event{id: e.last, Name: name, Data: data})
	if n := len(e.queue) - maxQueued; n > 0 {
		e.queue = append(e.queue[:0], e.queue[n:]...)
	}
	e.mu.Unlock()
	e.wake()
	e.notify(name, data)
}

// wake has deliver look at the queue again.
func (e *events) wake() {
	select {
	case e.kick <- struct{}{}:
	default:
	}
}

// deliver hands the page the events queued, in order, each time it is
// woken, until done is closed: send reports whether the page took them,
// and those it did not take wait for the next time.
func (e *events) deliver(done <-chan struct{}, send func([]event) bool) {
	for {
		select {
		case <-e.kick:
		case <-done:
			return
		}
		e.mu.Lock()
		evs := append([]event(nil), e.queue...)
		e.mu.Unlock()
		if len(evs) == 0 || !send(evs) {
			continue
		}
		sent := evs[len(evs)-1].id
		e.mu.Lock()
		i := 0
		for i < len(e.queue) && e.queue[i].id <= sent {
			i++
		}
		e.queue = e.queue[i:]
		e.mu.Unlock()
	}
}
