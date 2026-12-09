package html

import (
	"bytes"
	"encoding/binary"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/pagemem"
)

type tokenKind uint8

const (
	tkNone tokenKind = iota
	tkChars
	tkStartTag
	tkEndTag
	tkComment
	tkDoctype
	tkEOF
)

type state uint8

const (
	sData state = iota
	sRCDATA
	sRAWTEXT
	sScriptData
	sPLAINTEXT
	sTagOpen
	sEndTagOpen
	sTagName
	sRCDATALessThan
	sRCDATAEndTagOpen
	sRCDATAEndTagName
	sRAWTEXTLessThan
	sRAWTEXTEndTagOpen
	sRAWTEXTEndTagName
	sScriptLessThan
	sScriptEndTagOpen
	sScriptEndTagName
	sScriptEscapeStart
	sScriptEscapeStartDash
	sScriptEscaped
	sScriptEscapedDash
	sScriptEscapedDashDash
	sScriptEscapedLessThan
	sScriptEscapedEndTagOpen
	sScriptEscapedEndTagName
	sScriptDoubleEscapeStart
	sScriptDoubleEscaped
	sScriptDoubleEscapedDash
	sScriptDoubleEscapedDashDash
	sScriptDoubleEscapedLessThan
	sScriptDoubleEscapeEnd
	sBeforeAttrName
	sAttrName
	sAfterAttrName
	sBeforeAttrValue
	sAttrValueDouble
	sAttrValueSingle
	sAttrValueUnquoted
	sAfterAttrValueQuoted
	sSelfClosingStartTag
	sBogusComment
	sMarkupDeclarationOpen
	sCommentStart
	sCommentStartDash
	sComment
	sCommentLessThan
	sCommentLessThanBang
	sCommentLessThanBangDash
	sCommentLessThanBangDashDash
	sCommentEndDash
	sCommentEnd
	sCommentEndBang
	sDoctype
	sBeforeDoctypeName
	sDoctypeName
	sAfterDoctypeName
	sAfterDoctypePublicKeyword
	sBeforeDoctypePublicID
	sDoctypePublicIDDouble
	sDoctypePublicIDSingle
	sAfterDoctypePublicID
	sBetweenDoctypePublicAndSystemIDs
	sAfterDoctypeSystemKeyword
	sBeforeDoctypeSystemID
	sDoctypeSystemIDDouble
	sDoctypeSystemIDSingle
	sAfterDoctypeSystemID
	sBogusDoctype
	sCDATASection
	sCDATASectionBracket
	sCDATASectionEnd
	sCharRef
	sNamedCharRef
	sAmbiguousAmpersand
	sNumericCharRef
	sHexCharRefStart
	sDecimalCharRefStart
	sHexCharRef
	sDecimalCharRef
	sNumericCharRefEnd
)

// attrSpan locates one attribute in tokenizer.attrBuf: the name, then the
// value right after it.
type attrSpan struct {
	name, nameLen, valLen uint32
}

func (a *attrSpan) val() uint32 { return a.name + a.nameLen }

const eof = -1

// tokenizer is the HTML tokenization state machine. Every buffer is a Vec in
// the scratch arena; a token's bytes are valid until the next call to next.
type tokenizer struct {
	src         []byte
	pos         int
	owned       bool // src is the parser's copy, whose consumed part document.write may reuse
	state       state
	returnState state
	hasNUL      bool
	slow        bool // for tests: no fast paths
	// ranOut is set once the tokenizer read to the end of src or decided
	// something on the few bytes left there.
	ranOut bool
	// cdata is set by the tree builder while the adjusted current node is
	// foreign, which lets a CDATA section through.
	cdata bool

	pending     tokenKind // a token held back while text is emitted first
	pendingKind tokenKind // start or end tag, while one is being read
	// A character token is text's bytes followed by src[spanLo:spanHi]:
	// text read straight from the input is not copied.
	text           pagemem.Vec[byte]
	spanLo, spanHi int

	name        pagemem.Vec[byte] // doctype name, or a tag name being built
	tagName     []byte            // the tag token's name: in src or in name
	tag         dom.Tag
	selfClosing bool
	attrBuf     pagemem.Vec[byte]
	attrs       pagemem.Vec[attrSpan]
	inAttr      bool
	comment     pagemem.Vec[byte]
	public      pagemem.Vec[byte]
	system      pagemem.Vec[byte]
	hasName     bool
	hasPublic   bool
	hasSystem   bool
	forceQuirks bool

	lastStart pagemem.Vec[byte]
	tmp       pagemem.Vec[byte]
	charCode  int
}

func newTokenizer(src []byte, scratch *pagemem.Arena) *tokenizer {
	t := &tokenizer{}
	t.init(src, scratch)
	return t
}

func (t *tokenizer) init(src []byte, scratch *pagemem.Arena) {
	if bytes.IndexByte(src, '\r') >= 0 {
		src = normalizeNewlines(src, scratch)
	}
	t.src = src
	t.hasNUL = bytes.IndexByte(src, 0) >= 0
	t.text = pagemem.NewVec[byte](scratch, 4096)
	t.name = pagemem.NewVec[byte](scratch, 32)
	t.attrBuf = pagemem.NewVec[byte](scratch, 256)
	t.attrs = pagemem.NewVec[attrSpan](scratch, 16)
	t.comment = pagemem.NewVec[byte](scratch, 64)
	t.public = pagemem.NewVec[byte](scratch, 64)
	t.system = pagemem.NewVec[byte](scratch, 64)
	t.lastStart = pagemem.NewVec[byte](scratch, 16)
	t.tmp = pagemem.NewVec[byte](scratch, 32)
}

// normalizeNewlines copies src into scratch with CR LF and lone CR turned
// into LF, the input stream preprocessing step.
func normalizeNewlines(src []byte, scratch *pagemem.Arena) []byte {
	v := pagemem.NewVec[byte](scratch, len(src))
	for len(src) > 0 {
		i := bytes.IndexByte(src, '\r')
		if i < 0 {
			v.AppendSlice(src)
			break
		}
		v.AppendSlice(src[:i])
		v.Push('\n')
		src = src[i+1:]
		if len(src) > 0 && src[0] == '\n' {
			src = src[1:]
		}
	}
	return v.Slice()
}

