package html

import "github.com/samyfodil/avrid/dom"

// The fast path handles the most common tokens "in body" (and "in cell",
// which hands them to "in body") when nothing unusual is going on: text and
// ordinary start tags inserted into the current node with no active
// formatting elements to reconstruct, and end tags that close the current
// node. Everything else, and anything the fast path is unsure of, takes the
// full algorithm. FuzzFastPath holds the two to the same trees.

// Start tag actions on the fast path.
const (
	startSlow       uint8 = iota
	startOrdinary         // reconstruct the active formatting elements, insert
	startBlock            // close a p element in button scope, insert
	startFormatting       // as ordinary, then push onto the active formatting elements
	startVoid             // as ordinary, then pop; frameset-ok is cleared
	startHeading          // as block, unless the current node is a heading
	startListItem         // as block, after closing a current list item
	startPre              // as block; a newline right after it is dropped
	startTable            // as block, and the mode changes to in table
	startA                // as formatting, unless an a is active
)

// End tag actions on the fast path, when the current node is an HTML element
// with the token's tag.
const (
	endSlow       uint8 = iota
	endPop              // pop the current node
	endBlock            // pop it, or an element with an implied end tag on it and it
	endFormatting       // pop it and remove it from the active formatting elements
)

var startActions, endActions = func() (start, end [256]uint8) {
	for t := range start {
		start[t], end[t] = startOrdinary, endPop
	}
	slow := func(a *[256]uint8, tags ...dom.Tag) {
		for _, t := range tags {
			a[t] = startSlow
		}
	}
	slow(&start, dom.TagNone, dom.TagHTML, dom.TagBase, dom.TagBasefont, dom.TagBgsound, dom.TagLink,
		dom.TagMeta, dom.TagNoframes, dom.TagScript, dom.TagStyle, dom.TagTemplate, dom.TagTitle,
		dom.TagBody, dom.TagFrameset, dom.TagForm, dom.TagPlaintext,
		dom.TagButton, dom.TagNobr, dom.TagApplet, dom.TagMarquee, dom.TagObject,
		dom.TagInput, dom.TagParam, dom.TagSource, dom.TagTrack, dom.TagHr, dom.TagImage, dom.TagTextarea,
		dom.TagXmp, dom.TagIframe, dom.TagNoembed, dom.TagNoscript, dom.TagSelect, dom.TagOption,
		dom.TagOptgroup, dom.TagRb, dom.TagRtc, dom.TagRp, dom.TagRt, dom.TagMath, dom.TagSvg,
		dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagFrame, dom.TagHead, dom.TagTbody, dom.TagTd,
		dom.TagTfoot, dom.TagTh, dom.TagThead, dom.TagTr)
	for _, t := range []dom.Tag{dom.TagAddress, dom.TagArticle, dom.TagAside, dom.TagBlockquote,
		dom.TagCenter, dom.TagDetails, dom.TagDialog, dom.TagDir, dom.TagDiv, dom.TagDl, dom.TagFieldset,
		dom.TagFigcaption, dom.TagFigure, dom.TagFooter, dom.TagHeader, dom.TagHgroup, dom.TagMain,
		dom.TagMenu, dom.TagNav, dom.TagOl, dom.TagP, dom.TagSearch, dom.TagSection, dom.TagSummary,
		dom.TagUl} {
		start[t] = startBlock
	}
	for _, t := range []dom.Tag{dom.TagB, dom.TagBig, dom.TagCode, dom.TagEm, dom.TagFont, dom.TagI,
		dom.TagS, dom.TagSmall, dom.TagStrike, dom.TagStrong, dom.TagTt, dom.TagU} {
		start[t] = startFormatting
	}
	for _, t := range []dom.Tag{dom.TagArea, dom.TagBr, dom.TagEmbed, dom.TagImg, dom.TagKeygen, dom.TagWbr} {
		start[t] = startVoid
	}
	for _, t := range []dom.Tag{dom.TagH1, dom.TagH2, dom.TagH3, dom.TagH4, dom.TagH5, dom.TagH6} {
		start[t] = startHeading
	}
	start[dom.TagLi], start[dom.TagDd], start[dom.TagDt] = startListItem, startListItem, startListItem
	start[dom.TagPre], start[dom.TagListing] = startPre, startPre
	start[dom.TagTable] = startTable
	start[dom.TagA] = startA

	slow(&end, dom.TagNone, dom.TagUnknown, dom.TagTemplate, dom.TagBody, dom.TagHTML, dom.TagForm,
		dom.TagApplet, dom.TagMarquee, dom.TagObject, dom.TagBr, dom.TagCaption, dom.TagCol,
		dom.TagColgroup, dom.TagTable, dom.TagTbody, dom.TagTd, dom.TagTfoot, dom.TagTh, dom.TagThead,
		dom.TagTr)
	for _, t := range []dom.Tag{dom.TagA, dom.TagB, dom.TagBig, dom.TagCode, dom.TagEm, dom.TagFont,
		dom.TagI, dom.TagNobr, dom.TagS, dom.TagSmall, dom.TagStrike, dom.TagStrong, dom.TagTt, dom.TagU} {
		end[t] = endFormatting
	}
	for _, t := range []dom.Tag{dom.TagAddress, dom.TagArticle, dom.TagAside, dom.TagBlockquote,
		dom.TagButton, dom.TagCenter, dom.TagDetails, dom.TagDialog, dom.TagDir, dom.TagDiv, dom.TagDl,
		dom.TagFieldset, dom.TagFigcaption, dom.TagFigure, dom.TagFooter, dom.TagHeader, dom.TagHgroup,
		dom.TagListing, dom.TagMain, dom.TagMenu, dom.TagNav, dom.TagOl, dom.TagPre, dom.TagSearch,
		dom.TagSection, dom.TagSelect, dom.TagSummary, dom.TagUl} {
		end[t] = endBlock
	}
	return start, end
}()

