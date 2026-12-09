package font

import (
	"math/bits"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/samyfodil/avrid/pagemem"
)

// TestShapeASCII checks Shape's path for printable ASCII against its
// general one, in every font at hand.
func TestShapeASCII(t *testing.T) {
	fonts, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if f, err := shapeFont("nogpos"); err == nil {
		fonts = append(fonts, f)
	}
	var files []string
	for _, g := range []string{"testdata/*.woff2", "testdata/*.otf", "../testdata/render/fonts/*", "../testdata/wpt/fonts/*.ttf", "../testdata/wpt/fonts/math/*.woff"} {
		m, _ := filepath.Glob(g)
		files = append(files, m...)
	}
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if f, err := Parse(b); err == nil {
			fonts = append(fonts, f)
		}
	}
	m, err := pagemem.New(1 << 24)
	if err != nil {
		t.Fatal(err)
	}
	sh := NewShaper(pagemem.NewArena(m))
	rng := rand.New(rand.NewPCG(1, 2))
	alphabets := [2]string{"  aeiouAEfiflffiTVWAYLTo.,;:-_()[]{}<>=+*/\\|&^%$#@!?'\"`~0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ", " AVATAR Wave Type yoke LT.,-()"}
	fast := 0
	defer func() { asciiFast = true }()
	for fi, f := range fonts {
		for k := range 4000 {
			alphabet := alphabets[k%2]
			text := make([]byte, 1+rng.IntN(12))
			for i := range text {
				text[i] = alphabet[rng.IntN(len(alphabet))]
			}
			o := ShapeOptions{Scale: []float32{1, 16.0 / 2048, 13.5 / 1000, 0.01}[k/2%4], Round: k&8 != 0, NoLiga: k&16 != 0, NoKern: k&32 != 0, Script: uint8(k / 64 % 3)}
			asciiFast = true
			got := slices.Clone(sh.Shape(f, text, 0, len(text), o))
			asciiFast = false
			want := slices.Clone(sh.Shape(f, text, 0, len(text), o))
			if !slices.Equal(got, want) {
				t.Fatalf("font %d %+v %q:\n got %v\nwant %v", fi, o, text, got, want)
			}
		}
		if p := f.plan(planKey{script: tag("latn")}); p.ascii != nil {
			fast += asciiLen - bits.OnesCount64(p.asciiSlow[0]) - bits.OnesCount64(p.asciiSlow[1])
		}

	}
	t.Logf("%d of %d fonts' ASCII characters take the fast path", fast, len(fonts)*asciiLen)
}
