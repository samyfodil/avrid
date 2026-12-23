package host

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

// TestDIB turns a PNG into a CF_DIB and back, and reads bitmaps of 24
// bits a pixel and of 32 with no alpha, which are opaque.
func TestDIB(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for i, c := range []color.NRGBA{{255, 0, 0, 255}, {0, 255, 0, 128}, {0, 0, 255, 0}, {1, 2, 3, 4}, {9, 8, 7, 255}, {50, 60, 70, 200}} {
		img.SetNRGBA(i%3, i/3, c)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	pixels := func(p []byte) []byte {
		t.Helper()
		got, err := png.Decode(bytes.NewReader(p))
		if err != nil {
			t.Fatal(err)
		}
		n := image.NewNRGBA(got.Bounds())
		for y := range got.Bounds().Dy() {
			for x := range got.Bounds().Dx() {
				n.Set(x, y, got.At(x, y))
			}
		}
		return n.Pix
	}
	dib := pngDIB(b.Bytes())
	if got := pixels(dibPNG(dib)); !bytes.Equal(got, img.Pix) {
		t.Errorf("round trip: %v, want %v", got, img.Pix)
	}
	for i := 40 + 3; i < len(dib); i += 4 {
		dib[i] = 0
	}
	opaque := pixels(dibPNG(dib))
	for i := 3; i < len(opaque); i += 4 {
		if opaque[i] != 0xff {
			t.Fatalf("a bitmap with no alpha: %v", opaque)
		}
	}
	// 24 bits a pixel, top down, rows padded to 4 bytes.
	rgb := []byte{40, 0, 0, 0, 2, 0, 0, 0, 0xfe, 0xff, 0xff, 0xff, 1, 0, 24, 0}
	rgb = append(rgb, make([]byte, 24)...)
	rgb = append(rgb, 1, 2, 3, 4, 5, 6, 0, 0, 7, 8, 9, 10, 11, 12, 0, 0)
	want := []byte{3, 2, 1, 255, 6, 5, 4, 255, 9, 8, 7, 255, 12, 11, 10, 255}
	if got := pixels(dibPNG(rgb)); !bytes.Equal(got, want) {
		t.Errorf("24 bits: %v, want %v", got, want)
	}
	if dibPNG([]byte("short")) != nil || pngDIB([]byte("not a png")) != nil {
		t.Error("read what is not an image")
	}
}