// fused runs the tokenizer's data state and tag scan and the tree builder's
// fast paths as one loop while the input is ordinary text and tags in body,
// a cell or between table rows: text goes into the DOM without becoming a
// token. It returns, with the tokenizer ready to go on, at anything else.
func (p *parser) fused() {
	t := &p.t
	src := t.src
	for t.state == sData && t.pending == tkNone && p.htmlCur && !p.ignoreLF {
		text := p.mode == mInBody || p.mode == mInCell
		if !text && p.mode != mInTable && p.mode != mInTableBody && p.mode != mInRow {
			return
		}
		t.text.Truncate(0)
		t.spanLo, t.spanHi = 0, 0
		i := t.pos
		j := indexLtAmp(src, i)
		if j < 0 {
			return
		}
		k := i + j
		if src[k] == '&' {
			if !text || !p.textOK() {
				return
			}
			t.emitSrc(i, k)
			t.pos = k
			ok := t.textWithRefs()
			if b := t.chars(); len(b) > 0 {
				p.insertTextFast(p.cur, b)
			}
			if !ok {
				return
			}
			t.text.Truncate(0)
			t.spanLo, t.spanHi = 0, 0
			k = t.pos
		} else if j > 0 {
			if !text || p.cur == 0 || p.stack.Last().is(dom.TagTemplate) || !p.fastText(p.cur, src[i:k]) {
				return
			}
			t.pos = k
		}
		if k+2 >= len(src) {
			return
		}
		switch c := src[k+1]; {
		case c|0x20-'a' < 26:
			t.pos = k + 1
			t.pendingKind = tkStartTag
		case c == '/' && src[k+2]|0x20-'a' < 26:
			t.pos = k + 2
			t.pendingKind = tkEndTag
		default:
			return
		}
		t.newTag()
		t.state = sTagName
		tok, done := t.scanTagName()
		if !done {
			return
		}
		p.tok = tok
		if p.mode != mInBody || !p.fastInBody() {
			for p.dispatch() {
			}
		}
	}
}

