(cases) => {
	const e = document.getElementById('e');
	const ser = n => n.nodeType === 3 ? JSON.stringify(n.data) : n.nodeType === 8 ? '<!--' + n.data + '-->' : '<' + n.localName + [...n.attributes].map(a => ' ' + a.name + '=' + JSON.stringify(a.value)).join('') + '>' + [...n.childNodes].map(ser).join('') + '</' + n.localName + '>';
	const path = n => n === e ? 'e' : path(n.parentNode) + '/' + [...n.parentNode.childNodes].indexOf(n);
	const out = [];
	for (const [frag, html, a, b] of cases) {
		e.innerHTML = html;
		e.focus();
		const at = s => {
			// s: "ti:o" — text leaf ti in document order, offset o; or "p/i/j:o" node path.
			const [p, o] = s.split(':');
			if (p.startsWith('t')) {
				const w = document.createTreeWalker(e, NodeFilter.SHOW_TEXT);
				let t; for (let i = 0; i <= +p.slice(1); i++) t = w.nextNode();
				return [t, +o];
			}
			return [p === '' ? e : p.split('/').reduce((n, i) => n.childNodes[+i], e), +o];
		};
		const [n1, o1] = at(a), [n2, o2] = at(b ?? a);
		getSelection().setBaseAndExtent(n1, o1, n2, o2);
		let r;
		try { r = document.execCommand('insertHTML', false, frag); } catch (x) { r = 'throw ' + x.message; }
		const s = getSelection();
		const sel = s.rangeCount ? path(s.anchorNode) + ':' + s.anchorOffset + (s.isCollapsed ? '' : ' ' + path(s.focusNode) + ':' + s.focusOffset) : 'none';
		out.push(JSON.stringify(frag) + ' @ ' + JSON.stringify(html) + ' ' + a + (b ? '-' + b : '') + ' -> ' + [...e.childNodes].map(ser).join('') + ' | ' + sel + (r === true ? '' : ' ret ' + r));
	}
	return out;
}
