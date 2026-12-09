// Package css implements CSS syntax (tokenizing and parsing, CSS Syntax
// Level 3), selectors (Selectors Level 4) and media queries, with every
// structure stored as pointer-free records in page memory.
package css

import (
	"math"
	"strconv"
	"unicode/utf8"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

type Kind uint8

const (
	EOF Kind = iota
	Ident
	Function
	AtKeyword
	Hash
	String
	BadString
	URL
	BadURL
	Delim
	Number
	Percentage
	Dimension
	Whitespace
	CDO
	CDC
	Colon
	Semicolon
	Comma
	LBracket
	RBracket
	LParen
	RParen
	LBrace
	RBrace
)

// Token flags.
const (
	FlagID      = 1 // a hash token that would be a valid identifier
	FlagInteger = 2 // a numeric token without a fraction or exponent
	FlagSign    = 4 // a numeric token written with a leading + or -
)

// Token is one CSS token. Its text (an identifier's name, a string's or URL's
// contents, a function or at-keyword's name, a hash's name, a dimension's
// unit) is Len bytes at Ref in the memory the token belongs to, escapes
// already resolved. A delim's code point is in Ref. A number's text is
// its digits as written; NumLen is the length of those of a number or a
// dimension, which end where a dimension's unit text starts unless the
// unit has escapes, which makes NumLen 0.
type Token struct {
	Num    float64
	Kind   Kind
	Flag   uint8
	NumLen uint16
	Ref    pagemem.Ref
	Len    uint32
}

// Tokenizer turns CSS source in page memory into tokens.
type Tokenizer struct {
	mem   *pagemem.Memory
	arena *pagemem.Arena // receives text that needed unescaping
	src   []byte
	base  pagemem.Ref
	pos   int
}

// Tokenize appends the tokens of the n bytes at src (in a's memory) to out,
// comments dropped, ending with an EOF token. Text with escapes is copied,
// resolved, into a.
func Tokenize(a *pagemem.Arena, src pagemem.Ref, n uint32, out *pagemem.Vec[Token]) {
	t := Tokenizer{mem: a.Memory(), arena: a, base: src}
	if n > 0 {
		t.src = t.mem.Slice(src, n)
	}
	for {
		tok := t.next()
		out.Push(tok)
		if tok.Kind == EOF {
			return
		}
	}
}

// Text is a token's text, viewing m.
func Text(m *pagemem.Memory, t *Token) []byte {
	if t.Len == 0 {
		return nil
	}
	return m.Slice(t.Ref, t.Len)
}

func isNewline(c byte) bool { return c == '\n' || c == '\r' || c == '\f' }
func isWS(c byte) bool      { return c == ' ' || c == '\t' || isNewline(c) }
func isDigit(c byte) bool   { return c >= '0' && c <= '9' }
func isHex(c byte) bool     { return isDigit(c) || c|0x20 >= 'a' && c|0x20 <= 'f' }

// isNameStart reports whether c starts an identifier; any non-ASCII byte
// does.
func isNameStart(c byte) bool {
	return c|0x20 >= 'a' && c|0x20 <= 'z' || c == '_' || c >= 0x80 || c == 0
}
func isName(c byte) bool { return isNameStart(c) || isDigit(c) || c == '-' }

func (t *Tokenizer) at(i int) byte {
	if i < len(t.src) {
		return t.src[i]
	}
	return 0xff // past the end; never a valid start of anything below
}

func (t *Tokenizer) eof(i int) bool { return i >= len(t.src) }

// validEscape reports whether the two bytes at i start an escape.
func (t *Tokenizer) validEscape(i int) bool {
	return !t.eof(i) && t.src[i] == '\\' && (t.eof(i+1) || !isNewline(t.src[i+1]))
}

func (t *Tokenizer) startsIdent(i int) bool {
	if t.eof(i) {
		return false
	}
	switch c := t.src[i]; {
	case c == '-':
		return !t.eof(i+1) && (isNameStart(t.src[i+1]) || t.src[i+1] == '-') || t.validEscape(i+1)
	case isNameStart(c):
		return true
	case c == '\\':
		return t.validEscape(i)
	}
	return false
}

func (t *Tokenizer) startsNumber(i int) bool {
	if t.eof(i) {
		return false
	}
	switch c := t.src[i]; {
	case c == '+' || c == '-':
		return isDigit(t.at(i+1)) && !t.eof(i+1) || t.at(i+1) == '.' && isDigit(t.at(i+2)) && !t.eof(i+2)
	case c == '.':
		return !t.eof(i+1) && isDigit(t.src[i+1])
	}
	return isDigit(t.src[i])
}

func (t *Tokenizer) tok(k Kind) Token { return Token{Kind: k} }

func (t *Tokenizer) next() Token {
	for {
		if t.eof(t.pos) {
			return t.tok(EOF)
		}
		if t.src[t.pos] == '/' && t.at(t.pos+1) == '*' && !t.eof(t.pos+1) {
			end := indexComment(t.src[t.pos+2:])
			if end < 0 {
				t.pos = len(t.src)
			} else {
				t.pos += 2 + end + 2
			}
			continue
		}
		break
	}
	start := t.pos
	c := t.src[t.pos]
	switch {
	case isWS(c):
		for !t.eof(t.pos) && isWS(t.src[t.pos]) {
			t.pos++
		}
		return t.tok(Whitespace)
	case c == '"' || c == '\'':
		return t.string(c)
	case c == '#':
		if !t.eof(t.pos+1) && isName(t.src[t.pos+1]) || t.validEscape(t.pos+1) {
			tok := Token{Kind: Hash}
			if t.startsIdent(t.pos + 1) {
				tok.Flag = FlagID
			}
			t.pos++
			tok.Ref, tok.Len = t.name()
			return tok
		}
	case c == '(':
		t.pos++
		return t.tok(LParen)
	case c == ')':
		t.pos++
		return t.tok(RParen)
	case c == '+' || c == '.':
		if t.startsNumber(t.pos) {
			return t.numeric()
		}
	case c == ',':
		t.pos++
		return t.tok(Comma)
	case c == '-':
		if t.startsNumber(t.pos) {
			return t.numeric()
		}
		if t.at(t.pos+1) == '-' && t.at(t.pos+2) == '>' && t.pos+2 < len(t.src) {
			t.pos += 3
			return t.tok(CDC)
		}
		if t.startsIdent(t.pos) {
			return t.identLike()
		}
	case c == ':':
		t.pos++
		return t.tok(Colon)
	case c == ';':
		t.pos++
		return t.tok(Semicolon)
	case c == '<':
		if t.pos+3 < len(t.src) && string(t.src[t.pos+1:t.pos+4]) == "!--" {
			t.pos += 4
			return t.tok(CDO)
		}
	case c == '@':
		if t.startsIdent(t.pos + 1) {
			t.pos++
			tok := Token{Kind: AtKeyword}
			tok.Ref, tok.Len = t.name()
			return tok
		}
	case c == '[':
		t.pos++
		return t.tok(LBracket)
	case c == '\\':
		if t.validEscape(t.pos) {
			return t.identLike()
		}
	case c == ']':
		t.pos++
		return t.tok(RBracket)
	case c == '{':
		t.pos++
		return t.tok(LBrace)
	case c == '}':
		t.pos++
		return t.tok(RBrace)
	case isDigit(c):
		return t.numeric()
	case isNameStart(c):
		return t.identLike()
	}
	r, size := t.rune(start)
	t.pos += size
	return Token{Kind: Delim, Ref: uint32(r)}
}

func indexComment(b []byte) int {
	for i := 0; i+1 < len(b); i++ {
		if b[i] == '*' && b[i+1] == '/' {
			return i
		}
	}
	return -1
}

// rune decodes the code point at i, with NUL and invalid UTF-8 as U+FFFD.
func (t *Tokenizer) rune(i int) (rune, int) {
	c := t.src[i]
	if c == 0 {
		return utf8.RuneError, 1
	}
	if c < utf8.RuneSelf {
		return rune(c), 1
	}
	return utf8.DecodeRune(t.src[i:])
}

// escape decodes the escape whose backslash is at i (already known valid, or
// at EOF) and returns its code point and length.
func (t *Tokenizer) escape(i int) (rune, int) {
	j := i + 1
	if t.eof(j) {
		return utf8.RuneError, 1
	}
	if !isHex(t.src[j]) {
		r, size := t.rune(j)
		return r, 1 + size
	}
	var v rune
	k := j
	for k < len(t.src) && k-j < 6 && isHex(t.src[k]) {
		h := t.src[k]
		switch {
		case isDigit(h):
			v = v*16 + rune(h-'0')
		default:
			v = v*16 + rune(h|0x20-'a'+10)
		}
		k++
	}
	if k < len(t.src) && isWS(t.src[k]) {
		if t.src[k] == '\r' && k+1 < len(t.src) && t.src[k+1] == '\n' {
			k++
		}
		k++
	}
	if v == 0 || v >= 0xd800 && v <= 0xdfff || v > 0x10ffff {
		v = utf8.RuneError
	}
	return v, k - i
}

// span returns the Ref and length of text [from, to) whose bytes need no
// rewriting.
func (t *Tokenizer) span(from, to int) (pagemem.Ref, uint32) {
	if to <= from {
		return 0, 0
	}
	return t.base + pagemem.Ref(from), uint32(to - from)
}

// name consumes an identifier sequence at pos.
func (t *Tokenizer) name() (pagemem.Ref, uint32) {
	start, clean := t.pos, true
	for !t.eof(t.pos) {
		c := t.src[t.pos]
		switch {
		case c == 0:
			clean = false
			t.pos++
		case isName(c):
			if c >= utf8.RuneSelf {
				r, size := utf8.DecodeRune(t.src[t.pos:])
				if r == utf8.RuneError && size == 1 {
					clean = false
				}
				t.pos += size
				continue
			}
			t.pos++
		case t.validEscape(t.pos):
			clean = false
			_, n := t.escape(t.pos)
			t.pos += n
		default:
			return t.finish(start, t.pos, clean)
		}
	}
	return t.finish(start, t.pos, clean)
}

// finish returns the text of [from, to), resolving escapes, NULs and invalid
// UTF-8 into a copy unless clean. Inside strings (quote != 0) an escaped
// newline is dropped.
func (t *Tokenizer) finish(from, to int, clean bool) (pagemem.Ref, uint32) {
	if clean {
		return t.span(from, to)
	}
	n := 0
	t.decode(from, to, func(r rune) { n += utf8.RuneLen(r) })
	if n == 0 {
		return 0, 0
	}
	ref := t.arena.AllocUninit(uint32(n), 1)
	out := t.mem.Slice(ref, uint32(n))
	k := 0
	t.decode(from, to, func(r rune) { k += utf8.EncodeRune(out[k:], r) })
	return ref, uint32(n)
}

func (t *Tokenizer) decode(from, to int, emit func(rune)) {
	for i := from; i < to; {
		c := t.src[i]
		if c == '\\' {
			if i+1 < to && isNewline(t.src[i+1]) {
				i += 2
				if t.src[i-1] == '\r' && i < to && t.src[i] == '\n' {
					i++
				}
				continue
			}
			r, n := t.escape(i)
			emit(r)
			i += n
			continue
		}
		r, n := t.rune(i)
		emit(r)
		i += n
	}
}

func (t *Tokenizer) string(quote byte) Token {
	t.pos++
	start, clean := t.pos, true
	for {
		if t.eof(t.pos) {
			ref, n := t.finish(start, t.pos, clean)
			return Token{Kind: String, Ref: ref, Len: n}
		}
		c := t.src[t.pos]
		switch {
		case c == quote:
			ref, n := t.finish(start, t.pos, clean)
			t.pos++
			return Token{Kind: String, Ref: ref, Len: n}
		case isNewline(c):
			return Token{Kind: BadString}
		case c == '\\':
			clean = false
			if t.eof(t.pos + 1) {
				t.pos++
				continue
			}
			if isNewline(t.src[t.pos+1]) {
				t.pos += 2
				if t.src[t.pos-1] == '\r' && t.at(t.pos) == '\n' && !t.eof(t.pos) {
					t.pos++
				}
				continue
			}
			_, n := t.escape(t.pos)
			t.pos += n
		case c == 0 || c >= utf8.RuneSelf:
			r, size := t.rune(t.pos)
			if r == utf8.RuneError {
				clean = false
			}
			t.pos += size
		default:
			t.pos++
		}
	}
}

func (t *Tokenizer) numeric() Token {
	start := t.pos
	tok := Token{Kind: Number, Flag: FlagInteger}
	if c := t.src[t.pos]; c == '+' || c == '-' {
		tok.Flag |= FlagSign
		t.pos++
	}
	for !t.eof(t.pos) && isDigit(t.src[t.pos]) {
		t.pos++
	}
	if t.at(t.pos) == '.' && isDigit(t.at(t.pos+1)) && t.pos+1 < len(t.src) {
		tok.Flag &^= FlagInteger
		t.pos += 2
		for !t.eof(t.pos) && isDigit(t.src[t.pos]) {
			t.pos++
		}
	}
	if c := t.at(t.pos); (c == 'e' || c == 'E') && !t.eof(t.pos) {
		k := t.pos + 1
		if s := t.at(k); s == '+' || s == '-' {
			k++
		}
		if !t.eof(k) && isDigit(t.src[k]) {
			tok.Flag &^= FlagInteger
			t.pos = k
			for !t.eof(t.pos) && isDigit(t.src[t.pos]) {
				t.pos++
			}
		}
	}
	tok.Num = parseNumber(t.src[start:t.pos])
	if n := t.pos - start; n <= math.MaxUint16 {
		tok.NumLen = uint16(n)
	}
	switch end := t.pos; {
	case t.startsIdent(t.pos):
		tok.Kind = Dimension
		tok.Ref, tok.Len = t.name()
		if tok.Ref != t.base+pagemem.Ref(end) {
			tok.NumLen = 0
		}
	case t.at(t.pos) == '%' && !t.eof(t.pos):
		t.pos++
		tok.Kind = Percentage
	default:
		tok.Ref, tok.Len = t.span(start, end)
	}
	return tok
}

// parseNumber converts a numeric token's text, clamping magnitudes too large
// for a float64 (so strconv never builds a range error on the heap).
func parseNumber(b []byte) float64 {
	exp, digits, i := 0, 0, 0
	for i < len(b) && b[i] != 'e' && b[i] != 'E' {
		if isDigit(b[i]) {
			digits++
		}
		i++
	}
	neg := len(b) > 0 && b[0] == '-'
	if i < len(b) {
		j, sign := i+1, 1
		if j < len(b) && (b[j] == '+' || b[j] == '-') {
			if b[j] == '-' {
				sign = -1
			}
			j++
		}
		for ; j < len(b); j++ {
			exp = min(exp*10+int(b[j]-'0'), 100000)
		}
		exp *= sign
	}
	if exp+digits > 300 {
		if neg {
			return -1e300
		}
		return 1e300
	}
	if exp < -300 {
		return 0
	}
	f, err := strconv.ParseFloat(unsafe.String(&b[0], len(b)), 64)
	if err != nil {
		return 0
	}
	return f
}

func (t *Tokenizer) identLike() Token {
	ref, n := t.name()
	if t.at(t.pos) != '(' || t.eof(t.pos) {
		return Token{Kind: Ident, Ref: ref, Len: n}
	}
	t.pos++
	if n == 3 && equalFold(t.mem.Slice(ref, 3), "url") {
		k := t.pos
		for k < len(t.src) && isWS(t.src[k]) {
			k++
		}
		if c := t.at(k); k < len(t.src) && (c == '"' || c == '\'') {
			return Token{Kind: Function, Ref: ref, Len: n}
		}
		t.pos = k
		return t.url()
	}
	return Token{Kind: Function, Ref: ref, Len: n}
}

func (t *Tokenizer) url() Token {
	start, clean := t.pos, true
	for {
		if t.eof(t.pos) {
			ref, n := t.finish(start, t.pos, clean)
			return Token{Kind: URL, Ref: ref, Len: n}
		}
		c := t.src[t.pos]
		switch {
		case c == ')':
			ref, n := t.finish(start, t.pos, clean)
			t.pos++
			return Token{Kind: URL, Ref: ref, Len: n}
		case isWS(c):
			end := t.pos
			for !t.eof(t.pos) && isWS(t.src[t.pos]) {
				t.pos++
			}
			if t.eof(t.pos) || t.src[t.pos] == ')' {
				ref, n := t.finish(start, end, clean)
				if !t.eof(t.pos) {
					t.pos++
				}
				return Token{Kind: URL, Ref: ref, Len: n}
			}
			t.badURL()
			return Token{Kind: BadURL}
		case c == '"' || c == '\'' || c == '(' || c < 0x20 && c != '\t' && c != 0 || c == 0x7f:
			t.badURL()
			return Token{Kind: BadURL}
		case c == '\\':
			if !t.validEscape(t.pos) {
				t.badURL()
				return Token{Kind: BadURL}
			}
			clean = false
			_, n := t.escape(t.pos)
			t.pos += n
		case c == 0 || c >= utf8.RuneSelf:
			r, size := t.rune(t.pos)
			if r == utf8.RuneError {
				clean = false
			}
			t.pos += size
		default:
			t.pos++
		}
	}
}

// badURL consumes the remnants of a bad URL.
func (t *Tokenizer) badURL() {
	for !t.eof(t.pos) {
		if t.src[t.pos] == ')' {
			t.pos++
			return
		}
		if t.validEscape(t.pos) {
			_, n := t.escape(t.pos)
			t.pos += n
			continue
		}
		t.pos++
	}
}

// equalFold compares ASCII case-insensitively against lower-case s.
func equalFold(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		c := b[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != s[i] {
			return false
		}
	}
	return true
}

func unsafeTokens(m *pagemem.Memory, r pagemem.Ref, n uint32) []Token {
	return unsafe.Slice((*Token)(m.Ptr(r)), n)
}
