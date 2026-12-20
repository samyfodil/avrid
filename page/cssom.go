package page

import (
	"net/url"
	"strings"

	"github.com/samyfodil/avrid/charset"
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
)

// cssom is what the CSSOM made of the sheet of a style sheet element in
// the document: the rules scripts gave it, which style the page in place
// of those its text or file gives, nil if they did not change them, and
// whether it is disabled. It holds while the element's text is what it
// was when it was made, src, and the element stays in the document.
type cssom struct {
	src      uint64
	rules    []string
	disabled bool
	version  uint64
	// read is how many of the first rules the author sheet holds as they
	// are, -1 if none: those after, which the CSSOM appended since, may
	// be added to it without reading the others again.
	read int
}

// SheetSource is a number for the source of the sheet of style sheet
// element n, which changes as its text, or a link's href, changes, and as
// it leaves the document having had its sheet changed, which makes a new
// sheet of it as Chrome does.
func (n Node) SheetSource() uint64 {
	if !n.node() {
		return 0
	}
	p, r := n.p, n.ref()
	const basis, prime = 14695981039346656037, 1099511628211
	h := uint64(basis)
	add := func(b []byte) {
		for _, c := range b {
			h = (h ^ uint64(c)) * prime
		}
	}
	d := p.doc
	if d.IsHTML(r, dom.TagLink) {
		href, _ := d.Attr(r, "href")
		add(href)
	} else {
		for c := d.FirstChild(r); c != 0; c = d.Next(c) {
			if d.Kind(c) == dom.KindText {
				add(d.Data(c))
			}
			h = (h ^ 0xff) * prime
		}
	}
	h ^= uint64(p.sheetEpochs[r]) * 0x9e3779b97f4a7c15
	return h & (1<<52 - 1)
}

// SetSheetRules sets the rules of the sheet of style sheet element n, made
// from source src, to rules, its text's if nil, and whether it is
// disabled. It does nothing for an element out of the document, whose
// sheet styles nothing, or whose source is no longer src.
func (n Node) SetSheetRules(src uint64, rules []string, disabled bool) {
	if !n.node() || !n.p.connectedAnywhere(n.ref()) || n.SheetSource() != src {
		return
	}
	p := n.p
	if p.cssom == nil {
		p.cssom = map[dom.Ref]*cssom{}
	}
	p.cssomVersion++
	p.cssom[n.ref()] = &cssom{src: src, rules: rules, disabled: disabled, version: p.cssomVersion, read: -1}
	p.changed()
}

// EditSheetRules replaces del of the rules of the sheet of style sheet
// element n from the ith with rule, if not "", as a script inserting,
// deleting or changing them does, if they are the n rules set before.
// It reports false if they are not, for the caller to set them all.
func (n Node) EditSheetRules(src uint64, i, del int, rule string, count int) bool {
	if !n.node() {
		return false
	}
	p := n.p
	o := p.cssom[n.ref()]
	if o == nil || o.src != src || o.rules == nil || len(o.rules) != count || i < 0 || i+del > len(o.rules) {
		return false
	}
	var add []string
	if rule != "" {
		add = []string{rule}
	}
	if i < o.read {
		o.read = -1
	}
	o.rules = append(o.rules[:i], append(add, o.rules[i+del:]...)...)
	p.cssomVersion++
	o.version = p.cssomVersion
	p.changed()
	return true
}

// appended reports whether the CSSOM changed the sheet of element e only
// by appending rules to those the author sheet holds of it, which may then
// be added to them.
func (p *Page) appended(e sheetEl) bool {
	o := p.cssomOf(e.n)
	return !e.empty && o != nil && o.read >= 0 && o.read <= len(o.rules) && !o.disabled
}

// cssomVersionOf numbers the changes the CSSOM made to the sheet of
// element n, 0 if none, and the new sheets made of it.
func (p *Page) cssomVersionOf(n dom.Ref) uint64 {
	v := uint64(p.sheetEpochs[n]) << 40
	if o := p.cssom[n]; o != nil {
		v += o.version
	}
	return v
}

// pruneCSSOM forgets what the CSSOM made of the sheets of elements no
// longer in the document or that of a frame's window.
func (p *Page) pruneCSSOM() {
	for r := range p.cssom {
		if !p.connectedAnywhere(r) {
			p.forgetCSSOM(r)
		}
	}
}

