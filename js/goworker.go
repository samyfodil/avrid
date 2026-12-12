package js

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"sync"

	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// A GoWorker is a worker written in Go (Options.Workers), which a page's
// script starts as it starts a worker of a script, with
// new Worker('go:<name>'). As a worker has a thread of its own, it runs
// on a goroutine of its own, from the Worker's making until it returns;
// its Worker's termination, or the window's closing, ends ctx.
type GoWorker func(ctx context.Context, p *Port)

// ErrEnded is what Port.Post returns once the worker has ended.
var ErrEnded = errors.New("js: the Go worker has ended")

// A Port is a Go worker's end of the messages between it and its
// Worker: what the page's script posts comes out of Messages, and what
// Post gives fires a message event at the Worker.
type Port struct {
	// URL and Origin are those of the window whose script made the
	// Worker, and Name the name its options gave it.
	URL, Origin, Name string

	r    *Runtime
	id   int
	ctx  context.Context
	stop context.CancelFunc
	mu   sync.Mutex
	in   []Message
	wake chan struct{}
}

// A Message is what the page's script posted to a Go worker: a copy of
// it as data, as Value.Data has it.
type Message struct{ Data any }

// Messages are the messages the page's script posts, in order: ranging
// over it waits for each, until the worker has ended.
func (p *Port) Messages() iter.Seq[Message] {
	return func(yield func(Message) bool) {
		for {
			p.mu.Lock()
			if len(p.in) > 0 {
				m := p.in[0]
				p.in = p.in[1:]
				p.mu.Unlock()
				if !yield(m) {
					return
				}
				continue
			}
			p.mu.Unlock()
			select {
			case <-p.wake:
			case <-p.ctx.Done():
				return
			}
		}
	}
}

// Post sends x to the Worker, which takes it as a message event's data:
// a copy of it made now, converted as Call.Value converts it, but for a
// page.Node, a Value or a Func, which only the page's goroutine can use.
// It may be called from any goroutine.
func (p *Port) Post(x any) error {
	if p.ctx.Err() != nil {
		return ErrEnded
	}
	d, err := copyData(x, 0)
	if err != nil {
		return fmt.Errorf("js: post: %w", err)
	}
	r := p.r
	r.toMail(func() {
		if r.goWorkers[p.id] != p {
			return
		}
		v, err := r.toJS(d, 0)
		if err != nil {
			r.report(fmt.Errorf("js: post: %w", err))
			return
		}
		sent, err := r.vm.NewArray(v, r.val(0))
		if err != nil {
			r.report(err)
			return
		}
		none, err := r.vm.NewArray()
		if err != nil {
			r.report(err)
			return
		}
		r.call(r.deliver, r.val(int(toWorker)), r.val(p.id), sent, r.val(""), r.val(""), none)
	})
	return nil
}

// push queues m for the worker, from the page's goroutine.
func (p *Port) push(m Message) {
	p.mu.Lock()
	p.in = append(p.in, m)
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// startGoWorker starts Go worker name for a Worker named wname, and gives
// its id, or false if there is no such worker.
func (r *Runtime) startGoWorker(name, wname string) (int, bool) {
	fn := r.opt.Workers[name]
	if fn == nil || r.isWorker {
		return 0, false
	}
	ctx, stop := context.WithCancel(r.bindingsContext())
	p := &Port{URL: r.page.URL(), Origin: r.origin(), Name: wname, r: r, id: r.grp.id(), ctx: ctx, stop: stop,
		wake: make(chan struct{}, 1)}
	if r.goWorkers == nil {
		r.goWorkers = map[int]*Port{}
	}
	r.goWorkers[p.id] = p
	go func() {
		err := panics.Try(func() error {
			fn(ctx, p)
			return nil
		})
		stop()
		if pe, ok := errors.AsType[*panics.Error](err); ok {
			r.report(fmt.Errorf("js: Go worker %s panicked: %w", name, err))
			r.toMail(func() {
				if r.goWorkers[p.id] == p {
					r.call(r.workerFailed, r.val(p.id), r.val([]any{fmt.Sprintf("Uncaught Error: %s panicked: %v", name, pe.Value), "", 0, 0}))
				}
			})
		}
	}()
	return p.id, true
}

// postGo sends Go worker id a copy of sent, a message and the number of
// ports it transfers, as data, with the ArrayBuffers of buffers
// transferred.
func (r *Runtime) postGo(id int, sent, buffers wjs.Value) error {
	p := r.goWorkers[id]
	if p == nil || p.ctx.Err() != nil {
		return nil
	}
	clone, err := r.cloneValue(sent, buffers)
	if err != nil {
		return err
	}
	msg, err := clone.GetIndex(0)
	if err != nil {
		return err
	}
	c := conv{r: r, path: map[int]bool{}, seen: map[int]any{}}
	x, err := c.value(msg, 0)
	if err != nil {
		return r.vm.Throw(r.call(r.cloning.fail, r.val(err.Error())))
	}
	p.push(Message{Data: x})
	return nil
}

// stopGoWorker ends Go worker id, reporting whether there was one.
func (r *Runtime) stopGoWorker(id int) bool {
	p := r.goWorkers[id]
	if p == nil {
		return false
	}
	p.stop()
	delete(r.goWorkers, id)
	return true
}