func lower(c int) int {
	if c >= 'A' && c <= 'Z' {
		return c + 0x20
	}
	return c
}

func isAlphaInt(c int) bool    { return c|0x20 >= 'a' && c|0x20 <= 'z' }
func isDigitInt(c int) bool    { return c >= '0' && c <= '9' }
func isAlnumInt(c int) bool    { return isAlphaInt(c) || isDigitInt(c) }
func isHexInt(c int) bool      { return isDigitInt(c) || c|0x20 >= 'a' && c|0x20 <= 'f' }
func isTabLFFFSp(c int) bool   { return c == '\t' || c == '\n' || c == '\f' || c == ' ' }
func isUpperInt(c int) bool    { return c >= 'A' && c <= 'Z' }
func (t *tokenizer) read() int { return t.peekAt(0) }

func (t *tokenizer) peekAt(k int) int {
	if t.pos+k < len(t.src) {
		return int(t.src[t.pos+k])
	}
	t.ranOut = true
	return eof
}

// short reports whether rest, the input left, may be the start of
// keyword, matched without case, cut where the input ends, and notes that
// the tokenizer ran out.
func (t *tokenizer) short(rest []byte, keyword string) bool {
	if len(rest) >= len(keyword) || !asciiEqualFold(rest, keyword[:len(rest)]) {
		return false
	}
	t.ranOut = true
	return true
}

var replacement = []byte("�")

func (t *tokenizer) emitText(b []byte) {
	t.flushSpan()
	t.text.AppendSlice(b)
}

func (t *tokenizer) emitByte(c int) {
	t.flushSpan()
	t.text.Push(byte(c))
}

// emitSrc adds src[i:j] to the character token.
func (t *tokenizer) emitSrc(i, j int) {
	if t.spanHi == i {
		t.spanHi = j
		return
	}
	t.flushSpan()
	t.spanLo, t.spanHi = i, j
}

func (t *tokenizer) flushSpan() {
	if t.spanHi > t.spanLo {
		t.text.AppendSlice(t.src[t.spanLo:t.spanHi])
	}
	t.spanLo, t.spanHi = 0, 0
}

func (t *tokenizer) hasText() bool { return t.text.Len() > 0 || t.spanHi > t.spanLo }

// chars is the character token's text. It aliases src or scratch memory and
// must not be written.
func (t *tokenizer) chars() []byte {
	if t.text.Len() == 0 {
		return t.src[t.spanLo:t.spanHi]
	}
	t.flushSpan()
	return t.text.Slice()
}

// emit returns token k, or the pending text first and k after it.
func (t *tokenizer) emit(k tokenKind) tokenKind {
	if k == tkStartTag || k == tkEndTag {
		t.finishAttr()
		if t.tagName == nil {
			t.tagName = t.name.Slice()
			t.tag = dom.LookupTag(t.tagName)
		}
	}
	if t.hasText() && k != tkChars {
		t.pending = k
		return tkChars
	}
	return k
}

func (t *tokenizer) newTag() {
	t.name.Truncate(0)
	t.tagName = nil
	t.attrBuf.Truncate(0)
	t.attrs.Truncate(0)
	t.selfClosing = false
	t.inAttr = false
}

func (t *tokenizer) startAttr() {
	t.finishAttr()
	t.attrs.Push(attrSpan{name: uint32(t.attrBuf.Len())})
	t.inAttr = true
}

func (t *tokenizer) endAttrName() {
	a := t.attrs.Last()
	a.nameLen = uint32(t.attrBuf.Len()) - a.name
}

// finishAttr completes the current attribute, dropping it if an earlier one
// has the same name.
func (t *tokenizer) finishAttr() {
	if !t.inAttr {
		return
	}
	t.inAttr = false
	n := t.attrs.Len() - 1
	a := t.attrs.At(n)
	a.valLen = uint32(t.attrBuf.Len()) - a.val()
	buf := t.attrBuf.Slice()
	name := buf[a.name : a.name+a.nameLen]
	for i := 0; i < n; i++ {
		b := t.attrs.At(i)
		if string(buf[b.name:b.name+b.nameLen]) == string(name) {
			t.attrBuf.Truncate(int(a.name))
			t.attrs.Truncate(n)
			return
		}
	}
}

func (t *tokenizer) attrName(a *attrSpan) []byte {
	return t.attrBuf.Slice()[a.name : a.name+a.nameLen]
}

func (t *tokenizer) attrValue(a *attrSpan) []byte {
	v := a.val()
	return t.attrBuf.Slice()[v : v+a.valLen]
}

func (t *tokenizer) newComment() { t.comment.Truncate(0) }

func (t *tokenizer) newDoctype() {
	t.name.Truncate(0)
	t.public.Truncate(0)
	t.system.Truncate(0)
	t.hasName, t.hasPublic, t.hasSystem, t.forceQuirks = false, false, false, false
}

// switchTo enters a text state after the start tag just emitted, which the
// state's end tag must match. Only these states check end tags, so the
// last start tag is recorded here rather than for every tag.
func (t *tokenizer) switchTo(st state) {
	t.state = st
	t.lastStart.Truncate(0)
	t.lastStart.AppendSlice(t.tagName)
}

func (t *tokenizer) appropriateEndTag() bool {
	return t.lastStart.Len() > 0 && string(t.name.Slice()) == string(t.lastStart.Slice())
}

func (t *tokenizer) inAttrValue() bool {
	switch t.returnState {
	case sAttrValueDouble, sAttrValueSingle, sAttrValueUnquoted:
		return true
	}
	return false
}

// flushCharRef sends b, consumed as part of a character reference, where the
// reference's text belongs.
func (t *tokenizer) flushCharRef(b []byte) {
	if t.inAttrValue() {
		t.attrBuf.AppendSlice(b)
	} else {
		t.emitText(b)
	}
}

// scanText appends the run of src from pos up to the first byte in stop
// (at most '<', '&' and NUL) to t.text and advances past it.
func (t *tokenizer) scanText(lt, amp, nul bool) {
	rest := t.src[t.pos:]
	var j int
	switch {
	case lt && amp:
		j = kern.IndexAny2(rest, '<', '&')
	case lt:
		j = bytes.IndexByte(rest, '<')
	default:
		j = -1
	}
	if j < 0 {
		j = len(rest)
	}
	if nul && t.hasNUL {
		if k := bytes.IndexByte(rest[:j], 0); k >= 0 {
			j = k
		}
	}
	t.emitSrc(t.pos, t.pos+j)
	t.pos += j
}

