package html

import (
	"bytes"

	"github.com/samyfodil/avrid/dom"
)

// Each insertion mode handles p.tok and reports whether it must be
// reprocessed. For character tokens, p.chars is what is left to handle.

// splitSpace handles the leading white space of a character token with ws
// and leaves the rest in p.chars. It reports whether nothing is left.
func (p *parser) splitSpace(ws func([]byte)) bool {
	n := spaceLen(p.chars)
	if n > 0 {
		ws(p.chars[:n])
		p.chars = p.chars[n:]
	}
	return len(p.chars) == 0
}

func (p *parser) dropSpace([]byte) {}

// inBodySpace processes white space with the "in body" rules.
func (p *parser) inBodySpace(b []byte) {
	p.reconstructAFE()
	p.insertText(b)
}

// onlySpace keeps the white space of p.chars, dropping everything else.
func (p *parser) onlySpace() []byte {
	p.buf.Truncate(0)
	for _, c := range p.chars {
		if isSpaceByte(c) {
			p.buf.Push(c)
		}
	}
	return p.buf.Slice()
}

func (p *parser) initial() bool {
	d := p.doc
	switch p.tok {
	case tkChars:
		if p.splitSpace(p.dropSpace) {
			return false
		}
	case tkComment:
		p.insertComment(p.docNode)
		return false
	case tkDoctype:
		t := &p.t
		hasChild := false
		for c := d.FirstChild(p.docNode); c != 0; c = d.Next(c) {
			if k := d.Kind(c); k == dom.KindDoctype || k == dom.KindElement {
				hasChild = true
			}
		}
		if !hasChild {
			d.Append(p.docNode, d.NewDoctype(t.name.Slice(), t.public.Slice(), t.system.Slice()))
		}
		if p.context == 0 {
			*p.docMode = p.doctypeMode()
		}
		p.mode = mBeforeHTML
		return false
	}
	if p.context == 0 {
		*p.docMode = dom.Quirks
	}
	p.mode = mBeforeHTML
	return true
}

func (p *parser) beforeHTML() bool {
	d := p.doc
	switch p.tok {
	case tkDoctype:
		return false
	case tkComment:
		p.insertComment(p.docNode)
		return false
	case tkChars:
		if p.splitSpace(p.dropSpace) {
			return false
		}
	case tkStartTag:
		if p.t.tag == dom.TagHTML {
			el := p.createElement(dom.NSHTML)
			d.Append(p.docNode, el)
			p.push(el)
			p.mode = mBeforeHead
			return false
		}
	case tkEndTag:
		switch p.t.tag {
		case dom.TagHead, dom.TagBody, dom.TagHTML, dom.TagBr:
		default:
			return false
		}
	}
	el := d.NewElement(dom.NSHTML, dom.TagHTML, nil)
	d.Append(p.docNode, el)
	p.push(el)
	p.mode = mBeforeHead
	return true
}

func (p *parser) beforeHead() bool {
	switch p.tok {
	case tkChars:
		if p.splitSpace(p.dropSpace) {
			return false
		}
	case tkComment:
		p.insertComment(0)
		return false
	case tkDoctype:
		return false
	case tkStartTag:
		switch p.t.tag {
		case dom.TagHTML:
			return p.inBody()
		case dom.TagHead:
			p.head = p.insertHTML()
			p.mode = mInHead
			return false
		}
	case tkEndTag:
		switch p.t.tag {
		case dom.TagHead, dom.TagBody, dom.TagHTML, dom.TagBr:
		default:
			return false
		}
	}
	p.head = p.insertTag(dom.TagHead)
	p.mode = mInHead
	return true
}

func (p *parser) inHead() bool {
	switch p.tok {
	case tkChars:
		if p.splitSpace(p.insertText) {
			return false
		}
	case tkComment:
		p.insertComment(0)
		return false
	case tkDoctype:
		return false
	case tkStartTag:
		switch p.t.tag {
		case dom.TagHTML:
			return p.inBody()
		case dom.TagBase, dom.TagBasefont, dom.TagBgsound, dom.TagLink, dom.TagMeta:
			n := p.insertHTML()
			p.pop()
			if p.t.tag == dom.TagMeta && p.meta != nil {
				p.meta(n)
			}
			return false
		case dom.TagTitle:
			p.rawText(sRCDATA)
			return false
		case dom.TagNoscript:
			if !p.scripting {
				p.insertHTML()
				p.mode = mInHeadNoscript
				return false
			}
			p.rawText(sRAWTEXT)
			return false
		case dom.TagNoframes, dom.TagStyle:
			p.rawText(sRAWTEXT)
			return false
		case dom.TagScript:
			p.rawText(sScriptData)
			return false
		case dom.TagTemplate:
			p.pushMarker()
			p.framesetOK = false
			p.mode = mInTemplate
			p.templateModes.Push(mInTemplate)
			p.insertHTML()
			return false
		case dom.TagHead:
			return false
		}
	case tkEndTag:
		switch p.t.tag {
		case dom.TagHead:
			p.pop()
			p.mode = mAfterHead
			return false
		case dom.TagBody, dom.TagHTML, dom.TagBr:
		case dom.TagTemplate:
			p.endTemplate()
			return false
		default:
			return false
		}
	}
	p.pop()
	p.mode = mAfterHead
	return true
}

