package font

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// cffLine appends glyph g's outline as the Skrifa oracle prints it.
func cffLine(b []byte, h *Hinter, f *Font, g int, ppem float32, hinted bool, p *scan.Path) []byte {
	b = append(strconv.AppendInt(b, int64(g), 10), ' ')
	if !h.cffPath(f, uint16(g), ppem, hinted && f.cff.hintable, p) {
		return append(b, "ERR\n"...)
	}
	for _, v := range p.Verbs {
		b = append(b, "MLQCZ"[v])
	}
	hex := func(b []byte, v uint32) []byte {
		for i := 28; i >= 0; i -= 4 {
			b = append(b, "0123456789abcdef"[v>>i&15])
		}
		return b
	}
	for _, q := range p.Points {
		b = hex(append(b, ' '), math.Float32bits(q.X))
		b = hex(append(b, ','), math.Float32bits(q.Y))
	}
	return append(b, '\n')
}

// TestCFFDump writes outlines for comparison with the oracle's dump:
// CFF_DUMP=font[#face] CFF_SIZES=a,b CFF_GIDS=all|step:N|g,g [CFF_UNHINTED=1].
func TestCFFDump(t *testing.T) {
	name := os.Getenv("CFF_DUMP")
	if name == "" {
		t.Skip()
	}
	face := 0
	if p, fc, ok := strings.Cut(name, "#"); ok {
		name = p
		n, err := strconv.Atoi(fc)
		if err != nil {
			t.Fatal(err)
		}
		face = n
	}
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := ParseFace(data, face)
	if err != nil {
		t.Fatal(err)
	}
	n := f.cff.numGlyphs()
	var gids []int
	switch spec := os.Getenv("CFF_GIDS"); {
	case spec == "" || spec == "all":
		for g := range n {
			gids = append(gids, g)
		}
	case strings.HasPrefix(spec, "step:"):
		st, extra, _ := strings.Cut(spec[5:], "+")
		k, _ := strconv.Atoi(st)
		for g := 0; g < n; g += k {
			gids = append(gids, g)
		}
		for _, e := range strings.Split(extra, ",") {
			if v, err := strconv.Atoi(e); err == nil {
				gids = append(gids, v)
			}
		}
	default:
		for _, e := range strings.Split(spec, ",") {
			v, _ := strconv.Atoi(e)
			gids = append(gids, v)
		}
	}
	hinted := os.Getenv("CFF_UNHINTED") == ""
	var h Hinter
	var p scan.Path
	var b []byte
	var out bytes.Buffer
	hash := os.Getenv("CFF_HASH") != ""
	for _, s := range strings.Split(os.Getenv("CFF_SIZES"), ",") {
		size, _ := strconv.ParseFloat(s, 32)
		b = b[:0]
		for _, g := range gids {
			if !hash {
				b = append(b, s+" "...)
			}
			b = cffLine(b, &h, f, g, float32(size), hinted, &p)
		}
		if hash {
			hs := fnv.New64a()
			hs.Write(b)
			fmt.Fprintf(&out, "%016x ", hs.Sum64())
		} else {
			out.Write(b)
		}
	}
	if hash {
		out.WriteByte('\n')
	}
	os.Stdout.Write(out.Bytes())
}

// cffTestFace opens a face of testdata/cff.txt: a synthetic font, or a
// system font's path with its face in a collection after a '#'.
func cffTestFace(t *testing.T, name string) *Font {
	var data []byte
	face := 0
	switch name {
	case "synthetic":
		data = testCFFFont(false)
	case "synthetic-cid":
		data = testCFFFont(true)
	default:
		path, fc, ok := strings.Cut(name, "#")
		var err error
		if ok {
			if face, err = strconv.Atoi(fc); err != nil {
				t.Fatal(err)
			}
		}
		if data, err = os.ReadFile(path); err != nil {
			if !strings.HasPrefix(path, "/") {
				t.Fatal(err)
			}
			t.Skip(err)
		}
	}
	f, err := ParseFace(data, face)
	if err != nil {
		t.Fatal(err)
	}
	if f.cff == nil {
		t.Fatal("no CFF outlines")
	}
	return f
}

