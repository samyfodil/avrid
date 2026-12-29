package layout

import (
	"fmt"
	"math"
	"math/bits"
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// intrinsic is the cache entry of the content sizes of the box keyed k,
// which depend on nothing a layout changes as it goes.
type intrinsic struct {
	k      uint64
	mn, mx float32
}

// contentSizes is the min-content and max-content width of n's content box,
// kept for the rest of the layout as Blink keeps a box's intrinsic widths,
// and for a live page, for later layouts while its subtree is the same.
func (e *engine) contentSizes(n dom.Ref) (mn, mx float32) {
	if n == 0 || e.marker.active {
		// Measuring a list item's content takes its marker.
		return e.measureContent(n)
	}
	if e.intrinsic.Len() == 0 {
		size := max(1024, min(1<<16, 2*e.doc.Nodes))
		e.intrinsic = pagemem.MakeVec[intrinsic](e.scratch, 1<<bits.Len(uint(size-1)))
	}
	// Percentages of height in n's content resolve against its own
	// height, if definite.
	cbh := e.cbh
	e.cbh = e.contentHeight(n)
	mn, mx = e.keptSizes(n)
	e.cbh = cbh
	return mn, mx
}

func (e *engine) keptSizes(n dom.Ref) (mn, mx float32) {
	k := e.sizeKey(n)
	c := e.intrinsic.At(int(k * 0x9e3779b97f4a7c15 >> (65 - bits.Len(uint(e.intrinsic.Len())))))
	if c.k == k {
		if CheckSizes && e.sz != nil {
			was := *c
			if mn, mx = e.measureContent(n); mn != was.mn || mx != was.mx {
				panic(fmt.Sprintf("layout: content sizes of %d kept as %v, %v, measured %v, %v", n, was.mn, was.mx, mn, mx))
			}
			return mn, mx
		}
		return c.mn, c.mx
	}
	mn, mx = e.measureContent(n)
	*c = intrinsic{k: k, mn: mn, mx: mx}
	return mn, mx
}

// contentHeight is element n's definite content height, as its height
// gives it, in a containing block e.cbh high; style.Auto if indefinite.
func (e *engine) contentHeight(n dom.Ref) float32 {
	if !e.isElement(n) {
		return style.Auto
	}
	s := e.styleOf(n)
	h := e.heightOf(s)
	if h == style.Auto || s.MaxHeight == style.MaxContent {
		return style.Auto
	}
	lo, hi := e.heightRange(s)
	return max(min(h, hi), lo)
}

// heightRange is the content heights s's min-height and max-height allow,
// their percentages of e.cbh if definite, else as if 0 and none.
func (e *engine) heightRange(s *style.Style) (lo, hi float32) {
	bb := vSizing(s)
	lo, hi = max(style.LU(s.MinHeight)-bb, 0), float32(math.Inf(1))
	if s.MaxHeight >= 0 {
		hi = max(style.LU(s.MaxHeight)-bb, 0)
	}
	if s.Ext == 0 || e.cbh == style.Auto {
		return lo, hi
	}
	x := s.X(e.mem)
	if x.CalcSet&(1<<style.SlotMinHeight) != 0 {
		lo = max(style.LU(reach(x.CalcAt(e.mem, style.SlotMinHeight, e.cbh)))-bb, 0)
	}
	if x.CalcSet&(1<<style.SlotMaxHeight) != 0 {
		hi = max(style.LU(reach(x.CalcAt(e.mem, style.SlotMaxHeight, e.cbh)))-bb, 0)
	}
	return lo, hi
}

func (e *engine) measureContent(n dom.Ref) (mn, mx float32) {
	if w, ok := e.containedSize(n, 0); ok {
		return w, w
	}
	if e.isElement(n) && e.isMath(n) {
		w := e.mathSizes(n)
		return w, w
	}
	return e.flowSizes(n)
}

// flowSizes is contentSizes of n's content laid out as a block container's
// or a flex or grid container's.
func (e *engine) flowSizes(n dom.Ref) (mn, mx float32) {
	if e.isMtd(n) {
		w := e.mtdSizes(n)
		return w, w
	}
	if e.isElement(n) && e.orthogonal(n, e.styleOf(n)) {
		// A box whose lines cross ours is as wide as its lines, laid out
		// in the height it may take, stack.
		s := e.styleOf(n)
		m := e.markStream()
		dry := e.dry
		e.dry = true
		w, _, _ := e.turnedBox(n, s, kindAtomic, turnFit{avail: style.Auto, cbw: style.Auto, block: style.Auto})
		e.dry = dry
		e.rewind(m)
		w = max(w-s.Margin[style.Left]-s.Margin[style.Right]-hExtra(s), 0)
		return w, w
	}
	if e.isElement(n) && e.styleOf(n).Flags&style.FlexBox != 0 {
		if e.isGrid(n) {
			return e.gridSizes(n)
		}
		return e.flexSizes(n)
	}
	d := e.doc
	first := true
	for c := d.FirstChild(n); c != 0; {
		if e.inlineLevel(c) {
			base := e.items.Len()
			e.inSpace = true
			indent := float32(0)
			if first {
				e.insideMarker(n)
				first = false
				indent = textIndent(e.styleOf(n), 0)
			}
			for ; c != 0 && e.inlineLevel(c); c = d.Next(c) {
				if !e.skipped(n, c) {
					e.collect(c)
				}
			}
			a, b := e.runSizes(base, e.items.Len(), indent)
			e.items.Truncate(base)
			mn, mx = max(mn, a), max(mx, b)
			continue
		}
		if !e.skipped(n, c) {
			a, b := e.boxSizes(c)
			mn, mx = max(mn, a), max(mx, b)
		}
		c = d.Next(c)
	}
	if e.isElement(n) && d.IsHTML(n, dom.TagFieldset) {
		if lg := e.legendOf(n); lg != 0 {
			a, b := e.boxSizes(lg)
			mn, mx = max(mn, a), max(mx, b)
		}
	}
	return mn, mx
}

// containedSize is the content size of element n in axis (0 width, 1
// height) if size containment sizes it as if it had no content.
func (e *engine) containedSize(n dom.Ref, axis int) (float32, bool) {
	if !e.isElement(n) {
		return 0, false
	}
	s := e.styleOf(n)
	if s.Ext == 0 {
		return 0, false
	}
	x := s.X(e.mem)
	skips := e.skips(n, x)
	// Size containment does not apply to the boxes inside a table, but a
	// cell whose contents are skipped is sized as if it had none.
	switch s.Display {
	case style.DisplayCell:
		return 0, skips
	case style.DisplayRowGroup, style.DisplayHeaderGroup, style.DisplayFooterGroup, style.DisplayRow,
		style.DisplayColumn, style.DisplayColumnGroup:
		return 0, false
	}
	if c := x.SizeContained(); !skips && (c == 0 || axis == 1 && c != style.ContainSize) {
		return 0, false
	}
	if skips && e.res != nil && (x.IntrinsicAuto>>axis&1 != 0 || x.ContentVis == style.CVAuto) {
		if r, ok := e.res.Remembered[n]; ok {
			return r[axis], true
		}
	}
	return max(x.Intrinsic[axis], 0), true
}

// skips reports whether content-visibility skips element n's contents,
// which are then neither painted nor hit, and size n as if it had none:
// hidden does, and auto while n is far from the viewport.
func (e *engine) skips(n dom.Ref, x *style.Ext) bool {
	switch x.ContentVis {
	case style.CVHidden:
		return true
	case style.CVAuto:
		return e.res == nil || !e.res.Shown[n]
	}
	return false
}

// contained reports whether s's content-visibility gives its box layout,
// style and paint containment: it clips its contents to its padding box,
// is a stacking context, a block formatting context and the containing
// block of its absolute and fixed descendants.
func (e *engine) contained(s *style.Style) bool {
	return s.Ext != 0 && s.X(e.mem).ContentVis != 0
}

// containsBox reports whether s's box contains its contents as layout or
// paint containment, or content-visibility, does: it is a stacking
// context, a block formatting context and the containing block of its
// absolute and fixed descendants. Containment does not apply to inline
// boxes and the internal boxes of tables but cells.
func (e *engine) containsBox(s *style.Style) bool {
	if e.contained(s) {
		return true
	}
	return s.Ext != 0 && s.X(e.mem).Contains&(style.ContainLayout|style.ContainPaint) != 0 && containable(s)
}

// clipsPaint reports whether s's box clips its contents to its padding
// box as paint containment, or content-visibility, does.
func (e *engine) clipsPaint(s *style.Style) bool {
	return e.contained(s) || s.Ext != 0 && s.X(e.mem).Contains&style.ContainPaint != 0 && containable(s)
}

// layoutContained reports whether layout containment applies to s's box,
// which then has no baseline of its own.
func (e *engine) layoutContained(s *style.Style) bool {
	return e.contained(s) || s.Ext != 0 && s.X(e.mem).Contains&style.ContainLayout != 0 && containable(s)
}

func containable(s *style.Style) bool {
	switch s.Display {
	case style.DisplayInline, style.DisplayRowGroup, style.DisplayHeaderGroup, style.DisplayFooterGroup,
		style.DisplayRow, style.DisplayColumn, style.DisplayColumnGroup, style.DisplayContents, style.DisplayNone:
		return false
	}
	return true
}

func hMargins(s *style.Style) float32 {
	return s.Margin[style.Left] + s.Margin[style.Right]
}

// boxSizes is block or atomic n's min-content and max-content contribution:
// the widths of its margin box.
func (e *engine) boxSizes(n dom.Ref) (mn, mx float32) {
	s := e.styleOf(n)
	m := hMargins(s)
	switch {
	case e.isReplaced(n):
		w, _ := e.replacedSize(n, s, 0)
		w += hExtra(s) + m
		if s.Flags&(style.PctWidth|style.PctMaxWidth) == 0 {
			return w, w
		}
		// A percentage resolves against zero for the min-content
		// contribution only; for max-content it is as if auto or none.
		t := *s
		if t.Flags&style.PctWidth != 0 {
			t.Width = style.Auto
		}
		if t.Flags&style.PctMaxWidth != 0 {
			t.MaxWidth = style.Auto
		}
		t.Flags &^= style.PctWidth | style.PctMaxWidth
		x, _ := e.replacedSize(n, &t, 0)
		return w, x + hExtra(s) + m
	case e.doc.IsHTML(n, dom.TagRuby) && s.Display == style.DisplayInline:
		w := e.rubyWidth(n)
		return w, w
	case s.Display == style.DisplayTable || s.Display == style.DisplayInlineTable:
		a, b := e.tableSizes(n)
		return a + m, b + m
	}
	hx := hExtra(s)
	if s.Width != style.Auto && s.Flags&style.PctWidth == 0 {
		w := intrinsicClamp(s, specWidth(s, 0)) + hx + m
		return w, w
	}
	r, border := e.ratio(s)
	if r != 0 {
		if h := e.contentHeight(n); h != style.Auto {
			if w := e.ratioAutoWidth(n, s, h); w != style.Auto {
				w = intrinsicClamp(s, e.sized(s, style.SlotWidth, w)) + hx + m
				return w, w
			}
		}
	}
	a, b := e.contentSizes(n)
	if e.isMulticol(n, s) {
		a, b = e.multicolSizes(s, a, b)
	}
	c0, c1 := a, b
	switch e.sizeKw(s, style.SlotWidth) {
	case style.SizeMinContent:
		b = a
	case style.SizeMaxContent:
		a = b
	}
	if lo, hi := e.sizeKw(s, style.SlotMinWidth), e.sizeKw(s, style.SlotMaxWidth); lo|hi != 0 {
		a, b = kwLimit(lo, hi, c0, c1, a), kwLimit(lo, hi, c0, c1, b)
	}
	a, b = e.sized(s, style.SlotWidth, a), e.sized(s, style.SlotWidth, b)
	if r != 0 {
		// min-height and max-height carry through the ratio.
		lo, hi := e.heightRange(s)
		if hi < float32(math.Inf(1)) {
			w := ratioWidth(s, r, border, hi)
			a, b = min(a, w), min(b, w)
		}
		if lo > 0 {
			w := ratioWidth(s, r, border, lo)
			a, b = max(a, w), max(b, w)
		}
	}
	return intrinsicClamp(s, a) + hx + m, intrinsicClamp(s, b) + hx + m
}

// intrinsicClamp applies min-width and max-width to content width w for an
// intrinsic size, where a percentage of them, of a width not yet known, is
// as if none.
func intrinsicClamp(s *style.Style, w float32) float32 {
	bb := hSizing(s)
	if s.MaxWidth != style.Auto && s.Flags&style.PctMaxWidth == 0 {
		w = min(w, max(s.MaxWidth-bb, 0))
	}
	if s.Flags&style.PctMinWidth == 0 {
		w = max(w, s.MinWidth-bb)
	}
	return w
}

// runSizes is the min-content and max-content width of items [from, to):
// the widest unbreakable chunk, and the widest line between forced breaks.
func (e *engine) runSizes(from, to int, indent float32) (mn, mx float32) {
	var pend float32
	line, chunk := indent, indent
	// Words and spaces of a text in one style are a run, whose width is
	// rounded up to a 64th of a pixel as Chrome places it. A chunk of it
	// is as wide as the run's positions rounded up at its ends are apart,
	// as Blink's line breaker measures a range of a shape result: runAt is
	// how far into the run the text so far ends, chunkAt the chunk starts.
	var lineRun, chunkRun, runAt, chunkAt float32
	runStyle := pagemem.Ref(0)
	// anyAfter is set after text a line may break after, past the ends of
	// inline boxes that follow it.
	anyAfter := false
	grow := func(w float32) {
		if chunkRun == 0 {
			chunkAt = runAt
		}
		chunkRun += w
		runAt += w
	}
	snapped := func() float32 { return ceil64(chunkAt+chunkRun) - ceil64(chunkAt) }
	endChunk := func() { mn, chunk, chunkRun = max(mn, chunk+snapped()), 0, 0 }
	flush := func() {
		lineRun += pend
		line += ceil64(lineRun)
		chunk += snapped()
		lineRun, chunkRun, pend, runAt = 0, 0, 0, 0
	}
	for i := from; i < to; i++ {
		it := *e.items.At(i)
		s := e.style(it.style)
		if it.kind == itemWord || it.kind == itemSpace {
			if it.style != runStyle {
				flush()
				runStyle = it.style
			}
		} else {
			flush()
			runStyle = 0
		}
		if anyAfter && it.kind != itemClose {
			anyAfter = false
			if it.kind == itemWord || it.kind == itemOpen || it.kind == itemAtomic {
				endChunk()
			}
		}
		switch it.kind {
		case itemWord:
			w := e.wordWidth(i, &it)
			// overflow-wrap: anywhere and word-break: break-word, but not
			// overflow-wrap: break-word, break between grapheme clusters
			// in min-content too (Blink's
			// LineBreaker::SetCurrentStyleForce), and break-all where it
			// lets lines break; each piece is shaped alone.
			any := s.WhiteSpace.Wrap() && (s.OverflowWrap == style.WrapAnywhere || s.WordBreak == style.BreakWord)
			if all := s.WhiteSpace.Wrap() && s.WordBreak == style.BreakAll; any || all {
				t := e.bytes(it.text, it.n)
				if r, ok := e.nowrapBefore(i, from); ok && (any || breakAll(r, firstRune(t))) {
					endChunk()
				}
				a := 0
				for b := range insideBreaks(t, any, all) {
					grow(e.measure(t[a:b], s))
					endChunk()
					a = b
				}
				grow(e.measure(t[a:], s))
				anyAfter = any || all && e.breakAllNext(i, to)
			} else {
				grow(w)
			}
			lineRun += pend + w
			pend = 0
		case itemSpace:
			sw := e.spaceItemWidth(i, it.n, s, nil)
			if s.WhiteSpace.Wrap() {
				endChunk()
				if line+lineRun > 0 || it.n > 0 {
					pend = sw
					runAt += sw
				}
			} else if line+lineRun > 0 {
				grow(sw)
				lineRun += sw
			}
		case itemBreak:
			mn, mx = max(mn, chunk), max(mx, line)
			chunk, line, pend = 0, 0, 0
		case itemWbr:
			mn, chunk = max(mn, chunk), 0
		case itemTab, itemMarker:
			w := 8 * e.spaceWidth(s)
			if it.kind == itemMarker {
				w = e.markerWidth(s, &it)
			}
			chunk += w
			line += pend + w
			pend = 0
		case itemOpen, itemClose:
			w := openWidth(s)
			if it.kind == itemClose {
				w = closeWidth(s)
			}
			chunk += w
			line += pend + w
			pend = 0
		case itemAtomic:
			a, b := e.boxSizes(it.text)
			if e.parentWraps(it.text) {
				mn = max(mn, chunk, a)
				chunk = 0
			} else {
				chunk += a
			}
			line += pend + b
			pend = 0
		case itemFloat:
			a, b := e.boxSizes(it.text)
			mn = max(mn, a)
			line += b
		case itemBlock:
			a, b := e.boxSizes(it.text)
			mn, mx = max(mn, chunk, a), max(mx, line, b)
			chunk, line, pend = 0, 0, 0
		}
	}
	pend = 0
	flush()
	return max(mn, chunk), max(mx, line)
}

// breakAllNext reports whether word-break: break-all lets a line break
// after word item i, before the text of the next before to, with only the
// ends of inline boxes between.
func (e *engine) breakAllNext(i, to int) bool {
	for j := i + 1; j < to; j++ {
		switch it := e.items.At(j); it.kind {
		case itemOpen, itemClose:
		case itemWord:
			p := e.items.At(i)
			a, _ := utf8.DecodeLastRune(e.bytes(p.text, p.n))
			return breakAll(a, firstRune(e.bytes(it.text, it.n)))
		default:
			return false
		}
	}
	return false
}

// nowrapBefore is the last character of the text that does not wrap word
// item i follows, after from, with only the ends of inline boxes between,
// and whether there is such text (see liner.afterNowrap).
func (e *engine) nowrapBefore(i, from int) (rune, bool) {
	for j := i - 1; j >= from; j-- {
		switch it := e.items.At(j); it.kind {
		case itemOpen, itemClose:
		case itemWord:
			if e.style(it.style).WhiteSpace.Wrap() {
				return 0, false
			}
			r, _ := utf8.DecodeLastRune(e.bytes(it.text, it.n))
			return r, true
		default:
			return 0, false
		}
	}
	return 0, false
}

// ceil64 is w rounded up to a 64th of a pixel, Chrome's layout unit.
func ceil64(w float32) float32 { return float32(math.Ceil(float64(w)*64) / 64) }

// floor64 is w rounded down to a 64th of a pixel.
func floor64(w float32) float32 { return float32(math.Floor(float64(w)*64) / 64) }
