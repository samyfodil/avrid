package ccitt

import (
	"bytes"
	"os"
	"testing"
)

// The testdata files are libtiff's encodings (through Pillow) of pictures
// made by pdf-notes' mkfax.py: name.fax the data, name.bits the picture.
var vectors = []struct {
	name string
	w    int
	p    Params
}{
	{"g4", 300, Params{K: -1}},
	{"g4wide", 2600, Params{K: -1}},
	{"g3", 300, Params{K: 0}},
	{"g3", 300, Params{K: 0, EndOfLine: true}},
	{"g3k", 300, Params{K: 4}},
	{"mh", 300, Params{K: 0, EncodedByteAlign: true}},
}

func load(t testing.TB, name string) (src, want []byte) {
	src, err := os.ReadFile("testdata/" + name + ".fax")
	if err != nil {
		t.Fatal(err)
	}
	want, err = os.ReadFile("testdata/" + name + ".bits")
	if err != nil {
		t.Fatal(err)
	}
	return src, want
}

func TestVectors(t *testing.T) {
	for _, v := range vectors {
		src, want := load(t, v.name)
		stride := (v.w + 7) / 8
		h := len(want) / stride
		v.p.Columns = v.w
		got := make([]byte, len(want)+stride)
		rows, err := Decode(got, stride, src, v.p)
		if err != nil {
			t.Fatal(err)
		}
		// An EOFB or RTC after the rows reads as white rows, as in PDFium.
		if rows < h {
			t.Errorf("%s %+v: %d rows, want %d", v.name, v.p, rows, h)
		}
		if bad := diffRows(got[:len(want)], want, stride); bad >= 0 {
			t.Errorf("%s %+v: row %d differs", v.name, v.p, bad)
		}
		// BlackIs1 inverts the rows, and a narrower stride crops them.
		v.p.BlackIs1 = true
		Decode(got, stride/2, src, v.p)
		for y := range h {
			for i := range stride / 2 {
				if got[y*(stride/2)+i] != ^want[y*stride+i] {
					t.Fatalf("%s: BlackIs1 row %d byte %d", v.name, y, i)
				}
			}
		}
	}
}

// TestShort: rows past the data's end are not given, and a row cut off
// keeps what it decoded, the rest white.
func TestShort(t *testing.T) {
	src, want := load(t, "g4")
	stride := (300 + 7) / 8
	got := make([]byte, len(want))
	rows, err := Decode(got, stride, src[:len(src)/2], Params{K: -1, Columns: 300})
	if err != nil {
		t.Fatal(err)
	}
	if rows <= 0 || rows >= len(want)/stride {
		t.Fatalf("%d rows from half the data", rows)
	}
	if bad := diffRows(got[:(rows-2)*stride], want[:(rows-2)*stride], stride); bad >= 0 {
		t.Errorf("row %d differs", bad)
	}
}

func TestDecodeG4(t *testing.T) {
	src, want := load(t, "g4")
	stride := 40
	got := make([]byte, stride*100)
	end, err := DecodeG4(got, stride, 300, 100, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if end <= 8*(len(src)-4) {
		t.Errorf("ended at bit %d of %d", end, 8*len(src))
	}
	for y := range 100 {
		row := got[y*stride : y*stride+38]
		if y < 90 && !bytes.Equal(row, want[y*38:(y+1)*38]) {
			t.Fatalf("row %d differs", y)
		}
		if y >= 90 && bytes.Count(row, []byte{0xff}) != 38 {
			t.Fatalf("row %d past the data is not white", y)
		}
	}
}

func TestBadParams(t *testing.T) {
	for _, p := range []Params{{Columns: 0}, {Columns: -5}, {Columns: MaxColumns + 1}} {
		if _, err := Decode(make([]byte, 8), 1, []byte{0}, p); err == nil {
			t.Errorf("%+v: no error", p)
		}
	}
	if _, err := Decode(make([]byte, 8), 2, []byte{0}, Params{Columns: 8}); err == nil {
		t.Error("stride wider than the row: no error")
	}
}

func diffRows(got, want []byte, stride int) int {
	for y := 0; y*stride < len(want); y++ {
		if !bytes.Equal(got[y*stride:(y+1)*stride], want[y*stride:(y+1)*stride]) {
			return y
		}
	}
	return -1
}

func FuzzDecode(f *testing.F) {
	for _, v := range vectors {
		src, _ := load(f, v.name)
		f.Add(src[:min(len(src), 600)], v.p.K, v.w, v.p.EndOfLine, v.p.EncodedByteAlign)
	}
	f.Fuzz(func(t *testing.T, src []byte, k, cols int, eol, align bool) {
		cols = 1 + (cols&0x7fffffff)%3000
		stride := (cols + 7) / 8
		dst := make([]byte, stride*64)
		Decode(dst, stride, src, Params{K: k, Columns: cols, EndOfLine: eol, EncodedByteAlign: align})
		DecodeG4(dst, stride, cols, 64, src, k&15)
	})
}

func BenchmarkDecodeG4(b *testing.B) {
	src, want := load(b, "g4")
	dst := make([]byte, len(want))
	b.ReportAllocs()
	b.SetBytes(int64(len(want)))
	for b.Loop() {
		Decode(dst, 38, src, Params{K: -1, Columns: 300})
	}
}
