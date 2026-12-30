package desktop

import (
	"context"
	"fmt"
	"sync"
)

// An event is one Go emitted for the page.
type event struct {
	name string
	data any
}

// maxQueued is how many events Go emitted wait for a page at most; past
// that, the oldest are dropped.
const maxQueued = 1024

// events carries events between Go and the windows' pages: Go's listeners
// are called as an event is emitted, in Go or in a page, and the pages
// get those Go and the other pages emit, which wait in a sink of each
// until its document is there to take them.
type events struct {
	mu        sync.Mutex
	listeners map[string][]*listener
	sinks     map[*sink]bool
	// report reports an event a page failed to take.
	report func(error)
}

// A sink is a window's page as events reach it.
type sink struct {
	e     *events
	queue []event
	// take hands the top document an event; nil while no document is
	// ready for them. Only the page's goroutine calls it, while doc, the
	// document's, is not done.
	take func(name string, data any) error
	doc  context.Context
	// flushing is set while a flush is queued on the page's goroutine.
	flushing bool
	// do runs a func on the page's goroutine, once the window is open.
	do func(func())
}

type listener struct{ fn func(any) }

func newEvents(report func(error)) *events {
	return &events{listeners: map[string][]*listener{}, sinks: map[*sink]bool{}, report: report}
}

// sink is a new window's page, which gets the events emitted from now on.
func (e *events) sink() *sink {
	s := &sink{e: e}
	e.mu.Lock()
	e.sinks[s] = true
	e.mu.Unlock()
	return s
}

// drop forgets a window's page, which has gone.
func (e *events) drop(s *sink) {
	e.mu.Lock()
	delete(e.sinks, s)
	s.queue, s.take, s.doc, s.do = nil, nil, nil, nil
	e.mu.Unlock()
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

// emit queues the event for the pages but from's, the page that emitted
// it if one did, with its data as the pages take it, has their goroutines
// hand it over, and notifies Go's listeners.
func (e *events) emit(name string, data, page any, from *sink) {
	var flush []*sink
	e.mu.Lock()
	for s := range e.sinks {
		if s == from {
			continue
		}
		s.queue = append(s.queue, event{name, page})
		if n := len(s.queue) - maxQueued; n > 0 {
			s.queue = append(s.queue[:0], s.queue[n:]...)
		}
		if s.do != nil && !s.flushing {
			s.flushing = true
			flush = append(flush, s)
		}
	}
	e.mu.Unlock()
	for _, s := range flush {
		s.do(s.flush)
	}
	e.notify(name, data)
}

// send queues the event for this page alone, with its data as the page
// takes it, as emit does for all.
func (s *sink) send(name string, page any) {
	e := s.e
	e.mu.Lock()
	s.queue = append(s.queue, event{name, page})
	if n := len(s.queue) - maxQueued; n > 0 {
		s.queue = append(s.queue[:0], s.queue[n:]...)
	}
	flush := s.do != nil && !s.flushing
	s.flushing = s.flushing || flush
	e.mu.Unlock()
	if flush {
		s.do(s.flush)
	}
}

// started has do run the page's goroutine's work from now on.
func (s *sink) started(do func(func())) {
	s.e.mu.Lock()
	s.do = do
	s.e.mu.Unlock()
}

// ready, on the page's goroutine, hands take the events queued and those
// emitted from now on, until doc, the document's, is done.
func (s *sink) ready(doc context.Context, take func(name string, data any) error) {
	s.e.mu.Lock()
	s.take, s.doc = take, doc
	s.e.mu.Unlock()
	s.flush()
}

// flush, on the page's goroutine, hands the queued events to the
// document, if one is ready for them: one whose window has closed, as
// another replaces it, takes none, and they wait for the next.
func (s *sink) flush() {
	e := s.e
	e.mu.Lock()
	s.flushing = false
	if s.doc != nil && s.doc.Err() != nil {
		s.take, s.doc = nil, nil
	}
	take, evs := s.take, s.queue
	if take != nil {
		s.queue = nil
	}
	e.mu.Unlock()
	if take == nil {
		return
	}
	for _, ev := range evs {
		if err := take(ev.name, ev.data); err != nil && e.report != nil {
			e.report(fmt.Errorf("desktop: event %s: %w", ev.name, err))
		}
	}
}
