package page

import (
	"math"
	"strings"
	"time"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Painted is text or an image of an element the page painted for the
// first time.
type Painted struct {
	// Node is the element: the block the text is in, or the image's.
	Node Node
	// Size is how much of the viewport it covers as largest contentful
	// paint measures it, px²: for an image shown larger than it is, scaled
	// down by as much.
	Size float64
	// Rect is what of it the viewport shows: x and y in the viewport,
	// width and height, px.
	Rect [4]float64
	// Image says it is an image, W×H, from URL, whose fetch ended at
	// Loaded.
	Image  bool
	W, H   int
	URL    string
	Loaded time.Time
	// Shadow says the element is in a shadow tree.
	Shadow bool
}

// lcpState is what the page's largest contentful paint has seen: the
// blocks whose text and the images of elements it recorded, which it does
// not consider again, the size of the largest it reported, whether input
// ended it, and the list and scroll position it last looked at.
type lcpState struct {
	text    map[dom.Ref]bool
	media   map[lcpMedia]bool
	timed   map[lcpMedia]bool
	largest float64
	off     bool
	list    uint64
	seen    uint64
	scroll  int
	painted []uint64
	blocks  map[dom.Ref][4]float64
}

type lcpMedia struct {
	n   dom.Ref
	img pagemem.Ref
}

// cullMargin is how far past the viewport Chrome paints the page, and
// inkMargin as far as the glyphs of a word may reach out of its box.
const (
	cullMargin = 4000
	inkMargin  = 256
)

// UserInput tells the page the user gave it input other than moving the
// mouse or lifting a key, which Chrome tells the focused document of
// before dispatching it: what the page paints after is not its largest
// contentful paint.
func (p *Page) UserInput() { p.lcp.off = true }

// Paints is the text and images the page painted as it was last rendered
// for the first time, as Chrome records them for paint timing: the text
// of each block and each image of an element once, text or an image
// beyond what Chrome paints around the viewport left for a render that
// paints it. It adds to timed those of elements with an elementtiming
// attribute, and is the largest of them, if larger than the last it gave
// and the user gave the page no input since it loaded, as Chrome reports
// largest contentful paint: its size what of it the viewport shows, an
// image as large as the top-level viewport's area main or of too few
// bytes for its size never.
func (p *Page) Paints(main float64, timed []Painted) (largest Painted, ok bool, _ []Painted) {
	s := &p.lcp
	l := p.list
	if l == nil || l.Boxes.Len() == 0 || s.seen == s.list && s.scroll == p.scroll {
		return Painted{}, false, timed
	}
	s.seen, s.scroll = s.list, p.scroll
	if s.text == nil {
		s.text, s.media, s.timed, s.blocks = map[dom.Ref]bool{}, map[lcpMedia]bool{}, map[lcpMedia]bool{}, map[dom.Ref][4]float64{}
	}
	painted := p.paintedCmds()
	cmds := l.Cmds.Slice()
	h := p.placing()
	cw, ch := p.ClientSize()
	view := [4]float64{float64(p.scrollX), float64(p.scroll), float64(p.scrollX + cw), float64(p.scroll + ch)}
	cull := [4]float64{view[0] - cullMargin, view[1] - cullMargin, view[2] + cullMargin, view[3] + cullMargin}
	var best Painted
	// shown is r, on the canvas, as the viewport shows it.
	shown := func(r [4]float64) [4]float64 {
		if r = intersect(r, view); r[2] <= r[0] || r[3] <= r[1] {
			return [4]float64{}
		}
		return [4]float64{r[0] - view[0], r[1] - view[1], r[2] - r[0], r[3] - r[1]}
	}

	d := p.doc
	clear(s.blocks)
	word, block := -1, dom.Ref(0)
	var at dom.Ref
	var ink [4]float64
	inked := false
	flush := func() {
		if word < 0 || !inked {
			return
		}
		b := l.Box(&cmds[word])
		r := union([4]float64{float64(b[0]), float64(b[1]), float64(b[0] + b[2]), float64(b[1] + b[3])}, ink)
		if r = h.place(uint32(word), r); overlaps(r, cull) {
			if had, ok := s.blocks[block]; ok {
				r = union(had, r)
			}
			s.blocks[block] = r
		}
	}
	for i := range cmds {
		c := &cmds[i]
		switch c.Kind {
		case layout.CmdBox:
			flush()
			word, inked = -1, false
			if c.Color&layout.BoxGenerated == 0 && d.Kind(c.Mask) != dom.KindText {
				continue
			}
			// A word on the canvas far past what Chrome paints is not
			// painted.
			if r := [4]float64{float64(c.X - inkMargin), float64(c.Y - inkMargin), float64(c.X + c.W + inkMargin), float64(c.Y + c.H + inkMargin)}; !overlaps(r, cull) && h.in(uint32(i)) < 0 {
				continue
			}
			if c.Mask != at {
				at, block = c.Mask, p.textBlock(c.Mask)
			}
			if block != 0 && !s.text[block] {
				word = i
			}
		case layout.CmdGlyph, layout.CmdGlyphLCD, layout.CmdGlyphLCDMask, layout.CmdGlyphGray, layout.CmdGlyphGrayMask, layout.CmdGlyphColor:
			// A glyph emptied by its clips paints nothing, and its Clip is
			// still the stream's, not an index of Clips.
			if word < 0 || c.Color>>24 == 0 || painted[i>>6]&(1<<(i&63)) == 0 || !c.Draws() {
				continue
			}
			if h.transformed(uint32(i)) {
				// A transform drew the glyph on the canvas, where its
				// word's box is not: the box is its text's extent.
				if !inked {
					ink, inked = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}, true
				}
				continue
			}
			g := [4]float64{float64(c.X), float64(c.Y), float64(c.X + c.W), float64(c.Y + c.H)}
			if c.Kind != layout.CmdGlyph && c.Kind != layout.CmdGlyphColor && c.W > 2 {
				// An LCD mask is a pixel wider on each side than the glyph.
				g[0], g[2] = g[0]+1, g[2]-1
			}
			if c.Clip != 0 {
				k := l.Clips.At(int(c.Clip - 1))
				if !overlaps(g, [4]float64{float64(k.X0), float64(k.Y0), float64(k.X1), float64(k.Y1)}) {
					continue
				}
			}
			if inked {
				ink = union(ink, g)
			} else {
				ink, inked = g, true
			}
		}
	}
	flush()
	for n, r := range s.blocks {
		s.text[n] = true
		v := shown(p.clipped(h, n, r))
		if _, ok := d.Attr(n, "elementtiming"); ok {
			timed = append(timed, Painted{Node: p.node(n), Rect: v})
		}
		if size := (math.Ceil(v[0]+v[2]) - math.Floor(v[0])) * (math.Ceil(v[1]+v[3]) - math.Floor(v[1])); v[2] > 0 && size > best.Size {
			best = Painted{Node: p.node(n), Size: size}
		}
	}

	for _, m := range l.Media.Slice() {
		key := lcpMedia{m.Node, m.Image}
		if painted[m.Cmd>>6]&(1<<(m.Cmd&63)) == 0 || s.media[key] && s.timed[key] {
			continue
		}
		if t := d.Tag(m.Node); t == dom.TagBody || t == dom.TagHTML {
			continue
		}
		b := &cmds[m.Box]
		x, y := float64(b.X), float64(b.Y)
		dest := [4]float64{x + float64(m.Rect[0]), y + float64(m.Rect[1]), x + float64(m.Rect[2]), y + float64(m.Rect[3])}
		r := intersect(dest, [4]float64{x + float64(m.Clip[0]), y + float64(m.Clip[1]), x + float64(m.Clip[2]), y + float64(m.Clip[3])})
		if r[2] <= r[0] || r[3] <= r[1] {
			continue
		}
		if r = h.place(m.Box, r); !overlaps(r, cull) {
			continue
		}
		src, ok := p.cache.sources[m.Image]
		if !ok {
			continue
		}
		img := (*layout.Image)(p.mem.Ptr(m.Image))
		u := src.url
		if strings.HasPrefix(u, "data:") && len(u) > 100 {
			u = u[:100]
		}
		v := shown(p.clipBox(h, int(m.Box), r))
		at := Painted{Node: p.node(m.Node), Rect: v, Image: true, W: int(img.W), H: int(img.H), URL: u, Loaded: time.Unix(0, src.end)}
		// Element timing records an image once it paints it, largest
		// contentful paint once the viewport shows some of it.
		if _, ok := d.Attr(m.Node, "elementtiming"); ok && !s.timed[key] {
			timed = append(timed, at)
		}
		s.timed[key] = true
		size := math.Trunc(v[2] * v[3])
		if s.media[key] || size <= 0 {
			continue
		}
		s.media[key] = true
		if size >= main {
			continue
		}
		natural := float64(img.W) * float64(img.H)
		if shown := math.Trunc((dest[2] - dest[0]) * (dest[3] - dest[1])); shown > natural {
			size = math.Trunc(size * natural / shown)
		}
		if size <= 0 || float64(src.n)*8/size < 0.05 || size <= best.Size {
			continue
		}
		at.Size = size
		best = at
	}

	for i := range timed {
		timed[i].Shadow = d.ShadowHost(p.top(timed[i].Node.ref())) != 0
	}
	if s.off || best.Size <= s.largest {
		return Painted{}, false, timed
	}
	s.largest = best.Size
	best.Shadow = d.ShadowHost(p.top(best.Node.ref())) != 0
	return best, true, timed
}

