package browser

import (
	"context"
	"encoding/json"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// Do has the page's goroutine run fn with the page shown, between two of
// the tab's steps, as soon as it next looks: Go reads and changes the
// document there, as a script would. It is safe to call from any
// goroutine; fn runs only while Run runs.
func (b *Tab) Do(fn func(*page.Page)) {
	b.call(func() { fn(b.rt.Page()) })
}

// DoJS has the page's goroutine run fn with the script runtime of the page
// shown, as Do runs fn with its document: warp's, whose CPU profiles, heap
// snapshots and heap statistics are what DevTools' Performance and Memory
// panels show. It is the top-level document's, whose about:blank frames
// share it, and another once the tab goes to another document: a profile
// started before is not in the new one. Frames of their own runtime and
// workers are not reached.
func (b *Tab) DoJS(fn func(*wjs.Runtime)) {
	b.call(func() { fn(b.rt.VM()) })
}

// Evaluate runs src in the page shown, as Page.Evaluate does, and is what
// it comes to, as JSON. It is safe to call from any goroutine but the
// page's, and returns ErrContextDestroyed if the page goes to another
// document before what it ran settles, or ErrClosed if Run ends first.
func (b *Tab) Evaluate(ctx context.Context, src string, arg any) (json.RawMessage, error) {
	var a []byte
	if arg != nil {
		var err error
		if a, err = json.Marshal(arg); err != nil {
			return nil, err
		}
	}
	type result struct {
		v   []byte
		err error
	}
	ch := make(chan result, 2)
	b.call(func() {
		rt, settled := b.rt, false
		rt.Evaluate(ctx, src, a, func(v []byte, err error) {
			settled = true
			ch <- result{v, err}
		})
		b.await(func() bool {
			if !settled && b.rt != rt {
				ch <- result{nil, ErrContextDestroyed}
				return true
			}
			return settled
		})
	})
	select {
	case r := <-ch:
		return r.v, r.err
	case <-b.stop:
		return nil, ErrClosed
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
}
