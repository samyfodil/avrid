package inflate

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"testing"
)

// FuzzZlib checks a zlib stream of any bytes decodes as compress/zlib
// decodes it, or fails, filling an output of any size.
func FuzzZlib(f *testing.F) {
	for _, s := range []string{"", "a", "hello hello hello hello", string(bytes.Repeat([]byte{0, 1, 2, 3, 255}, 300))} {
		for _, level := range []int{zlib.NoCompression, zlib.BestSpeed, zlib.BestCompression, zlib.HuffmanOnly} {
			var b bytes.Buffer
			w, err := zlib.NewWriterLevel(&b, level)
			if err != nil {
				f.Fatal(err)
			}
			w.Write([]byte(s))
			w.Close()
			f.Add(b.Bytes(), uint16(len(s)))
		}
	}
	var tabs Tables
	f.Fuzz(func(t *testing.T, in []byte, n uint16) {
		checkStdlib(t, in, int(n), &tabs)
	})
}

// FuzzGzip checks a gzip member of any bytes decodes as compress/gzip
// decodes it, or fails, filling an output of any size.
func FuzzGzip(f *testing.F) {
	for _, s := range []string{"", "a", "hello hello hello hello", string(bytes.Repeat([]byte{0, 1, 2, 3, 255}, 300))} {
		for _, level := range []int{gzip.NoCompression, gzip.BestSpeed, gzip.BestCompression, gzip.HuffmanOnly} {
			for _, header := range []bool{false, true} {
				f.Add(gzipped(f, []byte(s), level, header), uint16(len(s)))
			}
		}
	}
	var tabs Tables
	f.Fuzz(func(t *testing.T, in []byte, n uint16) {
		checkGzip(t, in, int(n), &tabs)
	})
}
