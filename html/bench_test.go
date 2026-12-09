package html

import (
	"os"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// largePage is about 1 MB of ordinary markup: headings, paragraphs with
// inline formatting, attributes, character references, lists and tables.
func largePage() []byte {
	const unit = `<div class="post" id="p1"><h2>Title &amp; subtitle</h2>
<p style="color:#333">Some <b>bold</b>, <i>italic</i> and <a href="/x?a=1&amp;b=2">linked</a> text that
runs across lines &mdash; with entities like &lt;tag&gt; &copy; &#8364; &#x2192;.</p>
<ul><li>one<li>two <em>three</em><li>four</ul>
<table><tr><td>a<td>b</tr><tr><td>c<td>d</tr></table>
<pre>  keep   this
  too</pre><!-- a comment --></div>
`
	return []byte("<!DOCTYPE html><html><head><title>big</title></head><body>" +
		strings.Repeat(unit, (1<<20)/len(unit)) + "</body></html>")
}

func benchParse(b *testing.B, src []byte) {
	m, err := pagemem.New(1 << 30)
	if err != nil {
		b.Fatal(err)
	}
	defer m.Close()
	docArena, scratch := pagemem.NewArena(m), pagemem.NewArena(m)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		d := dom.New(docArena)
		Parse(d, src, scratch)
		docArena.Reset()
		scratch.Reset()
	}
}

func BenchmarkParseSample(b *testing.B) {
	src, err := os.ReadFile("../testdata/sample.html")
	if err != nil {
		b.Fatal(err)
	}
	benchParse(b, src)
}

func BenchmarkParseLarge(b *testing.B) { benchParse(b, largePage()) }

func benchTokenize(b *testing.B, src []byte) {
	m, err := pagemem.New(1 << 30)
	if err != nil {
		b.Fatal(err)
	}
	defer m.Close()
	scratch := pagemem.NewArena(m)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	for b.Loop() {
		t := newTokenizer(src, scratch)
		for t.next() != tkEOF {
		}
		scratch.Reset()
	}
}

func BenchmarkTokenizeSample(b *testing.B) {
	src, err := os.ReadFile("../testdata/sample.html")
	if err != nil {
		b.Fatal(err)
	}
	benchTokenize(b, src)
}

func BenchmarkTokenizeLarge(b *testing.B) { benchTokenize(b, largePage()) }
