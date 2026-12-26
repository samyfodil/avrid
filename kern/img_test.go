package kern

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

func FuzzUnfilter(f *testing.F) {
	f.Add([]byte("abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()"), uint8(3), uint8(4))
	f.Add(bytes.Repeat([]byte{200, 13, 77, 255, 0, 1}, 40), uint8(8), uint8(3))
	f.Fuzz(func(t *testing.T, data []byte, bpp, ft uint8) {
		bpp = []uint8{1, 2, 3, 4, 6, 8}[bpp%6]
		n := len(data) / 2
		prev, row := data[:n], bytes.Clone(data[n:2*n])
		want := bytes.Clone(row)
		switch ft % 4 {
		case 0:
			UnfilterSub(row, int(bpp))
			subRef(want, int(bpp), 0)
		case 1:
			UnfilterUp(row, prev)
			for i := range want {
				want[i] += prev[i]
			}
		case 2:
			UnfilterAverage(row, prev, int(bpp))
			avgRef(want, prev, int(bpp), 0, n)
		case 3:
			UnfilterPaeth(row, prev, int(bpp))
			paethRef(want, prev, int(bpp), 0, n)
		}
		if !bytes.Equal(row, want) {
			t.Fatalf("filter %d bpp %d\n got  %v\n want %v", ft%4, bpp, row, want)
		}
	})
}

func FuzzPremultiply(f *testing.F) {
	f.Add([]byte{255, 128, 0, 128, 10, 20, 30, 0, 1, 2, 3, 255})
	f.Fuzz(func(t *testing.T, px []byte) {
		got, want := bytes.Clone(px), bytes.Clone(px)
		Premultiply(got)
		premulRef(want[:len(want)/4*4])
		if !bytes.Equal(got, want) {
			t.Fatalf("\n got  %v\n want %v", got, want)
		}
	})
}

// blocks makes n coefficient blocks from data; flags bit 0 keeps only the
// DC coefficient of every other block, bit 1 scales them to valid ranges.
func blocks(data []byte, flags uint8) ([]int16, *[64]uint16) {
	var q [64]uint16
	for i := range q {
		q[i] = uint16(i + 1)
		if 2*i+1 < len(data) {
			q[i] = binary.LittleEndian.Uint16(data[2*i:])
		}
		if flags&2 != 0 {
			q[i] = 1 + q[i]%64
		}
	}
	n := 1 + len(data)/256
	c := make([]int16, 64*n)
	for i := range c {
		if len(data) > 0 {
			c[i] = int16(uint16(data[(3*i)%len(data)]) | uint16(data[(7*i+1)%len(data)])<<8)
		}
		if flags&2 != 0 {
			c[i] %= 64
		}
		if flags&1 != 0 && i/64%2 == 0 && i%64 != 0 || flags&4 != 0 && i/64%2 == 1 && i%64 != 0 {
			c[i] = 0
		}
	}
	return c, &q
}

// checkIDCT checks IDCT, with and without the wide kernels, against want,
// over dst's samples got.
func checkIDCT(t *testing.T, got, want []byte, stride int, coef []int16, q *[64]uint16) {
	t.Helper()
	for _, wide := range []bool{false, true} {
		dst := bytes.Clone(got)
		withAVX2(wide, func() { IDCT(dst, stride, coef, q) })
		for i := range dst {
			if dst[i] != want[i] {
				t.Fatalf("wide vectors %v: block %d row %d col %d: got %d want %d", wide, i%stride/8, i/stride, i%8, dst[i], want[i])
			}
		}
	}
}

// TestIDCTPaths runs rows of random blocks, some flat, of every count,
// through both kernels.
func TestIDCTPaths(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for k := range 3000 {
		n := 1 + r.IntN(1+k%40)
		var q [64]uint16
		for i := range q {
			switch k % 3 {
			case 0:
				q[i] = 1 + uint16(r.IntN(64))
			case 1:
				q[i] = uint16(r.Uint32())
			default:
				q[i] = 1 + uint16(r.IntN(8))
			}
		}
		coef := make([]int16, 64*n)
		for b := range n {
			flat := r.IntN(3) == 0
			for i := range 64 {
				switch {
				case flat && i > 0:
				case k%5 == 0:
					coef[64*b+i] = int16(r.Uint32())
				case r.IntN(3) == 0:
					coef[64*b+i] = int16(r.IntN(2048) - 1024)
				}
			}
		}
		stride := 8*n + r.IntN(9)
		got, want := make([]byte, 8*stride), make([]byte, 8*stride)
		for i := range got {
			got[i], want[i] = byte(i), byte(i)
		}
		for b := range n {
			idctRef(want[8*b:], stride, coef[64*b:64*b+64], &q)
		}
		checkIDCT(t, got, want, stride, coef, &q)
	}
}

func FuzzIDCT(f *testing.F) {
	f.Add(bytes.Repeat([]byte{1, 0, 255, 127, 3}, 70), uint8(0), uint8(5))
	f.Add([]byte{0x40, 0x10, 0, 0, 7}, uint8(1), uint8(0))
	f.Add(bytes.Repeat([]byte{9, 200, 31}, 200), uint8(2), uint8(3))
	f.Fuzz(func(t *testing.T, data []byte, flags, pad uint8) {
		coef, q := blocks(data, flags)
		n := len(coef) / 64
		stride := 8*n + int(pad%17)
		got, want := make([]byte, 8*stride), make([]byte, 8*stride)
		for i := range got {
			got[i], want[i] = byte(i), byte(i)
		}
		for i := range n {
			idctRef(want[8*i:], stride, coef[64*i:64*i+64], q)
		}
		checkIDCT(t, got, want, stride, coef, q)
	})
}

