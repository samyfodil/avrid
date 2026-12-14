package style

import "testing"

// skcmsInvert gives back the inverse of the sRGB transfer function Skia's
// sRGB color space holds.
func TestSkcmsInvert(t *testing.T) {
	if got := skcmsInvert(&tfSRGB); got != tfSRGBInv {
		t.Errorf("inverse %v, Skia's %v", got, tfSRGBInv)
	}
}
