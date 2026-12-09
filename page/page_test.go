package page

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
)

func inkRows(img *image.RGBA) (first, last int) {
	first = -1
	for y := 0; y < img.Rect.Dy(); y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+4*img.Rect.Dx()]
		for _, b := range row {
			if b != 0xff {
				if first < 0 {
					first = y
				}
				last = y
				break
			}
		}
	}
	return first, last
}

func TestRenderSample(t *testing.T) {
	src, err := os.ReadFile("../testdata/sample.html")
	if err != nil {
		t.Fatal(err)
	}
	res, err := Load(src, Options{Width: 800})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	if res.Title != "avrid — MVP" {
		t.Errorf("title = %q", res.Title)
	}
	if h := res.Image().Rect.Dy(); h < 600 {
		t.Errorf("height %d: too short for the sample", h)
	}
	first, last := inkRows(res.Image())
	if first < 0 || first > 40 || last < res.Image().Rect.Dy()-60 {
		t.Errorf("ink spans rows %d..%d of %d", first, last, res.Image().Rect.Dy())
	}
}

func TestWrapGrowsHeight(t *testing.T) {
	text := "<p>" + strings.Repeat("word ", 400) + "</p>"
	wide, err := Load([]byte(text), Options{Width: 1600})
	if err != nil {
		t.Fatal(err)
	}
	defer wide.Close()
	narrow, err := Load([]byte(text), Options{Width: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer narrow.Close()
	if nh, wh := narrow.Image().Rect.Dy(), wide.Image().Rect.Dy(); nh < 3*wh {
		t.Errorf("narrow %d vs wide %d: wrapping did not add lines", nh, wh)
	}
}

// TestTransformedFlexReplaced checks that a replaced flex item, laid out
// through a copy of its style, is transformed as a box holding it is.
func TestTransformedFlexReplaced(t *testing.T) {
	render := func(item string) []byte {
		p, err := Load([]byte(`<!doctype html><style>.row{display:flex;gap:4px;align-items:center}.row>*{flex:none}</style><div class=row><span>chip</span>`+item+`<span>after</span></div>`), Options{Width: 200, Height: 60})
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		return append([]byte(nil), p.Image().Pix...)
	}
	const svg = `<svg width=20 height=20 %s><circle cx=10 cy=10 r=8 /></svg>`
	for _, tr := range []string{"translate(0,-6.17px)", "translate(1.5px,2.25px) rotate(7deg)"} {
		got := render(fmt.Sprintf(svg, `style="transform:`+tr+`"`))
		want := render(`<div style="width:20px;height:20px;transform:` + tr + `">` + fmt.Sprintf(svg, "") + `</div>`)
		if string(got) != string(want) {
			t.Errorf("%s: the svg item paints otherwise than a div holding it", tr)
		}
	}
}

func TestOutOfMemoryFailsPage(t *testing.T) {
	text := strings.Repeat("<p>x</p>", 1<<16)
	_, err := Load([]byte(text), Options{MaxMemory: 1 << 20})
	if !errors.Is(err, pagemem.ErrOutOfMemory) {
		t.Fatalf("err = %v, want ErrOutOfMemory", err)
	}
}

func BenchmarkRenderSample(b *testing.B) {
	src, err := os.ReadFile("../testdata/sample.html")
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		p, err := Load(src, Options{Width: 800})
		if err != nil {
			b.Fatal(err)
		}
		p.Close()
	}
}

// BenchmarkRenderTransforms renders cards rotated, scaled and skewed, some
// with opacity, each drawn through a transformed layer.
func BenchmarkRenderTransforms(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<style>body{margin:8px;font:14px sans-serif} .c{display:inline-block;width:220px;height:140px;margin:30px;padding:8px;border:2px solid #333;border-radius:8px;background:linear-gradient(#fd9,#9cf)} .c:nth-child(3n){transform:rotate(8deg)} .c:nth-child(3n+1){transform:scale(1.1) skewX(-6deg);opacity:.8} .c:nth-child(3n+2){rotate:-4deg}</style>`)
	for i := range 120 {
		fmt.Fprintf(&sb, `<div class=c><b>Card %d</b><p>Some text that wraps inside the card, rotated with it.</p></div>`, i)
	}
	src := []byte(sb.String())
	for b.Loop() {
		p, err := Load(src, Options{Width: 800})
		if err != nil {
			b.Fatal(err)
		}
		p.Close()
	}
}

// BenchmarkRenderFilters renders cards with drop shadows, blurs and color
// filters, each drawn through a filtered layer.
func BenchmarkRenderFilters(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`<style>body{margin:8px;font:14px sans-serif} .c{display:inline-block;width:220px;height:140px;margin:30px;padding:8px;border-radius:8px;background:linear-gradient(#fd9,#9cf)} .c:nth-child(3n){filter:drop-shadow(4px 6px 8px rgba(0,0,0,.5))} .c:nth-child(3n+1){filter:grayscale(1) brightness(1.2)} .c:nth-child(3n+2){filter:blur(2px) saturate(2)}</style>`)
	for i := range 120 {
		fmt.Fprintf(&sb, `<div class=c><b>Card %d</b><p>Some text that wraps inside the card, filtered with it.</p></div>`, i)
	}
	src := []byte(sb.String())
	for b.Loop() {
		p, err := Load(src, Options{Width: 800})
		if err != nil {
			b.Fatal(err)
		}
		p.Close()
	}
}

// tablePage is a table-heavy page: a 300-row data table with a spanning
// header, alignments and a nested table every 25 rows.
func tablePage() []byte {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><title>tables</title><table border=1 cellpadding=3 cellspacing=0 width="100%">`)
	b.WriteString(`<caption>Quarterly figures</caption><thead><tr><th rowspan=2>Item<th colspan=4>Quarter<th rowspan=2>Notes`)
	b.WriteString(`<tr><th>Q1<th>Q2<th>Q3<th>Q4</thead><tbody>`)
	for i := range 300 {
		fmt.Fprintf(&b, `<tr%s><td>item %d<td align=right>%d<td align=right>%d<td align=right>%d<td align=right>%d<td>`,
			map[bool]string{true: ` bgcolor="#eef"`}[i%2 == 0], i, i*17%1000, i*31%1000, i*7%1000, i*13%1000)
		if i%25 == 0 {
			b.WriteString(`<table border=1><tr><td>nested<td>cell<tr><td colspan=2>spanning</table>`)
		} else {
			b.WriteString(`some note text that wraps when the column is narrow`)
		}
	}
	b.WriteString(`</tbody><tfoot><tr><td colspan=6 align=center>end</tfoot></table>`)
	return []byte(b.String())
}

func BenchmarkRenderTables(b *testing.B) {
	src := tablePage()
	for b.Loop() {
		p, err := Load(src, Options{Width: 800})
		if err != nil {
			b.Fatal(err)
		}
		p.Close()
	}
}

// FuzzRender loads and paints arbitrary HTML: it must not crash or hang.
// Running out of page memory is an acceptable failure.
// FuzzRenderCSS renders markup under a fuzzed style sheet.
func FuzzRenderCSS(f *testing.F) {
	body := []byte(`<div id=a class="b c"><p>text <span>span</span> <q>q</q></p><ul><li>x<li>y</ul>` +
		`<table><tr><td>1<td>2</table><input value=v><pre>pre</pre></div>`)
	for _, s := range []string{
		`* { margin: calc(1em - 50%); padding: var(--p, 3px) } :root { --p: var(--q); --q: var(--p) }`,
		`li::before { content: counter(x, upper-roman) attr(class) open-quote } li { counter-increment: x 2147483647 }`,
		`@media (max-width: 100px) { p { display: none } } span { display: table-cell; font: 900 1e9px/0 monospace }`,
		`div { border: 1e30px solid; width: max(1vw, 100%); line-height: -1; font-size: 0.0001px }`,
		`@layer x { :has(p) { display: inline-table; white-space: pre-wrap; text-transform: capitalize } }`,
		`@scope (div, :scope) to (> p, :scope span) { > p { color: red } :scope { display: flex } @scope (li) to (:scope) { :has(:scope) { float: left } } } @scope { td:scope ~ td { width: 9px } } @scope to (q) { * { display: inline } }`,
		`q { quotes: "a" "b" "c" "d" } q::after, q::before { display: block; content: close-quote close-quote }`,
		`@counter-style a { system: extends b; pad: 2147483647 ""; range: -2147483648 infinite } @counter-style b { system: additive; additive-symbols: 2147483647 x, 1 "", 0 z; negative: "-" "" } ul { list-style: a inside } li:last-child::marker { content: counter(list-item, b) counters(list-item, "", a) open-quote; font-size: 1e9px; letter-spacing: -1e30px; text-transform: capitalize } li { list-style-type: "" } p::before { content: counter(x, a) }`,
		`* { border: 7px double red; border-radius: 50% 1e9px / 3px 0 } span { border: 3px dotted; border-radius: 4px }`,
		`p { border-style: groove ridge dashed dotted; border-width: 1px 9px 0 4px; border-radius: 100% / 1px 2px 3px }`,
		`div { background: repeating-radial-gradient(circle closest-corner at 0 100%, red 0 0, blue 1e9px) 1px 2px / 0 50% no-repeat, linear-gradient(1turn, red -50%, rgba(0,0,0,.1) 200%) right 3px bottom -1e9px / cover round, #0f0 }`,
		`li { background-image: linear-gradient(to left top, red 10px, 5%, blue, green 0); background-size: 1px 1px; background-clip: content-box; background-origin: border-box; border-radius: 1px }`,
		`div { box-shadow: 0 0 1e9px 1e9px red, inset -5px 3px 0 -1e9px blue, 1px 1px 40px #0008; border-radius: 50%; outline: 9px groove; outline-offset: -1e9px }`,
		`* { box-shadow: inset 0 0 3px 200px rgba(0,0,0,.5), 2px 2px; outline: auto 1e9px; border: 3px solid; padding: 0; width: 1px; height: 0 }`,
		`* { text-shadow: 1e9px -1e9px 1e9px red, 0 0 3px, 1px 1px 0 rgba(0,0,0,.5) } b { text-shadow: none } i { text-shadow: inherit }`,
		`div { transform: translate(-1e9%, 1e30px) rotate(3deg) matrix(1,0,0,1,1e38,-1e38); translate: 50% 1e9px 3px } p { transform: none; translate: none } span { transform: translateX(10%); position: absolute; display: inline }`,
		`* { margin: calc(1e9% - 1e30px) 5%; padding: calc(10% - 3px) 1e9%; width: calc(100% + 1e38px); min-height: calc(5% - 0px); max-width: calc(1% - 1e9px); top: calc(-1e9% + 1px); left: 50%; position: relative } span { position: absolute; inset: calc(10% - 1px) } ul { display: flex } li { width: calc(50% - 1px); height: calc(100% + 0%) } p { margin: inherit; padding: initial }`,
		`* { width: min(100%, 1e30px); margin: max(-1e9%, 5px, 1%) clamp(1e9px, -5%, 1px); padding: calc(min(10%, 4px) * -1e30 / 3); max-width: calc(max(1%, 1px) - min(2%, 2px)); left: min(1%, 1px, 2%, 2px, 3%, 3px, 4%, 4px, 5%, 5px, 6%, 6px, 7%, 7px, 8%, 8px, 9%, 9px); position: absolute; min-height: clamp(0px, 50%, -1px) } li { height: max(min(max(min(1%, 1px), 2%), 2px), 3%) }`,
		`table { height: 1e9px } tr, tbody { position: relative; top: 1e9%; left: -50%; z-index: -1 } td { position: relative; top: 100%; bottom: 5px } td::after { content: "x"; position: absolute; inset: 0 } tr:first-child { position: sticky }`,
		`* { direction: rtl; unicode-bidi: isolate } b, q { unicode-bidi: bidi-override } i { unicode-bidi: isolate-override; direction: ltr } p { direction: ltr; text-indent: -1e9px } span { padding-inline: 1e9px 3px; margin-inline-start: -1e30px; border-inline-end: 9px solid } q::before { content: "אב ("; direction: rtl }`,
		`html { overflow: scroll; width: 100vw; height: 100vh } * { overflow: scroll; padding: 10% 1e9px; direction: rtl } p { overflow-x: scroll; width: 1px; height: 0; box-sizing: border-box; aspect-ratio: 1e9 } li { display: inline-block; overflow-y: scroll; max-height: 3px; min-width: 1e30px }`,
		`* { fill: currentColor; stroke: url(#x) none; stroke-width: 1e30px; fill-opacity: 150%; stroke-opacity: -1 } p { fill: inherit; stroke: rgb(0 0 0 / .5); stroke-width: -1px } span { fill: initial; stroke: unset }`,
		`* { text-anchor: middle; letter-spacing: -1e30px; word-spacing: 1e9px } p { text-anchor: end } span { text-anchor: inherit; font-size: 1e9px }`,
		`div { writing-mode: vertical-rl; height: 1e9px } p { writing-mode: sideways-lr; columns: 2; inline-size: 50%; block-size: 1e-9px } span { writing-mode: horizontal-tb; display: inline-block; vertical-align: middle; transform: rotate(9deg) } li { writing-mode: vertical-lr; position: absolute; inset: 0; aspect-ratio: 3 } ul { display: grid } table, q { writing-mode: sideways-rl; text-orientation: upright }`,
		`div { width: calc-size(calc-size(fit-content, size * 1e30), min(size, -1e9px) / 0.001); height: calc-size(auto, size - 1e30px); min-width: calc-size(auto, clamp(size, 1e9px, size * -2)) } p { display: flex; aspect-ratio: 1e-9; min-height: calc-size(auto, size * size) } span { float: left; width: calc-size(any, 5px) }`,
		`* { filter: blur(3px) drop-shadow(2px -3px 4px rgba(0,0,0,.5)) } p { filter: brightness(0) url(#a) } div { filter: invert(1) blur(1e9px) }`,
		`* { clip-path: circle(1e9% at -1e30px 50%) } p { clip-path: polygon(evenodd, 0 0, 1e9px 1e30%, 50% -1e9px) margin-box; transform: rotate(5deg) } span { clip-path: path("M0 0L1e30 1e30Q-5 5 9 9z"); opacity: .5 } div { clip-path: inset(-1e9px round 1e9px 0 / 50%); filter: blur(2px) } li { clip-path: ellipse(farthest-side closest-side at right 1e9px top) padding-box } ul { clip-path: xywh(1px 2px 1e9% 3px round 1px) content-box }`,
		`* { transform: rotate(7deg) skewX(10deg); transform-origin: calc(50% - 1e9px) 0 } p { scale: 1e-9 } div { overflow: hidden; opacity: .5 }`,
		`p, li { float: left; height: 1e9px } div, ul { clear: both; margin: -1e30px 0 1e30px } span { display: block; margin-top: -50%; overflow: hidden } q { display: flow-root; margin: 1e9px 0 -1e9px }`,
		`* { display: table-cell } p, q { display: table-row } span { display: table-row-group; float: left } ul { display: table-column-group } li { display: table-caption; position: absolute } body { display: inline } div::before { content: "x"; display: table-row }`,
		`table, td { border-collapse: collapse; border: 1e30px double red } td { border-style: hidden solid inset; border-width: 0 3px 1e9px } tr { border: 7px dashed } tbody { border: 2px ridge; display: table-row } td:nth-child(2) { display: table-cell; border-collapse: separate }`,
		`div { background: radial-gradient(circle at calc(1e9% - 1e30px) calc(-50% + 3px), red calc(-1e9% + 1px), blue calc(100% - 1e30px)) calc(100% - 1e9px) calc(1e9% + 1px) / calc(1e30px - 1e9%) calc(50% - 1px), linear-gradient(red calc(10% + 5px), blue) center / calc(-1% + 0px) auto } p { background-position: right calc(10% - 3px) bottom calc(-5% + 1px) }`,
		`div, p { overflow: hidden; border-radius: 40% 1e9px; opacity: .5; position: relative; top: -3px } span { position: absolute; z-index: -1; float: left; overflow: clip; border-radius: 3px }`,
		`* { width: attr(id type(<length> | auto), 3px); color: attr(class type(<color>)); margin: attr(class px, attr(id %)); content: attr(id); --v: attr(class type(*)); padding: var(--v) attr(x number) } p { border-width: attr(data-q type(<length-percentage>), attr(class em)); background: attr(id) }`,
		`p, li { text-indent: calc(50% - 1e9px); border-radius: calc(1e30% - 3px) calc(-5% + 1px) / calc(10px - 50%) 0 } ul { text-indent: -1e9%; float: left } pre { text-indent: calc(1em + 1e38%); border-top-left-radius: calc(100% + 1e9px) calc(-1% - 1px) }`,
		`div, ul { columns: 3 1e9px; column-gap: -5%; column-rule: 1e9px solid; column-fill: auto; height: 1e9px; orphans: 2147483647; widows: 0 } p, li { column-span: all; break-before: column; break-inside: avoid; margin: -1e9px 0 1e30px; border: 3px solid; background: red } q, span { column-span: all; display: block; float: left } td { columns: 2 1px; display: inline-block } pre { break-after: avoid; columns: 1e9 }`,
		`* { font-size: 0; line-height: 2em; text-decoration: underline overline; text-shadow: 0 0 9px } span, q { position: relative; left: 1e9%; top: -100% } p { display: block } li { position: absolute; right: 0; bottom: 1em; width: 50% } pre { font-size: 1em; text-indent: 3ex; letter-spacing: 1ch }`,
		`div, ul { perspective: 1px; perspective-origin: -1e9px 1e30%; transform-style: preserve-3d; transform: rotateX(91deg) } ol, li { transform-style: preserve-3d; transform: translateZ(1e9px) rotate(1deg) } p, li { transform: rotateY(89.9deg) translateZ(1e9px) matrix3d(1,0,0,1e9,0,1,0,-1,0,0,1,0,1e30,0,0,0); backface-visibility: hidden; opacity: .5 } span { display: inline-block; transform: perspective(0) rotate3d(1,1e9,0,-90deg) scale3d(1e9,0,-1); rotate: 1 0 0 45deg; translate: 1px 2px 1e30px; scale: 2 3 0 } q { display: block; transform: translateZ(-1e9px) } pre { transform: matrix3d(0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0) }`,
	} {
		f.Add([]byte(s), body, uint16(400))
	}
	f.Add([]byte(`table { border-collapse: collapse } td, th, tr, tbody, table { border: 3px solid }`),
		[]byte(`<table><thead><tr><th colspan=3>h</thead><tr><td rowspan=0>a<td colspan=2>b<tr><td>c<td><table><td>n</table></table>`+
			`<table style="display: inline-table"><tr></tr><tbody></tbody></table>`), uint16(300))
	f.Add([]byte(`:before{content:counter(a,`), []byte(`0`), uint16(659))
	f.Fuzz(func(t *testing.T, sheet, markup []byte, width uint16) {
		hang := time.AfterFunc(10*time.Second, func() { panic("render took over 10s") })
		defer hang.Stop()
		src := append(append(append([]byte("<style>"), sheet...), "</style>"...), markup...)
		p, err := Load(src, Options{Width: 1 + int(width%2000), MaxHeight: 4096, MaxMemory: 64 << 20})
		if err != nil {
			if !errors.Is(err, pagemem.ErrOutOfMemory) && !strings.Contains(err.Error(), "canvas exceeds") {
				t.Fatal(err)
			}
			return
		}
		p.Close()
	})
}

func FuzzRender(f *testing.F) {
	pages, _ := filepath.Glob("../testdata/render/*.html")
	for _, path := range append(pages, "../testdata/sample.html") {
		if src, err := os.ReadFile(path); err == nil {
			f.Add(src, uint16(640))
		}
	}
	f.Add([]byte(`<table><tr><td rowspan=0 colspan=1000>x<td><table><caption>c</table></table>`), uint16(1))
	f.Add([]byte(`<div style="width:9px;line-height:0"><b style="float:right;width:99px;height:1px"></b><p style="margin:0 -50px"><i style="float:left;width:1e9px;height:0"></i><i style="float:left;width:5px;clear:right">x</i>y<i style="float:right;width:-1px"></i></div>`), uint16(40))
	f.Add([]byte(`<div style="overflow:hidden;width:9px"><div style="margin-top:-1e9px"><div><i style="float:left;width:9px;height:5px"></i><b style="float:right;width:1px"></b></div><table style="margin-top:1e30px;width:9px"><td>x</table><div style="display:flow-root;margin:-3px 0 0;width:8px"><img style="float:left;width:9px"></div></div></div>`), uint16(30))
	f.Add([]byte(`<p style="width:5ch">a <nobr>bb<i style="float:left;width:9ch">x</i>c<b style="float:right;margin:-1e9px">y</b>dd<i style="float:left">z</i></nobr><span style="white-space:pre">q<s style="float:right;width:0"></s>  r</span>`), uint16(60))
	f.Add([]byte(`<table style="caption-side:bottom;float:left"><caption style="margin:-1e9px;caption-side:top">t<caption style="position:relative;top:9px">b<tr><td>x</table><table style="display:inline-table;caption-side:block-end"><caption style="float:right;height:99999px">c</table>`), uint16(80))
	f.Add([]byte(`<ol start=99999999999><span><b style="display:list-item flow-root;float:right;margin:-1e9px"><div style="float:left;width:1e30px">x</div></b><i style="display:list-item block flow-root;list-style-position:inside"><p>y</i></span><li style="display:inline list-item">z`), uint16(20))
	f.Add([]byte(`<div style="width:9px;margin:0 50px"><i style="float:left;width:0;height:5px"></i><b style="float:right;clear:left;width:0;margin-left:-1e9px;height:1e9px"></b><p style="overflow:hidden;margin:0 -1e30px;height:9px"></p><i style="float:right;width:3px;height:2px"></i><q style="display:flow-root;margin-left:-50px;width:1e9px">x y</q></div>`), uint16(40))
	f.Add([]byte(`<div style="display:flex;height:9px;max-height:fit-content"><p style="height:1e30px;max-height:min-content;box-sizing:border-box;padding:5px;min-height:-1e9px">x<b style="position:absolute;inset:0;max-height:fit-content(1px);aspect-ratio:1">y</b></div><div style="height:5%;max-height:max-content;min-height:min-content">z</div>`), uint16(20))
	f.Add([]byte(`<p style="position:relative;height:9px"><select style="position:absolute;inset:0 -1e9px;box-sizing:border-box;padding:1e30px" size=3><option>a</select><textarea style="position:absolute;top:0;bottom:-5px;left:1e9px;right:0;max-height:fit-content;aspect-ratio:2"></textarea><input type=range style="position:absolute;inset:50%;min-width:1e9px"><meter style="position:fixed;inset:0"></meter>`), uint16(30))
	f.Add([]byte(`<div style="width:5px"><i style="float:left;width:4px;height:9px"></i><table style="width:1px;table-layout:fixed"><caption style="margin:0 -1e9px;width:1e30px">c</caption><caption style="min-width:1e9px;display:table-caption">d<table><caption>e</caption></table></caption><tr><td colspan=3>x</table></div>`), uint16(20))
	f.Add([]byte(`<p style="line-height:0"><sub style="vertical-align:-1e30px"><b style="display:inline-block;vertical-align:calc(1e9% - 3px);line-height:1e9px">a<br>b<span style="vertical-align:super">c</span></b><img style="vertical-align:1e9px"></sub><span style="display:inline-flex;vertical-align:-50%">d</span><table style="display:inline-table;vertical-align:9px"><td style="vertical-align:3px">e</table>`), uint16(30))
	f.Add([]byte(`<div style="width:9px"><span style="border-right:1e9px solid"><img style="width:9px"> </span><b style="padding:0 -3px"> <i> </i></b><table style="overflow:hidden;border:1e30px solid;border-collapse:collapse"><caption>c</caption><tr><td style="margin:-9px">x</table><table style="overflow-x:clip;display:inline-table"><td>y</table></div>`), uint16(20))
	f.Add([]byte(`<table style="table-layout:fixed;width:-5%;border-spacing:1e9px"><col style="width:200%"><col span=1000 style="width:1e30px"><caption style="width:9px">c</caption><tr><td colspan=0 style="width:150%;padding:1e9px">a<td style="width:-1px">b<tr><td rowspan=0>c</table><table style="table-layout:fixed;width:0;box-sizing:border-box;border:9px solid"><td>d</table>`), uint16(20))
	f.Add([]byte("\xef\xbb\xbf<!DOCTYPE html><style>\xef\xbb\xbfp{color:red}</style><p>x"), uint16(10))
	f.Add([]byte(`<div style="display:flex;flex-flow:column wrap;width:9px;aspect-ratio:1/9;max-height:-1px"><div style="aspect-ratio:0/1;flex:1;min-width:1e9px">a</div><div style="aspect-ratio:1e30;align-self:start;box-sizing:border-box;padding:1e9px"><div style="width:1e30px"></div></div></div><span style="display:inline-flex;flex-direction:column-reverse;flex-wrap:wrap-reverse;aspect-ratio:2;height:0"><b style="aspect-ratio:1;flex:1;height:50%"></b></span>`), uint16(20))
	f.Add([]byte(`<div style="display:flex;flex-flow:column wrap;aspect-ratio:1"><div style="flex:1"><div style="aspect-ratio:1e30;box-sizing:border-box;padding:1e9px"></div></div></div>`), uint16(20))
	f.Add([]byte(`<canvas width=0 height=30 style="min-width:1e30px;max-height:-5%;min-height:1e9px"></canvas><canvas width=60 height=1 style="max-width:0;min-width:1e-9px;max-height:0;box-sizing:border-box;padding:9px;aspect-ratio:0.001"></canvas><img width=5 height=1e9 style="height:1px;min-height:1e30px;max-width:-1px"><video style="min-width:9px;min-height:1e9px;aspect-ratio:1e-30"></video>`), uint16(20))
	f.Add([]byte(`<div style="display:flex"><p style="min-height:1e30px;max-height:-1px;aspect-ratio:1e-30;min-width:0">x</p><p style="max-height:5%;aspect-ratio:2;box-sizing:border-box;padding:1e9px"><i style="width:1e30px"></i></p><div style="display:flex;flex-direction:column;height:1px"><b style="max-width:0;min-width:1e9px;width:5%;aspect-ratio:1e30"><i style="height:1e30px"></i></b></div></div>`), uint16(20))
	f.Add([]byte(`<span style="float:left"><img width=1e30 height=0 style="width:100%;max-width:-5%;min-width:1e9px"><canvas width=0 height=9 style="max-width:50%;height:100%;box-sizing:border-box;padding:1e9px"></canvas></span><table style="width:0"><td><video style="width:300%;aspect-ratio:1e-9"></video>`), uint16(20))
	f.Add([]byte(`<span style="display:inline-flex;flex-flow:column wrap;height:1e30px"><img width=0 height=0 style="flex:1;min-height:0;max-width:-1px"><canvas width=1e9 height=1 style="flex:1e30;box-sizing:border-box;padding:9px;height:50%"></canvas><video style="align-self:baseline;margin:-1e9px"></video></span><div style="display:flex;align-items:baseline"><canvas style="margin-bottom:1e30px"></canvas>x</div>`), uint16(20))
	f.Add([]byte(`<video poster="data:image/gif;base64,R0lGODlhAQABAAAAACw=" style="width:0;aspect-ratio:auto 1e30;object-fit:none"></video><video poster=" " style="height:1e9px;min-width:1e30px"></video><div style="display:flex;flex-direction:column"><video poster=x style="flex:1"></video></div>`), uint16(20))
	f.Add([]byte(`<picture><source srcset=",,, a 0x,b 1e400x" sizes="(" media="(min-width:"><source srcset="c 9w 9h 9w" sizes="-1px,calc(1px" type=" IMAGE/PNG ; q=1"><img srcset="d 1x," sizes="0,1e30vw" style="object-fit:none"></picture><img srcset="e 0.0000001x" width=0><img srcset="(f 2x">`), uint16(20))
	f.Add([]byte(`<table style="aspect-ratio:1e-30;width:1e9px;box-sizing:border-box;border:1e30px solid"></table><table style="aspect-ratio:9;border-collapse:collapse"><tr><td rowspan=0 style="aspect-ratio:1;height:5%">x</table><table style="height:-1px"></table>`), uint16(20))
	f.Add([]byte(`<div style="display:grid;grid-template-columns:repeat(auto-fill,minmax(1e-9px,1e30fr)) [a] fit-content(-5%) repeat(999,1fr);grid-auto-rows:0 1e9px;gap:1e30px 5%"><b style="grid-column:-999/a 99;grid-row:span 9999">x</b><i style="grid-area:a/a/a/a;aspect-ratio:1e-30;justify-self:center;margin:auto"></i><p style="grid-column:span 1000/-1000;position:absolute">y</p>z<img style="grid-row:1/-1;align-self:stretch;justify-self:stretch"></div>`), uint16(20))
	f.Add([]byte(`<span style="display:inline-grid;grid:auto-flow dense 1fr/repeat(auto-fit,0);grid-template-areas:'a a' 'b .' 'b c';height:1e30px;width:min-content"><b style="grid-area:b;order:-9;min-width:1e9px">x</b><i style="grid-column:a-start/c-end;grid-row:span a/c-start">y</i><div style="display:grid;grid-template-columns:minmax(max-content,min-content) auto 1fr;width:5%;aspect-ratio:2"><i style="grid-column:2/span 99;height:100%">z</i></div></span>`), uint16(20))
	f.Add([]byte(`<div dir=rtl style="text-indent:-1e9px;position:relative;width:5px"><ol style="padding-inline:1e30px -1px;margin-inline-end:auto"><li>x<span style="position:relative;left:1e9%;right:-5%">y<b style="position:absolute;inset-inline:auto">z</b><br>w</span></ol><div style="float:inline-end;width:1e9px"></div><p style="direction:ltr;margin:0 -1e30px;width:1e30px;overflow:hidden;text-align:match-parent">q</div><table style="direction:rtl;margin-left:1e9px"></table>`), uint16(20))
	f.Add([]byte(`<p dir=rtl style="text-indent:9px;width:50px">a (b [c) d] ((((e 1.5% אב́ג<span style="padding:0 1e9px;border-left:3px solid;position:relative">שלום x<b style="position:absolute">y</b>عربي ٤٥ <i dir=ltr style="margin:0 -5px">x)</i>&#9;</span>!<img width=5> «z»</p><p>q אב<br>ג, 3 <span style="direction:rtl;padding-right:9px">מ<u>w</u>‏</span><s style="position:absolute">a</s>`), uint16(40))
	f.Add([]byte(`<svg width=1e30 height=-5% viewBox="0 0 0 1e-30" preserveAspectRatio="xMaxYMin slice"><g transform="scale(-1e9 0) translate(1e38)" fill="url(#a) red" opacity="nan"><rect width=1e9% height=-1 rx=1e30 stroke="#0f08" stroke-width="1e9"/><circle r="1e-40" fill="currentColor"/><svg x=1e9 width=0 viewBox="1 1 -1 1"><ellipse rx=5 ry=-5 stroke=blue /></svg></g><rect transform="rotate(45)" width=9 height=9 /><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><g><rect width=1 height=1 /></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></g></svg><svg style="position:absolute;height:50%;float:left;width:auto"><foreignObject><p>x</svg><span><svg viewBox="0 0 4 1" style="display:block;aspect-ratio:auto 1/9;min-width:1e9px"></svg></span>`), uint16(20))
	f.Add([]byte(`<svg viewBox="0 0 9 9"><circle r=1e9 stroke=red stroke-dasharray="1e-30,1e-30" stroke-dashoffset=-1e38 /><line x2=1e30 stroke=blue stroke-dasharray="0 0 0 1e-9" stroke-linecap=round /><rect width=9 height=9 rx=1 stroke=red stroke-dasharray="1 2 3" stroke-dashoffset=1e9 /><path d="M1e30 1e30 L-1e30 5 Q 1 1e-30 nan 5 T 1 1 1 1 C 0 0 0 0 0 0 S 1 1 2 2 A 1e30 1e-30 720 1 1 9 9 a0 5 0 00 1 1 a5 5 0 1 1 0 0 h1e9 v-1e9 z m 1 1 l 1 1 Z 5 5" stroke="red" stroke-width="1e9" stroke-linejoin="round" stroke-linecap="square" fill-rule="evenodd" stroke-miterlimit="1"/><polyline points="1,1 1,1 1,1" stroke=blue stroke-linecap=round /><polygon points="0 0 1e38 0 0 1e38 -1e38 -1e38 5" transform="rotate(1e9) skewX(90) matrix(1e30 0 0 1e-30 0 0)"/><line x2=9 stroke=green transform="scale(0)"/><path d="M0 0 L 0 0 z M 9 9" stroke=black stroke-linecap=round /><circle r=4 transform="rotate(45 4 4) skewY(-30)" stroke=red /><svg x=1 y=1 width=1e9 height=0.5 viewBox="0 0 1 1"><path d="M0 0C1 1"/></svg></svg>`), uint16(20))
	f.Add([]byte(`<svg><g id=a><use href="#a"/><use href="#b"/></g><use id=b href="#a" x=1e30 /><use href="#c"/><symbol id=c viewBox="0 0 1 1"><use href="#d"/><use href="#d"/><use href="#d"/><use href="#d"/></symbol><g id=d><use href="#e"/><use href="#e"/><use href="#e"/><use href="#e"/></g><g id=e><use href="#c" width=-1 height=1e9%/><rect width=1 height=1 /></g><use xlink:href="#a" href="" /><use href="#"/><use href="#html"/></svg><p id=html><svg><use href="#e" transform="scale(1e-30)"/></svg>`), uint16(20))
	f.Add([]byte(`<svg><linearGradient id=a href="#b" x1=1e30 x2=nan gradientTransform="scale(0)"><stop offset=2 /><stop offset=-1 stop-color=red stop-opacity=9 /></linearGradient><radialGradient id=b href="#a" r=-1 fr=5 fx=1e9 spreadMethod=reflect gradientUnits=userSpaceOnUse></radialGradient><linearGradient id=c><stop offset=.5 /></linearGradient><linearGradient id=d href="#d"/><rect width=9 height=9 fill="url(#a)" stroke="url(#b) red" /><line x2=9 stroke="url(#a)"/><circle r=1e30 fill="url(#c)" stroke="url(#d)" /><path d="M0 0h1e-30v1e-30z" fill="url('#a')" transform="matrix(1e30 1e30 1e30 1e30 0 0)"/><rect width=9 height=9 fill="url(#p)"/><pattern id=p /></svg>`), uint16(20))
	f.Add([]byte(`<svg><text x="1e30 nan -1e30 5%" y=2em dx=",,1 2" dy="1e9" font-size=1e9 text-anchor=end letter-spacing=-1e30>a b<tspan x=0 font-size=0>c</tspan><tspan><tspan><a><tspan dy=-5 text-anchor=middle>\u0000\uffff &#x1F600;</tspan></a></tspan></tspan>   </text><text>   </text><text/><text fill="url(#g)" stroke=red stroke-dasharray=1 transform="scale(1e-9)">x</text><linearGradient id=g><stop/><stop offset=1 stop-color=red /></linearGradient><textPath>t</textPath></svg>`), uint16(20))
	f.Add([]byte(`<img src="data:image/svg+xml,<?xml?><!DOCTYPE svg [<!ENTITY a '>'>]><!-- > --><svg width=1e30mm height=-1 viewBox='0 0 0 1' style='background:red'><style>@import 'x.css'; svg{fill:url(#a)} :root{display:none}</style><use href='%23u' id=u /><linearGradient id=a href='%23a'/><text>t</text><svg><image href='data:image/svg+xml,<svg/>'/></svg></svg>" style="aspect-ratio:1e-9;width:1e9px"><img src="data:image/svg+xml,<svg width='5em' height='50%' viewBox='0 0 1e-30 1e30'/>"><img src="data:image/svg+xml,<?xml"><img src="data:image/svg+xml,<svgx>"><input type=image src="img/logo.svg"><img src="img/logo.svg" style="object-fit:cover;border-radius:50%;width:9px">`), uint16(90))
	f.Add([]byte(`<div style="width:1e9px;height:1e9px;background:url(img/sheet.svg) 0 0 / 1px 1px, url(img/logo.svg) -1e30px 1e30px / 1e-9px, url(&quot;data:image/svg+xml,<svg viewBox='0 0 0 0' width='-5'/>&quot;) no-repeat center / cover;border-radius:50%"></div><p style="background:url(img/logo.svg) repeat-y right / 0 auto;background-clip:content-box;padding:1e9px">x`), uint16(70))
	f.Add([]byte(`<svg><clipPath id=a clip-path="url(#a)" clipPathUnits=objectBoundingBox transform="scale(0)"><use href="#b"/><rect width=1e30 height=1e30 /><text>t</text><line x2=9 /></clipPath><clipPath id=b><rect id=b width=9 height=9 clip-path="url(#a)"/></clipPath><clipPath id=e /><g clip-path="url(#a)"><g clip-path="url(#b)"><g clip-path="url(#e)"><rect width=9 height=9 /></g><circle r=5 clip-path="url(#a)"/></g><text clip-path="url(#b)">x</text></g><path d="M0 0h1e9v1e9z" clip-path="url(#a)"/><polygon points="" clip-path="url(#a)"/><g clip-path="url(#nope)"><rect width=9 height=9 /></g></svg>`), uint16(40))
	f.Add([]byte(`<style>*::first-letter{float:left;font-size:1e9px;position:absolute;display:none;display:table;padding:1e30px} p::first-letter{display:none} p::before{content:"\"'"}</style><div><p>  </p><p>&#x1F1EC;&#x1F1E7;&#x200D;&#x301;x</p><table><caption>c<td>x</table><ul><li><b><i>  y</i></b></ul><p>"</p><span>z<div>block</div></span></div><textarea>t</textarea><select><option>o</select><svg><text>t</text></svg>`), uint16(30))
	f.Add([]byte(`<style>*::first-line{font-size:1e9px;line-height:-1;letter-spacing:-1e30px;text-transform:full-width;background:red;text-decoration:underline;display:block;float:left} p::first-line{font-size:0;text-shadow:1px 1px 1e9px red}</style><p style="text-indent:-1e9px;width:0">a <span style="padding:1e9px;border:5px solid">b c</span>&#xfeff;d<br>e<img>f <i style="display:inline-block">g h</i>&#xad;</p><div dir=rtl><p>ש x<wbr>y	z</p></div><pre>  q
r</pre>`), uint16(30))
	f.Add([]byte(`<style>div{transform:rotate(1e9deg) scale(1e30);transform-origin:-1e30px 50%} p{transform:matrix(0,0,0,0,0,0)} i{transform:skew(89.9999deg) scale(-1e-30);opacity:.5;overflow:hidden;border-radius:9px;display:block} b{rotate:90deg;scale:1e9 0;position:absolute;width:1e9px;height:9px}</style><div><p>a<div style="transform:rotate(3deg)"><i>x<b>y</b><span style="position:fixed;transform:scale(2)">z</span></i></div></p><img style="transform:rotate(9deg)" src="img/alpha.png"></div><table style="transform:rotate(5deg)"><tr style="transform:scale(2)"><td style="transform:skewY(5deg)">c</table>`), uint16(30))
	f.Add([]byte(`<style>div{filter:blur(1e9px) drop-shadow(-1e30px 1e30px 1e30px red)} p{filter:drop-shadow(1e9px 0 0) brightness(1e30) contrast(-0) hue-rotate(1e30deg) url(#x)} i{filter:blur(0) opacity(0) invert(9);transform:rotate(30deg);position:absolute} b{filter:saturate(1e9) blur(4000px);width:1e9px;height:1px;display:block}</style><div><p>a<i>b<b>c</b><span style="position:fixed;filter:blur(2px)">d</span></i></p></div><img style="filter:grayscale(1) drop-shadow(2px 2px 2px blue)" src="img/alpha.png"><svg style="filter:blur(3px)"><rect width=9 height=9 /></svg>`), uint16(30))
	f.Add([]byte(`<fieldset><legend><select size=99 multiple><option>a</select></legend><ol reversed start=-5><li value=0>x`), uint16(30))
	f.Add([]byte(`<img src="img/alpha.png" width=0 height=99999><img src="img/photo.jpg" style="width:1px">`), uint16(100))
	f.Add([]byte(`<div style="aspect-ratio:auto 1e-30/1e30;width:1e30px;box-sizing:border-box;padding:9px"><b style="position:absolute;aspect-ratio:0;height:1e9px;min-width:-1px"></b></div><p style="display:flex;flex-flow:column wrap;height:5px"><i style="aspect-ratio:1e9;flex:1"></i><img src="img/photo.jpg" style="aspect-ratio:3/0;height:0;object-fit:cover;object-position:right -1e9px bottom 1e9%"><img src="img/alpha.png" style="width:1px;height:99999px;object-fit:scale-down;border-radius:50%">`), uint16(200))
	f.Add([]byte(`<math display=block style="writing-mode:vertical-rl;columns:2;padding:1e9px"><mfrac linethickness="-1e30%"><mi>a</mi></mfrac><mroot><mi>x</mi><mn>1</mn><mn>2</mn></mroot><mmultiscripts><mi>R</mi><mi>i</mi><mprescripts/><mprescripts/><none/></mmultiscripts><mo minsize="1e30px" maxsize="-1%" lspace="1e9em" stretchy=true symmetric=true>(</mo><mrow><mo>|</mo><msup><mo largeop=true movablelimits=true>∑</mo><mo stretchy=true>[</mo></msup></mrow><mpadded width="-1e9px" height="200%" depth="-5%" voffset="1e30px" lspace="-50%"><mspace width="1e30px" height="-1px" depth="1e9px"></mspace></mpadded><munderover><mo>∫</mo></munderover><mtable style="display:flex"><mtr><mtd columnspan=0 rowspan=99999 style="float:left;display:grid"><mi>x</mi></mtd><mtd columnspan=1e9><mtable><mtr><mtd><mo stretchy=true>{</mo></mtd></mtr></mtable></mtd></mtr><mtd>loose</mtd></mtable><mi mathvariant=bold-italic>𝑥ı</mi><mtext style="position:absolute">t<math><mi>q</mi></math></mtext></math><p>a <math style="float:right;display:inline-block;width:1px"><msqrt></msqrt><msub><mi>z</mi></msub></math> b`), uint16(90))
	f.Add([]byte(`<div style="background: url(img/alpha.png) 0 0 / 1px 99999px, url(img/photo.jpg) no-repeat right -9px bottom / cover; border-radius: 9px; height: 30px">x<p style="background: url(img/missing.png), url(img/photo.jpg) repeat-y 50% / 0 auto">y`), uint16(300))
	f.Add([]byte(`<style>@font-face{font-family:f0;src:url(fonts/Ahem.ttf);font-weight:100 900;font-style:oblique}@font-face{font-family:f1;src:url(fonts/Ahem.ttf);font-weight:120 900;font-style:oblique}@font-face{font-family:f2;src:url(fonts/Ahem.ttf);font-weight:140 900;font-style:oblique}@font-face{font-family:f3;src:url(fonts/Ahem.ttf);font-weight:160 900;font-style:oblique}@font-face{font-family:f4;src:url(fonts/Ahem.ttf);font-weight:180 900;font-style:oblique}@font-face{font-family:f5;src:url(fonts/Ahem.ttf);font-weight:200 900;font-style:oblique}@font-face{font-family:f6;src:url(fonts/Ahem.ttf);font-weight:220 900;font-style:oblique}@font-face{font-family:f7;src:url(fonts/Ahem.ttf);font-weight:240 900;font-style:oblique}@font-face{font-family:f8;src:url(fonts/Ahem.ttf);font-weight:260 900;font-style:oblique}@font-face{font-family:f9;src:url(fonts/Ahem.ttf);font-weight:280 900;font-style:oblique}@font-face{font-family:f10;src:url(fonts/Ahem.ttf);font-weight:300 900;font-style:oblique}@font-face{font-family:f11;src:url(fonts/Ahem.ttf);font-weight:320 900;font-style:oblique}@font-face{font-family:f12;src:url(fonts/Ahem.ttf);font-weight:340 900;font-style:oblique}@font-face{font-family:f13;src:url(fonts/Ahem.ttf);font-weight:360 900;font-style:oblique}@font-face{font-family:f14;src:url(fonts/Ahem.ttf);font-weight:380 900;font-style:oblique}@font-face{font-family:f15;src:url(fonts/Ahem.ttf);font-weight:400 900;font-style:oblique}@font-face{font-family:f16;src:url(fonts/Ahem.ttf);font-weight:420 900;font-style:oblique}@font-face{font-family:f17;src:url(fonts/Ahem.ttf);font-weight:440 900;font-style:oblique}@font-face{font-family:f18;src:url(fonts/Ahem.ttf);font-weight:460 900;font-style:oblique}@font-face{font-family:f19;src:url(fonts/Ahem.ttf);font-weight:480 900;font-style:oblique}@font-face{font-family:f20;src:url(fonts/Ahem.ttf);font-weight:500 900;font-style:oblique}@font-face{font-family:f21;src:url(fonts/Ahem.ttf);font-weight:520 900;font-style:oblique}@font-face{font-family:f22;src:url(fonts/Ahem.ttf);font-weight:540 900;font-style:oblique}@font-face{font-family:f23;src:url(fonts/Ahem.ttf);font-weight:560 900;font-style:oblique}@font-face{font-family:f24;src:url(fonts/Ahem.ttf);font-weight:580 900;font-style:oblique}@font-face{font-family:f25;src:url(fonts/Ahem.ttf);font-weight:600 900;font-style:oblique}@font-face{font-family:f26;src:url(fonts/Ahem.ttf);font-weight:620 900;font-style:oblique}@font-face{font-family:f27;src:url(fonts/Ahem.ttf);font-weight:640 900;font-style:oblique}@font-face{font-family:f28;src:url(fonts/Ahem.ttf);font-weight:660 900;font-style:oblique}@font-face{font-family:f29;src:url(fonts/Ahem.ttf);font-weight:680 900;font-style:oblique}@font-face{font-family:f30;src:url(fonts/Ahem.ttf);font-weight:700 900;font-style:oblique}@font-face{font-family:f31;src:url(fonts/Ahem.ttf);font-weight:720 900;font-style:oblique}@font-face{font-family:f32;src:url(fonts/Ahem.ttf);font-weight:740 900;font-style:oblique}@font-face{font-family:f33;src:url(fonts/Ahem.ttf);font-weight:760 900;font-style:oblique}@font-face{font-family:f34;src:url(fonts/Ahem.ttf);font-weight:780 900;font-style:oblique}@font-face{font-family:f35;src:url(fonts/Ahem.ttf);font-weight:800 900;font-style:oblique}@font-face{font-family:f36;src:url(fonts/Ahem.ttf);font-weight:820 900;font-style:oblique}@font-face{font-family:f37;src:url(fonts/Ahem.ttf);font-weight:840 900;font-style:oblique}@font-face{font-family:f38;src:url(fonts/Ahem.ttf);font-weight:860 900;font-style:oblique}@font-face{font-family:f39;src:url(fonts/Ahem.ttf);font-weight:880 900;font-style:oblique}@font-face{font-family:j;src:url(img/photo.jpg),url()format(x),local(a)}@media all{@font-face{font-family:"f 2";src:url(fonts/Ahem.ttf)}}*{font-family:f39,j,"f 2",f0;font-size:1e9ex;width:1e30ch}</style><b>x<i>y</i></b>`), uint16(500))
	res := goldenResources("../testdata/render")
	f.Fuzz(func(t *testing.T, src []byte, width uint16) {
		hang := time.AfterFunc(10*time.Second, func() { panic("render took over 10s") })
		defer hang.Stop()
		p, err := Load(src, Options{Width: 1 + int(width%2000), MaxHeight: 4096, MaxMemory: 64 << 20, Resources: res})
		if err != nil {
			if !errors.Is(err, pagemem.ErrOutOfMemory) && !strings.Contains(err.Error(), "canvas exceeds") {
				t.Fatal(err)
			}
			return
		}
		p.Close()
	})
}

// TestLoweredLayerOutsideClip checks that a page renders when a transformed
// box drawn onto the canvas holds a translucent layer its transform puts
// wholly outside the clip around it, inside another transformed box that
// draws into a layer of its own: ordering empties that layer, which must
// lose its clip too, since the outer box then moves its layers' clips into
// its own space and the clip is still the stream's, not the list's.
func TestLoweredLayerOutsideClip(t *testing.T) {
	var src strings.Builder
	src.WriteString(`<!doctype html><body style=margin:0>`)
	for range 60 {
		// Enough commands before the clip that its index in the stream is
		// past the clips the list holds.
		src.WriteString(`<div style="height:1px;background:#eee"></div>`)
	}
	src.WriteString(`<div style="transform:rotate(10deg);filter:blur(1px);background:#ccc">` +
		`<div style="overflow:hidden;width:100px;height:100px">` +
		`<div style="transform:rotate(5deg);margin-left:200px">` +
		`<div style="opacity:.5;width:50px;height:50px;background:red"></div></div></div></div>`)
	p, err := Load([]byte(src.String()), Options{Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
}

// TestFixedText checks that the text of a box fixed in the viewport is LCD
// antialiased only where an opaque fill covers all the box draws, as Chrome
// draws it, compositing each such box in a layer of its own: a rounded
// background covers, opacity over the box does not matter, and a shadow,
// text past the box or a translucent background leave it grayscale.
func TestFixedText(t *testing.T) {
	const src = `<!doctype html><style>
body { margin: 0; font: 16px sans-serif; background: #fff }
.f { position: fixed; left: 10px; width: 260px; height: 36px; line-height: 36px; padding-left: 8px; background: #fff; color: #000 }
</style>
<div class=f style="top:0">plain</div>
<div class=f style="top:50px;border-radius:8px">rounded</div>
<div class=f style="top:100px;opacity:.9">faded</div>
<div class=f style="top:150px;border:4px solid rgba(0,0,0,.3)">bordered</div>
<div class=f style="top:200px;box-shadow:0 2px 6px rgba(0,0,0,.4)">shadowed</div>
<div class=f style="top:250px;width:30px;white-space:nowrap">overflowing its box</div>
<div class=f style="top:300px;background:rgba(255,255,255,.8)">translucent</div>
<div class=f style="top:350px;border-radius:18px;padding-left:5px">pill</div>
<div class=f style="top:400px;border-radius:18px;padding-left:6px">pill</div>
<div style="height:2000px"></div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 460})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	// Text in a pill is on what Blink knows to be opaque in it only as far
	// in from its side as its corners curve in at 45°.
	want := []bool{true, true, true, true, false, false, false, false, true}
	for k, lcd := range want {
		y0 := int32(50 * k)
		lcds, grays := 0, 0
		for _, r := range p.list.Order.Slice() {
			for i := r.Lo; i < r.Hi; i++ {
				c := p.list.Cmds.At(int(i))
				if c.Y < y0 || c.Y >= y0+44 {
					continue
				}
				switch c.Kind {
				case layout.CmdGlyphLCD, layout.CmdGlyphLCDMask:
					lcds++
				case layout.CmdGlyphGray, layout.CmdGlyphGrayMask:
					grays++
				}
			}
		}
		if lcds+grays == 0 || lcd && grays > 0 || !lcd && lcds > 0 {
			t.Errorf("box %d at y %d: %d LCD and %d grayscale glyphs, want LCD %t", k, y0, lcds, grays, lcd)
		}
	}
}

// TestGradientCorners checks the pixels Chrome draws at the rounded
// corner of a gradient over a tinted page: Skia scales the gradient's
// colors, in floats, by the corner's coverage before drawing them over
// the page, and rounds once.
func TestGradientCorners(t *testing.T) {
	const src = `<!doctype html><style>body{margin:0;background:#eef}
#g{position:absolute;left:20px;top:20px;width:180px;height:40px;border-radius:12px;background:linear-gradient(90deg,#fda,#adf)}</style><div id=g></div>`
	p, err := Load([]byte(src), Options{Width: 640, Height: 400})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	img := p.Image()
	for _, c := range []struct {
		x, y    int
		r, g, b uint8
	}{{188, 20, 178, 221, 249}, {189, 20, 185, 224, 251}, {191, 20, 215, 232, 254}, {192, 21, 176, 222, 252}} {
		if got := img.RGBAAt(c.x, c.y); got.R != c.r || got.G != c.g || got.B != c.b {
			t.Errorf("pixel (%d, %d) is %d,%d,%d, want %d,%d,%d", c.x, c.y, got.R, got.G, got.B, c.r, c.g, c.b)
		}
	}
}
