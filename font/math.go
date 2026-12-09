package font

// The OpenType MATH table, read in place as HarfBuzz reads it for Blink:
// its constants, italics corrections, and the size variants and glyph
// assemblies operators stretch with. Values come scaled as HarfBuzz scales
// them for a font of size px, in 16.16 fixed point, and are returned as the
// floats Blink converts them to. Device tables are not applied: Blink gives
// HarfBuzz no pixels per em.

// Math constants, in the MATH table's order.
const (
	MathScriptPercentScaleDown = iota
	MathScriptScriptPercentScaleDown
	MathDelimitedSubFormulaMinHeight
	MathDisplayOperatorMinHeight
	MathLeading
	MathAxisHeight
	MathAccentBaseHeight
	MathFlattenedAccentBaseHeight
	MathSubscriptShiftDown
	MathSubscriptTopMax
	MathSubscriptBaselineDropMin
	MathSuperscriptShiftUp
	MathSuperscriptShiftUpCramped
	MathSuperscriptBottomMin
	MathSuperscriptBaselineDropMax
	MathSubSuperscriptGapMin
	MathSuperscriptBottomMaxWithSubscript
	MathSpaceAfterScript
	MathUpperLimitGapMin
	MathUpperLimitBaselineRiseMin
	MathLowerLimitGapMin
	MathLowerLimitBaselineDropMin
	MathStackTopShiftUp
	MathStackTopDisplayStyleShiftUp
	MathStackBottomShiftDown
	MathStackBottomDisplayStyleShiftDown
	MathStackGapMin
	MathStackDisplayStyleGapMin
	MathStretchStackTopShiftUp
	MathStretchStackBottomShiftDown
	MathStretchStackGapAboveMin
	MathStretchStackGapBelowMin
	MathFractionNumeratorShiftUp
	MathFractionNumeratorDisplayStyleShiftUp
	MathFractionDenominatorShiftDown
	MathFractionDenominatorDisplayStyleShiftDown
	MathFractionNumeratorGapMin
	MathFractionNumDisplayStyleGapMin
	MathFractionRuleThickness
	MathFractionDenominatorGapMin
	MathFractionDenomDisplayStyleGapMin
	MathSkewedFractionHorizontalGap
	MathSkewedFractionVerticalGap
	MathOverbarVerticalGap
	MathOverbarRuleThickness
	MathOverbarExtraAscender
	MathUnderbarVerticalGap
	MathUnderbarRuleThickness
	MathUnderbarExtraDescender
	MathRadicalVerticalGap
	MathRadicalDisplayStyleVerticalGap
	MathRadicalRuleThickness
	MathRadicalExtraAscender
	MathRadicalKernBeforeDegree
	MathRadicalKernAfterDegree
	MathRadicalDegreeBottomRaisePercent
	mathConstants
)

// HasMath reports whether the font has a MATH table.
func (f *Font) HasMath() bool { return len(f.math) >= 10 }

// hbScale matches HarfBuzz's scale for a font of size px, in 16.16 fixed point.
func hbScale(px float32) int64 { return int64(int32(px * 65536)) }

// emMult is v in font units scaled as HarfBuzz scales it at scale, then
// as a float.
func (f *Font) emMult(v int, px float32) float32 {
	upem := int64(f.UnitsPerEm)
	if upem <= 0 {
		return 0
	}
	scale := hbScale(px)
	var mult int64
	if scale < 0 {
		mult = -((-scale << 16) / upem)
	} else {
		mult = (scale << 16) / upem
	}
	return float32(int32((int64(v)*mult+32768)>>16)) / 65536
}

func i16(b []byte, off int) int { return int(int16(u16(b, off))) }

// MathConstant is constant c for a font of size px: a fraction for the
// percentages, a length otherwise; ok is false without a MATH table.
func (f *Font) MathConstant(c int, px float32) (v float32, ok bool) {
	if !f.HasMath() || c < 0 || c >= mathConstants {
		return 0, false
	}
	t := sub(f.math, u16(f.math, 4))
	switch {
	case c <= MathScriptScriptPercentScaleDown:
		return float32(i16(t, 2*c)) / 100, true
	case c <= MathDisplayOperatorMinHeight:
		return f.emMult(u16(t, 2*c), px), true
	case c == MathRadicalDegreeBottomRaisePercent:
		return float32(i16(t, 8+4*(c-4))) / 100, true
	}
	return f.emMult(i16(t, 8+4*(c-4)), px), true
}

// MathItalicCorrection is glyph g's italics correction at size px, or 0.
func (f *Font) MathItalicCorrection(g uint16, px float32) float32 {
	if !f.HasMath() {
		return 0
	}
	info := sub(f.math, u16(f.math, 6))
	ic := sub(info, u16(info, 0))
	i := coverage(sub(ic, u16(ic, 0)), int(g))
	if i < 0 || i >= u16(ic, 2) {
		return 0
	}
	return f.emMult(i16(ic, 4+4*i), px)
}

// construction is the MathGlyphConstruction of g along the vertical or
// horizontal axis, or nil.
func (f *Font) construction(g uint16, vertical bool) []byte {
	if !f.HasMath() {
		return nil
	}
	v := sub(f.math, u16(f.math, 8))
	cov, count, first := u16(v, 2), u16(v, 6), 10
	if !vertical {
		cov, count, first = u16(v, 4), u16(v, 8), 10+2*u16(v, 6)
	}
	i := coverage(sub(v, cov), int(g))
	if i < 0 || i >= count {
		return nil
	}
	return sub(v, u16(v, first+2*i))
}

// MathVariants are g's size variants along the axis, smallest first, g's
// own first among them as Blink lists it.
func (f *Font) MathVariants(g uint16, vertical bool, dst []uint16) []uint16 {
	dst = append(dst, g)
	c := f.construction(g, vertical)
	for i := range min(u16(c, 2), maxMathRecords) {
		dst = append(dst, uint16(u16(c, 4+4*i)))
	}
	return dst
}

// maxMathRecords is how many variants or parts Blink takes at most.
const maxMathRecords = 20

// MathPart is a glyph of an assembly, its lengths at the size asked for.
type MathPart struct {
	Glyph                                     uint16
	Extender                                  bool
	StartConnector, EndConnector, FullAdvance float32
}

// MathAssembly is g's glyph assembly along the axis at size px, appended
// to dst, with its italics correction; none if g has no assembly.
func (f *Font) MathAssembly(g uint16, vertical bool, px float32, dst []MathPart) ([]MathPart, float32) {
	c := f.construction(g, vertical)
	a := sub(c, u16(c, 0))
	if a == nil {
		return dst, 0
	}
	for i := range min(u16(a, 4), maxMathRecords) {
		p := 6 + 10*i
		dst = append(dst, MathPart{Glyph: uint16(u16(a, p)), Extender: u16(a, p+8)&1 != 0,
			StartConnector: f.emMult(u16(a, p+2), px), EndConnector: f.emMult(u16(a, p+4), px),
			FullAdvance: f.emMult(u16(a, p+6), px)})
	}
	return dst, f.emMult(i16(a, 0), px)
}

// MathMinConnectorOverlap is the MATH table's least overlap of assembly
// parts at size px.
func (f *Font) MathMinConnectorOverlap(px float32) float32 {
	if !f.HasMath() {
		return 0
	}
	v := sub(f.math, u16(f.math, 8))
	return f.emMult(u16(v, 0), px)
}
