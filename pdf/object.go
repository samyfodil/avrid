// Package pdf reads PDF files and draws their pages, as Chrome's viewer
// does with PDFium: the file's structure (ISO 32000-1 §7), its content
// streams (§8, §9) and fonts, drawn through package canvas.
//
// Files are hostile: every length and offset is checked, recursion and
// the memory a file may make the reader use are bounded, and no panic
// escapes Open or a page's Render.
package pdf

import (
	"bytes"
	"strconv"
)

// An Object is a PDF object (§7.3): nil for null, bool, int64, float64,
// String, Name, Array, Dict, Ref, or *Stream.
type Object any

// A Name is a name object, without its slash, its #xx escapes decoded.
type Name string

// A String is a string object's bytes.
type String []byte

// An Array is an array object.
type Array []Object

// A Dict is a dictionary object.
type Dict map[Name]Object

// A Ref is an indirect reference, "Num Gen R".
type Ref struct {
	Num int
	Gen int
}

// A Stream is a stream object: its dictionary and its bytes, still
// encoded.
type Stream struct {
	Dict Dict
	Raw  []byte
	ref  Ref // the object it is, for decryption
}

// num is o as a number, if it is one.
func num(o Object) (float64, bool) {
	switch v := o.(type) {
	case int64:
		return float64(v), true
	case float64:
		return v, true
	}
	return 0, false
}

// lexer reads the tokens of a PDF file or content stream (§7.2).
type lexer struct {
	b   []byte
	pos int
}

func isSpace(c byte) bool {
	switch c {
	case 0, '\t', '\n', '\f', '\r', ' ':
		return true
	}
	return false
}

func isDelim(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return false
}

func isRegular(c byte) bool { return !isSpace(c) && !isDelim(c) }

// skip passes white space and comments.
func (l *lexer) skip() {
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		switch {
		case isSpace(c):
			l.pos++
		case c == '%':
			for l.pos < len(l.b) && l.b[l.pos] != '\r' && l.b[l.pos] != '\n' {
				l.pos++
			}
		default:
			return
		}
	}
}

// A token is a lexical token: a delimiter, a keyword or number (word),
// a name, or a string.
type token struct {
	kind byte // 0 at the end, 'w' word, '/' name, '(' string, '<' hex string, or the delimiter: '[', ']', 'd' for <<, 'e' for >>, '{', '}'
	text []byte
}

func (l *lexer) next() token {
	l.skip()
	if l.pos >= len(l.b) {
		return token{}
	}
	c := l.b[l.pos]
	switch c {
	case '[', ']', '{', '}':
		l.pos++
		return token{kind: c}
	case '<':
		if l.pos+1 < len(l.b) && l.b[l.pos+1] == '<' {
			l.pos += 2
			return token{kind: 'd'}
		}
		l.pos++
		return token{kind: '<', text: l.hex()}
	case '>':
		l.pos++
		if l.pos < len(l.b) && l.b[l.pos] == '>' {
			l.pos++
			return token{kind: 'e'}
		}
		return l.next()
	case '(':
		l.pos++
		return token{kind: '(', text: l.literal()}
	case '/':
		l.pos++
		return token{kind: '/', text: l.name()}
	case ')':
		l.pos++
		return l.next()
	}
	s := l.pos
	for l.pos < len(l.b) && isRegular(l.b[l.pos]) {
		l.pos++
	}
	return token{kind: 'w', text: l.b[s:l.pos]}
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// hex reads a hexadecimal string's bytes, past its '>' (§7.3.4.3): an odd
// last digit is followed by 0.
func (l *lexer) hex() []byte {
	var out []byte
	var hi byte
	half := false
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		l.pos++
		if c == '>' {
			break
		}
		v, ok := unhex(c)
		if !ok {
			continue
		}
		if half {
			out = append(out, hi<<4|v)
		} else {
			hi = v
		}
		half = !half
	}
	if half {
		out = append(out, hi<<4)
	}
	return out
}

// literal reads a literal string's bytes, past its ')' (§7.3.4.2).
func (l *lexer) literal() []byte {
	var out []byte
	depth := 1
	for l.pos < len(l.b) {
		c := l.b[l.pos]
		l.pos++
		switch c {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return out
			}
		case '\r':
			// An end of line in a string is a line feed.
			if l.pos < len(l.b) && l.b[l.pos] == '\n' {
				l.pos++
			}
			c = '\n'
		case '\\':
			if l.pos >= len(l.b) {
				return out
			}
			c = l.b[l.pos]
			l.pos++
			switch c {
			case 'n':
				c = '\n'
			case 'r':
				c = '\r'
			case 't':
				c = '\t'
			case 'b':
				c = '\b'
			case 'f':
				c = '\f'
			case '\r':
				if l.pos < len(l.b) && l.b[l.pos] == '\n' {
					l.pos++
				}
				continue
			case '\n':
				continue
			default:
				if c >= '0' && c <= '7' {
					v := int(c - '0')
					for i := 0; i < 2 && l.pos < len(l.b) && l.b[l.pos] >= '0' && l.b[l.pos] <= '7'; i++ {
						v = v*8 + int(l.b[l.pos]-'0')
						l.pos++
					}
					c = byte(v)
				}
			}
		}
		out = append(out, c)
	}
	return out
}

