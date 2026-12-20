package page

import (
	"bytes"
	"errors"
	"image"
	"net/url"
	"slices"
	"strings"

	"github.com/samyfodil/avrid/charset"
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// documentBase is the URL relative references resolve against: the first
// <base href>, itself resolved against Options.BaseURL as it was when a
// base element last changed (see baseFrom), or Options.BaseURL.
func documentBase(d *dom.Document, opt *Options) *url.URL {
	if n := firstBase(d, d.Root); n != 0 {
		return baseFor(d, n, opt.baseFrom(d))
	}
	return baseFor(d, 0, opt.BaseURL)
}

// baseOf is the base URL of the document that holds node r: the page's,
// or that of a frame's document of the page's, whose fallback base URL is
// the page's when it was made.
func (p *Page) baseOf(r dom.Ref) *url.URL {
	if len(p.frameDocs) > 0 {
		if top := p.shadowTop(r); p.inFrame(top) {
			return baseIn(p.doc, top, p.frameBase(top))
		}
	}
	return documentBase(p.doc, &p.opt)
}

// baseIn is the base URL of the document at root whose URL, or fallback
// base URL, is fallback.
func baseIn(d *dom.Document, root dom.Ref, fallback string) *url.URL {
	return baseFor(d, firstBase(d, root), fallback)
}

// baseFor is the base URL base element n, if not 0, gives, its href
// resolved against from, or from. A data: or javascript: URL gives from,
// as in Chrome.
func baseFor(d *dom.Document, n dom.Ref, from string) *url.URL {
	base, err := url.Parse(from)
	if err != nil {
		base = &url.URL{}
	}
	if n == 0 {
		return base
	}
	href, _ := d.Attr(n, "href")
	if u, err := base.Parse(strings.TrimSpace(string(href))); err == nil && u.Scheme != "data" && u.Scheme != "javascript" {
		return u
	}
	return base
}

// sheetRef notes that the style sheet at ref asks for u, which has its
// URL as its referrer.
func (opt *Options) sheetRef(u, ref string) {
	if opt.sheetRefs == nil {
		opt.sheetRefs = map[string]string{}
	}
	opt.sheetRefs[u] = ref
}

// loadSheets compiles the document's style sheets, in tree order, into sh:
// <style> elements and, through Options.Resources, <link rel=stylesheet>
// and @import. Sheets whose media attribute doesn't match are skipped.
// It reads those of the elements in els not read yet, noting the rules
// each gave, whether it added nothing and whether a load of it was
// pending, and the rules the CSSOM appended to those of the elements to
// grow. A sheet the CSSOM changed, as cssomOf has it, gives the rules
// it has instead, and adopted adds those a document or shadow root adopts.
func loadSheets(d *dom.Document, els []sheetEl, sh *css.Sheet, a *pagemem.Arena, opt *Options, enc charset.Encoding, cssomOf func(dom.Ref) *cssom, adopted func(dom.Ref, *css.Sheet, *pagemem.Arena) bool) {
	// st is the closures' state: the document's base URL once read,
	// whether an @import of the sheet read was pending, and whether that
	// sheet blocks rendering, as its imports then do.
	var st struct {
		base              *url.URL
		pending, blocking bool
		el                dom.Ref
	}
	baseURL := func() *url.URL {
		if st.base == nil {
			st.base = documentBase(d, opt)
		}
		return st.base
	}
	// A url() of a fragment alone is a reference within the document, as
	// Chrome keeps it, whatever the sheet's URL. What one from a URL asks
	// for has that URL as its referrer; one in the document is read
	// against no base, or against one it held.
	sh.ResolveURL = func(base string, ref []byte) []byte {
		r := strings.TrimSpace(string(ref))
		b, err := url.Parse(base)
		if err != nil || strings.HasPrefix(r, "#") {
			return ref
		}
		u, err := b.Parse(r)
		if err != nil {
			return ref
		}
		s := u.String()
		for _, h := range opt.bases {
			if h == base {
				return []byte(s)
			}
		}
		opt.sheetRef(s, base)
		return []byte(s)
	}
	if opt.Resources != nil {
		sh.Import = func(from string, href []byte) (string, []byte, bool) {
			b := baseURL()
			if from != "" {
				if u, err := url.Parse(from); err == nil {
					b = u
				}
			}
			u, err := b.Parse(strings.TrimSpace(string(href)))
			if err != nil {
				return "", nil, false
			}
			s := u.String()
			if from != "" {
				opt.sheetRef(s, from)
			}
			by := byCSS(st.blocking)
			by.gen = opt.importGen(st.el, s, KindStyle.Mode())
			data, err := load(opt, a, s, KindStyle, by)
			if err != nil {
				st.pending = st.pending || errors.Is(err, ErrPending)
				return "", nil, false
			}
			return s, decodeSheet(a, enc, data), true
		}
	}
	for i := range els {
		st.el = els[i].n
		switch e := &els[i]; {
		case e.from == unread:
			e.from, st.pending, st.blocking = uint32(sh.Rules.Len()), false, !e.adopted && renderBlocking(d, e.n)
			var added, waited bool
			if e.adopted {
				added = adopted(e.n, sh, a)
			} else {
				added, waited = loadSheet(d, e.n, sh, a, opt, enc, baseURL, cssomOf(e.n))
			}
			e.to, e.more, e.moreTo, e.grow = uint32(sh.Rules.Len()), 0, 0, false
			e.empty, e.pending = !added, waited || st.pending
		case e.grow:
			st.blocking = renderBlocking(d, e.n)
			o := cssomOf(e.n)
			if e.more == e.moreTo {
				e.more = uint32(sh.Rules.Len())
			}
			loadSheet(d, e.n, sh, a, opt, enc, baseURL, &cssom{rules: o.rules[o.read:]})
			e.moreTo, e.grow, o.read = uint32(sh.Rules.Len()), false, len(o.rules)
		}
	}
}

// loadSheet adds the sheet of style sheet element n to sh, the rules of o
// in place of those of its text or file if the CSSOM changed them. It
// reports whether it added any source, and whether it added none for the
// file being pending.
func loadSheet(d *dom.Document, n dom.Ref, sh *css.Sheet, a *pagemem.Arena, opt *Options, enc charset.Encoding, baseURL func() *url.URL, o *cssom) (added, pending bool) {
	if o != nil && o.disabled {
		return false, false
	}
	sh.ScopeRoot = 0
	if p := d.Parent(n); d.Kind(p) == dom.KindElement {
		sh.ScopeRoot = p
	}
	sh.Tree = d.Tree(n)
	switch {
	case d.Tag(n) == dom.TagStyle && (d.NS(n) == dom.NSHTML || d.NS(n) == dom.NSSVG):
		// Its url()s resolve against the document's base URL as they are
		// used, but against the one it had if that changed since it was
		// read (see Page.rebase).
		base := opt.bases[heldKey{n, heldLoad}]
		if o != nil && o.rules != nil {
			if !cssType(d, n) || !mediaMatches(d, n, sh, a) {
				return false, false
			}
			sh.Add([]byte(strings.Join(o.rules, "\n")), base)
			o.read = len(o.rules)
			return true, false
		}
		return addStyle(d, n, sh, a, base), false
	case d.IsHTML(n, dom.TagLink):
		if opt.Resources == nil || !stylesheetLink(d, n) || !cssType(d, n) || !mediaMatches(d, n, sh, a) {
			return false, false
		}
		href, ok := d.Attr(n, "href")
		if !ok || len(strings.TrimSpace(string(href))) == 0 {
			return false, false
		}
		b := baseURL()
		if held, ok := opt.bases[heldKey{n, heldLoad}]; ok {
			if u, err := url.Parse(held); err == nil {
				b = u
			}
		}
		u, err := b.Parse(strings.TrimSpace(string(href)))
		if err != nil {
			return false, false
		}
		s := u.String()
		if o != nil && o.rules != nil {
			sh.Add([]byte(strings.Join(o.rules, "\n")), s)
			o.read = len(o.rules)
			return true, false
		}
		by := byElement(d, n, renderBlocking(d, n))
		by.gen = opt.sheetGen(n, s, (KindStyle | by.cors).Mode())
		data, err := load(opt, a, s, KindStyle, by)
		if err != nil {
			return false, errors.Is(err, ErrPending)
		}
		env := enc
		if l, ok := d.Attr(n, "charset"); ok {
			if e, ok := charset.Lookup(l); ok {
				env = e
			}
		}
		sh.Add(decodeSheet(a, env, data), s)
		return true, false
	}
	return false, false
}

// addSheets reads into the author sheet the sheets of only the style sheet
// elements added since it was read, and of those that changed or went
// having added nothing, as a link whose file was pending, and the rules
// the CSSOM appended to a sheet, the others being as they were, as Blink
// adds a new sheet's rules to those it has.
// With arrived, it reads again those a load of which was pending. It
// reports false, having perhaps added some, when others changed or went,
// when the sheet took twice the pages it took read at once, or when a
// sheet put before others is not css.Sheet.Unordered.
func (p *Page) addSheets(scratch *pagemem.Arena, arrived bool) bool {
	was, now := p.sheetsRead, p.sheetEls
	if p.sheetKey == 0 || p.readHead != p.sheetHead || p.sheetArena.Pages() > 2*p.readPages {
		return false
	}
	j, before := 0, false
	for i := range now {
		e := &now[i]
		for j < len(was) && was[j].empty && was[j].n != e.n && !slices.ContainsFunc(now[i:], func(x sheetEl) bool { return x.n == was[j].n }) {
			j++
		}
		switch {
		case j < len(was) && was[j].n == e.n && was[j].h == e.h && !(arrived && was[j].pending):
			*e = was[j]
			j++
		case j < len(was) && was[j].n == e.n && was[j].empty:
			j++
			e.from = unread
			before = before || j < len(was)
		case j < len(was) && was[j].n == e.n && was[j].base == e.base && !(arrived && was[j].pending) && p.appended(was[j]):
			h := e.h
			*e = was[j]
			e.h, e.grow = h, true
			j++
			before = before || j < len(was)
		default:
			e.from = unread
			before = before || j < len(was)
		}
	}
	for ; j < len(was); j++ {
		if !was[j].empty {
			return false
		}
	}
	// A sheet's appended rules join those appended before only if these
	// end the sheet and nothing is read before them.
	reads, end := 0, uint32(p.sheet.Rules.Len())
	for _, e := range now {
		if e.from == unread || e.grow {
			reads++
		}
		if e.grow && e.more != e.moreTo && (e.moreTo != end || reads > 1) {
			return false
		}
	}
	sh := &p.sheet
	shape := sh.Shape()
	// The rules appended to one sheet may name the layers its rules are
	// in, which it named before those of the sheets after it.
	var in []bool
	if reads == 1 {
		for _, e := range now {
			if e.grow {
				in = make([]bool, sh.Layers.Len())
				rules, ls := sh.Rules.Slice(), sh.Layers.Slice()
				for _, rs := range [][]css.Rule{rules[e.from:e.to], rules[e.more:e.moreTo]} {
					for i := range rs {
						for l := rs[i].Layer; l != 0 && !in[l]; l = ls[l].Parent {
							in[l] = true
						}
					}
				}
			}
		}
	}
	p.sheetArena.Release(p.sheetMark)
	p.matches.Added(sh, sh.Rules.Len(), sh.Layers.Len())
	loadSheets(p.doc, now, sh, scratch, &p.opt, p.enc, p.cssomOf, p.loadAdopted)
	if before {
		if in == nil && !sh.Unordered(shape) || in != nil && !sh.UnorderedIn(shape, func(l uint32) bool { return in[l] }) {
			return false
		}
		rules, order := sh.Rules.Slice(), uint32(0)
		for _, e := range now {
			for r := e.from; r < e.to; r++ {
				rules[r].Order = order
				order++
			}
			for r := e.more; r < e.moreTo; r++ {
				rules[r].Order = order
				order++
			}
		}
	}
	sh.Finish()
	return true
}

func cssType(d *dom.Document, n dom.Ref) bool {
	t, ok := d.Attr(n, "type")
	if !ok {
		return true
	}
	v := strings.TrimSpace(string(t))
	return v == "" || strings.EqualFold(v, "text/css")
}

func stylesheetLink(d *dom.Document, n dom.Ref) bool {
	rel, ok := d.Attr(n, "rel")
	if !ok {
		return false
	}
	sheet := false
	for _, w := range strings.Fields(string(rel)) {
		switch {
		case strings.EqualFold(w, "stylesheet"):
			sheet = true
		case strings.EqualFold(w, "alternate"):
			return false
		}
	}
	return sheet
}

func mediaMatches(d *dom.Document, n dom.Ref, sh *css.Sheet, a *pagemem.Arena) bool {
	return mediaAttrMatches(d, n, &sh.Media, a)
}

// mediaAttrMatches reports whether element n's media attribute, if it
// has one, matches md.
func mediaAttrMatches(d *dom.Document, n dom.Ref, md *css.Media, a *pagemem.Arena) bool {
	attrs := d.Attrs(n)
	for i := range attrs {
		at := &attrs[i]
		if at.NS == dom.NSNone && string(d.AttrName(at)) == "media" {
			return md.MatchMediaText(a, at.Value, at.ValueLen)
		}
	}
	return true
}

// sheetInputs is what sheetsKey reads besides the elements a document's
// SheetVersion numbers the changes to.
type sheetInputs struct {
	doc           *dom.Document
	version       uint64
	width, height int
	screen        image.Point
	base          string
	cssom         uint64
}

// sheetsKey is the function sheetsKey for the page's document, hashed
// again only once what it reads changed, its elements into p.sheetEls.
func (p *Page) sheetsKey() uint64 {
	// A view sees only its frame's document, not the page's elements
	// whose sheets it shares.
	if len(p.cssom) > 0 && !p.view {
		p.pruneCSSOM()
	}
	in := sheetInputs{p.doc, p.doc.SheetVersion(), p.opt.Width, p.opt.Height, p.opt.screen().Size, p.opt.BaseURL, p.cssomVersion}
	if in != p.sheetFrom || p.sheetHash == 0 {
		if p.sheetEls == nil {
			p.sheetEls = make([]sheetEl, 0, 16)
		}
		p.sheetFrom = in
		p.sheetHash, p.sheetHead, p.sheetEls = sheetsKey(p.doc, &p.opt, p.sheetEls[:0], p.cssomVersionOf)
		if len(p.adopted) > 0 {
			p.sheetEls, p.sheetHash = p.adoptedEls(p.sheetEls, p.sheetHash)
			p.sheetHash = max(p.sheetHash, 1)
		}
	}
	return p.sheetHash
}

// sheetEl is a style sheet element, the hash of what sheetsKey reads of
// it, that hash but for the CSSOM's changes, base, and the rules its sheet
// gave, Sheet.Rules[from:to], from being unread before it is read, and
// those the CSSOM appended since, Sheet.Rules[more:moreTo], which grow
// asks to read; empty is set when it added nothing to the sheet, as a link
// whose file is pending or a style element with no text, and pending when
// a load of it, its file or an @import, was pending. An adopted sheetEl is
// the sheets document or shadow root n adopts.
type sheetEl struct {
	n                             dom.Ref
	h, base                       uint64
	from, to                      uint32
	more, moreTo                  uint32
	empty, pending, grow, adopted bool
}

const unread = ^uint32(0)

// sheetsKey is a hash of what loadSheets reads the author sheet from:
// the viewport, each <style> and style sheet <link> element's place, the
// attributes its sheet is read from and its text, and the document's base
// URL. It is never 0. It
// returns also the hash of the viewport and base URL alone, and els with
// the elements appended. version numbers the changes the CSSOM made to an
// element's sheet.
func sheetsKey(d *dom.Document, opt *Options, els []sheetEl, version func(dom.Ref) uint64) (key, head uint64, _ []sheetEl) {
	const basis, prime = 14695981039346656037, 1099511628211
	h := uint64(basis)
	add := func(b []byte) {
		for _, c := range b {
			h = (h ^ uint64(c)) * prime
		}
		h = (h ^ 0xff) * prime
	}
	num := func(v uint64) {
		var b [8]byte
		for i := range b {
			b[i] = byte(v >> (8 * i))
		}
		add(b[:])
	}
	num(uint64(opt.Width)<<32 | uint64(opt.Height))
	if base := documentBase(d, opt); base != nil {
		add([]byte(base.String()))
	}
	head = h
	key = h
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.Kind(n) != dom.KindElement || !(d.Tag(n) == dom.TagStyle && (d.NS(n) == dom.NSHTML || d.NS(n) == dom.NSSVG) ||
			d.IsHTML(n, dom.TagLink) && stylesheetLink(d, n)) {
			continue
		}
		h = basis
		num(uint64(n))
		num(uint64(d.Parent(n)))
		num(uint64(d.Tree(n)))
		attrs := d.Attrs(n)
		for i := range attrs {
			if name := d.AttrName(&attrs[i]); sheetAttr(name) {
				num(uint64(attrs[i].NS))
				add(name)
				add(d.AttrValue(&attrs[i]))
			}
		}
		for c := d.FirstChild(n); c != 0; c = d.Next(c) {
			if d.Kind(c) == dom.KindText {
				add(d.Data(c))
			}
		}
		base := h
		num(version(n))
		els = append(els, sheetEl{n: n, h: h, base: base, from: unread})
		key = (key ^ h) * prime
	}
	return max(key, 1), head, els
}

