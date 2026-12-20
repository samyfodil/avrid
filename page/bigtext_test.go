package page

import "testing"

// TestBigTextChrome draws text over 48px, which Skia draws grayscale
// where it draws smaller text with LCD coverage, against Chrome 143's
// screenshot: plain, colored, in an opacity layer, under a scale that
// takes 40px over 48 and with a blurred shadow.
func TestBigTextChrome(t *testing.T) { shapesChrome(t, "bigtext") }
