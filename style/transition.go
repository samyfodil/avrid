package style

import (
	"bytes"
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// transItem is one transition of an element's transition list: of prop,
// pAll for every property or pNone for none, with its timing.
type transItem struct {
	prop       Prop
	dur, delay float64
	ease       easing
}

// snap is a property's value kept from one Compute to the next: its
// tokens, those with text holding its offset in text as their Ref.
type snap struct {
	toks []css.Token
	text []byte
}

// transRun is a transition running: from one value to another, started
// at start on the document's timeline. Until the timeline moves on from
// the time it was made at, it is pending, as Chrome starts a transition
// on the frame after the change.
type transRun struct {
	from, to snap
	// back is the value it started from as Chrome reverses it, the end
	// of the one it reversed, and short what it shortened its duration
	// by.
	back              snap
	short             float64
	start, dur, delay float64
	ease              easing
	pending           bool
	// fired counts the events of run and start fired.
	fired uint8
	// id identifies it to scripts and gen is the Compute that made it;
	// held is set while a script holds its current time at hold.
	id   uint64
	gen  uint32
	held bool
	hold float64
}

// elapsed is the transition's current time at timeline time now.
func (r *transRun) elapsed(now float64) float64 {
	if r.held {
		return r.hold
	}
	return now - r.start
}

// AnimEvent is an event of an element's transition: transitionrun,
// transitionstart, transitionend or transitioncancel, of the property
// named Name, with the time it had run, in seconds.
type AnimEvent struct {
	Node    dom.Ref
	Type    string
	Name    string
	Elapsed float64
}

func (c *computer) fire(n dom.Ref, typ string, p Prop, elapsed float64) {
	if !c.env.Events {
		return
	}
	c.events = append(c.events, AnimEvent{Node: n, Type: typ, Name: propName(p), Elapsed: elapsed})
}

// cancel ends run r of element n's property p before its time, firing
// transitioncancel if it fired transitionrun.
func (c *computer) cancel(n dom.Ref, p Prop, r *transRun) {
	if r != nil && r.fired > 0 {
		c.fire(n, "transitioncancel", p, min(max(r.elapsed(c.env.Time)-r.delay, 0), r.dur))
	}
}

// untransition cancels element n's transitions, as when it is not shown.
func (c *computer) untransition(n dom.Ref) {
	if et := c.trans[n]; et != nil {
		for i := range et.props {
			c.cancel(n, et.props[i].prop, et.props[i].run)
		}
		delete(c.trans, n)
	}
}

// tick fires the events of run r of element n's property p up to time t
// into its active duration, as Chrome does when it updates animations.
func (c *computer) tick(n dom.Ref, p Prop, r *transRun, t float64, done bool) {
	if r.pending {
		return
	}
	at := min(max(-r.delay, 0), r.dur)
	if r.fired == 0 {
		c.fire(n, "transitionrun", p, at)
		r.fired = 1
	}
	if r.fired == 1 && (t >= 0 || done) {
		c.fire(n, "transitionstart", p, at)
		r.fired = 2
	}
	if done {
		c.fire(n, "transitionend", p, r.dur)
	}
}

var propNameOf []string

// propName is property p's name, the shortest of its names not prefixed.
func propName(p Prop) string {
	if propNameOf == nil {
		propNameOf = make([]string, numLonghands)
		for name, q := range propNames {
			if q >= numLonghands || strings.HasPrefix(name, "-") {
				continue
			}
			if o := propNameOf[q]; o == "" || len(name) < len(o) || len(name) == len(o) && name < o {
				propNameOf[q] = name
			}
		}
	}
	if int(p) < len(propNameOf) {
		return propNameOf[p]
	}
	return ""
}

// propTrans is what a transitioning element keeps of a property: its
// value in the last Compute, if it had one, and its transition, if one
// runs.
type propTrans struct {
	prop Prop
	last snap
	has  bool
	run  *transRun
	// plain is the computed value last was made from, if it was.
	plain []byte
}

// elemTrans is what an element with transitions keeps: its properties,
// as of the Compute gen counts, in which it was last styled or found.
type elemTrans struct {
	gen   uint32
	props []propTrans
	// key and pref are what the element's style depended on when it was
	// last styled, as the style cache keys it.
	key  uint64
	pref pagemem.Ref
}

func (e *elemTrans) find(p Prop) *propTrans {
	for i := range e.props {
		if e.props[i].prop == p {
			return &e.props[i]
		}
	}
	return nil
}

// transition applies, over all the element's declarations, the values its
// running transitions give it at the environment's time. In the late pass
// it first starts a transition for each property whose value changed
// since the last Compute, if its transition list says to, as Chrome does
// on a style change.
func (c *computer) transition(pass int, n dom.Ref, pseudo uint8, a *applier) {
	if pseudo != css.PseudoElementNone || pass == passCustom {
		return
	}
	if pass == passEarly {
		c.plainOf.node, c.plainOf.size, c.plainOf.color = n, a.s.Size, a.s.Color
	}
	et := c.trans[n]
	if pass == passLate {
		et = c.detect(n, a)
	}
	if et == nil {
		return
	}
	if et.running() {
		if !c.timed {
			c.animated = append(c.animated, n)
		}
		c.timed = true
	}
	now := c.env.Time
	for i := range et.props {
		pt := &et.props[i]
		if pt.run == nil {
			continue
		}
		d, done := c.transValue(pt.prop, pt.run, now)
		if pass == passLate {
			c.tick(n, pt.prop, pt.run, pt.run.elapsed(now)-pt.run.delay, done)
		}
		if done {
			if pass == passLate {
				pt.run = nil
			}
			continue
		}
		if pass == passLate && !c.hidden {
			c.animating = true
		}
		c.applyDecl(pass, c.mem, &d, originAuthor, a)
	}
}

// detect starts and cancels element n's transitions as its properties'
// values and its transition list changed, and returns what it keeps, or
// nil if it has no transitions.
func (c *computer) detect(n dom.Ref, a *applier) *elemTrans {
	var list [8]transItem
	m := c.transList(a, &list)
	timed := false
	for _, it := range list[:m] {
		if it.prop != pNone && it.prop != 0 && max(it.dur, 0)+it.delay > 0 {
			timed = true
		}
	}
	et := c.trans[n]
	if c.hidden || !timed && (et == nil || !et.running()) {
		c.untransition(n)
		return nil
	}
	// An element not styled in the last Compute, as when it was not
	// displayed, starts with no transitions. One that was but had none
	// starts from the style it had.
	fresh := et == nil || et.gen+1 < c.gen
	untracked, looked, added := et == nil, false, false
	var before *Style
	if et == nil {
		et = &elemTrans{}
		if c.trans == nil {
			c.trans = map[dom.Ref]*elemTrans{}
		}
		c.trans[n] = et
	} else if fresh {
		et.props = et.props[:0]
	}
	et.gen = c.gen
	var buf [128]Prop
	cands := buf[:0]
	add := func(p Prop) {
		if p == pNone || p >= numLonghands || isAnimProp(p) || p == pDisplay {
			return
		}
		for _, q := range cands {
			if q == p {
				return
			}
		}
		if len(cands) < len(buf) {
			cands = append(cands, p)
		}
	}
	var lb [16]Prop
	all := false
	for _, it := range list[:m] {
		switch {
		case it.prop == pAll:
			all = true
		case it.prop != pNone && it.prop != 0:
			for _, l := range longhands(it.prop, &lb) {
				add(l)
			}
		}
	}
	if all {
		c.declared(add)
	}
	for i := range et.props {
		add(et.props[i].prop)
	}
	now := c.env.Time
	for _, p := range cands {
		pt := et.find(p)
		cur, ok := c.snapOf(p)
		var plain []byte
		if !ok {
			var up *snap
			switch plain, up, ok = c.plain(n, p, a, &cur); {
			case up != nil:
				cur, plain = *up, nil
			case !ok:
				plain = nil
			case pt != nil && pt.has && len(pt.plain) > 0 && bytes.Equal(pt.plain, plain):
				cur = pt.last
			default:
				cur = c.textSnap(plain)
			}
		}
		it, matched := transFor(list[:m], p)
		if pt == nil {
			et.props = append(et.props, propTrans{prop: p})
			pt = &et.props[len(et.props)-1]
			// A property newly given a value starts from the one it had,
			// or else its initial one, where it has one to blend with.
			if !fresh || untracked {
				if !looked {
					before, looked = c.before(n), true
				}
				pt.last, pt.has = cur, ok
				var was []byte
				known := false
				if before != nil && ok {
					was, known = computedText(c.texts[1][:0], before, before.X(c.mem), p, &cur)
					c.texts[1] = was
				}
				switch {
				case known:
					now, up, ok := plain, (*snap)(nil), true
					if now == nil {
						now, up, ok = c.plain(n, p, a, &cur)
					}
					if up != nil || !ok || !bytes.Equal(was, now) {
						pt.last = c.textSnap(was)
					}
				case !fresh:
					pt.last, pt.has = c.initialSnap(p)
				}
			} else {
				pt.last, pt.has = cur, ok
			}
			added = true
		}
		if pt.run != nil && !matched {
			c.cancel(n, p, pt.run)
			pt.run = nil
		}
		if pt.has == ok && (!ok || sameSnap(&pt.last, &cur) || pt.run == nil && c.sameComputed(n, p, a, &cur, plain)) {
			pt.last = cur
			pt.plain = append(pt.plain[:0], plain...)
			continue
		}
		from := pt.last
		var old *transRun
		if r := pt.run; r != nil {
			if d, done := c.transValue(p, r, now); !done {
				from, old = c.snapDecl(&d), r
				c.cancel(n, p, r)
			}
		}
		pt.run = nil
		if matched && ok && pt.has && max(it.dur, 0)+it.delay > 0 {
			fd, td := c.snapToDecl(p, &from), c.snapToDecl(p, &cur)
			if _, blends := c.interpolate(c.mem, &fd, &td, 0.5); blends {
				c.lastID++
				r := &transRun{from: from, to: cur, back: from, short: 1, start: now, dur: max(it.dur, 0), delay: it.delay, ease: it.ease, pending: c.env.Between, id: c.lastID, gen: c.gen}
				// Going back to the value a running transition started
				// from, it runs for as long as that one had, as Chrome
				// shortens it.
				if old != nil && sameSnap(&old.back, &cur) {
					q := 0.0
					if !old.pending && old.dur > 0 {
						q = old.ease.at(min(max((old.elapsed(now)-old.delay)/old.dur, 0), 1))
					}
					r.back, r.short = old.to, min(math.Abs(float64(q*old.short)+1-old.short), 1)
					r.dur *= r.short
					if r.delay < 0 {
						r.delay *= r.short
					}
				}
				pt.run = r
			}
		}
		pt.last, pt.has = cur, ok
		pt.plain = append(pt.plain[:0], plain...)
	}
	// Chrome fires the events of an element's transitions in the order
	// of their properties' names.
	if added {
		slices.SortFunc(et.props, func(x, y propTrans) int { return strings.Compare(propName(x.prop), propName(y.prop)) })
	}
	return et
}

// plain is the computed value of prop element n has without its
// transitions, as it is styled, a transform in the functions of shape;
// or, for a value it inherits from an ancestor's transition, up, the one
// that runs to.
func (c *computer) plain(n dom.Ref, p Prop, a *applier, shape *snap) (text []byte, up *snap, ok bool) {
	s := a.s
	if (p == pColor || p == pFontSize) && c.plainOf.node == n {
		plain := *s
		plain.Size, plain.Color = c.plainOf.size, c.plainOf.color
		s = &plain
	}
	text, ok = computedText(c.texts[0][:0], s, a.x, p, shape)
	c.texts[0] = text
	if !ok || len(c.animated) == 0 || !inheritedProp(p) {
		return text, nil, ok
	}
	for u := c.doc.Parent(n); u != 0 && u != c.doc.Root && c.doc.Aux(u) != 0; u = c.doc.Parent(u) {
		if et := c.trans[u]; et != nil && et.gen == c.gen {
			if pt := et.find(p); pt != nil && pt.run != nil {
				return nil, &pt.last, pt.has
			}
		}
		us := c.style(pagemem.Ref(c.doc.Aux(u)))
		w, ok := computedText(c.texts[2][:0], us, us.X(c.mem), p, shape)
		c.texts[2] = w
		if !ok || !bytes.Equal(text, w) {
			break
		}
	}
	return text, nil, ok
}

// sameComputed is whether the value of prop element n had before this
// Compute is, as computed, now, its value now being cur, or plain if it
// does not declare one. A transform list is not, as rotate(360deg) is
// not rotate(0deg) though both turn by none.
func (c *computer) sameComputed(n dom.Ref, p Prop, a *applier, cur *snap, plain []byte) bool {
	if p == pTransform {
		return false
	}
	before := c.before(n)
	if before == nil {
		return false
	}
	if plain == nil {
		now, up, ok := c.plain(n, p, a, cur)
		if up != nil || !ok {
			return false
		}
		plain = now
	}
	was, ok := computedText(c.texts[1][:0], before, before.X(c.mem), p, cur)
	c.texts[1] = was
	return ok && bytes.Equal(was, plain)
}

func inheritedProp(p Prop) bool {
	switch p {
	case pColor, pFontSize, pLetterSpacing, pWordSpacing, pLineHeight, pTextIndent:
		return true
	}
	return false
}

// before is the style element n had in the last Compute, if it is still
// in memory and n was shown then.
func (c *computer) before(n dom.Ref) *Style {
	if !c.retained {
		return nil
	}
	if !c.sorted {
		slices.SortFunc(c.env.Before, func(a, b Before) int { return cmp.Compare(a.Node, b.Node) })
		c.sorted = true
	}
	i, found := slices.BinarySearchFunc(c.env.Before, n, func(b Before, n dom.Ref) int { return cmp.Compare(b.Node, n) })
	if !found || c.env.Before[i].Style == 0 {
		return nil
	}
	for a := n; a != 0 && a != c.doc.Root; a = c.doc.Parent(a) {
		if slices.Contains(c.wasUnshown, a) {
			return nil
		}
	}
	return c.style(c.env.Before[i].Style)
}

func (e *elemTrans) running() bool {
	for i := range e.props {
		if e.props[i].run != nil {
			return true
		}
	}
	return false
}

// transValue is the value transition r of prop gives at time now, and
// whether it has ended.
func (c *computer) transValue(prop Prop, r *transRun, now float64) (css.Decl, bool) {
	if r.pending && now > r.start {
		r.start, r.pending = now, false
	}
	t := r.elapsed(now) - r.delay
	from := c.snapToDecl(prop, &r.from)
	if r.pending || t < 0 {
		return from, false
	}
	if t >= r.dur {
		return css.Decl{}, true
	}
	to := c.snapToDecl(prop, &r.to)
	d, ok := c.interpolate(c.mem, &from, &to, r.ease.at(t/r.dur))
	if !ok {
		return to, false
	}
	return d, false
}

// transFor is the transition of list that prop takes: the last naming it,
// or all properties.
func transFor(list []transItem, prop Prop) (transItem, bool) {
	var lb [16]Prop
	for i := len(list) - 1; i >= 0; i-- {
		switch it := list[i]; {
		case it.prop == pAll || it.prop == prop:
			return it, true
		case it.prop >= numLonghands:
			for _, l := range longhands(it.prop, &lb) {
				if l == prop {
					return it, true
				}
			}
		}
	}
	return transItem{}, false
}

// declared calls add with each longhand the element's author and inline
// declarations set.
func (c *computer) declared(add func(Prop)) {
	var lb [16]Prop
	each := func(d *css.Decl) {
		if d.Prop == css.PropCustom || Prop(d.Prop)&propLogical != 0 {
			return
		}
		for _, l := range longhands(Prop(d.Prop), &lb) {
			add(l)
		}
	}
	for i := range c.inline.Slice() {
		each(c.inline.At(i))
	}
	decls := c.author.Decls.Slice()
	for _, m := range c.matched.Slice() {
		if m.origin == originUA || m.pseudo != css.PseudoElementNone {
			continue
		}
		r := c.author.Rules.At(int(m.rule))
		for di := r.Decls; di < r.Decls+r.NDecls; di++ {
			each(&decls[di])
		}
	}
}

// snapOf is the element's value of prop without its animations and
// transitions, with its custom properties substituted, if it has one to
// blend.
func (c *computer) snapOf(prop Prop) (snap, bool) {
	d := c.underlying(prop, css.PseudoElementNone)
	if d == nil {
		return snap{}, false
	}
	toks := css.TokensAt(c.mem, d.Toks, d.N)
	if d.Var != 0 {
		mark := c.subst.Len()
		if !c.substitute(c.mem, toks, 0) {
			return snap{}, false
		}
		toks = c.subst.Slice()[mark:]
	}
	toks = trimTokens(toks)
	if len(toks) == 0 || globalKeyword(c.mem, toks) != kwNone {
		return snap{}, false
	}
	return makeSnap(c.mem, toks), true
}

// initialSnap is prop's initial value, for the properties underlying
// knows one of.
func (c *computer) initialSnap(prop Prop) (snap, bool) {
	d := c.initialDecl(prop)
	if d == nil {
		return snap{}, false
	}
	return makeSnap(c.mem, css.TokensAt(c.mem, d.Toks, d.N)), true
}

// snapDecl keeps declaration d's value.
func (c *computer) snapDecl(d *css.Decl) snap {
	return makeSnap(c.mem, css.TokensAt(c.mem, d.Toks, d.N))
}

func makeSnap(mem *pagemem.Memory, toks []css.Token) snap {
	s := snap{toks: make([]css.Token, len(toks))}
	for i, t := range toks {
		if t.Len > 0 {
			off := len(s.text)
			s.text = append(s.text, mem.Slice(t.Ref, t.Len)...)
			t.Ref = pagemem.Ref(off)
		}
		s.toks[i] = t
	}
	return s
}

// snapToDecl is a declaration of prop with value s, in scratch memory.
func (c *computer) snapToDecl(prop Prop, s *snap) css.Decl {
	base := c.scratch.Bytes(s.text)
	out := pagemem.NewVec[css.Token](c.scratch, len(s.toks))
	for _, t := range s.toks {
		if t.Len > 0 {
			t.Ref += base
		}
		out.Push(t)
	}
	return css.Decl{Prop: uint16(prop), Toks: out.Ref(), N: uint32(out.Len())}
}

func sameSnap(a, b *snap) bool {
	if len(a.toks) != len(b.toks) {
		return false
	}
	for i := range a.toks {
		x, y := &a.toks[i], &b.toks[i]
		if x.Kind != y.Kind || x.Num != y.Num || x.Flag != y.Flag || x.Len != y.Len {
			return false
		}
		if x.Len == 0 {
			if x.Ref != y.Ref {
				return false
			}
		} else if string(a.text[x.Ref:x.Ref+x.Len]) != string(b.text[y.Ref:y.Ref+y.Len]) {
			return false
		}
	}
	return true
}

// transList reads the element's transition declarations into list and
// returns the number of transitions: as many as transition-property names.
func (c *computer) transList(a *applier, list *[8]transItem) int {
	for i := range list {
		list[i] = transItem{prop: pAll, ease: easeDefault}
	}
	n := 1
	for _, d := range a.trans[:a.ntrans] {
		if d.prop == pTransition {
			n = transShorthand(d.toks, list)
			continue
		}
		if m := transLonghand(d.prop, d.toks, list); d.prop == pTransitionProperty {
			n = m
		}
	}
	return n
}

// transProp is the property a transition names.
func transProp(w []byte) Prop {
	switch {
	case equalFold(w, "all"):
		return pAll
	case equalFold(w, "none"):
		return pNone
	}
	p, ok := lookupProp(w)
	if !ok {
		return 0
	}
	return Prop(p)
}

func transShorthand(v tokens, list *[8]transItem) int {
	n := 0
	for from := 0; from <= len(v.t) && n < len(list); {
		to := nextComma(v.t, from)
		it := transItem{prop: pAll, ease: easeDefault}
		r := reader{mem: v.mem, t: v.t[from:to]}
		from = to + 1
		times, eased := 0, false
		for !r.done() {
			t := r.peek()
			switch t.Kind {
			case css.Dimension:
				if sec, ok := seconds(r.text(t), t.Num); ok {
					if times == 0 {
						it.dur = sec
					} else {
						it.delay = sec
					}
					times++
				}
				r.i++
			case css.Function:
				if e, ok := readEasing(&r); ok && !eased {
					it.ease, eased = e, true
				} else {
					r.i = matching(r.t, r.i) + 1
				}
			case css.Ident:
				w := r.text(t)
				if e, ok := easingKeyword(w); ok && !eased {
					it.ease, eased = e, true
				} else if !equalFold(w, "normal") && !equalFold(w, "allow-discrete") {
					it.prop = transProp(w)
				}
				r.i++
			default:
				r.i++
			}
		}
		list[n] = it
		n++
	}
	return n
}

func transLonghand(p Prop, v tokens, list *[8]transItem) int {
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
		it := &list[i]
		r := reader{mem: v.mem, t: vals[i%m]}
		t := r.peek()
		if t == nil {
			continue
		}
		switch p {
		case pTransitionProperty:
			if t.Kind == css.Ident {
				it.prop = transProp(r.text(t))
			}
		case pTransitionDuration, pTransitionDelay:
			if t.Kind == css.Dimension {
				if sec, ok := seconds(r.text(t), t.Num); ok {
					if p == pTransitionDuration {
						it.dur = sec
					} else {
						it.delay = sec
					}
				}
			}
		case pTransitionTimingFunction:
			if t.Kind == css.Ident {
				if e, ok := easingKeyword(r.text(t)); ok {
					it.ease = e
				}
			} else if e, ok := readEasing(&r); ok {
				it.ease = e
			}
		}
	}
	return m
}
