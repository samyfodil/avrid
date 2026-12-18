// The SVG DOM's typed values as scripts use them: identity, changes and the
// attributes they write, errors, lists, transforms and matrices.
const NS = 'http://www.w3.org/2000/svg';
const root = document.createElementNS(NS, 'svg');
root.setAttribute('width', '200');
root.setAttribute('height', '100');
root.style.fontSize = '10px';
document.body.append(root);
const mk = (tag, attrs = {}) => {
	const el = document.createElementNS(NS, tag);
	for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
	root.append(el);
	return el;
};
const f = v => Object.is(v, -0) ? '-0' : String(Math.round(v * 1e4) / 1e4);
const mat = m => `[${[m.a, m.b, m.c, m.d, m.e, m.f].map(f).join(',')}]`;
const desc = v => {
	if (v === null || typeof v !== 'object') return typeof v === 'number' ? f(v) : JSON.stringify(v);
	switch (v.constructor.name) {
	case 'SVGLength': return `L(${v.unitType} ${f(v.valueInSpecifiedUnits)} "${v.valueAsString}")`;
	case 'SVGAngle': return `A(${v.unitType} ${f(v.valueInSpecifiedUnits)} "${v.valueAsString}" ${f(v.value)})`;
	case 'SVGNumber': return `N(${f(v.value)})`;
	case 'SVGPoint': return `(${f(v.x)},${f(v.y)})`;
	case 'SVGRect': return `R(${[v.x, v.y, v.width, v.height].map(f).join(',')})`;
	case 'SVGMatrix': return 'M' + mat(v);
	case 'DOMMatrix': return 'DM' + mat(v);
	case 'SVGPreserveAspectRatio': return `P(${v.align},${v.meetOrSlice})`;
	case 'SVGTransform': return `T(${v.type} ${mat(v.matrix)} ${f(v.angle)})`;
	case 'SVGLengthList': case 'SVGNumberList': case 'SVGPointList': case 'SVGStringList': case 'SVGTransformList': {
		const items = [];
		for (let i = 0; i < v.numberOfItems; i++) items.push(desc(v.getItem(i)));
		return `${v.constructor.name.slice(3)}[${items.join(' ')}]`;
	}
	}
	return v.constructor.name;
};
const out = [];
const t = (name, fn) => {
	let r;
	try {
		r = desc(fn());
	} catch (e) {
		r = '! ' + e.name + ': ' + e.message;
	}
	out.push(name + ' = ' + r);
};

// Interfaces.
for (const n of ['SVGLength', 'SVGAngle', 'SVGNumber', 'SVGRect', 'SVGPoint', 'SVGMatrix', 'SVGTransform', 'SVGPreserveAspectRatio', 'SVGLengthList',
	'SVGNumberList', 'SVGPointList', 'SVGStringList', 'SVGTransformList', 'SVGUnitTypes', 'SVGAnimatedLength', 'SVGAnimatedRect', 'SVGAnimatedEnumeration']) {
	const C = window[n];
	t(n + ' new', () => new C());
	t(n + ' proto', () => Object.getOwnPropertyNames(C.prototype).join(' '));
	t(n + ' tag', () => Object.prototype.toString.call(C.prototype));
	t(n + ' iter', () => typeof C.prototype[Symbol.iterator]);
}

// Identity.
const r = mk('rect', { x: '5', width: '10%' });
t('same animated', () => r.x === r.x);
t('same baseVal', () => r.x.baseVal === r.x.baseVal);
t('baseVal vs animVal', () => r.x.baseVal === r.x.animVal);
t('same animVal', () => r.x.animVal === r.x.animVal);
const p = mk('polygon', { points: '1,2 3,4' });
t('points same', () => p.points === p.points);
t('points vs animated', () => p.points === p.animatedPoints);
t('points item same', () => p.points.getItem(0) === p.points.getItem(0));
const tx = mk('text', { x: '1 2' });
t('lengthlist item same', () => tx.x.baseVal.getItem(0) === tx.x.baseVal.getItem(0));
const g = mk('g', { transform: 'translate(1 2) rotate(3)' });
t('transform item same', () => g.transform.baseVal.getItem(0) === g.transform.baseVal.getItem(0));
t('transform matrix same', () => g.transform.baseVal.getItem(0).matrix === g.transform.baseVal.getItem(0).matrix);
t('viewBox same', () => root.viewBox.baseVal === root.viewBox.baseVal);
t('length list index', () => tx.x.baseVal[0] === tx.x.baseVal.getItem(0));
t('length list length', () => tx.x.baseVal.length);
t('point list index', () => desc(p.points[1]));
t('index out', () => p.points[5]);
t('keys', () => Object.keys(p.points).join());

