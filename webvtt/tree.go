package webvtt

import (
	"strings"

	"github.com/samyfodil/avrid/html"
)

// Kind is what a Node of cue text is.
type Kind uint8

const (
	Text Kind = iota
	Element
	// Timestamp is a processing instruction whose target is "timestamp".
	Timestamp
)

// Node is a node of the tree getCueAsHTML makes of cue text.
type Node struct {
	Kind Kind
	// Data is a text's characters, an element's HTML local name or a
	// timestamp's.
	Data string
	// An element's attributes, each with whether it has it.
	Class, Title, Lang          string
	HasClass, HasTitle, HasLang bool
	Kids                        []*Node
	parent                      *Node
	vtt                         string
}

type tokenKind uint8

const (
	tString tokenKind = iota
	tStart
	tEnd
	tTimestamp
)

type token struct {
	kind                 tokenKind
	name, classes, annot string
	hasAnnot             bool
}

// Tree is the tree of cue text, as VTTTreeBuilder builds it and
// VTTElement::CreateEquivalentHTMLElement makes HTML of it.
func Tree(text string) []*Node {
	if text == "" {
		return []*Node{{Kind: Text}}
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, "\x00", "")
	root := &Node{}
	cur := root
	var langs []string
	t := tokenizer{src: text}
	for {
		tk, ok := t.next()
		if !ok {
			break
		}
		switch tk.kind {
		case tString:
			cur.Kids = append(cur.Kids, &Node{Kind: Text, Data: tk.name, parent: cur})
		case tStart:
			html := htmlName(tk.name)
			if html == "" || tk.name == "rt" && cur.vtt != "ruby" {
				break
			}
			n := &Node{Kind: Element, Data: html, vtt: tk.name, parent: cur}
			if tk.classes != "" {
				n.Class, n.HasClass = tk.classes, true
			}
			switch tk.name {
			case "v":
				n.Title, n.HasTitle = tk.annot, tk.hasAnnot
			case "lang":
				langs = append(langs, tk.annot)
				n.Lang, n.HasLang = tk.annot, tk.hasAnnot
			}
			cur.Kids = append(cur.Kids, n)
			cur = n
		case tEnd:
			if htmlName(tk.name) == "" || cur == root {
				break
			}
			if tk.name != cur.vtt {
				if cur.vtt != "rt" || tk.name != "ruby" {
					break
				}
				cur = cur.parent
			}
			if tk.name == "lang" {
				langs = langs[:len(langs)-1]
			}
			if cur.parent != nil {
				cur = cur.parent
			}
		case tTimestamp:
			s := scanner(tk.name)
			if ts, ok := s.timestamp(); ok {
				cur.Kids = append(cur.Kids, &Node{Kind: Timestamp, Data: serialize(ts), parent: cur})
			}
		}
	}
	return root.Kids
}

// htmlName is the HTML element a WebVTT element is made, or "" for a
// name that is none.
func htmlName(vtt string) string {
	switch vtt {
	case "c", "v", "lang":
		return "span"
	case "b", "i", "u", "ruby", "rt":
		return vtt
	}
	return ""
}

// tokenizer is VTTTokenizer.
type tokenizer struct {
	src string
	pos int
}

func isWhite(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

func (t *tokenizer) next() (token, bool) {
	if t.pos >= len(t.src) {
		return token{}, false
	}
	var result, buffer, classes strings.Builder
	addClass := func() {
		if classes.Len() > 0 {
			classes.WriteByte(' ')
		}
		classes.WriteString(buffer.String())
		buffer.Reset()
	}
	const (
		data = iota
		tag
		startTag
		class
		annotation
		endTag
		timestamp
	)
	state := data
	for ; ; t.pos++ {
		eof := t.pos >= len(t.src)
		var c byte
		if !eof {
			c = t.src[t.pos]
		}
		switch state {
		case data:
			switch {
			case eof:
				return token{kind: tString, name: result.String()}, true
			case c == '&':
				t.entity(&result, false)
				t.pos--
			case c == '<':
				if result.Len() > 0 {
					return token{kind: tString, name: result.String()}, true
				}
				state = tag
			default:
				result.WriteByte(c)
			}
		case tag:
			switch {
			case eof || c == '>':
				t.pos++
				return token{kind: tStart, name: result.String()}, true
			case isWhite(c):
				state = annotation
			case c == '.':
				state = class
			case c == '/':
				state = endTag
			case c >= '0' && c <= '9':
				result.WriteByte(c)
				state = timestamp
			default:
				result.WriteByte(c)
				state = startTag
			}
		case startTag:
			switch {
			case eof || c == '>':
				t.pos++
				return token{kind: tStart, name: result.String()}, true
			case isWhite(c):
				state = annotation
			case c == '.':
				state = class
			default:
				result.WriteByte(c)
			}
		case class:
			switch {
			case eof || c == '>':
				addClass()
				t.pos++
				return token{kind: tStart, name: result.String(), classes: classes.String()}, true
			case isWhite(c):
				addClass()
				state = annotation
			case c == '.':
				addClass()
			default:
				buffer.WriteByte(c)
			}
		case annotation:
			switch {
			case eof || c == '>':
				t.pos++
				return token{kind: tStart, name: result.String(), classes: classes.String(), annot: buffer.String(), hasAnnot: true}, true
			case c == '&':
				t.entity(&buffer, true)
				t.pos--
			default:
				buffer.WriteByte(c)
			}
		case endTag, timestamp:
			if eof || c == '>' {
				t.pos++
				k := tEnd
				if state == timestamp {
					k = tTimestamp
				}
				return token{kind: k, name: result.String()}, true
			}
			result.WriteByte(c)
		}
	}
}

// entity takes the character reference at t.pos, its '&', into b, or the
// '&' alone if there is none, leaving t.pos past what it took.
func (t *tokenizer) entity(b *strings.Builder, attr bool) {
	t.pos++
	v, n := html.CharRef([]byte(t.src[t.pos:]), attr)
	if n == 0 {
		b.WriteByte('&')
		return
	}
	b.WriteString(v)
	t.pos += n
}
