const out = [];
const log = (...a) => out.push(a.map(v => typeof v === 'string' ? v : JSON.stringify(v)).join(' '));
const t = (name, fn) => { try { log(name, fn()); } catch (e) { log(name, 'THROW', e?.name, e?.message); } };
const at = async (name, fn) => { try { log(name, await fn()); } catch (e) { log(name, 'THROW', e?.name, e?.message); } };
const fl = d => ('value' in d ? (typeof d.value === 'function' ? `f:${d.value.name}/${d.value.length}${Object.hasOwn(d.value, 'prototype') ? 'p' : ''}` : 'v') :
	`a:${d.get ? d.get.name : '-'}/${d.set ? d.set.name : '-'}`) + (d.writable ? 'w' : '') + (d.enumerable ? 'e' : '') + (d.configurable ? 'c' : '');
const keys = o => Reflect.ownKeys(o).map(k => `${String(k)}=${fl(Object.getOwnPropertyDescriptor(o, k))}`).sort().join(' ');
const px = (c, x, y) => Array.from(c.getImageData(x, y, 1, 1).data);
const err = fn => { try { return fn(); } catch (e) { return e.name + ': ' + e.message; } };

t('globals', () => ['OffscreenCanvas', 'OffscreenCanvasRenderingContext2D'].map(n => typeof window[n] + ' ' + (window[n] ? window[n].length : '')));
t('shape', () => keys(OffscreenCanvas.prototype));
t('ctxshape', () => keys(OffscreenCanvasRenderingContext2D.prototype));
t('ctxonly', () => { const a = new Set(Reflect.ownKeys(CanvasRenderingContext2D.prototype).map(String)), b = new Set(Reflect.ownKeys(OffscreenCanvasRenderingContext2D.prototype).map(String));
	return [[...a].filter(k => !b.has(k)).sort(), [...b].filter(k => !a.has(k)).sort()]; });
t('chain', () => [Object.getPrototypeOf(OffscreenCanvas.prototype) === EventTarget.prototype, Object.getPrototypeOf(OffscreenCanvasRenderingContext2D.prototype) === Object.prototype,
	String(new OffscreenCanvas(1, 1)), String(new OffscreenCanvas(1, 1).getContext('2d'))]);
t('ctors', () => [err(() => new OffscreenCanvas()), err(() => new OffscreenCanvas(1)), err(() => OffscreenCanvas(1, 1)), err(() => new OffscreenCanvasRenderingContext2D()),
	err(() => new OffscreenCanvas(-1, 1)), err(() => { const c = new OffscreenCanvas(2.9, '7'); return [c.width, c.height]; }),
	err(() => { const c = new OffscreenCanvas(NaN, 1); return [c.width, c.height]; }), err(() => { const c = new OffscreenCanvas(0, 0); return [c.width, c.height]; })]);
t('size', () => { const c = new OffscreenCanvas(10, 10); const r = []; for (const v of [5, 0, 3.7, '9', -1, 2 ** 32, null]) r.push(err(() => { c.width = v; return c.width; })); return r; });
t('contexts', () => ['2d', 'webgl', 'webgpu', 'experimental-webgl', 'bogus', '2D'].map(k => err(() => { const c = new OffscreenCanvas(4, 4).getContext(k); return c === null ? 'null' : Object.prototype.toString.call(c); })));
t('noargs', () => err(() => new OffscreenCanvas(1, 1).getContext()));
t('same', () => { const c = new OffscreenCanvas(4, 4); const a = c.getContext('2d'); return [a === c.getContext('2d'), c.getContext('webgl'), a.canvas === c, a instanceof CanvasRenderingContext2D]; });
t('attrs', () => new OffscreenCanvas(4, 4).getContext('2d', { willReadFrequently: true }).getContextAttributes());
t('defaults', () => { const c = new OffscreenCanvas(4, 4).getContext('2d'); return [c.fillStyle, c.font, c.direction, c.lang, c.textAlign, c.isContextLost()]; });
t('font', () => ['2em serif', '150% serif', 'larger serif', '12px serif', 'bold 1rem Arial'].map(f => { const c = new OffscreenCanvas(4, 4).getContext('2d'); c.font = f; return c.font; }));
t('draw', () => { const c = new OffscreenCanvas(20, 20).getContext('2d'); c.fillStyle = '#c03'; c.fillRect(2, 2, 10, 10); c.fillStyle = 'rgba(0,0,255,0.5)'; c.fillRect(8, 8, 10, 10);
	return [px(c, 4, 4), px(c, 10, 10), px(c, 15, 15), px(c, 19, 0)]; });