// Changing lengths.
const r2 = mk('rect', { x: '5' });
const lx = r2.x.baseVal;
t('set value', () => { lx.value = 7; return [desc(lx), r2.getAttribute('x')].join(' '); });
t('set vISU', () => { lx.newValueSpecifiedUnits(SVGLength.SVG_LENGTHTYPE_CM, 2); lx.valueInSpecifiedUnits = 3; return [desc(lx), r2.getAttribute('x')].join(' '); });
t('set value cm', () => { lx.value = 96; return [desc(lx), r2.getAttribute('x')].join(' '); });
t('valueAsString', () => { lx.valueAsString = '2.5em'; return [desc(lx), f(lx.value), r2.getAttribute('x')].join(' '); });
t('valueAsString bad', () => { lx.valueAsString = 'bogus'; });
t('after bad', () => [desc(lx), r2.getAttribute('x')].join(' '));
t('valueAsString rem', () => { lx.valueAsString = '2rem'; return [desc(lx), r2.getAttribute('x')].join(' '); });
t('valueAsString calc', () => { lx.valueAsString = 'calc(1px + 2px)'; return [desc(lx), f(lx.value), r2.getAttribute('x')].join(' '); });
t('convert to px', () => { lx.valueAsString = '1in'; lx.convertToSpecifiedUnits(5); return [desc(lx), r2.getAttribute('x')].join(' '); });
t('convert to %', () => { lx.convertToSpecifiedUnits(2); return [desc(lx), r2.getAttribute('x')].join(' '); });
t('convert to em', () => { lx.convertToSpecifiedUnits(3); return [desc(lx), r2.getAttribute('x')].join(' '); });
t('convert to ex', () => { lx.convertToSpecifiedUnits(4); return desc(lx); });
t('convert to 0', () => { lx.convertToSpecifiedUnits(0); });
t('convert to 11', () => { lx.convertToSpecifiedUnits(11); });
t('convert no args', () => { lx.convertToSpecifiedUnits(); });
t('newValue 0', () => { lx.newValueSpecifiedUnits(0, 3); });
t('newValue 12', () => { lx.newValueSpecifiedUnits(12, 3); });
t('newValue NaN', () => { lx.newValueSpecifiedUnits(1, NaN); });
t('set value NaN', () => { lx.value = NaN; });
t('set value Infinity', () => { lx.value = Infinity; });
t('set vISU NaN', () => { lx.valueInSpecifiedUnits = NaN; });
t('setAttribute updates', () => { r2.setAttribute('x', '9mm'); return desc(lx); });
t('removeAttribute', () => { r2.removeAttribute('x'); return desc(lx) + ' ' + r2.getAttribute('x'); });
t('animVal set', () => { r2.x.animVal.value = 3; });
t('animVal newValue', () => { r2.x.animVal.newValueSpecifiedUnits(1, 3); });
t('animVal convert', () => { r2.x.animVal.convertToSpecifiedUnits(1); });
t('animVal vas', () => { r2.x.animVal.valueAsString = '1'; });
t('animVal follows', () => { r2.setAttribute('x', '4'); return desc(r2.x.animVal); });
t('baseVal readonly', () => { 'use strict'; r2.x.baseVal = 5; });
const det = document.createElementNS(NS, 'rect');
det.setAttribute('width', '50%');
t('detached %', () => det.width.baseVal.value);
det.setAttribute('width', '2em');
t('detached em', () => det.width.baseVal.value);
det.setAttribute('width', '3');
t('detached num', () => det.width.baseVal.value);
t('detached set % value', () => { det.setAttribute('width', '10%'); det.width.baseVal.value = 5; });
t('detached convert', () => { det.setAttribute('width', '10'); det.width.baseVal.convertToSpecifiedUnits(2); });
const inG = mk('g');
const deep = document.createElementNS(NS, 'rect');
inG.append(deep);
deep.setAttribute('height', '10%');
t('nested %', () => deep.height.baseVal.value);
const vb = mk('svg', { width: '50', height: '40', viewBox: '0 0 500 400' });
const inVb = document.createElementNS(NS, 'rect');
vb.append(inVb);
inVb.setAttribute('width', '10%');
t('viewBox %', () => inVb.width.baseVal.value);
inVb.setAttribute('width', '2em');
t('em', () => inVb.width.baseVal.value);
inVb.style.fontSize = '20px';
t('em own font', () => inVb.width.baseVal.value);

