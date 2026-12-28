package style

import (
	"cmp"
	"hash/maphash"
	"math"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// Copy is an element of the copy an SVG <use> element shows, and the
// element it copies.
type Copy struct{ Node, Of dom.Ref }

// Env is what a page's styles depend on besides its document.
type Env struct {
	Author        *css.Sheet // the page's style sheets, finished; nil for none
	Width, Height float32    // the viewport, for vw and vh
	// Families is the page's web font families, at most MaxFamilies.
	Families []Family
	// Builtin gives the units of each built-in face, by Gen*4 +
	// font.Bold|Italic, the same each time; zero units are half an em.
	Builtin func(face int) FontUnits
	// ContainerSize, if set, is the content box size layout gave query
	// container n, for @container conditions and container units.
	ContainerSize func(n dom.Ref) (w, h float32, ok bool)
	// Containers, if not 0, identifies the sizes ContainerSize gives: the
	// same for the same sizes.
	Containers uint64
	// Hidden, if set, has Compute keep in it, which it resets, what the
	// elements inside one with display: none are styled from: they are
	// not drawn and so have no style in the tree, and Computer.Hidden
	// styles one as getComputedStyle asks.
	Hidden *pagemem.Arena
	// Time is the document timeline's time, in seconds, that animations
	// are styled at.
	Time float64
	// Effects, if set, are the keyframe effects of the page's scripts,
	// which apply over its CSS animations.
	Effects *Effects
	// Between is set when styling between frames, as a script asks for
	// a style or a layout: a transition a change starts then waits for
	// the next frame, as Chrome starts it.
	Between bool
	// Events, if set, has Compute keep the events of transitions and
	// animations, for Computer.Events.
	Events bool
	// Before are the styles elements had in the last Compute, which a
	// transition starts from when the change it is in also gives the
	// element its transition list. Compute may sort it by node.
	Before []Before
	// Matches, if set, keeps the rules elements match for the next
	// Compute of the same document. It is not used with container rules
	// unless Containers identifies the sizes they see.
	Matches *MatchCache
	// Scripting is set for a document whose scripts run, whose noscript
	// elements then generate no boxes.
	Scripting bool
	// Copies are the elements of the copies SVG <use> elements show, each
	// with the element it copies, which it matches selectors as; sorted
	// by Node.
	Copies []Copy
	// Retain keeps what finds the styles made in the arena for the next
	// Compute retaining them, of the same document in the same
	// environment: with the arena not reset since, it gives an element
	// styled as before the same style ref, without cascading it again
	// where it can. The caller calls Forget when it resets the arena.
	Retain bool
	// Bars are the elements whose overflow auto shows scroll bars, as
	// it does when they overflow, BarVertical and BarHorizontal: their
	// padding makes room for them as overflow: scroll does.
	Bars map[dom.Ref]uint8
}

// The scroll bars an element in Env.Bars shows.
const (
	BarVertical uint8 = 1 << iota
	BarHorizontal
)

// Origins, in cascade order of their normal declarations.
const (
	originUA = iota
	originAuthor
)

// match is a rule that matched the element being styled.
type match struct {
	origin uint8
	pseudo uint8
	ctx    uint8  // the shadow tree context, an outer tree's rules winning
	prox   uint16 // scope proximity, fewer generations winning; unscoped is farthest
	rank   uint32 // layer rank
	spec   uint32
	rule   uint32
	order  uint32 // the rule's source order (css.Rule.Order)
}

func (m *match) less(o *match) bool {
	if m.origin != o.origin {
		return m.origin < o.origin
	}
	if m.ctx != o.ctx {
		return m.ctx < o.ctx
	}
	if m.rank != o.rank {
		return m.rank < o.rank
	}
	if m.spec != o.spec {
		return m.spec < o.spec
	}
	if m.prox != o.prox {
		return m.prox > o.prox
	}
	return m.order < o.order
}

// varEntry is a custom property in scope: its name and resolved value.
type varEntry struct {
	hash    uint32
	name    pagemem.Ref
	nameLen uint32
	toks    pagemem.Ref
	n       uint32
	invalid uint32 // the guaranteed-invalid value (a cycle, initial)
}

// pending is a custom property declared on the element being styled.
type pending struct {
	decl  css.Decl
	state uint8 // 0 unresolved, 1 resolving, 2 resolved
	_     [3]byte
	entry uint32 // its varEntry once resolved
}

// counter is a CSS counter instance in scope.
type counter struct {
	hash    uint32
	name    pagemem.Ref
	nameLen uint32
	value   int32
	parent  dom.Ref // the parent of the element that created it
}

// Passes over an element's declarations.
const (
	passCustom = iota // custom properties
	passZoom          // zoom, which every length is computed in
	passEarly         // font-size and what em and currentColor depend on
	passLine          // line-height, which lh is relative to
	passLate          // everything
)

// inPass reports whether property p is applied in pass.
func inPass(pass int, p Prop) bool {
	switch pass {
	case passZoom:
		return p == pZoom
	case passEarly:
		return early(p)
	case passLine:
		return p == pLineHeight || p == pFont
	}
	return true
}

// computer styles one document.
type computer struct {
	contents bool // an element's display is contents
	doc      *dom.Document
	mem      *pagemem.Memory
	arena    *pagemem.Arena
	scratch  *pagemem.Arena
	// tabs holds the tables finding styles in arena: scratch, or arena
	// when they are retained.
	tabs *pagemem.Arena
	// meta is the color scheme a <meta name=color-scheme> gives the root
	// element, and page the root element's.
	meta, page uint8
	under      css.Decl
	table      pagemem.Vec[pagemem.Ref]
	count      int
	progs      pagemem.Vec[pagemem.Ref] // Calc programs, each stored once
	exacts     pagemem.Vec[pagemem.Ref] // lists of exact colors, each stored once
	lastExact  exactColor               // the color the cascade's applier read last
	blobs      blobTable
	pseudos    pseudoTable

	ua, author *css.Sheet
	uaM, auM   css.Matcher
	env        Env
	rem        float32
	// rootVisible is set once the root element's overflow is known to
	// be visible.
	rootVisible bool

	matched pagemem.Vec[match]
	inline  pagemem.Vec[css.Decl]
	toks    pagemem.Vec[css.Token] // style attribute tokens
	vars    pagemem.Vec[varEntry]
	// varsHash[i] identifies the custom properties vars[:i+1].
	varsHash pagemem.Vec[uint64]
	// ownVars is where the element being styled's own custom properties
	// start in vars.
	ownVars  int
	varToks  pagemem.Vec[css.Token]
	pend     pagemem.Vec[pending]
	subst    pagemem.Vec[css.Token]
	atoks    pagemem.Vec[css.Token] // attribute values attr() tokenizes
	elem     dom.Ref                // the element being styled, whose attributes attr() reads
	keepAttr bool                   // substitute leaves attr() for content to read
	counters pagemem.Vec[counter]
	cs       counterStyles
	text     pagemem.Vec[byte]
	quotes   int  // open-quote nesting depth
	marker   bool // content writes counter(list-item) as MarkerList

	initial Style
	uaSnap  Style // the style after the user-agent declarations, for revert
	early   Style
	line    Style // the early style with the line height lh is relative to
	tmp     Style
	// The Ext records of out and uaSnap, the early pass's (whose writes are
	// dropped), and their intern table. outX is kept at initialExt between
	// elements.
	outX, uaSnapX, earlyX, tmpX Ext
	// zoomS and zoomX take an element's zoom. zoomSheets is set when the
	// author's sheets declare zoom, and zoomInline when the element's
	// style attribute does; else no element has a zoom of its own.
	zoomS                  Style
	zoomX                  Ext
	zoomSheets, zoomInline bool
	xtable                 pagemem.Vec[pagemem.Ref]
	xcount                 int
	bloom                  pagemem.Vec[uint32]
	copied                 bool // the element matched is the original of a <use> copy
	// authored holds the longhands a declaration of the page sets in the
	// late pass, rather than the user agent's or a revert to it.
	authored propSet

	mc        *MatchCache
	subject   dom.Ref // the element match is matching
	cache     pagemem.Vec[cacheEntry]
	cacheHash uint32
	serial    uint32 // counts the Computes the cache was kept for
	// cacheKey identifies what an element's style depends on besides its
	// parent's: the rules matched, and the custom properties in scope and
	// its attributes when it depends on them.
	cacheKey uint64
	cqUsed   bool // a container unit was read
	attrRead bool // attr() read an attribute
	timed    bool // the element being styled is animated
	// animated are the elements styled with animations, whose effects
	// may change with Env.Time.
	animated []dom.Ref
	// anims are the running and paused animations, from one Compute to
	// the next, and gen counts the Computes: an animation not styled in
	// the last is gone.
	anims map[animKey]animState
	gen   uint32
	// lastID is the id of the animation or transition last made.
	lastID uint64
	// trans are the elements with transitions, from one Compute to the
	// next.
	trans map[dom.Ref]*elemTrans
	// transed is set when the element last styled has transitions.
	transed bool
	// plainOf is the font size and color the element being styled has
	// without its transitions, and texts hold the computed values
	// transitions compare.
	plainOf struct {
		node  dom.Ref
		size  float32
		color uint32
	}
	texts [3][]byte
	// events are the transition events the Computes since they were
	// taken left to fire.
	events []AnimEvent
	// unshown are the elements with display: none this Compute, and
	// wasUnshown the last's, whose descendants it did not show either;
	// retained is set when the styles of the last are still in memory,
	// and sorted once Env.Before is sorted by node.
	unshown, wasUnshown []dom.Ref
	retained, sorted    bool
	// keptRoot is the root's environment the cache retained was made in,
	// until the root element is styled.
	keptRoot  *rootEnv
	animating bool // an animation's effect changes after Env.Time
	// lhUsed is set when an lh unit is read; from then on lhOn has each
	// element's line height cascaded before its other properties.
	lhUsed, lhOn bool
	hidden       bool // styling inside display: none, for Env.Hidden
	// hl is the highlight style a highlight being styled inherits.
	hl highlight
	// bounds are, given Env.Hidden, the elements with display: none
	// whose descendants Hidden styles, and what from; scopes are the
	// custom properties kept for them, by the scope they identify, from
	// one Compute of a document to the next until Env.Hidden holds twice
	// the pages hiddenFill, its size after the Compute that emptied it.
	bounds     map[dom.Ref]bound
	scopes     map[uint64]bound
	hiddenFill uint32
	path       []dom.Ref
	// last is the element Hidden styled last, at the document's version
	// and hover and active states, and its style.
	last struct {
		n             dom.Ref
		version       uint64
		hover, active dom.Ref
		ref           pagemem.Ref
	}
	root rootUnits
	regs pagemem.Vec[regProp]
	out  Style   // the result of cascade
	app  applier // its applier, with the generated-content values
}

// bound is what the descendants of an element with display: none are
// styled from: its style, and the custom properties in scope inside it.
type bound struct {
	ref   pagemem.Ref
	vars  pagemem.Ref
	nvars uint32
}

// frame is the per-element state children inherit, kept on the Go stack.
type frame struct {
	quotes tokens // the inherited quotes value; nil mem means auto
}

// Compute styles every node under the document (text nodes take their
// parent's record), using scratch for working state. It returns the number
// of distinct records.
func Compute(d *dom.Document, a, scratch *pagemem.Arena, env Env) int {
	return new(Computer).Compute(d, a, scratch, env)
}

// Computer holds the working state of Compute. Its recursive walk keeps
// that state off the Go stack, so a caller that styles several documents
// keeps one Computer instead of allocating it for each.
type Computer struct {
	c     computer
	kept  kept
	focus css.FocusCache
}

// kept is what a Compute retaining its styles leaves the next: the tables
// that find the styles it made, in the arena they are in.
type kept struct {
	doc           *dom.Document
	arena         *pagemem.Arena
	key           uint64
	table, xtable pagemem.Vec[pagemem.Ref]
	count, xcount int
	cache         pagemem.Vec[cacheEntry]
	progs, exacts pagemem.Vec[pagemem.Ref]
	blobs         blobTable
	pseudos       pseudoTable
	serial        uint32
	cs            counterStyles
	root          rootEnv
}

// rootEnv is what the root element's style gives the others: the root
// units and the viewport its scroll bars leave.
type rootEnv struct {
	rem    float32
	units  rootUnits
	vw, vh float32
}

// Forget drops the styles the last Compute retained, as the caller resets
// their arena.
func (k *Computer) Forget() { k.kept = kept{} }

// Forward moves k's animations, transitions and the events they have yet
// to fire to where the document's collection moved their elements, fwd
// giving where each went, 0 for one it left behind: no script can reach
// that one, so they go with it.
func (k *Computer) Forward(fwd func(dom.Ref) dom.Ref) {
	c := &k.c
	anims := make(map[animKey]animState, len(c.anims))
	for key, st := range c.anims {
		if key.elem = fwd(key.elem); key.elem != 0 {
			anims[key] = st
		}
	}
	c.anims = anims
	trans := make(map[dom.Ref]*elemTrans, len(c.trans))
	for n, et := range c.trans {
		if n = fwd(n); n != 0 {
			trans[n] = et
		}
	}
	c.trans = trans
	events := c.events[:0]
	for _, e := range c.events {
		if e.Node = fwd(e.Node); e.Node != 0 {
			events = append(events, e)
		}
	}
	c.events = events
	c.animated, c.unshown = forwardRefs(c.animated, fwd), forwardRefs(c.unshown, fwd)
}

func forwardRefs(rs []dom.Ref, fwd func(dom.Ref) dom.Ref) []dom.Ref {
	out := rs[:0]
	for _, r := range rs {
		if r = fwd(r); r != 0 {
			out = append(out, r)
		}
	}
	return out
}

// ContainerUnits reports whether the last Compute read a container unit.
func (k *Computer) ContainerUnits() bool { return k.c.cqUsed }

// Animating reports whether the last Compute applied an animation whose
// effect changes after Env.Time, which styling again later would show.
func (k *Computer) Animating() bool { return k.c.animating }

// Animated reports whether the last Compute styled element n with an
// animation, whose effect may change with Env.Time.
func (k *Computer) Animated(n dom.Ref) bool { return slices.Contains(k.c.animated, n) }

// Events are the transition events of the elements the Computes since
// the last call styled, in the order they are to fire. The slice is k's
// until the next Compute.
func (k *Computer) Events() []AnimEvent {
	e := k.c.events
	k.c.events = k.c.events[:0]
	return e
}

// Before is the style an element had in the last Compute, in its arena.
type Before struct {
	Node  dom.Ref
	Style pagemem.Ref
}

// HasEvents reports whether there are transition events to take.
func (k *Computer) HasEvents() bool { return len(k.c.events) > 0 }

// Compute is the function Compute, with k's state.
func (k *Computer) Compute(d *dom.Document, a, scratch *pagemem.Arena, env Env) int {
	ua, err := UA()
	if d.Mode == dom.Quirks {
		ua, err = QuirksUA()
	}
	if err != nil {
		panic(err)
	}
	if env.Author != nil && env.Author.Rules.Len() == 0 {
		env.Author = nil
	}
	c := &k.c
	tabs := scratch
	if env.Retain {
		tabs = a
	}
	animated, anims, trans, events, gen, lastID := c.animated[:0], c.anims, c.trans, c.events, c.gen+1, c.lastID
	unshown, wasUnshown := c.wasUnshown[:0], c.unshown
	if c.doc != d {
		anims, trans, events = nil, nil, nil
	}
	bounds, scopes, path, fill := c.bounds, c.scopes, c.path, c.hiddenFill
	clear(bounds)
	if env.Hidden == nil || env.Hidden != c.env.Hidden || c.doc != d || env.Hidden.Pages() > 2*fill {
		clear(scopes)
		fill = 0
		if env.Hidden != nil {
			env.Hidden.Reset()
		}
	}
	*c = computer{doc: d, mem: a.Memory(), arena: a, scratch: scratch, tabs: tabs, ua: ua, author: env.Author, env: env, rem: 16,
		animated: animated, anims: anims, trans: trans, events: events, gen: gen, lastID: lastID, unshown: unshown, wasUnshown: wasUnshown,
		bounds: bounds, scopes: scopes, hiddenFill: fill, path: path}
	c.meta = metaScheme(d)
	if c.env.Width <= 0 {
		c.env.Width = 800
	}
	if c.env.Height <= 0 {
		c.env.Height = 600
	}
	key := c.envKey()
	kp := &k.kept
	retained := env.Retain && kp.arena == a && kp.doc == d && kp.key == key
	c.retained = retained
	if retained {
		c.table, c.count, c.xtable, c.xcount = kp.table, kp.count, kp.xtable, kp.xcount
		c.cache, c.progs, c.exacts, c.cs, c.blobs, c.pseudos = kp.cache, kp.progs, kp.exacts, kp.cs, kp.blobs, kp.pseudos
		c.serial = kp.serial
		c.keptRoot = &kp.root
	} else {
		size := cacheSize
		for env.Retain && size < 4*d.Nodes {
			size *= 2
		}
		c.tables(size)
	}
	defer func() {
		if env.Retain {
			k.keep(key)
		}
	}()
	c.serial++
	c.uaM = css.Matcher{Doc: d, Mem: ua.Mem, Sel: ua.Sels.Slice(), Focus: k.focus.Matched(d)}
	if c.author != nil && c.author.Properties.Len() > 0 {
		c.register(c.author)
	}
	c.zoomSheets = declaresZoom(c.author)
	if c.author != nil {
		c.author.Finish()
		c.auM = css.Matcher{Doc: d, Mem: c.author.Mem, Sel: c.author.Sels.Slice(), Focus: c.uaM.Focus, Shadow: true}
	}
	if m := env.Matches; m != nil && (c.author == nil || c.author.Containers.Len() <= 1 || env.Containers != 0) {
		sheets := []*css.Sheet{ua}
		if c.author != nil {
			sheets = append(sheets, c.author)
		}
		m.begin(d, c.env.Width, c.env.Height, env.Containers, c.uaM.Focus, sheets)
		c.mc = m
		c.uaM.HasAnchor, c.uaM.State = c.hasAnchor, c.stateRead
		c.auM.HasAnchor, c.auM.State = c.hasAnchor, c.stateRead
	} else if m != nil {
		m.skipped = true
	}
	d.Hold(true)
	defer d.Hold(false)
	c.working()
	if !retained {
		c.cs.init(a, tabs, ua, c.author)
	}
	root := Root()
	rx := initialExt
	rx.Counters = c.cs.tab
	root.Ext = c.internExt(&rx)
	c.initial = inherit(&root)
	c.initial.Display = DisplayInline
	c.outX = initialExt
	r := c.intern(&root)
	d.SetAux(d.Root, r)
	fired := len(c.events)
	c.walk(d.Root, r, frame{})
	if c.env.Hidden != nil && c.hiddenFill == 0 {
		c.hiddenFill = max(c.env.Hidden.Pages(), 1)
	}
	if c.contents {
		c.unwrap()
	}
	// An animation the restyle no longer gave its element is gone, and
	// starts over should it come back.
	c.unanimated()
	// An element with transitions not styled now is gone or not shown,
	// and starts with none should it be again.
	for n, et := range c.trans {
		if et.gen != c.gen {
			delete(c.trans, n)
		}
	}
	// Chrome fires the transitioncancel events of a style change before
	// its others.
	slices.SortStableFunc(c.events[fired:], func(x, y AnimEvent) int {
		switch xc, yc := x.Type == "transitioncancel", y.Type == "transitioncancel"; {
		case xc && !yc:
			return -1
		case yc && !xc:
			return 1
		}
		return 0
	})
	return c.count
}

// tables makes the tables that find the styles made, empty, in c.tabs,
// the style cache's with size entries.
func (c *computer) tables(size int) {
	tabs := c.tabs
	c.table, c.progs, c.exacts = pagemem.MakeVec[pagemem.Ref](tabs, 64), pagemem.NewVec[pagemem.Ref](tabs, 0), pagemem.NewVec[pagemem.Ref](tabs, 0)
	c.xtable, c.count, c.xcount = pagemem.Vec[pagemem.Ref]{}, 0, 0
	c.cache = pagemem.MakeVec[cacheEntry](tabs, size)
	c.blobs = newBlobTable(tabs)
	c.pseudos = pseudoTable{}
	if c.env.Retain {
		c.pseudos = newPseudoTable(tabs)
	}
}

// keep keeps the tables that find the styles made, in environment key,
// for the next Compute.
func (k *Computer) keep(key uint64) {
	c := &k.c
	k.kept = kept{doc: c.doc, arena: c.arena, key: key, table: c.table, count: c.count, xtable: c.xtable, xcount: c.xcount,
		cache: c.cache, progs: c.progs, exacts: c.exacts, blobs: c.blobs, pseudos: c.pseudos, serial: c.serial, cs: c.cs, root: c.rootEnv()}
}

// working makes c's working state, empty, in c.scratch.
func (c *computer) working() {
	scratch := c.scratch
	c.bloom = pagemem.Vec[uint32]{}
	if c.ua.AncRules > 0 || c.author != nil && c.author.AncRules > 0 {
		c.bloom = pagemem.MakeVec[uint32](scratch, bloomSize)
	}
	c.matched = pagemem.NewVec[match](scratch, 64)
	c.inline = pagemem.NewVec[css.Decl](scratch, 16)
	c.toks = pagemem.NewVec[css.Token](scratch, 64)
	c.atoks = pagemem.NewVec[css.Token](scratch, 16)
	c.vars = pagemem.NewVec[varEntry](scratch, 16)
	c.varsHash = pagemem.NewVec[uint64](scratch, 16)
	c.varToks = pagemem.NewVec[css.Token](scratch, 64)
	c.pend = pagemem.NewVec[pending](scratch, 16)
	c.subst = pagemem.NewVec[css.Token](scratch, 64)
	c.counters = pagemem.NewVec[counter](scratch, 16)
	c.text = pagemem.NewVec[byte](scratch, 64)
}

// Hidden styles element n of d, inside one with display: none whose
// descendants the last Compute of d, given Env.Hidden, left unstyled, or
// a shadow host's child no slot takes, as it styles those it draws, in its
// arena, using scratch for working state. A child no slot takes inherits
// from nothing, as the root does, as in Blink. It returns n's style, 0 if
// n is inside no such element.
func (k *Computer) Hidden(d *dom.Document, n dom.Ref, scratch *pagemem.Arena) pagemem.Ref {
	c := &k.c
	if d != c.doc || len(c.bounds) == 0 && d.Shadows() == 0 {
		return 0
	}
	if c.last.n == n && c.last.version == d.Version() && c.last.hover == d.Hover && c.last.active == d.Active {
		return c.last.ref
	}
	path := c.path[:0]
	var b bound
	for e := n; ; {
		if d.Kind(e) != dom.KindElement || css.IsPseudo(d, e) || d.Aux(e) != 0 {
			return 0
		}
		path = append(path, e)
		parent := d.Parent(e)
		if parent == 0 {
			// The flat tree leaves a host's child no slot takes out.
			if _, _, _, slot, moved := d.Moved(e); moved && slot == 0 {
				b = bound{ref: d.Aux(d.Root)}
				break
			}
			return 0
		}
		e = parent
		var ok bool
		if b, ok = c.bounds[e]; ok {
			break
		}
	}
	c.path = path
	d.Hold(true)
	defer d.Hold(false)
	c.scratch, c.mc = scratch, nil
	if !c.env.Retain {
		c.tabs = scratch
		c.tables(cacheSize)
		c.cs.init(c.arena, scratch, c.ua, c.author)
	}
	if c.author != nil && c.author.Properties.Len() > 0 {
		c.register(c.author)
	}
	c.working()
	for _, v := range unsafe.Slice((*varEntry)(c.mem.Ptr(b.vars)), b.nvars) {
		c.pushVar(v)
	}
	for a := d.Parent(path[len(path)-1]); a != 0 && d.Kind(a) == dom.KindElement; a = d.Parent(a) {
		c.ancestor(a, 1)
	}
	c.hidden = true
	ref := b.ref
	for i := len(path) - 1; i >= 0; i-- {
		var f frame
		ref, _, _, _ = c.element(path[i], ref, &f)
		if i > 0 {
			d.SetAux(path[i], ref)
			c.ancestor(path[i], 1)
		}
	}
	for _, e := range path[1:] {
		d.SetAux(e, 0)
	}
	c.hidden = false
	if c.env.Retain {
		k.keep(k.kept.key)
	}
	c.last.n, c.last.version, c.last.hover, c.last.active, c.last.ref = n, d.Version(), d.Hover, d.Active, ref
	return ref
}

// Custom is the computed value of custom property name on element n of
// d, as getComputedStyle serializes it, "" if it has none. It finds it as
// the last Compute of d would have, matching the elements from the root
// down to n again, using scratch for working state.
func (k *Computer) Custom(d *dom.Document, n dom.Ref, name string, scratch *pagemem.Arena) string {
	if !k.inScope(d, n, scratch) {
		return ""
	}
	return k.c.customValue(name)
}

// CustomNames is the names of the custom properties element n of d has
// a value for, as Custom finds them.
func (k *Computer) CustomNames(d *dom.Document, n dom.Ref, scratch *pagemem.Arena) []string {
	if !k.inScope(d, n, scratch) {
		return nil
	}
	c := &k.c
	seen := map[string]bool{}
	var out []string
	add := func(b []byte) {
		if seen[string(b)] {
			return
		}
		seen[string(b)] = true
		if _, ok := c.lookupVar(b, css.HashExact(b)); ok {
			out = append(out, string(b))
		}
	}
	for i := 0; i < c.pend.Len(); i++ {
		add(append([]byte(nil), c.declName(&c.pend.At(i).decl)...))
	}
	for _, v := range c.vars.Slice() {
		add(append([]byte(nil), c.mem.Slice(v.name, v.nameLen)...))
	}
	return out
}

// inScope matches the elements from the root down to n again, as the
// last Compute of d did, leaving n's custom properties in scope, and
// reports whether it could.
func (k *Computer) inScope(d *dom.Document, n dom.Ref, scratch *pagemem.Arena) bool {
	c := &k.c
	if d != c.doc {
		return false
	}
	path := c.path[:0]
	for e := n; e != 0 && d.Kind(e) == dom.KindElement; e = d.Parent(e) {
		if css.IsPseudo(d, e) {
			return false
		}
		path = append(path, e)
	}
	c.path = path
	d.Hold(true)
	defer d.Hold(false)
	c.scratch, c.mc = scratch, nil
	if !c.env.Retain {
		c.tabs = scratch
		c.tables(cacheSize)
		c.cs.init(c.arena, scratch, c.ua, c.author)
	}
	if c.author != nil && c.author.Properties.Len() > 0 {
		c.register(c.author)
	}
	c.working()
	for i := len(path) - 1; i >= 0; i-- {
		e := path[i]
		c.match(e)
		c.inlineDecls(e)
		c.subst.Truncate(0)
		c.elem = e
		c.ownVars = c.vars.Len()
		c.customProps(e, css.PseudoElementNone)
		c.ancestor(e, 1)
	}
	return true
}

// customValue is custom property name's value in scope, serialized, ""
// if it has none.
func (c *computer) customValue(name string) string {
	b := []byte(name)
	v, ok := c.lookupVar(b, css.HashExact(b))
	if !ok {
		return ""
	}
	return string(css.AppendTokens(nil, c.mem, css.TokensAt(c.mem, v.toks, v.n)))
}

// bound keeps what the descendants of element n, which has display: none
// and style ref, are styled from, for Hidden.
func (c *computer) bound(n dom.Ref, ref pagemem.Ref) {
	d := c.doc
	k := d.FirstChild(n)
	for k != 0 && d.Kind(k) != dom.KindElement {
		k = d.Next(k)
	}
	if k == 0 {
		return
	}
	if c.bounds == nil {
		c.bounds, c.scopes = map[dom.Ref]bound{}, map[uint64]bound{}
	}
	sc := c.scope()
	b, ok := c.scopes[sc]
	if !ok {
		b.vars, b.nvars = c.keepVars(0, c.env.Hidden)
		c.scopes[sc] = b
	}
	b.ref = ref
	c.bounds[n] = b
}

// unwrap takes the elements of display: contents out of the tree, their
// children in their place.
func (c *computer) unwrap() {
	d := c.doc
	for n := d.FirstChild(d.Root); n != 0; {
		if d.Kind(n) == dom.KindElement && d.Aux(n) != 0 && c.style(d.Aux(n)).Display == DisplayContents {
			first, after := d.FirstChild(n), nextOutside(d, n)
			d.Unwrap(n)
			if n = first; n == 0 {
				n = after
			}
			continue
		}
		if k := d.FirstChild(n); k != 0 {
			n = k
			continue
		}
		n = nextOutside(d, n)
	}
}

// nextOutside is the node after n's subtree in document order, or 0.
func nextOutside(d *dom.Document, n dom.Ref) dom.Ref {
	for ; n != 0 && n != d.Root; n = d.Parent(n) {
		if k := d.Next(n); k != 0 {
			return k
		}
	}
	return 0
}

// sharing is what an element leaves for its next sibling to reuse.
type sharing struct {
	elem     dom.Ref
	ref      pagemem.Ref
	ok, anim bool
}

// generatedPart wraps the content of generated box g in the anonymous
// table boxes its display needs and reports whether g is a table part, so
// that its parent's children need them too.
func (c *computer) generatedPart(g dom.Ref) bool {
	ref := c.doc.Aux(g)
	disp := c.style(ref).Display
	if tableParent(disp) {
		c.anonymous(g, ref)
	}
	return disp.TablePart()
}

// walk computes the styles of parent's descendants. It reports whether a
// child is a table part, which may need anonymous table boxes around it.
func (c *computer) walk(parent dom.Ref, pref pagemem.Ref, pf frame) (parts bool) {
	d := c.doc
	counterMark := c.counters.Len()
	var prev sharing
	for n := d.FirstChild(parent); n != 0; n = d.Next(n) {
		switch d.Kind(n) {
		case dom.KindText:
			d.SetAux(n, pref)
			continue
		case dom.KindElement:
			if css.IsPseudo(d, n) {
				continue
			}
		default:
			continue
		}
		f := pf
		varMark := c.vars.Len()
		var ref pagemem.Ref
		var before dom.Ref
		var later uint8
		barred := c.env.Bars[n] != 0
		// An animated element has its own animations' clocks, so does not
		// take its sibling's style.
		if prev.ok && !barred && !prev.anim && !inTopLayer(d, n) && !c.hasEffects(n) && sameElement(d, prev.elem, n) {
			ref = prev.ref
		} else {
			ref, before, later, prev.ok = c.element(n, pref, &f)
			prev.ok, prev.ref, prev.anim = prev.ok && !barred, ref, c.timed || c.transed
		}
		prev.elem = n
		d.SetAux(n, ref)
		if v := d.ValueText(n); v != 0 {
			d.SetAux(v, ref)
		}
		if disp := c.style(ref).Display; disp != DisplayNone {
			parts = parts || disp.TablePart()
			var backdrop dom.Ref
			if inTopLayer(d, n) {
				backdrop = c.backdrop(n, c.style(ref), &f)
			}
			c.ancestor(n, 1)
			fix := c.walk(n, ref, f) || tableParent(disp)
			c.ancestor(n, -1)
			if later != 0 {
				c.match(n)
			}
			if later&laterAfter != 0 {
				if after := c.pseudo(n, c.style(ref), ref, css.PseudoAfter, &f); after != 0 {
					d.Append(n, after)
					fix = c.generatedPart(after) || fix
				}
			}
			if before != 0 {
				d.InsertBefore(n, before, d.FirstChild(n))
				fix = c.generatedPart(before) || fix
			}
			if backdrop != 0 {
				d.InsertBefore(n, backdrop, d.FirstChild(n))
			}
			if later&laterFirstLetter != 0 {
				c.firstLetter(n, &f)
			}
			if fix {
				c.anonymous(n, ref)
			}
		} else {
			if c.env.Retain {
				c.unshown = append(c.unshown, n)
			}
			if c.env.Hidden != nil {
				c.bound(n, ref)
			}
		}
		c.truncVars(varMark)
	}
	c.counters.Truncate(counterMark)
	return parts
}

func (c *computer) style(r pagemem.Ref) *Style { return Get(c.mem, r) }

// boxOnly reports whether element n, replaced or a form control, has no
// children to show in place of its box: display: contents hides it.
func boxOnly(d *dom.Document, n dom.Ref) bool {
	if d.NS(n) != dom.NSHTML {
		return d.NS(n) == dom.NSSVG && d.Tag(n) == dom.TagSvg && d.NS(d.Parent(n)) != dom.NSSVG
	}
	switch d.Tag(n) {
	case dom.TagBr, dom.TagWbr, dom.TagMeter, dom.TagProgress, dom.TagCanvas, dom.TagEmbed, dom.TagObject,
		dom.TagAudio, dom.TagIframe, dom.TagImg, dom.TagVideo, dom.TagFrame, dom.TagFrameset, dom.TagInput,
		dom.TagTextarea, dom.TagSelect:
		return true
	}
	return false
}

// sameElement reports whether b has a's name and attributes, so that with
// the same parent and no positional selectors it gets a's style.
func sameElement(d *dom.Document, a, b dom.Ref) bool {
	if d.NS(a) != d.NS(b) || d.Tag(a) != d.Tag(b) || d.Tag(a) == dom.TagUnknown && string(d.Name(a)) != string(d.Name(b)) {
		return false
	}
	aa, ba := d.Attrs(a), d.Attrs(b)
	if len(aa) != len(ba) {
		return false
	}
	for i := range aa {
		if aa[i].NS != ba[i].NS || string(d.AttrName(&aa[i])) != string(d.AttrName(&ba[i])) ||
			string(d.AttrValue(&aa[i])) != string(d.AttrValue(&ba[i])) {
			return false
		}
	}
	return true
}

// Pseudo-elements made after an element's children are styled.
const (
	laterAfter = 1 << iota
	laterFirstLetter
)

// element computes element n's style and its ::before node (created, not
// yet inserted), and reports in later whether rules for ::after or
// ::first-letter matched: those are made after the children, ::after in
// document order and ::first-letter around text in them. shareable reports
// whether a sibling with the same name and attributes may reuse the style
// without matching.
func (c *computer) element(n dom.Ref, pref pagemem.Ref, f *frame) (ref pagemem.Ref, before dom.Ref, later uint8, shareable bool) {
	d := c.doc
	ps := c.style(pref)
	c.match(n)
	slot, cacheable := c.cacheSlot(n, pref)
	// The key does not hold the scroll bars it shows. An element with
	// transitions takes its style from it only as long as what it
	// depends on is as it was, none running, and one with transitions
	// to start keeping is styled.
	cacheable = cacheable && c.env.Bars[n] == 0 && !inTopLayer(d, n) && !c.hasEffects(n)
	et := c.trans[n]
	if et != nil && (et.running() || et.key != c.cacheKey || et.pref != pref) {
		cacheable = false
	}
	if cacheable {
		if e := c.cacheFind(slot, pref); e != nil && (!e.trans || et != nil) {
			if et != nil {
				et.gen = c.gen
			}
			c.transed = e.trans
			vs := unsafe.Slice((*varEntry)(c.mem.Ptr(e.vars)), e.nvars)
			for i := range vs {
				c.pushVar(vs[i])
			}
			// Compute unwraps the elements of display: contents it saw.
			c.contents = c.contents || c.style(e.style).Display == DisplayContents
			return e.style, 0, 0, e.nvars == 0 && !c.uaM.Positional && !c.auM.Positional
		}
	}
	c.timed = false
	varMark := c.vars.Len()
	c.inlineDecls(n)
	c.subst.Truncate(0)
	cq := c.cqUsed
	c.cqUsed, c.attrRead = false, false
	c.cascade(n, ps, css.PseudoElementNone, f)
	c.transed = false
	if c.out.Display == DisplayNone {
		c.untransition(n)
	} else if et := c.trans[n]; et != nil {
		et.key, et.pref, c.transed = c.cacheKey, pref, true
	}
	// Container units resolve against containers the cache key doesn't
	// tell apart, attr() against attributes it doesn't hold.
	cacheable = cacheable && !c.cqUsed && !c.attrRead
	c.cqUsed = c.cqUsed || cq
	s, a := &c.out, &c.app
	switch {
	case d.NS(n) != dom.NSMathML:
		// The math display types of other elements are flow ones.
		if s.Math&MathBox != 0 {
			s.Math &^= MathBox
			if s.Display == DisplayInlineBlock {
				s.Display = DisplayInline
			}
		}
	case s.Display == DisplayContents:
		s.Display = DisplayNone
	}
	if c.env.Scripting && d.IsHTML(n, dom.TagNoscript) {
		s.Display = DisplayNone
	}
	if s.Display == DisplayContents {
		switch {
		case d.Parent(n) == d.Root:
			s.Display = DisplayBlock
		case boxOnly(d, n):
			s.Display = DisplayNone
		}
	}
	if d.Parent(n) == d.Root {
		// Unconditional scroll bars on the root narrow the viewport the
		// viewport lengths, its own among them, are relative to.
		if w, h, bw := c.env.Width, c.env.Height, s.BarWidth(); bw > 0 && (s.OverflowY() == OverflowScroll || s.OverflowX() == OverflowScroll) {
			if s.OverflowY() == OverflowScroll {
				c.env.Width = max(w-bw, 0)
			}
			if s.OverflowX() == OverflowScroll {
				c.env.Height = max(h-bw, 0)
			}
			c.truncVars(varMark)
			c.subst.Truncate(0)
			c.cascade(n, ps, css.PseudoElementNone, f)
		}
		c.rem = s.Size / s.ZoomFactor()
		c.root = c.app.rootUnits(s).zoomed(1 / s.ZoomFactor())
		if c.keptRoot != nil && *c.keptRoot != c.rootEnv() {
			// The styles cached may have read what changed.
			c.cache = pagemem.MakeVec[cacheEntry](c.tabs, c.cache.Len())
		}
		c.keptRoot = nil
	}
	if ps.Ext != 0 && ps.X(c.mem).BgFlags&BgClipText != 0 {
		s.TextFill = pref
	}
	ref = c.intern(s)
	plain := a.content.mem == nil && a.quotes.mem == nil && a.counterReset.mem == nil &&
		a.counterIncrement.mem == nil && a.counterSet.mem == nil
	// A sibling sharing the style would not match as n did, or not declare
	// the custom properties.
	shareable = plain && !c.uaM.Positional && !c.auM.Positional && c.vars.Len() == varMark
	if s.Display == DisplayNone || c.hidden {
		if cacheable && !c.timed && plain && !c.hidden {
			c.cacheStore(slot, pref, ref, varMark)
		}
		return ref, 0, 0, shareable
	}
	if a.quotes.mem != nil {
		f.quotes = a.quotes
	}
	c.counterOps(n, a)
	es := c.style(ref)
	host := placeholderHost(c.doc, n)
	rng := c.doc.IsHTML(n, dom.TagInput) && inputType(c.doc, n) == "range"
	inner := uint8(0)
	if c.doc.IsHTML(n, dom.TagInput) {
		switch inputType(c.doc, n) {
		case "number":
			inner = css.PseudoSpinButton
		case "search":
			inner = css.PseudoCancel
		}
	}
	for i := range c.matched.Slice() {
		m := c.matched.At(i)
		if m.pseudo == 0 || !c.styles(m) || m.pseudo == css.PseudoPlaceholder && !host || slider(m.pseudo) && !rng ||
			(m.pseudo == css.PseudoSpinButton || m.pseudo == css.PseudoCancel) && m.pseudo != inner {
			continue
		}
		plain, shareable = false, false
		if m.pseudo == css.PseudoAfter {
			later |= laterAfter
		}
	}
	if cacheable && !c.timed && plain {
		c.cacheStore(slot, pref, ref, varMark)
	}
	if plain {
		return ref, 0, 0, shareable
	}
	before = c.pseudo(n, es, ref, css.PseudoBefore, f)
	if blockContainer(es) {
		firstLine := false
		for i := range c.matched.Slice() {
			switch c.matched.At(i).pseudo {
			case css.PseudoFirstLetter:
				later |= laterFirstLetter
			case css.PseudoFirstLine:
				firstLine = true
			}
		}
		if firstLine {
			ref = c.withFirstLine(n, ref, f)
		}
	}
	if es.Display == DisplayListItem {
		for i := range c.matched.Slice() {
			if c.matched.At(i).pseudo == css.PseudoMarker {
				ref = c.withMarker(n, ref, f)
				break
			}
		}
	}
	if host {
		for i := range c.matched.Slice() {
			if c.matched.At(i).pseudo == css.PseudoPlaceholder {
				ref = c.withPlaceholder(n, ref, f)
				break
			}
		}
	}
	if rng {
		for i := range c.matched.Slice() {
			if slider(c.matched.At(i).pseudo) {
				ref = c.withSlider(n, ref, f)
				break
			}
		}
	}
	if inner != 0 {
		for i := range c.matched.Slice() {
			if c.matched.At(i).pseudo == inner {
				ref = c.withInner(n, ref, inner, f)
				break
			}
		}
	}
	return ref, before, later, false
}

// withInner is input n's style ref with Ext.Inner set to the style of its
// pseudo-element pseudo, its spin or cancel button.
func (c *computer) withInner(n dom.Ref, ref pagemem.Ref, pseudo uint8, f *frame) pagemem.Ref {
	c.cascade(n, c.style(ref), pseudo, f)
	in := c.intern(&c.out)
	s := *c.style(ref)
	x := *s.X(c.mem)
	x.Inner = in
	s.Ext = c.internExt(&x)
	return c.intern(&s)
}

func slider(pseudo uint8) bool {
	return pseudo == css.PseudoSliderTrack || pseudo == css.PseudoSliderThumb
}

// withSlider is range input n's style ref with Ext.Track and Ext.Thumb
// set to the styles of its track and thumb, the thumb inheriting from the
// track.
func (c *computer) withSlider(n dom.Ref, ref pagemem.Ref, f *frame) pagemem.Ref {
	c.cascade(n, c.style(ref), css.PseudoSliderTrack, f)
	track := c.intern(&c.out)
	c.cascade(n, c.style(track), css.PseudoSliderThumb, f)
	thumb := c.intern(&c.out)
	s := *c.style(ref)
	x := *s.X(c.mem)
	x.Track, x.Thumb = track, thumb
	s.Ext = c.internExt(&x)
	return c.intern(&s)
}

// placeholderHost reports whether n shows a placeholder its ::placeholder
// styles: a textarea or a text field with a placeholder attribute.
func placeholderHost(d *dom.Document, n dom.Ref) bool {
	if d.NS(n) != dom.NSHTML {
		return false
	}
	switch d.Tag(n) {
	case dom.TagTextarea:
	case dom.TagInput:
		switch inputType(d, n) {
		case "text", "search", "url", "tel", "email", "password", "number":
		default:
			return false
		}
	default:
		return false
	}
	_, ok := d.Attr(n, "placeholder")
	return ok
}

// withPlaceholder is text field n's style ref with Ext.Placeholder set to
// the style of its ::placeholder.
func (c *computer) withPlaceholder(n dom.Ref, ref pagemem.Ref, f *frame) pagemem.Ref {
	c.cascade(n, c.style(ref), css.PseudoPlaceholder, f)
	ph := c.intern(&c.out)
	s := *c.style(ref)
	x := *s.X(c.mem)
	x.Placeholder = ph
	s.Ext = c.internExt(&x)
	return c.intern(&s)
}

// inert sets the Inert flag of element n's style as Blink adjusts it: on
// with the inert attribute, on the root while a modal dialog is open and
// off on the dialog, on with interactivity: inert, and else inherited.
func (c *computer) inert(n dom.Ref, a *applier) {
	d := c.doc
	f := c.outX.Paint.Flags
	on := f&(Inert|InteractivityInert) != 0
	if _, ok := d.Attr(n, "inert"); ok && d.NS(n) == dom.NSHTML {
		on = true
	} else if m := d.Modal(); m == n {
		on = false
	} else if m != 0 && d.Parent(n) == d.Root {
		on = true
	}
	if on != (f&Inert != 0) {
		a.ext().Paint.Flags ^= Inert
	}
}

// inTopLayer reports whether element n is in the top layer.
func inTopLayer(d *dom.Document, n dom.Ref) bool {
	_, ok := d.Layer(n)
	return ok
}

// backdrop is the node of top layer element n's ::backdrop, its style
// inherited from es, or 0 if it has no box.
func (c *computer) backdrop(n dom.Ref, es *Style, f *frame) dom.Ref {
	c.cascade(n, es, css.PseudoBackdrop, f)
	if c.out.Display == DisplayNone {
		return 0
	}
	c.text.Truncate(0)
	return c.pseudoNode(n, css.PseudoBackdrop, backdropName, c.intern(&c.out))
}

// withMarker is list item n's style ref with Ext.Marker set to the style
// of its ::marker, and the marker's content.
func (c *computer) withMarker(n dom.Ref, ref pagemem.Ref, f *frame) pagemem.Ref {
	c.cascade(n, c.style(ref), css.PseudoMarker, f)
	out, a := &c.out, &c.app
	out.Display, out.Position, out.Float = DisplayInline, PosStatic, FloatNone
	kind := uint8(MarkerNormal)
	c.text.Truncate(0)
	if a.content.mem != nil {
		r := reader{mem: a.content.mem, t: a.content.t}
		switch {
		case r.keyword("normal"):
		case r.keyword("none"):
			kind = MarkerNone
		default:
			kind = MarkerContent
			c.marker = true
			c.content(n, a.content, f)
			c.marker = false
		}
	}
	mref := c.intern(out)
	s := *c.style(ref)
	x := *s.X(c.mem)
	x.Marker, x.MarkerKind = mref, kind
	if t := c.text.Slice(); len(t) > 0 {
		t = t[:min(len(t), 1<<16-1)]
		x.MarkerText, x.MarkerLen = c.arena.Bytes(t), uint16(len(t))
	}
	s.Ext = c.internExt(&x)
	return c.intern(&s)
}

// pseudoProp reports whether property p applies to pseudo-element pseudo:
// to a ::marker, a ::first-line, a ::first-letter and a highlight only
// those Blink lets (css_properties.json5's valid_for_marker,
// valid_for_first_line, valid_for_first_letter and valid_for_highlight).
func pseudoProp(pseudo uint8, p Prop) bool {
	switch pseudo {
	case css.PseudoMarker:
		return markerProp(p)
	case css.PseudoFirstLine:
		switch p {
		case pColor, pFont, pFontFamily, pFontKerning, pFontPalette, pFontSize, pFontStretch, pFontStyle, pFontVariant,
			pFontVariantLigatures, pFontVariantCaps, pFontVariantEastAsian, pFontVariantNumeric, pFontVariantAlternates,
			pFontWeight, pFontFeatureSettings, pFontVariationSettings, pFontVariantEmoji, pFontVariantPosition,
			pBackground, pBackgroundAttachment, pBackgroundClip, pBackgroundColor, pBackgroundImage, pBackgroundOrigin,
			pBackgroundPosition, pBackgroundPositionX, pBackgroundPositionY, pBackgroundRepeat, pBackgroundSize,
			pBoxShadow, pLetterSpacing, pLineHeight, pOpacity, pTextDecoration, pTextDecorationColor,
			pTextDecorationLine, pTextDecorationStyle, pTextDecorationThickness, pTextShadow, pTextTransform,
			pTextUnderlineOffset, pVerticalAlign, pVisibility, pWordSpacing:
			return true
		}
		return false
	case css.PseudoFirstLetter:
		switch p {
		case pColor, pFontFamily, pFontKerning, pFontPalette, pFontSize, pFontStretch, pFontStyle, pFontVariantLigatures,
			pFontVariantCaps, pFontVariantEastAsian, pFontVariantNumeric, pFontVariantAlternates, pFontWeight,
			pFontFeatureSettings, pFontVariationSettings, pFontVariantEmoji, pFontVariantPosition, pBackgroundAttachment,
			pBackgroundClip, pBackgroundColor, pBackgroundImage, pBackgroundOrigin, pBackgroundPositionX,
			pBackgroundPositionY, pBackgroundRepeat, pBackgroundSize, pBorderBottomColor, pBorderBottomLeftRadius,
			pBorderBottomRightRadius, pBorderBottomStyle, pBorderBottomWidth, pBorderImageOutset, pBorderImageRepeat,
			pBorderImageSlice, pBorderImageSource, pBorderImageWidth, pBorderLeftColor, pBorderLeftStyle,
			pBorderLeftWidth, pBorderRightColor, pBorderRightStyle, pBorderRightWidth, pBorderTopColor,
			pBorderTopLeftRadius, pBorderTopRightRadius, pBorderTopStyle, pBorderTopWidth, pBoxShadow, pFloat,
			pLetterSpacing, pLineHeight, pMarginBottom, pMarginLeft, pMarginRight, pMarginTop, pOpacity, pPaddingBottom,
			pPaddingLeft, pPaddingRight, pPaddingTop, pTextDecorationColor, pTextDecorationLine, pTextDecorationStyle,
			pTextDecorationThickness, pTextShadow, pTextTransform, pTextUnderlineOffset, pVerticalAlign, pVisibility,
			pWordSpacing, pFont, pFontVariant, pBackground, pBackgroundPosition, pTextDecoration, pMargin, pPadding,
			pBorder, pBorderTop, pBorderRight, pBorderBottom, pBorderLeft, pBorderColor, pBorderStyle, pBorderWidth,
			pBorderRadius, pBorderImage, pMarginBlock, pMarginInline, pBorderBlock, pBorderInline:
			return true
		}
		return false
	case css.PseudoSelection, css.PseudoTargetText, css.PseudoSpellingError, css.PseudoGrammarError:
		switch p {
		case pColor, pBackground, pBackgroundColor, pFill, pStroke, pStrokeWidth, pTextDecoration, pTextDecorationColor,
			pTextDecorationLine, pTextDecorationStyle, pTextDecorationThickness, pTextShadow, pTextUnderlineOffset:
			return true
		}
		return false
	}
	return true
}

// markerProp reports whether property p applies to ::marker.
func markerProp(p Prop) bool {
	switch p {
	case pColor, pFont, pFontSize, pFontWeight, pFontStyle, pFontFamily, pFontVariant, pFontVariantCaps, pFontStretch, pFontVariationSettings, pFontPalette,
		pFontKerning, pFontFeatureSettings, pFontVariantLigatures, pFontVariantNumeric, pFontVariantEastAsian, pFontVariantAlternates,
		pFontVariantPosition, pFontVariantEmoji, pContent, pWhiteSpace, pWhiteSpaceCollapse, pTextWrapMode,
		pLineHeight, pLetterSpacing, pWordSpacing, pTextTransform, pDirection, pUnicodeBidi, pOverflowWrap, pWordBreak:
		return true
	}
	return false
}

// withFirstLine is element n's style ref with Ext.FirstLine set to the
// style of its ::first-line, which inherits from it.
func (c *computer) withFirstLine(n dom.Ref, ref pagemem.Ref, f *frame) pagemem.Ref {
	c.cascade(n, c.style(ref), css.PseudoFirstLine, f)
	c.out.Display = DisplayInline
	c.out.Position = PosStatic
	c.out.Float = FloatNone
	fl := c.intern(&c.out)
	s := *c.style(ref)
	x := *s.X(c.mem)
	x.FirstLine = fl
	s.Ext = c.internExt(&x)
	return c.intern(&s)
}

// styles reports whether pseudo-element rule m can affect rendering. A
// ::before or ::after has no box unless a rule sets its content, which is
// not inherited, so its other rules (the common *::before, *::after
// box-sizing reset) don't make an element's style unshareable; nor do
// rules for pseudo-elements not rendered (the common ::selection).
func (c *computer) styles(m *match) bool {
	switch m.pseudo {
	case css.PseudoOther, css.PseudoSelection, css.PseudoFileButton, css.PseudoBackdrop, css.PseudoTargetText,
		css.PseudoSpellingError, css.PseudoGrammarError:
		return false
	}
	if m.pseudo != css.PseudoBefore && m.pseudo != css.PseudoAfter {
		return true
	}
	sh := c.ua
	if m.origin == originAuthor {
		sh = c.author
	}
	r := sh.Rules.At(int(m.rule))
	for j := r.Decls; j < r.Decls+r.NDecls; j++ {
		if p := Prop(sh.Decls.At(int(j)).Prop); p == pContent || p == pAll {
			return true
		}
	}
	return false
}

// cacheEntry remembers the style computed for a parent style and key,
// which identifies the rules matched and the custom properties in scope and
// the attributes when the style depends on them, for elements whose style
// depends on nothing else. vars is the custom properties the element
// declares, for its children.
type cacheEntry struct {
	parent      pagemem.Ref
	style       pagemem.Ref
	hash        uint32
	vars, nvars uint32
	used        uint32 // the Compute that last stored or found it
	key         uint64
	trans       bool // the style has transitions
}

// cacheSize is the cache's size unless styles are retained; cacheProbes
// how many slots from its own an entry may be in.
const (
	cacheSize   = 64
	cacheProbes = 8
)

// cacheSlot hashes what n's style depends on into a cache slot and
// cacheKey: its parent's style, the rules matched, the custom properties in
// scope if those rules or a style attribute use them, and n's name and the
// attributes styles read other than through selectors (presentational
// hints, style=""). cacheable is false when n's style may depend on more:
// its table or the root font size. Styles reading container units or
// attributes through attr() are not stored.
func (c *computer) cacheSlot(n dom.Ref, pref pagemem.Ref) (slot int, cacheable bool) {
	d := c.doc
	if t := d.Tag(n); t == dom.TagTd || t == dom.TagTh || d.Parent(n) == d.Root {
		return 0, false
	}
	var mh maphash.Hash
	mh.SetSeed(scopeSeed)
	h := uint32(2166136261) ^ uint32(pref)
	scoped := false
	var buf [16]uint64
	k := 0
	for _, m := range c.matched.Slice() {
		sh := c.ua
		if m.origin == originAuthor {
			sh = c.author
		}
		scoped = scoped || sh.Rules.At(int(m.rule)).Vars != 0
		h = (h ^ m.rule ^ uint32(m.origin)<<31) * 16777619
		if k == len(buf) {
			mh.Write(wordBytes(buf[:]))
			k = 0
		}
		buf[k] = uint64(m.rule) | uint64(m.origin)<<32
		k++
	}
	if k == len(buf) {
		mh.Write(wordBytes(buf[:]))
		k = 0
	}
	// What is set after the cascade depends on the element's name: a
	// noscript's display, or a replaced element's under display: contents.
	buf[k] = uint64(c.matched.Len()) | uint64(d.Tag(n))<<32 | uint64(d.NS(n))<<48
	mh.Write(wordBytes(buf[:k+1]))
	attrs := d.Attrs(n)
	html := d.NS(n) == dom.NSHTML
	read := false
	for i := range attrs {
		at := &attrs[i]
		name := d.AttrName(at)
		if at.NS == dom.NSNone && (html && inertAttr(name) || string(name) == "id" || string(name) == "class") {
			continue
		}
		if !read {
			read = true
			head := [1]uint64{uint64(d.NS(n)) | uint64(d.NS(d.Parent(n)))<<8 | uint64(len(d.Name(n)))<<16}
			mh.Write(wordBytes(head[:]))
			mh.Write(d.Name(n))
		}
		scoped = scoped || at.NS == dom.NSNone && string(name) == "style"
		v := d.AttrValue(at)
		head := [2]uint64{uint64(at.NS) | uint64(len(name))<<8, uint64(len(v))}
		mh.Write(wordBytes(head[:]))
		mh.Write(name)
		mh.Write(v)
	}
	if scoped {
		head := [1]uint64{c.scope()}
		mh.Write(wordBytes(head[:]))
	}
	c.cacheKey = mh.Sum64()
	h = (h ^ uint32(c.cacheKey) ^ uint32(c.cacheKey>>32)) * 16777619
	c.cacheHash = h
	return int(h>>8) & (c.cache.Len() - 1), true
}

// inertAttrs are attributes of HTML elements no style reads but through
// selectors.
var inertAttrs = map[string]bool{"id": true, "class": true, "role": true, "href": true, "target": true, "rel": true,
	"title": true, "alt": true, "tabindex": true, "src": true, "srcset": true, "sizes": true, "loading": true,
	"decoding": true, "fetchpriority": true, "crossorigin": true, "referrerpolicy": true, "for": true,
	"autocomplete": true, "download": true, "draggable": true, "spellcheck": true, "translate": true, "itemprop": true,
	"itemscope": true, "itemtype": true, "itemid": true, "nonce": true, "integrity": true, "async": true, "defer": true,
	"method": true, "action": true, "as": true, "hreflang": true, "ping": true, "lang": true,
	"dir": true, "hidden": true, "aria": true, "data": true, "slot": true, "part": true, "is": true, "autofocus": true,
	"disabled": true, "checked": true, "selected": true, "readonly": true, "required": true, "open": true,
	"popover": true, "enterkeyhint": true, "inputmode": true, "accesskey": true, "xmlns": true}

// inertAttr reports whether no style of an HTML element reads attribute
// name but through selectors.
func inertAttr(name []byte) bool {
	if len(name) > 5 && (string(name[:5]) == "data-" || string(name[:5]) == "aria-") {
		return true
	}
	return inertAttrs[string(name)]
}

// cacheFind is the entry cached from slot on for pref and the rules
// matched, nil if there is none.
func (c *computer) cacheFind(slot int, pref pagemem.Ref) *cacheEntry {
	mask := c.cache.Len() - 1
	for i := range cacheProbes {
		e := c.cache.At((slot + i) & mask)
		if e.style == 0 {
			break
		}
		if c.cacheHit(e, pref) {
			e.used = c.serial
			return e
		}
	}
	return nil
}

// envKey identifies the environment styles are computed in but for the
// time, which the styles of animated elements, never cached, depend on.
func (c *computer) envKey() uint64 {
	h := uint64(14695981039346656037)
	add := func(b []byte) {
		for _, v := range b {
			h = (h ^ uint64(v)) * 1099511628211
		}
		h = (h ^ 0xff) * 1099511628211
	}
	num := func(v uint64) { add(unsafe.Slice((*byte)(unsafe.Pointer(&v)), 8)) }
	e := &c.env
	num(uint64(math.Float32bits(e.Width))<<32 | uint64(math.Float32bits(e.Height)))
	num(e.Containers)
	num(uint64(len(e.Families))<<8 | uint64(c.meta)<<2 | b2u(e.Scripting)<<1 | b2u(e.ContainerSize != nil))
	// FontUnits are hashed by field: the padding after Math is whatever
	// the memory held.
	units := func(u *FontUnits) {
		f := func(a, b float32) { num(uint64(math.Float32bits(a))<<32 | uint64(math.Float32bits(b))) }
		f(u.Ex, u.Ch)
		f(u.Cap, u.Ic)
		f(u.Asc, u.Desc)
		f(u.Gap, u.Em)
		f(u.ScriptDown, u.ScriptScriptDown)
		num(b2u(u.Math))
	}
	for i := range e.Families {
		add(e.Families[i].Name)
		units(&e.Families[i].FontUnits)
	}
	num(uint64(uintptr(unsafe.Pointer(c.ua))))
	num(uint64(uintptr(unsafe.Pointer(c.author))))
	return h
}

func (c *computer) rootEnv() rootEnv {
	return rootEnv{rem: c.rem, units: c.root, vw: c.env.Width, vh: c.env.Height}
}

func b2u(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}

func (c *computer) cacheHit(e *cacheEntry, pref pagemem.Ref) bool {
	return e.hash == c.cacheHash && e.parent == pref && e.key == c.cacheKey
}

// cacheStore keeps ref as the style of the element matched, which declared
// the custom properties from vars on.
// It takes an empty slot, else that of the entry used the longest ago.
func (c *computer) cacheStore(slot int, pref, ref pagemem.Ref, vars int) {
	kv, nv := c.keepVars(vars, c.tabs)
	*c.cache.At(c.cacheVictim(slot)) = cacheEntry{parent: pref, style: ref, hash: c.cacheHash, key: c.cacheKey,
		vars: kv, nvars: nv, used: c.serial, trans: c.transed}
}

// cacheVictim is the slot from slot on to store an entry in.
func (c *computer) cacheVictim(slot int) int {
	mask := c.cache.Len() - 1
	at := slot & mask
	for i := range cacheProbes {
		e := c.cache.At((slot + i) & mask)
		if e.style == 0 {
			return (slot + i) & mask
		}
		if e.used < c.cache.At(at).used {
			at = (slot + i) & mask
		}
	}
	return at
}

// keepVars copies the custom properties from vars on, their names, values
// and the values' text, to arena to.
func (c *computer) keepVars(from int, to *pagemem.Arena) (pagemem.Ref, uint32) {
	vs := c.vars.Slice()[from:]
	if len(vs) == 0 {
		return 0, 0
	}
	ref := to.AllocUninit(uint32(len(vs))*uint32(unsafe.Sizeof(varEntry{})), 8)
	out := unsafe.Slice((*varEntry)(c.mem.Ptr(ref)), len(vs))
	copy(out, vs)
	for i := range out {
		e := &out[i]
		e.name = to.Bytes(c.mem.Slice(e.name, e.nameLen))
		if e.n == 0 {
			continue
		}
		e.toks = to.AllocUninit(e.n*uint32(unsafe.Sizeof(css.Token{})), 8)
		toks := css.TokensAt(c.mem, e.toks, e.n)
		copy(toks, css.TokensAt(c.mem, vs[i].toks, e.n))
		for j := range toks {
			if t := &toks[j]; t.Len > 0 {
				t.Ref = to.Bytes(css.Text(c.mem, t))
			}
		}
	}
	return ref, uint32(len(vs))
}

var scopeSeed = maphash.MakeSeed()

// pushVar puts custom property e in scope.
func (c *computer) pushVar(e varEntry) {
	var mh maphash.Hash
	mh.SetSeed(scopeSeed)
	head := [3]uint64{c.scope(), uint64(e.invalid), uint64(e.n)<<32 | uint64(e.nameLen)}
	mh.Write(wordBytes(head[:]))
	mh.Write(c.mem.Slice(e.name, e.nameLen))
	for _, t := range css.TokensAt(c.mem, e.toks, e.n) {
		w := [3]uint64{math.Float64bits(t.Num), uint64(t.Kind) | uint64(t.Flag)<<8 | uint64(t.NumLen)<<16, uint64(t.Len)}
		if t.Len == 0 {
			w[2] = 1<<32 | uint64(t.Ref) // a delimiter's code point
		}
		mh.Write(wordBytes(w[:]))
		mh.Write(css.Text(c.mem, &t))
	}
	c.vars.Push(e)
	c.varsHash.Push(mh.Sum64())
}

// truncVars takes the custom properties from n on out of scope.
func (c *computer) truncVars(n int) {
	c.vars.Truncate(n)
	c.varsHash.Truncate(n)
}

// scope identifies the custom properties in scope.
func (c *computer) scope() uint64 {
	if n := c.varsHash.Len(); n > 0 {
		return *c.varsHash.At(n - 1)
	}
	return 0
}

func wordBytes(w []uint64) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(&w[0])), 8*len(w))
}

