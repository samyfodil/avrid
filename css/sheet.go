package css

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// PropCustom is the property id of custom properties (--name).
const PropCustom = 0xffff

// Props connects the parser to the properties the style system knows.
type Props struct {
	// Lookup returns the id of a supported property, by name (in any case).
	Lookup func(name []byte) (uint16, bool)
	// Valid reports whether a value parses for a property (for @supports).
	Valid func(prop uint16, mem *pagemem.Memory, toks []Token) bool
}

// Import fetches a style sheet referenced by @import: href resolved against
// base. It returns the resolved URL, which becomes the base of the sheet.
type Import func(base string, href []byte) (url string, data []byte, ok bool)

// Rule is one complex selector of a style rule with its declarations.
type Rule struct {
	Sel    uint32 // the complex selector's first Sel
	Spec   uint32 // specificity, a<<20 | b<<10 | c
	Decls  uint32 // first Decl
	NDecls uint32
	Layer  uint32 // cascade layer; 0 is outside any layer
	Pseudo uint8
	Key    uint8 // index bucket kind
	Vars   uint8 // 1 if a declaration is a custom property or uses var()
	_      uint8
	Hash   uint32    // index bucket name hash
	Anc    [4]uint32 // salted hashes of ancestor ids, classes and tags (0: none)
	Scope  uint32    // the @scope rule it is in (Sheet.Scopes), 0 for none
	Cont   uint32    // the innermost @container rule it is in (Sheet.Containers), 0 for none
	Tree   uint32    // the shadow tree its style sheet is in, 0 for the document's
	// Order is its place in source order among the sheet's rules, which is
	// its index unless a source added after was put before others.
	Order uint32
}

// Container is an @container rule: the hash of the container name it
// queries (0 for any), its condition's tokens, whether the condition
// needs a size container (it queries the block axis), and the @container
// rule it is in.
type Container struct {
	Name   uint32
	Cond   Value
	Block  bool
	Parent uint32
}

// Scope is an @scope rule: the selector lists (SelList headers) of its
// scoping roots, Start, and of its limits, End (0 for none), inside the
// scope Parent. Without a Start the root is Root, the parent of the
// owner node of its sheet, or the document element if 0.
type Scope struct {
	Start, End, Parent uint32
	Root               dom.Ref
}

// Decl is a declaration: a property and its value tokens.
type Decl struct {
	Prop      uint16
	Important uint8
	Var       uint8 // the value has var() and is resolved when applied
	Name      pagemem.Ref
	NameLen   uint32 // a custom property's name
	Hash      uint32
	Toks      pagemem.Ref // the first value token
	N         uint32
}

// Values reads a declaration's value tokens.
func (s *Sheet) Values(d *Decl) []Token { return TokensAt(s.Mem, d.Toks, d.N) }

// TokensAt views n tokens at r.
func TokensAt(m *pagemem.Memory, r pagemem.Ref, n uint32) []Token {
	if n == 0 {
		return nil
	}
	return unsafeTokens(m, r, n)
}

// FontFace is an @font-face rule: the values of its font-family, src,
// font-weight, font-style, font-stretch and unicode-range descriptors,
// N 0 where missing.
type FontFace struct {
	Family, Src, Weight, Style, Stretch, UnicodeRange Value
	// More are the values of its other descriptors, in the order
	// FontFaceMore names them.
	More [8]Value
}

// FontFaceMore names the descriptors of FontFace.More, in order.
var FontFaceMore = [8]string{"font-variant", "font-feature-settings", "font-variation-settings", "font-display",
	"ascent-override", "descent-override", "line-gap-override", "size-adjust"}

// PropertyRule is an @property rule: a custom property's name (as a
// Decl names it), and its syntax string, inherits flag and initial value
// (N 0 if missing).
type PropertyRule struct {
	Name     pagemem.Ref
	NameLen  uint32
	Hash     uint32
	Syntax   Value
	Initial  Value
	Inherits bool
}

// Keyframes is an @keyframes rule: its name and its keyframes,
// Frames[First:First+N] in source order.
type Keyframes struct {
	Hash     uint32
	Name     pagemem.Ref
	NameLen  uint32
	First, N uint32
}

// Frame is one keyframe offset of a keyframe rule (a rule listing several
// offsets makes one Frame each) and its declarations.
type Frame struct {
	Offset        float32
	Decls, NDecls uint32
}

// CounterStyle is an @counter-style rule: its name, an identifier token,
// and the values of its descriptors, N 0 where missing.
type CounterStyle struct {
	Name                                        Value
	System, Symbols, Additive, Negative, Prefix Value
	Suffix, Range, Pad, Fallback                Value
}

// PaletteValues is an @font-palette-values rule: its name, a dashed
// identifier token, and its descriptors, PaletteDecls[From:To] in the
// order given.
type PaletteValues struct {
	Name     Value
	From, To uint32
}

// PaletteDecl is a descriptor of an @font-palette-values rule.
type PaletteDecl struct {
	Desc uint8 // PaletteFamily, PaletteBase or PaletteOverride
	V    Value
}

// The descriptors of @font-palette-values.
const (
	PaletteFamily = iota
	PaletteBase
	PaletteOverride
)

// Value is a declaration's value: N tokens at Toks.
type Value struct {
	Toks pagemem.Ref
	N    uint32
}

// Tokens reads v's tokens.
func (s *Sheet) Tokens(v Value) []Token { return TokensAt(s.Mem, v.Toks, v.N) }

// Layer is a named cascade layer. Rank orders layers for the cascade:
// later-declared layers win, and rules outside any layer win over all.
type Layer struct {
	Parent  uint32
	Hash    uint32
	Name    pagemem.Ref
	NameLen uint32
	Rank    uint32
	// use is the sheet's count of layer names read when it was last
	// named.
	use uint32
}

// Index bucket kinds.
const (
	KeyUniversal = iota
	KeyID
	KeyClass
	KeyTag
	KeyAttr
)

