package page

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// cssPage is a page styled like a framework-built site: a style sheet of
// about rules rules (utility classes, component rules with descendant and
// child combinators, attribute and structural selectors, :is/:not/:has,
// pseudo-elements, custom properties, media queries and layers) over a
// document of about elements elements.
func cssPage(rules, elements int) []byte {
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><style>\n")
	b.WriteString(":root { --fg: #222; --accent: #0366d6; --gap: 8px; --radius: 4px }\n")
	b.WriteString("*, *::before, *::after { box-sizing: border-box }\n")
	b.WriteString("body { margin: 0; font: 15px/1.5 sans-serif; color: var(--fg) }\n")
	b.WriteString("@layer reset, components, utilities;\n")
	colors := []string{"red", "#0a0", "rgb(10 20 30)", "hsl(200 50% 40%)", "var(--accent)", "oklch(60% 0.1 250)"}
	for i := 0; i < rules; {
		k := i % 16
		c := colors[i%len(colors)]
		switch k {
		case 0:
			fmt.Fprintf(&b, ".u-m%d { margin: %dpx }\n", i, i%24)
		case 1:
			fmt.Fprintf(&b, ".u-p%d { padding: calc(var(--gap) * %d) }\n", i, i%5)
		case 2:
			fmt.Fprintf(&b, ".c%d .c%d-title { font-weight: 600; color: %s }\n", i%200, i%200, c)
		case 3:
			fmt.Fprintf(&b, ".nav > li.item%d > a { text-decoration: none; color: %s }\n", i%100, c)
		case 4:
			fmt.Fprintf(&b, "#sec%d p:first-child { margin-top: 0 }\n", i%300)
		case 5:
			fmt.Fprintf(&b, "[data-k%d=\"v\"] { border: 1px solid %s }\n", i%100, c)
		case 6:
			fmt.Fprintf(&b, "ul.list%d li:nth-child(2n+1) { background: #f6f8fa }\n", i%100)
		case 7:
			fmt.Fprintf(&b, ".card%d:is(.a, .b) :where(h2, h3) { font-size: 1.2em }\n", i%100)
		case 8:
			fmt.Fprintf(&b, ".btn%d:not(.disabled):hover { color: %s }\n", i%100, c)
		case 9:
			fmt.Fprintf(&b, ".icon%d::before { content: \"\\2192\"; margin-right: 4px }\n", i%100)
		case 10:
			fmt.Fprintf(&b, "@media (min-width: %dpx) { .col%d { width: %d%% } }\n", 400+i%800, i%100, 10+i%90)
		case 11:
			fmt.Fprintf(&b, "@layer components { .panel%d { border-left: 3px solid %s; padding-left: 1rem } }\n", i%100, c)
		case 12:
			fmt.Fprintf(&b, "article .meta%d span + span::before { content: \" · \" }\n", i%100)
		case 13:
			fmt.Fprintf(&b, ".grid%d:has(> .wide) { display: block }\n", i%100)
		case 14:
			fmt.Fprintf(&b, "@layer utilities { .t%d { text-align: center !important } }\n", i)
		case 15:
			fmt.Fprintf(&b, "input[type=\"text\"].f%d, textarea.f%d { border-color: %s }\n", i%100, i%100, c)
		}
		i++
	}
	b.WriteString("</style></head><body>\n")
	n := 0
	for s := 0; n < elements; s++ {
		fmt.Fprintf(&b, `<section id="sec%d" class="c%d panel%d"><h2 class="c%d-title">Section %d</h2>`, s%300, s%200, s%100, s%200, s)
		fmt.Fprintf(&b, `<ul class="nav list%d"><li class="item%d"><a href="#x">Home</a></li><li class="item%d"><a href="#y">About</a></li><li>Other</li></ul>`, s%100, s%100, (s+1)%100)
		fmt.Fprintf(&b, `<article class="card%d a"><h3>Card</h3><p class="meta%d"><span>by me</span><span>today</span></p>`, s%100, s%100)
		fmt.Fprintf(&b, `<p class="u-m%d u-p%d">Some <b>text</b> with <i class="icon%d">an icon</i> and a <a href="/l" class="btn%d">link</a>.</p></article>`, s*16%rules, (s*16+1)%rules, s%100, s%100)
		fmt.Fprintf(&b, `<div class="grid%d col%d" data-k%d="v"><div class="wide">w</div><div>n</div></div>`, s%100, s%100, s%100)
		fmt.Fprintf(&b, `<form><input type=text class="f%d"><textarea class="f%d"></textarea></form></section>`+"\n", s%100, s%100)
		n += 26
	}
	b.WriteString("</body></html>")
	return []byte(b.String())
}

func BenchmarkRenderStylesheet(b *testing.B) {
	src := cssPage(3000, 3000)
	b.SetBytes(int64(len(src)))
	var style time.Duration
	runs := 0
	for b.Loop() {
		p, err := Load(src, Options{Width: 1024})
		if err != nil {
			b.Fatal(err)
		}
		style += p.Stats.Style
		runs++
		p.Close()
	}
	b.ReportMetric(float64(style.Nanoseconds())/float64(runs), "style-ns/op")
}

func TestStylesheetPage(t *testing.T) {
	p, err := Load(cssPage(3000, 3000), Options{Width: 1024})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Stats.Styles < 10 {
		t.Errorf("only %d distinct styles", p.Stats.Styles)
	}
}
