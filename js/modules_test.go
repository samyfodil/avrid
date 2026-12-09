package js

import (
	"fmt"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestModulesCompiledAhead checks that a page takes the modules of its
// graph compiled ahead, each once, but for one compiled from another
// source than the page fetched, and that Compile gives what a module
// imports.
func TestModulesCompiledAhead(t *testing.T) {
	files := map[string]string{
		"https://x.test/m.js": "import { a } from './a.js';\nimport { b } from '/b.js';\nconsole.log('m', a, b);\n",
		"https://x.test/a.js": "export const a = 'a';\n",
		"https://x.test/b.js": "export const b = 'fetched';\n",
	}
	j := "import data from './d.json' with { type: 'json' };\nimport './e.js';\nexport * from 'https://y.test/f.js';\nimport('./g.js');\n"
	if got := strings.Join((&Modules{}).Compile("https://x.test/j.js", []byte(j)), " "); got != "./e.js https://y.test/f.js" {
		t.Errorf("j.js imports %q", got)
	}
	mods := &Modules{}
	if got := strings.Join(mods.Compile("https://x.test/m.js", []byte(files["https://x.test/m.js"])), " "); got != "./a.js /b.js" {
		t.Errorf("m.js imports %q", got)
	}
	mods.Compile("https://x.test/a.js", []byte(files["https://x.test/a.js"]))
	mods.Compile("https://x.test/b.js", []byte("export const b = 'stale';\n"))
	l := &logger{t: t}
	opt := page.Options{Width: 320, Height: 200, BaseURL: "https://x.test/", Resources: func(u string, _ page.Kind) ([]byte, error) {
		s, ok := files[u]
		if !ok {
			return nil, fmt.Errorf("no %s", u)
		}
		return []byte(s), nil
	}}
	o := l.opt()
	o.Modules = mods
	r, err := Open([]byte(`<script type=module src=m.js></script>`), opt, o)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(l.out, "|"); got != "log: m a fetched" {
		t.Errorf("console %q", got)
	}
	if len(mods.progs) != 0 {
		t.Errorf("modules not taken: %v", mods.progs)
	}
}
