package style

import (
	"slices"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// MatchCache keeps the rules each element of a document matched from one
// Compute to the next, while what they match against is unchanged for
// them: the element focused, the viewport and the query containers'
// sizes for all, and for each the hover and active states its selectors
// read and what changed in the tree that they read about it, its
// relatives or its text. The style sheets are the caller's to watch: it
// calls Reset when they change.
type MatchCache struct {
	arena *pagemem.Arena
	key   matchKey
	// seen is the document's Version the cache holds the matches of.
	seen  uint64
	slots pagemem.Vec[matchSlot]
	used  int
	ms    pagemem.Vec[match]
	// live is how many of ms the slots hold, the rest being the matches
	// of elements dropped or stored again since the last rebuild.
	live int
	// anchors are the elements :has() arguments were matched from, each
	// with the elements whose matches read them, a list in readers;
	// lost is set once they did not fit.
	anchors     pagemem.Vec[hasAnchor]
	anchorsUsed int
	readers     pagemem.Vec[hasReader]
	lost        bool
	// states are the elements whose hover or active state matching read,
	// each with the elements whose matches read it, a list in readers;
	// statesLost is set once they did not fit. hover and active are the
	// document's when c last matched it, and skipped is set when its last
	// Compute matched without c.
	states        pagemem.Vec[stateAnchor]
	statesUsed    int
	statesLost    bool
	hover, active dom.Ref
	skipped       bool
	// grew is a sheet given more sources since (see Added).
	grew                 *css.Sheet
	grewFrom, grewLayers int
}

// hasAnchor is an element a :has() argument list was matched from and
// the first of its readers, as an index plus one into readers.
type hasAnchor struct {
	n     dom.Ref
	first uint32
	// sib is set when an argument matched from n starts with a sibling
	// combinator, deep when such an argument has another combinator.
	sib, deep bool
}

type hasReader struct {
	n    dom.Ref
	next uint32
}

// stateAnchor is an element whose state matching read, which of its
// states (readHover, readActive), and the first of the elements whose
// matches read them, as an index plus one into readers.
type stateAnchor struct {
	n     dom.Ref
	first uint32
	reads uint8
}

const (
	readHover = 1 << iota
	readActive
)

type matchKey struct {
	doc                   *dom.Document
	focus, target         dom.Ref
	focused, focusVisible bool
	blurred               bool
	width, height         float32
	containers            uint64
}

// matchSlot is an element's rules, ms[from:from+count], and whether
// matching them read its position, by origin. A slot whose from is
// dropped holds no rules but keeps its place in the table.
type matchSlot struct {
	n           dom.Ref
	from, count uint32
	positional  uint32
}

const dropped = ^uint32(0)

// Init makes c an empty cache keeping its records in a, which it resets
// at will.
func (c *MatchCache) Init(a *pagemem.Arena) { *c = MatchCache{arena: a} }

// Reset empties c.
func (c *MatchCache) Reset() {
	if c.arena != nil {
		c.arena.Reset()
	}
	*c = MatchCache{arena: c.arena}
}

// Added notes that sh, matched with before, was given more sources, its
// rules from index from on new and layers the cascade layers it had.
func (c *MatchCache) Added(sh *css.Sheet, from, layers int) {
	if c.grew == nil {
		c.grew, c.grewFrom, c.grewLayers = sh, from, layers
	} else if c.grew != sh {
		c.Reset()
	}
}

// dropAdded drops the rules of the elements the rules Added noted may
// match, as Blink invalidates a new sheet's rules by their subjects, and
// reports whether it could: it cannot if any element may match them or
// the cascade layers that order the rules kept changed. Of a rule whose
// subject names no id, class, attribute or tag, only the document element
// may match one with :root, and only an element under one carrying the
// ids, classes and tags its ancestor compounds name may match another.
func (c *MatchCache) dropAdded(d *dom.Document) bool {
	sh, from := c.grew, c.grewFrom
	if sh == nil {
		return true
	}
	c.grew = nil
	if sh.Layers.Len() != c.grewLayers {
		return false
	}
	u := sh.Universal()
	k := len(u)
	for k > 0 && int(u[k-1].Rule) >= from {
		k--
	}
	root := false
	var hashes, needs [31]uint32
	nh, nn := 0, 0
	for _, e := range u[k:] {
		switch {
		case sh.RootOnly(int(e.Rule)):
			root = true
		case e.Anc[0] != 0 && nn < len(needs):
			var need uint32
			for _, h := range e.Anc {
				if h == 0 {
					break
				}
				j := slices.Index(hashes[:nh], h)
				if j < 0 {
					if nh == len(hashes) {
						return false
					}
					j, nh = nh, nh+1
					hashes[j] = h
				}
				need |= 1 << j
			}
			needs[nn], nn = need, nn+1
		default:
			return false
		}
	}
	var under map[dom.Ref]uint32
	if nn > 0 {
		under = make(map[dom.Ref]uint32, c.used)
	}
	slots := c.slots.Slice()
	for i := range slots {
		s := &slots[i]
		if s.n == 0 || s.from == dropped {
			continue
		}
		added := root && d.Parent(s.n) == d.Root
		eachBucket(d, sh, s.n, func(list []css.Entry) {
			added = added || len(list) > 0 && int(list[len(list)-1].Rule) >= from
		})
		if !added && nn > 0 {
			m := carried(d, d.Parent(s.n), hashes[:nh], under)
			for _, need := range needs[:nn] {
				added = added || m&need == need
			}
		}
		if added {
			c.live -= int(s.count)
			s.from, s.count = dropped, 0
		}
	}
	return true
}

// carried is the set of hashes, as bits, that n and its ancestors carry,
// every bit if n is not in the document's tree; under keeps those found.
func carried(d *dom.Document, n dom.Ref, hashes []uint32, under map[dom.Ref]uint32) uint32 {
	switch {
	case n == d.Root:
		return 0
	case n == 0 || !d.IsElement(n):
		return ^uint32(0)
	}
	if m, ok := under[n]; ok {
		return m
	}
	m := carried(d, d.Parent(n), hashes, under)
	if m != ^uint32(0) {
		elementHashes(d, n, func(h uint32) {
			if j := slices.Index(hashes, h); j >= 0 {
				m |= 1 << j
			}
		})
	}
	under[n] = m
	return m
}

// Seen is the Version of the document c last matched, which it needs
// the changes after of.
func (c *MatchCache) Seen() uint64 { return c.seen }

// begin readies c for styling d at viewport w by h, focus matched as
// focused, with sheets, dropping the rules of the elements whose matches
// what changed since may change, or emptying it if that may be any:
// containers identifies the query containers' sizes.
func (c *MatchCache) begin(d *dom.Document, w, h float32, containers uint64, focus dom.Ref, sheets []*css.Sheet) {
	k := matchKey{d, focus, d.Target, d.Focused, d.FocusVisible, d.Blurred, w, h, containers}
	c.skipped = false
	if k == c.key && c.slots.Cap() > 0 && d.MatchVersion() <= c.seen && c.dropStates(d) && c.invalidate(d, sheets) && c.dropAdded(d) {
		c.seen = d.Version()
		if c.ms.Len() > 2*c.live+rebuildSlack || 2*d.Nodes > c.slots.Len() {
			c.rebuild(d.Nodes)
		}
		return
	}
	c.Reset()
	c.key, c.seen = k, d.Version()
	c.hover, c.active = d.Hover, d.Active
	c.rebuild(d.Nodes)
}

// rebuildSlack is the matches a rebuild leaves room for beyond twice the
// live ones, and the garbage begin lets ms gather past them.
const rebuildSlack = 4096

// rebuild sizes c's table for a document of nodes nodes and keeps in it
// the rules of the elements it has, leaving behind those dropped or
// stored again, which a cache matched across many changes gathers.
func (c *MatchCache) rebuild(nodes int) {
	size := 64
	for size < 2*nodes {
		size *= 2
	}
	slots, ms := c.slots, c.ms
	live := 0
	for _, s := range slots.Slice() {
		if s.n != 0 && s.from != dropped {
			live += int(s.count)
		}
	}
	c.slots = pagemem.MakeVecAlone[matchSlot](c.arena, size)
	c.ms = pagemem.NewVecAlone[match](c.arena, max(2*live, rebuildSlack))
	c.used, c.live = 0, live
	old := ms.Slice()
	for _, s := range slots.Slice() {
		if s.n == 0 || s.from == dropped {
			continue
		}
		t := c.slot(s.n)
		*t = matchSlot{n: s.n, from: uint32(c.ms.Len()), count: s.count, positional: s.positional}
		c.ms.AppendSlice(old[s.from : s.from+s.count])
		c.used++
	}
	slots.Free()
	ms.Free()
}

// invalidate drops the rules of the elements whose matches the changes
// to d since c.seen may change, as sheets read them, and reports whether
// it could: it cannot if those may be any element's.
func (c *MatchCache) invalidate(d *dom.Document, sheets []*css.Sheet) bool {
	if d.Version() == c.seen {
		return true
	}
	var dir css.Reach
	for _, sh := range sheets {
		dir |= sh.DirReach()
	}
	changes := d.Changes()
	for i := range changes {
		ch := &changes[i]
		if ch.At <= c.seen {
			continue
		}
		if dir != 0 {
			from := ch.Node
			switch ch.Kind {
			case dom.ChangeDefined:
				from = 0
			case dom.ChangeAttr:
				from = 0
				if equalFold(d.ChangeName(ch), "dir") {
					from = d.Parent(ch.Node)
				}
			}
			n := autoDirOf(d, from)
			if dir&css.ReachHas != 0 && n != 0 && !c.dropHas(d, n, true) {
				return false
			}
			c.drop(d, n, dir&^css.ReachHas|css.ReachSubtree)
		}
		var r css.Reach
		switch ch.Kind {
		case dom.ChangeAttr:
			r = attrReach(d, ch, sheets)
		case dom.ChangeChildren:
			var kids css.Reach
			for _, sh := range sheets {
				k, self := sh.ChildrenReach()
				kids, r = kids|k, r|self
			}
			if kids&css.ReachAll != 0 || ch.Node == d.Root {
				return false
			}
			if (kids|r)&css.ReachHas != 0 && !c.dropChildHas(d, ch) {
				return false
			}
			kids &^= css.ReachHas
			r &^= css.ReachHas
			c.drop(d, ch.Child, css.ReachSubtree)
			if kids&(css.ReachSubtree|css.ReachSiblings) != 0 {
				kids = css.ReachSubtree
			}
			if kids != 0 {
				for k := d.FirstChild(ch.Node); k != 0; k = d.Next(k) {
					c.drop(d, k, kids)
				}
			}
		case dom.ChangeText:
			for _, sh := range sheets {
				r |= sh.TextReach()
			}
		case dom.ChangeDefined:
			for _, sh := range sheets {
				r |= sh.DefinedReach()
			}
		}
		if r&css.ReachAll != 0 {
			return false
		}
		if r&css.ReachHas != 0 && !c.dropHas(d, ch.Node, false) {
			return false
		}
		c.drop(d, ch.Node, r&^css.ReachHas)
	}
	return true
}

// readsHas notes that the matches of element n read a :has() argument
// list matched from anchor, with sib and deep as css.Matcher.HasAnchor
// gives them.
func (c *MatchCache) readsHas(anchor, n dom.Ref, sib, deep bool) {
	if c.lost || c.slots.Cap() == 0 {
		return
	}
	if c.anchors.Cap() == 0 {
		c.anchors = pagemem.MakeVec[hasAnchor](c.arena, c.slots.Len())
	}
	if c.readers.Cap() == 0 {
		c.readers = pagemem.NewVec[hasReader](c.arena, 64)
	}
	a := c.anchor(anchor)
	if a.n == 0 {
		if 2*(c.anchorsUsed+1) > c.anchors.Len() {
			c.lost = true
			return
		}
		c.anchorsUsed++
		a.n = anchor
	}
	a.sib, a.deep = a.sib || sib, a.deep || deep
	rs := c.readers.Slice()
	for i, k := a.first, 0; i != 0 && k < 32; i, k = rs[i-1].next, k+1 {
		if rs[i-1].n == n {
			return
		}
	}
	first := a.first
	c.readers.Push(hasReader{n: n, next: first})
	c.anchor(anchor).first = uint32(c.readers.Len())
}

// anchor is anchor n's entry, or where it goes.
func (c *MatchCache) anchor(n dom.Ref) *hasAnchor {
	as := c.anchors.Slice()
	mask := uint32(len(as) - 1)
	for i := (uint32(n) >> 3) * 0x9e3779b1 & mask; ; i = (i + 1) & mask {
		if a := &as[i]; a.n == n || a.n == 0 {
			return a
		}
	}
}

// dropHas drops the rules of the elements whose matches read a :has()
// argument matched from an ancestor of n, or n itself if self; from an
// earlier sibling of n, one that starts with a sibling combinator; or
// from an earlier sibling of an ancestor, one that has another
// combinator besides. It reports whether it could: it cannot once the
// anchors were lost.
func (c *MatchCache) dropHas(d *dom.Document, n dom.Ref, self bool) bool {
	if c.lost {
		return false
	}
	if c.anchorsUsed == 0 {
		return true
	}
	for x := n; x != 0; x = d.Parent(x) {
		if x != n || self {
			c.dropReaders(x, anyRead)
		}
		need := deepRead
		if x == n {
			need = sibRead
		}
		for p := d.Prev(x); p != 0; p = d.Prev(p) {
			c.dropReaders(p, need)
		}
	}
	return true
}

// Which of an anchor's arguments dropReaders drops the readers of.
const (
	anyRead = iota
	sibRead
	deepRead
)

// dropChildHas is dropHas for change ch to an element's children: from
// the child put in, or for one taken out from the element, each child it
// has left being an earlier sibling the child may have had.
func (c *MatchCache) dropChildHas(d *dom.Document, ch *dom.Change) bool {
	if d.Parent(ch.Child) == ch.Node {
		return c.dropHas(d, ch.Child, true)
	}
	if !c.lost && c.anchorsUsed > 0 {
		for k := d.FirstChild(ch.Node); k != 0; k = d.Next(k) {
			c.dropReaders(k, sibRead)
		}
	}
	return c.dropHas(d, ch.Node, true)
}

// dropReaders drops the rules of the elements whose matches read a
// :has() argument list matched from anchor, if it has one of the
// arguments need names.
func (c *MatchCache) dropReaders(anchor dom.Ref, need int) {
	a := c.anchor(anchor)
	if a.n != anchor || need == sibRead && !a.sib || need == deepRead && !a.deep {
		return
	}
	rs := c.readers.Slice()
	for i := a.first; i != 0; i = rs[i-1].next {
		c.dropOne(rs[i-1].n)
	}
}

// readsState notes that the matches of element n read the hover state of
// element e, or with op css.PseudoActive its active state.
func (c *MatchCache) readsState(e, n dom.Ref, op uint8) {
	if c.statesLost || c.slots.Cap() == 0 {
		return
	}
	if c.states.Cap() == 0 {
		c.states = pagemem.MakeVec[stateAnchor](c.arena, c.slots.Len())
	}
	if c.readers.Cap() == 0 {
		c.readers = pagemem.NewVec[hasReader](c.arena, 64)
	}
	a := c.state(e)
	if a.n == 0 {
		if 2*(c.statesUsed+1) > c.states.Len() {
			c.statesLost = true
			return
		}
		c.statesUsed++
		a.n = e
	}
	a.reads |= readBit(op)
	if a.first != 0 && c.readers.At(int(a.first-1)).n == n {
		return
	}
	// The lists of elements matched again grow; past this, a Reset
	// trims them.
	if c.readers.Len() >= 4*c.slots.Len()+rebuildSlack {
		c.statesLost = true
		return
	}
	c.readers.Push(hasReader{n: n, next: a.first})
	c.state(e).first = uint32(c.readers.Len())
}

func readBit(op uint8) uint8 {
	if op == css.PseudoActive {
		return readActive
	}
	return readHover
}

// state is element n's entry in states, or where it goes.
func (c *MatchCache) state(n dom.Ref) *stateAnchor {
	as := c.states.Slice()
	mask := uint32(len(as) - 1)
	for i := (uint32(n) >> 3) * 0x9e3779b1 & mask; ; i = (i + 1) & mask {
		if a := &as[i]; a.n == n || a.n == 0 {
			return a
		}
	}
}

// eachStateReader calls f with each element whose matches read state
// read of an element whose state, hovered or active, differs between was
// and now (see css.StateChanged), leaving those elements unlisted if
// drop.
func (c *MatchCache) eachStateReader(d *dom.Document, was, now dom.Ref, read uint8, drop bool, f func(dom.Ref)) {
	if was == now || c.statesUsed == 0 {
		return
	}
	css.StateChanged(d, was, now, func(e dom.Ref) {
		a := c.state(e)
		if a.n != e || a.reads&read == 0 {
			return
		}
		rs := c.readers.Slice()
		for i := a.first; i != 0; i = rs[i-1].next {
			f(rs[i-1].n)
		}
		if drop {
			a.first, a.reads = 0, 0
		}
	})
}

// dropStates drops the rules of the elements whose matches read a hover
// or active state that changed since c last matched d, and reports
// whether it could: it cannot once the states read were lost.
func (c *MatchCache) dropStates(d *dom.Document) bool {
	if c.hover == d.Hover && c.active == d.Active {
		return true
	}
	if c.statesLost {
		return false
	}
	c.eachStateReader(d, c.hover, d.Hover, readHover, true, c.dropOne)
	c.eachStateReader(d, c.active, d.Active, readActive, true, c.dropOne)
	c.hover, c.active = d.Hover, d.Active
	return true
}

// StateReaders calls f with each element of d whose matched rules may
// differ from those c last matched it with, its hover and active states
// read having changed since, as Blink restyles the elements whose
// selectors it marked affected by hover or active. It reports whether c
// knows them: it does not if it holds no matches of d that its last
// Compute made, or lost the states they read.
func (c *MatchCache) StateReaders(d *dom.Document, f func(dom.Ref)) bool {
	if c.slots.Cap() == 0 || c.skipped || c.statesLost || c.key.doc != d || d.MatchVersion() > c.seen {
		return false
	}
	c.eachStateReader(d, c.hover, d.Hover, readHover, false, f)
	c.eachStateReader(d, c.active, d.Active, readActive, false, f)
	return true
}

// autoDirOf is the element whose auto directionality a change to the
// text or the elements in n may change: the nearest of n and its
// ancestors with a dir attribute, or a <bdi>, if it is auto; 0 if there
// is none.
func autoDirOf(d *dom.Document, n dom.Ref) dom.Ref {
	for ; n != 0 && d.Kind(n) == dom.KindElement; n = d.Parent(n) {
		if v, ok := d.Attr(n, "dir"); ok {
			switch {
			case equalFold(v, "auto"):
				return n
			case equalFold(v, "ltr"), equalFold(v, "rtl"):
				return 0
			}
		}
		switch {
		case d.IsHTML(n, dom.TagBdi):
			return n
		case d.IsHTML(n, dom.TagScript), d.IsHTML(n, dom.TagStyle), d.IsHTML(n, dom.TagTextarea):
			return 0
		}
	}
	return 0
}

// attrReach is the reach of change ch to an attribute, as sheets read
// it: of the classes and id it gave or took.
func attrReach(d *dom.Document, ch *dom.Change, sheets []*css.Sheet) (r css.Reach) {
	var buf [32]byte
	name := lowerASCII(buf[:0], d.ChangeName(ch))
	old := d.ChangeOld(ch)
	for _, sh := range sheets {
		r |= sh.AttrReach(name)
	}
	switch string(name) {
	case "class":
		cur, _ := d.Attr(ch.Node, "class")
		classWords(old, func(w []byte) {
			if !hasWord(cur, w) {
				for _, sh := range sheets {
					r |= sh.ClassReach(w)
				}
			}
		})
		classWords(cur, func(w []byte) {
			if !hasWord(old, w) {
				for _, sh := range sheets {
					r |= sh.ClassReach(w)
				}
			}
		})
	case "id":
		cur, ok := d.Attr(ch.Node, "id")
		if ok != ch.Had || string(cur) != string(old) {
			for _, sh := range sheets {
				r |= sh.IDReach(old) | sh.IDReach(cur)
			}
		}
	}
	return r
}

// lowerASCII appends b to dst, lower-cased.
func lowerASCII(dst, b []byte) []byte {
	for _, c := range b {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst = append(dst, c)
	}
	return dst
}

// classWords calls f with each space-separated word of list.
func classWords(list []byte, f func([]byte)) {
	for i := 0; i < len(list); {
		for i < len(list) && isSpaceByte(list[i]) {
			i++
		}
		j := i
		for j < len(list) && !isSpaceByte(list[j]) {
			j++
		}
		if j > i {
			f(list[i:j])
		}
		i = j
	}
}

func hasWord(list, w []byte) bool {
	found := false
	classWords(list, func(v []byte) { found = found || string(v) == string(w) })
	return found
}

// drop drops the rules of element n and of those r reaches from it.
func (c *MatchCache) drop(d *dom.Document, n dom.Ref, r css.Reach) {
	switch {
	case n == 0 || r == 0:
	case r&css.ReachSiblings != 0 && d.Parent(n) != 0:
		for k := d.FirstChild(d.Parent(n)); k != 0; k = d.Next(k) {
			c.dropTree(d, k)
		}
	case r&(css.ReachSubtree|css.ReachSiblings) != 0:
		c.dropTree(d, n)
	default:
		c.dropOne(n)
	}
}

// dropTree drops the rules of n and its descendants.
func (c *MatchCache) dropTree(d *dom.Document, n dom.Ref) {
	c.dropOne(n)
	for k := d.FirstChild(n); k != 0; {
		c.dropOne(k)
		if f := d.FirstChild(k); f != 0 {
			k = f
			continue
		}
		for k != n && d.Next(k) == 0 {
			k = d.Parent(k)
		}
		if k == n {
			return
		}
		k = d.Next(k)
	}
}

func (c *MatchCache) dropOne(n dom.Ref) {
	if s := c.find(n); s != nil {
		c.live -= int(s.count)
		s.from, s.count = dropped, 0
	}
}

// slot is where element n's rules are, or go.
func (c *MatchCache) slot(n dom.Ref) *matchSlot {
	slots := c.slots.Slice()
	mask := uint32(len(slots) - 1)
	for i := (uint32(n) >> 3) * 0x9e3779b1 & mask; ; i = (i + 1) & mask {
		if s := &slots[i]; s.n == n || s.n == 0 {
			return s
		}
	}
}

// find is element n's slot, nil if it has none.
func (c *MatchCache) find(n dom.Ref) *matchSlot {
	if s := c.slot(n); s.n == n && s.from != dropped {
		return s
	}
	return nil
}

// store keeps ms as element n's rules, unless c is half full.
func (c *MatchCache) store(n dom.Ref, ms []match, positional uint32) {
	s := c.slot(n)
	if s.n == 0 {
		if 2*(c.used+1) > c.slots.Len() {
			return
		}
		c.used++
	}
	c.live += len(ms) - int(s.count)
	*s = matchSlot{n: n, from: uint32(c.ms.Len()), count: uint32(len(ms)), positional: positional}
	c.ms.AppendSlice(ms)
}
