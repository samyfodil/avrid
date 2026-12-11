package paint

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
)

// maskRowRef is the row of maskedXform as it was drawn one pixel at a
// time, for a mask row mrow that holds the row of the mask, or nil when
// the row lies above or below the mask.
func maskRowRef(out, src, mrow []byte, off int, kind, xfAlpha uint32, rgba []byte) {
	alpha := kind == layout.MaskAlpha || kind == layout.MaskCSSAlpha
	exact := kind >= layout.MaskCSSLuminance
	n, mw := len(out)/4, len(mrow)/4
	row := rgba[:4*n]
	copy(row, src)
	for i := range n {
		o := row[4*i : 4*i+4 : 4*i+4]
		if o[3] == 0 {
			continue
		}
		mxp := off + i
		var a uint32
		if mrow != nil && mxp >= 0 && mxp < mw {
			p := mrow[4*mxp:][:4:4]
			switch {
			case alpha:
				a = uint32(p[3])
			case exact:
				l := luma(p)
				for k := range o {
					o[k] = uint8(math.RoundToEven(float64(float32(float32(o[k])*(1.0/255)*l) * 255)))
				}
				continue
			default:
				a = lumaAlpha(p)
			}
		}
		if exact || !alpha {
			for k := range o {
				o[k] = uint8((uint32(o[k])*a + 127) / 255)
			}
			continue
		}
		for k := range o {
			o[k] = uint8((uint32(o[k])*a + 255) >> 8)
		}
	}
	kern.Composite(out, row, xfAlpha)
}

func premul(r *rand.Rand, p []byte, clear int) {
	for i := 0; i < len(p); i += 4 {
		if r.IntN(clear) != 0 {
			clearPx(p[i : i+4])
			continue
		}
		a := r.IntN(256)
		if r.IntN(3) == 0 {
			a = 255
		}
		p[i+3] = byte(a)
		for k := range 3 {
			p[i+k] = byte(r.IntN(a + 1))
		}
	}
}

func clearPx(p []byte) { p[0], p[1], p[2], p[3] = 0, 0, 0, 0 }

func maskRowCase(t *testing.T, r *rand.Rand) {
	n := 1 + r.IntN(70)
	src, dst := make([]byte, 4*n), make([]byte, 4*n)
	premul(r, src, 1+r.IntN(4))
	premul(r, dst, 1+r.IntN(2))
	kind := uint32(layout.MaskLuminance + r.IntN(4))
	xfAlpha := uint32(255)
	if r.IntN(2) == 0 {
		xfAlpha = uint32(r.IntN(256))
	}
	off := 0
	mw := n
	switch r.IntN(4) {
	case 0:
		off = r.IntN(2*n+2) - n - 1
		mw = 1 + r.IntN(2*n)
	case 1:
		mw = n + r.IntN(8)
		off = r.IntN(mw - n + 1)
	}
	mrow := make([]byte, 4*mw)
	switch r.IntN(7) {
	case 5, 6:
		// A stroke of gray, or of color, over no luminance.
		for i := 0; i < len(mrow); i += 4 {
			if r.IntN(6) != 0 {
				mrow[i+3] = byte(r.IntN(2) * 255)
				continue
			}
			a := r.IntN(256)
			mrow[i+3] = byte(a)
			v := r.IntN(a + 1)
			mrow[i], mrow[i+1], mrow[i+2] = byte(v), byte(v), byte(v)
			if r.IntN(4) == 0 {
				mrow[i+1] = byte(r.IntN(a + 1))
			}
		}
		if r.IntN(3) == 0 {
			clear(mrow)
		}
	case 0, 1, 2:
		a := []int{0, 255, r.IntN(256)}[r.IntN(3)]
		for i := 0; i < len(mrow); i += 4 {
			mrow[i+3] = byte(a)
			for k := range 3 {
				mrow[i+k] = byte(r.IntN(a + 1))
			}
		}
		if r.IntN(4) == 0 {
			i := 4 * r.IntN(mw)
			mrow[i+3] ^= byte(1 + r.IntN(255))
		}
	default:
		premul(r, mrow, 1)
	}
	if r.IntN(8) == 0 {
		mrow = nil
	}
	want, got := bytes.Clone(dst), bytes.Clone(dst)
	maskRowRef(want, src, mrow, off, kind, xfAlpha, make([]byte, 4*n))
	if mrow == nil {
		if !bytes.Equal(want, dst) {
			t.Fatalf("a row outside the mask changed the canvas")
		}
	} else {
		maskedRow(got, src, mrow, off, kind, xfAlpha, make([]byte, 4*n))
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("n %d kind %d xfAlpha %d off %d mw %d\nsrc  %v\nmask %v\ndst  %v\nwant %v\ngot  %v", n, kind, xfAlpha, off, mw, src, mrow, dst, want, got)
	}
}

func TestMaskRow(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 50000 {
		maskRowCase(t, r)
	}
}

func FuzzMaskRow(f *testing.F) {
	f.Add(uint64(0), uint64(0))
	f.Add(uint64(7), uint64(99))
	f.Fuzz(func(t *testing.T, a, b uint64) {
		maskRowCase(t, rand.New(rand.NewPCG(a, b)))
	})
}

func TestEvenAlpha(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 20000 {
		n := 1 + r.IntN(40)
		px := make([]byte, 4*n)
		a := byte(r.IntN(256))
		for i := range px {
			px[i] = byte(r.IntN(256))
		}
		for i := 3; i < len(px); i += 4 {
			px[i] = a
		}
		want := true
		if n > 1 && r.IntN(2) == 0 {
			px[4*r.IntN(n)+3] ^= byte(1 + r.IntN(255))
			want = false
		}
		got, ok := evenAlpha(px)
		if ok != want || ok && got != uint32(a) {
			t.Fatalf("evenAlpha(%v) = %d, %v", px, got, ok)
		}
	}
}

func BenchmarkEvenAlpha(b *testing.B) {
	px := make([]byte, 4*1200)
	for i := 3; i < len(px); i += 4 {
		px[i] = 200
	}
	for b.Loop() {
		evenAlpha(px)
	}
}