func FuzzUpsample(f *testing.F) {
	f.Add(bytes.Repeat([]byte{0, 255, 17, 90, 128, 3, 250}, 20), uint8(1))
	f.Fuzz(func(t *testing.T, data []byte, bias uint8) {
		n := len(data) / 2
		near, far := data[:n], data[n:2*n]
		got, want := make([]byte, 2*n), make([]byte, 2*n)
		UpsampleH2(got, near)
		upH2Ref(want, near, 0, n)
		if !bytes.Equal(got, want) {
			t.Fatalf("H2 %v\n got  %v\n want %v", near, got, want)
		}
		UpsampleH2V2(got, near, far)
		upH2V2Ref(want, near, far, 0, n)
		if !bytes.Equal(got, want) {
			t.Fatalf("H2V2 %v %v\n got  %v\n want %v", near, far, got, want)
		}
		b := 1 + int(bias&1)
		UpsampleV2(got[:n], near, far, b)
		upV2Ref(want[:n], near, far, b)
		if !bytes.Equal(got[:n], want[:n]) {
			t.Fatalf("V2 %v %v\n got  %v\n want %v", near, far, got[:n], want[:n])
		}
	})
}

func FuzzYCbCr(f *testing.F) {
	f.Add(bytes.Repeat([]byte{0, 255, 128, 16, 235, 240, 1, 77, 200}, 9))
	f.Fuzz(func(t *testing.T, data []byte) {
		n := len(data) / 3
		y, cb, cr := data[:n], data[n:2*n], data[2*n:3*n]
		got, want := make([]byte, 4*n), make([]byte, 4*n)
		yccRef(want, y, cb, cr)
		for _, wide := range []bool{false, true} {
			withAVX2(wide, func() { YCbCrToRGBA(got, y, cb, cr) })
			if !bytes.Equal(got, want) {
				t.Fatalf("wide vectors %v\n got  %v\n want %v", wide, got, want)
			}
		}
	})
}

// Every (y, cb, cr) converts as the reference does.
func TestYCbCrAll(t *testing.T) {
	y, cb, cr := make([]byte, 256*256), make([]byte, 256*256), make([]byte, 256*256)
	got, want := make([]byte, 4*256*256), make([]byte, 4*256*256)
	for v := range 256 {
		for i := range y {
			y[i], cb[i], cr[i] = byte(v), byte(i), byte(i>>8)
		}
		yccRef(want, y, cb, cr)
		for _, wide := range []bool{false, true} {
			withAVX2(wide, func() { YCbCrToRGBA(got, y, cb, cr) })
			if !bytes.Equal(got, want) {
				t.Fatalf("y = %d differs, wide vectors %v", v, wide)
			}
		}
	}
}

func BenchmarkYCbCr(b *testing.B) {
	y, cb, cr := make([]byte, 4096), make([]byte, 4096), make([]byte, 4096)
	for i := range y {
		y[i], cb[i], cr[i] = byte(i*7), byte(i*13), byte(i*29)
	}
	dst := make([]byte, 4*len(y))
	for _, wide := range []bool{false, true} {
		b.Run(map[bool]string{false: "sse", true: "wide"}[wide], func(b *testing.B) {
			b.SetBytes(int64(len(dst)))
			withAVX2(wide, func() {
				for b.Loop() {
					YCbCrToRGBA(dst, y, cb, cr)
				}
			})
		})
	}
}

func BenchmarkIDCT(b *testing.B) {
	coef, q := blocks(bytes.Repeat([]byte{3, 1, 4, 1, 5, 9, 2, 6}, 8*256), 2)
	n := len(coef) / 64
	dst := make([]byte, 8*8*n)
	for _, wide := range []bool{false, true} {
		b.Run(map[bool]string{false: "sse", true: "wide"}[wide], func(b *testing.B) {
			b.SetBytes(int64(len(dst)))
			withAVX2(wide, func() {
				for b.Loop() {
					IDCT(dst, 8*n, coef, q)
				}
			})
		})
	}
}

func BenchmarkUnfilterPaeth(b *testing.B) {
	row, prev := make([]byte, 4096), make([]byte, 4096)
	b.SetBytes(int64(len(row)))
	for b.Loop() {
		UnfilterPaeth(row, prev, 4)
	}
}

func FuzzExpandRGB(f *testing.F) {
	f.Add(bytes.Repeat([]byte{1, 2, 3, 250, 251, 252}, 20))
	f.Fuzz(func(t *testing.T, src []byte) {
		n := len(src) / 3
		got, want := make([]byte, 4*n), make([]byte, 4*n)
		ExpandRGB(got, src)
		expandRGBRef(want, src[:3*n])
		if !bytes.Equal(got, want) {
			t.Fatalf("\n got  %v\n want %v", got, want)
		}
	})
}

func TestExpandRGB(t *testing.T) {
	src := make([]byte, 3*300)
	for i := range src {
		src[i] = byte(i * 7)
	}
	for n := range 300 {
		got, want := make([]byte, 4*n+4), make([]byte, 4*n+4)
		ExpandRGB(got, src[:3*n+n%3])
		expandRGBRef(want, src[:3*n])
		if !bytes.Equal(got, want) {
			t.Fatalf("n %d:\n got  %v\n want %v", n, got, want)
		}
	}
}

func BenchmarkExpandRGB(b *testing.B) {
	src, dst := make([]byte, 3*1024), make([]byte, 4*1024)
	b.SetBytes(int64(len(dst)))
	for b.Loop() {
		ExpandRGB(dst, src)
	}
}
