package page

import (
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// constructedSheet is a style sheet a script constructed, as a document
// or shadow root adopting it has it: its media, its rules, the base URL
// they resolve against, whether it is disabled, a number for its changes,
// and how many adopt it.
type constructedSheet struct {
	media, rules, base string
	disabled           bool
	version            uint64
	adopters           int
}

// SetAdoptedSheets sets the sheets document or shadow root n adopts, by
// the numbers SetConstructedSheet gives them, in the order they cascade
// after those of its tree's style sheet elements. It returns those of
// them the page has not been given.
func (n Node) SetAdoptedSheets(ids []uint32) (missing []uint32) {
	if !n.node() {
		return nil
	}
	p, r := n.p, n.ref()
	if r != p.doc.Root && p.doc.ShadowHost(r) == 0 && !p.inFrame(r) {
		return nil
	}
	for _, id := range p.adopted[r] {
		if s := p.constructed[id]; s != nil {
			if s.adopters--; s.adopters == 0 {
				delete(p.constructed, id)
			}
		}
	}
	if p.constructed == nil {
		p.constructed = map[uint32]*constructedSheet{}
		p.adopted = map[dom.Ref][]uint32{}
	}
	for _, id := range ids {
		s := p.constructed[id]
		if s == nil {
			s = &constructedSheet{}
			p.constructed[id] = s
			missing = append(missing, id)
		}
		s.adopters++
	}
	if len(ids) == 0 {
		delete(p.adopted, r)
	} else {
		p.adopted[r] = ids
	}
	p.cssomVersion++
	p.changed()
	return missing
}

// SetConstructedSheet sets the media, rules and disabled flag of the
// constructed sheet numbered id, if a document or shadow root adopts it,
// and base, the base URL of its document when it was constructed, which
// its rules resolve against as in Chrome.
func (p *Page) SetConstructedSheet(id uint32, media, rules, base string, disabled bool) {
	s := p.constructed[id]
	if s == nil {
		return
	}
	p.cssomVersion++
	s.media, s.rules, s.base, s.disabled, s.version = media, rules, base, disabled, p.cssomVersion
	p.changed()
}

// adoptedEls appends to els a sheetEl for each root, the document or a
// shadow root whose host is in it, that adopts sheets, those of shadow
// roots in their hosts' order and the document's last, hashing them into
// key.
func (p *Page) adoptedEls(els []sheetEl, key uint64) ([]sheetEl, uint64) {
	const basis, prime = 14695981039346656037, 1099511628211
	d := p.doc
	add := func(r dom.Ref) {
		ids := p.adopted[r]
		if len(ids) == 0 {
			return
		}
		h := uint64(basis)
		num := func(v uint64) { h = (h ^ v) * prime }
		num(uint64(r))
		for _, id := range ids {
			num(uint64(id))
			if s := p.constructed[id]; s != nil {
				num(s.version)
			}
		}
		els = append(els, sheetEl{n: r, h: h, base: h, from: unread, adopted: true})
		key = (key ^ h) * prime
	}
	if len(p.adopted) > 1 || p.adopted[d.Root] == nil {
		for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
			if d.Kind(n) == dom.KindElement && d.Shadow(n) != 0 {
				if root, _ := d.ShadowRoot(n); root != 0 {
					add(root)
				}
			}
		}
	}
	add(d.Root)
	return els, key
}

// loadAdopted adds to sh the sheets document or shadow root r adopts, of
// those whose media match and that are not disabled. It reports whether it
// added any.
func (p *Page) loadAdopted(r dom.Ref, sh *css.Sheet, a *pagemem.Arena) bool {
	d := p.doc
	sh.ScopeRoot, sh.Tree = 0, 0
	if host := d.ShadowHost(r); host != 0 {
		sh.Tree = d.Shadow(host)
	}
	added := false
	for _, id := range p.adopted[r] {
		s := p.constructed[id]
		if s == nil || s.disabled || s.rules == "" {
			continue
		}
		if m := strings.TrimSpace(s.media); m != "" {
			mark := a.Mark()
			ok := sh.Media.MatchMediaText(a, a.Bytes([]byte(m)), uint32(len(m)))
			a.Release(mark)
			if !ok {
				continue
			}
		}
		sh.Add([]byte(s.rules), s.base)
		added = true
	}
	return added
}