func (p *parser) endTemplate() {
	if !p.hasInStack(dom.TagTemplate) {
		return
	}
	p.generateAllImpliedEndTags()
	var t dom.Ref
	if p.template != nil {
		s := p.stack.Slice()
		for i := len(s) - 1; i >= 0 && t == 0; i-- {
			if s[i].ns == dom.NSHTML && s[i].tag == dom.TagTemplate {
				t = s[i].n
			}
		}
	}
	p.popUntil(dom.TagTemplate)
	if t != 0 {
		p.template(t)
	}
	p.clearAFEToMarker()
	p.templateModes.Truncate(p.templateModes.Len() - 1)
	p.resetMode()
}

func (p *parser) inHeadNoscript() bool {
	switch p.tok {
	case tkDoctype:
		return false
	case tkChars:
		if p.splitSpace(p.insertText) {
			return false
		}
	case tkComment:
		return p.inHead()
	case tkStartTag:
		switch p.t.tag {
		case dom.TagHTML:
			return p.inBody()
		case dom.TagBasefont, dom.TagBgsound, dom.TagLink, dom.TagMeta, dom.TagNoframes, dom.TagStyle:
			return p.inHead()
		case dom.TagHead, dom.TagNoscript:
			return false
		}
	case tkEndTag:
		switch p.t.tag {
		case dom.TagNoscript:
			p.pop()
			p.mode = mInHead
			return false
		case dom.TagBr:
		default:
			return false
		}
	}
	p.pop()
	p.mode = mInHead
	return true
}

func (p *parser) afterHead() bool {
	switch p.tok {
	case tkChars:
		if p.splitSpace(p.insertText) {
			return false
		}
	case tkComment:
		p.insertComment(0)
		return false
	case tkDoctype:
		return false
	case tkStartTag:
		switch p.t.tag {
		case dom.TagHTML:
			return p.inBody()
		case dom.TagBody:
			p.insertHTML()
			p.framesetOK = false
			p.mode = mInBody
			return false
		case dom.TagFrameset:
			p.insertHTML()
			p.mode = mInFrameset
			return false
		case dom.TagBase, dom.TagBasefont, dom.TagBgsound, dom.TagLink, dom.TagMeta, dom.TagNoframes,
			dom.TagScript, dom.TagStyle, dom.TagTemplate, dom.TagTitle:
			p.push(p.head)
			r := p.inHead()
			p.removeFromStack(p.head)
			return r
		case dom.TagHead:
			return false
		}
	case tkEndTag:
		switch p.t.tag {
		case dom.TagTemplate:
			return p.inHead()
		case dom.TagBody, dom.TagHTML, dom.TagBr:
		default:
			return false
		}
	}
	p.insertTag(dom.TagBody)
	p.mode = mInBody
	return true
}

// stripNUL removes NUL characters from p.chars.
func (p *parser) stripNUL() {
	if !p.t.hasNUL || bytes.IndexByte(p.chars, 0) < 0 {
		return
	}
	p.buf.Truncate(0)
	for _, c := range p.chars {
		if c != 0 {
			p.buf.Push(c)
		}
	}
	p.chars = p.buf.Slice()
}

func (p *parser) inBodyChars() {
	p.stripNUL()
	if len(p.chars) == 0 {
		return
	}
	p.reconstructAFE()
	p.insertText(p.chars)
	if !allSpace(p.chars) {
		p.framesetOK = false
	}
}

// addMissingAttrs copies the token's attributes onto el where el lacks them.
func (p *parser) addMissingAttrs(el dom.Ref) {
	t := &p.t
	for i := range t.attrs.Len() {
		a := t.attrs.At(i)
		name := t.attrName(a)
		if _, ok := p.doc.Attr(el, string(name)); !ok {
			p.doc.AddAttr(el, dom.NSNone, name, t.attrValue(a))
		}
	}
}

func (p *parser) tokenAttr(name string) ([]byte, bool) {
	t := &p.t
	for i := range t.attrs.Len() {
		a := t.attrs.At(i)
		if string(t.attrName(a)) == name {
			return t.attrValue(a), true
		}
	}
	return nil, false
}

func (p *parser) contextIs(t dom.Tag) bool {
	return p.context != 0 && p.doc.IsHTML(p.context, t)
}

