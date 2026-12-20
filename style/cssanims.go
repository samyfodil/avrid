package style

import (
	"math"
	"slices"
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

// A Timing is timing a script's updateTiming gave a CSS animation, Set
// the Timing bits of the members it gave, the others not used. Times are
// in seconds; Direction and Fill are as the Web Animations API names them.
// Easing is the effect's: a cubic Bézier, or Steps steps jumping at Jump
// ("start", "end", "none" or "both").
type Timing struct {
	Set                                              uint8
	Duration, Delay, EndDelay, Iterations, IterStart float64
	Direction, Fill                                  string
	Bezier                                           [4]float64
	Steps                                            int
	Jump                                             string
}

// Timing bits.
const (
	TimingDuration = 1 << iota
	TimingDelay
	TimingEndDelay
	TimingIterations
	TimingIterStart
	TimingDirection
	TimingFill
	TimingEasing
)

// SetCSSAnimTiming sets members of the timing of animation id as a
// script's updateTiming did, which its animation-* properties then no
// longer change, as Blink's CSSAnimation ignores them. It returns the
// element animated, or 0 if there is no such animation.
func (k *Computer) SetCSSAnimTiming(id uint64, t Timing) dom.Ref {
	c := &k.c
	for key, st := range c.anims {
		if st.id != id {
			continue
		}
		o := &st.otm
		o.dur, o.delay, o.endDelay, o.iter, o.iterStart = pick(t, TimingDuration, t.Duration, o.dur), pick(t, TimingDelay, t.Delay, o.delay),
			pick(t, TimingEndDelay, t.EndDelay, o.endDelay), pick(t, TimingIterations, t.Iterations, o.iter), pick(t, TimingIterStart, t.IterStart, o.iterStart)
		if t.Set&TimingDirection != 0 {
			o.dir = uint8(max(slices.Index(directions[:], t.Direction), 0))
		}
		if t.Set&TimingFill != 0 {
			o.fill = uint8(max(slices.Index(fills[:], t.Fill), 0))
		}
		if t.Set&TimingEasing != 0 {
			o.fx = easing{bez: t.Bezier, steps: t.Steps, jump: uint8(max(slices.Index([]string{"end", "start", "none", "both"}, t.Jump), 0))}
		}
		st.over |= t.Set
		c.anims[key] = st
		return key.elem
	}
	return 0
}

func pick(t Timing, bit uint8, v, old float64) float64 {
	if t.Set&bit != 0 {
		return v
	}
	return old
}

// override gives an the timing a script set for its animation.
func (st *animState) override(an *anim) {
	o := &st.otm
	set := func(bit uint8) bool { return st.over&bit != 0 }
	if set(TimingDuration) {
		an.dur = o.dur
	}
	if set(TimingDelay) {
		an.delay = o.delay
	}
	if set(TimingEndDelay) {
		an.endDelay = o.endDelay
	}
	if set(TimingIterations) {
		an.iter = o.iter
	}
	if set(TimingIterStart) {
		an.iterStart = o.iterStart
	}
	if set(TimingDirection) {
		an.dir = o.dir
	}
	if set(TimingFill) {
		an.fill = o.fill
	}
	if set(TimingEasing) {
		an.fx, an.fxOn = o.fx, true
	}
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
