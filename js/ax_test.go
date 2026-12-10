package js

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestAX checks the role, name and states of each element with an id in
// testdata/ax's pages against Chrome 143's accessibility tree, as CDP's
// Accessibility.getFullAXTree gives it: "-" for an element the tree
// leaves out or ignores. Chrome names three roles its own way: img is its
// image, MathML's math its MathMLMath, and a details element's summary,
// a button here, its DisclosureTriangle.
func TestAX(t *testing.T) {
	files, _ := filepath.Glob("../page/testdata/ax/*.html")
	if len(files) == 0 {
		t.Fatal("no pages")
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(strings.TrimSuffix(f, ".html") + ".want")
			if err != nil {
				t.Fatal(err)
			}
			l := &logger{t: t}
			r, err := Open(src, page.Options{Width: 800, Height: 600}, l.opt())
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			p := r.Page()
			for _, line := range strings.Split(strings.TrimSpace(string(want)), "\n") {
				id := strings.Fields(line)[0]
				n := p.ElementByID(id)
				if n.IsZero() {
					t.Errorf("no element %s", id)
					continue
				}
				if got := axLine(id, n); got != line {
					t.Errorf("got  %s\nwant %s", got, line)
				}
			}
		})
	}
}

// axLine is element n's line of a .want file.
func axLine(id string, n page.Node) string {
	x, ok := n.AX()
	if !ok {
		return id + " -"
	}
	role := x.Role
	switch {
	case role == "img":
		role = "image"
	case role == "button" && n.LocalName() == "summary":
		role = "DisclosureTriangle"
	}
	s := []string{id, role, strconv.Quote(x.Name)}
	for _, st := range []struct{ k, v string }{{"checked", x.Checked}, {"pressed", x.Pressed}, {"expanded", x.Expanded}, {"selected", x.Selected}} {
		if st.v != "" {
			s = append(s, st.k+"="+st.v)
		}
	}
	if x.Disabled {
		s = append(s, "disabled")
	}
	if x.Level > 0 {
		s = append(s, fmt.Sprintf("level=%d", x.Level))
	}
	if x.Focused {
		s = append(s, "focused")
	}
	return strings.Join(s, " ")
}
