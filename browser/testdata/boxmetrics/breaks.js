(() => [...document.querySelectorAll('.c')].map((l, i) => {
	const r = l.getBoundingClientRect(), br = l.querySelector('br'), bb = br.getBoundingClientRect(), cs = getComputedStyle(br);
	const ib = l.querySelector('.ib'), t = l.lastChild.nodeType == 3 ? (() => { const g = document.createRange(); g.selectNodeContents(l.lastChild); const q = g.getBoundingClientRect(); return ' last ' + (q.x - r.x) + ',' + (q.y - r.y); })() : '';
	return (i + 1) + ' h ' + r.height + ' br ' + [bb.x - r.x, bb.y - r.y, bb.width, bb.height].join(',') + ' ' + [cs.display, cs.position, cs.float].join(' ') + (ib ? ' ib ' + (ib.getBoundingClientRect().x - r.x) + ',' + (ib.getBoundingClientRect().y - r.y) : '') + t;
}).join('\n') + '\n')()
