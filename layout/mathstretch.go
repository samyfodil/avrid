package layout

import (
	"math"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/style"
)

// stretched is an operator's glyph stretched along an axis as Blink's
// StretchyOperatorShaper shapes it: one of its size variants, gl, or the
// glyph assembly of the parts in e.mathParts, each extender rep times,
// overlap apart and size long, n glyphs in all. adv, asc and desc are
// its metrics and ic its italics correction.
type stretched struct {
	gl                 shaped
	vertical           bool
	parts, rep, n      int
	overlap, size      float32
	adv, asc, desc, ic float32
}

// maxAssembly is how many glyphs Blink's run holds at most.
const maxAssembly = 1 << 15

// ink is glyph g's ink box in gl's face and style s, as Skia bounds it:
// without the pixel an LCD mask reaches past it to each side, or the two
// a grayscale one reaches past it on the right; a glyph too big for a
// mask as Skia bounds a path.
func (e *engine) ink(gl *shaped, g uint16, s *style.Style) (l, t, r, b float32, ok bool) {
	if px := fontPx(s.Size); px > maxMaskText {
		return e.fc.PathBounds(int(gl.face), g, px)
	}
	size, syn := gl.drawSize(s.Size)
	m := e.glyph(int(gl.face), g, size, 0, 0, syn)
	if m.W <= 0 || m.H <= 0 {
		return 0, 0, 0, 0, false
	}
	if m.LCD {
		return float32(m.Left + 1), float32(m.Top), float32(m.Left + m.W - 1), float32(m.Top + m.H), true
	}
	return float32(m.Left), float32(m.Top), float32(m.Left + m.W - 2), float32(m.Top + m.H), true
}

// glyphWidth matches Blink's WidthForGlyph of g in gl's face f and style s.
func glyphWidth(f *font.Font, gl *shaped, g uint16, s *style.Style) float32 {
	a := f.Advance(g) * textScale(s.Size, f)
	if gl.round {
		a = float32(math.Round(float64(a)))
	}
	return a
}

// stretch shapes base glyph gl of style s to cover target along the axis:
// the first of its variants as long, or else its assembly, or else its
// last variant.
func (e *engine) stretch(gl *shaped, s *style.Style, vertical bool, target float32) stretched {
	f := e.fc.Face(int(gl.face))
	px := fontPx(s.Size)
	st := stretched{gl: *gl, vertical: vertical}
	for _, v := range f.MathVariants(gl.g, vertical, e.mathVars[:0]) {
		l, t, r, b, _ := e.ink(gl, v, s)
		st.gl.g = v
		st.adv, st.asc, st.desc = glyphWidth(f, gl, v, s), -t, b
		st.ic = f.MathItalicCorrection(v, px)
		size := b - t
		if !vertical {
			size = r - l
		}
		if size >= target {
			return st
		}
	}
	parts, ic := f.MathAssembly(gl.g, vertical, px, e.mathParts[:0])
	if len(parts) == 0 {
		return st
	}
	minO := f.MathMinConnectorOverlap(px)
	maxO := float32(math.MaxFloat32)
	var nonExt, ext float32
	var nNon, nExt uint32
	for i, p := range parts {
		if p.Extender {
			nExt++
			ext += p.FullAdvance
		} else {
			nNon++
			nonExt += p.FullAdvance
		}
		if p.Extender || i != 0 {
			maxO = min(maxO, p.StartConnector)
		}
		if p.Extender || i != len(parts)-1 {
			maxO = min(maxO, p.EndConnector)
		}
	}
	extNo := ext - mul(minO, float32(nExt))
	if nExt == 0 || maxO < minO || extNo <= 0 {
		return st
	}
	// Blink counts in unsigned ints: with no non-extender, one less than
	// none wraps around.
	r := float64(float32(math.Ceil(float64((target - nonExt + mul(minO, float32(nNon-1))) / extNo))))
	rep := uint32(min(max(r, 0), math.MaxUint32))
	rep = min(rep, (maxAssembly-nNon)/nExt)
	n := nNon + rep*nExt
	overlap := maxO
	if n > 1 {
		theo := (nonExt + mul(float32(rep), ext) - target) / float32(n-1)
		overlap = max(minO, min(overlap, theo))
	}
	st.parts, st.rep, st.n = len(parts), int(rep), int(n)
	st.overlap = overlap
	st.size = nonExt + mul(float32(rep), ext) - mul(overlap, float32(n-1))
	st.ic = ic
	st.gl.g = gl.g
	// Its metrics are its ink's: a vertical one stands all above the
	// baseline.
	var x0, x1, y0, y1 float32
	first := true
	e.assembly(&st, s, func(g uint16, x, y float32) {
		l, t, r, b, ok := e.ink(&st.gl, g, s)
		if !ok {
			return
		}
		l, t, r, b = l+x, t+y, r+x, b+y
		if first {
			x0, y0, x1, y1, first = l, t, r, b, false
			return
		}
		x0, y0, x1, y1 = min(x0, l), min(y0, t), max(x1, r), max(y1, b)
	})
	if vertical {
		st.adv, st.asc, st.desc = x1-x0, y1-y0, 0
	} else {
		st.adv, st.asc, st.desc = x1-x0, -y0, y1
	}
	return st
}

// assembly calls glyph for each glyph of st's assembly with its origin
// from the assembly's: left to right along the line, or top down above
// its baseline, the parts, which come bottom up, reversed.
func (e *engine) assembly(st *stretched, s *style.Style, glyph func(g uint16, x, y float32)) {
	var pen float64
	idx := 0
	for j := range st.parts {
		i := j
		if st.vertical {
			i = st.parts - 1 - j
		}
		p := &e.mathParts[i]
		reps := 1
		if p.Extender {
			reps = st.rep
		}
		var asc float32
		if st.vertical && reps > 0 {
			_, t, _, _, _ := e.ink(&st.gl, p.Glyph, s)
			asc = -t
		}
		for range reps {
			adv := p.FullAdvance
			if idx != st.n-1 {
				adv -= st.overlap
			}
			if st.vertical {
				glyph(p.Glyph, 0, float32(pen)-st.size+asc)
			} else {
				glyph(p.Glyph, float32(pen), 0)
			}
			pen += math.Round(float64(adv)*65536) / 65536
			idx++
		}
	}
}

// drawStretched paints st with its origin at x on baseline.
func (e *engine) drawStretched(st *stretched, s *style.Style, x, baseline float32) {
	if st.n == 0 {
		e.drawGlyph(&st.gl, s, x, baseline, s.Color, 0)
		return
	}
	gl := st.gl
	gl.x, gl.y = 0, 0
	e.assembly(st, s, func(g uint16, dx, dy float32) {
		gl.g = g
		e.drawGlyph(&gl, s, x+dx, baseline+dy, s.Color, 0)
	})
}

// stretchWidth is the width Blink gives an operator stretching along the
// block axis: its widest variant or part.
func (e *engine) stretchWidth(gl *shaped, s *style.Style) float32 {
	f := e.fc.Face(int(gl.face))
	w := luT(glyphWidth(f, gl, gl.g, s))
	for _, v := range f.MathVariants(gl.g, true, e.mathVars[:0]) {
		w = max(w, luT(glyphWidth(f, gl, v, s)))
	}
	parts, _ := f.MathAssembly(gl.g, true, fontPx(s.Size), e.mathParts[:0])
	for _, p := range parts {
		w = max(w, luT(glyphWidth(f, gl, p.Glyph, s)))
	}
	return w
}
