// Package html implements the WHATWG HTML parsing algorithm: the tokenizer
// state machine and tree construction with every insertion mode, building a
// page's DOM in its linear memory. All working state (the open-element
// stack, active formatting elements, token buffers) lives in a scratch arena.
package html

import (
	"bytes"
	"sync"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// Options configures a parse.
type Options struct {
	// Scripting is the scripting flag: when set, noscript content is raw
	// text, as in a browser that runs scripts.
	Scripting bool
	// Script, if set, is called with each HTML script element the parser
	// has just closed, where a browser runs it. in is the input there, for
	// document.write; it is good until Script returns.
	Script func(n dom.Ref, in *Input)
	// Meta, if set, is called with each HTML meta element the parser
	// puts in the document, as it does.
	Meta func(n dom.Ref)
	// Template, if set, is called with each HTML template element the
	// parser closes with its end tag.
	Template func(n dom.Ref)

	noFastPath bool // for tests: always take the full algorithm
}

type mode uint8

const (
	mInitial mode = iota
	mBeforeHTML
	mBeforeHead
	mInHead
	mInHeadNoscript
	mAfterHead
	mInBody
	mText
	mInTable
	mInTableText
	mInCaption
	mInColumnGroup
	mInTableBody
	mInRow
	mInCell
	mInTemplate
	mAfterBody
	mInFrameset
	mAfterFrameset
	mAfterAfterBody
	mAfterAfterFrameset
)

// parser is the tree construction stage. Its Vecs live in the scratch arena.
type parser struct {
	doc     *dom.Document
	scratch *pagemem.Arena
	t       tokenizer
	tok     tokenKind
	chars   []byte // the unprocessed part of a character token

	mode, originalMode mode
	stack              pagemem.Vec[open]
	afe                pagemem.Vec[dom.Ref] // active formatting elements; 0 is a marker
	templateModes      pagemem.Vec[mode]
	tableText          pagemem.Vec[byte]
	buf                pagemem.Vec[byte]

	docNode, head, form, context dom.Ref
	cur                          dom.Ref
	htmlCur                      bool
	openP, openTemplate          int

	scripting, framesetOK, foster, ignoreLF, done bool
	fast                                          bool
	// open is set while more input may come, as for a Stream: the end of
	// the input is not the end of the file.
	open     bool
	script   func(dom.Ref, *Input)
	meta     func(dom.Ref)
	template func(dom.Ref)
	// docMode is the mode of the document parsed into.
	docMode         *dom.Mode
	selectedContent bool // a selectedcontent element was inserted
}

// Parse builds the tree for src under doc.Root, using scratch for its working
// state. The caller resets scratch afterwards.
func Parse(doc *dom.Document, src []byte, scratch *pagemem.Arena) {
	ParseWith(doc, src, scratch, Options{})
}

// ParseWith is Parse with options.
func ParseWith(doc *dom.Document, src []byte, scratch *pagemem.Arena, opt Options) {
	if len(src) >= 3 && src[0] == 0xef && src[1] == 0xbb && src[2] == 0xbf {
		src = src[3:]
	}
	p := parsers.Get().(*parser)
	defer p.release()
	p.init(doc, src, scratch, opt)
	p.docNode = doc.Root
	p.run()
	doc.Title = Title(doc)
}

// ParseInto builds the tree for src under root, a document node of doc
// other than its own, as DOMParser parses a document apart from the
// page's, which keeps its mode and title.
func ParseInto(doc *dom.Document, root dom.Ref, src []byte, scratch *pagemem.Arena, opt Options) {
	p := parsers.Get().(*parser)
	defer p.release()
	p.init(doc, src, scratch, opt)
	var mode dom.Mode
	p.docNode, p.docMode = root, &mode
	p.run()
}

// Stream is a parse into a document of input that comes as it is
// written, as the parser document.open makes takes what document.write
// writes until document.close.
type Stream struct {
	p    *parser
	in   Input
	mode dom.Mode
}

// NewStream starts a parse into root, a document node of doc other than
// its own, as ParseInto does, of the input Write gives it until Close.
// Its working state lives in scratch until Close returns.
func NewStream(doc *dom.Document, root dom.Ref, scratch *pagemem.Arena, opt Options) *Stream {
	s := &Stream{p: new(parser)}
	p := s.p
	p.init(doc, nil, scratch, opt)
	p.docNode, p.docMode, p.open, p.fast = root, &s.mode, true, false
	s.in.p = p
	return s
}

// Write puts b at the end of the input and parses it, as document.write
// does: the scripts it holds run before Write returns, and a token it
// leaves unfinished waits for what is written next, or for Close.
func (s *Stream) Write(b []byte) { s.in.Write(b) }

// Close ends the input and parses what is left of it, as document.close
// does.
func (s *Stream) Close() {
	if s.p.done {
		return
	}
	s.p.open = false
	s.p.run()
}

// Quirks reports whether the document is in quirks mode, as its doctype,
// or its lack of one, has put it.
func (s *Stream) Quirks() bool { return s.mode == dom.Quirks }

// parsers keeps parsers for reuse: one a script's Input points to lives
// on the heap.
var parsers = sync.Pool{New: func() any { return new(parser) }}

func (p *parser) release() {
	*p = parser{}
	parsers.Put(p)
}

// ParseFragment runs the HTML fragment parsing algorithm (innerHTML) for src
// with context, an element of doc, and returns a new document fragment
// holding the resulting nodes.
func ParseFragment(doc *dom.Document, context dom.Ref, src []byte, scratch *pagemem.Arena, opt Options) dom.Ref {
	p := parsers.Get().(*parser)
	defer p.release()
	p.init(doc, src, scratch, opt)
	p.docNode = doc.NewFragment()
	p.context = context
	if doc.NS(context) == dom.NSHTML {
		switch doc.Tag(context) {
		case dom.TagTitle, dom.TagTextarea:
			p.t.state = sRCDATA
		case dom.TagStyle, dom.TagXmp, dom.TagIframe, dom.TagNoembed, dom.TagNoframes:
			p.t.state = sRAWTEXT
		case dom.TagScript:
			p.t.state = sScriptData
		case dom.TagNoscript:
			if p.scripting {
				p.t.state = sRAWTEXT
			}
		case dom.TagPlaintext:
			p.t.state = sPLAINTEXT
		}
	}
	root := doc.NewElement(dom.NSHTML, dom.TagHTML, nil)
	doc.Append(p.docNode, root)
	p.push(root)
	if doc.IsHTML(context, dom.TagTemplate) {
		p.templateModes.Push(mInTemplate)
	}
	p.resetMode()
	for n := context; n != 0; n = doc.Parent(n) {
		if doc.IsHTML(n, dom.TagForm) {
			p.form = n
			break
		}
	}
	p.run()
	frag := doc.NewFragment()
	doc.MoveChildren(root, frag)
	return frag
}

// init sets up a parser value; a parser lives on its caller's stack.
func (p *parser) init(doc *dom.Document, src []byte, scratch *pagemem.Arena, opt Options) {
	*p = parser{doc: doc, scratch: scratch, scripting: opt.Scripting, framesetOK: true, htmlCur: true, fast: !opt.noFastPath && opt.Script == nil, script: opt.Script, meta: opt.Meta, template: opt.Template, docMode: &doc.Mode}
	p.t.init(src, scratch)
	p.t.slow = opt.noFastPath
	p.stack = pagemem.NewVec[open](scratch, 64)
	p.afe = pagemem.NewVec[dom.Ref](scratch, 16)
	p.templateModes = pagemem.NewVec[mode](scratch, 8)
	p.tableText = pagemem.NewVec[byte](scratch, 64)
	p.buf = pagemem.NewVec[byte](scratch, 64)
}

func (p *parser) run() {
	for !p.done {
		if p.fast {
			p.fused()
		}
		p.tok = p.t.next()
		if p.tok == tkChars {
			p.chars = p.t.chars()
			if p.ignoreLF && p.chars[0] == '\n' {
				p.chars = p.chars[1:]
			}
			p.ignoreLF = false
			if len(p.chars) == 0 {
				continue
			}
		}
		p.ignoreLF = false
		for p.dispatch() {
		}
		if p.tok == tkEOF {
			p.done = true
		}
	}
	p.popTo(0)
}

// stepWithin processes the next token if it ends at input offset limit at
// the latest, and reports whether it did.
func (p *parser) stepWithin(limit int) bool {
	saved := p.t
	p.t.ranOut = false
	p.tok = p.t.next()
	if p.t.pos > limit && p.tok != tkEOF {
		p.t = saved
		return false
	}
	if p.open && p.cut(saved.pos) {
		p.t = saved
		return false
	}
	p.process()
	return true
}

// cut reports whether the token just read, from input offset from, may
// read otherwise once more input comes: one read up to the end of the
// input where more may come, but for text that can only go on as text,
// which drops the end of the file it read.
func (p *parser) cut(from int) bool {
	t := &p.t
	if !t.ranOut && p.tok != tkEOF && t.pending != tkEOF {
		return false
	}
	if !p.flushable(from) {
		return true
	}
	if t.pending == tkEOF {
		t.pending = tkNone
	}
	return false
}

// flushable reports whether the character token just read, from input
// offset from to the end of the input, is text whatever is written after
// it: read in the data state, holding no markup and not ending in what may
// be the start of a character reference.
func (p *parser) flushable(from int) bool {
	if p.tok != tkChars || p.t.state != sData {
		return false
	}
	s := p.t.src[from:p.t.pos]
	if bytes.IndexByte(s, '<') >= 0 {
		return false
	}
	if i := bytes.LastIndexByte(s, '&'); i >= 0 {
		for _, c := range s[i+1:] {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '#') {
				return true
			}
		}
		return false
	}
	return true
}

