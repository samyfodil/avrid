const r = [];
const show = v => {
	let s = v.constructor.name + ' ' + String(v);
	if (v instanceof CSSTransformValue) s += ` is2D=${v.is2D} [${[...v].map(c => c.constructor.name + ' ' + c.is2D).join(', ')}]`;
	return s;
};
const d = document.createElement('div');
d.style.cssText = 'width:100px;height:50px;font-size:10px';
document.body.append(d);
for (const v of ['none', 'translate(10px, 5%)', 'translate(1em) rotate(45deg)', 'translateX(-3.5px)', 'scale(2) skew(10deg, 20deg)', 'scale(50%, 1.5)',
	'rotate(0.5turn)', 'translateX(calc(10px + 5%))', 'translateY(calc(2em - 50%))', 'translate(0%, 0px)', 'matrix(1,2,3,4,5,6)',
	'perspective(100px) rotateY(30deg)', 'translate3d(1px,2px,3px) scale3d(1,2,3)', 'translate3d(1px, 5%, 0px)', 'rotate3d(1,1,0,45deg)',
	'rotate3d(0,0,-2,10deg)', 'skewX(1rad) skewY(10grad)', 'translateY(-2em) scaleX(-1)', 'scaleY(3)', 'perspective(none)',
	'rotateX(10deg) rotateZ(20deg)', 'scaleZ(3) translateZ(4px)', 'matrix3d(1,0,0,0,0,1,0,0,0,0,1,0,5,6,7,1)', 'translate(1e6px, 0.000123px)']) {
	d.style.transform = v;
	try {
		r.push(v + ' = ' + show(d.computedStyleMap().get('transform')));
	} catch (e) {
		r.push(v + ' ! ' + e.name + ': ' + e.message);
	}
}
d.style.transform = 'translate(10px, 1em) rotate(30deg)';
d.style.zoom = '2';
r.push('zoom = ' + show(d.computedStyleMap().get('transform')) + ' | ' + getComputedStyle(d).transform);
console.log(r.join('\n'));
