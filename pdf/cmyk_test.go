package pdf

import "testing"

// TestAdobeCMYK checks colors against kCMYK in PDFium's
// core/fxge/dib/cfx_cmyk_to_srgb.cpp.
func TestAdobeCMYK(t *testing.T) {
	for _, c := range []struct{ c, m, y, k, r, g, b uint8 }{
		{0, 0, 0, 0, 255, 255, 255},
		// Multiples of 32 fall on the grid: the table's colors.
		{0, 0, 0, 32, 225, 226, 228},
		{0, 0, 0, 224, 69, 70, 71},
		{0, 0, 32, 0, 255, 253, 229},
		{0, 0, 32, 64, 200, 199, 182},
	} {
		r, g, b := adobeCMYK(c.c, c.m, c.y, c.k)
		if r != c.r || g != c.g || b != c.b {
			t.Errorf("adobeCMYK(%d,%d,%d,%d) = %d,%d,%d, want %d,%d,%d", c.c, c.m, c.y, c.k, r, g, b, c.r, c.g, c.b)
		}
	}
}
