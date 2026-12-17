package js

import (
	"strconv"
	"time"

	wjs "github.com/samyfodil/warp/js"
)

// A placeholder is a canvas element that transferred its control to an
// OffscreenCanvas, by its handle in the runtime of its document: it shows
// what that OffscreenCanvas draws, wherever in the group it moved.
type placeholder struct {
	rt  *Runtime
	ref uint32
}

func (r *Runtime) offscreenHost(set func(string, func(c wjs.FunctionCall) (wjs.Value, error))) {
	ref := func(c wjs.FunctionCall, i int) uint32 {
		f, _ := c.Argument(i).ToNumber()
		return uint32(f)
	}
	// cvPlaceholder makes canvas 0 a placeholder the group knows by the id
	// it gives, for the OffscreenCanvas that draws for it to move.
	set("cvPlaceholder", func(c wjs.FunctionCall) (wjs.Value, error) {
		if r.grp.placeholders == nil {
			r.grp.placeholders = map[int]placeholder{}
		}
		id := r.grp.id()
		r.grp.placeholders[id] = placeholder{r, ref(c, 0)}
		return r.val(id), nil
	})
	// cvFeed has canvas 0 of an OffscreenCanvas draw for placeholder 1,
	// and cvUnfeed stop, once it moved on.
	set("cvFeed", func(c wjs.FunctionCall) (wjs.Value, error) {
		f, _ := c.Argument(1).ToNumber()
		if r.feeds == nil {
			r.feeds = map[uint32]int{}
		}
		r.feeds[ref(c, 0)] = int(f)
		return wjs.Value{}, nil
	})
	set("cvUnfeed", func(c wjs.FunctionCall) (wjs.Value, error) {
		delete(r.feeds, ref(c, 0))
		return wjs.Value{}, nil
	})
}

// feed shows in the placeholders the runtime's OffscreenCanvases draw for
// what they drew since, at their size, as Chrome commits the frame of one
// after each task and animation frame.
func (r *Runtime) feed() {
	for src, id := range r.feeds {
		ph, ok := r.grp.placeholders[id]
		n := r.page.NodeOf(src)
		if !ok || !n.IsCanvas() {
			delete(r.feeds, src)
			continue
		}
		if g := r.gl[src]; g != nil && g.Dirty {
			r.copyGL(src, g, g.Present)
		}
		if c := r.gpuCanvas[src]; c != nil && c.Dirty {
			r.copyGPU(src, c, c.Present)
		}
		if !n.HasCanvas2D() {
			continue
		}
		s := n.Canvas2D().Surface()
		if !s.Changed {
			continue
		}
		s.Changed = false
		dst := ph.rt.page.NodeOf(ph.ref)
		if !dst.IsCanvas() {
			continue
		}
		// The placeholder takes the size of the frame.
		w, h := strconv.Itoa(s.W), strconv.Itoa(s.H)
		was, _ := dst.Attr("width")
		hwas, _ := dst.Attr("height")
		if was != w || hwas != h {
			dst.SetAttr("width", w)
			dst.SetAttr("height", h)
			dst.ResetCanvas()
		}
		dst.Canvas2D().Surface().CopyFrom(s)
	}
}

// workerFrames runs the animation frame callbacks of the runtime's
// workers, with its own frame as Chrome runs a dedicated worker's, and
// shows what their OffscreenCanvases drew for placeholders.
func (r *Runtime) workerFrames() {
	for _, k := range r.kids {
		w := k.rt
		if !w.booted() || w.bootErr != nil {
			continue
		}
		if w.wantRAF && !w.clock.held {
			w.wantRAF = false
			w.call(w.frame, w.val(float64(w.now)/float64(time.Millisecond)))
		}
		w.workerFrames()
		w.feed()
	}
}

// workerWantsFrame reports whether a worker of the runtime asked for an
// animation frame.
func (r *Runtime) workerWantsFrame() bool {
	for _, k := range r.kids {
		if k.rt.booted() && (k.rt.wantRAF && !k.rt.clock.held || k.rt.workerWantsFrame()) {
			return true
		}
	}
	return false
}
