package pdf

import (
	"os"
	"testing"
)

// TestJPX draws JPEG 2000 images as Chrome 143's viewer does: lossless
// and 9/7 RGB and gray, sYCC 4:2:0 chroma with no ColorSpace, a JP2 with
// no ColorSpace, 16-bit samples, an Indexed image, an RGB image with its
// alpha as soft mask (SMaskInData 1) and an inverting Decode, each at a
// device pixel a sample so that only decoding and color conversion show.
func TestJPX(t *testing.T) {
	b, err := os.ReadFile("testdata/jpx.pdf")
	if err != nil {
		t.Fatal(err)
	}
	img := render(t, b, 0, 96.0/72)
	if out := os.Getenv("ZZ_OUT"); out != "" {
		writePNG(out+"jpx.pdf.png", img)
	}
	near, far := chromeDiff(t, img, "chrome-jpx.png")
	t.Logf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off", 100*near, 100*far)
	if near < 0.999 || far > 0 {
		t.Errorf("%.1f%% within 8 levels of Chrome's, %.2f%% more than 64 off: want 99.9%% and none", 100*near, 100*far)
	}
}
