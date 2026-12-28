package js

import (
	"fmt"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestScriptsCompiledAhead checks that a page takes the classic scripts it
// runs compiled ahead, each once, but for one compiled from another source
// than the page fetched, and that Compile leaves small scripts and ones
// that do not parse for the page.
func TestScriptsCompiledAhead(t *testing.T) {
	pad := "\n// " + strings.Repeat("x", streamMin) + "\n"
	files := map[string]string{
		"https://x.test/a.js": "console.log('a', new Error().stack.includes('https://x.test/a.js'));" + pad,
		"https://x.test/b.js": "console.log('b fetched');" + pad,
		"https://x.test/c.js": "console.log('c');",
		"https://x.test/d.js": "console.log('d'" + pad,
	}
	scripts := &Scripts{}
	scripts.Compile("https://x.test/a.js", []byte(files["https://x.test/a.js"]))
	scripts.Compile("https://x.test/b.js", []byte("console.log('b stale');"+pad))
	scripts.Compile("https://x.test/c.js", []byte(files["https://x.test/c.js"]))
	scripts.Compile("https://x.test/d.js", []byte(files["https://x.test/d.js"]))
	if len(scripts.progs) != 2 {
		t.Errorf("%d scripts compiled ahead, want a.js and b.js", len(scripts.progs))
	}
	l := &logger{t: t}
	opt := page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/", Resources: func(u string, _ page.Kind) ([]byte, error) {
		s, ok := files[u]
		if !ok {
			return nil, fmt.Errorf("no %s", u)
		}
		return []byte(s), nil
	}}
	o := l.opt()
	o.Scripts = scripts
	var errs []string
	o.Error = func(err error) { errs = append(errs, err.Error()) }
	r, err := Open([]byte(`<script src=a.js></script><script src=b.js></script><script src=c.js></script><script src=d.js></script>`), opt, o)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(l.out, "|"); got != "log: a true|log: b fetched|log: c" {
		t.Errorf("console %q", got)
	}
	if len(errs) != 1 || !strings.Contains(errs[0], "SyntaxError") || !strings.Contains(errs[0], "d.js") {
		t.Errorf("errors %q, want d.js's SyntaxError", errs)
	}
	if len(scripts.progs) != 0 {
		t.Errorf("scripts not taken: %v", scripts.progs)
	}
}
