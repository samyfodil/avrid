const out = [];
const log = (...a) => out.push(a.map(v => typeof v === 'string' ? v : JSON.stringify(v)).join(' '));
const t = (name, fn) => { try { log(name, fn()); } catch (e) { log(name, 'THROW', e?.name, e?.message); } };
const mk = (w = 20, h = 20) => { const c = document.createElement('canvas'); c.width = w; c.height = h; return c.getContext('2d'); };
const px = (c, x, y) => Array.from(c.getImageData(x, y, 1, 1).data);

t('fonts', () => ['10px sans-serif', 'bold 12px Arial', '700 12px Arial', '600 12px Arial', 'italic bold 12pt serif', '12px "Open Sans"',
	'12px Open Sans', 'small-caps 12px serif', '12px/2 serif', 'condensed 12px serif', '12px serif, monospace', '  14px   Times  New   Roman ',
	'2em serif', '150% serif', 'larger serif', 'oblique 12px serif', '100 12px a', 'bogus', 'inherit', '12px', '12px "a b", c',
	'menu', 'normal normal 400 12px x', 'bolder 12px x'].map(f => { const c = mk(); c.font = f; return c.font; }));
t('colors', () => ['red', '#0f08', 'rgba(1,2,3,0.5)', 'rgba(1,2,3,0.3)', 'rgba(1,2,3,0.123456)', 'transparent', 'hsl(120,50%,50%)',
	'rgb(1 2 3 / 10%)', 'bogus', '#FFF', 'rgba(0,0,0,0.0039)', 'rgba(0,0,0,0.996)', 'rgba(255,255,255,0.01)', 'hwb(0 0% 0%)', ' blue '].map(s => {
	const c = mk(); c.fillStyle = '#123456'; c.fillStyle = s; c.shadowColor = s; return c.fillStyle + '/' + c.shadowColor; }));
t('defaults', () => { const c = mk(); return [c.fillStyle, c.strokeStyle, c.lineWidth, c.lineCap, c.lineJoin, c.miterLimit, c.lineDashOffset,
	c.globalAlpha, c.globalCompositeOperation, c.shadowBlur, c.shadowColor, c.shadowOffsetX, c.font, c.textAlign, c.textBaseline,
	c.imageSmoothingEnabled, c.imageSmoothingQuality, c.filter, c.letterSpacing, c.getLineDash()]; });
t('setters', () => { const c = mk(); c.lineWidth = -1; c.lineWidth = NaN; c.miterLimit = 0; c.globalAlpha = 2; c.lineCap = 'bogus'; c.lineJoin = 'round';
	c.globalCompositeOperation = 'xor'; c.globalCompositeOperation = 'nope'; c.textAlign = 'center'; c.textBaseline = 'middle'; c.shadowBlur = -3;
	c.imageSmoothingQuality = 'high'; c.letterSpacing = '2px'; c.setLineDash([1, 2, 3]); c.setLineDash([1, -1]); c.lineDashOffset = Infinity;
	return [c.lineWidth, c.miterLimit, c.globalAlpha, c.lineCap, c.lineJoin, c.globalCompositeOperation, c.textAlign, c.textBaseline, c.shadowBlur,
		c.imageSmoothingQuality, c.letterSpacing, c.getLineDash(), c.lineDashOffset]; });
t('saverestore', () => { const c = mk(); c.fillStyle = 'red'; c.save(); c.fillStyle = 'blue'; c.lineWidth = 5; c.translate(3, 4); c.save(); c.restore(); c.restore(); c.restore();
	return [c.fillStyle, c.lineWidth, c.getTransform().e]; });
t('transform', () => { const c = mk(); c.translate(10, 20); c.scale(2, 3); c.rotate(Math.PI / 2); const m = c.getTransform();
	c.setTransform(1, 2, 3, 4, 5, 6); const n = c.getTransform(); c.resetTransform(); c.setTransform({ a: 2, d: 2, e: 1 });
	return [m.a.toFixed(6), m.b, m.c, m.d.toFixed(6), m.e, m.f, n.toString(), c.getTransform().toString(), m.is2D, m instanceof DOMMatrix]; });