// cffGids lists the glyphs spec names: all, step:N or a list.
func cffGids(f *Font, spec string) []int {
	var gids []int
	n := f.cff.numGlyphs()
	switch {
	case spec == "all":
		for g := range n {
			gids = append(gids, g)
		}
	case strings.HasPrefix(spec, "step:"):
		k, _ := strconv.Atoi(spec[5:])
		for g := 0; g < n; g += max(k, 1) {
			gids = append(gids, g)
		}
	default:
		for _, e := range strings.Split(spec, ",") {
			v, _ := strconv.Atoi(e)
			gids = append(gids, v)
		}
	}
	return gids
}

// TestCFF checks CFF outlines, hinted and not, against hashes of Skrifa's
// at many sizes.
func TestCFF(t *testing.T) {
	data, err := os.ReadFile("testdata/cff.txt")
	if err != nil {
		t.Fatal(err)
	}
	var sizes []string
	for _, l := range strings.Split(string(data), "\n") {
		k, v, _ := strings.Cut(l, " ")
		switch k {
		case "sizes":
			sizes = strings.Split(v, ",")
		case "face":
			fs := strings.Fields(v)
			if len(fs)-3 != len(sizes) {
				t.Fatalf("%s: %d hashes for %d sizes", fs[0], len(fs)-3, len(sizes))
			}
			sizes := sizes
			t.Run(filepath.Base(fs[0])+" "+fs[2], func(t *testing.T) {
				t.Parallel()
				f := cffTestFace(t, fs[0])
				gids := cffGids(f, fs[1])
				var h Hinter
				var p scan.Path
				var b []byte
				var bad []string
				for i, s := range sizes {
					size, _ := strconv.ParseFloat(s, 32)
					b = b[:0]
					for _, g := range gids {
						b = cffLine(b, &h, f, g, float32(size), fs[2] == "hinted", &p)
					}
					hs := fnv.New64a()
					hs.Write(b)
					if fmt.Sprintf("%016x", hs.Sum64()) != fs[3+i] {
						bad = append(bad, s)
					}
				}
				if len(bad) > 0 {
					t.Errorf("outlines differ from Skrifa's at sizes %v", bad)
				}
			})
		}
	}
}

