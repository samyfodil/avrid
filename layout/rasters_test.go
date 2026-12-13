package layout

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// TestRasters keeps more masks than a table first holds, finds them in
// the next layout, and drops those a layout did not use by the one after.
func TestRasters(t *testing.T) {
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var r Rasters
	r.Init(mem)
	path := func(i int) *scan.Path {
		var p scan.Path
		p.MoveTo(float32(i), 0)
		p.LineTo(float32(i)+4, 4)
		p.LineTo(float32(i), 4)
		return &p
	}
	mask := func(i int) []byte { return bytes.Repeat([]byte{byte(i)}, 16) }
	const n = 200
	r.begin()
	for i := range n {
		r.put(r.key(path(i), scan.NonZero, 4, 4, 0, 0, [4]int32{0, 0, 4, 4}, 0, &scan.Grid{}), mask(i), nil)
	}
	got := make([]byte, 16)
	r.begin()
	for i := range n {
		if i%2 == 0 {
			continue
		}
		if !r.get(r.key(path(i), scan.NonZero, 4, 4, 0, 0, [4]int32{0, 0, 4, 4}, 0, &scan.Grid{}), got, nil) || !bytes.Equal(got, mask(i)) {
			t.Fatalf("mask %d not kept: %v", i, got)
		}
	}
	if r.get(r.key(path(1), scan.EvenOdd, 4, 4, 0, 0, [4]int32{0, 0, 4, 4}, 0, &scan.Grid{}), got, nil) {
		t.Fatal("found by another rule")
	}
	if r.get(r.key(path(1), scan.NonZero, 4, 4, 0, 0, [4]int32{0, 0, 3, 4}, 0, &scan.Grid{}), got, nil) {
		t.Fatal("found by another clip")
	}
	r.begin()
	for i := range n {
		found := r.get(r.key(path(i), scan.NonZero, 4, 4, 0, 0, [4]int32{0, 0, 4, 4}, 0, &scan.Grid{}), got, nil)
		if found != (i%2 == 1) {
			t.Fatalf("mask %d found %v, used the layout before: %v", i, found, i%2 == 1)
		}
	}
}

// TestRastersMarks keeps a fill's marks with its mask, gives both back,
// from the layout after too, and tells it apart from the fill that did
// not mark.
func TestRastersMarks(t *testing.T) {
	mem, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	var r Rasters
	r.Init(mem)
	var p scan.Path
	p.MoveTo(0, 0)
	p.LineTo(4, 4)
	p.LineTo(0, 4)
	mask, marks := bytes.Repeat([]byte{7}, 16), bytes.Repeat([]byte{1}, 16)
	k := r.key(&p, scan.NonZero, 4, 4, 0, 0, [4]int32{0, 0, 4, 4}, 2, &scan.Grid{})
	k.size += 16
	r.begin()
	r.put(k, mask, marks)
	for range 2 {
		r.begin()
		gotMask, gotMarks := make([]byte, 16), make([]byte, 16)
		if !r.get(k, gotMask, gotMarks) || !bytes.Equal(gotMask, mask) || !bytes.Equal(gotMarks, marks) {
			t.Fatalf("got %v %v, want %v %v", gotMask, gotMarks, mask, marks)
		}
	}
	if r.get(r.key(&p, scan.NonZero, 4, 4, 0, 0, [4]int32{0, 0, 4, 4}, 0, &scan.Grid{}), make([]byte, 16), nil) {
		t.Error("the fill that did not mark found the one that did")
	}
}

// TestPackZeros packs masks with runs of zeros of every length up to
// past minZeros, at the start, middle and end, and unpacks each into a
// buffer holding other bytes.
func TestPackZeros(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 5))
	for range 2000 {
		var src []byte
		for range r.IntN(8) {
			src = append(src, make([]byte, r.IntN(2*minZeros+3))...)
			for range r.IntN(5) {
				src = append(src, byte(1+r.IntN(255)))
			}
		}
		dst := bytes.Repeat([]byte{0xee}, len(src))
		unpackZeros(dst, packZeros(nil, src))
		if !bytes.Equal(dst, src) {
			t.Fatalf("%v unpacked as %v", src, dst)
		}
	}
	line := make([]byte, 620*615)
	for y := range 615 {
		copy(line[y*620+y:], []byte{40, 255, 90})
	}
	if n := len(packZeros(nil, line)); n > 12*615 {
		t.Errorf("a diagonal line across 620×615 packs into %d bytes", n)
	}
}
