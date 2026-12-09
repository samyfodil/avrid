package html

import (
	"bytes"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

func parse(t testing.TB, src string) (*dom.Document, string) {
	t.Helper()
	m, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	d := dom.New(pagemem.NewArena(m))
	Parse(d, []byte(src), pagemem.NewArena(m))
	var b strings.Builder
	serialize(d, d.Root, 0, &b)
	return d, b.String()
}

var nsPrefix = map[dom.Namespace]string{dom.NSSVG: "svg ", dom.NSMathML: "math "}

var attrPrefix = map[dom.Namespace]string{dom.NSXLink: "xlink ", dom.NSXML: "xml ", dom.NSXMLNS: "xmlns "}

// serialize writes the children of n in the html5lib "| <tag>" format.
func serialize(d *dom.Document, n dom.Ref, depth int, b *strings.Builder) {
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		indent := "| " + strings.Repeat("  ", depth)
		switch d.Kind(c) {
		case dom.KindText:
			fmt.Fprintf(b, "%s\"%s\"\n", indent, d.Data(c))
		case dom.KindComment:
			fmt.Fprintf(b, "%s<!-- %s -->\n", indent, d.Data(c))
		case dom.KindDoctype:
			pub, sys := d.DoctypeIDs(c)
			if len(pub) > 0 || len(sys) > 0 {
				fmt.Fprintf(b, "%s<!DOCTYPE %s \"%s\" \"%s\">\n", indent, d.Data(c), pub, sys)
			} else {
				fmt.Fprintf(b, "%s<!DOCTYPE %s>\n", indent, d.Data(c))
			}
		case dom.KindElement:
			fmt.Fprintf(b, "%s<%s%s>\n", indent, nsPrefix[d.NS(c)], d.Name(c))
			var attrs []string
			for _, a := range d.Attrs(c) {
				attrs = append(attrs, fmt.Sprintf("%s%s=\"%s\"", attrPrefix[a.NS], d.AttrName(&a), d.AttrValue(&a)))
			}
			sort.Strings(attrs)
			for _, a := range attrs {
				fmt.Fprintf(b, "%s  %s\n", indent, a)
			}
			if d.IsHTML(c, dom.TagTemplate) {
				fmt.Fprintf(b, "%s  content\n", indent)
				serialize(d, d.TemplateContents(c), depth+2, b)
			}
			serialize(d, c, depth+1, b)
		}
	}
}

func TestTitle(t *testing.T) {
	for src, want := range map[string]string{
		"<title> T &amp;\n U </title>":                 "T & U",
		"<svg><title>no</title></svg>":                 "",
		"<body><title>late</title>":                    "late",
		"<html><head><title>x</title><title>y</title>": "x",
	} {
		if d, _ := parse(t, src); d.Title != want {
			t.Errorf("%q: title %q, want %q", src, d.Title, want)
		}
	}
}

func TestQuirksMode(t *testing.T) {
	for src, want := range map[string]dom.Mode{
		"<!DOCTYPE html>": dom.NoQuirks,
		"<p>no doctype":   dom.Quirks,
		`<!DOCTYPE html PUBLIC "-//W3C//DTD HTML 4.01 Transitional//EN">`:                                        dom.Quirks,
		`<!DOCTYPE html PUBLIC "-//W3C//DTD HTML 4.01 Transitional//EN" "http://www.w3.org/TR/html4/loose.dtd">`: dom.LimitedQuirks,
		`<!DOCTYPE html PUBLIC "-//W3C//DTD XHTML 1.0 Transitional//EN" "x">`:                                    dom.LimitedQuirks,
	} {
		if d, _ := parse(t, src); d.Mode != want {
			t.Errorf("%q: mode %d, want %d", src, d.Mode, want)
		}
	}
}

// TestTextAppend checks a text node that keeps growing while other nodes are
// allocated in between (foster-parented text before a table).
func TestTextAppend(t *testing.T) {
	src := "<table>" + strings.Repeat("ab<tr></tr>", 1000) + "</table>"
	d, _ := parse(t, src)
	body := d.LastChild(d.FirstChild(d.Root))
	text := d.FirstChild(body)
	if got := string(d.Data(text)); got != strings.Repeat("ab", 1000) {
		t.Fatalf("foster-parented text has %d bytes", len(got))
	}
}

func FuzzParse(f *testing.F) {
	addParseSeeds(f)
	f.Fuzz(func(t *testing.T, src, context string) {
		m, err := pagemem.New(1 << 28)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		d := dom.New(pagemem.NewArena(m))
		scratch := pagemem.NewArena(m)
		opt := Options{Scripting: len(src)%2 == 1}
		if context == "" {
			ParseWith(d, []byte(src), scratch, opt)
			return
		}
		ns, name := dom.NSHTML, context
		if s, ok := strings.CutPrefix(name, "svg "); ok {
			ns, name = dom.NSSVG, s
		} else if s, ok := strings.CutPrefix(name, "math "); ok {
			ns, name = dom.NSMathML, s
		}
		ctx := d.NewElement(ns, dom.LookupTag([]byte(strings.ToLower(name))), []byte(name))
		ParseFragment(d, ctx, []byte(src), scratch, opt)
	})
}