// match collects the rules matching n, sorted into cascade order.
func (c *computer) match(n dom.Ref) {
	c.matched.Truncate(0)
	c.copied = false
	if cs := c.env.Copies; len(cs) > 0 {
		if i, ok := slices.BinarySearchFunc(cs, n, func(c Copy, n dom.Ref) int { return cmp.Compare(c.Node, n) }); ok {
			n, c.copied = cs[i].Of, true
		}
	}
	if c.mc != nil {
		if s := c.mc.find(n); s != nil {
			c.matched.AppendSlice(c.mc.ms.Slice()[s.from : s.from+s.count])
			c.uaM.Positional, c.auM.Positional = s.positional&1 != 0, s.positional&2 != 0
			return
		}
	}
	c.uaM.Positional, c.auM.Positional = false, false
	c.subject = n
	c.matchSheet(c.ua, &c.uaM, originUA, n)
	if c.author != nil {
		c.matchSheet(c.author, &c.auM, originAuthor, n)
	}
	ms := c.matched.Slice()
	for i := 1; i < len(ms); i++ {
		for j := i; j > 0 && ms[j].less(&ms[j-1]); j-- {
			ms[j], ms[j-1] = ms[j-1], ms[j]
		}
	}
	if c.mc != nil {
		var pos uint32
		if c.uaM.Positional {
			pos |= 1
		}
		if c.auM.Positional {
			pos |= 2
		}
		c.mc.store(n, ms, pos)
	}
}

