package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func FuzzBlitMask(f *testing.F) {
	f.Add([]byte{0, 255, 128, 7, 9, 200, 1}, uint32(0x80ff2010), []byte{1, 0, 3, 0}, true)
	f.Add([]byte{0, 255, 128, 7, 9}, uint32(0xff336699), []byte{0, 1}, true)
	f.Fuzz(func(t *testing.T, mask []byte, color uint32, seed []byte, marked bool) {
		dst := make([]byte, 4*len(mask))
		var two []byte
		if marked {
			two = make([]byte, len(mask))
		}
		for i := range dst {
			if len(seed) > 0 {
				dst[i] = seed[i%len(seed)] + byte(i*37)
			}
		}
		for i := range two {
			if len(seed) > 0 {
				two[i] = seed[(i*7)%len(seed)] & 1
			}
		}
		want := bytes.Clone(dst)
		blitRef(want, mask, two, premul(color), blitMode(two, color))
		for _, wide := range []bool{false, true} {
			got := bytes.Clone(dst)
			withAVX2(wide, func() { BlitMask(got, mask, two, color) })
			if !bytes.Equal(got, want) {
				t.Fatalf("mask %v two %v color %#x, wide vectors %v\n got  %v\n want %v", mask, two, color, wide, got, want)
			}
		}
	})
}

// TestBlitEvery checks the kernels against their definitions for every
// coverage, over random pixels and colors of every kind.
func TestBlitEvery(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	mask, two := make([]byte, 256*16), make([]byte, 256*16)
	for i := range mask {
		mask[i] = byte(i)
		two[i] = byte(r.IntN(2))
	}
	for k := range 400 {
		color := r.Uint32()
		switch k % 4 {
		case 0:
			color |= 0xff000000
		case 1:
			color = 0xff000000
		case 2:
			color &= 0x00ffffff
		}
		dst := make([]byte, 4*len(mask))
		for i := range dst {
			dst[i] = byte(r.Uint32())
		}
		for _, tw := range [][]byte{nil, two} {
			want := bytes.Clone(dst)
			blitRef(want, mask, tw, premul(color), blitMode(tw, color))
			for _, wide := range []bool{false, true} {
				got := bytes.Clone(dst)
				withAVX2(wide, func() { BlitMask(got, mask, tw, color) })
				if !bytes.Equal(got, want) {
					t.Fatalf("color %#x, marked %v, wide vectors %v: differs", color, tw != nil, wide)
				}
			}
		}
		got, want := bytes.Clone(dst[:4*1023]), bytes.Clone(dst[:4*1023])
		BlitSpan(got, color)
		if color>>24 != 0 {
			spanRef(want, premul(color))
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("span of color %#x differs", color)
		}
	}
}

// Skia's legacy blitters lay an opaque color down whole where a path
// covers a pixel, and leave what it does not cover.
func TestBlitEnds(t *testing.T) {
	for _, color := range []uint32{0xff336699, 0x80336699, 0xff000000} {
		dst := []byte{10, 20, 30, 255, 10, 20, 30, 255}
		BlitMask(dst, []byte{0, 255}, []byte{1, 1}, color)
		pm := premul(color)
		want := []byte{10, 20, 30, 255, byte(pm), byte(pm >> 8), byte(pm >> 16), 255}
		if color>>24 != 0xff {
			want = dst[:4]
		}
		if !bytes.Equal(dst[:len(want)], want) {
			t.Errorf("color %#x: %v, want %v", color, dst, want)
		}
	}
}

func BenchmarkBlitMask(b *testing.B) {
	r := rand.New(rand.NewPCG(3, 4))
	mask, two := make([]byte, 1024), make([]byte, 1024)
	for i := range mask {
		mask[i], two[i] = byte(r.Uint32()), byte(r.IntN(2))
	}
	dst := make([]byte, 4*len(mask))
	for _, c := range []struct {
		name  string
		color uint32
		two   []byte
	}{{"opaque", 0xff336699, nil}, {"alpha", 0x80336699, nil}, {"marked", 0x80336699, two}} {
		for _, wide := range []bool{false, true} {
			b.Run(c.name+map[bool]string{false: "/sse", true: "/wide"}[wide], func(b *testing.B) {
				b.SetBytes(int64(len(dst)))
				withAVX2(wide, func() {
					for b.Loop() {
						BlitMask(dst, mask, c.two, c.color)
					}
				})
			})
		}
	}
}