// Salts keep a tag, class and id of the same name apart in ancestor
// filters.
const (
	SaltTag   = 0x9e3779b9
	SaltClass = 0x85ebca6b
	SaltID    = 0xc2b2ae35
)

// Limits on @import.
const (
	maxImportDepth = 16
	maxImports     = 256
)

// Sheet is the compiled style sheets of one origin: rules, declarations,
// selectors and the rule index, all in the memory of its arena.
type Sheet struct {
	Mem   *pagemem.Memory
	arena *pagemem.Arena
	// tmp holds the tokens of the source being parsed.
	tmp      pagemem.Arena
	Rules    pagemem.Vec[Rule]
	Decls    pagemem.Vec[Decl]
	Sels     pagemem.Vec[Sel]
	Layers   pagemem.Vec[Layer]
	Fonts    pagemem.Vec[FontFace]
	Counters pagemem.Vec[CounterStyle]
	Palettes pagemem.Vec[PaletteValues]
	// PaletteDecls are the descriptors of Palettes.
	PaletteDecls pagemem.Vec[PaletteDecl]
	Scopes       pagemem.Vec[Scope]
	Containers   pagemem.Vec[Container]
	Properties   pagemem.Vec[PropertyRule]
	Keyframes    pagemem.Vec[Keyframes]
	Frames       pagemem.Vec[Frame]
	// ScopeRoot is the root of @scope rules without a prelude in the
	// sources added next: the parent element of their <style> or <link>.
	ScopeRoot dom.Ref
	// Tree is the shadow tree of the style sheets being added (see
	// Rule.Tree).
	Tree   uint32
	Media  Media
	Props  Props
	Import Import
	// ResolveURL, if set, makes the url() references of a sheet with a base
	// URL absolute, so they keep meaning the same once rules from different
	// sheets mix.
	ResolveURL func(base string, ref []byte) []byte

	sp       selParser
	imports  int
	urls     [maxImportDepth]uint32 // hashes of the sheets being imported, for cycles
	nurls    int
	anon     uint32
	layerUse int         // the cascade layer names and anonymous layers read
	isName   pagemem.Ref // "isscope", for the selectors that nesting makes
	buckets  pagemem.Vec[bucket]
	lists    pagemem.Vec[Entry]
	univ     pagemem.Vec[Entry]
	AncRules int // rules with ancestor hashes
	finished bool
	inited   bool
	fs       features
}

type bucket struct {
	Hash  uint32
	Key   uint8
	_     [3]byte
	First uint32
	Count uint32
}

// NewSheet starts an empty sheet in arena a.
func NewSheet(a *pagemem.Arena, media Media, props Props) *Sheet {
	s := &Sheet{Mem: a.Memory(), arena: a, Media: media, Props: props}
	s.init()
	return s
}

// Init sets up a Sheet value in place. Its working memory is taken when
// the first source is added.
func (s *Sheet) Init(a *pagemem.Arena, media Media, props Props) {
	*s = Sheet{Mem: a.Memory(), arena: a, Media: media, Props: props}
}

func (s *Sheet) init() {
	if s.inited {
		return
	}
	s.inited = true
	a := s.arena
	s.Rules = pagemem.NewVec[Rule](a, 64)
	s.Decls = pagemem.NewVec[Decl](a, 256)
	s.Sels = pagemem.NewVec[Sel](a, 256)
	// A large site's sheet grows these to megabytes by doubling.
	s.Rules.GrowAlone()
	s.Decls.GrowAlone()
	s.Sels.GrowAlone()
	s.Layers = pagemem.NewVec[Layer](a, 4)
	s.Layers.Push(Layer{}) // 0: outside any layer
	s.Fonts = pagemem.NewVec[FontFace](a, 0)
	s.Counters = pagemem.NewVec[CounterStyle](a, 0)
	s.Palettes = pagemem.NewVec[PaletteValues](a, 0)
	s.PaletteDecls = pagemem.NewVec[PaletteDecl](a, 0)
	s.Scopes = pagemem.NewVec[Scope](a, 1)
	s.Scopes.Push(Scope{}) // 0: outside any @scope
	s.Containers = pagemem.NewVec[Container](a, 1)
	s.Containers.Push(Container{}) // 0: outside any @container
	s.Properties = pagemem.NewVec[PropertyRule](a, 0)
	s.Keyframes = pagemem.NewVec[Keyframes](a, 0)
	s.Frames = pagemem.NewVec[Frame](a, 0)
	s.sp.out = &s.Sels
	s.sp.tmp = pagemem.NewVec[Sel](a, 32)
	s.sp.items = pagemem.NewVec[[3]uint32](a, 16)
	s.Sels.Push(Sel{}) // index 0 is never a selector, so Sub 0 means none
}

// Add parses a style sheet's source; base is its URL for @import.
func (s *Sheet) Add(src []byte, base string) {
	s.add(src, base, 0)
}

// AddRef parses n bytes of source already in the sheet's memory.
func (s *Sheet) AddRef(src pagemem.Ref, n uint32, base string) {
	s.parseSource(src, n, base, 0)
}

func (s *Sheet) add(src []byte, base string, layer uint32) {
	ref := s.arena.Bytes(src)
	s.parseSource(ref, uint32(len(src)), base, layer)
}

func (s *Sheet) parseSource(ref pagemem.Ref, n uint32, base string, layer uint32) {
	s.init()
	s.finished = false
	if n >= 3 && s.Mem.U8(ref) == 0xef && s.Mem.U8(ref+1) == 0xbb && s.Mem.U8(ref+2) == 0xbf {
		ref, n = ref+3, n-3
	}
	// The tokens last only as long as the parse: the values read later
	// (declarations', descriptors', conditions') are copied out of them.
	// A sheet it imports is parsed in the middle of it.
	outer := s.tmp
	s.tmp.Init(s.Mem)
	defer func() {
		s.tmp.Reset()
		s.tmp = outer
	}()
	tmp := &s.tmp
	toks := pagemem.NewVec[Token](tmp, int(n/4)+8)
	Tokenize(s.arena, ref, n, &toks)
	if base != "" && s.ResolveURL != nil {
		s.resolveURLs(toks.Slice(), base)
	}
	p := parser{t: toks.Slice(), mem: s.Mem, end: toks.Len() - 1, ends: blockEnds(tmp, toks.Slice())}
	c := sheetCtx{s: s, base: base, layer: layer, tokBase: toks.Ref(), tmp: tmp, imports: true, nsOK: true}
	c.rules(&p, true)
}