// hasAnchor notes that the matches of the element being matched read a
// :has() argument list from anchor (see css.Matcher.HasAnchor).
func (c *computer) hasAnchor(anchor dom.Ref, sib, deep bool) {
	if c.mc != nil {
		c.mc.readsHas(anchor, c.subject, sib, deep)
	}
}

// stateRead notes that the matches of the element being matched read the
// hover or active state of e (see css.Matcher.State).
func (c *computer) stateRead(e dom.Ref, op uint8) {
	if c.mc != nil {
		c.mc.readsState(e, c.subject, op)
	}
}

// context ranks the rules of shadow tree t by how far out it is, the
// document's last: of the rules for one element, an outer tree's win.
func (c *computer) context(t uint32) uint8 {
	depth := 0
	for ; t != 0 && depth < 255; depth++ {
		t = c.doc.Tree(c.doc.Host(t))
	}
	return uint8(255 - depth)
}

func (c *computer) matchSheet(sh *css.Sheet, m *css.Matcher, origin uint8, n dom.Ref) {
	d := c.doc
	bloom := c.bloom.Slice()
	if c.copied {
		// The filter holds the ancestors of the copy, not of n.
		bloom = nil
	}
	try := func(list []css.Entry) {
		rules := sh.Rules.Slice()
		layers := sh.Layers.Slice()
		for i := range list {
			e := &list[i]
			if e.Anc[0] != 0 && len(bloom) > 0 && !ancestorsMayMatch(bloom, &e.Anc) {
				continue
			}
			r := &rules[e.Rule]
			prox, ok := math.MaxUint16, false
			m.Tree = r.Tree
			if r.Scope == 0 {
				ok = m.Match(r.Sel, n)
			} else if g, hit := m.MatchScoped(sh.Scopes.Slice(), r.Scope, r.Sel, n); hit {
				prox, ok = min(g, math.MaxUint16-1), true
			}
			if ok && r.Cont != 0 && !c.containerMatch(sh, r.Cont, n) {
				ok = false
			}
			if ok {
				c.matched.Push(match{origin: origin, pseudo: r.Pseudo, ctx: c.context(r.Tree), prox: uint16(prox), rank: layers[r.Layer].Rank, spec: r.Spec, rule: e.Rule, order: r.Order})
			}
		}
	}
	try(sh.Universal())
	eachBucket(d, sh, n, try)
}

