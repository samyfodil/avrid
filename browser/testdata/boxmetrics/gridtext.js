(() => [...document.querySelectorAll('.g')].map((l, i) => {
	const r = document.createRange(); r.selectNodeContents(l.firstChild); const t = r.getBoundingClientRect(), g = l.getBoundingClientRect();
	return (i + 1) + ' h ' + g.height + ' text ' + (t.x - g.x).toFixed(2) + ',' + (t.y - g.y).toFixed(2) + ' ib ' + (l.querySelector('.ib').getBoundingClientRect().y - g.y);
}).join('\n') + '\n')()