// process processes the token just read, as run does.
func (p *parser) process() {
	if p.tok == tkChars {
		p.chars = p.t.chars()
		if p.ignoreLF && p.chars[0] == '\n' {
			p.chars = p.chars[1:]
		}
		p.ignoreLF = false
		if len(p.chars) == 0 {
			return
		}
	}
	p.ignoreLF = false
	for p.dispatch() {
	}
	if p.tok == tkEOF {
		p.done = true
	}
}

// Input is the parser's input stream at the insertion point after the
// script it has just closed.
type Input struct {
	p    *parser
	tail int // the length of the input after the insertion point
}

// Write puts s into the input at the insertion point, which moves past
// it, and parses up to there, as document.write does: the scripts it
// holds run before Write returns. A token s leaves unfinished waits for
// what is written next, or for the rest of the input.
func (in *Input) Write(s []byte) {
	p := in.p
	if p == nil || p.done || len(s) == 0 {
		return
	}
	if bytes.IndexByte(s, '\r') >= 0 {
		s = normalizeNewlines(s, p.scratch)
	}
	t := &p.t
	waiting := len(t.src) - in.tail - t.pos
	// What is consumed of the input may be overwritten: the text written
	// goes there when it fits, once the input is a copy the parser owns.
	if !t.owned || t.pos < len(s) {
		head := max(2*len(s), 4096)
		rest := t.src[t.pos:]
		buf := pagemem.NewVec[byte](p.scratch, head+len(rest))
		buf.Resize(head)
		buf.AppendSlice(rest)
		t.src, t.pos, t.owned = buf.Slice(), head, true
	}
	copy(t.src[t.pos-len(s):], t.src[t.pos:t.pos+waiting])
	t.pos -= len(s)
	copy(t.src[t.pos+waiting:], s)
	t.hasNUL = t.hasNUL || bytes.IndexByte(s, 0) >= 0
	for !p.done && (t.pos < len(t.src)-in.tail || t.pending != 0) && p.stepWithin(len(t.src)-in.tail) {
	}
}

