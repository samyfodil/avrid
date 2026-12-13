(() => {
	const out = [...document.querySelectorAll('.s:not([id])')].map((e, i) => {
		const r = [i + 1, e.scrollWidth, e.scrollHeight, e.clientWidth, e.clientHeight, e.scrollLeft, e.scrollTop];
		e.scrollTop = -1e4; e.scrollLeft = -1e4; r.push('min', e.scrollLeft, e.scrollTop);
		const a = e.firstElementChild.getBoundingClientRect(), b = e.getBoundingClientRect(); r.push('a@', a.x - b.x, a.y - b.y);
		e.scrollTop = 1e4; e.scrollLeft = 1e4; r.push('max', e.scrollLeft, e.scrollTop);
		e.scrollTop = 0; e.scrollLeft = 0;
		return r.join(' ');
	});
	const c = document.getElementById('c'), r = document.getElementById('r'), at = e => e.scrollLeft + ',' + e.scrollTop;
	c.children[3].scrollIntoView(); out.push('c siv d: ' + at(c));
	c.children[1].scrollIntoView({ block: 'nearest' }); out.push('c siv b nearest: ' + at(c));
	c.children[0].scrollIntoView({ block: 'end' }); out.push('c siv a end: ' + at(c));
	c.scrollBy(0, -25); out.push('c by -25: ' + at(c));
	c.scrollTo({ top: -60 }); out.push('c to -60: ' + at(c));
	c.scroll(0, 10); out.push('c scroll 10: ' + at(c));
	r.children[3].scrollIntoView({ inline: 'start', block: 'nearest' }); out.push('r siv d start: ' + at(r));
	r.children[1].scrollIntoView({ inline: 'center', block: 'nearest' }); out.push('r siv b center: ' + at(r));
	r.scrollBy(-30, 0); out.push('r by -30: ' + at(r));
	return out.join('\n') + '\n';
})()
