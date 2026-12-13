package kern

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

func vp8lLengths() []int {
	var ns []int
	for n := range 71 {
		ns = append(ns, n)
	}
	return append(ns, 1000, chunk, chunk+19, 2*chunk+36)
}

var vp8lExtremes = []uint32{0, 0xffffffff, 0xff000000, 0x00ffffff, 0x80808080, 0x7f7f7f7f, 0x01ff01ff, 0xff7f80ff, 0x80000080, 0x00800000}

func vp8lWords(r *rand.Rand, n int) []uint32 {
	p := make([]uint32, n)
	for i := range p {
		switch r.IntN(4) {
		case 0:
			p[i] = vp8lExtremes[r.IntN(len(vp8lExtremes))]
		case 1:
			p[i] = r.Uint32() | 0xff000000
		default:
			p[i] = r.Uint32()
		}
	}
	return p
}

func TestVP8LToRGBA(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	check := func(src []uint32, straight, front bool) {
		t.Helper()
		got, want := guarded(t, 4*len(src)), make([]byte, 4*len(src))
		if front {
			got = guardedFront(t, 4*len(src))
		}
		VP8LToRGBA(got, src, straight)
		vp8lToRGBARef(want, src, straight)
		if !bytes.Equal(got, want) {
			i := 0
			for got[i] == want[i] {
				i++
			}
			t.Fatalf("n %d straight %v: pixel %d (%#08x) got %v want %v", len(src), straight, i/4, src[i/4], got[i&^3:i&^3+4], want[i&^3:i&^3+4])
		}
	}
	for _, n := range vp8lLengths() {
		for _, straight := range []bool{false, true} {
			for _, front := range []bool{false, true} {
				src := guardedWords(t, n, front)
				copy(src, vp8lWords(r, n))
				check(src, straight, front)
			}
		}
	}
	all := make([]uint32, 1<<16)
	for i := range all {
		a, c := uint32(i>>8), uint32(i&0xff)
		all[i] = a<<24 | c<<16 | (255-c)<<8 | c>>1
	}
	check(all, false, false)
	check(all, true, false)
}

func TestVP8LAddGreen(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, n := range vp8lLengths() {
		for _, front := range []bool{false, true} {
			got := guardedWords(t, n, front)
			copy(got, vp8lWords(r, n))
			want := slices.Clone(got)
			VP8LAddGreen(got)
			vp8lAddGreenRef(want)
			if !slices.Equal(got, want) {
				t.Fatalf("n %d:\n got  %#x\n want %#x", n, got, want)
			}
		}
	}
}

func TestVP8LUncross(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for bits := 2; bits <= 9; bits++ {
		for _, n := range vp8lLengths() {
			for _, front := range []bool{false, true} {
				codes := guardedWords(t, (n+1<<bits-1)>>bits, !front)
				copy(codes, vp8lWords(r, len(codes)))
				got := guardedWords(t, n, front)
				copy(got, vp8lWords(r, n))
				want := slices.Clone(got)
				VP8LUncross(got, codes, bits)
				vp8lUncrossRef(want, codes, bits)
				if !slices.Equal(got, want) {
					t.Fatalf("bits %d n %d:\n got  %#x\n want %#x", bits, n, got, want)
				}
			}
		}
	}
}

func TestVP8LPredict(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for mode := range 16 {
		for _, n := range vp8lLengths() {
			for _, front := range []bool{false, true} {
				up := guardedWords(t, n+2, !front)
				copy(up, vp8lWords(r, n+2))
				got := guardedWords(t, n, front)
				copy(got, vp8lWords(r, n))
				want := slices.Clone(got)
				left := vp8lWords(r, 1)[0]
				VP8LPredict(got, up, left, mode)
				vp8lPredictRef(want, up, left, mode)
				if !slices.Equal(got, want) {
					i := 0
					for got[i] == want[i] {
						i++
					}
					t.Fatalf("mode %d n %d: pixel %d got %#08x want %#08x", mode, n, i, got[i], want[i])
				}
			}
		}
	}
}

// TestVP8LPredictRows predicts two-row images tile by tile as imgdec's
// unpredict does, so the last tile's top-right is the row's first pixel.
func TestVP8LPredictRows(t *testing.T) {
	r := rand.New(rand.NewPCG(15, 16))
	for _, w := range []int{2, 3, 4, 5, 9, 17, 33, 70, 1000} {
		for bits := 2; bits <= 5; bits++ {
			for _, front := range []bool{false, true} {
				got := guardedWords(t, 2*w, front)
				copy(got, vp8lWords(r, 2*w))
				want := slices.Clone(got)
				for x := 1; x < w; {
					end := min(w, (x>>bits+1)<<bits)
					mode := r.IntN(16)
					VP8LPredict(got[w+x:w+end], got[x-1:end+1], got[w+x-1], mode)
					vp8lPredictRef(want[w+x:w+end], want[x-1:end+1], want[w+x-1], mode)
					if !slices.Equal(got, want) {
						t.Fatalf("w %d bits %d x %d mode %d:\n got  %#x\n want %#x", w, bits, x, mode, got[w:], want[w:])
					}
					x = end
				}
			}
		}
	}
}