// Created values.
const L = root.createSVGLength();
t('createSVGLength', () => L);
t('created set', () => { L.valueAsString = '5%'; return [desc(L), f(L.value)].join(' '); });
t('created %', () => { L.convertToSpecifiedUnits(5); return desc(L); });
t('created em', () => { L.valueAsString = '2em'; return L.value; });
t('created in', () => { L.valueAsString = '1in'; L.convertToSpecifiedUnits(9); return desc(L); });
const A = root.createSVGAngle();
t('createSVGAngle', () => A);
t('angle rad', () => { A.valueAsString = '1rad'; return A; });
t('angle convert grad', () => { A.convertToSpecifiedUnits(4); return A; });
t('angle value', () => { A.value = 90; return A; });
t('angle turn', () => { A.valueAsString = '0.5turn'; });
t('angle after turn', () => A);
t('angle bad', () => { A.valueAsString = 'x'; });
t('angle new 0', () => { A.newValueSpecifiedUnits(0, 1); });
t('angle new 5', () => { A.newValueSpecifiedUnits(5, 1); });
t('angle new deg', () => { A.newValueSpecifiedUnits(2, 45); return A; });
const N = root.createSVGNumber();
t('createSVGNumber', () => { N.value = 3; return N; });
t('createSVGNumber NaN', () => { N.value = NaN; });
const M = root.createSVGMatrix();
t('createSVGMatrix', () => M);
t('matrix set', () => { M.a = 2; M.e = 5; return M; });
t('matrix translate', () => M.translate(1, 2));
t('matrix scale', () => M.scale(3));
t('matrix scaleNU', () => M.scaleNonUniform(2, 3));
t('matrix rotate', () => M.rotate(90));
t('matrix rotateFV', () => M.rotateFromVector(1, 1));
t('matrix rotateFV 0', () => M.rotateFromVector(0, 1));
t('matrix rotateFV 00', () => M.rotateFromVector(0, 0));
t('matrix flipX', () => M.flipX());
t('matrix flipY', () => M.flipY());
t('matrix skewX', () => M.skewX(45));
t('matrix skewY', () => M.skewY(45));
t('matrix multiply', () => M.multiply(root.createSVGMatrix().translate(10, 0)));
t('matrix multiply DOMMatrix', () => M.multiply(new DOMMatrix([1, 0, 0, 1, 3, 4])));
t('matrix multiply bad', () => M.multiply({}));
t('matrix inverse', () => M.inverse());
t('matrix inverse singular', () => { const s = root.createSVGMatrix(); s.a = 0; s.d = 0; return s.inverse(); });
t('matrix unchanged', () => M);
t('matrix NaN', () => { M.a = NaN; });
const P = root.createSVGPoint();
t('createSVGPoint', () => P);
t('point transform', () => { P.x = 1; P.y = 2; return P.matrixTransform(M); });
t('point transform DOMMatrix', () => P.matrixTransform(new DOMMatrix([1, 0, 0, 1, 3, 4])));
const R = root.createSVGRect();
t('createSVGRect', () => R);
t('rect set', () => { R.width = -5; return R; });
t('rect NaN', () => { R.x = NaN; });
const T = root.createSVGTransform();
t('createSVGTransform', () => T);
t('setTranslate', () => { T.setTranslate(1, 2); return T; });
t('setScale', () => { T.setScale(2, 3); return T; });
t('setRotate', () => { T.setRotate(90, 1, 1); return T; });
t('setSkewX', () => { T.setSkewX(30); return T; });
t('setSkewY', () => { T.setSkewY(30); return T; });
t('setMatrix', () => { T.setMatrix(M); return T; });
t('setMatrix DOMMatrix', () => { T.setMatrix(new DOMMatrix([1, 2, 3, 4, 5, 6])); return T; });
t('setMatrix dict', () => { T.setMatrix({ a: 2, d: 2 }); return T; });
t('setMatrix bad', () => { T.setMatrix(null); });
t('transform matrix live', () => { const m = T.matrix; m.e = 7; return T; });
t('transform matrix live type', () => { T.setRotate(30, 0, 0); T.matrix.a = 1; return T; });
t('fromMatrix', () => root.createSVGTransformFromMatrix(M));
t('fromMatrix copy', () => { const t2 = root.createSVGTransformFromMatrix(M); M.a = 9; return t2; });

