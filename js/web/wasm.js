// The WebAssembly JavaScript interface: the Go side runs wasm on wazy.
(function (h, g, api, internal) {
'use strict';

const slots = new WeakMap();
const fnHandles = new WeakMap();

const errorClass = name => {
	const C = class extends Error {
		constructor(message, options) {
			super(message, options);
		}
	};
	Object.defineProperty(C, 'name', { value: name });
	Object.defineProperty(C.prototype, 'name', { configurable: true, writable: true, value: name });
	return C;
};
const CompileError = errorClass('CompileError');
const LinkError = errorClass('LinkError');
const RuntimeError = errorClass('RuntimeError');
const classes = { CompileError, LinkError, RuntimeError, RangeError, TypeError };

// call calls the Go side, its errors as WebAssembly's, said by what.
function call(what, fn, ...args) {
	try { return fn(...args); } catch (e) {
		const m = /^(?:Error: )?(CompileError|LinkError|RuntimeError): ?(.*)$/s.exec(e instanceof Error && e.constructor === Error ? e.message : '');
		if (m) throw new classes[m[1]](m[1] === 'RuntimeError' ? m[2] : `${what}: ${m[2]}`);
		throw e;
	}
}

function bytesOf(src, what) {
	if (src instanceof ArrayBuffer) return new Uint8Array(src.slice(0));
	if (ArrayBuffer.isView(src)) return new Uint8Array(src.buffer.slice(src.byteOffset, src.byteOffset + src.byteLength));
	throw new TypeError(`${what}: Argument 0 must be a buffer source`);
}

const toWasm = (t, v) => {
	switch (t) {
		case 'i': return Number(v) | 0;
		case 'I': return String(BigInt.asIntN(64, BigInt(v)));
		case 'f': return Math.fround(Number(v));
		case 'F': return Number(v);
		case 'e': case 'r':
			if (v === null || v === undefined) return null;
			if (t === 'r' && fnHandles.has(v)) return null;
			throw new TypeError('type incompatibility when transforming from/to JS');
	}
	throw new TypeError('type incompatibility when transforming from/to JS');
};
const fromWasm = (t, v) => (t === 'I' ? BigInt(v) : v);

const byKey = new Map();
const forget = new FinalizationRegistry(key => {
	if (!byKey.get(key)?.deref()) byKey.delete(key);
});

const defKeys = new WeakMap();

function exported(hd, sig, index, key, def) {
	const known = key && byKey.get(key)?.deref();
	if (known) return known;
	const [params, results] = sig.split(':');
	const fn = {
		[index]: function () {
			const args = [];
			for (let i = 0; i < params.length; i++) args.push(toWasm(params[i], arguments[i]));
			let res;
			try {
				res = call('', h.wasmCall, hd, args);
			} finally {
				resized();
			}
			if (results.length === 0) return undefined;
			if (results.length === 1) return fromWasm(results[0], res[0]);
			return res.map((v, i) => fromWasm(results[i], v));
		},
	}[index];
	Object.defineProperty(fn, 'length', { value: params.length });
	fnHandles.set(fn, hd);
	internal.native(fn);
	defKeys.set(fn, def);
	if (key) {
		byKey.set(key, new WeakRef(fn));
		forget.register(fn, key);
	}
	return fn;
}

class Module {
	constructor(bytes) {
		if (!new.target) throw new TypeError("WebAssembly.Module must be invoked with 'new'");
		slots.set(this, compile(bytesOf(bytes, 'WebAssembly.Module()'), 'WebAssembly.Module()'));
	}
	static exports(m) {
		const s = slots.get(m);
		if (!s?.imports) throw new TypeError('WebAssembly.Module.exports(): Argument 0 must be a WebAssembly.Module');
		return s.exports.map(([name, kind]) => ({ name, kind }));
	}
	static imports(m) {
		const s = slots.get(m);
		if (!s?.imports) throw new TypeError('WebAssembly.Module.imports(): Argument 0 must be a WebAssembly.Module');
		return s.imports.map(([module, name, kind]) => ({ module, name, kind }));
	}
	static customSections(m, name) {
		const s = slots.get(m);
		if (!s?.imports) throw new TypeError('WebAssembly.Module.customSections(): Argument 0 must be a WebAssembly.Module');
		return h.wasmCustom(s.hd, String(name));
	}
}

function compile(bytes, who) {
	const [hd, imports, exports] = call(who, h.wasmCompile, bytes);
	return { hd, imports, exports };
}

function instantiate(module, importObject, who) {
	const s = slots.get(module);
	if (s.imports.length > 0 && (importObject === null || typeof importObject !== 'object'))
		throw new TypeError(`${who}: Imports argument must be present and must be an object`);
	const vals = s.imports.map(([mod, name, kind, info], i) => {
		const ns = importObject[mod];
		const where = `${who}: Import #${i} "${mod}"`;
		if (ns === null || (typeof ns !== 'object' && typeof ns !== 'function')) throw new TypeError(`${where}: module is not an object or function`);
		const v = ns[name];
		const at = `${where} "${name}"`;
		switch (kind) {
			case 'function':
				if (typeof v !== 'function') throw new LinkError(`${at}: function import requires a callable`);
				return fnHandles.get(v) ?? function () {
					resized();
					return v(...arguments);
				};
			case 'memory':
				if (!(v instanceof Memory)) throw new LinkError(`${at}: memory import must be a WebAssembly.Memory object`);
				return slots.get(v).hd;
			case 'table':
				if (!(v instanceof Table)) throw new LinkError(`${at}: table import requires a WebAssembly.Table`);
				return slots.get(v).hd;
			case 'global':
				if (v instanceof Global) return slots.get(v).hd;
				if (info[1] === 'm') throw new LinkError(`${at}: imported mutable global must be a WebAssembly.Global object`);
				if (info === 'I' ? typeof v !== 'bigint' : typeof v !== 'number')
					throw new LinkError(`${at}: global import must be a number, valid Wasm reference, or WebAssembly.Global object`);
				return h.wasmGlobalNew(info, false, toWasm(info, v));
		}
		throw new LinkError(`${at}: tag import requires a WebAssembly.Tag`);
	});
	const exports = Object.create(null);
	for (const [name, kind, hd, info, index, key, def] of call(who, h.wasmInstantiate, s.hd, vals)) {
		if (kind === 'function') exports[name] = exported(hd, info, String(index), key, def);
		else if (kind === 'memory') exports[name] = wrap(Memory, { hd, buffer: null });
		else if (kind === 'global') exports[name] = wrap(Global, { hd, type: info[0], mutable: info[1] === 'm' });
		else if (kind === 'table') exports[name] = wrap(Table, { hd, type: info, fns: new Map() });
	}
	return Object.freeze(exports);
}

function wrap(C, s) {
	const o = Object.create(C.prototype);
	slots.set(o, s);
	return o;
}

class Instance {
	constructor(module, importObject) {
		if (!new.target) throw new TypeError("WebAssembly.Instance must be invoked with 'new'");
		if (!(module instanceof Module)) throw new TypeError('WebAssembly.Instance(): Argument 0 must be a WebAssembly.Module');
		slots.set(this, { exports: instantiate(module, importObject, 'WebAssembly.Instance()') });
	}
	get exports() { return slots.get(this).exports; }
}

const pages = (d, k, what) => {
	const v = d?.[k];
	if (v === undefined) return undefined;
	const n = Number(v);
	if (!Number.isFinite(n) || n < 0 || n > 2 ** 32 - 1) throw new TypeError(`${what}: Property '${k}': value ${v} is not representable`);
	return Math.trunc(n);
};

const attached = new Set();
function detach(s) {
	h.wasmDetach(s.buffer);
	s.buffer = null;
	attached.delete(s.ref);
}
function resized() {
	for (const ref of attached) {
		const m = ref.deref();
		if (!m) {
			attached.delete(ref);
			continue;
		}
		const s = slots.get(m);
		if (s.buffer.byteLength !== h.wasmMemorySize(s.hd)) detach(s);
	}
}

class Memory {
	constructor(desc) {
		if (!new.target) throw new TypeError("WebAssembly.Memory must be invoked with 'new'");
		if (desc === null || typeof desc !== 'object') throw new TypeError('WebAssembly.Memory(): Argument 0 must be a memory descriptor');
		const initial = pages(desc, 'initial', 'WebAssembly.Memory()');
		if (initial === undefined) throw new TypeError("WebAssembly.Memory(): Property 'initial' is required");
		const maximum = pages(desc, 'maximum', 'WebAssembly.Memory()');
		if (initial > 65536) throw new RangeError("WebAssembly.Memory(): Property 'initial': value " + initial + ' is above the upper bound 65536');
		if (maximum !== undefined && maximum < initial) throw new RangeError("WebAssembly.Memory(): Property 'maximum': value " + maximum + ' is below the lower bound ' + initial);
		const shared = !!desc.shared;
		if (shared && maximum === undefined) throw new TypeError('WebAssembly.Memory(): If shared is true, maximum property should be defined.');
		slots.set(this, { hd: h.wasmMemoryNew(initial, maximum ?? -1, shared), buffer: null });
	}
	get buffer() {
		const s = slots.get(this);
		if (s.buffer && s.buffer.byteLength !== h.wasmMemorySize(s.hd)) detach(s);
		if (!s.buffer) {
			s.buffer = h.wasmMemoryBuffer(s.hd);
			s.ref = new WeakRef(this);
			attached.add(s.ref);
		}
		return s.buffer;
	}
	grow(delta) {
		const s = slots.get(this);
		const prev = h.wasmMemoryGrow(s.hd, pages({ delta }, 'delta', 'WebAssembly.Memory.grow()'));
		if (s.buffer) detach(s);
		return prev;
	}
}

const types = { i32: 'i', i64: 'I', f32: 'f', f64: 'F', externref: 'e', anyfunc: 'r', funcref: 'r' };
const typeNames = { i: 'i32', I: 'i64', f: 'f32', F: 'f64', e: 'externref', r: 'funcref' };

class Global {
	constructor(desc, v) {
		if (!new.target) throw new TypeError("WebAssembly.Global must be invoked with 'new'");
		if (desc === null || typeof desc !== 'object') throw new TypeError('WebAssembly.Global(): Argument 0 must be a global descriptor');
		const type = types[String(desc.value)];
		if (!type) throw new TypeError("WebAssembly.Global(): Descriptor property 'value' must be a WebAssembly type");
		const mutable = !!desc.mutable;
		const init = v === undefined ? (type === 'I' ? 0n : type === 'e' || type === 'r' ? null : 0) : v;
		slots.set(this, { hd: h.wasmGlobalNew(type, mutable, toWasm(type, init)), type, mutable });
	}
	get value() {
		const s = slots.get(this);
		return fromWasm(s.type, h.wasmGlobalGet(s.hd));
	}
	set value(v) {
		const s = slots.get(this);
		if (!s.mutable) throw new TypeError("set WebAssembly.Global.value): Can't set the value of an immutable global.");
		h.wasmGlobalSet(s.hd, toWasm(s.type, v));
	}
	valueOf() { return this.value; }
	get [Symbol.toStringTag]() { return 'WebAssembly.Global'; }
}

class Table {
	constructor(desc, value) {
		if (!new.target) throw new TypeError("WebAssembly.Table must be invoked with 'new'");
		if (desc === null || typeof desc !== 'object') throw new TypeError('WebAssembly.Table(): Argument 0 must be a table descriptor');
		const type = types[String(desc.element)];
		if (type !== 'r' && type !== 'e') throw new TypeError("WebAssembly.Table(): Descriptor property 'element' must be a WebAssembly reference type");
		const initial = pages(desc, 'initial', 'WebAssembly.Table()');
		if (initial === undefined) throw new TypeError("WebAssembly.Table(): Property 'initial' is required");
		const maximum = pages(desc, 'maximum', 'WebAssembly.Table()');
		slots.set(this, { hd: h.wasmTableNew(type, initial, maximum ?? -1), type, fns: new Map() });
		if (value !== undefined && value !== null) for (let i = 0; i < initial; i++) this.set(i, value);
	}
	get length() { return h.wasmTableSize(slots.get(this).hd); }
	get(i) {
		const s = slots.get(this);
		i = Number(i) >>> 0;
		const v = h.wasmTableGet(s.hd, i);
		if (s.type !== 'r' || v === null) return v;
		const seen = s.fns.get(i)?.deref();
		if (seen && defKeys.get(seen) === v[2]) return seen;
		const fn = exported(v[0], v[1], String(v[3]), '', v[2]);
		s.fns.set(i, new WeakRef(fn));
		return fn;
	}
	set(i, v = null) {
		const s = slots.get(this);
		i = Number(i) >>> 0;
		h.wasmTableSet(s.hd, i, s.type === 'r' && v !== null ? fnHandles.get(v) ?? v : v);
		if (s.type === 'r') {
			if (v === null) s.fns.delete(i);
			else s.fns.set(i, new WeakRef(v));
		}
	}
	grow(delta, value) {
		const s = slots.get(this);
		const prev = h.wasmTableGrow(s.hd, Number(delta) >>> 0);
		if (value !== undefined && value !== null) for (let i = prev; i < prev + delta; i++) this.set(i, value);
		return prev;
	}
}

for (const [C, tag] of [[Module, 'WebAssembly.Module'], [Instance, 'WebAssembly.Instance'], [Memory, 'WebAssembly.Memory'], [Table, 'WebAssembly.Table']])
	Object.defineProperty(C.prototype, Symbol.toStringTag, { configurable: true, value: tag });

async function sourceBytes(source, what) {
	source = await source;
	if (!(source instanceof g.Response)) throw new TypeError(`${what}: Argument 0 must be provided and must be a Response`);
	const type = source.headers.get('content-type');
	if (type === null || type.split(';')[0].trim().toLowerCase() !== 'application/wasm')
		throw new TypeError(`${what}: Incorrect response MIME type. Expected 'application/wasm'.`);
	if (!source.ok) throw new TypeError(`${what}: HTTP status code is not ok`);
	return source.arrayBuffer();
}

const WebAssembly = {
	Module, Instance, Memory, Table, Global, CompileError, LinkError, RuntimeError,
	validate(bytes) { return h.wasmValidate(bytesOf(bytes, 'WebAssembly.validate()')); },
	async compile(bytes) { return wrap(Module, compile(bytesOf(bytes, 'WebAssembly.compile()'), 'WebAssembly.compile()')); },
	async instantiate(source, importObject) {
		const who = 'WebAssembly.instantiate()';
		if (source instanceof Module) return wrap(Instance, { exports: instantiate(source, importObject, who) });
		const module = wrap(Module, compile(bytesOf(source, who), who));
		await null;
		return { module, instance: wrap(Instance, { exports: instantiate(module, importObject, who) }) };
	},
	async compileStreaming(source) {
		const who = 'WebAssembly.compileStreaming()';
		return wrap(Module, compile(await sourceBytes(source, who), who));
	},
	async instantiateStreaming(source, importObject) {
		const who = 'WebAssembly.instantiateStreaming()';
		const module = wrap(Module, compile(await sourceBytes(source, who), who));
		return { module, instance: wrap(Instance, { exports: instantiate(module, importObject, who) }) };
	},
};
for (const k of Object.keys(WebAssembly)) Object.defineProperty(WebAssembly, k, { enumerable: false });
Object.defineProperty(WebAssembly, Symbol.toStringTag, { configurable: true, value: 'WebAssembly' });

return { WebAssembly };
})