// name reads a name's characters, its #xx escapes decoded (§7.3.5).
func (l *lexer) name() []byte {
	s := l.pos
	for l.pos < len(l.b) && isRegular(l.b[l.pos]) {
		l.pos++
	}
	raw := l.b[s:l.pos]
	if bytes.IndexByte(raw, '#') < 0 {
		return raw
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '#' && i+2 < len(raw) {
			hi, ok1 := unhex(raw[i+1])
			lo, ok2 := unhex(raw[i+2])
			if ok1 && ok2 {
				out = append(out, hi<<4|lo)
				i += 2
				continue
			}
		}
		out = append(out, raw[i])
	}
	return out
}

// number parses a numeric word: signs, digits and a decimal point (§7.3.3);
// more than one sign is read as PDFium's FX_atof reads them.
func number(w []byte) (Object, bool) {
	i, neg := 0, false
	for i < len(w) && (w[i] == '+' || w[i] == '-') {
		neg = neg != (w[i] == '-')
		i++
	}
	s, dot, digits := i, false, 0
	for ; i < len(w); i++ {
		switch c := w[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == '.' && !dot:
			dot = true
		default:
			return nil, false
		}
	}
	if digits == 0 {
		return nil, false
	}
	if !dot {
		if v, err := strconv.ParseInt(string(w[s:]), 10, 64); err == nil {
			if neg {
				v = -v
			}
			return v, true
		}
	}
	f, err := strconv.ParseFloat(string(w[s:]), 64)
	if err != nil {
		return nil, false
	}
	if neg {
		f = -f
	}
	return f, true
}

// maxDepth bounds how deep arrays and dictionaries nest.
const maxDepth = 64

// parser reads objects from a lexer; refs is set where "n g R" makes a
// reference (in a file, not in a content stream).
type parser struct {
	lexer
	refs bool
	peek []token
}

func (p *parser) tok() token {
	if n := len(p.peek); n > 0 {
		t := p.peek[n-1]
		p.peek = p.peek[:n-1]
		return t
	}
	return p.next()
}

func (p *parser) unread(t token) { p.peek = append(p.peek, t) }

// object reads the next object; a keyword it does not know comes back as
// a word in op.
func (p *parser) object(depth int) (o Object, op []byte, ok bool) {
	t := p.tok()
	switch t.kind {
	case 0:
		return nil, nil, false
	case '/':
		return Name(t.text), nil, true
	case '(', '<':
		return String(t.text), nil, true
	case '[':
		if depth >= maxDepth {
			return nil, nil, false
		}
		var a Array
		for {
			t := p.tok()
			if t.kind == ']' || t.kind == 0 {
				return a, nil, true
			}
			p.unread(t)
			o, w, ok := p.object(depth + 1)
			if !ok {
				return a, nil, true
			}
			if w != nil {
				// A keyword in an array ends it, as PDFium's parser stops.
				continue
			}
			a = append(a, o)
		}
	case 'd':
		if depth >= maxDepth {
			return nil, nil, false
		}
		d := Dict{}
		for {
			t := p.tok()
			if t.kind == 'e' || t.kind == 0 {
				return d, nil, true
			}
			if t.kind != '/' {
				continue
			}
			o, w, ok := p.object(depth + 1)
			if !ok {
				return d, nil, true
			}
			if w != nil {
				if string(w) == "endobj" || string(w) == "stream" {
					p.unread(token{kind: 'w', text: w})
					return d, nil, true
				}
				continue
			}
			if o != nil {
				d[Name(t.text)] = o
			}
		}
	case 'w':
		switch string(t.text) {
		case "true":
			return true, nil, true
		case "false":
			return false, nil, true
		case "null":
			return nil, nil, true
		}
		n, isNum := number(t.text)
		if !isNum {
			return nil, t.text, true
		}
		if p.refs {
			if v, ok := n.(int64); ok && v >= 0 {
				t2 := p.tok()
				if g, ok := number(t2.text); ok && t2.kind == 'w' {
					if gv, ok := g.(int64); ok && gv >= 0 {
						t3 := p.tok()
						if t3.kind == 'w' && string(t3.text) == "R" {
							return Ref{int(v), int(gv)}, nil, true
						}
						p.unread(t3)
					}
				}
				p.unread(t2)
			}
		}
		return n, nil, true
	}
	// A stray delimiter.
	return nil, nil, true
}