// dispatch processes the token once and reports whether it must be
// reprocessed (the insertion mode changed under it).
func (p *parser) dispatch() bool {
	if p.htmlCur && p.fast {
		switch p.mode {
		case mInBody:
			if p.fastInBody() {
				return false
			}
		case mInTable, mInTableBody, mInRow, mInCell:
			if p.fastTable() || p.mode == mInCell && p.fastInBody() {
				return false
			}
		}
	}
	if p.htmlRules() {
		return p.inMode(p.mode)
	}
	return p.foreignContent()
}

func (p *parser) inMode(m mode) bool {
	switch m {
	case mInitial:
		return p.initial()
	case mBeforeHTML:
		return p.beforeHTML()
	case mBeforeHead:
		return p.beforeHead()
	case mInHead:
		return p.inHead()
	case mInHeadNoscript:
		return p.inHeadNoscript()
	case mAfterHead:
		return p.afterHead()
	case mInBody:
		return p.inBody()
	case mText:
		return p.text()
	case mInTable:
		return p.inTable()
	case mInTableText:
		return p.inTableText()
	case mInCaption:
		return p.inCaption()
	case mInColumnGroup:
		return p.inColumnGroup()
	case mInTableBody:
		return p.inTableBody()
	case mInRow:
		return p.inRow()
	case mInCell:
		return p.inCell()
	case mInTemplate:
		return p.inTemplate()
	case mAfterBody:
		return p.afterBody()
	case mInFrameset:
		return p.inFrameset()
	case mAfterFrameset:
		return p.afterFrameset()
	case mAfterAfterBody:
		return p.afterAfterBody()
	case mAfterAfterFrameset:
		return p.afterAfterFrameset()
	}
	panic("html: bad insertion mode")
}

// htmlRules is the tree construction dispatcher's choice between the current
// insertion mode and the rules for foreign content.
func (p *parser) htmlRules() bool {
	if p.htmlCur {
		return true
	}
	d := p.doc
	n := p.adjustedCurrent()
	if d.NS(n) == dom.NSHTML || p.tok == tkEOF {
		return true
	}
	switch p.tok {
	case tkStartTag:
		if isMathMLTextIP(d, n) && p.t.tag != dom.TagMglyph && p.t.tag != dom.TagMalignmark {
			return true
		}
		if d.Is(n, dom.NSMathML, dom.TagAnnotationXML) && p.t.tag == dom.TagSvg {
			return true
		}
		return isHTMLIP(d, n)
	case tkChars:
		return isMathMLTextIP(d, n) || isHTMLIP(d, n)
	}
	return false
}

