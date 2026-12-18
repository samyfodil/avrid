// How each typed attribute of each SVG element reads back, for values of
// its kind.
const NS = 'http://www.w3.org/2000/svg';
const root = document.createElementNS(NS, 'svg');
root.setAttribute('width', '200');
root.setAttribute('height', '100');
document.body.append(root);
const f = v => Object.is(v, -0) ? '-0' : String(Math.round(v * 1e4) / 1e4);
const len = l => { let v; try { v = f(l.value); } catch (e) { v = '!' + e.name; } return `L(${l.unitType} ${f(l.valueInSpecifiedUnits)} "${l.valueAsString}" ${v})`; };
const ang = a => `A(${a.unitType} ${f(a.valueInSpecifiedUnits)} "${a.valueAsString}" ${f(a.value)})`;
const mat = m => [m.a, m.b, m.c, m.d, m.e, m.f].map(f).join(',');
const desc = v => {
	if (v === null || typeof v !== 'object') return typeof v === 'number' ? f(v) : JSON.stringify(v);
	switch (v.constructor.name) {
	case 'SVGLength': return len(v);
	case 'SVGAngle': return ang(v);
	case 'SVGNumber': return f(v.value);
	case 'SVGPoint': return `(${f(v.x)},${f(v.y)})`;
	case 'SVGRect': return `R(${[v.x, v.y, v.width, v.height].map(f).join(',')})`;
	case 'SVGPreserveAspectRatio': return `P(${v.align},${v.meetOrSlice})`;
	case 'SVGTransform': return `T(${v.type} [${mat(v.matrix)}] ${f(v.angle)})`;
	case 'SVGLengthList': case 'SVGNumberList': case 'SVGPointList': case 'SVGStringList': case 'SVGTransformList': {
		const items = [];
		for (let i = 0; i < v.numberOfItems; i++) items.push(desc(v.getItem(i)));
		return `${v.constructor.name.slice(3)}[${items.join(' ')}]`;
	}
	}
	return v.constructor.name;
};
const attrOf = { className: 'class', in1: 'in', stdDeviationX: 'stdDeviation', stdDeviationY: 'stdDeviation', baseFrequencyX: 'baseFrequency',
	baseFrequencyY: 'baseFrequency', kernelUnitLengthX: 'kernelUnitLength', kernelUnitLengthY: 'kernelUnitLength', radiusX: 'radius', radiusY: 'radius',
	orderX: 'order', orderY: 'order', orientType: 'orient', orientAngle: 'orient', animatedPoints: 'points' };
const keywords = ['objectBoundingBox', 'userSpaceOnUse', 'pad', 'reflect', 'repeat', 'normal', 'multiply', 'screen', 'darken', 'lighten', 'overlay',
	'color-dodge', 'color-burn', 'hard-light', 'soft-light', 'difference', 'exclusion', 'hue', 'saturation', 'color', 'luminosity', 'matrix', 'saturate',
	'hueRotate', 'luminanceToAlpha', 'over', 'in', 'out', 'atop', 'xor', 'arithmetic', 'lighter', 'duplicate', 'wrap', 'none', 'R', 'G', 'B', 'A', 'erode',
	'dilate', 'fractalNoise', 'turbulence', 'stitch', 'noStitch', 'strokeWidth', 'auto', 'auto-start-reverse', 'align', 'stretch', 'exact', 'spacing',
	'spacingAndGlyphs', 'identity', 'table', 'discrete', 'linear', 'gamma', 'bogus', 'OBJECTBOUNDINGBOX', ' pad'];
