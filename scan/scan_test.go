package scan

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"testing"
)

// testdata/golden.bin.gz holds paths with the masks Skia draws for them
// (an antialiased black paint on a zeroed A8 surface, the path drawn
// through a scale and translate matrix), and some drawn aliased.
type golden struct {
	w, h           int
	evenOdd        bool
	aliased        bool
	sx, sy, tx, ty float32
	path           Path
	want           []byte
}

func loadGolden(t testing.TB) []golden {
	name := os.Getenv("SCAN_GOLDEN")
	if name == "" {
		name = "testdata/golden.bin.gz"
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(data)
	var magic [4]byte
	var n uint32
	read := func(v any) {
		if err := binary.Read(r, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	read(&magic)
	if string(magic[:]) != "SCN1" {
		t.Fatal("bad golden file")
	}
	read(&n)
	cases := make([]golden, n)
	for i := range cases {
		c := &cases[i]
		var hdr struct {
			W, H           uint16
			Flags          uint8
			Sx, Sy, Tx, Ty float32
		}
		read(&hdr)
		c.w, c.h = int(hdr.W), int(hdr.H)
		c.evenOdd, c.aliased = hdr.Flags&1 != 0, hdr.Flags&2 != 0
		c.sx, c.sy, c.tx, c.ty = hdr.Sx, hdr.Sy, hdr.Tx, hdr.Ty
		var nv, np uint32
		read(&nv)
		c.path.Verbs = make([]Verb, nv)
		read(c.path.Verbs)
		read(&np)
		c.path.Points = make([]Point, np)
		read(c.path.Points)
		c.want = make([]byte, c.w*c.h)
		read(c.want)
	}
	return cases
}

func (c *golden) draw(f *Filler, dst []byte) {
	p := c.path
	p.Points = append([]Point(nil), p.Points...)
	if c.sx != 1 || c.sy != 1 || c.tx != 0 || c.ty != 0 {
		p.ScaleTranslate(c.sx, c.sy, c.tx, c.ty)
	}
	if c.aliased {
		c.drawTiled(f, &p, dst)
		return
	}
	rule := NonZero
	if c.evenOdd {
		rule = EvenOdd
	}
	f.Fill(&p, rule, dst, c.w, c.h, c.w)
}

// drawTiled draws aliased in the tiles SkDrawTiler splits a surface into
// when it is wider or taller than 8191 pixels.
func (c *golden) drawTiled(f *Filler, p *Path, dst []byte) {
	const tile = 8191
	if c.w <= tile && c.h <= tile {
		if bounds, ok := f.prepare(p, dst, c.w, c.h, c.w); ok {
			f.fillPathBW(bounds, c.evenOdd)
		}
		return
	}
	l, t := p.Points[0].X, p.Points[0].Y
	r, b := l, t
	for _, q := range p.Points {
		l, t = min(l, q.X), min(t, q.Y)
		r, b = max(r, q.X), max(b, q.Y)
	}
	sb := irect{
		max(0, floatSat2int(float32(math.Floor(float64(l))))),
		max(0, floatSat2int(float32(math.Floor(float64(t))))),
		min(int32(c.w), floatSat2int(float32(math.Ceil(float64(r))))),
		min(int32(c.h), floatSat2int(float32(math.Ceil(float64(b))))),
	}
	if sb.l >= sb.r || sb.t >= sb.b {
		return
	}
	src := p.Points
	tp := Path{Verbs: p.Verbs, Points: make([]Point, len(src))}
	for oy := sb.t; oy < sb.b; oy += tile {
		for ox := sb.l; ox < sb.r; ox += tile {
			tw, th := min(tile, c.w-int(ox)), min(tile, c.h-int(oy))
			copy(tp.Points, src)
			tp.ScaleTranslate(1, 1, -float32(ox), -float32(oy))
			if bounds, ok := f.prepare(&tp, dst[int(oy)*c.w+int(ox):], tw, th, c.w); ok {
				f.fillPathBW(bounds, c.evenOdd)
			}
		}
	}
}

func TestGolden(t *testing.T) {
	cases := loadGolden(t)
	f := Filler{lowp: true}
	bad := 0
	for i := range cases {
		c := &cases[i]
		got := make([]byte, c.w*c.h)
		c.draw(&f, got)
		if bytes.Equal(got, c.want) {
			continue
		}
		bad++
		n, first := 0, -1
		for j := range got {
			if got[j] != c.want[j] {
				if first < 0 {
					first = j
				}
				n++
			}
		}
		if bad <= 10 {
			t.Errorf("case %d (%dx%d evenOdd=%v aliased=%v, %d verbs): %d pixels differ, first at (%d,%d): got %d want %d",
				i, c.w, c.h, c.evenOdd, c.aliased, len(c.path.Verbs), n, first%c.w, first/c.w, got[first], c.want[first])
			if os.Getenv("SCAN_DUMP") != "" && c.w*c.h <= 4096 {
				t.Log("\n" + dumpDiff(got, c.want, c.w, c.h))
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d cases differ", bad, len(cases))
	}
}

func dumpDiff(got, want []byte, w, h int) string {
	var b bytes.Buffer
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			g, e := got[y*w+x], want[y*w+x]
			if g == e {
				fmt.Fprintf(&b, " %3d    ", g)
			} else {
				fmt.Fprintf(&b, " %3d/%3d", g, e)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestAliasedFallback(t *testing.T) {
	var p Path
	p.MoveTo(-10.3, -10.7)
	p.QuadTo(4000, 9, 9010.2, 1)
	p.LineTo(2700, 12.9)
	p.Close()
	var f Filler
	got := make([]byte, 9000*3)
	want := make([]byte, 9000*3)
	f.Fill(&p, NonZero, got, 9000, 3, 9000)
	if bounds, ok := f.prepare(&p, want, 9000, 3, 9000); ok {
		f.fillPathBW(bounds, false)
	}
	if !bytes.Equal(got, want) || bytes.Count(got, []byte{255}) == 0 {
		t.Error("a path wider than 8191 pixels should fill aliased")
	}
}

func TestNoAlloc(t *testing.T) {
	cases := loadGolden(t)
	var f Filler
	bufs := make([][]byte, len(cases))
	paths := make([]Path, len(cases))
	for i := range cases {
		bufs[i] = make([]byte, cases[i].w*cases[i].h)
		paths[i] = cases[i].path
		paths[i].Points = append([]Point(nil), paths[i].Points...)
		paths[i].ScaleTranslate(cases[i].sx, cases[i].sy, cases[i].tx, cases[i].ty)
		f.Fill(&paths[i], NonZero, bufs[i], cases[i].w, cases[i].h, cases[i].w)
	}
	allocs := testing.AllocsPerRun(3, func() {
		for i := range cases {
			f.Fill(&paths[i], NonZero, bufs[i], cases[i].w, cases[i].h, cases[i].w)
		}
	})
	if allocs != 0 {
		t.Errorf("%v allocations per run", allocs)
	}
}

func TestHostile(t *testing.T) {
	var f Filler
	dst := make([]byte, 64*64)
	inf := float32(math.Inf(1))
	nan := float32(math.NaN())
	for _, p := range []Path{
		{Verbs: []Verb{Move, Line, Line, Close}, Points: []Point{{0, 0}, {nan, 3}, {5, 5}}},
		{Verbs: []Verb{Move, Line, Line, Close}, Points: []Point{{0, 0}, {inf, 3}, {5, 5}}},
		{Verbs: []Verb{Line, Line, Close, Line, Quad}, Points: []Point{{10, 0}, {5, 5}, {3, 50}, {60, 60}}},
		{Verbs: []Verb{Cubic, Close, Close, Move, Move}, Points: []Point{{10, 0}}},
		{Verbs: []Verb{Move, Verb(9), Line}, Points: []Point{{1, 1}, {50, 3}}},
	} {
		f.Fill(&p, NonZero, dst, 64, 64, 64)
		f.Fill(&p, EvenOdd, dst, 64, 64, 64)
	}
	var many Path
	many.MoveTo(0, 0)
	for i := 0; i < 1000000; i++ {
		many.LineTo(float32(i%977)*0.0657, float32(i%613)*0.1)
	}
	f.Fill(&many, NonZero, dst, 64, 64, 64)
}

func FuzzFill(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, uint16(40), uint16(30), false)
	f.Add([]byte("some longer seed with \xff\x7f\x80 bytes in it, 0123456789abcdef"), uint16(9000), uint16(2), true)
	var fl Filler
	f.Fuzz(func(t *testing.T, data []byte, w, h uint16, evenOdd bool) {
		w, h = w%9100+1, h%9100+1
		if int(w)*int(h) > 1<<20 {
			h = uint16((1 << 20) / int(w))
		}
		var p Path
		for len(data) >= 9 {
			v := Verb(data[0] % 6)
			x := math.Float32frombits(binary.LittleEndian.Uint32(data[1:]))
			y := math.Float32frombits(binary.LittleEndian.Uint32(data[5:]))
			if data[0]&0x80 == 0 {
				x = float32(int8(data[1])) + float32(data[2])/256
				y = float32(int8(data[5])) + float32(data[6])/256
				if data[0]&0x40 != 0 {
					x *= 300
					y *= 300
				}
			}
			data = data[9:]
			p.Verbs = append(p.Verbs, v)
			for i := 0; i < ptsInVerb(v); i++ {
				p.Points = append(p.Points, Point{x + float32(i), y - float32(i)})
			}
		}
		buf := make([]byte, int(w)*int(h)+8)
		for i := range buf {
			buf[i] = 0
		}
		buf[len(buf)-1] = 0xAA
		rule := NonZero
		if evenOdd {
			rule = EvenOdd
		}
		fl.Fill(&p, rule, buf[:int(w)*int(h)], int(w), int(h), int(w))
		if buf[len(buf)-1] != 0xAA {
			t.Fatal("wrote past the buffer")
		}
		clear(buf[:int(w)*int(h)])
		fl.FillDevice(&p, rule, buf[:int(w)*int(h)], int(w), int(h), int(w), int(h)%700-100, int(w)%700-100)
		if buf[len(buf)-1] != 0xAA {
			t.Fatal("wrote past the buffer from an origin")
		}
	})
}

func BenchmarkGolden(b *testing.B) {
	cases := loadGolden(b)
	var f Filler
	bufs := make([][]byte, len(cases))
	paths := make([]Path, len(cases))
	for i := range cases {
		bufs[i] = make([]byte, cases[i].w*cases[i].h)
		paths[i] = cases[i].path
		paths[i].Points = append([]Point(nil), paths[i].Points...)
		paths[i].ScaleTranslate(cases[i].sx, cases[i].sy, cases[i].tx, cases[i].ty)
	}
	b.ResetTimer()
	for b.Loop() {
		for i := range cases {
			f.Fill(&paths[i], NonZero, bufs[i], cases[i].w, cases[i].h, cases[i].w)
		}
	}
}
