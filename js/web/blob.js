// Blob and File, of the File API.
(function (h, g, api, internal) {
'use strict';

const blobs = new WeakMap();

function bytesOf(parts, endings, what) {
	if (parts === undefined) return new Uint8Array(0);
	if (parts === null || typeof parts !== 'object' || typeof parts[Symbol.iterator] !== 'function')
		throw new TypeError(`Failed to construct '${what}': The provided value cannot be converted to a sequence.`);
	const chunks = [];
	let n = 0;
	for (const p of parts) {
		let b;
		if (p instanceof Blob) b = blobs.get(p).bytes;
		else if (p instanceof ArrayBuffer) b = new Uint8Array(p.slice(0));
		else if (ArrayBuffer.isView(p)) b = new Uint8Array(p.buffer.slice(p.byteOffset, p.byteOffset + p.byteLength));
		else {
			let s = String(p);
			if (endings === 'native') s = s.replace(/\r\n|\r/g, '\n');
			b = new Uint8Array(h.encode(s));
		}
		chunks.push(b);
		n += b.length;
	}
	const out = new Uint8Array(n);
	let at = 0;
	for (const c of chunks) {
		out.set(c, at);
		at += c.length;
	}
	return out;
}

const typeOf = t => (t === undefined || /[^\x20-\x7e]/.test(t = String(t)) ? '' : t.toLowerCase());

class Blob {
	constructor(parts, options) {
		const endings = options?.endings ?? 'transparent';
		if (endings !== 'transparent' && endings !== 'native')
			throw new TypeError(`Failed to construct 'Blob': Failed to read the 'endings' property from 'BlobPropertyBag': The provided value '${endings}' is not a valid enum value of type EndingType.`);
		blobs.set(this, { bytes: bytesOf(parts, endings, new.target === File ? 'File' : 'Blob'), type: typeOf(options?.type) });
	}
	get size() { return blobs.get(this).bytes.length; }
	get type() { return blobs.get(this).type; }
	slice(start = 0, end, type) {
		const b = blobs.get(this).bytes;
		const n = b.length;
		const at = v => (v < 0 ? Math.max(n + v, 0) : Math.min(v, n));
		const lo = at(Math.trunc(Number(start)) || 0), hi = end === undefined ? n : at(Math.trunc(Number(end)) || 0);
		const out = Object.create(Blob.prototype);
		blobs.set(out, { bytes: b.slice(lo, Math.max(lo, hi)), type: typeOf(type) });
		return out;
	}
	text() { return Promise.resolve(new g.TextDecoder().decode(blobs.get(this).bytes)); }
	arrayBuffer() { return Promise.resolve(blobs.get(this).bytes.slice().buffer); }
	stream() {
		const b = blobs.get(this).bytes;
		let at = 0;
		return new g.ReadableStream({
			type: 'bytes',
			pull(c) {
				if (at >= b.length) {
					c.close();
					return;
				}
				const n = Math.min(65536, b.length - at);
				c.enqueue(b.slice(at, at + n));
				at += n;
			},
		});
	}
}
Object.defineProperty(Blob.prototype, Symbol.toStringTag, { configurable: true, value: 'Blob' });

const files = new WeakMap();

class File extends Blob {
	constructor(bits, name, options) {
		if (arguments.length < 2)
			throw new TypeError(`Failed to construct 'File': 2 arguments required, but only ${arguments.length} present.`);
		super(bits, options);
		files.set(this, { name: String(name), lastModified: options?.lastModified !== undefined ? Number(options.lastModified) : Date.now() });
	}
	get name() { return files.get(this).name; }
	get lastModified() { return files.get(this).lastModified; }
	get webkitRelativePath() { return files.get(this).path ?? ''; }
}
Object.defineProperty(File.prototype, Symbol.toStringTag, { configurable: true, value: 'File' });

internal.serializable(o => {
	const b = blobs.get(o);
	if (!b) return undefined;
	const f = files.get(o);
	return f ? ['File', [b.bytes, b.type, f.name, f.lastModified, f.path]] : ['Blob', [b.bytes, b.type]];
}, {
	Blob: ([bytes, type]) => {
		const o = Object.create(Blob.prototype);
		blobs.set(o, { bytes, type });
		return o;
	},
	File: ([bytes, type, name, lastModified, path]) => {
		const o = Object.create(File.prototype);
		blobs.set(o, { bytes, type });
		files.set(o, { name, lastModified, path });
		return o;
	},
});

internal.blobBytes = b => blobs.get(b)?.bytes;
// relativePath gives file f the path from the folder picked it was in.
internal.relativePath = (f, path) => { files.get(f).path = path; };
internal.blob = (bytes, type) => {
	const out = Object.create(Blob.prototype);
	blobs.set(out, { bytes, type: typeOf(type) });
	return out;
};

return { Blob, File };
})
