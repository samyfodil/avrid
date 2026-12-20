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
// Without border, it relates content boxes with their scroll bars' room,
// which avrid keeps in the padding.
func ratioHeight(s *style.Style, r float32, border bool, w float32) float32 {
	if border {
		return max((w+hExtra(s))/r-vExtra(s), 0)
	}
	if gx, gy := s.Gutters(); gx != 0 || gy != 0 {
		return max((w+gx)/r-gy, 0)
	}
	return w / r
}

// ratioWidth is the content width ratio r gives a box of content height h.
func ratioWidth(s *style.Style, r float32, border bool, h float32) float32 {
	if border {
		return max(mul(h+vExtra(s), r)-hExtra(s), 0)
	}
	if gx, gy := s.Gutters(); gx != 0 || gy != 0 {
		return max(mul(h+gy, r)-gx, 0)
	}
	return h * r
}

// ratioFloor is the used content height of a box whose height ratio
// gives, h, and whose content is content high: content wins unless the box
// scrolls it or sets min-height (the automatic minimum size).
func (e *engine) ratioFloor(s *style.Style, h, content float32) float32 {
	if s.Flags&style.AutoMinHeight != 0 && !scrolls(s) && e.sizeKw(s, style.SlotMinHeight) == 0 {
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
// fitWidth is the content width of a box of style s whose width is auto
// or an intrinsic size keyword, whose content sizes are mn and mx, in room
// avail: mn for min-content, mx for max-content, else fit-content.
func (e *engine) fitWidth(s *style.Style, mn, mx, avail float32) float32 {
	switch e.sizeKw(s, style.SlotWidth) {
	case style.SizeMinContent:
		return mn
	case style.SizeMaxContent:
		return mx
	}
	return min(max(mn, avail), mx)
}

// sizeKw is the min-content or max-content keyword size property slot of
// s is, or 0.
func (e *engine) sizeKw(s *style.Style, slot int) uint8 {
	if s.Ext == 0 {
		return 0
	}
	return s.X(e.mem).SizeKw[slot]
}

// kwClamp applies a min-width or max-width of min-content or max-content
// of box n of style s to its content width w.
func (e *engine) kwClamp(n dom.Ref, s *style.Style, w float32) float32 {
	lo, hi := e.sizeKw(s, style.SlotMinWidth), e.sizeKw(s, style.SlotMaxWidth)
	if lo|hi == 0 {
		return w
	}
	mn, mx := e.contentSizes(n)
	// Through a preferred aspect ratio, a definite height gives the box
	// its content sizes.
	if r, _ := e.ratio(s); r > 0 {
		if rw := e.ratioAutoWidth(n, s, e.contentHeight(n)); rw != style.Auto {
			mn, mx = rw, rw
		}
	}
	return kwLimit(lo, hi, mn, mx, w)
}

// kwLimit clamps w by the content size, mn or mx, that keywords lo, for
// min-width, and hi, for max-width, name.
func kwLimit(lo, hi uint8, mn, mx, w float32) float32 {
	if hi != 0 {
		w = min(w, kwSize(hi, mn, mx))
	}
	if lo != 0 {
		w = max(w, kwSize(lo, mn, mx))
	}
	return w
}

func kwSize(k uint8, mn, mx float32) float32 {
	if k == style.SizeMinContent {
		return mn
	}
	return mx
}

// minContentHeight applies a min-height of min-content or max-content of
// a box of style s, whose content is content high, to its content height
// h: the content's height, or with a preferred aspect ratio that gives h,
// h itself.
func (e *engine) minContentHeight(s *style.Style, h, content float32, byRatio bool) float32 {
	if byRatio || e.sizeKw(s, style.SlotMinHeight) == 0 {
		return h
	}
	return max(h, content)
}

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
	if s.Flags&style.AutoMinWidth != 0 && !scrolls(s) && e.sizeKw(s, style.SlotMinWidth) == 0 {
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
