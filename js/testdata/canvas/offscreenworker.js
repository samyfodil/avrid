(async () => {
	const out = [];
	const px = (c, x, y) => Array.from(c.getImageData(x, y, 1, 1).data);
	const wait = ms => new Promise(r => setTimeout(r, ms));
	const look = el => { const c = new OffscreenCanvas(el.width, el.height).getContext('2d'); c.drawImage(el, 0, 0); const r = el.getBoundingClientRect();
		return [el.width, el.height, r.width, r.height, px(c, 1, 1), px(c, el.width - 1, el.height - 1)]; };
	const src = `let oc, c, n = 0;
onmessage = e => {
	const [cmd, a] = e.data;
	if (cmd === 'take') { oc = a; c = oc.getContext('2d'); postMessage(['took', typeof requestAnimationFrame, typeof cancelAnimationFrame]); return; }
	if (cmd === 'fill') { c.fillStyle = a; c.fillRect(0, 0, oc.width, oc.height); postMessage(['filled']); return; }
	if (cmd === 'size') { oc.width = a[0]; oc.height = a[1]; c.fillStyle = a[2]; c.fillRect(0, 0, oc.width, oc.height); postMessage(['sized', oc.width, oc.height]); return; }
	if (cmd === 'raf') { requestAnimationFrame(t => { n++; c.fillStyle = a; c.fillRect(0, 0, 4, 4); postMessage(['rafed', typeof t, n]); }); return; }
	if (cmd === 'half') { c.clearRect(0, 0, oc.width, oc.height); c.fillStyle = a; c.fillRect(0, 0, 2, 2); postMessage(['halved']); return; }
};`;
	const w = new Worker(URL.createObjectURL(new Blob([src], { type: 'text/javascript' })));
	let next;
	w.onmessage = e => next(e.data);
	const ask = (m, t) => new Promise(r => { next = r; w.postMessage(m, t || []); });
	const el = document.createElement('canvas');
	el.width = 30; el.height = 20;
	document.body.append(el);
	const oc = el.transferControlToOffscreen();
	out.push('before ' + JSON.stringify(look(el)));
	out.push('take ' + JSON.stringify(await ask(['take', oc], [oc])));
	out.push('filled ' + JSON.stringify(await ask(['fill', '#f80'])));
	await wait(200);
	out.push('fill ' + JSON.stringify(look(el)));
	out.push('sized ' + JSON.stringify(await ask(['size', [50, 10, '#08f']])));
	await wait(200);
	out.push('size ' + JSON.stringify(look(el)));
	out.push('rafed ' + JSON.stringify(await ask(['raf', '#0f0'])));
	await wait(200);
	out.push('raf ' + JSON.stringify(look(el)));
	out.push('halved ' + JSON.stringify(await ask(['half', '#f00'])));
	await wait(200);
	out.push('half ' + JSON.stringify(look(el)));
	let e = '';
	try { el.width = 9; } catch (x) { e = x.name; }
	out.push('resize ' + e + ' ' + el.width);
	w.terminate();
	await wait(200);
	out.push('terminated ' + JSON.stringify(look(el)));
	console.log(out.join('\n'));
})();