// fastInBody handles the token if it can and reports whether it did.
func (p *parser) fastInBody() bool {
	n := p.stack.Len()
	if n == 0 {
		return false
	}
	top := p.stack.At(n - 1)
	if top.is(dom.TagTemplate) {
		return false
	}
	t := &p.t
	switch p.tok {
	case tkChars:
		return p.fastText(top.n, p.chars)

	case tkStartTag:
		switch startActions[t.tag] {
		case startOrdinary:
			if !p.afeSettled() {
				return false
			}
			p.appendElement(top.n)
		case startBlock:
			if p.openP > 0 {
				return false
			}
			p.appendElement(top.n)
		case startFormatting:
			if !p.afeSettled() {
				return false
			}
			p.pushFormatting(p.appendElement(top.n))
		case startVoid:
			if !p.afeSettled() {
				return false
			}
			p.appendElement(top.n)
			p.pop()
			p.framesetOK = false
		case startHeading:
			if p.openP > 0 || top.ns == dom.NSHTML && dom.TagH1 <= top.tag && top.tag <= dom.TagH6 {
				return false
			}
			p.appendElement(top.n)
		case startListItem:
			if p.openP > 0 {
				return false
			}
			switch {
			case top.is(t.tag) || t.tag != dom.TagLi && (top.is(dom.TagDd) || top.is(dom.TagDt)):
				p.pop()
			case top.flags&oSpecial == 0 || top.is(dom.TagAddress) || top.is(dom.TagDiv) || top.is(dom.TagP):
				return false
			}
			p.framesetOK = false
			p.insertHTML()
		case startPre:
			if p.openP > 0 {
				return false
			}
			p.appendElement(top.n)
			p.ignoreLF = true
			p.framesetOK = false
		case startTable:
			if p.openP > 0 && *p.docMode != dom.Quirks {
				return false
			}
			p.appendElement(top.n)
			p.framesetOK = false
			p.mode = mInTable
		case startA:
			if !p.afeSettled() || p.lastFormatting(dom.TagA) >= 0 {
				return false
			}
			p.pushFormatting(p.appendElement(top.n))
		default:
			return false
		}
		return true

	case tkComment:
		p.doc.Append(p.shallow(top.n), p.doc.NewComment(t.comment.Slice()))
		return true

	case tkEndTag:
		if !top.is(t.tag) {
			if endActions[t.tag] == endBlock && n >= 2 && top.ns == dom.NSHTML && top.flags&oImpliedEnd != 0 &&
				p.stack.At(n-2).is(t.tag) {
				p.popTo(n - 2)
				return true
			}
			return false
		}
		switch endActions[t.tag] {
		case endPop, endBlock:
			p.pop()
		case endFormatting:
			el := top.n
			if i := p.lastFormatting(t.tag); i >= 0 {
				if *p.afe.At(i) != el {
					return false
				}
				p.removeAFEAt(i)
			}
			p.pop()
		default:
			return false
		}
		return true
	}
	return false
}

// fastTable handles start and end tags that move between table rows and
// cells when the elements involved are the current nodes, and reports
// whether it handled the token. It may return false after a step that left
// the token to be reprocessed in a new mode.
func (p *parser) fastTable() bool {
	t := &p.t
	tag := t.tag
	for {
		n := p.stack.Len()
		if n < 2 {
			return false
		}
		top := p.stack.At(n - 1)
		switch p.mode {
		case mInCell:
			cell := top.is(dom.TagTd) || top.is(dom.TagTh)
			switch {
			case !cell:
				return false
			case p.tok == tkStartTag && (tag == dom.TagTd || tag == dom.TagTh || tag == dom.TagTr),
				p.tok == tkEndTag && tag == dom.TagTr && p.stack.At(n-2).is(dom.TagTr):
				p.pop()
				p.clearAFEToMarker()
				p.mode = mInRow
				continue
			case p.tok == tkEndTag && top.is(tag):
				p.pop()
				p.clearAFEToMarker()
				p.mode = mInRow
				return true
			}
			return false

		case mInRow:
			if !top.is(dom.TagTr) {
				return false
			}
			switch {
			case p.tok == tkStartTag && (tag == dom.TagTd || tag == dom.TagTh):
				p.appendElement(top.n)
				p.mode = mInCell
				p.pushMarker()
				return true
			case p.tok == tkStartTag && tag == dom.TagTr, p.tok == tkEndTag && tag == dom.TagTable:
				p.pop()
				p.mode = mInTableBody
				continue
			case p.tok == tkEndTag && tag == dom.TagTr:
				p.pop()
				p.mode = mInTableBody
				return true
			}
			return false

		case mInTableBody:
			if !top.is(dom.TagTbody) && !top.is(dom.TagThead) && !top.is(dom.TagTfoot) {
				return false
			}
			switch {
			case p.tok == tkStartTag && tag == dom.TagTr:
				p.appendElement(top.n)
				p.mode = mInRow
				return true
			case p.tok == tkStartTag && (tag == dom.TagTd || tag == dom.TagTh):
				p.appendTag(top.n, dom.TagTr)
				p.mode = mInRow
				continue
			case p.tok == tkEndTag && tag == dom.TagTable:
				p.pop()
				p.mode = mInTable
				continue
			case p.tok == tkEndTag && top.is(tag):
				p.pop()
				p.mode = mInTable
				return true
			}
			return false

		case mInTable:
			if !top.is(dom.TagTable) {
				return false
			}
			switch {
			case p.tok == tkStartTag && (tag == dom.TagTr || tag == dom.TagTd || tag == dom.TagTh):
				p.appendTag(top.n, dom.TagTbody)
				p.mode = mInTableBody
				continue
			case p.tok == tkEndTag && tag == dom.TagTable:
				p.pop()
				p.resetMode()
				return true
			}
			return false
		}
		return false
	}
}

