package style

import (
	"cmp"
	"math"
	"slices"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// animDecl is an animation property's declared value.
type animDecl struct {
	prop Prop
	toks tokens
}

// Animation directions and fill modes.
const (
	dirNormal = iota
	dirReverse
	dirAlternate
	dirAlternateReverse

	fillForwards  = 1
	fillBackwards = 2
)

// easing is a timing function: a cubic Bézier (x1, y1, x2, y2), or steps
// (n steps, jump the position of a jump-* keyword) when steps > 0.
type easing struct {
	bez   [4]float64
	steps int
	jump  uint8 // 0 end, 1 start, 2 none, 3 both
}

var easeDefault = easing{bez: [4]float64{0.25, 0.1, 0.25, 1}}

// anim is one animation of an element: the keyframes it names and its
// timing.
type anim struct {
	name             []byte
	dur, delay, iter float64
	dir, fill        uint8
	ease             easing
	paused           bool
	// endDelay, iterStart and the effect's easing fx, if fxOn, are what a
	// script's updateTiming gave it.
	endDelay, iterStart float64
	fx                  easing
	fxOn                bool
}

// animKey identifies an animation across Computes, as Chrome keeps one
// while its element's animation-name list still names it: by element,
// pseudo-element, name and which of the list's uses of the name it is.
type animKey struct {
	elem   dom.Ref
	pseudo uint8
	nth    uint8
	name   uint64
}

// animState is an animation's clock: its current time is the timeline's
// time less start while it runs, and hold while it is paused.
type animState struct {
	start, hold float64
	paused      bool
	gen         uint32
	// fired is 1 once animationstart fired and 2 once animationend did,
	// iter the iteration animationstart or animationiteration last
	// fired in; name, delay and active are what animationcancel fires
	// with.
	fired         uint8
	iter          float64
	delay, active float64
	name          string
	// id identifies it to scripts, idx is its place in its element's
	// animation-name list and tm its timing, as the last Compute had
	// them, and born the time it was made at.
	id   uint64
	idx  uint8
	tm   anim
	born float64
	// script is set once a script set its clock, after which
	// animation-play-state no longer pauses or plays it; cancelled once
	// a script cancelled it, which leaves it with no effect while its
	// element's animation-name names it.
	script, cancelled bool
	// over is the Timing bits a script's updateTiming set, to otm's
	// values, which its animation-* properties no longer change; css is
	// the timing those properties gave at the last Compute.
	over     uint8
	otm, css anim
	// cssGen is the last Compute the properties changed the timing at.
	cssGen uint32
}

// elapsed is the animation's current time at timeline time now.
func (st *animState) elapsed(now float64) float64 {
	if st.paused {
		return st.hold
	}
	return now - st.start
}

// clock is an's current time at the environment's time, starting it now
// if it is new (at 0 if it starts paused) and pausing or resuming it as
// its play state changed.
func (c *computer) clock(pseudo uint8, list []anim, i int) (float64, bool, animKey) {
	key := c.animKey(pseudo, list, i)
	an := &list[i]
	now := c.env.Time
	st, ok := c.anims[key]
	switch {
	case !ok:
		c.lastID++
		st = animState{start: now, paused: an.paused, id: c.lastID, name: string(an.name), born: now}
	case st.script:
	case an.paused && !st.paused:
		st.hold, st.paused = now-st.start, true
	case !an.paused && st.paused:
		st.start, st.paused = now-st.hold, false
	}
	css := *an
	css.name = nil
	st.tm = css
	if st.over != 0 {
		// The style Blink resolves as the properties change is that of an
		// effect timed by them alone, the InertEffect of its
		// CSSAnimationUpdate; the next takes the script's timing again.
		st.override(&st.tm)
		if ok && !sameTiming(&st.css, &css) {
			st.cssGen = c.gen
		}
		if st.cssGen != c.gen {
			name := an.name
			*an = st.tm
			an.name = name
		}
	}
	st.css = css
	st.gen, st.idx = c.gen, uint8(i)
	if c.anims == nil {
		c.anims = map[animKey]animState{}
	}
	c.anims[key] = st
	return st.elapsed(now), st.paused, key
}

func sameTiming(a, b *anim) bool {
	return a.dur == b.dur && a.delay == b.delay && a.iter == b.iter && a.dir == b.dir && a.fill == b.fill && a.ease == b.ease &&
		a.paused == b.paused
}

func (c *computer) animKey(pseudo uint8, list []anim, i int) animKey {
	an := &list[i]
	key := animKey{elem: c.elem, pseudo: pseudo, name: nameHash(an.name)}
	for j := range list[:i] {
		if string(list[j].name) == string(an.name) {
			key.nth++
		}
	}
	return key
}

// animEvents fires the events of animation an of the element, of key, at
// its current time t, as Chrome does when it updates animations.
func (c *computer) animEvents(key animKey, an *anim, t float64) {
	st := c.anims[key]
	if st.fired == 2 {
		return
	}
	local, active := t-an.delay, an.dur*an.iter
	if st.fired == 0 && (local >= 0 || local >= active) {
		st.delay, st.active = an.delay, active
		at := min(max(-an.delay, 0), active)
		c.event(AnimEvent{Node: key.elem, Type: "animationstart", Name: st.name, Elapsed: at})
		st.fired = 1
		if an.dur > 0 {
			st.iter = math.Floor(at / an.dur)
		}
	}
	if st.fired == 1 && local < active && an.dur > 0 {
		if it := math.Floor(local / an.dur); it > st.iter {
			c.event(AnimEvent{Node: key.elem, Type: "animationiteration", Name: st.name, Elapsed: it * an.dur})
			st.iter = it
		}
	}
	if st.fired == 1 && local >= active {
		c.event(AnimEvent{Node: key.elem, Type: "animationend", Name: st.name, Elapsed: active})
		st.fired = 2
	}
	c.anims[key] = st
}

func (c *computer) event(e AnimEvent) {
	if c.env.Events {
		c.events = append(c.events, e)
	}
}

// unanimated fires animationcancel for the animations that started and
// did not end that the last Compute did not style: those of elements
// removed first, then of the others in the order they were made.
func (c *computer) unanimated() {
	start := len(c.events)
	for key, st := range c.anims {
		if st.gen == c.gen {
			continue
		}
		delete(c.anims, key)
		if st.fired != 1 || st.cancelled || key.pseudo != css.PseudoElementNone {
			continue
		}
		c.animCancel(key, &st)
	}
	gone := c.events[start:]
	if len(gone) < 2 {
		return
	}
	connected := func(n dom.Ref) bool {
		for n != 0 && n != c.doc.Root {
			n = c.doc.Parent(n)
		}
		return n != 0
	}
	slices.SortStableFunc(gone, func(a, b AnimEvent) int {
		if ca, cb := connected(a.Node), connected(b.Node); ca != cb {
			if cb {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Node, b.Node)
	})
}

func nameHash(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, x := range b {
		h = (h ^ uint64(x)) * 1099511628211
	}
	return h
}

func defaultAnim() anim { return anim{iter: 1, ease: easeDefault} }

// Effects are the keyframe effects of a page's scripts, made with the Web
// Animations API.
type Effects struct {
	// Sheet holds their keyframes, as @keyframes rules.
	Sheet *css.Sheet
	// On are the effects on each element, in composite order.
	On map[dom.Ref][]Effect
}

// Effect is a keyframe effect on an element: keyframes Keyframes of the
// sheet at iteration progress Progress, and whether its animation runs,
// which Chrome composites.
type Effect struct {
	Keyframes int
	Progress  float64
	Running   bool
}

// hasEffects reports whether scripts' keyframe effects are on element n,
// whose style is then its own.
func (c *computer) hasEffects(n dom.Ref) bool {
	return c.env.Effects != nil && len(c.env.Effects.On[n]) > 0
}

// scriptAnim is the timing a keyframe effect's keyframes are applied
// with: linear between keyframes that give no easing, as the Web
// Animations API has them.
var scriptAnim = anim{iter: 1, ease: easing{bez: [4]float64{0, 0, 1, 1}}}

// effects applies, over the element's CSS animations, the values the
// keyframe effects es of scripts give it, each over the ones before.
func (c *computer) effects(pass int, es []Effect, a *applier) {
	c.timed = true
	sh := c.env.Effects.Sheet
	an := scriptAnim
	for _, e := range es {
		if e.Keyframes < 0 || e.Keyframes >= sh.Keyframes.Len() {
			continue
		}
		kf := sh.Keyframes.At(e.Keyframes)
		if w := composites(sh, kf); e.Running && w != 0 {
			a.ext().Will |= w
		}
		c.applyKeyframes(pass, css.PseudoElementNone, sh, kf, &an, e.Progress, a)
	}
}

// animate applies, over the declarations applied so far, the values the
// element's animations give it at the environment's time: 0, when Chrome
// takes its picture, unless a live page's clock moved on.
func (c *computer) animate(pass int, pseudo uint8, a *applier) {
	var list [8]anim
	n := 0
	for i := range list {
		list[i] = defaultAnim()
	}
	for _, d := range a.anims[:a.nanims] {
		if d.prop == pAnimation {
			n = c.animShorthand(d.toks, &list)
			continue
		}
		m := c.animLonghand(d.prop, d.toks, &list)
		if d.prop == pAnimationName {
			n = m
		}
	}
	a.nanims = 0
	for i := range list[:n] {
		an := &list[i]
		if len(an.name) == 0 {
			continue
		}
		if pass == passLate && pseudo == css.PseudoElementNone && (c.hidden || a.s.Display == DisplayNone) {
			// Chrome runs no animations of an element not shown, and
			// starts them over once it is.
			if st, ok := c.anims[c.animKey(pseudo, list[:n], i)]; ok && st.gen == c.gen {
				st.gen--
				c.anims[c.animKey(pseudo, list[:n], i)] = st
			}
			continue
		}
		if !c.timed {
			c.animated = append(c.animated, c.elem)
		}
		c.timed = true
		if kf := c.keyframes(an.name); kf != nil {
			now, paused, key := c.clock(pseudo, list[:n], i)
			if c.anims[key].cancelled {
				continue
			}
			if pass == passLate && pseudo == css.PseudoElementNone {
				c.animEvents(key, an, now)
			}
			p, ok, running := an.progress(now)
			// A paused animation's effect stays put, but Chrome still
			// gives it its layer. Only the late pass knows whether the
			// element is shown.
			c.animating = c.animating || pass == passLate && running && !paused && !c.hidden
			if w := composites(c.author, kf); running && w != 0 {
				a.ext().Will |= w
			}
			if ok {
				c.applyKeyframes(pass, pseudo, c.author, kf, an, p, a)
			}
		}
	}
}

// progress is the transformed progress of an at time now, in seconds of
// the document's timeline, if it has an effect, and whether it still
// changes after now, as the Web Animations model has them.
func (an *anim) progress(now float64) (float64, bool, bool) {
	active := 0.0
	if an.dur > 0 && an.iter > 0 {
		active = an.dur * an.iter
	}
	end := max(an.delay+active+an.endDelay, 0)
	before, after := max(min(an.delay, end), 0), max(min(an.delay+active, end), 0)
	running := now < after
	var t float64
	afterPhase := false
	switch {
	case now < before:
		if an.fill&fillBackwards == 0 {
			return 0, false, running
		}
		t = max(now-an.delay, 0)
	case now >= after:
		if an.fill&fillForwards == 0 {
			return 0, false, running
		}
		t = max(min(now-an.delay, active), 0)
		afterPhase = true
	default:
		t = now - an.delay
	}
	var overall float64
	switch {
	case an.dur == 0:
		overall = an.iterStart
		if now >= before {
			overall += an.iter
		}
	default:
		overall = t/an.dur + an.iterStart
	}
	var p float64
	if math.IsInf(overall, 0) {
		p = math.Mod(an.iterStart, 1)
	} else {
		p = overall - math.Floor(overall)
	}
	cur := math.Floor(overall)
	if p == 0 && afterPhase && t == active && an.iter != 0 {
		p, cur = 1, cur-1
	}
	if afterPhase && math.IsInf(an.iter, 1) {
		cur = math.Inf(1)
	}
	odd := math.Mod(cur, 2) == 1
	switch an.dir {
	case dirReverse:
		p = 1 - p
	case dirAlternate:
		if odd {
			p = 1 - p
		}
	case dirAlternateReverse:
		if !odd {
			p = 1 - p
		}
	}
	if an.fxOn {
		p = an.fx.at(p)
	}
	return p, true, running
}

func (c *computer) keyframes(name []byte) *css.Keyframes {
	h := css.HashExact(name)
	ks := c.author.Keyframes.Slice()
	for i := len(ks) - 1; i >= 0; i-- {
		k := &ks[i]
		if k.Hash == h && string(c.mem.Slice(k.Name, k.NameLen)) == string(name) {
			return k
		}
	}
	return nil
}

// animShorthand reads the animation shorthand into list and returns the
// number of animations.
func (c *computer) animShorthand(v tokens, list *[8]anim) int {
	n := 0
	for from := 0; from <= len(v.t) && n < len(list); {
		to := nextComma(v.t, from)
		item := v.t[from:to]
		from = to + 1
		an := defaultAnim()
		r := reader{mem: v.mem, t: item}
		times := 0
		seen, named := 0, false
		for !r.done() {
			t := r.peek()
			switch {
			case t.Kind == css.Dimension:
				if sec, ok := seconds(r.text(t), t.Num); ok {
					if times == 0 {
						an.dur = max(sec, 0)
					} else {
						an.delay = sec
					}
					times++
				}
				r.i++
			case t.Kind == css.Number:
				an.iter, seen = max(t.Num, 0), seen|8
				r.i++
			case t.Kind == css.Function:
				if e, ok := readEasing(&r); ok && seen&1 == 0 {
					an.ease, seen = e, seen|1
				} else {
					r.i = matching(r.t, r.i) + 1
				}
			case t.Kind == css.String:
				an.name = r.text(t)
				r.i++
			case t.Kind == css.Ident:
				// Each component is taken once; a keyword whose
				// component is already set is the name.
				w := r.text(t)
				if e, ok := easingKeyword(w); ok && seen&1 == 0 {
					an.ease, seen = e, seen|1
				} else if d, ok := directionKeyword(w); ok && seen&2 == 0 {
					an.dir, seen = d, seen|2
				} else if f, ok := fillKeyword(w); ok && seen&4 == 0 && !equalFold(w, "none") {
					an.fill, seen = f, seen|4
				} else if equalFold(w, "infinite") && seen&8 == 0 {
					an.iter, seen = math.Inf(1), seen|8
				} else if (equalFold(w, "running") || equalFold(w, "paused")) && seen&16 == 0 {
					an.paused, seen = equalFold(w, "paused"), seen|16
				} else if equalFold(w, "none") {
					if seen&4 == 0 && named {
						seen |= 4
					} else {
						an.name, named = nil, true
					}
				} else {
					an.name, named = w, true
				}
				r.i++
			default:
				r.i++
			}
		}
		list[n] = an
		n++
	}
	return n
}

// animLonghand sets one property of every animation in list from its
// comma-separated values, repeating them as needed, and returns how many
// values it has.
func (c *computer) animLonghand(p Prop, v tokens, list *[8]anim) int {
	var vals [8][]css.Token
	m := 0
	for from := 0; from <= len(v.t) && m < len(vals); {
		to := nextComma(v.t, from)
		vals[m] = v.t[from:to]
		m++
		from = to + 1
	}
	if m == 0 {
		return 0
	}
	for i := range list {
		an := &list[i]
		r := reader{mem: v.mem, t: vals[i%m]}
		t := r.peek()
		if t == nil {
			continue
		}
		switch p {
		case pAnimationName:
			if t.Kind == css.String || t.Kind == css.Ident && !equalFold(r.text(t), "none") {
				an.name = r.text(t)
			} else {
				an.name = nil
			}
		case pAnimationDuration, pAnimationDelay:
			if t.Kind == css.Dimension {
				if sec, ok := seconds(r.text(t), t.Num); ok {
					if p == pAnimationDuration {
						an.dur = max(sec, 0)
					} else {
						an.delay = sec
					}
				}
			}
		case pAnimationTimingFunction:
			if t.Kind == css.Ident {
				if e, ok := easingKeyword(r.text(t)); ok {
					an.ease = e
				}
			} else if e, ok := readEasing(&r); ok {
				an.ease = e
			}
		case pAnimationIterationCount:
			if t.Kind == css.Number {
				an.iter = max(t.Num, 0)
			} else if t.Kind == css.Ident && equalFold(r.text(t), "infinite") {
				an.iter = math.Inf(1)
			}
		case pAnimationDirection:
			if t.Kind == css.Ident {
				if d, ok := directionKeyword(r.text(t)); ok {
					an.dir = d
				}
			}
		case pAnimationFillMode:
			if t.Kind == css.Ident {
				if f, ok := fillKeyword(r.text(t)); ok {
					an.fill = f
				}
			}
		case pAnimationPlayState:
			if t.Kind == css.Ident {
				switch w := r.text(t); {
				case equalFold(w, "paused"):
					an.paused = true
				case equalFold(w, "running"):
					an.paused = false
				}
			}
		}
	}
	return m
}

// nextComma is the index of the first top-level comma in t from from on,
// or len(t).
func nextComma(t []css.Token, from int) int {
	for i := from; i < len(t); i++ {
		switch t[i].Kind {
		case css.Function, css.LParen, css.LBracket, css.LBrace:
			i = matching(t, i)
		case css.Comma:
			return i
		}
	}
	return len(t)
}

func seconds(unit []byte, v float64) (float64, bool) {
	switch {
	case equalFold(unit, "s"):
		return v, true
	case equalFold(unit, "ms"):
		return v / 1000, true
	}
	return 0, false
}

func directionKeyword(w []byte) (uint8, bool) {
	switch {
	case equalFold(w, "normal"):
		return dirNormal, true
	case equalFold(w, "reverse"):
		return dirReverse, true
	case equalFold(w, "alternate"):
		return dirAlternate, true
	case equalFold(w, "alternate-reverse"):
		return dirAlternateReverse, true
	}
	return 0, false
}

func fillKeyword(w []byte) (uint8, bool) {
	switch {
	case equalFold(w, "none"):
		return 0, true
	case equalFold(w, "forwards"):
		return fillForwards, true
	case equalFold(w, "backwards"):
		return fillBackwards, true
	case equalFold(w, "both"):
		return fillForwards | fillBackwards, true
	}
	return 0, false
}

func easingKeyword(w []byte) (easing, bool) {
	switch {
	case equalFold(w, "linear"):
		return easing{bez: [4]float64{0, 0, 1, 1}}, true
	case equalFold(w, "ease"):
		return easeDefault, true
	case equalFold(w, "ease-in"):
		return easing{bez: [4]float64{0.42, 0, 1, 1}}, true
	case equalFold(w, "ease-out"):
		return easing{bez: [4]float64{0, 0, 0.58, 1}}, true
	case equalFold(w, "ease-in-out"):
		return easing{bez: [4]float64{0.42, 0, 0.58, 1}}, true
	case equalFold(w, "step-start"):
		return easing{steps: 1, jump: 1}, true
	case equalFold(w, "step-end"):
		return easing{steps: 1}, true
	}
	return easing{}, false
}

// readEasing reads cubic-bezier(), steps() or linear() at r.
func readEasing(r *reader) (easing, bool) {
	t := r.peek()
	if t == nil || t.Kind != css.Function {
		return easing{}, false
	}
	f := r.text(t)
	end := matching(r.t, r.i)
	args := reader{mem: r.mem, t: r.t[r.i+1 : end]}
	r.i = end + 1
	var nums [4]float64
	n := 0
	var kw []byte
	for !args.done() {
		a := args.peek()
		switch a.Kind {
		case css.Number:
			if n < len(nums) {
				nums[n] = a.Num
			}
			n++
		case css.Ident:
			kw = args.text(a)
		case css.Comma:
		default:
			return easing{}, false
		}
		args.i++
	}
	switch {
	case equalFold(f, "cubic-bezier"):
		if n != 4 || nums[0] < 0 || nums[0] > 1 || nums[2] < 0 || nums[2] > 1 {
			return easing{}, false
		}
		return easing{bez: nums}, true
	case equalFold(f, "steps"):
		if n != 1 || nums[0] < 1 {
			return easing{}, false
		}
		e := easing{steps: int(nums[0])}
		switch {
		case kw == nil, equalFold(kw, "end"), equalFold(kw, "jump-end"):
		case equalFold(kw, "start"), equalFold(kw, "jump-start"):
			e.jump = 1
		case equalFold(kw, "jump-none"):
			e.jump = 2
			if e.steps < 2 {
				return easing{}, false
			}
		case equalFold(kw, "jump-both"):
			e.jump = 3
		default:
			return easing{}, false
		}
		return e, true
	case equalFold(f, "linear"):
		return easing{bez: [4]float64{0, 0, 1, 1}}, true
	}
	return easing{}, false
}

// at is the eased progress of input progress x.
func (e *easing) at(x float64) float64 {
	if e.steps > 0 {
		n := float64(e.steps)
		step := math.Floor(x * n)
		if e.jump == 1 || e.jump == 3 {
			step++
		}
		if x >= 0 && step < 0 {
			step = 0
		}
		jumps := n
		switch e.jump {
		case 2:
			jumps = n - 1
		case 3:
			jumps = n + 1
		}
		if x <= 1 && step > jumps {
			step = jumps
		}
		return step / jumps
	}
	x1, y1, x2, y2 := e.bez[0], e.bez[1], e.bez[2], e.bez[3]
	if x1 == y1 && x2 == y2 {
		return x
	}
	bx := func(t float64) float64 {
		return float64((float64((1-float64(3*x2)+float64(3*x1))*t)+(float64(3*x2)-float64(6*x1)))*t*t) + float64(3*x1*t)
	}
	by := func(t float64) float64 {
		return float64((float64((1-float64(3*y2)+float64(3*y1))*t)+(float64(3*y2)-float64(6*y1)))*t*t) + float64(3*y1*t)
	}
	dx := func(t float64) float64 {
		return float64((float64(3*(1-float64(3*x2)+float64(3*x1))*t)+2*(float64(3*x2)-float64(6*x1)))*t) + float64(3*x1)
	}
	t := x
	for range 8 {
		f := bx(t) - x
		if math.Abs(f) < 1e-7 {
			return by(t)
		}
		d := dx(t)
		if math.Abs(d) < 1e-6 {
			break
		}
		t -= f / d
	}
	lo, hi := 0.0, 1.0
	t = x
	for range 64 {
		v := bx(t)
		if math.Abs(v-x) < 1e-7 {
			break
		}
		if v < x {
			lo = t
		} else {
			hi = t
		}
		t = (lo + hi) / 2
	}
	return by(t)
}

// applyKeyframes applies the values keyframes kf of sheet sh give at
// directed progress p, each property interpolated between its keyframes
// around p.
func (c *computer) applyKeyframes(pass int, pseudo uint8, sh *css.Sheet, kf *css.Keyframes, an *anim, p float64, a *applier) {
	frames := sh.Frames.Slice()[kf.First : kf.First+kf.N]
	decls := sh.Decls.Slice()
	var done [64]uint16
	nd := 0
	for fi := range frames {
		for di := frames[fi].Decls; di < frames[fi].Decls+frames[fi].NDecls; di++ {
			prop := Prop(decls[di].Prop)
			if decls[di].Prop == css.PropCustom || isAnimProp(prop) {
				continue
			}
			seen := false
			for _, q := range done[:nd] {
				if q == uint16(prop) {
					seen = true
				}
			}
			if seen || nd == len(done) {
				continue
			}
			done[nd] = uint16(prop)
			nd++
			c.animateProp(pass, pseudo, sh, frames, prop, an, p, a)
		}
	}
}

// composites is the Ext.Will bits of keyframes kf of sheet sh: those of
// will-change naming what they animate of opacity and a transform, which
// Chrome composites while the animation has not ended.
func composites(sh *css.Sheet, kf *css.Keyframes) uint8 {
	decls := sh.Decls.Slice()
	var w uint8
	for _, f := range sh.Frames.Slice()[kf.First : kf.First+kf.N] {
		for _, d := range decls[f.Decls : f.Decls+f.NDecls] {
			if d.Prop == css.PropCustom {
				continue
			}
			switch Prop(d.Prop) {
			case pOpacity:
				w |= WillComposite
			case pTransform, pTranslate, pRotate, pScale:
				w |= WillComposite | WillTransform
			}
		}
	}
	return w
}

func isAnimProp(p Prop) bool {
	return p == pAnimation || p == pTransition || p >= pAnimationName && p <= pTransitionBehavior
}

// frameDecl is the last declaration of prop in frame f of sheet sh, or nil.
func frameDecl(sh *css.Sheet, f *css.Frame, prop Prop) *css.Decl {
	decls := sh.Decls.Slice()
	var found *css.Decl
	for di := f.Decls; di < f.Decls+f.NDecls; di++ {
		if Prop(decls[di].Prop) == prop && decls[di].Prop != css.PropCustom {
			found = &decls[di]
		}
	}
	return found
}

// animateProp applies prop's animated value at progress p: from the
// keyframes declaring it, with the underlying value at 0% and 100% where
// none does.
func (c *computer) animateProp(pass int, pseudo uint8, sh *css.Sheet, frames []css.Frame, prop Prop, an *anim, p float64, a *applier) {
	var lo, hi *css.Decl
	loOff, hiOff := 0.0, 1.0
	var loFrame *css.Frame
	for i := range frames {
		f := &frames[i]
		d := frameDecl(sh, f, prop)
		if d == nil {
			continue
		}
		off := float64(f.Offset)
		if off <= p && (lo == nil || off >= loOff) {
			lo, loOff, loFrame = d, off, f
		}
		if off >= p && (hi == nil || off <= hiOff) {
			hi, hiOff = d, off
		}
	}
	mem := sh.Mem
	if lo == nil || hi == nil {
		u := c.underlying(prop, pseudo)
		if lo == nil {
			lo, loOff = u, 0
		}
		if hi == nil {
			hi, hiOff = u, 1
		}
	}
	if lo != nil && loOff == p {
		c.applyDecl(pass, mem, lo, originAuthor, a)
		return
	}
	if hi != nil && hiOff == p {
		c.applyDecl(pass, mem, hi, originAuthor, a)
		return
	}
	x := (p - loOff) / (hiOff - loOff)
	e := an.ease
	if loFrame != nil {
		if td := frameDecl(sh, loFrame, pAnimationTimingFunction); td != nil {
			r := reader{mem: mem, t: css.TokensAt(mem, td.Toks, td.N)}
			if t := r.peek(); t != nil && t.Kind == css.Ident {
				if k, ok := easingKeyword(r.text(t)); ok {
					e = k
				}
			} else if k, ok := readEasing(&r); ok {
				e = k
			}
		}
	}
	q := e.at(x)
	if lo != nil && hi != nil && lo.Var == 0 && hi.Var == 0 {
		if d, ok := c.interpolate(mem, lo, hi, q); ok {
			c.applyDecl(pass, c.mem, &d, originAuthor, a)
			return
		}
	}
	switch {
	case q < 0.5 && lo != nil:
		c.applyDecl(pass, mem, lo, originAuthor, a)
	case q >= 0.5 && hi != nil:
		c.applyDecl(pass, mem, hi, originAuthor, a)
	}
}

// underlying is the value the element has for prop without its
// animations, which keyframes not declaring prop at 0% or 100% start or end
// at: the last normal author declaration of it, or the initial value of
// the properties that need one. It is nil when a shorthand set prop last.
func (c *computer) underlying(prop Prop, pseudo uint8) *css.Decl {
	var buf [16]Prop
	var side *css.Decl
	look := func(d *css.Decl) (found, stop bool) {
		if d.Important != 0 || d.Prop == css.PropCustom {
			return false, false
		}
		if Prop(d.Prop) == prop {
			return true, true
		}
		for _, l := range longhands(Prop(d.Prop), &buf) {
			if l == prop {
				side = c.sideOf(d, prop)
				return false, true
			}
		}
		return false, false
	}
	if pseudo == css.PseudoElementNone {
		in := c.inline.Slice()
		for i := len(in) - 1; i >= 0; i-- {
			if found, stop := look(&in[i]); stop {
				if found {
					return &in[i]
				}
				return side
			}
		}
	}
	ms := c.matched.Slice()
	if c.author == nil {
		ms = nil
	}
	for j := len(ms) - 1; j >= 0 && ms[j].origin != originUA; j-- {
		if ms[j].pseudo != pseudo {
			continue
		}
		r := c.author.Rules.At(int(ms[j].rule))
		decls := c.author.Decls.Slice()
		for di := r.Decls + r.NDecls; di > r.Decls; di-- {
			if found, stop := look(&decls[di-1]); stop {
				if found {
					return &decls[di-1]
				}
				return side
			}
		}
	}
	return c.initialDecl(prop)
}

// initialDecl is a declaration of prop's initial value, for transform,
// opacity, margins and paddings, which animations blend from; nil for
// other properties.
func (c *computer) initialDecl(prop Prop) *css.Decl {
	out := pagemem.NewVec[css.Token](c.scratch, 1)
	switch {
	case prop == pTransform:
		out.Push(css.Token{Kind: css.Ident, Ref: c.scratch.Bytes(noneBytes), Len: uint32(len(noneBytes))})
	case prop == pOpacity:
		out.Push(css.Token{Kind: css.Number, Num: 1, Flag: css.FlagInteger})
	case prop >= pMarginTop && prop <= pMarginLeft, prop >= pPaddingTop && prop <= pPaddingLeft:
		out.Push(css.Token{Kind: css.Number, Flag: css.FlagInteger})
	default:
		return nil
	}
	d := &c.under
	*d = css.Decl{Prop: uint16(prop), Toks: out.Ref(), N: 1}
	return d
}

var noneBytes = []byte("none")

// sideOf is the value box shorthand d gives prop, one of its four sides,
// or nil.
func (c *computer) sideOf(d *css.Decl, prop Prop) *css.Decl {
	var top Prop
	switch Prop(d.Prop) {
	case pMargin:
		top = pMarginTop
	case pPadding:
		top = pPaddingTop
	case pInset:
		top = pTop
	default:
		return nil
	}
	if d.Var != 0 || prop < top || prop > top+3 {
		return nil
	}
	t := css.TokensAt(c.mem, d.Toks, d.N)
	var vals [4][2]int
	n := 0
	for i := 0; i < len(t); {
		if t[i].Kind == css.Whitespace {
			i++
			continue
		}
		if n == len(vals) {
			return nil
		}
		start := i
		if t[i].Kind == css.Function || t[i].Kind == css.LParen {
			depth := 0
			for ; i < len(t); i++ {
				switch t[i].Kind {
				case css.Function, css.LParen:
					depth++
				case css.RParen:
					depth--
				}
				if depth == 0 {
					break
				}
			}
			if depth != 0 {
				return nil
			}
		}
		i++
		vals[n] = [2]int{start, i}
		n++
	}
	if n == 0 {
		return nil
	}
	pick := [5][4]int{{}, {0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}
	v := vals[pick[n][prop-top]]
	out := pagemem.NewVec[css.Token](c.scratch, v[1]-v[0])
	for _, x := range t[v[0]:v[1]] {
		out.Push(x)
	}
	c.under = css.Decl{Prop: uint16(prop), Toks: out.Ref(), N: uint32(out.Len())}
	return &c.under
}

// identityTransform is the transform list of the same functions as t that
// does nothing, which none interpolates with.
func identityTransform(mem *pagemem.Memory, t []css.Token, out *pagemem.Vec[css.Token]) bool {
	var fn []byte
	arg := 0
	for i := range t {
		x := t[i]
		switch x.Kind {
		case css.Function:
			fn, arg = css.Text(mem, &x), 0
		case css.Comma:
			arg++
		case css.RParen:
			fn = nil
		case css.Number, css.Dimension, css.Percentage:
			if fn == nil {
				return false
			}
			x.Num = 0
			switch {
			case len(fn) >= 5 && equalFold(fn[:5], "scale"):
				x.Kind, x.Num = css.Number, 1
			case equalFold(fn, "matrix"):
				if arg == 0 || arg == 3 {
					x.Num = 1
				}
			case equalFold(fn, "matrix3d"):
				if arg%5 == 0 {
					x.Num = 1
				}
			case equalFold(fn, "perspective"):
				return false
			}
			x.Flag |= css.FlagInteger
		case css.Whitespace:
		default:
			return false
		}
		out.Push(x)
	}
	return fn == nil
}

// interpolate blends two declarations of a property whose values have the
// same shape, number by number, or which are both colors.
func (c *computer) interpolate(mem *pagemem.Memory, lo, hi *css.Decl, q float64) (css.Decl, bool) {
	at := css.TokensAt(mem, lo.Toks, lo.N)
	bt := css.TokensAt(mem, hi.Toks, hi.N)
	out := pagemem.NewVec[css.Token](c.scratch, len(at))
	var l lengths
	ra, rb := reader{mem: mem, t: at}, reader{mem: mem, t: bt}
	if ca, _, ok := l.color(&ra); ok && ra.done() {
		if cb, _, ok := l.color(&rb); ok && rb.done() {
			var buf [8]byte
			v := mixColor(ca, cb, q)
			const hex = "0123456789abcdef"
			for i := range 4 {
				b := byte(v >> (8 * i))
				buf[2*i], buf[2*i+1] = hex[b>>4], hex[b&15]
			}
			ref := c.scratch.Bytes(buf[:])
			out.Push(css.Token{Kind: css.Hash, Ref: ref, Len: 8})
			return css.Decl{Prop: lo.Prop, Toks: out.Ref(), N: 1}, true
		}
	}
	strip := func(t []css.Token) []css.Token {
		for len(t) > 0 && t[0].Kind == css.Whitespace {
			t = t[1:]
		}
		for len(t) > 0 && t[len(t)-1].Kind == css.Whitespace {
			t = t[:len(t)-1]
		}
		return t
	}
	at, bt = strip(at), strip(bt)
	isNone := func(t []css.Token) bool {
		return len(t) == 1 && t[0].Kind == css.Ident && equalFold(css.Text(mem, &t[0]), "none")
	}
	if Prop(lo.Prop) == pTransform && isNone(at) != isNone(bt) {
		id := pagemem.NewVec[css.Token](c.scratch, max(len(at), len(bt)))
		if isNone(at) {
			if !identityTransform(mem, bt, &id) {
				return css.Decl{}, false
			}
			at = id.Slice()
		} else {
			if !identityTransform(mem, at, &id) {
				return css.Decl{}, false
			}
			bt = id.Slice()
		}
	}
	if d, ok := c.mixTokens(mem, lo, at, bt, q); ok {
		return d, true
	}
	if mixable(mem, at) && mixable(mem, bt) {
		return c.mixCalc(lo, at, bt, q), true
	}
	return c.mixParts(mem, lo, at, bt, q)
}

// mixParts blends lists of the same length, such as translate's "-200px 0"
// and "calc(100vw + 80px) 0", item by item.
func (c *computer) mixParts(mem *pagemem.Memory, lo *css.Decl, at, bt []css.Token, q float64) (css.Decl, bool) {
	var pa, pb [4][]css.Token
	na, nb := splitParts(at, &pa), splitParts(bt, &pb)
	if na < 2 || na != nb {
		return css.Decl{}, false
	}
	out := pagemem.NewVec[css.Token](c.scratch, len(at)+len(bt)+16)
	for i := range na {
		if i > 0 {
			out.Push(css.Token{Kind: css.Whitespace})
		}
		d, ok := c.mixTokens(mem, lo, pa[i], pb[i], q)
		if !ok {
			x, y := c.zeroLength(mem, pa[i]), c.zeroLength(mem, pb[i])
			if !mixable(mem, x) || !mixable(mem, y) {
				return css.Decl{}, false
			}
			d = c.mixCalc(lo, x, y, q)
		}
		out.AppendSlice(css.TokensAt(mem, d.Toks, d.N))
	}
	return css.Decl{Prop: lo.Prop, Toks: out.Ref(), N: uint32(out.Len())}, true
}

// splitParts splits t at its top-level whitespace into at most len(p)
// parts, returning their number, or 0 if there are more.
func splitParts(t []css.Token, p *[4][]css.Token) int {
	n, depth, start := 0, 0, -1
	for i, x := range t {
		switch x.Kind {
		case css.Function, css.LParen:
			depth++
		case css.RParen:
			depth--
		case css.Whitespace:
			if depth == 0 {
				if start >= 0 {
					if n == len(p) {
						return 0
					}
					p[n] = t[start:i]
					n++
				}
				start = -1
				continue
			}
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		if n == len(p) {
			return 0
		}
		p[n] = t[start:]
		n++
	}
	return n
}

var pxBytes = []byte("px")

// zeroLength turns a bare 0 into 0px, so it can be blended with a calc().
func (c *computer) zeroLength(mem *pagemem.Memory, t []css.Token) []css.Token {
	if len(t) != 1 || t[0].Kind != css.Number || t[0].Num != 0 {
		return t
	}
	z := t[0]
	z.Kind, z.Ref, z.Len = css.Dimension, c.scratch.Bytes(pxBytes), uint32(len(pxBytes))
	out := pagemem.NewVec[css.Token](c.scratch, 1)
	out.Push(z)
	return out.Slice()
}

// mixTokens blends two values of the same shape number by number.
func (c *computer) mixTokens(mem *pagemem.Memory, lo *css.Decl, at, bt []css.Token, q float64) (css.Decl, bool) {
	if len(at) != len(bt) || len(at) == 0 {
		return css.Decl{}, false
	}
	out := pagemem.NewVec[css.Token](c.scratch, len(at))
	for i := range at {
		x, y := at[i], bt[i]
		if x.Kind == css.Number && x.Num == 0 && (y.Kind == css.Dimension || y.Kind == css.Percentage) {
			x.Kind, x.Ref, x.Len = y.Kind, y.Ref, y.Len
		}
		if y.Kind == css.Number && y.Num == 0 && (x.Kind == css.Dimension || x.Kind == css.Percentage) {
			y.Kind, y.Ref, y.Len = x.Kind, x.Ref, x.Len
		}
		if x.Kind != y.Kind {
			return css.Decl{}, false
		}
		switch x.Kind {
		case css.Number, css.Percentage, css.Dimension:
			if x.Kind == css.Dimension && !equalFoldBytes(css.Text(mem, &x), css.Text(mem, &y)) {
				return css.Decl{}, false
			}
			x.Num += float64((y.Num - x.Num) * q)
			x.Flag &^= css.FlagInteger
			// An integer blends as a number, rounded.
			switch Prop(lo.Prop) {
			case pZIndex, pOrder, pOrphans, pWidows, pColumnCount:
				if x.Kind == css.Number {
					x.Num = math.Floor(x.Num + 0.5)
					x.Flag |= css.FlagInteger
				}
			}
		case css.Ident, css.Function, css.String, css.Hash, css.AtKeyword, css.URL:
			if string(css.Text(mem, &x)) != string(css.Text(mem, &y)) {
				return css.Decl{}, false
			}
		case css.Delim:
			if x.Ref != y.Ref {
				return css.Decl{}, false
			}
		}
		out.Push(x)
	}
	return css.Decl{Prop: lo.Prop, Toks: out.Ref(), N: uint32(out.Len())}, true
}

// mixable reports whether t is one length or percentage, or a calc(),
// min(), max() or clamp() of them, which Chrome blends as calc().
func mixable(mem *pagemem.Memory, t []css.Token) bool {
	if len(t) == 1 {
		return t[0].Kind == css.Dimension || t[0].Kind == css.Percentage
	}
	if len(t) < 3 || t[0].Kind != css.Function || t[len(t)-1].Kind != css.RParen {
		return false
	}
	switch name := css.Text(mem, &t[0]); {
	case equalFold(name, "calc"), equalFold(name, "min"), equalFold(name, "max"), equalFold(name, "clamp"):
	default:
		return false
	}
	depth := 0
	for i, x := range t {
		switch x.Kind {
		case css.Function, css.LParen:
			depth++
		case css.RParen:
			depth--
			if depth == 0 && i != len(t)-1 {
				return false
			}
		}
	}
	return depth == 0
}

var calcBytes = []byte("calc")

// mixCalc is calc((a) * (1 - q) + (b) * q).
func (c *computer) mixCalc(lo *css.Decl, at, bt []css.Token, q float64) css.Decl {
	out := pagemem.NewVec[css.Token](c.scratch, len(at)+len(bt)+16)
	ws := css.Token{Kind: css.Whitespace}
	term := func(t []css.Token, f float64) {
		out.Push(css.Token{Kind: css.LParen})
		for _, x := range t {
			out.Push(x)
		}
		out.Push(css.Token{Kind: css.RParen})
		out.Push(ws)
		out.Push(css.Token{Kind: css.Delim, Ref: '*'})
		out.Push(ws)
		out.Push(css.Token{Kind: css.Number, Num: f})
	}
	out.Push(css.Token{Kind: css.Function, Ref: c.scratch.Bytes(calcBytes), Len: uint32(len(calcBytes))})
	term(at, 1-q)
	out.Push(ws)
	out.Push(css.Token{Kind: css.Delim, Ref: '+'})
	out.Push(ws)
	term(bt, q)
	out.Push(css.Token{Kind: css.RParen})
	return css.Decl{Prop: lo.Prop, Toks: out.Ref(), N: uint32(out.Len())}
}

// mixColor interpolates two RGBA colors (r in the low byte) in
// premultiplied sRGB.
func mixColor(a, b uint32, q float64) uint32 {
	ch := func(c uint32, i int) float64 { return float64(c >> (8 * i) & 0xff) }
	aa, ba := ch(a, 3)/255, ch(b, 3)/255
	alpha := aa + float64((ba-aa)*q)
	var v uint32
	for i := range 3 {
		x := float64(ch(a, i)*aa) + float64((float64(ch(b, i)*ba)-float64(ch(a, i)*aa))*q)
		if alpha > 0 {
			x /= alpha
		}
		v |= uint32(math.Round(min(max(x, 0), 255))) << (8 * i)
	}
	return v | uint32(math.Round(min(max(alpha*255, 0), 255)))<<24
}
