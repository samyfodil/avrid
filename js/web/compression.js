// CompressionStream and DecompressionStream, transform streams of bytes
// through the host's deflate, deflate-raw and gzip, as Chrome has them.
(function (h, g, api, shared) {
'use strict';
const { needs } = api;
const formats = ['deflate', 'deflate-raw', 'gzip'];

// pair is the readable and writable of a stream that compresses, or with
// decompress decompresses, format, the constructor of interface name.
function pair(name, format, decompress, argc) {
	needs(name, 1, argc);
	const f = String(format);
	if (!formats.includes(f)) throw new TypeError(`Failed to construct '${name}': Unsupported compression format: '${f}'`);
	let id = 0;
	const free = () => {
		if (id) h.zFree(id);
		id = 0;
	};
	const ts = new g.TransformStream({
		transform(chunk, c) {
			let bytes;
			if (ArrayBuffer.isView(chunk)) bytes = new Uint8Array(chunk.buffer, chunk.byteOffset, chunk.byteLength);
			else if (chunk instanceof ArrayBuffer) bytes = new Uint8Array(chunk);
			else throw new TypeError("The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.");
			id ||= h.zNew(f, decompress);
			let out;
			try {
				out = h.zWrite(id, bytes);
			} catch (e) {
				id = 0;
				throw e;
			}
			if (out.byteLength) c.enqueue(new Uint8Array(out));
		},
		flush(c) {
			id ||= h.zNew(f, decompress);
			const n = id;
			id = 0;
			const out = h.zEnd(n);
			if (out.byteLength) c.enqueue(new Uint8Array(out));
		},
		cancel: free,
	});
	return [ts.readable, ts.writable];
}

class CompressionStream {
	#readable;
	#writable;
	constructor(format) { [this.#readable, this.#writable] = pair('CompressionStream', format, false, arguments.length); }
	get readable() { return this.#readable; }
	get writable() { return this.#writable; }
}
class DecompressionStream {
	#readable;
	#writable;
	constructor(format) { [this.#readable, this.#writable] = pair('DecompressionStream', format, true, arguments.length); }
	get readable() { return this.#readable; }
	get writable() { return this.#writable; }
}

return { CompressionStream, DecompressionStream };
})