// eachBucket calls f with each bucket of sh's index but the universal
// rules that lists rules element n may match.
func eachBucket(d *dom.Document, sh *css.Sheet, n dom.Ref, f func([]css.Entry)) {
	f(sh.Bucket(css.KeyTag, css.HashName(d.Name(n))))
	attrs := d.Attrs(n)
	for i := range attrs {
		at := &attrs[i]
		name := d.AttrName(at)
		if !seenAttr(d, attrs[:i], name) {
			f(sh.Bucket(css.KeyAttr, css.HashName(name)))
		}
		if at.NS != dom.NSNone {
			continue
		}
		switch string(name) {
		case "id":
			if v := d.AttrValue(at); len(v) > 0 {
				f(sh.Bucket(css.KeyID, css.HashName(v)))
			}
		case "class":
			v := d.AttrValue(at)
			for i := 0; i < len(v); {
				for i < len(v) && isSpaceByte(v[i]) {
					i++
				}
				j := i
				for j < len(v) && !isSpaceByte(v[j]) {
					j++
				}
				if j > i && !seenWord(v[:i], v[i:j]) {
					f(sh.Bucket(css.KeyClass, css.HashName(v[i:j])))
				}
				i = j
			}
		}
	}
}

// containerMatch evaluates @container rule ci, and the ones it is in,
// for element n against the nearest ancestor container each queries.
func (c *computer) containerMatch(sh *css.Sheet, ci uint32, n dom.Ref) bool {
	d := c.doc
	for ci != 0 {
		ct := sh.Containers.At(int(ci))
		found := false
		for q := d.Parent(n); q != 0 && d.Kind(q) == dom.KindElement; q = d.Parent(q) {
			x := c.style(d.Aux(q)).X(c.mem)
			if x.Container == 0 || ct.Block && x.Container != ContainSize {
				continue
			}
			if ct.Name != 0 && !hasName(x.ContainerNames, ct.Name) {
				continue
			}
			if c.env.ContainerSize == nil {
				return false
			}
			w, h, ok := c.env.ContainerSize(q)
			if !ok || !sh.MatchContainer(ci, x.Container, float64(w), float64(h)) {
				return false
			}
			found = true
			break
		}
		if !found {
			return false
		}
		ci = ct.Parent
	}
	return true
}

