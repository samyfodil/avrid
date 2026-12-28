package browser

import "github.com/samyfodil/avrid/panics"

// call has the page's goroutine run fn between two of its steps. It is
// safe to call from any goroutine.
func (b *Tab) call(fn func()) {
	b.callMu.Lock()
	b.calls = append(b.calls, fn)
	b.callMu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

// callAway is call for fn, which takes the tab to another page: a script
// that keeps the page's goroutine from it is stopped after haltGrace, as
// Chrome's navigation goes on from a page that does not answer.
func (b *Tab) callAway(fn func()) {
	b.callMu.Lock()
	b.calls = append(b.calls, fn)
	batch := b.batch
	b.callMu.Unlock()
	select {
	case b.wake <- struct{}{}:
	default:
	}
	b.halt(func() bool {
		b.callMu.Lock()
		defer b.callMu.Unlock()
		if b.batch == batch {
			b.awayDue.Store(true)
		}
		return b.batch == batch
	})
}

// runCalls runs the calls queued. One that panics shows the crash page in
// place of the page, as a panic of the page's own does.
func (b *Tab) runCalls() {
	b.callMu.Lock()
	calls := b.calls
	b.calls = nil
	b.batch++
	b.awayDue.Store(false)
	b.callMu.Unlock()
	for _, fn := range calls {
		if err := panics.Try(func() error { fn(); return nil }); err != nil {
			b.crashed(err)
		}
	}
	b.act()
}

// await has the page's goroutine look at cond after each of its steps,
// from now on, until it reports true. Only the page's goroutine calls it.
func (b *Tab) await(cond func() bool) {
	if !cond() {
		b.waits = append(b.waits, cond)
	}
}

func (b *Tab) checkWaits() {
	if len(b.waits) == 0 {
		return
	}
	waits := b.waits
	b.waits = nil
	for _, w := range waits {
		if !w() {
			b.waits = append(b.waits, w)
		}
	}
}
