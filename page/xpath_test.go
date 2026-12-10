package page

import (
	"errors"
	"strings"
	"testing"
)

const xpathPage = `<div id=a class="x y" data-n=3><p id=p1>one <b>two</b> three</p><p id=p2 lang=fr>deux<!--c--></p></div>` +
	`<ul><li>1<li class=odd>2<li>3</ul><svg xmlns:xlink="http://www.w3.org/1999/xlink"><rect id=r xlink:href="#a"/></svg>`

// TestXPath evaluates expressions at a node, an attribute and an
// attribute of no element, in each form EvaluateXPath gives values in.
// TestXPath in browser checks the values themselves against Chrome.
func TestXPath(t *testing.T) {
	p, err := Open([]byte(xpathPage), Options{Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	a := p.ElementByID("a")
	desc := func(r XPathResult) string {
		switch r.Kind {
		case XPathNumber:
			return "number " + xnumString(r.Number)
		case XPathString:
			return "string " + r.String
		case XPathBool:
			if r.Bool {
				return "bool true"
			}
			return "bool false"
		}
		var b strings.Builder
		b.WriteString("nodes")
		for _, n := range r.Nodes {
			b.WriteString(" ")
			switch {
			case n.Attr != "":
				b.WriteString("@" + n.Attr)
			case n.Node.Type() == ElementNode:
				b.WriteString(n.Node.LocalName())
			default:
				b.WriteString(n.Node.NodeName())
			}
		}
		return b.String()
	}
	for _, c := range []struct {
		src  string
		at   XPathNode
		as   XPathAs
		want string
	}{
		{"//li", XPathNode{Node: p.Document()}, XPathAsIs, "nodes li li li"},
		{"//b/ancestor::* | //li", XPathNode{Node: p.Document()}, XPathAsIs, "nodes p div body html li li li"},
		{"//b/ancestor::* | //li", XPathNode{Node: p.Document()}, XPathAsOrdered, "nodes html body div p li li li"},
		{"count(//li)", XPathNode{Node: p.Document()}, XPathAsIs, "number 3"},
		{"//li", XPathNode{Node: p.Document()}, XPathAsNumber, "number 1"},
		{"//li[2]", XPathNode{Node: p.Document()}, XPathAsString, "string 2"},
		{"//nothing", XPathNode{Node: p.Document()}, XPathAsBool, "bool false"},
		{"@*", XPathNode{Node: a}, XPathAsIs, "nodes @id @class @data-n"},
		{"name(..)", XPathNode{Node: a, Attr: "class"}, XPathAsString, "string div"},
		{"string(.)", XPathNode{Attr: "q", Value: "v"}, XPathAsString, "string v"},
		{".", XPathNode{Attr: "q", Value: "v"}, XPathAsIs, "nodes @q"},
		{"count(..)", XPathNode{Attr: "q", Value: "v"}, XPathAsNumber, "number 0"},
		{"name(//*[@id='r']/@*[local-name()='href'])", XPathNode{Node: p.Document()}, XPathAsString, "string xlink:href"},
		{"text()", XPathNode{Node: p.ElementByID("p1")}, XPathAsIs, "nodes #text #text"},
		{"comment()", XPathNode{Node: p.ElementByID("p2")}, XPathAsIs, "nodes #comment"},
	} {
		x, err := CompileXPath(c.src, nil)
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		r, err := p.EvaluateXPath(x, c.at, true, c.as)
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		if got := desc(r); got != c.want {
			t.Errorf("%s at %v as %d: %s, want %s", c.src, c.at, c.as, got, c.want)
		}
	}
	x, err := CompileXPath(`"s"/p`, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.EvaluateXPath(x, XPathNode{Node: p.Document()}, true, XPathAsIs); !errors.Is(err, ErrXPathType) {
		t.Errorf("a path from a string: %v, want ErrXPathType", err)
	}
	var asked []string
	_, err = CompileXPath("//a:x[b:y]/c:z", func(prefix string) (string, bool) {
		asked = append(asked, prefix)
		return "urn:" + prefix, prefix != "a"
	})
	var xe *XPathError
	if !errors.As(err, &xe) || !xe.Namespace || strings.Join(asked, ",") != "b,a" {
		t.Errorf("a prefix with no namespace: %v, asked %q", err, asked)
	}
	for _, src := range []string{"", "//", "//li[", "foo()", "1 +", "processing-instruction(x)", strings.Repeat("(", maxXPathDepth+1) + "1" + strings.Repeat(")", maxXPathDepth+1)} {
		if _, err := CompileXPath(src, nil); !errors.As(err, &xe) || xe.Namespace {
			t.Errorf("%.40q: %v, want a syntax error", src, err)
		}
	}
}

// FuzzXPath compiles expressions and evaluates them at a node and an
// attribute in each form: neither may panic, however deep or odd.
func FuzzXPath(f *testing.F) {
	for _, s := range []string{
		"//li[position() mod 2 = 0] | //p/ancestor-or-self::*[last()]",
		`substring("12345", -1 div 0, 1 div 0) = translate("--aaa--", "abc-", "ABC")`,
		"count(//*[lang('fr')]/preceding::node()/following-sibling::text())",
		"id(//li/@class)/@*[name() = local-name()][. > 1]",
		"((//p)[1]/..//comment() | /)[not(self::node())]",
		"-(-(-1)) div 0 mod 0 * sum(//li) + round(-0.4) - string-length(normalize-space(.))",
		"//svg:rect/@xlink:href",
	} {
		f.Add(s)
	}
	p, err := Open([]byte(xpathPage), Options{Width: 200, Height: 100})
	if err != nil {
		f.Fatal(err)
	}
	ats := []XPathNode{{Node: p.Document()}, {Node: p.ElementByID("a")}, {Node: p.ElementByID("a"), Attr: "class"}, {Attr: "q", Value: "v"}}
	resolve := func(prefix string) (string, bool) { return "http://www.w3.org/2000/svg", prefix != "x" }
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 256 {
			return
		}
		x, err := CompileXPath(src, resolve)
		if err != nil {
			return
		}
		for _, at := range ats {
			for as := XPathAsIs; as <= XPathAsOrdered; as++ {
				p.EvaluateXPath(x, at, true, as)
			}
		}
	})
}