// sheetAttr reports whether the sheet of a <style> or <link> element is
// read from its attribute name, others, as its class, changing nothing
// of it, as in Chrome.
func sheetAttr(name []byte) bool {
	switch string(name) {
	case "href", "rel", "type", "media", "charset":
		return true
	}
	return false
}

// addStyle adds the sheet of <style> element n, if it applies and has
// text, with base URL base, and reports whether it did.
func addStyle(d *dom.Document, n dom.Ref, sh *css.Sheet, a *pagemem.Arena, base string) bool {
	if !cssType(d, n) || !mediaMatches(d, n, sh, a) {
		return false
	}
	c := d.FirstChild(n)
	if c != 0 && d.Next(c) == 0 && d.Kind(c) == dom.KindText {
		r, l := d.DataRef(c)
		if l == 0 {
			return false
		}
		sh.AddRef(r, l, base)
		return true
	}
	// Its tokens read their text where it is: texts joined are copied
	// to the sheet's arena, not left in a stage's.
	var src []byte
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if d.Kind(c) == dom.KindText {
			src = append(src, d.Data(c)...)
		}
	}
	if len(src) == 0 {
		return false
	}
	sh.Add(src, base)
	return true
}

// styleEnv is the environment pages are styled in.
func styleEnv(sh *css.Sheet, opt *Options) style.Env {
	return style.Env{Author: sh, Width: float32(opt.Width), Height: float32(opt.Height), Scripting: opt.Scripting}
}

