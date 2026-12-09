package html

import (
	"bytes"
	"unicode/utf8"

	"github.com/samyfodil/avrid/charset"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// DetectEncoding determines the character encoding of the document src as
// Chrome does and returns it with src past its byte order mark. label is
// the transport layer's encoding label, such as an HTTP Content-Type
// charset, or empty. A byte order mark comes first, then label, then a
// <meta> declaring the encoding near the start of src. Without one, src is
// UTF-8 if it is valid UTF-8 and windows-1252 otherwise, where Chrome would
// also guess other encodings from the text.
func DetectEncoding(src []byte, label string, scratch *pagemem.Arena) (charset.Encoding, []byte) {
	if e, n := charset.BOM(src); n > 0 {
		return e, src[n:]
	}
	if e, ok := charset.Lookup([]byte(label)); ok {
		return e, src
	}
	if e, ok := metaCharset(src, scratch); ok {
		return e, src
	}
	if utf8.Valid(src) {
		return charset.UTF8, src
	}
	return charset.Windows1252, src
}

// metaCharset is the encoding a <meta> element declares, found as Chrome's
// HTMLMetaCharsetParser finds it: by tokenizing src while in what could be
// the head, or for its first 1024 bytes.
func metaCharset(src []byte, scratch *pagemem.Arena) (charset.Encoding, bool) {
	m := scratch.Mark()
	defer scratch.Release(m)
	var t tokenizer
	t.init(src, scratch)
	inHead := true
	for {
		k := t.next()
		switch k {
		case tkEOF:
			return 0, false
		case tkStartTag, tkEndTag:
			if k == tkStartTag {
				switch t.tag {
				case dom.TagTitle, dom.TagTextarea:
					t.switchTo(sRCDATA)
				case dom.TagPlaintext:
					t.switchTo(sPLAINTEXT)
				case dom.TagScript:
					t.switchTo(sScriptData)
				case dom.TagStyle, dom.TagIframe, dom.TagXmp, dom.TagNoembed, dom.TagNoframes:
					t.switchTo(sRAWTEXT)
				case dom.TagMeta:
					if e, ok := metaEncoding(&t); ok {
						return e, true
					}
				}
			}
			switch t.tag {
			case dom.TagScript, dom.TagNoscript, dom.TagStyle, dom.TagLink, dom.TagMeta, dom.TagObject, dom.TagTitle, dom.TagBase:
			case dom.TagHTML, dom.TagHead:
				if k == tkEndTag {
					inHead = false
				}
			default:
				inHead = false
			}
		}
		if !inHead && t.pos >= 1024 {
			return 0, false
		}
	}
}

// metaEncoding is the encoding the attributes of the <meta> start tag t
// holds declare, in a charset attribute or in the content attribute of an
// http-equiv=content-type pragma.
func metaEncoding(t *tokenizer) (charset.Encoding, bool) {
	const (
		fromCharset = 1 + iota
		fromPragma
	)
	mode, gotPragma := 0, false
	var label []byte
	for i := range t.attrs.Len() {
		a := t.attrs.At(i)
		name, val := t.attrName(a), t.attrValue(a)
		switch {
		case string(name) == "http-equiv":
			gotPragma = gotPragma || bytes.EqualFold(val, []byte("content-type"))
		case len(label) > 0:
		case string(name) == "charset":
			label, mode = val, fromCharset
		case string(name) == "content":
			label = contentCharset(val)
			if len(label) > 0 {
				mode = fromPragma
			}
		}
	}
	if mode != fromCharset && !(mode == fromPragma && gotPragma) {
		return 0, false
	}
	e, ok := charset.Lookup(label)
	switch e {
	case charset.UTF16BE, charset.UTF16LE:
		e = charset.UTF8
	case charset.XUserDefined:
		e = charset.Windows1252
	}
	return e, ok
}

// contentCharset extracts the encoding label from the value of a meta
// content attribute, such as "text/html; charset=utf-8".
func contentCharset(v []byte) []byte {
	for i := 0; ; {
		j := indexFold(v[i:], "charset")
		if j < 0 {
			return nil
		}
		i += j + len("charset")
		for i < len(v) && v[i] <= ' ' {
			i++
		}
		if i == len(v) {
			return nil
		}
		if v[i] != '=' {
			continue
		}
		i++
		for i < len(v) && v[i] <= ' ' {
			i++
		}
		var q byte
		if i < len(v) && (v[i] == '"' || v[i] == '\'') {
			q = v[i]
			i++
		}
		if i == len(v) {
			return nil
		}
		end := i
		for end < len(v) && (q != 0 && v[end] != q || q == 0 && v[end] > ' ' && v[end] != '"' && v[end] != '\'' && v[end] != ';') {
			end++
		}
		if q != 0 && end == len(v) {
			return nil
		}
		return v[i:end]
	}
}

func indexFold(b []byte, s string) int {
	for i := 0; i+len(s) <= len(b); i++ {
		if bytes.EqualFold(b[i:i+len(s)], []byte(s)) {
			return i
		}
	}
	return -1
}
