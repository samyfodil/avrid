package font

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/samyfodil/avrid/scan"
)

// ahLine formats glyph g's hinted outline as the Skrifa oracle prints it:
// the glyph id, the verbs, then each point's float32 bits.
func ahLine(b *bytes.Buffer, h *Hinter, f *Font, g int, ppem float32, p *scan.Path) {
	fmt.Fprintf(b, "%d ", g)
	if !h.Outline(f, uint16(g), ppem, p) {
		b.WriteString("ERR\n")
		return
	}
	for _, v := range p.Verbs {
		b.WriteByte("MLQCZ"[v])
	}
	for _, q := range p.Points {
		fmt.Fprintf(b, " %08x,%08x", math.Float32bits(q.X), math.Float32bits(q.Y))
	}
	b.WriteByte('\n')
}

func ahFace(t *testing.T, name string) *Font {
	if strings.HasPrefix(name, "/") {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Skip(err)
		}
		f, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f, err := load(name)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

type ahExpect struct {
	face   string
	sizes  []string
	hashes []string
}

func ahExpected(t *testing.T) ([]ahExpect, []string) {
	data, err := os.ReadFile("testdata/autohint.txt")
	if err != nil {
		t.Fatal(err)
	}
	var faces []ahExpect
	var outlines, sizes []string
	for _, l := range strings.Split(string(data), "\n") {
		k, v, _ := strings.Cut(l, " ")
		switch k {
		case "sizes":
			sizes = strings.Split(v, ",")
		case "face":
			fs := strings.Fields(v)
			if len(fs)-1 != len(sizes) {
				t.Fatalf("%s: %d hashes for %d sizes", fs[0], len(fs)-1, len(sizes))
			}
			faces = append(faces, ahExpect{fs[0], sizes, fs[1:]})
		case "outline":
			outlines = append(outlines, v)
		}
	}
	return faces, outlines
}

// TestAutohint compares every glyph's hinted outline against FNV-1a hashes
// of Skrifa 0.44's, set up as Chrome sets it up and drawn through Skia's
// pen, at a spread of sizes or, with AUTOHINT_FULL set, at every quarter
// pixel from 6 to 48. Faces named by path are skipped where not installed.
func TestAutohint(t *testing.T) {
	faces, _ := ahExpected(t)
	full := os.Getenv("AUTOHINT_FULL") != ""
	quick := map[string]bool{"6": true, "9.25": true, "10.75": true, "12": true, "13.25": true, "14.5": true, "16": true, "21.5": true, "33": true, "48": true}
	for _, e := range faces {
		t.Run(strings.TrimSuffix(e.face[strings.LastIndex(e.face, "/")+1:], ".ttf"), func(t *testing.T) {
			t.Parallel()
			f := ahFace(t, e.face)
			var h Hinter
			var p scan.Path
			var b bytes.Buffer
			for i, s := range e.sizes {
				if !full && len(e.sizes) > len(quick) && !quick[s] {
					continue
				}
				ppem, err := strconv.ParseFloat(s, 32)
				if err != nil {
					t.Fatal(err)
				}
				sum := fnv.New64a()
				for g := range f.numGlyphs {
					b.Reset()
					ahLine(&b, &h, f, g, float32(ppem), &p)
					sum.Write(b.Bytes())
				}
				if got := fmt.Sprintf("%016x", sum.Sum64()); got != e.hashes[i] {
					t.Errorf("size %s: hash %s, want %s", s, got, e.hashes[i])
				}
			}
		})
	}
}

// TestAutohintOutlines checks a few outlines point for point, so a failure
// shows what differs.
func TestAutohintOutlines(t *testing.T) {
	_, outlines := ahExpected(t)
	var h Hinter
	var p scan.Path
	var b bytes.Buffer
	for _, o := range outlines {
		fs := strings.SplitN(o, " ", 3)
		f := ahFace(t, fs[0])
		ppem, err := strconv.ParseFloat(fs[1], 32)
		if err != nil {
			t.Fatal(err)
		}
		g, err := strconv.Atoi(strings.Fields(fs[2])[0])
		if err != nil {
			t.Fatal(err)
		}
		b.Reset()
		ahLine(&b, &h, f, g, float32(ppem), &p)
		if got := strings.TrimSuffix(b.String(), "\n"); got != fs[2] {
			t.Errorf("%s at %s:\ngot  %s\nwant %s", fs[0], fs[1], got, fs[2])
		}
	}
}

// TestAutohintDump writes every glyph's hinted outline for the font file
// $AHDUMP_FONT at the sizes in $AHDUMP_SIZES to $AHDUMP_OUT, prefixed by
// the size, for diffing against the oracle's dump.
func TestAutohintDump(t *testing.T) {
	path := os.Getenv("AHDUMP_FONT")
	if path == "" {
		t.Skip("AHDUMP_FONT not set")
	}
	f := ahFace(t, path)
	out, err := os.Create(os.Getenv("AHDUMP_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	w := bufio.NewWriter(out)
	defer w.Flush()
	var h Hinter
	var p scan.Path
	var b bytes.Buffer
	for _, s := range strings.Split(os.Getenv("AHDUMP_SIZES"), ",") {
		ppem, err := strconv.ParseFloat(s, 32)
		if err != nil {
			t.Fatal(err)
		}
		for g := range f.numGlyphs {
			b.Reset()
			ahLine(&b, &h, f, g, float32(ppem), &p)
			w.WriteString(s + " ")
			w.Write(b.Bytes())
		}
	}
}

func TestAutohintConcurrent(t *testing.T) {
	f := ahFace(t, "noto-r")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var h Hinter
			var p scan.Path
			for g := range 200 {
				h.Outline(f, uint16(g), 13, &p)
			}
		}()
	}
	wg.Wait()
}

func TestAutohintAllocs(t *testing.T) {
	f := ahFace(t, "dejavu-r")
	var h Hinter
	var p scan.Path
	for g := range f.numGlyphs {
		h.Outline(f, uint16(g), 14.5, &p)
	}
	g := 0
	if n := testing.AllocsPerRun(2000, func() {
		h.Outline(f, uint16(g%f.numGlyphs), 14.5, &p)
		g++
	}); n != 0 {
		t.Errorf("%v allocations per glyph", n)
	}
}

func BenchmarkHinter(b *testing.B) {
	f, err := load("dejavu-r")
	if err != nil {
		b.Fatal(err)
	}
	var h Hinter
	var p scan.Path
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		h.Outline(f, uint16(i%f.numGlyphs), 13.25, &p)
	}
}