func hasName(names [4]uint32, h uint32) bool {
	for _, v := range names {
		if v == h {
			return true
		}
	}
	return false
}

// containerUnits sets the sizes container units of n's values resolve
// against: its nearest ancestor containers', or the viewport's.
func (c *computer) containerUnits(n dom.Ref, a *applier) {
	d := c.doc
	a.cqw, a.cqh = c.env.Width, c.env.Height
	if c.env.ContainerSize == nil {
		return
	}
	wSet := false
	for q := d.Parent(n); q != 0 && d.Kind(q) == dom.KindElement; q = d.Parent(q) {
		x := c.style(d.Aux(q)).X(c.mem)
		if x.Container == 0 {
			continue
		}
		w, h, ok := c.env.ContainerSize(q)
		if !ok {
			continue
		}
		if !wSet {
			a.cqw, wSet = w, true
		}
		if x.Container == ContainSize {
			a.cqh = h
			return
		}
	}
}

// bloomSize is the number of counters in the ancestor filter.
const bloomSize = 1 << 10

// ancestor adds (delta 1) or removes (-1) element n's tag, id and classes
// to the ancestor filter, a counting Bloom filter of the hashes carried by
// the elements being walked into.
func (c *computer) ancestor(n dom.Ref, delta int32) {
	if c.bloom.Len() == 0 {
		return
	}
	elementHashes(c.doc, n, func(h uint32) { c.bloomAdd(h, delta) })
}

// elementHashes calls fn with the salted hashes of element n's tag, id and
// classes, those ancestor selectors are filtered by.
func elementHashes(d *dom.Document, n dom.Ref, fn func(uint32)) {
	fn(css.HashName(d.Name(n)) ^ css.SaltTag)
	attrs := d.Attrs(n)
	for i := range attrs {
		at := &attrs[i]
		if at.NS != dom.NSNone {
			continue
		}
		switch string(d.AttrName(at)) {
		case "id":
			if v := d.AttrValue(at); len(v) > 0 {
				fn(css.HashName(v) ^ css.SaltID)
			}
		case "class":
			v := d.AttrValue(at)
			for i := 0; i < len(v); {
				for i < len(v) && isSpaceByte(v[i]) {
					i++
				}
				j := i
				for j < len(v) && !isSpaceByte(v[j]) {
					j++
				}
				if j > i {
					fn(css.HashName(v[i:j]) ^ css.SaltClass)
				}
				i = j
			}
		}
	}
}

func (c *computer) bloomAdd(h uint32, delta int32) {
	b := c.bloom.Slice()
	b[h&(bloomSize-1)] += uint32(delta)
	b[h>>20&(bloomSize-1)] += uint32(delta)
}

// ancestorsMayMatch reports whether the ancestor filter may hold every
// hash in anc.
func ancestorsMayMatch(bloom []uint32, anc *[4]uint32) bool {
	for _, h := range anc {
		if h == 0 {
			break
		}
		if bloom[h&(bloomSize-1)] == 0 || bloom[h>>20&(bloomSize-1)] == 0 {
			return false
		}
	}
	return true
}

// seenAttr reports whether an attribute in list has name, ignoring case.
func seenAttr(d *dom.Document, list []dom.Attr, name []byte) bool {
	for i := range list {
		if equalFoldBytes(d.AttrName(&list[i]), name) {
			return true
		}
	}
	return false
}

// seenWord reports whether w already occurs as a word in list, ignoring
// case (bucket names are hashed case-insensitively).
func seenWord(list, w []byte) bool {
	for i := 0; i < len(list); {
		for i < len(list) && isSpaceByte(list[i]) {
			i++
		}
		j := i
		for j < len(list) && !isSpaceByte(list[j]) {
			j++
		}
		if j > i && equalFoldBytes(list[i:j], w) {
			return true
		}
		i = j
	}
	return false
}