func isMathMLTextIP(d *dom.Document, n dom.Ref) bool {
	if d.NS(n) != dom.NSMathML {
		return false
	}
	switch d.Tag(n) {
	case dom.TagMi, dom.TagMo, dom.TagMn, dom.TagMs, dom.TagMtext:
		return true
	}
	return false
}

func isHTMLIP(d *dom.Document, n dom.Ref) bool {
	switch d.NS(n) {
	case dom.NSMathML:
		if d.Tag(n) != dom.TagAnnotationXML {
			return false
		}
		enc, _ := d.Attr(n, "encoding")
		return asciiEqualFold(enc, "text/html") || asciiEqualFold(enc, "application/xhtml+xml")
	case dom.NSSVG:
		switch d.Tag(n) {
		case dom.TagForeignObject, dom.TagDesc, dom.TagTitle:
			return true
		}
	}
	return false
}

// The stack of open elements.

// current is the current node, kept in p.cur: syncCur runs after every
// change to the stack.
func (p *parser) current() dom.Ref { return p.cur }

// htmlCur notes whether the stack is empty or the adjusted current node is
// an HTML element, the case where every token takes the insertion mode.
func (p *parser) syncCur() {
	n := p.stack.Len()
	if n == 0 {
		p.cur, p.htmlCur = 0, true
	} else {
		e := p.stack.At(n - 1)
		p.cur, p.htmlCur = e.n, e.ns == dom.NSHTML
		if n == 1 && p.context != 0 {
			p.htmlCur = p.doc.NS(p.context) == dom.NSHTML
		}
	}
	p.t.cdata = !p.htmlCur
}

func (p *parser) adjustedCurrent() dom.Ref {
	if p.context != 0 && p.stack.Len() == 1 {
		return p.context
	}
	return p.current()
}

func (p *parser) pop() {
	n := p.stack.Len() - 1
	if e := p.stack.At(n); e.flags&oWatched != 0 {
		p.removed(e)
	}
	p.stack.Truncate(n)
	p.syncCur()
}

// popTo shrinks the stack to n elements.
func (p *parser) popTo(n int) {
	s := p.stack.Slice()
	for i := len(s) - 1; i >= n; i-- {
		if s[i].flags&oWatched != 0 {
			p.removed(&s[i])
		}
	}
	p.stack.Truncate(n)
	p.syncCur()
}

func (p *parser) push(n dom.Ref) { p.pushEntry(openEntry(p.doc, n)) }

func (p *parser) pushEntry(e open) {
	if e.flags&oWatched != 0 {
		p.count(&e, 1)
	}
	p.stack.Push(e)
	p.cur, p.htmlCur = e.n, e.ns == dom.NSHTML
	if p.context != 0 && p.stack.Len() == 1 {
		p.htmlCur = p.doc.NS(p.context) == dom.NSHTML
	}
	p.t.cdata = !p.htmlCur
}

func (p *parser) stackAt(i int) dom.Ref { return p.stack.At(i).n }

func (p *parser) indexInStack(n dom.Ref) int {
	s := p.stack.Slice()
	for i := len(s) - 1; i >= 0; i-- {
		if s[i].n == n {
			return i
		}
	}
	return -1
}

func (p *parser) removeFromStack(n dom.Ref) {
	i := p.indexInStack(n)
	if i < 0 {
		return
	}
	p.removeStackAt(i)
}

func (p *parser) removeStackAt(i int) {
	if e := p.stack.At(i); e.flags&oWatched != 0 {
		p.removed(e)
	}
	s := p.stack.Slice()
	copy(s[i:], s[i+1:])
	p.stack.Truncate(len(s) - 1)
	p.syncCur()
}

func (p *parser) currentIs(t dom.Tag) bool { return p.doc.IsHTML(p.current(), t) }

// popUntil pops elements up to and including the nearest HTML element t.
func (p *parser) popUntil(tags ...dom.Tag) {
	s := p.stack.Slice()
	for i := len(s) - 1; i >= 0; i-- {
		if s[i].ns == dom.NSHTML {
			for _, t := range tags {
				if s[i].tag == t {
					p.popTo(i)
					return
				}
			}
		}
	}
	p.popTo(0)
}

func (p *parser) popUntilNode(n dom.Ref) {
	for p.stack.Len() > 0 {
		c := p.current()
		p.pop()
		if c == n {
			return
		}
	}
}

// count tracks how many p and template elements are open, so the common
// "p in button scope" and "template on the stack" checks need no scan of a
// deep stack.
func (p *parser) count(e *open, delta int) {
	if e.ns != dom.NSHTML {
		return
	}
	switch e.tag {
	case dom.TagP:
		p.openP += delta
	case dom.TagTemplate:
		p.openTemplate += delta
	}
}

func (p *parser) hasInStack(t dom.Tag) bool {
	if t == dom.TagTemplate {
		return p.openTemplate > 0
	}
	s := p.stack.Slice()
	for i := len(s) - 1; i >= 0; i-- {
		if s[i].is(t) {
			return true
		}
	}
	return false
}