func ahGunzip(f *testing.F, z []byte) []byte {
	r, err := gzip.NewReader(bytes.NewReader(z))
	if err != nil {
		f.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		f.Fatal(err)
	}
	return b
}

func FuzzAutohint(f *testing.F) {
	for _, name := range []string{"dejavu-r", "arabic-r"} {
		z, err := data.ReadFile("data/" + name + ".ttf.gz")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(ahGunzip(f, z), uint16(68), float32(13.25))
	}
	f.Add(buildFont([][]byte{nil, squareGlyph(), compositeOf(1, 3), compositeOf(3, 2)}), uint16(2), float32(16))
	f.Add(testCFFFont(false), uint16(4), float32(13.25))
	f.Add(testCFFFont(true), uint16(3), float32(9.5))
	if b, err := os.ReadFile("testdata/cff2var.otf"); err == nil {
		f.Add(b, uint16(1), float32(11))
	}
	f.Fuzz(func(t *testing.T, b []byte, g uint16, ppem float32) {
		fn, err := Parse(b)
		if err != nil {
			return
		}
		var h Hinter
		var p scan.Path
		for _, gg := range []uint16{g, 0, 1, g + 1, uint16(fn.numGlyphs - 1), 0xffff} {
			h.Outline(fn, gg, ppem, &p)
			h.Outline(fn, gg, 9, &p)
		}
	})
}
