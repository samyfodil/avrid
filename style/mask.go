package style

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// maskImage reads mask-image: a single url(#id), the SVG mask element it
// names, or image layers as background-image's.
func (a *applier) maskImage(r *reader) bool {
	if ref, ok := a.maskRef(r); ok {
		x := a.ext()
		x.Paint.Mask, x.Mask.Image = ref, 0
		return true
	}
	ref, ok := a.imageLayers(r)
	if !ok {
		return false
	}
	x := a.ext()
	x.Paint.Mask, x.Mask.Image = 0, ref
	return true
}

// maskRef reads a value that is only a url() naming an element of the
// document, leaving r as it was if it is not.
func (a *applier) maskRef(r *reader) (pagemem.Ref, bool) {
	save := r.i
	t := r.peek()
	if t == nil {
		return 0, false
	}
	ref, ok := a.urlRef(r)
	if ok && r.done() && (ref != 0 || a.arena == nil && fragmentURL(r, t)) {
		return ref, true
	}
	r.i = save
	return 0, false
}

// fragmentURL reports whether url token t is a reference within the
// document.
func fragmentURL(r *reader, t *css.Token) bool {
	u := r.text(t)
	return len(u) > 1 && u[0] == '#'
}

// maskList reads the comma-separated values of mask-position, -size,
// -repeat, -origin or -clip.
func (a *applier) maskList(p Prop, r *reader) bool {
	var ls [8]bgLayer
	n := 0
	for {
		var scratch bgLayer
		l := &scratch
		if n < len(ls) {
			l = &ls[n]
		}
		var ok bool
		switch p {
		case pMaskPosition:
			ok = a.bgPosition(r, l, false)
		case pMaskSize:
			ok = a.bgSize(r, l)
		case pMaskRepeat:
			ok = readRepeat(r, l)
		default:
			ok = maskBox(r, l, p == pMaskClip)
		}
		if !ok {
			return false
		}
		n = min(n+1, len(ls))
		if r.done() {
			break
		}
		if !r.comma() {
			return false
		}
	}
	l, m := &ls[0], &a.ext().Mask
	switch p {
	case pMaskPosition:
		m.Pos, m.PosPct = l.pos, l.pct
		m.Flags = m.Flags&^bgPos | l.flags&bgPos
		m.Lists[0] = a.bgItems(ls[:n])
	case pMaskSize:
		m.Size, m.SizePct = l.size, l.sizePct
		m.Flags = m.Flags&^bgSize | l.flags&bgSize
		m.Lists[1] = a.bgItems(ls[:n])
	case pMaskRepeat:
		m.Flags = m.Flags&^bgRepeat | l.flags&bgRepeat
		m.Lists[2] = a.bgItems(ls[:n])
	case pMaskOrigin, pMaskClip:
		bits := uint32(bgOrigin)
		if p == pMaskClip {
			bits = bgClip
		}
		var vals [len(ls)]uint32
		for i := range n {
			vals[i] = ls[i].flags & bits
		}
		a.maskItemFlags(m, bits, vals[:n])
	}
	return true
}

// maskItemFlags sets bits of the flags of mask layers m to vals, layer i
// to vals[i%len(vals)]: the first layer's, and each listed layer's, the
// layers the mask shorthand listed or else as many as vals.
func (a *applier) maskItemFlags(m *Layers, bits uint32, vals []uint32) {
	m.Flags = m.Flags&^bits | vals[0]
	if a.arena == nil {
		return
	}
	var ls [8]bgLayer
	n := len(vals)
	switch {
	case m.Lists[0] != 0 && m.Lists[0] == m.Lists[2]:
		n = int(a.arena.Memory().U32(m.Lists[0]))
	case m.Lists != [4]pagemem.Ref{} || n < 2:
		return
	}
	n = min(n, len(ls))
	for i := range n {
		it := m.Layer(a.arena.Memory(), 0, i)
		ls[i] = bgLayer{pos: it.Pos, pct: it.Pct, size: it.Size, sizePct: it.SizePct, flags: it.Flags&^bits | vals[i%len(vals)]}
	}
	items := a.bgItems(ls[:n])
	m.Lists = [4]pagemem.Ref{items, items, items}
}

