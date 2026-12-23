package window

import (
	"bytes"
	"image"
	"testing"
)

// TestIconImageRows checks that an icon cut from a larger image comes out
// with its rows next to each other, as the backends read it.
func TestIconImageRows(t *testing.T) {
	big := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			copy(big.Pix[big.PixOffset(x, y):], []byte{uint8(x), uint8(y), 7, 255})
		}
	}
	for _, r := range []image.Rectangle{image.Rect(0, 0, 128, 128), image.Rect(64, 32, 192, 160)} {
		n := iconImage(big.SubImage(r))
		if n.Rect != image.Rect(0, 0, 128, 128) || n.Stride != 4*128 || len(n.Pix) != 4*128*128 {
			t.Fatalf("%v: %v, stride %d, %d bytes", r, n.Rect, n.Stride, len(n.Pix))
		}
		for y := range 128 {
			want := big.Pix[big.PixOffset(r.Min.X, r.Min.Y+y):][:4*128]
			if !bytes.Equal(n.Pix[4*128*y:][:4*128], want) {
				t.Fatalf("%v: row %d differs", r, y)
			}
		}
		if p := scaleIcon(n, 128, 128); len(p.Pix) != 4*128*128 {
			t.Errorf("%v: scaled to its own size, %d bytes", r, len(p.Pix))
		}
	}
	if n := iconImage(big); n != big {
		t.Error("a whole NRGBA image was copied")
	}
}
