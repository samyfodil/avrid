package page

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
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

// TestCollectKeepsAttrNamespaces checks that an attribute set in a
// namespace keeps its prefix and namespace through collections, each of
// which frees the memory the document was in before.
func TestCollectKeepsAttrNamespaces(t *testing.T) {
	p := openLive(t, `<body><div id=box></div><p id=a></p></body>`)
	a := p.ElementByID("a")
	if err := a.SetAttrNS("urn:x", "x", "k", "v"); err != nil {
		t.Fatal(err)
	}
	const want = `<p id="a" x:k="v"></p>`
	if got := a.OuterHTML(); got != want {
		t.Fatalf("before Collect: %s, want %s", got, want)
	}
	box := p.ElementByID("box")
	for range 4 {
		if err := box.SetInnerHTML(strings.Repeat(`<p class=a title="some title">some text</p>`, 200)); err != nil {
			t.Fatal(err)
		}
		p.Collect()
	}
	if got := a.OuterHTML(); got != want {
		t.Fatalf("after Collect: %s, want %s", got, want)
	}
	if v, ok := a.AttrNS("urn:x", "k"); !ok || v != "v" {
		t.Fatalf("AttrNS: %q %v", v, ok)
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

// TestCollectForwardsCSSOM sets the rules of a style element's sheet, as
// the CSSOM does, and collects: the rules still style the page, as the
// element was moved, not taken out.
func TestCollectForwardsCSSOM(t *testing.T) {
	p := openLive(t, `<body><div id=junk>`+strings.Repeat("<i>x</i>", 200)+`</div><style id=s>p { color: rgb(1, 2, 3) }</style><p id=p>t</p></body>`)
	s := p.ElementByID("s")
	s.SetSheetRules(s.SheetSource(), []string{"p { color: rgb(4, 5, 6) }"}, false)
	color := func() string {
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		return p.ElementByID("p").ComputedStyle("color")
	}
	if c := color(); c != "rgb(4, 5, 6)" {
		t.Fatalf("color %s before Collect, want rgb(4, 5, 6)", c)
	}
	p.ElementByID("junk").Remove()
	runtime.GC()
	before := s.ref()
	p.Collect()
	if s.ref() == before {
		t.Fatal("Collect left the style element where it was")
	}
	if c := color(); c != "rgb(4, 5, 6)" {
		t.Fatalf("color %s after Collect, want rgb(4, 5, 6)", c)
	}
}

// TestCollectForwardsBoxScrolls scrolls a box that scrolls its overflow
// and a frame shown live, and collects: the box stays scrolled and the
// frame shown, as their elements were moved, not taken out.
func TestCollectForwardsBoxScrolls(t *testing.T) {
	p := openLive(t, `<body><div id=junk>`+strings.Repeat("<i>x</i>", 200)+`</div><div id=s style="overflow:auto;height:50px"><div style="height:500px"></div></div><iframe id=f></iframe></body>`)
	child := openLive(t, `<p>child</p>`)
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	s, f := p.ElementByID("s"), p.ElementByID("f")
	s.ScrollBoxTo(0, 120)
	p.SetFrame(f, child)
	p.ElementByID("junk").Remove()
	runtime.GC()
	before := s.ref()
	p.Collect()
	if s.ref() == before {
		t.Fatal("Collect left the box where it was")
	}
	// A layout of its own, not the one before Collect.
	p.ElementByID("s").FirstChild().SetAttr("style", "height:600px")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if b, ok := s.ScrollBox(); !ok || b.Top != 120 {
		t.Errorf("box scrolled to %v after Collect, want 120", b.Top)
	}
	if p.liveFrames[f.ref()] != child {
		t.Error("frame no longer shows its page after Collect")
	}
}

// TestCollectForwardsAnimations runs CSS animations and a transition
// across a collection: a moved element's go on, with no second start,
// and a removed element's animation is canceled at that element, as js's
// TestAnimationEvents has Chrome do with no collection between.
func TestCollectForwardsAnimations(t *testing.T) {
	p := openLive(t, `<style>@keyframes k { to { opacity: 0 } } .on { animation: k 1s } #d { transition: opacity 1s }</style><body><div id=junk>`+strings.Repeat("<i>x</i>", 200)+`</div><p id=a>a</p><p id=b>b</p><p id=c>c</p><p id=d>d</p></body>`)
	var got, trans []string
	a, c := p.ElementByID("a"), p.ElementByID("c")
	for _, n := range []struct {
		id string
		n  Node
	}{{"a", a}, {"c", c}} {
		for _, ty := range []string{"animationstart", "animationend", "animationcancel"} {
			n.n.AddEventListener(ty, func(e *Event) { got = append(got, n.id+":"+e.Type) }, ListenerOptions{})
		}
	}
	for _, id := range []string{"a", "b", "c"} {
		p.ElementByID(id).SetAttr("class", "on")
	}
	d := p.ElementByID("d")
	for _, ty := range []string{"transitionstart", "transitionend", "transitioncancel"} {
		d.AddEventListener(ty, func(e *Event) { trans = append(trans, e.Type) }, ListenerOptions{})
	}
	d.SetAttr("style", "opacity: 0")
	at := func(at time.Duration, want, wantTrans string) {
		t.Helper()
		got, trans = nil, nil
		p.SetTime(at)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		p.FireAnimationEvents()
		if s, tr := strings.Join(got, " "), strings.Join(trans, " "); s != want || tr != wantTrans {
			t.Fatalf("at %v: %q and %q, want %q and %q", at, s, tr, want, wantTrans)
		}
	}
	at(0, "a:animationstart c:animationstart", "transitionstart")
	p.ElementByID("junk").Remove()
	p.ElementByID("b").Remove()
	c.Remove()
	runtime.GC()
	before := a.ref()
	p.Collect()
	if a.ref() == before {
		t.Fatal("Collect left the animated element where it was")
	}
	at(500*time.Millisecond, "c:animationcancel", "")
	at(1100*time.Millisecond, "a:animationend", "transitionend")
}