// ErrNoSheet is what SheetLoaded answers for an element that is not a
// style sheet link with an href.
var ErrNoSheet = errors.New("page: not a style sheet link")

// SheetURL is the URL link element n loads its style sheet from: its
// href resolved against the base URL it loaded with, which a change to
// the document's since does not change (see Page.rebase); "" if it has
// none.
func (n Node) SheetURL() string {
	p, d, r := n.p, n.p.doc, n.ref()
	if n.Type() != ElementNode || !d.IsHTML(r, dom.TagLink) {
		return ""
	}
	href, ok := d.Attr(r, "href")
	if !ok || len(strings.TrimSpace(string(href))) == 0 {
		return ""
	}
	u, err := p.heldURL(r, heldLoad, p.baseOf(r)).Parse(strings.TrimSpace(string(href)))
	if err != nil {
		return ""
	}
	return u.String()
}

// SheetLoaded is nil once the style sheet of link element n has loaded,
// ErrPending while it is on its way, and the error loading it failed with
// otherwise. A sheet loads whatever its media.
func (n Node) SheetLoaded() error {
	p, d, r := n.p, n.p.doc, n.ref()
	if n.Type() != ElementNode || p.opt.Resources == nil || !d.IsHTML(r, dom.TagLink) || !stylesheetLink(d, r) || !cssType(d, r) {
		return ErrNoSheet
	}
	href, ok := d.Attr(r, "href")
	base := p.heldURL(r, heldLoad, p.baseOf(r))
	if !ok || base == nil || len(strings.TrimSpace(string(href))) == 0 {
		return ErrNoSheet
	}
	u, err := base.Parse(strings.TrimSpace(string(href)))
	if err != nil {
		return err
	}
	defer p.scratch.Reset()
	md := p.opt.media()
	by := byElement(d, r, renderBlocking(d, r) && mediaAttrMatches(d, r, &md, &p.scratch))
	by.gen = p.opt.sheetGen(r, u.String(), (KindStyle | by.cors).Mode())
	data, err := load(&p.opt, &p.scratch, u.String(), KindStyle, by)
	if err != nil {
		return err
	}
	return p.importsLoaded(r, u.String(), data, by.Blocking, 0)
}