t('args', () => ['fillRect', 'arc', 'moveTo', 'drawImage', 'getImageData', 'putImageData', 'fillText', 'measureText', 'setLineDash', 'createLinearGradient', 'isPointInPath'].map(m => {
	try { mk()[m](); return 'ok'; } catch (e) { return e.name + ': ' + e.message; } }));
t('arcneg', () => { try { mk().arc(0, 0, -1, 0, 1); } catch (e) { return [e.name, e.message]; } });
t('ellipseneg', () => { try { mk().ellipse(0, 0, 1, -2, 0, 0, 1); } catch (e) { return [e.name, e.message]; } });
t('arctoneg', () => { try { mk().arcTo(0, 0, 1, 1, -2); } catch (e) { return [e.name, e.message]; } });
t('gid0', () => { try { mk().getImageData(0, 0, 0, 5); } catch (e) { return [e.name, e.message]; } });
t('pattern', () => { try { mk().createPattern(mk().canvas, 'bad'); } catch (e) { return [e.name, e.message]; } });
t('patternok', () => { const c = mk(); const p = c.createPattern(mk(4, 4).canvas, 'repeat-x'); return [String(p), p === null]; });
t('stop', () => { const g = mk().createLinearGradient(0, 0, 1, 1); const r = []; for (const [o, c] of [[2, 'red'], [0.5, 'bogus'], [NaN, 'red']]) { try { g.addColorStop(o, c); } catch (e) { r.push(e.name + ': ' + e.message); } } return r; });
t('radialneg', () => { try { mk().createRadialGradient(0, 0, -1, 0, 0, 1); } catch (e) { return [e.name, e.message]; } });
t('drawbad', () => { try { mk().drawImage({}, 0, 0); } catch (e) { return [e.name, e.message]; } });
t('drawarity', () => { try { mk().drawImage(mk().canvas, 0, 0, 1); } catch (e) { return [e.name, e.message]; } });
t('drawzero', () => { const c = document.createElement('canvas'); c.width = 0; try { mk().drawImage(c, 0, 0); } catch (e) { return [e.name, e.message]; } });
t('imagedata', () => { const r = []; for (const a of [[0, 1], [1, 0], [new Uint8ClampedArray(3), 1], [new Uint8ClampedArray(8), 3], [new Uint8ClampedArray(8), 1, 3]]) { try { const d = new ImageData(...a); r.push([d.width, d.height, d.data.length]); } catch (e) { r.push(e.name + ': ' + e.message); } } return r; });
t('imagedata2', () => { const d = new ImageData(new Uint8ClampedArray(16), 2); return [d.width, d.height, d.colorSpace, String(d), mk().createImageData(3, -2).height, mk().createImageData(d).width]; });
t('roundrect', () => { const r = []; for (const v of [[], [1, 2, 3, 4, 5], -1, [{ x: 1, y: -1 }]]) { try { mk().roundRect(0, 0, 10, 10, v); r.push('ok'); } catch (e) { r.push(e.name + ': ' + e.message); } } return r; });
t('fill', () => { const c = mk(); c.fillStyle = '#ff0000'; c.fillRect(2, 2, 10, 10); return [px(c, 5, 5), px(c, 15, 15), px(c, 2, 2), px(c, 1, 1)]; });
t('alpha', () => { const c = mk(); c.fillStyle = 'rgba(0, 0, 255, 0.5)'; c.fillRect(0, 0, 10, 10); c.globalAlpha = 0.3; c.fillStyle = '#0f0'; c.fillRect(5, 5, 10, 10); return [px(c, 2, 2), px(c, 7, 7), px(c, 12, 12)]; });
t('halfpx', () => { const c = mk(); c.fillRect(2.5, 2.5, 5, 5); return [px(c, 2, 2), px(c, 3, 3), px(c, 7, 2), px(c, 7, 7)]; });
t('ops', () => ['source-over', 'source-in', 'source-out', 'source-atop', 'destination-over', 'destination-in', 'destination-out', 'destination-atop', 'lighter', 'copy', 'xor',
	'multiply', 'screen', 'overlay', 'darken', 'lighten', 'color-dodge', 'color-burn', 'hard-light', 'soft-light', 'difference', 'exclusion', 'hue', 'saturation', 'color', 'luminosity'].map(op => {
	const c = mk(); c.fillStyle = 'rgba(200, 100, 50, 0.8)'; c.fillRect(0, 0, 10, 10); c.globalCompositeOperation = op; c.fillStyle = 'rgba(20, 150, 220, 0.6)'; c.fillRect(5, 5, 10, 10);
	return op + ':' + [px(c, 2, 2), px(c, 7, 7), px(c, 12, 12)].map(p => p.join(',')).join(' '); }));