func (p *parser) inBody() bool {
	t := &p.t
	switch p.tok {
	case tkChars:
		p.inBodyChars()
		return false
	case tkComment:
		p.insertComment(0)
		return false
	case tkDoctype:
		return false
	case tkEOF:
		if p.templateModes.Len() > 0 {
			return p.inTemplate()
		}
		p.done = true
		return false
	case tkStartTag:
		return p.inBodyStart()
	}
	switch tag := t.tag; tag {
	case dom.TagTemplate:
		return p.inHead()
	case dom.TagBody:
		if p.inScope(scopeDefault, dom.TagBody) {
			p.mode = mAfterBody
		}
	case dom.TagHTML:
		if p.inScope(scopeDefault, dom.TagBody) {
			p.mode = mAfterBody
			return true
		}
	case dom.TagAddress, dom.TagArticle, dom.TagAside, dom.TagBlockquote, dom.TagButton,
		dom.TagCenter, dom.TagDetails, dom.TagDialog, dom.TagDir, dom.TagDiv, dom.TagDl,
		dom.TagFieldset, dom.TagFigcaption, dom.TagFigure, dom.TagFooter, dom.TagHeader,
		dom.TagHgroup, dom.TagListing, dom.TagMain, dom.TagMenu, dom.TagNav, dom.TagOl,
		dom.TagPre, dom.TagSearch, dom.TagSection, dom.TagSelect, dom.TagSummary, dom.TagUl:
		if p.inScope(scopeDefault, tag) {
			p.generateImpliedEndTags(dom.TagNone)
			p.popUntil(tag)
		}
	case dom.TagForm:
		if !p.hasInStack(dom.TagTemplate) {
			node := p.form
			p.form = 0
			if node == 0 || !p.nodeInScope(node) {
				return false
			}
			p.generateImpliedEndTags(dom.TagNone)
			p.removeFromStack(node)
		} else if p.inScope(scopeDefault, dom.TagForm) {
			p.generateImpliedEndTags(dom.TagNone)
			p.popUntil(dom.TagForm)
		}
	case dom.TagP:
		if !p.inScope(scopeButton, dom.TagP) {
			p.insertTag(dom.TagP)
		}
		p.closeP()
	case dom.TagLi:
		if p.inScope(scopeListItem, dom.TagLi) {
			p.generateImpliedEndTags(dom.TagLi)
			p.popUntil(dom.TagLi)
		}
	case dom.TagDd, dom.TagDt:
		if p.inScope(scopeDefault, tag) {
			p.generateImpliedEndTags(tag)
			p.popUntil(tag)
		}
	case dom.TagH1, dom.TagH2, dom.TagH3, dom.TagH4, dom.TagH5, dom.TagH6:
		if p.inScope(scopeDefault, dom.TagH1, dom.TagH2, dom.TagH3, dom.TagH4, dom.TagH5, dom.TagH6) {
			p.generateImpliedEndTags(dom.TagNone)
			p.popUntil(dom.TagH1, dom.TagH2, dom.TagH3, dom.TagH4, dom.TagH5, dom.TagH6)
		}
	case dom.TagA, dom.TagB, dom.TagBig, dom.TagCode, dom.TagEm, dom.TagFont, dom.TagI, dom.TagNobr,
		dom.TagS, dom.TagSmall, dom.TagStrike, dom.TagStrong, dom.TagTt, dom.TagU:
		if p.adoptionAgency(tag) {
			p.anyOtherEndTag()
		}
	case dom.TagApplet, dom.TagMarquee, dom.TagObject:
		if p.inScope(scopeDefault, tag) {
			p.generateImpliedEndTags(dom.TagNone)
			p.popUntil(tag)
			p.clearAFEToMarker()
		}
	case dom.TagBr:
		t.attrs.Truncate(0)
		t.selfClosing = false
		p.reconstructAFE()
		p.insertVoid()
		p.framesetOK = false
	default:
		p.anyOtherEndTag()
	}
	return false
}

func (p *parser) anyOtherEndTag() {
	d := p.doc
	t := &p.t
	for i := p.stack.Len() - 1; i >= 0; i-- {
		n := p.stackAt(i)
		if d.NS(n) == dom.NSHTML && d.Tag(n) == t.tag && (t.tag != dom.TagUnknown || string(d.Name(n)) == string(t.tagName)) {
			p.generateImpliedEndTags(t.tag)
			p.popTo(i)
			return
		}
		if p.isSpecial(n) {
			return
		}
	}
}

