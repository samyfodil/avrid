const out = [];
const log = (...a) => out.push(a.map(v => typeof v === 'string' ? v : (() => { try { return JSON.stringify(v, (k, x) => typeof x === 'bigint' ? x + 'n' : x); } catch { return String(v); } })()).join(' '));
const from = a => new ReadableStream({ start(c) { for (const x of a) c.enqueue(x); c.close(); } });
const t = async (name, fn) => { try { log(name, await fn()); } catch (e) { log(name, 'THROW', e?.name, e?.message); } };
(async () => {
// URL
await t('url1', () => { const u = new URL('HTTP://ExAmple.com:80/a/../b?x=1 2#f g'); return [u.href, u.host, u.pathname, u.search, u.hash, u.origin]; });
await t('url2', () => new URL('//foo/bar', 'https://a.b/c').href);
await t('url3', () => { const u = new URL('https://x.y/?a=1&b=2&a=3'); u.searchParams.append('c', 'd e'); u.searchParams.delete('a'); return [u.href, [...u.searchParams].join(';')]; });
await t('url4', () => { const u = new URL('https://x.y/p'); u.port = '8080'; u.hostname = 'z.w'; u.hash = 'h'; u.protocol = 'http'; return u.href; });
await t('url5', () => new URL('not a url'));
await t('url6', () => [URL.canParse('a:b'), URL.canParse('/x'), URL.canParse('/x', 'https://a'), String(URL.parse('x'))]);
await t('url7', () => { const p = new URLSearchParams('b=2&a=1&a=0&%20x=%zz'); p.sort(); return [p.toString(), p.size, p.has('a', '0'), p.getAll('a')]; });
await t('url8', () => new URL('https://münchen.de/ä?ö#ü').href);
await t('url9', () => [new URL('http://[::ffff:1.2.3.4]/').host, new URL('http://0x7f.1/').host]);
await t('url10', () => Object.prototype.toString.call(new URL('a:b')) + JSON.stringify(new URL('a:b')));
// encoding
await t('enc1', () => Array.from(new TextEncoder().encode('aé😀\ud800')));
await t('enc2', () => { const d = new TextDecoder(); return [d.decode(new Uint8Array([0xe2, 0x82]), { stream: true }), d.decode(new Uint8Array([0xac, 0x41]))]; });
await t('enc3', () => new TextDecoder().decode(new Uint8Array([0xef, 0xbb, 0xbf, 0x61, 0xe2, 0x82, 0x41, 0xff, 0xf0, 0x9f, 0x98])));
await t('enc4', () => new TextDecoder('utf-8', { fatal: true }).decode(new Uint8Array([0xff])));
await t('enc5', () => [new TextDecoder('latin1').encoding, new TextDecoder('utf-16le').decode(new Uint8Array([0x61, 0, 0x3d, 0xd8, 0, 0xde])), new TextDecoder('windows-1252').decode(new Uint8Array([0x80, 0x9f]))]);
await t('enc6', () => new TextDecoder('nope'));
await t('enc7', () => { const a = new Uint8Array(5); return [new TextEncoder().encodeInto('hé€', a), Array.from(a)]; });
await t('enc8', async () => { const s = new Blob(['héllo']).stream().pipeThrough(new TextDecoderStream()); let r = ''; for await (const c of s) r += c; return r; });
// blob
await t('blob1', async () => { const b = new Blob(['ab', new Uint8Array([99, 100]), new Blob(['e'])], { type: 'Text/Plain' }); return [b.size, b.type, await b.slice(1, -1).text(), await b.slice(-2).text()]; });
await t('blob2', async () => { const f = new File(['x'], 'n.txt', { type: 'a/b', lastModified: 5 }); return [f.name, f.lastModified, f.type, f instanceof Blob, Object.prototype.toString.call(f)]; });
await t('blob3', async () => Array.from(new Uint8Array(await new Blob(['a\r\nb\rc'], { endings: 'native' }).arrayBuffer())));
// streams
await t('rs1', async () => { const rs = new ReadableStream({ start(c) { c.enqueue(1); c.enqueue(2); c.close(); } }); const r = rs.getReader(); return [await r.read(), await r.read(), await r.read()]; });
await t('rs2', async () => { let i = 0; const rs = new ReadableStream({ pull(c) { if (i < 3) c.enqueue(i++); else c.close(); } }, { highWaterMark: 0 }); const a = []; for await (const v of rs) a.push(v); return a; });
await t('rs3', async () => { const [a, b] = from([1, 2, 3]).tee(); const x = [], y = []; for await (const v of a) x.push(v); for await (const v of b) y.push(v); return [x, y]; });
await t('rs4', async () => { const chunks = []; const ws = new WritableStream({ write(c) { chunks.push(c); } }); await from(['a', 'b']).pipeThrough(new TransformStream({ transform(c, ctl) { ctl.enqueue(c.toUpperCase()); } })).pipeTo(ws); return chunks; });
await t('rs5', async () => { const rs = new ReadableStream({ type: 'bytes', start(c) { c.enqueue(new Uint8Array([1, 2, 3, 4, 5])); c.close(); } }); const r = rs.getReader({ mode: 'byob' }); const a = await r.read(new Uint8Array(3)); const b = await r.read(new Uint8Array(3)); const c = await r.read(new Uint8Array(3)); return [Array.from(a.value), a.done, Array.from(b.value), Array.from(c.value), c.done]; });
await t('rs6', async () => { const rs = new ReadableStream({ start(c) { c.error(new TypeError('boom')); } }); try { await rs.getReader().read(); } catch (e) { return e.message; } });
await t('rs7', async () => { const rs = new ReadableStream(); rs.getReader(); return [rs.locked, await rs.cancel().catch(e => e.name)]; });
await t('ws1', async () => { const log2 = []; const ws = new WritableStream({ write(c) { log2.push('w' + c); return new Promise(r => setTimeout(r, 1)); }, close() { log2.push('close'); } }, { highWaterMark: 2 }); const w = ws.getWriter(); log2.push(w.desiredSize); w.write(1); log2.push(w.desiredSize); w.write(2); log2.push(w.desiredSize); await w.close(); return log2; });
await t('ws2', async () => { const ws = new WritableStream({ write() { throw new Error('bad'); } }); const w = ws.getWriter(); const e = await w.write(1).catch(e => e.message); return [e, await w.closed.catch(e => e.message)]; });
await t('ts1', async () => { const ts = new TransformStream(); const w = ts.writable.getWriter(); w.write('x'); w.close(); const r = ts.readable.getReader(); return [await r.read(), await r.read()]; });
await t('rsfrom', () => typeof ReadableStream.from);
await t('qs', () => [new CountQueuingStrategy({ highWaterMark: 3 }).size(), new ByteLengthQueuingStrategy({ highWaterMark: 1 }).size(new Uint8Array(7))]);
// fetch classes
await t('hd1', () => { const h = new Headers([['B', '1'], ['a', ' 2 '], ['b', '3'], ['Set-Cookie', 'x'], ['set-cookie', 'y']]); return [[...h], h.get('b'), h.getSetCookie()]; });
await t('hd2', () => new Headers({ 'a b': 'c' }));
await t('res1', async () => { const r = new Response('hi', { status: 201, statusText: 'Yo', headers: { X: '1' } }); return [r.status, r.ok, r.statusText, r.headers.get('content-type'), r.bodyUsed, await r.text(), r.bodyUsed, r.type]; });
await t('res2', async () => { const r = Response.json({ a: 1 }); return [r.headers.get('content-type'), await r.json()]; });
await t('res3', async () => { const r = new Response(new Uint8Array([1, 2])); const c = r.clone(); return [Array.from(new Uint8Array(await r.arrayBuffer())), Array.from(await c.bytes())]; });
await t('res4', () => new Response('x', { status: 99 }));
await t('res5', async () => { const r = new Response('x'); await r.text(); return await r.text(); });
await t('res6', async () => { const fd = new FormData(); fd.append('a', '1'); fd.append('f', new Blob(['zz'], { type: 't/x' }), 'n.bin'); const r = new Response(fd); const ct = r.headers.get('content-type'); const back = await r.formData(); return [ct.startsWith('multipart/form-data; boundary='), [...back].map(([k, v]) => k + '=' + (typeof v === 'string' ? v : v.name + ':' + v.type + ':' + v.size))]; });
await t('res7', async () => { const r = new Response(new ReadableStream({ start(c) { c.enqueue(new TextEncoder().encode('st')); c.close(); } })); return [r.body instanceof ReadableStream, await r.text()]; });
await t('res8', () => [Response.error().type, Response.error().status, Response.redirect('https://a.b/', 301).headers.get('location')]);
await t('fd1', () => { const fd = new FormData(); fd.append('a', 'x'); fd.set('a', 'y'); fd.append('b', new Blob(['q'])); return [fd.get('a'), fd.get('b').name, fd.has('c'), [...fd.keys()]]; });
// crypto
const hex = b => Array.from(new Uint8Array(b), x => x.toString(16).padStart(2, '0')).join('');
const te = new TextEncoder();
await t('dg', async () => [hex(await crypto.subtle.digest('SHA-1', te.encode('abc'))), hex(await crypto.subtle.digest({ name: 'sha-512' }, te.encode(''))).slice(0, 16)]);
await t('hmac', async () => { const k = await crypto.subtle.importKey('raw', te.encode('key'), { name: 'HMAC', hash: 'SHA-256' }, true, ['sign', 'verify']); const s = await crypto.subtle.sign('HMAC', k, te.encode('msg')); return [hex(s), await crypto.subtle.verify('HMAC', k, s, te.encode('msg')), k.algorithm, k.usages, await crypto.subtle.exportKey('jwk', k)]; });
await t('aes', async () => { const k = await crypto.subtle.importKey('raw', new Uint8Array(16), 'AES-GCM', false, ['encrypt', 'decrypt']); const iv = new Uint8Array(12); const c = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, k, te.encode('hello')); const p = await crypto.subtle.decrypt({ name: 'AES-GCM', iv }, k, c); const bad = await crypto.subtle.decrypt({ name: 'AES-GCM', iv }, k, new Uint8Array(c).fill(1)).catch(e => e.name + ':' + e.message); return [hex(c), new TextDecoder().decode(p), bad]; });
await t('cbc', async () => { const k = await crypto.subtle.importKey('raw', new Uint8Array(16).fill(1), 'AES-CBC', true, ['encrypt']); return hex(await crypto.subtle.encrypt({ name: 'AES-CBC', iv: new Uint8Array(16) }, k, te.encode('abc'))); });
await t('ctr', async () => { const k = await crypto.subtle.importKey('raw', new Uint8Array(16).fill(2), 'AES-CTR', true, ['encrypt']); return hex(await crypto.subtle.encrypt({ name: 'AES-CTR', counter: new Uint8Array(16).fill(255), length: 8 }, k, new Uint8Array(40))); });
await t('kw', async () => { const kek = await crypto.subtle.importKey('raw', new Uint8Array(16).fill(3), 'AES-KW', false, ['wrapKey', 'unwrapKey']); const k = await crypto.subtle.importKey('raw', new Uint8Array(16).fill(4), 'AES-GCM', true, ['encrypt']); const w = await crypto.subtle.wrapKey('raw', k, kek, 'AES-KW'); const u = await crypto.subtle.unwrapKey('raw', w, kek, 'AES-KW', 'AES-GCM', true, ['encrypt']); return [hex(w), hex(await crypto.subtle.exportKey('raw', u))]; });
await t('pbkdf2', async () => { const k = await crypto.subtle.importKey('raw', te.encode('pw'), 'PBKDF2', false, ['deriveBits', 'deriveKey']); return hex(await crypto.subtle.deriveBits({ name: 'PBKDF2', hash: 'SHA-256', salt: te.encode('salt'), iterations: 1000 }, k, 128)); });
await t('hkdf', async () => { const k = await crypto.subtle.importKey('raw', te.encode('ikm'), 'HKDF', false, ['deriveKey']); const d = await crypto.subtle.deriveKey({ name: 'HKDF', hash: 'SHA-256', salt: new Uint8Array(0), info: te.encode('i') }, k, { name: 'HMAC', hash: 'SHA-1', length: 64 }, true, ['sign']); return [d.algorithm, hex(await crypto.subtle.exportKey('raw', d))]; });
await t('ecdsa', async () => { const kp = await crypto.subtle.generateKey({ name: 'ECDSA', namedCurve: 'P-256' }, true, ['sign', 'verify']); const s = await crypto.subtle.sign({ name: 'ECDSA', hash: 'SHA-256' }, kp.privateKey, te.encode('m')); const j = await crypto.subtle.exportKey('jwk', kp.publicKey); const pub = await crypto.subtle.importKey('jwk', j, { name: 'ECDSA', namedCurve: 'P-256' }, true, ['verify']); return [s.byteLength, await crypto.subtle.verify({ name: 'ECDSA', hash: 'SHA-256' }, pub, s, te.encode('m')), kp.privateKey.type, kp.publicKey.usages, Object.keys(j).sort(), (await crypto.subtle.exportKey('raw', kp.publicKey)).byteLength, (await crypto.subtle.exportKey('spki', kp.publicKey)).byteLength]; });
await t('ecdh', async () => { const a = await crypto.subtle.generateKey({ name: 'ECDH', namedCurve: 'P-384' }, false, ['deriveBits']); const b = await crypto.subtle.generateKey({ name: 'ECDH', namedCurve: 'P-384' }, false, ['deriveBits']); const x = await crypto.subtle.deriveBits({ name: 'ECDH', public: b.publicKey }, a.privateKey, 384); const y = await crypto.subtle.deriveBits({ name: 'ECDH', public: a.publicKey }, b.privateKey, 384); return [x.byteLength, hex(x) === hex(y)]; });
await t('rsa', async () => { const kp = await crypto.subtle.generateKey({ name: 'RSA-PSS', modulusLength: 1024, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-256' }, true, ['sign', 'verify']); const s = await crypto.subtle.sign({ name: 'RSA-PSS', saltLength: 32 }, kp.privateKey, te.encode('m')); return [s.byteLength, await crypto.subtle.verify({ name: 'RSA-PSS', saltLength: 32 }, kp.publicKey, s, te.encode('m')), kp.publicKey.algorithm.modulusLength, Array.from(kp.publicKey.algorithm.publicExponent), (await crypto.subtle.exportKey('jwk', kp.privateKey)).alg]; });
await t('oaep', async () => { const kp = await crypto.subtle.generateKey({ name: 'RSA-OAEP', modulusLength: 1024, publicExponent: new Uint8Array([1, 0, 1]), hash: 'SHA-1' }, false, ['encrypt', 'decrypt']); const c = await crypto.subtle.encrypt('RSA-OAEP', kp.publicKey, te.encode('x')); return new TextDecoder().decode(await crypto.subtle.decrypt('RSA-OAEP', kp.privateKey, c)); });
await t('ed', async () => { const kp = await crypto.subtle.generateKey('Ed25519', true, ['sign', 'verify']); const s = await crypto.subtle.sign('Ed25519', kp.privateKey, te.encode('m')); return [s.byteLength, await crypto.subtle.verify('Ed25519', kp.publicKey, s, te.encode('m')), kp.publicKey.algorithm]; });
await t('x25519', async () => { const a = await crypto.subtle.generateKey('X25519', true, ['deriveBits']); const b = await crypto.subtle.generateKey('X25519', true, ['deriveBits']); const x = await crypto.subtle.deriveBits({ name: 'X25519', public: b.publicKey }, a.privateKey, 256); return [x.byteLength, (await crypto.subtle.exportKey('raw', a.publicKey)).byteLength]; });
await t('cerr', async () => [await crypto.subtle.digest('MD5', new Uint8Array()).catch(e => e.name + ':' + e.message), await crypto.subtle.importKey('raw', new Uint8Array(5), 'AES-GCM', true, ['encrypt']).catch(e => e.name + ':' + e.message), await crypto.subtle.importKey('raw', new Uint8Array(16), 'AES-GCM', true, ['sign']).catch(e => e.name + ':' + e.message)]);
await t('ckey', () => [String(crypto.subtle), typeof CryptoKey, Object.prototype.toString.call(crypto.subtle)]);
// wasm: (module (import "m" "f" (func $f (param i32) (result i32))) (memory (export "mem") 1 2) (global (export "g") (mut i32) (i32.const 7)) (func (export "add") (param i32 i32) (result i32) local.get 0 local.get 1 i32.add call $f) (func (export "big") (param i64) (result i64) local.get 0 i64.const 1 i64.add) (func (export "trap") unreachable) (func (export "grow") (result i32) i32.const 1 memory.grow))
const wasmBytes = new Uint8Array([0,97,115,109,1,0,0,0,1,24,5,96,1,127,1,127,96,2,127,127,1,127,96,1,126,1,126,96,0,0,96,0,1,127,2,7,1,1,109,1,102,0,0,3,5,4,1,2,3,4,5,4,1,1,1,2,6,6,1,127,1,65,7,11,7,37,6,3,109,101,109,2,0,1,103,3,0,3,97,100,100,0,1,3,98,105,103,0,2,4,116,114,97,112,0,3,4,103,114,111,119,0,4,10,30,4,9,0,32,0,32,1,106,16,0,11,7,0,32,0,66,1,124,11,3,0,0,11,6,0,65,1,64,0,11]);
await t('wasm1', async () => { const { module, instance } = await WebAssembly.instantiate(wasmBytes, { m: { f: x => x * 10 } }); const e = instance.exports; return [WebAssembly.Module.exports(module), WebAssembly.Module.imports(module), e.add(2, 3), e.big(41n), e.g.value, e.mem.buffer.byteLength, e.add.length, e.add.name]; });
await t('wasm2', async () => { const { instance } = await WebAssembly.instantiate(wasmBytes, { m: { f: x => x } }); try { instance.exports.trap(); } catch (e) { return [e instanceof WebAssembly.RuntimeError, e.message]; } });
await t('wasm3', async () => { const { instance } = await WebAssembly.instantiate(wasmBytes, { m: { f: x => { throw new Error('inner'); } } }); try { instance.exports.add(1, 2); } catch (e) { return e.message; } });
await t('wasm4', async () => { const { instance } = await WebAssembly.instantiate(wasmBytes, { m: { f: x => x } }); const e = instance.exports; const b = e.mem.buffer; const r = e.grow(); return [r, b.byteLength, e.mem.buffer.byteLength, e.mem.grow(0)]; });
await t('wasm5', async () => [WebAssembly.validate(wasmBytes), WebAssembly.validate(new Uint8Array([0, 97, 115, 109, 2, 0, 0, 0])), await WebAssembly.compile(new Uint8Array([1, 2, 3])).catch(e => e.name)]);
await t('wasm6', async () => { try { new WebAssembly.Instance(new WebAssembly.Module(wasmBytes), {}); } catch (e) { return [e.name, e.message]; } });
await t('wasm7', () => { const m = new WebAssembly.Memory({ initial: 1, maximum: 3 }); const g = new WebAssembly.Global({ value: 'i64', mutable: true }, 5n); g.value = 6n; return [m.buffer.byteLength, m.grow(1), m.buffer.byteLength, g.value, String(WebAssembly), new WebAssembly.Table({ element: 'anyfunc', initial: 2 }).length]; });
await t('wasm8', async () => { const { instance: a } = await WebAssembly.instantiate(wasmBytes, { m: { f: x => x + 1 } }); const { instance: b } = await WebAssembly.instantiate(wasmBytes, { m: { f: a.exports.add } }); return 'mismatch'; });
console.log(out.join('\n'));
})();