// data runs the data state, character references and the tag states after
// it while the input takes the common forms, and reports false when the
// state machine must take over from t.state.
func (t *tokenizer) data() (tokenKind, bool) {
	src := t.src
	for {
		i := t.pos
		j := indexLtAmp(src, i)
		if j < 0 {
			t.emitSrc(i, len(src))
			t.pos = len(src)
			return t.emit(tkEOF), true
		}
		t.emitSrc(i, i+j)
		i += j
		t.pos = i
		if src[i] == '&' {
			if !t.dataCharRef() {
				return 0, false
			}
			continue
		}
		if i+2 >= len(src) {
			return 0, false
		}
		c := src[i+1]
		if c|0x20-'a' < 26 {
			t.pos = i + 1
			t.newTag()
			t.pendingKind = tkStartTag
			t.state = sTagName
			return t.scanTagName()
		}
		if c == '/' && src[i+2]|0x20-'a' < 26 {
			t.pos = i + 2
			t.newTag()
			t.pendingKind = tkEndTag
			t.state = sTagName
			return t.scanTagName()
		}
		return 0, false
	}
}

// attrNameEnd is the index of the first byte from i that ends an attribute
// name, or len(src).
func attrNameEnd(src []byte, i int) int {
	if i+8 <= len(src) {
		w := binary.LittleEndian.Uint64(src[i:])
		if m := ltMask(w, 0x21) | eqMask(w, '/') | eqMask(w, '>') | eqMask(w, '='); m != 0 {
			n := firstByte(m)
			if c := byte(w >> (8 * n)); (nameStopBits|1<<'=')>>c&1 != 0 {
				return i + n
			}
		}
	}
	for i < len(src) && !attrNameStop[src[i]] {
		i++
	}
	return i
}

// indexQuoteAmp is the index in b of the first q or '&', or -1.
func indexQuoteAmp(b []byte, q byte) int {
	if len(b) >= 8 {
		w := binary.LittleEndian.Uint64(b)
		if m := eqMask(w, q) | eqMask(w, '&'); m != 0 {
			return firstByte(m)
		}
		if j := kern.IndexAny2(b[8:], q, '&'); j >= 0 {
			return j + 8
		}
		return -1
	}
	return kern.IndexAny2(b, q, '&')
}

// indexLtAmp is the offset from i of the next '<' or '&' in src, or -1.
// Most runs of text between tags are short, so the first eight bytes are
// checked in place.
func indexLtAmp(src []byte, i int) int {
	if i+8 <= len(src) {
		w := binary.LittleEndian.Uint64(src[i:])
		if m := eqMask(w, '<') | eqMask(w, '&'); m != 0 {
			return firstByte(m)
		}
		if j := kern.IndexAny2(src[i+8:], '<', '&'); j >= 0 {
			return j + 8
		}
		return -1
	}
	return kern.IndexAny2(src[i:], '<', '&')
}

// dataCharRef consumes the character reference at pos, an ampersand in the
// data state, and reports false, with nothing consumed, if it should be left
// to the state machine.
// textWithRefs collects text and character references in the data state,
// from the '&' at t.pos, and reports whether it stopped at a '<'. When it
// reports false the state machine takes over from t.pos and t.state.
func (t *tokenizer) textWithRefs() bool {
	src := t.src
	for src[t.pos] == '&' {
		if !t.dataCharRef() {
			return false
		}
		k := indexLtAmp(src, t.pos)
		if k < 0 {
			return false
		}
		t.emitSrc(t.pos, t.pos+k)
		t.pos += k
	}
	return true
}

func (t *tokenizer) dataCharRef() bool {
	src := t.src
	i := t.pos + 1
	if i >= len(src) {
		return false
	}
	switch c := src[i]; {
	case isAlnumInt(int(c)):
		t.pos = i
		t.returnState = sData
		t.namedCharRef()
		return t.state == sData
	case c == '#':
		i++
		base := 10
		if i < len(src) && src[i]|0x20 == 'x' {
			base = 16
			i++
		}
		start, code := i, 0
		for ; i < len(src); i++ {
			d := int(src[i]) - '0'
			if d >= 10 || d < 0 {
				if base == 10 || src[i]|0x20-'a' >= 6 {
					break
				}
				d = int(src[i]|0x20-'a') + 10
			}
			if code <= 0x10FFFF {
				code = code*base + d
			}
		}
		if i == start || i >= len(src) || src[i] != ';' {
			return false
		}
		t.pos = i + 1
		var buf [utf8.UTFMax]byte
		t.emitText(buf[:utf8.EncodeRune(buf[:], numericRef(code))])
		return true
	}
	t.emitSrc(t.pos, i)
	t.pos = i
	return true
}