func (p *parser) inBodyStart() bool {
	d := p.doc
	t := &p.t
	switch tag := t.tag; tag {
	case dom.TagHTML:
		if !p.hasInStack(dom.TagTemplate) {
			p.addMissingAttrs(p.stackAt(0))
		}
	case dom.TagBase, dom.TagBasefont, dom.TagBgsound, dom.TagLink, dom.TagMeta, dom.TagNoframes,
		dom.TagScript, dom.TagStyle, dom.TagTemplate, dom.TagTitle:
		return p.inHead()
	case dom.TagBody:
		if p.stack.Len() == 1 || !d.IsHTML(p.stackAt(1), dom.TagBody) || p.hasInStack(dom.TagTemplate) {
			return false
		}
		p.framesetOK = false
		p.addMissingAttrs(p.stackAt(1))
	case dom.TagFrameset:
		if p.stack.Len() == 1 || !d.IsHTML(p.stackAt(1), dom.TagBody) || !p.framesetOK {
			return false
		}
		d.Remove(p.stackAt(1))
		p.popTo(1)
		p.insertHTML()
		p.mode = mInFrameset
	case dom.TagAddress, dom.TagArticle, dom.TagAside, dom.TagBlockquote, dom.TagCenter,
		dom.TagDetails, dom.TagDialog, dom.TagDir, dom.TagDiv, dom.TagDl, dom.TagFieldset,
		dom.TagFigcaption, dom.TagFigure, dom.TagFooter, dom.TagHeader, dom.TagHgroup, dom.TagMain,
		dom.TagMenu, dom.TagNav, dom.TagOl, dom.TagP, dom.TagSearch, dom.TagSection, dom.TagSummary,
		dom.TagUl:
		p.closePInButtonScope()
		p.insertHTML()
	case dom.TagH1, dom.TagH2, dom.TagH3, dom.TagH4, dom.TagH5, dom.TagH6:
		p.closePInButtonScope()
		if c := p.current(); d.NS(c) == dom.NSHTML {
			switch d.Tag(c) {
			case dom.TagH1, dom.TagH2, dom.TagH3, dom.TagH4, dom.TagH5, dom.TagH6:
				p.pop()
			}
		}
		p.insertHTML()
	case dom.TagPre, dom.TagListing:
		p.closePInButtonScope()
		p.insertHTML()
		p.ignoreLF = true
		p.framesetOK = false
	case dom.TagForm:
		inTemplate := p.hasInStack(dom.TagTemplate)
		if p.form != 0 && !inTemplate {
			return false
		}
		p.closePInButtonScope()
		el := p.insertHTML()
		if !inTemplate {
			p.form = el
		}
	case dom.TagLi, dom.TagDd, dom.TagDt:
		p.framesetOK = false
		for i := p.stack.Len() - 1; i >= 0; i-- {
			n := p.stackAt(i)
			if nt := d.Tag(n); d.NS(n) == dom.NSHTML && (nt == tag || tag != dom.TagLi && (nt == dom.TagDd || nt == dom.TagDt)) {
				p.generateImpliedEndTags(nt)
				p.popUntil(nt)
				break
			}
			if p.isSpecial(n) && !d.IsHTML(n, dom.TagAddress) && !d.IsHTML(n, dom.TagDiv) && !d.IsHTML(n, dom.TagP) {
				break
			}
		}
		p.closePInButtonScope()
		p.insertHTML()
	case dom.TagPlaintext:
		p.closePInButtonScope()
		p.insertHTML()
		t.switchTo(sPLAINTEXT)
	case dom.TagButton:
		if p.inScope(scopeDefault, dom.TagButton) {
			p.generateImpliedEndTags(dom.TagNone)
			p.popUntil(dom.TagButton)
		}
		p.reconstructAFE()
		p.insertHTML()
		p.framesetOK = false
	case dom.TagA:
		for i := p.afe.Len() - 1; i >= 0; i-- {
			e := *p.afe.At(i)
			if e == 0 {
				break
			}
			if d.IsHTML(e, dom.TagA) {
				if p.adoptionAgency(dom.TagA) {
					p.anyOtherEndTag()
				}
				p.removeAFE(e)
				p.removeFromStack(e)
				break
			}
		}
		p.reconstructAFE()
		p.pushFormatting(p.insertHTML())
	case dom.TagB, dom.TagBig, dom.TagCode, dom.TagEm, dom.TagFont, dom.TagI, dom.TagS, dom.TagSmall,
		dom.TagStrike, dom.TagStrong, dom.TagTt, dom.TagU:
		p.reconstructAFE()
		p.pushFormatting(p.insertHTML())
	case dom.TagNobr:
		p.reconstructAFE()
		if p.inScope(scopeDefault, dom.TagNobr) {
			if p.adoptionAgency(dom.TagNobr) {
				p.anyOtherEndTag()
			}
			p.reconstructAFE()
		}
		p.pushFormatting(p.insertHTML())
	case dom.TagApplet, dom.TagMarquee, dom.TagObject:
		p.reconstructAFE()
		p.insertHTML()
		p.pushMarker()
		p.framesetOK = false
	case dom.TagTable:
		if *p.docMode != dom.Quirks {
			p.closePInButtonScope()
		}
		p.insertHTML()
		p.framesetOK = false
		p.mode = mInTable
	case dom.TagArea, dom.TagBr, dom.TagEmbed, dom.TagImg, dom.TagKeygen, dom.TagWbr:
		p.reconstructAFE()
		p.insertVoid()
		p.framesetOK = false
	case dom.TagInput:
		if p.contextIs(dom.TagSelect) {
			return false
		}
		if p.inScope(scopeDefault, dom.TagSelect) {
			p.popUntil(dom.TagSelect)
		}
		p.reconstructAFE()
		p.insertVoid()
		if v, ok := p.tokenAttr("type"); !ok || !asciiEqualFold(v, "hidden") {
			p.framesetOK = false
		}
	case dom.TagParam, dom.TagSource, dom.TagTrack:
		p.insertVoid()
	case dom.TagHr:
		p.closePInButtonScope()
		if p.inScope(scopeDefault, dom.TagSelect) {
			p.generateImpliedEndTags(dom.TagNone)
		}
		p.insertVoid()
		p.framesetOK = false
	case dom.TagImage:
		t.tag = dom.TagImg
		t.tagName = dom.TagImg.Name()
		return true
	case dom.TagTextarea:
		p.insertHTML()
		p.ignoreLF = true
		t.switchTo(sRCDATA)
		p.originalMode = p.mode
		p.framesetOK = false
		p.mode = mText
	case dom.TagXmp:
		p.closePInButtonScope()
		p.reconstructAFE()
		p.framesetOK = false
		p.rawText(sRAWTEXT)
	case dom.TagIframe:
		p.framesetOK = false
		p.rawText(sRAWTEXT)
	case dom.TagNoembed:
		p.rawText(sRAWTEXT)
	case dom.TagNoscript:
		if p.scripting {
			p.rawText(sRAWTEXT)
			return false
		}
		p.reconstructAFE()
		p.insertHTML()
	case dom.TagSelect:
		switch {
		case p.contextIs(dom.TagSelect):
		case p.inScope(scopeDefault, dom.TagSelect):
			p.popUntil(dom.TagSelect)
		default:
			p.reconstructAFE()
			p.insertHTML()
			p.framesetOK = false
		}
	case dom.TagOption:
		if p.inScope(scopeDefault, dom.TagSelect) {
			p.generateImpliedEndTags(dom.TagOptgroup)
		} else if p.currentIs(dom.TagOption) {
			p.pop()
		}
		p.reconstructAFE()
		p.insertHTML()
	case dom.TagOptgroup:
		if p.inScope(scopeDefault, dom.TagSelect) {
			p.generateImpliedEndTags(dom.TagNone)
		} else if p.currentIs(dom.TagOption) {
			p.pop()
		}
		p.reconstructAFE()
		p.insertHTML()
	case dom.TagRb, dom.TagRtc:
		if p.inScope(scopeDefault, dom.TagRuby) {
			p.generateImpliedEndTags(dom.TagNone)
		}
		p.insertHTML()
	case dom.TagRp, dom.TagRt:
		if p.inScope(scopeDefault, dom.TagRuby) {
			p.generateImpliedEndTags(dom.TagRtc)
		}
		p.insertHTML()
	case dom.TagMath, dom.TagSvg:
		p.reconstructAFE()
		ns := dom.NSMathML
		if tag == dom.TagSvg {
			ns = dom.NSSVG
		}
		p.insertElement(ns)
		if t.selfClosing {
			p.pop()
		}
	case dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagFrame, dom.TagHead, dom.TagTbody,
		dom.TagTd, dom.TagTfoot, dom.TagTh, dom.TagThead, dom.TagTr:
	default:
		p.reconstructAFE()
		p.insertHTML()
	}
	return false
}

