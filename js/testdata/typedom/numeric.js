const r = [];
const show = v => {
	if (v === null || typeof v !== 'object') return typeof v + ' ' + String(v);
	let s = v.constructor.name + ' ' + String(v);
	if (v instanceof CSSUnitValue) s += ` [${v.value} ${v.unit}]`;
	if (v instanceof CSSMathValue) s += ` op=${v.operator}`;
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
for (const C of ['CSSStyleValue', 'CSSNumericValue', 'CSSUnitValue', 'CSSMathValue', 'CSSMathSum', 'CSSMathProduct', 'CSSMathNegate',
	'CSSMathInvert', 'CSSMathMin', 'CSSMathMax', 'CSSMathClamp', 'CSSNumericArray', 'CSSKeywordValue', 'CSSUnparsedValue',
	'CSSVariableReferenceValue']) {
	const c = globalThis[C];
	r.push(`${C} ${c.length} ${Object.getPrototypeOf(c).name} [${names(c)}] [${names(c.prototype)}]`);
}
r.push('CSS ' + ['px', 'number', 'percent', 'em', 'deg', 'fr', 'x', 'dppx', 'Q', 'kHz'].map(k => typeof CSS[k] + CSS[k].length).join());

const units = ['number', 'percent', 'em', 'ex', 'ch', 'ic', 'rem', 'lh', 'rlh', 'vw', 'vh', 'vi', 'vb', 'vmin', 'vmax', 'cqw', 'cm', 'mm', 'Q', 'in', 'pt', 'pc', 'px',
	'deg', 'grad', 'rad', 'turn', 's', 'ms', 'Hz', 'kHz', 'dpi', 'dpcm', 'dppx', 'x', 'fr'];
for (const u of units) tryit('CSS.' + u, () => CSS[u](1.5));
tryit('px str', () => CSS.px('3'));
tryit('px NaN', () => CSS.px(NaN));
tryit('px Inf', () => CSS.px(Infinity));
tryit('px -0', () => CSS.px(-0));
tryit('px big', () => CSS.px(1e21));
tryit('px small', () => CSS.px(1e-7));
tryit('px frac', () => CSS.px(0.1 + 0.2));
tryit('new unit', () => new CSSUnitValue(5, 'PX'));
tryit('new unit pct', () => new CSSUnitValue(5, '%'));
tryit('new unit bad', () => new CSSUnitValue(5, 'foo'));
tryit('new unit NaN', () => new CSSUnitValue(NaN, 'px'));
tryit('set value', () => {
	const v = CSS.px(1);
	v.value = 7;
	return v;
});
tryit('set unit', () => {
	const v = CSS.px(1);
	v.unit = 'em';
	return v;
});
tryit('abstract', () => new CSSNumericValue());
tryit('abstract style', () => new CSSStyleValue());

const a = CSS.px(10), b = CSS.em(2), p = CSS.percent(50), n = CSS.number(3), d = CSS.deg(90);
tryit('add same', () => a.add(CSS.px(5)));
tryit('add mixed', () => a.add(b));
tryit('add three', () => a.add(b, p));
tryit('add num', () => a.add(4));
tryit('add str', () => a.add('4'));
tryit('add bad', () => a.add(d));
tryit('add number px', () => n.add(a));
tryit('sub', () => a.sub(b));
tryit('sub same', () => a.sub(CSS.px(15)));
tryit('mul num', () => a.mul(2));
tryit('mul unit', () => a.mul(b));
tryit('mul n', () => n.mul(n));
tryit('div num', () => a.div(4));
tryit('div zero', () => a.div(0));
tryit('div unit', () => a.div(b));
tryit('div zero unit', () => a.div(CSS.number(0)));
tryit('min', () => CSS.px(1).min(CSS.px(2), CSS.px(-3)));
tryit('min mixed', () => a.min(b));
tryit('max', () => a.max(5, CSS.px(20)));
tryit('max bad', () => a.max(d));
tryit('negate', () => new CSSMathNegate(a));
tryit('invert', () => new CSSMathInvert(a));
tryit('sum', () => new CSSMathSum(a, b, 3));
tryit('sum empty', () => new CSSMathSum());
tryit('sum bad', () => new CSSMathSum(a, d));
tryit('product', () => new CSSMathProduct(a, b, n));
tryit('product empty', () => new CSSMathProduct());
tryit('min new', () => new CSSMathMin(a, b));
tryit('max new', () => new CSSMathMax(a, 3));
tryit('clamp', () => new CSSMathClamp(CSS.px(1), CSS.em(2), CSS.px(3)));
tryit('clamp bad', () => new CSSMathClamp(CSS.px(1), CSS.deg(2), CSS.px(3)));
tryit('values', () => [...new CSSMathSum(a, b).values]);
tryit('values len', () => new CSSMathSum(a, b, p).values.length);
tryit('values idx', () => new CSSMathSum(a, b)[0]);
tryit('values item', () => new CSSMathSum(a, b).values[1]);
tryit('negate value', () => new CSSMathNegate(a).value);
tryit('clamp parts', () => {
	const c = new CSSMathClamp(CSS.px(1), CSS.em(2), CSS.px(3));
	return [c.lower, c.value, c.upper];
});
tryit('nested', () => a.add(b).mul(2).sub(p).div(n));
tryit('neg nested', () => new CSSMathNegate(a.add(b)));
tryit('sum neg', () => new CSSMathSum(a, new CSSMathNegate(b)));
tryit('product inv', () => new CSSMathProduct(a, new CSSMathInvert(b)));
tryit('product inv2', () => new CSSMathProduct(new CSSMathInvert(b), a));
tryit('sum of product', () => new CSSMathSum(new CSSMathProduct(a, 2), b));
tryit('product of sum', () => new CSSMathProduct(new CSSMathSum(a, b), 2));
tryit('invert invert', () => new CSSMathInvert(new CSSMathInvert(a)));
tryit('negate negate', () => new CSSMathNegate(new CSSMathNegate(a)));

for (const [label, v] of [['px', a], ['em', b], ['pct', p], ['num', n], ['deg', d], ['sum', a.add(b)], ['prod', a.mul(b)], ['div', a.div(b)],
	['inv', new CSSMathInvert(a)], ['ms', CSS.ms(5)], ['fr', CSS.fr(1)], ['pct sum', p.add(a)], ['dppx', CSS.dppx(1)], ['hz', CSS.Hz(2)]])
	tryit('type ' + label, () => v.type());

tryit('to px from in', () => CSS.in(1).to('px'));
tryit('to cm from px', () => CSS.px(96).to('cm'));
tryit('to mm', () => CSS.cm(1).to('mm'));
tryit('to Q', () => CSS.mm(1).to('Q'));
tryit('to pt', () => CSS.px(4).to('pt'));
tryit('to pc', () => CSS.pt(12).to('pc'));
tryit('to rad', () => CSS.deg(180).to('rad'));
tryit('to grad', () => CSS.turn(1).to('grad'));
tryit('to s', () => CSS.ms(1500).to('s'));
tryit('to kHz', () => CSS.Hz(2500).to('kHz'));
tryit('to dpi', () => CSS.dppx(2).to('dpi'));
tryit('to x', () => CSS.dppx(2).to('x'));
tryit('to dpcm', () => CSS.dpi(254).to('dpcm'));
tryit('to em', () => CSS.px(1).to('em'));
tryit('to bad', () => CSS.px(1).to('foo'));
tryit('to sum', () => CSS.px(1).add(CSS.in(1)).to('px'));
tryit('to sum bad', () => CSS.px(1).add(CSS.em(1)).to('px'));
tryit('to product', () => CSS.px(2).mul(3).to('px'));
tryit('to min', () => CSS.px(2).min(CSS.in(1)).to('px'));
tryit('to number', () => CSS.number(2).mul(3).to('number'));
tryit('toSum', () => CSS.px(1).add(CSS.em(2), CSS.in(1), CSS.em(1)).toSum('px', 'em'));
tryit('toSum none', () => CSS.px(1).add(CSS.em(2), CSS.in(1)).toSum());
tryit('toSum order', () => CSS.px(1).add(CSS.em(2), CSS.percent(3)).toSum());
tryit('toSum one', () => CSS.px(1).toSum('em'));
tryit('toSum bad', () => CSS.px(1).add(CSS.em(2)).toSum('px'));
tryit('toSum unit bad', () => CSS.px(1).toSum('foo'));
tryit('toSum mul', () => CSS.px(1).mul(CSS.px(2)).toSum());

tryit('equals', () => CSS.px(1).equals(CSS.px(1)));
tryit('equals no', () => CSS.px(1).equals(CSS.px(1), CSS.px(2)));
tryit('equals unit', () => CSS.px(1).equals(CSS.in(1 / 96)));
tryit('equals sum', () => a.add(b).equals(CSS.px(10).add(CSS.em(2))));
tryit('equals sum order', () => a.add(b).equals(b.add(a)));
tryit('equals num', () => CSS.number(5).equals(5));

for (const s of ['10px', '  10px  ', '10', '50%', '1e3px', '+.5em', '-0px', 'calc(1px + 2em)', 'calc(1px + 2px)', 'calc(1px * 2)', 'calc(2 * 1px)',
	'calc(1px - 2em)', 'calc(1px / 2)', 'calc((1px + 2em) * 3)', 'min(1px, 2em)', 'max(1px, 2em, 3%)', 'clamp(1px, 2em, 3px)', 'calc(-1 * 2px)',
	'calc(1px + -2px)', 'calc(1px - -2em)', 'calc(1/2)', 'calc(min(1px, 2px) + 1em)', 'calc(e)', 'calc(pi * 1px)', 'sin(1deg)',
	'calc(infinity * 1px)', 'calc(NaN * 1px)', 'abc', '10px 20px', '', 'calc(1px + 1deg)', '1PX', '10Px', '0.000001px', '1e-7px', '123456789px',
	'1.23456789px', 'calc(10px * 3 / 2)', 'calc(1px + 2px + 3em)', 'calc(1em + 2px)', 'var(--x)', 'calc(var(--x) + 1px)', '#fff', 'auto', '1fr', '1x']) {
	tryit('parse ' + JSON.stringify(s), () => CSSNumericValue.parse(s));
}
for (const s of ['calc(1in)', 'calc(1ms)', 'calc(1khz)', 'calc(2x)', 'calc(1turn)', 'calc(1px - (2em + 3px))', 'calc(2 * (1px + 2em))',
	'calc(1px + 50%)', 'calc(1em * 2 + 3em)', 'calc(1px - 2em - 3px)', 'min(1em, 2em)', 'max(1px)', 'calc(1px * 2em)', 'calc(50% - 10px)',
	'calc((1px + 2px) * (3))', 'clamp(1px, 2px, 3px)', 'clamp(1px, 2em, 3em)', 'calc(1 + 1px)', 'calc(2px * -1)', 'calc(1px + 2px * 3)',
	'calc(1em - (2em - 3px))', 'calc(-1px)', 'calc(1px+2px)', 'calc(1px +2px)', 'calc( 1px )', 'calc(1em - (2em + 3em))', 'calc((1em + 2px) - (3em - 4px))',
	'calc(1px / (2 + 2))', 'min(1px, 2px, 1em)', 'calc(1em + 0px)', 'calc(1em * 0)', 'calc(1em * 1)', 'calc(1 * 1em * 1)',
	'calc(1px * 2 * 3em)', 'calc(1vw + 2vw - 1vh)', 'calc(1% * 2)', 'calc(1fr)', 'calc(1fr + 1px)', 'calc(1s + 100ms)', 'calc(1deg + 1rad)',
	'calc(1px - 1px)', 'calc(1em - 1em)', '-webkit-calc(1px + 1em)', 'CALC(1px)', 'calc(1px + max(1em, 2em))', 'max(1px + 1em, 2px)',
	'calc(min(1em, 2px) * 2)', 'calc(2 * min(1em, 2px))', 'calc(0.1px + 0.2px)', 'calc(1px * 0.1 * 3)', 'calc(1/3)', 'calc(1e3px)',
	'calc(1px + (2px))', 'calc(((1px)))', 'calc(1px + calc(2em))']) {
	tryit('parse ' + JSON.stringify(s), () => CSSNumericValue.parse(s));
	tryit('parse sum ' + JSON.stringify(s), () => {
		const v = CSSNumericValue.parse(s);
		return [...(v.values ?? [])];
	});
}
for (const v of [1, 0.5, 1 / 3, 123456.789, 1e21, 1e-7, -0, 100000000, 1.0000001, 12345678.9])
	tryit('str ' + v, () => String(CSS.px(v)));
console.log(r.join('\n'));
