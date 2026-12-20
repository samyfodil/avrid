// The SVG DOM's typed values, as Chrome has them: lengths, angles,
// numbers, points, rects, matrices, transforms, preserveAspectRatio and
// their lists; the animated attributes of SVG elements that hold them,
// read from and written back to the attributes as Chrome reads and writes
// them; and the other members of the SVG element interfaces the prelude
// makes, which it sends here.
(function (web, g, api, shared) {
'use strict';
const { DOMException, ref, wrap } = api;
const h = api.host;

const fr = Math.fround;
const illegal = name => { throw new TypeError(`Failed to construct '${name}': Illegal constructor`); };
const onSet = (prop, on) => `Failed to set the '${prop}' property on '${on}': `;
const onCall = (op, on) => `Failed to execute '${op}' on '${on}': `;
const needs = (op, on, n, got) => {
	if (got < n) throw new TypeError(onCall(op, on) + `${n} argument${n > 1 ? 's' : ''} required, but only ${got} present.`);
};
// float and double are v as WebIDL converts a float or a double, which
// must be finite; where says what was being done.
const float = (v, where) => {
	v = +v;
	if (!Number.isFinite(v)) throw new TypeError(where + 'The provided float value is non-finite.');
	return fr(v);
};
const double = (v, where) => {
	v = +v;
	if (!Number.isFinite(v)) throw new TypeError(where + 'The provided double value is non-finite.');
	return v;
};
const ushort = v => {
	v = Math.trunc(+v);
	return Number.isFinite(v) ? ((v % 65536) + 65536) % 65536 : 0;
};
const readOnly = where => new DOMException(where + 'This object is read-only.', 'NoModificationAllowedError');
const notOf = (where, n, type) => new TypeError(where + `parameter ${n} is not of type '${type}'.`);

// num is number v as Chrome writes a number into an SVG attribute: six
// significant digits without trailing zeros; cssNum as CSS serializes
// one, the exponent of at least two digits.
const num = v => {
	if (v === 0) return Object.is(v, -0) ? '-0' : '0';
	let s = v.toPrecision(6), e = '';
	const i = s.indexOf('e');
	if (i >= 0) {
		e = s.slice(i);
		s = s.slice(0, i);
	}
	if (s.includes('.')) s = s.replace(/\.?0+$/, '');
	return s + e;
};
const cssNum = v => num(v).replace(/e([+-])(\d)$/, 'e$10$2');

// ── parsing ─────────────────────────────────────────────────────────────

const FLT_MAX = 3.4028234663852886e38;
const isSpace = c => c === 32 || c === 9 || c === 10 || c === 13 || c === 12;
const isDigit = c => c >= 48 && c <= 57;
const skipSpaces = (s, i) => {
	while (i < s.length && isSpace(s.charCodeAt(i))) i++;
	return i;
};
// skipDelim skips the spaces and the one comma that may follow a number
// at s[i].
const skipDelim = (s, i, delim = ',') => {
	if (i < s.length && !isSpace(s.charCodeAt(i)) && s[i] !== delim) return i;
	i = skipSpaces(s, i);
	if (s[i] === delim) i = skipSpaces(s, i + 1);
	return i;
};
// parseNumber reads a number at s[i] as Chrome's SVG parser does, in
// float arithmetic, after spaces if lead, skipping the spaces and comma
// after it if trail: the number and where it ends, or null.
function parseNumber(s, i, lead = true, trail = true) {
	const n = s.length;
	if (lead) i = skipSpaces(s, i);
	let j = i, sign = 1;
	if (s[j] === '+') j++;
	else if (s[j] === '-') {
		j++;
		sign = -1;
	}
	if (j >= n || (!isDigit(s.charCodeAt(j)) && s[j] !== '.')) return null;
	let k = j;
	while (k < n && isDigit(s.charCodeAt(k))) k++;
	let integer = 0;
	if (k > j) {
		let mul = 1;
		for (let x = k; x > j; x--) {
			integer = fr(integer + fr(mul * (s.charCodeAt(x - 1) - 48)));
			mul = fr(mul * 10);
		}
		if (!(integer <= FLT_MAX)) return null;
		j = k;
	}
	let decimal = 0;
	if (s[j] === '.') {
		j++;
		if (j >= n || !isDigit(s.charCodeAt(j))) return null;
		let frac = 1;
		for (; j < n && isDigit(s.charCodeAt(j)); j++) {
			frac = fr(frac * fr(0.1));
			decimal = fr(decimal + fr((s.charCodeAt(j) - 48) * frac));
		}
	}
	let number = fr(fr(integer + decimal) * sign);
	if (n - j > 1 && (s[j] === 'e' || s[j] === 'E') && s[j + 1] !== 'x' && s[j + 1] !== 'm') {
		j++;
		let neg = false;
		if (s[j] === '+') j++;
		else if (s[j] === '-') {
			j++;
			neg = true;
		}
		if (j >= n || !isDigit(s.charCodeAt(j))) return null;
		let exp = 0;
		for (; j < n && isDigit(s.charCodeAt(j)); j++) exp = fr(fr(exp * 10) + (s.charCodeAt(j) - 48));
		if (neg) exp = -exp;
		if (exp > 38) return null;
		if (exp) number = fr(number * fr(Math.pow(10, exp)));
	}
	if (!(Math.abs(number) <= FLT_MAX)) return null;
	return [number, trail ? skipDelim(s, j) : j];
}
// numberPair is s as a number and an optional second one, the second the
// first if missing, or null.
function numberPair(s) {
	if (s === '') return null;
	const a = parseNumber(s, 0);
	if (!a) return null;
	if (a[1] === s.length) return [a[0], a[0]];
	const b = parseNumber(s, a[1]);
	return b && b[1] === s.length ? [a[0], b[0]] : null;
}
// token is the run of s from i up to a space or delim.
const token = (s, i, delim) => {
	let j = i;
	while (j < s.length && s[j] !== delim && !isSpace(s.charCodeAt(j))) j++;
	return s.slice(i, j);
};

// ── lengths ─────────────────────────────────────────────────────────────

// A length is { v, u, calc }: v in unit u, '' for user units, '%' or a
// CSS length unit in lower case, '?' the unknown unit textLength starts
// with; or with u 'calc' a math function, calc its text.
const absolute = { '': 1, px: 1, cm: 96 / 2.54, mm: 96 / 25.4, q: 96 / 101.6, in: 96, pt: 4 / 3, pc: 16 };
const cssLengthUnits = new Set(('px cm mm q in pt pc em ex ch ic rem rex rch ric lh rlh cap rcap vw vh vi vb vmin vmax svw svh svi svb ' +
	'svmin svmax lvw lvh lvi lvb lvmin lvmax dvw dvh dvi dvb dvmin dvmax cqw cqh cqi cqb cqmin cqmax').split(' '));
const lengthTypes = ['?', '', '%', 'em', 'ex', 'px', 'cm', 'mm', 'in', 'pt', 'pc'];
const cssSpace = /^[ \t\n\r\f]+|[ \t\n\r\f]+$/g;
// parseLength is s as an SVG length attribute, which CSS parses, or null.
function parseLength(s) {
	const t = s.replace(cssSpace, '');
	const m = /^([+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:[eE][+-]?\d+)?)(%|[a-zA-Z]+)?$/.exec(t);
	if (m) {
		const u = (m[2] ?? '').toLowerCase();
		if (u && u !== '%' && !cssLengthUnits.has(u)) return null;
		return { v: +m[1], u, calc: null };
	}
	if (!/^(?:calc|min|max|clamp)\(/i.test(t)) return null;
	const text = h.mathText(t);
	if (!text || !mathTerms(text)) return null;
	return { v: 0, u: 'calc', calc: text };
}
// mathTerms are the terms of a sum calc() Chrome wrote, as [v, unit]
// pairs, or null if it holds more than a sum of lengths, percentages and
// numbers.
function mathTerms(text) {
	const m = /^calc\((.*)\)$/.exec(text);
	const body = m ? m[1] : text;
	const out = [];
	for (const part of body.split(/ (?=[+-] )/)) {
		const t = /^(?:([+-]) )?([+-]?(?:\d+(?:\.\d+)?|\.\d+)(?:e[+-]?\d+)?)(%|[a-z]+)?$/i.exec(part.trim());
		if (!t) return null;
		const u = (t[3] ?? '').toLowerCase();
		if (u && u !== '%' && !cssLengthUnits.has(u)) return null;
		out.push([(t[1] === '-' ? -1 : 1) * +t[2], u]);
	}
	return out;
}
const lengthText = l => l.u === 'calc' ? l.calc : cssNum(l.v) + (l.u === '?' ? '' : l.u);
const lengthType = l => {
	const i = lengthTypes.indexOf(l.u);
	return l.u === '?' || i < 0 ? 0 : i;
};
const relative = u => u !== 'calc' && !(u in absolute) && u !== '?' || u === 'calc';
const unresolvable = where => new DOMException(where + 'Could not resolve relative length.', 'NotSupportedError');
const connected = el => !!el && el.isConnected;

const svgNS = 'http://www.w3.org/2000/svg';
const isSVG = (el, name) => el && el.namespaceURI === svgNS && (name === undefined || el.localName === name);
const parentOf = el => el.parentNode instanceof g.Element ? el.parentNode : el.parentNode?.host ?? null;
// outermost reports whether svg element el is the root of its fragment,
// its parent no SVG element.
const outermost = el => !isSVG(parentOf(el) ?? undefined);
// viewport is the width and height of the viewport the percentages of
// element el's lengths are of.
function viewport(el) {
	if ((el.localName.startsWith('fe') || el.localName === 'textPath') && el.namespaceURI === svgNS) return [0, 0];
	let v = null;
	for (let a = parentOf(el); a; a = parentOf(a))
		if (isSVG(a, 'svg')) {
			v = a;
			break;
		}
	if (!v) return isSVG(el, 'svg') ? boxSize(el) : [0, 0];
	const vb = parseRect(v.getAttribute('viewBox'));
	if (vb && vb.w >= 0 && vb.h >= 0) return [vb.w, vb.h];
	if (outermost(v)) return boxSize(v);
	const at = (name, mode) => {
		const l = parseLength(v.getAttribute(name) ?? '') ?? { v: 100, u: '%' };
		return toUser(l, v, mode);
	};
	return [at('width', 'w'), at('height', 'h')];
}
// contentBox is the position in the viewport and the size of element
// el's content box, or null if it has no box.
function contentBox(el) {
	const b = h.layoutBounds(ref(el));
	if (!b) return null;
	const cs = g.getComputedStyle(el), px = k => parseFloat(cs[k]) || 0;
	const l = px('borderLeftWidth') + px('paddingLeft'), t = px('borderTopWidth') + px('paddingTop');
	const r = el.getBoundingClientRect();
	return [r.left + l, r.top + t, Math.max(b[2] - l - px('borderRightWidth') - px('paddingRight'), 0),
		Math.max(b[3] - t - px('borderBottomWidth') - px('paddingBottom'), 0)];
}
const boxSize = el => {
	const b = contentBox(el);
	return b ? [b[2], b[3]] : [0, 0];
};
// percentBase is what 100% is in length mode mode, w, h or o, for el.
function percentBase(el, mode) {
	const [w, ht] = viewport(el);
	if (mode === 'w') return w;
	if (mode === 'h') return ht;
	return Math.sqrt((w * w + ht * ht) / 2);
}
// unitPx is the size of unit u for el, 0 if it has none.
function unitPx(el, u, mode) {
	if (u in absolute) return absolute[u];
	if (u === '%') return percentBase(el, mode) / 100;
	if (u === '?' || !el) return 0;
	return h.unitPx(ref(el), u) ?? 0;
}
// toUser is length l in user units for el.
function toUser(l, el, mode) {
	if (l.u === 'calc') {
		let sum = 0;
		for (const [v, u] of mathTerms(l.calc)) sum += v * unitPx(el, u, mode);
		return fr(sum);
	}
	return fr(fr(l.v) * unitPx(el, l.u, mode));
}
// fromUser is user units v in unit u for el.
function fromUser(v, el, u, mode) {
	const k = unitPx(el, u, mode);
	return k ? fr(v / k) : 0;
}
const lengthMode = k => /^(y|cy|y1|y2|fy|dy|refY|height|markerHeight|ry)$/.test(k) ? 'h' : k === 'r' || k === 'fr' ? 'o' : 'w';

// ── tear-offs ───────────────────────────────────────────────────────────

// A tear-off is an object scripts hold for a value: what it is of, its
// binding, the animated attribute whose value it is part of, to write
// back to, if any, and whether it is an animVal, which scripts may not
// change.
const tears = new WeakMap();
const tear = (C, rec, bind = null, ro = false) => {
	const o = Object.create(C.prototype);
	tears.set(o, { rec, bind, ro });
	return o;
};
const stateOf = (o, C) => {
	const s = tears.get(o);
	if (!s || !(o instanceof C)) throw new TypeError('Illegal invocation');
	s.bind?.sync();
	return s;
};
const writable = (s, where) => {
	if (s.ro) throw readOnly(where);
};
const commit = s => s.bind?.commit();
const contextOf = s => s.bind?.el ?? null;

class SVGLength {
	constructor() { illegal('SVGLength'); }
	get unitType() { return lengthType(stateOf(this, SVGLength).rec); }
	get value() {
		const s = stateOf(this, SVGLength), el = contextOf(s);
		if (relative(s.rec.u) && !connected(el)) throw unresolvable(`Failed to read the 'value' property from 'SVGLength': `);
		return toUser(s.rec, el, s.rec.mode);
	}
	set value(v) {
		const where = onSet('value', 'SVGLength'), s = stateOf(this, SVGLength);
		v = float(v, where);
		writable(s, where);
		const l = s.rec;
		if (l.u === 'calc' || l.u.startsWith('cq')) Object.assign(l, { v, u: '', calc: null });
		else {
			const el = contextOf(s);
			if (relative(l.u) && !connected(el)) throw unresolvable(where);
			l.v = fromUser(v, el, l.u, l.mode);
		}
		commit(s);
	}
	get valueInSpecifiedUnits() {
		const l = stateOf(this, SVGLength).rec;
		return l.u === 'calc' ? 0 : fr(l.v);
	}
	set valueInSpecifiedUnits(v) {
		const where = onSet('valueInSpecifiedUnits', 'SVGLength'), s = stateOf(this, SVGLength);
		v = float(v, where);
		writable(s, where);
		if (s.rec.u === 'calc') Object.assign(s.rec, { v, u: '', calc: null });
		else s.rec.v = v;
		commit(s);
	}
	get valueAsString() { return lengthText(stateOf(this, SVGLength).rec); }
	set valueAsString(v) {
		const where = onSet('valueAsString', 'SVGLength'), s = stateOf(this, SVGLength);
		v = String(v);
		writable(s, where);
		const l = parseLength(v);
		if (!l) throw new DOMException(where + `The value provided ('${v}') is invalid.`, 'SyntaxError');
		Object.assign(s.rec, l);
		commit(s);
	}
	newValueSpecifiedUnits(unitType, value) {
		const where = onCall('newValueSpecifiedUnits', 'SVGLength'), s = stateOf(this, SVGLength);
		needs('newValueSpecifiedUnits', 'SVGLength', 2, arguments.length);
		unitType = ushort(unitType);
		value = float(value, where);
		writable(s, where);
		if (unitType < 1 || unitType > 10)
			throw new DOMException(where + `Cannot set value with unknown or invalid units (${unitType}).`, 'NotSupportedError');
		Object.assign(s.rec, { v: value, u: lengthTypes[unitType], calc: null });
		commit(s);
	}
	convertToSpecifiedUnits(unitType) {
		const where = onCall('convertToSpecifiedUnits', 'SVGLength'), s = stateOf(this, SVGLength);
		needs('convertToSpecifiedUnits', 'SVGLength', 1, arguments.length);
		unitType = ushort(unitType);
		writable(s, where);
		if (unitType < 1 || unitType > 10)
			throw new DOMException(where + `Cannot convert to unknown or invalid units (${unitType}).`, 'NotSupportedError');
		const u = lengthTypes[unitType], el = contextOf(s);
		if ((relative(s.rec.u) || relative(u)) && !connected(el)) throw unresolvable(where);
		const user = toUser(s.rec, el, s.rec.mode);
		Object.assign(s.rec, { v: fromUser(user, el, u, s.rec.mode), u, calc: null });
		commit(s);
	}
}
consts(SVGLength, 'SVG_LENGTHTYPE_', 'UNKNOWN NUMBER PERCENTAGE EMS EXS PX CM MM IN PT PC');

// An angle is { u, v, orient }: v in unit u, 1 unspecified, 2 deg, 3 rad,
// 4 grad or 5 turn, which scripts see as unknown, and orient the marker
// orientation it stands for, 1 auto, 2 the angle or 3 auto-start-reverse.
const angleUnits = ['', '', 'deg', 'rad', 'grad', 'turn'];
const toDeg = [0, 1, 1, 180 / Math.PI, 0.9, 360];
const angleValue = a => fr(a.v * toDeg[a.u]);
const angleText = a => num(a.v) + angleUnits[a.u];
function parseAngle(s, a) {
	if (s === '') return Object.assign(a, { u: 1, v: 0, orient: 2 });
	if (s === 'auto' || s === 'auto-start-reverse') return Object.assign(a, { u: 1, v: 0, orient: s === 'auto' ? 1 : 3 });
	const n = parseNumber(s, 0, true, false);
	if (!n) return null;
	let i = n[1], u = 0;
	if (i === s.length) u = 1;
	else if (isSpace(s.charCodeAt(i))) {
		u = 1;
		i++;
	} else
		for (const [name, t] of [['deg', 2], ['rad', 3], ['grad', 4], ['turn', 5]])
			if (s.startsWith(name, i)) {
				u = t;
				i += name.length;
				break;
			}
	if (!u || skipSpaces(s, i) < s.length) return null;
	return Object.assign(a, { u, v: n[0], orient: 2 });
}
class SVGAngle {
	constructor() { illegal('SVGAngle'); }
	get unitType() {
		const a = stateOf(this, SVGAngle).rec;
		return a.u <= 4 ? a.u : 0;
	}
	get value() { return angleValue(stateOf(this, SVGAngle).rec); }
	set value(v) {
		const where = onSet('value', 'SVGAngle'), s = stateOf(this, SVGAngle);
		v = float(v, where);
		writable(s, where);
		Object.assign(s.rec, { v: fr(s.rec.u <= 2 ? v : v / toDeg[s.rec.u]), orient: 2 });
		commit(s);
	}
	get valueInSpecifiedUnits() { return fr(stateOf(this, SVGAngle).rec.v); }
	set valueInSpecifiedUnits(v) {
		const where = onSet('valueInSpecifiedUnits', 'SVGAngle'), s = stateOf(this, SVGAngle);
		v = float(v, where);
		writable(s, where);
		s.rec.v = v;
		commit(s);
	}
	get valueAsString() {
		const a = stateOf(this, SVGAngle).rec;
		return a.u <= 4 ? angleText(a) : '0';
	}
	set valueAsString(v) {
		const where = onSet('valueAsString', 'SVGAngle'), s = stateOf(this, SVGAngle);
		v = String(v);
		writable(s, where);
		const a = parseAngle(v, { ...s.rec });
		if (!a || a.u > 4) throw new DOMException(where + `The value provided ('${v}') is invalid.`, 'SyntaxError');
		Object.assign(s.rec, a);
		commit(s);
	}
	newValueSpecifiedUnits(unitType, value) {
		const where = onCall('newValueSpecifiedUnits', 'SVGAngle'), s = stateOf(this, SVGAngle);
		needs('newValueSpecifiedUnits', 'SVGAngle', 2, arguments.length);
		unitType = ushort(unitType);
		value = float(value, where);
		writable(s, where);
		if (unitType < 1 || unitType > 4)
			throw new DOMException(where + `Cannot set value with unknown or invalid units (${unitType}).`, 'NotSupportedError');
		Object.assign(s.rec, { u: unitType, v: value, orient: 2 });
		commit(s);
	}
	convertToSpecifiedUnits(unitType) {
		const where = onCall('convertToSpecifiedUnits', 'SVGAngle'), s = stateOf(this, SVGAngle);
		needs('convertToSpecifiedUnits', 'SVGAngle', 1, arguments.length);
		unitType = ushort(unitType);
		writable(s, where);
		if (unitType < 1 || unitType > 4)
			throw new DOMException(where + `Cannot convert to unknown or invalid units (${unitType}).`, 'NotSupportedError');
		const a = s.rec;
		if (!(a.u <= 2 && unitType <= 2 && a.u === unitType)) Object.assign(a, { v: fr(angleValue(a) / toDeg[unitType]), u: unitType });
		a.orient = 2;
		commit(s);
	}
}
consts(SVGAngle, 'SVG_ANGLETYPE_', 'UNKNOWN UNSPECIFIED DEG RAD GRAD');

class SVGNumber {
	constructor() { illegal('SVGNumber'); }
	get value() { return stateOf(this, SVGNumber).rec.v; }
	set value(v) {
		const where = onSet('value', 'SVGNumber'), s = stateOf(this, SVGNumber);
		v = float(v, where);
		writable(s, where);
		s.rec.v = v;
		commit(s);
	}
}

// A point is { x, y }; currentTranslate's, of its svg element, commits
// nothing.
class SVGPoint {
	constructor() { illegal('SVGPoint'); }
	get x() { return stateOf(this, SVGPoint).rec.x; }
	set x(v) { setPoint(this, 'x', v); }
	get y() { return stateOf(this, SVGPoint).rec.y; }
	set y(v) { setPoint(this, 'y', v); }
	matrixTransform(matrix) {
		const where = onCall('matrixTransform', 'SVGPoint');
		needs('matrixTransform', 'SVGPoint', 1, arguments.length);
		if (!(matrix instanceof SVGMatrix) || !matrices.has(matrix)) throw notOf(where, 1, 'SVGMatrix');
		const p = stateOf(this, SVGPoint).rec, [a, b, c, d, e, f] = matrixOf(matrix);
		return tear(SVGPoint, { x: fr(a * p.x + c * p.y + e), y: fr(b * p.x + d * p.y + f) });
	}
}
function setPoint(o, k, v) {
	const where = onSet(k, 'SVGPoint'), s = stateOf(o, SVGPoint);
	v = float(v, where);
	writable(s, where);
	s.rec[k] = v;
	commit(s);
}

// A rect is { x, y, w, h }.
class SVGRect {
	constructor() { illegal('SVGRect'); }
	get x() { return stateOf(this, SVGRect).rec.x; }
	set x(v) { setRect(this, 'x', 'x', v); }
	get y() { return stateOf(this, SVGRect).rec.y; }
	set y(v) { setRect(this, 'y', 'y', v); }
	get width() { return stateOf(this, SVGRect).rec.w; }
	set width(v) { setRect(this, 'width', 'w', v); }
	get height() { return stateOf(this, SVGRect).rec.h; }
	set height(v) { setRect(this, 'height', 'h', v); }
}
function setRect(o, prop, k, v) {
	const where = onSet(prop, 'SVGRect'), s = stateOf(o, SVGRect);
	v = float(v, where);
	writable(s, where);
	s.rec[k] = v;
	commit(s);
}
// parseRect is s as a viewBox, or null if it is no valid one.
function parseRect(s) {
	if (s === null || s === '') return null;
	const v = [];
	let i = 0;
	for (let k = 0; k < 4; k++) {
		const n = parseNumber(s, i, true, k < 3);
		if (!n) return null;
		v.push(n[0]);
		i = n[1];
	}
	if (skipSpaces(s, i) < s.length) return null;
	return { x: v[0], y: v[1], w: v[2], h: v[3] };
}

// A preserveAspectRatio is { align, mos }.
const aligns = ['', 'none', 'xMinYMin', 'xMidYMin', 'xMaxYMin', 'xMinYMid', 'xMidYMid', 'xMaxYMid', 'xMinYMax', 'xMidYMax', 'xMaxYMax'];
function parsePAR(s) {
	let i = skipSpaces(s, 0);
	if (i >= s.length) return null;
	let align;
	if (s.startsWith('none', i)) {
		align = 1;
		i += 4;
	} else {
		align = aligns.indexOf(s.slice(i, i + 8));
		if (align < 2) return null;
		i += 8;
	}
	i = skipSpaces(s, i);
	let mos = 1;
	if (s.startsWith('meet', i)) i = skipSpaces(s, i + 4);
	else if (s.startsWith('slice', i)) {
		i = skipSpaces(s, i + 5);
		if (align !== 1) mos = 2;
	}
	return i < s.length ? null : { align, mos };
}
class SVGPreserveAspectRatio {
	constructor() { illegal('SVGPreserveAspectRatio'); }
	get align() { return stateOf(this, SVGPreserveAspectRatio).rec.align; }
	set align(v) {
		const where = onSet('align', 'SVGPreserveAspectRatio'), s = stateOf(this, SVGPreserveAspectRatio);
		v = ushort(v);
		writable(s, where);
		if (v < 1 || v > 10) throw new DOMException(where + 'The alignment provided is invalid.', 'NotSupportedError');
		s.rec.align = v;
		commit(s);
	}
	get meetOrSlice() { return stateOf(this, SVGPreserveAspectRatio).rec.mos; }
	set meetOrSlice(v) {
		const where = onSet('meetOrSlice', 'SVGPreserveAspectRatio'), s = stateOf(this, SVGPreserveAspectRatio);
		v = ushort(v);
		writable(s, where);
		if (v < 1 || v > 2) throw new DOMException(where + 'The meetOrSlice provided is invalid.', 'NotSupportedError');
		s.rec.mos = v;
		commit(s);
	}
}
consts(SVGPreserveAspectRatio, 'SVG_PRESERVEASPECTRATIO_', 'UNKNOWN NONE XMINYMIN XMIDYMIN XMAXYMIN XMINYMID XMIDYMID XMAXYMID XMINYMAX XMIDYMAX XMAXYMAX');
consts(SVGPreserveAspectRatio, 'SVG_MEETORSLICE_', 'UNKNOWN MEET SLICE');

// ── matrices and transforms ─────────────────────────────────────────────

// An affine matrix is [a, b, c, d, e, f]; these are AffineTransform's
// operations on one.
const mul = (m, n) => [m[0] * n[0] + m[2] * n[1], m[1] * n[0] + m[3] * n[1], m[0] * n[2] + m[2] * n[3], m[1] * n[2] + m[3] * n[3],
	m[0] * n[4] + m[2] * n[5] + m[4], m[1] * n[4] + m[3] * n[5] + m[5]];
const rad = deg => deg * Math.PI / 180;
const translated = (m, tx, ty) => [m[0], m[1], m[2], m[3], m[4] + tx * m[0] + ty * m[2], m[5] + tx * m[1] + ty * m[3]];
const scaled = (m, sx, sy) => [m[0] * sx, m[1] * sx, m[2] * sy, m[3] * sy, m[4], m[5]];
const rotated = (m, deg) => {
	const r = rad(deg), c = Math.cos(r), s = Math.sin(r);
	return mul(m, [c, s, -s, c, 0, 0]);
};
const skewedX = (m, deg) => mul(m, [1, 0, Math.tan(rad(deg)), 1, 0, 0]);
const skewedY = (m, deg) => mul(m, [1, Math.tan(rad(deg)), 0, 1, 0, 0]);
const identity = () => [1, 0, 0, 1, 0, 0];
const det = m => m[0] * m[3] - m[1] * m[2];
function inverted(m) {
	const d = det(m);
	if (m[0] === 1 && m[1] === 0 && m[2] === 0 && m[3] === 1) return [1, 0, 0, 1, -m[4], -m[5]];
	return [m[3] / d, -m[1] / d, -m[2] / d, m[0] / d, (m[2] * m[5] - m[3] * m[4]) / d, (m[1] * m[4] - m[0] * m[5]) / d];
}

// An SVGMatrix is a matrix of its own, or the live matrix of a transform
// tear-off, writes to which make it a matrix transform.
const matrices = new WeakMap();
const matrixOf = o => {
	const s = matrices.get(o);
	return s.t ? stateOf(s.t, SVGTransform).rec.m : s.m;
};
const newMatrix = m => {
	const o = Object.create(SVGMatrix.prototype);
	matrices.set(o, { m: m.slice() });
	return o;
};
class SVGMatrix {
	constructor() { illegal('SVGMatrix'); }
	translate(x, y) { return op(this, 'translate', 2, arguments, (m, a) => translated(m, a[0], a[1])); }
	scale(s) { return op(this, 'scale', 1, arguments, (m, a) => scaled(m, a[0], a[0])); }
	scaleNonUniform(sx, sy) { return op(this, 'scaleNonUniform', 2, arguments, (m, a) => scaled(m, a[0], a[1])); }
	rotate(angle) { return op(this, 'rotate', 1, arguments, (m, a) => rotated(m, a[0])); }
	rotateFromVector(x, y) {
		return op(this, 'rotateFromVector', 2, arguments, (m, a, where) => {
			if (!a[0] || !a[1]) throw new DOMException(where + 'Arguments cannot be zero.', 'InvalidAccessError');
			return rotated(m, Math.atan2(a[1], a[0]) * 180 / Math.PI);
		});
	}
	flipX() { return op(this, 'flipX', 0, arguments, m => scaled(m, -1, 1)); }
	flipY() { return op(this, 'flipY', 0, arguments, m => scaled(m, 1, -1)); }
	skewX(angle) { return op(this, 'skewX', 1, arguments, (m, a) => skewedX(m, a[0])); }
	skewY(angle) { return op(this, 'skewY', 1, arguments, (m, a) => skewedY(m, a[0])); }
	multiply(other) {
		const where = onCall('multiply', 'SVGMatrix');
		const m = matrixOfThis(this);
		needs('multiply', 'SVGMatrix', 1, arguments.length);
		if (!(other instanceof SVGMatrix) || !matrices.has(other)) throw notOf(where, 1, 'SVGMatrix');
		return newMatrix(mul(m, matrixOf(other)));
	}
	inverse() {
		const m = matrixOfThis(this), d = det(m);
		if (d === 0 || !Number.isFinite(d)) throw new DOMException(onCall('inverse', 'SVGMatrix') + 'The matrix is not invertible.', 'InvalidStateError');
		return newMatrix(inverted(m));
	}
}
const matrixOfThis = o => {
	if (!matrices.has(o)) throw new TypeError('Illegal invocation');
	return matrixOf(o);
};
function op(o, name, n, args, f) {
	const where = onCall(name, 'SVGMatrix'), m = matrixOfThis(o);
	needs(name, 'SVGMatrix', n, args.length);
	const a = [];
	for (let i = 0; i < n; i++) a.push(double(args[i], where));
	return newMatrix(f(m, a, where));
}
'abcdef'.split('').forEach((k, i) => Object.defineProperty(SVGMatrix.prototype, k, {
	configurable: true, enumerable: true,
	get: { [k]() { return matrixOfThis(this)[i]; } }[k],
	set: { [k](v) {
		const where = onSet(k, 'SVGMatrix');
		if (!matrices.has(this)) throw new TypeError('Illegal invocation');
		v = double(v, where);
		const s = matrices.get(this);
		if (s.t) {
			const ts = stateOf(s.t, SVGTransform);
			writable(ts, where);
			Object.assign(ts.rec, { type: 1, angle: 0 });
			ts.rec.m[i] = v;
			commit(ts);
		} else s.m[i] = v;
	} }[k],
}));
// A transform is { type, angle, cx, cy, m }: type 1 matrix, 2 translate,
// 3 scale, 4 rotate, 5 skewX or 6 skewY, the angle of a rotation or skew
// and the matrix.
const transformNames = ['', 'matrix', 'translate', 'scale', 'rotate', 'skewX', 'skewY'];
const newTransform = (type, args) => {
	switch (type) {
	case 1: return { type, angle: 0, m: args.slice() };
	case 2: return { type, angle: 0, m: [1, 0, 0, 1, args[0], args[1] ?? 0] };
	case 3: return { type, angle: 0, m: [args[0], 0, 0, args[1] ?? args[0], 0, 0] };
	case 4: {
		const [a, cx = 0, cy = 0] = args;
		return { type, angle: a, m: translated(rotated(translated(identity(), cx, cy), a), -cx, -cy) };
	}
	case 5: return { type, angle: args[0], m: skewedX(identity(), args[0]) };
	case 6: return { type, angle: args[0], m: skewedY(identity(), args[0]) };
	}
};
function transformText(t) {
	const m = t.m;
	let args;
	switch (t.type) {
	case 1: args = m; break;
	case 2: args = [m[4], m[5]]; break;
	case 3: args = [m[0], m[3]]; break;
	case 4: {
		args = [t.angle];
		const r = rad(t.angle), c = Math.cos(r), s = Math.sin(r);
		if (c !== 1) {
			const cx = fr((m[4] * (1 - c) - m[5] * s) / (1 - c) / 2), cy = fr((m[4] * s / (1 - c) + m[5]) / 2);
			if (cx || cy) args.push(cx, cy);
		}
		break;
	}
	default: args = [t.angle];
	}
	return transformNames[t.type] + '(' + args.map(num).join(' ') + ')';
}
const transformArity = [null, [6, 0], [1, 1], [1, 1], [1, 2], [1, 0], [1, 0]];
// parseTransforms is s as a transform list, or null.
function parseTransforms(s) {
	const out = [];
	let i = 0, delim = false;
	for (;;) {
		i = skipSpaces(s, i);
		if (i >= s.length) break;
		delim = false;
		const type = transformNames.findIndex((n, t) => t && s.startsWith(n, i));
		if (type < 1) return null;
		i = skipSpaces(s, i + transformNames[type].length);
		if (s[i] !== '(') return null;
		i++;
		const [req, opt] = transformArity[type], args = [];
		let trailing = false;
		while (args.length < req + opt) {
			const n = parseNumber(s, i, true, false);
			if (!n) break;
			i = n[1];
			args.push(n[0]);
			trailing = false;
			if (args.length === req + opt) break;
			i = skipSpaces(s, i);
			if (s[i] === ',') {
				i++;
				trailing = true;
			}
		}
		if (args.length !== req && args.length !== req + opt || trailing) return null;
		i = skipSpaces(s, i);
		if (s[i] !== ')') return null;
		i++;
		out.push(newTransform(type, args));
		i = skipSpaces(s, i);
		if (s[i] === ',') {
			i++;
			delim = true;
		}
	}
	return delim ? null : out;
}
class SVGTransform {
	constructor() { illegal('SVGTransform'); }
	get type() { return stateOf(this, SVGTransform).rec.type; }
	get matrix() {
		stateOf(this, SVGTransform);
		const o = Object.create(SVGMatrix.prototype);
		matrices.set(o, { t: this });
		return o;
	}
	get angle() { return stateOf(this, SVGTransform).rec.angle; }
	setMatrix(matrix) {
		const where = onCall('setMatrix', 'SVGTransform'), s = stateOf(this, SVGTransform);
		needs('setMatrix', 'SVGTransform', 1, arguments.length);
		if (!(matrix instanceof SVGMatrix) || !matrices.has(matrix)) throw notOf(where, 1, 'SVGMatrix');
		writable(s, where);
		Object.assign(s.rec, { type: 1, angle: 0, m: matrixOf(matrix).slice() });
		commit(s);
	}
	setTranslate(tx, ty) { setTransform(this, 'setTranslate', 2, arguments, a => newTransform(2, a)); }
	setScale(sx, sy) { setTransform(this, 'setScale', 2, arguments, a => newTransform(3, a)); }
	setRotate(angle, cx, cy) { setTransform(this, 'setRotate', 3, arguments, a => newTransform(4, a)); }
	setSkewX(angle) { setTransform(this, 'setSkewX', 1, arguments, a => newTransform(5, a)); }
	setSkewY(angle) { setTransform(this, 'setSkewY', 1, arguments, a => newTransform(6, a)); }
}
function setTransform(o, name, n, args, f) {
	const where = onCall(name, 'SVGTransform'), s = stateOf(o, SVGTransform);
	needs(name, 'SVGTransform', n, args.length);
	const a = [];
	for (let i = 0; i < n; i++) a.push(float(args[i], where));
	writable(s, where);
	Object.assign(s.rec, f(a));
	commit(s);
}
consts(SVGTransform, 'SVG_TRANSFORM_', 'UNKNOWN MATRIX TRANSLATE SCALE ROTATE SKEWX SKEWY');

// ── lists ───────────────────────────────────────────────────────────────

// A list's items are records of its kind, each with owner, the list it
// is in; a list tear-off is a proxy that also reads and replaces them by
// index.
const kinds = {
	SVGLengthList: { item: SVGLength, name: 'SVGLength', clone: l => ({ v: l.v, u: l.u, calc: l.calc, mode: l.mode }), text: lengthText },
	SVGNumberList: { item: SVGNumber, name: 'SVGNumber', clone: n => ({ v: n.v }), text: n => num(n.v) },
	SVGPointList: { item: SVGPoint, name: 'SVGPoint', clone: p => ({ x: p.x, y: p.y }), text: p => num(p.x) + ' ' + num(p.y) },
	SVGTransformList: { item: SVGTransform, name: 'SVGTransform', clone: t => ({ type: t.type, angle: t.angle, m: t.m.slice() }), text: transformText },
	SVGStringList: { item: null, name: 'DOMString' },
};
const isIndex = k => typeof k === 'string' && /^(0|[1-9]\d*)$/.test(k) && +k < 2 ** 32 - 1;
const listHandler = {
	get(t, k, r) {
		if (isIndex(k)) {
			const s = synced(t);
			return +k < s.rec.items.length ? itemOut(s, s.rec.items[+k]) : undefined;
		}
		return Reflect.get(t, k, r);
	},
	set(t, k, v, r) {
		if (!isIndex(k)) return Reflect.set(t, k, v, r);
		const s = synced(t), C = Object.getPrototypeOf(t).constructor;
		const where = `Failed to set an indexed property [${k}] on '${C.name}': `;
		replace(s, C.name, v, +k, where);
		return true;
	},
	has(t, k) { return isIndex(k) ? +k < synced(t).rec.items.length : Reflect.has(t, k); },
	ownKeys(t) { return [...synced(t).rec.items.keys()].map(String).concat(Reflect.ownKeys(t)); },
	getOwnPropertyDescriptor(t, k) {
		if (!isIndex(k)) return Reflect.getOwnPropertyDescriptor(t, k);
		const s = synced(t);
		if (+k >= s.rec.items.length) return undefined;
		return { value: itemOut(s, s.rec.items[+k]), writable: true, enumerable: true, configurable: true };
	},
	defineProperty(t, k, d) { return isIndex(k) ? false : Reflect.defineProperty(t, k, d); },
	deleteProperty(t, k) { return isIndex(k) ? false : Reflect.deleteProperty(t, k); },
};
const newList = (C, rec, bind, ro) => {
	const t = Object.create(C.prototype), p = new Proxy(t, listHandler), s = { rec, bind, ro };
	tears.set(t, s);
	tears.set(p, s);
	return p;
};
const listState = (o, C) => {
	const s = tears.get(o);
	if (!s || !(o instanceof C)) throw new TypeError('Illegal invocation');
	s.bind?.sync();
	return s;
};
const synced = t => {
	const s = tears.get(t);
	s.bind?.sync();
	return s;
};
// itemOut is item i of list state s as scripts get it: a new tear-off,
// or the string.
const itemOut = (s, i) => {
	const k = kinds[s.rec.kind];
	return k.item ? tear(k.item, i, s.bind, s.ro) : i;
};
// itemIn is what list state s of type name takes in for item v: the
// item of a tear-off no other list or element holds, which joins it,
// else a copy.
function itemIn(s, name, v, where, n) {
	const k = kinds[name];
	if (!k.item) return String(v);
	if (!(v instanceof k.item) || !tears.has(v)) throw notOf(where, n, k.name);
	const t = tears.get(v);
	if (t.ro || t.rec.owner || t.bind) return Object.assign(k.clone(t.rec), { owner: s.rec });
	if (k.item === SVGLength && s.rec.mode) t.rec.mode = s.rec.mode;
	t.rec.owner = s.rec;
	t.bind = s.bind;
	return t.rec;
}
const exceeds = (name, i, n) => `The ${name} provided (${i}) is greater than ${i === n ? 'or equal to ' : ''}the maximum bound (${n}).`;
const outOfRange = (where, i, n) => new DOMException(where + exceeds('index', i, n), 'IndexSizeError');
function replace(s, name, v, i, where) {
	writable(s, where);
	const items = s.rec.items;
	if (i >= items.length) throw outOfRange(where, i, items.length);
	const item = itemIn(s, name, v, where, 2);
	if (typeof items[i] === 'object') items[i].owner = null;
	items[i] = item;
	commit(s);
	return itemOut(s, item);
}
function defineList(C) {
	const name = C.name;
	const where = op => onCall(op, name);
	Object.defineProperties(C.prototype, Object.getOwnPropertyDescriptors({
		get length() { return listState(this, C).rec.items.length; },
		get numberOfItems() { return listState(this, C).rec.items.length; },
		appendItem(newItem) {
			const s = listState(this, C);
			needs('appendItem', name, 1, arguments.length);
			writable(s, where('appendItem'));
			const item = itemIn(s, name, newItem, where('appendItem'), 1);
			s.rec.items.push(item);
			commit(s);
			return itemOut(s, item);
		},
		clear() {
			const s = listState(this, C);
			writable(s, where('clear'));
			detach(s.rec);
			s.rec.items = [];
			commit(s);
		},
		getItem(index) {
			const s = listState(this, C);
			needs('getItem', name, 1, arguments.length);
			index >>>= 0;
			if (index >= s.rec.items.length) throw outOfRange(where('getItem'), index, s.rec.items.length);
			return itemOut(s, s.rec.items[index]);
		},
		initialize(newItem) {
			const s = listState(this, C);
			needs('initialize', name, 1, arguments.length);
			writable(s, where('initialize'));
			const item = itemIn(s, name, newItem, where('initialize'), 1);
			detach(s.rec);
			s.rec.items = [item];
			commit(s);
			return itemOut(s, item);
		},
		insertItemBefore(newItem, index) {
			const s = listState(this, C);
			needs('insertItemBefore', name, 2, arguments.length);
			writable(s, where('insertItemBefore'));
			const item = itemIn(s, name, newItem, where('insertItemBefore'), 1);
			s.rec.items.splice(Math.min(index >>> 0, s.rec.items.length), 0, item);
			commit(s);
			return itemOut(s, item);
		},
		removeItem(index) {
			const s = listState(this, C);
			needs('removeItem', name, 1, arguments.length);
			writable(s, where('removeItem'));
			index >>>= 0;
			if (index >= s.rec.items.length) throw outOfRange(where('removeItem'), index, s.rec.items.length);
			const [item] = s.rec.items.splice(index, 1);
			commit(s);
			if (typeof item !== 'object') return item;
			item.owner = null;
			return tear(kinds[name].item, item);
		},
		replaceItem(newItem, index) {
			const s = listState(this, C);
			needs('replaceItem', name, 2, arguments.length);
			return replace(s, name, newItem, index >>> 0, where('replaceItem'));
		},
	}));
	Object.defineProperty(C.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });
}
const detach = list => {
	for (const i of list.items) if (typeof i === 'object') i.owner = null;
};
class SVGLengthList { constructor() { illegal('SVGLengthList'); } }
class SVGNumberList { constructor() { illegal('SVGNumberList'); } }
class SVGPointList { constructor() { illegal('SVGPointList'); } }
class SVGStringList { constructor() { illegal('SVGStringList'); } }
class SVGTransformList {
	constructor() { illegal('SVGTransformList'); }
	consolidate() {
		const s = listState(this, SVGTransformList);
		writable(s, onCall('consolidate', 'SVGTransformList'));
		const items = s.rec.items;
		if (!items.length) return null;
		const t = { type: 1, angle: 0, m: items.reduce((m, t) => mul(m, t.m), identity()), owner: s.rec };
		detach(s.rec);
		s.rec.items = [t];
		return itemOut(s, t);
	}
	createSVGTransformFromMatrix(matrix) {
		listState(this, SVGTransformList);
		return fromMatrix(matrix, 'SVGTransformList', arguments.length);
	}
}
for (const C of [SVGLengthList, SVGNumberList, SVGPointList, SVGStringList, SVGTransformList]) defineList(C);
function fromMatrix(matrix, on, n) {
	const where = onCall('createSVGTransformFromMatrix', on);
	needs('createSVGTransformFromMatrix', on, 1, n);
	if (!(matrix instanceof SVGMatrix) || !matrices.has(matrix)) throw notOf(where, 1, 'SVGMatrix');
	return tear(SVGTransform, { type: 1, angle: 0, m: matrixOf(matrix).slice() });
}

// parseList parses s into the items of a list of kind name, as many as
// parse before an error.
function parseList(name, s, mode, delim) {
	const out = [];
	if (s === null || s === '') return out;
	switch (name) {
	case 'SVGLengthList':
		for (let i = 0; i < s.length; i = skipDelim(s, i)) {
			const t = token(s, i, ',');
			if (!t) break;
			const l = parseLength(t);
			if (!l) break;
			out.push({ ...l, mode });
			i += t.length;
		}
		break;
	case 'SVGNumberList':
		for (let i = 0; i < s.length;) {
			const n = parseNumber(s, i);
			if (!n) break;
			out.push({ v: n[0] });
			i = n[1];
		}
		break;
	case 'SVGPointList': {
		let i = skipSpaces(s, 0);
		while (i < s.length) {
			const x = parseNumber(s, i), y = x && parseNumber(s, x[1], true, false);
			if (!y) break;
			out.push({ x: x[0], y: y[0] });
			i = skipSpaces(s, y[1]);
			if (s[i] === ',') i = skipSpaces(s, i + 1);
		}
		break;
	}
	case 'SVGTransformList':
		return parseTransforms(s) ?? [];
	case 'SVGStringList':
		for (let i = 0; i < s.length;) {
			const t = token(s, i, delim);
			if (!t) break;
			out.push(t);
			i = skipDelim(s, i + t.length, delim);
		}
		return out;
	}
	return out;
}

// ── animated attributes ─────────────────────────────────────────────────

// A binding is an animated attribute of an element: the value its base
// value holds, parsed again when the attribute is no longer the text it
// was last parsed from or written as, seen.
const bindings = new WeakMap();
const xlink = 'http://www.w3.org/1999/xlink';
const attrOf = { className: 'class', in1: 'in', animatedPoints: 'points', stdDeviationX: 'stdDeviation', stdDeviationY: 'stdDeviation',
	baseFrequencyX: 'baseFrequency', baseFrequencyY: 'baseFrequency', kernelUnitLengthX: 'kernelUnitLength',
	kernelUnitLengthY: 'kernelUnitLength', radiusX: 'radius', radiusY: 'radius', orderX: 'order', orderY: 'order', orientType: 'orient',
	orientAngle: 'orient' };
const pairs = new Set(['stdDeviation', 'baseFrequency', 'kernelUnitLength', 'radius', 'order']);
const setAttr = g.Element.prototype.setAttribute, removeAttr = g.Element.prototype.removeAttribute, getAttrNS = g.Element.prototype.getAttributeNS;

class Binding {
	constructor(el, attr, kind, init, extra) {
		Object.assign(this, { el, attr, kind, init, seen: undefined }, extra);
		this.base = this.fresh();
	}
	read() {
		const v = getAttrNS.call(this.el, null, this.attr);
		return v === null && this.attr === 'href' ? getAttrNS.call(this.el, xlink, 'href') : v;
	}
	fresh() {
		switch (this.kind) {
		case 'L': return { ...this.init, mode: this.mode };
		case 'A': return { u: 1, v: 0, orient: 2 };
		case 'R': return { x: 0, y: 0, w: 0, h: 0 };
		case 'P': return { align: 6, mos: 1 };
		case 'N2': case 'I2': return { x: this.init, y: this.init };
		case 'list': return { kind: this.list, items: [], mode: this.mode };
		default: return { v: this.init };
		}
	}
	// sync parses the attribute into the base value if it changed.
	sync() {
		const s = this.read();
		if (s === this.seen) return this.base;
		this.seen = s;
		const b = this.base;
		const reset = () => Object.assign(b, this.fresh());
		switch (this.kind) {
		case 'L': {
			const l = s === null ? null : parseLength(s);
			if (l) Object.assign(b, l);
			else if (s !== null && this.init.u === '?') Object.assign(b, { v: 0, u: '', calc: null });
			else reset();
			break;
		}
		case 'N': {
			if (s === null || s === '' && !this.percent) b.v = s === null ? this.init : 0;
			else {
				const n = parseNumber(s, 0);
				let v = n?.[0], i = n?.[1];
				if (n && this.percent) {
					i = n[1];
					const m = parseNumber(s, 0, true, false);
					v = m[0];
					i = m[1];
					if (s[i] === '%') {
						v = fr(v / 100);
						i++;
					}
					i = skipSpaces(s, i);
				}
				b.v = n && i === s.length ? v : this.init;
			}
			break;
		}
		case 'N2': case 'I2': {
			const p = s === null ? null : numberPair(s);
			if (!p || this.kind === 'I2' && this.attr === 'order' && (Math.trunc(p[0]) < 1 || Math.trunc(p[1]) < 1)) reset();
			else if (this.kind === 'I2') Object.assign(b, { x: clampInt(p[0]), y: clampInt(p[1]) });
			else Object.assign(b, { x: p[0], y: p[1] });
			break;
		}
		case 'I': {
			const t = s?.replace(/^[ \t\n\f\r]+|[ \t\n\f\r]+$/g, '');
			if (s === null) b.v = this.init;
			else if (s === '') b.v = 0;
			else b.v = /^[+-]?\d+$/.test(t) && Math.abs(+t) <= 2147483647 ? +t : this.init;
			break;
		}
		case 'B':
			b.v = s === 'true' ? true : s === 'false' ? false : this.init;
			break;
		case 'E': {
			const i = s === null ? -1 : this.names.indexOf(s);
			b.v = i < 0 ? this.init : i + 1;
			break;
		}
		case 'A':
			if (s === null || !parseAngle(s, b)) reset();
			break;
		case 'R': {
			const r = parseRect(s);
			Object.assign(b, r ?? { x: 0, y: 0, w: 0, h: 0 });
			break;
		}
		case 'P':
			Object.assign(b, (s !== null && s !== '' && parsePAR(s)) || { align: 6, mos: 1 });
			break;
		case 'list':
			detach(b);
			b.items = parseList(this.list, s, this.mode, this.delim).map(i => typeof i === 'object' ? Object.assign(i, { owner: b }) : i);
			break;
		}
		return b;
	}
	text() {
		const b = this.base;
		switch (this.kind) {
		case 'L': return lengthText(b);
		case 'N': return num(b.v);
		case 'I': return String(b.v);
		case 'B': return String(b.v);
		case 'E': return this.names[b.v - 1] ?? '';
		case 'A': return b.orient === 1 ? 'auto' : b.orient === 3 ? 'auto-start-reverse' : angleText(b);
		case 'R': return [b.x, b.y, b.w, b.h].map(num).join(' ');
		case 'P': return aligns[b.align] + (b.mos === 2 ? ' slice' : ' meet');
		case 'N2': case 'I2': return b.x === b.y ? num(b.x) : num(b.x) + ' ' + num(b.y);
		case 'list': {
			if (!b.items.length) return null;
			const k = kinds[this.list];
			return b.items.map(i => k.text ? k.text(i) : i).join(this.delim === ',' ? ',' : ' ');
		}
		}
	}
	// commit writes the base value back to the attribute.
	commit() {
		const t = this.text();
		this.seen = t;
		if (t === null) removeAttr.call(this.el, this.attr);
		else setAttr.call(this.el, this.attr, t);
	}
}
const clampInt = v => Math.max(-2147483648, Math.min(2147483647, Math.trunc(v)));

// The initial values of animated attributes, by interface and member or
// member alone, where not zero.
const lengthInits = {
	'SVG.width': '100%', 'SVG.height': '100%', 'LinearGradient.x2': '100%', 'LinearGradient.x1': '0%', 'LinearGradient.y1': '0%',
	'LinearGradient.y2': '0%', 'RadialGradient.cx': '50%', 'RadialGradient.cy': '50%', 'RadialGradient.r': '50%',
	'RadialGradient.fx': '50%', 'RadialGradient.fy': '50%', 'RadialGradient.fr': '0%', 'Marker.markerWidth': '3',
	'Marker.markerHeight': '3', 'Mask.x': '-10%', 'Mask.y': '-10%', 'Mask.width': '120%', 'Mask.height': '120%', 'Filter.x': '-10%',
	'Filter.y': '-10%', 'Filter.width': '120%', 'Filter.height': '120%',
};
const numberInits = { divisor: 1, surfaceScale: 1, diffuseConstant: 1, specularConstant: 1, specularExponent: 1, slope: 1, amplitude: 1,
	exponent: 1, 'FEDropShadow.dx': 2, 'FEDropShadow.dy': 2, 'FEDropShadow.stdDeviation': 2, order: 3, numOctaves: 1 };
const units = ['userSpaceOnUse', 'objectBoundingBox'];
const enums = {
	gradientUnits: [units, 2], patternUnits: [units, 2], patternContentUnits: [units, 1], maskUnits: [units, 2], maskContentUnits: [units, 1],
	clipPathUnits: [units, 1], filterUnits: [units, 2], primitiveUnits: [units, 1], markerUnits: [['userSpaceOnUse', 'strokeWidth'], 2],
	spreadMethod: [['pad', 'reflect', 'repeat'], 1], lengthAdjust: [['spacing', 'spacingAndGlyphs'], 1], method: [['align', 'stretch'], 1],
	spacing: [['auto', 'exact'], 2],
	mode: [['normal', 'multiply', 'screen', 'darken', 'lighten', 'overlay', 'color-dodge', 'color-burn', 'hard-light', 'soft-light', 'difference',
		'exclusion', 'hue', 'saturation', 'color', 'luminosity'], 1],
	'FEColorMatrix.type': [['matrix', 'saturate', 'hueRotate', 'luminanceToAlpha'], 1],
	'ComponentTransferFunction.type': [['identity', 'table', 'discrete', 'linear', 'gamma'], 1],
	'FETurbulence.type': [['fractalNoise', 'turbulence'], 2], 'FEComposite.operator': [['over', 'in', 'out', 'atop', 'xor', 'arithmetic', 'lighter'], 1, 6],
	'FEMorphology.operator': [['erode', 'dilate'], 1], edgeMode: [['duplicate', 'wrap', 'none'], 1], xChannelSelector: [['R', 'G', 'B', 'A'], 4],
	yChannelSelector: [['R', 'G', 'B', 'A'], 4], stitchTiles: [['stitch', 'noStitch'], 2],
};
const listOf = { LL: 'SVGLengthList', NL: 'SVGNumberList', T: 'SVGTransformList', PL: 'SVGPointList', SL: 'SVGStringList' };

// binding is the binding of element el's member k, of SVG interface
// iface, of kind kind.
function binding(el, iface, k, kind) {
	const attr = attrOf[k] ?? k;
	let m = bindings.get(el);
	if (!m) bindings.set(el, m = new Map());
	let b = m.get(attr);
	if (b) return b;
	const at = (table, key = k) => table[`${iface}.${key}`] ?? table[key];
	const mode = lengthMode(k);
	switch (kind) {
	case 'L': {
		let init = at(lengthInits) ?? (iface.startsWith('FE') ? { x: '0%', y: '0%', width: '100%', height: '100%' }[k] : undefined);
		init = iface === 'TextContent' && k === 'textLength' ? { v: 0, u: '?', calc: null } : parseLength(init ?? '0');
		b = new Binding(el, attr, 'L', init, { mode });
		break;
	}
	case 'N':
		b = pairs.has(attr) ? new Binding(el, attr, 'N2', at(numberInits, attr) ?? 0) :
			new Binding(el, attr, 'N', at(numberInits) ?? 0, { percent: iface === 'Stop' && k === 'offset' });
		break;
	case 'I':
		b = pairs.has(attr) ? new Binding(el, attr, 'I2', at(numberInits, attr) ?? 0) : new Binding(el, attr, 'I', at(numberInits) ?? 0);
		break;
	case 'B': b = new Binding(el, attr, 'B', false); break;
	case 'E':
		if (attr === 'orient') b = new Binding(el, attr, 'A', 0);
		else {
			const [names, init] = at(enums);
			b = new Binding(el, attr, 'E', init, { names });
		}
		break;
	case 'A': b = new Binding(el, attr, 'A', 0); break;
	case 'R': b = new Binding(el, attr, 'R', 0); break;
	case 'P': b = new Binding(el, attr, 'P', 0); break;
	default:
		b = new Binding(el, attr, 'list', null, { list: listOf[kind], mode, delim: k === 'systemLanguage' ? ',' : ' ' });
	}
	m.set(attr, b);
	return b;
}

// The animated values scripts get: each holds its binding and which part
// of its base value it is.
const anims = new WeakMap();
const animState = (o, C) => {
	const s = anims.get(o);
	if (!s || !(o instanceof C)) throw new TypeError('Illegal invocation');
	return s;
};
const valued = (A, ofBase) => {
	Object.defineProperties(A.prototype, Object.getOwnPropertyDescriptors({
		get baseVal() {
			const s = animState(this, A);
			s.b.sync();
			return s.base ??= ofBase(s, false);
		},
		get animVal() {
			const s = animState(this, A);
			s.b.sync();
			return s.anim ??= ofBase(s, true);
		},
	}));
	return A;
};
const valueTear = C => (s, ro) => tear(C, s.b.base, s.b, ro);
const listTear = C => (s, ro) => newList(C, s.b.base, s.b, ro);
class SVGAnimatedLength { constructor() { illegal('SVGAnimatedLength'); } }
valued(SVGAnimatedLength, valueTear(SVGLength));
class SVGAnimatedRect { constructor() { illegal('SVGAnimatedRect'); } }
valued(SVGAnimatedRect, valueTear(SVGRect));
class SVGAnimatedPreserveAspectRatio { constructor() { illegal('SVGAnimatedPreserveAspectRatio'); } }
valued(SVGAnimatedPreserveAspectRatio, valueTear(SVGPreserveAspectRatio));
class SVGAnimatedAngle { constructor() { illegal('SVGAnimatedAngle'); } }
valued(SVGAnimatedAngle, valueTear(SVGAngle));
class SVGAnimatedLengthList { constructor() { illegal('SVGAnimatedLengthList'); } }
valued(SVGAnimatedLengthList, listTear(SVGLengthList));
class SVGAnimatedNumberList { constructor() { illegal('SVGAnimatedNumberList'); } }
valued(SVGAnimatedNumberList, listTear(SVGNumberList));
class SVGAnimatedTransformList { constructor() { illegal('SVGAnimatedTransformList'); } }
valued(SVGAnimatedTransformList, listTear(SVGTransformList));

// The animated values of a number, integer, boolean, enumeration or
// string: get and set read and write their base value.
const primitive = (A, get, set) => {
	const name = A.name;
	Object.defineProperties(A.prototype, Object.getOwnPropertyDescriptors({
		get baseVal() { return get(animState(this, A)); },
		set baseVal(v) { set(animState(this, A), v, onSet('baseVal', name)); },
		get animVal() { return get(animState(this, A)); },
	}));
	return A;
};
const part = s => s.b.kind === 'N2' || s.b.kind === 'I2' ? s.part : 'v';
class SVGAnimatedNumber { constructor() { illegal('SVGAnimatedNumber'); } }
primitive(SVGAnimatedNumber, s => s.b.sync()[part(s)], (s, v, where) => {
	v = float(v, where);
	s.b.sync()[part(s)] = v;
	s.b.commit();
});
class SVGAnimatedInteger { constructor() { illegal('SVGAnimatedInteger'); } }
primitive(SVGAnimatedInteger, s => s.b.sync()[part(s)], (s, v) => {
	s.b.sync()[part(s)] = v | 0;
	s.b.commit();
});
class SVGAnimatedBoolean { constructor() { illegal('SVGAnimatedBoolean'); } }
primitive(SVGAnimatedBoolean, s => s.b.sync().v, (s, v) => {
	s.b.sync().v = !!v;
	s.b.commit();
});
class SVGAnimatedEnumeration { constructor() { illegal('SVGAnimatedEnumeration'); } }
primitive(SVGAnimatedEnumeration, s => {
	const b = s.b.sync();
	const v = s.b.kind === 'A' ? b.orient : b.v;
	return v > s.max ? 0 : v;
}, (s, v, where) => {
	v = ushort(v);
	if (v === 0) throw new TypeError(where + 'The enumeration value provided is 0, which is not settable.');
	if (v > s.max) throw new TypeError(where + `The enumeration value provided (${v}) is larger than the largest allowed value (${s.max}).`);
	const b = s.b.sync();
	if (s.b.kind === 'A') {
		if (v === 1) Object.assign(b, { u: 1, v: 0 });
		b.orient = v;
	} else b.v = v;
	s.b.commit();
});
class SVGAnimatedString {
	constructor() { illegal('SVGAnimatedString'); }
	get baseVal() { return animState(this, SVGAnimatedString).b.read() ?? ''; }
	set baseVal(v) {
		const b = animState(this, SVGAnimatedString).b;
		setAttr.call(b.el, b.attr, v);
	}
	get animVal() { return this.baseVal; }
}

const animatedClasses = { L: SVGAnimatedLength, LL: SVGAnimatedLengthList, N: SVGAnimatedNumber, NL: SVGAnimatedNumberList,
	I: SVGAnimatedInteger, E: SVGAnimatedEnumeration, B: SVGAnimatedBoolean, A: SVGAnimatedAngle, R: SVGAnimatedRect,
	P: SVGAnimatedPreserveAspectRatio, T: SVGAnimatedTransformList };
const animatedOf = new WeakMap();
// animated is element el's member k of kind kind, the same object each
// time.
function animated(el, iface, k, kind) {
	let m = animatedOf.get(el);
	if (!m) animatedOf.set(el, m = new Map());
	let o = m.get(k);
	if (o) return o;
	if (kind === 'S') {
		o = Object.create(SVGAnimatedString.prototype);
		anims.set(o, { b: { el, attr: attrOf[k] ?? k, read: Binding.prototype.read } });
	} else {
		const b = binding(el, iface, k, kind);
		if (kind === 'PL' || kind === 'SL') o = newList(kind === 'PL' ? SVGPointList : SVGStringList, b.base, b, k === 'animatedPoints');
		else {
			o = Object.create(animatedClasses[kind].prototype);
			anims.set(o, { b, part: /X$/.test(k) && b.kind.endsWith('2') ? 'x' : /Y$/.test(k) && b.kind.endsWith('2') ? 'y' : null,
				max: kind === 'E' ? (b.kind === 'A' ? 2 : (enums[`${iface}.${k}`] ?? enums[k])[2] ?? b.names.length) : 0 });
		}
	}
	m.set(k, o);
	return o;
}

// ── element members ─────────────────────────────────────────────────────

const states = new WeakMap();
const stateFor = el => {
	let s = states.get(el);
	if (!s) states.set(el, s = { scale: 1, translate: { x: 0, y: 0 }, paused: false, time: 0 });
	return s;
};
const viewportNames = ['svg', 'symbol', 'foreignObject', 'image'];
const isViewport = el => isSVG(el) && viewportNames.includes(el.localName);
const reflect = (attr, nullable) => ({
	get: el => el.getAttribute(attr) ?? (nullable ? null : ''),
	set: (el, v) => setAttr.call(el, attr, v),
});
const zoomAndPan = {
	get(el) {
		const s = stateFor(el), a = el.getAttribute('zoomAndPan');
		if (a !== s.zoomSeen) {
			s.zoomSeen = a;
			s.zoom = a === 'disable' ? 1 : a === 'magnify' ? 2 : s.zoom ?? 2;
		}
		return s.zoom;
	},
	set(el, v) {
		zoomAndPan.get(el);
		v = ushort(v);
		stateFor(el).zoom = v === 1 || v === 2 ? v : 0;
	},
};
// plain are the members that are no animated value, by interface and
// name.
const plain = {
	'Graphics.nearestViewportElement': { get(el) {
		for (let a = parentOf(el); a; a = parentOf(a)) if (isViewport(a)) return a;
		return null;
	} },
	'Graphics.farthestViewportElement': { get(el) {
		let far = null;
		for (let a = parentOf(el); a && isSVG(a); a = parentOf(a)) if (isViewport(a)) far = a;
		return far;
	} },
	'A.rel': reflect('rel'),
	'A.download': reflect('download'),
	'A.interestForElement': {
		get: el => wrap(h.attrElement(ref(el), 'interestfor')),
		set(el, v) {
			if (v !== null && v !== undefined && !(v instanceof g.Element))
				throw new TypeError(onSet('interestForElement', 'SVGAElement') + `Failed to convert value to 'Element'.`);
			h.setAttrElement(ref(el), 'interestfor', v ? ref(v) : 0);
		},
	},
	'Image.decoding': {
		get(el) {
			const v = (el.getAttribute('decoding') ?? '').toLowerCase();
			return v === 'sync' || v === 'async' ? v : 'auto';
		},
		set: (el, v) => setAttr.call(el, 'decoding', v),
	},
	'Image.crossOrigin': {
		get(el) {
			const v = el.getAttribute('crossorigin');
			return v === null ? null : v.toLowerCase() === 'use-credentials' ? 'use-credentials' : 'anonymous';
		},
		set: (el, v) => v === null ? removeAttr.call(el, 'crossorigin') : setAttr.call(el, 'crossorigin', v),
	},
	'Script.type': reflect('type'),
	'Script.async': { get: el => el.hasAttribute('async'), set: (el, v) => el.toggleAttribute('async', !!v) },
	'Style.type': reflect('type'),
	'Style.media': reflect('media'),
	'Style.title': reflect('title'),
	'Animation.targetElement': { get(el) {
		const href = el.getAttribute('href') ?? el.getAttributeNS(xlink, 'href');
		if (href === null) {
			const p = parentOf(el);
			return isSVG(p ?? undefined) ? p : null;
		}
		return href.startsWith('#') && el.isConnected ? el.getRootNode().getElementById?.(href.slice(1)) ?? null : null;
	} },
	'SVG.currentScale': {
		get: el => el.isConnected && outermost(el) ? stateFor(el).scale : 1,
		set(el, v) {
			v = float(v, onSet('currentScale', 'SVGSVGElement'));
			if (el.isConnected && outermost(el)) stateFor(el).scale = v;
		},
	},
	'SVG.currentTranslate': { get: el => tear(SVGPoint, stateFor(el).translate) },
	'SVG.zoomAndPan': zoomAndPan,
	'View.zoomAndPan': zoomAndPan,
};
// viewBoxTransform is the transform that fits viewport element el's
// viewBox into a viewport w by h as its preserveAspectRatio says.
function viewBoxTransform(el, w, ht) {
	const vb = parseRect(el.getAttribute('viewBox'));
	if (!vb || !(vb.w > 0) || !(vb.h > 0)) return identity();
	const par = parsePAR(el.getAttribute('preserveAspectRatio') ?? '') ?? { align: 6, mos: 1 };
	let sx = w / vb.w, sy = ht / vb.h;
	if (par.align !== 1) sx = sy = par.mos === 2 ? Math.max(sx, sy) : Math.min(sx, sy);
	let tx = -vb.x * sx, ty = -vb.y * sy;
	if (par.align !== 1) {
		const ax = (par.align - 2) % 3, ay = Math.floor((par.align - 2) / 3);
		tx += (w - vb.w * sx) * ax / 2;
		ty += (ht - vb.h * sy) * ay / 2;
	}
	return [sx, 0, 0, sy, tx, ty];
}
// localTransform is the transform from SVG element el's user space to
// its parent's, as getCTM and getScreenCTM multiply them.
function localTransform(el, screen) {
	if (isSVG(el, 'svg')) {
		const [w, ht] = viewportSize(el);
		const vbt = viewBoxTransform(el, w, ht);
		if (!outermost(el)) {
			const len = k => toUser(parseLength(el.getAttribute(k) ?? '') ?? { v: 0, u: '' }, el, lengthMode(k));
			return mul([1, 0, 0, 1, len('x'), len('y')], vbt);
		}
		if (!screen) return vbt;
		const b = contentBox(el);
		return b ? mul([1, 0, 0, 1, b[0], b[1]], vbt) : vbt;
	}
	const css = el.isConnected ? h.svgTransform(ref(el)) : null;
	if (css) return [...css];
	let m = identity();
	for (const t of parseTransforms(el.getAttribute('transform') ?? '') ?? []) m = mul(m, t.m);
	return m;
}
// viewportSize is the size of <svg> el's viewport.
function viewportSize(el) {
	if (outermost(el)) return boxSize(el);
	const [w, ht] = viewport(el);
	const len = (k, base) => {
		const l = parseLength(el.getAttribute(k) ?? '') ?? { v: 100, u: '%' };
		return l.u === '%' ? l.v * base / 100 : toUser(l, el, lengthMode(k));
	};
	return [len('width', w), len('height', ht)];
}
// ctm is el's transform to the space of its nearest viewport, or with
// screen, to the viewport of the page.
function ctm(el, screen) {
	let m = identity();
	for (let e = el; isSVG(e ?? undefined); e = parentOf(e)) {
		m = mul(localTransform(e, screen), m);
		if (!screen && e !== el && isViewport(e)) break;
	}
	return m;
}
// chars is text content element el's characters, one record a UTF-16
// code unit.
function chars(el) {
	if (!el.isConnected) return [];
	const v = h.textChars(ref(el)), out = [];
	for (let i = 0; i < v.length; i += 8) {
		const c = { x: v[i], y: v[i + 1], adv: v[i + 2], angle: v[i + 3], asc: v[i + 4], desc: v[i + 5], item: v[i + 7] };
		for (let k = 0; k < v[i + 6]; k++) out.push(c);
	}
	return out;
}
// span is the length of characters from to to of cs, as Blink measures a
// substring: each text item's part from its first character's start to
// its last one's end.
function span(cs, from, to) {
	let sum = 0;
	for (let i = from; i < to;) {
		let j = i;
		while (j + 1 < to && cs[j + 1].item === cs[i].item) j++;
		sum += cs[j].x + cs[j].adv - cs[i].x;
		i = j + 1;
	}
	return fr(sum);
}
// along is the point at (dx, dy) of character c's own space.
const along = (c, dx, dy) => {
	if (!c.angle) return [c.x + dx, c.y + dy];
	const r = rad(c.angle), cos = Math.cos(r), sin = Math.sin(r);
	return [c.x + cos * dx - sin * dy, c.y + sin * dx + cos * dy];
};
// cell is the corners of character c's glyph cell.
const cell = c => [along(c, 0, -c.asc), along(c, c.adv, -c.asc), along(c, c.adv, c.desc), along(c, 0, c.desc)];
// charAt is character charnum of el, or an IndexSizeError for op.
function charAt(el, op, args, n, need = 1) {
	needs(op, 'SVGTextContentElement', need, n);
	const cs = chars(el), i = args[0] >>> 0;
	if (i >= cs.length)
		throw new DOMException(onCall(op, 'SVGTextContentElement') + exceeds('charnum', i, cs.length), 'IndexSizeError');
	return [cs, i];
}
const inside = (q, [x, y]) => {
	let wind = 0;
	for (let i = 0; i < 4; i++) {
		const [ax, ay] = q[i], [bx, by] = q[(i + 1) % 4];
		const cross = (bx - ax) * (y - ay) - (by - ay) * (x - ax);
		if (ay <= y && by > y && cross > 0) wind++;
		else if (ay > y && by <= y && cross < 0) wind--;
	}
	return wind !== 0;
};
const pointInit = (p, where) => {
	if (p !== undefined && p !== null && typeof p !== 'object' && typeof p !== 'function')
		throw new TypeError(where + "The provided value is not of type 'DOMPointInit'.");
	return [+(p?.x ?? 0), +(p?.y ?? 0)];
};
const rectOf = b => tear(SVGRect, { x: fr(b[0]), y: fr(b[1]), w: fr(b[2]), h: fr(b[3]) });
// calls are the methods, by interface and name.
const calls = {
	'Graphics.getBBox': el => rectOf(el.isConnected ? h.bbox(ref(el)) ?? [0, 0, 0, 0] : [0, 0, 0, 0]),
	'Graphics.getCTM': el => newMatrix(ctm(el, false).map(fr)),
	'Graphics.getScreenCTM': el => newMatrix(ctm(el, true).map(fr)),
	'Geometry.isPointInFill': (el, [p]) => {
		const [x, y] = pointInit(p, onCall('isPointInFill', 'SVGGeometryElement'));
		return el.isConnected && h.hit(ref(el), x, y, false);
	},
	'Geometry.isPointInStroke': (el, [p]) => {
		const [x, y] = pointInit(p, onCall('isPointInStroke', 'SVGGeometryElement'));
		return el.isConnected && h.hit(ref(el), x, y, true);
	},
	'TextContent.getNumberOfChars': el => chars(el).length,
	'TextContent.getComputedTextLength': el => {
		const cs = chars(el);
		return span(cs, 0, cs.length);
	},
	'TextContent.getSubStringLength'(el, args, n) {
		const [cs, i] = charAt(el, 'getSubStringLength', args, n, 2);
		return span(cs, i, Math.min(cs.length, i + (args[1] >>> 0)));
	},
	'TextContent.getStartPositionOfChar'(el, args, n) {
		const [cs, i] = charAt(el, 'getStartPositionOfChar', args, n);
		return tear(SVGPoint, { x: fr(cs[i].x), y: fr(cs[i].y) });
	},
	'TextContent.getEndPositionOfChar'(el, args, n) {
		const [cs, i] = charAt(el, 'getEndPositionOfChar', args, n);
		const [x, y] = along(cs[i], cs[i].adv, 0);
		return tear(SVGPoint, { x: fr(x), y: fr(y) });
	},
	'TextContent.getExtentOfChar'(el, args, n) {
		const [cs, i] = charAt(el, 'getExtentOfChar', args, n);
		const q = cell(cs[i]), xs = q.map(p => p[0]), ys = q.map(p => p[1]);
		const x = Math.min(...xs), y = Math.min(...ys);
		return rectOf([x, y, Math.max(...xs) - x, Math.max(...ys) - y]);
	},
	'TextContent.getRotationOfChar'(el, args, n) {
		const [cs, i] = charAt(el, 'getRotationOfChar', args, n);
		return fr(cs[i].angle);
	},
	'TextContent.getCharNumAtPosition'(el, [p]) {
		const [x, y] = pointInit(p, onCall('getCharNumAtPosition', 'SVGTextContentElement'));
		if (!Number.isFinite(x) || !Number.isFinite(y)) return -1;
		return chars(el).findIndex(c => inside(cell(c), [x, y]));
	},
	'TextContent.selectSubString'(el, args, n) {
		charAt(el, 'selectSubString', args, n, 2);
	},
	'Geometry.getTotalLength': el => h.totalLength(ref(el)),
	'Geometry.getPointAtLength'(el, [d], n) {
		needs('getPointAtLength', 'SVGGeometryElement', 1, n);
		const p = h.pointAtLength(ref(el), +d);
		if (!p) throw new DOMException(`The element's path is empty.`, 'InvalidStateError');
		return tear(SVGPoint, { x: fr(p[0]), y: fr(p[1]) });
	},
	'FEGaussianBlur.setStdDeviation': (el, a, n) => stdDeviation(el, 'FEGaussianBlur', a, n),
	'FEDropShadow.setStdDeviation': (el, a, n) => stdDeviation(el, 'FEDropShadow', a, n),
	'Marker.setOrientToAuto'(el) {
		const b = binding(el, 'Marker', 'orientType', 'E');
		Object.assign(b.sync(), { u: 1, v: 0, orient: 1 });
		b.commit();
	},
	'Marker.setOrientToAngle'(el, [angle], n) {
		const where = onCall('setOrientToAngle', 'SVGMarkerElement');
		needs('setOrientToAngle', 'SVGMarkerElement', 1, n);
		if (!(angle instanceof SVGAngle) || !tears.has(angle)) throw notOf(where, 1, 'SVGAngle');
		const b = binding(el, 'Marker', 'orientType', 'E'), a = tears.get(angle).rec;
		Object.assign(b.sync(), { u: a.u, v: a.v, orient: 2 });
		b.commit();
	},
	'Image.decode': () => Promise.resolve(),
	'SVG.createSVGNumber': () => tear(SVGNumber, { v: 0 }),
	'SVG.createSVGLength': () => tear(SVGLength, { v: 0, u: '', calc: null, mode: 'o' }),
	'SVG.createSVGAngle': () => tear(SVGAngle, { u: 1, v: 0, orient: 2 }),
	'SVG.createSVGPoint': () => tear(SVGPoint, { x: 0, y: 0 }),
	'SVG.createSVGMatrix': () => newMatrix(identity()),
	'SVG.createSVGRect': () => tear(SVGRect, { x: 0, y: 0, w: 0, h: 0 }),
	'SVG.createSVGTransform': () => tear(SVGTransform, { type: 1, angle: 0, m: identity() }),
	'SVG.createSVGTransformFromMatrix': (el, [m], n) => fromMatrix(m, 'SVGSVGElement', n),
	'SVG.suspendRedraw': (el, a, n) => {
		needs('suspendRedraw', 'SVGSVGElement', 1, n);
		return 1;
	},
	'SVG.unsuspendRedraw': (el, a, n) => {
		needs('unsuspendRedraw', 'SVGSVGElement', 1, n);
	},
	'SVG.unsuspendRedrawAll': () => {},
	'SVG.forceRedraw': () => {},
	'SVG.deselectAll': () => g.getSelection?.()?.removeAllRanges(),
	'SVG.pauseAnimations': el => { stateFor(el).paused = true; },
	'SVG.unpauseAnimations': el => { stateFor(el).paused = false; },
	'SVG.animationsPaused': el => stateFor(el).paused,
	'SVG.getCurrentTime': el => stateFor(el).time,
	'SVG.setCurrentTime': (el, [t], n) => {
		needs('setCurrentTime', 'SVGSVGElement', 1, n);
		stateFor(el).time = Math.max(float(t, onCall('setCurrentTime', 'SVGSVGElement')), 0);
	},
	'SVG.getElementById': (el, [id], n) => {
		needs('getElementById', 'SVGSVGElement', 1, n);
		id = String(id);
		for (const e of el.getElementsByTagName('*')) if (e.id === id) return e;
		return null;
	},
	'Animation.beginElement': () => {},
	'Animation.beginElementAt': (el, a, n) => { needs('beginElementAt', 'SVGAnimationElement', 1, n); },
	'Animation.endElement': () => {},
	'Animation.endElementAt': (el, a, n) => { needs('endElementAt', 'SVGAnimationElement', 1, n); },
	'Animation.getCurrentTime': () => 0,
	'Animation.getStartTime': () => {
		throw new DOMException(onCall('getStartTime', 'SVGAnimationElement') + 'No current interval.', 'InvalidStateError');
	},
	'Animation.getSimpleDuration': el => {
		const d = clockValue(el.getAttribute('dur'));
		if (!(d >= 0) || !Number.isFinite(d)) throw new DOMException(onCall('getSimpleDuration', 'SVGAnimationElement') + 'No simple duration defined.', 'NotSupportedError');
		return d;
	},
};
function stdDeviation(el, iface, args, n) {
	const where = onCall('setStdDeviation', `SVG${iface}Element`);
	needs('setStdDeviation', `SVG${iface}Element`, 2, n);
	const x = float(args[0], where), y = float(args[1], where);
	Object.assign(binding(el, iface, 'stdDeviationX', 'N').sync(), { x, y });
}
// clockValue is SMIL clock value s in seconds, or NaN.
function clockValue(s) {
	if (s === null) return NaN;
	s = s.trim();
	let m = /^(?:(\d+):)?([0-5]\d):([0-5]\d(?:\.\d+)?)$/.exec(s);
	if (m) return (+(m[1] ?? 0)) * 3600 + +m[2] * 60 + +m[3];
	m = /^(\d+(?:\.\d+)?)(h|min|s|ms)?$/.exec(s);
	if (!m) return NaN;
	return +m[1] * { h: 3600, min: 60, s: 1, ms: 0.001 }[m[2] ?? 's'];
}

const brand = (el, iface) => {
	const C = iface === 'Element' ? g.SVGElement : g[`SVG${iface}Element`];
	if (!(el instanceof C)) throw new TypeError('Illegal invocation');
};
shared.svgdom = {
	get(el, iface, k, kind) {
		brand(el, iface);
		if (kind) return animated(el, iface, k, kind);
		const p = plain[`${iface}.${k}`];
		return p ? p.get(el) : undefined;
	},
	set(el, iface, k, v) {
		brand(el, iface);
		plain[`${iface}.${k}`]?.set(el, v);
	},
	call(el, iface, k, args) {
		brand(el, iface);
		const f = calls[`${iface}.${k}`];
		return f ? f(el, args, args.length) : undefined;
	},
};

function consts(C, prefix, names) {
	names.split(' ').forEach((n, i) => {
		for (const o of [C, C.prototype]) Object.defineProperty(o, prefix + n, { configurable: true, enumerable: true, value: i });
	});
}
class SVGUnitTypes { constructor() { illegal('SVGUnitTypes'); } }
consts(SVGUnitTypes, 'SVG_UNIT_TYPE_', 'UNKNOWN USERSPACEONUSE OBJECTBOUNDINGBOX');

// arrange puts the members of C's prototype in Chrome's order:
// attributes, constants, then methods by name.
function arrange(C) {
	const p = C.prototype, names = Object.getOwnPropertyNames(p).filter(k => k !== 'constructor');
	const d = Object.getOwnPropertyDescriptors(p);
	const isConst = k => typeof d[k].value === 'number';
	const methods = names.filter(k => typeof d[k].value === 'function').sort();
	for (const k of [...names.filter(k => d[k].get || d[k].set), ...names.filter(isConst), ...methods]) {
		delete p[k];
		Object.defineProperty(p, k, d[k]);
	}
}
const exported = {
	SVGLength, SVGAngle, SVGNumber, SVGRect, SVGPoint, SVGMatrix, SVGTransform, SVGPreserveAspectRatio, SVGLengthList, SVGNumberList,
	SVGPointList, SVGStringList, SVGTransformList, SVGUnitTypes, SVGAnimatedAngle, SVGAnimatedBoolean, SVGAnimatedEnumeration,
	SVGAnimatedInteger, SVGAnimatedLength, SVGAnimatedLengthList, SVGAnimatedNumber, SVGAnimatedNumberList,
	SVGAnimatedPreserveAspectRatio, SVGAnimatedRect, SVGAnimatedString, SVGAnimatedTransformList,
};
for (const C of Object.values(exported)) arrange(C);
return exported;
})
