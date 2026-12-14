package inflate

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"math/rand/v2"
	"testing"
)

var levels = []int{zlib.NoCompression, zlib.BestSpeed, zlib.DefaultCompression, zlib.BestCompression, zlib.HuffmanOnly}

func compress(t testing.TB, src []byte, level int) []byte {
	var b bytes.Buffer
	w, err := zlib.NewWriterLevel(&b, level)
	if err != nil {
		t.Fatal(err)
	}
	w.Write(src)
	w.Close()
	return b.Bytes()
}

// testData returns n bytes of kind: random, runs of one byte, short
// periods, text, image rows, or blocks repeated from far back.
func testData(r *rand.Rand, kind string, n int) []byte {
	b := make([]byte, n)
	switch kind {
	case "random":
		for i := range b {
			b[i] = byte(r.Uint32())
		}
	case "runs":
		for i := 0; i < n; {
			c, k := byte(r.Uint32()), 1+r.IntN(400)
			for ; k > 0 && i < n; k-- {
				b[i] = c
				i++
			}
		}
	case "periods":
		for i := 0; i < n; {
			p, k := 1+r.IntN(20), 1+r.IntN(300)
			for j := 0; j < k && i < n; j++ {
				if j < p || i < p {
					b[i] = byte(r.IntN(4))
				} else {
					b[i] = b[i-p]
				}
				i++
			}
		}
	case "text":
		words := []string{"the ", "quick ", "brown ", "fox ", "jumps ", "over ", "lazy ", "dog ", "and ", "a ", "deflate ", "stream\n"}
		var s []byte
		for len(s) < n {
			s = append(s, words[r.IntN(len(words))]...)
		}
		copy(b, s)
	case "image":
		return imageRows(r, n)
	case "far":
		for i := range b {
			if i >= 30000 && r.IntN(100) != 0 {
				b[i] = b[i-30000+r.IntN(2)]
			} else {
				b[i] = byte(r.Uint32())
			}
		}
	}
	return b
}

// imageRows returns rows like a PNG's after filtering: a filter byte, then
// small differences of a noisy gradient.
func imageRows(r *rand.Rand, n int) []byte {
	b := make([]byte, 0, n)
	for y := 0; len(b) < n; y++ {
		b = append(b, 1)
		prev := byte(0)
		for x := 0; x < 4*512 && len(b) < n; x++ {
			v := byte(x/4*3+y*2) + byte(r.IntN(4))
			b = append(b, v-prev)
			prev = v
		}
	}
	return b[:n]
}

var kinds = []string{"random", "runs", "periods", "text", "image", "far"}

// TestZlibStdlib decodes what compress/zlib makes, at every level, at
// sizes around the room kern.InflateCodes needs and past its chunks.
func TestZlibStdlib(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	var sizes []int
	for n := range 71 {
		sizes = append(sizes, n)
	}
	for n := 250; n <= 350; n++ {
		sizes = append(sizes, n)
	}
	sizes = append(sizes, 1000, 40000, 100000, 300000)
	var tabs Tables
	for _, kind := range kinds {
		for _, n := range sizes {
			src := testData(r, kind, n)
			for _, level := range levels {
				z := compress(t, src, level)
				out := make([]byte, n)
				if err := Zlib(z, out, &tabs); err != nil {
					t.Fatalf("%s %d level %d: %v", kind, n, level, err)
				}
				if !bytes.Equal(out, src) {
					t.Fatalf("%s %d level %d: output differs", kind, n, level)
				}
				if n > 0 && Zlib(z, out[:n-1], &tabs) == nil {
					t.Fatalf("%s %d level %d: no error with one byte less room", kind, n, level)
				}
				if Zlib(z, make([]byte, n+1), &tabs) == nil {
					t.Fatalf("%s %d level %d: no error with one byte more room", kind, n, level)
				}
			}
		}
	}
}

