const r = [];
const show = v => {
	if (v === null || typeof v !== 'object') return typeof v + ' ' + String(v);
	let s = v.constructor.name + ' ' + String(v);
	if (v instanceof CSSUnitValue) s += ` [${v.value} ${v.unit}]`;
	if (v instanceof CSSMathValue) s += ` op=${v.operator}`;
	if (v instanceof CSSKeywordValue) s += ` kw=${v.value}`;
	if (v instanceof CSSUnparsedValue) s += ` [${[...v].map(m => typeof m === 'string' ? JSON.stringify(m) : 'var ' + m.variable + (m.fallback ? ' fb=' + JSON.stringify(String(m.fallback)) : '')).join(', ')}]`;
	if (v instanceof CSSPositionValue) s += ` x=${show(v.x)} y=${show(v.y)}`;
	if (v instanceof CSSTransformValue) s += ` is2D=${v.is2D} [${[...v].map(c => c.constructor.name + ' ' + c + ' ' + c.is2D).join(', ')}]`;
	return s;
};
const tryit = (label, f) => {
	try {
		const v = f();
		r.push(label + ' = ' + (Array.isArray(v) ? v.map(show).join(' | ') : typeof v === 'object' && v !== null && !(v instanceof CSSStyleValue) ? JSON.stringify(v) : show(v)));
	} catch (e) {
		r.push(label + ' ! ' + e.constructor.name + ' ' + e.name + ': ' + e.message);
	}
};
const names = o => Object.getOwnPropertyNames(o).join();
for (const C of ['StylePropertyMapReadOnly', 'StylePropertyMap', 'CSSImageValue', 'CSSPositionValue', 'CSSTransformValue', 'CSSTransformComponent',
	'CSSTranslate', 'CSSRotate', 'CSSScale', 'CSSSkew', 'CSSSkewX', 'CSSSkewY', 'CSSPerspective', 'CSSMatrixComponent']) {
	const c = globalThis[C];
	r.push(c ? `${C} ${c.length} ${Object.getPrototypeOf(c).name} [${names(c)}] [${names(c.prototype)}]` : C + ' missing');
}

const parses = [
	['width', '10px'], ['width', ' 10PX '], ['width', 'auto'], ['width', 'AUTO'], ['width', 'calc(1px + 1em)'], ['width', '50%'], ['width', '0'],
	['width', 'var(--a)'], ['width', 'var(--a, 3px) '], ['width', 'bogus'], ['width', ''], ['bogus', '1px'], ['WIDTH', '1px'],
	['color', 'red'], ['color', 'currentcolor'], ['color', 'currentColor'], ['color', '#fff'], ['caret-color', 'auto'],
	['opacity', '0.5'], ['opacity', '50%'], ['z-index', '3'], ['z-index', 'auto'], ['display', 'flex'], ['display', 'inline flex'],
	['font-weight', 'bold'], ['font-weight', '700'], ['line-height', '1.5'], ['line-height', 'normal'], ['line-height', '20px'],
	['margin', '1px 2px'], ['margin', '1px'], ['margin-top', '-1px'], ['padding-left', 'inherit'], ['width', 'initial'], ['width', 'unset'], ['width', 'revert'],
	['transition-duration', '1s, 2s'], ['transition-duration', '100ms'], ['animation-name', 'a, b'], ['transition-property', 'opacity, width'],
	['transition-timing-function', 'ease'], ['background-image', 'url(a.png)'], ['background-image', 'none'], ['background-image', 'url(a.png), url(b.png)'],
	['background-image', 'linear-gradient(red, blue)'], ['object-position', 'left top'], ['object-position', '10px 20%'], ['object-position', 'center'],
	['transform-origin', 'left'], ['transform-origin', '1px 2px 3px'], ['transform', 'none'], ['transform', 'translate(10px, 20px) rotate(45deg)'],
	['transform', 'translateX(1px)'], ['transform', 'translate3d(1px, 2px, 3px)'], ['transform', 'scale(2)'], ['transform', 'scale3d(1, 2, 3)'],
	['transform', 'skew(10deg)'], ['transform', 'skewX(10deg) skewY(20deg)'], ['transform', 'perspective(100px)'], ['transform', 'perspective(none)'],
	['transform', 'matrix(1, 2, 3, 4, 5, 6)'], ['transform', 'rotate3d(1, 2, 3, 4deg)'], ['transform', 'rotateX(1turn)'], ['transform', 'rotate(calc(1deg + 1rad))'],
	['transform', 'matrix3d(1,0,0,0,0,1,0,0,0,0,1,0,0,0,0,1)'], ['transform', 'translate(var(--x))'],
	['--x', ' foo '], ['--x', 'var(--y) bar'], ['--x', ''], ['--x', '1px'], ['--x', 'var(--a, var(--b, c))'], ['--x', '{a}'],
	['grid-template-columns', '1fr 2fr'], ['flex-grow', '2'], ['flex-basis', 'content'], ['flex', '1'], ['font-size', 'larger'], ['font-size', '2em'],
	['text-decoration-line', 'underline'], ['text-decoration-line', 'underline overline'], ['will-change', 'auto'], ['will-change', 'transform'],
	['contain', 'paint'], ['contain', 'paint layout'], ['border-top-left-radius', '1px'], ['border-top-left-radius', '1px 2px'], ['touch-action', 'none'],
	['text-indent', '1em'], ['align-items', 'center'], ['align-items', 'safe center'], ['clip-path', 'none'], ['offset-rotate', 'auto'],
	['animation-iteration-count', 'infinite'], ['animation-iteration-count', '2'], ['image-rendering', 'pixelated'], ['vertical-align', 'middle'],
	['vertical-align', '10%'], ['rotate', '45deg'], ['scale', '2'], ['translate', '1px'], ['aspect-ratio', '16 / 9'], ['font-family', 'serif'],
	['box-shadow', 'none'], ['filter', 'blur(1px)'], ['content', '"x"'], ['order', '-1'], ['tab-size', '4'],
];
for (const [p, v] of parses) {
	tryit(`parse ${p} ${JSON.stringify(v)}`, () => CSSStyleValue.parse(p, v));
	tryit(`parseAll ${p} ${JSON.stringify(v)}`, () => CSSStyleValue.parseAll(p, v));
}
tryit('parse args', () => CSSStyleValue.parse('width'));