t('clear', () => { const c = mk(); c.fillRect(0, 0, 20, 20); c.clearRect(5, 5, 5, 5); c.clearRect(0.5, 0.5, 2, 2); return [px(c, 6, 6), px(c, 0, 0), px(c, 1, 1), px(c, 12, 12)]; });
t('put', () => { const c = mk(); const d = c.createImageData(2, 2); d.data.set([255, 0, 0, 128, 10, 20, 30, 1, 200, 201, 202, 255, 1, 2, 3, 0]); c.putImageData(d, 3, 3);
	const e = c.getImageData(3, 3, 2, 2); c.putImageData(d, 10, 10, 1, 1, 1, 1); return [Array.from(e.data), px(c, 10, 10), px(c, 11, 11)]; });
t('roundtrip', () => { const c = mk(); const d = c.createImageData(1, 1); const r = []; for (const a of [1, 2, 7, 64, 127, 128, 254]) { d.data.set([100, 150, 250, a]); c.putImageData(d, 0, 0); r.push(px(c, 0, 0).join(',')); } return r; });
t('outside', () => { const c = mk(); c.fillRect(0, 0, 20, 20); return Array.from(c.getImageData(-1, -1, 2, 2).data); });
t('hit', () => { const c = mk(40, 40); c.rect(5, 5, 10, 10); c.arc(30, 30, 5, 0, 7); const p = new Path2D('M0 0 L10 0 L10 10 Z');
	c.lineWidth = 4; return [c.isPointInPath(6, 6), c.isPointInPath(4, 4), c.isPointInPath(30, 30), c.isPointInPath(5, 5), c.isPointInPath(15, 15),
		c.isPointInPath(p, 9, 2), c.isPointInPath(p, 2, 9), c.isPointInStroke(5, 10), c.isPointInStroke(7, 10), c.isPointInPath(NaN, 1)]; });
t('hitevenodd', () => { const c = mk(); c.rect(0, 0, 20, 20); c.rect(5, 5, 10, 10); return [c.isPointInPath(10, 10), c.isPointInPath(10, 10, 'evenodd')]; });
t('path2d', () => { const c = mk(); const p = new Path2D(); p.rect(1, 1, 4, 4); const q = new Path2D(p); q.moveTo(10, 10); q.lineTo(18, 10); q.lineTo(18, 18); q.closePath();
	const s = new Path2D('M2 12 h5 v5 h-5 z'); c.fill(q); c.fillStyle = 'red'; c.fill(s); const r = new Path2D(); r.addPath(p, { e: 10 }); c.fillStyle = 'blue'; c.fill(r);
	return [px(c, 2, 2), px(c, 17, 12), px(c, 4, 14), px(c, 12, 2), String(p)]; });
t('svgarc', () => { const c = mk(); c.fill(new Path2D('M5 10 A5 5 0 0 1 15 10 A5 5 0 0 1 5 10')); return [px(c, 10, 10), px(c, 10, 6), px(c, 1, 1)]; });
t('clip', () => { const c = mk(); c.rect(0, 0, 10, 10); c.clip(); c.fillRect(0, 0, 20, 20); c.beginPath(); c.rect(5, 5, 10, 10); c.clip(); c.fillStyle = 'red'; c.fillRect(0, 0, 20, 20);
	return [px(c, 2, 2), px(c, 7, 7), px(c, 12, 12)]; });