// TestZlibCorrupt flips bits of valid streams: Zlib must fail or agree
// with compress/zlib.
func TestZlibCorrupt(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	var tabs Tables
	for i := range 2000 {
		src := testData(r, kinds[i%len(kinds)], 1+r.IntN(5000))
		z := compress(t, src, levels[i%len(levels)])
		for range 1 + r.IntN(3) {
			z[2+r.IntN(len(z)-2)] ^= 1 << r.IntN(8)
		}
		checkStdlib(t, z, len(src), &tabs)
	}
}

func gzipped(t testing.TB, src []byte, level int, header bool) []byte {
	var b bytes.Buffer
	w, err := gzip.NewWriterLevel(&b, level)
	if err != nil {
		t.Fatal(err)
	}
	if header {
		w.Name, w.Comment, w.Extra = "font.ttf", "a comment", []byte{1, 2, 3, 4}
	}
	w.Write(src)
	w.Close()
	return b.Bytes()
}

// TestGzipStdlib decodes what compress/gzip makes, at every level, with
// and without the header's optional fields.
func TestGzipStdlib(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	var tabs Tables
	for i, kind := range kinds {
		for _, n := range []int{0, 1, 70, 300, 40000} {
			src := testData(r, kind, n)
			for j, level := range levels {
				z := gzipped(t, src, level, (i+j)%2 == 1)
				out := make([]byte, n)
				if err := Gzip(z, out, &tabs); err != nil {
					t.Fatalf("%s %d level %d: %v", kind, n, level, err)
				}
				if !bytes.Equal(out, src) {
					t.Fatalf("%s %d level %d: output differs", kind, n, level)
				}
				if n > 0 && Gzip(z, out[:n-1], &tabs) == nil {
					t.Fatalf("%s %d level %d: no error with one byte less room", kind, n, level)
				}
				if Gzip(z, make([]byte, n+1), &tabs) == nil {
					t.Fatalf("%s %d level %d: no error with one byte more room", kind, n, level)
				}
			}
		}
	}
}

// TestGzipCorrupt flips bits of valid members: Gzip must fail or agree
// with compress/gzip.
func TestGzipCorrupt(t *testing.T) {
	r := rand.New(rand.NewPCG(13, 14))
	var tabs Tables
	for i := range 2000 {
		src := testData(r, kinds[i%len(kinds)], 1+r.IntN(5000))
		z := gzipped(t, src, levels[i%len(levels)], i%2 == 1)
		for range 1 + r.IntN(3) {
			z[r.IntN(len(z))] ^= 1 << r.IntN(8)
		}
		checkGzip(t, z, len(src), &tabs)
	}
}

func checkGzip(t *testing.T, z []byte, n int, tabs *Tables) {
	out := make([]byte, n)
	if Gzip(z, out, tabs) != nil {
		return
	}
	zr, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		return
	}
	want, err := io.ReadAll(zr)
	if err != nil {
		return
	}
	if !bytes.Equal(out, want) {
		t.Fatalf("member %x: output differs from compress/gzip", z)
	}
}

func checkStdlib(t *testing.T, z []byte, n int, tabs *Tables) {
	out := make([]byte, n)
	if Zlib(z, out, tabs) != nil {
		return
	}
	zr, err := zlib.NewReader(bytes.NewReader(z))
	if err != nil {
		return
	}
	want, err := io.ReadAll(zr)
	if err != nil {
		return
	}
	if !bytes.Equal(out, want) {
		t.Fatalf("stream %x: output differs from compress/zlib", z)
	}
}

func BenchmarkZlib(b *testing.B) {
	r := rand.New(rand.NewPCG(9, 10))
	for _, kind := range []string{"image", "text", "runs", "random"} {
		src := testData(r, kind, 1<<20)
		for _, level := range []int{zlib.BestSpeed, zlib.DefaultCompression} {
			z := compress(b, src, level)
			name := kind
			if level == zlib.BestSpeed {
				name += "-fast"
			}
			b.Run(name, func(b *testing.B) {
				var tabs Tables
				out := make([]byte, len(src))
				b.SetBytes(int64(len(src)))
				for b.Loop() {
					if err := Zlib(z, out, &tabs); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
