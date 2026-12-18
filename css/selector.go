package css

import (
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

type SelKind uint8

const (
	SelEnd       SelKind = iota // ends a complex selector
	SelComb                     // a combinator to the next compound (to the left)
	SelType                     // Op: the dom.Tag, TagUnknown for other names
	SelUniversal                // matches any element
	SelID
	SelClass
	SelAttr   // Op: attribute operator
	SelPseudo // Op: pseudo-class
	SelAnchor // the element a :has() argument is relative to
	SelList   // a nested selector list; NameLen items follow
	SelItem   // one complex selector of a list: Sub is its start, A its specificity
)

// Combinators. Slotted goes from an element a host's child to the slot it
// is assigned to, Part from an element in a shadow tree to its host: they
// are how ::slotted() and ::part() are compiled.
const (
	Descendant = iota + 1
	Child
	NextSibling
	SubsequentSibling
	Slotted
	Part
)

// Attribute operators.
const (
	AttrExists = iota
	AttrEquals
	AttrIncludes // ~=
	AttrDash     // |=
	AttrPrefix   // ^=
	AttrSuffix   // $=
	AttrSubstr   // *=
)

// Sel flags.
const (
	FlagCaseI    = 1 // [attr=v i]
	FlagCaseS    = 2 // [attr=v s]
	FlagHTMLOnly = 8 // the type selector came from a name with upper case
)

// Pseudo-classes.
const (
	PseudoRoot = iota + 1
	PseudoEmpty
	PseudoFirstChild
	PseudoLastChild
	PseudoOnlyChild
	PseudoFirstOfType
	PseudoLastOfType
	PseudoOnlyOfType
	PseudoNthChild
	PseudoNthLastChild
	PseudoNthOfType
	PseudoNthLastOfType
	PseudoLink
	PseudoAnyLink
	PseudoChecked
	PseudoDisabled
	PseudoEnabled
	PseudoRequired
	PseudoOptional
	PseudoReadOnly
	PseudoReadWrite
	PseudoPlaceholderShown
	PseudoDefault
	PseudoIndeterminate
	PseudoValid
	PseudoInvalid
	PseudoInRange
	PseudoOutOfRange
	PseudoUserValid
	PseudoUserInvalid
	PseudoLang
	PseudoDir
	PseudoIs
	PseudoWhere
	PseudoNot
	PseudoHas
	PseudoScope
	PseudoDefined
	PseudoOpen
	PseudoModal       // a dialog shown modally: Document.TopLayer
	PseudoPopoverOpen // a popover showing: Document.TopLayer
	PseudoFullscreen  // an element shown fullscreen: Document.TopLayer
	// PseudoFullscreenAncestor is an ancestor of the element the document
	// shows fullscreen, or that element if it is a frame element whose
	// document shows one of its own: Document.TopLayer.
	PseudoFullscreenAncestor
	PseudoFocus        // the focused element: Matcher.Focus
	PseudoFocusVisible // as :focus: focus is never from a pointer
	PseudoFocusWithin
	PseudoHost        // :host, or :host() with Sub its argument
	PseudoHostContext // :host-context(): Sub its argument
	PseudoHover       // the element under the mouse and its ancestors: Document.Hover
	PseudoActive      // the element the mouse is pressed on and its ancestors: Document.Active
	PseudoTarget      // the element the URL's fragment indicates: Document.Target
	PseudoState       // :state(): Name the token of the custom state it names
	PseudoNever       // dynamic and user-action states: never match for now
)

// Pseudo-elements.
const (
	PseudoElementNone = iota
	PseudoBefore
	PseudoAfter
	PseudoMarker
	PseudoFirstLine
	PseudoFirstLetter
	PseudoBackdrop
	PseudoPlaceholder // ::placeholder, or its alias ::-webkit-input-placeholder
	PseudoSliderTrack // a range input's ::-webkit-slider-runnable-track
	PseudoSliderThumb // a range input's ::-webkit-slider-thumb
	PseudoSpinButton  // a number input's ::-webkit-inner-spin-button
	PseudoCancel      // a search field's ::-webkit-search-cancel-button
	PseudoOther       // valid but not rendered (::target-text, ...)
	PseudoSelection   // ::selection, not rendered
	PseudoFileButton  // ::file-selector-button or ::-webkit-file-upload-button, not rendered
	// The highlights other than ::selection, not rendered.
	PseudoTargetText
	PseudoSpellingError
	PseudoGrammarError
)

// Highlight reports whether pseudo-element kind is a highlight, whose
// style a descendant's inherits.
func Highlight(kind uint8) bool {
	return kind == PseudoSelection || kind >= PseudoTargetText && kind <= PseudoGrammarError
}

// highlightNames are the highlights other than ::selection, by kind.
var highlightNames = [...]string{"target-text", "spelling-error", "grammar-error"}

// Sel is one entry of a compiled selector. A complex selector is stored
// right to left: the subject compound's simple selectors, then a SelComb, the
// next compound to the left, and so on to SelEnd.
type Sel struct {
	Kind    SelKind
	Op      uint8
	Flags   uint8
	NS      uint8 // of a type or universal selector: 0 for any namespace, else an nsCode; of an attribute selector: 0 for none, nsAnyAttr for any
	Name    pagemem.Ref
	NameLen uint32
	Hash    uint32 // of the lower-cased name
	Val     pagemem.Ref
	ValLen  uint32
	A, B    int32
	Sub     uint32 // a nested list's SelList entry
}

// Specificity components, packed a<<20 | b<<10 | c.
const (
	specA = 1 << 20
	specB = 1 << 10
	specC = 1
)

func addSpec(x, y uint32) uint32 {
	a := min(x>>20+y>>20, 1023)
	b := min(x>>10&1023+y>>10&1023, 1023)
	c := min(x&1023+y&1023, 1023)
	return a<<20 | b<<10 | c
}

// HashName is FNV-1a over the ASCII-lower-cased bytes of b.
func HashName(b []byte) uint32 {
	h := uint32(2166136261)
	for _, c := range b {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		h = (h ^ uint32(c)) * 16777619
	}
	return h
}

// selParser compiles selectors from tokens into out, using tmp and items as
// stacks.
type selParser struct {
	parser
	out     *pagemem.Vec[Sel]
	tmp     pagemem.Vec[Sel]
	items   pagemem.Vec[[3]uint32]
	nest    int
	tokBase pagemem.Ref    // where p.t lives in memory
	keep    *pagemem.Arena // where the tokens a selector holds are copied to, if set
	// scoped makes the next complex selector, relative, a scoped one: one
	// that names :scope itself is not relative to the scoping root.
	scoped bool
	scopes int // :scope pseudo-classes parsed
	ns     nsTable
	typed  bool // the compound just parsed has a type or universal selector
	// bare leaves the default namespace off the subject compounds of the
	// list being parsed, as in :is(), :where() and :not().
	bare bool
	// tail is set by a compound that ends with ::slotted() or ::part(),
	// which nothing may follow.
	tail bool
}

// nsTable holds the namespaces a sheet's @namespace rules declare.
type nsTable struct {
	def    uint8 // the default namespace's nsCode, or 0 for none
	n      int
	prefix [8]nsPrefix
}

type nsPrefix struct {
	name pagemem.Ref
	len  uint32
	code uint8
}

// nsUnknown is the nsCode of a namespace no element is in.
const nsUnknown = 255

// nsAnyAttr is the NS of an attribute selector for any namespace.
const nsAnyAttr = 254

// nsCode is the code a namespace URL is kept as in Sel.NS: one more than
// its dom.Namespace, or nsUnknown.
func nsCode(url []byte) uint8 {
	switch string(url) {
	case "":
		return 1 + uint8(dom.NSNone)
	case "http://www.w3.org/1999/xhtml":
		return 1 + uint8(dom.NSHTML)
	case "http://www.w3.org/2000/svg":
		return 1 + uint8(dom.NSSVG)
	case "http://www.w3.org/1998/Math/MathML":
		return 1 + uint8(dom.NSMathML)
	}
	return nsUnknown
}

// declare records an @namespace rule: the default namespace if name is
// empty, else the prefix name in m.
func (t *nsTable) declare(m *pagemem.Memory, name pagemem.Ref, n uint32, code uint8) {
	if n == 0 {
		t.def = code
		return
	}
	for i := range t.prefix[:t.n] {
		if p := &t.prefix[i]; string(m.Slice(p.name, p.len)) == string(m.Slice(name, n)) {
			p.code = code
			return
		}
	}
	if t.n < len(t.prefix) {
		t.prefix[t.n] = nsPrefix{name, n, code}
		t.n++
	}
}

func (t *nsTable) lookup(m *pagemem.Memory, name []byte) (uint8, bool) {
	for _, p := range t.prefix[:t.n] {
		if string(m.Slice(p.name, p.len)) == string(name) {
			return p.code, true
		}
	}
	return 0, false
}

// nested parses the selector list of a pseudo-class argument.
func (sp *selParser) nested(bare, forgiving, relative bool) (header, spec uint32, ok bool) {
	saved := sp.bare
	sp.bare = bare
	header, spec, ok = sp.list(forgiving, relative)
	sp.bare = saved
	return header, spec, ok
}

// complexSel parses one complex selector in [p.i, p.end) and emits it to
// out. It returns its start, specificity and pseudo-element.
func (sp *selParser) complexSel(relative bool) (start, spec uint32, pseudo uint8, ok bool) {
	p := &sp.parser
	mark := sp.tmp.Len()
	defer sp.tmp.Truncate(mark)
	scoped, scopes := sp.scoped, sp.scopes
	sp.scoped = false
	defer func() { sp.scoped = scoped }()
	p.skipWS()
	lead := uint8(0)
	explicit := false
	if relative {
		lead = Descendant
		if c := sp.combinator(); c != 0 {
			lead, explicit = c, true
			p.skipWS()
		}
		sp.tmp.Push(Sel{Kind: SelAnchor})
		sp.tmp.Push(Sel{Kind: SelComb, Op: lead})
	}
	tail := sp.tail
	defer func() { sp.tail = tail }()
	sp.tail = false
	for {
		if sp.tail {
			return 0, 0, 0, false
		}
		s, ps, compoundOK := sp.compound(pseudo != 0)
		if !compoundOK {
			return 0, 0, 0, false
		}
		spec = addSpec(spec, s)
		if ps != 0 {
			pseudo = ps
		}
		typed := sp.typed
		ws := p.peek() == Whitespace
		p.skipWS()
		last := p.peek() == EOF
		if !typed && sp.ns.def != 0 && !(last && sp.bare) {
			sp.tmp.Push(Sel{Kind: SelUniversal, NS: sp.ns.def})
		}
		if last {
			break
		}
		c := sp.combinator()
		if c == 0 {
			if !ws {
				return 0, 0, 0, false
			}
			c = Descendant
		} else {
			p.skipWS()
		}
		if pseudo != 0 {
			return 0, 0, 0, false
		}
		sp.tmp.Push(Sel{Kind: SelComb, Op: c})
	}
	base := mark
	if scoped && !explicit && sp.scopes != scopes {
		base, lead = mark+2, 0
	}
	// Emit compounds right to left.
	start = uint32(sp.out.Len())
	ents := sp.tmp.Slice()[base:]
	end := len(ents)
	for end > 0 {
		begin := end
		for begin > 0 && ents[begin-1].Kind != SelComb {
			begin--
		}
		sp.out.AppendSlice(ents[begin:end])
		if begin == 0 {
			break
		}
		sp.out.Push(ents[begin-1])
		ents = sp.tmp.Slice()[base:]
		end = begin - 1
	}
	sp.out.Push(Sel{Kind: SelEnd, Op: lead})
	return start, spec, pseudo, true
}

func (sp *selParser) combinator() uint8 {
	p := &sp.parser
	if p.peek() != Delim {
		return 0
	}
	switch p.t[p.i].Ref {
	case '>':
		p.i++
		return Child
	case '+':
		p.i++
		return NextSibling
	case '~':
		p.i++
		return SubsequentSibling
	}
	return 0
}

// compound parses a compound selector into tmp. afterPseudo forbids a
// further compound once a pseudo-element was seen.
func (sp *selParser) compound(afterPseudo bool) (spec uint32, pseudo uint8, ok bool) {
	p := &sp.parser
	n := 0
	sp.typed = false
	if afterPseudo {
		return 0, 0, false
	}
	// Type or universal selector with an optional namespace prefix.
	{
		flags := uint8(0)
		ns := sp.ns.def
		i := p.i
		k := p.kind(i)
		isBar := func(j int) bool { return p.kind(j) == Delim && p.t[j].Ref == '|' }
		if isBar(i) && (p.kind(i+1) == Ident || p.kind(i+1) == Delim && p.t[i+1].Ref == '*') {
			ns = 1 + uint8(dom.NSNone)
			i++
		} else if (k == Ident || k == Delim && p.t[i].Ref == '*') && isBar(i+1) &&
			(p.kind(i+2) == Ident || p.kind(i+2) == Delim && p.t[i+2].Ref == '*') {
			ns = 0
			if k == Ident {
				code, ok := sp.ns.lookup(p.mem, Text(p.mem, &p.t[i]))
				if !ok {
					return 0, 0, false
				}
				ns = code
			}
			i += 2
		}
		switch {
		case p.kind(i) == Ident:
			t := &p.t[i]
			name := Text(p.mem, t)
			var lb [32]byte
			tag := dom.TagUnknown
			if len(name) <= len(lb) {
				tag = dom.LookupTag(lowerInto(lb[:], name))
			}
			sp.tmp.Push(Sel{Kind: SelType, Op: uint8(tag), Flags: flags, NS: ns, Name: t.Ref, NameLen: t.Len, Hash: HashName(name)})
			spec += specC
			p.i = i + 1
			n++
			sp.typed = true
		case p.kind(i) == Delim && p.t[i].Ref == '*':
			sp.tmp.Push(Sel{Kind: SelUniversal, Flags: flags, NS: ns})
			p.i = i + 1
			n++
			sp.typed = true
		}
	}
	// Pseudo-class arguments parse compounds of their own.
	typed := sp.typed
	for {
		switch k := p.peek(); {
		case k == Hash && p.t[p.i].Flag&FlagID != 0:
			t := &p.t[p.i]
			sp.tmp.Push(Sel{Kind: SelID, Name: t.Ref, NameLen: t.Len, Hash: HashName(Text(p.mem, t))})
			spec += specA
			p.i++
		case k == Delim && p.t[p.i].Ref == '.':
			if p.kind(p.i+1) != Ident {
				return 0, 0, false
			}
			t := &p.t[p.i+1]
			sp.tmp.Push(Sel{Kind: SelClass, Name: t.Ref, NameLen: t.Len, Hash: HashName(Text(p.mem, t))})
			spec += specB
			p.i += 2
		case k == LBracket:
			if !sp.attr() {
				return 0, 0, false
			}
			spec += specB
		case k == Colon:
			if p.kind(p.i+1) == Colon {
				if pseudo != 0 {
					return 0, 0, false
				}
				p.i += 2
				slotted := p.peek() == Function && equalFold(Text(p.mem, &p.t[p.i]), "slotted")
				if s, ok, done := sp.shadowPart(); done {
					if !ok {
						return 0, 0, false
					}
					sp.tail = true
					sp.typed = true
					ps, ok := sp.afterShadow(slotted)
					if ps != 0 {
						s += specC
					}
					return addSpec(spec, s), ps, ok
				}
				ps, ok := sp.pseudoElement()
				if !ok {
					return 0, 0, false
				}
				pseudo = ps
				spec += specC
				n++
				continue
			}
			p.i++
			if pseudo != 0 {
				// Only user-action states may follow a pseudo-element.
				if p.peek() != Ident {
					return 0, 0, false
				}
				name := Text(p.mem, &p.t[p.i])
				op := uint8(PseudoNever)
				switch {
				case equalFold(name, "hover"):
					op = PseudoHover
				case equalFold(name, "active"):
					op = PseudoActive
				case !equalFold(name, "focus"):
					return 0, 0, false
				}
				p.i++
				sp.tmp.Push(Sel{Kind: SelPseudo, Op: op})
				continue
			}
			if p.peek() == Ident {
				if ps := legacyPseudoElement(Text(p.mem, &p.t[p.i])); ps != 0 {
					p.i++
					pseudo = ps
					spec += specC
					n++
					continue
				}
			}
			s, ok := sp.pseudoClass()
			if !ok {
				return 0, 0, false
			}
			spec = addSpec(spec, s)
		default:
			sp.typed = typed
			return spec, pseudo, n > 0
		}
		n++
	}
}

func lowerInto(buf, b []byte) []byte {
	n := copy(buf, b)
	for i := range buf[:n] {
		if c := buf[i]; c >= 'A' && c <= 'Z' {
			buf[i] = c + 'a' - 'A'
		}
	}
	return buf[:n]
}

func (sp *selParser) attr() bool {
	p := &sp.parser
	outer := p.i
	p.i++
	q := p.sub(p.i, p.end)
	p.close(RBracket)
	if p.kind(p.i-1) != RBracket || p.i-1 <= outer {
		return false
	}
	q.end = p.i - 1
	q.skipWS()
	s := Sel{Kind: SelAttr}
	if q.peek() == Delim && q.t[q.i].Ref == '*' && q.kind(q.i+1) == Delim && q.t[q.i+1].Ref == '|' {
		s.NS = nsAnyAttr
		q.i += 2
	} else if q.peek() == Delim && q.t[q.i].Ref == '|' {
		q.i++
	}
	if q.peek() != Ident {
		return false
	}
	if q.kind(q.i+1) == Delim && q.t[q.i+1].Ref == '|' && q.kind(q.i+2) == Ident {
		return false // namespace prefix
	}
	t := &q.t[q.i]
	s.Name, s.NameLen, s.Hash = t.Ref, t.Len, HashName(Text(q.mem, t))
	q.i++
	q.skipWS()
	if q.peek() == EOF {
		sp.tmp.Push(s)
		return true
	}
	if q.peek() != Delim {
		return false
	}
	switch q.t[q.i].Ref {
	case '=':
		s.Op = AttrEquals
		q.i++
	case '~', '|', '^', '$', '*':
		switch q.t[q.i].Ref {
		case '~':
			s.Op = AttrIncludes
		case '|':
			s.Op = AttrDash
		case '^':
			s.Op = AttrPrefix
		case '$':
			s.Op = AttrSuffix
		case '*':
			s.Op = AttrSubstr
		}
		if q.kind(q.i+1) != Delim || q.t[q.i+1].Ref != '=' {
			return false
		}
		q.i += 2
	default:
		return false
	}
	q.skipWS()
	if k := q.peek(); k != Ident && k != String {
		return false
	}
	s.Val, s.ValLen = q.t[q.i].Ref, q.t[q.i].Len
	q.i++
	q.skipWS()
	if q.peek() == Ident {
		switch f := Text(q.mem, &q.t[q.i]); {
		case equalFold(f, "i"):
			s.Flags |= FlagCaseI
		case equalFold(f, "s"):
			s.Flags |= FlagCaseS
		default:
			return false
		}
		q.i++
		q.skipWS()
	}
	if q.peek() != EOF {
		return false
	}
	sp.tmp.Push(s)
	return true
}

func legacyPseudoElement(name []byte) uint8 {
	switch {
	case equalFold(name, "before"):
		return PseudoBefore
	case equalFold(name, "after"):
		return PseudoAfter
	case equalFold(name, "first-line"):
		return PseudoFirstLine
	case equalFold(name, "first-letter"):
		return PseudoFirstLetter
	}
	return 0
}

// shadowPart compiles ::slotted(<compound>) or ::part(<ident>+), whose
// name is next, after the compound parsed so far: a Slotted or Part
// combinator, then the element's own compound. done is false for other
// pseudo-elements, which are left unread.
func (sp *selParser) shadowPart() (spec uint32, ok, done bool) {
	p := &sp.parser
	if p.peek() != Function {
		return 0, false, false
	}
	fn := &p.t[p.i]
	name := Text(p.mem, fn)
	slotted := equalFold(name, "slotted")
	if !slotted && !equalFold(name, "part") {
		return 0, false, false
	}
	p.i++
	argFrom := p.i
	p.close(RParen)
	argTo := p.i
	if p.kind(argTo-1) != RParen || argTo-1 < argFrom {
		return 0, false, true
	}
	argTo--
	outer := p.end
	p.i, p.end = argFrom, argTo
	defer func() { p.i, p.end = argTo+1, outer }()
	p.skipWS()
	if slotted {
		sp.tmp.Push(Sel{Kind: SelComb, Op: Slotted})
		s, ps, ok := sp.compound(false)
		p.skipWS()
		if !ok || ps != 0 || p.peek() != EOF {
			return 0, false, true
		}
		return addSpec(s, specC), true, true
	}
	sp.tmp.Push(Sel{Kind: SelComb, Op: Part})
	n := 0
	for p.peek() == Ident {
		t := &p.t[p.i]
		sp.tmp.Push(Sel{Kind: SelAttr, Op: AttrIncludes, Name: fn.Ref, NameLen: fn.Len, Hash: HashName(name),
			Val: t.Ref, ValLen: t.Len})
		p.i++
		p.skipWS()
		n++
	}
	return specC, n > 0 && p.peek() == EOF, true
}

// afterShadow reads the pseudo-element that may follow ::part() or
// ::slotted(), 0 if none: after ::part() any but those two, after
// ::slotted() only the tree-abiding ones Blink allows, and either may be
// a ::before or ::after followed by ::marker, which matches nothing.
func (sp *selParser) afterShadow(slotted bool) (uint8, bool) {
	p := &sp.parser
	if p.peek() != Colon {
		return 0, true
	}
	var ps uint8
	switch {
	case p.kind(p.i+1) == Colon:
		p.i += 2
		if p.peek() != Ident && p.peek() != Function {
			return 0, false
		}
		name := Text(p.mem, &p.t[p.i])
		if p.peek() == Function && (slotted || equalFold(name, "part") || equalFold(name, "slotted")) ||
			slotted && !slices.ContainsFunc(slottedPseudoElements[:], func(n string) bool { return equalFold(name, n) }) {
			return 0, false
		}
		k, ok := sp.pseudoElement()
		if !ok {
			return 0, false
		}
		ps = k
	case p.kind(p.i+1) == Ident:
		ps = legacyPseudoElement(Text(p.mem, &p.t[p.i+1]))
		if ps == 0 || slotted && ps != PseudoBefore && ps != PseudoAfter {
			return 0, false
		}
		p.i += 2
	default:
		return 0, false
	}
	if (ps == PseudoBefore || ps == PseudoAfter) && p.peek() == Colon && p.kind(p.i+1) == Colon &&
		p.kind(p.i+2) == Ident && equalFold(Text(p.mem, &p.t[p.i+2]), "marker") {
		p.i += 3
		ps = PseudoOther
	}
	return ps, true
}

var slottedPseudoElements = [...]string{"before", "after", "marker", "placeholder", "file-selector-button",
	"backdrop", "details-content", "checkmark", "picker-icon", "view-transition"}

func (sp *selParser) pseudoElement() (uint8, bool) {
	p := &sp.parser
	if p.peek() == Function {
		p.component()
		return PseudoOther, true // ::part(), ::slotted(), ::highlight() ...
	}
	if p.peek() != Ident {
		return 0, false
	}
	name := Text(p.mem, &p.t[p.i])
	p.i++
	if ps := legacyPseudoElement(name); ps != 0 {
		return ps, true
	}
	if equalFold(name, "marker") {
		return PseudoMarker, true
	}
	if equalFold(name, "backdrop") {
		return PseudoBackdrop, true
	}
	if equalFold(name, "placeholder") || equalFold(name, "-webkit-input-placeholder") {
		return PseudoPlaceholder, true
	}
	if equalFold(name, "-webkit-slider-runnable-track") {
		return PseudoSliderTrack, true
	}
	if equalFold(name, "-webkit-slider-thumb") {
		return PseudoSliderThumb, true
	}
	if equalFold(name, "-webkit-inner-spin-button") {
		return PseudoSpinButton, true
	}
	if equalFold(name, "-webkit-search-cancel-button") {
		return PseudoCancel, true
	}
	if equalFold(name, "selection") {
		return PseudoSelection, true
	}
	if equalFold(name, "file-selector-button") || equalFold(name, "-webkit-file-upload-button") {
		return PseudoFileButton, true
	}
	for i, n := range highlightNames {
		if equalFold(name, n) {
			return PseudoTargetText + uint8(i), true
		}
	}
	for _, n := range otherPseudoElements {
		if equalFold(name, n) {
			return PseudoOther, true
		}
	}
	if len(name) > 8 && equalFold(name[:8], "-webkit-") {
		return PseudoOther, true
	}
	return 0, false
}

var otherPseudoElements = [...]string{"cue", "details-content", "checkmark", "picker-icon", "scroll-marker",
	"scroll-marker-group", "column", "view-transition"}

var simplePseudoClasses = [...]struct {
	name string
	op   uint8
}{
	{"root", PseudoRoot}, {"empty", PseudoEmpty}, {"first-child", PseudoFirstChild},
	{"last-child", PseudoLastChild}, {"only-child", PseudoOnlyChild},
	{"first-of-type", PseudoFirstOfType}, {"last-of-type", PseudoLastOfType},
	{"only-of-type", PseudoOnlyOfType}, {"link", PseudoLink}, {"any-link", PseudoAnyLink},
	{"checked", PseudoChecked}, {"disabled", PseudoDisabled}, {"enabled", PseudoEnabled},
	{"required", PseudoRequired}, {"optional", PseudoOptional}, {"read-only", PseudoReadOnly},
	{"read-write", PseudoReadWrite}, {"placeholder-shown", PseudoPlaceholderShown},
	{"default", PseudoDefault}, {"indeterminate", PseudoIndeterminate}, {"scope", PseudoScope},
	{"defined", PseudoDefined}, {"open", PseudoOpen},
	{"visited", PseudoNever}, {"hover", PseudoHover}, {"active", PseudoActive}, {"focus", PseudoFocus},
	{"focus-within", PseudoFocusWithin}, {"focus-visible", PseudoFocusVisible}, {"target", PseudoTarget},
	{"target-within", PseudoNever}, {"local-link", PseudoNever}, {"current", PseudoNever},
	{"past", PseudoNever}, {"future", PseudoNever}, {"playing", PseudoNever}, {"paused", PseudoNever},
	{"autofill", PseudoNever}, {"modal", PseudoModal}, {"fullscreen", PseudoFullscreen},
	{"-webkit-full-screen", PseudoFullscreen}, {"-webkit-full-screen-ancestor", PseudoFullscreenAncestor},
	{"popover-open", PseudoPopoverOpen}, {"user-invalid", PseudoUserInvalid}, {"user-valid", PseudoUserValid},
	{"valid", PseudoValid}, {"invalid", PseudoInvalid}, {"in-range", PseudoInRange},
	{"out-of-range", PseudoOutOfRange}, {"blank", PseudoNever}, {"closed", PseudoNever},
	{"picture-in-picture", PseudoNever}, {"muted", PseudoNever}, {"volume-locked", PseudoNever},
	{"seeking", PseudoNever}, {"buffering", PseudoNever}, {"stalled", PseudoNever},
}

func (sp *selParser) pseudoClass() (spec uint32, ok bool) {
	p := &sp.parser
	switch p.peek() {
	case Ident:
		name := Text(p.mem, &p.t[p.i])
		p.i++
		for _, pc := range simplePseudoClasses {
			if equalFold(name, pc.name) {
				sp.tmp.Push(Sel{Kind: SelPseudo, Op: pc.op})
				if pc.op == PseudoScope {
					sp.scopes++
				}
				return specB, true
			}
		}
		if equalFold(name, "host") {
			sp.tmp.Push(Sel{Kind: SelPseudo, Op: PseudoHost})
			return specB, true
		}
		if len(name) > 8 && equalFold(name[:8], "-webkit-") {
			sp.tmp.Push(Sel{Kind: SelPseudo, Op: PseudoNever})
			return specB, true
		}
		return 0, false
	case Function:
	default:
		return 0, false
	}
	name := Text(p.mem, &p.t[p.i])
	p.i++
	argFrom := p.i
	p.close(RParen)
	argTo := p.i
	if p.kind(argTo-1) == RParen && argTo-1 >= argFrom {
		argTo--
	}
	outer := p.end
	p.i, p.end = argFrom, argTo
	defer func() { p.i, p.end = argTo+1, outer }()
	s := Sel{Kind: SelPseudo}
	switch {
	case equalFold(name, "is"), equalFold(name, "matches"), equalFold(name, "-webkit-any"):
		s.Op = PseudoIs
		h, sp2, ok := sp.nested(true, true, false)
		if !ok {
			return 0, false
		}
		s.Sub, spec = h, sp2
	case equalFold(name, "host"), equalFold(name, "host-context"):
		s.Op = PseudoHost
		if equalFold(name, "host-context") {
			s.Op = PseudoHostContext
		}
		h, sp2, ok := sp.nested(true, false, false)
		if !ok {
			return 0, false
		}
		s.Sub, spec = h, addSpec(sp2, specB)
	case equalFold(name, "where"):
		s.Op = PseudoWhere
		h, _, ok := sp.nested(true, true, false)
		if !ok {
			return 0, false
		}
		s.Sub = h
	case equalFold(name, "not"):
		s.Op = PseudoNot
		h, sp2, ok := sp.nested(true, false, false)
		if !ok {
			return 0, false
		}
		s.Sub, spec = h, sp2
	case equalFold(name, "has"):
		if sp.nest > 0 {
			return 0, false
		}
		s.Op = PseudoHas
		sp.nest++
		h, sp2, ok := sp.nested(false, false, true)
		sp.nest--
		if !ok {
			return 0, false
		}
		s.Sub, spec = h, sp2
	case equalFold(name, "nth-child"), equalFold(name, "nth-last-child"),
		equalFold(name, "nth-of-type"), equalFold(name, "nth-last-of-type"):
		switch {
		case equalFold(name, "nth-child"):
			s.Op = PseudoNthChild
		case equalFold(name, "nth-last-child"):
			s.Op = PseudoNthLastChild
		case equalFold(name, "nth-of-type"):
			s.Op = PseudoNthOfType
		default:
			s.Op = PseudoNthLastOfType
		}
		a, b, ok := parseAnB(p)
		if !ok {
			return 0, false
		}
		s.A, s.B = a, b
		spec = specB
		p.skipWS()
		if p.peek() == Ident && equalFold(Text(p.mem, &p.t[p.i]), "of") &&
			(s.Op == PseudoNthChild || s.Op == PseudoNthLastChild) {
			p.i++
			h, sp2, ok := sp.nested(false, false, false)
			if !ok {
				return 0, false
			}
			s.Sub = h
			spec = addSpec(spec, sp2)
		} else if p.peek() != EOF {
			return 0, false
		}
		sp.tmp.Push(s)
		return spec, true
	case equalFold(name, "lang"):
		s.Op = PseudoLang
		// The ranges are kept as their token span; matching reads them.
		start := uint32(p.i)
		for {
			p.skipWS()
			if k := p.peek(); k != Ident && k != String {
				return 0, false
			}
			p.i++
			p.skipWS()
			if p.peek() == EOF {
				break
			}
			if p.peek() != Comma {
				return 0, false
			}
			p.i++
		}
		s.Name, s.NameLen = sp.tokenRef(start), uint32(p.i)-start
		if sp.keep != nil {
			s.Name = keepTokens(sp.keep, s.Name, s.NameLen)
		}
		sp.tmp.Push(s)
		return specB, true
	case equalFold(name, "dir"):
		s.Op = PseudoDir
		p.skipWS()
		if p.peek() != Ident {
			return 0, false
		}
		v := Text(p.mem, &p.t[p.i])
		switch {
		case equalFold(v, "ltr"):
			s.A = 0
		case equalFold(v, "rtl"):
			s.A = 1
		default:
			s.A = 2 // never matches
		}
		p.i++
		p.skipWS()
		if p.peek() != EOF {
			return 0, false
		}
		sp.tmp.Push(s)
		return specB, true
	case equalFold(name, "state"):
		// CSS Selectors 4 :state(<ident>), as Blink's ParsePseudoState has it.
		s.Op = PseudoState
		p.skipWS()
		if p.peek() != Ident {
			return 0, false
		}
		s.Name, s.NameLen = sp.tokenRef(uint32(p.i)), 1
		if sp.keep != nil {
			s.Name = keepTokens(sp.keep, s.Name, 1)
		}
		p.i++
		p.skipWS()
		if p.peek() != EOF {
			return 0, false
		}
		sp.tmp.Push(s)
		return specB, true
	case equalFold(name, "active-view-transition-type"):
		s.Op = PseudoNever
		sp.tmp.Push(s)
		return specB, true
	default:
		return 0, false
	}
	sp.tmp.Push(s)
	return spec, true
}

const tokenSize = uint32(unsafe.Sizeof(Token{}))

// tokenRef is the address of token i in page memory.
func (sp *selParser) tokenRef(i uint32) pagemem.Ref {
	return sp.tokBase + i*tokenSize
}

// list parses a selector list filling [p.i, p.end) and emits it as a SelList
// header followed by its items. Forgiving lists drop invalid items. It
// returns the header's index and the largest specificity.
func (sp *selParser) list(forgiving, relative bool) (header, spec uint32, ok bool) {
	p := &sp.parser
	mark := sp.items.Len()
	defer sp.items.Truncate(mark)
	end := p.end
	for {
		from := p.i
		q := *p
		depthEnd := from
		for depthEnd < end && p.kind(depthEnd) != Comma {
			q.i = depthEnd
			q.component()
			depthEnd = q.i
		}
		p.end = depthEnd
		start, s, pseudo, itemOK := sp.complexSel(relative)
		itemOK = itemOK && pseudo == 0 && p.i == depthEnd
		p.end = end
		if itemOK {
			sp.items.Push([3]uint32{start, s, uint32(sp.out.Last().Op)})
			spec = max(spec, s)
		} else if !forgiving {
			return 0, 0, false
		}
		p.i = depthEnd
		if p.peek() != Comma {
			break
		}
		p.i++
	}
	items := sp.items.Slice()[mark:]
	if len(items) == 0 && !forgiving {
		return 0, 0, false
	}
	header = uint32(sp.out.Len())
	sp.out.Push(Sel{Kind: SelList, NameLen: uint32(len(items))})
	for i := mark; i < sp.items.Len(); i++ {
		it := *sp.items.At(i)
		sp.out.Push(Sel{Kind: SelItem, Sub: it[0], A: int32(it[1]), Op: uint8(it[2])})
	}
	return header, spec, true
}

// parseAnB parses the An+B microsyntax filling the rest of p, up to an "of".
func parseAnB(p *parser) (a, b int32, ok bool) {
	p.skipWS()
	signless := func() (int32, bool) {
		if p.peek() != Number || p.t[p.i].Flag&(FlagInteger|FlagSign) != FlagInteger {
			return 0, false
		}
		v := clampInt(p.t[p.i].Num)
		p.i++
		return v, true
	}
	// tail parses the optional B after an An term.
	tail := func() (int32, bool) {
		save := p.i
		p.skipWS()
		switch p.peek() {
		case Number:
			t := &p.t[p.i]
			if t.Flag&FlagInteger == 0 || t.Flag&FlagSign == 0 {
				return 0, false
			}
			p.i++
			return clampInt(t.Num), true
		case Delim:
			sign := int32(1)
			switch p.t[p.i].Ref {
			case '+':
			case '-':
				sign = -1
			default:
				p.i = save
				return 0, true
			}
			p.i++
			p.skipWS()
			v, ok := signless()
			return sign * v, ok
		}
		p.i = save
		return 0, true
	}
	// nTerm handles an identifier or unit beginning with n, after the A.
	nTerm := func(rest []byte) (int32, bool) {
		switch {
		case equalFold(rest, "n"):
			return tail()
		case equalFold(rest, "n-"):
			p.skipWS()
			v, ok := signless()
			return -v, ok
		case len(rest) > 2 && rest[0]|0x20 == 'n' && rest[1] == '-':
			var v int32
			for _, c := range rest[2:] {
				if !isDigit(c) {
					return 0, false
				}
				v = min(v*10+int32(c-'0'), 1<<30)
			}
			return -v, true
		}
		return 0, false
	}
	switch p.peek() {
	case Ident:
		name := Text(p.mem, &p.t[p.i])
		p.i++
		switch {
		case equalFold(name, "odd"):
			return 2, 1, true
		case equalFold(name, "even"):
			return 2, 0, true
		case len(name) > 0 && name[0] == '-':
			b, ok = nTerm(name[1:])
			return -1, b, ok
		}
		b, ok = nTerm(name)
		return 1, b, ok
	case Number:
		t := &p.t[p.i]
		if t.Flag&FlagInteger == 0 {
			return 0, 0, false
		}
		p.i++
		return 0, clampInt(t.Num), true
	case Dimension:
		t := &p.t[p.i]
		if t.Flag&FlagInteger == 0 {
			return 0, 0, false
		}
		p.i++
		b, ok = nTerm(Text(p.mem, t))
		return clampInt(t.Num), b, ok
	case Delim:
		if p.t[p.i].Ref != '+' || p.kind(p.i+1) != Ident {
			return 0, 0, false
		}
		name := Text(p.mem, &p.t[p.i+1])
		if len(name) > 0 && name[0] == '-' {
			return 0, 0, false
		}
		p.i += 2
		b, ok = nTerm(name)
		return 1, b, ok
	}
	return 0, 0, false
}

func clampInt(f float64) int32 { return int32(max(-1<<30, min(f, 1<<30))) }