// Transform lists.
const g2 = mk('g', { transform: 'translate(1 2) scale(2)' });
const tl = g2.transform.baseVal;
t('tl', () => tl);
t('tl consolidate', () => { const c = tl.consolidate(); return desc(c) + ' ' + desc(tl) + ' ' + g2.getAttribute('transform'); });
t('tl consolidate empty', () => g2.transform.baseVal.clear() ?? tl.consolidate());
t('tl after clear attr', () => g2.getAttribute('transform'));
t('tl append', () => { const x = root.createSVGTransform(); x.setRotate(45, 0, 0); tl.appendItem(x); return desc(tl) + ' ' + g2.getAttribute('transform'); });
t('tl append again', () => { const x = tl.getItem(0); const y = tl.appendItem(x); return [y === x, desc(tl), g2.getAttribute('transform')].join(' '); });
t('tl insert', () => { const x = root.createSVGTransform(); x.setTranslate(5, 6); tl.insertItemBefore(x, 0); return g2.getAttribute('transform'); });
t('tl insert big', () => { const x = root.createSVGTransform(); x.setScale(2, 2); tl.insertItemBefore(x, 99); return g2.getAttribute('transform'); });
t('tl replace', () => { const x = root.createSVGTransform(); x.setSkewX(10); tl.replaceItem(x, 1); return g2.getAttribute('transform'); });
t('tl replace out', () => tl.replaceItem(root.createSVGTransform(), 99));
t('tl remove', () => { const x = tl.removeItem(0); return desc(x) + ' ' + g2.getAttribute('transform'); });
t('tl remove out', () => tl.removeItem(99));
t('tl getItem out', () => tl.getItem(99));
t('tl initialize', () => { const x = root.createSVGTransform(); x.setTranslate(3, 3); tl.initialize(x); return g2.getAttribute('transform'); });
t('tl item mutate', () => { tl.getItem(0).setScale(4, 5); return g2.getAttribute('transform'); });
t('tl item matrix mutate', () => { tl.getItem(0).matrix.f = 9; return g2.getAttribute('transform'); });
t('tl createFromMatrix', () => tl.createSVGTransformFromMatrix(M));
t('tl append bad', () => tl.appendItem({}));
t('tl after setAttribute', () => { const item = tl.getItem(0); g2.setAttribute('transform', 'rotate(10)'); return desc(item) + ' ' + desc(tl); });
t('tl serialize', () => { g2.setAttribute('transform', 'translate(1.5, -2e1) rotate( 10 , 1 2 ) skewY(1)'); tl.getItem(0).setTranslate(1.5, -20); return g2.getAttribute('transform'); });
t('tl serialize rotate', () => { const x = root.createSVGTransform(); x.setRotate(10, 1, 2); tl.initialize(x); return g2.getAttribute('transform'); });
t('tl serialize matrix', () => { const x = root.createSVGTransform(); x.setMatrix(new DOMMatrix([1, 2, 3, 4, 5, 6])); tl.initialize(x); return g2.getAttribute('transform'); });
t('tl serialize scale', () => { const x = root.createSVGTransform(); x.setScale(2, 2); tl.initialize(x); return g2.getAttribute('transform'); });
t('tl serialize translate0', () => { const x = root.createSVGTransform(); x.setTranslate(2, 0); tl.initialize(x); return g2.getAttribute('transform'); });
t('tl animVal', () => g2.transform.animVal.clear());
t('tl move between', () => { const a = mk('g', { transform: 'scale(3)' }); const it = a.transform.baseVal.getItem(0); tl.appendItem(it); return [a.getAttribute('transform'), g2.getAttribute('transform'), desc(a.transform.baseVal)].join(' | '); });