// keepTokens copies the n tokens at r to a.
func keepTokens(a *pagemem.Arena, r pagemem.Ref, n uint32) pagemem.Ref {
	if n == 0 {
		return 0
	}
	k := a.AllocUninit(n*tokenSize, 8)
	copy(a.Memory().Slice(k, n*tokenSize), a.Memory().Slice(r, n*tokenSize))
	return k
}

// value is the n tokens from token i of the source being parsed, as a
// Value kept after the parse.
func (c *sheetCtx) value(i, n int) Value {
	r := c.tokBase + uint32(i)*tokenSize
	if c.tmp != nil {
		r = keepTokens(c.s.arena, r, uint32(n))
	}
	return Value{Toks: r, N: uint32(n)}
}

// keep is the arena the values of the source being parsed are copied to,
// nil if its tokens are kept.
func (c *sheetCtx) keep() *pagemem.Arena {
	if c.tmp == nil {
		return nil
	}
	return c.s.arena
}

// scratch is the arena for what the parse needs only while it runs.
func (c *sheetCtx) scratch() *pagemem.Arena {
	if c.tmp == nil {
		return c.s.arena
	}
	return c.tmp
}

// sheetCtx is the state of parsing one sheet's rules.
type sheetCtx struct {
	s       *Sheet
	base    string
	layer   uint32
	scope   uint32
	tokBase pagemem.Ref
	// tmp holds the source's tokens, freed once it is parsed; nil if the
	// tokens are kept.
	tmp     *pagemem.Arena
	imports bool // @import is still allowed
	nsOK    bool // @namespace is still allowed
	ns      nsTable
	cont    uint32
	nest    selSrc // the style rule being compiled, for nested rules
	nesting bool   // nest is set
}

// rules consumes a list of rules: a whole sheet (top) or a group rule's
// block.
func (c *sheetCtx) rules(p *parser, top bool) {
	for {
		switch p.peek() {
		case EOF:
			return
		case Whitespace:
			p.i++
		case CDO, CDC:
			if top {
				p.i++
				continue
			}
			c.qualified(p, top)
		case Semicolon:
			if top {
				c.qualified(p, top)
				continue
			}
			p.i++
		case AtKeyword:
			c.at(p, p.atRule(!top))
		default:
			c.qualified(p, top)
		}
	}
}

func (c *sheetCtx) qualified(p *parser, top bool) {
	var pf, pt, bf, bt int
	var ok bool
	if top {
		pf, pt, bf, bt, ok = p.qualifiedRule(false, false)
	} else {
		mark := p.i
		if _, isDecl := p.declaration(true); isDecl {
			return // declarations aren't valid here
		}
		p.i = mark
		pf, pt, bf, bt, ok = p.qualifiedRule(true, true)
	}
	c.imports, c.nsOK = false, false
	if ok {
		c.styleRule(p, pf, pt, bf, bt)
	}
}

// selSrc is the source of a style rule's selector list: tokens [from, to)
// of t, which lives at base in page memory.
type selSrc struct {
	t        []Token
	ends     []int32
	base     pagemem.Ref
	from, to int
}

func (c *sheetCtx) styleRule(p *parser, pf, pt, bf, bt int) {
	sel := selSrc{t: p.t, ends: p.ends, base: c.tokBase, from: pf, to: pt}
	if hasNesting(p.t[pf:pt]) {
		var ok bool
		if sel, ok = c.expand(nil, sel); !ok {
			return
		}
	}
	c.nestedRule(sel, p, bf, bt)
}

// nestedRule compiles a style rule whose block may hold nested rules: each
// run of declarations becomes rules of sel, in order with the nested ones.
func (c *sheetCtx) nestedRule(sel selSrc, p *parser, bf, bt int) {
	s := c.s
	first := s.Rules.Len()
	if !c.selRules(sel) {
		return
	}
	s.Rules.Truncate(first)
	saved, savedNesting := c.nest, c.nesting
	c.nest, c.nesting = sel, true
	q := p.sub(bf, bt)
	c.ruleBody(&q)
	c.nest, c.nesting = saved, savedNesting
}

// selRules pushes a rule per complex selector of sel, or none if one is
// invalid.
func (c *sheetCtx) selRules(sel selSrc) bool {
	s := c.s
	sp := &s.sp
	sp.parser = parser{t: sel.t, mem: s.Mem, i: sel.from, end: sel.to, ends: sel.ends}
	sp.tokBase, sp.ns, sp.keep = sel.base, c.ns, c.keep()
	firstRule := s.Rules.Len()
	for {
		from := sp.i
		q := sp.parser
		end := from
		for end < sel.to && q.kind(end) != Comma {
			q.i = end
			q.component()
			end = q.i
		}
		sp.end = end
		sp.scoped = c.scope != 0
		start, spec, pseudo, ok := sp.complexSel(sp.scoped)
		if !ok || sp.i != end {
			s.Rules.Truncate(firstRule)
			return false
		}
		s.Rules.Push(Rule{Sel: start, Spec: spec, Pseudo: pseudo, Layer: c.layer, Scope: c.scope, Cont: c.cont, Tree: s.Tree, Order: uint32(s.Rules.Len())})
		sp.end = sel.to
		sp.i = end
		if sp.peek() != Comma {
			return true
		}
		sp.i++
	}
}