t('resize', () => { const oc = new OffscreenCanvas(8, 8); const c = oc.getContext('2d'); c.fillStyle = 'red'; c.translate(2, 2); c.fillRect(0, 0, 4, 4); oc.width = 8;
	return [c.fillStyle, c.getTransform().e, px(c, 3, 3)]; });
t('measure', () => { const c = new OffscreenCanvas(4, 4).getContext('2d'); c.font = '20px sans-serif'; const m = c.measureText('Hello'); return [Math.round(m.width * 100) / 100, Math.round(m.actualBoundingBoxAscent)]; });
t('drawimage', () => { const oc = new OffscreenCanvas(6, 6); const o = oc.getContext('2d'); o.fillStyle = '#0a0'; o.fillRect(0, 0, 3, 6);
	const d = document.createElement('canvas'); d.width = d.height = 10; const c = d.getContext('2d'); c.drawImage(oc, 2, 2); return [px(c, 3, 4), px(c, 6, 4), px(c, 1, 1)]; });
t('drawempty', () => { const d = document.createElement('canvas').getContext('2d'); return [err(() => d.drawImage(new OffscreenCanvas(0, 5), 0, 0)), err(() => d.drawImage(new OffscreenCanvas(3, 3), 0, 0))]; });
t('pattern', () => { const oc = new OffscreenCanvas(2, 2); const o = oc.getContext('2d'); o.fillStyle = '#00f'; o.fillRect(0, 0, 1, 1);
	const c = new OffscreenCanvas(4, 4).getContext('2d'); c.fillStyle = c.createPattern(oc, 'repeat'); c.fillRect(0, 0, 4, 4); return [px(c, 0, 0), px(c, 1, 0), px(c, 2, 2), px(c, 3, 3)]; });
t('intoself', () => { const oc = new OffscreenCanvas(4, 4); const o = oc.getContext('2d'); o.fillStyle = 'red'; o.fillRect(0, 0, 2, 2); o.drawImage(oc, 2, 2); return [px(o, 3, 3), px(o, 1, 1)]; });
t('transfer', () => { const oc = new OffscreenCanvas(5, 3); const o = oc.getContext('2d'); o.fillStyle = 'red'; o.fillRect(0, 0, 5, 3);
	const b = oc.transferToImageBitmap(); const d = document.createElement('canvas'); d.width = d.height = 6; const c = d.getContext('2d'); c.drawImage(b, 0, 0);
	return [b instanceof ImageBitmap, b.width, b.height, px(c, 4, 2), px(o, 1, 1), oc.width, oc.height, o.fillStyle]; });
t('transfernone', () => err(() => new OffscreenCanvas(4, 4).transferToImageBitmap()));
t('transferzero', () => { const oc = new OffscreenCanvas(0, 4); oc.getContext('2d'); return err(() => { const b = oc.transferToImageBitmap(); return [b.width, b.height]; }); });
t('clone', () => [err(() => structuredClone(new OffscreenCanvas(2, 2))), err(() => { const oc = new OffscreenCanvas(2, 2); oc.getContext('2d'); return structuredClone(oc, { transfer: [oc] }); })]);
t('cloned', () => { const oc = new OffscreenCanvas(7, 3); const n = structuredClone(oc, { transfer: [oc] });
	return [n instanceof OffscreenCanvas, n.width, n.height, oc.width, oc.height, err(() => oc.getContext('2d')), err(() => { oc.width = 4; return oc.width; }), err(() => oc.transferToImageBitmap()), n.getContext('2d') !== null]; });
t('placeholder', () => { const el = document.createElement('canvas'); el.width = 30; el.height = 20; const oc = el.transferControlToOffscreen();
	return [oc instanceof OffscreenCanvas, oc.width, oc.height, err(() => el.getContext('2d')), err(() => { el.width = 5; return el.width; }), el.width, err(() => el.transferControlToOffscreen()),
		err(() => el.toDataURL().slice(0, 22)), err(() => document.createElement('canvas').getContext('2d').drawImage(el, 0, 0))]; });
