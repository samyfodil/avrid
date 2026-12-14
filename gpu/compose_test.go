package gpu

import (
	"errors"
	"image"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/samyfodil/avrid/compose"
)

func randLayer(r *rand.Rand, w, h int, over bool) compose.Layer {
	l := compose.Layer{W: w, H: h, Stride: 4*w + 4*r.IntN(3), Over: over}
	l.Pix = make([]byte, l.Stride*h)
	for i := range l.Pix {
		l.Pix[i] = byte(r.Uint32())
	}
	if over {
		// Mostly premultiplied pixels, some transparent, some opaque.
		for y := range h {
			for x := range w {
				p := l.Pix[y*l.Stride+4*x:][:4]
				switch r.IntN(4) {
				case 0:
					p[3] = 0
				case 1:
					p[3] = 255
				case 2:
					for k := range 3 {
						p[k] = byte(int(p[k]) * int(p[3]) / 255)
					}
				}
			}
		}
	}
	return l
}

func sameFrame(t *testing.T, c *Compositor, want *image.RGBA) {
	t.Helper()
	got := image.NewRGBA(want.Rect)
	if err := c.Read(got); err != nil {
		t.Fatal(err)
	}
	n, first := 0, image.Point{-1, -1}
	for y := range want.Rect.Dy() {
		for x := range want.Rect.Dx() {
			o := y*want.Stride + 4*x
			if [4]byte(got.Pix[o:]) != [4]byte(want.Pix[o:]) {
				if n == 0 {
					first = image.Pt(x, y)
				}
				n++
			}
		}
	}
	if n > 0 {
		o := first.Y*want.Stride + 4*first.X
		t.Fatalf("%d pixels differ, first at %v: %v, want %v", n, first, got.Pix[o:o+4], want.Pix[o:o+4])
	}
}

func TestHardwareCompositor(t *testing.T) {
	c, err := NewHardwareCompositor(64, 64)
	if errors.Is(err, ErrCPUDevice) {
		if c, err := NewCompositor(64, 64); err == nil {
			defer c.Close()
			if c.Hardware {
				t.Fatalf("NewHardwareCompositor failed with ErrCPUDevice, but NewCompositor draws on %s", c.Backend)
			}
		}
		if _, err := NewHardwareCompositor(64, 64); !errors.Is(err, ErrCPUDevice) {
			t.Fatalf("NewHardwareCompositor after NewCompositor: %v, want ErrCPUDevice", err)
		}
		return
	}
	if err != nil {
		t.Skip("no WebGPU device:", err)
	}
	defer c.Close()
	if !c.Hardware {
		t.Fatalf("NewHardwareCompositor draws on %s, a device on the CPU", c.Backend)
	}
}

func TestCompositorExact(t *testing.T) {
	const w, h = 320, 240
	c, err := NewCompositor(w, h)
	if err != nil {
		t.Skip("no WebGPU device:", err)
	}
	defer c.Close()
	t.Log(c.Backend)
	r := rand.New(rand.NewPCG(1, 2))
	want := image.NewRGBA(image.Rect(0, 0, w, h))
	tall := randLayer(r, w, 5000, false)
	tall.ID = 1
	tall.Bands = make([]uint64, (tall.H+compose.BandRows-1)/compose.BandRows)
	for i := range tall.Bands {
		tall.Bands[i] = uint64(i + 1)
	}
	glass := randLayer(r, 150, 2300, true)
	glass.ID = 2
	for frame := range 6 {
		scroll := []int{0, 1900, 2040, 4800, 2000, 3}[frame]
		tall.Src = image.Rect(0, scroll, w, scroll+h-20)
		tall.At = image.Pt(0, 20)
		if frame == 4 {
			// Change some bands' pixels and versions, and some pixels of a
			// band whose version stays: the compositor keeps the old ones.
			for _, b := range []int{63, 64, 66} {
				for i := b * compose.BandRows * tall.Stride; i < (b+1)*compose.BandRows*tall.Stride; i++ {
					tall.Pix[i] = byte(r.Uint32())
				}
				tall.Bands[b] += 1000
			}
		}
		// A composited layer fading in: only its opacity changes.
		glass.Fade = [...]uint8{0, 1, 128, 254, 255, 77}[frame]
		glass.Surface = frame%2 == 1
		glass.Src = image.Rect(-10, 2040+frame*7, 140, 2300)
		glass.At = image.Pt(100+frame, 30-frame*9)
		small := randLayer(r, 40, 30, frame%2 == 0)
		small.Src = image.Rect(5, 3, 45, 40)
		small.At = image.Pt(w-30, h-20)
		layers := []compose.Layer{
			{Src: image.Rect(0, 0, w, 20), Color: 0xffe0e0e0},
			tall,
			glass,
			{Src: image.Rect(0, 0, 50, 50), At: image.Pt(-10, 200), Color: 0x80402010},
			small,
		}
		compose.Draw(want, layers)
		if err := c.Draw(layers); err != nil {
			t.Fatal(err)
		}
		sameFrame(t, c, want)
	}
	kept := 0
	for id := range c.layers {
		if id>>63 == 0 {
			kept++
		}
	}
	if kept != 2 {
		t.Errorf("compositor keeps %d layers with IDs, want 2", kept)
	}
}