// ruleBody consumes a style rule's block, or the block of a group rule
// nested in one: declarations and nested rules.
func (c *sheetCtx) ruleBody(q *parser) {
	s := c.s
	ds := declSink{props: s.Props, out: &s.Decls, tokBase: c.tokBase, keep: c.keep()}
	first := s.Decls.Len()
	for {
		switch q.peek() {
		case EOF:
			c.flushDecls(first)
			return
		case Whitespace, Semicolon:
			q.i++
		case AtKeyword:
			c.flushDecls(first)
			c.at(q, q.atRule(true))
			first = s.Decls.Len()
		default:
			mark := q.i
			if d, ok := q.declaration(true); ok && ds.decl(q, d) {
				continue
			}
			q.i = mark
			pf, pt, bf, bt, ok := q.qualifiedRule(true, true)
			if !ok {
				continue
			}
			c.flushDecls(first)
			if sel, ok := c.expand(&c.nest, selSrc{t: q.t, ends: q.ends, base: c.tokBase, from: pf, to: pt}); ok {
				c.nestedRule(sel, q, bf, bt)
			}
			first = s.Decls.Len()
		}
	}
}

// flushDecls gives the declarations from first on to rules of the
// enclosing style rule's selectors.
func (c *sheetCtx) flushDecls(first int) {
	s := c.s
	n := uint32(s.Decls.Len() - first)
	if n == 0 {
		return
	}
	firstRule := s.Rules.Len()
	if !c.selRules(c.nest) {
		s.Decls.Truncate(first)
		return
	}
	for i := firstRule; i < s.Rules.Len(); i++ {
		r := s.Rules.At(i)
		r.Decls, r.NDecls = uint32(first), n
	}
}

// maxNestTokens bounds a nested rule's expanded selector list.
const maxNestTokens = 1 << 16

func hasNesting(t []Token) bool {
	for i := range t {
		if t[i].Kind == Delim && t[i].Ref == '&' {
			return true
		}
	}
	return false
}

// expand resolves a nested rule's selector list against its parent's: each
// & becomes :is(parent), and a selector without one is relative to it. At
// the top level (parent nil) & is :scope.
func (c *sheetCtx) expand(parent *selSrc, sel selSrc) (selSrc, bool) {
	s := c.s
	if s.isName == 0 {
		s.isName = s.arena.Bytes([]byte("isscope"))
	}
	out := pagemem.NewVec[Token](c.scratch(), sel.to-sel.from+16)
	over := false
	group := func() {
		if parent == nil {
			out.Push(Token{Kind: Colon})
			out.Push(Token{Kind: Ident, Ref: s.isName + 2, Len: 5})
			return
		}
		if out.Len()+parent.to-parent.from > maxNestTokens {
			over = true
			return
		}
		out.Push(Token{Kind: Colon})
		out.Push(Token{Kind: Function, Ref: s.isName, Len: 2})
		for _, t := range parent.t[parent.from:parent.to] {
			out.Push(t)
		}
		out.Push(Token{Kind: RParen})
	}
	t := sel.t
	i := sel.from
	for {
		for i < sel.to && t[i].Kind == Whitespace {
			i++
		}
		end := i
		q := parser{t: t, mem: s.Mem, i: i, end: sel.to, ends: sel.ends}
		for end < sel.to && q.kind(end) != Comma {
			q.i = end
			q.component()
			end = q.i
		}
		last := end
		for last > i && t[last-1].Kind == Whitespace {
			last--
		}
		if hasNesting(t[i:last]) {
			for j := i; j < last; j++ {
				if t[j].Kind != Delim || t[j].Ref != '&' {
					out.Push(t[j])
					continue
				}
				if j+1 < last && (t[j+1].Kind == Ident || t[j+1].Kind == Delim && t[j+1].Ref == '*') {
					j++
					out.Push(t[j])
				}
				group()
			}
		} else if parent != nil {
			group()
			out.Push(Token{Kind: Whitespace})
			for j := i; j < last; j++ {
				out.Push(t[j])
			}
		} else {
			for j := i; j < last; j++ {
				out.Push(t[j])
			}
		}
		if over || out.Len() > maxNestTokens {
			return selSrc{}, false
		}
		if end >= sel.to {
			break
		}
		out.Push(t[end])
		i = end + 1
	}
	return selSrc{t: out.Slice(), ends: blockEnds(c.scratch(), out.Slice()), base: out.Ref(), from: 0, to: out.Len()}, true
}

// declSink appends a block's declarations to out and ignores nested
// rules.
type declSink struct {
	props   Props
	out     *pagemem.Vec[Decl]
	tokBase pagemem.Ref
	keep    *pagemem.Arena // where the values are copied to, if set
}

func (ds *declSink) decl(p *parser, d declaration) bool {
	decl, ok := MakeDecl(ds.props, p.mem, p.t, ds.tokBase, d)
	if ok {
		if ds.keep != nil {
			decl.Toks = keepTokens(ds.keep, decl.Toks, decl.N)
		}
		ds.out.Push(decl)
	}
	return ok
}

// MakeDecl builds the Decl of a parsed declaration, or reports that its
// property isn't supported.
func MakeDecl(props Props, mem *pagemem.Memory, t []Token, tokBase pagemem.Ref, d declaration) (Decl, bool) {
	nt := &t[d.Name]
	name := Text(mem, nt)
	decl := Decl{Toks: tokBase + uint32(d.From)*tokenSize, N: uint32(d.To - d.From)}
	if d.Important {
		decl.Important = 1
	}
	if isCustomName(name) {
		decl.Prop = PropCustom
		decl.Name, decl.NameLen = nt.Ref, nt.Len
		decl.Hash = hashExact(name)
	} else {
		id, ok := props.Lookup(name)
		if !ok {
			return decl, false
		}
		decl.Prop = id
		if d.To == d.From {
			return decl, false
		}
	}
	v := t[d.From:d.To]
	if decl.Prop == PropCustom && !declarationValue(mem, v) {
		return decl, false
	}
	hasVar, ok := checkVars(mem, v)
	if !ok {
		return decl, false
	}
	if hasVar {
		decl.Var = 1
	}
	return decl, true
}