func equalFoldBytes(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x >= 'A' && x <= 'Z' {
			x += 'a' - 'A'
		}
		if y >= 'A' && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// cascade computes the style of n (or of its pseudo-element) into c.out
// from the matched rules, the presentational hints and the inline
// declarations, leaving the generated-content values in c.app.
func (c *computer) cascade(n dom.Ref, ps *Style, pseudo uint8, f *frame) {
	vars, subst := c.vars.Len(), c.subst.Len()
	c.cascadeOnce(n, ps, pseudo, f)
	if c.lhUsed && !c.lhOn {
		c.lhOn = true
		c.truncVars(vars)
		c.subst.Truncate(subst)
		c.cascadeOnce(n, ps, pseudo, f)
	}
	if pseudo != css.PseudoElementNone {
		// A pseudo-element's custom properties are its own.
		c.truncVars(vars)
	}
}

func (c *computer) cascadeOnce(n dom.Ref, ps *Style, pseudo uint8, f *frame) {
	c.elem = n
	root := pseudo == css.PseudoElementNone && c.doc.Parent(n) == c.doc.Root
	if root {
		c.page = c.meta
	}
	out := &c.out
	a := &c.app
	inheritedDeco := ps.Deco
	c.ownVars = c.vars.Len()
	c.customProps(n, pseudo)
	// Colors resolve in the element's color scheme: when it sets its own,
	// its early declarations are applied again in it.
	// So do its vi and vb lengths in its writing mode.
	scheme, wm := ps.Scheme, ps.Writing
	pz := ps.ZoomFactor()
	zoom := c.zoomOf(n, ps, pseudo)
	for range 3 {
		c.early = inherit(ps)
		c.early.Deco = 0
		c.early.Scheme = scheme
		c.early.Writing = wm
		rezoom(&c.early, zoom, pz)
		c.app = applier{s: &c.early, ps: ps, x: &c.earlyX, last: &c.lastExact, arena: c.arena, progs: &c.progs, blobs: &c.blobs, rem: c.rem, vw: c.env.Width, vh: c.env.Height, families: c.env.Families, builtin: c.env.Builtin, cs: &c.cs, page: c.page}
		a.zoom, a.pzoom = zoom, pz
		a.cqUsed, a.lhUsed = &c.cqUsed, &c.lhUsed
		a.inheritExact(c.mem, ps.X(c.mem))
		if root {
			c.root = a.rootUnits(ps)
		}
		a.root = c.root
		if c.lhOn {
			a.plh = lineHeight(ps, a.units(ps.Face, ps.Gen)) * zoom / pz
			a.standIn(ps.Face)
		}
		c.containerUnits(n, a)
		c.run(passEarly, n, pseudo, a)
		if c.early.Scheme == scheme && c.early.Vertical() == (wm&WritingMode != 0) {
			break
		}
		scheme, wm = c.early.Scheme, c.early.Writing
	}
	if root {
		c.page = c.early.Scheme
		if !a.colorSet {
			c.early.Color = canvasText[c.early.Scheme]
		}
	}
	s := &c.early
	if a.sizeMath {
		s.Size = min(ps.Size*zoom/pz*mathScale(ps.MathDepth, s.MathDepth, a.units(ps.Face, ps.Gen)), maxFontSize)
		a.standIn(ps.Face)
	}
	// Unless sized by an absolute length, text in the monospace family
	// alone is 13/16 the size, Chrome's default monospace size over its
	// default size.
	// A size keyword, set or inherited, takes the family's size.
	if s.FontBits&FontAbsSize == 0 {
		m, pm := s.FontBits&FontMonospace != 0, ps.FontBits&FontMonospace != 0
		k := s.FontBits >> FontKeywordShift
		switch {
		case k != 0 && (a.sizeKeyword || m != pm):
			mi := 0
			if m {
				mi = 1
			}
			s.Size = keywordSizes[mi][k-1] * zoom
		case m && !pm:
			s.Size = float32(s.Size*13) / 16
		case !m && pm:
			s.Size = float32(s.Size*16) / 13
		}
	}
	if c.lhOn {
		c.line = *s
		a.s, a.x = &c.line, &c.earlyX
		a.late, a.em, a.color, a.face, a.gen = true, s.Size, s.Color, s.Face, s.Gen
		a.rtl, a.wm = s.RTL(), s.Writing
		c.run(passLine, n, pseudo, a)
		c.line.Size = s.Size
		a.lh = lineHeight(&c.line, a.units(s.Face, s.Gen))
		a.standIn(s.Face)
	}
	size, color := s.Size, s.Color
	*out = inherit(ps)
	rezoom(out, zoom, pz)
	out.Deco = 0
	out.Size, out.Color, out.Scheme = size, color, s.Scheme
	if pseudo == css.PseudoMarker && ps.Flags&ListInside == 0 {
		// Blink's AdjustStyleForMarker keeps an outside marker's spaces.
		out.WhiteSpace = WSPre
	}
	if css.Highlight(pseudo) && c.hl.set {
		out.Background, out.TextShadow, out.Deco = c.hl.bg, c.hl.shadow, c.hl.deco
	}
	a.s, a.x, a.xset = out, &c.outX, false
	if px := ps.X(c.mem); px.Paint != initialExt.Paint {
		c.outX.Paint, a.xset = px.Paint, true
		c.outX.Paint.StopColor, c.outX.Paint.StopOpacity = initialExt.Paint.StopColor, initialExt.Paint.StopOpacity
		c.outX.Paint.ClipPath, c.outX.Paint.ClipShape, c.outX.Paint.Mask, c.outX.Paint.Alignment = 0, 0, 0, 0
		c.outX.Paint.Flags &^= MaskAlpha | NonScalingStroke
		c.outX.Paint.FloodColor, c.outX.Paint.FloodOpacity = initialExt.Paint.FloodColor, initialExt.Paint.FloodOpacity
		c.outX.Paint.LightingColor = initialExt.Paint.LightingColor
	}
	a.late, a.em, a.color, a.face, a.gen = true, size, color, s.Face, s.Gen
	a.rtl, a.wm = s.RTL(), s.Writing
	if zoom != pz {
		out.TextShadow = a.zoomShadows(out.TextShadow, zoom/pz)
	}
	if zoom != 1 {
		// The initial medium widths, zoomed, as Blink converts them.
		w := lineSnap(3 * zoom)
		out.Border = [4]float32{w, w, w, w}
		c.outX.OutlineWidth, c.outX.RuleWidth = w, w
	}
	c.run(passLate, n, pseudo, a)
	if zoom != 1 && !a.xset {
		c.outX.OutlineWidth, c.outX.RuleWidth = initialExt.OutlineWidth, initialExt.RuleWidth
	}
	native := false
	if pseudo == css.PseudoElementNone && !c.outX.NoAppearance && c.nativeControl(n) && !c.authored.any(&controlStyleProps) {
		k := uint8(NativeLook | NativeCorner)
		if css.Disabled(c.doc, n) {
			k |= NativeDisabled
		}
		switch c.doc.Tag(n) {
		case dom.TagSelect:
			k = k&^NativeCorner | NativeEdge
		case dom.TagButton:
			k |= NativeButton
		case dom.TagInput:
			if t, _ := c.doc.Attr(n, "type"); equalFold(t, "submit") || equalFold(t, "reset") || equalFold(t, "button") || equalFold(t, "color") {
				k |= NativeButton
			}
		}
		a.ext().Native = k
		native = true
	} else if pseudo == css.PseudoElementNone && !c.outX.NoAppearance && c.doc.IsHTML(n, dom.TagInput) {
		switch inputType(c.doc, n) {
		case "checkbox", "radio":
			// Chrome's theme takes away a checkbox's or radio's padding
			// and border.
			out.Pad, out.Border, out.BorderColor = [4]float32{}, [4]float32{}, [4]uint32{}
			out.SideStyle, out.BorderStyle = [4]BorderStyle{}, BorderNone
			x := a.ext()
			x.Native = NativeCorner
			x.Radius, x.RadiusPct, x.BorderImage = [4][2]float32{}, [4][2]float32{}, InitialBorderImage
			for side := range 4 {
				x.CalcSet &^= 1 << (SlotPad + side)
				x.Calc[SlotPad+side], x.Prog[SlotPad+side] = [2]float32{}, 0
			}
		case "range":
			a.ext().Native = NativeCorner
		}
	}
	// Chrome's theme sets the line-height of a menu list, and of an input's
	// push button that keeps its native look, back to normal.
	if pseudo == css.PseudoElementNone && !c.outX.NoAppearance && c.doc.NS(n) == dom.NSHTML {
		reset := false
		switch c.doc.Tag(n) {
		case dom.TagSelect:
			reset = !ListBox(c.doc, n)
		case dom.TagInput:
			switch inputType(c.doc, n) {
			case "submit", "reset", "button":
				reset = native
			}
		}
		if reset {
			out.LineHeight, out.Flags = 0, out.Flags&^LineHeightPx
		}
	}
	// A menu list's background is ButtonFace, which its native look
	// covers in white; ours is that white, so without the look, dropped by
	// appearance: none or by the author's border, it turns gray unless the
	// page set it. A list box's is Field.
	if pseudo == css.PseudoElementNone && !native && c.doc.Tag(n) == dom.TagSelect && c.doc.NS(n) == dom.NSHTML &&
		!ListBox(c.doc, n) && !c.authored.has(pBackgroundColor) && (c.outX.NoAppearance || !css.Disabled(c.doc, n) && c.nativeControl(n)) {
		out.Background = 0xffefefef
	}
	out.Size, out.Color = size, color
	if out.PlainEdit {
		// Chrome keeps the white space of what is edited as plain text.
		switch out.WhiteSpace {
		case WSNormal, WSPreLine:
			out.WhiteSpace = WSPreWrap
		case WSNoWrap:
			out.WhiteSpace = WSPre
		}
	}
	own := out.Deco
	if own != 0 {
		c.outX.DecoOwn, a.xset = own, true
	}
	if pseudo == css.PseudoFirstLetter {
		out.Position = PosStatic
	}
	if pseudo == css.PseudoBackdrop || pseudo == css.PseudoElementNone && inTopLayer(c.doc, n) {
		// The boxes of the top layer are absolutely positioned.
		if out.Position != PosAbsolute && out.Position != PosFixed {
			out.Position = PosAbsolute
		}
	}
	if pseudo == css.PseudoElementNone {
		c.inert(n, a)
		if out.Align&AlignWebkit != 0 && c.doc.IsHTML(n, dom.TagTable) {
			// Tables never take text-align's -webkit- values, as Blink
			// adjusts them.
			out.Align &^= AlignText | AlignWebkit
		}
		if c.doc.IsHTML(n, dom.TagTextarea) {
			// A textarea is a scroll container: visible is auto.
			x, y := out.OverflowX(), out.OverflowY()
			if x == OverflowVisible {
				x = OverflowAuto
			}
			if y == OverflowVisible {
				y = OverflowAuto
			}
			out.Overflow = out.Overflow&(GutterBottom|GutterSide) | x | y<<4
		}
	}
	adjustOverflow(out)
	finish(out, ps)
	if out.Display == DisplayContents {
		c.contents = true
	}
	if pseudo == css.PseudoElementNone && out.Display != DisplayNone && out.Display != DisplayContents &&
		(out.Display != DisplayInline || out.Position != PosStatic || out.Float != FloatNone) && c.doc.IsHTML(n, dom.TagBr) {
		// Blink lays a <br> out as text, a line break, whatever it
		// computes.
		c.outX.BrDisplay, c.outX.BrPosition, c.outX.BrFloat, a.xset = out.Display, out.Position, out.Float, true
		out.Display, out.Position, out.Float = DisplayInline, PosStatic, FloatNone
		out.Flags &^= FlexItem | InlineStatic
	}
	// Decorations are drawn across the text of the boxes in the
	// decorating box's flow, not of atomic inlines, floats or absolutely
	// positioned boxes, which start their own.
	if out.Display == DisplayInlineBlock || out.Display == DisplayInlineTable || out.Float != FloatNone ||
		out.Position == PosAbsolute || out.Position == PosFixed {
		out.Decos = 0
	} else {
		out.Deco |= inheritedDeco
		if ps.Display != DisplayInline {
			out.Decos = a.decorations(out.Decos, nil)
		}
	}
	if pseudo != css.PseudoElementNone {
		scrollBars(out, 0)
	} else if !c.viewportOverflow(n, out) {
		scrollBars(out, c.env.Bars[n])
	}
	if inlineLevel(out.Display) {
		v := a.valign
		// A percentage of a normal line height, which the font sets, is
		// left out.
		if lh := out.LineHeight; lh > 0 && a.valignPct != 0 {
			if out.Flags&LineHeightPx == 0 {
				lh *= out.Size
			}
			v += a.valignPct * lh / 100
		}
		// Blink keeps it in 64ths of a pixel, cut toward zero.
		out.Shift -= cut64(v)
	}
	if own&^DecoStyles != 0 {
		d := Decoration{Lines: own &^ DecoStyles, Style: own & DecoStyles, Color: c.outX.DecoColor, Thickness: c.outX.DecoThick,
			Underline: out.Underline, Offset: out.UnderlineOffset, Size: out.Size, Shift: out.Shift}
		if d.Color == 0 {
			d.Color = out.Color
		}
		out.Decos = a.decorations(out.Decos, &d)
	}
	out.Flags &^= Calc
	if a.nexact > 0 {
		c.outX.Exact, a.xset = c.internExact(a.exacts[:a.nexact]), true
	}
	if a.xset {
		if c.outX.CalcSet != 0 {
			out.Flags |= Calc
		}
		out.Ext = c.internExt(&c.outX)
		c.outX = initialExt
	}
}

// zoomOf is the effective zoom of element n, or of its pseudo-element
// pseudo, whose parent's style is ps: ps's times its own zoom.
func (c *computer) zoomOf(n dom.Ref, ps *Style, pseudo uint8) float32 {
	if !c.zoomSheets && !c.zoomInline {
		return ps.ZoomFactor()
	}
	c.zoomS = inherit(ps)
	c.zoomX.Zoom = 0
	c.app = applier{s: &c.zoomS, ps: ps, x: &c.zoomX, last: &c.lastExact, arena: c.arena, progs: &c.progs, blobs: &c.blobs, rem: c.rem, vw: c.env.Width, vh: c.env.Height, families: c.env.Families, builtin: c.env.Builtin, cs: &c.cs, page: c.page}
	a := &c.app
	a.zoom, a.pzoom = ps.Zoom, ps.Zoom
	a.cqUsed, a.lhUsed = &c.cqUsed, &c.lhUsed
	a.root = c.root
	c.run(passZoom, n, pseudo, a)
	z := ps.ZoomFactor()
	if a.xset && c.zoomX.Zoom != 0 {
		z *= c.zoomX.Zoom
	}
	return z
}

// declaresZoom reports whether sheet sh declares zoom anywhere.
func declaresZoom(sh *css.Sheet) bool {
	if sh == nil {
		return false
	}
	for _, d := range sh.Decls.Slice() {
		if Prop(d.Prop) == pZoom {
			return true
		}
	}
	return false
}

// rezoom has style s, inherited from a parent of effective zoom pz, take
// effective zoom z: its inherited lengths, computed in pz, are scaled to
// z, as Blink scales them when the zoom changes.
func rezoom(s *Style, z, pz float32) {
	if z == 1 {
		s.Zoom = 0
	} else {
		s.Zoom = z
	}
	if z == pz {
		return
	}
	f := z / pz
	s.Size *= f
	if s.Flags&LineHeightPx != 0 {
		s.LineHeight *= f
	}
	s.TextIndent *= f
	s.Shift *= f
	s.Spacing[0], s.Spacing[1] = s.Spacing[0]*f, s.Spacing[1]*f
	if s.Underline == UnderlineLength {
		s.UnderlineOffset *= f
	}
	s.LetterSpacing *= f
	s.WordSpacing *= f
}

// rezoomProp scales longhand q, inherited explicitly across a change of
// zoom, by f into the element's zoom, as rezoom does the inherited ones:
// those Blink's css_properties.json5 marks affected_by_zoom.
func (a *applier) rezoomProp(q Prop, f float32) {
	s := a.s
	size := func(slot int, v *float32, pct uint32) {
		if a.x.CalcSet&(1<<slot) != 0 {
			a.ext().Calc[slot][0] *= f
			return
		}
		if *v > 0 && s.Flags&pct == 0 && a.x.SizeFn[slot] == 0 && a.x.SizeKw[slot] == 0 {
			*v *= f
		}
	}
	switch q {
	case pFontSize:
		s.Size *= f
	case pBorderTopWidth, pBorderRightWidth, pBorderBottomWidth, pBorderLeftWidth:
		i := q - pBorderTopWidth
		s.Border[i] = lineSnap(s.Border[i] * f)
	case pTop, pRight, pBottom, pLeft:
		i := q - pTop
		if s.Flags&((AutoTop|PctTop)<<i) == 0 {
			s.Inset[i] *= f
		}
	case pWidth:
		size(SlotWidth, &s.Width, PctWidth|FitContent)
	case pHeight:
		size(SlotHeight, &s.Height, PctHeight)
	case pMinWidth:
		size(SlotMinWidth, &s.MinWidth, PctMinWidth|AutoMinWidth)
	case pMaxWidth:
		size(SlotMaxWidth, &s.MaxWidth, PctMaxWidth)
	case pMinHeight:
		size(SlotMinHeight, &s.MinHeight, AutoMinHeight)
	case pMaxHeight:
		size(SlotMaxHeight, &s.MaxHeight, 0)
	case pLineHeight:
		if s.Flags&LineHeightPx != 0 {
			s.LineHeight *= f
		}
	case pTextIndent:
		s.TextIndent *= f
	case pBorderSpacing:
		s.Spacing[0], s.Spacing[1] = s.Spacing[0]*f, s.Spacing[1]*f
	case pTextUnderlineOffset:
		if s.Underline == UnderlineLength {
			s.UnderlineOffset *= f
		}
	case pLetterSpacing:
		s.LetterSpacing *= f
	case pWordSpacing:
		s.WordSpacing *= f
	case pTextShadow:
		s.TextShadow = a.zoomShadows(s.TextShadow, f)
	}
}

// propSet is a set of longhands.
type propSet [(numLonghands + 63) / 64]uint64

func (s *propSet) has(q Prop) bool { return s[q/64]&(1<<(q%64)) != 0 }

func (s *propSet) put(q Prop, on bool) {
	if on {
		s[q/64] |= 1 << (q % 64)
	} else {
		s[q/64] &^= 1 << (q % 64)
	}
}

func (s *propSet) any(t *propSet) bool {
	for i := range s {
		if s[i]&t[i] != 0 {
			return true
		}
	}
	return false
}

// controlStyleProps are the longhands whose being set by the page takes a
// control's native look away, as Blink's LayoutTheme::IsControlStyled asks
// HasAuthorBackground, HasAuthorBorder and HasAuthorBorderRadius:
// background-repeat and background-blend-mode are not among them.
var controlStyleProps = func() (s propSet) {
	for _, q := range []Prop{pBackgroundColor, pBackgroundImage, pBackgroundPosition, pBackgroundPositionX, pBackgroundPositionY,
		pBackgroundSize, pBackgroundAttachment, pBackgroundOrigin, pBackgroundClip} {
		s.put(q, true)
	}
	for q := pBorderTopWidth; q <= pBorderLeftColor; q++ {
		s.put(q, true)
	}
	for q := pBorderTopLeftRadius; q <= pBorderBottomLeftRadius; q++ {
		s.put(q, true)
	}
	for q := pBorderImageSource; q <= pBorderImageRepeat; q++ {
		s.put(q, true)
	}
	return s
}()

// nativeControl reports whether n is a text field or a button, which
// keep their native look until the author styles their border or
// background.
func (c *computer) nativeControl(n dom.Ref) bool {
	d := c.doc
	if d.NS(n) != dom.NSHTML {
		return false
	}
	switch d.Tag(n) {
	case dom.TagButton, dom.TagTextarea:
		return true
	case dom.TagInput:
		switch inputType(d, n) {
		case "checkbox", "radio", "range", "file", "image", "hidden":
			return false
		}
		return true
	case dom.TagSelect:
		// A list box keeps its CSS border, rounded 2px.
		return !ListBox(d, n)
	}
	return false
}

// ListBox reports whether select n is a list box rather than a menu list,
// as Blink's HTMLSelectElement::UpdateUsesMenuList has it: multiple, unless
// of size 1, or of a size over 1.
func ListBox(d *dom.Document, n dom.Ref) bool {
	size, sized := d.Attr(n, "size")
	v := 0
	for _, c := range size {
		if c < '0' || c > '9' {
			break
		}
		v = min(10*v+int(c-'0'), 1<<20)
	}
	if _, ok := d.Attr(n, "multiple"); ok {
		return !sized || v != 1
	}
	return v > 1
}

// svgHints applies the SVG presentation attributes of n.
// fontFace applies the face attribute of <font> n, a list of families, as
// font-family.
func (c *computer) fontFace(n dom.Ref, a *applier) {
	for _, at := range c.doc.Attrs(n) {
		if at.NS != dom.NSNone || string(c.doc.AttrName(&at)) != "face" {
			continue
		}
		toks, mark := c.attrTokens(&at)
		if toks = trimTokens(toks); len(toks) > 0 {
			a.apply(pFontFamily, c.mem, toks)
		}
		c.atoks.Truncate(mark)
		return
	}
}

func (c *computer) svgHints(pass int, n dom.Ref, a *applier) {
	d := c.doc
	attrs := d.Attrs(n)
	for i := range attrs {
		at := &attrs[i]
		if at.NS != dom.NSNone {
			continue
		}
		var p Prop
		switch string(d.AttrName(at)) {
		case "fill":
			p = pFill
		case "stroke":
			p = pStroke
		case "stroke-width":
			p = pStrokeWidth
		case "fill-opacity":
			p = pFillOpacity
		case "stroke-opacity":
			p = pStrokeOpacity
		case "fill-rule":
			p = pFillRule
		case "stroke-linecap":
			p = pStrokeLinecap
		case "stroke-linejoin":
			p = pStrokeLinejoin
		case "stroke-miterlimit":
			p = pStrokeMiterlimit
		case "stroke-dasharray":
			p = pStrokeDasharray
		case "stroke-dashoffset":
			p = pStrokeDashoffset
		case "stop-color":
			p = pStopColor
		case "stop-opacity":
			p = pStopOpacity
		case "flood-color":
			p = pFloodColor
		case "flood-opacity":
			p = pFloodOpacity
		case "lighting-color":
			p = pLightingColor
		case "color-interpolation-filters":
			p = pColorInterpFilters
		case "opacity":
			p = pOpacity
		case "display":
			p = pDisplay
		case "overflow":
			p = pOverflow
		case "visibility":
			p = pVisibility
		case "font-size":
			p = pFontSize
		case "font-family":
			p = pFontFamily
		case "font-weight":
			p = pFontWeight
		case "font-style":
			p = pFontStyle
		case "letter-spacing":
			p = pLetterSpacing
		case "word-spacing":
			p = pWordSpacing
		case "text-anchor":
			p = pTextAnchor
		case "clip-path":
			p = pClipPath
		case "marker-start":
			p = pMarkerStart
		case "marker-mid":
			p = pMarkerMid
		case "marker-end":
			p = pMarkerEnd
		case "mask":
			p = pMaskImage
		case "mask-type":
			p = pMaskType
		case "vector-effect":
			p = pVectorEffect
		case "dominant-baseline":
			p = pDominantBaseline
		case "alignment-baseline":
			p = pAlignmentBaseline
		case "clip-rule":
			p = pClipRule
		case "filter":
			p = pFilter
		case "transform":
			p = pTransform
		case "pointer-events", "transform-origin", "color", "cursor", "direction", "unicode-bidi", "writing-mode",
			"text-decoration", "font-variant", "font-stretch", "clip":
			p = propNames[string(d.AttrName(at))]
		default:
			continue
		}
		if !inPass(pass, p) {
			continue
		}
		if p == pTransform {
			a.ext().Space |= TransformAttr
			continue
		}
		toks, mark := c.attrTokens(at)
		smark := c.subst.Len()
		if hasVar(c.mem, toks) {
			if !c.substitute(c.mem, toks, 0) {
				c.subst.Truncate(smark)
				c.atoks.Truncate(mark)
				continue
			}
			toks = trimTokens(c.subst.Slice()[smark:])
		}
		switch {
		case len(toks) == 1 && toks[0].Kind == css.Number && (p == pFontSize || p == pLetterSpacing || p == pWordSpacing):
			// A presentation attribute's length may be a bare number of user units.
			v := float32(toks[0].Num)
			switch p {
			case pFontSize:
				if v >= 0 {
					a.s.Size = min(v, maxFontSize)
					a.s.FontBits = a.s.FontBits&^fontKeyword | FontAbsSize
					a.sizeKeyword = false
					a.sizeMath = false
				}
			case pLetterSpacing:
				a.s.LetterSpacing = v
			default:
				a.s.WordSpacing = v
			}
		case len(toks) > 0:
			a.apply(p, c.mem, toks)
		}
		c.subst.Truncate(smark)
		c.atoks.Truncate(mark)
	}
}

func hasVar(mem *pagemem.Memory, toks []css.Token) bool {
	for i := range toks {
		if toks[i].Kind == css.Function && (equalFold(css.Text(mem, &toks[i]), "var") || equalFold(css.Text(mem, &toks[i]), "env")) {
			return true
		}
	}
	return false
}

func trimTokens(toks []css.Token) []css.Token {
	blank := func(t *css.Token) bool { return t.Kind == css.Whitespace || t.Kind == css.EOF }
	for len(toks) > 0 && blank(&toks[0]) {
		toks = toks[1:]
	}
	for len(toks) > 0 && blank(&toks[len(toks)-1]) {
		toks = toks[:len(toks)-1]
	}
	return toks
}

// viewportOverflow reports whether element n's overflow, in style s,
// applies to the viewport: the root's does, and body's when the root's is
// visible.
func (c *computer) viewportOverflow(n dom.Ref, s *Style) bool {
	d := c.doc
	p := d.Parent(n)
	if p == d.Root {
		c.rootVisible = s.OverflowX() == OverflowVisible && s.OverflowY() == OverflowVisible
		s.Overflow &^= GutterSide | GutterBottom
		return true
	}
	if c.rootVisible && d.IsHTML(n, dom.TagBody) && d.Parent(p) == d.Root && d.IsHTML(p, dom.TagHTML) {
		s.Overflow &^= GutterSide | GutterBottom
		return true
	}
	return false
}

// run applies the declarations of one pass in cascade order: user-agent
// normal, presentational hints, author normal by layer, inline normal,
// then the important ones in reverse.
func (c *computer) run(pass int, n dom.Ref, pseudo uint8, a *applier) {
	d := c.doc
	a.nanims, a.ntrans = 0, 0
	if pass == passLate {
		c.authored = propSet{}
	}
	ms := c.matched.Slice()
	if pseudo == css.PseudoMarker {
		if sh := markerUA(); sh != nil {
			c.applyRule(pass, sh, &match{origin: originUA, pseudo: pseudo}, false, a)
		}
	}
	i := 0
	for ; i < len(ms) && ms[i].origin == originUA; i++ {
		if ms[i].pseudo == pseudo {
			c.applyRule(pass, c.ua, &ms[i], false, a)
		}
	}
	uaEnd := i
	if pass != passCustom {
		c.uaSnap = *a.s
		a.ua, a.uaX = &c.uaSnap, &initialExt
		if a.xset {
			c.uaSnapX = *a.x
			a.uaX = &c.uaSnapX
		}
	}
	if pseudo == css.PseudoElementNone && pass != passCustom && c.meta != SchemeLight && d.Parent(n) == d.Root {
		a.s.Scheme = c.meta
	}
	if pseudo == css.PseudoElementNone && pass != passCustom {
		hints(d, n, d.Tag(n), a.s, a.ps, a.cs)
		if d.IsHTML(n, dom.TagFont) && inPass(pass, pFontFamily) {
			c.fontFace(n, a)
		}
		switch d.NS(n) {
		case dom.NSSVG:
			c.svgHints(pass, n, a)
		case dom.NSMathML:
			c.mathHints(pass, n, a)
		}
	}
	for j := uaEnd; j < len(ms); j++ {
		if ms[j].pseudo == pseudo {
			c.applyRule(pass, c.author, &ms[j], false, a)
		}
	}
	if pseudo == css.PseudoElementNone {
		c.applyInline(pass, false, a)
	}
	if pass == passLate && a.nanims > 0 {
		a.ext().Anims = a.text(animText(a.anims[:a.nanims]))
	}
	if a.nanims > 0 && c.author != nil && c.author.Keyframes.Len() > 0 && pass != passCustom {
		c.animate(pass, pseudo, a)
	}
	if e := c.env.Effects; e != nil && pseudo == css.PseudoElementNone && pass != passCustom && len(e.On[n]) > 0 {
		c.effects(pass, e.On[n], a)
	}
	// Important author declarations: later layers, and outer shadow
	// trees, lose.
	for end := len(ms); end > uaEnd; {
		start := end
		for start > uaEnd && ms[start-1].rank == ms[end-1].rank && ms[start-1].ctx == ms[end-1].ctx {
			start--
		}
		for j := start; j < end; j++ {
			if ms[j].pseudo == pseudo {
				c.applyRule(pass, c.author, &ms[j], true, a)
			}
		}
		end = start
	}
	if pseudo == css.PseudoElementNone {
		c.applyInline(pass, true, a)
	}
	for j := 0; j < uaEnd; j++ {
		if ms[j].pseudo == pseudo {
			c.applyRule(pass, c.ua, &ms[j], true, a)
		}
	}
	if pass == passLate && a.ntrans > 0 {
		a.ext().Trans = a.text(transText(a.trans[:a.ntrans]))
	}
	if c.author != nil && (a.ntrans > 0 || c.trans[n] != nil) {
		c.transition(pass, n, pseudo, a)
	}
	a.ua = nil
}

func (c *computer) applyRule(pass int, sh *css.Sheet, m *match, important bool, a *applier) {
	r := sh.Rules.At(int(m.rule))
	decls := sh.Decls.Slice()[r.Decls : r.Decls+r.NDecls]
	for i := range decls {
		dc := &decls[i]
		if (dc.Important != 0) == important && (dc.Prop == css.PropCustom || pseudoProp(m.pseudo, Prop(dc.Prop))) {
			c.applyDecl(pass, sh.Mem, dc, m.origin, a)
		}
	}
}

func (c *computer) applyInline(pass int, important bool, a *applier) {
	decls := c.inline.Slice()
	for i := range decls {
		dc := &decls[i]
		if (dc.Important != 0) == important {
			c.applyDecl(pass, c.mem, dc, originAuthor, a)
		}
	}
}

func early(p Prop) bool {
	switch p {
	case pFontSize, pFont, pColor, pFontFamily, pAll, pDirection, pWritingMode, pColorScheme, pMathDepth:
		return true
	}
	return false
}

// Global keywords.
const (
	kwNone = iota
	kwInherit
	kwInitial
	kwUnset
	kwRevert
)

func globalKeyword(mem *pagemem.Memory, t []css.Token) int {
	r := reader{mem: mem, t: t}
	w, ok := r.ident()
	if !ok || !r.done() {
		return kwNone
	}
	switch {
	case equalFold(w, "inherit"):
		return kwInherit
	case equalFold(w, "initial"):
		return kwInitial
	case equalFold(w, "unset"):
		return kwUnset
	case equalFold(w, "revert"), equalFold(w, "revert-layer"):
		return kwRevert
	}
	return kwNone
}

func (c *computer) applyDecl(pass int, mem *pagemem.Memory, dc *css.Decl, origin uint8, a *applier) {
	p := Prop(dc.Prop)
	if dc.Prop == css.PropCustom {
		if pass == passCustom {
			c.declareCustom(dc)
		}
		return
	}
	if p&propLogical != 0 {
		p = logical(p, a.wm, a.rtl)
	}
	switch pass {
	case passCustom:
		return
	case passZoom:
		if p != pZoom {
			return
		}
	case passEarly, passLine:
		if !inPass(pass, p) && !isAnimProp(p) {
			return
		}
	}
	toks := css.TokensAt(mem, dc.Toks, dc.N)
	kw := kwNone
	if dc.Var != 0 {
		mark := c.subst.Len()
		c.keepAttr = p == pContent
		ok := c.substitute(mem, toks, 0)
		c.keepAttr = false
		if ok {
			toks = c.subst.Slice()[mark:]
			mem = c.mem
		} else {
			kw = kwUnset // invalid at computed-value time
		}
	}
	if kw == kwNone {
		kw = globalKeyword(mem, toks)
	}
	if kw == kwNone {
		if a.apply(p, mem, toks) {
			if pass == passLate {
				if p < numLonghands {
					c.authored.put(p, origin != originUA)
				} else {
					var buf [16]Prop
					for _, q := range longhands(p, &buf) {
						c.authored.put(q, origin != originUA)
					}
				}
			}
			return
		}
		if dc.Var == 0 {
			return
		}
		kw = kwUnset // invalid at computed-value time
	}
	if kw == kwRevert && origin == originUA {
		kw = kwUnset
	}
	var buf [16]Prop
	lh := longhands(p, &buf)
	if p == pAll {
		lh = buf[:0]
		for q := pDisplay; q < numLonghands; q++ {
			if q != pDirection && q != pUnicodeBidi {
				lh = append(lh, q)
			}
		}
	}
	for _, q := range lh {
		if p >= pMarginBlock && p <= pBorderInlineColor {
			q = logical(q, a.wm, a.rtl)
		}
		k := kw
		if k == kwUnset {
			k = kwInitial
			if inheritedProps[q] {
				k = kwInherit
			}
		}
		if pass == passLate {
			c.authored.put(q, origin != originUA && k != kwRevert)
		}
		switch k {
		case kwInherit:
			c.copyFrom(q, a, a.ps, a.ps.X(c.mem))
		case kwInitial:
			c.copyFrom(q, a, &c.initial, &initialExt)
		case kwRevert:
			if a.ua != nil {
				c.copyFrom(q, a, a.ua, a.uaX)
			}
		}
	}
}

// copyFrom sets longhand q from another style, keeping the applier's view
// of font-size and the generated-content values in step.
func (c *computer) copyFrom(q Prop, a *applier, src *Style, srcX *Ext) {
	if k := exactProp(q); k != 0 {
		e, ok := srcX.ExactColor(c.mem, k)
		a.putExact(k, e, ok)
	}
	switch q {
	case pFontSize:
		a.sizeKeyword = false
		a.sizeMath = false
	case pContent:
		a.content = tokens{}
	case pQuotes:
		a.quotes = tokens{}
	case pCounterReset:
		a.counterReset = tokens{}
	case pCounterIncrement:
		a.counterIncrement = tokens{}
	case pCounterSet:
		a.counterSet = tokens{}
	case pTextDecorationLine, pTextDecorationStyle:
		if src == a.ps {
			// inherit: the parent's own values become this element's.
			own := Style{Deco: srcX.DecoOwn}
			copyProp(q, a.s, &own)
			return
		}
	}
	copyProp(q, a.s, src)
	if copyExt(q, a.x, srcX) {
		a.xset = true
	}
	if src == a.ps && a.zoom != a.pzoom && a.pzoom != 0 {
		a.rezoomProp(q, a.zoom/a.pzoom)
	}
	switch q {
	case pFontKerning, pFontVariantLigatures, pFontFeatureSettings:
		a.setFontVariants(a.s.Caps, a.x.Paint.Ligatures, a.x.Paint.Kerning, a.x.Paint.Features)
	case pFontVariantNumeric, pFontVariantEastAsian, pFontVariantAlternates, pFontVariantPosition, pFontVariantEmoji:
		a.fontFeat()
	}
}

// inlineDecls parses the declarations of element n's style attribute
// into c.inline.
func (c *computer) inlineDecls(n dom.Ref) {
	c.inline.Truncate(0)
	c.zoomInline = false
	c.toks.Truncate(0)
	d := c.doc
	attrs := d.Attrs(n)
	for i := range attrs {
		at := &attrs[i]
		if at.NS == dom.NSNone && string(d.AttrName(at)) == "style" {
			css.Tokenize(c.scratch, at.Value, at.ValueLen, &c.toks)
			css.ParseDecls(Props, c.mem, c.toks.Ref(), uint32(c.toks.Len()), &c.inline)
			for _, dc := range c.inline.Slice() {
				c.zoomInline = c.zoomInline || Prop(dc.Prop) == pZoom
			}
			return
		}
	}
}

// customProps resolves the custom properties declared on n, or its
// pseudo-element pseudo, and pushes them onto the variable scope.
func (c *computer) customProps(n dom.Ref, pseudo uint8) {
	c.pend.Truncate(0)
	a := applier{s: &c.tmp, ps: &c.tmp, x: &c.tmpX}
	c.run(passCustom, n, pseudo, &a)
	for i := 0; i < c.pend.Len(); i++ {
		c.resolvePending(i)
	}
	c.pend.Truncate(0)
}

// declareCustom records the winning declaration of a custom property (later
// calls win: they come in cascade order).
func (c *computer) declareCustom(dc *css.Decl) {
	ps := c.pend.Slice()
	for i := range ps {
		p := &ps[i]
		if p.decl.Hash == dc.Hash && p.decl.NameLen == dc.NameLen &&
			string(c.declName(&p.decl)) == string(c.declName(dc)) {
			p.decl = *dc
			return
		}
	}
	c.pend.Push(pending{decl: *dc})
}

func (c *computer) declName(dc *css.Decl) []byte { return c.mem.Slice(dc.Name, dc.NameLen) }

// resolvePending computes a custom property's value, substituting var()
// references; a reference cycle makes every property in it invalid.
func (c *computer) resolvePending(i int) bool {
	p := c.pend.At(i)
	switch p.state {
	case 1:
		return false
	case 2:
		return c.vars.At(int(p.entry)).invalid == 0
	}
	p.state = 1
	dc := p.decl
	toks := css.TokensAt(c.mem, dc.Toks, dc.N)
	e := varEntry{hash: dc.Hash, name: dc.Name, nameLen: dc.NameLen}
	switch globalKeyword(c.mem, toks) {
	case kwInitial:
		e.invalid = 1
	case kwInherit, kwUnset, kwRevert:
		if pe := c.lookupScope(c.declName(&dc), dc.Hash); pe != nil {
			e.toks, e.n, e.invalid = pe.toks, pe.n, pe.invalid
		} else {
			e.invalid = 1
		}
	default:
		mark := c.subst.Len()
		ok := true
		if dc.Var != 0 {
			ok = c.substitute(c.mem, toks, 0)
			toks = c.subst.Slice()[mark:]
		}
		if ok && dc.Var != 0 {
			// A CSS-wide keyword that came from a fallback acts as one.
			switch globalKeyword(c.mem, toks) {
			case kwInitial:
				ok = false
			case kwInherit, kwUnset, kwRevert:
				if pe := c.lookupScope(c.declName(&dc), dc.Hash); pe != nil {
					c.subst.Truncate(mark)
					p = c.pend.At(i)
					p.state = 2
					e.toks, e.n, e.invalid = pe.toks, pe.n, pe.invalid
					c.pushVar(e)
					p.entry = uint32(c.vars.Len() - 1)
					return e.invalid == 0
				}
				ok = false
			}
		}
		if ok {
			start := c.varToks.Len()
			c.varToks.AppendSlice(toks)
			e.n = uint32(c.varToks.Len() - start)
			e.toks = c.varToks.Ref() + uint32(start)*uint32(unsafe.Sizeof(css.Token{}))
		} else {
			e.invalid = 1
		}
		c.subst.Truncate(mark)
	}
	p = c.pend.At(i)
	if p.state != 1 {
		e.invalid = 1 // part of a cycle found deeper
	}
	if rp := c.registered(c.declName(&dc), dc.Hash); rp != nil {
		switch kw := globalKeyword(c.mem, css.TokensAt(c.mem, dc.Toks, dc.N)); {
		case kw == kwInitial:
			e = rp.init
		case kw == kwInherit:
		case e.invalid != 0 || kw == kwUnset || kw == kwRevert ||
			!c.syntaxMatch(c.syntaxText(c.author, rp.syntax), css.TokensAt(c.mem, e.toks, e.n)):
			e = c.unsetValue(rp)
		}
		e.hash, e.name, e.nameLen = dc.Hash, dc.Name, dc.NameLen
		p = c.pend.At(i)
	}
	p.state = 2
	c.pushVar(e)
	p.entry = uint32(c.vars.Len() - 1)
	return e.invalid == 0
}

// lookupScope finds an inherited custom property.
func (c *computer) lookupScope(name []byte, h uint32) *varEntry {
	vs := c.vars.Slice()
	for i := len(vs) - 1; i >= 0; i-- {
		v := &vs[i]
		if v.hash == h && v.nameLen == uint32(len(name)) && string(c.mem.Slice(v.name, v.nameLen)) == string(name) {
			return v
		}
	}
	return nil
}

// lookupVar finds the value of var(name): the element's own declaration
// (resolved on demand) or an inherited one.
func (c *computer) lookupVar(name []byte, h uint32) (*varEntry, bool) {
	for i := 0; i < c.pend.Len(); i++ {
		p := c.pend.At(i)
		if p.decl.Hash == h && p.decl.NameLen == uint32(len(name)) && string(c.declName(&p.decl)) == string(name) {
			if !c.resolvePending(i) {
				if p := c.pend.At(i); p.state == 1 {
					p.state = 3 // mark the cycle
				}
				return nil, false
			}
			return c.vars.At(int(c.pend.At(i).entry)), true
		}
	}
	rp := c.registered(name, h)
	if rp != nil && !rp.inherits {
		vs := c.vars.Slice()
		for i := len(vs) - 1; i >= c.ownVars; i-- {
			if v := &vs[i]; v.hash == h && v.nameLen == uint32(len(name)) && string(c.mem.Slice(v.name, v.nameLen)) == string(name) {
				return v, v.invalid == 0
			}
		}
		return &rp.init, rp.init.invalid == 0
	}
	v := c.lookupScope(name, h)
	if (v == nil || v.invalid != 0) && rp != nil {
		return &rp.init, rp.init.invalid == 0
	}
	return v, v != nil && v.invalid == 0
}

const maxSubstDepth = 32

// substitute appends toks to c.subst with every var() replaced. It reports
// false if a reference is invalid and has no fallback.
func (c *computer) substitute(mem *pagemem.Memory, toks []css.Token, depth int) bool {
	if depth > maxSubstDepth || c.subst.Len() > 1<<20 {
		return false
	}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.Kind == css.EOF {
			break
		}
		if t.Kind == css.Function && !c.keepAttr && equalFold(css.Text(mem, &t), "attr") {
			end := matching(toks, i)
			if !c.attrFunc(mem, toks[i+1:end], depth) {
				return false
			}
			i = end
			continue
		}
		if t.Kind != css.Function || !equalFold(css.Text(mem, &t), "var") && !equalFold(css.Text(mem, &t), "env") {
			c.subst.Push(t)
			continue
		}
		isEnv := equalFold(css.Text(mem, &t), "env")
		end := matching(toks, i)
		args := toks[i+1 : end]
		i = end
		// The name, then an optional fallback after the first top-level
		// comma. A name that isn't a custom property name is an invalid
		// reference.
		comma := len(args)
		for k := 0; k < len(args); k++ {
			if args[k].Kind == css.Comma {
				comma = k
				break
			}
			if k2 := matching(args, k); args[k].Kind == css.Function || args[k].Kind == css.LParen ||
				args[k].Kind == css.LBracket || args[k].Kind == css.LBrace {
				k = k2
			}
		}
		var name []byte
		valid := false
		j := 0
		for j < comma && args[j].Kind == css.Whitespace {
			j++
		}
		if j < comma && args[j].Kind == css.Ident {
			name = css.Text(mem, &args[j])
			j++
			for j < comma && args[j].Kind == css.Whitespace {
				j++
			}
			valid = j == comma && (isEnv || len(name) > 2 && name[0] == '-' && name[1] == '-')
		}
		var fallback []css.Token
		hasFallback := comma < len(args)
		if hasFallback {
			fallback = args[comma+1:]
		}
		if !valid {
			if !hasFallback || !c.substitute(mem, fallback, depth+1) {
				return false
			}
			continue
		}
		if !isEnv {
			if v, ok := c.lookupVar(name, css.HashExact(name)); ok {
				if !c.substitute(c.mem, css.TokensAt(c.mem, v.toks, v.n), depth+1) {
					return false
				}
				continue
			}
		}
		if !hasFallback || !c.substitute(mem, fallback, depth+1) {
			return false
		}
	}
	return true
}