func (p *parser) text() bool {
	switch p.tok {
	case tkChars:
		p.insertText(p.chars)
		return false
	case tkEOF:
		p.pop()
		p.mode = p.originalMode
		return true
	case tkEndTag:
		n := p.current()
		p.pop()
		p.mode = p.originalMode
		if p.script != nil && p.doc.IsHTML(n, dom.TagScript) {
			p.script(n, &Input{p: p, tail: len(p.t.src) - p.t.pos})
		}
	}
	return false
}

func (p *parser) clearStackBackTo(tags ...dom.Tag) {
	d := p.doc
	for {
		n := p.current()
		if d.NS(n) == dom.NSHTML {
			nt := d.Tag(n)
			if nt == dom.TagHTML || nt == dom.TagTemplate {
				return
			}
			for _, t := range tags {
				if nt == t {
					return
				}
			}
		}
		p.pop()
	}
}

func (p *parser) inTable() bool {
	d := p.doc
	t := &p.t
	switch p.tok {
	case tkChars:
		if c := p.current(); d.NS(c) == dom.NSHTML {
			switch d.Tag(c) {
			case dom.TagTable, dom.TagTbody, dom.TagTemplate, dom.TagTfoot, dom.TagThead, dom.TagTr:
				p.tableText.Truncate(0)
				p.originalMode = p.mode
				p.mode = mInTableText
				return true
			}
		}
	case tkComment:
		p.insertComment(0)
		return false
	case tkDoctype:
		return false
	case tkStartTag:
		switch t.tag {
		case dom.TagCaption:
			p.clearStackBackTo(dom.TagTable)
			p.pushMarker()
			p.insertHTML()
			p.mode = mInCaption
			return false
		case dom.TagColgroup:
			p.clearStackBackTo(dom.TagTable)
			p.insertHTML()
			p.mode = mInColumnGroup
			return false
		case dom.TagCol:
			p.clearStackBackTo(dom.TagTable)
			p.insertTag(dom.TagColgroup)
			p.mode = mInColumnGroup
			return true
		case dom.TagTbody, dom.TagTfoot, dom.TagThead:
			p.clearStackBackTo(dom.TagTable)
			p.insertHTML()
			p.mode = mInTableBody
			return false
		case dom.TagTd, dom.TagTh, dom.TagTr:
			p.clearStackBackTo(dom.TagTable)
			p.insertTag(dom.TagTbody)
			p.mode = mInTableBody
			return true
		case dom.TagTable:
			if !p.inScope(scopeTable, dom.TagTable) {
				return false
			}
			p.popUntil(dom.TagTable)
			p.resetMode()
			return true
		case dom.TagStyle, dom.TagScript, dom.TagTemplate:
			return p.inHead()
		case dom.TagInput:
			if v, ok := p.tokenAttr("type"); ok && asciiEqualFold(v, "hidden") {
				p.insertVoid()
				return false
			}
		case dom.TagForm:
			inTemplate := p.hasInStack(dom.TagTemplate)
			if p.form != 0 && !inTemplate {
				return false
			}
			el := p.insertHTML()
			if !inTemplate {
				p.form = el
			}
			p.pop()
			return false
		}
	case tkEndTag:
		switch t.tag {
		case dom.TagTable:
			if p.inScope(scopeTable, dom.TagTable) {
				p.popUntil(dom.TagTable)
				p.resetMode()
			}
			return false
		case dom.TagBody, dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagHTML, dom.TagTbody,
			dom.TagTd, dom.TagTfoot, dom.TagTh, dom.TagThead, dom.TagTr:
			return false
		case dom.TagTemplate:
			return p.inHead()
		}
	case tkEOF:
		return p.inBody()
	}
	p.foster = true
	r := p.inBody()
	p.foster = false
	return r
}