const el = document.createElement('div');
document.body.append(el);
const m = el.attributeStyleMap;
tryit('map type', () => [m.constructor.name, m === el.attributeStyleMap, m.size, Object.getPrototypeOf(m) === StylePropertyMap.prototype].join());
const sets = [
	['width', CSS.px(10)], ['width', '20px'], ['width', CSS.percent(5)], ['width', CSS.deg(1)], ['width', CSS.number(0)], ['width', CSS.number(3)],
	['width', new CSSKeywordValue('auto')], ['width', new CSSKeywordValue('flex')], ['width', new CSSKeywordValue('inherit')],
	['width', CSS.px(1).add(CSS.em(2))], ['width', CSS.px(1).mul(CSS.px(2))], ['width', 'bogus'], ['width', 5], ['width', CSS.px(1), CSS.px(2)],
	['opacity', CSS.number(0.5)], ['opacity', CSS.percent(50)], ['opacity', CSS.px(1)], ['z-index', CSS.number(2.5)], ['z-index', CSS.number(2)],
	['color', 'blue'], ['color', new CSSKeywordValue('currentcolor')], ['color', new CSSKeywordValue('red')],
	['transition-duration', CSS.s(1), CSS.ms(5)], ['transition-duration', '1s, 2s'], ['transition-duration', '1s', '2s'], ['transition-duration', CSS.px(1)],
	['margin', CSS.px(1)], ['--x', 'foo'], ['--x', CSS.px(1)], ['--x', new CSSUnparsedValue(['a', new CSSVariableReferenceValue('--y')])],
	['bogus', '1px'], ['width', new CSSUnparsedValue(['10px'])], ['width', new CSSUnparsedValue([new CSSVariableReferenceValue('--w')])],
	['transform', new CSSTransformValue([new CSSTranslate(CSS.px(1), CSS.px(2)), new CSSRotate(CSS.deg(3))])], ['transform', 'scale(2)'],
	['background-image', 'url(x.png)'], ['object-position', new CSSPositionValue(CSS.px(1), CSS.percent(2))], ['font-weight', CSS.number(700)],
	['line-height', CSS.number(1.5)], ['line-height', CSS.px(20)], ['flex-grow', CSS.number(-1)], ['width', CSS.px(-1)], ['width', CSS.px(1e21)],
	['width', new CSSMathSum(CSS.px(1))], ['width', new CSSMathMax(CSS.px(1), CSS.percent(2))], ['width', new CSSMathClamp(CSS.px(1), CSS.em(2), CSS.px(3))],
	['width', new CSSMathNegate(CSS.px(1))], ['width', CSS.px(1).div(CSS.number(3))], ['width', CSS.in(1)], ['width', CSS.cm(2.54)],
];
for (const [p, ...vs] of sets) {
	tryit(`set ${p} ${vs.map(v => typeof v === 'string' ? JSON.stringify(v) : v.constructor.name + ' ' + v).join(' ')}`, () => {
		el.removeAttribute('style');
		m.set(p, ...vs);
		return [el.getAttribute('style'), m.size, ...m.getAll(p)];
	});
}
el.setAttribute('style', 'width: 10px; color: red; margin: 1px 2px; --a: b; transition-duration: 1s, 2s; transform: translate(1px, 2px); left: var(--q)');
tryit('size', () => m.size);
tryit('entries', () => [...m].map(([k, v]) => k + '=' + v.map(show).join(' + ')));
tryit('keys', () => [...m.keys()]);
tryit('get width', () => m.get('width'));
tryit('get WIDTH', () => m.get('WIDTH'));
tryit('get color', () => m.get('color'));
tryit('get margin', () => m.get('margin'));
tryit('get margin-top', () => m.get('margin-top'));
tryit('get --a', () => m.get('--a'));
tryit('get --nope', () => m.get('--nope'));
tryit('get height', () => m.get('height'));
tryit('get bogus', () => m.get('bogus'));
tryit('get left', () => m.get('left'));
tryit('get transition-duration', () => m.get('transition-duration'));
tryit('getAll transition-duration', () => m.getAll('transition-duration'));
tryit('getAll width', () => m.getAll('width'));
tryit('get transform', () => m.get('transform'));
tryit('has', () => [m.has('width'), m.has('height'), m.has('margin'), m.has('--a'), m.has('margin-top')].join());
tryit('has bogus', () => m.has('bogus'));
tryit('append duration', () => { m.append('transition-duration', CSS.s(3), '4s, 5s'); return [el.style.transitionDuration, m.getAll('transition-duration').length]; });
tryit('append width', () => m.append('width', CSS.px(1)));
tryit('append bogus', () => m.append('bogus', CSS.px(1)));
tryit('append empty', () => { m.append('transition-duration'); return el.style.transitionDuration; });
tryit('append --a', () => m.append('--a', 'x'));
tryit('delete width', () => { m.delete('width'); return [m.has('width'), m.size]; });
tryit('delete margin', () => { m.delete('margin'); return [el.getAttribute('style'), m.size]; });
tryit('delete bogus', () => m.delete('bogus'));
tryit('delete --a', () => { m.delete('--a'); return m.has('--a'); });
tryit('forEach', () => { const o = []; m.forEach((v, k, mm) => o.push(k + ':' + v.length + ':' + (mm === m))); return o; });
tryit('clear', () => { m.clear(); return [el.getAttribute('style'), m.size]; });
tryit('set no args', () => m.set('width'));
tryit('set no value', () => { m.set('width', CSS.px(1)); m.set('width'); return el.getAttribute('style'); });
tryit('important', () => { el.setAttribute('style', 'width: 1px !important'); return [m.get('width'), m.size]; });
tryit('set over important', () => { m.set('width', CSS.px(2)); return el.getAttribute('style'); });

