package html

import (
	"bytes"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// Preload is what a resource Scan finds is for.
type Preload uint8

const (
	PreloadBase Preload = iota // a base element's href, which later URLs resolve against
	PreloadScript
	PreloadStyle
	PreloadImage
	PreloadFont
	PreloadModule // a module script, which is fetched with CORS
)

// Scan calls f with each URL, as written, of the resources the tags of src
// fetch as it is parsed, in document order: scripts' and images' src and
// stylesheets' and preloads' href, as Chrome's preload scanner finds them
// so that they are on their way while scripts block the parser.
func Scan(src []byte, scratch *pagemem.Arena, f func(u string, kind Preload)) {
	t := newTokenizer(src, scratch)
	attr := func(name string) ([]byte, bool) {
		for i := range t.attrs.Len() {
			a := t.attrs.At(i)
			if string(t.attrName(a)) == name {
				return bytes.TrimSpace(t.attrValue(a)), true
			}
		}
		return nil, false
	}
	for {
		switch t.next() {
		case tkEOF:
			return
		case tkStartTag:
		default:
			continue
		}
		switch t.tag {
		case dom.TagBase:
			if h, ok := attr("href"); ok {
				f(string(h), PreloadBase)
			}
		case dom.TagScript:
			if s, ok := attr("src"); ok && len(s) > 0 {
				if typ, _ := attr("type"); scriptish(typ) {
					k := PreloadScript
					if bytes.EqualFold(typ, []byte("module")) {
						k = PreloadModule
					}
					f(string(s), k)
				}
			}
			t.switchTo(sScriptData)
		case dom.TagImg:
			if s, ok := attr("src"); ok && len(s) > 0 {
				f(string(s), PreloadImage)
			}
		case dom.TagLink:
			h, ok := attr("href")
			if !ok || len(h) == 0 {
				continue
			}
			rel, _ := attr("rel")
			as, _ := attr("as")
			for r := range bytes.FieldsSeq(bytes.ToLower(rel)) {
				switch string(r) {
				case "stylesheet":
					f(string(h), PreloadStyle)
				case "modulepreload":
					f(string(h), PreloadModule)
				case "preload":
					switch string(bytes.ToLower(as)) {
					case "script":
						f(string(h), PreloadScript)
					case "style":
						f(string(h), PreloadStyle)
					case "image":
						f(string(h), PreloadImage)
					case "font":
						f(string(h), PreloadFont)
					}
				}
			}
		case dom.TagStyle, dom.TagXmp, dom.TagIframe, dom.TagNoembed, dom.TagNoframes, dom.TagNoscript:
			t.switchTo(sRAWTEXT)
		case dom.TagTitle, dom.TagTextarea:
			t.switchTo(sRCDATA)
		case dom.TagPlaintext:
			return
		}
	}
}

func scriptish(typ []byte) bool {
	switch string(bytes.ToLower(typ)) {
	case "", "text/javascript", "application/javascript", "text/ecmascript", "application/ecmascript", "module":
		return true
	}
	return false
}