func (p *parser) inTableText() bool {
	if p.tok == tkChars {
		p.stripNUL()
		p.tableText.AppendSlice(p.chars)
		return false
	}
	pending := p.tableText.Slice()
	if !allSpace(pending) {
		saved := p.chars
		p.chars = pending
		p.foster = true
		p.inBodyChars()
		p.foster = false
		p.chars = saved
	} else {
		p.insertText(pending)
	}
	p.mode = p.originalMode
	return true
}

func (p *parser) inCaption() bool {
	t := &p.t
	closeCaption := func() bool {
		if !p.inScope(scopeTable, dom.TagCaption) {
			return false
		}
		p.generateImpliedEndTags(dom.TagNone)
		p.popUntil(dom.TagCaption)
		p.clearAFEToMarker()
		p.mode = mInTable
		return true
	}
	switch p.tok {
	case tkStartTag:
		switch t.tag {
		case dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagTbody, dom.TagTd, dom.TagTfoot,
			dom.TagTh, dom.TagThead, dom.TagTr:
			return closeCaption()
		}
	case tkEndTag:
		switch t.tag {
		case dom.TagCaption:
			closeCaption()
			return false
		case dom.TagTable:
			return closeCaption()
		case dom.TagBody, dom.TagCol, dom.TagColgroup, dom.TagHTML, dom.TagTbody, dom.TagTd,
			dom.TagTfoot, dom.TagTh, dom.TagThead, dom.TagTr:
			return false
		}
	}
	return p.inBody()
}

func (p *parser) inColumnGroup() bool {
	t := &p.t
	switch p.tok {
	case tkChars:
		if p.splitSpace(p.insertText) {
			return false
		}
	case tkComment:
		p.insertComment(0)
		return false
	case tkDoctype:
		return false
	case tkStartTag:
		switch t.tag {
		case dom.TagHTML:
			return p.inBody()
		case dom.TagCol:
			p.insertVoid()
			return false
		case dom.TagTemplate:
			return p.inHead()
		}
	case tkEndTag:
		switch t.tag {
		case dom.TagColgroup:
			if p.currentIs(dom.TagColgroup) {
				p.pop()
				p.mode = mInTable
			}
			return false
		case dom.TagCol:
			return false
		case dom.TagTemplate:
			return p.inHead()
		}
	case tkEOF:
		return p.inBody()
	}
	if !p.currentIs(dom.TagColgroup) {
		return false
	}
	p.pop()
	p.mode = mInTable
	return true
}

func (p *parser) inTableBody() bool {
	t := &p.t
	switch p.tok {
	case tkStartTag:
		switch t.tag {
		case dom.TagTr:
			p.clearStackBackTo(dom.TagTbody, dom.TagTfoot, dom.TagThead)
			p.insertHTML()
			p.mode = mInRow
			return false
		case dom.TagTh, dom.TagTd:
			p.clearStackBackTo(dom.TagTbody, dom.TagTfoot, dom.TagThead)
			p.insertTag(dom.TagTr)
			p.mode = mInRow
			return true
		case dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagTbody, dom.TagTfoot, dom.TagThead:
			return p.closeTableBody()
		}
	case tkEndTag:
		switch t.tag {
		case dom.TagTbody, dom.TagTfoot, dom.TagThead:
			if p.inScope(scopeTable, t.tag) {
				p.clearStackBackTo(dom.TagTbody, dom.TagTfoot, dom.TagThead)
				p.pop()
				p.mode = mInTable
			}
			return false
		case dom.TagTable:
			return p.closeTableBody()
		case dom.TagBody, dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagHTML, dom.TagTd,
			dom.TagTh, dom.TagTr:
			return false
		}
	}
	return p.inTable()
}

