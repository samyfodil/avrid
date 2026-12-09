// SubtleCrypto and CryptoKey, of Web Cryptography: the Go side does the
// cryptography.
(function (h, g, api, internal) {
'use strict';
const { DOMException } = api;

const keys = new WeakMap();
const names = ['AES-CTR', 'AES-CBC', 'AES-GCM', 'AES-KW', 'HMAC', 'PBKDF2', 'HKDF', 'ECDSA', 'ECDH',
	'RSASSA-PKCS1-v1_5', 'RSA-PSS', 'RSA-OAEP', 'Ed25519', 'X25519', 'SHA-1', 'SHA-256', 'SHA-384', 'SHA-512'];
const rsa = ['RSASSA-PKCS1-v1_5', 'RSA-PSS', 'RSA-OAEP'];
const aes = ['AES-CTR', 'AES-CBC', 'AES-GCM', 'AES-KW'];
const families = { ECDSA: 'EC', ECDH: 'EC', 'RSASSA-PKCS1-v1_5': 'RSA', 'RSA-PSS': 'RSA', 'RSA-OAEP': 'RSA', Ed25519: 'Ed25519', X25519: 'X25519' };

const fail = (name, msg = '') => new DOMException(msg, name);
const notSupported = op => fail('NotSupportedError', (op ? `Failed to execute '${op}' on 'SubtleCrypto': ` : '') + 'Algorithm: Unrecognized name');

function normalize(alg, op) {
	if (typeof alg === 'string') alg = { name: alg };
	if (alg === null || typeof alg !== 'object') throw new TypeError('Algorithm: Not an object');
	const name = names.find(n => n.toLowerCase() === String(alg.name).toLowerCase());
	if (!name) throw notSupported(op);
	const out = { ...alg, name };
	if (alg.hash !== undefined) out.hash = normalize(alg.hash, op);
	return out;
}

function bytes(v, what = 'data') {
	if (v instanceof ArrayBuffer) return new Uint8Array(v.slice(0));
	if (ArrayBuffer.isView(v)) return new Uint8Array(v.buffer.slice(v.byteOffset, v.byteOffset + v.byteLength));
	throw new TypeError(`Failed to execute on 'SubtleCrypto': ${what} is not of type '(ArrayBuffer or ArrayBufferView)'.`);
}

// host calls the Go side, its errors as WebCrypto's.
function host(fn, ...args) {
	try { return fn(...args); } catch (e) {
		const m = /^(?:Error: )?(OperationError|DataError): ?(.*)$/.exec(String(e?.message ?? e));
		if (m) throw fail(m[1], m[1] === 'OperationError' ? '' : m[2]);
		throw e;
	}
}

class CryptoKey {
	constructor() { api.illegal('CryptoKey'); }
	get type() { return keys.get(this).type; }
	get extractable() { return keys.get(this).extractable; }
	get algorithm() { return keys.get(this).algorithm; }
	get usages() { return keys.get(this).usages; }
}
Object.defineProperty(CryptoKey.prototype, Symbol.toStringTag, { configurable: true, value: 'CryptoKey' });

function makeKey(type, extractable, algorithm, usages, data) {
	if (type !== 'public' && usages.length === 0) throw fail('SyntaxError', 'Usages cannot be empty when creating a key.');
	const k = Object.create(CryptoKey.prototype);
	keys.set(k, { type, extractable, algorithm: Object.freeze(algorithm), usages: Object.freeze([...usages]), data });
	return k;
}

const allowed = {
	'AES-CTR': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'], 'AES-CBC': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'],
	'AES-GCM': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'], 'AES-KW': ['wrapKey', 'unwrapKey'],
	HMAC: ['sign', 'verify'], PBKDF2: ['deriveKey', 'deriveBits'], HKDF: ['deriveKey', 'deriveBits'],
	ECDSA: ['sign', 'verify'], ECDH: ['deriveKey', 'deriveBits'], Ed25519: ['sign', 'verify'], X25519: ['deriveKey', 'deriveBits'],
	'RSASSA-PKCS1-v1_5': ['sign', 'verify'], 'RSA-PSS': ['sign', 'verify'], 'RSA-OAEP': ['encrypt', 'decrypt', 'wrapKey', 'unwrapKey'],
};
const publicUsages = { ECDSA: ['verify'], Ed25519: ['verify'], 'RSASSA-PKCS1-v1_5': ['verify'], 'RSA-PSS': ['verify'], 'RSA-OAEP': ['encrypt', 'wrapKey'], ECDH: [], X25519: [] };

function checkUsages(name, usages, type) {
	usages = [...usages];
	let ok = allowed[name];
	if (type === 'public') ok = publicUsages[name];
	else if (type === 'private') ok = ok.filter(u => !publicUsages[name].includes(u));
	for (const u of usages) if (!ok.includes(u)) throw fail('SyntaxError', 'Cannot create a key using the specified key usages.');
	return [...new Set(usages)];
}

function use(key, usage, alg) {
	const k = keys.get(key);
	if (!k) throw new TypeError("Failed to execute on 'SubtleCrypto': parameter is not of type 'CryptoKey'.");
	if (alg && k.algorithm.name !== alg.name) throw fail('InvalidAccessError', 'key.algorithm does not match that of operation');
	if (!k.usages.includes(usage)) throw fail('InvalidAccessError', 'key.usages does not permit this operation');
	return k;
}

const blockBits = hash => (hash === 'SHA-384' || hash === 'SHA-512' ? 1024 : 512);
const b64url = b => b.toBase64({ alphabet: 'base64url', omitPadding: true });
const fromB64url = s => Uint8Array.fromBase64(String(s), { alphabet: 'base64url' });
const jwkAlg = {
	'AES-CTR': n => `A${n}CTR`, 'AES-CBC': n => `A${n}CBC`, 'AES-GCM': n => `A${n}GCM`, 'AES-KW': n => `A${n}KW`,
	HMAC: (n, hash) => ({ 'SHA-1': 'HS1', 'SHA-256': 'HS256', 'SHA-384': 'HS384', 'SHA-512': 'HS512' })[hash],
};

function secretKey(alg, raw, extractable, usages) {
	const name = alg.name;
	if (aes.includes(name)) {
		if (![16, 24, 32].includes(raw.length)) throw fail('DataError', 'AES key data must be 128 or 256 bits');
		return makeKey('secret', extractable, { name, length: raw.length * 8 }, checkUsages(name, usages), raw);
	}
	if (name === 'HMAC') {
		if (!alg.hash) throw new TypeError("Failed to execute 'importKey' on 'SubtleCrypto': HmacImportParams: hash: Missing required property");
		if (raw.length === 0) throw fail('DataError', 'HMAC key data must not be empty');
		return makeKey('secret', extractable, { name, hash: { name: alg.hash.name }, length: alg.length ?? raw.length * 8 }, checkUsages(name, usages), raw);
	}
	if (name === 'PBKDF2' || name === 'HKDF') {
		if (extractable) throw fail('SyntaxError', `${name} keys are not extractable`);
		return makeKey('secret', false, { name }, checkUsages(name, usages), raw);
	}
	throw notSupported();
}

function asymmetricAlgorithm(alg, info) {
	const name = alg.name;
	if (families[name] === 'EC') return { name, namedCurve: info[1] };
	if (families[name] === 'RSA')
		return { name, modulusLength: info[1], publicExponent: fromB64url(info[2]), hash: { name: alg.hash.name } };
	return { name };
}

async function importKey(format, keyData, alg, extractable, usages, op = 'importKey') {
	alg = normalize(alg, op);
	extractable = !!extractable;
	const name = alg.name;
	if (format === 'raw' || (format === 'jwk' && keyData?.kty === 'oct')) {
		let raw;
		if (format === 'jwk') {
			if (keyData.ext === false && extractable) throw fail('DataError', 'The JWK "ext" member was inconsistent with that specified by the Web Crypto call');
			raw = fromB64url(keyData.k);
			const want = jwkAlg[name]?.(raw.length * 8, alg.hash?.name);
			if (keyData.alg !== undefined && want && keyData.alg !== want) throw fail('DataError', 'The JWK "alg" member was inconsistent with that specified by the Web Crypto call');
		} else raw = bytes(keyData, 'keyData');
		if (families[name] && format === 'raw') {
			const [type, der, info] = host(h.cImport, 'raw', families[name], raw, '', alg.namedCurve ?? '');
			return makeKey(type, extractable, asymmetricAlgorithm(alg, info), checkUsages(name, usages, type), new Uint8Array(der));
		}
		return secretKey(alg, raw, extractable, usages);
	}
	if (!families[name]) throw notSupported();
	if (families[name] === 'RSA' && !alg.hash) throw new TypeError("Failed to execute 'importKey' on 'SubtleCrypto': RsaHashedImportParams: hash: Missing required property");
	let data = new Uint8Array(0), text = '';
	if (format === 'jwk') text = JSON.stringify(keyData);
	else if (format === 'spki' || format === 'pkcs8') data = bytes(keyData, 'keyData');
	else throw new TypeError(`Failed to execute 'importKey' on 'SubtleCrypto': The provided value '${format}' is not a valid enum value of type KeyFormat.`);
	const [type, der, info] = host(h.cImport, format, families[name], data, text, alg.namedCurve ?? '');
	return makeKey(type, extractable, asymmetricAlgorithm(alg, info), checkUsages(name, usages, type), new Uint8Array(der));
}

const sortJWK = j => Object.fromEntries(Object.entries(j).sort(([a], [b]) => (a < b ? -1 : 1)));

async function exportKey(format, key, op = 'exportKey') {
	const k = keys.get(key);
	if (!k) throw new TypeError("Failed to execute 'exportKey' on 'SubtleCrypto': parameter 2 is not of type 'CryptoKey'.");
	if (!k.extractable) throw fail('InvalidAccessError', `Failed to execute '${op}' on 'SubtleCrypto': key is not extractable`);
	const name = k.algorithm.name;
	if (k.type === 'secret') {
		if (format === 'raw') return k.data.slice().buffer;
		if (format === 'jwk') {
			const j = { kty: 'oct', k: b64url(k.data), key_ops: [...k.usages], ext: true };
			const alg = jwkAlg[name]?.(k.data.length * 8, k.algorithm.hash?.name);
			if (alg) j.alg = alg;
			return sortJWK(j);
		}
		throw fail('NotSupportedError', 'Unsupported export key format for algorithm');
	}
	if (format === 'spki' && k.type !== 'public' || format === 'pkcs8' && k.type !== 'private' || format === 'raw' && k.type !== 'public')
		throw fail('InvalidAccessError', 'The key is not of the expected type');
	const out = host(h.cExport, format, k.type, k.data);
	if (format !== 'jwk') return out;
	const j = JSON.parse(out);
	j.key_ops = [...k.usages];
	j.ext = true;
	if (families[name] === 'RSA') {
		const bits = { 'SHA-1': '1', 'SHA-256': '256', 'SHA-384': '384', 'SHA-512': '512' }[k.algorithm.hash.name];
		j.alg = { 'RSASSA-PKCS1-v1_5': 'RS', 'RSA-PSS': 'PS', 'RSA-OAEP': 'RSA-OAEP' }[name] + (name === 'RSA-OAEP' ? (bits === '1' ? '' : '-' + bits) : bits);
	}
	if (name === 'Ed25519') j.alg = 'Ed25519';
	return sortJWK(j);
}

async function generateKey(alg, extractable, usages) {
	alg = normalize(alg, 'generateKey');
	const name = alg.name;
	extractable = !!extractable;
	if (aes.includes(name)) {
		if (![128, 192, 256].includes(alg.length)) throw fail('OperationError', 'AES key length must be 128 or 256 bits');
		return secretKey(alg, crypto.getRandomValues(new Uint8Array(alg.length / 8)), extractable, usages);
	}
	if (name === 'HMAC') {
		if (!alg.hash) throw new TypeError("Failed to execute 'generateKey' on 'SubtleCrypto': HmacKeyGenParams: hash: Missing required property");
		const bits = alg.length ?? blockBits(alg.hash.name);
		return secretKey(alg, crypto.getRandomValues(new Uint8Array(Math.ceil(bits / 8))), extractable, usages);
	}
	if (!families[name]) throw notSupported();
	const fam = families[name];
	const [priv, pub] = host(h.cGenerate, fam, alg.namedCurve ?? '', alg.modulusLength ?? 0, alg.publicExponent ? bytes(alg.publicExponent) : new Uint8Array(0));
	const info = host(h.cInfo, 'public', pub);
	const a = asymmetricAlgorithm(alg, info);
	usages = [...usages];
	const pubUsages = usages.filter(u => publicUsages[name].includes(u));
	const privUsages = usages.filter(u => !publicUsages[name].includes(u));
	checkUsages(name, usages);
	if (privUsages.length === 0) throw fail('SyntaxError', 'Usages cannot be empty when creating a key.');
	return {
		publicKey: makeKey('public', true, a, pubUsages, new Uint8Array(pub)),
		privateKey: makeKey('private', extractable, a, privUsages, new Uint8Array(priv)),
	};
}

function crypt(encrypt, alg, k, data) {
	const name = alg.name;
	if (name === 'RSA-OAEP') return host(h.cOAEP, encrypt, k.algorithm.hash.name, k.data, data, alg.label ? bytes(alg.label) : new Uint8Array(0));
	if (name === 'AES-GCM') {
		const tag = alg.tagLength ?? 128;
		if (![32, 64, 96, 104, 112, 120, 128].includes(tag)) throw fail('OperationError', 'The tag length is invalid: Must be 32, 64, 96, 104, 112, 120, or 128 bits');
		return host(h.cAES, name, encrypt, k.data, data, bytes(alg.iv, 'iv'), tag, alg.additionalData ? bytes(alg.additionalData) : new Uint8Array(0));
	}
	if (name === 'AES-CBC') return host(h.cAES, name, encrypt, k.data, data, bytes(alg.iv, 'iv'), 0, new Uint8Array(0));
	if (name === 'AES-CTR') return host(h.cAES, name, encrypt, k.data, data, bytes(alg.counter, 'counter'), alg.length, new Uint8Array(0));
	if (name === 'AES-KW') return host(h.cAES, name, encrypt, k.data, data, new Uint8Array(0), 0, new Uint8Array(0));
	throw notSupported();
}

function deriveBits(alg, key, length) {
	const name = alg.name;
	const k = keys.get(key);
	if (name === 'PBKDF2') {
		if (!length || length % 8) throw fail('OperationError', 'length must be a multiple of 8 bits and greater than 0');
		if (!(alg.iterations > 0)) throw fail('OperationError', 'PBKDF2 requires iterations > 0');
		return host(h.cPBKDF2, alg.hash.name, k.data, bytes(alg.salt, 'salt'), alg.iterations, length);
	}
	if (name === 'HKDF') {
		if (length === null || length % 8) throw fail('OperationError', 'length must be a multiple of 8 bits');
		return host(h.cHKDF, alg.hash.name, k.data, bytes(alg.salt, 'salt'), bytes(alg.info, 'info'), length);
	}
	if (name === 'ECDH' || name === 'X25519') {
		const pub = keys.get(alg.public);
		if (!pub || pub.type !== 'public' || pub.algorithm.name !== name) throw fail('InvalidAccessError', 'The public key is not valid for this operation');
		const out = new Uint8Array(host(h.cDerive, k.data, pub.data));
		if (length === null || length === undefined) return out.buffer;
		if (length > out.length * 8) throw fail('OperationError', `Length specified for ${name} key derivation is too large. Maximum allowed is ${out.length * 8} bits`);
		const n = Math.ceil(length / 8), res = out.slice(0, n);
		if (length % 8) res[n - 1] &= 0xff << (8 - length % 8);
		return res.buffer;
	}
	throw notSupported();
}

function derivedLength(alg) {
	if (aes.includes(alg.name)) {
		if (![128, 192, 256].includes(alg.length)) throw fail('OperationError', 'AES key length must be 128 or 256 bits');
		return alg.length;
	}
	if (alg.name === 'HMAC') return alg.length ?? blockBits(alg.hash.name);
	if (alg.name === 'HKDF' || alg.name === 'PBKDF2') return null;
	throw notSupported();
}

class SubtleCrypto {
	constructor() { api.illegal('SubtleCrypto'); }
	async digest(alg, data) {
		alg = normalize(alg, 'digest');
		if (!alg.name.startsWith('SHA-')) throw notSupported('digest');
		return host(h.cDigest, alg.name, bytes(data));
	}
	async encrypt(alg, key, data) {
		alg = normalize(alg, 'encrypt');
		return crypt(true, alg, use(key, 'encrypt', alg), bytes(data));
	}
	async decrypt(alg, key, data) {
		alg = normalize(alg, 'decrypt');
		return crypt(false, alg, use(key, 'decrypt', alg), bytes(data));
	}
	async sign(alg, key, data) {
		alg = normalize(alg, 'sign');
		const k = use(key, 'sign', alg);
		data = bytes(data);
		if (alg.name === 'HMAC') return host(h.cHMAC, k.algorithm.hash.name, k.data, data);
		const hash = alg.name === 'ECDSA' ? alg.hash?.name : k.algorithm.hash?.name ?? '';
		return host(h.cSign, alg.name, hash ?? '', k.data, data, alg.saltLength ?? 0);
	}
	async verify(alg, key, signature, data) {
		alg = normalize(alg, 'verify');
		const k = use(key, 'verify', alg);
		signature = bytes(signature, 'signature');
		data = bytes(data);
		if (alg.name === 'HMAC') {
			const mac = new Uint8Array(host(h.cHMAC, k.algorithm.hash.name, k.data, data));
			return mac.length === signature.length && mac.every((v, i) => v === signature[i]);
		}
		const hash = alg.name === 'ECDSA' ? alg.hash?.name : k.algorithm.hash?.name ?? '';
		return h.cVerify(alg.name, hash ?? '', k.data, signature, data, alg.saltLength ?? 0);
	}
	generateKey(alg, extractable, usages) { return generateKey(alg, extractable, usages); }
	importKey(format, keyData, alg, extractable, usages) { return importKey(format, keyData, alg, extractable, usages); }
	exportKey(format, key) { return exportKey(format, key); }
	async deriveBits(alg, key, length) {
		alg = normalize(alg, 'deriveBits');
		use(key, 'deriveBits', alg);
		return deriveBits(alg, key, length);
	}
	async deriveKey(alg, key, derivedType, extractable, usages) {
		alg = normalize(alg, 'deriveKey');
		derivedType = normalize(derivedType, 'deriveKey');
		use(key, 'deriveKey', alg);
		const bits = deriveBits(alg, key, derivedLength(derivedType));
		return importKey('raw', bits, derivedType, extractable, usages);
	}
	async wrapKey(format, key, wrappingKey, alg) {
		alg = normalize(alg, 'wrapKey');
		const k = use(wrappingKey, 'wrapKey', alg);
		let data = await exportKey(format, key, 'wrapKey');
		data = format === 'jwk' ? new Uint8Array(h.encode(JSON.stringify(data))) : new Uint8Array(data);
		return crypt(true, alg, k, data);
	}
	async unwrapKey(format, wrapped, unwrappingKey, alg, unwrappedAlg, extractable, usages) {
		alg = normalize(alg, 'unwrapKey');
		const k = use(unwrappingKey, 'unwrapKey', alg);
		const data = crypt(false, alg, k, bytes(wrapped));
		const keyData = format === 'jwk' ? JSON.parse(new g.TextDecoder().decode(data)) : data;
		return importKey(format, keyData, unwrappedAlg, extractable, usages, 'unwrapKey');
	}
}
Object.defineProperty(SubtleCrypto.prototype, Symbol.toStringTag, { configurable: true, value: 'SubtleCrypto' });

internal.serializable(o => {
	const k = keys.get(o);
	return k && ['CryptoKey', [k.type, k.extractable, k.algorithm, [...k.usages], k.data]];
}, {
	CryptoKey: ([type, extractable, algorithm, usages, data]) => {
		const k = Object.create(CryptoKey.prototype);
		keys.set(k, { type, extractable, algorithm: Object.freeze(algorithm), usages: Object.freeze(usages), data });
		return k;
	},
});

const subtle = Object.create(SubtleCrypto.prototype);
return { CryptoKey, SubtleCrypto, subtle };
})