type scope uint8

const (
	scopeDefault scope = iota
	scopeListItem
	scopeButton
	scopeTable
)

// open is an entry of the stack of open elements. It keeps the element's
// namespace, tag and the flags below so scans of the stack don't read the
// DOM.
type open struct {
	n     dom.Ref
	tag   dom.Tag
	ns    dom.Namespace
	flags uint16
}

const (
	oSpecial = 1 << iota
	oScope   // a boundary of every scope but table scope
	oList    // ol, ul: a list item scope boundary
	oButton  // a button scope boundary
	oTable   // html, table, template: a table scope boundary
	oImpliedEnd
	oImpliedEndAll
	oWatched // p, template, option: push and pop do more than move the stack
)

var scopeFlags = [...]uint16{
	scopeDefault:  oScope,
	scopeListItem: oScope | oList,
	scopeButton:   oScope | oButton,
	scopeTable:    oTable,
}

var htmlOpenFlags = func() (f [256]uint16) {
	for t, tf := range tagFlags {
		if tf&fSpecial != 0 {
			f[t] |= oSpecial
		}
		if tf&fScope != 0 {
			f[t] |= oScope
		}
		if tf&fImpliedEnd != 0 {
			f[t] |= oImpliedEnd
		}
		if tf&fImpliedEndAll != 0 {
			f[t] |= oImpliedEndAll
		}
	}
	f[dom.TagP] |= oWatched
	f[dom.TagTemplate] |= oWatched
	f[dom.TagOption] |= oWatched
	f[dom.TagOl] |= oList
	f[dom.TagUl] |= oList
	f[dom.TagButton] |= oButton
	f[dom.TagHTML] |= oTable
	f[dom.TagTable] |= oTable
	f[dom.TagTemplate] |= oTable
	return f
}()

func openEntry(d *dom.Document, n dom.Ref) open {
	tag, ns := d.Tag(n), d.NS(n)
	if ns == dom.NSHTML {
		return open{n: n, tag: tag, ns: ns, flags: htmlOpenFlags[tag]}
	}
	return open{n: n, tag: tag, ns: ns, flags: foreignFlags(ns, tag)}
}

func foreignFlags(ns dom.Namespace, t dom.Tag) uint16 {
	switch ns {
	case dom.NSMathML:
		switch t {
		case dom.TagMi, dom.TagMo, dom.TagMn, dom.TagMs, dom.TagMtext, dom.TagAnnotationXML:
			return oSpecial | oScope
		}
	case dom.NSSVG:
		switch t {
		case dom.TagForeignObject, dom.TagDesc, dom.TagTitle:
			return oSpecial | oScope
		}
	}
	return 0
}

func (e *open) is(t dom.Tag) bool { return e.tag == t && e.ns == dom.NSHTML }

// inScope reports whether an HTML element t is in scope s.
func (p *parser) inScope(s scope, tags ...dom.Tag) bool {
	st := p.stack.Slice()
	boundary := scopeFlags[s]
	for i := len(st) - 1; i >= 0; i-- {
		e := &st[i]
		if e.ns == dom.NSHTML {
			for _, t := range tags {
				if e.tag == t {
					return true
				}
			}
		}
		if e.flags&boundary != 0 {
			return false
		}
	}
	return false
}

func (p *parser) nodeInScope(target dom.Ref) bool {
	st := p.stack.Slice()
	for i := len(st) - 1; i >= 0; i-- {
		if st[i].n == target {
			return true
		}
		if st[i].flags&oScope != 0 {
			return false
		}
	}
	return false
}

func (p *parser) generateImpliedEndTags(except dom.Tag) {
	p.popImplied(oImpliedEnd, except)
}

func (p *parser) generateAllImpliedEndTags() {
	p.popImplied(oImpliedEnd|oImpliedEndAll, dom.TagNone)
}

func (p *parser) popImplied(flags uint16, except dom.Tag) {
	st := p.stack.Slice()
	i := len(st)
	for i > 0 && st[i-1].ns == dom.NSHTML && st[i-1].flags&flags != 0 && st[i-1].tag != except {
		i--
	}
	if i < len(st) {
		p.popTo(i)
	}
}

func (p *parser) isSpecial(n dom.Ref) bool {
	e := openEntry(p.doc, n)
	return e.flags&oSpecial != 0
}

func (p *parser) specialAt(i int) bool { return p.stack.At(i).flags&oSpecial != 0 }

func (p *parser) closeP() {
	p.generateImpliedEndTags(dom.TagP)
	p.popUntil(dom.TagP)
}

func (p *parser) closePInButtonScope() {
	if p.openP > 0 && p.inScope(scopeButton, dom.TagP) {
		p.closeP()
	}
}