// counterOps applies counter-reset, counter-increment and counter-set.
func (c *computer) counterOps(n dom.Ref, a *applier) {
	parent := c.doc.Parent(n)
	l := a.lengths(a.emSize())
	each := func(t tokens, def int32, op int) {
		if t.mem == nil {
			return
		}
		r := reader{mem: t.mem, t: t.t}
		for !r.done() {
			w, ok := r.ident()
			if !ok {
				return
			}
			v := def
			if x, _, ok := l.integer(&r); ok {
				v = int32(max(-1<<31, min(x, 1<<31-1)))
			}
			c.counterOp(t.mem, w, v, op, parent)
		}
	}
	each(a.counterReset, 0, 0)
	each(a.counterIncrement, 1, 1)
	each(a.counterSet, 0, 2)
}

func (c *computer) counterOp(mem *pagemem.Memory, name []byte, v int32, op int, parent dom.Ref) {
	if equalFold(name, "none") {
		return
	}
	h := css.HashExact(name)
	cs := c.counters.Slice()
	idx := -1
	for i := len(cs) - 1; i >= 0; i-- {
		if cs[i].hash == h && c.counterName(&cs[i]) == string(name) {
			idx = i
			break
		}
	}
	if op == 0 || idx < 0 {
		if idx >= 0 && op == 0 && cs[idx].parent == parent {
			cs[idx].value = v // a sibling's counter of that name is replaced
			return
		}
		ref := c.scratch.Bytes(name)
		start := int32(0)
		if op == 0 {
			start = v
		}
		c.counters.Push(counter{hash: h, name: ref, nameLen: uint32(len(name)), value: start, parent: parent})
		idx = c.counters.Len() - 1
		if op == 0 {
			return
		}
	}
	ct := c.counters.At(idx)
	if op == 1 {
		ct.value += v
	} else {
		ct.value = v
	}
}