// declarationValue checks the <declaration-value> production: no bad
// strings or URLs, no unmatched closing brackets, no top-level semicolons
// and no "!".
func declarationValue(mem *pagemem.Memory, t []Token) bool {
	depth := 0
	for i := range t {
		switch t[i].Kind {
		case BadString, BadURL:
			return false
		case Function, LParen, LBracket, LBrace:
			depth++
		case RParen, RBracket, RBrace:
			depth--
			if depth < 0 {
				return false
			}
		case Semicolon:
			if depth == 0 {
				return false
			}
		case Delim:
			if t[i].Ref == '!' && depth == 0 {
				return false
			}
		}
	}
	return true
}

// checkVars validates a value with var() or env(): the whole value must be
// a valid declaration value and no reference may be empty. The name inside
// is only checked when substituted.
func checkVars(mem *pagemem.Memory, t []Token) (found, ok bool) {
	for i := 0; i < len(t); i++ {
		if t[i].Kind != Function {
			continue
		}
		name := Text(mem, &t[i])
		if !equalFold(name, "var") && !equalFold(name, "env") && !equalFold(name, "attr") {
			continue
		}
		found = true
		j := i + 1
		for j < len(t) && t[j].Kind == Whitespace {
			j++
		}
		if j == len(t) || t[j].Kind == RParen {
			return found, false
		}
		// The fallback, after the first top-level comma, is itself a
		// declaration value.
		depth := 0
	scan:
		for k := i + 1; k < len(t); k++ {
			switch t[k].Kind {
			case Function, LParen, LBracket, LBrace:
				depth++
			case RParen, RBracket, RBrace:
				if depth == 0 {
					break scan
				}
				depth--
			case Comma:
				if depth == 0 {
					end := k + 1
					for d := 0; end < len(t); end++ {
						switch t[end].Kind {
						case Function, LParen, LBracket, LBrace:
							d++
						case RParen, RBracket, RBrace:
							d--
						}
						if d < 0 {
							break
						}
					}
					if !declarationValue(mem, t[k+1:end]) {
						return found, false
					}
					break scan
				}
			}
		}
	}
	if found && !declarationValue(mem, t) {
		return found, false
	}
	return found, true
}

// hashExact is FNV-1a over b as is (custom property names are
// case-sensitive).
func hashExact(b []byte) uint32 {
	h := uint32(2166136261)
	for _, c := range b {
		h = (h ^ uint32(c)) * 16777619
	}
	return h
}

// HashExact hashes a custom property name.
func HashExact(b []byte) uint32 { return hashExact(b) }

func (c *sheetCtx) prelude(p *parser, r atRule) parser {
	return p.sub(r.PreludeFrom, r.PreludeTo)
}

// namespaceRule records @namespace [prefix] url.
func (c *sheetCtx) namespaceRule(p *parser, r atRule) {
	q := c.prelude(p, r)
	q.skipWS()
	var name pagemem.Ref
	var n uint32
	if q.peek() == Ident {
		name, n = q.t[q.i].Ref, q.t[q.i].Len
		q.i++
		q.skipWS()
	}
	var url []byte
	switch t := &q.t[q.i]; {
	case q.peek() == String, q.peek() == URL:
		url = Text(q.mem, t)
		q.i++
	case q.peek() == Function && equalFold(Text(q.mem, t), "url"):
		q.i++
		q.skipWS()
		if q.peek() != String {
			return
		}
		url = Text(q.mem, &q.t[q.i])
		q.i++
		q.skipWS()
		if q.peek() != RParen {
			return
		}
		q.i++
	default:
		return
	}
	q.skipWS()
	if q.peek() != EOF {
		return
	}
	c.imports = false
	c.ns.declare(q.mem, name, n, nsCode(url))
}

func (c *sheetCtx) block(p *parser, r atRule) parser {
	return p.sub(r.BlockFrom, r.BlockTo)
}

// body consumes a group rule's block: rules, or inside a style rule its
// declarations and nested rules.
func (c *sheetCtx) body(b *parser) {
	if c.nesting {
		c.ruleBody(b)
		return
	}
	c.rules(b, false)
}

func (c *sheetCtx) at(p *parser, r atRule) {
	s := c.s
	name := Text(p.mem, &p.t[r.Name])
	switch {
	case equalFold(name, "charset"):
		return
	case equalFold(name, "import"):
		if c.imports && r.BlockFrom < 0 {
			c.importRule(p, r)
		}
		return
	case equalFold(name, "namespace"):
		if c.nsOK && r.BlockFrom < 0 {
			c.namespaceRule(p, r)
		}
		return
	case equalFold(name, "layer"):
		q := c.prelude(p, r)
		if r.BlockFrom < 0 {
			// @layer a, b; declares layers in order.
			for {
				q.skipWS()
				if _, ok := c.layerName(&q, c.layer); !ok {
					break
				}
				q.skipWS()
				if q.peek() != Comma {
					break
				}
				q.i++
			}
			return
		}
		c.imports, c.nsOK = false, false
		q.skipWS()
		var id uint32
		if q.peek() == EOF {
			s.anon++
			id = c.newLayer(c.layer, 0, 0, s.anon)
		} else {
			var ok bool
			if id, ok = c.layerName(&q, c.layer); !ok {
				return
			}
			q.skipWS()
			if q.peek() != EOF {
				return
			}
		}
		saved := c.layer
		c.layer = id
		b := c.block(p, r)
		c.body(&b)
		c.layer = saved
		return
	}
	c.imports, c.nsOK = false, false
	if r.BlockFrom < 0 {
		return
	}
	switch {
	case equalFold(name, "media"):
		if q := p.sub(r.PreludeFrom, r.PreludeTo); s.Media.matchMedia(&q) {
			b := c.block(p, r)
			c.body(&b)
		}
	case equalFold(name, "supports"):
		q := c.prelude(p, r)
		if v, ok := c.supportsCondition(&q); ok && v && q.peek() == EOF {
			b := c.block(p, r)
			c.body(&b)
		}
	case equalFold(name, "container"):
		c.containerRule(p, r)
	case c.nesting:
	case equalFold(name, "property"):
		c.propertyRule(p, r)
	case equalFold(name, "keyframes"), equalFold(name, "-webkit-keyframes"):
		c.keyframesRule(p, r)
	case equalFold(name, "font-face"):
		q := c.prelude(p, r)
		q.skipWS()
		if q.peek() == EOF {
			c.fontFace(p, r)
		}
	case equalFold(name, "scope"):
		c.scopeRule(p, r)
	case equalFold(name, "counter-style"):
		c.counterStyle(p, r)
	case equalFold(name, "font-palette-values"):
		c.paletteValues(p, r)
	}
}

