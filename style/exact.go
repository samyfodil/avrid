package style

import (
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"github.com/samyfodil/avrid/pagemem"
)

// The properties whose colors a style keeps as they were given, other
// than as legacy sRGB colors, for getComputedStyle: an ExactColor's Prop.
const (
	ExactText = iota + 1
	ExactBackground
	ExactBorderTop // then right, bottom and left
	ExactBorderRight
	ExactBorderBottom
	ExactBorderLeft
	ExactOutline
	ExactDeco
	ExactCaret
	ExactStop
	ExactFlood
	ExactLighting
)

// ExactColor is a color property Prop was given in a space other than
// legacy sRGB, as Blink keeps it: its space, parameters and alpha, and
// in None a bit for each of them that is none, alpha's 8.
type ExactColor struct {
	Prop, Space, None uint8
	P                 [3]float32
	A                 float32
}

// maxExact is how many exact colors a style keeps.
const maxExact = 12

// ExactColor is the exact color property prop of the style with Ext x
// has, if it has one.
func (x *Ext) ExactColor(m *pagemem.Memory, prop uint8) (ExactColor, bool) {
	if x.Exact == 0 {
		return ExactColor{}, false
	}
	for _, e := range exactList(m, x.Exact) {
		if e.Prop == prop {
			return e, true
		}
	}
	return ExactColor{}, false
}

func exactList(m *pagemem.Memory, r pagemem.Ref) []ExactColor {
	return unsafe.Slice((*ExactColor)(m.Ptr(r+4)), m.U32(r))
}

// internExact stores list in the arena, once for each distinct list.
func (c *computer) internExact(list []ExactColor) pagemem.Ref {
	m := c.arena.Memory()
	for _, r := range c.exacts.Slice() {
		if slices.Equal(exactList(m, r), list) {
			return r
		}
	}
	r := c.arena.Alloc(4+uint32(len(list))*uint32(unsafe.Sizeof(ExactColor{})), 4)
	m.SetU32(r, uint32(len(list)))
	copy(exactList(m, r), list)
	if c.exacts.Cap() == 0 {
		c.exacts = pagemem.NewVec[pagemem.Ref](c.tabs, 8)
	}
	c.exacts.Push(r)
	return r
}

// CSS serializes e as Blink's Color::SerializeAsCSSColor does.
func (e ExactColor) CSS() string {
	var b strings.Builder
	switch e.Space {
	case SpaceLab:
		b.WriteString("lab(")
	case SpaceLch:
		b.WriteString("lch(")
	case SpaceOklab:
		b.WriteString("oklab(")
	case SpaceOklch:
		b.WriteString("oklch(")
	default:
		b.WriteString("color(")
		b.WriteString(exactSpaceName(e.Space))
		b.WriteByte(' ')
	}
	for i, v := range e.P {
		if i > 0 {
			b.WriteByte(' ')
		}
		if e.None>>i&1 != 0 {
			b.WriteString("none")
		} else {
			b.WriteString(blinkNumber(v))
		}
	}
	switch {
	case e.None&8 != 0:
		b.WriteString(" / none")
	case e.A != e.A:
		b.WriteString(" / NaN")
	case e.A != 1:
		b.WriteString(" / ")
		b.WriteString(blinkNumber(e.A))
	}
	b.WriteByte(')')
	return b.String()
}

func exactSpaceName(sp uint8) string {
	switch sp {
	case SpaceSRGBLinear:
		return "srgb-linear"
	case SpaceDisplayP3:
		return "display-p3"
	case SpaceA98RGB:
		return "a98-rgb"
	case SpaceProPhotoRGB:
		return "prophoto-rgb"
	case SpaceRec2020:
		return "rec2020"
	case SpaceXYZD50:
		return "xyz-d50"
	case SpaceXYZD65:
		return "xyz-d65"
	}
	return "srgb"
}