// cssomLeaving forgets what the CSSOM made of the sheets of node r, which
// is leaving its tree, and the elements in it.
func (p *Page) cssomLeaving(r dom.Ref) {
	d := p.doc
	for e := range p.cssom {
		for n := e; n != 0; {
			if n == r {
				p.forgetCSSOM(e)
				break
			}
			if up := d.Parent(n); up != 0 {
				n = up
			} else {
				n = d.ShadowHost(n)
			}
		}
	}
}

// forgetCSSOM forgets what the CSSOM made of the sheet of element r,
// noting, for SheetSource, that the element went.
func (p *Page) forgetCSSOM(r dom.Ref) {
	delete(p.cssom, r)
	if p.sheetEpochs == nil {
		p.sheetEpochs = map[dom.Ref]uint32{}
	}
	p.sheetEpochs[r]++
	p.cssomVersion++
}

// cssomOf is what the CSSOM made of the sheet of element n, nil if
// nothing or if it no longer holds.
func (p *Page) cssomOf(n dom.Ref) *cssom {
	o := p.cssom[n]
	if o == nil {
		return nil
	}
	if p.node(n).SheetSource() != o.src {
		delete(p.cssom, n)
		return nil
	}
	return o
}

// SheetText is the text of the sheet of style sheet element n: a style
// element's text, or the file of a style sheet link that loaded, and the
// URL it came from, "" for a style element, and whether that is of the
// document's origin. ok is false for a link with no file.
func (n Node) SheetText() (text, from string, sameOrigin, ok bool) {
	if !n.node() {
		return "", "", false, false
	}
	p, d, r := n.p, n.p.doc, n.ref()
	if !d.IsHTML(r, dom.TagLink) {
		var b strings.Builder
		for c := d.FirstChild(r); c != 0; c = d.Next(c) {
			if d.Kind(c) == dom.KindText {
				b.Write(d.Data(c))
			}
		}
		return b.String(), "", true, true
	}
	href, ok := d.Attr(r, "href")
	base := p.heldURL(r, heldLoad, p.baseOf(r))
	if !ok || base == nil || len(strings.TrimSpace(string(href))) == 0 {
		return "", "", false, false
	}
	u, err := base.Parse(strings.TrimSpace(string(href)))
	if err != nil {
		return "", "", false, false
	}
	enc := p.enc
	if l, ok := d.Attr(r, "charset"); ok {
		if e, ok := charset.Lookup(l); ok {
			enc = e
		}
	}
	gen := p.opt.sheetGens[u.String()]
	if l, has := p.opt.sheetLoads[sheetKey{n: r}]; has && l.url == u.String() {
		gen = l.gen
	}
	text, ok = p.sheetFile(u.String(), enc, gen)
	return text, u.String(), p.sameOrigin(u), ok
}

// SheetFile is the text of the style sheet at URL u, as @import loads it,
// the load of it the sheet of style sheet element from imports if from is
// not zero, and whether it is of the document's origin; ok is false if it
// did not load.
func (p *Page) SheetFile(u string, from Node) (text string, sameOrigin, ok bool) {
	pu, err := url.Parse(u)
	if err != nil {
		return "", false, false
	}
	gen := p.opt.sheetGens[u]
	if !from.IsZero() {
		gen = p.opt.importGen(from.ref(), u, KindStyle.Mode())
	}
	text, ok = p.sheetFile(u, p.enc, gen)
	return text, p.sameOrigin(pu), ok
}

func (p *Page) sheetFile(u string, enc charset.Encoding, gen uint32) (string, bool) {
	if p.opt.Resources == nil {
		return "", false
	}
	defer p.scratch.Reset()
	data, err := load(&p.opt, &p.scratch, u, KindStyle, Initiator{Type: "link", gen: gen})
	if err != nil {
		return "", false
	}
	return string(decodeSheet(&p.scratch, enc, data)), true
}

func (p *Page) sameOrigin(u *url.URL) bool {
	if u.Scheme == "data" {
		return true
	}
	d, err := url.Parse(p.opt.BaseURL)
	return err == nil && strings.EqualFold(d.Scheme, u.Scheme) && strings.EqualFold(d.Host, u.Host)
}

// ValidSelector reports whether sel is a selector list a style rule may
// have.
func (p *Page) ValidSelector(sel string) bool {
	return p.query(sel, func(*css.Query) {}) == nil
}