// paletteValues records @font-palette-values <dashed-ident> {
// descriptors }.
func (c *sheetCtx) paletteValues(p *parser, r atRule) {
	q := c.prelude(p, r)
	q.skipWS()
	if q.peek() != Ident {
		return
	}
	pv := PaletteValues{Name: c.value(q.i, 1)}
	if name := Text(q.mem, &q.t[q.i]); len(name) < 2 || name[0] != '-' || name[1] != '-' {
		return
	}
	q.i++
	q.skipWS()
	if q.peek() != EOF {
		return
	}
	q = c.block(p, r)
	pv.From = uint32(c.s.PaletteDecls.Len())
	for q.peek() != EOF {
		if k := q.peek(); k == Whitespace || k == Semicolon {
			q.i++
			continue
		}
		mark := q.i
		d, ok := q.declaration(true)
		if q.i == mark {
			q.i++
		}
		if !ok || d.Important || d.To == d.From {
			continue
		}
		v := c.value(d.From, d.To-d.From)
		switch name := Text(q.mem, &q.t[d.Name]); {
		case equalFold(name, "font-family"):
			c.s.PaletteDecls.Push(PaletteDecl{PaletteFamily, v})
		case equalFold(name, "base-palette"):
			c.s.PaletteDecls.Push(PaletteDecl{PaletteBase, v})
		case equalFold(name, "override-colors"):
			c.s.PaletteDecls.Push(PaletteDecl{PaletteOverride, v})
		}
	}
	pv.To = uint32(c.s.PaletteDecls.Len())
	c.s.Palettes.Push(pv)
}

// containerRule compiles @container [<name>] <condition> { rules }.
func (c *sheetCtx) containerRule(p *parser, r atRule) {
	s := c.s
	q := c.prelude(p, r)
	q.skipWS()
	ct := Container{Parent: c.cont}
	if q.peek() == Ident {
		w := Text(q.mem, &q.t[q.i])
		if !equalFold(w, "not") {
			if equalFold(w, "and") || equalFold(w, "or") || equalFold(w, "none") || equalFold(w, "default") {
				return
			}
			ct.Name = hashExact(w)
			q.i++
			q.skipWS()
		}
	}
	from := q.i
	if q.peek() == EOF {
		return
	}
	cond := q.sub(from, q.end)
	md := Media{Width: 1, Height: 1, container: ContainerSize}
	if _, ok := md.condition(&cond, true); !ok || cond.peek() != EOF {
		return
	}
	for i := from; i < q.end; i++ {
		if q.t[i].Kind != Ident {
			continue
		}
		switch w := Text(q.mem, &q.t[i]); {
		case equalFold(w, "height"), equalFold(w, "min-height"), equalFold(w, "max-height"),
			equalFold(w, "block-size"), equalFold(w, "min-block-size"), equalFold(w, "max-block-size"),
			equalFold(w, "aspect-ratio"), equalFold(w, "min-aspect-ratio"), equalFold(w, "max-aspect-ratio"),
			equalFold(w, "orientation"):
			ct.Block = true
		}
	}
	ct.Cond = c.value(from, q.end-from)
	s.Containers.Push(ct)
	saved := c.cont
	c.cont = uint32(s.Containers.Len() - 1)
	b := c.block(p, r)
	c.body(&b)
	c.cont = saved
}

// counterStyle records @counter-style <name> { descriptors }; none is not
// a valid name.
func (c *sheetCtx) counterStyle(p *parser, r atRule) {
	q := c.prelude(p, r)
	q.skipWS()
	if q.peek() != Ident {
		return
	}
	cs := CounterStyle{Name: c.value(q.i, 1)}
	name := Text(q.mem, &q.t[q.i])
	for _, w := range [...]string{"none", "inherit", "initial", "unset", "default", "revert", "revert-layer"} {
		if equalFold(name, w) {
			return
		}
	}
	q.i++
	q.skipWS()
	if q.peek() != EOF {
		return
	}
	q = c.block(p, r)
	for q.peek() != EOF {
		if k := q.peek(); k == Whitespace || k == Semicolon {
			q.i++
			continue
		}
		mark := q.i
		d, ok := q.declaration(true)
		if q.i == mark {
			q.i++
		}
		if !ok || d.Important || d.To == d.From {
			continue
		}
		v := c.value(d.From, d.To-d.From)
		switch name := Text(q.mem, &q.t[d.Name]); {
		case equalFold(name, "system"):
			cs.System = v
		case equalFold(name, "symbols"):
			cs.Symbols = v
		case equalFold(name, "additive-symbols"):
			cs.Additive = v
		case equalFold(name, "negative"):
			cs.Negative = v
		case equalFold(name, "prefix"):
			cs.Prefix = v
		case equalFold(name, "suffix"):
			cs.Suffix = v
		case equalFold(name, "range"):
			cs.Range = v
		case equalFold(name, "pad"):
			cs.Pad = v
		case equalFold(name, "fallback"):
			cs.Fallback = v
		}
	}
	c.s.Counters.Push(cs)
}

