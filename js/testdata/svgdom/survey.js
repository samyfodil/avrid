// The SVG element interfaces and the SVG DOM value interfaces: their
// members, in order, with what each reads on a new element. Event handlers
// are left out.
const tags = ['a', 'animate', 'animateMotion', 'animateTransform', 'circle', 'clipPath', 'defs', 'desc', 'ellipse', 'feBlend', 'feColorMatrix', 'feComponentTransfer', 'feComposite', 'feConvolveMatrix', 'feDiffuseLighting', 'feDisplacementMap', 'feDistantLight', 'feDropShadow', 'feFlood', 'feFuncA', 'feFuncB', 'feFuncG', 'feFuncR', 'feGaussianBlur', 'feImage', 'feMerge', 'feMergeNode', 'feMorphology', 'feOffset', 'fePointLight', 'feSpecularLighting', 'feSpotLight', 'feTile', 'feTurbulence', 'filter', 'foreignObject', 'g', 'image', 'line', 'linearGradient', 'marker', 'mask', 'metadata', 'mpath', 'path', 'pattern', 'polygon', 'polyline', 'radialGradient', 'rect', 'script', 'set', 'stop', 'style', 'svg', 'switch', 'symbol', 'text', 'textPath', 'title', 'tspan', 'use', 'view'];
const out = [];
const seen = new Set();
for (const t of tags) {
	const el = document.createElementNS('http://www.w3.org/2000/svg', t);
	document.body.append(el);
	let p = Object.getPrototypeOf(el);
	while (p && p !== Element.prototype) {
		const name = p.constructor.name;
		if (!seen.has(name)) {
			seen.add(name);
			const members = [];
			for (const k of Object.getOwnPropertyNames(p)) {
				if (k === 'constructor' || k.startsWith('on')) continue;
				const d = Object.getOwnPropertyDescriptor(p, k);
				let ty;
				if (d.get) {
					try { const v = el[k]; ty = v === null ? 'null' : typeof v === 'object' ? v.constructor.name : typeof v; } catch (e) { ty = '!' + e.name; }
					if (d.set) ty += '=';
				} else ty = typeof d.value === 'function' ? 'fn' + d.value.length : 'const ' + d.value;
				members.push(k + ':' + ty);
			}
			out.push(name + ' < ' + Object.getPrototypeOf(p).constructor.name + ' [' + t + ']: ' + members.join(' '));
		}
		p = Object.getPrototypeOf(p);
	}
}
for (const n of Object.getOwnPropertyNames(window).filter(n => /^SVG/.test(n) && !/Element$/.test(n)).sort()) {
	const C = window[n], p = C.prototype;
	out.push('I ' + n + ' len=' + C.length + ' < ' + Object.getPrototypeOf(p).constructor.name + ': ' + Object.getOwnPropertyNames(p).filter(k => k !== 'constructor').map(k => {
		const d = Object.getOwnPropertyDescriptor(p, k);
		return k + (d.get ? (d.set ? '=' : '') : typeof d.value === 'function' ? '()' + d.value.length : ':' + d.value);
	}).join(' ') + ' | static ' + Object.getOwnPropertyNames(C).filter(k => !['length', 'name', 'prototype'].includes(k)).join(' '));
}
console.log(out.join('\n'));
