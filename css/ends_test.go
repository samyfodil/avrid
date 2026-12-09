package css

import (
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/pagemem"
)

// FuzzBlockEnds checks the parser ends each block where walking its tokens
// does, from any token and with any end.
func FuzzBlockEnds(f *testing.F) {
	for _, s := range []string{"a(b[c]{d}e)f", "( ] ) [ ( } ] )", "{ ( }", "f(g(h(", "]})", "{[(", "a{b(c}d)e}"} {
		f.Add(s)
	}
	m, err := pagemem.New(64 << 20)
	if err != nil {
		f.Fatal(err)
	}
	a := pagemem.NewArena(m)
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 256 {
			return
		}
		defer a.Reset()
		toks := tokenize(a, src)
		ends := blockEnds(a, toks)
		for end := 0; end <= len(toks); end++ {
			for i := 0; i < end; i++ {
				walk := parser{t: toks, i: i, end: end}
				walk.component()
				table := parser{t: toks, i: i, end: end, ends: ends}
				table.component()
				if walk.i != table.i {
					t.Fatalf("%q: the component at token %d, to %d, ends at %d, walked to %d", src, i, end, table.i, walk.i)
				}
			}
		}
	})
}

// TestDeepNesting checks blocks, functions and nested selectors 5000 deep
// apply as Chrome 143 applies them, and that the parser takes time in
// proportion to a sheet's size however deep it nests.
func TestDeepNesting(t *testing.T) {
	a := newArena(t)
	doc := parseDoc(t, a, `<!doctype html><p id=p>x</p>`)
	for _, c := range []struct {
		name, src string
	}{
		{"@media", strings.Repeat("@media screen{", 5000) + "p{color:red}" + strings.Repeat("}", 5000)},
		{":is", strings.Repeat(":is(", 5000) + "p" + strings.Repeat(")", 5000) + "{color:red}"},
		{"media query", "@media " + strings.Repeat("(", 5000) + "min-width: 100px" + strings.Repeat(")", 5000) + "{p{color:red}}"},
	} {
		s := NewSheet(a, Media{Width: 800, Height: 600}, testProps)
		s.Add([]byte(c.src), "")
		s.Finish()
		if n := s.Rules.Len(); n != 1 || ids(doc, s, 0) != "p" {
			t.Errorf("%s 5000 deep: %d rules, want one matching p", c.name, n)
		}
	}
	m, err := pagemem.New(512 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	src := strings.Repeat(":is(", 100000) + "p" + strings.Repeat(")", 100000) + "{color:red}"
	start := time.Now()
	s := NewSheet(pagemem.NewArena(m), Media{Width: 800, Height: 600}, testProps)
	s.Add([]byte(src), "")
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("a selector 100000 deep took %v to parse", d)
	}
}
