// CSS Typed OM: CSSStyleValue and its numeric values, their math, types
// and conversions, the CSS namespace's unit factories, and
// CSSNumericValue.parse, whose calc() trees simplify as Chrome's do.
(function (h, g, api, shared) {
'use strict';
const { DOMException, needs } = api;

const failed = (op, on) => op === 'construct' ? `Failed to construct '${on}': ` : `Failed to execute '${op}' on '${on}': `;
const illegal = name => new TypeError(failed('construct', name) + 'Illegal constructor');
const made = Symbol();

// ── units ───────────────────────────────────────────────────────────────

// The base types of a numeric type, in Chrome's order.
const LENGTH = 0, ANGLE = 1, TIME = 2, FREQUENCY = 3, RESOLUTION = 4, FLEX = 5, PERCENT = 6;
const baseNames = ['length', 'angle', 'time', 'frequency', 'resolution', 'flex', 'percent'];
const pxPerCm = 96 / 2.54;
// units are the units scripts may name, by their name in lower case:
// their base type, and their canonical unit and its scale, if they have
// one.
const units = new Map();
const unit = (names, base, canon, scale) => {
	for (const n of names.split(' ')) units.set(n, { name: n, base, canon, scale });
};
unit('em ex ch ic rem rex rch ric lh rlh cap rcap vw vh vi vb vmin vmax svw svh svi svb svmin svmax lvw lvh lvi lvb lvmin lvmax ' +
	'dvw dvh dvi dvb dvmin dvmax cqw cqh cqi cqb cqmin cqmax', LENGTH);
unit('px', LENGTH, 'px', 1);
unit('cm', LENGTH, 'px', pxPerCm);
unit('mm', LENGTH, 'px', pxPerCm / 10);
unit('q', LENGTH, 'px', pxPerCm / 40);
unit('in', LENGTH, 'px', 96);
unit('pt', LENGTH, 'px', 96 / 72);
unit('pc', LENGTH, 'px', 96 / 6);
unit('deg', ANGLE, 'deg', 1);
unit('rad', ANGLE, 'deg', 180 / Math.PI);
unit('grad', ANGLE, 'deg', 0.9);
unit('turn', ANGLE, 'deg', 360);
unit('s', TIME, 's', 1);
unit('ms', TIME, 's', 0.001);
unit('hz', FREQUENCY, 'hz', 1);
unit('khz', FREQUENCY, 'hz', 1000);
unit('dppx', RESOLUTION, 'dppx', 1);
unit('x', RESOLUTION, 'dppx', 1);
unit('dpi', RESOLUTION, 'dppx', 1 / 96);
unit('dpcm', RESOLUTION, 'dppx', 1 / pxPerCm);
unit('fr', FLEX);
unit('percent', PERCENT);
unit('number', -1, 'number', 1);
const scaleOf = u => units.get(u).scale ?? 1;
const canonOf = u => units.get(u).canon ?? u;
// unitNamed is the unit name n names, or undefined.
const unitNamed = n => {
	n = String(n);
	if (n === '%') return 'percent';
	const u = n.toLowerCase();
	return units.has(u) ? u : undefined;
};

// fmt is number v as Chrome writes it: with six significant digits, in
// exponent form for the very large and small.
const fmt = v => {
	if (v === 0) return '0';
	const [m, e] = v.toExponential(5).split('e');
	const x = Number(e);
	if (x < -4 || x >= 6) return m.replace(/\.?0+$/, '') + 'e' + (x < 0 ? '-' : '+') + String(Math.abs(x)).padStart(2, '0');
	return v.toFixed(5 - x).replace(/(\.\d*?)0+$/, '$1').replace(/\.$/, '');
};
const unitText = u => u === 'number' ? '' : u === 'percent' ? '%' : u;
const literalText = (v, u) => {
	if (Number.isFinite(v)) return fmt(v) + unitText(u);
	const s = Number.isNaN(v) ? 'NaN' : v < 0 ? '-infinity' : 'infinity';
	return u === 'number' ? s : `${s} * 1${unitText(u)}`;
};

// ── numeric types ───────────────────────────────────────────────────────

// A type is the exponents of the base types, and the percent hint, the
// base type percentages stand for, or -1.
const newType = () => ({ e: [0, 0, 0, 0, 0, 0, 0], hint: -1 });
const copyType = t => ({ e: t.e.slice(), hint: t.hint });
const unitType = (u, exp = 1) => {
	const t = newType(), b = units.get(u).base;
	if (b >= 0) t.e[b] = exp;
	return t;
};
const applyHint = (t, hint) => {
	t.e[hint] += t.e[PERCENT];
	t.e[PERCENT] = 0;
	t.hint = hint;
};
// addTypes is the type of a sum of terms of types a and b, or null.
const addTypes = (a, b) => {
	a = copyType(a);
	b = copyType(b);
	if (a.hint >= 0 && b.hint >= 0 && a.hint !== b.hint) return null;
	if (a.hint >= 0) applyHint(b, a.hint);
	else if (b.hint >= 0) applyHint(a, b.hint);
	for (let i = 0; i < 7; i++) {
		if (a.e[i] === b.e[i]) continue;
		if (i !== PERCENT) {
			applyHint(a, i);
			applyHint(b, i);
		}
		if (a.e[i] !== b.e[i]) return null;
	}
	return a;
};
const mulTypes = (a, b) => {
	a = copyType(a);
	b = copyType(b);
	if (a.hint >= 0 && b.hint >= 0 && a.hint !== b.hint) return null;
	if (a.hint >= 0) applyHint(b, a.hint);
	else if (b.hint >= 0) applyHint(a, b.hint);
	for (let i = 0; i < 7; i++) a.e[i] += b.e[i];
	return a;
};
const negateType = t => ({ e: t.e.map(x => -x), hint: t.hint });

// ── values ──────────────────────────────────────────────────────────────

// slots are the values' internals: kind, and for unit values value and
// unit, for sums, products, mins and maxes their values and the array of
// them, for negations and inversions value, for clamps lower, value and
// upper; and type.
const slots = new WeakMap();
const slot = (o, kind) => {
	const s = slots.get(o);
	if (!s || kind && !kind(s)) throw new TypeError('Illegal invocation');
	return s;
};
const isNumeric = o => slots.get(o)?.numeric === true;

class CSSStyleValue {
	constructor(key) {
		if (key !== made) throw illegal(new.target === CSSStyleValue ? 'CSSStyleValue' : new.target.name);
	}
	toString() {
		const s = slot(this);
		return s.text ? s.text(this) : text(this, false, false);
	}
	static parse(property, cssText) {
		needs("'parse' on 'CSSStyleValue'", 2, arguments.length, true);
		return shared.typedomParse(String(property), String(cssText), false, 'parse');
	}
	static parseAll(property, cssText) {
		needs("'parseAll' on 'CSSStyleValue'", 2, arguments.length, true);
		return shared.typedomParse(String(property), String(cssText), true, 'parseAll');
	}
}

class CSSNumericValue extends CSSStyleValue {
	constructor(key) {
		if (key !== made) throw illegal('CSSNumericValue');
		super(made);
	}
	add(...values) { return arith(this, values, 'add'); }
	div(...values) { return arith(this, values, 'div'); }
	equals(...values) {
		slot(this, s => s.numeric);
		const vs = values.map(v => numberish(v, 'equals'));
		return vs.every(v => equal(this, v));
	}
	max(...values) { return arith(this, values, 'max'); }
	min(...values) { return arith(this, values, 'min'); }
	mul(...values) { return arith(this, values, 'mul'); }
	sub(...values) { return arith(this, values, 'sub'); }
	to(unit) {
		slot(this, s => s.numeric);
		needs("'to' on 'CSSNumericValue'", 1, arguments.length);
		const name = String(unit), u = unitNamed(name);
		if (!u) throw new DOMException(failed('to', 'CSSNumericValue') + 'Invalid unit for conversion', 'SyntaxError');
		const r = convert(this, u);
		if (!r) throw new TypeError(failed('to', 'CSSNumericValue') + 'Cannot convert to ' + name);
		return r;
	}
	toSum(...unitNames) {
		slot(this, s => s.numeric);
		const at = failed('toSum', 'CSSNumericValue');
		const us = unitNames.map(n => {
			const u = unitNamed(n);
			if (!u) throw new DOMException(at + 'Invalid unit for conversion', 'SyntaxError');
			return u;
		});
		const sum = sumValue(this);
		if (!sum) throw new TypeError(at + 'Invalid value for conversion');
		const vals = sum.map(t => {
			const v = termUnit(t);
			if (!v) throw new TypeError(at + 'Invalid value for conversion');
			return v;
		});
		if (us.length === 0) {
			vals.sort((a, b) => a[1] < b[1] ? -1 : a[1] > b[1] ? 1 : 0);
			return variadic('sum', vals.map(([v, u]) => unitValue(v, u)));
		}
		const out = [];
		for (const u of us) {
			let total = 0;
			for (let i = 0; i < vals.length; i++) {
				if (!vals[i]) continue;
				const c = convertUnit(vals[i][0], vals[i][1], u);
				if (c === undefined) continue;
				total += c;
				vals[i] = null;
			}
			out.push(unitValue(total, u));
		}
		if (vals.some(Boolean)) throw new TypeError(at + 'There were leftover terms that were not converted');
		return variadic('sum', out);
	}
	type() {
		const t = slot(this, s => s.numeric).type, o = {};
		for (let i = 0; i < 7; i++) if (t.e[i]) o[baseNames[i]] = t.e[i];
		if (t.hint >= 0) o.percentHint = baseNames[t.hint];
		return o;
	}
	static parse(cssText) {
		needs("'parse' on 'CSSNumericValue'", 1, arguments.length, true);
		const v = parseNumeric(String(cssText));
		if (!v) throw new DOMException(failed('parse', 'CSSNumericValue') + 'Invalid math expression', 'SyntaxError');
		return v;
	}
}

const finite = (v, op, on) => {
	const n = Number(v);
	if (!Number.isFinite(n)) throw new TypeError(failed(op, on) + 'The provided double value is non-finite.');
	return n;
};

class CSSUnitValue extends CSSNumericValue {
	constructor(value, unit) {
		needs('CSSUnitValue', 2, arguments.length);
		const v = finite(value, 'construct', 'CSSUnitValue');
		const name = String(unit), u = unitNamed(name);
		if (!u) throw new TypeError(failed('construct', 'CSSUnitValue') + 'Invalid unit: ' + name);
		super(made);
		slots.set(this, { kind: 'unit', numeric: true, value: v, unit: u, type: unitType(u) });
	}
	get value() { return slot(this, s => s.kind === 'unit').value; }
	set value(v) {
		const s = slot(this, s => s.kind === 'unit');
		s.value = Number(v);
		if (!Number.isFinite(s.value)) throw new TypeError("Failed to set the 'value' property on 'CSSUnitValue': The provided double value is non-finite.");
	}
	get unit() { return slot(this, s => s.kind === 'unit').unit; }
}
const unitValue = (v, u) => {
	const o = Object.create(CSSUnitValue.prototype);
	slots.set(o, { kind: 'unit', numeric: true, value: v, unit: u, type: unitType(u) });
	return o;
};

class CSSMathValue extends CSSNumericValue {
	constructor(key) {
		if (key !== made) throw illegal('CSSMathValue');
		super(made);
	}
	get operator() { return slot(this, s => s.math).kind; }
}

class CSSNumericArray {
	constructor(key, values) {
		if (key !== made) throw illegal('CSSNumericArray');
		slots.set(this, { kind: 'array', values });
		values.forEach((v, i) => Object.defineProperty(this, i, { value: v, enumerable: true }));
	}
	entries() { return slot(this, s => s.kind === 'array').values.entries(); }
	keys() { return slot(this, s => s.kind === 'array').values.keys(); }
	values() { return slot(this, s => s.kind === 'array').values.values(); }
	forEach(cb, thisArg = undefined) {
		const vs = slot(this, s => s.kind === 'array').values;
		for (let i = 0; i < vs.length; i++) cb.call(thisArg, vs[i], i, this);
	}
	get length() { return slot(this, s => s.kind === 'array').values.length; }
}
CSSNumericArray.prototype[Symbol.iterator] = CSSNumericArray.prototype.values;

// variadic is a sum, product, min or max of numeric values vs, or null
// if their types do not go together.
const variadic = (kind, vs) => {
	const combine = kind === 'product' ? mulTypes : addTypes;
	let t = slots.get(vs[0]).type;
	for (let i = 1; i < vs.length && t; i++) t = combine(t, slots.get(vs[i]).type);
	if (!t) return null;
	const C = { sum: CSSMathSum, product: CSSMathProduct, min: CSSMathMin, max: CSSMathMax }[kind];
	const o = Object.create(C.prototype);
	slots.set(o, { kind, numeric: true, math: true, values: vs, array: new CSSNumericArray(made, vs.slice()), type: t });
	return o;
};
const negate = v => {
	const o = Object.create(CSSMathNegate.prototype);
	slots.set(o, { kind: 'negate', numeric: true, math: true, value: v, type: copyType(slots.get(v).type) });
	return o;
};
const invert = v => {
	const o = Object.create(CSSMathInvert.prototype);
	slots.set(o, { kind: 'invert', numeric: true, math: true, value: v, type: negateType(slots.get(v).type) });
	return o;
};
const clamp = (lo, v, hi) => {
	let t = addTypes(slots.get(lo).type, slots.get(v).type);
	if (t) t = addTypes(t, slots.get(hi).type);
	if (!t) return null;
	const o = Object.create(CSSMathClamp.prototype);
	slots.set(o, { kind: 'clamp', numeric: true, math: true, lower: lo, value: v, upper: hi, type: t });
	return o;
};

// numberish is CSSNumberish v as a numeric value.
const numberish = (v, op, on = 'CSSNumericValue') => isNumeric(v) ? v : unitValue(finite(v, op, on), 'number');

const makeVariadic = (kind, name, args) => {
	if (args.length === 0) throw new DOMException(failed('construct', name) + "Arguments can't be empty", 'SyntaxError');
	const r = variadic(kind, args.map(v => numberish(v, 'construct', name)));
	if (!r) throw new TypeError(failed('construct', name) + 'Incompatible types');
	return r;
};
const adopt = (self, r) => {
	slots.set(self, slots.get(r));
	return self;
};
class CSSMathSum extends CSSMathValue {
	constructor(...args) {
		const r = makeVariadic('sum', 'CSSMathSum', args);
		super(made);
		adopt(this, r);
	}
	get values() { return slot(this, s => s.kind === 'sum').array; }
}
class CSSMathProduct extends CSSMathValue {
	constructor(...args) {
		const r = makeVariadic('product', 'CSSMathProduct', args);
		super(made);
		adopt(this, r);
	}
	get values() { return slot(this, s => s.kind === 'product').array; }
}
class CSSMathMin extends CSSMathValue {
	constructor(...args) {
		const r = makeVariadic('min', 'CSSMathMin', args);
		super(made);
		adopt(this, r);
	}
	get values() { return slot(this, s => s.kind === 'min').array; }
}
class CSSMathMax extends CSSMathValue {
	constructor(...args) {
		const r = makeVariadic('max', 'CSSMathMax', args);
		super(made);
		adopt(this, r);
	}
	get values() { return slot(this, s => s.kind === 'max').array; }
}
class CSSMathNegate extends CSSMathValue {
	constructor(arg) {
		needs('CSSMathNegate', 1, arguments.length);
		const v = numberish(arg, 'construct', 'CSSMathNegate');
		super(made);
		adopt(this, negate(v));
	}
	get value() { return slot(this, s => s.kind === 'negate').value; }
}
class CSSMathInvert extends CSSMathValue {
	constructor(arg) {
		needs('CSSMathInvert', 1, arguments.length);
		const v = numberish(arg, 'construct', 'CSSMathInvert');
		super(made);
		adopt(this, invert(v));
	}
	get value() { return slot(this, s => s.kind === 'invert').value; }
}
class CSSMathClamp extends CSSMathValue {
	constructor(lower, value, upper) {
		needs('CSSMathClamp', 3, arguments.length);
		const r = clamp(numberish(lower, 'construct', 'CSSMathClamp'), numberish(value, 'construct', 'CSSMathClamp'),
			numberish(upper, 'construct', 'CSSMathClamp'));
		if (!r) throw new TypeError(failed('construct', 'CSSMathClamp') + 'Incompatible types');
		super(made);
		adopt(this, r);
	}
	get lower() { return slot(this, s => s.kind === 'clamp').lower; }
	get value() { return slot(this, s => s.kind === 'clamp').value; }
	get upper() { return slot(this, s => s.kind === 'clamp').upper; }
}

// ── arithmetic ──────────────────────────────────────────────────────────

const negated = v => {
	const s = slots.get(v);
	return s.kind === 'unit' ? unitValue(-s.value, s.unit) : negate(v);
};
const inverted = v => {
	const s = slots.get(v);
	if (s.kind === 'unit' && s.unit === 'number') return s.value === 0 ? null : unitValue(1 / s.value, 'number');
	return invert(v);
};
const sameUnit = (vs, op) => {
	const first = slots.get(vs[0]);
	if (first.kind !== 'unit') return null;
	let v = first.value;
	for (let i = 1; i < vs.length; i++) {
		const s = slots.get(vs[i]);
		if (s.kind !== 'unit' || s.unit !== first.unit) return null;
		v = op(v, s.value);
	}
	return unitValue(v, first.unit);
};
const multiplied = vs => {
	let u = 'number', v = 1;
	for (const x of vs) {
		const s = slots.get(x);
		if (s.kind !== 'unit') return null;
		if (s.unit !== 'number') {
			if (u !== 'number') return null;
			u = s.unit;
		}
		v *= s.value;
	}
	return unitValue(v, u);
};
function arith(self, args, op) {
	const own = slot(self, s => s.numeric);
	let vs = args.map(v => numberish(v, op));
	const kind = { add: 'sum', sub: 'sum', mul: 'product', div: 'product', min: 'min', max: 'max' }[op];
	if (op === 'sub') vs = vs.map(negated);
	if (op === 'div') {
		vs = vs.map(v => {
			const r = inverted(v);
			if (!r) throw new RangeError(failed('div', 'CSSNumericValue') + "Can't divide-by-zero");
			return r;
		});
	}
	vs = own.kind === kind ? [...own.values, ...vs] : [self, ...vs];
	const simple = kind === 'product' ? multiplied(vs) : sameUnit(vs, { sum: (a, b) => a + b, min: Math.min, max: Math.max }[kind]);
	if (simple) return simple;
	const r = variadic(kind, vs);
	if (!r && kind === 'sum') throw new TypeError(failed(op, 'CSSNumericValue') + 'Incompatible types');
	return r;
}

// ── sum values ──────────────────────────────────────────────────────────

// A sum value is a list of terms, each a value and a map of canonical
// units to their exponents, or null.
const sameUnits = (a, b) => a.size === b.size && [...a].every(([k, v]) => b.get(k) === v);
const typeOfUnits = m => {
	let t = newType();
	for (const [u, e] of m) t = mulTypes(t, unitType(u, e));
	return t;
};
function sumValue(v) {
	const s = slots.get(v);
	switch (s.kind) {
	case 'unit': {
		const m = new Map();
		if (s.unit !== 'number') m.set(canonOf(s.unit), 1);
		return [{ value: s.value * scaleOf(s.unit), units: m }];
	}
	case 'sum': {
		const out = [];
		for (const c of s.values) {
			const cs = sumValue(c);
			if (!cs) return null;
			for (const t of cs) {
				const like = out.find(o => sameUnits(o.units, t.units));
				if (like) like.value += t.value;
				else out.push({ value: t.value, units: new Map(t.units) });
			}
		}
		const first = typeOfUnits(out[0].units);
		return out.every(t => addTypes(first, typeOfUnits(t.units))) ? out : null;
	}
	case 'product': {
		let out = [{ value: 1, units: new Map() }];
		for (const c of s.values) {
			const cs = sumValue(c);
			if (!cs) return null;
			const next = [];
			for (const a of out)
				for (const b of cs) {
					const m = new Map(a.units);
					for (const [u, e] of b.units) {
						const x = (m.get(u) ?? 0) + e;
						if (x === 0) m.delete(u);
						else m.set(u, x);
					}
					next.push({ value: a.value * b.value, units: m });
				}
			out = next;
		}
		return out;
	}
	case 'negate': {
		const cs = sumValue(s.value);
		return cs && cs.map(t => ({ value: -t.value, units: t.units }));
	}
	case 'invert': {
		const cs = sumValue(s.value);
		if (!cs || cs.length !== 1) return null;
		return [{ value: 1 / cs[0].value, units: new Map([...cs[0].units].map(([u, e]) => [u, -e])) }];
	}
	case 'min':
	case 'max': {
		let best = sumValue(s.values[0]);
		if (!best || best.length !== 1) return null;
		for (const c of s.values) {
			const cs = sumValue(c);
			if (!cs || cs.length !== 1 || !sameUnits(cs[0].units, best[0].units)) return null;
			if (s.kind === 'min' ? cs[0].value < best[0].value : cs[0].value > best[0].value) best = cs;
		}
		return best;
	}
	case 'clamp': {
		const lo = sumValue(s.lower);
		for (const c of [s.lower, s.value, s.upper]) {
			const cs = sumValue(c);
			if (!cs || cs.length !== 1 || !lo || !sameUnits(cs[0].units, lo[0].units)) return null;
		}
		const v = sumValue(s.value), hi = sumValue(s.upper);
		v[0].value = Math.max(lo[0].value, Math.min(v[0].value, hi[0].value));
		return v;
	}
	}
	return null;
}
// termUnit is term t as a value and unit, or null.
const termUnit = t => {
	if (t.units.size === 0) return [t.value, 'number'];
	if (t.units.size === 1) {
		const [[u, e]] = t.units;
		if (e === 1) return [t.value, u];
	}
	return null;
};
// convertUnit is value v of unit from in unit to, or undefined.
const convertUnit = (v, from, to) => {
	if (from === to) return v;
	const a = units.get(from), b = units.get(to);
	if (!a.canon || a.canon !== b.canon) return undefined;
	return v * (a.scale / b.scale);
};
const convert = (v, u) => {
	const sum = sumValue(v);
	if (!sum || sum.length !== 1) return null;
	const t = termUnit(sum[0]);
	if (!t) return null;
	const c = convertUnit(t[0], t[1], u);
	return c === undefined ? null : unitValue(c, u);
};

function equal(a, b) {
	const x = slots.get(a), y = slots.get(b);
	if (x.kind !== y.kind) return false;
	switch (x.kind) {
	case 'unit': return x.value === y.value && x.unit === y.unit;
	case 'negate':
	case 'invert': return equal(x.value, y.value);
	case 'clamp': return equal(x.lower, y.lower) && equal(x.value, y.value) && equal(x.upper, y.upper);
	}
	return x.values.length === y.values.length && x.values.every((v, i) => equal(v, y.values[i]));
}

// ── serialization ───────────────────────────────────────────────────────

function text(v, nested, parenLess) {
	const s = slots.get(v);
	const open = parenLess ? '' : nested ? '(' : 'calc(', close = parenLess ? '' : ')';
	switch (s.kind) {
	case 'unit': return literalText(s.value, s.unit);
	case 'sum':
	case 'product': {
		let out = open + text(s.values[0], true, false);
		const minus = s.kind === 'sum' ? 'negate' : 'invert';
		for (let i = 1; i < s.values.length; i++) {
			const c = slots.get(s.values[i]);
			if (c.kind === minus) out += (s.kind === 'sum' ? ' - ' : ' / ') + text(c.value, true, false);
			else out += (s.kind === 'sum' ? ' + ' : ' * ') + text(s.values[i], true, false);
		}
		return out + close;
	}
	case 'negate': return open + '-' + text(s.value, true, false) + close;
	case 'invert': return open + '1 / ' + text(s.value, true, false) + close;
	case 'min':
	case 'max': return s.kind + '(' + s.values.map(c => text(c, true, true)).join(', ') + ')';
	case 'clamp': return 'clamp(' + [s.lower, s.value, s.upper].map(c => text(c, true, true)).join(', ') + ')';
	}
	return '';
}

// ── calc() ──────────────────────────────────────────────────────────────

// tokens is css as CSS tokens: {t: 'ws' | 'num' | 'ident' | 'fn' | '(' |
// ')' | ',' | 'delim' | 'other', ...}.
function tokens(css) {
	const out = [];
	let i = 0;
	const numberAt = j => {
		const m = /^[+-]?(\d+(\.\d+)?|\.\d+)([eE][+-]?\d+)?/.exec(css.slice(j));
		return m ? m[0] : null;
	};
	const identAt = j => {
		const m = /^-?([a-zA-Z_\u0080-￿]|\\.)([\w\u0080-￿-]|\\.)*|^--([\w\u0080-￿-]|\\.)*/.exec(css.slice(j));
		return m ? m[0] : null;
	};
	while (i < css.length) {
		const c = css[i];
		if (/[ \t\n\r\f]/.test(c)) {
			while (i < css.length && /[ \t\n\r\f]/.test(css[i])) i++;
			out.push({ t: 'ws' });
			continue;
		}
		const n = numberAt(i);
		if (n !== null) {
			i += n.length;
			const value = Number(n);
			if (css[i] === '%') {
				i++;
				out.push({ t: 'num', value, unit: 'percent' });
				continue;
			}
			const id = identAt(i);
			if (id !== null) {
				i += id.length;
				out.push({ t: 'num', value, unit: id.toLowerCase(), dim: true });
				continue;
			}
			out.push({ t: 'num', value, unit: 'number' });
			continue;
		}
		const id = identAt(i);
		if (id !== null) {
			i += id.length;
			if (css[i] === '(') {
				i++;
				out.push({ t: 'fn', name: id.toLowerCase() });
			} else out.push({ t: 'ident', name: id.toLowerCase() });
			continue;
		}
		if (c === '(' || c === ')' || c === ',') {
			out.push({ t: c });
			i++;
			continue;
		}
		out.push({ t: 'delim', c });
		i++;
	}
	return out;
}

// Nodes of calc() trees: literals {lit, value, unit}, operations {op:
// '+' | '-' | '*', a, b} and functions {fn: 'min' | 'max' | 'clamp' |
// 'invert', args}; each may be nested, as parentheses or a calc() wrapped
// it.
const categoryOf = n => {
	if (n.lit) return n.unit === 'number' ? -1 : units.get(n.unit).base;
	return n.cat;
};
// relativeLength reports whether unit u is a length with no canonical
// unit.
const relativeLength = u => units.get(u).base === LENGTH && !units.get(u).canon;
const eager = n => {
	if (!n.lit) return false;
	const b = units.get(n.unit).base;
	if (b === -1 || b === ANGLE || b === TIME || b === FREQUENCY || b === RESOLUTION) return true;
	return b === LENGTH && !relativeLength(n.unit);
};
const literal = (value, unit) => {
	const n = { lit: true, value, unit };
	if (unit !== 'number' && eager(n)) {
		n.value = value * scaleOf(unit);
		n.unit = canonOf(unit);
	}
	return n;
};
// sumCategory is the category of a sum of nodes of categories a and b,
// or undefined: a base type, -1 for numbers, or PERCENT + 10 + base for
// a mix of percentages and that base type.
const sumCategory = (a, b) => {
	if (a === b) return a;
	const base = x => x >= 10 ? x - 10 - PERCENT : x;
	const pct = x => x === PERCENT || x >= 10;
	if (a === -1 || b === -1 || a === -2 || b === -2) return undefined;
	if (pct(a) && pct(b)) {
		if (a === PERCENT) return b;
		if (b === PERCENT) return a;
		return base(a) === base(b) ? a : undefined;
	}
	if (pct(a) && (a === PERCENT || base(a) === b)) return b + 10 + PERCENT;
	if (pct(b) && (b === PERCENT || base(b) === a)) return a + 10 + PERCENT;
	return undefined;
};
const operation = (a, b, op) => {
	const ca = categoryOf(a), cb = categoryOf(b);
	let cat;
	if (op === '+' || op === '-') {
		cat = sumCategory(ca, cb);
		if (cat === undefined) return null;
	} else {
		// A product of two dimensions has no category; it can only be
		// multiplied further.
		cat = ca === -1 ? cb : cb === -1 ? ca : -2;
	}
	if (op === '/') {
		if (cb !== -1 || ca === -2) return null;
		const inv = { fn: 'invert', args: [b], cat: -1 };
		if (a.lit && a.unit === 'number' && a.value === 1) return inv;
		return { op: '*', a, b: inv, cat };
	}
	return { op, a, b, cat };
};
const allLiterals = n => n.op && n.a.lit && n.b.lit;
const evaluate = (a, b, op) => op === '+' ? a + b : op === '-' ? a - b : op === '*' ? a * b : a / b;
function simplified(a, b, op) {
	if (op === '*' || op === '/') {
		if ((a.op === '+' || a.op === '-') && allLiterals(a) && b.lit && b.unit === 'number') {
			const l = simplified(a.a, b, op), r = simplified(a.b, b, op);
			const n = l && r && simplified(l, r, a.op);
			if (n) n.nested = true;
			return n;
		}
		if ((b.op === '+' || b.op === '-') && allLiterals(b) && a.lit && a.unit === 'number' && op !== '/') {
			const l = simplified(a, b.a, op), r = simplified(a, b.b, op);
			const n = l && r && simplified(l, r, b.op);
			if (n) n.nested = true;
			return n;
		}
	}
	if (!a.lit || !b.lit || (op === '*' || op === '/') && a.unit !== 'number' && b.unit !== 'number') return operation(a, b, op);
	if (a.unit === 'number' && b.unit === 'number') return literal(evaluate(a.value, b.value, op), 'number');
	if (op === '+' || op === '-') {
		if (categoryOf(a) === categoryOf(b) && a.unit === b.unit) return literal(evaluate(a.value, b.value, op), a.unit);
		return operation(a, b, op);
	}
	if (b.unit !== 'number' && op === '/') return null;
	const [num, other] = a.unit === 'number' ? [a, b] : [b, a];
	return literal(evaluate(other.value, num.value, op), other.unit);
}
const isSum = n => n.op === '+' || n.op === '-';
// simplifySum combines the literals of like units in the sum or product
// root, keeping the place of the first of each.
function simplifySum(root) {
	const multiply = root.op === '*';
	const combined = new Map(), all = [];
	const collect = (n, op, nesting) => {
		if (n.op && (multiply ? n.op === '*' : isSum(n))) {
			nesting ||= !!n.nested;
			collect(n.a, op, nesting);
			// Inside parentheses, a - (b + c) is a - b - c, and a - (b - c)
			// is a - b + c.
			collect(n.b, nesting && op === '-' ? (n.op === '+' ? '-' : '+') : n.op, nesting);
			return;
		}
		if (n.lit) {
			const v = op === '-' ? -n.value : n.value;
			if (combined.has(n.unit)) combined.set(n.unit, multiply ? combined.get(n.unit) * v : combined.get(n.unit) + v);
			else combined.set(n.unit, v);
		}
		all.push([op, n]);
	};
	collect(root, multiply ? '*' : '+', false);
	const used = new Set();
	let out = null;
	for (let [op, n] of all) {
		if (n.lit && combined.has(n.unit)) {
			let v = combined.get(n.unit);
			if (!multiply) {
				op = v < 0 ? '-' : '+';
				v = Math.abs(v);
			}
			n = { lit: true, value: v, unit: n.unit };
		}
		if (n.lit) {
			if (used.has(n.unit)) continue;
			used.add(n.unit);
			if (multiply && n.unit === 'number' && n.value === 1 && combined.size + all.length > 1) continue;
		}
		if (!out) {
			out = n.lit && op === '-' ? { lit: true, value: -n.value, unit: n.unit } : { ...n, nested: false };
			continue;
		}
		out = simplified(out, n, op);
		if (!out) return null;
	}
	return out;
}

// parser reads a math expression from ts, the tokens of a calc().
function parser(ts) {
	let i = 0;
	const peek = () => ts[i];
	const skip = () => {
		const had = ts[i]?.t === 'ws';
		while (ts[i]?.t === 'ws') i++;
		return had;
	};
	let depth = 0;
	const closeArgs = () => {
		skip();
		if (ts[i]?.t !== ')') return false;
		i++;
		return true;
	};
	const constants = { e: Math.E, pi: Math.PI, infinity: Infinity, '-infinity': -Infinity, nan: NaN };
	function value() {
		const t = ts[i];
		if (!t) return [null, false];
		i++;
		const ws = skip();
		if (t.t === 'ident' && Object.hasOwn(constants, t.name)) return [literal(constants[t.name], 'number'), ws];
		if (t.t !== 'num' || !units.has(t.unit) || t.dim && (t.unit === 'number' || t.unit === 'percent') || units.get(t.unit).base === FLEX)
			return [null, false];
		return [literal(t.value, t.unit), ws];
	}
	function term() {
		const t = ts[i];
		if (!t) return [null, false];
		if (t.t === '(' || t.t === 'fn' && t.name === 'calc') {
			i++;
			skip();
			const n = expression();
			if (!n || !closeArgs()) return [null, false];
			n.nested = true;
			return [n, skip()];
		}
		if (t.t === 'fn') {
			i++;
			skip();
			const n = func(t.name);
			return [n, skip()];
		}
		if (t.t === ')' || t.t === ',') return [null, false];
		return value();
	}
	function product() {
		let [n, ws] = term();
		if (!n) return [null, false];
		while (ts[i]?.t === 'delim' && (ts[i].c === '*' || ts[i].c === '/')) {
			const op = ts[i].c;
			i++;
			skip();
			const [r, w] = term();
			if (!r) return [null, false];
			ws = w;
			n = simplified(n, r, op);
			if (!n) return [null, false];
		}
		if (n.op === '*') n = simplifySum(n);
		return [n, ws];
	}
	function sum() {
		let [n, ws] = product();
		if (!n) return null;
		while (ts[i]?.t === 'delim' && (ts[i].c === '+' || ts[i].c === '-')) {
			if (!ws) return null;
			const op = ts[i].c;
			i++;
			if (ts[i]?.t !== 'ws') return null;
			skip();
			const [r, w] = product();
			if (!r) return null;
			ws = w;
			n = simplified(n, r, op);
			if (!n) return null;
		}
		if (n && isSum(n)) n = simplifySum(n);
		return n;
	}
	function expression() {
		if (++depth > 100) return null;
		const n = sum();
		depth--;
		return n;
	}
	function func(name) {
		if (name !== 'calc' && name !== '-webkit-calc' && name !== 'min' && name !== 'max' && name !== 'clamp') return null;
		const args = [];
		const most = name === 'clamp' ? 3 : name === 'min' || name === 'max' ? Infinity : 1;
		while (ts[i] && ts[i].t !== ')' && args.length < most) {
			if (args.length) {
				if (ts[i]?.t !== ',') return null;
				i++;
				skip();
			}
			const n = expression();
			if (!n) return null;
			args.push(n);
		}
		if (!closeArgs() || args.length < (name === 'clamp' ? 3 : 1)) return null;
		if (name === 'calc' || name === '-webkit-calc') return args[0];
		let cat = categoryOf(args[0]);
		for (const a of args.slice(1)) {
			cat = sumCategory(cat, categoryOf(a));
			if (cat === undefined) return null;
		}
		if (args.every(eager)) {
			const vs = args.map(a => a.value);
			const v = name === 'min' ? Math.min(...vs) : name === 'max' ? Math.max(...vs) : Math.max(vs[0], Math.min(vs[1], vs[2]));
			return literal(v, args[0].unit);
		}
		if (args.length === 1) return { ...args[0] };
		return { fn: name, args, cat };
	}
	return { term, at: () => i, ts };
}

// numericOf is calc() node n as a numeric value, or null.
function numericOf(n) {
	if (n.lit) {
		const v = unitValue(n.value, n.unit);
		return n.nested ? variadic('sum', [v]) : v;
	}
	if (n.fn) {
		if (n.fn === 'invert') {
			const a = numericOf(n.args[0]);
			return a && invert(a);
		}
		const args = n.args.map(numericOf);
		if (args.some(a => !a)) return null;
		return n.fn === 'clamp' ? clamp(...args) : variadic(n.fn, args);
	}
	const vals = [];
	let cur = n;
	const kind = isSum(n) ? 'sum' : 'product';
	const combines = x => x.op && !x.nested && (isSum(x) === (kind === 'sum'));
	do {
		const v = numericOf(cur.b);
		if (!v) return null;
		vals.push(cur.op === '-' ? negate(v) : v);
		cur = cur.a;
	} while (combines(cur));
	const first = numericOf(cur);
	if (!first) return null;
	vals.push(first);
	vals.reverse();
	return variadic(kind, vals);
}

function parseNumeric(css) {
	const ts = tokens(css);
	let i = 0;
	while (ts[i]?.t === 'ws') i++;
	const t = ts[i];
	if (!t) return null;
	if (t.t === 'num') {
		let j = i + 1;
		while (ts[j]?.t === 'ws') j++;
		if (j !== ts.length || !units.has(t.unit) || t.dim && (t.unit === 'number' || t.unit === 'percent')) return null;
		return unitValue(t.value, t.unit);
	}
	if (t.t !== 'fn' || !['calc', '-webkit-calc', 'min', 'max', 'clamp'].includes(t.name)) return null;
	const p = parser(ts.slice(i));
	const [n] = p.term();
	if (!n || p.at() !== p.ts.length) return null;
	return numericOf(n);
}

// ── keywords, unparsed values and variable references ───────────────────

class CSSKeywordValue extends CSSStyleValue {
	constructor(value) {
		needs('CSSKeywordValue', 1, arguments.length);
		const v = String(value);
		if (v === '') throw new TypeError(failed('construct', 'CSSKeywordValue') + 'CSSKeywordValue does not support empty strings');
		super(made);
		slots.set(this, { kind: 'keyword', value: v, text: o => slots.get(o).value });
	}
	get value() { return slot(this, s => s.kind === 'keyword').value; }
	set value(v) {
		const s = slot(this, s => s.kind === 'keyword');
		v = String(v);
		if (v === '') throw new TypeError("Failed to set the 'value' property on 'CSSKeywordValue': CSSKeywordValue does not support empty strings");
		s.value = v;
	}
}

const isReference = o => slots.get(o)?.kind === 'reference';
const member = (v, op, on) => isReference(v) ? v : String(v);
class CSSUnparsedValue extends CSSStyleValue {
	constructor(members) {
		needs('CSSUnparsedValue', 1, arguments.length);
		if (members === null || typeof members !== 'object' && typeof members !== 'function' || typeof members[Symbol.iterator] !== 'function')
			throw new TypeError(failed('construct', 'CSSUnparsedValue') + 'The provided value cannot be converted to a sequence.');
		const ms = [...members].map(m => member(m));
		super(made);
		slots.set(this, { kind: 'unparsed', members: ms, text: unparsedText });
		return unparsedProxy(this);
	}
	entries() { return slot(this, s => s.kind === 'unparsed').members.entries(); }
	keys() { return slot(this, s => s.kind === 'unparsed').members.keys(); }
	values() { return slot(this, s => s.kind === 'unparsed').members.values(); }
	forEach(cb, thisArg = undefined) {
		const ms = slot(this, s => s.kind === 'unparsed').members;
		for (let i = 0; i < ms.length; i++) cb.call(thisArg, ms[i], i, this);
	}
	get length() { return slot(this, s => s.kind === 'unparsed').members.length; }
}
CSSUnparsedValue.prototype[Symbol.iterator] = CSSUnparsedValue.prototype.values;
const index = k => typeof k === 'string' && /^(0|[1-9]\d*)$/.test(k) && Number(k) < 2 ** 32 - 1 ? Number(k) : -1;
// unparsedProxy is CSSUnparsedValue o, with its members as indexed
// properties.
function unparsedProxy(o) {
	const s = slots.get(o);
	const p = new Proxy(o, {
		get(t, k, r) {
			const i = index(k);
			if (i >= 0) return s.members[i];
			return Reflect.get(t, k, r === p ? t : r);
		},
		set(t, k, v, r) {
			const i = index(k);
			if (i < 0) return Reflect.set(t, k, v, r === p ? t : r);
			if (i > s.members.length) throw new RangeError(`Failed to set an indexed property [${i}] on 'CSSUnparsedValue': Index ${i} exceeds index length ${s.members.length}`);
			s.members[i] = member(v);
			return true;
		},
		has(t, k) {
			const i = index(k);
			return i >= 0 ? i < s.members.length : Reflect.has(t, k);
		},
		ownKeys(t) { return [...s.members.keys()].map(String).concat(Reflect.ownKeys(t)); },
		getOwnPropertyDescriptor(t, k) {
			const i = index(k);
			if (i >= 0) return i < s.members.length ? { value: s.members[i], writable: true, enumerable: true, configurable: true } : undefined;
			return Reflect.getOwnPropertyDescriptor(t, k);
		},
	});
	slots.set(p, s);
	return p;
}

class CSSVariableReferenceValue {
	constructor(variable, fallback = null) {
		needs('CSSVariableReferenceValue', 1, arguments.length);
		const v = String(variable);
		if (!v.startsWith('--')) throw new TypeError(failed('construct', 'CSSVariableReferenceValue') + `Invalid custom property name`);
		if (fallback !== null && fallback !== undefined && slots.get(fallback)?.kind !== 'unparsed')
			throw new TypeError(failed('construct', 'CSSVariableReferenceValue') + "The provided value is not of type 'CSSUnparsedValue'.");
		slots.set(this, { kind: 'reference', variable: v, fallback: fallback ?? null });
	}
	get variable() { return slot(this, s => s.kind === 'reference').variable; }
	set variable(v) {
		const s = slot(this, s => s.kind === 'reference');
		v = String(v);
		if (!v.startsWith('--')) throw new TypeError("Failed to set the 'variable' property on 'CSSVariableReferenceValue': Invalid custom property name");
		s.variable = v;
	}
	get fallback() { return slot(this, s => s.kind === 'reference').fallback; }
}

// ── CSS text ────────────────────────────────────────────────────────────

// cssTokens is css as CSS tokens, {t, raw} each, t one of 'ws', 'ident',
// 'fn' (with its name), 'at', 'hash', 'str', 'num', 'pct', 'dim',
// 'delim', 'cdo', 'cdc' and the punctuation '(', ')', '[', ']', '{', '}',
// ',', ':' and ';'. Comments go.
function cssTokens(s) {
	const out = [];
	const ws = c => c === ' ' || c === '\t' || c === '\n' || c === '\r' || c === '\f';
	const nameStart = c => c !== undefined && /[a-zA-Z_\u0080-\uffff]/.test(c);
	const nameChar = c => c !== undefined && /[\w\u0080-\uffff-]/.test(c);
	const escape = j => s[j] === '\\' && j + 1 < s.length && s[j + 1] !== '\n';
	const identAt = j => s[j] === '-' ? nameStart(s[j + 1]) || s[j + 1] === '-' || escape(j + 1) : nameStart(s[j]) || escape(j);
	const nameEnd = j => {
		while (j < s.length) {
			if (escape(j)) j += 2;
			else if (nameChar(s[j])) j++;
			else break;
		}
		return j;
	};
	let i = 0;
	while (i < s.length) {
		const c = s[i], start = i;
		if (c === '/' && s[i + 1] === '*') {
			const e = s.indexOf('*/', i + 2);
			i = e < 0 ? s.length : e + 2;
			continue;
		}
		if (ws(c)) {
			while (i < s.length && ws(s[i])) i++;
			out.push({ t: 'ws', raw: ' ' });
			continue;
		}
		if (c === '"' || c === "'") {
			for (i++; i < s.length && s[i] !== c && s[i] !== '\n'; i += s[i] === '\\' ? 2 : 1);
			if (s[i] === c) i++;
			out.push({ t: 'str', raw: s.slice(start, i) });
			continue;
		}
		const n = /^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?/.exec(s.slice(i, i + 64))?.[0];
		if (n !== undefined && !n.endsWith('.')) {
			i += n.length;
			if (s[i] === '%') {
				i++;
				out.push({ t: 'pct', raw: s.slice(start, i) });
			} else if (identAt(i)) {
				i = nameEnd(i);
				out.push({ t: 'dim', raw: s.slice(start, i) });
			} else out.push({ t: 'num', raw: n });
			continue;
		}
		if (s.startsWith('-->', i)) {
			i += 3;
			out.push({ t: 'cdc', raw: '-->' });
			continue;
		}
		if (identAt(i)) {
			i = nameEnd(i);
			const id = s.slice(start, i);
			if (s[i] === '(') {
				i++;
				out.push({ t: 'fn', raw: s.slice(start, i), name: id.toLowerCase() });
			} else out.push({ t: 'ident', raw: id });
			continue;
		}
		if (c === '@' && identAt(i + 1)) {
			i = nameEnd(i + 1);
			out.push({ t: 'at', raw: s.slice(start, i) });
			continue;
		}
		if (c === '#' && (nameChar(s[i + 1]) || escape(i + 1))) {
			i = nameEnd(i + 1);
			out.push({ t: 'hash', raw: s.slice(start, i) });
			continue;
		}
		if (s.startsWith('<!--', i)) {
			i += 4;
			out.push({ t: 'cdo', raw: '<!--' });
			continue;
		}
		i++;
		out.push('()[]{},:;'.includes(c) ? { t: c, raw: c } : { t: 'delim', raw: c });
	}
	return out;
}
// serial is token t as Chrome serializes it: strings in double quotes.
const serial = t => {
	if (t.t !== 'str') return t.raw;
	const q = t.raw[0], inner = t.raw.slice(1, t.raw.length > 1 && t.raw.endsWith(q) ? -1 : undefined);
	const v = inner.replace(/\\(\n|[0-9a-fA-F]{1,6} ?|.)/gs, (m, e) => e === '\n' ? '' : /^[0-9a-fA-F]/.test(e) && e.length > 1 || /^[0-9a-fA-F]$/.test(e)
		? String.fromCodePoint(parseInt(e, 16) || 0xfffd) : e);
	return '"' + v.replace(/["\\]/g, '\\$&').replace(/\n/g, '\\a ') + '"';
};
// needsComment reports whether tokens a and b, one after the other, would
// run together without a comment between them.
const needsComment = (a, b) => {
	const x = a.t === 'delim' ? a.raw : a.t, y = b.t === 'delim' ? b.raw : b.t;
	const words = ['ident', 'fn', 'url', '-', 'num', 'pct', 'dim'];
	switch (x) {
	case 'ident': return [...words, 'cdc', '('].includes(y);
	case 'at': case 'hash': case 'dim': return [...words, 'cdc'].includes(y);
	case '#': case '-': return words.includes(y);
	case 'num': return ['ident', 'fn', 'url', 'num', 'pct', 'dim', '%'].includes(y);
	case '@': return ['ident', 'fn', 'url', '-'].includes(y);
	case '.': case '+': return ['num', 'pct', 'dim'].includes(y);
	case '/': return y === '*';
	}
	return false;
};
const opens = t => t.t === 'fn' || t.t === '(' || t.t === '[' || t.t === '{';
const closes = t => t.t === ')' || t.t === ']' || t.t === '}';
const trimmed = ts => {
	let a = 0, b = ts.length;
	while (a < b && ts[a].t === 'ws') a++;
	while (b > a && ts[b - 1].t === 'ws') b--;
	return ts.slice(a, b);
};
const textOf = ts => ts.map(serial).join('');
// pieces is css cut at its top-level commas, or, if spaces, at its
// top-level whitespace, each trimmed.
function pieces(css, spaces) {
	const out = [];
	let cur = [], depth = 0;
	for (const t of cssTokens(css)) {
		if (opens(t)) depth++;
		else if (closes(t)) depth--;
		if (depth === 0 && (spaces ? t.t === 'ws' : t.t === ',')) {
			out.push(cur);
			cur = [];
			continue;
		}
		cur.push(t);
	}
	out.push(cur);
	return out.map(p => textOf(trimmed(p))).filter((p, i, all) => p !== '' || !spaces && all.length > 1);
}
// block is the end of the block tokens ts open at i, the index of its
// closing token.
const blockEnd = (ts, i) => {
	for (let depth = 0; i < ts.length; i++) {
		if (opens(ts[i])) depth++;
		else if (closes(ts[i]) && --depth === 0) return i;
	}
	return -1;
};
const hasVar = css => cssTokens(css).some(t => t.t === 'fn' && (t.name === 'var' || t.name === 'env'));

// ── unparsed values ─────────────────────────────────────────────────────

const unparsed = members => {
	const o = Object.create(CSSUnparsedValue.prototype);
	slots.set(o, { kind: 'unparsed', members, text: unparsedText });
	return unparsedProxy(o);
};
const reference = (variable, fallback) => {
	const o = Object.create(CSSVariableReferenceValue.prototype);
	slots.set(o, { kind: 'reference', variable, fallback });
	return o;
};
// unparsedOf is css as a CSSUnparsedValue: its text, and its var() and
// env() references, as Chrome reads them.
function unparsedOf(css) {
	const ts = cssTokens(css);
	let i = 0;
	const segments = () => {
		const out = [];
		let text = '', depth = 0;
		while (i < ts.length) {
			const t = ts[i];
			if (t.t === 'fn' && (t.name === 'var' || t.name === 'env')) {
				if (text) out.push(text);
				text = '';
				const end = blockEnd(ts, i);
				i++;
				while (ts[i]?.t === 'ws') i++;
				const name = ts[i] && i !== end ? serial(ts[i]) : '';
				if (i !== end) i++;
				while (ts[i]?.t === 'ws') i++;
				if (ts[i]?.t === ',') i++;
				const fb = segments();
				i = end < 0 ? ts.length : end + 1;
				out.push(reference(name, fb.length ? unparsed(fb) : null));
				continue;
			}
			if (opens(t)) depth++;
			else if (closes(t) && --depth < 0) break;
			text += serial(t);
			i++;
		}
		if (text) out.push(text);
		return out;
	};
	return unparsed(segments());
}
// unparsedString is CSSUnparsedValue o's members written one after the
// other, with a comment between each two, null if it holds itself.
function unparsedString(o, stack = new Set()) {
	if (stack.has(o)) return null;
	stack.add(o);
	const parts = [];
	for (const m of slots.get(o).members) {
		if (typeof m === 'string') {
			parts.push(m);
			continue;
		}
		const s = slots.get(m);
		let fb = '';
		if (s.fallback) {
			fb = unparsedString(s.fallback, stack);
			if (fb === null) return null;
			fb = ',' + fb;
		}
		parts.push('var(' + s.variable + fb + ')');
	}
	stack.delete(o);
	return parts.join('/**/');
}
// unparsedText is CSSUnparsedValue o as Chrome serializes it: its tokens,
// with comments only where tokens would otherwise run together.
function unparsedText(o) {
	const ts = cssTokens(unparsedString(o) ?? '');
	let out = '';
	ts.forEach((t, i) => {
		if (i && needsComment(ts[i - 1], t)) out += '/**/';
		out += serial(t);
	});
	return out;
}

// ── other values ────────────────────────────────────────────────────────

class CSSImageValue extends CSSStyleValue {
	constructor(key) {
		if (key !== made) throw illegal('CSSImageValue');
		super(made);
	}
}
const textValue = (C, kind, text, more) => {
	const o = Object.create(C.prototype);
	slots.set(o, { kind, value: text, text: o => slots.get(o).value, ...more });
	return o;
};
// unsupported is a CSSStyleValue of property name that Typed OM keeps as
// text.
const unsupported = (name, text) => textValue(CSSStyleValue, 'unsupported', text, { prop: name });
const keyword = v => textValue(CSSKeywordValue, 'keyword', v);
const image = text => textValue(CSSImageValue, 'image', text);

const lengthOrPercent = v => isNumeric(v) && (onlyBase(slots.get(v).type, LENGTH) || onlyBase(slots.get(v).type, PERCENT));
const onlyBase = (t, b) => t.e.every((x, i) => i === b ? x === 1 : x === 0);
const matchesBase = (v, b) => isNumeric(v) && onlyBase(slots.get(v).type, b) && slots.get(v).type.hint < 0;
const matchesNumber = v => isNumeric(v) && slots.get(v).type.e.every(x => x === 0) && slots.get(v).type.hint < 0;

class CSSPositionValue extends CSSStyleValue {
	constructor(x, y) {
		needs('CSSPositionValue', 2, arguments.length);
		const at = failed('construct', 'CSSPositionValue');
		if (!isNumeric(x)) throw new TypeError(at + "parameter 1 is not of type 'CSSNumericValue'.");
		if (!isNumeric(y)) throw new TypeError(at + "parameter 2 is not of type 'CSSNumericValue'.");
		if (!lengthOrPercent(x)) throw new TypeError(at + 'Must pass length or percentage to x in CSSPositionValue');
		if (!lengthOrPercent(y)) throw new TypeError(at + 'Must pass length or percentage to y in CSSPositionValue');
		super(made);
		slots.set(this, { kind: 'position', x, y, text: positionText });
	}
	get x() { return slot(this, s => s.kind === 'position').x; }
	set x(v) { setPosition(this, 'x', v); }
	get y() { return slot(this, s => s.kind === 'position').y; }
	set y(v) { setPosition(this, 'y', v); }
}
const positionText = o => {
	const s = slots.get(o);
	return text(s.x, false, false) + ' ' + text(s.y, false, false);
};
function setPosition(o, k, v) {
	const s = slot(o, s => s.kind === 'position');
	const at = `Failed to set the '${k}' property on 'CSSPositionValue': `;
	if (!isNumeric(v)) throw new TypeError(at + "The provided value is not of type 'CSSNumericValue'.");
	if (!lengthOrPercent(v)) throw new TypeError(at + `Must pass length or percentage to ${k} in CSSPositionValue`);
	s[k] = v;
}
const position = (x, y) => {
	const o = Object.create(CSSPositionValue.prototype);
	slots.set(o, { kind: 'position', x, y, text: positionText });
	return o;
};
// positionOf is css, a position as object-position takes, as a
// CSSPositionValue, or null.
function positionOf(css) {
	const parts = pieces(css, true);
	const side = { left: 0, top: 0, center: 50, right: 100, bottom: 100 };
	const isKw = p => Object.hasOwn(side, p.toLowerCase());
	const num = p => {
		const v = numericArg(p);
		return v && lengthOrPercent(v) ? v : null;
	};
	const single = (kw, off) => {
		kw = kw.toLowerCase();
		if (!off) return unitValue(side[kw], 'percent');
		if (kw === 'left' || kw === 'top') return off;
		return variadic('sum', [unitValue(100, 'percent'), negated(off)]);
	};
	let x, y;
	if (parts.length === 1) {
		const p = parts[0];
		if (isKw(p)) {
			const k = p.toLowerCase();
			x = k === 'top' || k === 'bottom' ? 'center' : k;
			y = k === 'left' || k === 'right' ? 'center' : k;
			return position(single(x), single(y));
		}
		const v = num(p);
		return v && position(v, single('center'));
	}
	if (parts.length === 2) {
		let [a, b] = parts;
		const ka = isKw(a) && a.toLowerCase(), kb = isKw(b) && b.toLowerCase();
		if (ka === 'top' || ka === 'bottom' || kb === 'left' || kb === 'right') [a, b] = [b, a];
		const vx = isKw(a) ? single(a) : num(a), vy = isKw(b) ? single(b) : num(b);
		return vx && vy && position(vx, vy);
	}
	const axes = {};
	for (let i = 0; i < parts.length; i++) {
		if (!isKw(parts[i])) return null;
		const k = parts[i].toLowerCase(), off = i + 1 < parts.length && !isKw(parts[i + 1]) ? num(parts[++i]) : null;
		const axis = k === 'left' || k === 'right' ? 'x' : k === 'top' || k === 'bottom' ? 'y' : axes.x ? 'y' : 'x';
		if (axes[axis]) return null;
		axes[axis] = single(k, off);
	}
	return axes.x && axes.y ? position(axes.x, axes.y) : null;
}

// numericArg is css, a number, dimension, percentage or math function, as
// a CSSNumericValue, or null.
function numericArg(css) {
	const ts = trimmed(cssTokens(css));
	if (ts.length === 1 && (ts[0].t === 'num' || ts[0].t === 'pct' || ts[0].t === 'dim')) return literalValue(ts[0]);
	if (ts[0]?.t === 'fn' && blockEnd(ts, 0) === ts.length - 1 && ['calc', '-webkit-calc', 'min', 'max', 'clamp'].includes(ts[0].name)) return parseNumeric(textOf(ts));
	return null;
}
const literalValue = t => {
	if (t.t === 'num') return unitValue(Number(t.raw), 'number');
	if (t.t === 'pct') return unitValue(Number(t.raw.slice(0, -1)), 'percent');
	const m = /^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?/.exec(t.raw)[0], u = t.raw.slice(m.length).toLowerCase();
	return units.has(u) && u !== 'number' && u !== 'percent' ? unitValue(Number(m), u) : null;
};

// ── transforms ──────────────────────────────────────────────────────────

class CSSTransformComponent {
	constructor(key) {
		if (key !== made) throw illegal('CSSTransformComponent');
	}
	get is2D() { return slot(this, s => s.component).is2D; }
	set is2D(v) {
		const s = slot(this, s => s.component);
		if (s.kind !== 'perspective') s.is2D = !!v;
	}
	toMatrix() {
		const s = slot(this, s => s.component);
		return s.matrix(s);
	}
	toString() {
		const s = slot(this, s => s.component);
		return s.css(s);
	}
}
const component = (C, fields) => {
	const o = Object.create(C.prototype);
	slots.set(o, { component: true, ...fields });
	return o;
};
const numberish2 = (v, at, msg) => {
	const n = isNumeric(v) ? v : typeof v === 'number' || v instanceof Number ? unitValue(Number(v), 'number') : null;
	if (!n) throw new TypeError(at + msg);
	return n;
};
const numericOrThrow = (v, at, i) => {
	if (!isNumeric(v)) throw new TypeError(at + `parameter ${i} is not of type 'CSSNumericValue'.`);
	return v;
};
// css is v, a transform component's value, as Chrome writes it there:
// through the CSS value it makes, a math function's terms sorted.
const css = v => {
	if (!isNumeric(v)) return String(v);
	const t = text(v, false, false);
	return slots.get(v).kind === 'unit' ? t : api.typedomHost.mathText(t);
};
const px = (v, at, msg) => {
	const r = convert(v, 'px');
	if (!r) throw new TypeError(at + msg);
	return slots.get(r).value;
};
const matrix = () => new g.DOMMatrix();

class CSSTranslate extends CSSTransformComponent {
	constructor(x, y, z = undefined) {
		needs('CSSTranslate', 2, arguments.length);
		const at = failed('construct', 'CSSTranslate');
		numericOrThrow(x, at, 1);
		numericOrThrow(y, at, 2);
		if (z !== undefined) numericOrThrow(z, at, 3);
		if (!lengthOrPercent(x) || !lengthOrPercent(y) || z !== undefined && !matchesBase(z, LENGTH))
			throw new TypeError(at + (z === undefined ? 'Must pass length or percentage to X and Y of CSSTranslate' : 'Must pass length or percentage to X, Y and Z of CSSTranslate'));
		super(made);
		slots.set(this, slots.get(translate(x, y, z)));
	}
	get x() { return slot(this, s => s.kind === 'translate').x; }
	set x(v) { setComponent(this, 'translate', 'x', 'CSSTranslate', v, lengthOrPercent, 'Must pass length or percentage to X of CSSTranslate'); }
	get y() { return slot(this, s => s.kind === 'translate').y; }
	set y(v) { setComponent(this, 'translate', 'y', 'CSSTranslate', v, lengthOrPercent, 'Must pass length or percent to Y of CSSTranslate'); }
	get z() { return slot(this, s => s.kind === 'translate').z; }
	set z(v) { setComponent(this, 'translate', 'z', 'CSSTranslate', v, v => matchesBase(v, LENGTH), 'Must pass length to Z of CSSTranslate'); }
}
function setComponent(o, kind, k, on, v, ok, msg, numberish = false) {
	const s = slot(o, s => s.kind === kind);
	const at = `Failed to set the '${k}' property on '${on}': `;
	if (numberish) v = isNumeric(v) ? v : unitValue(Number(v), 'number');
	else if (!isNumeric(v)) throw new TypeError(at + "The provided value is not of type 'CSSNumericValue'.");
	if (!ok(v)) throw new TypeError(at + msg);
	s[k] = v;
}
const translate = (x, y, z) => component(CSSTranslate, {
	kind: 'translate', x, y, z: z ?? unitValue(0, 'px'), is2D: z === undefined,
	css: s => s.is2D ? `translate(${css(s.x)}, ${css(s.y)})` : `translate3d(${css(s.x)}, ${css(s.y)}, ${css(s.z)})`,
	matrix: s => {
		const at = failed('toMatrix', 'CSSTransformComponent'), msg = 'Cannot create matrix if units are not compatible with px';
		const x = px(s.x, at, msg), y = px(s.y, at, msg), z = px(s.z, at, msg);
		return s.is2D ? matrix().translateSelf(x, y) : matrix().translateSelf(x, y, z);
	},
});

class CSSRotate extends CSSTransformComponent {
	constructor(...args) {
		const at = failed('construct', 'CSSRotate');
		if (args.length === 1 || args.length === 0) {
			needs('CSSRotate', 1, args.length);
			const a = numericOrThrow(args[0], at, 1);
			if (!matchesBase(a, ANGLE)) throw new TypeError(at + 'Must pass an angle to CSSRotate');
			super(made);
			slots.set(this, slots.get(rotate(a)));
			return;
		}
		if (args.length < 4) throw new TypeError(at + `4 arguments required, but only ${args.length} present.`);
		const angle = numericOrThrow(args[3], at, 4);
		const [x, y, z] = args.slice(0, 3).map(v => isNumeric(v) ? v : unitValue(Number(v), 'number'));
		if (![x, y, z].every(matchesNumber)) throw new TypeError(at + 'Must specify an number unit');
		if (!matchesBase(angle, ANGLE)) throw new TypeError(at + 'Must pass an angle to CSSRotate');
		super(made);
		slots.set(this, slots.get(rotate(angle, x, y, z)));
	}
	get angle() { return slot(this, s => s.kind === 'rotate').angle; }
	set angle(v) { setComponent(this, 'rotate', 'angle', 'CSSRotate', v, v => matchesBase(v, ANGLE), 'Must pass an angle to CSSRotate'); }
	get x() { return slot(this, s => s.kind === 'rotate').x; }
	set x(v) { setComponent(this, 'rotate', 'x', 'CSSRotate', v, matchesNumber, 'Must specify a number unit', true); }
	get y() { return slot(this, s => s.kind === 'rotate').y; }
	set y(v) { setComponent(this, 'rotate', 'y', 'CSSRotate', v, matchesNumber, 'Must specify a number unit', true); }
	get z() { return slot(this, s => s.kind === 'rotate').z; }
	set z(v) { setComponent(this, 'rotate', 'z', 'CSSRotate', v, matchesNumber, 'Must specify a number unit', true); }
}
const rotate = (angle, x, y, z) => component(CSSRotate, {
	kind: 'rotate', angle, x: x ?? unitValue(0, 'number'), y: y ?? unitValue(0, 'number'), z: z ?? unitValue(1, 'number'), is2D: x === undefined,
	css: s => s.is2D ? `rotate(${css(s.angle)})` : `rotate3d(${css(s.x)}, ${css(s.y)}, ${css(s.z)}, ${css(s.angle)})`,
	matrix: s => {
		const at = failed('toMatrix', 'CSSTransformComponent');
		const n = v => {
			const r = convert(v, 'number');
			if (!r) throw new TypeError(at + 'Cannot create matrix if units cannot be converted to CSSUnitValue');
			return slots.get(r).value;
		};
		const x = n(s.x), y = n(s.y), z = n(s.z), a = slots.get(convert(s.angle, 'deg')).value;
		return s.is2D ? matrix().rotateAxisAngleSelf(0, 0, 1, a) : matrix().rotateAxisAngleSelf(x, y, z, a);
	},
});

const scaleCoord = v => matchesNumber(v);
class CSSScale extends CSSTransformComponent {
	constructor(x, y, z = undefined) {
		needs('CSSScale', 2, arguments.length);
		const at = failed('construct', 'CSSScale');
		const n = v => isNumeric(v) ? v : unitValue(Number(v), 'number');
		const vs = (z === undefined ? [x, y] : [x, y, z]).map(n);
		if (!vs.every(scaleCoord)) throw new TypeError(at + (z === undefined ? 'Must specify an number unit' : 'Must specify a number for X, Y and Z'));
		super(made);
		slots.set(this, slots.get(scale(...vs)));
	}
	get x() { return slot(this, s => s.kind === 'scale').x; }
	set x(v) { setComponent(this, 'scale', 'x', 'CSSScale', v, scaleCoord, 'Must specify a number unit', true); }
	get y() { return slot(this, s => s.kind === 'scale').y; }
	set y(v) { setComponent(this, 'scale', 'y', 'CSSScale', v, scaleCoord, 'Must specify a number unit', true); }
	get z() { return slot(this, s => s.kind === 'scale').z; }
	set z(v) { setComponent(this, 'scale', 'z', 'CSSScale', v, scaleCoord, 'Must specify a number unit', true); }
}
const scale = (x, y, z) => component(CSSScale, {
	kind: 'scale', x, y, z: z ?? unitValue(1, 'number'), is2D: z === undefined,
	css: s => s.is2D ? `scale(${css(s.x)}, ${css(s.y)})` : `scale3d(${css(s.x)}, ${css(s.y)}, ${css(s.z)})`,
	matrix: s => {
		const at = failed('toMatrix', 'CSSTransformComponent');
		const n = v => {
			const r = convert(v, 'number');
			if (!r) throw new TypeError(at + 'Cannot create matrix if values are not numbers');
			return slots.get(r).value;
		};
		return s.is2D ? matrix().scaleSelf(n(s.x), n(s.y)) : matrix().scaleSelf(n(s.x), n(s.y), n(s.z));
	},
});

const angle = v => matchesBase(v, ANGLE);
const radians = v => slots.get(convert(v, 'rad')).value;
class CSSSkew extends CSSTransformComponent {
	constructor(ax, ay) {
		needs('CSSSkew', 2, arguments.length);
		const at = failed('construct', 'CSSSkew');
		numericOrThrow(ax, at, 1);
		numericOrThrow(ay, at, 2);
		if (!angle(ax) || !angle(ay)) throw new TypeError(at + 'CSSSkew does not support non-angles');
		super(made);
		slots.set(this, slots.get(skew(ax, ay)));
	}
	get ax() { return slot(this, s => s.kind === 'skew').ax; }
	set ax(v) { setComponent(this, 'skew', 'ax', 'CSSSkew', v, angle, 'Must specify an angle unit'); }
	get ay() { return slot(this, s => s.kind === 'skew').ay; }
	set ay(v) { setComponent(this, 'skew', 'ay', 'CSSSkew', v, angle, 'Must specify an angle unit'); }
}
const skew = (ax, ay) => component(CSSSkew, {
	kind: 'skew', ax, ay, is2D: true,
	css: s => {
		const ay = slots.get(s.ay);
		return ay.kind === 'unit' && ay.value === 0 ? `skew(${css(s.ax)})` : `skew(${css(s.ax)}, ${css(s.ay)})`;
	},
	matrix: s => {
		const m = matrix();
		m.m12 = Math.tan(radians(s.ay));
		m.m21 = Math.tan(radians(s.ax));
		return m;
	},
});
class CSSSkewX extends CSSTransformComponent {
	constructor(ax) {
		needs('CSSSkewX', 1, arguments.length);
		const at = failed('construct', 'CSSSkewX');
		numericOrThrow(ax, at, 1);
		if (!angle(ax)) throw new TypeError(at + 'CSSSkewX does not support non-angles');
		super(made);
		slots.set(this, slots.get(skewX(ax)));
	}
	get ax() { return slot(this, s => s.kind === 'skewX').ax; }
	set ax(v) { setComponent(this, 'skewX', 'ax', 'CSSSkewX', v, angle, 'Must specify an angle unit'); }
}
const skewX = ax => component(CSSSkewX, {
	kind: 'skewX', ax, is2D: true, css: s => `skewX(${css(s.ax)})`, matrix: s => matrix().skewXSelf(slots.get(convert(s.ax, 'deg')).value),
});
class CSSSkewY extends CSSTransformComponent {
	constructor(ay) {
		needs('CSSSkewY', 1, arguments.length);
		const at = failed('construct', 'CSSSkewY');
		numericOrThrow(ay, at, 1);
		if (!angle(ay)) throw new TypeError(at + 'CSSSkewY does not support non-angles');
		super(made);
		slots.set(this, slots.get(skewY(ay)));
	}
	get ay() { return slot(this, s => s.kind === 'skewY').ay; }
	set ay(v) { setComponent(this, 'skewY', 'ay', 'CSSSkewY', v, angle, 'Must specify an angle unit'); }
}
const skewY = ay => component(CSSSkewY, {
	kind: 'skewY', ay, is2D: true, css: s => `skewY(${css(s.ay)})`, matrix: s => matrix().skewYSelf(slots.get(convert(s.ay, 'deg')).value),
});

// perspectiveLength is v as CSSPerspective takes it, or null.
const perspectiveLength = v => {
	if (isNumeric(v)) return matchesBase(v, LENGTH) ? v : null;
	if (slots.get(v)?.kind !== 'keyword') v = keyword(String(v));
	return slots.get(v).value.toLowerCase() === 'none' ? v : null;
};
class CSSPerspective extends CSSTransformComponent {
	constructor(length) {
		needs('CSSPerspective', 1, arguments.length);
		const l = perspectiveLength(length);
		if (!l) throw new TypeError(failed('construct', 'CSSPerspective') + 'Must pass length or none to CSSPerspective');
		super(made);
		slots.set(this, slots.get(perspective(l)));
	}
	get length() { return slot(this, s => s.kind === 'perspective').length; }
	set length(v) {
		const s = slot(this, s => s.kind === 'perspective'), l = perspectiveLength(v);
		if (!l) throw new TypeError("Failed to set the 'length' property on 'CSSPerspective': Must pass length or none to CSSPerspective");
		s.length = l;
	}
}
const perspective = length => component(CSSPerspective, {
	kind: 'perspective', length, is2D: false,
	css: s => {
		const l = slots.get(s.length);
		if (l.kind === 'keyword') return `perspective(${l.value})`;
		return `perspective(${l.kind === 'unit' && l.value < 0 ? 'calc(' + css(s.length) + ')' : css(s.length)})`;
	},
	matrix: s => {
		const l = slots.get(s.length);
		if (l.kind === 'keyword') return matrix();
		if (l.kind === 'unit' && l.value < 0) return null;
		return matrix().perspectiveSelf(px(s.length, failed('toMatrix', 'CSSTransformComponent'), 'Cannot create matrix if units are not compatible with px'));
	},
});

class CSSMatrixComponent extends CSSTransformComponent {
	constructor(m, options = undefined) {
		needs('CSSMatrixComponent', 1, arguments.length);
		if (!(m instanceof g.DOMMatrixReadOnly)) throw new TypeError(failed('construct', 'CSSMatrixComponent') + "parameter 1 is not of type 'DOMMatrixReadOnly'.");
		const is2D = options != null && options.is2D !== undefined ? !!options.is2D : m.is2D;
		super(made);
		slots.set(this, slots.get(matrixComponent(m, is2D)));
	}
	get matrix() { return slot(this, s => s.kind === 'matrix').m; }
	set matrix(v) {
		const s = slot(this, s => s.kind === 'matrix');
		if (!(v instanceof g.DOMMatrix)) throw new TypeError("Failed to set the 'matrix' property on 'CSSMatrixComponent': The provided value is not of type 'DOMMatrix'.");
		s.m = v;
	}
}
const matrixComponent = (m, is2D) => component(CSSMatrixComponent, {
	kind: 'matrix', m, is2D,
	css: s => {
		const m = s.m;
		const vs = s.is2D ? [m.a, m.b, m.c, m.d, m.e, m.f] : [m.m11, m.m12, m.m13, m.m14, m.m21, m.m22, m.m23, m.m24, m.m31, m.m32, m.m33, m.m34, m.m41, m.m42, m.m43, m.m44];
		return (s.is2D ? 'matrix(' : 'matrix3d(') + vs.map(v => literalText(v, 'number')).join(', ') + ')';
	},
	matrix: s => {
		const m = s.m;
		if (s.is2D && !m.is2D) return new g.DOMMatrix([m.a, m.b, m.c, m.d, m.e, m.f]);
		return g.DOMMatrix.fromMatrix(m);
	},
});

const isComponent = v => slots.get(v)?.component === true;
class CSSTransformValue extends CSSStyleValue {
	constructor(transforms) {
		needs('CSSTransformValue', 1, arguments.length);
		const at = failed('construct', 'CSSTransformValue');
		if (transforms === null || typeof transforms !== 'object' && typeof transforms !== 'function' || typeof transforms[Symbol.iterator] !== 'function')
			throw new TypeError(at + 'The provided value cannot be converted to a sequence.');
		const cs = [...transforms];
		for (const c of cs) if (!isComponent(c)) throw new TypeError(at + "Failed to convert value to 'CSSTransformComponent'.");
		if (!cs.length) throw new TypeError(at + 'CSSTransformValue must have at least one component');
		super(made);
		slots.set(this, { kind: 'transform', members: cs, text: transformText });
		return transformProxy(this);
	}
	entries() { return slot(this, s => s.kind === 'transform').members.entries(); }
	keys() { return slot(this, s => s.kind === 'transform').members.keys(); }
	values() { return slot(this, s => s.kind === 'transform').members.values(); }
	forEach(cb, thisArg = undefined) {
		const ms = slot(this, s => s.kind === 'transform').members;
		for (let i = 0; i < ms.length; i++) cb.call(thisArg, ms[i], i, this);
	}
	get length() { return slot(this, s => s.kind === 'transform').members.length; }
	get is2D() { return slot(this, s => s.kind === 'transform').members.every(c => slots.get(c).is2D); }
	toMatrix() {
		const m = matrix();
		for (const c of slot(this, s => s.kind === 'transform').members) {
			const cm = c.toMatrix();
			if (cm) m.multiplySelf(cm);
		}
		return m;
	}
}
CSSTransformValue.prototype[Symbol.iterator] = CSSTransformValue.prototype.values;
const transformText = o => slots.get(o).members.map(c => String(c)).join(' ');
function transformProxy(o) {
	const s = slots.get(o);
	const p = new Proxy(o, {
		get(t, k, r) {
			const i = index(k);
			if (i >= 0) return s.members[i];
			return Reflect.get(t, k, r === p ? t : r);
		},
		set(t, k, v, r) {
			const i = index(k);
			if (i < 0) return Reflect.set(t, k, v, r === p ? t : r);
			if (!isComponent(v)) throw new TypeError(`Failed to set an indexed property [${i}] on 'CSSTransformValue': Failed to convert value to 'CSSTransformComponent'.`);
			if (i > s.members.length)
				throw new RangeError(`Failed to set an indexed property [${i}] on 'CSSTransformValue': The index provided (${i}) is outside the range [0, ${s.members.length}].`);
			s.members[i] = v;
			return true;
		},
		has(t, k) {
			const i = index(k);
			return i >= 0 ? i < s.members.length : Reflect.has(t, k);
		},
		ownKeys(t) { return [...s.members.keys()].map(String).concat(Reflect.ownKeys(t)); },
		getOwnPropertyDescriptor(t, k) {
			const i = index(k);
			if (i >= 0) return i < s.members.length ? { value: s.members[i], writable: true, enumerable: true, configurable: true } : undefined;
			return Reflect.getOwnPropertyDescriptor(t, k);
		},
	});
	slots.set(p, s);
	return p;
}
const transformValue = cs => {
	const o = Object.create(CSSTransformValue.prototype);
	slots.set(o, { kind: 'transform', members: cs, text: transformText });
	return transformProxy(o);
};
// transformOf is css, a transform list, as a CSSTransformValue, or null.
function transformOf(css) {
	const ts = trimmed(cssTokens(css)), cs = [];
	for (let i = 0; i < ts.length; i++) {
		if (ts[i].t === 'ws') continue;
		if (ts[i].t !== 'fn') return null;
		const end = blockEnd(ts, i);
		if (end < 0) return null;
		const args = pieces(textOf(ts.slice(i + 1, end)), false), f = ts[i].name;
		i = end;
		const ns = args.map(a => folded(numericArg(a)));
		const c = transformFunction(f, args, ns);
		if (!c) return null;
		cs.push(c);
	}
	return cs.length ? transformValue(cs) : null;
}
// folded is v, a transform function's argument, as Chrome's transform
// parser leaves it: a math function that comes to one value is that
// value, an angle in degrees.
function folded(v) {
	const s = v && slots.get(v);
	if (s?.kind !== 'sum' || s.values.length !== 1 || slots.get(s.values[0]).kind !== 'unit') return v;
	const u = s.values[0];
	return matchesBase(u, ANGLE) ? convert(u, 'deg') : u;
}
function transformFunction(f, args, ns) {
	const n = ns.length, all = ns.every(Boolean), px0 = () => unitValue(0, 'px'), one = () => unitValue(1, 'number'), zero = () => unitValue(0, 'number');
	switch (f) {
	case 'translate': return all && (n === 1 ? translate(ns[0], px0()) : n === 2 ? translate(ns[0], ns[1]) : null);
	case 'translatex': return all && n === 1 && translate(ns[0], px0());
	case 'translatey': return all && n === 1 && translate(px0(), ns[0]);
	case 'translatez': return all && n === 1 && translate(px0(), px0(), ns[0]);
	case 'translate3d': return all && n === 3 && translate(ns[0], ns[1], ns[2]);
	case 'rotate': case 'rotatez': return all && n === 1 && (f === 'rotate' ? rotate(ns[0]) : rotate(ns[0], zero(), zero(), one()));
	case 'rotatex': return all && n === 1 && rotate(ns[0], one(), zero(), zero());
	case 'rotatey': return all && n === 1 && rotate(ns[0], zero(), one(), zero());
	case 'rotate3d': return all && n === 4 && rotate(ns[3], ns[0], ns[1], ns[2]);
	case 'scale': return all && (n === 1 ? scale(ns[0], ns[0]) : n === 2 ? scale(ns[0], ns[1]) : null);
	case 'scalex': return all && n === 1 && scale(ns[0], one());
	case 'scaley': return all && n === 1 && scale(one(), ns[0]);
	case 'scalez': return all && n === 1 && scale(one(), one(), ns[0]);
	case 'scale3d': return all && n === 3 && scale(ns[0], ns[1], ns[2]);
	case 'skew': return all && (n === 1 ? skew(ns[0], unitValue(0, 'deg')) : n === 2 ? skew(ns[0], ns[1]) : null);
	case 'skewx': return all && n === 1 && skewX(ns[0]);
	case 'skewy': return all && n === 1 && skewY(ns[0]);
	case 'perspective':
		if (n !== 1) return null;
		if (ns[0]) return perspective(ns[0]);
		return args[0].toLowerCase() === 'none' ? perspective(keyword('none')) : null;
	case 'matrix': case 'matrix3d': {
		if (!all || n !== (f === 'matrix' ? 6 : 16) || !ns.every(v => slots.get(v).kind === 'unit')) return null;
		const m = new g.DOMMatrix(ns.map(v => slots.get(v).value));
		return matrixComponent(m, f === 'matrix');
	}
	}
	return null;
}

// Chrome's tables of the properties Typed OM reifies (typedom_types and
// keywords of css_properties.json5), of list-valued properties (their
// separator, "," or "_" for a space) and of computable properties.
const typedomTypes = 'accent-color:K:auto currentcolor|' +
	'alignment-baseline:K:auto baseline alphabetic ideographic middle central mathematical before-edge text-before-edge after-edge text-after-edge hanging|' +
	'anchor-name:K:none|anchor-scope:K:none all|animation-composition:K:replace add accumulate|animation-delay:T|' +
	'animation-direction:K:normal reverse alternate alternate-reverse|animation-duration:T|animation-fill-mode:K:none forwards backwards both|' +
	'animation-iteration-count:KN:infinite|animation-name:K:none|animation-play-state:K:running paused|animation-timeline:K:none auto|' +
	'animation-timing-function:K:linear ease ease-in ease-out ease-in-out jump-both jump-end jump-none jump-start step-start step-end|' +
	'backdrop-filter:K:none|backface-visibility:K:visible hidden|background-attachment:K:scroll fixed local|' +
	'background-blend-mode:K:normal multiply screen overlay darken lighten color-dodge color-burn hard-light soft-light difference exclusion hue saturation color luminosity|' +
	'background-clip:K:border-box padding-box content-box text|background-color:K:currentcolor|background-image:KI:auto none|' +
	'background-origin:K:border-box padding-box content-box|background-size:KLP:auto cover contain|baseline-shift:KPL:baseline sub super|' +
	'baseline-source:K:auto first last|block-ellipsis:K:auto no-ellipsis|block-size:KLP:auto|border-bottom-color:K:currentcolor|' +
	'border-bottom-left-radius:LP|border-bottom-right-radius:LP|' +
	'border-bottom-style:K:none hidden inset groove outset ridge dotted dashed solid double|border-bottom-width:KL:thin medium thick|' +
	'border-collapse:K:separate collapse|border-end-end-radius:LP|border-end-start-radius:LP|border-image-outset:LN|' +
	'border-image-repeat:K:stretch repeat round space|border-image-slice:NP|border-image-source:KI:none|border-image-width:KLPN:auto|' +
	'border-left-color:K:currentcolor|border-left-style:K:none hidden inset groove outset ridge dotted dashed solid double|' +
	'border-left-width:KL:thin medium thick|border-right-color:K:currentcolor|' +
	'border-right-style:K:none hidden inset groove outset ridge dotted dashed solid double|border-right-width:KL:thin medium thick|' +
	'border-shape:K:none|border-start-end-radius:LP|border-start-start-radius:LP|border-top-color:K:currentcolor|border-top-left-radius:LP|' +
	'border-top-right-radius:LP|border-top-style:K:none hidden inset groove outset ridge dotted dashed solid double|' +
	'border-top-width:KL:thin medium thick|bottom:KLP:auto|box-shadow:K:none|box-sizing:K:content-box border-box|' +
	'break-after:K:auto avoid avoid-column avoid-page column left page recto right verso|' +
	'break-before:K:auto avoid avoid-column avoid-page column left page recto right verso|break-inside:K:auto avoid avoid-column avoid-page|' +
	'caption-side:K:top bottom|caret-animation:K:auto manual|caret-color:K:auto currentcolor|caret-shape:K:auto bar block underscore|' +
	'clear:K:none left right both inline-start inline-end|clip:K:auto|' +
	'clip-path:K:border-box padding-box content-box margin-box fill-box stroke-box view-box none|clip-rule:K:nonzero evenodd|color:K:currentcolor|' +
	'color-interpolation:K:auto srgb linearrgb|color-interpolation-filters:K:auto srgb linearrgb|' +
	'color-rendering:K:auto optimizespeed optimizequality|column-count:KN:auto|column-fill:K:balance auto|column-gap:KLP:normal|' +
	'column-height:KL:auto|column-rule-break:K:none spanning-item intersection|column-rule-color:K:currentcolor|column-rule-outset:LP|' +
	'column-rule-style:K:none hidden inset groove outset ridge dotted dashed solid double|column-rule-visibility-items:K:all around between none|' +
	'column-rule-width:KL:thin medium thick|column-span:K:none all|column-width:KL:auto|column-wrap:K:auto nowrap wrap|' +
	'contain:K:none strict content size layout style paint inline-size block-size view-transition|contain-intrinsic-block-size:KL|' +
	'contain-intrinsic-inline-size:KL|container-name:K:none|container-type:K:normal inline-size size scroll-state anchored|' +
	'content-visibility:K:visible auto hidden|continue:K:auto collapse -webkit-legacy|counter-increment:K:none|counter-reset:K:none|' +
	'counter-set:K:none|' +
	'cursor:K:auto default none context-menu help pointer progress wait cell crosshair text vertical-text alias copy move no-drop not-allowed e-resize n-resize ne-resize nw-resize s-resize se-resize sw-resize w-resize ew-resize ns-resize nesw-resize nwse-resize col-resize row-resize all-scroll zoom-in zoom-out grab grabbing|' +
	'cx:LP|cy:LP|d:K:none|direction:K:ltr rtl|' +
	'display:K:inline block list-item inline-block table inline-table table-row-group table-header-group table-footer-group table-row table-column-group table-column table-cell table-caption -webkit-box -webkit-inline-box flex inline-flex grid inline-grid contents flow-root none flow math ruby ruby-text masonry inline-masonry|' +
	'dominant-baseline:K:auto alphabetic ideographic middle central mathematical hanging use-script no-change reset-size text-after-edge text-before-edge|' +
	'dynamic-range-limit:K:standard no-limit constrained|empty-cells:K:show hide|field-sizing:K:fixed content|fill-opacity:N|' +
	'fill-rule:K:nonzero evenodd|filter:K:none|flex-basis:KLP:auto fit-content min-content max-content content|' +
	'flex-direction:K:row row-reverse column column-reverse|flex-grow:N|flex-shrink:N|flex-wrap:K:nowrap wrap wrap-reverse balance|' +
	'float:K:none left right inline-start inline-end|flood-color:K:currentcolor|flood-opacity:N|font-feature-settings:K:normal|' +
	'font-kerning:K:auto normal none|font-language-override:K:normal|font-optical-sizing:K:auto none|font-palette:K:normal light dark|' +
	'font-size:KLP:xx-small x-small small medium large x-large xx-large xxx-large larger smaller -webkit-xxx-large|' +
	'font-size-adjust:KN:none ex-height cap-height ch-width ic-width ic-height from-font|' +
	'font-stretch:KP:normal ultra-condensed extra-condensed condensed semi-condensed semi-expanded expanded extra-expanded ultra-expanded|' +
	'font-style:K:normal italic oblique|font-synthesis-small-caps:K:auto none|font-synthesis-style:K:auto none|font-synthesis-weight:K:auto none|' +
	'font-variant-alternates:K:normal|font-variant-caps:K:normal small-caps all-small-caps petite-caps all-petite-caps unicase titling-caps|' +
	'font-variant-east-asian:K:normal jis78 jis83 jis90 jis04 simplified traditional full-width proportional-width ruby|' +
	'font-variant-emoji:K:normal text emoji unicode|' +
	'font-variant-ligatures:K:normal none common-ligatures no-common-ligatures discretionary-ligatures no-discretionary-ligatures historical-ligatures no-historical-ligatures contextual no-contextual|' +
	'font-variant-numeric:K:normal lining-nums oldstyle-nums proportional-nums tabular-nums diagonal-fractions stacked-fractions ordinal slashed-zero|' +
	'font-variant-position:K:normal sub super|font-variation-settings:K:normal|font-weight:KN:normal bold bolder lighter|' +
	'forced-color-adjust:K:auto none preserve-parent-color|gap-rule-overlap:K:row-over-column column-over-row|' +
	'grid-auto-columns:KLPF:auto min-content max-content|grid-auto-flow:K:row column|grid-auto-rows:KLPF:auto min-content max-content|' +
	'grid-column-end:K:auto|grid-column-start:K:auto|grid-row-end:K:auto|grid-row-start:K:auto|grid-template-areas:K:none|' +
	'grid-template-columns:K:none|grid-template-rows:K:none|height:KLP:auto fit-content min-content max-content|hyphens:K:none manual auto|' +
	'image-rendering:K:auto optimizespeed optimizequality -webkit-optimize-contrast pixelated|inline-size:KLP:auto|inset-block-end:LP|' +
	'inset-block-start:LP|inset-inline-end:LP|inset-inline-start:LP|interactivity:K:auto inert|interpolate-size:K:numeric-only allow-keywords|' +
	'isolation:K:auto isolate|item-tolerance:LPK:normal infinite|left:KLP:auto|letter-spacing:KLP:normal|lighting-color:K:currentcolor|' +
	'line-break:K:auto loose normal strict anywhere after-white-space|line-height:KLNP:normal|list-style-image:KI:none|' +
	'list-style-position:K:outside inside|margin-block-end:LP:auto|margin-block-start:LP:auto|margin-bottom:KLP:auto|margin-inline-end:LP:auto|' +
	'margin-inline-start:LP:auto|margin-left:KLP:auto|margin-right:KLP:auto|margin-top:KLP:auto|marker-end:K:none|marker-mid:K:none|' +
	'marker-start:K:none|mask-type:K:luminance alpha|masonry-direction:K:row row-reverse column column-reverse|masonry-fill:K:normal reverse|' +
	'math-depth:N|math-shift:K:normal compact|math-style:K:normal compact|max-block-size:KLP:none|max-height:KLP:none|max-inline-size:KLP:none|' +
	'max-width:KLP:none|min-block-size:LP|min-height:LP|min-inline-size:LP|min-width:LP|' +
	'mix-blend-mode:K:normal multiply screen overlay darken lighten color-dodge color-burn hard-light soft-light difference exclusion hue saturation color luminosity plus-lighter|' +
	'object-fit:K:fill contain cover none scale-down|object-position:KO|object-view-box:K:none|offset-anchor:KO:auto|offset-distance:LP|' +
	'offset-path:K:none|offset-position:KO:auto normal|offset-rotate:KA:auto reverse|opacity:N|order:N|origin-trial-test-property:K:normal none|' +
	'orphans:N|outline-color:K:currentcolor|outline-offset:L|outline-style:K:none hidden inset groove outset ridge dotted dashed solid double|' +
	'outline-width:KL:thin medium thick|overflow-anchor:K:visible none auto|overflow-wrap:K:normal break-word anywhere|' +
	'overflow-x:K:visible hidden scroll auto overlay clip|overflow-y:K:visible hidden scroll auto overlay clip|overlay:K:none auto|' +
	'overscroll-area:K:none|overscroll-behavior-x:K:auto contain none|overscroll-behavior-y:K:auto contain none|overscroll-position:K:none|' +
	'padding-block-end:LP|padding-block-start:LP|padding-bottom:KLP|padding-inline-end:LP|padding-inline-start:LP|padding-left:KLP|' +
	'padding-right:KLP|padding-top:KLP|page:K:auto|paint-order:K:normal fill stroke markers|perspective:KL:none|perspective-origin:O|' +
	'pointer-events:K:none auto stroke fill painted visible visiblestroke visiblefill visiblepainted bounding-box all|' +
	'position:K:static relative absolute fixed sticky|position-anchor:K:auto|' +
	'position-area:K:none top bottom center left right x-start x-end y-start y-end start end self-start self-end all|' +
	'position-try-fallbacks:K:none flip-block flip-inline flip-start|' +
	'position-try-order:K:normal most-width most-height most-block-size most-inline-size|position-visibility:K:always anchors-visible no-overflow|' +
	'quotes:K:auto none|r:LP|reading-flow:K:normal flex-visual flex-flow grid-rows grid-columns grid-order source-order|reading-order:N|' +
	'resize:K:none both horizontal vertical block inline|right:KLP:auto|row-gap:KLP:normal|row-rule-break:K:none spanning-item intersection|' +
	'row-rule-color:K:currentcolor|row-rule-outset:LP|row-rule-style:K:none hidden inset groove outset ridge dotted dashed solid double|' +
	'row-rule-visibility-items:K:all around between none|row-rule-width:KL:thin medium thick|rx:KLP:auto|ry:KLP:auto|' +
	'scroll-behavior:K:auto smooth|scroll-margin-block-end:KL|scroll-margin-block-start:KL|scroll-margin-bottom:KL|scroll-margin-inline-end:KL|' +
	'scroll-margin-inline-start:KL|scroll-margin-left:KL|scroll-margin-right:KL|scroll-margin-top:KL|scroll-marker-group:K|' +
	'scroll-padding-block-end:KLP:auto|scroll-padding-block-start:KLP:auto|scroll-padding-bottom:KLP:auto|scroll-padding-inline-end:KLP:auto|' +
	'scroll-padding-inline-start:KLP:auto|scroll-padding-left:KLP:auto|scroll-padding-right:KLP:auto|scroll-padding-top:KLP:auto|' +
	'scroll-snap-align:K:none start end center|scroll-snap-stop:K:normal always|scroll-snap-type:K:none x y block inline both mandatory proximity|' +
	'scroll-target-group:K:none auto|scrollbar-gutter:K:auto stable both-edges|scrollbar-width:K:auto thin none|shape-image-threshold:N|' +
	'shape-margin:LP:none|shape-outside:KI:none|shape-rendering:K:auto optimizespeed crispedges geometricprecision|stop-color:K:currentcolor|' +
	'stop-opacity:N|stroke-dasharray:K:none|stroke-dashoffset:LP|stroke-linecap:K:butt round square|stroke-linejoin:K:miter bevel round|' +
	'stroke-miterlimit:N|stroke-opacity:N|stroke-width:LP|tab-size:NL|table-layout:K:auto fixed|' +
	'text-align:K:left right center justify -webkit-left -webkit-right -webkit-center start end match-parent|' +
	'text-align-last:K:auto start end left right center justify match-parent|text-anchor:K:start middle end|text-autospace:K:no-autospace normal|' +
	'text-box-trim:K:none trim-start trim-end trim-both|text-combine-upright:K:none all|text-decoration-color:K:currentcolor|' +
	'text-decoration-line:K:none underline overline line-through blink spelling-error grammar-error|text-decoration-skip-ink:K:none auto|' +
	'text-decoration-style:K:solid double dotted dashed wavy|text-decoration-thickness:KLP:auto from-font|text-emphasis-color:K:currentcolor|' +
	'text-indent:LP|text-justify:K:auto none inter-word inter-character|text-orientation:K:sideways mixed upright|text-overflow:K:clip ellipsis|' +
	'text-rendering:K:auto optimizespeed optimizelegibility geometricprecision|text-shadow:K:none|text-size-adjust:KP:none auto|' +
	'text-spacing-trim:K:normal space-all space-first trim-start|text-transform:K:capitalize uppercase lowercase full-width none math-auto|' +
	'text-underline-offset:KLP:auto|text-underline-position:K:auto from-font under left right|text-wrap-mode:K:wrap nowrap|' +
	'text-wrap-style:K:auto balance pretty stable|timeline-trigger-source:K:none auto|top:KLP:auto|' +
	'touch-action:K:auto none pan-x pan-left pan-right pan-y pan-up pan-down pinch-zoom manipulation|transform:KX:none|' +
	'transform-box:K:content-box border-box fill-box stroke-box view-box|transform-style:K:flat preserve-3d|' +
	'transition-behavior:K:normal allow-discrete|transition-delay:T|transition-duration:KT|transition-property:K:none|' +
	'transition-timing-function:K:linear ease ease-in ease-out ease-in-out jump-both jump-end jump-none jump-start step-start step-end|' +
	'unicode-bidi:K:normal embed bidi-override isolate plaintext isolate-override|user-select:K:auto none text all contain|' +
	'vector-effect:K:none non-scaling-stroke|vertical-align:KLP:baseline sub super text-top text-bottom middle|view-transition-class:K:none|' +
	'view-transition-group:K:normal contain nearest|view-transition-name:K:none auto|visibility:K:visible hidden collapse|' +
	'white-space-collapse:K:collapse preserve preserve-breaks break-spaces|widows:N|width:KLP:auto fit-content min-content max-content|' +
	'will-change:K:auto|word-break:K:normal break-all keep-all break-word auto-phrase|word-spacing:KLP:normal|' +
	'writing-mode:K:horizontal-tb vertical-rl vertical-lr sideways-rl sideways-lr|x:LP|y:LP|z-index:KN:auto';
const listProperties = 'animation-composition, animation-delay, animation-direction, animation-duration, animation-fill-mode, animation-iteration-count, ' +
	'animation-name, animation-play-state, animation-range-end, animation-range-start, animation-timeline, animation-timing-function, ' +
	'animation-trigger, background-attachment_ background-blend-mode_ background-clip_ background-image_ background-origin_ background-size_ ' +
	'content, grid-auto-columns_ grid-auto-rows_ overflow-clip-margin_ scroll-timeline-axis, scroll-timeline-name, timeline-scope, ' +
	'timeline-trigger-exit-range-end, timeline-trigger-exit-range-start, timeline-trigger-name, timeline-trigger-range-end, ' +
	'timeline-trigger-range-start, timeline-trigger-source, transition-behavior, transition-delay, transition-duration, ' +
	'transition-timing-function, view-timeline-axis, view-timeline-inset, view-timeline-name,';
const computableProperties = 'accent-color align-content align-items align-self alignment-baseline anchor-name anchor-scope animation-composition animation-delay ' +
	'animation-direction animation-duration animation-fill-mode animation-iteration-count animation-name animation-play-state animation-range-end ' +
	'animation-range-start animation-timeline animation-timing-function app-region appearance backdrop-filter backface-visibility ' +
	'background-attachment background-blend-mode background-clip background-color background-image background-origin background-position ' +
	'background-repeat background-size baseline-shift baseline-source block-size border-block-end-color border-block-end-style ' +
	'border-block-end-width border-block-start-color border-block-start-style border-block-start-width border-bottom-color ' +
	'border-bottom-left-radius border-bottom-right-radius border-bottom-style border-bottom-width border-collapse border-end-end-radius ' +
	'border-end-start-radius border-image-outset border-image-repeat border-image-slice border-image-source border-image-width ' +
	'border-inline-end-color border-inline-end-style border-inline-end-width border-inline-start-color border-inline-start-style ' +
	'border-inline-start-width border-left-color border-left-style border-left-width border-right-color border-right-style border-right-width ' +
	'border-start-end-radius border-start-start-radius border-top-color border-top-left-radius border-top-right-radius border-top-style ' +
	'border-top-width bottom box-decoration-break box-shadow box-sizing break-after break-before break-inside buffered-rendering caption-side ' +
	'caret-animation caret-color clear clip clip-path clip-rule color color-interpolation color-interpolation-filters color-rendering ' +
	'column-count column-gap column-rule-color column-rule-style column-rule-width column-span column-width contain-intrinsic-block-size ' +
	'contain-intrinsic-height contain-intrinsic-inline-size contain-intrinsic-size contain-intrinsic-width container-name container-type content ' +
	'corner-bottom-left-shape corner-bottom-right-shape corner-end-end-shape corner-end-start-shape corner-start-end-shape ' +
	'corner-start-start-shape corner-top-left-shape corner-top-right-shape cursor cx cy d direction display dominant-baseline dynamic-range-limit ' +
	'empty-cells field-sizing fill fill-opacity fill-rule filter flex-basis flex-direction flex-grow flex-shrink flex-wrap float flood-color ' +
	'flood-opacity font-family font-kerning font-language-override font-optical-sizing font-palette font-size font-size-adjust font-stretch ' +
	'font-style font-synthesis-small-caps font-synthesis-style font-synthesis-weight font-variant font-variant-alternates font-variant-caps ' +
	'font-variant-east-asian font-variant-emoji font-variant-ligatures font-variant-numeric font-variant-position font-weight grid-auto-columns ' +
	'grid-auto-flow grid-auto-rows grid-column-end grid-column-start grid-row-end grid-row-start grid-template-areas grid-template-columns ' +
	'grid-template-rows height hyphenate-character hyphenate-limit-chars hyphens image-orientation image-rendering initial-letter inline-size ' +
	'inset-block-end inset-block-start inset-inline-end inset-inline-start interactivity interest-delay-end interest-delay-start interpolate-size ' +
	'isolation justify-content justify-items justify-self left letter-spacing lighting-color line-break line-height list-style-image ' +
	'list-style-position list-style-type margin-block-end margin-block-start margin-bottom margin-inline-end margin-inline-start margin-left ' +
	'margin-right margin-top marker-end marker-mid marker-start mask-clip mask-composite mask-image mask-mode mask-origin mask-position ' +
	'mask-repeat mask-size mask-type math-depth math-shift math-style max-block-size max-height max-inline-size max-width min-block-size ' +
	'min-height min-inline-size min-width mix-blend-mode object-fit object-position object-view-box offset-anchor offset-distance offset-path ' +
	'offset-position offset-rotate opacity order orphans outline-color outline-offset outline-style outline-width overflow-anchor overflow-block ' +
	'overflow-clip-margin overflow-inline overflow-wrap overflow-x overflow-y overlay overscroll-behavior-block overscroll-behavior-inline ' +
	'padding-block-end padding-block-start padding-bottom padding-inline-end padding-inline-start padding-left padding-right padding-top ' +
	'paint-order perspective perspective-origin pointer-events position position-anchor position-area position-try-fallbacks position-try-order ' +
	'position-visibility print-color-adjust r reading-flow reading-order resize right rotate row-gap ruby-align ruby-position rx ry scale ' +
	'scroll-behavior scroll-initial-target scroll-margin-block-end scroll-margin-block-start scroll-margin-inline-end scroll-margin-inline-start ' +
	'scroll-marker-group scroll-padding-block-end scroll-padding-block-start scroll-padding-inline-end scroll-padding-inline-start ' +
	'scroll-target-group scroll-timeline-axis scroll-timeline-name scrollbar-color scrollbar-gutter scrollbar-width shape-image-threshold ' +
	'shape-margin shape-outside shape-rendering speak stop-color stop-opacity stroke stroke-dasharray stroke-dashoffset stroke-linecap ' +
	'stroke-linejoin stroke-miterlimit stroke-opacity stroke-width tab-size table-layout text-align text-align-last text-anchor text-autospace ' +
	'text-box-edge text-box-trim text-decoration text-decoration-color text-decoration-line text-decoration-skip-ink text-decoration-style ' +
	'text-emphasis-color text-emphasis-position text-emphasis-style text-indent text-overflow text-rendering text-shadow text-size-adjust ' +
	'text-spacing-trim text-transform text-underline-position text-wrap-mode text-wrap-style timeline-scope top touch-action transform ' +
	'transform-origin transform-style transition-behavior transition-delay transition-duration transition-property transition-timing-function ' +
	'translate unicode-bidi user-select vector-effect vertical-align view-timeline-axis view-timeline-inset view-timeline-name ' +
	'view-transition-class view-transition-group view-transition-name visibility white-space-collapse widows width will-change word-break ' +
	'word-spacing writing-mode x y z-index zoom -webkit-border-horizontal-spacing -webkit-border-image -webkit-border-vertical-spacing ' +
	'-webkit-box-align -webkit-box-decoration-break -webkit-box-direction -webkit-box-flex -webkit-box-ordinal-group -webkit-box-orient ' +
	'-webkit-box-pack -webkit-box-reflect -webkit-font-smoothing -webkit-line-break -webkit-line-clamp -webkit-locale -webkit-mask-box-image ' +
	'-webkit-mask-box-image-outset -webkit-mask-box-image-repeat -webkit-mask-box-image-slice -webkit-mask-box-image-source ' +
	'-webkit-mask-box-image-width -webkit-rtl-ordering -webkit-tap-highlight-color -webkit-text-combine -webkit-text-decorations-in-effect ' +
	'-webkit-text-fill-color -webkit-text-orientation -webkit-text-security -webkit-text-stroke-color -webkit-text-stroke-width -webkit-user-drag ' +
	'-webkit-user-modify -webkit-writing-mode';

// ── reification ─────────────────────────────────────────────────────────

const cssWide = new Set(['initial', 'inherit', 'unset', 'revert', 'revert-layer']);
let propTable = null, listTable = null, computable = null;
// propInfo is what Chrome's Typed OM knows of property name: the kinds of
// values it takes, as letters (Keyword, Length, Percentage, Number, Time,
// Angle, Flex, Image, pOsition, transform X), and its keywords;
// undefined for a property it does not reify.
const propInfo = name => {
	if (!propTable) {
		propTable = new Map();
		for (const e of typedomTypes.split('|')) {
			const [n, t, k] = e.split(':');
			propTable.set(n, { types: t, keywords: new Set(k ? k.split(' ') : []) });
		}
	}
	return propTable.get(name);
};
// listSeparator is what separates the values of list-valued property
// name, undefined for one that is not.
const listSeparator = name => {
	if (!listTable) {
		listTable = new Map();
		for (const e of listProperties.split(' ')) listTable.set(e.slice(0, -1), e.endsWith(',') ? ', ' : ' ');
	}
	return listTable.get(name);
};
const colorProperties = new Set(['accent-color', 'caret-color', 'background-color', 'border-bottom-color', 'border-left-color', 'border-right-color',
	'border-top-color', 'color', 'column-rule-color', 'flood-color', 'lighting-color', 'outline-color', 'stop-color', 'text-decoration-color',
	'text-emphasis-color']);
const radii = new Set(['border-bottom-left-radius', 'border-bottom-right-radius', 'border-top-left-radius', 'border-top-right-radius',
	'border-end-end-radius', 'border-end-start-radius', 'border-start-end-radius', 'border-start-start-radius']);
const singles = new Set(['clip-path', 'contain', 'container-type', 'font-variant-east-asian', 'font-variant-ligatures', 'font-variant-numeric',
	'grid-auto-flow', 'offset-rotate', 'align-items', 'text-decoration-line', 'text-indent', 'transition-property', 'touch-action']);

// reified is the value css of property name as the CSSStyleValues
// Chrome's StyleValueFactory makes of it: each of a list's values, or
// one.
function reified(name, css) {
	css = css.replace(/^[ \t\n\r\f]+|[ \t\n\r\f]+$/g, '');
	if (name.startsWith('--')) return css === '' ? [] : [unparsedOf(css)];
	if (hasVar(css)) return [unparsedOf(css)];
	const lower = css.toLowerCase();
	if (cssWide.has(lower)) return [keyword(lower)];
	const info = propInfo(name);
	if (!info) return [unsupported(name, css)];
	const one = reifyOne(name, css, info);
	if (one) return [one];
	const sep = listSeparator(name);
	if (!sep) return [unsupported(name, css)];
	const parts = pieces(css, sep === ' ' && pieces(css, false).length === 1), out = [];
	for (const p of parts) {
		const v = reifyOne(name, p, info);
		if (!v) return [unsupported(name, css)];
		out.push(v);
	}
	return out;
}
function reifyOne(name, css, info) {
	const lower = css.toLowerCase();
	if (radii.has(name)) {
		const ps = pieces(css, true);
		return ps.length === 1 || ps.length === 2 && ps[0] === ps[1] ? generic(ps[0], info) : null;
	}
	if (colorProperties.has(name)) {
		if ((name === 'accent-color' || name === 'caret-color') && lower === 'auto') return keyword('auto');
		return lower === 'currentcolor' ? keyword('currentcolor') : unsupported(name, css);
	}
	if (singles.has(name)) return pieces(css, true).length === 1 ? generic(css, info) : null;
	switch (name) {
	case 'transform': return transformOf(css) ?? generic(css, info);
	case 'offset-anchor': case 'offset-position':
		if (/^[a-z-]+$/i.test(css) && !Object.hasOwn({ left: 1, right: 1, top: 1, bottom: 1, center: 1 }, lower)) return generic(css, info);
		return positionOf(css);
	case 'object-position': case 'perspective-origin': return positionOf(css);
	case 'transform-origin': return null;
	case 'will-change': return lower === 'auto' ? keyword('auto') : null;
	}
	return generic(css, info);
}
function generic(css, info) {
	const ts = trimmed(cssTokens(css));
	if (ts.length === 1) {
		const t = ts[0];
		if (t.t === 'ident') {
			const l = t.raw.toLowerCase();
			return keyword(info.keywords.has(l) || cssWide.has(l) ? l : t.raw);
		}
		if (t.t === 'num' || t.t === 'pct' || t.t === 'dim') return literalValue(t);
		return null;
	}
	if (ts[0]?.t === 'fn' && blockEnd(ts, 0) === ts.length - 1) {
		const f = ts[0].name;
		if (['calc', '-webkit-calc', 'min', 'max', 'clamp'].includes(f)) return parseNumeric(css);
		if (f === 'url' && info.types.includes('I')) return image(css);
	}
	return null;
}

// ── setting values ──────────────────────────────────────────────────────

const decl = api.typedomHost;
// known reports whether Chrome has property name, though avrid's style
// may not.
const known = name => propInfo(name) !== undefined || (computable ??= computableProperties.split(' ')).includes(name);
const validName = name => name.startsWith('--') || decl.isProperty(name) || known(name);
// fromString is css as the values of property name, as Chrome's
// StyleValueFactory::FromString reads them: none if it is not valid.
function fromString(name, css) {
	if (!name.startsWith('--') && !decl.isProperty(name)) {
		if (hasVar(css)) return [unparsedOf(css)];
		const vs = reified(name, css);
		return vs.every(v => slots.get(v).kind !== 'unsupported' && canTake(name, v)) ? vs : [];
	}
	if (!name.startsWith('--')) {
		const e = decl.expanded(name, css, false);
		if (e && !hasVar(css)) {
			if (decl.isShorthand(name)) return [unsupported(name, css)];
			const vs = reified(name, sourceMath(e.find(([n]) => n === name)?.[1].value ?? e[0][1].value, css));
			if (vs.length === 1 && slots.get(vs[0]).kind === 'unsupported') slots.get(vs[0]).value = css;
			return vs;
		}
	}
	const t = textOf(trimmed(cssTokens(css)));
	return (name.startsWith('--') ? t !== '' : hasVar(t)) ? [unparsedOf(t)] : [];
}
const mathNames = new Set(['calc', '-webkit-calc', 'min', 'max', 'clamp', 'abs', 'sign', 'round', 'mod', 'rem', 'sin', 'cos', 'tan', 'asin',
	'acos', 'atan', 'atan2', 'pow', 'sqrt', 'hypot', 'log', 'exp']);
// mathBlocks is css's outermost math functions, as text.
function mathBlocks(css) {
	const ts = cssTokens(css), out = [];
	for (let i = 0; i < ts.length; i++) {
		if (ts[i].t !== 'fn' || !mathNames.has(ts[i].name)) continue;
		const end = blockEnd(ts, i);
		if (end < 0) return null;
		out.push(textOf(ts.slice(i, end + 1)));
		i = end;
	}
	return out;
}
// sourceMath is value, the declared value of source, with its math
// functions as source has them: Typed OM reifies the parsed tree, in the
// order the source gives it, not the declared value's sorted text.
function sourceMath(value, source) {
	const want = mathBlocks(source), have = mathBlocks(value);
	if (!want?.length || !have || want.length !== have.length) return value;
	const ts = cssTokens(value);
	let out = '', k = 0;
	for (let i = 0; i < ts.length; i++) {
		if (ts[i].t === 'fn' && mathNames.has(ts[i].name)) {
			out += want[k++];
			i = blockEnd(ts, i);
			continue;
		}
		out += serial(ts[i]);
	}
	return out;
}
shared.typedomParse = (property, css, all, op) => {
	const at = failed(op, 'CSSStyleValue'), name = decl.propName(property);
	if (!validName(name)) throw new TypeError(at + 'Invalid property name');
	const vs = fromString(name, css);
	if (!vs.length) throw new TypeError(at + `The value provided ('${css}') could not be parsed as a '${property}'.`);
	return all ? vs : vs[0];
};

const nonNegative = new Set(('width height min-width min-height max-width max-height block-size inline-size min-block-size min-inline-size ' +
	'max-block-size max-inline-size padding-top padding-right padding-bottom padding-left padding-block-start padding-block-end padding-inline-start ' +
	'padding-inline-end border-top-width border-right-width border-bottom-width border-left-width outline-width column-rule-width column-width ' +
	'column-gap row-gap flex-basis flex-grow flex-shrink font-size font-size-adjust font-stretch line-height perspective shape-margin r rx ry ' +
	'border-top-left-radius border-top-right-radius border-bottom-left-radius border-bottom-right-radius stroke-width line-height-step').split(' '));
// outOfRange reports whether v of unit u is out of property name's range,
// so that setting it wraps it in calc().
const outOfRange = (name, v, u) => {
	if (nonNegative.has(name) && v < 0) return true;
	switch (name) {
	case 'order': case 'z-index': return Math.round(v) !== v;
	case 'tab-size': return v < 0 || u === 'number' && Math.round(v) !== v;
	case 'orphans': case 'widows': case 'column-count': return Math.round(v) !== v || v < 1;
	case 'font-weight': return v < 0 || v > 1000;
	}
	return false;
};
const keywordFits = (name, k) => {
	k = k.toLowerCase();
	if (cssWide.has(k)) return !name.startsWith('--');
	const info = propInfo(name);
	return !!info && info.types.includes('K') && info.keywords.has(k);
};
// canTake reports whether property name takes CSSStyleValue v.
function canTake(name, v) {
	const s = slots.get(v);
	switch (s?.kind) {
	case undefined: return false;
	case 'keyword': return keywordFits(name, s.value);
	case 'unsupported': return s.prop === name;
	case 'unparsed': return true;
	}
	if (name.startsWith('--')) return false;
	const info = propInfo(name);
	if (!info) return false;
	for (const t of info.types) {
		const ok = {
			L: () => matchesBase(v, LENGTH), P: () => isNumeric(v) && onlyBase(s.type, PERCENT), N: () => matchesNumber(v), T: () => matchesBase(v, TIME),
			A: () => matchesBase(v, ANGLE), F: () => matchesBase(v, FLEX), R: () => matchesBase(v, RESOLUTION), I: () => s.kind === 'image',
			O: () => s.kind === 'position', X: () => s.kind === 'transform',
		}[t];
		if (ok?.()) return true;
	}
	return false;
}
// cssTextOf is CSSStyleValue v as the text of property name's value, or
// null if name does not take it.
function cssTextOf(name, v) {
	if (!canTake(name, v)) return null;
	const s = slots.get(v);
	switch (s.kind) {
	case 'keyword': return s.value.toLowerCase();
	case 'unsupported': return decl.expanded(name, s.value, false) ? s.value : null;
	case 'unit': return outOfRange(name, s.value, s.unit) ? `calc(${literalText(s.value, s.unit)})` : literalText(s.value, s.unit);
	}
	return String(v);
}
const valueOrString = v => slots.get(v) && !slots.get(v).component && slots.get(v).kind !== 'reference' && slots.get(v).kind !== 'array' ? v : String(v);
// coerced is values, CSSStyleValues and strings, as the text of property
// name's value, or null if it does not take them.
function coerced(name, values) {
	values = values.map(valueOrString);
	const sep = listSeparator(name);
	if (!sep) {
		if (values.length !== 1) return null;
		const v = values[0];
		if (typeof v !== 'string') return cssTextOf(name, v);
		const vs = fromString(name, v);
		return vs.length === 1 ? cssTextOf(name, vs[0]) : null;
	}
	if (!values.length) return null;
	const all = [];
	for (const v of values) {
		if (typeof v !== 'string') {
			all.push(v);
			continue;
		}
		const vs = fromString(name, v);
		if (!vs.length) return null;
		all.push(...vs);
	}
	const out = [];
	for (const v of all) {
		const t = cssTextOf(name, v);
		if (t === null) return null;
		const k = slots.get(v).kind;
		if (k === 'unparsed' || k === 'keyword' && cssWide.has(t)) return all.length === 1 ? t : null;
		out.push(t);
	}
	return out.join(sep);
}
// typedNode is numeric value v as the calc() node Chrome makes of it to
// set it.
function typedNode(v) {
	const s = slots.get(v);
	switch (s.kind) {
	case 'unit': return { lit: true, value: s.value, unit: s.unit };
	case 'sum': case 'product': {
		let n = typedNode(s.values[0]);
		for (const c of s.values.slice(1)) {
			const b = typedNode(c);
			n = { op: s.kind === 'sum' ? '+' : '*', a: n, b, cat: n.cat };
		}
		return n;
	}
	case 'negate': return simplified({ lit: true, value: -1, unit: 'number' }, typedNode(s.value), '*') ?? { op: '*', a: { lit: true, value: -1, unit: 'number' }, b: typedNode(s.value) };
	case 'invert': return { op: '*', a: { lit: true, value: 1, unit: 'number' }, b: { fn: 'invert', args: [typedNode(s.value)] } };
	case 'clamp': return { fn: 'clamp', args: [s.lower, s.value, s.upper].map(typedNode) };
	}
	return { fn: s.kind, args: s.values.map(typedNode) };
}
// asSet is CSSStyleValue v as reading property name back gives it once it
// is set, if Chrome's style keeps what it made of it, or null.
function asSet(name, v) {
	const s = slots.get(v);
	if (s.kind === 'unparsed') return unparsedOf(String(v));
	if (s.kind === 'unit') return outOfRange(name, s.value, s.unit) ? variadic('sum', [unitValue(s.value, s.unit)]) : unitValue(s.value, s.unit);
	if (!s.numeric) return null;
	return numericOf(typedNode(v));
}

// ── style property maps ─────────────────────────────────────────────────

// A style property map reads, and StylePropertyMap writes, src: its
// entries(), [name, text] each, the value(name) of a longhand or custom
// property, a shorthand's serialization, and write(map).
class StylePropertyMapReadOnly {
	constructor(key) {
		if (key !== made) throw illegal('StylePropertyMapReadOnly');
	}
	get size() { return mapOf(this).size(); }
	get(property) {
		needs("'get' on 'StylePropertyMapReadOnly'", 1, arguments.length, true);
		const vs = readAll(this, property, 'get');
		return vs.length ? vs[0] : null;
	}
	getAll(property) {
		needs("'getAll' on 'StylePropertyMapReadOnly'", 1, arguments.length, true);
		return readAll(this, property, 'getAll');
	}
	has(property) {
		needs("'has' on 'StylePropertyMapReadOnly'", 1, arguments.length, true);
		return readAll(this, property, 'has').length > 0;
	}
	entries() { return mapEntries(this).values(); }
	forEach(cb, thisArg = undefined) {
		for (const [k, v] of mapEntries(this)) cb.call(thisArg, v, k, this);
	}
	keys() { return mapEntries(this).map(([k]) => k).values(); }
	values() { return mapEntries(this).map(([, v]) => v).values(); }
}
StylePropertyMapReadOnly.prototype[Symbol.iterator] = StylePropertyMapReadOnly.prototype.entries;
const maps = new WeakMap();
const mapOf = o => {
	const m = maps.get(o);
	if (!m) throw new TypeError('Illegal invocation');
	return m;
};
const nameFor = (property, op, on, what = 'propertyName') => {
	const name = decl.propName(String(property));
	if (!validName(name)) throw new TypeError(failed(op, on) + `Invalid ${what}: ${property}`);
	return name;
};
function readAll(o, property, op) {
	const m = mapOf(o), name = nameFor(property, op, 'StylePropertyMapReadOnly');
	if (!name.startsWith('--') && decl.isShorthand(name)) {
		const s = m.shorthand(name);
		return s ? [unsupported(name, s)] : [];
	}
	const v = m.value(name);
	if (v === undefined) return [];
	if (v === null) return [unsupported(name, '')];
	const kept = m.kept?.get(name);
	if (kept && kept.text === v) return kept.values.slice();
	return reified(name, v);
}
const mapEntries = o => mapOf(o).entries().map(([n, v]) => {
	const kept = mapOf(o).kept?.get(n);
	return [n, v === null ? [unsupported(n, '')] : kept && kept.text === v ? kept.values.slice() : reified(n, v)];
});

class StylePropertyMap extends StylePropertyMapReadOnly {
	constructor(key) {
		if (key !== made) throw illegal('StylePropertyMap');
		super(made);
	}
	append(property, ...values) {
		needs("'append' on 'StylePropertyMap'", 1, arguments.length, true);
		const m = mapOf(this), at = failed('append', 'StylePropertyMap');
		if (!values.length) return;
		const name = nameFor(property, 'append', 'StylePropertyMap');
		if (name.startsWith('--')) throw new TypeError(at + 'Appending to custom properties is not supported');
		const sep = listSeparator(name);
		if (!sep) throw new TypeError(at + 'Property does not support multiple values');
		const now = m.value(name);
		if (now != null) {
			if (hasVar(now)) throw new TypeError(at + 'Cannot append to a list containing a variable reference');
			if (cssWide.has(now.toLowerCase())) throw new TypeError(at + 'Cannot append to something that is not a list');
		}
		const t = coerced(name, values);
		if (t === null || cssWide.has(t.toLowerCase()) || hasVar(t)) throw new TypeError(at + 'Invalid type for property');
		m.write(name, now ? now + sep + t : t);
	}
	clear() { mapOf(this).clear(); }
	delete(property) {
		needs("'delete' on 'StylePropertyMap'", 1, arguments.length, true);
		const m = mapOf(this);
		m.remove(nameFor(property, 'delete', 'StylePropertyMap', 'property name'));
	}
	set(property, ...values) {
		needs("'set' on 'StylePropertyMap'", 1, arguments.length, true);
		const m = mapOf(this), at = failed('set', 'StylePropertyMap');
		const name = nameFor(property, 'set', 'StylePropertyMap');
		if (!name.startsWith('--') && decl.isShorthand(name)) {
			let t = '';
			if (values.length === 1) {
				const v = valueOrString(values[0]);
				t = typeof v === 'string' ? v : canTake(name, v) ? String(v) : '';
			}
			if (t === '' || !m.write(name, t)) throw new TypeError(at + 'Invalid type for property');
			return;
		}
		const t = coerced(name, values);
		if (t === null || !m.write(name, t)) throw new TypeError(at + 'Invalid type for property');
		const typed = values.map(valueOrString).filter(v => typeof v !== 'string');
		if (typed.length === values.length && typed.length === 1) {
			const v = asSet(name, typed[0]);
			const now = m.value(name);
			if (v && now) m.kept.set(name, { text: now, values: [v] });
		}
	}
}

const mapFor = (C, src) => {
	const o = Object.create(C.prototype);
	maps.set(o, src);
	return o;
};
// inlineSource is the source of element el's attributeStyleMap: its style
// attribute.
const inlineSource = (read, write) => ({
	kept: new Map(),
	size: () => read().size,
	entries: () => [...read()].map(([n, d]) => [n, d.sub ? null : d.value]),
	value: n => {
		const d = read().get(n);
		return d ? d.sub ? null : d.value : undefined;
	},
	shorthand: n => decl.shorthandValue(read(), n),
	write(name, t) {
		const m = read();
		if (name.startsWith('--')) m.set(name, { value: t, important: '', sub: '' });
		else {
			const e = decl.expanded(name, t, false);
			if (!e) return false;
			for (const [n, d] of e) m.set(n, d);
		}
		write(m);
		return true;
	},
	remove(name) {
		const m = read();
		let changed = false;
		for (const n of !name.startsWith('--') && decl.isShorthand(name) ? decl.longhands(name) : [name]) changed = m.delete(n) || changed;
		if (changed) write(m);
	},
	clear() {
		if (read().size) write(new Map());
	},
});
const attributeMaps = new WeakMap(), computedMaps = new WeakMap(), ruleMaps = new WeakMap();
const sortedNames = (a, b) => {
	const rank = n => n.startsWith('--') ? 2 : n.startsWith('-') ? 1 : 0;
	return rank(a) - rank(b) || (a < b ? -1 : a > b ? 1 : 0);
};
// computedNames is the properties element el has computed values of:
// Chrome's computable ones, then its custom properties.
const computedNames = el => [...(computable ??= computableProperties.split(' ')), ...decl.customProperties(el).sort(sortedNames)];
const computedSource = el => ({
	size: () => (computable ??= computableProperties.split(' ')).length + decl.customProperties(el).length,
	entries: () => computedNames(el).map(n => [n, decl.computedValue(el, n)]),
	value: n => {
		const v = decl.computedValue(el, n);
		return n.startsWith('--') && v === '' ? undefined : v;
	},
	shorthand: n => decl.computedValue(el, n),
});
shared.typedom = {
	unitValue, numericOf, parseNumeric, isNumeric, slots, made, CSSStyleValue, literalText, fmt, computedNames,
	attributeStyleMap(el) {
		let m = attributeMaps.get(el);
		if (!m) attributeMaps.set(el, m = mapFor(StylePropertyMap, inlineSource(() => decl.declarations(el), map => decl.setDeclarations(el, map))));
		return m;
	},
	computedStyleMap(el) {
		let m = computedMaps.get(el);
		if (!m) computedMaps.set(el, m = mapFor(StylePropertyMapReadOnly, computedSource(el)));
		return m;
	},
	// ruleStyleMap is the styleMap of a rule whose declarations read() and
	// write(map) give.
	ruleStyleMap(rule, read, write) {
		let m = ruleMaps.get(rule);
		if (!m) ruleMaps.set(rule, m = mapFor(StylePropertyMap, inlineSource(read, write)));
		return m;
	},
};

// The CSS namespace's factories, CSS.px(1) and the like.
const factories = {};
for (const name of ['number', 'percent', 'em', 'ex', 'ch', 'ic', 'rem', 'rex', 'rch', 'ric', 'lh', 'rlh', 'cap', 'rcap', 'vw', 'vh', 'vi', 'vb', 'vmin', 'vmax',
	'svw', 'svh', 'svi', 'svb', 'svmin', 'svmax', 'lvw', 'lvh', 'lvi', 'lvb', 'lvmin', 'lvmax', 'dvw', 'dvh', 'dvi', 'dvb', 'dvmin', 'dvmax',
	'cqw', 'cqh', 'cqi', 'cqb', 'cqmin', 'cqmax', 'cm', 'mm', 'Q', 'in', 'pt', 'pc', 'px', 'deg', 'grad', 'rad', 'turn', 's', 'ms', 'Hz', 'kHz',
	'dpi', 'dpcm', 'dppx', 'x', 'fr']) {
	const u = name.toLowerCase();
	factories[name] = { [name](value) {
		needs(`'${name}' on 'CSS'`, 1, arguments.length);
		return unitValue(finite(value, name, 'CSS'), u);
	} }[name];
}

return {
	CSSStyleValue, CSSNumericValue, CSSUnitValue, CSSMathValue, CSSMathSum, CSSMathProduct, CSSMathNegate, CSSMathInvert,
	CSSMathMin, CSSMathMax, CSSMathClamp, CSSNumericArray, CSSKeywordValue, CSSUnparsedValue, CSSVariableReferenceValue, CSSImageValue,
	CSSPositionValue, CSSTransformValue, CSSTransformComponent, CSSTranslate, CSSRotate, CSSScale, CSSSkew, CSSSkewX, CSSSkewY,
	CSSPerspective, CSSMatrixComponent, StylePropertyMapReadOnly, StylePropertyMap, factories,
};
})