// next runs the state machine to the next token. Consecutive characters come
// as one tkChars token in t.text.
func (t *tokenizer) next() tokenKind {
	t.text.Truncate(0)
	t.spanLo, t.spanHi = 0, 0
	if t.pending != tkNone {
		k := t.pending
		t.pending = tkNone
		return k
	}
	if t.state == sData && !t.slow {
		if k, done := t.data(); done {
			return k
		}
	}
	for {
		switch t.state {
		case sData:
			t.scanText(true, true, false)
			switch c := t.read(); c {
			case '&':
				t.pos++
				t.returnState = sData
				t.state = sCharRef
			case '<':
				t.pos++
				t.state = sTagOpen
			case eof:
				return t.emit(tkEOF)
			}

		case sRCDATA:
			t.scanText(true, true, true)
			switch c := t.read(); c {
			case '&':
				t.pos++
				t.returnState = sRCDATA
				t.state = sCharRef
			case '<':
				t.pos++
				t.state = sRCDATALessThan
			case 0:
				t.pos++
				t.emitText(replacement)
			case eof:
				return t.emit(tkEOF)
			}

		case sRAWTEXT, sScriptData:
			t.scanText(true, false, true)
			switch c := t.read(); c {
			case '<':
				t.pos++
				if t.state == sRAWTEXT {
					t.state = sRAWTEXTLessThan
				} else {
					t.state = sScriptLessThan
				}
			case 0:
				t.pos++
				t.emitText(replacement)
			case eof:
				return t.emit(tkEOF)
			}

		case sPLAINTEXT:
			t.scanText(false, false, true)
			if t.read() == eof {
				return t.emit(tkEOF)
			}
			t.pos++
			t.emitText(replacement)

		case sTagOpen:
			switch c := t.read(); {
			case c == '!':
				t.pos++
				if t.hasText() {
					// Whether CDATA is allowed depends on the text before it.
					t.state = sMarkupDeclarationOpen
					return tkChars
				}
				t.state = sMarkupDeclarationOpen
			case c == '/':
				t.pos++
				t.state = sEndTagOpen
			case isAlphaInt(c):
				t.newTag()
				t.state = sTagName
				t.pendingKind = tkStartTag
			case c == '?':
				t.newComment()
				t.state = sBogusComment
			case c == eof:
				t.emitByte('<')
				return t.emit(tkEOF)
			default:
				t.emitSrc(t.pos-1, t.pos)
				t.state = sData
			}

		case sEndTagOpen:
			switch c := t.read(); {
			case isAlphaInt(c):
				t.newTag()
				t.state = sTagName
				t.pendingKind = tkEndTag
			case c == '>':
				t.pos++
				t.state = sData
			case c == eof:
				t.emitText([]byte("</"))
				return t.emit(tkEOF)
			default:
				t.newComment()
				t.state = sBogusComment
			}

		case sTagName:
			if k, done := t.scanTagName(); done {
				return k
			}

		case sRCDATALessThan, sRAWTEXTLessThan:
			if t.read() == '/' {
				t.pos++
				t.tmp.Truncate(0)
				t.state++ // the matching end tag open state
			} else {
				t.emitByte('<')
				t.state = t.textState()
			}

		case sRCDATAEndTagOpen, sRAWTEXTEndTagOpen, sScriptEndTagOpen, sScriptEscapedEndTagOpen:
			if isAlphaInt(t.read()) {
				t.newTag()
				t.pendingKind = tkEndTag
				t.state++ // the matching end tag name state
			} else {
				t.emitText([]byte("</"))
				t.state = t.textState()
			}

		case sRCDATAEndTagName, sRAWTEXTEndTagName, sScriptEndTagName, sScriptEscapedEndTagName:
			c := t.read()
			switch {
			case isTabLFFFSp(c) && t.appropriateEndTag():
				t.pos++
				t.state = sBeforeAttrName
				continue
			case c == '/' && t.appropriateEndTag():
				t.pos++
				t.state = sSelfClosingStartTag
				continue
			case c == '>' && t.appropriateEndTag():
				t.pos++
				t.state = sData
				return t.emit(tkEndTag)
			case isAlphaInt(c):
				t.pos++
				t.name.Push(byte(lower(c)))
				t.tmp.Push(byte(c))
				continue
			}
			t.emitText([]byte("</"))
			t.emitText(t.tmp.Slice())
			t.state = t.textState()

		case sScriptLessThan:
			switch t.read() {
			case '/':
				t.pos++
				t.tmp.Truncate(0)
				t.state = sScriptEndTagOpen
			case '!':
				t.pos++
				t.emitText([]byte("<!"))
				t.state = sScriptEscapeStart
			default:
				t.emitByte('<')
				t.state = sScriptData
			}

		case sScriptEscapeStart, sScriptEscapeStartDash:
			if t.read() == '-' {
				t.pos++
				t.emitByte('-')
				if t.state == sScriptEscapeStart {
					t.state = sScriptEscapeStartDash
				} else {
					t.state = sScriptEscapedDashDash
				}
			} else {
				t.state = sScriptData
			}

		case sScriptEscaped:
			t.scanScriptEscaped('-')
			switch c := t.read(); c {
			case '-':
				t.pos++
				t.emitByte('-')
				t.state = sScriptEscapedDash
			case '<':
				t.pos++
				t.state = sScriptEscapedLessThan
			case 0:
				t.pos++
				t.emitText(replacement)
			case eof:
				return t.emit(tkEOF)
			}

		case sScriptEscapedDash, sScriptEscapedDashDash:
			switch c := t.read(); c {
			case '-':
				t.pos++
				t.emitByte('-')
				t.state = sScriptEscapedDashDash
			case '<':
				t.pos++
				t.state = sScriptEscapedLessThan
			case '>':
				t.pos++
				if t.state == sScriptEscapedDashDash {
					t.emitByte('>')
					t.state = sScriptData
				} else {
					t.emitByte('>')
					t.state = sScriptEscaped
				}
			case 0:
				t.pos++
				t.emitText(replacement)
				t.state = sScriptEscaped
			case eof:
				return t.emit(tkEOF)
			default:
				t.pos++
				t.emitByte(c)
				t.state = sScriptEscaped
			}

		case sScriptEscapedLessThan:
			switch c := t.read(); {
			case c == '/':
				t.pos++
				t.tmp.Truncate(0)
				t.state = sScriptEscapedEndTagOpen
			case isAlphaInt(c):
				t.tmp.Truncate(0)
				t.emitByte('<')
				t.state = sScriptDoubleEscapeStart
			default:
				t.emitByte('<')
				t.state = sScriptEscaped
			}

		case sScriptDoubleEscapeStart, sScriptDoubleEscapeEnd:
			c := t.read()
			switch {
			case isTabLFFFSp(c) || c == '/' || c == '>':
				t.pos++
				t.emitByte(c)
				script := string(t.tmp.Slice()) == "script"
				if t.state == sScriptDoubleEscapeStart {
					t.state = sScriptEscaped
					if script {
						t.state = sScriptDoubleEscaped
					}
				} else {
					t.state = sScriptDoubleEscaped
					if script {
						t.state = sScriptEscaped
					}
				}
			case isAlphaInt(c):
				t.pos++
				t.tmp.Push(byte(lower(c)))
				t.emitByte(c)
			default:
				if t.state == sScriptDoubleEscapeStart {
					t.state = sScriptEscaped
				} else {
					t.state = sScriptDoubleEscaped
				}
			}

		case sScriptDoubleEscaped:
			t.scanScriptEscaped('-')
			switch c := t.read(); c {
			case '-':
				t.pos++
				t.emitByte('-')
				t.state = sScriptDoubleEscapedDash
			case '<':
				t.pos++
				t.emitByte('<')
				t.state = sScriptDoubleEscapedLessThan
			case 0:
				t.pos++
				t.emitText(replacement)
			case eof:
				return t.emit(tkEOF)
			}

		case sScriptDoubleEscapedDash, sScriptDoubleEscapedDashDash:
			switch c := t.read(); c {
			case '-':
				t.pos++
				t.emitByte('-')
				t.state = sScriptDoubleEscapedDashDash
			case '<':
				t.pos++
				t.emitByte('<')
				t.state = sScriptDoubleEscapedLessThan
			case '>':
				t.pos++
				t.emitByte('>')
				if t.state == sScriptDoubleEscapedDashDash {
					t.state = sScriptData
				} else {
					t.state = sScriptDoubleEscaped
				}
			case 0:
				t.pos++
				t.emitText(replacement)
				t.state = sScriptDoubleEscaped
			case eof:
				return t.emit(tkEOF)
			default:
				t.pos++
				t.emitByte(c)
				t.state = sScriptDoubleEscaped
			}

		case sScriptDoubleEscapedLessThan:
			if t.read() == '/' {
				t.pos++
				t.tmp.Truncate(0)
				t.emitByte('/')
				t.state = sScriptDoubleEscapeEnd
			} else {
				t.state = sScriptDoubleEscaped
			}

		case sBeforeAttrName:
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
			case c == '/' || c == '>' || c == eof:
				t.state = sAfterAttrName
			case c == '=':
				t.pos++
				t.startAttr()
				t.attrBuf.Push('=')
				t.state = sAttrName
			default:
				t.startAttr()
				t.state = sAttrName
			}

		case sAttrName:
			t.scanRun(&t.attrBuf, &attrNameStop, true)
			c := t.read()
			switch {
			case isTabLFFFSp(c) || c == '/' || c == '>' || c == eof:
				t.endAttrName()
				t.state = sAfterAttrName
			case c == '=':
				t.pos++
				t.endAttrName()
				t.state = sBeforeAttrValue
			case c == 0:
				t.pos++
				t.attrBuf.AppendSlice(replacement)
			default:
				t.pos++
				t.attrBuf.Push(byte(lower(c)))
			}

		case sAfterAttrName:
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
			case c == '/':
				t.pos++
				t.state = sSelfClosingStartTag
			case c == '=':
				t.pos++
				t.state = sBeforeAttrValue
			case c == '>':
				t.pos++
				t.state = sData
				return t.emit(t.pendingKind)
			case c == eof:
				return t.emit(tkEOF)
			default:
				t.startAttr()
				t.state = sAttrName
			}

		case sBeforeAttrValue:
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
			case c == '"':
				t.pos++
				t.state = sAttrValueDouble
			case c == '\'':
				t.pos++
				t.state = sAttrValueSingle
			case c == '>':
				t.pos++
				t.state = sData
				return t.emit(t.pendingKind)
			default:
				t.state = sAttrValueUnquoted
			}

		case sAttrValueDouble, sAttrValueSingle:
			q := byte('"')
			if t.state == sAttrValueSingle {
				q = '\''
			}
			rest := t.src[t.pos:]
			j := kern.IndexAny2(rest, q, '&')
			if j < 0 {
				j = len(rest)
			}
			if t.hasNUL {
				if k := bytes.IndexByte(rest[:j], 0); k >= 0 {
					j = k
				}
			}
			t.attrBuf.AppendSlice(rest[:j])
			t.pos += j
			switch c := t.read(); c {
			case int(q):
				t.pos++
				t.state = sAfterAttrValueQuoted
			case '&':
				t.pos++
				t.returnState = t.state
				t.state = sCharRef
			case 0:
				t.pos++
				t.attrBuf.AppendSlice(replacement)
			case eof:
				return t.emit(tkEOF)
			}

		case sAttrValueUnquoted:
			t.scanRun(&t.attrBuf, &unquotedStop, false)
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
				t.state = sBeforeAttrName
			case c == '&':
				t.pos++
				t.returnState = sAttrValueUnquoted
				t.state = sCharRef
			case c == '>':
				t.pos++
				t.state = sData
				return t.emit(t.pendingKind)
			case c == 0:
				t.pos++
				t.attrBuf.AppendSlice(replacement)
			case c == eof:
				return t.emit(tkEOF)
			default:
				t.pos++
				t.attrBuf.Push(byte(c))
			}

		case sAfterAttrValueQuoted:
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
				t.state = sBeforeAttrName
			case c == '/':
				t.pos++
				t.state = sSelfClosingStartTag
			case c == '>':
				t.pos++
				t.state = sData
				return t.emit(t.pendingKind)
			case c == eof:
				return t.emit(tkEOF)
			default:
				t.state = sBeforeAttrName
			}

		case sSelfClosingStartTag:
			switch c := t.read(); c {
			case '>':
				t.pos++
				t.selfClosing = true
				t.state = sData
				return t.emit(t.pendingKind)
			case eof:
				return t.emit(tkEOF)
			default:
				t.state = sBeforeAttrName
			}

		case sBogusComment:
			rest := t.src[t.pos:]
			j := bytes.IndexByte(rest, '>')
			if j < 0 {
				j = len(rest)
			}
			t.appendNoNUL(&t.comment, rest[:j])
			t.pos += j
			t.state = sData
			if t.pos < len(t.src) {
				t.pos++
			} else {
				t.ranOut = true
			}
			return t.emit(tkComment)

		case sMarkupDeclarationOpen:
			rest := t.src[t.pos:]
			t.short(rest, "--")
			t.short(rest, "doctype")
			if t.cdata {
				t.short(rest, "[cdata[")
			}
			switch {
			case bytes.HasPrefix(rest, []byte("--")):
				t.pos += 2
				t.newComment()
				t.state = sCommentStart
			case len(rest) >= 7 && asciiEqualFold(rest[:7], "doctype"):
				t.pos += 7
				t.state = sDoctype
			case t.cdata && bytes.HasPrefix(rest, []byte("[CDATA[")):
				t.pos += 7
				t.state = sCDATASection
			default:
				t.newComment()
				t.state = sBogusComment
			}

		case sCommentStart:
			switch t.read() {
			case '-':
				t.pos++
				t.state = sCommentStartDash
			case '>':
				t.pos++
				t.state = sData
				return t.emit(tkComment)
			default:
				t.state = sComment
			}

		case sCommentStartDash:
			switch t.read() {
			case '-':
				t.pos++
				t.state = sCommentEnd
			case '>':
				t.pos++
				t.state = sData
				return t.emit(tkComment)
			case eof:
				t.state = sData
				return t.emit(tkComment)
			default:
				t.comment.Push('-')
				t.state = sComment
			}

		case sComment:
			rest := t.src[t.pos:]
			j := kern.IndexAny2(rest, '<', '-')
			if j < 0 {
				j = len(rest)
			}
			t.appendNoNUL(&t.comment, rest[:j])
			t.pos += j
			switch t.read() {
			case '<':
				t.pos++
				t.comment.Push('<')
				t.state = sCommentLessThan
			case '-':
				t.pos++
				t.state = sCommentEndDash
			case eof:
				t.state = sData
				return t.emit(tkComment)
			}

		case sCommentLessThan:
			switch t.read() {
			case '!':
				t.pos++
				t.comment.Push('!')
				t.state = sCommentLessThanBang
			case '<':
				t.pos++
				t.comment.Push('<')
			default:
				t.state = sComment
			}

		case sCommentLessThanBang:
			if t.read() == '-' {
				t.pos++
				t.state = sCommentLessThanBangDash
			} else {
				t.state = sComment
			}

		case sCommentLessThanBangDash:
			if t.read() == '-' {
				t.pos++
				t.state = sCommentLessThanBangDashDash
			} else {
				t.state = sCommentEndDash
			}

		case sCommentLessThanBangDashDash:
			t.state = sCommentEnd

		case sCommentEndDash:
			switch t.read() {
			case '-':
				t.pos++
				t.state = sCommentEnd
			case eof:
				t.state = sData
				return t.emit(tkComment)
			default:
				t.comment.Push('-')
				t.state = sComment
			}

		case sCommentEnd:
			switch t.read() {
			case '>':
				t.pos++
				t.state = sData
				return t.emit(tkComment)
			case '!':
				t.pos++
				t.state = sCommentEndBang
			case '-':
				t.pos++
				t.comment.Push('-')
			case eof:
				t.state = sData
				return t.emit(tkComment)
			default:
				t.comment.AppendSlice([]byte("--"))
				t.state = sComment
			}

		case sCommentEndBang:
			switch t.read() {
			case '-':
				t.pos++
				t.comment.AppendSlice([]byte("--!"))
				t.state = sCommentEndDash
			case '>':
				t.pos++
				t.state = sData
				return t.emit(tkComment)
			case eof:
				t.state = sData
				return t.emit(tkComment)
			default:
				t.comment.AppendSlice([]byte("--!"))
				t.state = sComment
			}

		case sDoctype:
			t.newDoctype()
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
				t.state = sBeforeDoctypeName
			case c == eof:
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			default:
				t.state = sBeforeDoctypeName
			}

		case sBeforeDoctypeName:
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
			case c == '>':
				t.pos++
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			case c == eof:
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			default:
				t.hasName = true
				t.state = sDoctypeName
			}

		case sDoctypeName:
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
				t.state = sAfterDoctypeName
			case c == '>':
				t.pos++
				t.state = sData
				return t.emit(tkDoctype)
			case c == 0:
				t.pos++
				t.name.AppendSlice(replacement)
			case c == eof:
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			default:
				t.pos++
				t.name.Push(byte(lower(c)))
			}

		case sAfterDoctypeName:
			rest := t.src[t.pos:]
			t.short(rest, "public")
			t.short(rest, "system")
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
			case c == '>':
				t.pos++
				t.state = sData
				return t.emit(tkDoctype)
			case c == eof:
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			case len(rest) >= 6 && asciiEqualFold(rest[:6], "public"):
				t.pos += 6
				t.state = sAfterDoctypePublicKeyword
			case len(rest) >= 6 && asciiEqualFold(rest[:6], "system"):
				t.pos += 6
				t.state = sAfterDoctypeSystemKeyword
			default:
				t.forceQuirks = true
				t.state = sBogusDoctype
			}

		case sAfterDoctypePublicKeyword, sBeforeDoctypePublicID, sAfterDoctypeSystemKeyword, sBeforeDoctypeSystemID:
			public := t.state == sAfterDoctypePublicKeyword || t.state == sBeforeDoctypePublicID
			keyword := t.state == sAfterDoctypePublicKeyword || t.state == sAfterDoctypeSystemKeyword
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
				if keyword {
					t.state++ // the before identifier state
				}
			case c == '"' || c == '\'':
				t.pos++
				if public {
					t.hasPublic = true
					t.state = sDoctypePublicIDDouble
				} else {
					t.hasSystem = true
					t.state = sDoctypeSystemIDDouble
				}
				if c == '\'' {
					t.state++
				}
			case c == '>':
				t.pos++
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			case c == eof:
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			default:
				t.forceQuirks = true
				t.state = sBogusDoctype
			}

		case sDoctypePublicIDDouble, sDoctypePublicIDSingle, sDoctypeSystemIDDouble, sDoctypeSystemIDSingle:
			q := '"'
			if t.state == sDoctypePublicIDSingle || t.state == sDoctypeSystemIDSingle {
				q = '\''
			}
			id := &t.public
			if t.state >= sDoctypeSystemIDDouble {
				id = &t.system
			}
			switch c := t.read(); c {
			case int(q):
				t.pos++
				if id == &t.public {
					t.state = sAfterDoctypePublicID
				} else {
					t.state = sAfterDoctypeSystemID
				}
			case 0:
				t.pos++
				id.AppendSlice(replacement)
			case '>':
				t.pos++
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			case eof:
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			default:
				t.pos++
				id.Push(byte(c))
			}

		case sAfterDoctypePublicID, sBetweenDoctypePublicAndSystemIDs:
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
				t.state = sBetweenDoctypePublicAndSystemIDs
			case c == '>':
				t.pos++
				t.state = sData
				return t.emit(tkDoctype)
			case c == '"' || c == '\'':
				t.pos++
				t.hasSystem = true
				t.state = sDoctypeSystemIDDouble
				if c == '\'' {
					t.state = sDoctypeSystemIDSingle
				}
			case c == eof:
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			default:
				t.forceQuirks = true
				t.state = sBogusDoctype
			}

		case sAfterDoctypeSystemID:
			switch c := t.read(); {
			case isTabLFFFSp(c):
				t.pos++
			case c == '>':
				t.pos++
				t.state = sData
				return t.emit(tkDoctype)
			case c == eof:
				t.forceQuirks = true
				t.state = sData
				return t.emit(tkDoctype)
			default:
				t.state = sBogusDoctype
			}

		case sBogusDoctype:
			rest := t.src[t.pos:]
			j := bytes.IndexByte(rest, '>')
			t.state = sData
			if j < 0 {
				t.pos = len(t.src)
				t.ranOut = true
				return t.emit(tkDoctype)
			}
			t.pos += j + 1
			return t.emit(tkDoctype)

		case sCDATASection:
			rest := t.src[t.pos:]
			j := bytes.IndexByte(rest, ']')
			if j < 0 {
				t.emitText(rest)
				t.pos = len(t.src)
				t.ranOut = true
				return t.emit(tkEOF)
			}
			t.emitText(rest[:j])
			t.pos += j + 1
			t.state = sCDATASectionBracket

		case sCDATASectionBracket:
			if t.read() == ']' {
				t.pos++
				t.state = sCDATASectionEnd
			} else {
				t.emitByte(']')
				t.state = sCDATASection
			}

		case sCDATASectionEnd:
			switch t.read() {
			case ']':
				t.pos++
				t.emitByte(']')
			case '>':
				t.pos++
				t.state = sData
			default:
				t.emitText([]byte("]]"))
				t.state = sCDATASection
			}

		case sCharRef:
			switch c := t.read(); {
			case isAlnumInt(c):
				t.state = sNamedCharRef
			case c == '#':
				t.pos++
				t.state = sNumericCharRef
			default:
				t.flushCharRef([]byte("&"))
				t.state = t.returnState
			}

		case sNamedCharRef:
			t.namedCharRef()

		case sAmbiguousAmpersand:
			if c := t.read(); isAlnumInt(c) {
				t.pos++
				t.flushCharRef([]byte{byte(c)})
			} else {
				t.state = t.returnState
			}

		case sNumericCharRef:
			t.charCode = 0
			if c := t.read(); c == 'x' || c == 'X' {
				t.pos++
				t.state = sHexCharRefStart
			} else {
				t.state = sDecimalCharRefStart
			}

		case sHexCharRefStart, sDecimalCharRefStart:
			c := t.read()
			if t.state == sHexCharRefStart && isHexInt(c) {
				t.state = sHexCharRef
			} else if t.state == sDecimalCharRefStart && isDigitInt(c) {
				t.state = sDecimalCharRef
			} else {
				if t.state == sHexCharRefStart {
					t.flushCharRef(t.src[t.pos-3 : t.pos])
				} else {
					t.flushCharRef([]byte("&#"))
				}
				t.state = t.returnState
			}

		case sHexCharRef, sDecimalCharRef:
			c := t.read()
			var d int
			switch {
			case isDigitInt(c):
				d = c - '0'
			case t.state == sHexCharRef && isHexInt(c):
				d = c | 0x20 - 'a' + 10
			case c == ';':
				t.pos++
				t.state = sNumericCharRefEnd
				continue
			default:
				t.state = sNumericCharRefEnd
				continue
			}
			t.pos++
			base := 10
			if t.state == sHexCharRef {
				base = 16
			}
			if t.charCode <= 0x10FFFF {
				t.charCode = t.charCode*base + d
			}

		case sNumericCharRefEnd:
			var buf [utf8.UTFMax]byte
			t.flushCharRef(buf[:utf8.EncodeRune(buf[:], numericRef(t.charCode))])
			t.state = t.returnState
		}
	}
}