// Other lists.
const tx2 = mk('text', { x: '1 2 3', rotate: '10 20' });
const ll = tx2.x.baseVal;
t('ll append', () => { const l = root.createSVGLength(); l.valueAsString = '5%'; ll.appendItem(l); return tx2.getAttribute('x'); });
t('ll item set', () => { ll.getItem(0).value = 9; return tx2.getAttribute('x'); });
t('ll clear', () => { ll.clear(); return JSON.stringify(tx2.getAttribute('x')); });
t('ll append unknown', () => { const l = root.createSVGLength(); l.valueAsString = '1rem'; ll.appendItem(l); return tx2.getAttribute('x'); });
const nl = tx2.rotate.baseVal;
t('nl append', () => { const n = root.createSVGNumber(); n.value = 1.5; nl.appendItem(n); return tx2.getAttribute('rotate'); });
t('nl item set', () => { nl.getItem(0).value = -1; return tx2.getAttribute('rotate'); });
t('nl remove', () => { nl.removeItem(0); return tx2.getAttribute('rotate'); });
const pl = mk('polyline', { points: '1,2 3,4' }).points;
t('pl append', () => { const q = root.createSVGPoint(); q.x = 5; q.y = 6.5; pl.appendItem(q); return pl.getItem(2).x + ' ' + document.querySelector('polyline').getAttribute('points'); });
t('pl item set', () => { pl.getItem(0).x = 7; return document.querySelector('polyline').getAttribute('points'); });
t('pl append DOMPoint', () => pl.appendItem(new DOMPoint(1, 1)));
t('pl initialize', () => { pl.initialize(root.createSVGPoint()); return document.querySelector('polyline').getAttribute('points'); });
const sl = mk('g', { systemLanguage: 'en fr' }).systemLanguage;
t('sl', () => sl);
t('sl append', () => { sl.appendItem('de'); return document.querySelector('g[systemLanguage]').getAttribute('systemLanguage'); });
t('sl append space', () => { sl.appendItem('a b'); return [desc(sl), document.querySelector('g[systemLanguage]').getAttribute('systemLanguage')].join(' '); });
t('sl insert', () => sl.insertItemBefore('x', 1));
t('sl replace', () => sl.replaceItem('y', 0));
t('sl remove', () => sl.removeItem(0));
t('sl index set', () => { sl[0] = 'z'; return desc(sl); });
t('sl index set out', () => { sl[50] = 'z'; return desc(sl); });
t('sl getItem out', () => sl.getItem(50));

