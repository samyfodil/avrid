package style

import (
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// FilterKind is one filter function.
type FilterKind uint32

const (
	FilterBlur FilterKind = iota
	FilterBrightness
	FilterContrast
	FilterGrayscale
	FilterHueRotate
	FilterInvert
	FilterOpacity
	FilterSaturate
	FilterSepia
	FilterDropShadow
	// FilterURL names an SVG filter element: Color is the reference (see
	// Server), 0 if it names none in the document. Layout makes it a
	// FilterSVG, whose Color is its program.
	FilterURL
	FilterSVG
)

// FilterOp is one function of a filter list: its amount A (an angle in
// degrees for hue-rotate, a standard deviation in px for blur and
// drop-shadow) and, for drop-shadow, its offset and color.
type FilterOp struct {
	Kind  FilterKind
	A     float32
	X, Y  float32
	Color uint32
}

const maxFilters = 16

// Filters is the filter list at ref, in m.
func Filters(m *pagemem.Memory, ref pagemem.Ref) []FilterOp {
	if ref == 0 {
		return nil
	}
	return unsafe.Slice((*FilterOp)(m.Ptr(ref+4)), m.U32(ref))
}

// filter reads none or a list of filter functions into a record: a
// uint32 count, then that many FilterOps.
func (a *applier) filter(r *reader, backdrop bool) bool {
	if r.keyword("none") {
		if !r.done() {
			return false
		}
		a.setFilter(0, backdrop)
		return true
	}
	var list [maxFilters]FilterOp
	n := 0
	l := a.lengths(a.emSize())
	for !r.done() {
		if t := r.peek(); t.Kind == css.URL || t.Kind == css.Function && equalFold(r.text(t), "url") {
			ref, ok := a.urlRef(r)
			if !ok {
				return false
			}
			if n < len(list) {
				list[n] = FilterOp{Kind: FilterURL, Color: uint32(ref)}
				n++
			}
			continue
		}
		name, args, ok := r.function()
		if !ok {
			return false
		}
		op := FilterOp{A: 1}
		switch {
		case equalFold(name, "blur"):
			op.Kind, op.A = FilterBlur, 0
			if !args.done() {
				v, pct, ok := l.length(&args)
				if !ok || pct || v < 0 {
					return false
				}
				op.A = v
			}
		case equalFold(name, "hue-rotate"):
			op.Kind, op.A = FilterHueRotate, 0
			if !args.done() {
				v, ok := a.angle(&args)
				if !ok {
					return false
				}
				op.A = float32(v)
			}
		case equalFold(name, "drop-shadow"):
			op.Kind, op.A, op.Color = FilterDropShadow, 0, a.currentColor()
			if !a.dropShadow(&args, &l, &op) {
				return false
			}
		default:
			kinds := [...]struct {
				name string
				kind FilterKind
				max1 bool
			}{
				{"brightness", FilterBrightness, false}, {"contrast", FilterContrast, false},
				{"grayscale", FilterGrayscale, true}, {"invert", FilterInvert, true},
				{"opacity", FilterOpacity, true}, {"saturate", FilterSaturate, false},
				{"sepia", FilterSepia, true},
			}
			found := false
			for _, k := range kinds {
				if !equalFold(name, k.name) {
					continue
				}
				found = true
				op.Kind = k.kind
				if !args.done() {
					v, ok := amount(&args, &l)
					if !ok || v < 0 {
						return false
					}
					if k.max1 {
						v = min(v, 1)
					}
					op.A = float32(v)
				}
			}
			if !found {
				return false
			}
		}
		if !args.done() {
			return false
		}
		if n < len(list) {
			list[n] = op
			n++
		}
	}
	if a.arena == nil {
		return true
	}
	size := uint32(unsafe.Sizeof(FilterOp{}))
	ref := a.alloc(4 + uint32(n)*size)
	m := a.arena.Memory()
	m.SetU32(ref, uint32(n))
	copy(unsafe.Slice((*FilterOp)(m.Ptr(ref+4)), n), list[:n])
	a.setFilter(a.kept(ref, 4+uint32(n)*size), backdrop)
	return true
}

func (a *applier) setFilter(ref pagemem.Ref, backdrop bool) {
	if backdrop {
		a.ext().Backdrop = ref
	} else {
		a.ext().Filter = ref
	}
}

// amount reads a number or a percentage, as a number.
func amount(r *reader, l *lengths) (float64, bool) {
	if t := r.peek(); t != nil && t.Kind == css.Percentage {
		r.i++
		return t.Num / 100, true
	}
	return l.number(r)
}

// dropShadow reads drop-shadow()'s color and two or three lengths, in
// either order. As in Blink, the blur length is the standard deviation.
func (a *applier) dropShadow(r *reader, l *lengths, op *FilterOp) bool {
	haveC, nv := false, 0
	var v [3]float32
	for !r.done() {
		if !haveC {
			if c, current, ok := l.color(r); ok {
				if !current {
					op.Color = c
				}
				haveC = true
				continue
			}
		}
		if nv > 0 {
			return false
		}
		for nv < 3 {
			x, pct, ok := l.length(r)
			if !ok {
				break
			}
			if pct || nv == 2 && x < 0 {
				return false
			}
			v[nv] = x
			nv++
		}
		if nv < 2 {
			return false
		}
	}
	if nv < 2 {
		return false
	}
	op.X, op.Y, op.A = v[0], v[1], v[2]
	return true
}
