// Chrome's PDF viewer, in the document page.PDFViewer makes for it: its
// toolbar, sidebar of thumbnails, find bar and input, as pdf_viewer.ts,
// viewport.ts and viewer_toolbar.ts have them, over the view of the PDF
// (page.PDFView) that h.pdf(op, ...) runs.
(function (h, g, api, shared) {
'use strict';
const doc = g.document;
const $ = id => doc.getElementById(id);
const pdf = (...args) => h.pdf(...args);
const ref = el => api.ref(el);

// askPassword shows the password dialog (viewer-password-dialog) over
// the viewer, its toolbar showing only the sidebar's button and the title
// and the document untitled, until the file opens with the password given.
function askPassword() {
	const viewer = $('viewer'), back = $('pw-backdrop'), box = $('pw'), input = $('pw-input'), submit = $('pw-submit');
	const title = doc.title;
	viewer.classList.add('locked');
	doc.title = '';
	back.hidden = false;
	input.focus();
	function send() {
		if (!input.value) return;
		input.disabled = submit.disabled = true;
		if (pdf('unlock', input.value)) {
			back.hidden = true;
			viewer.classList.remove('locked');
			doc.title = title;
			start();
			return;
		}
		input.disabled = submit.disabled = false;
		box.classList.add('invalid');
		input.select();
		// Chrome's dialog selects the password while its field is still
		// disabled (ViewerPasswordDialogElement's deny), so focus ends on
		// the body.
		input.blur();
	}
	submit.addEventListener('click', send);
	input.addEventListener('keydown', e => {
		if (e.key !== 'Enter') return;
		e.preventDefault();
		send();
	});
}

function start() {
	const main = $('main'), plugin = $('plugin'), thumbs = $('thumbnails'), side = $('sidenav-container');
	const [pages, sizes, , title, embedded, locked] = pdf('info');
	if (locked) {
		askPassword();
		return;
	}
	const fileName = $('title').textContent;
	// The document's own title, if it has one, in place of its file's
	// name (pdf_viewer.ts's setDocumentMetadata_).
	if (title) {
		$('title').textContent = title;
		doc.title = title;
	}
	$('pagelength').textContent = String(pages);
	$('pageselector').style.setProperty('--digits', String(String(pages).length));

	// The thumbnails, each drawn as it comes into the sidebar's view, a
	// bounded number kept drawn.
	const items = [], drawn = [];
	for (let i = 0; i < pages; i++) {
		const [w, hgt] = sizes[i];
		const item = doc.createElement('div'), frame = doc.createElement('div'), c = doc.createElement('canvas'), n = doc.createElement('div');
		item.className = 'thumb';
		frame.className = 'frame';
		frame.style.width = w + 'px';
		frame.style.height = hgt + 'px';
		c.width = 0;
		c.height = 0;
		c.style.width = w + 'px';
		c.style.height = hgt + 'px';
		n.className = 'pn';
		n.textContent = String(i + 1);
		frame.append(c);
		item.append(frame, n);
		frame.addEventListener('click', () => { pdf('goTo', i); changed(); });
		thumbs.append(item);
		items.push({ item, c, drawn: false });
	}
	const MAX_THUMBS = 64;
	function drawThumbs() {
		if (side.classList.contains('closed') || thumbs.hidden || thumbs.offsetWidth === 0) return;
		const top = thumbs.scrollTop - thumbs.clientHeight, bottom = thumbs.scrollTop + 2 * thumbs.clientHeight;
		for (let i = 0; i < items.length; i++) {
			const t = items[i];
			const y = t.item.offsetTop - thumbs.offsetTop;
			if (t.drawn || y + t.item.offsetHeight < top || y > bottom) continue;
			pdf('thumb', ref(t.c), i);
			t.drawn = true;
			drawn.push(i);
			if (drawn.length > MAX_THUMBS) {
				// The one drawn longest ago that is out of view goes.
				const k = drawn.findIndex(j => { const it = items[j]; const yy = it.item.offsetTop - thumbs.offsetTop; return yy + it.item.offsetHeight < top || yy > bottom; });
				if (k >= 0) {
					const old = items[drawn[k]];
					old.c.width = 0;
					old.drawn = false;
					drawn.splice(k, 1);
				}
			}
		}
	}
	thumbs.addEventListener('scroll', drawThumbs);

	// state is the view's: its page, zoom, fitting, position, whether it
	// scrolls across and down, and whether it is paged.
	let state = pdf('state'), queued = false, active = -1;
	// paint draws the view at the device's resolution, as Chrome's plugin
	// does (PdfViewWebPlugin's device_scale_), again at the next frame
	// while pages are still being drawn.
	function paint() {
		queued = false;
		const dpr = g.devicePixelRatio || 1;
		const w = main.clientWidth, hgt = main.clientHeight, pw = Math.round(w * dpr), ph = Math.round(hgt * dpr);
		if (plugin.width !== pw) plugin.width = pw;
		if (plugin.height !== ph) plugin.height = ph;
		pdf('resize', w, hgt, dpr);
		state = pdf('paint', ref(plugin));
		toolbar();
		if (state[8]) changed();
	}
	// changed has the toolbar show state s at once, and the view drawn
	// at the next frame.
	function changed(s) {
		if (s) {
			state = s;
			toolbar();
		}
		if (!queued) {
			queued = true;
			g.requestAnimationFrame(paint);
		}
	}
	function toolbar() {
		const [page, zoom, fit] = state;
		const ps = $('pageSelector'), zf = $('zoom');
		if (doc.activeElement !== ps) ps.value = String(page + 1);
		if (doc.activeElement !== zf) zf.value = Math.round(zoom * 100) + '%';
		const fb = $('fit'), paged = fit === 'page';
		fb.title = paged ? 'Fit to width' : 'Fit to page';
		fb.setAttribute('aria-label', fb.title);
		fb.querySelector('path').setAttribute('d', paged ? fb.dataset.width : fb.dataset.page);
		if (active !== page) {
			if (items[active]) items[active].item.classList.remove('active');
			active = page;
			const t = items[page];
			if (t) {
				t.item.classList.add('active');
				const y = t.item.offsetTop - thumbs.offsetTop;
				if (y < thumbs.scrollTop || y + t.item.offsetHeight > thumbs.scrollTop + thumbs.clientHeight)
					thumbs.scrollTop = y + t.item.offsetHeight - thumbs.clientHeight;
			}
		}
		drawThumbs();
		$('save').setAttribute('aria-haspopup', pdf('hasEdits') ? 'menu' : 'false');
	}
	if (typeof g.ResizeObserver === 'function') new g.ResizeObserver(() => changed()).observe(main);
	else g.addEventListener('resize', () => changed());
	paint();

	// The toolbar.
	const click = (id, fn) => $(id).addEventListener('click', e => { e.preventDefault(); fn(); });
	// The sidebar, open unless it was closed last time (viewer-pdf-sidenav's
	// sidenavCollapsed), slides out and in: closing, the main area takes its
	// place once it is out; opening, it floats over the main area, which
	// gives it its place once it is in (pdf_viewer.ts's
	// onSidenavToggleClick_).
	const toggle = $('sidenavToggle');
	let store = null;
	try { store = g.localStorage; } catch (e) {}
	function setSidenav(open) {
		toggle.setAttribute('aria-expanded', String(open));
		if (open) {
			side.classList.add('floating');
			side.classList.remove('closed');
		} else {
			side.classList.remove('floating');
			side.classList.add('closed');
		}
		if (store) store.setItem('sidenavCollapsed', open ? '0' : '1');
		changed();
	}
	side.addEventListener('transitionend', e => {
		if (e.target !== side || side.classList.contains('closed')) return;
		side.classList.remove('floating');
		changed();
		drawThumbs();
	});
	if (store && store.getItem('sidenavCollapsed') === '1') {
		side.classList.add('closed');
		toggle.setAttribute('aria-expanded', 'false');
	}
	click('sidenavToggle', () => setSidenav(side.classList.contains('closed')));

	// The sidebar's tabs: the document outline's only if it has one
	// (viewer-pdf-sidenav's computeTabs_), the tab column hidden with one.
	const outline = pdf('outline'), outlineBox = $('outline'), icons = $('icons');
	const tabs = [...doc.querySelectorAll('#icons button[role=tab]')];
	if (outline.length) {
		icons.hidden = false;
		buildOutline(outline, outlineBox, 0);
	}
	function selectTab(t) {
		tabs.forEach((b, k) => {
			const on = b === t;
			b.setAttribute('aria-selected', String(on));
			b.tabIndex = on ? 0 : -1;
			$(b.dataset.panel).hidden = !on;
			if (on) $('tab-indicator').style.transform = 'translateY(' + 60 * k + 'px)';
		});
		drawThumbs();
	}
	tabs.forEach((t, k) => {
		t.addEventListener('click', () => selectTab(t));
		t.addEventListener('keydown', e => {
			if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return;
			e.preventDefault();
			const n = tabs[(k + (e.key === 'ArrowDown' ? 1 : tabs.length - 1)) % tabs.length];
			selectTab(n);
			n.focus();
		});
	});
	// buildOutline lays out bookmarks items under el at depth, as
	// viewer-bookmark does: each collapsed, indented 20px a level, its
	// chevron's place kept for a leaf.
	function buildOutline(items, el, depth) {
		for (const [title, page, x, y, zoom, kids] of items) {
			const row = doc.createElement('div'), exp = doc.createElement('button'), t = doc.createElement('span');
			row.className = 'bm-item' + (kids.length ? '' : ' bm-leaf');
			row.setAttribute('role', 'treeitem');
			row.style.paddingInlineStart = 20 * depth + 'px';
			exp.className = 'bm-expand';
			exp.setAttribute('aria-label', 'Section');
			exp.setAttribute('aria-expanded', 'false');
			exp.innerHTML = '<svg viewBox="0 0 24 24"><path d="M10 6L8.59 7.41 13.17 12l-4.58 4.59L10 18l6-6z"/></svg>';
			t.className = 'bm-title';
			t.tabIndex = 0;
			t.textContent = title;
			row.append(exp, t);
			el.append(row);
			const go = () => { if (page >= 0) changed(pdf('bookmark', page, x, y, zoom)); };
			row.addEventListener('click', go);
			t.addEventListener('keydown', e => {
				if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); go(); }
			});
			if (!kids.length) continue;
			const sub = doc.createElement('div');
			sub.className = 'bm-kids';
			sub.hidden = true;
			el.append(sub);
			buildOutline(kids, sub, depth + 1);
			exp.addEventListener('click', e => {
				e.stopPropagation();
				sub.hidden = !sub.hidden;
				exp.setAttribute('aria-expanded', String(!sub.hidden));
			});
		}
	}
	click('zoomOut', () => changed(pdf('zoomStep', -1)));
	click('zoomIn', () => changed(pdf('zoomStep', 1)));
	click('fit', () => changed(pdf('fit')));
	click('rotate', () => changed(pdf('rotate', -1)));
	click('save', save);

	// The more actions menu (viewer-toolbar's cr-action-menu), under its
	// button's end, its first item focused; arrows move between its items,
	// Escape, a click outside it or an item chosen closes it.
	const menu = $('menu'), more = $('more');
	const menuItems = [...menu.querySelectorAll('.dropdown-item')];
	$('show-annotations-button').setAttribute('aria-checked', 'true');
	$('present-button').disabled = !!embedded;
	function openMenu() {
		menu.hidden = false;
		const r = more.getBoundingClientRect();
		menu.style.left = Math.max(0, r.right - menu.getBoundingClientRect().width) + 'px';
		menu.style.top = r.bottom + 'px';
		menuItems[0].focus();
	}
	function closeMenu() {
		if (menu.hidden) return;
		menu.hidden = true;
		more.focus();
	}
	click('more', () => menu.hidden ? openMenu() : closeMenu());
	doc.addEventListener('mousedown', e => {
		if (!menu.hidden && !menu.contains(e.target) && !more.contains(e.target)) closeMenu();
	}, true);
	menu.addEventListener('keydown', e => {
		const on = menuItems.filter(b => !b.disabled);
		const k = on.indexOf(doc.activeElement);
		switch (e.key) {
		case 'ArrowDown': on[(k + 1) % on.length].focus(); break;
		case 'ArrowUp': on[(k + on.length - 1) % on.length].focus(); break;
		case 'Home': on[0].focus(); break;
		case 'End': on[on.length - 1].focus(); break;
		case 'Escape': case 'Tab': closeMenu(); break;
		default: return;
		}
		e.preventDefault();
		e.stopPropagation();
	});
	menuItems.forEach(b => b.addEventListener('mouseenter', () => { if (!b.disabled) b.focus(); }));
	const choose = (id, fn) => click(id, () => { closeMenu(); fn($(id)); });
	const toggleCheck = b => {
		const on = b.getAttribute('aria-checked') !== 'true';
		b.setAttribute('aria-checked', String(on));
		return on;
	};
	choose('two-page-view-button', b => changed(pdf('twoUp', toggleCheck(b))));
	choose('show-annotations-button', b => changed(pdf('annotations', toggleCheck(b))));
	choose('present-button', present);
	choose('properties-button', openProperties);

	// Document properties (viewer-properties-dialog), with a break after
	// the file's size, the application and the page size.
	const props = $('props-backdrop');
	function openProperties() {
		const rows = $('props-rows');
		rows.textContent = '';
		for (const [name, value] of pdf('properties', fileName)) {
			const tr = doc.createElement('tr'), n = doc.createElement('td'), v = doc.createElement('td');
			n.className = 'name';
			n.textContent = name;
			v.className = 'value' + (name === 'Keywords:' ? ' wrap' : '');
			v.textContent = value;
			if (name === 'File size:' || name === 'Application:' || name === 'Page size:') tr.className = 'break';
			tr.append(n, v);
			rows.append(tr);
		}
		props.hidden = false;
		$('props-title').focus();
	}
	function closeProperties() {
		props.hidden = true;
		more.focus();
	}
	click('props-close', closeProperties);
	props.addEventListener('keydown', e => {
		if (e.key !== 'Escape') return;
		e.preventDefault();
		e.stopPropagation();
		closeProperties();
	});

	// Presenting shows the main area fullscreen, the zoom kept, the
	// arrows and the wheel going a page at a time (pdf_viewer.ts's
	// enterPresentationMode_).
	let presenting = false;
	function present() {
		if (embedded || !main.requestFullscreen) return;
		main.requestFullscreen().then(() => { presenting = true; changed(pdf('goTo', state[0])); }, () => {});
	}
	doc.addEventListener('fullscreenchange', () => {
		if (doc.fullscreenElement !== main && presenting) {
			presenting = false;
			changed(pdf('goTo', state[0]));
		}
	});
	main.addEventListener('wheel', e => {
		if (!presenting || e.ctrlKey) return;
		e.preventDefault();
		e.stopImmediatePropagation();
		if (e.deltaY) changed(pdf('goTo', state[0] + (e.deltaY > 0 ? 1 : -1)));
	}, { capture: true, passive: false });
	// nextPage and prevPage are the pages after and before the current,
	// a row's in the two-page view (viewport.ts's goToNextPage and
	// goToPreviousPage).
	const nextPage = p => p + (state[9] && p % 2 === 0 ? 2 : 1);
	const prevPage = p => p - (state[9] ? (p % 2 === 0 ? 2 : 3) : 1);
	click('print', () => pdf('print'));
	// The download button saves the file as it came, or, once the form
	// has changes, offers it with them or without them in its menu
	// (viewer-download-controls), the one with them written whole as the
	// plugin saves it.
	const dl = $('dlmenu'), dlItems = [...dl.querySelectorAll('.dropdown-item')];
	function save() {
		if (!pdf('hasEdits')) {
			$('saveLink').click();
			return;
		}
		dl.hidden = false;
		const r = $('save').getBoundingClientRect(), w = dl.getBoundingClientRect().width;
		dl.style.left = Math.max(0, r.left + r.width / 2 - w / 2) + 'px';
		dl.style.top = r.bottom + 4 + 'px';
		dlItems[0].focus();
	}
	function closeDl() {
		if (dl.hidden) return;
		dl.hidden = true;
		$('save').focus();
	}
	function saveEdited() {
		const b = pdf('saveEdited');
		if (!b) return;
		const a = $('saveLink').cloneNode(), u = g.URL.createObjectURL(new g.Blob([b], { type: 'application/pdf' }));
		a.href = u;
		a.click();
		g.setTimeout(() => g.URL.revokeObjectURL(u), 1000);
	}
	click('save-edited', () => { closeDl(); saveEdited(); });
	click('save-original', () => { closeDl(); $('saveLink').click(); });
	doc.addEventListener('mousedown', e => {
		if (!dl.hidden && !dl.contains(e.target) && !$('save').contains(e.target)) closeDl();
	}, true);
	dl.addEventListener('keydown', e => {
		const k = dlItems.indexOf(doc.activeElement);
		switch (e.key) {
		case 'ArrowDown': dlItems[(k + 1) % 2].focus(); break;
		case 'ArrowUp': dlItems[(k + 1) % 2].focus(); break;
		case 'Escape': case 'Tab': closeDl(); break;
		default: return;
		}
		e.preventDefault();
		e.stopPropagation();
	});
	dlItems.forEach(b => b.addEventListener('mouseenter', () => b.focus()));
	const field = (id, fn) => {
		const el = $(id);
		el.addEventListener('focus', () => el.select());
		el.addEventListener('change', () => { fn(el.value); el.blur(); changed(); });
		el.addEventListener('keydown', e => {
			if (e.key === 'Enter') { e.preventDefault(); el.blur(); }
			if (e.key === 'Escape') { el.blur(); changed(); }
		});
		el.addEventListener('blur', () => toolbar());
	};
	field('pageSelector', v => {
		const n = parseInt(v, 10);
		if (n >= 1 && n <= pages) pdf('goTo', n - 1);
	});
	field('zoom', v => {
		const z = parseFloat(v);
		if (z > 0) changed(pdf('zoom', Math.min(500, Math.max(25, z)) / 100, NaN, NaN));
	});

	// The mouse: selection by dragging, words and lines by double and
	// triple clicks, links followed by a click, and the cursor as what is
	// under it has it.
	let pressed = null;
	const at = e => { const r = main.getBoundingClientRect(); return [e.clientX - r.left, e.clientY - r.top]; };
	// The form: a press on a widget focuses the plugin and goes to the
	// form, as do the keys while the plugin has the focus; Tab goes
	// through the form's widgets and leaves the plugin past the last.
	let formPress = false, mouseFocus = false, backTab = false;
	plugin.addEventListener('focus', () => {
		if (!mouseFocus) changed(pdf('formEnter', backTab ? -1 : 1));
	});
	plugin.addEventListener('blur', () => changed(pdf('formBlur')));
	doc.addEventListener('keydown', e => { if (e.key === 'Tab') backTab = e.shiftKey; }, true);
	plugin.addEventListener('keydown', e => {
		if (presenting || e.altKey) return;
		const ctrl = e.ctrlKey || e.metaKey;
		if (ctrl && /^[cvx]$/i.test(e.key)) {
			const [t, ok] = pdf('formSelected', /^x$/i.test(e.key));
			if (!ok) return;
			if (/^v$/i.test(e.key)) {
				const it = (h.clipRead() || []).find(i => i[0] === 'text/plain');
				if (it) pdf('formType', it[1]);
			} else if (t) h.clipWrite([['text/plain', t]]);
			e.preventDefault();
			e.stopPropagation();
			changed();
			return;
		}
		if (pdf('formKey', e.key, e.shiftKey, ctrl)) {
			e.preventDefault();
			e.stopPropagation();
			changed();
		}
	});
	main.addEventListener('mousedown', e => {
		if (e.button !== 0 || e.target !== plugin) return;
		const [x, y] = at(e);
		if (doc.activeElement && doc.activeElement !== doc.body && doc.activeElement !== plugin) doc.activeElement.blur();
		if (pdf('formDown', x, y, e.detail, e.shiftKey)) {
			mouseFocus = true;
			plugin.focus();
			mouseFocus = false;
			formPress = true;
			e.preventDefault();
			changed();
			return;
		}
		pressed = { x, y, moved: false };
		changed(pdf('select', x, y, e.detail, e.shiftKey));
		e.preventDefault();
	});
	doc.addEventListener('mousemove', e => {
		const [x, y] = at(e);
		if (formPress && e.buttons & 1) {
			if (pdf('formDrag', x, y)) changed();
			return;
		}
		if (pressed && e.buttons & 1) {
			if (Math.abs(x - pressed.x) + Math.abs(y - pressed.y) > 2) pressed.moved = true;
			if (pressed.moved) changed(pdf('select', x, y, 1, true));
			return;
		}
		if (e.target === plugin) plugin.style.cursor = pdf('cursor', x, y);
	});
	doc.addEventListener('mouseup', e => {
		if (formPress) {
			formPress = false;
			pdf('formUp');
		}
		const p = pressed;
		pressed = null;
		if (!p || p.moved || e.button !== 0) return;
		const [x, y] = at(e);
		const l = pdf('link', x, y);
		if (typeof l === 'string') pdf('navigate', l);
		else if (l === true) changed();
	});
	main.addEventListener('wheel', e => {
		e.preventDefault();
		let dx = e.deltaX, dy = e.deltaY;
		if (e.deltaMode === 1) { dx *= 40; dy *= 40; }
		if (e.ctrlKey) {
			// viewport.ts's onWheel_: a pinch, by e^(-dy/100), at most a
			// quarter either way an event, about the cursor.
			const scale = Math.min(1.25, Math.max(0.75, Math.exp(-dy / 100)));
			const [x, y] = at(e);
			changed(pdf('zoom', state[1] * scale, x, y));
			return;
		}
		if (e.shiftKey && !dx) { dx = dy; dy = 0; }
		changed(pdf('scroll', dx, dy));
	}, { passive: false });

	// The find bar, which Ctrl+F opens.
	const find = $('find'), fi = $('findInput');
	function findStep(dir) {
		const [i, n] = pdf('find', fi.value, dir);
		$('findCount').textContent = fi.value ? (n ? (i + 1) + '/' + n : '0/0') : '';
		changed();
	}
	function openFind() {
		find.classList.add('open');
		fi.focus();
		fi.select();
	}
	function closeFind() {
		find.classList.remove('open');
		pdf('endFind');
		fi.blur();
		changed();
	}
	fi.addEventListener('input', () => findStep(0));
	fi.addEventListener('keydown', e => {
		if (e.key === 'Enter') { e.preventDefault(); findStep(e.shiftKey ? -1 : 1); }
		else if (e.key === 'Escape') { e.preventDefault(); closeFind(); }
	});
	click('findNext', () => findStep(1));
	click('findPrev', () => findStep(-1));
	click('findClose', closeFind);

	// The keys, as the viewer's handleKeyEvent and the viewport's
	// handleDirectionalKeyEvent take them, and the browser's zoom, find,
	// print and save shortcuts, which Chrome gives the viewer.
	const SCROLL_INCREMENT = 40;
	doc.addEventListener('keydown', e => {
		if (e.defaultPrevented) return;
		const ctrl = e.ctrlKey || e.metaKey, typing = e.target instanceof g.HTMLInputElement;
		const [, , , , , sx, , paged] = state;
		const page = state[0];
		let s = null;
		if (ctrl && !e.altKey) {
			switch (e.key) {
			case '=': case '+': s = pdf('zoomStep', 1); break;
			case '-': case '_': s = pdf('zoomStep', -1); break;
			case '0': s = pdf('defaultZoom'); break;
			case '[': s = pdf('rotate', -1); break;
			case ']': s = pdf('rotate', 1); break;
			case '\\': s = pdf('fit'); break;
			case 'f': case 'F': openFind(); break;
			case 'p': case 'P': pdf('print'); break;
			case 's': case 'S': save(); break;
			case 'a': case 'A': if (typing) return; s = pdf('selectAll'); break;
			case 'c': case 'C': {
				if (typing) return;
				const t = pdf('selected');
				if (t) h.clipWrite([['text/plain', t]]);
				break;
			}
			default: return;
			}
			e.preventDefault();
			if (s) changed(s);
			return;
		}
		if (typing || e.altKey) return;
		if (presenting) {
			switch (e.key) {
			case 'ArrowRight': case 'ArrowDown': s = pdf('goTo', state[0] + 1); break;
			case 'ArrowLeft': case 'ArrowUp': s = pdf('goTo', state[0] - 1); break;
			case 'Escape': doc.exitFullscreen(); break;
			default: return;
			}
			e.preventDefault();
			if (s) changed(s);
			return;
		}
		const h0 = main.clientHeight;
		switch (e.key) {
		case ' ': case 'PageDown': case 'PageUp': {
			if (e.key !== ' ' && e.shiftKey) return;
			const down = e.key === 'PageDown' || e.key === ' ' && !e.shiftKey;
			s = paged ? pdf('goTo', down ? nextPage(page) : prevPage(page)) : pdf('scroll', 0, (down ? 1 : -1) * h0 * 0.875);
			break;
		}
		case 'ArrowLeft': case 'ArrowRight': {
			if (e.shiftKey) return;
			const right = e.key === 'ArrowRight';
			s = sx ? pdf('scroll', (right ? 1 : -1) * SCROLL_INCREMENT, 0) : pdf('goTo', right ? nextPage(page) : prevPage(page));
			break;
		}
		case 'ArrowUp': case 'ArrowDown':
			if (e.shiftKey) return;
			s = pdf('scroll', 0, (e.key === 'ArrowDown' ? 1 : -1) * SCROLL_INCREMENT);
			break;
		case 'Home': s = pdf('scrollTo', NaN, 0); break;
		case 'End': s = pdf('scrollTo', NaN, Infinity); break;
		case 'Escape':
			if (find.classList.contains('open')) { closeFind(); break; }
			s = pdf('unselect');
			break;
		default: return;
		}
		e.preventDefault();
		if (s) changed(s);
	});
}

if (doc.readyState === 'loading') doc.addEventListener('DOMContentLoaded', start);
else start();
return {};
})
