package page

import (
	"strings"
	"time"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
)

// Timing is how a resource was fetched, as Resource Timing gives it: when
// each phase of its fetch began or ended, zero for those it did not go
// through or that its server does not share with the page, and its
// protocol, content coding, status and sizes, transferred, as sent and
// decoded, which also read empty when not shared. Opaque is set for a
// response from another origin fetched without CORS, which taints a
// canvas it is drawn on.
type Timing struct {
	Start, RedirectStart, RedirectEnd, FetchStart, DNSStart, DNSEnd, ConnectStart, SecureStart, ConnectEnd,
	RequestStart, InterimStart, ResponseStart, End time.Time
	Protocol, Encoding         string
	Status                     int
	Transfer, Encoded, Decoded int64
	Opaque                     bool
	// NoStore is set for a response with Cache-Control no-store, which a
	// later load of its URL does not take (see sheetGen).
	NoStore bool
}

// Initiator is what fetched a resource, as Resource Timing's
// initiatorType names it, and whether it blocks the page's rendering.
type Initiator struct {
	Type     string
	Blocking bool
	// cors is what the element's crossorigin attribute adds to the kind
	// of what it fetches, and policy what its referrerpolicy does.
	cors, policy Kind
	// gen is which load of its URL a style sheet link's is (see sheetGen).
	gen uint32
}

// Timed is a resource a page fetched: its URL, what fetched it, and how.
type Timed struct {
	URL string
	Initiator
	Timing
}

// TakeTimed is the resources the page fetched since it was last asked, in
// the order their fetches ended, for its scripts' resource timing.
func (p *Page) TakeTimed() []Timed {
	t := p.cache.timed
	p.cache.timed = nil
	return t
}

// time notes how u, which by fetched as kind, was fetched, if Options.Timing says,
// and is its Timing, if it says that.
func (c *resCache) time(opt *Options, u string, kind Kind, by Initiator) Timing {
	if opt.Timing == nil {
		return Timing{}
	}
	t, ok := opt.Timing(u, kind)
	if !ok {
		return Timing{}
	}
	if by.Type != "" && !t.Start.IsZero() {
		// The entry of what a preload fetched is the preload's, whichever
		// fetch got it.
		if s := opt.preloads; s != nil {
			k := kind
			if k&KindPolicy == 0 {
				k |= ReferrerPolicy(opt.ReferrerPolicy)
			}
			if e := s.at(u, k); e != nil {
				by = Initiator{Type: e.by}
			}
		}
		c.timed = append(c.timed, Timed{URL: strings.Clone(u), Initiator: by, Timing: t})
	}
	return t
}

// byElement is element n's fetch, as its name has it, blocking rendering
// if blocking.
func byElement(d *dom.Document, n dom.Ref, blocking bool) Initiator {
	by := Initiator{Type: elementType(d.Name(n)), Blocking: blocking}
	switch by.Type {
	case "img", "link":
		v, has := d.Attr(n, "crossorigin")
		by.cors = CrossOrigin(string(v), has)
		fallthrough
	case "iframe", "script":
		v, _ := d.Attr(n, "referrerpolicy")
		by.policy = ReferrerPolicy(string(v))
	}
	return by
}

// elementType is name, as a string made once for the elements that fetch
// most.
func elementType(name []byte) string {
	switch string(name) {
	case "img":
		return "img"
	case "link":
		return "link"
	case "iframe":
		return "iframe"
	case "image":
		return "image"
	case "input":
		return "input"
	case "video":
		return "video"
	case "canvas":
		return "canvas"
	}
	return string(name)
}

// byCSS is a fetch a style sheet asks for, an @import of one that blocks
// rendering blocking it too.
func byCSS(blocking bool) Initiator { return Initiator{Type: "css", Blocking: blocking} }

// renderBlocking reports whether style sheet element n blocks the page's
// rendering, as Chrome has it: one in the document's head, or that its
// blocking attribute says does.
func renderBlocking(d *dom.Document, n dom.Ref) bool {
	if b, ok := d.Attr(n, "blocking"); ok {
		for _, t := range strings.Fields(strings.ToLower(string(b))) {
			if t == "render" {
				return true
			}
		}
	}
	for a := d.Parent(n); a != 0; a = d.Parent(a) {
		if d.IsHTML(a, dom.TagHead) {
			return true
		}
		if d.IsHTML(a, dom.TagBody) {
			return false
		}
	}
	return false
}

// Painted reports whether the page, as last laid out, paints anything in
// its viewport, and whether that includes its content: text or an image,
// as first-contentful-paint has it.
func (p *Page) Painted() (painted, contentful bool) {
	if p.list == nil {
		return false, false
	}
	x0, x1 := int32(p.scrollX), int32(p.scrollX+p.opt.Width)
	y0, y1 := int32(p.scroll), int32(p.scroll+p.opt.Height)
	for _, c := range p.list.Cmds.Slice() {
		if c.Y >= y1 || c.Y+c.H <= y0 || c.X >= x1 || c.X+c.W <= x0 || c.W <= 0 || c.H <= 0 {
			continue
		}
		switch c.Kind {
		case layout.CmdGlyph, layout.CmdGlyphLCD, layout.CmdGlyphLCDMask, layout.CmdGlyphGray, layout.CmdGlyphGrayMask, layout.CmdGlyphColor, layout.CmdImage, layout.CmdImageXf:
			return true, true
		case layout.CmdRect, layout.CmdShape, layout.CmdShadow, layout.CmdMask, layout.CmdMaskFill, layout.CmdMaskTwo, layout.CmdMaskPipe:
			painted = true
		}
	}
	return painted, false
}