// maxImportWalk bounds how deep importsLoaded follows @import.
const maxImportWalk = 16

// importsLoaded is SheetLoaded for the sheets style sheet element n's
// sheet, src at u, imports, whatever their media, as Blink's
// StyleRuleImport requests each: ErrPending while one is on its way, the
// error one failed with, which the link's error event reports, else nil.
func (p *Page) importsLoaded(n dom.Ref, u string, src []byte, blocking bool, depth int) error {
	if depth == maxImportWalk || !hasImport(src) {
		return nil
	}
	base, err := url.Parse(u)
	if err != nil {
		return nil
	}
	var hrefs []string
	css.Imports(&p.scratch, src, func(href []byte) { hrefs = append(hrefs, strings.TrimSpace(string(href))) })
	var pending error
	for _, h := range hrefs {
		v, err := base.Parse(h)
		if err != nil {
			continue
		}
		s := v.String()
		p.opt.sheetRef(s, u)
		by := byCSS(blocking)
		by.gen = p.opt.importGen(n, s, KindStyle.Mode())
		data, err := load(&p.opt, &p.scratch, s, KindStyle, by)
		if err == nil {
			err = p.importsLoaded(n, s, data, blocking, depth+1)
		}
		switch {
		case errors.Is(err, ErrPending):
			pending = err
		case err != nil:
			return err
		}
	}
	return pending
}