func TestVP8LUnindex(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	var pal [256]uint32
	copy(pal[:], vp8lWords(r, 256))
	for _, asm := range []bool{false, true} {
		withUnindexAsm(asm, func() {
			for bits := range 4 {
				for _, n := range vp8lLengths() {
					for _, front := range []bool{false, true} {
						src := guardedWords(t, (n+1<<bits-1)>>bits, !front)
						copy(src, vp8lWords(r, len(src)))
						got, want := guardedWords(t, n, front), make([]uint32, n)
						VP8LUnindex(got, src, &pal, bits)
						vp8lUnindexRef(want, src, &pal, bits)
						if !slices.Equal(got, want) {
							t.Fatalf("asm %v bits %d n %d:\n got  %#x\n want %#x", asm, bits, n, got, want)
						}
					}
				}
			}
		})
	}
}

func FuzzVP8L(f *testing.F) {
	f.Add(uint8(2), bytes.Repeat([]byte{0x80, 0x7f, 0xff, 0x00, 0x12, 0x9a, 0x40, 0xc3}, 40))
	f.Add(uint8(3), bytes.Repeat([]byte{0xff, 0x80, 0x80, 0x7f}, 77))
	f.Fuzz(func(t *testing.T, bits uint8, data []byte) {
		src := make([]uint32, len(data)/4)
		for i := range src {
			src[i] = binary.LittleEndian.Uint32(data[4*i:])
		}
		for _, straight := range []bool{false, true} {
			got, want := make([]byte, 4*len(src)), make([]byte, 4*len(src))
			VP8LToRGBA(got, src, straight)
			vp8lToRGBARef(want, src, straight)
			if !bytes.Equal(got, want) {
				t.Fatalf("to RGBA, straight %v:\n got  %v\n want %v", straight, got, want)
			}
		}
		got, want := slices.Clone(src), slices.Clone(src)
		VP8LAddGreen(got)
		vp8lAddGreenRef(want)
		if !slices.Equal(got, want) {
			t.Fatalf("add green:\n got  %#x\n want %#x", got, want)
		}
		b := 2 + int(bits%8)
		codes := slices.Clone(src[:(len(src)+1<<b-1)>>b])
		got, want = slices.Clone(src), slices.Clone(src)
		VP8LUncross(got, codes, b)
		vp8lUncrossRef(want, codes, b)
		if !slices.Equal(got, want) {
			t.Fatalf("uncross, bits %d:\n got  %#x\n want %#x", b, got, want)
		}
		var pal [256]uint32
		copy(pal[:], src)
		for ub := range 4 {
			got = make([]uint32, len(src)<<ub)
			want = make([]uint32, len(src)<<ub)
			VP8LUnindex(got, src, &pal, ub)
			vp8lUnindexRef(want, src, &pal, ub)
			if !slices.Equal(got, want) {
				t.Fatalf("unindex, bits %d:\n got  %#x\n want %#x", ub, got, want)
			}
		}
		if len(src) >= 2 {
			for mode := range 16 {
				got, want = slices.Clone(src[2:]), slices.Clone(src[2:])
				up := slices.Concat(src[1:], src[:1])
				VP8LPredict(got, up, src[0], mode)
				vp8lPredictRef(want, up, src[0], mode)
				if !slices.Equal(got, want) {
					t.Fatalf("predict, mode %d:\n got  %#x\n want %#x", mode, got, want)
				}
			}
		}
	})
}

// BenchmarkVP8L times each kernel against its reference on a row of 4096
// pixels.
func BenchmarkVP8L(b *testing.B) {
	r := rand.New(rand.NewPCG(7, 8))
	src := vp8lWords(r, 4096)
	pix := slices.Clone(src)
	codes := vp8lWords(r, 4096>>4)
	dst := make([]byte, 4*len(src))
	run := func(name string, asm, ref func()) {
		b.Run(name+"/asm", func(b *testing.B) {
			b.SetBytes(int64(4 * len(src)))
			for b.Loop() {
				asm()
			}
		})
		b.Run(name+"/go", func(b *testing.B) {
			b.SetBytes(int64(4 * len(src)))
			for b.Loop() {
				ref()
			}
		})
	}
	run("rgba", func() { VP8LToRGBA(dst, src, true) }, func() { vp8lToRGBARef(dst, src, true) })
	run("premul", func() { VP8LToRGBA(dst, src, false) }, func() { vp8lToRGBARef(dst, src, false) })
	run("addgreen", func() { VP8LAddGreen(pix) }, func() { vp8lAddGreenRef(pix) })
	run("uncross", func() { VP8LUncross(pix, codes, 4) }, func() { vp8lUncrossRef(pix, codes, 4) })
	var pal [256]uint32
	copy(pal[:], vp8lWords(r, 256))
	for bits := range 4 {
		run(fmt.Sprintf("unindex%d", bits), func() { VP8LUnindex(pix, src, &pal, bits) }, func() { vp8lUnindexRef(pix, src, &pal, bits) })
	}
	up := vp8lWords(r, 4096+2)
	for _, mode := range []int{1, 2, 5, 8, 11, 12, 13} {
		name := fmt.Sprintf("predict%d", mode)
		run(name, func() { VP8LPredict(pix, up, 0, mode) }, func() { vp8lPredictRef(pix, up, 0, mode) })
	}
}