// Bytes that end a run in the tag name, attribute name and unquoted
// attribute value states.
var (
	tagNameStop  = stopSet("\t\n\f />\x00")
	attrNameStop = stopSet("\t\n\f />=\x00")
	unquotedStop = stopSet("\t\n\f >&\x00")
)

// nameStopBits has bit c set for each byte c that ends a tag name, apart
// from NUL, which the fast paths leave to the state machine.
const nameStopBits = 1<<'\t' | 1<<'\n' | 1<<'\f' | 1<<' ' | 1<<'/' | 1<<'>'

func stopSet(s string) (set [256]bool) {
	for i := 0; i < len(s); i++ {
		set[s[i]] = true
	}
	return set
}

// scanRun appends the bytes from pos up to the next one in stop to v,
// lower-casing ASCII letters if asked.
func (t *tokenizer) scanRun(v *pagemem.Vec[byte], stop *[256]bool, fold bool) {
	src := t.src
	i := t.pos
	for i < len(src) && !stop[src[i]] {
		i++
	}
	if i == t.pos {
		return
	}
	n := v.Len()
	v.AppendSlice(src[t.pos:i])
	t.pos = i
	if fold {
		b := v.Slice()[n:]
		for k, c := range b {
			if c >= 'A' && c <= 'Z' {
				b[k] = c + 0x20
			}
		}
	}
}

