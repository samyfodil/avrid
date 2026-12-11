package layout

import "github.com/samyfodil/avrid/style"

// variantFeatures are the OpenType features of the keywords of
// style.VariantProps, by property, group and keyword; 0 for none.
var variantFeatures = [len(style.VariantProps)][][]uint32{
	{{ot("lnum"), ot("onum")}, {ot("pnum"), ot("tnum")}, {ot("frac"), ot("afrc")}, {ot("ordn")}, {ot("zero")}},
	{{ot("jp78"), ot("jp83"), ot("jp90"), ot("jp04"), ot("smpl"), ot("trad")}, {ot("fwid"), ot("pwid")}, {ot("ruby")}},
	{{ot("hist")}},
	{{ot("subs"), ot("sups")}},
	{{0, 0, 0}},
}

const (
	variantNumeric = iota
	variantEastAsian
	variantAlternates
	variantPosition
)

func ot(t string) uint32 { return uint32(t[0])<<24 | uint32(t[1])<<16 | uint32(t[2])<<8 | uint32(t[3]) }

// fontFeatures are the features style s turns on or off besides the
// caps, kerning and common ligatures, as font.ShapeOptions.Features has
// them, in Blink's order: the alternates, the discretionary and historical
// ligatures unless letters are spaced, the contextual alternates, the east
// asian and numeric forms, font-feature-settings, then the position.
func (e *engine) fontFeatures(s *style.Style) string {
	if !s.FontFeat {
		return ""
	}
	p := &s.X(e.mem).Paint
	b := e.featBuf[:0]
	add := func(t, v uint32) {
		b = append(b, byte(t>>24), byte(t>>16), byte(t>>8), byte(t), byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
	}
	variant := func(i int) {
		for g, fs := range variantFeatures[i] {
			shift, mask := style.VariantBits(i, g)
			if k := p.Variants & mask >> shift; k != 0 && fs[k-1] != 0 {
				add(fs[k-1], 1)
			}
		}
	}
	variant(variantAlternates)
	if s.LetterSpacing == 0 {
		if p.Ligatures>>2&3 == style.LigOn {
			add(ot("dlig"), 1)
		}
		if p.Ligatures>>4&3 == style.LigOn {
			add(ot("hlig"), 1)
		}
	}
	if p.Ligatures>>6&3 == style.LigOff {
		add(ot("calt"), 0)
	}
	variant(variantEastAsian)
	variant(variantNumeric)
	for _, f := range style.FontFeatures(e.mem, p.Features) {
		add(f.Tag, uint32(f.Value))
	}
	variant(variantPosition)
	e.featBuf = b
	if string(b) != e.featStr {
		e.featStr = string(b)
	}
	return e.featStr
}
