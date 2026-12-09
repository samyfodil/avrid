package layout

import (
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/style"
)

// ratio is the preferred aspect ratio of non-replaced box s, width over
// height, or 0; border reports whether it relates border boxes rather than
// content boxes (CSS Sizing 4 section 5).
func (e *engine) ratio(s *style.Style) (r float32, border bool) {
	if s.Ext == 0 {
		return 0, false
	}
	x := s.X(e.mem)
	return x.Ratio, x.Ratio > 0 && !x.RatioAuto && s.Flags&style.BorderBox != 0
}

// ratioHeight is the content height ratio r gives a box of content width w.
func ratioHeight(s *style.Style, r float32, border bool, w float32) float32 {
	if border {
		return max((w+hExtra(s))/r-vExtra(s), 0)
	}
	return w / r
}

// ratioWidth is the content width ratio r gives a box of content height h.
func ratioWidth(s *style.Style, r float32, border bool, h float32) float32 {
	if border {
		return max(mul(h+vExtra(s), r)-hExtra(s), 0)
	}
	return h * r
}

// ratioFloor is the used content height of a box whose height ratio
// gives, h, and whose content is content high: content wins unless the box
// clips it or sets min-height (the automatic minimum size).
func (e *engine) ratioFloor(s *style.Style, h, content float32) float32 {
	if s.Flags&style.AutoMinHeight != 0 && s.Overflow == 0 {
		return max(h, e.sized(s, style.SlotMinHeight, content))
	}
	return h
}

// sized applies the calc-size() of size property slot of s, if it has
// one, to v, the content size its keyword gives.
func (e *engine) sized(s *style.Style, slot int, v float32) float32 {
	if s.Ext == 0 {
		return v
	}
	x := s.X(e.mem)
	if x.SizeFn[slot] == 0 {
		return v
	}
	bb := hSizing(s)
	if slot == style.SlotHeight || slot == style.SlotMinHeight {
		bb = vSizing(s)
	}
	return max(x.SizeOf(e.mem, slot, v+bb)-bb, 0)
}

// fitHeight reports whether s's height is an intrinsic size keyword, which
// sizes its box to its content where auto would stretch it.
func (e *engine) fitHeight(s *style.Style) bool {
	return s.Ext != 0 && s.X(e.mem).FitHeight
}

// hasSizeFn reports whether size property slot of s is a calc-size().
func (e *engine) hasSizeFn(s *style.Style, slot int) bool {
	return s.Ext != 0 && s.X(e.mem).SizeFn[slot] != 0
}

// ratioAutoWidth is the content width box n, of auto width, takes from its
// definite content height h through its preferred aspect ratio, at least
// its min-content width unless it clips or sets min-width; style.Auto if
// it has no ratio or h is indefinite.
func (e *engine) ratioAutoWidth(n dom.Ref, s *style.Style, h float32) float32 {
	r, border := e.ratio(s)
	if r == 0 || h == style.Auto {
		return style.Auto
	}
	w := ratioWidth(s, r, border, h)
	if s.Flags&style.AutoMinWidth != 0 && s.Overflow == 0 {
		mn, _ := e.contentSizes(n)
		w = max(w, e.sized(s, style.SlotMinWidth, mn))
	}
	return w
}

// ratioClampWidth applies min-height and max-height, through its preferred
// aspect ratio, to the automatic content width w of a box whose definite
// content height is h, if it has one.
func (e *engine) ratioClampWidth(s *style.Style, w, h float32) float32 {
	r, border := e.ratio(s)
	if r == 0 || h != style.Auto {
		return w
	}
	return ratioWidth(s, r, border, clampHeight(s, ratioHeight(s, r, border, w)))
}