func addParseSeeds(f *testing.F) {
	f.Add("<p>a<b>b</b>c<ul><li>x &amp; y<li>z</ul><pre>  q</pre>", "")
	f.Add("<table><tr><td>a<svg><desc><b>x</table>y", "td")
	f.Add("<a><p><b><i></a>x</b><template><tr><select><option>", "template")
	f.Add("<math><mi><svg><foreignObject><select><button><selectedcontent></button><option>z", "svg desc")
	f.Add("<!DOCTYPE html PUBLIC \"x\"><frameset><frame></frameset><!--c-->\r\n&notit;&#x80;", "")
	f.Add(strings.Repeat("<div>", 520)+"x<!--c--><b>b<i>i</b>j<table><tr><td>t<p>p<a>a"+strings.Repeat("<span>s", 5)+strings.Repeat("</div>", 600), "")
	if src, err := os.ReadFile("../testdata/sample.html"); err == nil {
		f.Add(string(src), "")
	}
}

func TestBOM(t *testing.T) {
	_, got := parse(t, "\xef\xbb\xbf<!DOCTYPE html><p>x")
	_, want := parse(t, "<!DOCTYPE html><p>x")
	if got != want {
		t.Errorf("BOM kept:\n%s\nwant\n%s", got, want)
	}
}

func TestScriptWrite(t *testing.T) {
	m, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	d := dom.New(pagemem.NewArena(m))
	var seen []string
	found := false
	script := func(n dom.Ref, in *Input) {
		text := string(d.Data(d.FirstChild(n)))
		seen = append(seen, text)
		switch text {
		case "A":
			in.Write([]byte("<em>1</em><scr"))
			in.Write([]byte("ipt>B</script>x"))
			for k := d.FirstChild(d.Root); k != 0; k = next(d, k, d.Root) {
				found = found || d.IsHTML(k, dom.TagEm)
			}
		case "B":
			in.Write([]byte("<u>2</u>"))
		}
	}
	ParseWith(d, []byte("<p>a<script>A</script>b</p><script>C</script>c"), pagemem.NewArena(m), Options{Scripting: true, Script: script})
	var b strings.Builder
	serialize(d, d.Root, 0, &b)
	want := `| <html>
|   <head>
|   <body>
|     <p>
|       "a"
|       <script>
|         "A"
|       <em>
|         "1"
|       <script>
|         "B"
|       <u>
|         "2"
|       "xb"
|     <script>
|       "C"
|     "c"
`
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}
	if strings.Join(seen, "") != "ABC" || !found {
		t.Fatalf("scripts %v, written parsed before Write returned: %v", seen, found)
	}
}

// FuzzScriptWrite parses with every script writing its own text back in
// two pieces, cut where the input says, and nested scripts doing the same
// a few levels down.
func FuzzScriptWrite(f *testing.F) {
	f.Add([]byte("<p><script><b>x</b><i</script> id=1>y<table><script><td>q<script>z</script></script>"), uint8(3))
	f.Add([]byte("<script><script>a</script><textarea>b<script>&lt;/textarea></script>c<!--d<script>e</script>-->"), uint8(9))
	if src, err := os.ReadFile("../testdata/sample.html"); err == nil {
		f.Add(src, uint8(40))
	}
	f.Fuzz(func(t *testing.T, src []byte, cut uint8) {
		m, err := pagemem.New(1 << 26)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		d := dom.New(pagemem.NewArena(m))
		depth := 0
		script := func(n dom.Ref, in *Input) {
			if depth >= 4 || d.FirstChild(n) == 0 {
				return
			}
			depth++
			text := append([]byte(nil), d.Data(d.FirstChild(n))...)
			k := min(int(cut), len(text))
			in.Write(text[:k])
			in.Write(text[k:])
			depth--
		}
		ParseWith(d, src, pagemem.NewArena(m), Options{Scripting: true, Script: script})
	})
}

// streamed parses chunks into a document of their own through a Stream,
// one Write each, and returns its tree and whether it is in quirks mode.
func streamed(t testing.TB, m *pagemem.Memory, chunks ...[]byte) (string, bool) {
	d := dom.New(pagemem.NewArena(m))
	root := d.NewDocument()
	s := NewStream(d, root, pagemem.NewArena(m), Options{Scripting: true, Script: func(dom.Ref, *Input) {}})
	for _, c := range chunks {
		s.Write(c)
	}
	s.Close()
	if d.Mode != dom.NoQuirks {
		t.Fatalf("a stream set the mode of the arena's document to %v", d.Mode)
	}
	var b strings.Builder
	serialize(d, root, 0, &b)
	return b.String(), s.Quirks()
}

