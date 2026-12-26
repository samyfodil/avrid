package page

import (
	"slices"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// inkOnly reports whether element n, styled is now, draws its color only
// in the glyphs of its text, which Flow.Ink recolors, as Blink repaints
// such a change of color without laying out again
// (ComputedStyle::UpdatePropertySpecificDifferences): no border, outline
// or column rule in currentColor, no list marker, no form control or
// replaced content, no native look, nothing in another namespace.
func (p *Page) inkOnly(n dom.Ref, is pagemem.Ref) bool {
	d, mem := p.doc, p.mem
	if d.NS(n) != dom.NSHTML || p.treeSel.On || p.treeDocSel != (docSel{}) {
		return false
	}
	switch d.Tag(n) {
	case dom.TagInput, dom.TagButton, dom.TagSelect, dom.TagTextarea, dom.TagOption, dom.TagOptgroup, dom.TagDatalist,
		dom.TagProgress, dom.TagMeter, dom.TagImg, dom.TagPicture, dom.TagVideo, dom.TagAudio, dom.TagCanvas,
		dom.TagIframe, dom.TagFrame, dom.TagFrameset, dom.TagObject, dom.TagEmbed, dom.TagSummary, dom.TagDetails:
		return false
	}
	s := (*style.Style)(mem.Ptr(is))
	if s.Display == style.DisplayListItem && (s.List != style.ListNone || s.ListImage != 0) {
		return false
	}
	for i := range s.Border {
		if s.Border[i] > 0 && s.BorderColor[i] == 0 {
			return false
		}
	}
	if s.Ext == 0 {
		return true
	}
	x := s.X(mem)
	return x.Native == 0 && x.Paint.Current == 0 && (x.OutlineStyle == style.BorderNone || x.OutlineColor != 0) &&
		(x.RuleStyle == style.BorderNone || x.RuleColor != 0)
}

// inked is text node n, whose style record was changed only its color in
// is.
type inked struct {
	n       dom.Ref
	was, is pagemem.Ref
}

// reink gives the glyphs of the text nodes inked their new colors,
// reporting whether it could: their old styles' colors must have drawn
// nothing else, nor may a glyph drawn in a style the layout made from
// one of them be in its old color.
func (p *Page) reink() bool {
	mem := p.mem
	if !p.strayed {
		known := make(map[uintptr]bool, p.tree.Len())
		for _, t := range p.tree.Slice() {
			known[uintptr(mem.Ptr(t.s))] = true
		}
		var ok bool
		p.strays, ok = p.flow.Strays(func(k uintptr) bool { return known[k] })
		p.strayed, p.inkless = true, !ok
	}
	if p.inkless {
		return false
	}
	if p.inkKeys == nil {
		p.inkKeys = map[pagemem.Ref]bool{}
	}
	clear(p.inkKeys)
	for _, k := range p.inked {
		if !p.inkKeys[k.was] {
			if !p.flow.Inkable(mem.Ptr(k.was)) || slices.Contains(p.strays, (*style.Style)(mem.Ptr(k.was)).Color) {
				return false
			}
			p.inkKeys[k.was] = true
		}
		is := (*style.Style)(mem.Ptr(k.is))
		if !p.flow.Ink(k.n, mem.Ptr(k.was), is.Color, style.Decorations(mem, is.Decos)) {
			return false
		}
	}
	return true
}
