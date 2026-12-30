package pdf

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"testing"
)

// TestInflate inflates zlib and raw deflate data, data behind a broken
// zlib header, a truncated stream (keeping what came before the cut) and
// data past the limit.
func TestInflate(t *testing.T) {
	want := bytes.Repeat([]byte("BT /F1 12 Tf (Hello) Tj ET\n"), 200)
	var z, raw bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(want)
	zw.Close()
	fw, err := flate.NewWriter(&raw, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(want)
	fw.Close()
	broken := append([]byte{0x78, 0x00}, raw.Bytes()...)
	for _, c := range []struct {
		name string
		in   []byte
		want []byte
	}{
		{"zlib", z.Bytes(), want},
		{"raw", raw.Bytes(), want},
		{"broken header", broken, want},
		{"bad checksum", append(z.Bytes()[:z.Len()-4:z.Len()-4], 1, 2, 3, 4), want},
	} {
		got, err := inflateData(c.in, 1<<20)
		if err != nil || !bytes.Equal(got, c.want) {
			t.Errorf("%s: %d bytes, %v; want %d", c.name, len(got), err, len(c.want))
		}
	}
	got, err := inflateData(z.Bytes()[:z.Len()/2], 1<<20)
	if err != nil || len(got) == 0 || !bytes.HasPrefix(want, got) {
		t.Errorf("truncated: %d bytes, %v; want a prefix", len(got), err)
	}
	if _, err := inflateData(z.Bytes(), len(want)-1); err != errBudget {
		t.Errorf("past the limit: %v, want errBudget", err)
	}
}