el.setAttribute('style', 'width: 100px; height: 50px; margin: 1px 2em 3% auto; color: rgb(1, 2, 3); opacity: 0.25; transform: none; ' +
	'line-height: 1.5; font-size: 20px; transition-duration: 1s, 200ms; z-index: 4; position: relative; --c: 3px; left: calc(10px + 5%); background-image: url(z.png)');
const c = el.computedStyleMap();
tryit('computed type', () => [c.constructor.name, c === el.computedStyleMap(), c instanceof StylePropertyMapReadOnly, c instanceof StylePropertyMap].join());
for (const p of ['width', 'height', 'margin-top', 'margin-right', 'margin-bottom', 'margin-left', 'margin', 'color', 'opacity', 'transform', 'line-height',
	'font-size', 'transition-duration', 'z-index', 'position', 'display', '--c', '--nope', 'left', 'top', 'background-image', 'background-color',
	'font-weight', 'font-family', 'visibility', 'transform-origin', 'object-position', 'border-top-width', 'border-top-style', 'padding-top', 'float', 'bogus', 'WIDTH',
	'flex-grow', 'flex-basis', 'min-width', 'max-width', 'vertical-align', 'text-indent', 'caret-color', 'will-change', 'rotate', 'aspect-ratio', 'animation-name'])
	tryit('computed ' + p, () => c.getAll(p));
tryit('computed has', () => [c.has('width'), c.has('--c'), c.has('--nope'), c.has('margin')].join());
tryit('computed size', () => c.size > 300);
tryit('computed keys', () => { const k = [...c.keys()]; return [k.slice(0, 12).join(), k.slice(-4).join(), k.includes('--c'), k.indexOf('width') > k.indexOf('color')].join(' '); });
tryit('computed set', () => c.set);
console.log(r.join('\n'));