func (p *parser) closeTableBody() bool {
	if !p.inScope(scopeTable, dom.TagTbody, dom.TagThead, dom.TagTfoot) {
		return false
	}
	p.clearStackBackTo(dom.TagTbody, dom.TagTfoot, dom.TagThead)
	p.pop()
	p.mode = mInTable
	return true
}

func (p *parser) inRow() bool {
	t := &p.t
	closeRow := func() bool {
		if !p.inScope(scopeTable, dom.TagTr) {
			return false
		}
		p.clearStackBackTo(dom.TagTr)
		p.pop()
		p.mode = mInTableBody
		return true
	}
	switch p.tok {
	case tkStartTag:
		switch t.tag {
		case dom.TagTh, dom.TagTd:
			p.clearStackBackTo(dom.TagTr)
			p.insertHTML()
			p.mode = mInCell
			p.pushMarker()
			return false
		case dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagTbody, dom.TagTfoot, dom.TagThead, dom.TagTr:
			return closeRow()
		}
	case tkEndTag:
		switch t.tag {
		case dom.TagTr:
			closeRow()
			return false
		case dom.TagTable:
			return closeRow()
		case dom.TagTbody, dom.TagTfoot, dom.TagThead:
			if !p.inScope(scopeTable, t.tag) {
				return false
			}
			return closeRow()
		case dom.TagBody, dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagHTML, dom.TagTd, dom.TagTh:
			return false
		}
	}
	return p.inTable()
}

func (p *parser) closeCell() {
	p.generateImpliedEndTags(dom.TagNone)
	p.popUntil(dom.TagTd, dom.TagTh)
	p.clearAFEToMarker()
	p.mode = mInRow
}

func (p *parser) inCell() bool {
	t := &p.t
	switch p.tok {
	case tkStartTag:
		switch t.tag {
		case dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagTbody, dom.TagTd, dom.TagTfoot,
			dom.TagTh, dom.TagThead, dom.TagTr:
			if !p.inScope(scopeTable, dom.TagTd, dom.TagTh) {
				return false
			}
			p.closeCell()
			return true
		}
	case tkEndTag:
		switch t.tag {
		case dom.TagTd, dom.TagTh:
			if p.inScope(scopeTable, t.tag) {
				p.generateImpliedEndTags(dom.TagNone)
				p.popUntil(t.tag)
				p.clearAFEToMarker()
				p.mode = mInRow
			}
			return false
		case dom.TagBody, dom.TagCaption, dom.TagCol, dom.TagColgroup, dom.TagHTML:
			return false
		case dom.TagTable, dom.TagTbody, dom.TagTfoot, dom.TagThead, dom.TagTr:
			if !p.inScope(scopeTable, t.tag) {
				return false
			}
			p.closeCell()
			return true
		}
	}
	return p.inBody()
}

func (p *parser) switchTemplateMode(m mode) bool {
	p.templateModes.Truncate(p.templateModes.Len() - 1)
	p.templateModes.Push(m)
	p.mode = m
	return true
}

func (p *parser) inTemplate() bool {
	t := &p.t
	switch p.tok {
	case tkChars, tkComment, tkDoctype:
		return p.inBody()
	case tkStartTag:
		switch t.tag {
		case dom.TagBase, dom.TagBasefont, dom.TagBgsound, dom.TagLink, dom.TagMeta, dom.TagNoframes,
			dom.TagScript, dom.TagStyle, dom.TagTemplate, dom.TagTitle:
			return p.inHead()
		case dom.TagCaption, dom.TagColgroup, dom.TagTbody, dom.TagTfoot, dom.TagThead:
			return p.switchTemplateMode(mInTable)
		case dom.TagCol:
			return p.switchTemplateMode(mInColumnGroup)
		case dom.TagTr:
			return p.switchTemplateMode(mInTableBody)
		case dom.TagTd, dom.TagTh:
			return p.switchTemplateMode(mInRow)
		}
		return p.switchTemplateMode(mInBody)
	case tkEndTag:
		if t.tag == dom.TagTemplate {
			return p.inHead()
		}
		return false
	case tkEOF:
		if !p.hasInStack(dom.TagTemplate) {
			p.done = true
			return false
		}
		p.popUntil(dom.TagTemplate)
		p.clearAFEToMarker()
		p.templateModes.Truncate(p.templateModes.Len() - 1)
		p.resetMode()
		return true
	}
	return false
}

