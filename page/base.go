package page

import (
	"net/url"
	"strings"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// heldKey is an element and what of it resolves URLs against the base
// URL it had when it loaded them (see Page.rebase).
type heldKey struct {
	n    dom.Ref
	what heldWhat
}

type heldWhat uint8

const (
	// heldLoad is what the element loads: an image's or a video's poster,
	// an input's, object's, embed's or SVG image's source, a style sheet
	// link's sheet and the url()s of a style element's.
	heldLoad heldWhat = iota
	// heldStyle is the url()s of its style attribute.
	heldStyle
)

// rebase notes that the document's base URL may no longer be old, a base
// element or a new URL having changed it, and those of the documents of
// its about:blank frames what they were last noted as, base elements of
// theirs having changed them. As in Chrome, what the elements of a
// document had loaded stays as it was: they keep resolving it against
// the old base URL until they load it again, an image as its source
// changes, a style sheet as its link's href or rel change or it is put in
// the document again, a style attribute as it is set. New ones load
// against the new base URL. Of a document the parser is building, only
// the elements before the base element that gives the new base URL had
// loaded.
func (p *Page) rebase(old string, parsing bool) {
	if p.view {
		return
	}
	d := p.doc
	cur := p.BaseURL()
	p.baseAt, p.lastBase = d.BaseVersion(), cur
	for doc, fd := range p.frameDocs {
		if fd.base == "" {
			continue
		}
		now := baseIn(d, doc, fd.base).String()
		if fd.lastBase != "" && withoutHash(now) != withoutHash(fd.lastBase) {
			p.hold(doc, fd.lastBase, parsing)
		}
		fd.lastBase = now
		p.frameDocs[doc] = fd
	}
	if withoutHash(cur) != withoutHash(old) {
		p.hold(d.Root, old, parsing)
	}
}

// hold keeps old as the base URL what the elements of the document at
// root loaded resolve against, of those before its first base element if
// the parser is building it. Of the nodes a call just put in it (see
// inserted), only the style attributes, read as they were set, and the
// style sheets before the first base element among them, read as they
// were put in, had: an image loads after the call, as in Chrome.
func (p *Page) hold(root dom.Ref, old string, parsing bool) {
	d := p.doc
	stop := dom.Ref(0)
	if parsing {
		stop = firstBase(d, root)
	}
	fresh, based := false, false
	for n := d.FirstChild(root); n != 0 && n != stop; n = next(d, n) {
		if n == p.fresh[0] {
			fresh = true
		} else if n == p.fresh[1] {
			fresh = false
		}
		if d.Kind(n) != dom.KindElement {
			continue
		}
		if fresh && d.IsHTML(n, dom.TagBase) {
			if _, ok := d.Attr(n, "href"); ok {
				based = true
			}
		}
		if _, ok := p.pending[n]; !ok && loadsURL(d, n) && (!fresh || !based && (d.Tag(n) == dom.TagStyle || d.IsHTML(n, dom.TagLink))) {
			p.holdBase(heldKey{n, heldLoad}, old)
		}
		if s, ok := d.Attr(n, "style"); ok && hasURL(s) {
			p.holdBase(heldKey{n, heldStyle}, old)
		}
	}
}

// StyleSetAgain notes that a declaration in element n's style attribute
// was set to what it was: its url()s then resolve against the document's
// base URL as it is, as Chrome reads the value again.
func (n Node) StyleSetAgain() {
	if n.node() {
		n.p.reload(n.ref(), "style", false)
	}
}

// ImagePending notes that image element n has a source whose URL is not
// resolved yet, if on, as after a script set it, or that it is resolved:
// a change to the document's base URL in between changes what it loads,
// as in Chrome, which resolves it once the script is done.
func (n Node) ImagePending(on bool) {
	if !n.node() {
		return
	}
	p := n.p
	if !on {
		delete(p.pending, n.ref())
		return
	}
	if p.pending == nil {
		p.pending = map[dom.Ref]struct{}{}
	}
	p.pending[n.ref()] = struct{}{}
}

// inserted is syncBase for a call that put nodes first to last, siblings,
// in the document, which hold tells from those it had, having the meta
// elements among them set the document's referrer policy.
func (p *Page) inserted(first, last dom.Ref) {
	d := p.doc
	if !p.view && first != 0 {
		for n := first; n != 0; n = d.Next(n) {
			p.referrerMetasIn(n)
			if n == last {
				break
			}
		}
	}
	if p.view || first == 0 || p.doc.BaseVersion() == p.baseAt {
		return
	}
	after := dom.Ref(0)
	for n := last; n != 0; n = d.Parent(n) {
		if s := d.Next(n); s != 0 {
			after = s
			break
		}
	}
	p.fresh = [2]dom.Ref{first, after}
	p.rebase(p.lastBase, false)
	p.fresh = [2]dom.Ref{}
}

// baseFrom is the URL the href of document d's base element resolves
// against: Options.BaseURL as it was when a base element last changed,
// as Chrome keeps what a base element resolved to across
// history.pushState until one changes.
func (opt *Options) baseFrom(d *dom.Document) string {
	if opt.hrefFrom != "" && opt.hrefAt == d.BaseVersion() {
		return opt.hrefFrom
	}
	return opt.BaseURL
}

// syncBase is rebase for the changes made to base elements since the
// document's base URL was last noted.
func (p *Page) syncBase(parsing bool) {
	if p.view || p.doc.BaseVersion() == p.baseAt {
		return
	}
	p.rebase(p.lastBase, parsing)
}

// holdBase keeps base as what k resolves against, unless it keeps an
// older one.
func (p *Page) holdBase(k heldKey, base string) {
	if p.opt.bases == nil {
		p.opt.bases = map[heldKey]string{}
	}
	if _, ok := p.opt.bases[k]; !ok {
		p.opt.bases[k] = base
	}
}

// reload notes that attribute name of element r was set, its value
// changed if changed: what it names then loads against the document's
// base URL. An image loads again even when its source is set to what it
// was, a style sheet link only when its href or rel changed, as in
// Chrome, and a base element's href or target set again resolves its
// href against the document's URL as it is.
func (p *Page) reload(r dom.Ref, name string, changed bool) {
	d := p.doc
	if !changed && p.opt.hrefFrom != "" && d.IsHTML(r, dom.TagBase) && (name == "href" || name == "target") {
		// A base element set again resolves against the document's URL
		// as it is now.
		old := p.BaseURL()
		p.opt.hrefFrom = ""
		p.rebase(old, false)
		return
	}
	if len(p.opt.bases) == 0 {
		return
	}
	k := heldKey{r, heldLoad}
	switch {
	case name == "style":
		k.what = heldStyle
	case d.IsHTML(r, dom.TagLink):
		if !changed || name != "href" && name != "rel" {
			return
		}
	case d.IsHTML(r, dom.TagImg):
		if name != "src" && name != "srcset" && name != "sizes" {
			return
		}
	case d.IsHTML(r, dom.TagInput), d.IsHTML(r, dom.TagEmbed):
		if name != "src" {
			return
		}
	case d.IsHTML(r, dom.TagObject):
		if name != "data" {
			return
		}
	case d.IsHTML(r, dom.TagVideo):
		if name != "poster" {
			return
		}
	case svgImage(d, r):
		if name != "href" && name != "xlink:href" {
			return
		}
	default:
		return
	}
	if _, ok := p.opt.bases[k]; ok {
		delete(p.opt.bases, k)
		p.changed()
	}
}

// sheetText notes that the text of element r changed: a style element's
// sheet is then read against the document's base URL, as in Chrome.
func (p *Page) sheetText(r dom.Ref) {
	if r == 0 || p.doc.Tag(r) != dom.TagStyle || p.doc.Kind(r) != dom.KindElement {
		return
	}
	// Its text set, even to what it was, makes a new sheet, without the
	// CSSOM's changes, as Chrome makes it.
	p.forgetCSSOM(r)
	delete(p.opt.bases, heldKey{r, heldLoad})
}

// heldBase is base, or, cleaned in a, the base URL what of element n
// resolves against if the document's changed since it loaded (see
// Page.rebase).
func heldBase(a *pagemem.Arena, opt *Options, n dom.Ref, what heldWhat, base []byte) []byte {
	b, ok := opt.bases[heldKey{n, what}]
	if !ok {
		return base
	}
	return cleanURL(bytesIn(a, 3*len(b)), unsafe.Slice(unsafe.StringData(b), len(b)))
}

// heldURL is base, or the base URL what of element n resolves against
// if the document's changed since it loaded (see Page.rebase).
func (p *Page) heldURL(n dom.Ref, what heldWhat, base *url.URL) *url.URL {
	if b, ok := p.opt.bases[heldKey{n, what}]; ok {
		if u, err := url.Parse(b); err == nil {
			return u
		}
	}
	return base
}

// loadsURL reports whether element n loads what a URL of it names
// against the document's base URL, for rebase.
func loadsURL(d *dom.Document, n dom.Ref) bool {
	switch d.Tag(n) {
	case dom.TagStyle:
		return d.NS(n) == dom.NSHTML || d.NS(n) == dom.NSSVG
	case dom.TagImg, dom.TagInput, dom.TagVideo, dom.TagObject, dom.TagEmbed, dom.TagLink:
		return d.NS(n) == dom.NSHTML
	}
	return svgImage(d, n)
}

// svgImage reports whether n is an SVG image or feImage element.
func svgImage(d *dom.Document, n dom.Ref) bool {
	if d.Kind(n) != dom.KindElement || d.NS(n) != dom.NSSVG {
		return false
	}
	name := string(d.Name(n))
	return name == "image" || name == "feImage"
}

// firstBase is the first base element with an href under root, or 0.
func firstBase(d *dom.Document, root dom.Ref) dom.Ref {
	for n := d.FirstChild(root); n != 0; n = next(d, n) {
		if d.IsHTML(n, dom.TagBase) {
			if _, ok := d.Attr(n, "href"); ok {
				return n
			}
		}
	}
	return 0
}

// withoutHash is URL u without its fragment.
func withoutHash(u string) string {
	s, _, _ := strings.Cut(u, "#")
	return s
}

// hasURL reports whether CSS text s has a url( in any case.
func hasURL(s []byte) bool {
	for i := 0; i+4 <= len(s); i++ {
		if s[i+3] == '(' && s[i]|0x20 == 'u' && s[i+1]|0x20 == 'r' && s[i+2]|0x20 == 'l' {
			return true
		}
	}
	return false
}
