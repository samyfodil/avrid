package resample

import (
	"image"
	"image/draw"
	"image/png"
	"os"
	"testing"
)

func load(t *testing.T, name string) *image.NRGBA {
	t.Helper()
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	out := image.NewNRGBA(img.Bounds())
	draw.Draw(out, out.Rect, img, img.Bounds().Min, draw.Src)
	return out
}

// TestChromeIcon checks a 400×200 icon with some translucent pixels
// scaled as Chrome 143 scales a notification's icon on Linux: down to fit
// 320×320 as ThreadedIconLoader does, then to 200×100 as
// ResizeImageToFdoMaxSize does, against the picture Chrome handed its
// notification server.
func TestChromeIcon(t *testing.T) {
	src, want := load(t, "testdata/grad.png"), load(t, "testdata/grad.chrome.png")
	w, h, _ := Fit(400, 200, 320, 320)
	mid := Resize(Premultiplied(src), Hamming1, w, h)
	w, h, _ = Fit(w, h, 200, 100)
	got := Unpremultiplied(Resize(mid, Lanczos3, w, h))
	if got.Rect != want.Rect {
		t.Fatalf("size %v, want %v", got.Rect, want.Rect)
	}
	worst, off := 0, 0
	for i := range got.Pix {
		d := int(got.Pix[i]) - int(want.Pix[i])
		d = max(d, -d)
		if want.Pix[i|3] > 16 && d > worst {
			worst, off = d, i
		}
	}
	t.Logf("worst %d at %d,%d", worst, off/4%w, off/4/w)
	if worst > 2 {
		t.Errorf("off by %d at %d,%d", worst, off/4%w, off/4/w)
	}
}
