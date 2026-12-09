package js

import (
	"strings"
	"testing"
)

// TestOffsetParent checks offsetParent, offsetLeft, offsetTop, offsetWidth
// and offsetHeight: the nearest positioned, transformed or filtered
// ancestor, the body, or for a box not positioned a table or cell, from
// its padding edge, rounded, unscrolled and untransformed, as Chrome
// gives them, and the box and baseline of a hidden button.
func TestOffsetParent(t *testing.T) {
	_, l := open(t, `<!DOCTYPE html><style>body{margin:8px;border:3px solid;padding:5px;width:600px} div{height:20px} .b{border:4px solid;padding:6px}</style>
<div id=a style="height:auto"><div id=a1 style="width:50px"></div></div>
<div id=r class=b style="position:relative;height:auto;margin-left:10px"><div id=r1 style="margin-left:7px"></div><div id=r2 style="position:relative;left:3px;top:2px"></div><input id=r3 type=submit value=x style="visibility:hidden;width:40px;height:20px;padding:0;border:0"></div>
<div id=t class=b style="transform:translateX(5px);height:auto"><div id=t1></div></div>
<div id=f style="position:fixed;left:30px;top:40px;width:10px"></div>
<div id=n style="display:none"><div id=n1></div></div>
<table id=tb style="border-spacing:2px"><tr><td id=td style="padding:3px"><div id=c style="width:30px"></div><div id=c2 style="position:absolute;width:30px"></div></td></tr></table>
<div id=s class=b style="overflow:auto;scrollbar-width:none;height:50px"><div style="height:30px"></div><div id=s1></div><div style="height:200px"></div></div>
<div id=sp class=b style="position:relative;overflow:auto;scrollbar-width:none;height:50px"><div style="height:30px"></div><div id=sp1></div><div style="height:200px"></div></div>
<div id=ff class=b style="filter:blur(0);height:auto"><div id=ff1></div><div id=ff2 style="position:fixed;left:3px;top:4px;width:5px"></div></div>
<div id=fr style="margin-left:0.6px;width:50.5px;height:10.3px"></div><div id=fr2 style="margin-left:0.4px;width:50.5px;height:10.5px"></div>
<script>
document.getElementById('s').scrollTop = 25;
document.getElementById('sp').scrollTop = 25;
const ids = ['a','a1','r','r1','r2','r3','t','t1','f','n','n1','td','c','c2','s1','sp1','ff1','ff2','tb','fr','fr2'];
const out = [];
const k = v => Math.round(v * 10) / 10;
for (const id of ids) { const e = document.getElementById(id); const p = e.offsetParent; const b = e.getBoundingClientRect(); out.push(id + ':' + (p ? p.id || p.tagName : 'null') + ',' + [e.offsetLeft, e.offsetTop, e.offsetWidth, e.offsetHeight, k(b.x), k(b.y), k(b.width)].join(',')); }
out.push('body:' + document.body.offsetParent + ',' + [document.body.offsetLeft, document.body.offsetTop].join(',') + ' html:' + document.documentElement.offsetParent + ',' + document.documentElement.offsetTop);
console.log(out.join('\n'));
</script>`)
	want := "log: " + `a:BODY,16,16,600,20,16,16,600
a1:BODY,16,16,50,20,16,16,50
r:BODY,26,36,590,80,26,36,590
r1:r,13,6,563,20,43,46,563
r2:r,9,28,570,20,39,68,570
r3:r,6,46,40,20,36,86,40
t:BODY,16,116,600,40,21,116,600
t1:t,6,6,580,20,31,126,580
f:null,30,40,10,20,30,40,10
n:null,0,0,0,0,0,0,0
n1:null,0,0,0,0,0,0,0
td:tb,2,2,36,26,18,158,36
c:td,3,3,30,20,21,161,30
c2:BODY,21,181,30,20,21,181,30
s1:BODY,26,226,580,20,26,201,580
sp1:sp,6,36,580,20,26,271,580
ff1:ff,6,6,580,20,26,336,580
ff2:ff,3,4,5,20,23,334,5
tb:BODY,16,156,40,30,16,156,40
fr:BODY,17,366,51,10,16.6,366,50.5
fr2:BODY,16,376,51,11,16.4,376.3,50.5
body:null,0,0 html:null,0`
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// TestClientSize checks clientWidth and clientHeight, the padding box,
// and the border box sizing of buttons, as
// Chrome gives them.
func TestClientSize(t *testing.T) {
	_, l := open(t, `<!DOCTYPE html><style>.x{height:36px;border:1px solid red;padding:0 16px;margin:0}</style>
<input id=i class=x type=submit value=a><input id=ib class=x type=button value=a><button id=b class=x>a</button><input id=t class=x type=text><div id=d class=x style="width:50px;border-width:3px 4px"></div><select id=s class=x><option>a</select><input id=r type=reset class=x><input id=f type=file class=x><img id=im style="width:20px;height:10px;border:2px solid">
<script>
console.log(['i','ib','b','t','d','s','r','f','im'].map(id => { const e = document.getElementById(id); const s = getComputedStyle(e); return id + ':' + [s.boxSizing, s.height, e.offsetHeight, e.clientHeight, e.clientWidth, e.offsetWidth].join(','); }).join('\n'));
</script>`)
	want := "log: " + `i:border-box,36px,36,34,39,41
ib:border-box,36px,36,34,39,41
b:border-box,36px,36,34,39,41
t:content-box,36px,38,36,209,211
d:content-box,36px,42,36,82,90
s:border-box,36px,36,34,60,62
r:border-box,36px,36,34,67,69
f:content-box,36px,38,36,285,287
im:content-box,10px,14,10,20,24`
	if got := strings.Join(l.out, "\n"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// TestDefinedRestyle checks that an element a definition upgrades after a
// layout is styled as :defined, as are its descendants' selectors that read
// it, and that an element given attributes while detached is styled by
// them once inserted.
func TestDefinedRestyle(t *testing.T) {
	_, l := open(t, `<!DOCTYPE html><style>x-a{display:block;height:10px} x-a:not(:defined){height:5px} .q{height:12px} .p :defined x-c{display:block;height:30px}</style>
<div class=p><x-a id=a></x-a><x-b id=b><x-c id=c></x-c></x-b></div>
<script>
const h = id => document.getElementById(id).getBoundingClientRect().height;
const out = [h('a'), h('c')];
const e = document.createElement('x-a');
e.id = 'e';
e.className = 'q';
customElements.define('x-a', class extends HTMLElement {});
out.push(h('a'));
document.querySelector('.p').append(e);
out.push(h('e'));
customElements.define('x-b', class extends HTMLElement {});
out.push(h('c'));
console.log(out.join(','));
</script>`)
	if got, want := strings.Join(l.out, "\n"), "log: 5,0,10,12,30"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
