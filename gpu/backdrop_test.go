package gpu

import (
	"image"
	"math/rand/v2"
	"testing"

	"github.com/samyfodil/avrid/compose"
	"github.com/samyfodil/avrid/kern"
)

// TestCompositorBackdrop checks that the compositor filters a layer's
// backdrop to the pixels compose.Draw does, drawing and drawing what it
// keeps: color matrices and blurs of odd and even boxes, read past the
// backdrop's edges as mirrors, laid back through a mask at an opacity.
func TestCompositorBackdrop(t *testing.T) {
	const w, h = 320, 240
	c, err := NewCompositor(w, h)
	if err != nil {
		t.Skip("no WebGPU device:", err)
	}
	defer c.Close()
	r := rand.New(rand.NewPCG(3, 4))
	matrix := func() compose.FilterOp {
		var op compose.FilterOp
		for k := range op.M {
			if k%5 == 4 {
				op.M[k] = int32(r.IntN(101)-50) * kern.MatrixOne
			} else {
				op.M[k] = int32(r.IntN(3*kern.MatrixOne) - kern.MatrixOne)
			}
		}
		return op
	}
	boxes := []int{0, 2, 3, 8, 45, 46, 101}
	if !c.Hardware {
		// A rasterizer on the CPU runs the wide blurs' shaders slowly.
		boxes = boxes[:4]
	}
	for _, d := range boxes {
		base := randLayer(r, w, h, false)
		base.Src, base.ID = image.Rect(0, 0, w, h), 1
		glass := randLayer(r, 240, 180, true)
		glass.Src, glass.At, glass.ID = image.Rect(10, 5, 240, 180), image.Pt(60, 40), 2
		b := &compose.Backdrop{Rect: image.Rect(15, 8, 230, 120), Alpha: byte(r.IntN(256))}
		if d == 3 {
			// Past the frame's edge.
			b.Rect = image.Rect(5, 2, 240, 179)
		}
		b.Mask = make([]byte, b.Rect.Dx()*b.Rect.Dy())
		for i := range b.Mask {
			b.Mask[i] = []byte{0, 255, 255, byte(r.IntN(256))}[r.IntN(4)]
		}
		b.Ops = []compose.FilterOp{matrix()}
		if d > 0 {
			b.Ops = append(b.Ops, compose.FilterOp{Box: d}, matrix())
		}
		glass.Backdrop = b
		layers := []compose.Layer{base, glass}
		want := image.NewRGBA(image.Rect(0, 0, w, h))
		compose.Draw(want, layers)
		plain := image.NewRGBA(want.Rect)
		layers[1].Backdrop = nil
		compose.Draw(plain, layers)
		layers[1].Backdrop = b
		if string(plain.Pix) == string(want.Pix) {
			t.Fatalf("box %d: the backdrop changes nothing", d)
		}
		if err := c.Draw(layers); err != nil {
			t.Fatal(err)
		}
		sameFrame(t, c, want)
		if err := c.Kept(layers); err != nil {
			t.Fatal(err)
		}
		sameFrame(t, c, want)
	}
}
