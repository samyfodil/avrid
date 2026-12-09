package page

import (
	"fmt"
	"strings"
	"testing"
)

// TestSheetsKept checks that the author sheet is read again after each
// change to what it is read from, a <style> element's text, a link's
// rel or href, a style element's place, and only then: a link that is no
// style sheet coming or going leaves it as it was.
func TestSheetsKept(t *testing.T) {
	p, err := Open([]byte(`<!doctype html><style id=s>p{color:red}</style><p id=p>x</p>`), Options{Width: 200, Height: 100,
		Resources: func(u string, k Kind) ([]byte, error) { return []byte(`p{color:blue}`), nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	color := func() string { return p.ElementByID("p").ComputedStyle("color") }
	if c := color(); c != "rgb(255, 0, 0)" {
		t.Fatalf("color %s, want red", c)
	}
	key := p.sheetKey
	head := p.ElementByID("s").Parent()
	l, _ := p.CreateElement("link")
	l.SetAttr("rel", "preload")
	l.SetAttr("href", "x.css")
	head.AppendChild(l)
	if c := color(); c != "rgb(255, 0, 0)" || p.sheetKey != key {
		t.Errorf("after a preload link: color %s, sheet key changed %v", c, p.sheetKey != key)
	}
	l.SetAttr("rel", "stylesheet")
	if c := color(); c != "rgb(0, 0, 255)" {
		t.Errorf("after the link became a style sheet: color %s, want blue", c)
	}
	key = p.sheetKey
	for _, n := range []Node{l, p.ElementByID("s")} {
		n.SetAttr("class", "css-sheet")
		n.SetAttr("nonce", "abc")
		n.SetAttr("data-x", "1")
	}
	if c := color(); c != "rgb(0, 0, 255)" || p.sheetKey != key {
		t.Errorf("after the class, nonce and data attributes of the sheets changed: color %s, sheet key changed %v", c, p.sheetKey != key)
	}
	l.SetAttr("media", "print")
	if c := color(); c != "rgb(255, 0, 0)" {
		t.Errorf("after the link's media became print: color %s, want red", c)
	}
	l.RemoveAttr("media")
	if c := color(); c != "rgb(0, 0, 255)" {
		t.Errorf("after the link's media went: color %s, want blue", c)
	}
	l.Remove()
	if c := color(); c != "rgb(255, 0, 0)" {
		t.Errorf("after the link left: color %s, want red", c)
	}
	p.ElementByID("s").SetText("p{color:green}")
	if c := color(); c != "rgb(0, 128, 0)" {
		t.Errorf("after the style's text changed: color %s, want green", c)
	}
	d, _ := p.CreateElement("div")
	d.SetInnerHTML("<style>p{color:#123456}</style>")
	p.Body().AppendChild(d)
	if c := color(); c != "rgb(18, 52, 86)" {
		t.Errorf("after a style came inside a div: color %s", c)
	}
	d.Remove()
	if c := color(); c != "rgb(0, 128, 0)" {
		t.Errorf("after it left: color %s, want green", c)
	}
}

// TestRefreshKeepsSheets checks that a resource arriving reads the style
// sheets again only if one of them was pending: an image arriving lays the
// page out again with the image's size and keeps the sheet read, and a
// sheet arriving styles the page from its place among the others.
func TestRefreshKeepsSheets(t *testing.T) {
	pending := map[string]bool{"img/alpha.png": true, "late.css": true}
	files := goldenResources("../testdata/render")
	p, err := Open([]byte(`<!doctype html><style id=s>p{color:red}</style><p id=p>x</p><img id=i src="img/alpha.png">`), Options{Width: 300, Height: 200,
		Resources: func(u string, k Kind) ([]byte, error) {
			u = strings.TrimPrefix(u, "/")
			switch {
			case pending[u]:
				return nil, ErrPending
			case u == "late.css":
				return []byte(`p{color:blue;background-color:lime}`), nil
			}
			return files(u, k)
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	width := func() float64 {
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		_, _, _, w, _ := p.ElementByID("i").Offset()
		return w
	}
	before := width()
	key := p.sheetKey
	pending["img/alpha.png"] = false
	p.Refresh()
	kept := p.sheetKey == key
	if w := width(); w != 40 || !kept {
		t.Errorf("after the image arrived: width %v, %v before, sheet kept %v", w, before, kept)
	}
	l, _ := p.CreateElement("link")
	l.SetAttr("rel", "stylesheet")
	l.SetAttr("href", "late.css")
	p.Head().InsertBefore(l, p.ElementByID("s"))
	style := func() string {
		el := p.ElementByID("p")
		return el.ComputedStyle("color") + " " + el.ComputedStyle("background-color")
	}
	if c := style(); c != "rgb(255, 0, 0) rgba(0, 0, 0, 0)" {
		t.Errorf("with the sheet pending: %s, want red on nothing", c)
	}
	pending["late.css"] = false
	p.Refresh()
	if c := style(); c != "rgb(255, 0, 0) rgb(0, 255, 0)" {
		t.Errorf("after the sheet arrived: %s, want red on lime", c)
	}
}

// TestSheetsAdded checks that style sheets added after the others or
// between them are read into the sheet kept, giving what reading every
// sheet again does, the rules ordered by their sheets' places and cascade
// layers ranked anew included, and that sheets changed or gone read them
// all again.
func TestSheetsAdded(t *testing.T) {
	const src = `<!doctype html><style id=first>@layer b{p{color:red}} @layer a{p{color:blue}} .q{width:10px}</style><p id=p class=q>x</p><style id=last>.q{height:7px}</style>`
	res := func(u string, k Kind) ([]byte, error) {
		return []byte(`@layer b{.q{width:30px}} p{background:lime}`), nil
	}
	p, err := Open([]byte(src), Options{Width: 200, Height: 100, Resources: res})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	el := p.ElementByID("p")
	if c := el.ComputedStyle("color"); c != "rgb(0, 0, 255)" {
		t.Fatalf("color %s, want blue", c)
	}
	style := func(css string, where func(Node)) func() {
		return func() {
			s, _ := p.CreateElement("style")
			s.SetText(css)
			where(s)
		}
	}
	appendTo := func(parent func() Node) func(Node) { return func(s Node) { parent().AppendChild(s) } }
	before := func(id string) func(Node) {
		return func(s Node) {
			r := p.ElementByID(id)
			r.Parent().InsertBefore(s, r)
		}
	}
	steps := []struct {
		name string
		add  func()
	}{
		{"style", style(`@layer c{p{color:green}} .q{width:20px}`, appendTo(p.Head))},
		{"link", func() {
			l, _ := p.CreateElement("link")
			l.SetAttr("rel", "stylesheet")
			l.SetAttr("href", "x.css")
			l.SetAttr("id", "link")
			p.Body().AppendChild(l)
		}},
		{"layer order", style(`@layer d{p{color:olive}} @layer a{p{border-left:1px solid}}`, appendTo(p.Body))},
		{"before the last", style(`.q{height:3px;width:40px} p{background:navy}`, before("last"))},
		{"before the link", style(`p{background:teal;color:maroon} .q{height:5px}`, before("link"))},
		{"first", style(`p{color:purple} .q{height:1px}`, before("first"))},
		{"keyframes before", style(`@keyframes k{0%,100%{opacity:0.5}} .q{height:2px;animation:k 10s paused}`, before("last"))},
		{"same keyframes before", style(`@keyframes k{0%,100%{opacity:0.25}}`, before("first"))},
		{"property before", style(`@property --w{syntax:"<length>";inherits:false;initial-value:4px} .q{min-width:var(--w)}`, before("last"))},
		{"same property before", style(`@property --w{syntax:"<length>";inherits:false;initial-value:6px}`, before("first"))},
		{"layer before", style(`@layer e{p{color:silver}}`, before("first"))},
		{"empty", func() {
			for _, id := range []string{"empty", "empty2"} {
				s, _ := p.CreateElement("style")
				s.SetAttr("id", id)
				before("first")(s)
			}
		}},
		{"empty filled", func() { p.ElementByID("empty").SetText(`p{color:navy} .q{height:4px}`) }},
		{"empty removed", func() { p.ElementByID("empty2").Remove() }},
		{"text changed", func() { p.ElementByID("last").SetText(`.q{height:9px}`) }},
		{"removed", func() { p.ElementByID("link").Remove() }},
	}
	props := []string{"color", "width", "height", "background-color", "border-left-width", "opacity", "min-width"}
	for _, st := range steps {
		st.add()
		var got, want []string
		for _, pr := range props {
			got = append(got, el.ComputedStyle(pr))
		}
		html := p.DocumentElement().OuterHTML()
		q, err := Open([]byte("<!doctype html>"+html), Options{Width: 200, Height: 100, Resources: res})
		if err != nil {
			t.Fatal(err)
		}
		e := q.ElementByID("p")
		for _, pr := range props {
			want = append(want, e.ComputedStyle(pr))
		}
		if fmt.Sprint(got) != fmt.Sprint(want) || p.sheet.Rules.Len() != q.sheet.Rules.Len() || p.sheet.Layers.Len() != q.sheet.Layers.Len() {
			t.Errorf("after %s: %v, %d rules, %d layers; read afresh %v, %d rules, %d layers", st.name, got,
				p.sheet.Rules.Len(), p.sheet.Layers.Len(), want, q.sheet.Rules.Len(), q.sheet.Layers.Len())
		}
		q.Close()
	}
}

// TestSheetsAppended checks that rules the CSSOM appends to a sheet that
// others follow style the page as the sheet with them in its text does,
// from their place before the others, the cascade layers they name ranked
// as the text's are, and so do the rules of a sheet the CSSOM changed
// otherwise.
func TestSheetsAppended(t *testing.T) {
	type step struct {
		name   string
		i, del int
		rule   string
	}
	run := func(t *testing.T, first, sheet string, steps []step) {
		src := `<!doctype html><style id=a>` + first + `</style><link rel=stylesheet href=x.css><style id=b>.q{height:1px} @layer top{p{opacity:0.75}}</style><p id=p class=q>x</p>`
		res := func(u string, k Kind) ([]byte, error) { return []byte(sheet), nil }
		p, err := Open([]byte(src), Options{Width: 200, Height: 100, Resources: res})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		a := p.ElementByID("a")
		from := a.SheetSource()
		rules := []string{first}
		a.SetSheetRules(from, rules, false)
		props := []string{"color", "width", "height", "background-color", "opacity", "border-left-width"}
		for _, st := range steps {
			i := st.i
			if i < 0 {
				i = len(rules)
			}
			if !a.EditSheetRules(from, i, st.del, st.rule, len(rules)) {
				t.Fatalf("%s: rules not edited", st.name)
			}
			var add []string
			if st.rule != "" {
				add = []string{st.rule}
			}
			rules = append(rules[:i:i], append(add, rules[i+st.del:]...)...)
			el := p.ElementByID("p")
			var got, want []string
			for _, pr := range props {
				got = append(got, el.ComputedStyle(pr))
			}
			html := strings.Replace(src, first, strings.Join(rules, "\n"), 1)
			q, err := Open([]byte(html), Options{Width: 200, Height: 100, Resources: res})
			if err != nil {
				t.Fatal(err)
			}
			e := q.ElementByID("p")
			for _, pr := range props {
				want = append(want, e.ComputedStyle(pr))
			}
			if fmt.Sprint(got) != fmt.Sprint(want) || p.sheet.Rules.Len() != q.sheet.Rules.Len() || p.sheet.Layers.Len() != q.sheet.Layers.Len() {
				t.Errorf("after %s: %v, %d rules, %d layers; from the text %v, %d rules, %d layers", st.name, got,
					p.sheet.Rules.Len(), p.sheet.Layers.Len(), want, q.sheet.Rules.Len(), q.sheet.Layers.Len())
			}
			q.Close()
		}
	}
	t.Run("rules", func(t *testing.T) {
		run(t, "p{color:red}", `p{background-color:navy} .q{width:30px}`, []step{
			{"color", -1, 0, "p{color:green}"},
			{"width before the link's", -1, 0, ".q{width:20px}"},
			{"background before the link's", -1, 0, "p{background-color:lime}"},
			{"height before the last style's", -1, 0, ".q{height:5px}"},
			{"media", -1, 0, "@media (min-width:1px){p{color:olive}}"},
			{"opacity", -1, 0, "p{opacity:0.5}"},
			{"keyframes", -1, 0, "@keyframes k{0%,100%{opacity:0.25}} p{animation:k 10s paused}"},
			{"deleted", 1, 1, ""},
			{"after the deletion", -1, 0, "p{border-left:3px solid}"},
			{"again", -1, 0, "p{color:teal}"},
		})
	})
	t.Run("layers", func(t *testing.T) {
		run(t, "@layer mui{p{color:red;background-color:red}}", `@layer base{p{background-color:navy;color:navy}} .q{width:30px}`, []step{
			{"its layer", -1, 0, "@layer mui{p{color:green;border-left:2px solid}}"},
			{"its layer again", -1, 0, "@layer mui{.q{height:6px}}"},
			{"a later sheet's layer", -1, 0, "@layer top{p{opacity:0.5;border-left:4px solid}}"},
			{"its layer after", -1, 0, "@layer mui{p{color:olive}}"},
			{"the link's layer", -1, 0, "@layer base{p{border-left:5px solid}}"},
			{"a new layer", -1, 0, "@layer fresh{p{border-left:1px solid}}"},
			{"a statement", -1, 0, "@layer mui, fresh;"},
			{"unlayered", -1, 0, "p{opacity:0.25}"},
		})
	})
}

// TestStyleOfTexts checks that a <style> element of several texts styles
// with their text joined, render after render.
func TestStyleOfTexts(t *testing.T) {
	p := openLive(t, `<!doctype html><style id=s></style><p id=p>x</p>`)
	s := p.ElementByID("s")
	s.AppendChild(p.CreateTextNode(`p{font-family:"Zzfamily One"`))
	s.AppendChild(p.CreateTextNode(`;text-transform:uppercase} p::after{content:"tail-text"}`))
	el := p.ElementByID("p")
	for i := range 3 {
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		d, _ := p.CreateElement("div")
		d.SetText("more text for the arenas")
		p.Body().AppendChild(d)
		if f, v := el.ComputedStyle("font-family"), el.ComputedStyle("text-transform"); f != `"Zzfamily One"` || v != "uppercase" {
			t.Errorf("render %d: font-family %s, text-transform %s", i, f, v)
		}
	}
}
