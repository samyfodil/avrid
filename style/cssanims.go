package style

import (
	"math"
	"strconv"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// A CSSAnim is a CSS animation or transition as the last Compute styled
// it.
type CSSAnim struct {
	// ID identifies it while it lives, Node and Pseudo are what it
	// animates.
	ID     uint64
	Node   dom.Ref
	Pseudo uint8
	// Transition is set for a transition, of the property Name names;
	// an animation's Name is its keyframes', Index its place in its
	// element's animation-name list.
	// Generation orders transitions made by different Computes.
	Transition bool
	Name       string
	Index      int
	Generation uint32
	// Its timing, in seconds: Iterations may be infinite. Easing is the
	// timing function of a transition, or of an animation's keyframes.
	Duration, Delay, Iterations float64
	Direction, Fill             string
	Easing                      string
	// Start is the timeline time it started at, or, when Held, Hold the
	// current time it is held at; New is set for one made at the time
	// the last Compute styled at, which has not yet started.
	Start, Hold float64
	Held, New   bool
	// Cancelled is set for an animation a script cancelled.
	Cancelled bool
}

var directions = [...]string{dirNormal: "normal", dirReverse: "reverse", dirAlternate: "alternate", dirAlternateReverse: "alternate-reverse"}
var fills = [...]string{"none", "forwards", "backwards", "both"}

// CSSAnims are the animations the elements' animation-name lists name and
// the transitions running, at timeline time now, in no particular order.
// One made at now has not started yet.
func (k *Computer) CSSAnims(now float64) []CSSAnim {
	c := &k.c
	var out []CSSAnim
	for key, st := range c.anims {
		if st.gen != c.gen {
			continue
		}
		tm := &st.tm
		out = append(out, CSSAnim{ID: st.id, Node: key.elem, Pseudo: key.pseudo, Name: st.name, Index: int(st.idx),
			Duration: tm.dur, Delay: tm.delay, Iterations: tm.iter, Direction: directions[tm.dir&3], Fill: fills[tm.fill&3],
			Easing: tm.ease.text(), Start: st.start, Hold: st.hold, Held: st.paused, New: st.born >= now && !st.script, Cancelled: st.cancelled})
	}
	for n, et := range c.trans {
		for i := range et.props {
			r := et.props[i].run
			if r == nil {
				continue
			}
			start := r.start
			if r.pending {
				// It starts at the next Compute, as the timeline moved on.
				start = max(start, now)
			}
			out = append(out, CSSAnim{ID: r.id, Node: n, Transition: true, Name: propName(et.props[i].prop), Generation: r.gen,
				Duration: r.dur, Delay: r.delay, Iterations: 1, Direction: "normal", Fill: "backwards", Easing: r.ease.text(),
				Start: start, Hold: r.hold, Held: r.held, New: !r.held && start >= now})
		}
	}
	return out
}

// SetCSSAnim sets the clock of animation or transition id as a script
// set it: started at timeline time start, or held at current time hold,
// or cancelled, firing animationcancel or transitioncancel for one that
// had started. A script's clock is the animation's from then on, its
// animation-play-state no longer pausing or playing it; a cancelled
// animation has no effect until a script plays it again or its name
// leaves its element's animation-name. A cancelled transition is gone.
// It returns the element animated, or 0 if there is no such animation.
func (k *Computer) SetCSSAnim(id uint64, start, hold float64, held, cancelled bool) dom.Ref {
	c := &k.c
	for key, st := range c.anims {
		if st.id != id {
			continue
		}
		if cancelled && !st.cancelled {
			if st.fired == 1 && key.pseudo == css.PseudoElementNone {
				c.animCancel(key, &st)
			}
			st.fired = 0
		}
		st.script, st.cancelled = true, cancelled
		st.start, st.hold, st.paused = start, hold, held
		c.anims[key] = st
		return key.elem
	}
	for n, et := range c.trans {
		for i := range et.props {
			pt := &et.props[i]
			if r := pt.run; r != nil && r.id == id {
				if cancelled {
					c.cancel(n, pt.prop, r)
					pt.run = nil
					return n
				}
				r.start, r.hold, r.held, r.pending = start, hold, held, false
				return n
			}
		}
	}
	return 0
}

// animCancel fires animationcancel for the animation of key, in state st.
func (c *computer) animCancel(key animKey, st *animState) {
	t := st.elapsed(c.env.Time)
	c.event(AnimEvent{Node: key.elem, Type: "animationcancel", Name: st.name, Elapsed: min(max(t-st.delay, 0), st.active)})
}

// text is e as CSS writes it, as Chrome serializes a timing function.
func (e easing) text() string {
	if e.steps > 0 {
		n := strconv.Itoa(e.steps)
		switch e.jump {
		case 1:
			if e.steps == 1 {
				return "steps(1, start)"
			}
			return "steps(" + n + ", start)"
		case 2:
			return "steps(" + n + ", jump-none)"
		case 3:
			return "steps(" + n + ", jump-both)"
		}
		return "steps(" + n + ")"
	}
	for _, k := range [...]struct {
		name string
		bez  [4]float64
	}{{"linear", [4]float64{0, 0, 1, 1}}, {"ease", [4]float64{0.25, 0.1, 0.25, 1}}, {"ease-in", [4]float64{0.42, 0, 1, 1}},
		{"ease-out", [4]float64{0, 0, 0.58, 1}}, {"ease-in-out", [4]float64{0.42, 0, 0.58, 1}}} {
		if e.bez == k.bez {
			return k.name
		}
	}
	f := func(v float64) string { return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64) }
	return "cubic-bezier(" + f(e.bez[0]) + ", " + f(e.bez[1]) + ", " + f(e.bez[2]) + ", " + f(e.bez[3]) + ")"
}