// fastText inserts text b into the current node, cur, if nothing stands in
// the way, and reports whether it did.
func (p *parser) fastText(cur dom.Ref, b []byte) bool {
	if p.t.hasNUL || !p.afeSettled() {
		return false
	}
	d := p.doc
	if last := d.LastChild(cur); last != 0 && d.Kind(last) == dom.KindText {
		d.AppendText(last, b)
	} else {
		d.AppendNewText(cur, b)
	}
	if p.framesetOK && !allSpace(b) {
		p.framesetOK = false
	}
	return true
}

// textOK reports whether text in body can go straight into the current node.
func (p *parser) textOK() bool {
	return p.cur != 0 && !p.stack.Last().is(dom.TagTemplate) && !p.t.hasNUL && p.afeSettled()
}

// insertTextFast appends b to the current node, cur, once textOK's checks
// have passed.
func (p *parser) insertTextFast(cur dom.Ref, b []byte) {
	d := p.doc
	if last := d.LastChild(cur); last != 0 && d.Kind(last) == dom.KindText {
		d.AppendText(last, b)
	} else {
		d.AppendNewText(cur, b)
	}
	if p.framesetOK && !allSpace(b) {
		p.framesetOK = false
	}
}

// afeSettled reports whether reconstructing the active formatting elements
// has nothing to do because the last one is a marker or the current node.
func (p *parser) afeSettled() bool {
	n := p.afe.Len()
	if n == 0 {
		return true
	}
	e := *p.afe.At(n - 1)
	return e == 0 || e == p.cur
}

// lastFormatting is the index of the last active formatting element with
// HTML tag t after the last marker, or -1.
func (p *parser) lastFormatting(t dom.Tag) int {
	d := p.doc
	for i := p.afe.Len() - 1; i >= 0; i-- {
		e := *p.afe.At(i)
		if e == 0 {
			break
		}
		if d.IsHTML(e, t) {
			return i
		}
	}
	return -1
}

// appendTag appends an HTML element t with no attributes to parent and
// pushes it.
func (p *parser) appendTag(parent dom.Ref, t dom.Tag) {
	el := p.doc.AppendNewElement(p.shallow(parent), dom.NSHTML, t)
	p.pushEntry(open{n: el, tag: t, ns: dom.NSHTML, flags: htmlOpenFlags[t]})
}

// appendElement creates an HTML element for the start tag, appends it to
// parent and pushes it.
func (p *parser) appendElement(parent dom.Ref) dom.Ref {
	parent = p.shallow(parent)
	tag := p.t.tag
	if tag == dom.TagUnknown || tag == dom.TagSelectedcontent {
		el := p.createElement(dom.NSHTML)
		p.doc.Append(parent, el)
		p.push(el)
		return el
	}
	el := p.doc.AppendNewElement(parent, dom.NSHTML, tag)
	p.setAttrs(el, dom.NSHTML)
	p.pushEntry(open{n: el, tag: tag, ns: dom.NSHTML, flags: htmlOpenFlags[tag]})
	return el
}