// resetMode is "reset the insertion mode appropriately".
func (p *parser) resetMode() {
	d := p.doc
	for i := p.stack.Len() - 1; i >= 0; i-- {
		n := p.stackAt(i)
		last := i == 0
		if last && p.context != 0 {
			n = p.context
		}
		if d.NS(n) != dom.NSHTML {
			if last {
				p.mode = mInBody
				return
			}
			continue
		}
		switch d.Tag(n) {
		case dom.TagTd, dom.TagTh:
			if !last {
				p.mode = mInCell
				return
			}
		case dom.TagTr:
			p.mode = mInRow
			return
		case dom.TagTbody, dom.TagThead, dom.TagTfoot:
			p.mode = mInTableBody
			return
		case dom.TagCaption:
			p.mode = mInCaption
			return
		case dom.TagColgroup:
			p.mode = mInColumnGroup
			return
		case dom.TagTable:
			p.mode = mInTable
			return
		case dom.TagTemplate:
			p.mode = *p.templateModes.Last()
			return
		case dom.TagHead:
			if !last {
				p.mode = mInHead
				return
			}
		case dom.TagBody:
			p.mode = mInBody
			return
		case dom.TagFrameset:
			p.mode = mInFrameset
			return
		case dom.TagHTML:
			if p.head == 0 {
				p.mode = mBeforeHead
			} else {
				p.mode = mAfterHead
			}
			return
		}
		if last {
			p.mode = mInBody
			return
		}
	}
}

// Inserting nodes.

// insertionPlace is the appropriate place for inserting a node, with
// override as the target if set, as (parent, before); before 0 appends.
func (p *parser) insertionPlace(override dom.Ref) (parent, before dom.Ref) {
	d := p.doc
	target := override
	if target == 0 {
		target = p.current()
	}
	if p.foster && d.NS(target) == dom.NSHTML {
		switch d.Tag(target) {
		case dom.TagTable, dom.TagTbody, dom.TagTfoot, dom.TagThead, dom.TagTr:
			lastTemplate, lastTable := -1, -1
			for i := p.stack.Len() - 1; i >= 0 && (lastTemplate < 0 || lastTable < 0); i-- {
				n := p.stackAt(i)
				if lastTemplate < 0 && d.IsHTML(n, dom.TagTemplate) {
					lastTemplate = i
				}
				if lastTable < 0 && d.IsHTML(n, dom.TagTable) {
					lastTable = i
				}
			}
			switch {
			case lastTemplate >= 0 && (lastTable < 0 || lastTemplate > lastTable):
				return d.TemplateContents(p.stackAt(lastTemplate)), 0
			case lastTable < 0:
				target = p.stackAt(0)
			default:
				table := p.stackAt(lastTable)
				if par := d.Parent(table); par != 0 {
					return par, table
				}
				target = p.stackAt(lastTable - 1)
			}
		}
	}
	if d.IsHTML(target, dom.TagTemplate) {
		return d.TemplateContents(target), 0
	}
	return target, 0
}

func (p *parser) insertAt(n, parent, before dom.Ref) { p.doc.InsertBefore(parent, n, before) }

// maxDepth is how many elements may be open before the parser puts an
// element or a comment beside the current node rather than in it, as
// Chrome's HTMLConstructionSite::AttachLater does past
// kMaximumHTMLParserDOMTreeDepth: no tree it builds is deeper.
const maxDepth = 512

// shallow is parent, or its parent once the elements open are maxDepth.
func (p *parser) shallow(parent dom.Ref) dom.Ref {
	if p.stack.Len() > maxDepth {
		if up := p.doc.Parent(parent); up != 0 {
			return up
		}
	}
	return parent
}

// insertText inserts b at the appropriate place, merging with a text node
// right before it.
func (p *parser) insertText(b []byte) {
	if len(b) == 0 {
		return
	}
	d := p.doc
	parent, before := p.insertionPlace(0)
	if parent == p.docNode {
		return
	}
	prev := d.LastChild(parent)
	if before != 0 {
		prev = d.Prev(before)
	}
	if prev != 0 && d.Kind(prev) == dom.KindText {
		d.AppendText(prev, b)
		return
	}
	d.InsertBefore(parent, d.NewText(b), before)
}

func (p *parser) insertComment(parent dom.Ref) {
	c := p.doc.NewComment(p.t.comment.Slice())
	if parent != 0 {
		p.doc.Append(p.shallow(parent), c)
		return
	}
	par, before := p.insertionPlace(0)
	if before == 0 {
		par = p.shallow(par)
	}
	p.doc.InsertBefore(par, c, before)
}

// createElement creates an element for the current start tag token.
func (p *parser) createElement(ns dom.Namespace) dom.Ref {
	d := p.doc
	t := &p.t
	tag := t.tag
	var name []byte
	if tag == dom.TagUnknown {
		name = t.tagName
	}
	if ns == dom.NSSVG {
		if adj := svgTagName(t.tagName); adj != "" {
			name = sbytes(adj)
		}
	}
	el := d.NewElement(ns, tag, name)
	if tag == dom.TagSelectedcontent && ns == dom.NSHTML {
		p.selectedContent = true
	}
	p.setAttrs(el, ns)
	return el
}

