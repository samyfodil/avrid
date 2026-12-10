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

// TestEmptyInlineRects checks the rects of inline boxes with nothing in
// them against Chrome's: on a line with something else, one as wide as
// nothing and as tall as its content area where it stands; on a line with
// nothing else, one with no size at the line's start, after the indent
// and as the line aligns, as Blink gives an empty inline box a fragment.
func TestEmptyInlineRects(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<!doctype html><body style="margin:8px">
<div id=d1 style="padding:10px;border:3px solid;margin:5px"><span id=a></span></div>
<p id=p1 style="padding:7px">abc<span id=b></span>def</p>
<div style="padding:4px">xx<br><span id=c></span>yy</div>
<div style="padding:4px"><b>q<span id=d></span></b></div>
<div style="position:relative;left:20px;top:6px;padding:2px"><span id=e><span id=f></span></span></div>
<a id=g></a>
<div style="height:30px"></div><span id=h style="position:relative;top:5px"></span>
<span id=i style="padding:2px"></span>
<div id=d2 style="padding:10px;border:3px solid;margin:5px"><span id=j style="background:red"></span></div>
<p style="padding:7px">abc<span id=k style="background:red"></span>def</p>
<div style="padding:4px"><b>q<span id=l style="background:red"></span></b></div>
<div style="position:relative;left:20px;top:6px;padding:2px"><span id=m style="background:red"><span id=n></span></span></div>
<div style="padding:4px;text-indent:9px"><span id=o></span></div>
<div style="padding:4px;text-align:center;width:100px"><span id=q></span></div>
<div style="padding:4px;font-size:30px;line-height:50px">x<span id=r></span></div>
<div style="padding:4px;"><span id=s></span> <span id=t></span></div>
<div style="padding:4px;white-space:pre"><span id=u></span>  </div>
<div style="padding:4px;width:30px">aaaa aaaa<span id=v></span> bbb</div>
<script>
console.log([...'abcdefghijklmnoqrstuv'].map(id => {
	const el = document.getElementById(id), r = el.getBoundingClientRect();
	return id + ' ' + [r.x, r.y, r.width, r.height].join(',') + ' ' + el.getClientRects().length + ' ' + el.offsetLeft + ',' + el.offsetTop + ' ' + el.offsetWidth + 'x' + el.offsetHeight;
}).join('\n'));
</script>`), page.Options{Width: 800, Height: 600}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	chrome := `log: a 26,21,0,0 1 26,21 0x0
b 37.203125,57,0,17 1 37,57 0x17
c 12,120,0,17 1 12,120 0x17
d 20.90625,146,0,17 1 21,146 0x17
e 30,176,0,0 1 2,2 0x0
f 30,176,0,0 1 2,2 0x0
g 8,172,0,0 1 8,172 0x0
h 8,207,0,17 1 8,207 0x17
i 8,200,4,21 1 8,200 4x21
j 26,238,0,0 1 26,238 0x0
k 37.203125,274,0,17 1 37,274 0x17
l 20.90625,319,0,17 1 21,319 0x17
m 30,349,0,0 1 2,2 0x0
n 30,349,0,0 1 2,2 0x0
o 21,349,0,0 1 21,349 0x0
q 62,357,0,0 1 62,357 0x0
r 27,373,0,33 1 27,373 0x33
s 12,423,0,0 1 12,423 0x0
t 12,423,0,0 1 12,423 0x0
u 12,431,0,17 1 12,431 0x17
v 40.40625,475,0,17 1 40,475 0x17`
	if got := strings.Join(l.out, "\n"); got != chrome {
		t.Errorf("got\n%s\nChrome\n%s", got, chrome)
	}
}