// scopeRule compiles @scope [(<scope-start>)] [to (<scope-end>)] { rules }.
// Its rules' selectors are relative to the scoping root, as are the limits
// and, in a nested @scope, the roots.
func (c *sheetCtx) scopeRule(p *parser, r atRule) {
	s := c.s
	q := c.prelude(p, r)
	list := func(relative bool) (uint32, bool) {
		q.skipWS()
		if q.peek() != LParen {
			return 0, false
		}
		from := q.i
		q.component()
		sp := &s.sp
		sp.parser = p.sub(from+1, q.i-1)
		sp.tokBase, sp.ns, sp.keep = c.tokBase, c.ns, c.keep()
		sp.scoped = relative
		h, _, ok := sp.list(false, relative)
		sp.scoped = false
		return h, ok
	}
	sc := Scope{Parent: c.scope}
	var ok bool
	q.skipWS()
	if q.peek() == LParen {
		if sc.Start, ok = list(c.scope != 0); !ok {
			return
		}
	} else if c.scope == 0 {
		sc.Root = s.ScopeRoot
	} else {
		sc.Start, sc.Root = s.Scopes.At(int(c.scope)).Start, s.Scopes.At(int(c.scope)).Root
		sc.Parent = s.Scopes.At(int(c.scope)).Parent
	}
	q.skipWS()
	if q.peek() == Ident && equalFold(Text(q.mem, &q.t[q.i]), "to") {
		q.i++
		if sc.End, ok = list(true); !ok {
			return
		}
	}
	q.skipWS()
	if q.peek() != EOF {
		return
	}
	s.Scopes.Push(sc)
	saved := c.scope
	c.scope = uint32(s.Scopes.Len() - 1)
	b := c.block(p, r)
	c.rules(&b, false)
	c.scope = saved
}

// keyframesRule compiles @keyframes name { offsets { declarations } }.
func (c *sheetCtx) keyframesRule(p *parser, r atRule) {
	s := c.s
	q := c.prelude(p, r)
	q.skipWS()
	if k := q.peek(); k != Ident && k != String {
		return
	}
	nt := &q.t[q.i]
	if q.peek() == Ident {
		if w := Text(q.mem, nt); equalFold(w, "none") || equalFold(w, "initial") || equalFold(w, "inherit") ||
			equalFold(w, "unset") || equalFold(w, "default") || equalFold(w, "revert") || equalFold(w, "revert-layer") {
			return
		}
	}
	q.i++
	q.skipWS()
	if q.peek() != EOF {
		return
	}
	kf := Keyframes{Hash: hashExact(Text(q.mem, nt)), Name: nt.Ref, NameLen: nt.Len, First: uint32(s.Frames.Len())}
	b := c.block(p, r)
	for b.peek() != EOF {
		if k := b.peek(); k == Whitespace || k == Semicolon {
			b.i++
			continue
		}
		if b.peek() == AtKeyword {
			b.atRule(true)
			continue
		}
		pf, pt, bf, bt, ok := b.qualifiedRule(true, false)
		if !ok {
			continue
		}
		first := s.Frames.Len()
		valid := true
		sel := b.sub(pf, pt)
		for {
			sel.skipWS()
			off := float32(-1)
			switch t := &sel.t[sel.i]; sel.peek() {
			case Ident:
				switch w := Text(sel.mem, t); {
				case equalFold(w, "from"):
					off = 0
				case equalFold(w, "to"):
					off = 1
				}
			case Percentage:
				if t.Num >= 0 && t.Num <= 100 {
					off = float32(t.Num / 100)
				}
			}
			if off < 0 {
				valid = false
				break
			}
			sel.i++
			s.Frames.Push(Frame{Offset: off})
			sel.skipWS()
			if sel.peek() != Comma {
				valid = sel.peek() == EOF
				break
			}
			sel.i++
		}
		if !valid {
			s.Frames.Truncate(first)
			continue
		}
		d0 := s.Decls.Len()
		ds := declSink{props: s.Props, out: &s.Decls, tokBase: c.tokBase, keep: c.keep()}
		blk := b.sub(bf, bt)
		blk.blockContents(&ds)
		kept := d0
		for i := d0; i < s.Decls.Len(); i++ {
			if s.Decls.At(i).Important == 0 {
				*s.Decls.At(kept) = *s.Decls.At(i)
				kept++
			}
		}
		s.Decls.Truncate(kept)
		for i := first; i < s.Frames.Len(); i++ {
			f := s.Frames.At(i)
			f.Decls, f.NDecls = uint32(d0), uint32(kept-d0)
		}
	}
	kf.N = uint32(s.Frames.Len()) - kf.First
	s.Keyframes.Push(kf)
}

// propertyRule records @property --name { syntax; inherits; initial-value }.
// The syntax and the initial value are checked when styles use it.
func (c *sheetCtx) propertyRule(p *parser, r atRule) {
	q := c.prelude(p, r)
	q.skipWS()
	if q.peek() != Ident {
		return
	}
	nt := &q.t[q.i]
	name := Text(q.mem, nt)
	q.i++
	q.skipWS()
	if !isCustomName(name) || q.peek() != EOF {
		return
	}
	pr := PropertyRule{Name: nt.Ref, NameLen: nt.Len, Hash: hashExact(name)}
	inherits := false
	b := c.block(p, r)
	for b.peek() != EOF {
		if k := b.peek(); k == Whitespace || k == Semicolon {
			b.i++
			continue
		}
		mark := b.i
		d, ok := b.declaration(true)
		if b.i == mark {
			b.i++
		}
		if !ok || d.Important {
			continue
		}
		v := c.value(d.From, d.To-d.From)
		switch dn := Text(b.mem, &b.t[d.Name]); {
		case equalFold(dn, "syntax"):
			if d.To-d.From == 1 && b.t[d.From].Kind == String {
				pr.Syntax = v
			}
		case equalFold(dn, "inherits"):
			if d.To-d.From == 1 && b.t[d.From].Kind == Ident {
				switch w := Text(b.mem, &b.t[d.From]); {
				case equalFold(w, "true"):
					pr.Inherits, inherits = true, true
				case equalFold(w, "false"):
					pr.Inherits, inherits = false, true
				}
			}
		case equalFold(dn, "initial-value"):
			pr.Initial = v
		}
	}
	if pr.Syntax.N == 0 || !inherits {
		return
	}
	c.s.Properties.Push(pr)
}