const samples = {
	SVGAnimatedLength: [null, '10', '10px', '5%', '2em', '3ex', '1in', '-3.5e1mm', '2cm', '12pt', '1pc', ' 7 ', '10 px', '10PX', 'bogus', '1rem', '', '.5', '+4'],
	SVGAnimatedNumber: [null, '1.5', '-2', '1e3', '50%', ' 3 ', '2 3', '2,3', 'bogus', '', '.5e1', 'Infinity'],
	SVGAnimatedInteger: [null, '3', '3 4', '3,4', '-1', '2.5', 'bogus', '0'],
	SVGAnimatedBoolean: [null, 'true', 'false', 'TRUE', 'bogus'],
	SVGAnimatedAngle: [null, 'auto', '30', '30deg', '1rad', '10grad', '0.5turn', '-45', 'bogus', 'auto-start-reverse'],
	SVGAnimatedRect: [null, '0 0 100 50', '0,0,100,50', '1 2 -3 4', '1 2 3', 'bogus', ' 1  2,3 ,4 ', '1 2 3 4 5'],
	SVGAnimatedPreserveAspectRatio: [null, 'none', 'xMinYMax slice', 'defer xMidYMid', 'xMaxYMax  meet', 'bogus', 'xmidymid', 'none slice', 'xMinYMin bogus'],
	SVGAnimatedTransformList: [null, 'translate(10)', 'translate(10 20) rotate(45 5 5) scale(2) skewX(10) skewY(20) matrix(1 2 3 4 5 6)', 'rotate(30)', 'scale(2,3)',
		'translate(1,2)scale(3)', 'bogus', 'translate(1) bogus', ' translate( 1 , 2 ) ', 'rotate(10 1)', ''],
	SVGAnimatedLengthList: [null, '1 2 3', '1px, 2%, 3em', '1 bogus', '', ' 4 '],
	SVGAnimatedNumberList: [null, '1 2 3', '1,2,3', '1 bogus', '', '1, ,2'],
	SVGPointList: [null, '1,2 3,4', '1 2 3', '1 2 3 4 bogus', '', '1e1,2e1'],
	SVGStringList: [null, 'a b  c', 'a,b', '', ' x '],
	SVGAnimatedString: [null, 'x', ' y '],
};
const out = [];
const seen = new Set();
for (const tag of ['svg', 'rect', 'circle', 'ellipse', 'line', 'polyline', 'polygon', 'path', 'g', 'use', 'image', 'text', 'tspan', 'textPath',
	'linearGradient', 'radialGradient', 'stop', 'pattern', 'marker', 'mask', 'clipPath', 'symbol', 'view', 'foreignObject', 'a', 'filter', 'feBlend',
	'feColorMatrix', 'feComposite', 'feConvolveMatrix', 'feDiffuseLighting', 'feDisplacementMap', 'feDistantLight', 'feDropShadow', 'feFlood', 'feFuncA',
	'feGaussianBlur', 'feImage', 'feMergeNode', 'feMorphology', 'feOffset', 'fePointLight', 'feSpecularLighting', 'feSpotLight', 'feTile', 'feTurbulence',
	'animate', 'mpath', 'script']) {
	for (let p = Object.getPrototypeOf(document.createElementNS(NS, tag)); p !== Element.prototype; p = Object.getPrototypeOf(p)) {
		const iface = p.constructor.name;
		if (seen.has(iface)) continue;
		seen.add(iface);
		for (const k of Object.getOwnPropertyNames(p)) {
			const d = Object.getOwnPropertyDescriptor(p, k);
			if (!d.get || k.startsWith('on')) continue;
			const probe = document.createElementNS(NS, tag);
			const first = probe[k];
			const kind = first && typeof first === 'object' ? first.constructor.name : null;
			if (!samples[kind]) continue;
			const attr = attrOf[k] ?? k;
			const vals = [];
			for (const s of samples[kind]) {
				const el = document.createElementNS(NS, tag);
				root.append(el);
				if (s !== null) el.setAttribute(attr, s);
				const a = el[k];
				let r;
				if (kind === 'SVGPointList' || kind === 'SVGStringList') r = desc(a);
				else if (kind === 'SVGAnimatedEnumeration') r = desc(a.baseVal);
				else r = desc(a.baseVal) + (desc(a.animVal) === desc(a.baseVal) ? '' : ' anim=' + desc(a.animVal));
				vals.push((s === null ? '-' : JSON.stringify(s)) + '=' + r);
				el.remove();
			}
			out.push(`${iface}.${k} ${kind}: ${vals.join(' ')}`);
		}
		for (const k of Object.getOwnPropertyNames(p)) {
			const d = Object.getOwnPropertyDescriptor(p, k);
			if (!d.get || k.startsWith('on')) continue;
			const first = document.createElementNS(NS, tag)[k];
			if (first?.constructor?.name !== 'SVGAnimatedEnumeration') continue;
			const attr = attrOf[k] ?? k;
			const m = [];
			for (const s of [null, ...keywords]) {
				const el = document.createElementNS(NS, tag);
				if (s !== null) el.setAttribute(attr, s);
				const v = el[k].baseVal;
				if (s === null || v !== 0) m.push((s ?? '-') + '=' + v);
			}
			out.push(`${iface}.${k} enum: ${m.join(' ')}`);
		}
	}
}
console.log(out.join('\n'));
