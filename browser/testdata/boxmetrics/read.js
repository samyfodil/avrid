[...document.querySelectorAll('table, caption, thead, tbody, tr, td, body > div, body > div > div')].map(e => {
	const r = e.getBoundingClientRect();
	return [e.tagName + (e.id ? '#' + e.id : ''), r.x, r.y, r.width, r.height, e.offsetLeft, e.offsetTop, e.offsetWidth, e.offsetHeight,
		e.clientLeft, e.clientTop, e.clientWidth, e.clientHeight, e.scrollWidth, e.scrollHeight].join(' ');
}).join('\n') + '\n'