t('stroke', () => { const c = mk(); c.lineWidth = 2; c.strokeRect(5, 5, 10, 10); c.beginPath(); c.moveTo(0, 18.5); c.lineTo(20, 18.5); c.lineWidth = 1; c.stroke();
	return [px(c, 5, 10), px(c, 4, 10), px(c, 10, 10), px(c, 10, 18), px(c, 10, 17)]; });
t('linear', () => { const c = mk(); const g = c.createLinearGradient(0, 0, 20, 0); g.addColorStop(0, 'red'); g.addColorStop(1, 'blue'); c.fillStyle = g; c.fillRect(0, 0, 20, 20);
	return [String(g), c.fillStyle === g, px(c, 0, 0), px(c, 10, 5), px(c, 19, 5)]; });
t('radial', () => { const c = mk(); const g = c.createRadialGradient(10, 10, 0, 10, 10, 10); g.addColorStop(0, 'white'); g.addColorStop(1, 'black'); c.fillStyle = g; c.fillRect(0, 0, 20, 20);
	return [px(c, 10, 10), px(c, 15, 10), px(c, 0, 0)]; });
t('conic', () => { const c = mk(); const g = c.createConicGradient(0, 10, 10); g.addColorStop(0, 'red'); g.addColorStop(1, 'blue'); c.fillStyle = g; c.fillRect(0, 0, 20, 20);
	return [px(c, 15, 10), px(c, 10, 15), px(c, 5, 10)]; });
t('patfill', () => { const s = mk(2, 2); s.fillStyle = 'red'; s.fillRect(0, 0, 1, 1); s.fillStyle = 'blue'; s.fillRect(1, 1, 1, 1); const c = mk(); c.fillStyle = c.createPattern(s.canvas, 'repeat'); c.fillRect(0, 0, 20, 20);
	return [px(c, 0, 0), px(c, 1, 1), px(c, 2, 2), px(c, 3, 2), px(c, 11, 11)]; });
t('drawimage', () => { const s = mk(4, 4); s.fillStyle = 'lime'; s.fillRect(0, 0, 4, 4); s.fillStyle = 'red'; s.fillRect(2, 2, 2, 2); const c = mk(); c.drawImage(s.canvas, 1, 1); c.drawImage(s.canvas, 2, 2, 2, 2, 10, 10, 8, 8);
	return [px(c, 1, 1), px(c, 4, 4), px(c, 5, 5), px(c, 14, 14), px(c, 9, 9)]; });
t('shadow', () => { const c = mk(30, 30); c.shadowColor = 'red'; c.shadowOffsetX = 10; c.shadowOffsetY = 10; c.fillRect(2, 2, 5, 5); return [px(c, 3, 3), px(c, 13, 13), px(c, 20, 20)]; });
t('dash', () => { const c = mk(30, 5); c.setLineDash([4, 2]); c.beginPath(); c.moveTo(0, 2.5); c.lineTo(30, 2.5); c.stroke(); return [0, 3, 4, 5, 6, 9, 11].map(x => px(c, x, 2)[3]); });
t('text', () => { const c = mk(100, 30); const r = []; for (const f of ['10px sans-serif', '16px serif', 'bold 20px monospace', '13px Arial']) { c.font = f; const m = c.measureText('Hxg 12'); r.push([f, m.width, m.actualBoundingBoxLeft, m.actualBoundingBoxRight, m.actualBoundingBoxAscent, m.actualBoundingBoxDescent, m.fontBoundingBoxAscent, m.fontBoundingBoxDescent]); } return r; });
t('baselines', () => { const c = mk(); c.font = '20px sans-serif'; return ['alphabetic', 'top', 'hanging', 'middle', 'ideographic', 'bottom'].map(b => { c.textBaseline = b; const m = c.measureText('Ag');
	return [b, m.fontBoundingBoxAscent, m.fontBoundingBoxDescent, m.actualBoundingBoxAscent, m.hangingBaseline, m.alphabeticBaseline, m.ideographicBaseline]; }); });