// hasImport reports whether src may have an @import rule.
func hasImport(src []byte) bool {
	for i := bytes.IndexByte(src, '@'); i >= 0 && i+7 <= len(src); {
		if bytes.EqualFold(src[i+1:i+7], []byte("import")) {
			return true
		}
		j := bytes.IndexByte(src[i+1:], '@')
		if j < 0 {
			break
		}
		i += 1 + j
	}
	return false
}

// LoadFired notes that the document's load event fired: from then on, a
// style sheet link of a URL the document loaded loads it again.
func (p *Page) LoadFired() { p.opt.loadDone = true }

// sheetLoad is the URL a style sheet link, or an @import of the sheet
// of the element sheetKey names, loads, and which load of it.
type sheetLoad struct {
	url string
	gen uint32
}

// sheetKey is style sheet element n's link, or, if imp is set, its sheet's
// @import of imp.
type sheetKey struct {
	n   dom.Ref
	imp string
}

// sheetGen is which load of url, of mode, style sheet link n's is: the
// one it had if it has not changed its URL, else the URL's latest, but
// for a link made after the document's load event fired when that one
// is fetched, which loads it again, as does any link once a load of a
// no-store response ended. Blink's ResourceFetcher reuses a resource of
// its document only until then, but for one still loading, and never one
// with Cache-Control no-store (DetermineRevalidationPolicy), and the HTTP
// cache answers from what it keeps if that is still fresh.
func (opt *Options) sheetGen(n dom.Ref, url string, mode Kind) uint32 {
	return opt.loadGen(sheetKey{n: n}, url, mode)
}

// importGen is sheetGen for an @import of url in style sheet element n's
// sheet.
func (opt *Options) importGen(n dom.Ref, url string, mode Kind) uint32 {
	return opt.loadGen(sheetKey{n, url}, url, mode)
}

func (opt *Options) loadGen(k sheetKey, url string, mode Kind) uint32 {
	if l, ok := opt.sheetLoads[k]; ok && l.url == url {
		return l.gen
	}
	g := opt.sheetGens[url]
	if done, noStore := opt.cache.fetchedOf(url, mode, g); done && (opt.loadDone || noStore) {
		g++
		if opt.sheetGens == nil {
			opt.sheetGens = map[string]uint32{}
		}
		opt.sheetGens[strings.Clone(url)] = g
	}
	if opt.sheetLoads == nil {
		opt.sheetLoads = map[sheetKey]sheetLoad{}
	}
	k.imp = strings.Clone(k.imp)
	opt.sheetLoads[k] = sheetLoad{strings.Clone(url), g}
	return g
}