// TestKept checks that Kept draws layers scrolled from the pixels Draw and
// Upload uploaded, as Draw draws them, without reading the layers' pixels,
// and white where none were uploaded.
func TestKept(t *testing.T) {
	const w, h = 96, 80
	c, err := NewCompositor(w, h)
	if err != nil {
		t.Skip(err)
	}
	defer c.Close()
	r := rand.New(rand.NewPCG(3, 4))
	page := randLayer(r, w, 6*h, false)
	page.ID, page.Src = 1, image.Rect(0, 2*h, w, 3*h)
	page.Bands = make([]uint64, (page.H+compose.BandRows-1)/compose.BandRows)
	for i := range page.Bands {
		page.Bands[i] = uint64(i + 1)
	}
	glass := randLayer(r, w/2, h/2, true)
	glass.ID, glass.Src, glass.At = 2, image.Rect(0, 0, w/2, h/2), image.Pt(w/4, h/4)
	// A layer without band versions, as a toolbar is.
	bar := randLayer(r, w, 8, false)
	bar.ID, bar.Src = 3, image.Rect(0, 0, w, 8)
	if err := c.Draw([]compose.Layer{page, glass, bar}); err != nil {
		t.Fatal(err)
	}
	if err := c.Upload(&page, h, 4*h); err != nil {
		t.Fatal(err)
	}
	want := image.NewRGBA(image.Rect(0, 0, w, h))
	for _, d := range []int{-h, -h / 3, 17, h} {
		moved := page
		moved.Src = page.Src.Add(image.Pt(0, d))
		compose.Draw(want, []compose.Layer{moved, glass, bar})
		pix := moved.Pix
		moved.Pix = make([]byte, len(pix))
		if err := c.Kept([]compose.Layer{moved, glass, bar}); err != nil {
			t.Fatal(err)
		}
		sameFrame(t, c, want)
		moved.Pix = pix
	}
	moved := page
	moved.Src = page.Src.Add(image.Pt(0, 2*h))
	for i := range want.Pix {
		want.Pix[i] = 0xff
	}
	compose.Draw(want, []compose.Layer{glass, bar})
	if err := c.Kept([]compose.Layer{moved, glass, bar}); err != nil {
		t.Fatal(err)
	}
	sameFrame(t, c, want)

	// Bands of unknown version are not uploaded: Kept draws what was.
	moved = page
	moved.Src = page.Src.Add(image.Pt(0, -h))
	clear(want.Pix)
	compose.Draw(want, []compose.Layer{moved, glass, bar})
	changed := page
	changed.Pix = slices.Clone(page.Pix)
	changed.Bands = slices.Clone(page.Bands)
	for y := h; y < 2*h; y++ {
		clear(changed.Pix[y*changed.Stride : (y+1)*changed.Stride])
	}
	for b := h / compose.BandRows; b < 2*h/compose.BandRows; b++ {
		changed.Bands[b] = 0
	}
	if err := c.Upload(&changed, h, 2*h); err != nil {
		t.Fatal(err)
	}
	moved.Pix = changed.Pix
	if err := c.Kept([]compose.Layer{moved, glass, bar}); err != nil {
		t.Fatal(err)
	}
	sameFrame(t, c, want)
}