t('aligns', () => { const c = mk(); c.font = '20px sans-serif'; return ['start', 'end', 'left', 'right', 'center'].map(a => { c.textAlign = a; const m = c.measureText('Ag'); return [a, m.actualBoundingBoxLeft, m.actualBoundingBoxRight]; }); });
t('measure', () => { const c = mk(); return [c.measureText('').width, c.measureText('a\tb').width === c.measureText('a b').width, Object.keys(TextMetrics.prototype).length, String(c.measureText('x'))]; });
t('textpx', () => { const c = mk(60, 20); c.font = '16px sans-serif'; c.fillText('Hi', 2, 15); let s = 0; const d = c.getImageData(0, 0, 60, 20).data; for (let i = 3; i < d.length; i += 4) s += d[i]; return [s > 1000, px(c, 50, 10)]; });
t('reset', () => { const c = mk(); c.fillStyle = 'red'; c.fillRect(0, 0, 5, 5); c.translate(2, 2); c.canvas.width = 20; return [px(c, 1, 1), c.fillStyle, c.getTransform().e]; });
t('reset2', () => { const c = mk(); c.fillStyle = 'red'; c.fillRect(0, 0, 5, 5); c.reset(); return [px(c, 1, 1), c.fillStyle]; });
t('dataurl', () => { const c = mk(2, 2); return [c.canvas.toDataURL().slice(0, 22), document.createElement('canvas').toDataURL().length > 22, (() => { const e = document.createElement('canvas'); e.width = 0; return e.toDataURL(); })(), c.canvas.toDataURL('image/jpeg').slice(0, 23)]; });
t('misc', () => { const c = mk(); return [c.canvas.getContext('2d') === c, c.canvas.getContext('webgl'), typeof c.getContextAttributes, c.isContextLost(), String(c), Object.prototype.toString.call(new Path2D()), CanvasRenderingContext2D.name]; });
t('illegal', () => [() => new CanvasRenderingContext2D(), () => new CanvasGradient(), () => new TextMetrics()].map(f => { try { f(); return 'ok'; } catch (e) { return e.name + ': ' + e.message; } }));
t('image', () => { const i = new Image(5, 6); return [i instanceof HTMLImageElement, i.width, i.height, i.naturalWidth, i.complete, Image.prototype === HTMLImageElement.prototype]; });
t('dommatrix', () => { const m = new DOMMatrix([1, 2, 3, 4, 5, 6]); const n = m.multiply(new DOMMatrix().translate(1, 1)); return [m.toString(), n.toString(), m.inverse().a.toFixed(4), new DOMMatrix().isIdentity, new DOMMatrixReadOnly('matrix(2, 0, 0, 2, 1, 1)').e]; });
t('blend', () => { let seed = 7; const rnd = () => (seed = (seed * 1103515245 + 12345) & 0x7fffffff) >> 12;
	const pairs = []; for (let i = 0; i < 16; i++) pairs.push([rnd() % 256, rnd() % 256, rnd() % 256, (rnd() % 254 + 1) / 255, rnd() % 256, rnd() % 256, rnd() % 256, (rnd() % 254 + 1) / 255]);
	const x = mk(4, 4), y = mk(4, 4);
	return ['source-over', 'source-in', 'source-out', 'source-atop', 'destination-over', 'destination-in', 'destination-out', 'destination-atop', 'lighter', 'xor', 'multiply', 'screen', 'overlay',
		'darken', 'lighten', 'hard-light', 'difference', 'exclusion'].map(op => op + ':' + pairs.map(p => {
		x.globalCompositeOperation = 'source-over'; x.clearRect(0, 0, 4, 4); x.fillStyle = `rgba(${p[4]},${p[5]},${p[6]},${p[7]})`; x.fillRect(0, 0, 4, 4);
		x.globalCompositeOperation = op; x.fillStyle = `rgba(${p[0]},${p[1]},${p[2]},${p[3]})`; x.fillRect(0, 0, 4, 4);
		y.fillStyle = '#000'; y.fillRect(0, 0, 4, 4); y.drawImage(x.canvas, 0, 0);
		return [...Array.from(y.getImageData(1, 1, 1, 1).data).slice(0, 3), x.getImageData(1, 1, 1, 1).data[3]].join(','); }).join(' ')); });
