package style

import (
	"strings"
	"testing"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/html"
	"github.com/samyfodil/avrid/pagemem"
)

// tree renders n's subtree, a pseudo-element node as [name: ...].
func tree(d *dom.Document, n dom.Ref) string {
	var b strings.Builder
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		switch {
		case d.Kind(c) == dom.KindText:
			b.Write(d.Data(c))
			b.WriteByte('|')
		case d.Kind(c) == dom.KindElement && d.NS(c) == dom.NSNone:
			b.WriteString("[" + string(d.Name(c)) + ":" + tree(d, c) + "]")
		case d.Kind(c) == dom.KindElement:
			b.WriteString("<" + string(d.Name(c)) + ">" + tree(d, c) + "</>")
		}
	}
	return b.String()
}

func TestFirstLetter(t *testing.T) {
	m, err := pagemem.New(64 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	a := pagemem.NewArena(m)
	d := dom.New(a)
	html.Parse(d, []byte(`<!doctype html><style>
div::first-letter { color: red; float: left; position: absolute }
span::first-letter { color: blue }
#f::before { content: "(x" }
#i { display: flex }
</style><div id=a>  Hello</div><div id=b><p></p><p> "¡Quoted!" world</p></div><div id=c><img>Text</div>
<div id=d><span>in span</span></div><span id=e>inline</span><div id=f>after</div><div id=g>&#x1F1EC;&#x1F1E7;e&#x301;</div>
<div id=h><b style="float:left">F</b><i>it</i></div><div id=i>flex</div><div id=j><br>no</div><div id=k>...</div><div id=l>( x</div>`), a)
	sh := css.NewSheet(a, css.Media{Width: 800, Height: 600}, Props)
	byID := map[string]dom.Ref{}
	for n := d.FirstChild(d.Root); n != 0; n = next(d, n) {
		if d.IsHTML(n, dom.TagStyle) {
			sh.Add(d.Data(d.FirstChild(n)), "")
		}
		if id, ok := d.Attr(n, "id"); ok && d.Kind(n) == dom.KindElement {
			byID[string(id)] = n
		}
	}
	Compute(d, a, a, Env{Author: sh, Width: 800, Height: 600})
	for id, want := range map[string]string{
		"a": "  |[::first-letter:H|]ello|",
		"b": `<p></><p> |[::first-letter:"¡Q|]uoted!" world|</>`,
		"c": "<img></>Text|",
		"d": "<span>[::first-letter:i|]n span|</>",
		"e": "inline|",
		"f": "[::before:[::first-letter:(x|]]after|",
		"g": "[::first-letter:\U0001F1EC\U0001F1E7|]é|",
		"h": "<b>F|</><i>[::first-letter:i|]t|</>",
		"i": "flex|",
		"j": "<br></>no|",
		"k": "...|",
		"l": "( x|",
	} {
		if got := tree(d, byID[id]); got != want {
			t.Errorf("#%s: %q, want %q", id, got, want)
		}
	}
	fl := d.FirstChild(byID["a"])
	fl = d.Next(fl)
	s := Of(d, fl)
	if s.Color != 0xff0000ff || s.Float != FloatLeft || s.Display != DisplayBlock || s.Position != PosStatic {
		t.Errorf("#a letter: color %x float %v display %v position %v", s.Color, s.Float, s.Display, s.Position)
	}
}