t('placeholdered', () => { const el = document.createElement('canvas'); el.getContext('2d'); return err(() => el.transferControlToOffscreen()); });
t('events', () => { const oc = new OffscreenCanvas(1, 1); return [oc instanceof EventTarget, oc.oncontextlost, oc.oncontextrestored, 'oncontextlost' in oc]; });
t('webgl', () => { const oc = new OffscreenCanvas(4, 4); const gl = oc.getContext('webgl'); if (!gl) return null; gl.clearColor(0, 1, 0, 1); gl.clear(gl.COLOR_BUFFER_BIT);
	const p = new Uint8Array(4); gl.readPixels(1, 1, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, p); return [gl.canvas === oc, Array.from(p), oc.getContext('2d')]; });
(async () => {
	await at('blob', async () => { const oc = new OffscreenCanvas(3, 2); const o = oc.getContext('2d'); o.fillStyle = 'red'; o.fillRect(0, 0, 3, 2); const b = await oc.convertToBlob(); return [b.type, b.size > 0, Object.prototype.toString.call(b)]; });
	await at('blobtypes', async () => { const r = []; for (const o of [{ type: 'image/jpeg', quality: 0.5 }, { type: 'image/bogus' }, { type: 'IMAGE/PNG' }]) { const oc = new OffscreenCanvas(3, 2); oc.getContext('2d'); r.push((await oc.convertToBlob(o)).type); } return r; });
	await at('blobnone', async () => (await new OffscreenCanvas(3, 2).convertToBlob()).type);
	await at('blobzero', async () => { const oc = new OffscreenCanvas(0, 2); oc.getContext('2d'); return await oc.convertToBlob(); });
	await at('blobround', async () => { const oc = new OffscreenCanvas(3, 2); const o = oc.getContext('2d'); o.fillStyle = '#123456'; o.fillRect(0, 0, 3, 2);
		const b = await createImageBitmap(await oc.convertToBlob()); const c = new OffscreenCanvas(3, 2).getContext('2d'); c.drawImage(b, 0, 0); return [b.width, b.height, px(c, 1, 1)]; });
	await at('bitmap', async () => { const oc = new OffscreenCanvas(4, 3); const o = oc.getContext('2d'); o.fillStyle = 'blue'; o.fillRect(0, 0, 2, 3); const b = await createImageBitmap(oc);
		const c = new OffscreenCanvas(4, 3).getContext('2d'); c.drawImage(b, 0, 0); return [b.width, b.height, px(c, 1, 1), px(c, 3, 1), px(o, 1, 1)]; });
	await at('port', async () => { const { port1, port2 } = new MessageChannel(); const oc = new OffscreenCanvas(9, 4);
		const got = new Promise(r => port2.onmessage = e => r(e.data)); port1.postMessage({ oc }, [oc]); const d = await got; return [d.oc instanceof OffscreenCanvas, d.oc.width, d.oc.height, oc.width]; });
	await at('worker', async () => {
		const src = `onmessage = e => { const r = [typeof OffscreenCanvas, typeof OffscreenCanvasRenderingContext2D];
			const oc = e.data || new OffscreenCanvas(4, 4); const c = oc.getContext('2d'); c.fillStyle = 'red'; c.fillRect(0, 0, 4, 4);
			r.push(Array.from(c.getImageData(1, 1, 1, 1).data), oc.width); const b = oc.transferToImageBitmap(); postMessage([r, b], [b]); };`;
		const w = new Worker(URL.createObjectURL(new Blob([src], { type: 'text/javascript' })));
		const got = new Promise((r, j) => { w.onmessage = e => r(e.data); w.onerror = e => j(new Error(e.message)); });
		const oc = new OffscreenCanvas(6, 2); w.postMessage(oc, [oc]); const [r, b] = await got; w.terminate(); return [...r, b.width, b.height];
	});
	await at('shown', async () => { const el = document.createElement('canvas'); el.width = 8; el.height = 8; document.body.append(el); const oc = el.transferControlToOffscreen();
		const o = oc.getContext('2d'); o.fillStyle = '#f80'; o.fillRect(0, 0, 8, 8); await new Promise(r => requestAnimationFrame(() => setTimeout(r, 50)));
		const c = new OffscreenCanvas(8, 8).getContext('2d'); let e = ''; try { c.drawImage(el, 0, 0); } catch (x) { e = x.name; } el.remove(); return [e, px(c, 4, 4)]; });
	console.log(out.join('\n'));
})();
