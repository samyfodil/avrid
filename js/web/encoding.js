// TextEncoder and TextDecoder, of the Encoding Standard, and their
// streams.
(function (h, g, api) {
'use strict';

const decoders = new WeakMap();

class TextEncoder {
	get encoding() { return 'utf-8'; }
	encode(input = '') { return new Uint8Array(h.encode(String(input))); }
	encodeInto(source, destination) {
		if (!(destination instanceof Uint8Array))
			throw new TypeError("Failed to execute 'encodeInto' on 'TextEncoder': parameter 2 is not of type 'Uint8Array'.");
		const [bytes, read] = h.encodeInto(String(source), destination.length);
		destination.set(new Uint8Array(bytes));
		return { read, written: bytes.byteLength };
	}
}
Object.defineProperty(TextEncoder.prototype, Symbol.toStringTag, { configurable: true, value: 'TextEncoder' });

const boms = { 'utf-8': [0xef, 0xbb, 0xbf], 'utf-16le': [0xff, 0xfe], 'utf-16be': [0xfe, 0xff] };

class TextDecoder {
	constructor(label = 'utf-8', options = {}) {
		const enc = h.encoding(String(label));
		if (enc === null || enc === 'replacement')
			throw new RangeError(`Failed to construct 'TextDecoder': The encoding label provided ('${label}') is invalid.`);
		decoders.set(this, {
			enc, fatal: !!options?.fatal, ignoreBOM: !!options?.ignoreBOM,
			pending: null, start: true,
		});
	}
	get encoding() { return decoders.get(this).enc; }
	get fatal() { return decoders.get(this).fatal; }
	get ignoreBOM() { return decoders.get(this).ignoreBOM; }
	decode(input, options) {
		const d = decoders.get(this);
		const stream = !!options?.stream;
		let bytes;
		if (input === undefined) bytes = new Uint8Array(0);
		else if (input instanceof ArrayBuffer || (typeof SharedArrayBuffer !== 'undefined' && input instanceof SharedArrayBuffer))
			bytes = new Uint8Array(input);
		else if (ArrayBuffer.isView(input)) bytes = new Uint8Array(input.buffer, input.byteOffset, input.byteLength);
		else throw new TypeError("Failed to execute 'decode' on 'TextDecoder': The provided value is not of type '(ArrayBuffer or ArrayBufferView)'.");
		if (d.pending) {
			const b = new Uint8Array(d.pending.length + bytes.length);
			b.set(d.pending);
			b.set(bytes, d.pending.length);
			bytes = b;
			d.pending = null;
		}
		const bom = boms[d.enc];
		if (d.start && bom && !d.ignoreBOM) {
			if (bytes.length < bom.length && stream && bom.slice(0, bytes.length).every((v, i) => bytes[i] === v)) {
				d.pending = bytes.slice();
				return '';
			}
			if (bom.every((v, i) => bytes[i] === v)) bytes = bytes.subarray(bom.length);
		}
		if (bytes.length > 0 || !stream) d.start = !stream;
		const [s, used] = h.decode(d.enc, bytes, d.fatal, !stream);
		if (used < bytes.length) d.pending = bytes.slice(used);
		if (!stream) {
			d.pending = null;
			d.start = true;
		}
		return s;
	}
}
Object.defineProperty(TextDecoder.prototype, Symbol.toStringTag, { configurable: true, value: 'TextDecoder' });

const pairs = new WeakMap();

class TextEncoderStream {
	constructor() {
		let high = '';
		const t = new g.TransformStream({
			transform(chunk, c) {
				let s = high + String(chunk);
				high = '';
				const last = s.charCodeAt(s.length - 1);
				if (last >= 0xd800 && last < 0xdc00) {
					high = s[s.length - 1];
					s = s.slice(0, -1);
				}
				if (s) c.enqueue(new Uint8Array(h.encode(s)));
			},
			flush(c) {
				if (high) c.enqueue(new Uint8Array([0xef, 0xbf, 0xbd]));
			},
		});
		pairs.set(this, t);
	}
	get encoding() { return 'utf-8'; }
	get readable() { return pairs.get(this).readable; }
	get writable() { return pairs.get(this).writable; }
}

class TextDecoderStream {
	constructor(label = 'utf-8', options = {}) {
		const d = new TextDecoder(label, options);
		const t = new g.TransformStream({
			transform(chunk, c) {
				const s = d.decode(chunk, { stream: true });
				if (s) c.enqueue(s);
			},
			flush(c) {
				const s = d.decode();
				if (s) c.enqueue(s);
			},
		});
		pairs.set(this, { t, d });
	}
	get encoding() { return pairs.get(this).d.encoding; }
	get fatal() { return pairs.get(this).d.fatal; }
	get ignoreBOM() { return pairs.get(this).d.ignoreBOM; }
	get readable() { return pairs.get(this).t.readable; }
	get writable() { return pairs.get(this).t.writable; }
}

return { TextEncoder, TextDecoder, TextEncoderStream, TextDecoderStream };
})