// scanTagName runs the tag name state.
func (t *tokenizer) scanTagName() (tokenKind, bool) {
	if j := t.fastTagName(); j >= 0 {
		src := t.src
		t.pos = j + 1
		switch src[j] {
		case '>':
			t.state = sData
			return t.emit(t.pendingKind), true
		case '/':
			t.state = sSelfClosingStartTag
			return 0, false
		}
		return t.scanAttrs()
	}
	for {
		t.scanRun(&t.name, &tagNameStop, true)
		switch c := t.read(); c {
		case '\t', '\n', '\f', ' ':
			t.pos++
			t.state = sBeforeAttrName
			return 0, false
		case '/':
			t.pos++
			t.state = sSelfClosingStartTag
			return 0, false
		case '>':
			t.pos++
			t.state = sData
			return t.emit(t.pendingKind), true
		case 0:
			t.pos++
			t.name.AppendSlice(replacement)
		case eof:
			return t.emit(tkEOF), true
		}
	}
}

// fastTagName reads a whole tag name from pos and returns the index of the
// byte that ends it, or -1, with nothing done, for the state machine.
func (t *tokenizer) fastTagName() int {
	if t.slow {
		return -1
	}
	src := t.src
	i := t.pos
	if i+8 <= len(src) {
		w := binary.LittleEndian.Uint64(src[i:])
		if m := ltMask(w, 0x21) | eqMask(w, '/') | eqMask(w, '>'); m != 0 {
			n := firstByte(m)
			if c := byte(w >> (8 * n)); nameStopBits>>c&1 != 0 {
				t.setTagNameKey(i, i+n, w&(1<<(8*n)-1))
				return i + n
			}
		}
	}
	j := i
	for j < len(src) && !tagNameStop[src[j]] {
		j++
	}
	if j >= len(src) || src[j] == 0 {
		return -1
	}
	t.setTagName(i, j)
	return j
}