// textBlock is the element whose text, as largest contentful paint
// gathers it, text node n is, or for a box generated for element n, its
// text is: the nearest whose box is not inline.
func (p *Page) textBlock(n dom.Ref) dom.Ref {
	d := p.doc
	if !d.IsElement(n) {
		n = d.Parent(n)
	}
	for n != 0 {
		if !d.IsElement(n) {
			n = d.ShadowHost(n)
			continue
		}
		if d.Aux(n) != 0 {
			if st := style.Of(d, n); st.Display != style.DisplayInline && st.Display != style.DisplayContents {
				return n
			}
		}
		n = d.Parent(n)
	}
	return 0
}

// clipped is r, on the canvas, as the boxes that clip element n's clip
// it, though not n's own.
func (p *Page) clipped(h *hitter, n dom.Ref, r [4]float64) [4]float64 {
	if boxes := p.boxesOf(n); len(boxes) > 0 {
		return p.clipBox(h, int(boxes[0]), r)
	}
	return r
}

// clipBox is r, on the canvas, as the boxes that clip the box of CmdBox
// record b clip it.
func (p *Page) clipBox(h *hitter, b int, r [4]float64) [4]float64 {
	cmds := p.list.Cmds.Slice()
	for clip := cmds[b].Clip; clip != 0 && int(clip) <= len(cmds); {
		c := &cmds[clip-1]
		r = intersect(r, h.place(clip-1, [4]float64{float64(c.X), float64(c.Y), float64(c.X + c.W), float64(c.Y + c.H)}))
		clip = c.Color
	}
	return r
}

