package kern

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// checkPaethRows unfilters rows rows of n bytes, gap bytes apart, at the
// end of guarded memory, and compares them and the gaps with paethRef's.
func checkPaethRows(t *testing.T, data []byte, n, rows, gap, bpp int) {
	t.Helper()
	stride := n + gap
	size := (rows-1)*stride + n
	buf := guarded(t, size)
	prev := guardedFront(t, n)
	for i := range buf {
		buf[i] = data[i%len(data)]
	}
	for i := range prev {
		prev[i] = data[(i*7+3)%len(data)]
	}
	want := bytes.Clone(buf)
	above := prev
	for k := range rows {
		row := want[k*stride : k*stride+n]
		paethRef(row, above, bpp, 0, n)
		above = row
	}
	UnfilterPaethRows(buf, stride, rows, prev, bpp)
	if !bytes.Equal(buf, want) {
		for i := range buf {
			if buf[i] != want[i] {
				t.Fatalf("%d rows of %d bytes, gap %d, bpp %d: byte %d (row %d) is %d, want %d", rows, n, gap, bpp, i, i/stride, buf[i], want[i])
			}
		}
	}
}

func TestUnfilterPaethRows(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	data := make([]byte, 1<<16)
	for i := range data {
		data[i] = byte(r.Uint32())
	}
	// Smooth data makes every predictor win somewhere.
	smooth := make([]byte, 1<<16)
	for i := range smooth {
		smooth[i] = byte(i/7) + byte(r.IntN(3))
	}
	for _, bpp := range []int{1, 2, 3, 4, 6, 8} {
		for rows := 1; rows <= 4; rows++ {
			for n := 0; n <= 40*bpp; n += bpp {
				checkPaethRows(t, data, n, rows, r.IntN(3), bpp)
				checkPaethRows(t, smooth, n, rows, 1, bpp)
			}
			checkPaethRows(t, data, (chunk+300)*bpp, rows, 1, bpp)
			checkPaethRows(t, smooth, 2*chunk*bpp+7*bpp, rows, 5, bpp)
		}
	}
}

func FuzzUnfilterPaethRows(f *testing.F) {
	f.Add([]byte("abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ!@#$%^&*()"), uint8(3), uint8(4), uint8(1), uint16(60))
	f.Add(bytes.Repeat([]byte{200, 13, 77, 255, 0, 1, 128}, 40), uint8(4), uint8(2), uint8(0), uint16(200))
	f.Fuzz(func(t *testing.T, data []byte, bpp, rows, gap uint8, n uint16) {
		if len(data) == 0 {
			return
		}
		b := []int{1, 2, 3, 4, 6, 8}[bpp%6]
		checkPaethRows(t, data, int(n)/b*b, 1+int(rows%4), int(gap%4), b)
	})
}

func BenchmarkUnfilterPaethRows(b *testing.B) {
	for _, bpp := range []int{3, 4} {
		n := 640 * bpp
		buf := make([]byte, 4*(n+1))
		prev := make([]byte, n)
		for i := range buf {
			buf[i] = byte(i * 7)
		}
		b.Run([]string{3: "rgb", 4: "rgba"}[bpp], func(b *testing.B) {
			b.SetBytes(int64(4 * n))
			for b.Loop() {
				UnfilterPaethRows(buf, n+1, 4, prev, bpp)
			}
		})
	}
}
