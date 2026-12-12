package desktop

import (
	"fmt"
	"sync"
)

// An event is one Go emitted for the page.
type event struct {
	name string
	data any
}

// maxQueued is how many events Go emitted wait for the page at most; past
// that, the oldest are dropped.
const maxQueued = 1024

// events carries events between Go and the page: Go's listeners are
// called as an event is emitted, on either side, and those Go emits wait
// in queue until the page's document is there to take them.
type events struct {
	mu        sync.Mutex
	listeners map[string][]*listener
	queue     []event
	// take hands the top document an event; nil while no document is
	// ready for them. Only the page's goroutine calls it.
	take func(name string, data any) error
	// flushing is set while a flush is queued on the page's goroutine.
	flushing bool
	// do runs a func on the page's goroutine, once the window is open;
	// report reports an event the page failed to take.
	do     func(func())
	report func(error)
}

type listener struct{ fn func(any) }

func newEvents() *events {
	return &events{listeners: map[string][]*listener{}}
}

func (e *events) on(name string, fn func(any)) func() {
	l := &listener{fn}
	e.mu.Lock()
	e.listeners[name] = append(e.listeners[name], l)
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		ls := e.listeners[name]
		for i, x := range ls {
			if x == l {
				e.listeners[name] = append(ls[:i:i], ls[i+1:]...)
				break
			}
		}
		if len(e.listeners[name]) == 0 {
			delete(e.listeners, name)
		}
	}
}

// notify calls Go's listeners of name with data.
func (e *events) notify(name string, data any) {
	e.mu.Lock()
	ls := append([]*listener(nil), e.listeners[name]...)
	e.mu.Unlock()
	for _, l := range ls {
		l.fn(data)
	}
}

// emit queues the event for the page, with its data as the page takes
// it, has the page's goroutine hand it over, and notifies Go's
// listeners.
func (e *events) emit(name string, data, page any) {
	e.mu.Lock()
	e.queue = append(e.queue, event{name, page})
	if n := len(e.queue) - maxQueued; n > 0 {
		e.queue = append(e.queue[:0], e.queue[n:]...)
	}
	do := e.do
	if e.flushing {
		do = nil
	}
	e.flushing = e.flushing || do != nil
	e.mu.Unlock()
	if do != nil {
		do(e.flush)
	}
	e.notify(name, data)
}

// started has do run the page's goroutine's work from now on, and report
// report the events the page fails to take.
func (e *events) started(do func(func()), report func(error)) {
	e.mu.Lock()
	e.do, e.report = do, report
	e.mu.Unlock()
}

// ready, on the page's goroutine, hands take the events queued and those
// emitted from now on.
func (e *events) ready(take func(name string, data any) error) {
	e.mu.Lock()
	e.take = take
	e.mu.Unlock()
	e.flush()
}

// left, on the page's goroutine, forgets the document that took the
// events, as another replaces it.
func (e *events) left() {
	e.mu.Lock()
	e.take = nil
	e.mu.Unlock()
}

// flush, on the page's goroutine, hands the queued events to the
// document, if one is ready for them.
func (e *events) flush() {
	e.mu.Lock()
	e.flushing = false
	take, evs, report := e.take, e.queue, e.report
	if take != nil {
		e.queue = nil
	}
	e.mu.Unlock()
	if take == nil {
		return
	}
	for _, ev := range evs {
		if err := take(ev.name, ev.data); err != nil && report != nil {
			report(fmt.Errorf("desktop: event %s: %w", ev.name, err))
		}
	}
}
