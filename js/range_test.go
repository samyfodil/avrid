package js

import (
	"strings"
	"testing"
)

// TestRange checks ranges and the selection against what Chrome gives:
// boundary points compared, text and nodes cloned, taken out and put in,
// live ranges moved as the tree and its text change, and fragments parsed
// in a range's context, whose scripts run as they are put in the document
// as those innerHTML makes never do.
func TestRange(t *testing.T) {
	r, _ := open(t, `<body><div id=t></div><script></script></body>`)
	v, err := r.Run("range", rangeCase)
	if err != nil {
		t.Fatal(err)
	}
	got, want := strings.Split(v.String(), "\n"), strings.Split(rangeWant, "\n")
	for i := range max(len(got), len(want)) {
		var g, w string
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Errorf("line %d: got %q, Chrome gives %q", i+1, g, w)
		}
	}
}

const rangeCase = `(() => {
const out = [];
const p = s => out.push(String(s));
const box = document.getElementById('t');
box.innerHTML = '<p id=a>Hello <b>bold</b> world</p><p id=c>second para</p>';
const a = document.getElementById('a'), c = document.getElementById('c');
const hello = a.firstChild, b = a.childNodes[1], world = a.lastChild;
const r = document.createRange();
p([r.startContainer === document, r.collapsed, r.commonAncestorContainer === document]);
r.setStart(hello, 2);
r.setEnd(c.firstChild, 3);
p(r.toString());
p([r.commonAncestorContainer === box, r.collapsed]);
p([r.comparePoint(b, 0), r.comparePoint(hello, 1), r.comparePoint(c.firstChild, 5)]);
p([r.isPointInRange(world, 2), r.isPointInRange(c, 1), r.intersectsNode(b), r.intersectsNode(document.body)]);
const r2 = r.cloneRange();
r2.collapse(true);
p([r2.startOffset, r2.endContainer === hello, r.compareBoundaryPoints(Range.START_TO_END, r2), r.compareBoundaryPoints(Range.END_TO_START, r2)]);
const frag = r.cloneContents();
p([frag.childNodes.length, frag.firstChild.outerHTML, frag.lastChild.outerHTML]);
const live = document.createRange();
live.setStart(world, 3);
live.setEnd(c.firstChild, 2);
const ex = r.extractContents();
p([ex.childNodes.length, box.innerHTML]);
p([r.collapsed, r.startContainer === box, r.startOffset]);
p([live.startContainer.nodeName, live.startOffset, live.endContainer.nodeName, live.endOffset]);
box.innerHTML = '<div id=d>abcdef</div>';
const d = document.getElementById('d');
const t = d.firstChild;
const s = document.createRange();
s.setStart(t, 2);
s.setEnd(t, 4);
p(s.toString());
t.insertData(1, 'XY');
p([s.startOffset, s.endOffset, s.toString()]);
t.deleteData(0, 3);
p([s.startOffset, s.endOffset, s.toString()]);
const tail = t.splitText(2);
p([s.startContainer === t, s.startOffset, s.endContainer === tail, s.endOffset, d.childNodes.length]);
const em = document.createElement('em');
s.surroundContents(em);
p([d.innerHTML, s.startContainer === d, s.startOffset, s.endOffset]);
const ins = document.createRange();
ins.setStart(d.firstChild, 1);
ins.insertNode(document.createElement('i'));
p([d.innerHTML, ins.startContainer === d.firstChild, ins.endContainer === d, ins.endOffset]);
s.selectNodeContents(d);
s.deleteContents();
p([d.innerHTML, s.collapsed, s.startContainer === d]);
const ctx = document.createRange();
ctx.selectNodeContents(box);
const f2 = ctx.createContextualFragment('<span>x</span><script>window.ranCtx = (window.ranCtx || 0) + 1<\/script>');
p([f2.childNodes.length, f2.firstChild.nodeName, typeof window.ranCtx]);
box.appendChild(f2);
p(window.ranCtx);
box.innerHTML = '<script>window.ranInner = 1<\/script>';
p(typeof window.ranInner);
document.body.appendChild(box.firstChild);
p(typeof window.ranInner);
box.insertAdjacentHTML('beforeend', '<script>window.ranAdj = 1<\/script>');
p(typeof window.ranAdj);
const tr = document.createRange();
const tbl = document.createElement('table');
box.appendChild(tbl);
tr.selectNodeContents(tbl);
p(tr.createContextualFragment('<tr><td>1</td></tr>').firstChild.nodeName);
const sel = window.getSelection();
p([sel.rangeCount, sel.type, sel.isCollapsed, document.getSelection() === sel]);
box.innerHTML = '<p>one two</p>';
sel.selectAllChildren(box.firstChild);
p([sel.rangeCount, sel.type, sel.toString(), sel.anchorNode === box.firstChild, sel.focusOffset]);
sel.collapse(box.firstChild.firstChild, 3);
p([sel.type, sel.anchorOffset, sel.isCollapsed]);
sel.extend(box.firstChild.firstChild, 1);
p([sel.toString(), sel.anchorOffset, sel.focusOffset, sel.direction, sel.getRangeAt(0).startOffset]);
sel.removeAllRanges();
p([sel.rangeCount, sel.anchorNode]);
let err = '';
try { r.setStart(hello, 99); } catch (e) { err = e.name; }
p(err);
try { sel.getRangeAt(0); } catch (e) { err = e.name; }
p(err);
const st = new StaticRange({ startContainer: hello, startOffset: 1, endContainer: hello, endOffset: 0 });
p([st.startOffset, st.endOffset, st.collapsed, st instanceof AbstractRange, typeof st.setStart]);
p(Object.prototype.toString.call(new Range()) + ' ' + Range.END_TO_START + ' ' + r.END_TO_END);
box.innerHTML = '<i>one</i>two';
const gone = document.createRange();
gone.setStart(box.firstChild.firstChild, 2);
gone.setEnd(box.lastChild, 1);
box.innerHTML = '<b>new</b>';
p([gone.startContainer === box, gone.startOffset, gone.endContainer === box, gone.endOffset]);
gone.setStart(box.firstChild.firstChild, 1);
box.textContent = 'plain';
p([gone.startContainer === box, gone.startOffset, gone.collapsed]);
return out.join('\n');
})()`

const rangeWant = `true,true,true
llo bold worldsec
true,false
0,-1,1
true,false,true,true
2,true,1,0
2,<p id="a">llo <b>bold</b> world</p>,<p id="c">sec</p>
2,<p id="a">He</p><p id="c">ond para</p>
true,true,1
P,1,#text,0
cd
4,6,cd
1,3,cd
true,1,true,1,2
b<em>cd</em>ef,true,1,2
b<i></i><em>cd</em>ef,true,true,2
,true,true
2,SPAN,undefined
1
undefined
undefined
undefined
TBODY
0,None,true,true
1,Range,one two,true,1
Caret,3,true
ne,3,1,backward,1
0,
IndexSizeError
IndexSizeError
1,0,false,true,undefined
[object Range] 3 2
true,0,true,0
true,0,true`
