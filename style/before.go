package style

import (
	"math"
	"strconv"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/pagemem"
)

// textSnap is the value of text, a computed value.
func (c *computer) textSnap(text []byte) snap {
	out := pagemem.NewVec[css.Token](c.scratch, 8)
	css.Tokenize(c.scratch, c.scratch.Bytes(text), uint32(len(text)), &out)
	return makeSnap(c.mem, trimTokens(out.Slice()))
}

// computedText appends to b the value of prop that computed style s,
// with Ext x, has, as a transition starts from it: lengths in px,
// percentages and calc() of both kept, for the properties a transition
// most often runs on. It is false where s has a keyword that does not
// blend, as auto, or a value it does not keep in a form that does. A
// transform list is written in the functions of cur, the value it
// changes to, when it is one of those functions.
func computedText(b []byte, s *Style, x *Ext, prop Prop, cur *snap) ([]byte, bool) {
	switch {
	case prop == pOpacity:
		return strconv.AppendFloat(b, float64(s.Opacity), 'g', -1, 32), true
	case prop == pColor:
		return rgbaText(b, s.Color), true
	case prop == pBackgroundColor:
		return rgbaText(b, s.Background), true
	case prop >= pBorderTopColor && prop <= pBorderLeftColor:
		if v := s.BorderColor[prop-pBorderTopColor]; v != 0 {
			return rgbaText(b, v), true
		}
		return rgbaText(b, s.Color), true
	case prop == pOutlineColor:
		if x.OutlineColor != 0 {
			return rgbaText(b, x.OutlineColor), true
		}
		return rgbaText(b, s.Color), true
	case prop == pZIndex:
		if s.Flags&ZAuto != 0 {
			return nil, false
		}
		return strconv.AppendInt(b, int64(s.ZIndex), 10), true
	case prop == pTransform:
		return transformText(b, x, cur)
	case prop == pTranslate:
		if x.Transform&TransformMove == 0 {
			return append(b, noneBytes...), true
		}
		if x.MoveProg != [2]pagemem.Ref{} {
			return nil, false
		}
		b = lenText(b, x.Move[0], x.MovePct[0])
		if x.Move[1] != 0 || x.MovePct[1] != 0 || x.MoveZ != 0 {
			b = lenText(append(b, ' '), x.Move[1], x.MovePct[1])
		}
		if x.MoveZ != 0 {
			b = lenText(append(b, ' '), x.MoveZ, 0)
		}
		return b, true
	case prop == pRotate:
		if x.Transform&TransformRotate == 0 {
			return append(b, noneBytes...), true
		}
		if x.RotAxis != [3]float32{} {
			return nil, false
		}
		return append(strconv.AppendFloat(b, float64(x.Rotate), 'g', -1, 32), "deg"...), true
	case prop == pScale:
		if x.Transform&TransformScale == 0 {
			return append(b, noneBytes...), true
		}
		b = strconv.AppendFloat(b, float64(x.Scale[0]), 'g', -1, 32)
		if x.Scale[1] != x.Scale[0] || x.ScaleZ != 1 {
			b = strconv.AppendFloat(append(b, ' '), float64(x.Scale[1]), 'g', -1, 32)
		}
		if x.ScaleZ != 1 {
			b = strconv.AppendFloat(append(b, ' '), float64(x.ScaleZ), 'g', -1, 32)
		}
		return b, true
	case prop >= pBorderTopLeftRadius && prop <= pBorderBottomLeftRadius:
		i := prop - pBorderTopLeftRadius
		r, pct := x.Radius[i], x.RadiusPct[i]
		b = lenText(b, r[0], pct[0])
		if r[1] != r[0] || pct[1] != pct[0] {
			b = lenText(append(b, ' '), r[1], pct[1])
		}
		return b, true
	case prop == pFontSize:
		return lenText(b, s.Size, 0), true
	case prop == pLetterSpacing:
		return lenText(b, s.LetterSpacing, 0), true
	case prop == pWordSpacing:
		return lenText(b, s.WordSpacing, 0), true
	case prop == pTextIndent:
		return lenText(b, s.TextIndent, s.IndentPct), true
	case prop == pOutlineWidth:
		if x.OutlineStyle == BorderNone {
			return lenText(b, 0, 0), true
		}
		return lenText(b, x.OutlineWidth, 0), true
	case prop == pOutlineOffset:
		return lenText(b, x.OutlineOffset, 0), true
	case prop == pLineHeight:
		switch {
		case s.LineHeight == 0:
			return nil, false
		case s.Flags&LineHeightPx != 0:
			return lenText(b, s.LineHeight, 0), true
		}
		return strconv.AppendFloat(b, float64(s.LineHeight), 'g', -1, 32), true
	case prop >= pBorderTopWidth && prop <= pBorderLeftWidth:
		side := prop - pBorderTopWidth
		if st := s.SideStyle[side]; st == BorderNone || st == BorderHidden {
			return lenText(b, 0, 0), true
		}
		return lenText(b, s.Border[side], 0), true
	case prop == pRowGap, prop == pColumnGap:
		i, v, pct := 1, x.RowGap, s.Flex&FlexPctRowGap != 0
		if prop == pColumnGap {
			i, v, pct = 0, x.ColumnGap, s.Flex&FlexPctColumnGap != 0
		}
		if !x.GapSet[i] {
			return nil, false
		}
		if pct {
			return lenText(b, 0, v), true
		}
		return lenText(b, v, 0), true
	}
	px, pct, ok := lengthOf(s, x, prop)
	if !ok {
		return nil, false
	}
	return lenText(b, px, pct), true
}