// Animated values of other kinds.
const fe = mk('feConvolveMatrix', { order: '3 4' });
t('integer set', () => { fe.orderX.baseVal = 5; return fe.getAttribute('order'); });
t('integer set Y', () => { fe.orderY.baseVal = 6; return fe.getAttribute('order'); });
t('integer set NaN', () => { fe.targetX.baseVal = NaN; return fe.getAttribute('targetX'); });
t('integer set big', () => { fe.targetX.baseVal = 2 ** 40; return fe.getAttribute('targetX'); });
t('boolean set', () => { fe.preserveAlpha.baseVal = 1; return fe.getAttribute('preserveAlpha'); });
t('boolean unset', () => { fe.preserveAlpha.baseVal = false; return fe.getAttribute('preserveAlpha'); });
t('enum set', () => { fe.edgeMode.baseVal = 3; return fe.getAttribute('edgeMode'); });
t('enum set 0', () => { fe.edgeMode.baseVal = 0; });
t('enum set 9', () => { fe.edgeMode.baseVal = 9; });
t('enum set -1', () => { fe.edgeMode.baseVal = -1; });
t('enum animVal', () => fe.edgeMode.animVal);
t('number pair set', () => { const b = mk('feGaussianBlur', { stdDeviation: '1 2' }); b.stdDeviationX.baseVal = 5; return b.getAttribute('stdDeviation'); });
t('setStdDeviation', () => { const b = mk('feGaussianBlur'); b.setStdDeviation(3, 4); return b.getAttribute('stdDeviation') + ' ' + b.stdDeviationY.baseVal; });
t('number set', () => { const s = mk('stop'); s.offset.baseVal = 0.25; return s.getAttribute('offset'); });
t('number set NaN', () => { const s = mk('stop'); s.offset.baseVal = NaN; });
t('string set', () => { const u = mk('use'); u.href.baseVal = '#a'; return u.getAttribute('href') + ' ' + u.getAttributeNS('http://www.w3.org/1999/xlink', 'href'); });
t('xlink href', () => { const u = mk('use'); u.setAttributeNS('http://www.w3.org/1999/xlink', 'xlink:href', '#b'); return u.href.baseVal; });
t('both href', () => { const u = mk('use', { href: '#c' }); u.setAttributeNS('http://www.w3.org/1999/xlink', 'xlink:href', '#b'); return u.href.baseVal; });
t('in1', () => { const o = mk('feOffset', { in: 'SourceAlpha' }); o.in1.baseVal = 'x'; return o.getAttribute('in'); });
const mk2 = mk('marker', { orient: '45deg' });
t('orient', () => [mk2.orientType.baseVal, desc(mk2.orientAngle.baseVal)].join(' '));
t('orient setAuto', () => { mk2.setOrientToAuto(); return [mk2.orientType.baseVal, desc(mk2.orientAngle.baseVal), mk2.getAttribute('orient')].join(' '); });
t('orient setAngle', () => { const a = root.createSVGAngle(); a.valueAsString = '1rad'; mk2.setOrientToAngle(a); return [mk2.orientType.baseVal, desc(mk2.orientAngle.baseVal), mk2.getAttribute('orient')].join(' '); });
t('orientType set', () => { mk2.orientType.baseVal = 1; return mk2.getAttribute('orient'); });
t('orientType set 2', () => { mk2.orientType.baseVal = 2; return mk2.getAttribute('orient'); });
t('orientAngle set', () => { mk2.orientAngle.baseVal.value = 30; return [mk2.orientType.baseVal, mk2.getAttribute('orient')].join(' '); });
t('marker proto', () => ['setOrientToAuto', 'setOrientToAngle'].map(k => typeof SVGMarkerElement.prototype[k]).join());
t('viewBox set', () => { const s = mk('svg', { viewBox: '1 2 3 4' }); s.viewBox.baseVal.width = 30; return s.getAttribute('viewBox'); });
t('viewBox absent set', () => { const s = mk('svg'); s.viewBox.baseVal.x = 1; return s.getAttribute('viewBox'); });
t('viewBox animVal', () => { const s = mk('svg', { viewBox: '1 2 3 4' }); s.viewBox.animVal.x = 1; });
t('par set', () => { const s = mk('svg'); s.preserveAspectRatio.baseVal.align = 2; return s.getAttribute('preserveAspectRatio'); });
t('par set meet', () => { const s = mk('svg', { preserveAspectRatio: 'xMaxYMax slice' }); s.preserveAspectRatio.baseVal.meetOrSlice = 1; return s.getAttribute('preserveAspectRatio'); });
t('par set 0', () => { const s = mk('svg'); s.preserveAspectRatio.baseVal.align = 0; });
t('par set 11', () => { const s = mk('svg'); s.preserveAspectRatio.baseVal.align = 11; });
t('par set none', () => { const s = mk('svg'); s.preserveAspectRatio.baseVal.align = 1; return s.getAttribute('preserveAspectRatio'); });
t('className set', () => { const c = mk('g'); c.className.baseVal = 'a b'; return c.getAttribute('class') + ' ' + c.classList.length; });

// The root svg's members.
t('currentScale', () => root.currentScale);
t('currentScale set', () => { root.currentScale = 2; return root.currentScale; });
t('currentScale NaN', () => { root.currentScale = NaN; });
t('currentTranslate', () => root.currentTranslate);
t('currentTranslate same', () => root.currentTranslate === root.currentTranslate);
t('currentTranslate set', () => { root.currentTranslate.x = 5; return root.currentTranslate; });
t('nested currentScale', () => { const s = mk('svg'); s.currentScale = 3; return s.currentScale; });
t('zoomAndPan', () => root.zoomAndPan);
t('zoomAndPan set', () => { root.zoomAndPan = 1; return root.zoomAndPan + ' ' + root.getAttribute('zoomAndPan'); });
t('zoomAndPan set 5', () => { root.zoomAndPan = 5; return root.zoomAndPan; });
t('getElementById', () => { mk('rect', { id: 'zz' }); return root.getElementById('zz')?.tagName; });
t('getElementById none', () => root.getElementById('nope'));
t('suspendRedraw', () => root.suspendRedraw(5));
t('forceRedraw', () => root.forceRedraw());
t('animationsPaused', () => root.animationsPaused());
t('getCurrentTime', () => root.getCurrentTime());
t('SVGUnitTypes', () => [SVGUnitTypes.SVG_UNIT_TYPE_USERSPACEONUSE, SVGUnitTypes.prototype.SVG_UNIT_TYPE_OBJECTBOUNDINGBOX].join());
console.log(out.join('\n'));