// setAttrs gives el, created in namespace ns, the token's attributes.
func (p *parser) setAttrs(el dom.Ref, ns dom.Namespace) {
	d := p.doc
	t := &p.t
	n := t.attrs.Len()
	if n == 0 {
		return
	}
	if ns == dom.NSHTML {
		recs, base := d.NewAttrs(el, n, t.attrBuf.Slice())
		for i, a := range t.attrs.Slice() {
			r := &recs[i]
			*r = dom.Attr{Name: base + a.name, NameLen: a.nameLen, Value: base + a.val(), ValueLen: a.valLen}
		}
		d.AttrsSet(el)
		return
	}
	d.SetAttrs(el, n)
	for i := range n {
		a := t.attrs.At(i)
		an, av := t.attrName(a), t.attrValue(a)
		ans := dom.NSNone
		switch ns {
		case dom.NSMathML:
			if string(an) == "definitionurl" {
				an = sbytes("definitionURL")
			}
			an, ans = foreignAttr(an)
		case dom.NSSVG:
			if adj := svgAttrName(an); adj != "" {
				an = sbytes(adj)
			}
			an, ans = foreignAttr(an)
		}
		d.SetAttr(el, i, ans, an, av)
	}
}

// insertElement inserts an element for the current token in namespace ns at
// the appropriate place and pushes it.
func (p *parser) insertElement(ns dom.Namespace) dom.Ref {
	el := p.createElement(ns)
	p.insertNode(el)
	return el
}

func (p *parser) insertHTML() dom.Ref { return p.insertElement(dom.NSHTML) }

// insertTag inserts an HTML element t with no attributes, for a token the
// parser makes up.
func (p *parser) insertTag(t dom.Tag) dom.Ref {
	el := p.doc.NewElement(dom.NSHTML, t, nil)
	p.insertNode(el)
	return el
}

func (p *parser) insertNode(el dom.Ref) {
	parent, before := p.insertionPlace(0)
	if before == 0 {
		parent = p.shallow(parent)
	}
	p.doc.InsertBefore(parent, el, before)
	p.push(el)
}

// insertVoid inserts an element for the current token and pops it at once.
func (p *parser) insertVoid() {
	p.insertHTML()
	p.pop()
}

// rawText runs the generic raw text (or RCDATA) element parsing algorithm.
func (p *parser) rawText(st state) {
	p.insertHTML()
	p.t.switchTo(st)
	p.originalMode = p.mode
	p.mode = mText
}

// Active formatting elements.

func (p *parser) pushFormatting(el dom.Ref) {
	d := p.doc
	count, earliest := 0, -1
	for i := p.afe.Len() - 1; i >= 0; i-- {
		e := *p.afe.At(i)
		if e == 0 {
			break
		}
		if sameElement(d, e, el) {
			count++
			earliest = i
		}
	}
	if count >= 3 {
		p.removeAFEAt(earliest)
	}
	p.afe.Push(el)
}

// sameElement compares tag name, namespace and attributes (Noah's Ark).
func sameElement(d *dom.Document, a, b dom.Ref) bool {
	if d.Tag(a) != d.Tag(b) || d.NS(a) != d.NS(b) || string(d.Name(a)) != string(d.Name(b)) {
		return false
	}
	aa, ba := d.Attrs(a), d.Attrs(b)
	if len(aa) != len(ba) {
		return false
	}
outer:
	for i := range aa {
		for j := range ba {
			if aa[i].NS == ba[j].NS && string(d.AttrName(&aa[i])) == string(d.AttrName(&ba[j])) {
				if string(d.AttrValue(&aa[i])) != string(d.AttrValue(&ba[j])) {
					return false
				}
				continue outer
			}
		}
		return false
	}
	return true
}

func (p *parser) afeIndex(n dom.Ref) int {
	for i := p.afe.Len() - 1; i >= 0; i-- {
		if *p.afe.At(i) == n {
			return i
		}
	}
	return -1
}

func (p *parser) removeAFEAt(i int) {
	s := p.afe.Slice()
	copy(s[i:], s[i+1:])
	p.afe.Truncate(len(s) - 1)
}

func (p *parser) removeAFE(n dom.Ref) {
	if i := p.afeIndex(n); i >= 0 {
		p.removeAFEAt(i)
	}
}

func (p *parser) insertAFEAt(i int, n dom.Ref) {
	p.afe.Push(0)
	s := p.afe.Slice()
	copy(s[i+1:], s[i:])
	s[i] = n
}

func (p *parser) pushMarker() { p.afe.Push(0) }