func (c *computer) counterName(ct *counter) string {
	b := c.mem.Slice(ct.name, ct.nameLen)
	return unsafe.String(&b[0], len(b))
}

var (
	beforeName = []byte("::before")
	afterName  = []byte("::after")
)

var backdropName = []byte("::backdrop")

// pseudo computes a ::before or ::after pseudo-element of n and returns its
// node (with a text child for its content), or 0 if it generates no box.
func (c *computer) pseudo(n dom.Ref, es *Style, eref pagemem.Ref, kind uint8, f *frame) dom.Ref {
	found := false
	for i := range c.matched.Slice() {
		if m := c.matched.At(i); m.pseudo == kind && c.styles(m) {
			found = true
			break
		}
	}
	if !found {
		return 0
	}
	c.cascade(n, es, kind, f)
	s, a := &c.out, &c.app
	if s.Display == DisplayNone || a.content.mem == nil {
		return 0
	}
	r := reader{mem: a.content.mem, t: a.content.t}
	if r.keyword("none") || r.keyword("normal") {
		return 0
	}
	if a.quotes.mem != nil {
		f.quotes = a.quotes
	}
	c.counterOps(n, a)
	c.text.Truncate(0)
	c.content(n, a.content, f)
	name := beforeName
	if kind == css.PseudoAfter {
		name = afterName
	}
	return c.pseudoNode(n, kind, name, c.intern(s))
}

// content builds the text of a content value into c.text.
func (c *computer) content(n dom.Ref, v tokens, f *frame) {
	d := c.doc
	r := reader{mem: v.mem, t: v.t}
	for !r.done() {
		t := r.peek()
		switch t.Kind {
		case css.String:
			c.text.AppendSlice(r.text(t))
			r.i++
		case css.URL:
			r.i++
		case css.Delim:
			return // the alternative text after "/"
		case css.Ident:
			w := r.text(t)
			r.i++
			switch {
			case equalFold(w, "open-quote"):
				c.text.AppendSlice(c.quote(f, c.quotes, true))
				c.quotes++
			case equalFold(w, "close-quote"):
				if c.quotes > 0 {
					c.quotes--
					c.text.AppendSlice(c.quote(f, c.quotes, false))
				}
			case equalFold(w, "no-open-quote"):
				c.quotes++
			case equalFold(w, "no-close-quote"):
				if c.quotes > 0 {
					c.quotes--
				}
			}
		case css.Function:
			name, args, _ := r.function()
			switch {
			case equalFold(name, "attr"):
				an, _ := args.ident()
				var lb [64]byte
				if len(an) <= len(lb) {
					if val, ok := d.Attr(n, string(lowerBytes(lb[:], an))); ok {
						c.text.AppendSlice(val)
						continue
					}
				}
				for !args.done() && args.peek().Kind != css.Comma {
					args.i++
				}
				if args.comma() {
					if t := args.peek(); t != nil && t.Kind == css.String {
						c.text.AppendSlice(args.text(t))
					}
				}
			case equalFold(name, "counter"), equalFold(name, "counters"):
				cn, _ := args.ident()
				var sep []byte
				all := equalFold(name, "counters")
				if all {
					if !args.comma() {
						continue
					}
					st := args.peek()
					if st == nil || st.Kind != css.String {
						continue
					}
					sep = args.text(st)
					args.i++
				}
				list := ListDecimal
				if args.comma() {
					if l, ok := listStyleType(&args, &c.cs); ok {
						list = l
					}
				}
				if c.marker && string(cn) == "list-item" {
					c.text.Push(MarkerList)
					c.text.Push(byte(list))
					continue
				}
				c.counterText(cn, sep, all, list)
			}
		default:
			r.i++
		}
	}
}

// quote is the open or close quote for nesting depth k.
func (c *computer) quote(f *frame, k int, open bool) []byte {
	if f.quotes.mem != nil {
		r := reader{mem: f.quotes.mem, t: f.quotes.t}
		if r.keyword("none") {
			return nil
		}
		r.i = 0
		if !r.keyword("auto") && !r.keyword("match-parent") {
			r.i = 0
			var pairs [2][]byte
			var strs [32][]byte
			n := 0
			for !r.done() && n < len(strs) {
				strs[n] = r.text(r.peek())
				r.i++
				n++
			}
			if n >= 2 {
				p := min(k, n/2-1)
				pairs[0], pairs[1] = strs[2*p], strs[2*p+1]
				if open {
					return pairs[0]
				}
				return pairs[1]
			}
			return nil
		}
	}
	const q = "“”‘’"
	off := 0
	if k > 0 {
		off = 6
	}
	if !open {
		off += 3
	}
	return unsafe.Slice(unsafe.StringData(q[off:]), 3)
}

// counterText formats the innermost instance of a counter (or with all, the
// instances in scope outermost first, joined by sep).
func (c *computer) counterText(name, sep []byte, all bool, list ListStyle) {
	h := css.HashExact(name)
	cs := c.counters.Slice()
	found := false
	if all {
		first := true
		for i := range cs {
			if cs[i].hash == h && c.counterName(&cs[i]) == string(name) {
				if !first {
					c.text.AppendSlice(sep)
				}
				first = false
				c.format(cs[i].value, list)
				found = true
			}
		}
	} else {
		for i := len(cs) - 1; i >= 0; i-- {
			if cs[i].hash == h && c.counterName(&cs[i]) == string(name) {
				c.format(cs[i].value, list)
				found = true
				break
			}
		}
	}
	if !found {
		c.format(0, list)
	}
}

func (c *computer) format(v int32, list ListStyle) {
	var buf [counterLimit]byte
	c.text.AppendSlice(CounterText(c.mem, c.cs.tab, list, int(v), buf[:0]))
}

// metaScheme is the color scheme the first <meta name=color-scheme> with a
// valid content gives the root element.
func metaScheme(d *dom.Document) uint8 {
	for n := d.FirstChild(d.Root); n != 0; {
		if d.IsHTML(n, dom.TagMeta) {
			name, _ := d.Attr(n, "name")
			if v, ok := d.Attr(n, "content"); ok && equalFold(trimSpace(name), "color-scheme") {
				if sc, ok := schemeWords(v); ok {
					return sc
				}
			}
		}
		if f := d.FirstChild(n); f != 0 {
			n = f
			continue
		}
		for n != 0 && d.Next(n) == 0 {
			if n = d.Parent(n); n == d.Root {
				n = 0
			}
		}
		if n != 0 {
			n = d.Next(n)
		}
	}
	return SchemeLight
}

// schemeWords reads a color-scheme meta content: normal, or a list of
// schemes as color-scheme takes.
func schemeWords(v []byte) (uint8, bool) {
	light, dark, n := false, false, 0
	for i := 0; i < len(v); {
		for i < len(v) && isSpaceByte(v[i]) {
			i++
		}
		j := i
		for j < len(v) && !isSpaceByte(v[j]) {
			j++
		}
		if j == i {
			break
		}
		switch w := v[i:j]; {
		case equalFold(w, "normal"):
			if n > 0 {
				return 0, false
			}
		case equalFold(w, "light"):
			light = true
		case equalFold(w, "dark"):
			dark = true
		}
		n++
		i = j
	}
	if dark && !light {
		return SchemeDark, true
	}
	return SchemeLight, n > 0
}

// mathScale is what font-size: math scales its parent's size by when
// math-depth goes from a to b: 0.71 for each level deeper, as Blink scales
// it for a font with no MATH table.
func mathScale(a, b int8, u FontUnits) float32 {
	if a == b {
		return 1
	}
	inv := b < a
	if inv {
		a, b = b, a
	}
	const down = float32(0.71)
	exp := int(b) - int(a)
	f := float32(1)
	if u.Math {
		sd, ssd := u.ScriptDown, u.ScriptScriptDown
		if sd == 0 {
			sd = down
		}
		if ssd == 0 {
			ssd = down * down
		}
		switch {
		case a <= 0 && b >= 2:
			f *= ssd
			exp -= 2
		case a == 1:
			f *= ssd / sd
			exp--
		case b == 1:
			f *= sd
			exp--
		}
	}
	f = float32(float64(f) * math.Pow(float64(down), float64(exp)))
	if inv {
		return 1 / f
	}
	return f
}

// mathHints applies the presentation attributes of MathML element n.
func (c *computer) mathHints(pass int, n dom.Ref, a *applier) {
	d := c.doc
	if pass == passLate {
		c.mathLengths(n, a)
	}
	attrs := d.Attrs(n)
	for i := range attrs {
		at := &attrs[i]
		if at.NS != dom.NSNone {
			continue
		}
		v := d.AttrValue(at)
		var p Prop
		switch string(d.AttrName(at)) {
		case "dir":
			if !equalFold(v, "ltr") && !equalFold(v, "rtl") {
				continue
			}
			p = pDirection
		case "mathsize":
			if equalFold(v, "medium") || equalFold(v, "smaller") || equalFold(v, "larger") || equalFold(v, "math") ||
				hasSuffixFold(v, "large") || hasSuffixFold(v, "small") {
				continue
			}
			p = pFontSize
		case "mathcolor":
			p = pColor
		case "mathbackground":
			p = pBackgroundColor
		case "scriptlevel":
			if dp, ok := scriptLevel(v, a.ps.MathDepth); ok {
				a.s.MathDepth = dp
			}
			continue
		case "displaystyle":
			switch {
			case equalFold(v, "true"):
				a.s.Math &^= MathCompact
			case equalFold(v, "false"):
				a.s.Math |= MathCompact
			}
			continue
		case "mathvariant":
			if equalFold(v, "normal") && d.Tag(n) == dom.TagMi {
				a.s.TextTransform = TransformNone
			}
			continue
		default:
			continue
		}
		if !inPass(pass, p) {
			continue
		}
		toks, mark := c.attrTokens(at)
		if len(toks) > 0 {
			a.apply(p, c.mem, toks)
		}
		c.atoks.Truncate(mark)
	}
}

// mathLengths sets the lengths the attributes of MathML element n give: an
// operator's spacing and sizes, which may be percentages, and mpadded's and
// mspace's dimensions, which may not, and only voffset below zero.
func (c *computer) mathLengths(n dom.Ref, a *applier) {
	d := c.doc
	attrs := d.Attrs(n)
	get := func(name string, pct, neg bool) (v float32, isPct, ok bool) {
		var at *dom.Attr
		for i := range attrs {
			if attrs[i].NS == dom.NSNone && string(d.AttrName(&attrs[i])) == name {
				at = &attrs[i]
				break
			}
		}
		if at == nil {
			return 0, false, false
		}
		toks, mark := c.attrTokens(at)
		defer c.atoks.Truncate(mark)
		r := reader{mem: c.mem, t: toks}
		l := a.lengths(a.emSize())
		v, isPct, ok = l.length(&r)
		if !ok || !r.end() || isPct && !pct || v < 0 && !neg {
			return 0, false, false
		}
		if isPct {
			v /= 100
		}
		return v, isPct, true
	}
	set := func(i int, name string, pct, neg bool) {
		if v, isPct, ok := get(name, pct, neg); ok {
			x := a.ext()
			x.MathLen[i] = v
			x.MathPct &^= 1 << i
			if isPct {
				x.MathPct |= 1 << i
			}
		}
	}
	switch string(d.Name(n)) {
	case "mo":
		set(MathLSpace, "lspace", true, true)
		set(MathRSpace, "rspace", true, true)
		set(MathMinSize, "minsize", true, true)
		set(MathMaxSize, "maxsize", true, true)
	case "mfrac":
		set(MathThickness, "linethickness", true, true)
	case "mpadded":
		if w, _, ok := get("width", false, false); ok {
			a.setSize(pWidth, SlotWidth, w, false, false, lenPct{})
		}
		set(MathHeight, "height", false, false)
		set(MathDepth, "depth", false, false)
		set(MathLSpace, "lspace", false, false)
		set(MathVOffset, "voffset", false, true)
	case "mspace":
		if w, _, ok := get("width", false, false); ok {
			a.setSize(pWidth, SlotWidth, w, false, false, lenPct{})
		}
		h, _, hok := get("height", false, false)
		dp, _, dok := get("depth", false, false)
		if hok || dok {
			a.setSize(pHeight, SlotHeight, h+dp, false, false, lenPct{})
		}
		set(MathHeight, "height", false, false)
	}
}

// scriptLevel is the math-depth a scriptlevel attribute v sets, from the
// parent's depth pd. As in Blink, a signed value is valid if its last
// character is a digit, and then adds itself.
func scriptLevel(v []byte, pd int8) (int8, bool) {
	if len(v) == 0 {
		return 0, false
	}
	add := v[0] == '+' || v[0] == '-'
	digits := v
	if add {
		digits = v[len(v)-1:]
	}
	n := 0
	for _, b := range digits {
		if b < '0' || b > '9' {
			return 0, false
		}
		n = min(n*10+int(b-'0'), 1<<20)
	}
	if add {
		n = 0
		for _, b := range v[1:] {
			if b < '0' || b > '9' {
				return 0, false
			}
			n = min(n*10+int(b-'0'), 1<<20)
		}
		if v[0] == '-' {
			n = -n
		}
		n += int(pd)
	}
	return int8(max(min(n, math.MaxInt8), math.MinInt8)), true
}

func hasSuffixFold(v []byte, suf string) bool {
	return len(v) >= len(suf) && equalFold(v[len(v)-len(suf):], suf)
}

// cut64 is v cut toward zero to a 64th, as Blink's LayoutUnit takes a
// length.
func cut64(v float32) float32 { return float32(math.Trunc(float64(v)*64) / 64) }

// adjustOverflow resolves an overflow pair as Blink adjusts it: beside an
// axis that scrolls, visible computes to auto and clip to hidden; a table
// takes only hidden, on both axes, or else visible.
func adjustOverflow(s *Style) {
	x, y := s.OverflowX(), s.OverflowY()
	plain := func(v uint8) bool { return v == OverflowVisible || v == OverflowClip }
	scrolls := func(v uint8) uint8 {
		switch v {
		case OverflowVisible:
			return OverflowAuto
		case OverflowClip:
			return OverflowHidden
		}
		return v
	}
	switch {
	case plain(x) && plain(y):
		return
	case s.Display == DisplayTable || s.Display == DisplayInlineTable:
		if x != OverflowHidden || y != OverflowHidden {
			x, y = OverflowVisible, OverflowVisible
		}
	case !plain(y):
		x = scrolls(x)
	default:
		y = scrolls(y)
	}
	s.Overflow = s.Overflow&(GutterBottom|GutterSide) | x | y<<4
}

// UnitPx is the size in px of CSS length unit u, in any case, for an
// element of style s in a document whose root element's style is root,
// as the last Compute resolved them; false for a container unit or no
// length unit.
func (k *Computer) UnitPx(s, root *Style, u string) (float64, bool) {
	c := &k.c
	if len(u) >= 2 && (u[0] == 'c' || u[0] == 'C') && (u[1] == 'q' || u[1] == 'Q') {
		return 0, false
	}
	a := applier{families: c.env.Families, builtin: c.env.Builtin}
	fu := a.units(s.Face, s.Gen)
	l := lengths{em: s.Size, rem: root.Size, vw: c.env.Width, vh: c.env.Height, vertical: s.Vertical(),
		ex: fu.Ex, ch: fu.Ch, cap: fu.Cap, ic: fu.Ic, lh: lineHeight(s, fu), root: a.rootUnits(root)}
	return l.unit([]byte(u))
}