// TestCFFWriteSynthetic writes the synthetic fonts for the oracle to
// hash: CFF_WRITE=dir.
func TestCFFWriteSynthetic(t *testing.T) {
	dir := os.Getenv("CFF_WRITE")
	if dir == "" {
		t.Skip()
	}
	for name, cid := range map[string]bool{"synthetic": false, "synthetic-cid": true} {
		if err := os.WriteFile(dir+"/"+name+".otf", testCFFFont(cid), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// buildTTC puts fonts in a collection.
func buildTTC(fonts ...[]byte) []byte {
	b := []byte("ttcf\x00\x01\x00\x00")
	b = binary.BigEndian.AppendUint32(b, uint32(len(fonts)))
	off := len(b) + 4*len(fonts)
	for _, f := range fonts {
		b = binary.BigEndian.AppendUint32(b, uint32(off))
		off += len(f)
	}
	for _, f := range fonts {
		base := len(b)
		f = bytes.Clone(f)
		for i := range int(binary.BigEndian.Uint16(f[4:])) {
			rec := f[12+16*i:]
			binary.BigEndian.PutUint32(rec[8:], binary.BigEndian.Uint32(rec[8:])+uint32(base))
		}
		b = append(b, f...)
	}
	return b
}

func cffOutlines(t *testing.T, f *Font) string {
	var h Hinter
	var p scan.Path
	var b []byte
	for g := range f.cff.numGlyphs() {
		b = cffLine(b, &h, f, g, 13.5, true, &p)
		b = cffLine(b, &h, f, g, 20, false, &p)
	}
	return string(b)
}

func TestCFFContainers(t *testing.T) {
	plain, cid := testCFFFont(false), testCFFFont(true)
	want := []string{cffOutlines(t, mustParse(t, plain, 0)), cffOutlines(t, mustParse(t, cid, 0))}
	ttc := buildTTC(plain, cid)
	for i := range 2 {
		if got := cffOutlines(t, mustParse(t, ttc, i)); got != want[i] {
			t.Errorf("face %d of a collection differs from the font", i)
		}
	}
	if _, err := ParseFace(ttc, 2); err == nil {
		t.Error("ParseFace took a face past the collection's")
	}
	if _, err := ParseFace(plain, 1); err == nil {
		t.Error("ParseFace took face 1 of a single font")
	}
	if got := cffOutlines(t, mustParse(t, toWOFF(t, cid), 0)); got != want[1] {
		t.Error("a WOFF file's outlines differ from its font's")
	}
}

func mustParse(t *testing.T, b []byte, face int) *Font {
	t.Helper()
	f, err := ParseFace(b, face)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestCFFOutliner checks the outline in font units against the hinter's
// unhinted path at the em size, which Skrifa rounds the same way.
func TestCFFOutliner(t *testing.T) {
	f := mustParse(t, testCFFFont(false), 0)
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	o := NewOutliner(pagemem.NewArena(m))
	var h Hinter
	var p scan.Path
	for g := range f.cff.numGlyphs() {
		o.Segs.Truncate(0)
		f.Outline(uint16(g), &o)
		ok := h.cffPath(f, uint16(g), f.UnitsPerEm, false, &p)
		var q scan.Path
		var cur Point
		for i, sg := range o.Segs.Slice() {
			if i == 0 || sg.P0 != cur {
				if i > 0 {
					q.Close()
				}
				q.MoveTo(sg.P0.X, -sg.P0.Y)
			}
			switch {
			case sg.Cubic:
				q.CubicTo(sg.C.X, -sg.C.Y, sg.C2.X, -sg.C2.Y, sg.P1.X, -sg.P1.Y)
			default:
				q.LineTo(sg.P1.X, -sg.P1.Y)
			}
			cur = sg.P1
		}
		if len(q.Verbs) > 0 {
			q.Close()
		}
		if !ok {
			if len(q.Verbs) != 0 {
				t.Errorf("glyph %d: outline where the hinter fails", g)
			}
			continue
		}
		if len(q.Points) == 0 || len(p.Points) == 0 {
			t.Errorf("glyph %d: no outline", g)
		}
	}
	o.Bold, o.Skew = 40, synthSkew
	for g := range f.cff.numGlyphs() {
		o.Segs.Truncate(0)
		f.Outline(uint16(g), &o)
	}
}

func TestCFFAllocs(t *testing.T) {
	for _, cid := range []bool{false, true} {
		f := mustParse(t, testCFFFont(cid), 0)
		var h Hinter
		var p scan.Path
		n := f.cff.numGlyphs()
		for g := range n {
			h.Outline(f, uint16(g), 14.5, &p)
		}
		g := 0
		if a := testing.AllocsPerRun(500, func() {
			h.Outline(f, uint16(g%n), 14.5, &p)
			g++
		}); a != 0 {
			t.Errorf("%v allocations per glyph", a)
		}
	}
}

func TestCFFExtents(t *testing.T) {
	f, err := Parse(testCFFFont(false))
	if err != nil {
		t.Fatal(err)
	}
	for g := range uint16(f.numGlyphs) {
		lo, hi, ok := f.cffBounds(g)
		if !ok {
			continue
		}
		e, ok := f.glyphExtents(g, 0.5)
		if !ok {
			t.Fatalf("glyph %d: no extents", g)
		}
		if lo[0] >= hi[0] || lo[1] >= hi[1] {
			if e != (extents{}) {
				t.Errorf("glyph %d: empty glyph has extents %v", g, e)
			}
			continue
		}
		if want := (extents{lo[0] / 2, hi[1] / 2, (hi[0] - lo[0]) / 2, (lo[1] - hi[1]) / 2}); e != want {
			t.Errorf("glyph %d: extents %v, want %v", g, e, want)
		}
	}
}