// blinkNumber is v to six significant digits, as WTF's AppendNumber
// writes a float: in ECMAScript's toPrecision form, an exponent below -6
// or from 6 written as one, keeping the trailing zeros, and no trailing
// zeros otherwise.
func blinkNumber(v float32) string {
	f := float64(v)
	switch {
	case f == 0:
		return "0"
	case f != f:
		return "calc(NaN)"
	}
	s := strconv.FormatFloat(f, 'e', 5, 64)
	k := strings.IndexByte(s, 'e')
	exp, _ := strconv.Atoi(s[k+1:])
	if exp < -6 || exp >= 6 {
		sign := "+"
		if exp < 0 {
			sign, exp = "-", -exp
		}
		return s[:k] + "e" + sign + strconv.Itoa(exp)
	}
	s = strconv.FormatFloat(f, 'f', 5-exp, 64)
	if strings.IndexByte(s, '.') >= 0 {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// took is the exact color of the color the applier read last, if it was
// given other than as a legacy sRGB one; currentColor's if current.
func (a *applier) took(current bool) (ExactColor, bool) {
	if current {
		return a.exactOf(ExactText)
	}
	if a.last == nil {
		return ExactColor{}, false
	}
	x := *a.last
	if x.src.space == 0 || x.src.space == SpaceSRGB {
		return ExactColor{}, false
	}
	return ExactColor{Space: x.src.space, None: x.none, P: x.src.p, A: float32(x.v[3] / 255)}, true
}

// noteExact keeps for property prop the exact color the applier read
// last, or currentColor's if current, or drops prop's.
func (a *applier) noteExact(prop uint8, current bool) {
	e, ok := a.took(current)
	a.putExact(prop, e, ok)
}

func (a *applier) exactOf(prop uint8) (ExactColor, bool) {
	for _, e := range a.exacts[:a.nexact] {
		if e.Prop == prop {
			return e, true
		}
	}
	return ExactColor{}, false
}

// putExact sets prop's exact color to e if ok, or drops it, keeping the
// list in the order of Prop.
func (a *applier) putExact(prop uint8, e ExactColor, ok bool) {
	list := a.exacts[:a.nexact]
	i, found := slices.BinarySearchFunc(list, prop, func(e ExactColor, p uint8) int { return int(e.Prop) - int(p) })
	switch {
	case ok && found:
		e.Prop = prop
		list[i] = e
	case ok && a.nexact < maxExact:
		e.Prop = prop
		copy(a.exacts[i+1:a.nexact+1], list[i:])
		a.exacts[i] = e
		a.nexact++
	case !ok && found:
		copy(a.exacts[i:], a.exacts[i+1:a.nexact])
		a.nexact--
	}
}

// exactProp is the exact color property longhand p sets, or 0.
func exactProp(p Prop) uint8 {
	switch {
	case p == pColor:
		return ExactText
	case p == pBackgroundColor:
		return ExactBackground
	case p >= pBorderTopColor && p <= pBorderLeftColor:
		return ExactBorderTop + uint8(p-pBorderTopColor)
	case p == pOutlineColor:
		return ExactOutline
	case p == pTextDecorationColor:
		return ExactDeco
	case p == pCaretColor:
		return ExactCaret
	case p == pStopColor:
		return ExactStop
	case p == pFloodColor:
		return ExactFlood
	case p == pLightingColor:
		return ExactLighting
	}
	return 0
}

// inheritExact starts the applier's exact colors with those of the
// inherited properties of the parent's Ext px.
func (a *applier) inheritExact(m *pagemem.Memory, px *Ext) {
	a.nexact = 0
	if px.Exact == 0 {
		return
	}
	for _, e := range exactList(m, px.Exact) {
		if e.Prop == ExactText || e.Prop == ExactCaret {
			a.putExact(e.Prop, e, true)
		}
	}
	a.parentText, a.parentTextOK = a.exactOf(ExactText)
}