// lengthOf is the length-percentage computed style s has for a size,
// margin, padding, inset or flex-basis, px plus pct percent.
func lengthOf(s *Style, x *Ext, prop Prop) (px, pct float32, ok bool) {
	var slot int
	var v float32
	var pctFlag uint32
	switch {
	case prop >= pWidth && prop <= pMaxHeight:
		slot = SlotWidth + int(prop-pWidth)
		if x.SizeFn[slot] != 0 || x.SizeKw[slot] != 0 {
			return 0, 0, false
		}
		switch prop {
		case pWidth:
			v, pctFlag = s.Width, PctWidth
			if s.Flags&FitContent != 0 {
				return 0, 0, false
			}
		case pHeight:
			v, pctFlag = s.Height, PctHeight
			if x.FitHeight {
				return 0, 0, false
			}
		case pMinWidth:
			v, pctFlag = s.MinWidth, PctMinWidth
			if s.Flags&AutoMinWidth != 0 {
				return 0, 0, false
			}
		case pMaxWidth:
			v, pctFlag = s.MaxWidth, PctMaxWidth
		case pMinHeight:
			v = s.MinHeight
			if s.Flags&AutoMinHeight != 0 {
				return 0, 0, false
			}
		case pMaxHeight:
			v = s.MaxHeight
		}
	case prop >= pMarginTop && prop <= pMarginLeft:
		side := int(prop - pMarginTop)
		slot, v = SlotMargin+side, s.Margin[side]
		if s.Flags&[4]uint32{AutoMarginTop, AutoRight, AutoMarginBottom, AutoLeft}[side] != 0 {
			return 0, 0, false
		}
	case prop >= pPaddingTop && prop <= pPaddingLeft:
		side := int(prop - pPaddingTop)
		slot, v = SlotPad+side, s.Pad[side]
	case prop >= pTop && prop <= pLeft:
		side := int(prop - pTop)
		slot, v, pctFlag = SlotInset+side, s.Inset[side], uint32(PctTop)<<side
		if s.Flags&(uint32(AutoTop)<<side) != 0 {
			return 0, 0, false
		}
	case prop == pFlexBasis:
		slot, v = SlotBasis, x.Basis
		if s.Flex&FlexPctBasis != 0 {
			return 0, v, v >= 0
		}
	default:
		return 0, 0, false
	}
	if x.CalcSet&(1<<slot) != 0 {
		if x.Prog[slot] != 0 {
			return 0, 0, false
		}
		return x.Calc[slot][0], x.Calc[slot][1], true
	}
	if (prop >= pWidth && prop <= pMaxHeight || prop == pFlexBasis) && v < 0 {
		return 0, 0, false
	}
	if pctFlag != 0 && s.Flags&pctFlag != 0 {
		return 0, v, true
	}
	return v, 0, true
}

// lenText appends px plus pct percent as Chrome serializes it.
func lenText(b []byte, px, pct float32) []byte {
	num := func(b []byte, v float32) []byte { return strconv.AppendFloat(b, float64(v), 'g', -1, 32) }
	switch {
	case pct == 0:
		return append(num(b, px), "px"...)
	case px == 0:
		return append(num(b, pct), '%')
	}
	b = append(num(append(b, "calc("...), pct), "% + "...)
	return append(num(b, px), "px)"...)
}