// setTagName makes src[i:j], a whole tag name, the token's name.
func (t *tokenizer) setTagName(i, j int) {
	src := t.src
	n := j - i
	if n > 8 {
		name := src[i:j]
		if hasUpper(name) {
			t.name.AppendSlice(name)
			name = t.name.Slice()
			lowerInPlace(name)
		}
		t.tagName = name
		t.tag = dom.LookupTag(name)
		return
	}
	t.setTagNameKey(i, j, dom.TagKey(src[i:j]))
}

// setTagNameKey is setTagName for a name of up to 8 bytes packed in k.
func (t *tokenizer) setTagNameKey(i, j int, k uint64) {
	src := t.src
	n := j - i
	lk := lowerKey(k)
	if lk == k {
		t.tagName = src[i:j]
	} else {
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], lk)
		t.name.AppendSlice(b[:n])
		t.tagName = t.name.Slice()
	}
	t.tag = dom.LookupTagKey(lk)
}

// lowerKey lower-cases the ASCII letters among eight packed bytes.
func lowerKey(k uint64) uint64 {
	h := k & (0x7f * ones)
	ge := h + (0x80-'A')*ones
	gt := h + (0x80-'Z'-1)*ones
	return k | (ge&^gt&^k&(0x80*ones))>>2
}

