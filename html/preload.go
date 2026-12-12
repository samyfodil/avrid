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
	PreloadModule   // a module script, which is fetched with CORS
	PreloadReferrer // a <meta name=referrer>'s content, the referrer policy of later URLs
)

// PreloadCORS and PreloadCredentials mark a resource the crossorigin
// attribute of its element has fetched with CORS: anonymous, or
// use-credentials.
const (
	PreloadCORS        Preload = 1 << 6
	PreloadCredentials Preload = 1 << 7
)

// Base is k without PreloadCORS and PreloadCredentials.
func (k Preload) Base() Preload { return k &^ (PreloadCORS | PreloadCredentials) }

// Scan calls f with each URL, as written, of the resources the tags of src
// fetch as it is parsed, in document order: scripts' and images' src and
// stylesheets' and preloads' href, as Chrome's preload scanner finds them
// so that they are on their way while scripts block the parser; and with
// the referrerpolicy attribute of its tag, "" if none.
func Scan(src []byte, scratch *pagemem.Arena, f func(u string, kind Preload, policy string)) {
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
	// cors is what the tag's crossorigin attribute adds to the kind.
	cors := func() Preload {
		v, ok := attr("crossorigin")
		switch {
		case !ok:
			return 0
		case bytes.EqualFold(v, []byte("use-credentials")):
			return PreloadCORS | PreloadCredentials
		}
		return PreloadCORS
	}
	policy := func() string {
		v, _ := attr("referrerpolicy")
		return string(v)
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
				f(string(h), PreloadBase, "")
			}
		case dom.TagScript:
			if s, ok := attr("src"); ok && len(s) > 0 {
				if typ, _ := attr("type"); scriptish(typ) {
					k := PreloadScript
					if bytes.EqualFold(typ, []byte("module")) {
						k = PreloadModule
					}
					f(string(s), k|cors(), policy())
				}
			}
			t.switchTo(sScriptData)
		case dom.TagImg:
			if s, ok := attr("src"); ok && len(s) > 0 {
				f(string(s), PreloadImage|cors(), policy())
			}
		case dom.TagLink:
			h, ok := attr("href")
			if !ok || len(h) == 0 {
				continue
			}
			rel, _ := attr("rel")
			as, _ := attr("as")
			c, pol := cors(), policy()
			for r := range bytes.FieldsSeq(bytes.ToLower(rel)) {
				switch string(r) {
				case "stylesheet":
					f(string(h), PreloadStyle|c, pol)
				case "modulepreload":
					f(string(h), PreloadModule|c, pol)
				case "preload":
					switch string(bytes.ToLower(as)) {
					case "script":
						f(string(h), PreloadScript|c, pol)
					case "style":
						f(string(h), PreloadStyle|c, pol)
					case "image":
						f(string(h), PreloadImage|c, pol)
					case "font":
						f(string(h), PreloadFont|c, pol)
					}
				}
			}
		case dom.TagMeta:
			name, _ := attr("name")
			if c, ok := attr("content"); ok && bytes.EqualFold(name, []byte("referrer")) {
				f(string(c), PreloadReferrer, "")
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