func (c *sheetCtx) fontFace(p *parser, r atRule) {
	var f FontFace
	q := c.block(p, r)
	for q.peek() != EOF {
		if k := q.peek(); k == Whitespace || k == Semicolon {
			q.i++
			continue
		}
		mark := q.i
		d, ok := q.declaration(true)
		if q.i == mark {
			q.i++
		}
		if !ok || d.Important || d.To == d.From {
			continue
		}
		v := c.value(d.From, d.To-d.From)
		switch name := Text(q.mem, &q.t[d.Name]); {
		case equalFold(name, "font-family"):
			f.Family = v
		case equalFold(name, "src"):
			f.Src = v
		case equalFold(name, "font-weight"):
			f.Weight = v
		case equalFold(name, "font-style"):
			f.Style = v
		case equalFold(name, "font-stretch"):
			f.Stretch = v
		case equalFold(name, "unicode-range"):
			f.UnicodeRange = v
		default:
			for i, m := range FontFaceMore {
				if equalFold(name, m) {
					f.More[i] = v
				}
			}
		}
	}
	if f.Family.N != 0 && f.Src.N != 0 {
		c.s.Fonts.Push(f)
	}
}

// layerName parses a dotted layer name and returns its layer, declaring it
// (and its parents) if new.
func (c *sheetCtx) layerName(q *parser, parent uint32) (uint32, bool) {
	if q.peek() != Ident {
		return 0, false
	}
	id := parent
	for {
		t := &q.t[q.i]
		id = c.newLayer(id, t.Ref, t.Len, 0)
		q.i++
		if q.peek() == Delim && q.t[q.i].Ref == '.' && q.kind(q.i+1) == Ident {
			q.i++
			continue
		}
		return id, true
	}
}

// newLayer finds or declares the layer named by (name, n) under parent; an
// anonymous layer is unique by its serial number.
func (c *sheetCtx) newLayer(parent uint32, name pagemem.Ref, n uint32, anon uint32) uint32 {
	s := c.s
	s.layerUse++
	h := anon
	if anon == 0 {
		h = hashExact(s.Mem.Slice(name, n))
	}
	if anon == 0 {
		ls := s.Layers.Slice()
		for i := 1; i < len(ls); i++ {
			if l := &ls[i]; l.Parent == parent && l.Hash == h && l.NameLen == n && string(s.Mem.Slice(l.Name, l.NameLen)) == string(s.Mem.Slice(name, n)) {
				l.use = uint32(s.layerUse)
				return uint32(i)
			}
		}
	}
	s.Layers.Push(Layer{Parent: parent, Hash: h, Name: name, NameLen: n, use: uint32(s.layerUse)})
	return uint32(s.Layers.Len() - 1)
}

func (c *sheetCtx) importRule(p *parser, r atRule) {
	s := c.s
	q := c.prelude(p, r)
	q.skipWS()
	var href []byte
	switch q.peek() {
	case String, URL:
		href = Text(q.mem, &q.t[q.i])
		q.i++
	case Function:
		if !equalFold(Text(q.mem, &q.t[q.i]), "url") {
			return
		}
		q.i++
		q.skipWS()
		if q.peek() != String {
			return
		}
		href = Text(q.mem, &q.t[q.i])
		q.i++
		q.skipWS()
		if q.peek() != RParen {
			return
		}
		q.i++
	default:
		return
	}
	layer := c.layer
	q.skipWS()
	if q.peek() == Ident && equalFold(q.ident(q.i), "layer") {
		q.i++
		s.anon++
		layer = c.newLayer(c.layer, 0, 0, s.anon)
	} else if q.peek() == Function && equalFold(Text(q.mem, &q.t[q.i]), "layer") {
		q.i++
		inner := q.sub(q.i, 0)
		q.close(RParen)
		inner.end = q.i - 1
		inner.skipWS()
		id, ok := c.layerName(&inner, c.layer)
		inner.skipWS()
		if !ok || inner.peek() != EOF {
			return
		}
		layer = id
	}
	q.skipWS()
	if q.peek() == Function && equalFold(Text(q.mem, &q.t[q.i]), "supports") {
		q.i++
		inner := q.sub(q.i, 0)
		q.close(RParen)
		inner.end = q.i - 1
		if !c.supportsArg(&inner) {
			return
		}
		q.skipWS()
	}
	if m := q.sub(q.i, q.end); !s.Media.matchMedia(&m) {
		return
	}
	if s.Import == nil || s.imports >= maxImports || s.nurls >= maxImportDepth {
		return
	}
	u, data, ok := s.Import(c.base, href)
	if !ok {
		return
	}
	h := hashExact([]byte(u))
	for _, x := range s.urls[:s.nurls] {
		if x == h {
			return
		}
	}
	s.imports++
	s.urls[s.nurls] = h
	s.nurls++
	s.add(data, u, layer)
	s.nurls--
}

// ParseDecls parses tokens (n of them at tokBase in mem, ending with EOF)
// as a style attribute: a list of declarations, appended to out.
func ParseDecls(props Props, mem *pagemem.Memory, tokBase pagemem.Ref, n uint32, out *pagemem.Vec[Decl]) {
	t := unsafeTokens(mem, tokBase, n)
	p := parser{t: t, mem: mem, end: len(t) - 1}
	ds := declSink{props: props, out: out, tokBase: tokBase}
	p.blockContents(&ds)
}

// resolveURLs rewrites the url() references in t against base.
func (s *Sheet) resolveURLs(t []Token, base string) {
	for i := range t {
		k := i
		switch {
		case t[i].Kind == URL:
		case t[i].Kind == Function && equalFold(Text(s.Mem, &t[i]), "url"):
			for k = i + 1; k < len(t) && t[k].Kind == Whitespace; k++ {
			}
			if k == len(t) || t[k].Kind != String {
				continue
			}
		default:
			continue
		}
		u := s.ResolveURL(base, Text(s.Mem, &t[k]))
		t[k].Ref, t[k].Len = s.arena.Bytes(u), uint32(len(u))
	}
}
