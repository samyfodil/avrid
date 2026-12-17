// The canvas 2D context, Path2D, CanvasGradient, CanvasPattern, ImageData,
// TextMetrics and DOMMatrix, drawing through package canvas.
(function (h, g, api, shared) {
'use strict';
const { DOMException, accessors } = api;
const token = Symbol();
const C2D = 'CanvasRenderingContext2D';

const fail = (what, iface, msg) => `Failed to execute '${what}' on '${iface}': ${msg}`;
function need(n, args, what, iface = C2D) {
	if (args.length < n)
		throw new TypeError(what === 'constructor' ? `Failed to construct '${iface}': ${n} argument${n > 1 ? 's' : ''} required, but only ${args.length} present.` : fail(what, iface, `${n} argument${n > 1 ? 's' : ''} required, but only ${args.length} present.`));
}
const freed = typeof FinalizationRegistry === 'function' ? new FinalizationRegistry(id => h.cvPathFree(id)) : null;
const track = (o, id) => (freed && freed.register(o, id), id);

// ── colors ──────────────────────────────────────────────────────────────

const colors = new Map();
const kept = /^\s*(color|lab|lch|oklab|oklch)\(/i;
function serialize(c) {
	const r = c & 255, gr = (c >>> 8) & 255, b = (c >>> 16) & 255, a = c >>> 24;
	if (a === 255) return '#' + [r, gr, b].map(v => v.toString(16).padStart(2, '0')).join('');
	let s = Math.round((a / 255) * 100) / 100;
	if (Math.round(s * 255) !== a) s = Math.round((a / 255) * 1000) / 1000;
	return `rgba(${r}, ${gr}, ${b}, ${s})`;
}
// color is s parsed, [packed, serialized], or null.
function color(s) {
	s = String(s);
	let c = colors.get(s);
	if (c === undefined) {
		const v = h.cvColor(s);
		c = v < 0 ? null : [v >>> 0, kept.test(s) ? s.trim() : serialize(v >>> 0)];
		if (colors.size > 1024) colors.clear();
		colors.set(s, c);
	}
	return c;
}

// ── DOMMatrix ───────────────────────────────────────────────────────────

const M = Symbol();
const keys2d = ['a', 'b', 'c', 'd', 'e', 'f'];
const keys3d = ['m11', 'm12', 'm13', 'm14', 'm21', 'm22', 'm23', 'm24', 'm31', 'm32', 'm33', 'm34', 'm41', 'm42', 'm43', 'm44'];
function mat(init, what) {
	if (init === undefined) return [1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1];
	if (typeof init === 'string') {
		const t = init.trim();
		if (t === '' || t === 'none') return mat();
		const m = /^matrix\(([^)]*)\)$/.exec(t);
		if (m) {
			const v = m[1].split(/\s*,\s*|\s+/).map(Number);
			if (v.length === 6 && v.every(Number.isFinite)) return from2d(v);
		}
		throw new DOMException(fail(what[0], what[1], `Failed to parse '${init}'.`), 'SyntaxError');
	}
	const v = Array.from(init, Number);
	if (v.length === 6) return from2d(v);
	if (v.length === 16) return v;
	throw new TypeError(fail(what[0], what[1], `The sequence must contain 6 elements for a 2D matrix or 16 elements for a 3D matrix.`));
}
const from2d = ([a, b, c, d, e, f]) => [a, b, 0, 0, c, d, 0, 0, 0, 0, 1, 0, e, f, 0, 1];
function mul(x, y) {
	const o = new Array(16);
	for (let i = 0; i < 4; i++)
		for (let j = 0; j < 4; j++) {
			let s = 0;
			for (let k = 0; k < 4; k++) s += y[i * 4 + k] * x[k * 4 + j];
			o[i * 4 + j] = s;
		}
	return o;
}
function is2D(m) {
	return m[2] === 0 && m[3] === 0 && m[6] === 0 && m[7] === 0 && m[8] === 0 && m[9] === 0 && m[10] === 1 && m[11] === 0 && m[14] === 0 && m[15] === 1;
}
function invert(m) {
	const [a, b, , , c, d, , , , , , , e, f] = m;
	if (is2D(m)) {
		const det = a * d - b * c;
		if (!det || !Number.isFinite(det)) return null;
		return from2d([d / det, -b / det, -c / det, a / det, (c * f - d * e) / det, (b * e - a * f) / det]);
	}
	const inv = new Array(16), s = m;
	inv[0] = s[5] * s[10] * s[15] - s[5] * s[11] * s[14] - s[9] * s[6] * s[15] + s[9] * s[7] * s[14] + s[13] * s[6] * s[11] - s[13] * s[7] * s[10];
	inv[4] = -s[4] * s[10] * s[15] + s[4] * s[11] * s[14] + s[8] * s[6] * s[15] - s[8] * s[7] * s[14] - s[12] * s[6] * s[11] + s[12] * s[7] * s[10];
	inv[8] = s[4] * s[9] * s[15] - s[4] * s[11] * s[13] - s[8] * s[5] * s[15] + s[8] * s[7] * s[13] + s[12] * s[5] * s[11] - s[12] * s[7] * s[9];
	inv[12] = -s[4] * s[9] * s[14] + s[4] * s[10] * s[13] + s[8] * s[5] * s[14] - s[8] * s[6] * s[13] - s[12] * s[5] * s[10] + s[12] * s[6] * s[9];
	inv[1] = -s[1] * s[10] * s[15] + s[1] * s[11] * s[14] + s[9] * s[2] * s[15] - s[9] * s[3] * s[14] - s[13] * s[2] * s[11] + s[13] * s[3] * s[10];
	inv[5] = s[0] * s[10] * s[15] - s[0] * s[11] * s[14] - s[8] * s[2] * s[15] + s[8] * s[3] * s[14] + s[12] * s[2] * s[11] - s[12] * s[3] * s[10];
	inv[9] = -s[0] * s[9] * s[15] + s[0] * s[11] * s[13] + s[8] * s[1] * s[15] - s[8] * s[3] * s[13] - s[12] * s[1] * s[11] + s[12] * s[3] * s[9];
	inv[13] = s[0] * s[9] * s[14] - s[0] * s[10] * s[13] - s[8] * s[1] * s[14] + s[8] * s[2] * s[13] + s[12] * s[1] * s[10] - s[12] * s[2] * s[9];
	inv[2] = s[1] * s[6] * s[15] - s[1] * s[7] * s[14] - s[5] * s[2] * s[15] + s[5] * s[3] * s[14] + s[13] * s[2] * s[7] - s[13] * s[3] * s[6];
	inv[6] = -s[0] * s[6] * s[15] + s[0] * s[7] * s[14] + s[4] * s[2] * s[15] - s[4] * s[3] * s[14] - s[12] * s[2] * s[7] + s[12] * s[3] * s[6];
	inv[10] = s[0] * s[5] * s[15] - s[0] * s[7] * s[13] - s[4] * s[1] * s[15] + s[4] * s[3] * s[13] + s[12] * s[1] * s[7] - s[12] * s[3] * s[5];
	inv[14] = -s[0] * s[5] * s[14] + s[0] * s[6] * s[13] + s[4] * s[1] * s[14] - s[4] * s[2] * s[13] - s[12] * s[1] * s[6] + s[12] * s[2] * s[5];
	inv[3] = -s[1] * s[6] * s[11] + s[1] * s[7] * s[10] + s[5] * s[2] * s[11] - s[5] * s[3] * s[10] - s[9] * s[2] * s[7] + s[9] * s[3] * s[6];
	inv[7] = s[0] * s[6] * s[11] - s[0] * s[7] * s[10] - s[4] * s[2] * s[11] + s[4] * s[3] * s[10] + s[8] * s[2] * s[7] - s[8] * s[3] * s[6];
	inv[11] = -s[0] * s[5] * s[11] + s[0] * s[7] * s[9] + s[4] * s[1] * s[11] - s[4] * s[3] * s[9] - s[8] * s[1] * s[7] + s[8] * s[3] * s[5];
	inv[15] = s[0] * s[5] * s[10] - s[0] * s[6] * s[9] - s[4] * s[1] * s[10] + s[4] * s[2] * s[9] + s[8] * s[1] * s[6] - s[8] * s[2] * s[5];
	const det = s[0] * inv[0] + s[1] * inv[4] + s[2] * inv[8] + s[3] * inv[12];
	if (!det || !Number.isFinite(det)) return null;
	return inv.map(v => v / det);
}
function fromInit(o, what) {
	if (o === undefined || o === null) return mat();
	if (o instanceof DOMMatrixReadOnly) return o[M].slice();
	if (typeof o !== 'object') throw new TypeError(fail(what[0], what[1], "parameter 1 ('other') is not an object."));
	const v = mat();
	const get = (k, i, d) => (o[k] !== undefined ? Number(o[k]) : d !== undefined ? d : v[i]);
	v[0] = get('m11', 0, o.a ?? 1); v[1] = get('m12', 1, o.b ?? 0); v[4] = get('m21', 4, o.c ?? 0);
	v[5] = get('m22', 5, o.d ?? 1); v[12] = get('m41', 12, o.e ?? 0); v[13] = get('m42', 13, o.f ?? 0);
	[[2, 'm13'], [3, 'm14'], [6, 'm23'], [7, 'm24'], [8, 'm31'], [9, 'm32'], [10, 'm33'], [11, 'm34'], [14, 'm43'], [15, 'm44']].forEach(([i, k]) => (v[i] = get(k, i)));
	return v;
}

class DOMMatrixReadOnly {
	constructor(init) {
		this[M] = mat(init, ['constructor', new.target.name]);
	}
	static fromMatrix(o) { return new this(fromInit(o, ['fromMatrix', this.name])); }
	static fromFloat32Array(a) { return new this(Array.from(a)); }
	static fromFloat64Array(a) { return new this(Array.from(a)); }
	get is2D() { return is2D(this[M]); }
	get isIdentity() { return this[M].every((v, i) => v === (i % 5 === 0 ? 1 : 0)); }
	multiply(o) { return new DOMMatrix(mul(this[M], fromInit(o, ['multiply', 'DOMMatrixReadOnly']))); }
	translate(x = 0, y = 0, z = 0) { return new DOMMatrix(this[M]).translateSelf(x, y, z); }
	scale(sx = 1, sy = sx, sz = 1, ox = 0, oy = 0, oz = 0) { return new DOMMatrix(this[M]).scaleSelf(sx, sy, sz, ox, oy, oz); }
	scaleNonUniform(sx = 1, sy = 1) { return new DOMMatrix(this[M]).scaleSelf(sx, sy); }
	rotate(x = 0, y, z) { return new DOMMatrix(this[M]).rotateSelf(x, y, z); }
	inverse() { return new DOMMatrix(this[M]).invertSelf(); }
	flipX() { return new DOMMatrix(mul(this[M], from2d([-1, 0, 0, 1, 0, 0]))); }
	flipY() { return new DOMMatrix(mul(this[M], from2d([1, 0, 0, -1, 0, 0]))); }
	transformPoint(p = {}) {
		const m = this[M], x = p.x ?? 0, y = p.y ?? 0, z = p.z ?? 0, w = p.w ?? 1;
		return new g.DOMPoint(m[0] * x + m[4] * y + m[8] * z + m[12] * w, m[1] * x + m[5] * y + m[9] * z + m[13] * w,
			m[2] * x + m[6] * y + m[10] * z + m[14] * w, m[3] * x + m[7] * y + m[11] * z + m[15] * w);
	}
	toFloat32Array() { return new Float32Array(this[M]); }
	toFloat64Array() { return new Float64Array(this[M]); }
	toJSON() {
		const o = {};
		for (const k of [...keys2d, ...keys3d]) o[k] = this[k];
		o.is2D = this.is2D;
		o.isIdentity = this.isIdentity;
		return o;
	}
	toString() {
		const m = this[M];
		if (!m.every(Number.isFinite)) throw new DOMException("Failed to execute 'toString' on 'DOMMatrixReadOnly': Cannot be serialized with NaN or Infinity values.", 'InvalidStateError');
		return this.is2D ? `matrix(${[m[0], m[1], m[4], m[5], m[12], m[13]].join(', ')})` : `matrix3d(${m.join(', ')})`;
	}
}
[...keys2d.map((k, i) => [k, [0, 1, 4, 5, 12, 13][i]]), ...keys3d.map((k, i) => [k, i])].forEach(([k, i]) =>
	Object.defineProperty(DOMMatrixReadOnly.prototype, k, accessors({ get [k]() { return this[M][i]; } })));

class DOMMatrix extends DOMMatrixReadOnly {
	multiplySelf(o) { this[M] = mul(this[M], fromInit(o, ['multiplySelf', 'DOMMatrix'])); return this; }
	preMultiplySelf(o) { this[M] = mul(fromInit(o, ['preMultiplySelf', 'DOMMatrix']), this[M]); return this; }
	translateSelf(x = 0, y = 0, z = 0) {
		const t = mat();
		t[12] = +x; t[13] = +y; t[14] = +z;
		this[M] = mul(this[M], t);
		return this;
	}
	scaleSelf(sx = 1, sy = sx, sz = 1, ox = 0, oy = 0, oz = 0) {
		this.translateSelf(ox, oy, oz);
		const t = mat();
		t[0] = +sx; t[5] = +sy; t[10] = +sz;
		this[M] = mul(this[M], t);
		return this.translateSelf(-ox, -oy, -oz);
	}
	rotateSelf(x = 0, y, z) {
		if (y === undefined && z === undefined) (z = x), (x = 0), (y = 0);
		const r = (+z || 0) * Math.PI / 180, c = Math.cos(r), s = Math.sin(r);
		const t = mat();
		t[0] = c; t[1] = s; t[4] = -s; t[5] = c;
		this[M] = mul(this[M], t);
		return this;
	}
	invertSelf() {
		this[M] = invert(this[M]) || new Array(16).fill(NaN);
		return this;
	}
	setMatrixValue(s) { this[M] = mat(s, ['setMatrixValue', 'DOMMatrix']); return this; }
}
[...keys2d.map((k, i) => [k, [0, 1, 4, 5, 12, 13][i]]), ...keys3d.map((k, i) => [k, i])].forEach(([k, i]) =>
	Object.defineProperty(DOMMatrix.prototype, k, accessors({
		get [k]() { return this[M][i]; },
		set [k](v) { this[M][i] = +v; },
	})));

// ── ImageData ───────────────────────────────────────────────────────────

const IMG = Symbol();
class ImageData {
	constructor(a, b, c, d) {
		const what = ['constructor', 'ImageData'];
		need(2, arguments, ...what);
		let w, hgt, data;
		if (a instanceof Uint8ClampedArray) {
			data = a;
			const n = data.length;
			if (n === 0 || n % 4) throw new DOMException("Failed to construct 'ImageData': The input data length is not a multiple of 4.", 'InvalidStateError');
			w = b >>> 0;
			if (!w) throw new DOMException("Failed to construct 'ImageData': The source width is zero or not a number.", 'IndexSizeError');
			if ((n / 4) % w) throw new DOMException("Failed to construct 'ImageData': The input data length is not a multiple of (4 * width).", 'IndexSizeError');
			hgt = n / 4 / w;
			if (c !== undefined && c >>> 0 !== hgt) throw new DOMException("Failed to construct 'ImageData': The input data length is not equal to (4 * width * height).", 'IndexSizeError');
		} else {
			w = a >>> 0;
			hgt = b >>> 0;
			if (!w) throw new DOMException("Failed to construct 'ImageData': The source width is zero or not a number.", 'IndexSizeError');
			if (!hgt) throw new DOMException("Failed to construct 'ImageData': The source height is zero or not a number.", 'IndexSizeError');
			if (w * hgt * 4 > 2 ** 31) throw new RangeError("Failed to construct 'ImageData': Out of memory at ImageData creation.");
			data = c === token ? d : new Uint8ClampedArray(w * hgt * 4);
		}
		this[IMG] = { width: w, height: hgt, data };
	}
	get width() { return this[IMG].width; }
	get height() { return this[IMG].height; }
	get data() { return this[IMG].data; }
	get colorSpace() { return 'srgb'; }
	get pixelFormat() { return 'rgba-unorm8'; }
}

// ── TextMetrics ─────────────────────────────────────────────────────────

const TM = Symbol();
const metricNames = ['width', 'actualBoundingBoxLeft', 'actualBoundingBoxRight', 'fontBoundingBoxAscent', 'fontBoundingBoxDescent',
	'actualBoundingBoxAscent', 'actualBoundingBoxDescent', 'emHeightAscent', 'emHeightDescent', 'hangingBaseline', 'alphabeticBaseline', 'ideographicBaseline'];
class TextMetrics {
	constructor(t, v) {
		if (t !== token) throw new TypeError("Failed to construct 'TextMetrics': Illegal constructor");
		this[TM] = v;
	}
}
metricNames.forEach((k, i) => {
	if (k.startsWith('emHeight')) return;
	Object.defineProperty(TextMetrics.prototype, k, accessors({ get [k]() { return this[TM][i]; } }));
});

// ── gradients and patterns ──────────────────────────────────────────────

const ID = Symbol();
class CanvasGradient {
	constructor(t, id) {
		if (t !== token) throw new TypeError("Failed to construct 'CanvasGradient': Illegal constructor");
		this[ID] = track(this, id);
	}
	addColorStop(offset, c) {
		need(2, arguments, 'addColorStop', 'CanvasGradient');
		offset = +offset;
		if (!Number.isFinite(offset)) throw new TypeError(fail('addColorStop', 'CanvasGradient', 'The provided double value is non-finite.'));
		if (offset < 0 || offset > 1) throw new DOMException(fail('addColorStop', 'CanvasGradient', `The provided value (${offset}) is outside the range (0.0, 1.0).`), 'IndexSizeError');
		const v = color(c);
		if (!v) throw new DOMException(fail('addColorStop', 'CanvasGradient', `The value provided ('${c}') could not be parsed as a color.`), 'SyntaxError');
		h.cvGradientStop(this[ID], offset, String(c));
	}
}
class CanvasPattern {
	constructor(t, id) {
		if (t !== token) throw new TypeError("Failed to construct 'CanvasPattern': Illegal constructor");
		this[ID] = track(this, id);
	}
	setTransform(m) {
		const v = fromInit(m, ['setTransform', 'CanvasPattern']);
		h.cvPatternTransform(this[ID], v[0], v[1], v[4], v[5], v[12], v[13]);
	}
}

// ── image sources ───────────────────────────────────────────────────────

// tainted are the canvases that are not origin-clean, and taintedPatterns
// the patterns that are not.
const tainted = new WeakSet(), taintedPatterns = new WeakSet();
shared.taintedCanvas = c => tainted.has(c);
const imageTypes = '(CSSImageValue or HTMLCanvasElement or HTMLImageElement or HTMLVideoElement or ImageBitmap or OffscreenCanvas or SVGImageElement or VideoFrame)';
// source is image o as the host takes it, [kind, value, w, h, tainted],
// or null if it has nothing to draw yet; it throws for what is no image,
// and for an image whose load failed, which the HTML standard calls broken.
function source(o, what) {
	if (o instanceof g.HTMLCanvasElement) {
		const w = o.width, hgt = o.height;
		if (!w || !hgt) throw new DOMException(fail(what, C2D, 'The image argument is a canvas element with a width or height of 0.'), 'InvalidStateError');
		contextFor(o);
		return ['canvas', api.ref(o), w, hgt, tainted.has(o)];
	}
	if (o instanceof g.HTMLImageElement) {
		const s = h.cvImageSize('image', api.ref(o));
		if (s === 'pending') return null;
		if (!s && (o.getAttribute('src') || o.getAttribute('srcset'))) {
			if (what === 'createPattern') throw new DOMException(fail(what, C2D, "Source image is in the 'broken' state."), 'InvalidStateError');
			throw new DOMException(fail(what, what === 'createImageBitmap' ? 'Window' : C2D, "The HTMLImageElement provided is in the 'broken' state."), 'InvalidStateError');
		}
		return s ? ['image', api.ref(o), s[0], s[1], !s[2]] : null;
	}
	if (o instanceof ImageBitmap) {
		const b = bitmaps.get(o);
		if (!b) throw new DOMException(fail(what, C2D, 'The image source is detached.'), 'InvalidStateError');
		return ['data', b.data, b.width, b.height, !!b.tainted];
	}
	if ((g.HTMLVideoElement && o instanceof g.HTMLVideoElement) || (g.SVGImageElement && o instanceof g.SVGImageElement)) return null;
	throw new TypeError(fail(what, C2D, `The provided value is not of type '${imageTypes}'.`));
}

const bitmaps = new WeakMap();
shared.bitmapOf = b => bitmaps.get(b);
class ImageBitmap {
	constructor(t, b) {
		if (t !== token) throw new TypeError("Failed to construct 'ImageBitmap': Illegal constructor");
		bitmaps.set(this, b);
	}
	get width() { return bitmaps.get(this)?.width ?? 0; }
	get height() { return bitmaps.get(this)?.height ?? 0; }
	close() { bitmaps.delete(this); }
}

// ── Path2D ──────────────────────────────────────────────────────────────

const PATH = Symbol();
// The path operations of Path2D and the context: ids gives the context's
// number, 0 for a Path2D, and the path's, 0 for the context's own.
function pathOps(proto, iface, ids) {
	const op = (name, n) =>
		Object.defineProperty(proto, name, {
			configurable: true,
			writable: true,
			enumerable: true,
			value: {
				[name](...args) {
					need(n, args, name, iface);
					const v = args.slice(0, n).map(Number);
					const [c, p] = ids(this);
					if (!h.cvPath(c, p, name, ...v, name === 'arc' ? !!args[5] : name === 'ellipse' ? !!args[7] : undefined))
						throw new DOMException(fail(name, iface, radiusMessage(name, v)), 'IndexSizeError');
				},
			}[name],
		});
	op('closePath', 0);
	op('moveTo', 2);
	op('lineTo', 2);
	op('quadraticCurveTo', 4);
	op('bezierCurveTo', 6);
	op('arcTo', 5);
	op('rect', 4);
	op('arc', 5);
	op('ellipse', 7);
	Object.defineProperty(proto, 'roundRect', Object.getOwnPropertyDescriptor({
		roundRect(x, y, w, hgt, radii = 0) {
			need(4, arguments, 'roundRect', iface);
			const r = cornerRadii(radii, iface);
			if (!r) return;
			const [c, p] = ids(this);
			h.cvPath(c, p, 'roundRect', +x, +y, +w, +hgt, ...r);
		},
	}, 'roundRect'));
}
function radiusMessage(name, v) {
	if (name === 'ellipse') return `The ${v[2] < 0 ? 'major' : 'minor'}-axis radius provided (${v[2] < 0 ? v[2] : v[3]}) is negative.`;
	return `The radius provided (${v[name === 'arcTo' ? 4 : 2]}) is negative.`;
}
// cornerRadii are roundRect's radii as four [x, y] pairs, flat, or null to
// add nothing.
function cornerRadii(radii, iface) {
	const list = typeof radii === 'object' && radii !== null && typeof radii[Symbol.iterator] === 'function' ? Array.from(radii) : [radii];
	if (list.length < 1 || list.length > 4)
		throw new RangeError(fail('roundRect', iface, `${list.length} radii provided. Between one and four radii are necessary.`));
	const rs = [];
	for (const r of list) {
		let x, y;
		const point = typeof r === 'object' && r !== null;
		if (point) (x = +(r.x ?? 0)), (y = +(r.y ?? 0));
		else x = y = +r;
		if (!Number.isFinite(x) || !Number.isFinite(y)) return null;
		if (x < 0 || y < 0) {
			const what = !point ? 'Radius' : x < 0 ? 'X-radius' : 'Y-radius';
			throw new RangeError(fail('roundRect', iface, `${what} value ${x < 0 ? x : y} is negative.`));
		}
		rs.push([x, y]);
	}
	let c;
	switch (rs.length) {
		case 1: c = [rs[0], rs[0], rs[0], rs[0]]; break;
		case 2: c = [rs[0], rs[1], rs[0], rs[1]]; break;
		case 3: c = [rs[0], rs[1], rs[2], rs[1]]; break;
		default: c = rs;
	}
	return c.flat();
}

class Path2D {
	constructor(p) {
		let src = 0;
		if (p instanceof Path2D) src = p[PATH];
		this[PATH] = track(this, h.cvPathNew(src));
		if (p !== undefined && !(p instanceof Path2D)) h.cvPathSVG(this[PATH], String(p));
	}
	addPath(p, m) {
		need(1, arguments, 'addPath', 'Path2D');
		if (!(p instanceof Path2D)) throw new TypeError(fail('addPath', 'Path2D', "parameter 1 is not of type 'Path2D'."));
		const v = fromInit(m, ['addPath', 'Path2D']);
		h.cvPath(0, this[PATH], 'addPath', p[PATH], v[0], v[1], v[4], v[5], v[12], v[13]);
	}
}
pathOps(Path2D.prototype, 'Path2D', p => [0, p[PATH]]);

// ── the context ─────────────────────────────────────────────────────────

const CTX = Symbol();
const ops = ['source-over', 'source-in', 'source-out', 'source-atop', 'destination-over', 'destination-in', 'destination-out',
	'destination-atop', 'lighter', 'copy', 'xor', 'multiply', 'screen', 'overlay', 'darken', 'lighten', 'color-dodge',
	'color-burn', 'hard-light', 'soft-light', 'difference', 'exclusion', 'hue', 'saturation', 'color', 'luminosity'];
const caps = ['butt', 'round', 'square'];
const joins = ['miter', 'round', 'bevel'];
const aligns = ['start', 'end', 'left', 'right', 'center'];
const baselines = ['alphabetic', 'top', 'hanging', 'middle', 'ideographic', 'bottom'];
const P = { lineWidth: 0, miterLimit: 1, globalAlpha: 2, shadowBlur: 3, shadowOffsetX: 4, shadowOffsetY: 5, lineDashOffset: 6,
	lineCap: 7, lineJoin: 8, globalCompositeOperation: 9, textAlign: 10, textBaseline: 11, direction: 12, imageSmoothingEnabled: 13,
	shadowColor: 14, letterSpacing: 15, wordSpacing: 16, imageSmoothingQuality: 17 };

const defaults = () => ({
	fillStyle: '#000000', strokeStyle: '#000000', lineWidth: 1, lineCap: 'butt', lineJoin: 'miter', miterLimit: 10,
	lineDashOffset: 0, dash: [], globalAlpha: 1, globalCompositeOperation: 'source-over', shadowBlur: 0,
	shadowColor: 'rgba(0, 0, 0, 0)', shadowOffsetX: 0, shadowOffsetY: 0, font: '10px sans-serif', textAlign: 'start',
	textBaseline: 'alphabetic', direction: 'ltr', imageSmoothingEnabled: true, imageSmoothingQuality: 'low', filter: 'none',
	fontKerning: 'auto', fontStretch: 'normal', fontVariantCaps: 'normal', textRendering: 'auto', letterSpacing: '0px',
	wordSpacing: '0px', lang: 'inherit',
});

const contexts = new WeakMap();
function contextFor(canvas) {
	let c = contexts.get(canvas);
	if (!c) {
		if (!h.cvNew(api.ref(canvas))) return null;
		c = new CanvasRenderingContext2D(token, canvas);
		contexts.set(canvas, c);
	}
	return c;
}

class CanvasRenderingContext2D {
	constructor(t, canvas) {
		if (t !== token) throw new TypeError("Failed to construct 'CanvasRenderingContext2D': Illegal constructor");
		this[CTX] = { canvas, id: api.ref(canvas), st: defaults(), stack: [] };
	}
	get canvas() { return this[CTX].canvas; }
	getContextAttributes() {
		return { alpha: true, colorSpace: 'srgb', colorType: 'unorm8', desynchronized: false, toneMapping: { mode: 'standard' }, willReadFrequently: false };
	}
	isContextLost() { return false; }
	save() {
		const c = this[CTX];
		c.stack.push({ ...c.st, dash: c.st.dash.slice() });
		h.cvSave(c.id);
	}
	restore() {
		const c = this[CTX];
		if (!c.stack.length) return;
		c.st = c.stack.pop();
		h.cvRestore(c.id);
	}
	reset() {
		const c = this[CTX];
		c.st = defaults();
		c.stack = [];
		h.cvReset(c.id);
	}
	// Transforms.
	scale(x, y) { need(2, arguments, 'scale'); h.cvTransform(this[CTX].id, 'scale', +x, +y); }
	rotate(a) { need(1, arguments, 'rotate'); h.cvTransform(this[CTX].id, 'rotate', +a); }
	translate(x, y) { need(2, arguments, 'translate'); h.cvTransform(this[CTX].id, 'translate', +x, +y); }
	transform(a, b, c, d, e, f) { need(6, arguments, 'transform'); h.cvTransform(this[CTX].id, 'transform', +a, +b, +c, +d, +e, +f); }
	setTransform(a, b, c, d, e, f) {
		if (arguments.length <= 1) {
			const v = fromInit(a, ['setTransform', C2D]);
			h.cvTransform(this[CTX].id, 'set', v[0], v[1], v[4], v[5], v[12], v[13]);
			return;
		}
		need(6, arguments, 'setTransform');
		h.cvTransform(this[CTX].id, 'set', +a, +b, +c, +d, +e, +f);
	}
	resetTransform() { h.cvTransform(this[CTX].id, 'set', 1, 0, 0, 1, 0, 0); }
	getTransform() { return new DOMMatrix(h.cvGetTransform(this[CTX].id)); }
	// Styles.
	createLinearGradient(x0, y0, x1, y1) {
		need(4, arguments, 'createLinearGradient');
		const v = finiteArgs('createLinearGradient', [x0, y0, x1, y1]);
		return new CanvasGradient(token, h.cvGradient('linear', v[0], v[1], 0, v[2], v[3], 0));
	}
	createRadialGradient(x0, y0, r0, x1, y1, r1) {
		need(6, arguments, 'createRadialGradient');
		const v = finiteArgs('createRadialGradient', [x0, y0, r0, x1, y1, r1]);
		if (v[2] < 0 || v[5] < 0)
			throw new DOMException(fail('createRadialGradient', C2D, `The ${v[2] < 0 ? 'r0' : 'r1'} provided is less than 0.`), 'IndexSizeError');
		return new CanvasGradient(token, h.cvGradient('radial', ...v));
	}
	createConicGradient(a, x, y) {
		need(3, arguments, 'createConicGradient');
		const v = finiteArgs('createConicGradient', [a, x, y]);
		return new CanvasGradient(token, h.cvGradient('conic', v[1], v[2], v[0], 0, 0, 0));
	}
	createPattern(img, rep) {
		need(2, arguments, 'createPattern');
		const s = source(img, 'createPattern');
		rep = rep === null ? '' : String(rep);
		if (!['', 'repeat', 'repeat-x', 'repeat-y', 'no-repeat'].includes(rep))
			throw new DOMException(fail('createPattern', C2D, `The provided type ('${rep}') is not one of 'repeat', 'no-repeat', 'repeat-x', or 'repeat-y'.`), 'SyntaxError');
		if (!s) return null;
		const id = h.cvPattern(s[0], s[1], rep, s[2], s[3]);
		if (id <= 0) return null;
		const p = new CanvasPattern(token, id);
		if (s[4]) taintedPatterns.add(p);
		return p;
	}
	// Rectangles.
	clearRect(x, y, w, hgt) { need(4, arguments, 'clearRect'); h.cvDraw(this[CTX].id, 'clearRect', +x, +y, +w, +hgt); }
	fillRect(x, y, w, hgt) { need(4, arguments, 'fillRect'); h.cvDraw(this[CTX].id, 'fillRect', +x, +y, +w, +hgt); }
	strokeRect(x, y, w, hgt) { need(4, arguments, 'strokeRect'); h.cvDraw(this[CTX].id, 'strokeRect', +x, +y, +w, +hgt); }
	// Paths.
	beginPath() { h.cvBegin(this[CTX].id); }
	fill(a, b) {
		const [p, r] = pathArgs(a, b, 'fill');
		h.cvDraw(this[CTX].id, 'fill', p, r);
	}
	stroke(p) {
		h.cvDraw(this[CTX].id, 'stroke', p === undefined ? 0 : pathOf(p, 'stroke'));
	}
	clip(a, b) {
		const [p, r] = pathArgs(a, b, 'clip');
		h.cvDraw(this[CTX].id, 'clip', p, r);
	}
	isPointInPath(a, b, c, d) {
		need(2, arguments, 'isPointInPath');
		if (a instanceof Path2D) {
			need(3, arguments, 'isPointInPath');
			return h.cvHit(this[CTX].id, 'path', a[PATH], +b, +c, fillRule(d, 'isPointInPath'));
		}
		return h.cvHit(this[CTX].id, 'path', 0, +a, +b, fillRule(c, 'isPointInPath'));
	}
	isPointInStroke(a, b, c) {
		need(2, arguments, 'isPointInStroke');
		if (a instanceof Path2D) {
			need(3, arguments, 'isPointInStroke');
			return h.cvHit(this[CTX].id, 'stroke', a[PATH], +b, +c);
		}
		return h.cvHit(this[CTX].id, 'stroke', 0, +a, +b);
	}
	drawFocusIfNeeded() {}
	// Text.
	fillText(text, x, y, maxWidth) {
		need(3, arguments, 'fillText');
		h.cvDraw(this[CTX].id, 'fillText', String(text), +x, +y, maxWidth === undefined ? undefined : +maxWidth);
	}
	strokeText(text, x, y, maxWidth) {
		need(3, arguments, 'strokeText');
		h.cvDraw(this[CTX].id, 'strokeText', String(text), +x, +y, maxWidth === undefined ? undefined : +maxWidth);
	}
	measureText(text) {
		need(1, arguments, 'measureText');
		return new TextMetrics(token, h.cvMeasure(this[CTX].id, String(text)) || new Array(12).fill(0));
	}
	// Lines.
	setLineDash(segments) {
		need(1, arguments, 'setLineDash');
		if (segments === null || typeof segments !== 'object' || typeof segments[Symbol.iterator] !== 'function')
			throw new TypeError(fail('setLineDash', C2D, 'The provided value cannot be converted to a sequence.'));
		const v = Array.from(segments, Number);
		if (v.some(x => !Number.isFinite(x) || x < 0)) return;
		const c = this[CTX];
		c.st.dash = v.length % 2 ? [...v, ...v] : v;
		h.cvDash(c.id, c.st.dash);
	}
	getLineDash() { return this[CTX].st.dash.slice(); }
	// Images.
	drawImage(img, ...a) {
		need(3, arguments, 'drawImage');
		if (arguments.length !== 3 && arguments.length !== 5 && arguments.length !== 9)
			throw new TypeError(fail('drawImage', C2D, 'Overload resolution failed.'));
		const s = source(img, 'drawImage');
		if (!s) return;
		const v = a.map(Number);
		let r;
		if (v.length === 2) r = [0, 0, s[2], s[3], v[0], v[1], s[2], s[3]];
		else if (v.length === 4) r = [0, 0, s[2], s[3], ...v];
		else r = v;
		// Nothing is drawn, nor the canvas tainted, for a rectangle with
		// no area or a side that is not finite.
		if (r.some(x => !Number.isFinite(x)) || !r[2] || !r[3] || !r[6] || !r[7]) return;
		if (s[4]) tainted.add(this[CTX].canvas);
		h.cvDrawImage(this[CTX].id, s[0], s[1], ...r, s[2], s[3]);
	}
	createImageData(a, b) {
		need(1, arguments, 'createImageData');
		if (a instanceof ImageData) return new ImageData(a.width, a.height);
		need(2, arguments, 'createImageData');
		const w = Math.abs(Math.trunc(+a)), hgt = Math.abs(Math.trunc(+b));
		if (!w) throw new DOMException(fail('createImageData', C2D, 'The source width is 0.'), 'IndexSizeError');
		if (!hgt) throw new DOMException(fail('createImageData', C2D, 'The source height is 0.'), 'IndexSizeError');
		return new ImageData(w, hgt);
	}
	getImageData(x, y, w, hgt) {
		need(4, arguments, 'getImageData');
		[x, y, w, hgt] = [x, y, w, hgt].map(v => Math.trunc(+v) || 0);
		if (tainted.has(this[CTX].canvas)) throw new DOMException(fail('getImageData', C2D, 'The canvas has been tainted by cross-origin data.'), 'SecurityError');
		if (!w) throw new DOMException(fail('getImageData', C2D, 'The source width is 0.'), 'IndexSizeError');
		if (!hgt) throw new DOMException(fail('getImageData', C2D, 'The source height is 0.'), 'IndexSizeError');
		if (w < 0) (x += w), (w = -w);
		if (hgt < 0) (y += hgt), (hgt = -hgt);
		if (w * hgt * 4 > 2 ** 31) throw new RangeError(fail('getImageData', C2D, 'Out of memory at ImageData creation.'));
		const buf = h.cvGetImageData(this[CTX].id, x, y, w, hgt);
		return new ImageData(w, hgt, token, new Uint8ClampedArray(buf));
	}
	putImageData(d, dx, dy, x = 0, y = 0, w, hgt) {
		need(3, arguments, 'putImageData');
		if (!(d instanceof ImageData)) throw new TypeError(fail('putImageData', C2D, "parameter 1 is not of type 'ImageData'."));
		if (arguments.length !== 3 && arguments.length !== 7)
			throw new TypeError(fail('putImageData', C2D, 'Overload resolution failed.'));
		if (w === undefined) (w = d.width), (hgt = d.height);
		const v = [dx, dy, x, y, w, hgt].map(Number);
		if (!v.every(Number.isFinite)) return;
		const i = v.map(Math.trunc);
		h.cvPutImageData(this[CTX].id, d.data, d.width, d.height, ...i);
	}
}
pathOps(CanvasRenderingContext2D.prototype, C2D, c => [c[CTX].id, 0]);

function finiteArgs(what, args) {
	const v = args.map(Number);
	if (!v.every(Number.isFinite)) throw new TypeError(fail(what, C2D, 'The provided double value is non-finite.'));
	return v;
}
function fillRule(r, what) {
	if (r === undefined) return 'nonzero';
	r = String(r);
	if (r !== 'nonzero' && r !== 'evenodd')
		throw new TypeError(fail(what, C2D, `The provided value '${r}' is not a valid enum value of type CanvasFillRule.`));
	return r;
}
function pathOf(p, what) {
	if (!(p instanceof Path2D)) throw new TypeError(fail(what, C2D, "parameter 1 is not of type 'Path2D'."));
	return p[PATH];
}
function pathArgs(a, b, what) {
	if (a instanceof Path2D) return [a[PATH], fillRule(b, what)];
	if (a !== undefined && typeof a === 'object' && a !== null) throw new TypeError(fail(what, C2D, "parameter 1 is not of type 'Path2D'."));
	return [0, fillRule(a, what)];
}

// Properties.
const props = {
	fillStyle: accessors({ set fillStyle(v) { paint(this, false, v); } }),
	strokeStyle: accessors({ set strokeStyle(v) { paint(this, true, v); } }),
	lineWidth: { num: true, test: v => v > 0 },
	miterLimit: { num: true, test: v => v > 0 },
	lineDashOffset: { num: true },
	globalAlpha: { num: true, test: v => v >= 0 && v <= 1 },
	shadowBlur: { num: true, test: v => v >= 0 },
	shadowOffsetX: { num: true },
	shadowOffsetY: { num: true },
	lineCap: { list: caps },
	lineJoin: { list: joins },
	globalCompositeOperation: { list: ops },
	textAlign: { list: aligns },
	textBaseline: { list: baselines },
	direction: { list: ['ltr', 'rtl', 'inherit'], code: v => (v === 'rtl' ? 1 : 0) },
	imageSmoothingEnabled: accessors({ set imageSmoothingEnabled(v) { const c = this[CTX]; c.st.imageSmoothingEnabled = !!v; h.cvSet(c.id, P.imageSmoothingEnabled, v ? 1 : 0); } }),
	imageSmoothingQuality: { list: ['low', 'medium', 'high'] },
	shadowColor: accessors({
		set shadowColor(v) {
			const col = color(v);
			if (!col) return;
			const c = this[CTX];
			c.st.shadowColor = col[1];
			h.cvSet(c.id, P.shadowColor, col[0]);
		},
	}),
	font: accessors({
		set font(v) {
			const c = this[CTX];
			const f = h.cvFont(c.id, String(v));
			if (f !== null) c.st.font = f;
		},
	}),
	filter: accessors({ set filter(v) { this[CTX].st.filter = String(v); } }),
	fontKerning: { list: ['auto', 'normal', 'none'], local: true },
	fontStretch: { list: ['ultra-condensed', 'extra-condensed', 'condensed', 'semi-condensed', 'normal', 'semi-expanded', 'expanded', 'extra-expanded', 'ultra-expanded'], local: true },
	fontVariantCaps: { list: ['normal', 'small-caps', 'all-small-caps', 'petite-caps', 'all-petite-caps', 'unicase', 'titling-caps'], local: true },
	textRendering: { list: ['auto', 'optimizeSpeed', 'optimizeLegibility', 'geometricPrecision'], local: true },
	letterSpacing: accessors({ set letterSpacing(v) { spacing(this, 'letterSpacing', v); } }),
	wordSpacing: accessors({ set wordSpacing(v) { spacing(this, 'wordSpacing', v); } }),
	lang: accessors({ set lang(v) { this[CTX].st.lang = String(v); } }),
};
for (const [k, d] of Object.entries(props)) {
	let set = d.set;
	if (!set && d.num)
		set = accessors({ set [k](v) {
			v = +v;
			if (!Number.isFinite(v) || (d.test && !d.test(v))) return;
			const c = this[CTX];
			c.st[k] = v;
			h.cvSet(c.id, P[k], v);
		} }).set;
	if (!set && d.list)
		set = accessors({ set [k](v) {
			v = String(v);
			const i = d.list.indexOf(v);
			if (i < 0) return;
			const c = this[CTX];
			c.st[k] = v;
			if (!d.local) h.cvSet(c.id, P[k], d.code ? d.code(v) : i);
		} }).set;
	Object.defineProperty(CanvasRenderingContext2D.prototype, k, { ...accessors({ get [k]() { return this[CTX].st[k]; } }), set });
}

function paint(ctx, stroke, v) {
	const c = ctx[CTX];
	const k = stroke ? 'strokeStyle' : 'fillStyle';
	if (v instanceof CanvasGradient) {
		c.st[k] = v;
		h.cvStyle(c.id, stroke, 'grad', v[ID]);
		return;
	}
	if (v instanceof CanvasPattern) {
		if (taintedPatterns.has(v)) tainted.add(c.canvas);
		c.st[k] = v;
		h.cvStyle(c.id, stroke, 'pat', v[ID]);
		return;
	}
	const col = color(v);
	if (!col) return;
	c.st[k] = col[1];
	h.cvStyle(c.id, stroke, 'color', col[0]);
}

function spacing(ctx, k, v) {
	const m = /^\s*(-?(?:\d+\.?\d*|\.\d+)(?:e[+-]?\d+)?)(px|em|rem|pt|pc|in|cm|mm|q|ch|ex)?\s*$/i.exec(String(v));
	if (!m || (!m[2] && +m[1] !== 0)) return;
	const n = +m[1], u = (m[2] || 'px').toLowerCase();
	const px = { px: 1, pt: 4 / 3, pc: 16, in: 96, cm: 96 / 2.54, mm: 96 / 25.4, q: 96 / 101.6, em: 10, rem: 16, ch: 5, ex: 5 }[u] * n;
	const c = ctx[CTX];
	c.st[k] = `${n}${u}`;
	h.cvSet(c.id, P[k], px);
}

for (const c of [CanvasRenderingContext2D, Path2D, CanvasGradient, CanvasPattern, ImageData, TextMetrics, DOMMatrix, DOMMatrixReadOnly, ImageBitmap])
	Object.defineProperty(c.prototype, Symbol.toStringTag, { configurable: true, value: c.name });

// getContext is canvas's context of type, or null: a canvas keeps the
// first kind it was asked for.
const gpuOf = canvas => shared.webglOf?.(canvas) ?? shared.webgpuOf?.(canvas);
function getContext(canvas, type, attrs) {
	if (type === '2d') return gpuOf(canvas) ? null : contextFor(canvas);
	if (type === 'webgl' || type === 'experimental-webgl') {
		if (contexts.has(canvas) || shared.webgpuOf?.(canvas)) return null;
		g.WebGLRenderingContext;
		return shared.webgl(canvas, attrs);
	}
	if (type === 'webgpu') {
		if (contexts.has(canvas) || shared.webglOf?.(canvas)) return null;
		g.GPUCanvasContext;
		return shared.webgpu(canvas);
	}
	return null;
}
function resized(canvas) {
	if (shared.webgpuOf?.(canvas)) {
		h.cvResize(api.ref(canvas));
		return;
	}
	if (shared.webglOf?.(canvas)) {
		h.cvResize(api.ref(canvas));
		h.gl(api.ref(canvas), 'resize');
		return;
	}
	const c = contexts.get(canvas);
	if (!c) return;
	// HTMLCanvasElement::Reset makes a 2D canvas origin-clean again.
	tainted.delete(canvas);
	c[CTX].st = defaults();
	c[CTX].stack = [];
	h.cvResize(api.ref(canvas));
}
function toDataURL(canvas, type, quality, what = 'toDataURL') {
	if (tainted.has(canvas)) throw new DOMException(fail(what, 'HTMLCanvasElement', 'Tainted canvases may not be exported.'), 'SecurityError');
	const w = canvas.width, hgt = canvas.height;
	if (!w || !hgt) return 'data:,';
	if (!contexts.get(canvas) && !gpuOf(canvas)) contextFor(canvas);
	return h.cvDataURL(api.ref(canvas), type === undefined ? 'image/png' : String(type), quality);
}
async function createImageBitmap(img, ...a) {
	if (img instanceof ImageData) return new ImageBitmap(token, { data: new Uint8ClampedArray(img.data), width: img.width, height: img.height });
	if (img instanceof ImageBitmap) return new ImageBitmap(token, { ...bitmaps.get(img) });
	if (img instanceof g.Blob) {
		const o = a.length === 1 || a.length === 5 ? a[a.length - 1] : undefined;
		const d = h.cvDecode(new Uint8Array(await img.arrayBuffer()), false);
		if (!d) throw new DOMException("Failed to execute 'createImageBitmap' on 'Window': The source image could not be decoded.", 'InvalidStateError');
		const [w, hgt, buf] = d;
		const data = new Uint8ClampedArray(buf);
		if (o?.imageOrientation === 'flipY') {
			const row = 4 * w, t = new Uint8ClampedArray(row);
			for (let y = 0; y < hgt >> 1; y++) {
				const a0 = y * row, b0 = (hgt - 1 - y) * row;
				t.set(data.subarray(a0, a0 + row));
				data.copyWithin(a0, b0, b0 + row);
				data.set(t, b0);
			}
		}
		return new ImageBitmap(token, { data, width: w, height: hgt, premul: o?.premultiplyAlpha === 'premultiply' });
	}
	const s = source(img, 'createImageBitmap');
	// ThrowExceptionForStatus: an image with nothing to draw yet is not
	// usable.
	if (!s && img instanceof g.HTMLImageElement) throw new DOMException("Failed to execute 'createImageBitmap' on 'Window': The image source is not usable.", 'InvalidStateError');
	if (!s) throw new DOMException("Failed to execute 'createImageBitmap' on 'Window': The source image could not be decoded.", 'InvalidStateError');
	const tmp = g.document.createElement('canvas');
	tmp.width = s[2];
	tmp.height = s[3];
	const c = contextFor(tmp);
	c.drawImage(img, 0, 0);
	const data = new Uint8ClampedArray(h.cvGetImageData(c[CTX].id, 0, 0, s[2], s[3]));
	return new ImageBitmap(token, { data, width: s[2], height: s[3], tainted: s[4] });
}

shared.serializable(o => {
	if (Object.hasOwn(o, M)) return [o instanceof DOMMatrix ? 'DOMMatrix' : 'DOMMatrixReadOnly', o[M].slice()];
	if (Object.hasOwn(o, IMG)) return ['ImageData', [o[IMG].width, o[IMG].height, o[IMG].data]];
	const b = bitmaps.get(o);
	if (b?.tainted) throw new DOMException('Non-origin-clean ImageBitmap cannot be cloned.', 'DataCloneError');
	if (b) return ['ImageBitmap', { ...b }];
	if (o instanceof ImageBitmap) throw new DOMException('An ImageBitmap is detached and could not be cloned.', 'DataCloneError');
	return undefined;
}, {
	DOMMatrix: m => new DOMMatrix(m),
	DOMMatrixReadOnly: m => new DOMMatrixReadOnly(m),
	ImageData: ([w, hgt, data]) => new ImageData(w, hgt, token, data),
	ImageBitmap: b => new ImageBitmap(token, b),
});

return { CanvasRenderingContext2D, Path2D, CanvasGradient, CanvasPattern, ImageData, TextMetrics, DOMMatrix, DOMMatrixReadOnly,
	ImageBitmap, WebKitCSSMatrix: DOMMatrix, createImageBitmap, getContext, resized, toDataURL };
})
