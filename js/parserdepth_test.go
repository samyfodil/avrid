package js

import (
	"strings"
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestParserDepth checks the parser puts an element or a comment beside
// the current node once 512 elements are open, and text in it, so that no
// tree it builds is deeper, against Chrome 143.
func TestParserDepth(t *testing.T) {
	src := `<!doctype html><body>` + strings.Repeat("<div>", 600) + `x<!--c--><b>b</b>` + strings.Repeat("</div>", 600)
	r, err := Open([]byte(src), page.Options{Width: 320, Height: 200}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	v, err := r.Run("t", `const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_COMMENT);
let out = [];
for (let n = w.nextNode(); n; n = w.nextNode()) {
	let k = 0;
	for (let p = n.parentNode; p; p = p.parentNode) k++;
	out.push(n.data + ' ' + k + ' ' + n.parentNode.childNodes.length);
}
let d = 0, e = document.body;
while (e.firstElementChild && e.firstElementChild.localName === 'div') { e = e.firstElementChild; d++; }
out.push('divs ' + d + ' ' + e.children.length);
out.join('|')`)
	if err != nil {
		t.Fatal(err)
	}
	if want := "x 514 1|c 513 92|b 514 1|divs 511 0"; v.String() != want {
		t.Errorf("got %s, want Chrome 143's %s", v, want)
	}
}
