// What SVG elements measure: getBBox, getCTM and getScreenCTM,
// isPointInFill and isPointInStroke, and the character queries of text.
const NS = 'http://www.w3.org/2000/svg';
const out = [];
const f = v => typeof v === 'number' ? String(Math.round(v * 1000) / 1000) : String(v);
const R = r => `R(${[r.x, r.y, r.width, r.height].map(f).join(' ')})`;
const M = m => m === null ? 'null' : `M(${[m.a, m.b, m.c, m.d, m.e, m.f].map(f).join(' ')})`;
const P = p => `P(${f(p.x)} ${f(p.y)})`;
const t = (name, fn) => {
	let v;
	try {
		v = fn();
	} catch (e) {
		v = '! ' + e.name + ': ' + e.message;
	}
	out.push(name + ' = ' + v);
};
document.body.style.margin = '0';
document.body.innerHTML = `<div style="height:7px"></div><svg id="root" width="300" height="150" style="margin-left:11px;border:2px solid;padding:3px" viewBox="0 0 600 300">
<g id="g1" transform="translate(10 20) scale(2)">
	<rect id="r1" x="5" y="6" width="30" height="40"/>
	<rect id="r0" x="100" y="100" width="0" height="10"/>
	<circle id="c1" cx="50" cy="50" r="10" stroke="black" stroke-width="4"/>
	<path id="p1" d="M0 0 C 0 100 100 100 100 0" fill="none" stroke="red"/>
	<path id="p2" d="M10 10 Q 20 -30 30 10 A 10 5 30 0 1 60 20 Z"/>
	<line id="l1" x1="1" y1="2" x2="40" y2="2" stroke="blue" stroke-width="6" stroke-linecap="square"/>
	<polygon id="pg" points="0,0 20,0 20,20 0,20" fill-rule="evenodd"/>
	<ellipse id="e1" cx="5" cy="5" rx="3" ry="8" style="display:none"/>
</g>
<g id="empty"></g>
<g id="g2" transform="rotate(30)"><rect id="r2" width="10" height="20"/><g id="g3" transform="skewX(10)"><rect id="r3" x="-5" width="5" height="5"/></g></g>
<defs><rect id="d1" width="7" height="9"/></defs>
<use id="u1" href="#d1" x="100" y="50" transform="translate(1 2)"/>
<svg id="inner" x="200" y="10" width="100" height="50" viewBox="0 0 10 5" preserveAspectRatio="xMinYMax slice"><rect id="r4" x="1" y="1" width="2" height="2"/></svg>
<image id="im" x="3" y="4" width="50" height="60"/>
<foreignObject id="fo" x="1" y="2" width="30" height="40"><div>x</div></foreignObject>
</svg><svg id="flat" width="300" height="120">
<text id="tx" x="10" y="30" font-family="sans-serif" font-size="20">Hi <tspan id="ts" dx="5" font-size="30">there</tspan> AV!</text>
<text id="ta" x="100" y="80" text-anchor="middle" font-family="sans-serif" font-size="16">mid</text>
<text id="te" x="0" y="0"></text>
</svg><svg width="300" height="100">
<text id="tr" x="200" y="80" rotate="0 45 90" font-family="sans-serif" font-size="16">abc<tspan rotate="10">de</tspan>f</text>
</svg>`;
const $ = id => document.getElementById(id);
for (const id of ['root', 'g1', 'r1', 'r0', 'c1', 'p1', 'p2', 'l1', 'pg', 'e1', 'empty', 'g2', 'r2', 'g3', 'r3', 'd1', 'u1', 'inner', 'r4', 'im', 'fo', 'flat', 'tx', 'ts', 'ta', 'te']) {
	const el = $(id);
	t(id + ' bbox', () => R(el.getBBox()));
	t(id + ' ctm', () => M(el.getCTM()));
	t(id + ' screen', () => M(el.getScreenCTM()));
}
t('bbox identity', () => $('r1').getBBox() === $('r1').getBBox());
t('bbox writable', () => { const b = $('r1').getBBox(); b.x = 99; return R(b) + ' ' + R($('r1').getBBox()); });
t('detached bbox', () => R(document.createElementNS(NS, 'rect').getBBox()));
t('detached ctm', () => M(document.createElementNS(NS, 'rect').getCTM()));
t('ctm live', () => { const m = $('r1').getCTM(); m.a = 9; return M($('r1').getCTM()); });
for (const [id, pts] of [['c1', [[50, 50], [60, 50], [61, 50], [62, 50], [63, 50]]], ['pg', [[10, 10], [25, 10]]], ['p1', [[50, 50], [50, 74], [0, 0], [50, 75]]], ['l1', [[0, 2], [-2, 2], [-3, 2], [20, 5], [20, 6]]], ['r0', [[100, 105]]]]) {
	for (const [x, y] of pts) {
		t(`${id} fill ${x},${y}`, () => $(id).isPointInFill(new DOMPoint(x, y)));
		t(`${id} stroke ${x},${y}`, () => $(id).isPointInStroke({ x, y }));
	}
}
t('fill no arg', () => $('pg').isPointInFill());
t('fill bad', () => $('pg').isPointInFill(5));
for (const id of ['tx', 'ts', 'ta', 'tr', 'te']) {
	const el = $(id);
	t(id + ' chars', () => el.getNumberOfChars());
	t(id + ' length', () => f(el.getComputedTextLength()));
	const n = el.getNumberOfChars();
	const all = [];
	for (let i = 0; i < n; i++)
		all.push([P(el.getStartPositionOfChar(i)), P(el.getEndPositionOfChar(i)), R(el.getExtentOfChar(i)), f(el.getRotationOfChar(i))].join(' '));
	out.push(id + ' each = ' + all.join(' | '));
	t(id + ' substring', () => f(el.getSubStringLength(1, 2)));
	t(id + ' substring long', () => f(el.getSubStringLength(1, 99)));
	t(id + ' substring out', () => el.getSubStringLength(n, 1));
	t(id + ' start out', () => el.getStartPositionOfChar(n + 3));
	t(id + ' extent out', () => el.getExtentOfChar(-1));
	t(id + ' select out', () => el.selectSubString(n, 1));
}
t('charnum', () => [[12, 25], [40, 25], [62, 20], [0, 0], [NaN, 1]].map(([x, y]) => $('tx').getCharNumAtPosition(new DOMPoint(x, y))).join());
t('charnum rotated', () => [[205, 75], [218, 82]].map(([x, y]) => $('tr').getCharNumAtPosition({ x, y })).join());
t('charnum none', () => $('tx').getCharNumAtPosition());
t('start none', () => $('tx').getStartPositionOfChar());
console.log(out.join('\n'));