func (p *parser) afterBody() bool {
	switch p.tok {
	case tkChars:
		if p.splitSpace(p.inBodySpace) {
			return false
		}
	case tkComment:
		p.insertComment(p.stackAt(0))
		return false
	case tkDoctype:
		return false
	case tkStartTag:
		if p.t.tag == dom.TagHTML {
			return p.inBody()
		}
	case tkEndTag:
		if p.t.tag == dom.TagHTML {
			if p.context == 0 {
				p.mode = mAfterAfterBody
			}
			return false
		}
	case tkEOF:
		p.done = true
		return false
	}
	p.mode = mInBody
	return true
}

func (p *parser) inFrameset() bool {
	t := &p.t
	switch p.tok {
	case tkChars:
		p.insertText(p.onlySpace())
	case tkComment:
		p.insertComment(0)
	case tkStartTag:
		switch t.tag {
		case dom.TagHTML:
			return p.inBody()
		case dom.TagFrameset:
			p.insertHTML()
		case dom.TagFrame:
			p.insertVoid()
		case dom.TagNoframes:
			return p.inHead()
		}
	case tkEndTag:
		if t.tag == dom.TagFrameset && p.stack.Len() > 1 {
			p.pop()
			if p.context == 0 && !p.currentIs(dom.TagFrameset) {
				p.mode = mAfterFrameset
			}
		}
	case tkEOF:
		p.done = true
	}
	return false
}

func (p *parser) afterFrameset() bool {
	t := &p.t
	switch p.tok {
	case tkChars:
		p.insertText(p.onlySpace())
	case tkComment:
		p.insertComment(0)
	case tkStartTag:
		switch t.tag {
		case dom.TagHTML:
			return p.inBody()
		case dom.TagNoframes:
			return p.inHead()
		}
	case tkEndTag:
		if t.tag == dom.TagHTML {
			p.mode = mAfterAfterFrameset
		}
	case tkEOF:
		p.done = true
	}
	return false
}

func (p *parser) afterAfterBody() bool {
	switch p.tok {
	case tkComment:
		p.insertComment(p.docNode)
		return false
	case tkDoctype:
		return p.inBody()
	case tkChars:
		if p.splitSpace(p.inBodySpace) {
			return false
		}
	case tkStartTag:
		if p.t.tag == dom.TagHTML {
			return p.inBody()
		}
	case tkEOF:
		p.done = true
		return false
	}
	p.mode = mInBody
	return true
}

func (p *parser) afterAfterFrameset() bool {
	switch p.tok {
	case tkComment:
		p.insertComment(p.docNode)
	case tkDoctype:
		return p.inBody()
	case tkChars:
		if b := p.onlySpace(); len(b) > 0 {
			p.inBodySpace(b)
		}
	case tkStartTag:
		switch p.t.tag {
		case dom.TagHTML:
			return p.inBody()
		case dom.TagNoframes:
			return p.inHead()
		}
	case tkEOF:
		p.done = true
	}
	return false
}

// foreignContent is the rules for parsing tokens in foreign content.
func (p *parser) foreignContent() bool {
	d := p.doc
	t := &p.t
	switch p.tok {
	case tkChars:
		b := p.chars
		text := false
		for _, c := range b {
			if c != 0 && !isSpaceByte(c) {
				text = true
				break
			}
		}
		if p.t.hasNUL {
			p.buf.Truncate(0)
			for _, c := range b {
				if c == 0 {
					p.buf.AppendSlice(replacement)
				} else {
					p.buf.Push(c)
				}
			}
			b = p.buf.Slice()
		}
		p.insertText(b)
		if text {
			p.framesetOK = false
		}
	case tkComment:
		p.insertComment(0)
	case tkStartTag:
		if breaksOut(t.tag) || t.tag == dom.TagFont && p.hasFontBreakoutAttr() {
			for {
				n := p.current()
				if d.NS(n) == dom.NSHTML || isMathMLTextIP(d, n) || isHTMLIP(d, n) {
					break
				}
				p.pop()
			}
			return p.inMode(p.mode)
		}
		p.insertElement(d.NS(p.adjustedCurrent()))
		if t.selfClosing {
			p.pop()
		}
	case tkEndTag:
		if t.tag == dom.TagBr || t.tag == dom.TagP {
			for {
				n := p.current()
				if d.NS(n) == dom.NSHTML || isMathMLTextIP(d, n) || isHTMLIP(d, n) {
					break
				}
				p.pop()
			}
			return p.inMode(p.mode)
		}
		name := t.tagName
		for i := p.stack.Len() - 1; i > 0; {
			n := p.stackAt(i)
			if equalLower(d.Name(n), name) {
				p.popTo(i)
				return false
			}
			i--
			if d.NS(p.stackAt(i)) == dom.NSHTML {
				return p.inMode(p.mode)
			}
		}
	}
	return false
}

func (p *parser) hasFontBreakoutAttr() bool {
	for _, n := range [...]string{"color", "face", "size"} {
		if _, ok := p.tokenAttr(n); ok {
			return true
		}
	}
	return false
}