// paintedCmds is a bit for each command of the list, set if painting it
// draws it.
func (p *Page) paintedCmds() []uint64 {
	l := p.list
	cmds := l.Cmds.Slice()
	bits := p.lcp.painted
	if n := (len(cmds) + 63) / 64; cap(bits) >= n {
		bits = bits[:n]
		clear(bits)
	} else {
		bits = make([]uint64, n)
	}
	var mark func(runs []layout.Run)
	mark = func(runs []layout.Run) {
		for _, r := range runs {
			for i := r.Lo; i < r.Hi; i++ {
				bits[i>>6] |= 1 << (i & 63)
				if c := &cmds[i]; c.Kind == layout.CmdXform && c.Mask != 0 {
					xf := (*layout.Xform)(p.mem.Ptr(c.Mask))
					if xf.MaskKind == 0 && xf.Pattern == 0 && xf.Lo < xf.Hi {
						mark(l.Sub.Slice()[xf.Lo:xf.Hi])
					}
				}
			}
		}
	}
	mark(l.Order.Slice())
	p.lcp.painted = bits
	return bits
}

// transformed reports whether stream record i is in the space of a
// transformed box.
func (h *hitter) transformed(i uint32) bool {
	for k := h.in(i); k >= 0; k = h.spaces[k].out {
		if !h.spaces[k].fixed {
			return true
		}
	}
	return false
}

func union(a, b [4]float64) [4]float64 {
	return [4]float64{min(a[0], b[0]), min(a[1], b[1]), max(a[2], b[2]), max(a[3], b[3])}
}

func intersect(a, b [4]float64) [4]float64 {
	return [4]float64{max(a[0], b[0]), max(a[1], b[1]), min(a[2], b[2]), min(a[3], b[3])}
}

func overlaps(a, b [4]float64) bool {
	return a[0] < b[2] && b[0] < a[2] && a[1] < b[3] && b[1] < a[3]
}
