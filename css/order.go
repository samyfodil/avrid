package css

import (
	"bytes"
	"slices"
)

// Shape is what of a sheet orders by the place of its source among the
// others' besides its rules: the cascade layers its sources name, and
// its @font-face, @keyframes, @property, @counter-style and
// @font-palette-values rules.
type Shape struct {
	layerUse, layers, fonts, keyframes, properties, counters, palettes int
}

// Shape is s's Shape.
func (s *Sheet) Shape() Shape {
	return Shape{s.layerUse, s.Layers.Len(), s.Fonts.Len(), s.Keyframes.Len(), s.Properties.Len(), s.Counters.Len(), s.Palettes.Len()}
}

// Unordered reports whether the sources added to s since it had shape
// was may come before the others in source order as well as after:
// they name no cascade layer, and no font family, keyframes, custom
// property or counter style the sources before named, whose rules
// they would then precede rather than follow.
func (s *Sheet) Unordered(was Shape) bool {
	return s.layerUse == was.layerUse && s.unorderedNames(was)
}

// UnorderedIn is Unordered but lets the sources added name the cascade
// layers in reports true of, which their caller knows were named before
// the place of the sources, as long as they declare no layer.
func (s *Sheet) UnorderedIn(was Shape, in func(layer uint32) bool) bool {
	if s.Layers.Len() != was.layers {
		return false
	}
	if s.layerUse != was.layerUse {
		ls := s.Layers.Slice()
		for i := 1; i < len(ls); i++ {
			if int(ls[i].use) > was.layerUse && !in(uint32(i)) {
				return false
			}
		}
	}
	return s.unorderedNames(was)
}

// unorderedNames is Unordered but for cascade layers.
func (s *Sheet) unorderedNames(was Shape) bool {
	ks := s.Keyframes.Slice()
	for i := was.keyframes; i < len(ks); i++ {
		for j := range was.keyframes {
			if ks[j].Hash == ks[i].Hash {
				return false
			}
		}
	}
	ps := s.Properties.Slice()
	for i := was.properties; i < len(ps); i++ {
		for j := range was.properties {
			if ps[j].Hash == ps[i].Hash {
				return false
			}
		}
	}
	return !s.valuesMet(func(i int) Value { return s.Fonts.At(i).Family }, was.fonts, s.Fonts.Len()) &&
		!s.valuesMet(func(i int) Value { return s.Counters.At(i).Name }, was.counters, s.Counters.Len()) &&
		!s.valuesMet(func(i int) Value { return s.Palettes.At(i).Name }, was.palettes, s.Palettes.Len())
}

// valuesMet reports whether any of the values v gives from index was on
// names, by its tokens' text in lower case, one of those before.
func (s *Sheet) valuesMet(v func(int) Value, was, n int) bool {
	if was == n {
		return false
	}
	var names [][]byte
	for i := range was {
		names = append(names, s.valueName(v(i)))
	}
	for i := was; i < n; i++ {
		if slices.ContainsFunc(names, func(b []byte) bool { return bytes.Equal(b, s.valueName(v(i))) }) {
			return true
		}
	}
	return false
}

func (s *Sheet) valueName(v Value) []byte {
	var b []byte
	for _, t := range s.Tokens(v) {
		switch t.Kind {
		case Ident, String:
			b = append(b, bytes.ToLower(s.Mem.Slice(t.Ref, t.Len))...)
		case Whitespace:
			continue
		default:
			b = append(b, byte(t.Kind), byte(t.Ref))
		}
		b = append(b, ' ')
	}
	return b
}
