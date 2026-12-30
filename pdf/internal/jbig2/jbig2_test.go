package jbig2

import (
	"bytes"
	"os"
	"testing"
)

// The vectors in testdata come from an encoder written from T.88 alone
// (pdf-notes' mkjbig2.py), each with the page it encodes.
var vectors = []struct {
	name string
	w, h int
}{
	{"generic0", 97, 41}, {"generic1", 97, 41}, {"generic2", 97, 41}, {"generic3", 97, 41},
	{"generic0tp", 97, 41}, {"generic1tp", 97, 41}, {"generic2tp", 97, 41}, {"generic3tp", 97, 41},
	{"generic0at", 97, 41}, {"generic3at", 97, 41}, {"generic1at", 97, 41},
	{"mmr", 308, 94}, {"ops", 64, 40}, {"refine0", 60, 30}, {"refine1", 60, 30},
	{"textarith", 90, 48}, {"texthuff", 90, 48}, {"textglobals", 90, 48}, {"halftone", 80, 48},
}

func readVector(t testing.TB, name string) (data, globals, want []byte) {
	data, err := os.ReadFile("testdata/" + name + ".jb2")
	if err != nil {
		t.Fatal(err)
	}
	if want, err = os.ReadFile("testdata/" + name + ".bits"); err != nil {
		t.Fatal(err)
	}
	globals, err = os.ReadFile("testdata/" + name + ".glb")
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return data, globals, want
}

func TestVectors(t *testing.T) {
	for _, v := range vectors {
		data, globals, want := readVector(t, v.name)
		stride := (v.w + 7) / 8
		dst := make([]byte, stride*v.h)
		if err := Decode(dst, v.w, v.h, stride, data, globals, 1<<24); err != nil {
			t.Errorf("%s: %v", v.name, err)
			continue
		}
		if !bytes.Equal(dst, want) {
			for i := range dst {
				if dst[i] != want[i] {
					t.Errorf("%s: first difference in row %d, byte %d: %08b, want %08b", v.name, i/stride, i%stride, dst[i], want[i])
					break
				}
			}
		}
	}
}

// TestTruncated decodes every vector cut at every length: each decodes or
// fails, without panicking.
func TestTruncated(t *testing.T) {
	for _, v := range vectors {
		data, globals, _ := readVector(t, v.name)
		stride := (v.w + 7) / 8
		dst := make([]byte, stride*v.h)
		for n := range data {
			Decode(dst, v.w, v.h, stride, data[:n], globals, 1<<24)
		}
	}
}

func TestBudget(t *testing.T) {
	for _, v := range vectors {
		data, globals, _ := readVector(t, v.name)
		stride := (v.w + 7) / 8
		if err := Decode(make([]byte, stride*v.h), v.w, v.h, stride, data, globals, 100); err != errBudget {
			t.Errorf("%s: %v with a budget of 100, want %v", v.name, err, errBudget)
		}
	}
}

func TestBadPage(t *testing.T) {
	data, globals, _ := readVector(t, "generic0")
	if Decode(make([]byte, 10), 97, 41, 13, data, globals, 1<<24) == nil {
		t.Error("decoded into a short destination")
	}
	if Decode(nil, 97, 41, 13, nil, nil, 1<<24) == nil {
		t.Error("decoded no data")
	}
}

func FuzzDecode(f *testing.F) {
	for _, v := range vectors {
		data, globals, _ := readVector(f, v.name)
		f.Add(data, globals)
	}
	dst := make([]byte, 13*41)
	f.Fuzz(func(t *testing.T, data, globals []byte) {
		Decode(dst, 97, 41, 13, data, globals, 1<<22)
	})
}

func BenchmarkDecode(b *testing.B) {
	for _, name := range []string{"generic0", "generic0tp", "mmr", "refine0", "textarith", "texthuff", "halftone"} {
		var w, h int
		for _, v := range vectors {
			if v.name == name {
				w, h = v.w, v.h
			}
		}
		data, globals, _ := readVector(b, name)
		stride := (w + 7) / 8
		dst := make([]byte, stride*h)
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(dst)))
			for b.Loop() {
				if err := Decode(dst, w, h, stride, data, globals, 1<<24); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
