package kern

// lcdAsm and glyphAsm select BlendLCD's and BlendGlyph's kernels, which
// gather with AVX2.
var (
	lcdAsm   = avx2
	glyphAsm = avx2
)

const (
	lcdBlock   = 8
	glyphBlock = 8

	lcdScaleAsm = true
)