// transformText is a transform list that does what x's does: none, or,
// for one that only moves, scales or rotates in the plane, or moves then
// scales, the functions of cur that do it, else translate(), scale() or
// rotate().
func transformText(b []byte, x *Ext, cur *snap) ([]byte, bool) {
	if x.Transform&TransformFn == 0 {
		return append(b, noneBytes...), true
	}
	if x.T3 != 0 || x.ListProg[0].Prog != 0 || x.ListProg[1].Prog != 0 || x.TE[1] != 0 || x.TE[2] != 0 || x.TF[1] != 0 || x.TF[2] != 0 {
		return nil, false
	}
	// fns are cur's functions, with their numbers of arguments.
	var fns [2]fnShape
	n, depth := 0, 0
	for _, t := range cur.toks {
		switch {
		case t.Kind == css.Function:
			if depth == 0 && n < len(fns) {
				fns[n] = fnShape{cur.text[t.Ref : t.Ref+t.Len], 1}
			}
			if depth++; depth == 1 {
				n++
			}
		case t.Kind == css.LParen:
			depth++
		case t.Kind == css.RParen:
			depth--
		case t.Kind == css.Comma && depth == 1 && n <= len(fns):
			fns[n-1].args++
		}
	}
	l, e, f := x.Linear, x.TE[0], x.TF[0]
	diagonal := l[1] == 0 && l[2] == 0
	moves := l == [4]float64{1, 0, 0, 1}
	scales := diagonal && e == 0 && f == 0
	turns := e == 0 && f == 0 && math.Abs(l[0]-l[3]) < 1e-6 && math.Abs(l[1]+l[2]) < 1e-6 &&
		math.Abs(float64(l[0]*l[0])+float64(l[1]*l[1])-1) < 1e-5
	ok, at := false, len(b)
	switch fn := fns[0]; {
	case n == 2 && diagonal && isScale(fns[1].name):
		if b, ok = moveText(b, fn, e, f); ok {
			b, ok = scaleText(append(b, ' '), fns[1], float32(l[0]), float32(l[3]))
		}
	case n > 1:
	case scales && isScale(fn.name):
		b, ok = scaleText(b, fn, float32(l[0]), float32(l[3]))
	case turns && equalFold(fn.name, "rotate"):
		b, ok = rotateText(b, l), true
	case moves:
		if b, ok = moveText(b, fn, e, f); !ok {
			b, ok = moveText(b[:at], fnShape{}, e, f)
		}
	case scales:
		b, ok = scaleText(b, fnShape{}, float32(l[0]), float32(l[3]))
	case turns:
		b, ok = rotateText(b, l), true
	case diagonal && n == 0:
		b, _ = moveText(b, fnShape{}, e, f)
		b, ok = scaleText(append(b, ' '), fnShape{}, float32(l[0]), float32(l[3]))
	}
	return b, ok
}

type fnShape struct {
	name []byte
	args int
}

func isScale(fn []byte) bool {
	return equalFold(fn, "scale") || equalFold(fn, "scalex") || equalFold(fn, "scaley")
}

// moveText appends function fn moving by e, f, translate() if it has no
// name.
func moveText(b []byte, fn fnShape, e, f float32) ([]byte, bool) {
	switch name := fn.name; {
	case fn.args == 1 && f == 0 && equalFold(name, "translate"):
		b = lenText(append(b, "translate("...), e, 0)
	case name == nil || equalFold(name, "translate"):
		b = lenText(append(lenText(append(b, "translate("...), e, 0), ", "...), f, 0)
	case equalFold(name, "translatex") && f == 0:
		b = lenText(append(b, "translateX("...), e, 0)
	case equalFold(name, "translatey") && e == 0:
		b = lenText(append(b, "translateY("...), f, 0)
	default:
		return b, false
	}
	return append(b, ')'), true
}

// scaleText appends function fn scaling by sx, sy, scale() if it has no
// name.
func scaleText(b []byte, fn fnShape, sx, sy float32) ([]byte, bool) {
	num := func(b []byte, v float32) []byte { return strconv.AppendFloat(b, float64(v), 'g', -1, 32) }
	switch name := fn.name; {
	case fn.args == 1 && sx == sy && equalFold(name, "scale"):
		b = num(append(b, "scale("...), sx)
	case name == nil || equalFold(name, "scale"):
		b = num(append(num(append(b, "scale("...), sx), ", "...), sy)
	case equalFold(name, "scalex") && sy == 1:
		b = num(append(b, "scaleX("...), sx)
	case equalFold(name, "scaley") && sx == 1:
		b = num(append(b, "scaleY("...), sy)
	default:
		return b, false
	}
	return append(b, ')'), true
}

// rotateText appends the rotate() of rotation matrix l.
func rotateText(b []byte, l [4]float64) []byte {
	deg := math.Atan2(l[1], l[0]) * 180 / math.Pi
	return append(strconv.AppendFloat(append(b, "rotate("...), math.Round(deg*1e4)/1e4, 'g', -1, 64), "deg)"...)
}

func rgbaText(b []byte, v uint32) []byte {
	b = append(b, "rgba("...)
	for i := range 3 {
		b = strconv.AppendUint(b, uint64(v>>(8*i)&0xff), 10)
		b = append(b, ", "...)
	}
	b = strconv.AppendFloat(b, float64(v>>24)/255, 'g', -1, 64)
	return append(b, ')')
}
