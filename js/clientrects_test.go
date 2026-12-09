package js

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/page"
)

// TestClientRects checks getClientRects, a range's rects and
// elementFromPoint against Chrome: a text node has a rect on each line
// around its characters' content area, the font's ascent and descent
// about the baseline, as wide as its words and spaces in 64ths of a
// pixel rounded up; an inline box one on each line around its content
// area, padding and border, hidden or not; one with nothing to paint the
// rects of what is in it; a range the rects of the elements in it and of
// the text in them, but none for collapsed white space; and a point hits
// the box whose rect it is in, not the line's whole height.
func TestClientRects(t *testing.T) {
	ttf, err := os.ReadFile("../font/testdata/vary/robotovf.ttf")
	if err != nil {
		t.Fatal(err)
	}
	l := &logger{t: t}
	r, err := Open([]byte(`<!doctype html><meta charset=utf-8><style>
body{margin:0;font:16px/40px R1;background:#fff}
@font-face{font-family:R1;src:url(robotovf.ttf)}
p{margin:0;width:200px}
</style>
<p id=a>ab <span id=s style="padding:2px;border:1px solid">cd</span> <span id=t style="font-size:24px;line-height:10px">ef</span> gh ij kl mn op qr st uv wx yz</p>
<p id=b style="line-height:normal">ab <b>cd</b> <span id=e style="padding:0 5px"></span> <span id=h style="visibility:hidden;padding:3px">hid</span></p>
<p id=c>Hamburgefonstiv <span id=m style="border:2px solid;padding:0 4px">0123 fi AVTo Hamburgefonstiv</span> end</p>
<p id=d>xy <span id=k style="color:#c00">Hamburgefonstiv <b id=kb>fi AVTo</b> Hamburgefonstiv 0123</span> end</p>
<script>
document.fonts.ready.then(() => {
const o = [];
const f = r => [r.left, r.top, r.width, r.height].map(v => Math.round(v * 100) / 100).join(',');
const rs = n => [...n.getClientRects()].map(f).join(';');
const a = document.getElementById('a');
let rg = document.createRange();
rg.selectNodeContents(a.firstChild);
o.push('t1 ' + f(rg.getBoundingClientRect()));
for (const id of ['s', 't', 'e', 'h', 'm', 'k', 'kb']) o.push(id + ' ' + rs(document.getElementById(id)));
rg = document.createRange();
rg.selectNodeContents(a);
o.push('pr ' + [...rg.getClientRects()].map(f).join(';'));
rg = document.createRange();
rg.selectNodeContents(document.getElementById('b'));
o.push('b ' + [...rg.getClientRects()].map(f).join(';'));
o.push('m.bcr ' + f(document.getElementById('m').getBoundingClientRect()));
o.push('hit ' + [[30, 5], [30, 8], [5, 5], [5, 12], [50, 2], [50, 4], [130, 95], [130, 85], [10, 135]].map(([x, y]) => { const e = document.elementFromPoint(x, y); return e.id || e.localName; }).join(','));
console.log(o.join(' '));
});
</script>`), page.Options{Width: 300, Height: 240, Resources: func(string, page.Kind) ([]byte, error) { return ttf, nil }}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// The document's fonts are ready from a task after it is laid out.
	for range 5 {
		r.Advance(2 * time.Millisecond)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	const chrome = "log: t1 0,10,22,19 s 22,7,21.11,25 t 47.11,3,21,28 e 42,80,10,19 h 52,77,26,25 m 127,107,55,23;0,147,170,23 k 20,189,127,19;147,189,52,19;0,229,163,19 kb 147,189,52,19 " +
		"pr 0,10,22,19;22,7,21.11,25;25,10,15.11,19;43.11,10,4,19;47.11,3,21,28;47.11,3,21,28;68.11,10,131.89,19;0,50,59.66,19 " +
		"b 0,80,22,19;22,80,16,19;22,80,16,19;38,80,4,19;42,80,10,19;52,77,26,25;55,80,20,19 m.bcr 0,107,182,63 hit a,s,a,a,a,t,b,b,c"
	if got := strings.Join(l.out, "\n"); got != chrome {
		t.Errorf("got\n%s\nChrome\n%s", got, chrome)
	}
}