func (p *parser) clearAFEToMarker() {
	for p.afe.Len() > 0 {
		e := *p.afe.Last()
		p.afe.Truncate(p.afe.Len() - 1)
		if e == 0 {
			return
		}
	}
}

func (p *parser) reconstructAFE() {
	n := p.afe.Len()
	if n == 0 {
		return
	}
	if e := *p.afe.At(n - 1); e == 0 || p.indexInStack(e) >= 0 {
		return
	}
	i := n - 1
	for i > 0 {
		e := *p.afe.At(i - 1)
		if e == 0 || p.indexInStack(e) >= 0 {
			break
		}
		i--
	}
	for ; i < n; i++ {
		el := p.doc.Clone(*p.afe.At(i))
		p.insertNode(el)
		*p.afe.At(i) = el
	}
}

// adoptionAgency runs the adoption agency algorithm for an end tag t (or a
// start tag a/nobr acting as one) and reports whether the token must be
// handled as "any other end tag" instead.
func (p *parser) adoptionAgency(t dom.Tag) bool {
	d := p.doc
	if cur := p.current(); d.IsHTML(cur, t) && p.afeIndex(cur) < 0 {
		p.pop()
		return false
	}
	for outer := 0; outer < 8; outer++ {
		fi := -1
		for i := p.afe.Len() - 1; i >= 0; i-- {
			e := *p.afe.At(i)
			if e == 0 {
				break
			}
			if d.IsHTML(e, t) {
				fi = i
				break
			}
		}
		if fi < 0 {
			return true
		}
		formatting := *p.afe.At(fi)
		si := p.indexInStack(formatting)
		if si < 0 {
			p.removeAFEAt(fi)
			return false
		}
		if !p.nodeInScope(formatting) {
			return false
		}
		furthest := -1
		for i := si + 1; i < p.stack.Len(); i++ {
			if p.specialAt(i) {
				furthest = i
				break
			}
		}
		if furthest < 0 {
			p.popTo(si)
			p.removeAFEAt(fi)
			return false
		}
		furthestBlock := p.stackAt(furthest)
		common := p.stackAt(si - 1)
		bookmark := fi
		node, lastNode := furthest, furthestBlock
		for inner := 1; ; inner++ {
			node--
			nodeEl := p.stackAt(node)
			if nodeEl == formatting {
				break
			}
			ai := p.afeIndex(nodeEl)
			if inner > 3 && ai >= 0 {
				p.removeAFEAt(ai)
				if ai < bookmark {
					bookmark--
				}
				ai = -1
			}
			if ai < 0 {
				p.removeStackAt(node)
				continue
			}
			el := d.Clone(nodeEl)
			*p.afe.At(ai) = el
			p.stack.At(node).n = el
			p.syncCur()
			if lastNode == furthestBlock {
				bookmark = ai + 1
			}
			d.Remove(lastNode)
			d.Append(el, lastNode)
			lastNode = el
		}
		d.Remove(lastNode)
		parent, before := p.insertionPlace(common)
		d.InsertBefore(parent, lastNode, before)

		el := d.Clone(formatting)
		d.MoveChildren(furthestBlock, el)
		d.Append(furthestBlock, el)

		fi = p.afeIndex(formatting)
		p.removeAFEAt(fi)
		if fi < bookmark {
			bookmark--
		}
		p.insertAFEAt(bookmark, el)

		p.removeFromStack(formatting)
		fb := p.indexInStack(furthestBlock)
		p.stack.Push(open{})
		s := p.stack.Slice()
		copy(s[fb+2:], s[fb+1:])
		s[fb+1] = openEntry(d, el)
		p.syncCur()
	}
	return false
}

// title is the document's title: the text of the first HTML title element,
// with white space stripped and collapsed.
// Title is the title of d as its title element has it, the first in tree
// order, its text's runs of white space collapsed and trimmed.
func Title(d *dom.Document) string {
	n := d.FirstChild(d.Root)
	for n != 0 {
		if d.IsHTML(n, dom.TagTitle) {
			break
		}
		if c := d.FirstChild(n); c != 0 {
			n = c
			continue
		}
		for n != 0 && d.Next(n) == 0 {
			n = d.Parent(n)
		}
		if n != 0 {
			n = d.Next(n)
		}
	}
	if n == 0 {
		return ""
	}
	var b []byte
	space := false
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if d.Kind(c) != dom.KindText {
			continue
		}
		for _, ch := range d.Data(c) {
			if isSpaceByte(ch) {
				space = len(b) > 0
				continue
			}
			if space {
				b = append(b, ' ')
				space = false
			}
			b = append(b, ch)
		}
	}
	return string(b)
}

func isSpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// spaceLen is the length of b's leading ASCII white space.
func spaceLen(b []byte) int {
	i := 0
	for i < len(b) && isSpaceByte(b[i]) {
		i++
	}
	return i
}

func allSpace(b []byte) bool { return spaceLen(b) == len(b) }
