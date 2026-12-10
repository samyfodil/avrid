package page

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestCollectKeepsDocument(t *testing.T) {
	src := `<!doctype html><html><head><title>t</title><style>p{color:red}</style></head><body>
<!--c--><p id=a class="x y" data-v="1">one <b>two</b> three</p><template id=t><i>in</i></template>
<input id=f value="hello world"><svg><use href="#a"/></svg></body></html>`
	p := openLive(t, src)
	before := p.Document().OuterHTML()
	f := p.ElementByID("f")
	f.Focus()
	f.SetSelection(2, 5, true)
	held, err := p.CreateElement("span")
	if err != nil {
		t.Fatal(err)
	}
	held.SetAttr("k", "v")
	held.SetText("held")
	p.Collect()
	if got := p.Document().OuterHTML(); got != before {
		t.Fatalf("document after Collect:\n%s\nwant\n%s", got, before)
	}
	if got := held.OuterHTML(); got != `<span k="v">held</span>` {
		t.Fatalf("held node: %s", got)
	}
	if s, e, back := f.Selection(); s != 2 || e != 5 || !back || p.Focused() != f {
		t.Fatalf("field: %d %d %v, focused %v", s, e, back, p.Focused() == f)
	}
	if got := p.ElementByID("t").Content().FirstChild().OuterHTML(); got != "<i>in</i>" {
		t.Fatalf("template content: %s", got)
	}
	if err := p.Body().AppendChild(held); err != nil {
		t.Fatal(err)
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Body().InnerHTML(), `<span k="v">held</span>`) {
		t.Fatal("held node not appended")
	}
}

func TestCollectReclaims(t *testing.T) {
	p := openLive(t, `<body><div id=box></div></body>`)
	box := p.ElementByID("box")
	var dead []uint32
	p.OnCollect(func(d []uint32) { dead = append(dead, d...) })
	n, err := p.CreateElement("p")
	if err != nil {
		t.Fatal(err)
	}
	n.SetText(strings.Repeat("x", 1000))
	id := n.Handle()
	clicked := 0
	n.AddEventListener("click", func(*Event) { clicked++ }, ListenerOptions{})
	box.AppendChild(n)
	n.Remove()
	listeners := len(p.events.byNode)
	n = Node{}
	nodes := p.doc.Nodes
	runtime.GC()
	p.Collect()
	if !slices.Contains(dead, id) || p.NodeOf(id) != (Node{}) {
		t.Fatalf("dead %v, want %d", dead, id)
	}
	if p.doc.Nodes >= nodes || len(p.events.byNode) != listeners-1 {
		t.Fatalf("nodes %d (were %d), listeners %d (were %d)", p.doc.Nodes, nodes, len(p.events.byNode), listeners)
	}
}

func TestCollectBounded(t *testing.T) {
	p := openLive(t, `<body><div id=box></div></body>`)
	box := p.ElementByID("box")
	html := strings.Repeat(`<p class=a title="some title">some text <b>bold</b></p>`, 200)
	most := uint32(0)
	for i := range 400 {
		if err := box.SetInnerHTML(html); err != nil {
			t.Fatal(err)
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if i >= 100 {
			most = max(most, p.docArena.Pages())
		}
	}
	if most > 3*collectFloor {
		t.Fatalf("document took %d pages", most)
	}
	if got := len(box.Children()); got != 200 {
		t.Fatalf("%d children", got)
	}
}

// TestCollectRandom does the same changes to two pages, one of which
// collects as it goes, and checks they keep the same document and nodes.
func TestCollectRandom(t *testing.T) {
	src := `<body><div id=a><p>x<b>y</b></p><template><i>t</i></template></div><ul><li>1<li>2</ul></body>`
	pages := [2]*Page{openLive(t, src), openLive(t, src)}
	var held [2][]Node
	for k, p := range pages {
		held[k] = append(held[k], p.Body(), p.ElementByID("a"))
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for step := range 3000 {
		op, i, j := rng.IntN(9), rng.IntN(len(held[0])), rng.IntN(len(held[0]))
		s := strconv.Itoa(step)
		for k, p := range pages {
			h := held[k]
			switch op {
			case 0:
				e, err := p.CreateElement("span")
				if err != nil {
					t.Fatal(err)
				}
				e.SetAttr("n", s)
				held[k] = append(held[k], e)
			case 1:
				h[i].AppendChild(h[j])
			case 2:
				h[i].Remove()
			case 3:
				h[i].SetInnerHTML("<em>" + s + "</em><!--c-->text")
			case 4:
				h[i].SetAttr("a", s)
			case 5:
				h[i].SetText(s)
			case 6:
				held[k] = append(held[k], h[i].Clone(true))
			case 7:
				if c := h[i].FirstChild(); !c.IsZero() {
					held[k] = append(held[k], c)
				}
			case 8:
				if len(h) > 4 {
					held[k] = append(h[:j:j], h[j+1:]...)
				}
			}
		}
		if step%7 == 0 {
			runtime.GC()
			pages[1].Collect()
		}
		if a, b := pages[0].Document().OuterHTML(), pages[1].Document().OuterHTML(); a != b {
			t.Fatalf("step %d: documents differ:\n%s\n%s", step, a, b)
		}
		for i := range held[0] {
			if a, b := held[0][i].OuterHTML(), held[1][i].OuterHTML(); a != b {
				t.Fatalf("step %d: node %d differs:\n%s\n%s", step, i, a, b)
			}
		}
	}
	if pages[1].doc.Nodes >= pages[0].doc.Nodes {
		t.Fatalf("collected %d nodes, not %d", pages[1].doc.Nodes, pages[0].doc.Nodes)
	}
}

// TestCollectForwardsSelection checks that the selection the page paints
// follows its nodes where a collection copies them.
func TestCollectForwardsSelection(t *testing.T) {
	p := openLive(t, `<body><div id=junk>`+strings.Repeat("<i>x</i>", 200)+`</div><div contenteditable id=e>one <b>two</b> three</div></body>`)
	last := p.ElementByID("e").LastChild()
	p.PaintSelection(last, 2, last, 2, last, 2, false, Node{})
	p.ElementByID("junk").Remove()
	runtime.GC()
	before := last.ref()
	p.Collect()
	if last.ref() == before {
		t.Fatal("Collect left the text where it was")
	}
	if s := p.docSel; s.start != last.ref() || s.end != last.ref() || s.caret != last.ref() {
		t.Fatalf("selection at %d %d %d after Collect, want the text at %d", s.start, s.end, s.caret, last.ref())
	}
}
