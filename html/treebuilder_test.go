package html

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

type treeCase struct {
	file      string
	line      int
	data      string
	fragment  string // context element, "" for a document
	scripting int    // 0: no flag, 1: script-off, 2: script-on
	want      string
}

func readTreeCases(t testing.TB) []treeCase {
	files, err := filepath.Glob("../testdata/html5lib-tests/tree-construction/*.dat")
	if err != nil || len(files) == 0 {
		t.Fatalf("no tree-construction tests: %v", err)
	}
	var cases []treeCase
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := string(src)
		line := 1
		for _, chunk := range strings.Split(text, "\n\n#data\n") {
			if !strings.HasPrefix(chunk, "#data\n") {
				chunk = "#data\n" + chunk
			} else {
				line-- // the first chunk keeps its own #data line
			}
			c := parseTreeCase(chunk)
			c.file, c.line = filepath.Base(f), line+1
			cases = append(cases, c)
			line += strings.Count(chunk, "\n") + 1
		}
	}
	return cases
}

func parseTreeCase(chunk string) treeCase {
	var c treeCase
	lines := strings.Split(chunk, "\n")
	section := ""
	var data, doc []string
	for _, l := range lines {
		switch l {
		case "#data", "#errors", "#new-errors", "#document-fragment", "#document":
			section = l
			continue
		case "#script-off":
			c.scripting = 1
			continue
		case "#script-on":
			c.scripting = 2
			continue
		}
		switch section {
		case "#data":
			data = append(data, l)
		case "#document-fragment":
			c.fragment = l
		case "#document":
			doc = append(doc, l)
		}
	}
	c.data = strings.Join(data, "\n")
	c.want = strings.TrimRight(strings.Join(doc, "\n"), "\n")
	return c
}

func runTreeCase(t testing.TB, c treeCase) string { return runTreeCaseWith(t, c, true) }

// runTreeCaseWith runs c with or without the tree builder's fast path.
func runTreeCaseWith(t testing.TB, c treeCase, fast bool) string {
	m, err := pagemem.New(1 << 28)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	d := dom.New(pagemem.NewArena(m))
	scratch := pagemem.NewArena(m)
	opt := Options{Scripting: c.scripting == 2, noFastPath: !fast}
	var b strings.Builder
	if c.fragment == "" {
		ParseWith(d, []byte(c.data), scratch, opt)
		serialize(d, d.Root, 0, &b)
	} else {
		ns, name := dom.NSHTML, c.fragment
		if s, ok := strings.CutPrefix(name, "svg "); ok {
			ns, name = dom.NSSVG, s
		} else if s, ok := strings.CutPrefix(name, "math "); ok {
			ns, name = dom.NSMathML, s
		}
		ctx := d.NewElement(ns, dom.LookupTag(bytes.ToLower([]byte(name))), []byte(name))
		frag := ParseFragment(d, ctx, []byte(c.data), scratch, opt)
		serialize(d, frag, 0, &b)
	}
	return strings.TrimRight(b.String(), "\n")
}

// TestHTML5LibTreeConstruction runs every case in html5lib-tests/
// tree-construction (the scripted/ cases need a script engine and are not
// run). Parse errors are not checked.
func TestHTML5LibTreeConstruction(t *testing.T) {
	cases := readTreeCases(t)
	pass := 0
	failed := map[string]int{}
	for _, c := range cases {
		got := runTreeCase(t, c)
		if got == c.want {
			pass++
			continue
		}
		failed[c.file]++
		if _, ok := knownTreeFailures[c.data]; ok {
			continue
		}
		t.Errorf("%s:%d (fragment %q, scripting %d)\n%s\n--- got\n%s\n--- want\n%s", c.file, c.line, c.fragment, c.scripting, c.data, got, c.want)
	}
	t.Logf("tree construction: %d/%d passed; failing per file: %v", pass, len(cases), failed)
}

// knownTreeFailures lists inputs expected to fail, with the reason (see
// docs/html-parity.md).
// TestFastPath checks that the tree builder's fast path builds the same tree
// as the full algorithm for every tree-construction case.
func TestFastPath(t *testing.T) {
	for _, c := range readTreeCases(t) {
		if fast, full := runTreeCaseWith(t, c, true), runTreeCaseWith(t, c, false); fast != full {
			t.Errorf("%s:%d (fragment %q)\n%s\n--- fast\n%s\n--- full\n%s", c.file, c.line, c.fragment, c.data, fast, full)
		}
	}
}

func FuzzFastPath(f *testing.F) {
	addParseSeeds(f)
	f.Fuzz(func(t *testing.T, src, context string) {
		c := treeCase{data: src, fragment: context, scripting: 1 + len(src)%2}
		if fast, full := runTreeCaseWith(t, c, true), runTreeCaseWith(t, c, false); fast != full {
			t.Errorf("fragment %q\n%q\n--- fast\n%s\n--- full\n%s", c.fragment, src, fast, full)
		}
	})
}

var knownTreeFailures = map[string]string{}