func hasUpper(b []byte) bool {
	for _, c := range b {
		if c-'A' < 26 {
			return true
		}
	}
	return false
}

func lowerInPlace(b []byte) {
	for k, c := range b {
		if c-'A' < 26 {
			b[k] = c + 0x20
		}
	}
}

var isSpace = stopSet("\t\n\f ")

// scanAttrs reads a tag's attributes from the before attribute name state
// while they take the common forms, and hands anything else back to the
// state machine in the state it has reached.
func (t *tokenizer) scanAttrs() (tokenKind, bool) {
	src := t.src
	i := t.pos
	for {
		for i < len(src) && isSpace[src[i]] {
			i++
		}
		if i >= len(src) {
			break
		}
		switch src[i] {
		case '>':
			t.pos = i + 1
			t.state = sData
			return t.emit(t.pendingKind), true
		case '/':
			if i+1 < len(src) && src[i+1] == '>' {
				t.pos = i + 2
				t.selfClosing = true
				t.state = sData
				return t.emit(t.pendingKind), true
			}
			t.pos = i
			t.state = sBeforeAttrName
			return 0, false
		case '=', 0:
			t.pos = i
			t.state = sBeforeAttrName
			return 0, false
		}
		t.startAttr()
		j := attrNameEnd(src, i)
		n := t.attrBuf.Len()
		t.attrBuf.AppendSlice(src[i:j])
		if hasUpper(src[i:j]) {
			lowerInPlace(t.attrBuf.Slice()[n:])
		}
		if j >= len(src) || src[j] == 0 {
			t.pos = j
			t.state = sAttrName
			return 0, false
		}
		t.endAttrName()
		i = j
		for j < len(src) && isSpace[src[j]] {
			j++
		}
		if j >= len(src) || src[j] != '=' {
			i = j
			continue
		}
		i = j + 1
		for i < len(src) && isSpace[src[i]] {
			i++
		}
		if i >= len(src) || src[i] != '"' && src[i] != '\'' {
			t.pos = i
			t.state = sBeforeAttrValue
			return 0, false
		}
		q := src[i]
		i++
		rest := src[i:]
		e := indexQuoteAmp(rest, q)
		if e < 0 {
			e = len(rest)
		}
		if t.hasNUL {
			if z := bytes.IndexByte(rest[:e], 0); z >= 0 {
				e = z
			}
		}
		t.attrBuf.AppendSlice(rest[:e])
		i += e
		if i >= len(src) || src[i] != q {
			t.pos = i
			t.state = sAttrValueDouble
			if q == '\'' {
				t.state = sAttrValueSingle
			}
			return 0, false
		}
		i++
	}
	t.pos = i
	t.state = sBeforeAttrName
	return 0, false
}

// scanScriptEscaped skips ordinary text in the escaped script states.
func (t *tokenizer) scanScriptEscaped(dash byte) {
	rest := t.src[t.pos:]
	j := kern.IndexAny2(rest, '<', dash)
	if j < 0 {
		j = len(rest)
	}
	if t.hasNUL {
		if k := bytes.IndexByte(rest[:j], 0); k >= 0 {
			j = k
		}
	}
	t.emitSrc(t.pos, t.pos+j)
	t.pos += j
}

func (t *tokenizer) appendNoNUL(v *pagemem.Vec[byte], b []byte) {
	if !t.hasNUL {
		v.AppendSlice(b)
		return
	}
	for {
		k := bytes.IndexByte(b, 0)
		if k < 0 {
			v.AppendSlice(b)
			return
		}
		v.AppendSlice(b[:k])
		v.AppendSlice(replacement)
		b = b[k+1:]
	}
}

// textState is the content state a less-than or end tag state returns to.
func (t *tokenizer) textState() state {
	switch t.state {
	case sRCDATALessThan, sRCDATAEndTagOpen, sRCDATAEndTagName:
		return sRCDATA
	case sRAWTEXTLessThan, sRAWTEXTEndTagOpen, sRAWTEXTEndTagName:
		return sRAWTEXT
	case sScriptEscapedEndTagOpen, sScriptEscapedEndTagName:
		return sScriptEscaped
	}
	return sScriptData
}

func asciiEqualFold(b []byte, lowerS string) bool {
	if len(b) != len(lowerS) {
		return false
	}
	for i := range b {
		if byte(lower(int(b[i]))) != lowerS[i] {
			return false
		}
	}
	return true
}