t('frame', () => { const c = mk(40, 40); c.strokeStyle = 'rgba(0,0,200,0.8)'; c.lineWidth = 4; c.strokeRect(5.5, 5.5, 20, 15); c.lineWidth = 0.5; c.strokeRect(30.25, 2, 5, 5);
	return [px(c, 7, 7), px(c, 23, 18), px(c, 5, 5), px(c, 3, 3), px(c, 30, 2), px(c, 31, 4)]; });
t('cliprect', () => { const c = mk(80, 80); c.rect(10, 10, 50, 50); c.clip(); c.fillStyle = '#0a0'; c.beginPath(); c.arc(35, 35, 35, 0, 7); c.fill();
	return [px(c, 10, 10), px(c, 59, 10), px(c, 10, 59), px(c, 59, 59), px(c, 9, 35)]; });
const hash = c => { const d = c.getImageData(0, 0, c.canvas.width, c.canvas.height).data; let h = 2166136261; for (const v of d) h = Math.imul(h ^ v, 16777619) >>> 0; return h.toString(16); };
t('srcops', () => { const pc = mk(4, 4); pc.fillStyle = 'rgba(200,30,90,0.7)'; pc.fillRect(0, 0, 4, 4); pc.fillStyle = 'rgba(20,200,90,0.9)'; pc.fillRect(0, 0, 2, 2); pc.fillRect(2, 2, 2, 2);
	return ['source-over', 'source-in', 'source-out', 'source-atop', 'destination-over', 'destination-in', 'destination-out', 'destination-atop', 'lighter', 'copy', 'xor', 'multiply', 'screen',
		'overlay', 'darken', 'lighten', 'color-dodge', 'color-burn', 'hard-light', 'soft-light', 'difference', 'exclusion', 'luminosity'].map(op => op + ':' + ['grad', 'pat', 'radial'].map(kind => {
		const c = mk(24, 24); c.fillStyle = 'rgba(180,120,40,0.75)'; c.fillRect(0, 0, 16, 16); c.fillStyle = 'rgba(30,60,200,0.5)'; c.fillRect(8, 8, 16, 16); c.globalCompositeOperation = op;
		let s;
		if (kind === 'grad') { s = c.createLinearGradient(2, 0, 22, 0); s.addColorStop(0, 'rgba(255,0,0,0.9)'); s.addColorStop(1, 'rgba(0,0,255,0.4)'); }
		else if (kind === 'radial') { s = c.createRadialGradient(12, 12, 1, 12, 12, 11); s.addColorStop(0, '#ff0'); s.addColorStop(1, 'rgba(0,128,0,0.3)'); }
		else s = c.createPattern(pc.canvas, 'repeat');
		c.fillStyle = s; c.fillRect(4, 4, 16, 16); return hash(c); }).join(' ')); });
t('manystops', () => { const c = mk(240, 4); const g = c.createLinearGradient(5, 0, 235, 0);
	for (let i = 0; i < 100; i++) g.addColorStop(Math.min(1, Math.max(0, i / 99 + ((i * 37) % 7 - 3) / 700)), `hsl(${i * 47 % 360},80%,${30 + i % 5 * 10}%)`);
	c.fillStyle = g; c.fillRect(0, 0, 240, 4); return [px(c, 0, 0), px(c, 40, 1), px(c, 120, 2), px(c, 239, 3)]; });
t('blits', () => ['#000', '#33aa33', 'rgba(51,170,51,0.5)'].map(col => { const c = mk(80, 80); c.fillStyle = col; c.beginPath(); c.arc(40, 40, 30, 0, Math.PI * 2); c.fill();
	c.font = 'bold 16px serif'; c.fillText('centered', 2, 76); return hash(c); }));
console.log(out.join('\n'));