// TestStream checks that input written to a Stream in pieces, cut
// anywhere, builds the tree it does parsed whole, with the mode its
// doctype gives.
func TestStream(t *testing.T) {
	m, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, src := range []string{
		`<!doctype html><title>t</title><p id=x class="a b">hi &amp; bye &copy</p><script>var a = "</p>";</script><p>tail`,
		`<table><tr><td>1<td>2</table><!-- c --><textarea>x &lt; y</textarea><svg><circle r=1 /></svg>&#x41;&notin;`,
		`<pre>
a</pre><select><option>o<option>p</select><template><b>t</b></template><frameset>`,
		`<p>a<b>b<i>c</b>d</i>e`,
		`<!--0>000`,
		`<!x><!doctype><!DOCTYPE html PUBLIC "a"><![CDATA[x]]><?pi?></x y>`,
	} {
		whole, quirks := streamed(t, m, []byte(src))
		for i := 0; i <= len(src); i++ {
			got, q := streamed(t, m, []byte(src[:i]), []byte(src[i:]))
			if got != whole || q != quirks {
				t.Fatalf("%q cut at %d: got\n%s(quirks %v), want\n%s(quirks %v)", src, i, got, q, whole, quirks)
			}
		}
		var bytes [][]byte
		for i := range len(src) {
			bytes = append(bytes, []byte(src[i:i+1]))
		}
		if got, _ := streamed(t, m, bytes...); got != whole {
			t.Fatalf("%q a byte at a time: got\n%s, want\n%s", src, got, whole)
		}
	}
	if _, q := streamed(t, m, []byte("<!doctype html>")); q {
		t.Error("<!doctype html> left the document in quirks mode")
	}
	if _, q := streamed(t, m, []byte("<p>")); !q {
		t.Error("no doctype left the document in no-quirks mode")
	}
}

// TestStreamPause checks what a Stream has parsed at the end of each
// Write: text that can only be text, but no token the input cut.
func TestStreamPause(t *testing.T) {
	m, err := pagemem.New(1 << 26)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, c := range []struct{ in, want string }{
		{"<p>hi", `"hi"`},
		{"<p>hi &am", `<p>`},
		{"<p>hi &amp; x", `"hi & x"`},
		{"<p>hi &amp x", `"hi & x"`},
		{"<p><b", `<p>`},
		{"<p><!-", `<p>`},
		{"<p><!doctyp", `<p>`},
		{"<script>var a", `<script>`},
		{"<textarea>a &lt; b", `<textarea>`},
		{"<p a='x>", ``},
	} {
		d := dom.New(pagemem.NewArena(m))
		root := d.NewDocument()
		s := NewStream(d, root, pagemem.NewArena(m), Options{Scripting: true, Script: func(dom.Ref, *Input) {}})
		s.Write([]byte(c.in))
		var b strings.Builder
		serialize(d, root, 0, &b)
		lines := strings.Split(strings.TrimSpace(b.String()), "\n")
		if last := strings.TrimSpace(strings.TrimPrefix(lines[len(lines)-1], "|")); last != c.want {
			t.Errorf("%q: the last node parsed is %s, want %s:\n%s", c.in, last, c.want, b.String())
		}
	}
}

// FuzzStream checks that input written to a Stream in three pieces, cut
// where the fuzzer says, builds the tree it does written whole.
func FuzzStream(f *testing.F) {
	for _, s := range []string{
		"\x05\x30<p>a<b>b</b>c<ul><li>x &amp; y<li>z</ul><pre>  q</pre><!-- c --><!doctype x>",
		"\x09\x21<table><tr><td>a<svg><desc><b>x</table>y&notin;&no &#x41;<textarea>&lt;/textarea</textarea>",
		"\x02\x11<!DOCTYPE html PUBLIC \"x\" \"y\"><script>if (a</b) {}</script><style>p{}</style><![CDATA[x]]>",
	} {
		f.Add([]byte(s))
	}
	if src, err := os.ReadFile("../testdata/sample.html"); err == nil {
		f.Add(src)
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		if bytes.IndexByte(src, '\r') >= 0 || len(src) < 2 {
			return
		}
		m, err := pagemem.New(1 << 26)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		i, j := int(src[0])%len(src), int(src[1])%len(src)
		if i > j {
			i, j = j, i
		}
		whole, q := streamed(t, m, src)
		if got, gq := streamed(t, m, src[:i], src[i:j], src[j:]); got != whole || gq != q {
			t.Fatalf("cut at %d and %d: got\n%s(quirks %v), want\n%s(quirks %v)", i, j, got, gq, whole, q)
		}
	})
}