// maskBox reads a mask-origin or, if clip, mask-clip value. The SVG
// boxes are an HTML element's border box.
func maskBox(r *reader, l *bgLayer, clip bool) bool {
	switch {
	case r.keyword("fill-box"), r.keyword("stroke-box"), r.keyword("view-box"):
		if clip {
			l.flags, l.clipSet = l.flags&^bgClip, true
		} else {
			l.flags, l.originSet = l.flags&^bgOrigin|BgOriginBorder, true
		}
		return true
	case clip && r.keyword("no-clip"):
		l.flags, l.clipSet = l.flags&^bgClip|MaskNoClip, true
		return true
	}
	if t := r.peek(); t != nil && t.Kind == css.Ident && equalFold(r.text(t), "text") {
		return false
	}
	return bgBox(r, l, clip)
}

// maskKeyword reads a mask-mode or mask-composite value into l's flags.
func maskKeyword(p Prop, r *reader, l *bgLayer) bool {
	if p == pMaskMode {
		switch {
		case r.keyword("luminance"):
			l.flags = l.flags&^MaskModeAlpha | MaskLuminance
		case r.keyword("alpha"):
			l.flags = l.flags&^MaskLuminance | MaskModeAlpha
		case r.keyword("match-source"):
			l.flags &^= MaskLuminance | MaskModeAlpha
		default:
			return false
		}
		return true
	}
	for i, k := range MaskComposites {
		if r.keyword(k) {
			l.flags = l.flags&^maskComposite | uint32(i)<<MaskCompositeShift
			return true
		}
	}
	return false
}

// MaskComposites are the keywords of mask-composite, and of
// -webkit-mask-composite, which takes the same values.
var MaskComposites = [...]string{"add", "subtract", "intersect", "exclude", "source-over", "source-in",
	"source-out", "source-atop", "destination-over", "destination-in", "destination-out", "destination-atop",
	"xor", "copy", "clear"}

// mask reads the mask shorthand: a single url(#id), or layers of
// mask-image, -position, -size, -repeat, -origin, -clip, -composite and
// -mode in any order.
func (a *applier) mask(r *reader) bool {
	if ref, ok := a.maskRef(r); ok {
		x := a.ext()
		x.Paint.Mask, x.Mask = ref, initialExt.Mask
		return true
	}
	var ls [8]bgLayer
	var refs [8]pagemem.Ref
	n := 0
	for {
		l := bgLayer{flags: BgOriginBorder}
		if !a.maskLayer(r, &l) {
			return false
		}
		if n < len(refs) {
			refs[n], ls[n] = l.image, l
		}
		n++
		if r.done() {
			break
		}
		if !r.comma() {
			return false
		}
	}
	x := a.ext()
	m := &x.Mask
	m.Image = a.layers(refs[:min(n, len(refs))])
	top := &ls[0]
	m.Pos, m.PosPct, m.Size, m.SizePct, m.Flags = top.pos, top.pct, top.size, top.sizePct, top.flags
	items := a.bgItems(ls[:min(n, len(ls))])
	m.Lists = [4]pagemem.Ref{items, items, items}
	x.Paint.Mask = 0
	return true
}

// maskLayer reads one layer of the mask shorthand, up to a comma.
func (a *applier) maskLayer(r *reader, l *bgLayer) bool {
	got, mode, composite := false, false, false
	for !r.done() {
		t := r.peek()
		if t.Kind == css.Comma {
			break
		}
		got = true
		if !l.imageSet && (t.Kind == css.URL || t.Kind == css.Function || t.Kind == css.Ident && equalFold(r.text(t), "none")) {
			save := r.i
			if ref, ok := a.imageValue(r); ok {
				l.image, l.imageSet = ref, true
				continue
			}
			r.i = save
		}
		if !l.posSet {
			save := r.i
			if a.bgPosition(r, l, true) {
				if r.delim('/') && !a.bgSize(r, l) {
					return false
				}
				continue
			}
			r.i = save
			l.posSet = false
		}
		if !l.repeatSet {
			save, flags := r.i, l.flags
			if readRepeat(r, l) {
				continue
			}
			r.i, l.flags, l.repeatSet = save, flags, false
		}
		if !l.clipSet || !l.originSet {
			save, flags := r.i, l.flags
			switch {
			case !l.clipSet && r.keyword("no-clip"):
				l.flags, l.clipSet = l.flags&^bgClip|MaskNoClip, true
				continue
			case !l.originSet:
				if maskBox(r, l, false) {
					if !l.clipSet {
						r.i = save
						maskBox(r, l, true)
						l.clipSet = false
					}
					continue
				}
			case maskBox(r, l, true):
				continue
			}
			r.i, l.flags = save, flags
		}
		if !mode && maskKeyword(pMaskMode, r, l) {
			mode = true
			continue
		}
		if !composite && maskKeyword(pMaskComposite, r, l) {
			composite = true
			continue
		}
		return false
	}
	return got
}
