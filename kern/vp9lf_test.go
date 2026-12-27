package kern

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// vp9LFCase filters an edge of a random plane, flat in places so that
// every filter runs, with the kernel and with the reference.
func vp9LFCase(t testing.TB, r *rand.Rand, kind, n int, vertical bool) {
	stride := 16 + n + r.IntN(24)
	h := 16 + n + r.IntN(8)
	p := make([]byte, stride*h)
	base := r.IntN(256)
	for i := range p {
		switch r.IntN(4) {
		case 0:
			p[i] = byte(r.IntN(256))
		default:
			p[i] = byte(max(0, min(base+r.IntN(3)-1+(i%stride/9)*r.IntN(3), 255)))
		}
	}
	if r.IntN(3) == 0 {
		randMCPlane(r, p)
	}
	o := 8*stride + 8
	across, along := stride, 1
	if vertical {
		across, along = 1, stride
	}
	level := r.IntN(64)
	lim := r.IntN(64)
	mblim := 2*(level+2) + lim
	hev := r.IntN(4)
	var scratch [256]byte
	want := bytes.Clone(p)
	VP9LoopFilter(p, o, across, along, n, kind, lim, mblim, hev, &scratch)
	vp9LoopFilterRef(want, o, across, along, n, kind, lim, mblim, hev)
	if !bytes.Equal(p, want) {
		for i := range p {
			if p[i] != want[i] {
				t.Fatalf("kind %d n %d vertical %v lim %d mblim %d hev %d: sample %d,%d is %d, want %d", kind, n, vertical, lim, mblim, hev, i%stride, i/stride, p[i], want[i])
			}
		}
	}
}

// TestVP9LoopFilter runs each filter over edges of both directions.
func TestVP9LoopFilter(t *testing.T) {
	r := rand.New(rand.NewPCG(4, 4))
	for range 3000 {
		vp9LFCase(t, r, []int{4, 8, 16}[r.IntN(3)], 8<<r.IntN(2), r.IntN(2) == 0)
	}
}

func FuzzVP9LoopFilter(f *testing.F) {
	f.Add(uint64(1), uint8(0))
	f.Add(uint64(2), uint8(7))
	f.Fuzz(func(t *testing.T, seed uint64, k uint8) {
		r := rand.New(rand.NewPCG(seed, 2))
		vp9LFCase(t, r, []int{4, 8, 16}[k%3], 8<<(k>>2&1), k&8 != 0)
	})
}

func BenchmarkVP9LoopFilter(b *testing.B) {
	p := make([]byte, 64*64)
	r := rand.New(rand.NewPCG(1, 1))
	for i := range p {
		p[i] = byte(100 + r.IntN(2))
	}
	var scratch [256]byte
	for _, kind := range []int{4, 8, 16} {
		for _, v := range []bool{false, true} {
			across, along := 64, 1
			if v {
				across, along = 1, 64
			}
			b.Run(fmt.Sprintf("%d/vertical=%v/asm", kind, v), func(b *testing.B) {
				for range b.N {
					VP9LoopFilter(p, 16*64+16, across, along, 16, kind, 10, 40, 2, &scratch)
				}
			})
			b.Run(fmt.Sprintf("%d/vertical=%v/ref", kind, v), func(b *testing.B) {
				for range b.N {
					vp9LoopFilterRef(p, 16*64+16, across, along, 16, kind, 10, 40, 2)
				}
			})
		}
	}
}

// vp9LF16Case is vp9LFCase on samples of bd bits.
func vp9LF16Case(t testing.TB, r *rand.Rand, kind, n int, vertical bool, bd int) {
	stride := 16 + n + r.IntN(24)
	h := 16 + n + r.IntN(8)
	p := make([]uint16, stride*h)
	top := 1<<bd - 1
	one := 1 << (bd - 8)
	base := r.IntN(top + 1)
	for i := range p {
		switch r.IntN(4) {
		case 0:
			p[i] = uint16(r.IntN(top + 1))
		default:
			p[i] = uint16(max(0, min(base+r.IntN(2*one+1)-one+(i%stride/9)*r.IntN(3)*one, top)))
		}
	}
	if r.IntN(3) == 0 {
		randMCPlane16(r, p, bd)
	}
	o := 8*stride + 8
	across, along := stride, 1
	if vertical {
		across, along = 1, stride
	}
	level := r.IntN(64)
	lim := r.IntN(64)
	mblim := 2*(level+2) + lim
	hev := r.IntN(4)
	var scratch [512]byte
	want := slices.Clone(p)
	VP9LoopFilter16(p, o, across, along, n, kind, lim, mblim, hev, bd, &scratch)
	vp9LoopFilterRefT(want, o, across, along, n, kind, lim, mblim, hev, bd)
	for i := range p {
		if p[i] != want[i] {
			t.Fatalf("kind %d n %d vertical %v bd %d lim %d mblim %d hev %d: sample %d,%d is %d, want %d", kind, n, vertical, bd, lim, mblim, hev, i%stride, i/stride, p[i], want[i])
		}
	}
}

func TestVP9LoopFilter16(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 5))
	for range 3000 {
		vp9LF16Case(t, r, []int{4, 8, 16}[r.IntN(3)], 8<<r.IntN(2), r.IntN(2) == 0, []int{8, 10, 12}[r.IntN(3)])
	}
}

func FuzzVP9LoopFilter16(f *testing.F) {
	f.Add(uint64(1), uint8(0))
	f.Add(uint64(2), uint8(7))
	f.Fuzz(func(t *testing.T, seed uint64, k uint8) {
		r := rand.New(rand.NewPCG(seed, 3))
		vp9LF16Case(t, r, []int{4, 8, 16}[k%3], 8<<(k>>2&1), k&8 != 0, []int{10, 12}[k>>4&1])
	})
}

func BenchmarkVP9LoopFilter16(b *testing.B) {
	p := make([]uint16, 64*64)
	r := rand.New(rand.NewPCG(1, 1))
	for i := range p {
		p[i] = uint16(400 + r.IntN(5))
	}
	var scratch [512]byte
	for _, kind := range []int{4, 8, 16} {
		for _, v := range []bool{false, true} {
			across, along := 64, 1
			if v {
				across, along = 1, 64
			}
			b.Run(fmt.Sprintf("%d/vertical=%v/asm", kind, v), func(b *testing.B) {
				for range b.N {
					VP9LoopFilter16(p, 16*64+16, across, along, 16, kind, 10, 40, 2, 10, &scratch)
				}
			})
			b.Run(fmt.Sprintf("%d/vertical=%v/ref", kind, v), func(b *testing.B) {
				for range b.N {
					vp9LoopFilterRefT(p, 16*64+16, across, along, 16, kind, 10, 40, 2, 10)
				}
			})
		}
	}
}
