// The DOM a page's scripts see, over the host functions h, which only this
// closure holds: a script cannot reach them, nor name a node by its handle.
// It runs once in each window's realm; shared is what the first one
// returned, the tables of node objects, their states and the platform's
// objects that the windows of a page share, so that each node has one
// object and each realm's members work on another's objects.
(function (h, g, shared) {
'use strict';
const S = shared || {};
const { stringify: toJSON, parse: fromJSON } = JSON;
const thenOf = Promise.prototype.then, resolved = Promise.resolve.bind(Promise), globalEval = eval;

// asJSON is v as JSON, as a script stringifies what Playwright's evaluate
// gives of it: a window, a document and a node are "ref: <Window>",
// "ref: <Document>" and "ref: <Node>"; an object is its own enumerable
// keys, read through its getters, and a toJSON method of its own {}; a
// date and a URL are their strings, an error its name, a regular
// expression {}, a typed array an object of its indices; undefined, a function and a
// symbol are left out, null in an array, and so are NaN and the
// infinities. Of what JSON cannot hold, an object's reference back to one
// it is in is null, and a BigInt its number.
const asJSON = (() => {
	const keysOf = Object.keys, isArray = Array.isArray, isView = ArrayBuffer.isView, call = Function.prototype.call;
	const tagOf = call.bind(Object.prototype.toString), dateJSON = call.bind(Date.prototype.toJSON);
	const is = (v, name) => typeof g[name] === 'function' && v instanceof g[name];
	return v => {
		const path = new Set();
		const walk = v => {
			switch (typeof v) {
			case 'undefined': case 'symbol': case 'function': return undefined;
			case 'boolean': return v ? 'true' : 'false';
			case 'number': return Number.isFinite(v) ? toJSON(v) : 'null';
			case 'string': return toJSON(v);
			case 'bigint': return String(v);
			}
			if (v === null) return 'null';
			if (is(v, 'Window')) return '"ref: <Window>"';
			if (is(v, 'Document')) return '"ref: <Document>"';
			if (is(v, 'Node')) return '"ref: <Node>"';
			const tag = tagOf(v);
			if (v instanceof Error || tag === '[object Error]') {
				// Playwright makes the error anew and gives it the name.
				const n = walk(v.name);
				return n === undefined ? '{}' : '{"name":' + n + '}';
			}
			if (v instanceof RegExp || tag === '[object RegExp]') return '{}';
			if (v instanceof Date || tag === '[object Date]') {
				const d = dateJSON(v);
				return d === null ? 'null' : toJSON(d);
			}
			if (is(v, 'URL')) return toJSON(v.href);
			if (path.has(v)) return 'null';
			path.add(v);
			try {
				if (isArray(v)) {
					const out = [];
					for (let i = 0; i < v.length; i++) out.push(walk(v[i]) ?? 'null');
					return '[' + out.join(',') + ']';
				}
				const out = [];
				const typed = isView(v) && !(v instanceof DataView);
				for (const k of typed ? Array.from({ length: v.length }, (_, i) => String(i)) : keysOf(v)) {
					let x;
					try {
						x = v[k];
					} catch {
						continue;
					}
					const s = k === 'toJSON' && typeof x === 'function' ? '{}' : walk(x);
					if (s !== undefined) out.push(toJSON(k) + ':' + s);
				}
				return '{' + out.join(',') + '}';
			} finally {
				path.delete(v);
			}
		};
		return walk(v);
	};
})();

const WINDOW = h.window;
// winRefs is the handle of the event target of each window's global
// object, winOf the global of each, and makers what makes, in the realm of
// the window whose document it is, the object of a node of each document.
const winRefs = S.winRefs ??= new WeakMap();
const winOf = S.winOf ??= new Map();
// A realm that makes the tables of its page's nodes, the first of a page,
// gives vmWraps its wrap, by which the realms of the other pages in the
// VM find the objects of its nodes.
const ownTables = !S.makers;
const makers = S.makers ??= new Map();
const vmWraps = S.vmWraps ??= new Map();
winRefs.set(g, WINDOW);
winOf.set(WINDOW, g);
// The global object's properties before the platform's: the language's
// and the engine's.
const builtins = new Set(Object.getOwnPropertyNames(g));
const refs = S.refs ??= new WeakMap();   // node object → handle, of any page in the VM
const nodes = S.nodes ??= new Map();      // handle → node object, of a node in the document
const loose = S.loose ??= new Map();      // handle → WeakRef of a node object, of one out of it
const state = S.state ??= new WeakMap();  // event → its state
// nodeDocs is the node document of each node out of a document's tree
// that is not its realm's document: one another document made, or that
// left another's tree; contentsDocs is the document of the contents of
// each document's templates, which templateDocs holds, as Chrome makes
// one for each document that has templates (see
// HTMLTemplateElement::content and Document::EnsureTemplateDocument).
const nodeDocs = S.nodeDocs ??= new WeakMap();
const contentsDocs = S.contentsDocs ??= new WeakMap();
const templateDocs = S.templateDocs ??= new WeakSet();
// closedDocs are the documents of frames' windows that closed, outDocs
// those nodeDocs has had, and S.closedOut is set once a document is in
// both: only then, or in a closed document's realm, can a node's node
// document be a closed one.
const closedDocs = S.closedDocs ??= new WeakSet();
const outDocs = S.outDocs ??= new WeakSet();
function setNodeDoc(n, d) {
	nodeDocs.set(n, d);
	if (!outDocs.has(d)) {
		outDocs.add(d);
		if (closedDocs.has(d)) S.closedOut = true;
	}
}
// owned is node n, made by document d.
const owned = (d, n) => {
	if (d !== document) setNodeDoc(n, d);
	return n;
};

// accessors is the descriptor of the one property of o, an object literal
// whose computed keys give its getter and setter the names WebIDL gives.
const accessors = o => Object.getOwnPropertyDescriptor(o, Object.keys(o)[0]);
const def = (o, props) => {
	for (const k of Object.keys(props)) {
		const d = Object.getOwnPropertyDescriptor(props, k);
		d.enumerable = false;
		Object.defineProperty(o, k, d);
	}
};
// illegal throws the TypeError of new for the interface named name, which
// has no constructor.
const illegal = name => { throw new TypeError(`Failed to construct '${name}': Illegal constructor`); };
// made is the key that makes the instances of interfaces scripts may not
// construct.
const made = Symbol();
// platform holds the window's interfaces once its scripts made them all,
// before which every class is taken for one, no script of the page having
// run.
const platform = new WeakSet();
let madeAll = false;
// interfaceOf is the name of the interface class t is or extends nearest
// it.
const interfaceOf = t => {
	for (let c = t; typeof c === 'function'; c = Object.getPrototypeOf(c))
		if (!madeAll || platform.has(c)) return c.name;
	return '';
};
// below is the name of the interface t is or extends nearest it of those
// that are C or extend it, t being new.target in C's constructor, as
// Chrome runs the constructor of that interface for new t.
const below = (C, t) => t === C || Object.prototype.isPrototypeOf.call(C, t) ? interfaceOf(t) : C.name;
// needs throws the TypeError of new for the interface named name, given
// got of the n arguments its constructor requires, or, with op, of the
// operation name names, as "'f' on 'X'".
const needs = (name, n, got, op = false) => {
	if (got < n) throw new TypeError(`Failed to ${op ? `execute ${name}` : `construct '${name}'`}: ${n} argument${n > 1 ? 's' : ''} required, but only ${got} present.`);
};

// A DOMException is an error object, as WebIDL has it, whose name and
// message domExceptions holds, its code the legacy one of its name.
const domExceptions = S.domExceptions ??= new WeakMap();
const legacyCodes = { IndexSizeError: 1, HierarchyRequestError: 3, WrongDocumentError: 4, InvalidCharacterError: 5,
	NoModificationAllowedError: 7, NotFoundError: 8, NotSupportedError: 9, InUseAttributeError: 10, InvalidStateError: 11,
	SyntaxError: 12, InvalidModificationError: 13, NamespaceError: 14, InvalidAccessError: 15, TypeMismatchError: 17,
	SecurityError: 18, NetworkError: 19, AbortError: 20, URLMismatchError: 21, QuotaExceededError: 22, TimeoutError: 23,
	InvalidNodeTypeError: 24, DataCloneError: 25 };
const exception = o => domExceptions.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
class DOMException {
	constructor(message = undefined, name = undefined) {
		const e = Reflect.construct(Error, [], new.target);
		domExceptions.set(e, { message: message === undefined ? '' : String(message), name: name === undefined ? 'Error' : String(name) });
		return e;
	}
	get code() { return legacyCodes[exception(this).name] ?? 0; }
	get name() { return exception(this).name; }
	get message() { return exception(this).message; }
}
Object.setPrototypeOf(DOMException.prototype, Error.prototype);
// A QuotaExceededError is the DOMException of that name, with the quota
// and the amount requested when known. Chrome checks neither.
const quotas = S.quotas ??= new WeakMap();
class QuotaExceededError extends DOMException {
	constructor(message = undefined, options = undefined) {
		super(message, 'QuotaExceededError');
		if (options != null && typeof options !== 'object' && typeof options !== 'function')
			throw new TypeError("Failed to construct 'QuotaExceededError': The provided value is not of type 'QuotaExceededErrorOptions'.");
		const num = v => v === undefined ? null : +v;
		quotas.set(this, { quota: num(options?.quota), requested: num(options?.requested) });
	}
	get quota() { return quotaOf(this).quota; }
	get requested() { return quotaOf(this).requested; }
}
const quotaOf = o => quotas.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
for (const [i, k] of ['INDEX_SIZE_ERR', 'DOMSTRING_SIZE_ERR', 'HIERARCHY_REQUEST_ERR', 'WRONG_DOCUMENT_ERR', 'INVALID_CHARACTER_ERR',
	'NO_DATA_ALLOWED_ERR', 'NO_MODIFICATION_ALLOWED_ERR', 'NOT_FOUND_ERR', 'NOT_SUPPORTED_ERR', 'INUSE_ATTRIBUTE_ERR',
	'INVALID_STATE_ERR', 'SYNTAX_ERR', 'INVALID_MODIFICATION_ERR', 'NAMESPACE_ERR', 'INVALID_ACCESS_ERR', 'VALIDATION_ERR',
	'TYPE_MISMATCH_ERR', 'SECURITY_ERR', 'NETWORK_ERR', 'ABORT_ERR', 'URL_MISMATCH_ERR', 'QUOTA_EXCEEDED_ERR', 'TIMEOUT_ERR',
	'INVALID_NODE_TYPE_ERR', 'DATA_CLONE_ERR'].entries())
	for (const o of [DOMException, DOMException.prototype]) Object.defineProperty(o, k, { enumerable: true, value: i + 1 });

// call runs host function fn, turning the errors it throws, which start
// with a DOMException name, into DOMExceptions.
function call(fn, ...args) {
	try {
		return fn.apply(h, args);
	} catch (e) {
		const m = /^(\w+Error): (.*)$/.exec(e && e.message || '');
		if (m && m[1] !== 'TypeError') throw new DOMException(m[2], m[1]);
		throw e;
	}
}

// select calls fn with node n and selector sel, throwing the SyntaxError
// Chrome's method m throws if sel is no selector.
function select(n, m, fn, sel, ...args) {
	try {
		return fn.call(h, ref(n), sel, ...args);
	} catch (e) {
		if (!/^SyntaxError: /.test(e?.message ?? '')) throw e;
		const on = n.nodeType === 9 ? 'Document' : n.nodeType === 11 ? 'DocumentFragment' : 'Element';
		throw new DOMException(`Failed to execute '${m}' on '${on}': ` + (sel === '' ? 'The provided selector is empty.' : `'${sel}' is not a valid selector.`), 'SyntaxError');
	}
}

function ref(o) {
	const r = refs.get(o);
	if (r === undefined) throw new TypeError('not a Node');
	return r;
}
// docOfRoot is the node document of the nodes of the tree whose
// shadow-including root is r.
function docOfRoot(r) {
	if (r.nodeType === 9) return r;
	const d = nodeDocs.get(r);
	if (d) return d;
	const t = r.nodeType === 11 && h.templateOf(ref(r));
	if (t) return contentsDoc(wrap(t).ownerDocument);
	const p = vmWraps.size > 1 && h.pageOf(ref(r));
	return p ? wrap(p) : document;
}
// contentsDoc is the document of the contents of document d's templates.
function contentsDoc(d) {
	if (templateDocs.has(d)) return d;
	let x = contentsDocs.get(d);
	if (!x) {
		x = inert('', 'about:blank');
		for (const c of [...x.childNodes]) c.remove();
		templateDocs.add(x);
		contentsDocs.set(d, x);
	}
	return x;
}
// left notes that node c left the tree whose shadow-including root has
// handle top.
function left(c, top) {
	const d = top === h.document ? document : docOfRoot(wrap(top));
	if (d === document) nodeDocs.delete(c);
	else setNodeDoc(c, d);
}
// isNode reports whether o is a Node, of any realm in the VM.
function isNode(o) { return refs.has(o) || o instanceof Node; }

// wrap is the node object of handle r: one for each node while either
// is held, or while the node is in the document, which keeps its object
// and what a script set on it.
function wrap(r) {
	if (!r) return null;
	if (r === WINDOW) return g;
	let o = nodes.get(r);
	if (o) return o;
	const w = loose.get(r);
	if (w && (o = deref(w))) return o;
	if (vmWraps.size > 1) {
		const f = vmWraps.get(h.pageOf(r));
		if (f) return f(r);
	}
	if (makers.size > 1) {
		if ((o = winOf.get(r))) return o;
		const mk = makers.get(h.docOf(r));
		if (mk && mk !== make) return mk(r);
	}
	return make(r);
}
// make makes the node object of handle r in this realm.
function make(r) { return wrapAs(r, protoFor(r)); }
makers.set(h.document, make);
if (ownTables) vmWraps.set(h.document, wrap);
// wrapAs makes the node object of handle r, an instance of proto, a form
// element's with its controls as its indexed and named properties, a
// select element's with its options as its indexed properties.
let formProto = null, selectProto = null;
function wrapAs(r, proto) {
	const o = proto === formProto ? h.formObject(r, proto, (name, hs) => hs.length === 1 ? wrap(hs[0]) : radios(o, name)) :
		proto === selectProto ? h.selectObject(r, proto, setOptionAt) : Object.create(proto);
	if (proto === HTMLDocument.prototype || proto === XMLDocument.prototype || proto === Document.prototype)
		Object.defineProperty(o, 'location', docLocation(proto));
	// An embed or object showing a PDF has the plugin's postMessage, as
	// Chrome's PdfViewWebPlugin's scriptable object gives it.
	else if ((proto === g.HTMLEmbedElement?.prototype || proto === g.HTMLObjectElement?.prototype) && h.pdfEmbed(r))
		Object.defineProperty(o, 'postMessage', { value: function () {}, writable: true, configurable: true });
	h.hold(o, r);
	refs.set(o, r);
	nodes.set(r, o);
	return o;
}

// The engine keeps the target of a WeakRef made or dereferenced until the
// job doing it ends, and a call from Go is not one: a job queued then ends
// after it, which lets them go.
let releasing = false;
function release() {
	if (releasing) return;
	releasing = true;
	queueMicrotask(() => { releasing = false; });
}

// The WeakRefs the tables the windows of the VM share hold are the first
// window's, so that none keeps the realm of a window that closed.
const SharedWeakRef = S.WeakRef ??= WeakRef;
function weak(o) {
	release();
	return new SharedWeakRef(o);
}

function deref(w) {
	release();
	return w.deref();
}

// sweep forgets the nodes of handles dead, which the page let go, and
// holds the objects of nodes in the document, and only weakly the others.
function sweep(dead) {
	for (const r of dead) {
		nodes.delete(r);
		loose.delete(r);
	}
	for (const [r, o] of nodes) {
		if (!h.connected(r)) {
			nodes.delete(r);
			loose.set(r, weak(o));
		}
	}
	for (const [r, w] of loose) {
		if (h.connected(r)) {
			const o = deref(w);
			loose.delete(r);
			if (o) nodes.set(r, o);
		}
	}
}

// loosen holds only weakly the objects of handles gone, whose nodes left
// the document.
function loosen(gone) {
	for (const r of gone) {
		const o = nodes.get(r);
		if (o) {
			nodes.delete(r);
			loose.set(r, weak(o));
		}
	}
}

// NodeLists and HTMLCollections are objects the Go side intercepts,
// whose indexed properties are their items, and which answer lengthKey
// with their length.
const lengthKey = S.lengthKey ??= Symbol('length');
h.lengthKey(lengthKey);
const listLength = l => {
	const n = l[lengthKey];
	if (n === undefined) throw new TypeError('Illegal invocation');
	return n;
};
const method = value => ({ value, writable: true, configurable: true });
// inputTypes are the types an input may have, and defaultMode those whose
// value is their value attribute.
const inputTypes = new Set(['text', 'search', 'tel', 'url', 'email', 'password', 'date', 'month', 'week', 'time',
	'datetime-local', 'number', 'range', 'color', 'checkbox', 'radio', 'file', 'submit', 'image', 'reset', 'button', 'hidden']);
const defaultMode = new Set(['hidden', 'submit', 'image', 'reset', 'button', 'checkbox', 'radio']);
class NodeList {
	constructor() { illegal(below(NodeList, new.target)); }
}
Object.defineProperties(NodeList.prototype, {
	entries: method(Array.prototype.entries), keys: method(Array.prototype.keys), values: method(Array.prototype.values),
	forEach: method(Array.prototype.forEach),
	length: { get: Object.getOwnPropertyDescriptor({ get length() { return listLength(this); } }, 'length').get, configurable: true },
	item: method({ item(index) { return listItem(this, index); } }.item),
	[Symbol.iterator]: method(Array.prototype.values),
});
class HTMLCollection {
	constructor() { illegal(below(HTMLCollection, new.target)); }
	get length() { return listLength(this); }
	item(index) { return listItem(this, index); }
	namedItem(name) {
		name = String(name);
		if (!name) return null;
		for (let i = 0, n = listLength(this); i < n; i++) {
			const e = this[i];
			if (e.id === name || e.namespaceURI === 'http://www.w3.org/1999/xhtml' && e.getAttribute('name') === name) return e;
		}
		return null;
	}
}
Object.defineProperty(HTMLCollection.prototype, Symbol.iterator, method(Array.prototype.values));
function listItem(l, index) {
	index >>>= 0;
	return index < 2 ** 32 - 1 ? l[index] ?? null : null;
}
const staticList = (hs, nodes) => h.staticList(hs, nodes, nodes ? NodeList.prototype : HTMLCollection.prototype);
// live is the live list of kind (page.CollectionKind) of node, the same
// while it lives, as Chrome keeps them: of arg, the tag name, classes or
// name, only weakly.
const listKind = { childNodes: 0, children: 1, tag: 2, cls: 3, name: 4, forms: 5, images: 6, links: 7, anchors: 8, embeds: 9,
	scripts: 10, areas: 11, fieldset: 12, datalist: 13, rows: 14, tbodies: 15, cells: 16, none: 17, tagns: 19, labels: 20 };
const nodeLists = S.nodeLists ??= new WeakMap();
function live(node, kind, arg = undefined) {
	let m = nodeLists.get(node);
	if (!m) nodeLists.set(node, m = new Map());
	const key = arg === undefined ? kind : kind + ':' + arg;
	let l = m.get(key);
	if (l instanceof WeakRef) l = deref(l);
	if (!l) {
		const k = listKind[kind], nodes = k === 0 || k === 4 || k === 20;
		l = h.collection(ref(node), k, arg ?? '', nodes, nodes ? NodeList.prototype : HTMLCollection.prototype);
		m.set(key, arg === undefined ? l : weak(l));
	}
	return l;
}
// A select's options are its HTMLOptionsCollection, and those selected
// an HTMLCollection, the same for the select while it lives.
const optionsSelect = S.optionsSelect ??= new WeakMap(); // HTMLOptionsCollection → select
const selectLists = S.selectLists ??= new WeakMap(); // select → [HTMLOptionsCollection, HTMLCollection]
class HTMLOptionsCollection extends HTMLCollection {
	get [Symbol.toStringTag]() { return 'HTMLOptionsCollection'; }
	get length() { return listLength(this); }
	set length(n) { setOptionsLength(optionsSelect.get(this), n); }
	get selectedIndex() { return h.selectedIndex(ref(optionsSelect.get(this))); }
	set selectedIndex(i) { h.setSelectedIndex(ref(optionsSelect.get(this)), i | 0); }
	add(element, before = null) { addOption(optionsSelect.get(this), element, before, 'HTMLOptionsCollection'); }
	remove(index) { removeOption(optionsSelect.get(this), index); }
}
function selectList(sel, selected) {
	let ls = selectLists.get(sel);
	if (!ls) selectLists.set(sel, ls = []);
	const i = selected ? 1 : 0;
	if (!ls[i]) {
		const r = ref(sel);
		ls[i] = selected ? h.selectedOptions(r, HTMLCollection.prototype) : h.selectOptions(r, HTMLOptionsCollection.prototype, setOptionAt);
		if (!selected) optionsSelect.set(ls[i], sel);
	}
	return ls[i];
}
const optionAt = (sel, i) => {
	const o = h.selectItem(ref(sel), false, i);
	return o ? wrap(o) : null;
};
// setOptionsLength, addOption, removeOption and setOptionAt are a select's
// length setter, add, remove and indexed setter, as Blink runs them.
function setOptionsLength(sel, n) {
	n >>>= 0;
	const len = h.selectLength(ref(sel), false);
	if (n > len && n > 100000) {
		console.warn(`Unable to expand the option list and set an option at index=${n}. The maximum list length is 100000.`);
		return;
	}
	for (let k = len; k < n; k++) sel.appendChild(document.createElement('option'));
	const extra = [];
	for (let k = n; k < len; k++) extra.push(optionAt(sel, k));
	for (const o of extra) o.parentNode?.removeChild(o);
}
function addOption(sel, element, before, iface) {
	if (!(element instanceof g.HTMLOptionElement || element instanceof g.HTMLOptGroupElement))
		throw new TypeError(`Failed to execute 'add' on '${iface}': The provided value is not of type '(HTMLOptGroupElement or HTMLOptionElement)'.`);
	const at = before instanceof g.HTMLElement ? before : before == null ? null : optionAt(sel, Number(before) | 0);
	if (element.contains(sel))
		throw new DOMException(`Failed to execute 'add' on '${iface}': The new child element contains the parent.`, 'HierarchyRequestError');
	if (at && at.parentNode !== sel)
		throw new DOMException(`Failed to execute 'add' on '${iface}': The node before which the new node is to be inserted is not a child of this node.`, 'NotFoundError');
	if (at !== element) sel.insertBefore(element, at);
}
function removeOption(sel, index) {
	optionAt(sel, Number(index) | 0)?.remove();
}
function setOptionAt(sel, i, v, iface) {
	if (v == null) {
		removeOption(sel, i);
		return;
	}
	if (!(v instanceof g.HTMLOptionElement))
		throw new TypeError(`Failed to set an indexed property [${i}] on '${iface}': parameter 2 is not of type 'HTMLOptionElement'.`);
	const len = h.selectLength(ref(sel), false);
	if (i > len && i >= 100000) {
		console.warn(`Unable to expand the option list and set an option at index=${i}. The maximum list length is 100000.`);
		return;
	}
	let before = null;
	if (i > len) setOptionsLength(sel, i);
	else if (i < len) {
		before = optionAt(sel, i + 1);
		removeOption(sel, i);
	}
	addOption(sel, v, before, iface);
}
// A form's elements are its HTMLFormControlsCollection, and the elements
// it names more than one of a RadioNodeList, the same for the form and
// the collection while it lives.
const controlsForm = S.controlsForm ??= new WeakMap(); // HTMLFormControlsCollection → form
const formControls = S.formControls ??= new WeakMap(); // form → HTMLFormControlsCollection
const formRadios = S.formRadios ??= new WeakMap(); // form → name → RadioNodeList
class HTMLFormControlsCollection extends HTMLCollection {
	get [Symbol.toStringTag]() { return 'HTMLFormControlsCollection'; }
	namedItem(name) {
		name = String(name);
		const form = controlsForm.get(this);
		const hs = form && name ? h.formControlsNamed(ref(form), name) : [];
		return hs.length === 0 ? null : hs.length === 1 ? wrap(hs[0]) : radios(form, name);
	}
}
const isRadio = e => e instanceof g.HTMLInputElement && e.type === 'radio';

// A listed element's validity is a ValidityState, the same object while
// the element lives, whose members read its validity states as they are.
const validityOf = S.validityOf ??= new WeakMap();     // ValidityState → element
const validityStates = S.validityStates ??= new WeakMap(); // element → ValidityState
class ValidityState {
	constructor() { illegal('ValidityState'); }
}
{
	const flags = el => {
		if (!validityOf.has(el)) throw new TypeError('Illegal invocation');
		return h.validity(ref(validityOf.get(el)));
	};
	const p = ValidityState.prototype;
	['valueMissing', 'typeMismatch', 'patternMismatch', 'tooLong', 'tooShort', 'rangeUnderflow', 'rangeOverflow',
		'stepMismatch', 'badInput', 'customError'].forEach((k, i) => {
		Object.defineProperty(p, k, { get: accessors({ get [k]() { return (flags(this) & 1 << i) !== 0; } }).get, enumerable: true, configurable: true });
	});
	Object.defineProperty(p, 'valid', { get: accessors({ get valid() { return flags(this) === 0; } }).get, enumerable: true, configurable: true });
	delete p.constructor;
	Object.defineProperty(p, 'constructor', { value: ValidityState, writable: true, configurable: true });
	Object.defineProperty(p, Symbol.toStringTag, { value: 'ValidityState', configurable: true });
}
function validityState(el) {
	let s = validityStates.get(el);
	if (!s) {
		s = Object.create(ValidityState.prototype);
		validityOf.set(s, el);
		validityStates.set(el, s);
	}
	return s;
}
// validation is the constraint validation members of interface iface.
const validation = iface => ({
	get willValidate() { return h.willValidate(ref(this)); },
	get validity() { return validityState(this); },
	get validationMessage() { return h.validationMessage(ref(this)); },
	checkValidity() { return h.checkValidity(ref(this)); },
	reportValidity() { return h.reportValidity(ref(this)); },
	setCustomValidity(error) {
		if (arguments.length < 1)
			throw new TypeError(`Failed to execute 'setCustomValidity' on '${iface}': 1 argument required, but only 0 present.`);
		h.setCustomValidity(ref(this), '' + error);
	},
});
class RadioNodeList extends NodeList {
	get [Symbol.toStringTag]() { return 'RadioNodeList'; }
	get value() {
		for (const e of this) if (isRadio(e) && e.checked) return e.getAttribute('value') ?? 'on';
		return '';
	}
	set value(v) {
		v = String(v);
		for (const e of this) {
			const value = e.getAttribute('value');
			if (isRadio(e) && (value === v || v === 'on' && value === null)) {
				e.checked = true;
				return;
			}
		}
	}
}
function radios(form, name) {
	let m = formRadios.get(form);
	if (!m) formRadios.set(form, m = new Map());
	let l = m.get(name);
	if (!l) {
		const r = ref(form);
		m.set(name, l = h.radioNodes(r, name, RadioNodeList.prototype));
	}
	return l;
}
function controls(form) {
	let l = formControls.get(form);
	if (!l) {
		const r = ref(form);
		formControls.set(form, l = h.formControls(r, HTMLFormControlsCollection.prototype,
			(name, hs) => hs.length === 1 ? wrap(hs[0]) : radios(form, name)));
		controlsForm.set(l, form);
	}
	return l;
}
// HTMLAllCollection is document.all: every element of its document in tree order, by index or by
// name, callable, and undetectable as HTML has it (h.undetectable).
const allStates = S.allStates ??= new WeakMap();
const allNamed = new Set(['a', 'button', 'embed', 'form', 'frame', 'frameset', 'iframe', 'img', 'input', 'map', 'meta',
	'object', 'select', 'textarea']);
const arrayIndex = s => /^(0|[1-9][0-9]*)$/.test(s) && +s < 2 ** 32 - 1;
class HTMLAllCollection {
	constructor() { illegal('HTMLAllCollection'); }
	get length() { return allStates.get(this).elements().length; }
	item(nameOrIndex = undefined) { return allStates.get(this).item(nameOrIndex); }
	namedItem(name) { return allStates.get(this).named(String(name)); }
	get [Symbol.toStringTag]() { return 'HTMLAllCollection'; }
}
Object.defineProperty(HTMLAllCollection.prototype, Symbol.iterator, { value: Array.prototype.values, writable: true, configurable: true });
const allCollection = doc => {
	const elements = () => doc.getElementsByTagName('*');
	const named = name => {
		const es = name && [...elements()].filter(e => e.id === name ||
			allNamed.has(e.localName) && e.namespaceURI === 'http://www.w3.org/1999/xhtml' && e.getAttribute('name') === name);
		return !es || !es.length ? null : es.length === 1 ? es[0] : staticList(es.map(ref), false);
	};
	const item = nameOrIndex => {
		if (nameOrIndex === undefined) return null;
		const s = String(nameOrIndex);
		return arrayIndex(s) ? elements()[+s] ?? null : named(s);
	};
	const all = h.undetectable({
		call: nameOrIndex => item(nameOrIndex),
		index: key => elements()[+key],
		length: () => elements().length,
		names: () => {
			const names = new Set();
			for (const e of elements()) {
				if (e.id) names.add(e.id);
				const name = allNamed.has(e.localName) && e.namespaceURI === 'http://www.w3.org/1999/xhtml' && e.getAttribute('name');
				if (name) names.add(name);
			}
			return [...names];
		},
		named: key => key in HTMLAllCollection.prototype ? undefined : named(key) ?? undefined,
	}, HTMLAllCollection.prototype);
	allStates.set(all, { elements, item, named });
	return all;
};
const allCollections = S.allCollections ??= new WeakMap();

// ── events ──────────────────────────────────────────────────────────────

// The members [LegacyUnforgeable] puts on instances, whose functions
// Chrome makes once for each interface, which its instances share:
// ownMember is member name of o, an instance of interface proto, made by
// make if no instance of it had it before.
const unforgeable = S.unforgeable ??= new WeakSet();
const ownMembers = S.ownMembers ??= new WeakMap(); // interface prototype → member name → descriptor
function ownMember(proto, name, make) {
	let m = ownMembers.get(proto);
	if (!m) ownMembers.set(proto, m = new Map());
	let d = m.get(name);
	if (!d) {
		d = { ...make(), enumerable: true, configurable: false };
		for (const f of [d.get, d.set]) if (f) unforgeable.add(f);
		m.set(name, d);
	}
	return d;
}
// An event's isTrusted is its own, the interface's the nearest prototype
// the platform shaped.
function isTrusted(e) {
	let p = Object.getPrototypeOf(e);
	while (p !== Event.prototype && p !== null && !Object.hasOwn(p, Symbol.toStringTag)) p = Object.getPrototypeOf(p);
	return ownMember(p ?? Event.prototype, 'isTrusted', () => accessors({ get isTrusted() {
		const s = state.get(this);
		if (!s) throw new TypeError('Illegal invocation');
		return s.trusted;
	} }));
}
// onListen holds what a script's event target, one the runtime made, does
// when a listener of a type is added to it.
const onListen = S.onListen ??= new WeakMap();
class Event {
	constructor(type, init) {
		needs('Event', 1, arguments.length);
		init = init || {};
		state.set(this, {
			type: String(type), bubbles: !!init.bubbles, cancelable: !!init.cancelable,
			composed: !!init.composed, id: 0, target: null, current: null, phase: 0,
			canceled: false, stop: false, trusted: false, passive: false, dispatching: false,
			ts: h.now(),
		});
		Object.defineProperty(this, 'isTrusted', isTrusted(this));
	}
	get type() { return state.get(this).type; }
	get bubbles() { return state.get(this).bubbles; }
	get cancelable() { return state.get(this).cancelable; }
	get composed() { return state.get(this).composed; }
	get target() { return state.get(this).target; }
	get srcElement() { return this.target; }
	get currentTarget() { return state.get(this).current; }
	get eventPhase() { return state.get(this).phase; }
	get timeStamp() { return state.get(this).ts; }
	get defaultPrevented() {
		const s = state.get(this);
		return s.id ? h.evPrevented(s.id) : s.canceled;
	}
	get returnValue() { return !this.defaultPrevented; }
	set returnValue(v) { if (!v) this.preventDefault(); }
	get cancelBubble() { return state.get(this).stop; }
	set cancelBubble(v) { if (v) this.stopPropagation(); }
	composedPath() {
		const s = state.get(this);
		if (s.id) return h.evPath(s.id).map(wrap);
		const out = [];
		for (let n = this.target; n; n = winRefs.has(n) ? null : n.parentNode || (n.nodeType === 9 ? n.defaultView : null)) out.push(n);
		return out;
	}
	stopPropagation() {
		const s = state.get(this);
		s.stop = true;
		if (s.id) h.evStop(s.id, false);
	}
	stopImmediatePropagation() {
		const s = state.get(this);
		s.stop = s.immediate = true;
		if (s.id) h.evStop(s.id, true);
	}
	preventDefault() {
		const s = state.get(this);
		if (!s.cancelable || s.passive) return;
		s.canceled = true;
		if (s.id) h.evPrevent(s.id);
	}
	initEvent(type, bubbles = undefined, cancelable = undefined) {
		const s = state.get(this);
		if (s.dispatching) return;
		Object.assign(s, { type: String(type), bubbles: !!bubbles, cancelable: !!cancelable,
			stop: false, canceled: false, trusted: false, target: null });
	}
}
def(Event, { NONE: 0, CAPTURING_PHASE: 1, AT_TARGET: 2, BUBBLING_PHASE: 3 });
def(Event.prototype, { NONE: 0, CAPTURING_PHASE: 1, AT_TARGET: 2, BUBBLING_PHASE: 3 });

class CustomEvent extends Event {
	#detail;
	constructor(type, init) {
		needs('CustomEvent', 1, arguments.length);
		super(type, init);
		this.#detail = init && init.detail !== undefined ? init.detail : null;
	}
	get detail() { return this.#detail; }
	initCustomEvent(type, bubbles = undefined, cancelable = undefined, detail = undefined) {
		if (state.get(this).dispatching) return;
		this.initEvent(type, bubbles, cancelable);
		this.#detail = detail === undefined ? null : detail;
	}
}

// createEventNames maps the names createEvent takes, lowercased, to the
// interfaces of the events it makes.
const createEventNames = new Map(Object.entries({
	animationevent: 'AnimationEvent', beforeunloadevent: 'BeforeUnloadEvent', closeevent: 'CloseEvent',
	compositionevent: 'CompositionEvent', customevent: 'CustomEvent', devicemotionevent: 'DeviceMotionEvent',
	deviceorientationevent: 'DeviceOrientationEvent', dragevent: 'DragEvent', errorevent: 'ErrorEvent', event: 'Event',
	events: 'Event', focusevent: 'FocusEvent', hashchangeevent: 'HashChangeEvent', htmlevents: 'Event',
	idbversionchangeevent: 'IDBVersionChangeEvent', keyboardevent: 'KeyboardEvent', keyboardevents: 'KeyboardEvent',
	messageevent: 'MessageEvent', mouseevent: 'MouseEvent', mouseevents: 'MouseEvent', pagetransitionevent: 'PageTransitionEvent',
	popstateevent: 'PopStateEvent', storageevent: 'StorageEvent', svgevents: 'Event', textevent: 'TextEvent',
	trackevent: 'TrackEvent', transitionevent: 'TransitionEvent', uievent: 'UIEvent', uievents: 'UIEvent',
	webglcontextevent: 'WebGLContextEvent', wheelevent: 'WheelEvent',
}));
// createdBy makes the events document.createEvent makes of the interfaces
// scripts may not construct.
const createdBy = S.createdBy ??= new WeakMap();

// A UIEvent's which is its key's code for a KeyboardEvent, its button
// counted from 1 for a MouseEvent, else 0, as Chrome has it.
let keyWhich, mouseWhich, placeMouse;
class UIEvent extends Event {
	#detail; #view; #caps;
	constructor(type, init) {
		needs('UIEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		this.#detail = init.detail | 0;
		const caps = init.sourceCapabilities ?? null;
		if (caps !== null && !(typeof g.InputDeviceCapabilities === 'function' && caps instanceof g.InputDeviceCapabilities))
			throw new TypeError(`Failed to construct '${below(UIEvent, new.target)}': Failed to read the 'sourceCapabilities' property from '${below(UIEvent, new.target)}Init': Failed to convert value to 'InputDeviceCapabilities'.`);
		this.#caps = caps;
		this.#view = init.view || null;
	}
	get view() { return this.#view; }
	get detail() { return this.#detail; }
	get sourceCapabilities() { return this.#caps; }
	get which() {
		if (!(this instanceof UIEvent)) throw new TypeError('Illegal invocation');
		return keyWhich(this) ?? mouseWhich(this) ?? 0;
	}
	initUIEvent(type, bubbles = false, cancelable = false, view = null, detail = 0) {
		needs("'initUIEvent' on 'UIEvent'", 1, arguments.length, true);
		if (view !== null && !winRefs.has(view))
			throw new TypeError("Failed to execute 'initUIEvent' on 'UIEvent': parameter 4 is not of type 'Window'.");
		if (state.get(this).dispatching) return;
		this.initEvent(type, bubbles, cancelable);
		this.#view = view;
		this.#detail = detail | 0;
	}
}

const modifiers = S.modifiers ??= new WeakMap();
const mods = (o, init) => {
	modifiers.set(o, { Alt: !!init.altKey, Control: !!init.ctrlKey, Meta: !!init.metaKey, Shift: !!init.shiftKey });
};
const modProps = {
	get altKey() { return modifiers.get(this).Alt; },
	get ctrlKey() { return modifiers.get(this).Control; },
	get metaKey() { return modifiers.get(this).Meta; },
	get shiftKey() { return modifiers.get(this).Shift; },
	getModifierState(k) {
		return Object.hasOwn(modifiers.get(this), k) && modifiers.get(this)[k];
	},
};

// A MouseEvent's coordinates are whole, as Blink's MouseEvent floors them
// and rounds its offset, but for a PointerEvent other than a click,
// auxclick or contextmenu (PointerEvent::ShouldHaveIntegerCoordinates).
// One the page dispatches has its point as a float, as Blink has a
// pointer's, its page coordinates are the point scrolled and its screen
// ones the point moved by the window's place on the screen; one a script
// makes has its page coordinates at its client ones, and its screen ones
// as it says. Its offset is from the padding edge of its target, worked
// out in floats as Blink's MouseEvent::ComputeRelativePosition does.
const integralPointer = /^(click|auxclick|contextmenu)$/;
// replacedEl reports whether element e lays out as a replaced box, which
// has a place of its own though it is inline.
const replacedEl = e => e instanceof SVGSVGElement ||
	e.namespaceURI === 'http://www.w3.org/1999/xhtml' && /^(img|canvas|video|audio|iframe|embed|object|input|select|textarea|button)$/.test(e.localName);
// layoutParent is the element element e's box is in.
const layoutParent = e => e.assignedSlot ?? (e.parentNode instanceof ShadowRoot ? e.parentNode.host : e.parentElement);
// placedBox is the element whose box has the coordinates element e's has:
// e's own, but for an inline that is not replaced, which has those of its
// containing block, as a LayoutInline does, however it is offset.
const placedBox = e => {
	if (g.getComputedStyle(e).display !== 'inline' || replacedEl(e)) return e;
	do e = layoutParent(e); while (e && /^(inline|contents)$/.test(g.getComputedStyle(e).display));
	return e;
};
// placedOrigin is placedBox(e) and where in its border box e's coordinates
// start: at its corner, or for an inline where the anonymous block its
// line is in starts, if the box has block-level children too.
const placedOrigin = e => {
	const b = placedBox(e), dy = b && b !== e ? h.anonTop(ref(e), ref(b)) : null;
	if (dy == null) return [b, 0, 0];
	const s = g.getComputedStyle(b);
	return [b, (parseFloat(s.borderLeftWidth) || 0) + (parseFloat(s.paddingLeft) || 0), dy];
};
// layered reports whether element e's box makes a paint layer of its own
// that paints itself, as Blink's LayoutBox::LayerTypeRequired has it: one
// positioned, transformed, translucent, filtered, masked, clipped,
// isolated, blended or containing its paint, or a flex or grid item with
// a z-index; scrolling or clipping its overflow does not.
const layered = e => {
	const s = g.getComputedStyle(e), set = k => s[k] != null && s[k] !== '' && s[k] !== 'none';
	if (s.display === 'none') return false;
	if (s.position !== 'static' || +s.opacity < 1 || ['transform', 'translate', 'rotate', 'scale', 'perspective', 'filter',
		'backdropFilter', 'clipPath', 'maskImage'].some(set) || s.transformStyle === 'preserve-3d' || s.backfaceVisibility === 'hidden' ||
		s.isolation === 'isolate' || set('mixBlendMode') && s.mixBlendMode !== 'normal' || /\b(paint|strict|content)\b/.test(s.contain) ||
		/\b(transform|translate|rotate|scale|perspective|opacity|filter)\b/.test(s.willChange)) return true;
	if (s.zIndex === 'auto') return false;
	const p = layoutParent(e);
	return !!p && /(^|-)(flex|grid)$/.test(g.getComputedStyle(p).display);
};
class MouseEvent extends UIEvent {
	#x; #y; #px; #py; #sx; #sy; #ua = false; #button; #buttons; #related;
	constructor(type, init) {
		needs('MouseEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		this.#x = +init.clientX || 0; this.#y = +init.clientY || 0;
		this.#px = this.#x; this.#py = this.#y;
		this.#sx = +init.screenX || 0; this.#sy = +init.screenY || 0;
		this.#button = init.button | 0; this.#buttons = init.buttons | 0;
		this.#related = init.relatedTarget || null;
		mods(this, init);
	}
	#whole(v, to) { return this instanceof PointerEvent && !integralPointer.test(this.type) ? v : to(v); }
	// offset is from the padding edge of the target's box: for an SVG
	// element its outermost svg's, and for an inline its containing
	// block's less its own border, as Blink's LayoutInline has its
	// container's coordinates; under transforms, in the box's coordinates.
	#offset(i) {
		const t = this.target;
		if (!(t instanceof Element)) return i ? this.#py : this.#px;
		let box = t;
		while (box instanceof SVGElement && box.parentElement instanceof SVGElement) box = box.parentElement;
		const cs = getComputedStyle(box), border = parseFloat(i ? cs.borderTopWidth : cs.borderLeftWidth) || 0;
		const o = placedOrigin(box);
		box = o[0];
		if (!box) return i ? this.#py : this.#px;
		const local = h.localPoint(ref(box), this.#x, this.#y);
		if (local) return Math.fround(local[i] - o[1 + i] - border);
		const sc = h.scroll()[i], r = box.getBoundingClientRect();
		const edge = (i ? r.top : r.left) + sc + o[1 + i] + border;
		const at = Math.fround(i ? this.#y : this.#x) + sc;
		return Math.fround((this.#ua ? at : Math.fround(at)) - edge);
	}
	get clientX() { return this.#whole(this.#x, Math.floor); }
	get clientY() { return this.#whole(this.#y, Math.floor); }
	get x() { return this.clientX; }
	get y() { return this.clientY; }
	get pageX() { return this.#whole(this.#px, Math.floor); }
	get pageY() { return this.#whole(this.#py, Math.floor); }
	get screenX() { return this.#whole(this.#sx, Math.floor); }
	get screenY() { return this.#whole(this.#sy, Math.floor); }
	get offsetX() { return this.#whole(this.#offset(0), Math.round); }
	get offsetY() { return this.#whole(this.#offset(1), Math.round); }
	get layerX() { return Math.floor(this.#layer(0)); }
	get layerY() { return Math.floor(this.#layer(1)); }
	// layer is the point in the window less the corner of the box of the
	// paint layer the target's box is in, as Blink's ComputeRelativePosition
	// has it: the page's, which makes it the page point, unless a box around
	// it makes one of its own.
	#layer(i) {
		const page = i ? this.#py : this.#px;
		let n = this.target;
		while (n && !(n instanceof Element && g.getComputedStyle(n).display !== 'contents')) n = n instanceof ShadowRoot ? n.host : n.parentNode;
		if (!n) return page;
		const doc = n.ownerDocument;
		for (let e = n; e; e = layoutParent(e)) {
			if (e !== doc.documentElement && !layered(e)) continue;
			const o = placedOrigin(e), c = o[0] && h.corner(ref(o[0]));
			return c ? page - h.scroll()[i] - c[i] - o[1 + i] : page;
		}
		return page;
	}
	get movementX() { return 0; }
	get movementY() { return 0; }
	get button() { return this.#button; }
	get buttons() { return this.#buttons; }
	get relatedTarget() { return this.#related; }
	static {
		mouseWhich = e => #button in e ? e.#button + 1 : undefined;
		placeMouse = (e, sc) => {
			e.#ua = true;
			e.#px = e.#x + sc[0]; e.#py = e.#y + sc[1];
			const at = h.windowAt();
			e.#sx = e.#x + at[0]; e.#sy = e.#y + at[1];
		};
	}
}
def(MouseEvent.prototype, modProps);

class PointerEvent extends MouseEvent {
	#pid; #ptype; #primary; #pressure;
	constructor(type, init) {
		needs('PointerEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		this.#pid = init.pointerId | 0;
		this.#ptype = init.pointerType === undefined ? '' : String(init.pointerType);
		this.#primary = !!init.isPrimary;
		this.#pressure = +init.pressure || 0;
	}
	get pointerId() { return this.#pid; }
	get pointerType() { return this.#ptype; }
	get isPrimary() { return this.#primary; }
	get width() { return 1; }
	get height() { return 1; }
	get pressure() { return this.#pressure; }
	get tangentialPressure() { return 0; }
	get tiltX() { return 0; }
	get tiltY() { return 0; }
	get twist() { return 0; }
	get altitudeAngle() { return Math.PI / 2; }
	get azimuthAngle() { return 0; }
	getCoalescedEvents() { return this.isTrusted && this.type === 'pointermove' ? [this] : []; }
	getPredictedEvents() { return []; }
}

// What a drag carries: a DataTransfer of its own, or, for the events of
// a drag the page is in, the drag's, which the event may read or change
// as the page lets it.
const dragFormat = f => {
	f = String(f).toLowerCase();
	return f === 'text' ? 'text/plain' : f === 'url' ? 'text/uri-list' : f;
};
const dropEffects = ['none', 'copy', 'link', 'move'];
const allowedEffects = ['none', 'copy', 'copyLink', 'copyMove', 'link', 'linkMove', 'move', 'all', 'uninitialized'];

// setFileList makes FileList l hold files, as a DataTransfer's does as
// its items change; listFiles is the files of a FileList, or undefined
// for another object.
let setFileList, listFiles;
class FileList {
	#files = [];
	constructor(key) {
		if (key !== fileListKey) illegal('FileList');
		setFileList(this, arguments[1] || []);
	}
	get length() { return this.#files.length; }
	item(i) { return this.#files[i] ?? null; }
	static {
		listFiles = l => #files in l ? l.#files : undefined;
		setFileList = (l, files) => {
			for (let i = files.length; i < l.#files.length; i++) delete l[i];
			l.#files = files;
			files.forEach((f, i) => Object.defineProperty(l, i, { enumerable: true, configurable: true, value: f }));
		};
	}
}
Object.defineProperty(FileList.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });
const fileListKey = Symbol();
const fileList = files => new FileList(fileListKey, files);

// fileLists are the FileLists of file inputs, until the files picked for
// one change.
const fileLists = S.fileLists ??= new WeakMap();
// fileOf is the File of [name, type, data, modified, relative path] from
// the host, as web.js makes one.
let fileOf = ([name, type, data, modified]) => new g.File([data], name, { type, lastModified: modified });
function pickedFiles(input) {
	const gen = h.fileGen(ref(input));
	let c = fileLists.get(input);
	if (!c || c.gen !== gen) {
		const files = h.files(ref(input)).map(f => fileOf(f));
		fileLists.set(input, c = { gen, list: fileList(files) });
	}
	return c;
}
// listInputs are the file inputs scripts gave each FileList, which change
// with it.
const listInputs = S.listInputs ??= new WeakMap();
function giveFiles(input, list) {
	filesHook(input, [...list]);
	fileLists.set(input, { gen: h.fileGen(ref(input)), list });
}

const liveTransfers = S.liveTransfers ??= new WeakSet(); // those of drags the user makes

// The drag data stores of the DataTransfers scripts make: their items in
// order, each { kind, type, data }, data a string or a File, and the
// FileList of their files; and the mode of one a clipboard event carries:
// 'rw' as a copy writes it, 'ro' as a paste reads it, 'off' once the
// event is over.
const dtStores = S.dtStores ??= new WeakMap();
const storeOf = dt => {
	let s = dtStores.get(dt);
	if (!s) dtStores.set(dt, s = { items: [], files: null, mode: '' });
	return s;
};
const readOnly = dt => { const m = storeOf(dt).mode; return m === 'ro' || m === 'off'; };
// clipTransfer is a DataTransfer of a clipboard event, in mode, holding
// items.
function clipTransfer(mode, items) {
	const dt = new DataTransfer();
	Object.assign(storeOf(dt), { items, mode });
	return dt;
}
// filesChanged keeps the FileList of store s, and the inputs given it,
// holding its files.
function filesChanged(s) {
	if (!s.files) return;
	setFileList(s.files, s.items.filter(i => i.kind === 'file').map(i => i.data));
	for (const w of listInputs.get(s.files) ?? []) {
		const input = deref(w);
		if (input && fileLists.get(input)?.list === s.files) giveFiles(input, s.files);
	}
}

// dtItems are the items of DataTransfer dt, each { kind, type, data() }:
// a drag's its data by format and the files it carries, in their order.
const dtItems = dt => {
	if (storeOf(dt).mode === 'off') return [];
	if (!liveTransfers.has(dt)) return storeOf(dt).items.map(i => ({ kind: i.kind, type: i.type, data: () => i.data }));
	const files = h.dt('fileTypes').map((type, i) => ({ kind: 'file', type, data: () => dt.files[i] ?? null }));
	return h.dt('items').flatMap(type => type === 'Files' ? files : [{ kind: 'string', type, data: () => dt.getData(type) }]);
};

const itemData = S.itemData ??= new WeakMap(); // DataTransferItem → its item
class DataTransferItem {
	constructor() { illegal('DataTransferItem'); }
	get kind() { return itemData.get(this).kind; }
	get type() { return itemData.get(this).type; }
	getAsFile() {
		const it = itemData.get(this);
		return it.kind === 'file' ? it.data() : null;
	}
	getAsString(cb) {
		const it = itemData.get(this);
		if (it.kind !== 'string' || typeof cb !== 'function') return;
		const v = it.data();
		setTimeout(() => cb(v));
	}
	webkitGetAsEntry() { return null; }
	getAsFileSystemHandle() { return Promise.resolve(null); }
	get [Symbol.toStringTag]() { return 'DataTransferItem'; }
}
const dtItem = it => {
	const o = Object.create(DataTransferItem.prototype);
	itemData.set(o, it);
	return o;
};

const itemLists = S.itemLists ??= new WeakMap(); // DataTransferItemList → its DataTransfer
class DataTransferItemList {
	constructor() { illegal('DataTransferItemList'); }
	get length() { return dtItems(itemLists.get(this)).length; }
	add(data, type = undefined) {
		const what = "Failed to execute 'add' on 'DataTransferItemList': ";
		needs("'add' on 'DataTransferItemList'", 1, arguments.length, true);
		if (arguments.length < 2 && !(data instanceof g.File)) throw new TypeError(what + "parameter 1 is not of type 'File'.");
		const dt = itemLists.get(this);
		if (readOnly(dt)) return null;
		if (liveTransfers.has(dt)) {
			if (arguments.length < 2) return null;
			dt.setData(type, data);
			return this[dtItems(dt).findIndex(i => i.kind === 'string' && i.type === dragFormat(type))] ?? null;
		}
		const s = storeOf(dt);
		let it;
		if (arguments.length < 2) {
			it = { kind: 'file', type: data.type, data };
			s.items.push(it);
			filesChanged(s);
		} else {
			data = String(data);
			type = String(type);
			if (s.items.some(i => i.kind === 'string' && i.type === type))
				throw new DOMException(what + `An item already exists for type '${type}'.`, 'NotSupportedError');
			it = { kind: 'string', type, data };
			s.items.push(it);
		}
		return dtItem({ kind: it.kind, type: it.type, data: () => it.data });
	}
	clear() {
		const dt = itemLists.get(this);
		if (readOnly(dt)) return;
		if (liveTransfers.has(dt)) return void dt.clearData();
		const s = storeOf(dt);
		s.items = [];
		filesChanged(s);
	}
	remove(i) {
		const dt = itemLists.get(this);
		i = i >>> 0;
		if (readOnly(dt)) return;
		if (liveTransfers.has(dt)) {
			const t = dt.types[i];
			if (t !== undefined) dt.clearData(t);
			return;
		}
		const s = storeOf(dt);
		if (i >= s.items.length) return;
		const [it] = s.items.splice(i, 1);
		if (it.kind === 'file') filesChanged(s);
	}
	get [Symbol.toStringTag]() { return 'DataTransferItemList'; }
}
const itemsProxy = dt => {
	const p = new Proxy(Object.create(DataTransferItemList.prototype), itemsHandler(dt));
	itemLists.set(p, dt);
	return p;
};
const itemsHandler = dt => ({
	get(t, k, r) {
		if (typeof k === 'string' && /^\d+$/.test(k)) {
			const it = dtItems(dt)[+k];
			return it === undefined ? undefined : dtItem(it);
		}
		if (k === Symbol.iterator) return function* () { for (let i = 0; i < r.length; i++) yield r[i]; };
		return Reflect.get(t, k, r);
	},
});

class DataTransfer {
	#files;
	get dropEffect() { return liveTransfers.has(this) ? h.dt('effect') : 'none'; }
	set dropEffect(v) {
		v = String(v);
		if (liveTransfers.has(this) && dropEffects.includes(v)) h.dt('setEffect', v);
	}
	get effectAllowed() { return liveTransfers.has(this) ? h.dt('allowed') : storeOf(this).allowed ?? (storeOf(this).mode ? 'uninitialized' : 'none'); }
	set effectAllowed(v) {
		v = String(v);
		if (liveTransfers.has(this) && allowedEffects.includes(v)) h.dt('setAllowed', v);
	}
	get types() {
		if (liveTransfers.has(this)) return Object.freeze(h.dt('types'));
		if (storeOf(this).mode === 'off') return Object.freeze([]);
		const items = storeOf(this).items;
		const out = items.filter(i => i.kind === 'string').map(i => i.type);
		if (items.some(i => i.kind === 'file')) out.push('Files');
		return Object.freeze(out);
	}
	get files() {
		if (!liveTransfers.has(this)) {
			const s = storeOf(this);
			if (s.mode === 'off') return fileList([]);
			return s.files ??= fileList(s.items.filter(i => i.kind === 'file').map(i => i.data));
		}
		const fs = h.dt('files');
		if (!this.#files || this.#files.length !== fs.length)
			this.#files = fileList(fs.map(([name, type, data, modified]) => new g.File([data], name, { type, lastModified: modified })));
		return this.#files;
	}
	get items() { return itemsProxy(this); }
	setData(format, data) {
		if (arguments.length < 2) throw new TypeError(`Failed to execute 'setData' on 'DataTransfer': 2 arguments required, but only ${arguments.length} present.`);
		const f = dragFormat(format), v = String(data);
		if (readOnly(this)) return;
		if (liveTransfers.has(this)) return void h.dt('set', f, v);
		const s = storeOf(this);
		s.items = s.items.filter(i => i.kind !== 'string' || i.type !== f);
		s.items.push({ kind: 'string', type: f, data: v });
	}
	getData(format) {
		if (arguments.length < 1) throw new TypeError("Failed to execute 'getData' on 'DataTransfer': 1 argument required, but only 0 present.");
		const f = dragFormat(format);
		let v;
		if (liveTransfers.has(this)) v = h.dt('get', f);
		else if (storeOf(this).mode === 'off') v = '';
		else v = storeOf(this).items.find(i => i.kind === 'string' && i.type === f)?.data ?? '';
		if (String(format).toLowerCase() === 'url') v = v.split(/\r?\n/).find(l => l && l[0] !== '#') ?? '';
		return v;
	}
	clearData(format = undefined) {
		const f = format === undefined ? '' : dragFormat(format);
		if (readOnly(this)) return;
		if (liveTransfers.has(this)) return void h.dt('clear', f);
		const s = storeOf(this);
		s.items = s.items.filter(i => i.kind !== 'string' || f && i.type !== f);
	}
	setDragImage(image, x, y) {}
	get [Symbol.toStringTag]() { return 'DataTransfer'; }
}

class DragEvent extends MouseEvent {
	#dt;
	constructor(type, init) {
		needs('DragEvent', 1, arguments.length);
		super(type, init);
		this.#dt = (init && init.dataTransfer) || null;
	}
	get dataTransfer() { return this.#dt; }
}

// A wheel event's legacy wheelDelta is, made by a script, its deltas cut to
// whole numbers unless given; from the wheel, 120 a notch the other way,
// each event a notch as Chrome counts those it is sent.
const wholeDelta = v => v > 2147483647 ? 2147483647 : v < -2147483648 ? -2147483648 : Math.trunc(v) || 0;
class WheelEvent extends MouseEvent {
	#dx; #dy; #dz; #mode; #wdx; #wdy;
	constructor(type, init) {
		needs('WheelEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		const wx = init.wheelDeltaX | 0, wy = init.wheelDeltaY | 0;
		this.#wdx = wx || wholeDelta(+init.deltaX || 0); this.#wdy = wy || wholeDelta(+init.deltaY || 0);
		this.#dx = +init.deltaX || -wx || 0; this.#dy = +init.deltaY || -wy || 0; this.#dz = +init.deltaZ || 0;
		this.#mode = init.deltaMode | 0;
	}
	get deltaX() { return this.#dx; }
	get deltaY() { return this.#dy; }
	get deltaZ() { return this.#dz; }
	get deltaMode() { return this.#mode; }
	get wheelDeltaX() { return this.#wdx; }
	get wheelDeltaY() { return this.#wdy; }
	get wheelDelta() { return this.#wdy || this.#wdx; }
}

class KeyboardEvent extends UIEvent {
	#key; #code; #repeat; #location; #keyCode; #charCode;
	constructor(type, init) {
		needs('KeyboardEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		this.#key = init.key === undefined ? '' : String(init.key);
		this.#code = init.code === undefined ? '' : String(init.code);
		this.#repeat = !!init.repeat;
		this.#location = init.location >>> 0;
		this.#charCode = init.charCode >>> 0;
		this.#keyCode = init.keyCode >>> 0;
		mods(this, init);
	}
	get key() { return this.#key; }
	get code() { return this.#code; }
	get repeat() { return this.#repeat; }
	get location() { return this.#location; }
	get isComposing() { return false; }
	get keyCode() { return this.#keyCode; }
	static { keyWhich = e => #key in e ? e.#keyCode : undefined; }
	get charCode() { return this.#charCode; }
}
def(KeyboardEvent.prototype, modProps);

// keyCodes are the Windows virtual-key codes of the keys of a US keyboard
// by code, which Chrome gives a key event from the keyboard as its keyCode.
const keyCodes = {
	Backspace: 8, Tab: 9, Enter: 13, NumpadEnter: 13, ShiftLeft: 16, ShiftRight: 16, ControlLeft: 17, ControlRight: 17,
	AltLeft: 18, AltRight: 18, Pause: 19, CapsLock: 20, Escape: 27, Space: 32, PageUp: 33, PageDown: 34, End: 35, Home: 36,
	ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40, PrintScreen: 44, Insert: 45, Delete: 46,
	MetaLeft: 91, MetaRight: 92, ContextMenu: 93, NumpadMultiply: 106, NumpadAdd: 107, NumpadSubtract: 109,
	NumpadDecimal: 110, NumpadDivide: 111, NumLock: 144, ScrollLock: 145, Semicolon: 186, Equal: 187, Comma: 188,
	Minus: 189, Period: 190, Slash: 191, Backquote: 192, BracketLeft: 219, Backslash: 220, BracketRight: 221, Quote: 222,
};
// keyFields are a key event's keyCode, charCode and location from the
// keyboard: for keypress, the code of the character it types as both.
function keyFields(type, key, code) {
	let m;
	const side = /^(?:Shift|Control|Alt|Meta)(Left|Right)$/.exec(code);
	const location = side ? (side[1] === 'Left' ? 1 : 2) : /^Numpad/.test(code) ? 3 : 0;
	if (type === 'keypress') {
		const c = key === 'Enter' ? 13 : [...key].length === 1 ? key.codePointAt(0) : 0;
		return { keyCode: c, charCode: c, location };
	}
	let k = keyCodes[code] ?? 0;
	if ((m = /^(?:Key|Digit)(.)$/.exec(code))) k = m[1].charCodeAt(0);
	else if ((m = /^Numpad(\d)$/.exec(code))) k = 96 + +m[1];
	else if ((m = /^F(\d+)$/.exec(code))) k = 111 + +m[1];
	return { keyCode: k, charCode: 0, location };
}

class FocusEvent extends UIEvent {
	#related;
	constructor(type, init) {
		needs('FocusEvent', 1, arguments.length);
		super(type, init);
		this.#related = init && init.relatedTarget || null;
	}
	get relatedTarget() { return this.#related; }
}

const animInit = S.animInit ??= new WeakMap();

class TransitionEvent extends Event {
	constructor(type, init) {
		needs('TransitionEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		animInit.set(this, { name: String(init.propertyName ?? ''), elapsed: +init.elapsedTime || 0, pseudo: String(init.pseudoElement ?? '') });
	}
	get propertyName() { return animInit.get(this).name; }
	get elapsedTime() { return animInit.get(this).elapsed; }
	get pseudoElement() { return animInit.get(this).pseudo; }
}

class AnimationEvent extends Event {
	constructor(type, init) {
		needs('AnimationEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		animInit.set(this, { name: String(init.animationName ?? ''), elapsed: +init.elapsedTime || 0, pseudo: String(init.pseudoElement ?? '') });
	}
	get animationName() { return animInit.get(this).name; }
	get elapsedTime() { return animInit.get(this).elapsed; }
	get pseudoElement() { return animInit.get(this).pseudo; }
}

const skippedOf = S.skippedOf ??= new WeakMap();

class ContentVisibilityAutoStateChangeEvent extends Event {
	constructor(type, init) {
		needs('ContentVisibilityAutoStateChangeEvent', 1, arguments.length);
		super(type, init);
		skippedOf.set(this, !!(init && init.skipped));
	}
	get skipped() { return skippedOf.get(this); }
}

class SubmitEvent extends Event {
	#submitter;
	constructor(type, init) {
		needs('SubmitEvent', 1, arguments.length);
		super(type, init);
		this.#submitter = init && init.submitter || null;
	}
	get submitter() { return this.#submitter; }
}

class InputEvent extends UIEvent {
	#data; #composing; #inputType; #transfer; #ranges;
	constructor(type, init) {
		needs('InputEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		this.#data = init.data == null ? null : String(init.data);
		this.#composing = !!init.isComposing;
		this.#inputType = init.inputType === undefined ? '' : String(init.inputType);
		this.#transfer = init.dataTransfer ?? null;
		this.#ranges = init.targetRanges ? Array.from(init.targetRanges) : [];
	}
	get data() { return this.#data; }
	get isComposing() { return this.#composing; }
	get inputType() { return this.#inputType; }
	get dataTransfer() { return this.#transfer; }
	getTargetRanges() { return this.#ranges.slice(); }
}

// mkEvent makes the object of an event the page dispatches.
function mkEvent(id, type, bubbles, cancelable, trusted, x, y, button, buttons, detail, related, key, code, repeat, alt, ctrl, meta, shift, composed, plain, name, elapsed, view, oldState, newState, stamp, inputType, data, dx, dy) {
	if (trusted) x = Math.fround(x), y = Math.fround(y);
	const init = { bubbles, cancelable, composed, detail, clientX: x, clientY: y, button, buttons, relatedTarget: wrap(related),
		key, code, repeat, altKey: alt, ctrlKey: ctrl, metaKey: meta, shiftKey: shift, view: winOf.get(view) ?? null };
	let e;
	if (/^(pointer(down|up|move|over|out|enter|leave|cancel)|gotpointercapture|lostpointercapture|click|auxclick|contextmenu)$/.test(type)) {
		// A click from the keyboard has no pointer, nor a point.
		const keyed = trusted && type === 'click' && detail === 0;
		if (keyed) init.clientX = init.clientY = 0;
		Object.assign(init, trusted && !keyed ? { pointerId: 1, pointerType: 'mouse', isPrimary: true, pressure: buttons ? 0.5 : 0 } : { pointerId: -1 });
		e = new PointerEvent(type, init);
	} else if (/^(drag|dragstart|dragend|dragenter|dragleave|dragover|drop)$/.test(type)) {
		if (trusted) {
			init.dataTransfer = new DataTransfer();
			liveTransfers.add(init.dataTransfer);
		}
		e = new DragEvent(type, init);
	} else if (/^(dblclick|mouse(down|up|move|over|out|enter|leave))$/.test(type)) e = new MouseEvent(type, init);
	else if (type === 'wheel' && trusted) {
		const notch = d => d > 0 ? -120 : d < 0 ? 120 : 0;
		e = new WheelEvent(type, { ...init, deltaX: dx, deltaY: dy, wheelDeltaX: notch(dx), wheelDeltaY: notch(dy) });
	}
	else if (/^key(down|up|press)$/.test(type)) e = new KeyboardEvent(type, trusted ? { ...init, ...keyFields(type, key, code) } : init);
	else if (/^(focus|blur|focusin|focusout)$/.test(type)) e = new FocusEvent(type, init);
	else if (type === 'input' && !plain || type === 'beforeinput') {
		// An undo or redo's are the selection, where it is editable.
		const r = type === 'beforeinput' && /^history/.test(inputType) && selection.range;
		const ranges = r && isEditable(r.startContainer.nodeType === 1 ? r.startContainer : r.startContainer.parentNode) ? [staticOf(r)] : [];
		e = new InputEvent(type, { ...init, inputType, data: data || null, targetRanges: ranges });
	}
	else if (type === 'submit') e = new SubmitEvent(type, { bubbles, cancelable, submitter: wrap(related) });
	else if (/^transition(run|start|end|cancel)$/.test(type)) e = new TransitionEvent(type, { bubbles, cancelable, propertyName: name, elapsedTime: elapsed });
	else if (/^animation(start|end|iteration|cancel)$/.test(type)) e = new AnimationEvent(type, { bubbles, cancelable, animationName: name, elapsedTime: elapsed });
	else if (type === 'contentvisibilityautostatechange' && trusted) e = new ContentVisibilityAutoStateChangeEvent(type, { bubbles, cancelable, skipped: detail === 1 });
	else if ((type === 'toggle' || type === 'beforetoggle') && oldState)
		e = new (eventClass('ToggleEvent'))(type, { bubbles, cancelable, oldState, newState, source: wrap(related) });
	else if (type === 'command' && trusted) e = new (eventClass('CommandEvent'))(type, { bubbles, cancelable, source: wrap(related), command: name });
	else if (type === 'pageshow' || type === 'pagehide') e = new (eventClass('PageTransitionEvent'))(type, { bubbles, cancelable });
	else if (type === 'beforeunload' && trusted) {
		e = createdBy.get(eventClass('BeforeUnloadEvent'))();
		e.initEvent(type, bubbles, cancelable);
	}
	else if (type === 'pagereveal') e = new (eventClass('PageRevealEvent'))(type, { bubbles, cancelable });
	else e = new Event(type, init);
	// Page coordinates are of the document of the target, whose window may
	// be a frame's, scrolled apart from this one.
	if (trusted && e instanceof MouseEvent) placeMouse(e, init.view ? [init.view.scrollX, init.view.scrollY] : h.scroll());
	const s = state.get(e);
	s.id = id;
	s.trusted = trusted;
	if (stamp) s.ts = stamp;
	return e;
}
// eventClass is the interface of events named name, of those the platform
// makes in a module of their own.
let eventClass = name => g[name];
// eventCounts are the trusted events of each type the page dispatched, of
// the types Chrome counts, in its order, which web.js counts.
const eventCounts = new Map(('pointerdown touchend input keydown mouseleave mouseenter drop beforeinput pointerenter dragend ' +
	'pointercancel compositionupdate mousedown dragleave dragover mouseup pointerover lostpointercapture mouseover ' +
	'gotpointercapture dblclick keyup keypress pointerup compositionstart auxclick dragstart touchstart compositionend pointerout ' +
	'dragenter touchcancel click contextmenu mouseout pointerleave').split(' ').map(k => [k, 0]));

// The listeners of the nodes and window, which the page calls through
// invoke, and of other event targets, which dispatch calls itself. A
// node's are held by its object, so that a listener holding the object
// does not keep it.
// trust.next makes the next dispatchEvent the platform's, whose event is
// trusted.
const trust = S.trust ??= { next: false };
// native is set while the platform dispatches an event with no script
// running below it, as a browser dispatches the events it fires itself:
// each listener's microtasks then run as it returns.
let native = false;
const lists = S.lists ??= new WeakMap();  // node object → [{type, cb, capture, lid}]
const byLid = S.byLid ??= new Map();      // lid → WeakRef of that record
// The first window's, as byLid is: a registry is collected with its realm,
// and its callbacks never run then.
const lidGone = S.lidGone ??= new FinalizationRegistry(lid => byLid.delete(lid));
const jsLists = S.jsLists ??= new WeakMap();
// jsParents gives the event target an event at a target that is not a
// node goes on to, as its interface's "get the parent" has it.
const jsParents = S.jsParents ??= new WeakMap();

function capture(opts) {
	return typeof opts === 'boolean' ? opts : !!(opts && opts.capture);
}

function find(list, type, cb, cap) {
	return list.findIndex(l => l.type === type && l.cb === cb && l.capture === cap);
}

// invoking holds the events being dispatched to listeners and the
// targets they are invoked on, innermost last: window.event is the
// innermost's whose target is not in a shadow tree.
const invoking = [];

// scriptTimed lists a script of the frame that ran long enough, as web.js
// sets it: of type, run as invoker, the callback fn, if any, from start to
// end.
let scriptTimed = () => {};
// invoked is the target and callback of the listener invoke last called
// with no other invoked below it.
let invoked = null;

// targetName is the name Chrome gives event target t in the invokers of
// its listeners' scripts.
function targetName(t) {
	if (winRefs.has(t)) return 'DOMWindow';
	switch (t.nodeType) {
	case 1: {
		const id = t.getAttribute('id');
		return t.tagName + (id ? '#' + id : '');
	}
	case 9: return '#document';
	}
	return Object.prototype.toString.call(t).slice(8, -1);
}
// listened lists the script of the listener cb of target t for an event
// of type, if it ran long enough since start.
function listened(t, type, cb, start) {
	const end = h.scriptEnds(start);
	if (end >= 0) scriptTimed('event-listener', targetName(t) + '.on' + type, sourceOf(cb, type), start, end);
}
// handlerFns maps the listener of an event handler to the handler, and
// markup the handlers made from an element's attribute.
const handlerFns = S.handlerFns ??= new WeakMap();
const markup = S.markupHandlers ??= new WeakSet();
// sourceOf is where a listener's script is, as Chrome reports it: the
// function cb, or the handler of an event handler, or for one from markup
// the document and its attribute's name; none for an object.
function sourceOf(cb, type) {
	if (typeof cb !== 'function') return null;
	const fn = handlerFns.get(cb) ?? cb;
	return markup.has(fn) ? [String(g.location?.href ?? ''), 'on' + type, 0] : fn;
}

function invoke(lid, ev, id, target, current, phase) {
	const w = byLid.get(lid);
	const l = w && deref(w);
	if (!l) return;
	if (l.once) forget(l);
	const s = state.get(ev);
	s.id = id || s.id;
	s.target = wrap(target);
	s.current = wrap(current);
	s.phase = phase;
	s.passive = l.passive;
	if (!invoking.length) invoked = [s.current, l.cb];
	invoking.push(ev, s.current);
	const n = native;
	native = false;
	try {
		if (typeof l.cb === 'function') l.cb.call(s.current, ev);
		else if (l.cb && typeof l.cb.handleEvent === 'function') l.cb.handleEvent(ev);
	} catch (e) {
		reportError(e);
	}
	if (n) h.checkpoint();
	native = n;
	invoking.length -= 2;
	s.passive = false;
}

function forget(l) {
	byLid.delete(l.lid);
	const list = lists.get(l.o);
	if (list) {
		const i = list.indexOf(l);
		if (i >= 0) list.splice(i, 1);
	}
}

// passiveByDefault reports whether a listener for type at t is passive
// unless it says otherwise: one for the wheel or touches that scroll, at
// a window, a document, or a document's root or body (DOM).
const passiveByDefault = (t, type) => {
	if (!/^(wheel|mousewheel|touchstart|touchmove)$/.test(type)) return false;
	if (winRefs.has(t) || t instanceof Document) return true;
	const d = isNode(t) ? t.ownerDocument : null;
	return !!d && (t === d.documentElement || t === d.body);
};
class EventTarget {
	addEventListener(type, cb, opts = undefined) {
		// An operation called with no this is the global object's (WebIDL).
		const t = this ?? g;
		if (cb == null) return;
		type = String(type);
		const cap = capture(opts);
		const once = !!(opts && typeof opts === 'object' && opts.once);
		const pv = opts && typeof opts === 'object' ? opts.passive : undefined;
		const passive = pv === undefined ? passiveByDefault(t, type) : !!pv;
		const signal = opts && typeof opts === 'object' ? opts.signal : undefined;
		if (signal && signal.aborted) return;
		const r = winRefs.get(t) ?? refs.get(t);
		if (r === undefined) {
			let list = jsLists.get(t);
			if (!list) jsLists.set(t, list = []);
			if (find(list, type, cb, cap) < 0) list.push({ type, cb, capture: cap, once, passive });
			onListen.get(t)?.(type);
			return;
		}
		const o = t;
		let list = lists.get(o);
		if (!list) lists.set(o, list = []);
		if (find(list, type, cb, cap) >= 0) return;
		const l = { type, cb, capture: cap, once, passive, o, lid: 0 };
		l.lid = h.listen(r, type, cap, once, passive);
		list.push(l);
		byLid.set(l.lid, weak(l));
		lidGone.register(l, l.lid);
		if (signal) signal.addEventListener('abort', () => t.removeEventListener(type, cb, cap));
	}
	removeEventListener(type, cb, opts = undefined) {
		const t = this ?? g;
		type = String(type);
		const cap = capture(opts);
		const r = winRefs.get(t) ?? refs.get(t);
		if (r === undefined) {
			const list = jsLists.get(t);
			const i = list ? find(list, type, cb, cap) : -1;
			if (i >= 0) list.splice(i, 1);
			return;
		}
		const list = lists.get(t);
		const i = list ? find(list, type, cb, cap) : -1;
		if (i < 0) return;
		const l = list[i];
		h.unlisten(r, l.lid);
		forget(l);
	}
	dispatchEvent(ev) {
		const t = this ?? g;
		const s = state.get(ev);
		if (!s) throw new TypeError('not an Event');
		if (s.dispatching) throw new DOMException('the event is being dispatched', 'InvalidStateError');
		if (ofClosed(t)) return false;
		s.dispatching = true;
		s.trusted = trust.next;
		trust.next = false;
		s.stop = s.immediate = false;
		const r = winRefs.get(t) ?? refs.get(t);
		let ok;
		try {
			if (r === undefined) ok = dispatchJS(t, ev, s);
			else ok = h.dispatch(r, ev, s.type, s.bubbles, s.cancelable, s.composed);
		} finally {
			s.dispatching = false;
			s.current = null;
			s.phase = 0;
			s.id = 0;
		}
		return ok;
	}
}

// ofClosed reports whether t is a node out of every document's tree whose
// node document is one of closedDocs, whose listeners Chrome runs no event
// to, as it runs none of such a document's own tree, which the page leaves
// out.
function ofClosed(t) {
	if (!S.closedCount || !S.closedOut && !closedDocs.has(document) || !refs.has(t)) return false;
	const root = wrap(h.treeRoot(ref(t)));
	return root.nodeType !== 9 && closedDocs.has(docOfRoot(root));
}

// dispatchJS dispatches ev at an event target that is not a node, and the
// targets jsParents gives above it: capturing down to it, at it, its
// capturing listeners first, and bubbling up if ev bubbles.
function dispatchJS(t, ev, s) {
	s.target = t;
	s.canceled = false;
	s.threw = false;
	const path = [t];
	for (let p = jsParents.get(t)?.(ev); p; p = jsParents.get(p)?.(ev)) path.push(p);
	for (let i = path.length - 1; i > 0 && !s.stop; i--) invokeJS(path[i], ev, s, 1, true);
	if (!s.stop) invokeJS(t, ev, s, 2, true);
	if (!s.stop) invokeJS(t, ev, s, 2, false);
	if (s.bubbles) for (let i = 1; i < path.length && !s.stop; i++) invokeJS(path[i], ev, s, 3, false);
	return !s.canceled;
}

// invokeJS calls the listeners of event target t for ev, those for its
// capturing phase if capture, in phase.
function invokeJS(t, ev, s, phase, capture) {
	s.current = t;
	s.phase = phase;
	for (const l of (jsLists.get(t) || []).slice()) {
		if (l.type !== s.type || l.capture !== capture) continue;
		if (l.once) t.removeEventListener(l.type, l.cb, l.capture);
		s.passive = l.passive;
		invoking.push(ev, t);
		const n = native;
		native = false;
		const start = n ? h.scriptBegins() : -1;
		try {
			if (typeof l.cb === 'function') l.cb.call(t, ev);
			else l.cb.handleEvent(ev);
		} catch (e) {
			s.threw = true;
			reportError(e);
		}
		if (n) {
			h.checkpoint();
			listened(t, s.type, l.cb, start);
		}
		native = n;
		invoking.length -= 2;
		s.passive = false;
		if (s.immediate) break;
	}
}

// The event handler attributes Chrome gives every element, HTML, SVG or
// MathML: its GlobalEventHandlers and DocumentAndElementEventHandlers;
// those it gives documents besides; its WindowEventHandlers, which windows
// have with the elements' but those of copying and pasting, and the
// others it gives windows; and those of the body element, which are its
// window's.
const elementHandlers = ['abort', 'animationend', 'animationiteration', 'animationstart', 'auxclick', 'beforeinput',
	'beforematch', 'beforetoggle', 'beforexrselect', 'blur', 'cancel', 'canplay', 'canplaythrough', 'change', 'click', 'close',
	'command', 'contentvisibilityautostatechange', 'contextlost', 'contextmenu', 'contextrestored', 'copy', 'cuechange', 'cut',
	'dblclick', 'drag', 'dragend', 'dragenter', 'dragleave', 'dragover', 'dragstart', 'drop', 'durationchange', 'emptied',
	'ended', 'error', 'focus', 'formdata', 'gotpointercapture', 'input', 'invalid', 'keydown', 'keypress', 'keyup', 'load',
	'loadeddata', 'loadedmetadata', 'loadstart', 'lostpointercapture', 'mousedown', 'mouseenter', 'mouseleave', 'mousemove',
	'mouseout', 'mouseover', 'mouseup', 'mousewheel', 'paste', 'pause', 'play', 'playing', 'pointercancel', 'pointerdown',
	'pointerenter', 'pointerleave', 'pointermove', 'pointerout', 'pointerover', 'pointerrawupdate', 'pointerup', 'progress',
	'ratechange', 'reset', 'resize', 'scroll', 'scrollend', 'scrollsnapchange', 'scrollsnapchanging', 'securitypolicyviolation',
	'seeked', 'seeking', 'select', 'selectionchange', 'selectstart', 'slotchange', 'stalled', 'submit', 'suspend', 'timeupdate',
	'toggle', 'transitioncancel', 'transitionend', 'transitionrun', 'transitionstart', 'volumechange', 'waiting',
	'webkitanimationend', 'webkitanimationiteration', 'webkitanimationstart', 'webkittransitionend', 'wheel'];
const documentHandlers = [...elementHandlers, 'beforecopy', 'beforecut', 'beforepaste', 'freeze', 'fullscreenchange',
	'fullscreenerror', 'pointerlockchange', 'pointerlockerror', 'prerenderingchange', 'readystatechange', 'resume', 'search',
	'visibilitychange', 'webkitfullscreenchange', 'webkitfullscreenerror'];
const windowEventHandlers = ['afterprint', 'beforeprint', 'beforeunload', 'hashchange', 'languagechange', 'message',
	'messageerror', 'offline', 'online', 'pagehide', 'pagereveal', 'pageshow', 'pageswap', 'popstate', 'rejectionhandled',
	'storage', 'unhandledrejection', 'unload'];
const windowHandlers = [...elementHandlers.filter(t => t !== 'copy' && t !== 'cut' && t !== 'paste'), ...windowEventHandlers,
	'appinstalled', 'beforeinstallprompt', 'devicemotion', 'deviceorientation', 'deviceorientationabsolute', 'gamepadconnected',
	'gamepaddisconnected', 'search'];
const bodyHandlers = ['blur', 'error', 'focus', 'load', 'resize', 'scroll',
	...windowEventHandlers.filter(t => t !== 'pagereveal' && t !== 'pageswap'), 'gamepadconnected', 'gamepaddisconnected'];
const elementHandlerSet = new Set(elementHandlers), bodyHandlerSet = new Set(bodyHandlers);
const handlers = S.handlers ??= new WeakMap();
// eventHandlers gives proto the event handler attributes of types, an
// on<type> for each, as WebIDL has them.
function eventHandlers(proto, types) {
	for (const type of types) Object.defineProperty(proto, 'on' + type, accessors({
		get ['on' + type]() {
			const hs = handlers.get(this);
			return hs && hs[type] ? hs[type].fn : null;
		},
		set ['on' + type](fn) {
			let hs = handlers.get(this);
			if (!hs) handlers.set(this, hs = {});
			if (hs[type]) this.removeEventListener(type, hs[type].wrapper);
			hs[type] = null;
			if (typeof fn !== 'function') return;
			const wrapper = function (e) {
				// A global's onerror takes an error event's message, file,
				// line, column and error, and cancels it returning true.
				if (type === 'error' && this === g && e instanceof ErrorEvent) {
					if (fn.call(this, e.message, e.filename, e.lineno, e.colno, e.error) === true) e.preventDefault();
					return;
				}
				const v = fn.call(this, e);
				// onbeforeunload asks to stay returning anything at all,
				// which becomes the event's returnValue.
				if (type === 'beforeunload' && e instanceof eventClass('BeforeUnloadEvent')) {
					if (v != null) {
						e.preventDefault();
						if (e.returnValue === '') e.returnValue = String(v);
					}
				} else if (v === false) e.preventDefault();
			};
			hs[type] = { fn, wrapper };
			handlerFns.set(wrapper, fn);
			this.addEventListener(type, wrapper);
		},
	}));
}

// pointerOf throws as method does for a pointer id that is not the
// mouse's, the one pointer there is.
function pointerOf(method, id) {
	if (arguments.length < 2) throw new TypeError(`Failed to execute '${method}' on 'Element': 1 argument required, but only 0 present.`);
	if (Number(id) !== 1) throw new DOMException(`Failed to execute '${method}' on 'Element': No active pointer with the given id is found.`, 'NotFoundError');
}

// bindInline compiles the on* attributes of element el into handlers.
function bindInline(el) {
	for (const name of el.getAttributeNames()) bindAttr(el, name);
}

// bindAttr makes attribute name of el, if it is an event handler's, its
// handler, or takes the handler away if el no longer has it.
function bindAttr(el, name) {
	name = name.toLowerCase();
	const type = name.slice(2);
	const body = (el instanceof htmlClasses.get('Body') || el instanceof htmlClasses.get('FrameSet')) && bodyHandlerSet.has(type);
	if (!name.startsWith('on') || !elementHandlerSet.has(type) && !body) return;
	const v = el.getAttribute(name);
	const target = body ? g : el;
	const hs = handlers.get(target);
	if (v === null) {
		if (hs && hs[type]) el[name] = null;
		return;
	}
	if (hs && hs[type] && hs[type].src === v) return;
	try {
		const fn = new Function('event', v);
		markup.add(fn);
		el[name] = fn;
		handlers.get(target)[type].src = v;
	} catch (e) {
		reportError(e);
	}
}

// ── nodes ───────────────────────────────────────────────────────────────


// insertAdjacent inserts n where, beside or in el, as the DOM's insert
// adjacent does, giving n, or null if el has no parent to put it in.
function insertAdjacent(el, where, n) {
	switch (String(where).toLowerCase()) {
	case 'beforebegin': return el.parentNode ? el.parentNode.insertBefore(n, el) : null;
	case 'afterbegin': return el.insertBefore(n, el.firstChild);
	case 'beforeend': return el.appendChild(n);
	case 'afterend': return el.parentNode ? el.parentNode.insertBefore(n, el.nextSibling) : null;
	}
	throw new DOMException('bad position', 'SyntaxError');
}

function toNode(x) {
	return typeof x === 'object' && x !== null && refs.has(x) ? x : document.createTextNode(String(x));
}

function nodesOf(args) {
	if (args.length === 1) return toNode(args[0]);
	const f = document.createDocumentFragment();
	for (const a of args) f.appendChild(toNode(a));
	return f;
}

// Node's members take an Attr, which no handle backs, as one without
// parent or children whose text is its value.
class Node extends EventTarget {
	constructor() { super(); illegal(below(Node, new.target)); }
	get nodeType() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), 2) : h.type(r);
	}
	get nodeName() {
		const r = refs.get(this);
		return r === undefined ? attrState(this).name : h.name(r);
	}
	get parentNode() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), null) : wrap(h.parent(r));
	}
	get parentElement() {
		const p = this.parentNode;
		return p && p.nodeType === 1 ? p : null;
	}
	get firstChild() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), null) : wrap(h.first(r));
	}
	get lastChild() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), null) : wrap(h.last(r));
	}
	get nextSibling() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), null) : wrap(h.next(r));
	}
	get previousSibling() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), null) : wrap(h.prev(r));
	}
	get childNodes() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), staticList([], true)) : live(this, 'childNodes');
	}
	hasChildNodes() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), false) : h.first(r) !== 0;
	}
	get ownerDocument() {
		if (!refs.has(this)) {
			const el = attrState(this).el;
			return el ? el.ownerDocument : document;
		}
		if (this.nodeType === 9) return null;
		return docOfRoot(wrap(h.treeRoot(ref(this))));
	}
	getRootNode(o = undefined) {
		const composed = !!(o && o.composed);
		let n = this;
		for (;;) {
			for (let p = n.parentNode; p; p = p.parentNode) n = p;
			if (!composed || !(n instanceof ShadowRoot)) return n;
			n = n.host;
		}
	}
	get baseURI() {
		const d = this.nodeType === 9 ? this : this.ownerDocument;
		return d === document ? h.base() : d.URL;
	}
	get isConnected() {
		const r = refs.get(this);
		return r === undefined ? (attrState(this), false) : h.domConnected(r);
	}
	get textContent() {
		if (!refs.has(this)) return attrValue(this);
		const t = this.nodeType;
		return t === 9 || t === 10 ? null : h.text(ref(this));
	}
	set textContent(v) {
		if (!refs.has(this)) return setAttrValue(this, v == null ? '' : v);
		if (this.nodeType === 9 || this.nodeType === 10) return;
		h.setText(ref(this), v == null ? '' : String(v));
	}
	get nodeValue() {
		if (!refs.has(this)) return attrValue(this);
		const t = this.nodeType;
		return t === 3 || t === 7 || t === 8 ? h.text(ref(this)) : null;
	}
	set nodeValue(v) {
		if (!refs.has(this)) return setAttrValue(this, v == null ? '' : v);
		const t = this.nodeType;
		if (t === 3 || t === 7 || t === 8) h.setText(ref(this), v == null ? '' : String(v));
	}
	appendChild(c) { return this.insertBefore(c, null); }
	insertBefore(c, before) {
		if (!refs.has(this)) notParent(this, 'insertBefore');
		if (c instanceof Attr) hierarchy('insertBefore', this);
		call(h.insert, ref(this), ref(c), before == null ? 0 : ref(before));
		if (c.nodeType !== 11) nodeDocs.delete(c);
		return c;
	}
	removeChild(c) {
		if (!refs.has(this)) {
			attrState(this);
			throw new DOMException("Failed to execute 'removeChild' on 'Node': The node to be removed is not a child of this node.", 'NotFoundError');
		}
		const top = h.treeRoot(ref(this));
		call(h.remove, ref(this), ref(c));
		left(c, top);
		return c;
	}
	replaceChild(c, old) {
		if (!refs.has(this)) notParent(this, 'replaceChild');
		if (c instanceof Attr) hierarchy('replaceChild', this);
		const top = h.treeRoot(ref(this));
		call(h.replace, ref(this), ref(c), ref(old));
		if (c.nodeType !== 11) nodeDocs.delete(c);
		left(old, top);
		return old;
	}
	contains(o) {
		if (!refs.has(this)) return attrState(this) && o === this;
		return o != null && !(o instanceof Attr) && h.contains(ref(this), ref(o));
	}
	cloneNode(deep = undefined) {
		if (!refs.has(this)) {
			const s = attrState(this);
			return newAttr(null, s.name, attrValue(this), s.local, s.ns, s.prefix);
		}
		const c = wrap(h.clone(ref(this), !!deep));
		return this.nodeType === 9 ? c : owned(this.ownerDocument, c);
	}
	isSameNode(o) { return this === o; }
	isEqualNode(o) {
		if (!refs.has(this)) {
			const s = attrState(this), t = attrStates.get(o);
			return !!t && t.ns === s.ns && t.local === s.local && attrValue(o) === attrValue(this);
		}
		return o != null && refs.has(o) && this.nodeType === o.nodeType &&
			(this.nodeType === 1 ? this.outerHTML === o.outerHTML : this.textContent === o.textContent);
	}
	compareDocumentPosition(o) {
		if (o === this) return 0;
		if (!refs.has(this)) return attrPosition(this, o);
		if (o instanceof Attr) {
			// The other way round, its preceding following and its contains contained by.
			const p = o.compareDocumentPosition(this);
			return p & 33 | (p & 2) << 1 | (p & 4) >> 1 | (p & 8) << 1 | (p & 16) >> 1;
		}
		if (this.contains(o)) return 20;
		if (o.contains(this)) return 10;
		if (this.getRootNode() !== o.getRootNode()) return 33;
		return h.before(ref(this), ref(o)) ? 4 : 2;
	}
	// normalize removes the empty text in this node and joins each run of
	// adjacent text into its first, the live ranges in those moving there.
	normalize() {
		const after = n => {
			for (; n && n !== this; n = n.parentNode) if (n.nextSibling) return n.nextSibling;
			return null;
		};
		for (let n = this.firstChild; n;) {
			if (n.nodeType !== 3) {
				n = n.firstChild ?? after(n);
				continue;
			}
			const next = after(n);
			if (!n.data.length) {
				n.remove();
				n = next;
				continue;
			}
			const run = [];
			for (let c = n.nextSibling; c?.nodeType === 3; c = c.nextSibling) run.push(c);
			if (run.length) {
				let len = n.data.length;
				n.appendData(run.map(c => c.data).join(''));
				for (const c of run) {
					const p = c.parentNode, i = indexOf(c), at = len;
					if (liveRanges.size) eachBoundary((m, o) => {
						if (m === c) return [n, o + at];
						if (m === p && o === i) return [n, at];
					}, true);
					len += c.data.length;
				}
				for (const c of run) c.remove();
			}
			n = after(n);
		}
	}
	lookupNamespaceURI(prefix) {
		return locateNamespace(this, prefix == null || prefix === '' ? null : String(prefix));
	}
	lookupPrefix(ns) {
		if (ns == null || ns === '') return null;
		ns = String(ns);
		for (let e = lookupElement(this); e; e = e.parentElement) {
			if (e.namespaceURI === ns && e.prefix !== null) return e.prefix;
			const l = h.attrList(ref(e));
			for (let i = 0; i < l.length; i += 3)
				if (l[i + 1] === 'xmlns' && h.getAttrNS(ref(e), xmlnsNS, l[i + 2]) === ns) return l[i + 2];
		}
		return null;
	}
	isDefaultNamespace(ns) {
		return locateNamespace(this, null) === (ns == null || ns === '' ? null : String(ns));
	}
}
const xhtml = 'http://www.w3.org/1999/xhtml';
// lookupElement is the element DOM's namespace lookups of node start from.
const lookupElement = n => {
	switch (n.nodeType) {
	case 1: return n;
	case 9: return n.documentElement;
	case 2: return n.ownerElement;
	case 10: case 11: return null;
	}
	return n.parentElement;
};
// locateNamespace is DOM's locate a namespace.
function locateNamespace(node, prefix) {
	for (let e = lookupElement(node); e; e = e.parentElement) {
		if (prefix === 'xml') return xmlNS;
		if (prefix === 'xmlns') return xmlnsNS;
		if (e.namespaceURI !== null && e.prefix === prefix) return e.namespaceURI;
		const l = h.attrList(ref(e));
		for (let i = 0; i < l.length; i += 3) {
			if (l[i] === xmlnsNS && (prefix === null ? l[i + 1] === null && l[i + 2] === 'xmlns' : l[i + 1] === 'xmlns' && l[i + 2] === prefix))
				return h.getAttrNS(ref(e), xmlnsNS, l[i + 2]) || null;
		}
	}
	return null;
}
const nodeConstants = {
	ELEMENT_NODE: 1, ATTRIBUTE_NODE: 2, TEXT_NODE: 3, CDATA_SECTION_NODE: 4, ENTITY_REFERENCE_NODE: 5, ENTITY_NODE: 6,
	PROCESSING_INSTRUCTION_NODE: 7, COMMENT_NODE: 8, DOCUMENT_NODE: 9, DOCUMENT_TYPE_NODE: 10, DOCUMENT_FRAGMENT_NODE: 11, NOTATION_NODE: 12,
	DOCUMENT_POSITION_DISCONNECTED: 1, DOCUMENT_POSITION_PRECEDING: 2, DOCUMENT_POSITION_FOLLOWING: 4,
	DOCUMENT_POSITION_CONTAINS: 8, DOCUMENT_POSITION_CONTAINED_BY: 16, DOCUMENT_POSITION_IMPLEMENTATION_SPECIFIC: 32,
};
for (const o of [Node, Node.prototype])
	for (const [k, value] of Object.entries(nodeConstants)) Object.defineProperty(o, k, { value, enumerable: true });
const notParent = (a, op) => {
	attrState(a);
	throw new DOMException(`Failed to execute '${op}' on 'Node': This node type does not support this method.`, 'HierarchyRequestError');
};
const hierarchy = (op, p) => { throw new DOMException(`Failed to execute '${op}' on 'Node': Nodes of type 'Attr' may not be inserted inside nodes of type '${p.nodeName}'.`, 'HierarchyRequestError'); };
// A valid attribute local name (DOM).
const attrName = /^[^\t\n\f\r \0/=>]+$/;
// xmlName is XML's Name production.
const xmlName = (() => {
	const start = ':A-Z_a-z\\u00C0-\\u00D6\\u00D8-\\u00F6\\u00F8-\\u02FF\\u0370-\\u037D\\u037F-\\u1FFF\\u200C-\\u200D\\u2070-\\u218F' +
		'\\u2C00-\\u2FEF\\u3001-\\uD7FF\\uF900-\\uFDCF\\uFDF0-\\uFFFD\\u{10000}-\\u{EFFFF}';
	return new RegExp(`^[${start}][${start}\\-.0-9\\u00B7\\u0300-\\u036F\\u203F-\\u2040]*$`, 'u');
})();

// The ParentNode and ChildNode mixins.
const parentNode = {
	get children() { return live(this, 'children'); },
	get childElementCount() { return h.children(ref(this), true).length; },
	get firstElementChild() { return wrap(h.children(ref(this), true)[0] || 0); },
	get lastElementChild() {
		const c = h.children(ref(this), true);
		return wrap(c[c.length - 1] || 0);
	},
	append(...ns) { this.appendChild(nodesOf(ns)); },
	prepend(...ns) { this.insertBefore(nodesOf(ns), this.firstChild); },
	replaceChildren(...ns) {
		h.setText(ref(this), '');
		if (ns.length) this.appendChild(nodesOf(ns));
	},
	querySelector(sel) { return wrap(select(this, 'querySelector', h.qs, String(sel))); },
	querySelectorAll(sel) { return select(this, 'querySelectorAll', h.qsaList, String(sel), NodeList.prototype); },
};
// getElementsByTagName and getElementsByClassName, which documents and
// elements have.
const elementsBy = {
	getElementsByTagName(name) {
		name = String(name);
		return live(this, 'tag', String(name));
	},
	getElementsByClassName(names) {
		return live(this, 'cls', String(names));
	},
	getElementsByTagNameNS(ns, local) {
		return live(this, 'tagns', (ns == null ? '' : String(ns)) + '\0' + String(local));
	},
};
const childNode = {
	remove() {
		const p = this.parentNode;
		if (p) p.removeChild(this);
	},
	before(...ns) {
		const p = this.parentNode;
		if (p) p.insertBefore(nodesOf(ns), this);
	},
	after(...ns) {
		const p = this.parentNode;
		if (p) p.insertBefore(nodesOf(ns), this.nextSibling);
	},
	replaceWith(...ns) {
		const p = this.parentNode;
		if (p) p.replaceChild(nodesOf(ns), this);
	},
};
// The NonDocumentTypeChildNode mixin.
const elementSiblings = {
	get nextElementSibling() {
		let n = this.nextSibling;
		while (n && n.nodeType !== 1) n = n.nextSibling;
		return n;
	},
	get previousElementSibling() {
		let n = this.previousSibling;
		while (n && n.nodeType !== 1) n = n.previousSibling;
		return n;
	},
};

class CharacterData extends Node {
	get data() { return h.text(ref(this)); }
	set data(v) { h.setText(ref(this), v == null ? '' : String(v)); }
	get length() { return this.data.length; }
	appendData(s) { this.replaceData(this.length, 0, s); }
	substringData(o, n) { return this.data.substr(o, n); }
	insertData(o, s) { this.replaceData(o, 0, s); }
	deleteData(o, n) { this.replaceData(o, n, ''); }
	replaceData(o, n, s) {
		const d = this.data;
		o = o >>> 0;
		if (o > d.length) throw new DOMException('The offset ' + o + ' is greater than the node\'s length (' + d.length + ').', 'IndexSizeError');
		n = Math.min(n >>> 0, d.length - o);
		s = String(s);
		setData(ref(this), d.slice(0, o) + s + d.slice(o + n));
		dataReplaced(this, o, n, s.length);
	}
}
def(CharacterData.prototype, childNode);
def(CharacterData.prototype, elementSiblings);

class Text extends CharacterData {
	constructor(s = '') { return wrap(h.createText(String(s))); }
	get wholeText() { return this.data; }
	splitText(o) {
		const d = this.data;
		o = o >>> 0;
		if (o > d.length) throw new DOMException('The offset ' + o + ' is larger than the Text node\'s length.', 'IndexSizeError');
		const t = document.createTextNode(d.slice(o));
		const p = this.parentNode;
		if (p) {
			p.insertBefore(t, this.nextSibling);
			if (liveRanges.size) {
				const i = indexOf(this) + 1;
				eachBoundary((n, k) => {
					if (n === this && k > o) return [t, k - o];
					if (n === p && k === i) return [n, k + 1];
				}, true);
			}
		}
		setData(ref(this), d.slice(0, o));
		dataReplaced(this, o, d.length - o, 0);
		return t;
	}
}

class Comment extends CharacterData {
	constructor(s = '') { return wrap(h.createComment(String(s))); }
}

// The DOM has no CDATA sections, which no HTML document holds, but their
// interface is there to patch and test for. Processing instructions are
// only those scripts make.
class CDATASection extends Text {
	constructor() { illegal('CDATASection'); }
}

class ProcessingInstruction extends CharacterData {
	constructor() { illegal('ProcessingInstruction'); }
	get target() { return h.name(ref(this)); }
}

class DocumentType extends Node {
	get name() { return h.name(ref(this)); }
	get publicId() { return h.publicId(ref(this)); }
	get systemId() { return h.systemId(ref(this)); }
}
def(DocumentType.prototype, childNode);

class DocumentFragment extends Node {
	constructor() { return wrap(h.createFragment()); }
	getElementById(id) {
		return this.querySelector('#' + CSS.escape(String(id)));
	}
}
def(DocumentFragment.prototype, parentNode);

// ── shadow trees ────────────────────────────────────────────────────────

class ShadowRoot extends DocumentFragment {
	constructor() { illegal('ShadowRoot'); }
	get host() { return wrap(h.host(ref(this))); }
	get mode() { return h.shadowClosed(h.host(ref(this))) ? 'closed' : 'open'; }
	get delegatesFocus() { return !!(h.shadowInit(h.host(ref(this))) & 2); }
	get clonable() { return !!(h.shadowInit(h.host(ref(this))) & 8); }
	get serializable() { return !!(h.shadowInit(h.host(ref(this))) & 4); }
	get slotAssignment() { return 'named'; }
	get [Symbol.toStringTag]() { return 'ShadowRoot'; }
	get innerHTML() { return h.innerHTML(ref(this)); }
	set innerHTML(v) { call(h.setInnerHTML, ref(this), v == null ? '' : String(v)); }
	getHTML(options = undefined) { return getHTML(this, options, 'ShadowRoot'); }
	setHTMLUnsafe(html) { setHTMLUnsafe(this, arguments, 'ShadowRoot'); }
	elementFromPoint(x, y) { return elementAt(this, x, y); }
	elementsFromPoint(x, y) { return elementsAt(this, x, y); }
	getSelection() { return theSelection; }
	get activeElement() { return retargetIn(wrap(h.active()), this); }
	getAnimations() { return animations.getAnimations(this, { subtree: true }); }
}

// getHTML is node's getHTML(options), on is its interface.
function getHTML(node, options, on) {
	let all = false;
	const roots = [];
	if (options != null) {
		if (typeof options !== 'object' && typeof options !== 'function')
			throw new TypeError(`Failed to execute 'getHTML' on '${on}': The provided value is not of type 'GetHTMLOptions'.`);
		all = !!options.serializableShadowRoots;
		const rs = options.shadowRoots;
		if (rs !== undefined) {
			const bad = what => new TypeError(`Failed to execute 'getHTML' on '${on}': Failed to read the 'shadowRoots' property from 'GetHTMLOptions': ${what}`);
			if (rs === null || typeof rs !== 'object' && typeof rs !== 'function' || typeof rs[Symbol.iterator] !== 'function')
				throw bad('The provided value cannot be converted to a sequence.');
			for (const r of rs) {
				if (!(r instanceof ShadowRoot)) throw bad("Failed to convert value to 'ShadowRoot'.");
				roots.push(ref(r));
			}
		}
	}
	return h.getHTML(ref(node), all, roots);
}
function setHTMLUnsafe(node, args, on) {
	if (!args.length) throw new TypeError(`Failed to execute 'setHTMLUnsafe' on '${on}': 1 argument required, but only 0 present.`);
	call(h.setInnerHTML, ref(node), String(args[0]), false, true);
}

// retargetIn is node n as tree root sees it: the host of the shadow tree n
// is in, outward, until one in root's tree; null if none is.
function retargetIn(n, root) {
	while (n) {
		const r = n.getRootNode();
		if (r === root) return n;
		if (!(r instanceof ShadowRoot)) return null;
		n = r.host;
	}
	return null;
}

// retargetTo is element n as tree root sees it, or n itself if none of
// the hosts n is in is in root's tree, as Blink's TreeScope::Retarget.
const retargetTo = (n, root) => retargetIn(n, root) ?? n;
// elementAt is the element at point (x, y) of the viewport as tree root
// sees it; elementsAt those there from the innermost out, once each.
// caretAt is where the caret goes for point (x, y) of the viewport: a node
// and an offset in it, or null.
const caretAt = (x, y) => {
	const a = h.caretAt(+x || 0, +y || 0);
	return a ? [wrap(a[0]), a[1]] : null;
};
// A CaretPosition is where the caret goes for a point, as
// caretPositionFromPoint has it.
const caretPositions = new WeakMap();
class CaretPosition {
	constructor() { illegal('CaretPosition'); }
	get [Symbol.toStringTag]() { return 'CaretPosition'; }
	get offsetNode() { return caretPositions.get(this)[0]; }
	get offset() { return caretPositions.get(this)[1]; }
	getClientRect() {
		const r = newRange();
		r.setStart(...caretPositions.get(this));
		return r.getBoundingClientRect();
	}
}
const elementAt = (root, x, y) => {
	const n = wrap(h.elementAt(+x || 0, +y || 0));
	return n && retargetTo(n, root);
};
function elementsAt(root, x, y) {
	const out = [];
	for (let n = wrap(h.elementAt(+x || 0, +y || 0)); n; n = n.parentElement ?? (n.parentNode instanceof ShadowRoot ? n.parentNode.host : null)) {
		const t = retargetTo(n, root);
		if (!out.includes(t)) out.push(t);
	}
	return out;
}

const slottable = {
	get assignedSlot() {
		const s = wrap(h.assignedSlot(ref(this)));
		return s && s.getRootNode().mode === 'open' ? s : null;
	},
};
def(Text.prototype, slottable);

// ── elements ────────────────────────────────────────────────────────────

// A DOMTokenList is the tokens of attribute attr of el, which its indexed
// properties are; supported, a set of lowercase tokens, is those supports
// finds, where the attribute has them. attrTokens are the tokens the
// attribute holds, which setAttrTokens writes.
const attrTokens = (el, attr) => (el.getAttribute(attr) || '').split(/[ \t\n\f\r]+/).filter(Boolean);
const setAttrTokens = (el, attr, list) => el.setAttribute(attr, [...new Set(list)].join(' '));
const tokenState = S.tokenState ??= new WeakMap(); // DOMTokenList → [el, attr, supported]
const tokensOf = l => tokenState.get(l) ?? (() => { throw new TypeError('Illegal invocation'); })();
class DOMTokenList {
	constructor() { illegal('DOMTokenList'); }
	get length() { return new Set(attrTokens(...tokensOf(this))).size; }
	get value() { const [el, attr] = tokensOf(this); return el.getAttribute(attr) || ''; }
	set value(v) { const [el, attr] = tokensOf(this); el.setAttribute(attr, String(v)); }
	item(i) { return [...new Set(attrTokens(...tokensOf(this)))][i >>> 0] ?? null; }
	contains(t) { const [el, attr] = tokensOf(this); return h.hasToken(ref(el), attr, String(t)); }
	add(...ts) {
		const [el, attr] = tokensOf(this);
		setAttrTokens(el, attr, [...attrTokens(el, attr), ...ts.map(String)]);
	}
	remove(...ts) {
		const [el, attr] = tokensOf(this), rm = new Set(ts.map(String));
		setAttrTokens(el, attr, attrTokens(el, attr).filter(t => !rm.has(t)));
	}
	toggle(t, force = undefined) {
		t = String(t);
		const has = this.contains(t);
		const on = force === undefined ? !has : !!force;
		if (on && !has) this.add(t);
		if (!on && has) this.remove(t);
		return on;
	}
	replace(a, b) {
		if (!this.contains(a)) return false;
		const [el, attr] = tokensOf(this);
		setAttrTokens(el, attr, attrTokens(el, attr).map(t => t === String(a) ? String(b) : t));
		return true;
	}
	supports(t) {
		const supported = tokensOf(this)[2];
		if (!supported) throw new TypeError("Failed to execute 'supports' on 'DOMTokenList': DOMTokenList has no supported tokens.");
		return supported.has(String(t).toLowerCase());
	}
	toString() { return this.value; }
}
Object.defineProperties(DOMTokenList.prototype, {
	entries: method(Array.prototype.entries), keys: method(Array.prototype.keys), values: method(Array.prototype.values),
	forEach: method(Array.prototype.forEach), [Symbol.iterator]: method(Array.prototype.values),
});
// Chrome lists its iterable's methods first, then its attributes, then
// its operations by name.
for (const k of ['length', 'value', 'add', 'contains', 'item', 'remove', 'replace', 'supports', 'toggle', 'toString']) {
	const d = Object.getOwnPropertyDescriptor(DOMTokenList.prototype, k);
	delete DOMTokenList.prototype[k];
	Object.defineProperty(DOMTokenList.prototype, k, d);
}
// tokenList is el's one DOMTokenList of attribute attr.
const tokenLists = S.tokenLists ??= new WeakMap();
const tokenList = (el, attr, supported) => {
	let m = tokenLists.get(el);
	if (!m) tokenLists.set(el, m = {});
	let l = m[attr];
	if (!l) {
		l = m[attr] = h.tokenList(ref(el), attr, DOMTokenList.prototype);
		tokenState.set(l, [el, attr, supported]);
	}
	return l;
};

// parseStyle splits declaration text into its declarations, in order,
// minding strings and brackets: [name, value, important] each.
function parseStyle(s) {
	const out = [];
	let i = 0;
	while (i < s.length) {
		let j = i, depth = 0, quote = '';
		for (; j < s.length; j++) {
			const c = s[j];
			if (quote) {
				if (c === '\\') j++;
				else if (c === quote) quote = '';
			} else if (c === '"' || c === "'") quote = c;
			else if (c === '(') depth++;
			else if (c === ')') depth--;
			else if (c === ';' && depth <= 0) break;
		}
		const decl = s.slice(i, j);
		const k = decl.indexOf(':');
		if (k > 0) {
			const name = propName(decl.slice(0, k).trim());
			let value = decl.slice(k + 1).trim();
			let important = false;
			const m = /\s*!\s*important$/i.exec(value);
			if (m) { important = true; value = value.slice(0, m.index); }
			if (name) out.push([name, value, important]);
		}
		i = j + 1;
	}
	return out;
}

// propName is property name p as a declaration has it: custom properties'
// as written, others' in lower case, an alias as the property it stands
// for.
const propName = p => (p = String(p), p.startsWith('--') ? p : (p = p.toLowerCase(),
	p === 'word-wrap' ? 'overflow-wrap' : p === '-epub-word-break' ? 'word-break' : p));

const kebab = p => p === 'cssFloat' ? 'float' : p.startsWith('--') ? p :
	p.replace(/^(webkit|moz|ms)(?=[A-Z])/, '-$1').replace(/[A-Z]/g, c => '-' + c.toLowerCase());

// hasProperty is whether a style declaration has attribute k, as Chrome
// gives it one for each property it supports: in camel case, in the
// webkit-prefixed WebkitX form, and as written.
const hasProperty = (t, k) => typeof k !== 'string' || k in t ? Reflect.has(t, k) :
	!k.startsWith('--') && h.isProperty(kebab(k));

// A declaration block maps each property to its declaration, {value,
// important, sub}: a shorthand is kept as its longhands, and sub names
// the shorthand whose value, with var() in it, a longhand waits for.
let shorthandSet = null;
const isShorthand = p => (shorthandSet ??= new Set(h.declShorthands().split('\0'))).has(p);
const longhandLists = new Map();
function longhands(p) {
	let l = longhandLists.get(p);
	if (l === undefined) {
		const t = h.declLonghands(p);
		longhandLists.set(p, l = t ? t.split('\0') : null);
	}
	return l;
}

// expanded is the declarations, [name, declaration] each, that
// declaration name: value gives a block, null if it is not valid.
function expanded(name, value, important) {
	const t = h.declExpand(name, value, important);
	if (t === null) return null;
	const f = t.split('\0'), out = [];
	for (let i = 0; i + 3 < f.length; i += 4) out.push([f[i], { value: f[i + 1], important: f[i + 2] ? 'important' : '', sub: f[i + 3] }]);
	return out;
}

// declBlock is the block that declarations ds, [name, value, important]
// each, give as Chrome parses them: the last declaration of a property
// wins, an important one over the others, and the important ones come
// last; noImportant leaves those out.
function declBlock(ds, noImportant = false) {
	const all = [];
	for (const [name, value, important] of ds) {
		if (important && noImportant) continue;
		const e = expanded(name, value, important);
		if (e) all.push(...e);
	}
	const seen = new Set(), imp = [], rest = [];
	for (let i = all.length - 1; i >= 0; i--) {
		const [n, d] = all[i];
		if (d.important && !seen.has(n)) { seen.add(n); imp.push(all[i]); }
	}
	for (let i = all.length - 1; i >= 0; i--) {
		const [n, d] = all[i];
		if (!d.important && !seen.has(n)) { seen.add(n); rest.push(all[i]); }
	}
	return new Map([...rest.reverse(), ...imp.reverse()]);
}

const flat = m => [...m].map(([k, d]) => k + '\0' + d.value + '\0' + (d.important ? '1' : '') + '\0' + (d.sub || '')).join('\0');
// blockText is block m's text as Chrome serializes it.
const blockText = m => m.size ? h.declText(flat(m)) : '';

// declarations are the block of el's style attribute, which
// setDeclarations writes back.
const styleBlocks = new WeakMap();
function declarations(el) {
	const src = el.getAttribute('style') || '';
	const c = styleBlocks.get(el);
	if (c && c.src === src) return new Map(c.m);
	const m = declBlock(parseStyle(src));
	styleBlocks.set(el, { src, m: new Map(m) });
	return m;
}
function setDeclarations(el, m) {
	const src = blockText(m);
	// Blink writes the style attribute back without a DOM tree version.
	h.quietEdits(true);
	try {
		el.setAttribute('style', src);
	} finally {
		h.quietEdits(false);
	}
	styleBlocks.set(el, { src, m: new Map(m) });
}

// A CSSStyleDeclaration works on the block io gives, as text() and map(),
// and takes, as setText(text) and setMap(map). If io.props, its
// declarations are of properties, shorthands kept as longhands, and
// io.noImportant keeps important ones out; else they are descriptors,
// io.valid(name, value) refusing those that are not.
class CSSStyleDeclaration {
	#io;
	constructor(key, io) {
		if (key !== made) illegal('CSSStyleDeclaration');
		this.#io = io;
	}
	get cssText() { return this.#io.text(); }
	set cssText(v) { this.#io.setText(String(v)); }
	get length() { return this.#io.map().size; }
	item(i) { return [...this.#io.map().keys()][i] || ''; }
	getPropertyValue(p) {
		p = propName(p);
		const m = this.#io.map(), d = m.get(p);
		if (d) return d.sub ? '' : d.value;
		return this.#io.props && isShorthand(p) ? h.declValue(flat(m), p) : '';
	}
	getPropertyPriority(p) {
		p = propName(p);
		const m = this.#io.map(), d = m.get(p);
		if (d) return d.important;
		const ls = this.#io.props && longhands(p);
		return ls && ls.every(l => m.get(l)?.important) ? 'important' : '';
	}
	setProperty(p, v, priority = undefined) {
		p = propName(p);
		priority = priority == null ? '' : String(priority);
		if (priority !== '' && priority.toLowerCase() !== 'important') return;
		const important = priority && 'important';
		if (v == null || (v = String(v)) === '') {
			this.removeProperty(p);
			return;
		}
		let ds;
		if (this.#io.props) {
			if (important && this.#io.noImportant) return;
			ds = expanded(p, v, !!important);
			if (!ds) return;
		} else {
			v = v.trim();
			if (this.#io.valid && !this.#io.valid(p, v)) return;
			ds = [[p, { value: v, important, sub: '' }]];
		}
		const m = this.#io.map();
		let changed = false;
		for (const [n, d] of ds) {
			const o = m.get(n);
			if (o && o.value === d.value && o.important === d.important && (o.sub || '') === d.sub) continue;
			m.set(n, d);
			changed = true;
		}
		if (changed) this.#io.setMap(m);
		else if (this.#io.again && ds.some(([, d]) => /url\(/i.test(d.value))) this.#io.again();
	}
	// removeProperty is, as Chrome's, "" for a shorthand.
	removeProperty(p) {
		p = propName(p);
		const ls = this.#io.props && longhands(p), m = this.#io.map();
		const v = ls ? '' : this.getPropertyValue(p);
		let changed = false;
		for (const n of ls || [p]) changed = m.delete(n) || changed;
		if (changed) this.#io.setMap(m);
		return v;
	}
	[Symbol.iterator]() { return [...this.#io.map().keys()][Symbol.iterator](); }
}

const attrStyle = el => ({
	props: true,
	text: () => blockText(declarations(el)),
	setText: v => setDeclarations(el, declBlock(parseStyle(v))),
	map: () => declarations(el),
	setMap: m => setDeclarations(el, m),
	// A url() set again resolves against the base URL as it is.
	again: () => h.styleAgain(ref(el)),
});
const styleProxy = el => declProxy(attrStyle(el));
// isIndex reports whether property key k is an array index.
const isIndex = k => typeof k === 'string' && /^(0|[1-9]\d*)$/.test(k) && +k < 2 ** 32 - 1;
const declProxy = io => new Proxy(new CSSStyleDeclaration(made, io), {
	get(t, k, recv) {
		if (typeof k !== 'string' || k in t) {
			const v = Reflect.get(t, k, t);
			return typeof v === 'function' && k !== 'constructor' ? v.bind(t) : v;
		}
		if (isIndex(k)) return +k < t.length ? t.item(+k) : undefined;
		return t.getPropertyValue(kebab(k));
	},
	has: (t, k) => isIndex(k) ? +k < t.length : hasProperty(t, k),
	set(t, k, v) {
		if (typeof k !== 'string' || k in t) return Reflect.set(t, k, v, t);
		t.setProperty(kebab(k), v);
		return true;
	},
});

class CSSComputedStyle {
	#el;
	#pseudo;
	#names = null;
	constructor(el, pseudo) {
		this.#el = el;
		this.#pseudo = pseudo;
	}
	// names is the properties the style lists, those of a connected
	// element, kept until the next microtask so that a loop over them
	// matches styles once.
	#list() {
		if (!this.#names) {
			this.#names = this.#el.isConnected ? typedomModule().computedNames(this.#el) : [];
			queueMicrotask(() => { this.#names = null; });
		}
		return this.#names;
	}
	get cssText() { return ''; }
	get length() { return this.#list().length; }
	item(index) {
		needs("'item' on 'CSSStyleDeclaration'", 1, arguments.length, true);
		return this.#list()[index >>> 0] ?? '';
	}
	*[Symbol.iterator]() { yield* this.#list(); }
	getPropertyValue(p) { return h.computed(ref(this.#el), String(p), this.#pseudo); }
	getPropertyPriority() { return ''; }
	setProperty() { throw new DOMException('the computed style is read-only', 'NoModificationAllowedError'); }
	removeProperty() { throw new DOMException('the computed style is read-only', 'NoModificationAllowedError'); }
}

const computedProxy = (el, pseudo) => new Proxy(new CSSComputedStyle(el, pseudo), {
	get(t, k) {
		if (typeof k !== 'string' || k in t) {
			const v = Reflect.get(t, k, t);
			return typeof v === 'function' && k !== 'constructor' ? v.bind(t) : v;
		}
		if (isIndex(k)) return +k < t.length ? t.item(+k) : undefined;
		return t.getPropertyValue(kebab(k));
	},
	has: (t, k) => isIndex(k) ? +k < t.length : hasProperty(t, k),
	ownKeys: t => [...Array(t.length).keys()].map(String).concat(Reflect.ownKeys(t)),
	getOwnPropertyDescriptor(t, k) {
		if (isIndex(k) && +k < t.length) return { value: t.item(+k), writable: false, enumerable: true, configurable: true };
		return Reflect.getOwnPropertyDescriptor(t, k);
	},
	set(t, k) {
		throw new DOMException('the computed style is read-only', 'NoModificationAllowedError');
	},
});

// An element's dataset is a DOMStringMap of its data- attributes, which
// come before the members of its prototype, by their names camel-cased.
class DOMStringMap {
	constructor() { illegal('DOMStringMap'); }
}
const dataName = k => 'data-' + k.replace(/[A-Z]/g, c => '-' + c.toLowerCase());
function setDataset(el, k, v) {
	const pre = `Failed to set a named property '${k}' on 'DOMStringMap': `;
	if (/-[a-z]/.test(k)) throw new DOMException(`${pre}'${k}' is not a valid property name.`, 'SyntaxError');
	const name = dataName(k);
	try {
		el.setAttribute(name, String(v));
	} catch (e) {
		if (e instanceof DOMException && e.name === 'InvalidCharacterError')
			throw new DOMException(`${pre}'${name}' is not a valid attribute name.`, 'InvalidCharacterError');
		throw e;
	}
}
const datasetProxy = el => new Proxy(Object.create(DOMStringMap.prototype), {
	get(t, k, r) {
		if (typeof k === 'string') {
			const v = el.getAttribute(dataName(k));
			if (v !== null) return v;
		}
		return Reflect.get(t, k, r);
	},
	set(t, k, v, r) {
		if (typeof k !== 'string') return Reflect.set(t, k, v, r);
		setDataset(el, k, v);
		return true;
	},
	defineProperty(t, k, d) {
		if (typeof k !== 'string') return Reflect.defineProperty(t, k, d);
		if (!('value' in d)) return false;
		setDataset(el, k, d.value);
		return true;
	},
	deleteProperty(t, k) {
		if (typeof k === 'string' && el.hasAttribute(dataName(k))) el.removeAttribute(dataName(k));
		else return Reflect.deleteProperty(t, k);
		return true;
	},
	has(t, k) { return typeof k === 'string' && el.hasAttribute(dataName(k)) || Reflect.has(t, k); },
	ownKeys(t) {
		return [...el.getAttributeNames().filter(n => n.startsWith('data-') && !/[A-Z]/.test(n))
			.map(n => n.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())), ...Reflect.ownKeys(t)];
	},
	getOwnPropertyDescriptor(t, k) {
		if (typeof k === 'string') {
			const v = el.getAttribute(dataName(k));
			if (v !== null) return { value: v, enumerable: true, configurable: true, writable: true };
		}
		return Reflect.getOwnPropertyDescriptor(t, k);
	},
});

const styles = S.styles ??= new WeakMap();
const datasets = S.datasets ??= new WeakMap();

// The geometry interfaces keep their numbers in geometry: a rectangle's
// x, y, width and height, a point's x, y, z and w.
const geometry = S.geometry ??= new WeakMap();
const coords = o => geometry.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
const rectInit = (r = {}) => [+(r.x ?? 0), +(r.y ?? 0), +(r.width ?? 0), +(r.height ?? 0)];
const pointInit = (p = {}) => [+(p.x ?? 0), +(p.y ?? 0), +(p.z ?? 0), +(p.w ?? 1)];
class DOMRectReadOnly {
	constructor(x = 0, y = 0, width = 0, height = 0) { geometry.set(this, [+x, +y, +width, +height]); }
	static fromRect(r = undefined) { return new DOMRectReadOnly(...rectInit(r)); }
	get x() { return coords(this)[0]; }
	get y() { return coords(this)[1]; }
	get width() { return coords(this)[2]; }
	get height() { return coords(this)[3]; }
	get top() { const c = coords(this); return Math.min(c[1], c[1] + c[3]); }
	get right() { const c = coords(this); return Math.max(c[0], c[0] + c[2]); }
	get bottom() { const c = coords(this); return Math.max(c[1], c[1] + c[3]); }
	get left() { const c = coords(this); return Math.min(c[0], c[0] + c[2]); }
	toJSON() {
		const { x, y, width, height, top, right, bottom, left } = this;
		return { x, y, width, height, top, right, bottom, left };
	}
}
class DOMRect extends DOMRectReadOnly {
	static fromRect(r = undefined) { return new DOMRect(...rectInit(r)); }
}
class DOMPointReadOnly {
	constructor(x = 0, y = 0, z = 0, w = 1) { geometry.set(this, [+x, +y, +z, +w]); }
	static fromPoint(p = undefined) { return new DOMPointReadOnly(...pointInit(p)); }
	get x() { return coords(this)[0]; }
	get y() { return coords(this)[1]; }
	get z() { return coords(this)[2]; }
	get w() { return coords(this)[3]; }
	matrixTransform(m = undefined) { return g.DOMMatrixReadOnly.fromMatrix(m).transformPoint(this); }
	toJSON() { const { x, y, z, w } = this; return { x, y, z, w }; }
}
class DOMPoint extends DOMPointReadOnly {
	static fromPoint(p = undefined) { return new DOMPoint(...pointInit(p)); }
}
// A DOMQuad keeps its four points in quads.
const quads = S.quads ??= new WeakMap();
const corners = o => quads.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();
const notInit = (v, type, failed) => {
	if (v != null && typeof v !== 'object' && typeof v !== 'function') throw new TypeError(`${failed}The provided value is not of type '${type}'.`);
	return v ?? undefined;
};
class DOMQuad {
	constructor(p1 = undefined, p2 = undefined, p3 = undefined, p4 = undefined) {
		quads.set(this, [p1, p2, p3, p4].map(p => DOMPoint.fromPoint(notInit(p, 'DOMPointInit', "Failed to construct 'DOMQuad': "))));
	}
	static fromQuad(other = undefined) {
		const q = notInit(other, 'DOMQuadInit', "Failed to execute 'fromQuad' on 'DOMQuad': ");
		return new DOMQuad(q?.p1, q?.p2, q?.p3, q?.p4);
	}
	static fromRect(other = undefined) {
		const [x, y, w, h] = rectInit(notInit(other, 'DOMRectInit', "Failed to execute 'fromRect' on 'DOMQuad': "));
		return new DOMQuad({ x, y }, { x: x + w, y }, { x: x + w, y: y + h }, { x, y: y + h });
	}
	get p1() { return corners(this)[0]; }
	get p2() { return corners(this)[1]; }
	get p3() { return corners(this)[2]; }
	get p4() { return corners(this)[3]; }
	getBounds() {
		const ps = corners(this), xs = ps.map(p => p.x), ys = ps.map(p => p.y);
		const x = Math.min(...xs), y = Math.min(...ys);
		return new DOMRect(x, y, Math.max(...xs) - x, Math.max(...ys) - y);
	}
	toJSON() {
		const [p1, p2, p3, p4] = corners(this);
		return { p1, p2, p3, p4 };
	}
}
for (const [C, ks] of [[DOMRect, ['x', 'y', 'width', 'height']], [DOMPoint, ['x', 'y', 'z', 'w']]])
	ks.forEach((k, i) => Object.defineProperty(C.prototype, k, accessors({
		get [k]() { return coords(this)[i]; }, set [k](v) { coords(this)[i] = +v; } })));
const rectListKey = Symbol();
class DOMRectList {
	#n;
	constructor(t, rects) {
		if (t !== rectListKey) illegal('DOMRectList');
		rects.forEach((r, i) => Object.defineProperty(this, i, { enumerable: true, configurable: true, value: r }));
		this.#n = rects.length;
	}
	get length() { return this.#n; }
	item(i) { return this[i >>> 0] ?? null; }
}
Object.defineProperty(DOMRectList.prototype, Symbol.iterator, { configurable: true, writable: true, value: Array.prototype.values });
const rectList = rects => new DOMRectList(rectListKey, rects);
// An attribute's Attr is one object while its element has it, which reads
// and writes the element's value, and keeps the value it had once the
// element drops it.
const attrStates = S.attrStates ??= new WeakMap(); // Attr → { el, name, local, ns, prefix, value }
const attrNodes = S.attrNodes ??= new WeakMap();  // element → Map of attribute name → its Attr
const attrMaps = S.attrMaps ??= new WeakMap();   // element → its NamedNodeMap
const mapOwners = S.mapOwners ??= new WeakMap();  // NamedNodeMap → its element

const attrKey = (ns, local) => (ns ?? '') + ' ' + local;
const nsArg = ns => ns == null ? '' : String(ns);
const xmlNS = 'http://www.w3.org/XML/1998/namespace', xmlnsNS = 'http://www.w3.org/2000/xmlns/';

// nsName is [namespace, prefix, local name] of qualified name q in
// namespace ns, checked as an attribute's for op on on.
function nsName(ns, q, op, on) {
	ns = ns == null || ns === '' ? null : String(ns);
	q = String(q);
	const where = `Failed to execute '${op}' on '${on}': `;
	if (!attrName.test(q)) throw new DOMException(where + `The qualified name provided ('${q}') contains the invalid characters.`, 'InvalidCharacterError');
	const i = q.indexOf(':');
	const prefix = i < 0 ? null : q.slice(0, i), local = q.slice(i + 1);
	if (prefix === '') throw new DOMException(where + `The qualified name provided ('${q}') has an empty namespace prefix.`, 'InvalidCharacterError');
	if (local === '') throw new DOMException(where + `The qualified name provided ('${q}') has an empty local name.`, 'InvalidCharacterError');
	const xmlns = q === 'xmlns' || prefix === 'xmlns';
	if (prefix !== null && ns === null || prefix === 'xml' && ns !== xmlNS || xmlns !== (ns === xmlnsNS))
		throw new DOMException(where + (on === 'Element' ? `'${ns ?? ''}' is an invalid namespace for attributes.` : `The namespace URI provided ('${ns ?? ''}') is not valid for the qualified name provided ('${q}').`), 'NamespaceError');
	return [ns, prefix, local];
}

function attrState(a) {
	const s = attrStates.get(a);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
}

function newAttr(el, name, value, local = name, ns = null, prefix = null) {
	const a = Object.create(Attr.prototype);
	attrStates.set(a, { el, name, local, ns, prefix, value });
	return a;
}

// attrNodeOf is the Attr of element el's attribute local in namespace ns,
// which has prefix.
function attrNodeOf(el, ns, prefix, local) {
	const k = attrKey(ns, local);
	let m = attrNodes.get(el);
	if (!m) attrNodes.set(el, m = new Map());
	let a = m.get(k);
	if (!a) m.set(k, a = newAttr(el, prefix === null ? local : prefix + ':' + local, null, local, ns, prefix));
	return a;
}

// attrNode is the Attr of element el's attribute name, or null.
function attrNode(el, name) {
	const at = h.attrAt(ref(el), String(name));
	return at && attrNodeOf(el, ...at);
}

// attrNodeNS is the Attr of element el's attribute local in namespace ns,
// or null.
function attrNodeNS(el, ns, local) {
	ns = ns == null || ns === '' ? null : String(ns);
	local = String(local);
	const l = h.attrList(ref(el));
	for (let i = 0; i < l.length; i += 3) if (l[i] === ns && l[i + 2] === local) return attrNodeOf(el, ns, l[i + 1], local);
	return null;
}

function detachAttr(el, k, value) {
	const m = attrNodes.get(el);
	const a = m && m.get(k);
	if (!a) return;
	m.delete(k);
	const s = attrStates.get(a);
	s.el = null;
	s.value = value;
}

{
	const { removeAttr, removeAttrNS } = h;
	h.removeAttr = (n, name) => {
		const at = h.attrAt(n, name);
		if (!at) return removeAttr(n, name);
		const old = h.getAttrNS(n, at[0] ?? '', at[2]);
		removeAttr(n, name);
		detachAttr(wrap(n), attrKey(at[0], at[2]), old);
	};
	h.removeAttrNS = (n, ns, local) => {
		const old = h.getAttrNS(n, ns, local);
		removeAttrNS(n, ns, local);
		if (old !== null) detachAttr(wrap(n), attrKey(ns || null, local), old);
	};
}

class Attr extends Node {
	get namespaceURI() { return attrState(this).ns; }
	get prefix() { return attrState(this).prefix; }
	get localName() { return attrState(this).local; }
	get name() { return attrState(this).name; }
	get value() { return attrValue(this); }
	set value(v) { setAttrValue(this, v); }
	get ownerElement() { return attrState(this).el; }
	get specified() { attrState(this); return true; }
}
function attrValue(a) {
	const s = attrState(a);
	return s.el ? h.getAttrNS(ref(s.el), nsArg(s.ns), s.local) ?? '' : s.value;
}
function setAttrValue(a, v) {
	const s = attrState(a);
	v = String(v);
	if (s.el) setNS(s.el, s.ns, s.prefix, s.local, v);
	else s.value = v;
}
function setNS(el, ns, prefix, local, v) {
	call(h.setAttrNS, ref(el), nsArg(ns), prefix ?? '', local, v);
	if (ns === null) bindAttr(el, local);
}
// attrPosition is the position of o to Attr a, which is where its element
// is, after it and before its children, with the attributes of an element
// in the order of the element's.
function attrPosition(a, o) {
	const el = attrState(a).el;
	if (o instanceof Attr) {
		const oe = o.ownerElement;
		if (!el || !oe) return 37;
		if (oe === el) {
			const l = h.attrList(ref(el)), at = s => {
				for (let i = 0; i < l.length; i += 3) if (l[i] === s.ns && l[i + 2] === s.local) return i;
			};
			return at(attrState(o)) < at(attrState(a)) ? 34 : 36;
		}
		return el.compareDocumentPosition(oe);
	}
	if (!el) return 37;
	if (o === el) return 10;
	return el.compareDocumentPosition(o);
}

const mapOwner = m => {
	const el = mapOwners.get(m);
	if (!el) throw new TypeError('Illegal invocation');
	return el;
};

class NamedNodeMap {
	constructor() { illegal('NamedNodeMap'); }
	get length() { return h.attrNames(ref(mapOwner(this))).length; }
	item(i) { return attrItem(mapOwner(this), i >>> 0); }
	getNamedItem(name) { return mapOwner(this).getAttributeNode(name); }
	getNamedItemNS(ns, name) { return mapOwner(this).getAttributeNodeNS(ns, name); }
	setNamedItem(a) { return mapOwner(this).setAttributeNode(a); }
	setNamedItemNS(a) { return mapOwner(this).setAttributeNodeNS(a); }
	removeNamedItem(name) {
		const el = mapOwner(this);
		const a = el.getAttributeNode(name);
		if (!a) throw new DOMException(`Failed to execute 'removeNamedItem' on 'NamedNodeMap': No item with name '${name}' was found.`, 'NotFoundError');
		return el.removeAttributeNode(a);
	}
	removeNamedItemNS(ns, name) {
		const el = mapOwner(this);
		const a = el.getAttributeNodeNS(ns, name);
		if (!a) throw new DOMException(`Failed to execute 'removeNamedItemNS' on 'NamedNodeMap': No item with name '${ns}::${name}' was found.`, 'NotFoundError');
		return el.removeAttributeNode(a);
	}
	get [Symbol.toStringTag]() { return 'NamedNodeMap'; }
}
Object.defineProperty(NamedNodeMap.prototype, Symbol.iterator, { value: Array.prototype.values, writable: true, configurable: true });

// The index a property key is, or -1.
const indexOfKey = k => {
	if (typeof k !== 'string' || k === '') return -1;
	const n = +k;
	return n < 4294967295 && String(n >>> 0) === k ? n : -1;
};

// attrItem is the Attr of element el's attribute i, or null.
function attrItem(el, i) {
	const l = h.attrList(ref(el));
	return i * 3 < l.length ? attrNodeOf(el, l[3 * i], l[3 * i + 1], l[3 * i + 2]) : null;
}

// namedNodeMap is element el's attributes: an object with the properties
// of a legacy platform object, its attributes by index and, not
// enumerable, by name.
function namedNodeMap(el) {
	const names = () => h.attrNames(ref(el));
	const own = (t, k) => {
		const i = indexOfKey(k);
		if (i >= 0) {
			const a = attrItem(el, i);
			return a === null ? undefined : { value: a, writable: false, enumerable: true, configurable: true };
		}
		const a = typeof k === 'string' && !(k in t) && attrNode(el, k);
		if (a) return { value: a, writable: false, enumerable: false, configurable: true };
	};
	const m = new Proxy(Object.create(NamedNodeMap.prototype), {
		get(t, k, r) {
			const d = own(t, k);
			return d ? d.value : Reflect.get(t, k, r);
		},
		has(t, k) { return own(t, k) !== undefined || Reflect.has(t, k); },
		ownKeys(t) {
			const ns = names();
			return [...ns.map((_, i) => String(i)), ...ns.filter(n => !(n in t)), ...Reflect.ownKeys(t)];
		},
		getOwnPropertyDescriptor(t, k) { return own(t, k) ?? Reflect.getOwnPropertyDescriptor(t, k); },
		set(t, k, v, r) { return own(t, k) === undefined && indexOfKey(k) < 0 && Reflect.set(t, k, v, r); },
		defineProperty(t, k, d) { return own(t, k) === undefined && indexOfKey(k) < 0 && Reflect.defineProperty(t, k, d); },
		deleteProperty(t, k) { return own(t, k) === undefined && Reflect.deleteProperty(t, k); },
		preventExtensions() { return false; },
	});
	mapOwners.set(m, el);
	return m;
}

class Element extends Node {
	checkVisibility(opts = undefined) {
		if (!h.connected(ref(this))) return false;
		const own = computedProxy(this);
		if (own.display === 'none' || own.display === 'contents') return false;
		const opacity = opts && (opts.checkOpacity || opts.opacityProperty);
		const auto = opts && opts.contentVisibilityAuto;
		for (let a = this; a; a = a.assignedSlot || a.parentElement || a.parentNode?.host) {
			const s = a === this ? own : computedProxy(a);
			if (s.display === 'none' || opacity && s.opacity === '0') return false;
			if (a !== this && (s.contentVisibility === 'hidden' || auto && s.contentVisibility === 'auto' && h.skipsContent(ref(a)))) return false;
		}
		return !(opts && (opts.checkVisibilityCSS || opts.visibilityProperty)) || own.visibility === 'visible';
	}
	get tagName() { return h.name(ref(this)); }
	get localName() { return h.local(ref(this)); }
	get namespaceURI() { return h.ns(ref(this)); }
	get prefix() { return null; }
	get id() { return this.getAttribute('id') || ''; }
	set id(v) { this.setAttribute('id', v); }
	get className() { return this.getAttribute('class') || ''; }
	set className(v) { this.setAttribute('class', v); }
	get classList() { return tokenList(this, 'class'); }
	getAttribute(name) { return h.getAttr(ref(this), String(name)); }
	getAttributeNS(ns, name) { return h.getAttrNS(ref(this), nsArg(ns), String(name)); }
	setAttribute(name, v) {
		call(h.setAttr, ref(this), String(name), String(v));
		bindAttr(this, String(name));
	}
	setAttributeNS(ns, name, v) {
		const [url, prefix, local] = nsName(ns, name, 'setAttributeNS', 'Element');
		setNS(this, url, prefix, local, String(v));
	}
	removeAttribute(name) {
		h.removeAttr(ref(this), String(name));
		bindAttr(this, String(name));
	}
	removeAttributeNS(ns, name) {
		h.removeAttrNS(ref(this), nsArg(ns), String(name));
		if (nsArg(ns) === '') bindAttr(this, String(name));
	}
	attachShadow(init) {
		if (arguments.length === 0) throw new TypeError("Failed to execute 'attachShadow' on 'Element': 1 argument required, but only 0 present.");
		const mode = init == null ? undefined : init.mode;
		if (mode !== 'open' && mode !== 'closed')
			throw new TypeError(`Failed to execute 'attachShadow' on 'Element': Failed to read the 'mode' property from 'ShadowRootInit': The provided value '${mode}' is not a valid enum value of type ShadowRootMode.`);
		if (ceDefs.size && this.namespaceURI === xhtml) {
			const d = ceDefs.get(this.localName) ?? ceDefOf.get(this);
			if (d?.disableShadow && (d.localName === this.localName))
				throw new DOMException("Failed to execute 'attachShadow' on 'Element': attachShadow() is disabled by disabledFeatures static field.", 'NotSupportedError');
		}
		const root = wrap(call(h.attachShadow, ref(this), mode === 'closed', !!init.delegatesFocus, !!init.serializable, !!init.clonable));
		// Only a shadow root attached to an element being made or that is
		// custom is available to its internals.
		if (!ceDefOf.has(this) && !ceDefs.get(this.localName)?.stack.some(t => t.el === this)) internalsHidden.add(this);
		return root;
	}
	get shadowRoot() { return h.shadowClosed(ref(this)) ? null : wrap(h.shadowRoot(ref(this))); }
	hasAttribute(name) { return h.getAttr(ref(this), String(name)) !== null; }
	hasAttributeNS(ns, name) { return h.getAttrNS(ref(this), nsArg(ns), String(name)) !== null; }
	hasAttributes() { return h.attrNames(ref(this)).length > 0; }
	setPointerCapture(id) {
		pointerOf('setPointerCapture', id);
		if (!this.isConnected) throw new DOMException("Failed to execute 'setPointerCapture' on 'Element': InvalidStateError", 'InvalidStateError');
		h.capture(ref(this), true);
	}
	releasePointerCapture(id) {
		pointerOf('releasePointerCapture', id);
		h.capture(ref(this), false);
	}
	hasPointerCapture(id) { return Number(id) === 1 && h.hasCapture(ref(this)); }
	getAttributeNames() { return h.attrNames(ref(this)); }
	toggleAttribute(name, force = undefined) {
		const has = this.hasAttribute(name);
		const on = force === undefined ? !has : !!force;
		if (on && !has) this.setAttribute(name, '');
		if (!on && has) this.removeAttribute(name);
		return on;
	}
	get attributes() {
		let m = attrMaps.get(this);
		if (!m) attrMaps.set(this, m = namedNodeMap(this));
		return m;
	}
	getAttributeNode(name) { return attrNode(this, name); }
	getAttributeNodeNS(ns, name) { return attrNodeNS(this, ns, name); }
	setAttributeNode(a) {
		if (!(a instanceof Attr)) throw new TypeError("Failed to execute 'setAttributeNode' on 'Element': parameter 1 is not of type 'Attr'.");
		const s = attrState(a);
		if (s.el === this) return a;
		if (s.el) throw new DOMException("Failed to execute 'setAttributeNode' on 'Element': The node provided is an attribute node that is already an attribute of another Element; attribute nodes must be explicitly cloned.", 'InUseAttributeError');
		const old = attrNodeNS(this, s.ns, s.local);
		const k = attrKey(s.ns, s.local);
		if (old) detachAttr(this, k, old.value);
		let m = attrNodes.get(this);
		if (!m) attrNodes.set(this, m = new Map());
		m.set(k, a);
		const v = s.value;
		s.el = this;
		s.value = null;
		setNS(this, s.ns, s.prefix, s.local, v);
		return old;
	}
	setAttributeNodeNS(a) { return this.setAttributeNode(a); }
	removeAttributeNode(a) {
		if (!(a instanceof Attr)) throw new TypeError("Failed to execute 'removeAttributeNode' on 'Element': parameter 1 is not of type 'Attr'.");
		if (attrState(a).el !== this) throw new DOMException("Failed to execute 'removeAttributeNode' on 'Element': The node provided is owned by another element.", 'NotFoundError');
		h.removeAttrNS(ref(this), nsArg(attrState(a).ns), attrState(a).local);
		if (attrState(a).ns === null) bindAttr(this, attrState(a).local);
		return a;
	}
	get innerHTML() { return h.innerHTML(ref(this)); }
	set innerHTML(v) { call(h.setInnerHTML, ref(this), v == null ? '' : String(v)); }
	getHTML(options = undefined) { return getHTML(this, options, 'Element'); }
	setHTMLUnsafe(html) { setHTMLUnsafe(this, arguments, 'Element'); }
	get outerHTML() { return h.outerHTML(ref(this)); }
	set outerHTML(v) {
		const p = this.parentNode;
		if (!p) return;
		const t = document.createElement('template');
		t.innerHTML = String(v);
		p.replaceChild(t.content, this);
	}
	insertAdjacentHTML(where, html) {
		const t = document.createElement('template');
		t.innerHTML = String(html);
		insertAdjacent(this, where, t.content);
	}
	insertAdjacentElement(where, el) { return insertAdjacent(this, where, el); }
	insertAdjacentText(where, s) { insertAdjacent(this, where, document.createTextNode(String(s))); }
	matches(sel) { return select(this, 'matches', h.matches, String(sel)); }
	webkitMatchesSelector(sel) { return select(this, 'webkitMatchesSelector', h.matches, String(sel)); }
	closest(sel) { return wrap(select(this, 'closest', h.closest, String(sel))); }
	computedStyleMap() { return typedomModule().computedStyleMap(this); }
	getBoundingClientRect() {
		const b = h.bounds(ref(this));
		return b ? new DOMRect(b[0], b[1], b[2], b[3]) : new DOMRect();
	}
	getClientRects() { return rectList(nodeRects(this)); }
	get clientWidth() {
		if (viewportOf(this)) return h.viewportSize()[0];
		const s = h.scrollBox(ref(this));
		if (s) return s[2];
		return Math.round(h.client(ref(this))[0]);
	}
	get clientHeight() {
		if (viewportOf(this)) return h.viewportSize()[1];
		const s = h.scrollBox(ref(this));
		if (s) return s[3];
		return Math.round(h.client(ref(this))[1]);
	}
	get clientLeft() { return Math.round(h.clientEdges(ref(this))[0]); }
	get clientTop() { return Math.round(h.clientEdges(ref(this))[1]); }
	get currentCSSZoom() { return h.cssZoom(ref(this)); }
	get scrollWidth() { if (viewportOf(this)) return h.viewportSize()[2]; const s = h.scrollBox(ref(this)); return s ? s[4] : Math.round(h.client(ref(this))[2]); }
	get scrollHeight() { if (viewportOf(this)) return h.viewportSize()[3]; const s = h.scrollBox(ref(this)); return s ? s[5] : Math.round(h.client(ref(this))[3]); }
	get scrollTop() { if (viewportOf(this)) return h.scroll(true)[1]; const s = h.scrollBox(ref(this)); return s ? s[1] : 0; }
	set scrollTop(v) { scrollElement(this, undefined, +v || 0, false); }
	get scrollLeft() { if (viewportOf(this)) return h.scroll(true)[0]; const s = h.scrollBox(ref(this)); return s ? s[0] : 0; }
	set scrollLeft(v) { scrollElement(this, +v || 0, undefined, false); }
	scrollIntoView(arg = undefined) {
		let block = 'start', inline = 'nearest', b = 0;
		if (arg === false) block = 'end';
		else if (arg !== null && typeof arg === 'object') {
			// A value Chrome does not know scrolls nothing.
			if ((b = scrollBehavior(arg.behavior)) < 0) return;
			if (arg.block !== undefined) block = String(arg.block);
			if (arg.inline !== undefined) inline = String(arg.inline);
		}
		const align = ['start', 'end', 'center', 'nearest'];
		if (!align.includes(block) || !align.includes(inline)) return;
		h.scrollIntoView(ref(this), align.indexOf(block), align.indexOf(inline), b);
	}
	scrollIntoViewIfNeeded(centerIfNeeded = true) { const a = centerIfNeeded ? 5 : 4; h.scrollIntoView(ref(this), a, a); }
	scrollTo(x = undefined, y = undefined) { scrollWith(this, x, y, false); }
	scroll(x = undefined, y = undefined) { scrollWith(this, x, y, false); }
	scrollBy(x = undefined, y = undefined) { scrollWith(this, x, y, true); }
	animate(keyframes, options = undefined) { return animations.animate(this, arguments); }
	getAnimations(options = undefined) { return animations.getAnimations(this, options); }
}
def(Element.prototype, parentNode);
def(Element.prototype, childNode);
def(Element.prototype, elementSiblings);
def(Element.prototype, elementsBy);

const reflectString = (proto, prop, attr = prop.toLowerCase()) => Object.defineProperty(proto, prop, accessors({
	get [prop]() { return this.getAttribute(attr) ?? ''; },
	set [prop](v) { this.setAttribute(attr, v); },
}));
const reflectBool = (proto, prop, attr = prop.toLowerCase()) => Object.defineProperty(proto, prop, accessors({
	get [prop]() { return this.hasAttribute(attr); },
	set [prop](v) { this.toggleAttribute(attr, !!v); },
}));
// reflectEnum reflects an enumerated attribute: its keywords, a string of
// them or an object of each keyword's value, ASCII case-insensitively,
// missing when it is absent, invalid when it is not one of them, and,
// nullable, null when absent; nullable or removable, it is removed when
// set to null.
const reflectEnum = (proto, prop, keywords, { attr = prop.toLowerCase(), missing = '', invalid = missing, nullable = false, removable = nullable } = {}) => {
	const kw = typeof keywords === 'string' ? Object.fromEntries(keywords.split(' ').map(k => [k, k])) : keywords;
	Object.defineProperty(proto, prop, accessors({
		get [prop]() {
			const v = this.getAttribute(attr);
			if (v === null) return nullable ? null : missing;
			const k = asciiLower(v);
			return Object.hasOwn(kw, k) ? kw[k] : invalid;
		},
		set [prop](v) {
			if (removable && v === null) this.removeAttribute(attr);
			else this.setAttribute(attr, v);
		},
	}));
};
// reflectNullable reflects attribute attr as a string, null when absent,
// which setting to null removes.
const reflectNullable = (proto, prop, attr = prop.toLowerCase()) => Object.defineProperty(proto, prop, accessors({
	get [prop]() { return this.getAttribute(attr); },
	set [prop](v) {
		if (v === null) this.removeAttribute(attr);
		else this.setAttribute(attr, v);
	},
}));
const asciiLower = s => s.replace(/[A-Z]+/g, c => c.toLowerCase());

def(Element.prototype, slottable);

// ── custom elements ─────────────────────────────────────────────────────

const pcen = '[-._0-9a-z\u00B7\u00C0-\u00D6\u00D8-\u00F6\u00F8-\u037D\u037F-\u1FFF\u200C\u200D\u203F\u2040' +
	'\u2070-\u218F\u2C00-\u2FEF\u3001-\uD7FF\uF900-\uFDCF\uFDF0-\uFFFD]|[\uD800-\uDB7F][\uDC00-\uDFFF]';
const pcenName = new RegExp(`^[a-z](?:${pcen})*$`);
const reservedNames = new Set(['annotation-xml', 'color-profile', 'font-face', 'font-face-src', 'font-face-uri',
	'font-face-format', 'font-face-name', 'missing-glyph']);
const validCustomName = n => n.includes('-') && pcenName.test(n) && !reservedNames.has(n);

const ceDefs = new Map();      // name → definition
const ceByCtor = new Map();    // constructor → definition
const ceDefOf = S.ceDefOf ??= new WeakMap(); // element → the definition that upgraded or made it
const internalsHidden = S.internalsHidden ??= new WeakSet(); // hosts whose shadow root their internals do not see
const ceFailed = S.ceFailed ??= new WeakSet();
const ceWaiting = new Map();   // name → whenDefined's promise and its resolve
const internals = S.internals ??= new WeakMap();
let ceDefining = false;

// isOption is the is value createElement's options o give: their is, or
// in Chrome's older form o itself, a string; null for none.
function isOption(o) {
	if (typeof o === 'string') return o;
	return o != null && typeof o === 'object' && o.is != null ? String(o.is) : null;
}

// definitionOf is the definition element el would be upgraded by, or null.
function definitionOf(el) {
	const local = el.localName;
	let d = ceDefs.get(local);
	if (d && d.localName === d.name) return d;
	const is = h.isValue(ref(el));
	if (is !== null && (d = ceDefs.get(is)) && d.localName === local) return d;
	return null;
}

function reaction(el, fn, args) {
	try {
		fn.apply(el, args);
	} catch (e) {
		reportError(e);
	}
}

function upgrade(el, d) {
	if (ceDefOf.has(el) || ceFailed.has(el)) return;
	d.stack.push({ el, done: false });
	try {
		const r = Reflect.construct(d.ctor, []);
		if (r !== el) throw new TypeError("Failed to construct 'CustomElement': The result must be the element being upgraded.");
	} catch (e) {
		ceFailed.add(el);
		reportError(e);
		return;
	} finally {
		d.stack.pop();
	}
	ceDefOf.set(el, d);
	h.define(ref(el));
	if (d.formAssociated) faceMade(el);
	if (d.attributeChanged) {
		for (const name of el.getAttributeNames())
			if (d.observed.has(name)) reaction(el, d.attributeChanged, [name, null, el.getAttribute(name)]);
	}
	if (d.connected && h.connected(ref(el))) reaction(el, d.connected, []);
	if (d.formAssociated) {
		// HTML's upgrade steps: the form owner and disabledness it has.
		const [form, disabled] = h.faceState(ref(el));
		const f = wrap(form);
		if (f && d.formAssociatedCb) reaction(el, d.formAssociatedCb, [f]);
		if (disabled && d.formDisabled) reaction(el, d.formDisabled, [true]);
		// Blink's RestoreControlStateOnUpgrade. What the parser makes once
		// its definition is there Chrome makes rather than upgrades, and
		// restores with the other controls.
		if (!parsing) {
			const vec = h.takeFaceState(ref(el));
			if (vec != null) restoreFace(el, vec);
		}
	}
}
// parsing is set while the elements the parser made since the last
// script run are upgraded.
let parsing = false;

// facesMade is whether there are form-associated custom elements.
let facesMade = false;
function faceMade(el) {
	h.formAssociate(ref(el));
	facesMade = true;
}

// faceChanges are the reactions, each element, callback and arguments, of
// the form-associated custom elements whose form owner or disabledness
// changed, those in node detached's tree as they are once it is taken out
// of its parent.
function faceChanges(detached = 0) {
	const out = [];
	for (const [e, form, disabled, moved, set] of h.faceOwnerChanges(detached)) {
		const el = wrap(e), d = ceDefOf.get(el);
		if (!d) continue;
		if (moved && d.formAssociatedCb) out.push(el, d.formAssociatedCb, [wrap(form)]);
		if (set && d.formDisabled) out.push(el, d.formDisabled, [disabled]);
	}
	return out;
}
function faceReact(rs) {
	for (let i = 0; i < rs.length; i += 3) reaction(rs[i], rs[i + 1], rs[i + 2]);
}

// parsedIn upgrades the custom elements the parser made.
function parsedIn() {
	parsing = true;
	try {
		upgradeIn(ref(document));
	} finally {
		parsing = false;
	}
}

function tryUpgrade(el) {
	const d = definitionOf(el);
	if (d) upgrade(el, d);
}

// upgradeIn upgrades the custom elements in node r's tree and the shadow
// trees in it that a definition is for.
function upgradeIn(r) {
	for (const e of h.customIn(r)) {
		const el = wrap(e);
		if (!ceDefOf.has(el)) tryUpgrade(el);
	}
}

class CustomElementRegistry {
	constructor() { illegal('CustomElementRegistry'); }
	define(name, ctor, o = undefined) {
		const fail = (m, kind) => new DOMException("Failed to execute 'define' on 'CustomElementRegistry': " + m, kind);
		name = String(name);
		if (typeof ctor !== 'function')
			throw new TypeError("Failed to execute 'define' on 'CustomElementRegistry': The callback provided as parameter 2 is not a function.");
		if (!validCustomName(name)) throw fail(`"${name}" is not a valid custom element name`, 'SyntaxError');
		if (ceDefs.has(name)) throw fail(`the name "${name}" has already been used with this registry`, 'NotSupportedError');
		if (ceByCtor.has(ctor)) throw fail('this constructor has already been used with this registry', 'NotSupportedError');
		let localName = name;
		if (o != null && o.extends != null) {
			const ext = String(o.extends);
			if (validCustomName(ext)) throw fail(`"${ext}" is a valid custom element name`, 'NotSupportedError');
			if (htmlClassOf(ext) === HTMLUnknownElement) throw fail(`"${ext}" is an HTMLUnknownElement`, 'NotSupportedError');
			localName = ext;
		}
		if (ceDefining) throw fail('this registry is currently defining a definition', 'NotSupportedError');
		ceDefining = true;
		let d;
		try {
			const proto = ctor.prototype;
			if (proto === null || typeof proto !== 'object' && typeof proto !== 'function')
				throw new TypeError("Failed to execute 'define' on 'CustomElementRegistry': The 'prototype' property of the constructor is not an object.");
			const cb = k => {
				const f = proto[k];
				if (f !== undefined && typeof f !== 'function')
					throw new TypeError(`Failed to execute 'define' on 'CustomElementRegistry': The '${k}' property of the prototype is not a function.`);
				return f;
			};
			d = {
				name, localName, ctor, stack: [], observed: new Set(),
				connected: cb('connectedCallback'), disconnected: cb('disconnectedCallback'),
				adopted: cb('adoptedCallback'), attributeChanged: cb('attributeChangedCallback'),
			};
			if (d.attributeChanged) {
				const oa = ctor.observedAttributes;
				if (oa !== undefined) d.observed = new Set(Array.from(oa, String));
			}
			const df = ctor.disabledFeatures;
			const off = df === undefined ? [] : Array.from(df, String);
			d.disableInternals = off.includes('internals');
			d.disableShadow = off.includes('shadow');
			d.formAssociated = !!ctor.formAssociated;
			if (d.formAssociated) {
				d.formAssociatedCb = cb('formAssociatedCallback');
				d.formReset = cb('formResetCallback');
				d.formDisabled = cb('formDisabledCallback');
				d.formStateRestore = cb('formStateRestoreCallback');
			}
		} finally {
			ceDefining = false;
		}
		ceDefs.set(name, d);
		ceByCtor.set(ctor, d);
		upgradeIn(ref(document));
		const w = ceWaiting.get(name);
		if (w) {
			ceWaiting.delete(name);
			w.resolve(ctor);
		}
	}
	get(name) { return ceDefs.get(String(name))?.ctor; }
	getName(ctor) { return ceByCtor.get(ctor)?.name ?? null; }
	whenDefined(name) {
		name = String(name);
		if (!validCustomName(name))
			return Promise.reject(new DOMException(`Failed to execute 'whenDefined' on 'CustomElementRegistry': "${name}" is not a valid custom element name`, 'SyntaxError'));
		const d = ceDefs.get(name);
		if (d) return Promise.resolve(d.ctor);
		let w = ceWaiting.get(name);
		if (!w) {
			let resolve;
			const promise = new Promise(r => { resolve = r; });
			ceWaiting.set(name, w = { promise, resolve });
		}
		return w.promise;
	}
	upgrade(root) { upgradeIn(ref(root)); }
}
const customElements = Object.create(CustomElementRegistry.prototype);

// ElementInternals, as HTML has it: internalsOf maps one to its element.
// faceFiles holds the files of a form-associated custom element's
// submission value, in its entries' order, and faceStates the state its
// setFormValue gave.
const internalsOf = S.internalsOf ??= new WeakMap();
const faceFiles = S.faceFiles ??= new WeakMap();
const faceStates = S.faceStates ??= new WeakMap();
// faceValueHook gives the host a form-associated custom element's
// submission value, as web.js sets it.
let faceValueHook;
class ElementInternals {
	constructor() { illegal('ElementInternals'); }
}
{
	const targetOf = i => {
		const el = internalsOf.get(i);
		if (!el) throw new TypeError('Illegal invocation');
		return el;
	};
	// face is the element of internals i, which must be a form-associated
	// custom element for what, as Blink's IsTargetFormAssociated has it.
	const face = (i, what) => {
		const el = targetOf(i);
		if (!h.isFace(ref(el))) throw new DOMException(what + ': The target element is not a form-associated custom element.', 'NotSupportedError');
		return el;
	};
	const reading = p => `Failed to read the '${p}' property from 'ElementInternals'`;
	const running = m => `Failed to execute '${m}' on 'ElementInternals'`;
	const needs1 = (n, m) => {
		if (n < 1) throw new TypeError(`${running(m)}: 1 argument required, but only 0 present.`);
	};
	const stateSets = new WeakMap();
	const aria = S.internalsAria ??= new WeakMap(); // ElementInternals → attribute → value
	const ariaSet = (i, attr, v) => {
		const el = targetOf(i);
		let m = aria.get(i);
		if (!m) aria.set(i, m = new Map());
		if (v === null || v === undefined) m.delete(attr);
		else m.set(attr, v = String(v));
		h.setInternalsAria(ref(el), attr, v ?? null);
	};
	// The ValidityStateFlags members, in the order WebIDL reads a
	// dictionary's, with their bits.
	const flagBits = ['badInput', 'customError', 'patternMismatch', 'rangeOverflow', 'rangeUnderflow', 'stepMismatch', 'tooLong',
		'tooShort', 'typeMismatch', 'valueMissing'].map(k => [k, 1 << ['valueMissing', 'typeMismatch', 'patternMismatch', 'tooLong',
		'tooShort', 'rangeUnderflow', 'rangeOverflow', 'stepMismatch', 'badInput', 'customError'].indexOf(k)]);
	const value = v => v === null || v === undefined ? null : v instanceof g.File || v instanceof g.FormData ? v : String(v).toWellFormed();
	const m = {
		get form() { return wrap(h.formOwner(ref(face(this, reading('form'))))); },
		get willValidate() { return h.willValidate(ref(face(this, reading('willValidate')))); },
		get validity() { return validityState(face(this, reading('validity'))); },
		get validationMessage() { return h.validationMessage(ref(face(this, reading('validationMessage')))); },
		get labels() { return live(face(this, reading('labels')), 'labels'); },
		get states() {
			let s = stateSets.get(this);
			if (!s) {
				stateSets.set(this, s = Object.create(CustomStateSet.prototype));
				stateSetOf.set(s, [targetOf(this), new Set()]);
			}
			return s;
		},
		get shadowRoot() {
			const el = targetOf(this);
			return internalsHidden.has(el) ? null : wrap(h.shadowRoot(ref(el)));
		},
	};
	const ariaProp = (p, attr) => Object.defineProperty(m, p, {
		...accessors({
			get [p]() {
				targetOf(this);
				return aria.get(this)?.get(attr) ?? null;
			},
			set [p](v) { ariaSet(this, attr, v); },
		}), enumerable: true,
	});
	const ariaName = p => p === 'role' ? 'role' : 'aria-' + p.slice(4).toLowerCase();
	for (const p of ['role', 'ariaAtomic', 'ariaAutoComplete', 'ariaBusy', 'ariaBrailleLabel', 'ariaBrailleRoleDescription', 'ariaChecked',
		'ariaColCount', 'ariaColIndex', 'ariaColSpan', 'ariaCurrent', 'ariaDescription', 'ariaDisabled', 'ariaExpanded', 'ariaHasPopup',
		'ariaHidden', 'ariaInvalid', 'ariaKeyShortcuts', 'ariaLabel', 'ariaLevel', 'ariaLive', 'ariaModal', 'ariaMultiLine',
		'ariaMultiSelectable', 'ariaOrientation', 'ariaPlaceholder', 'ariaPosInSet', 'ariaPressed', 'ariaReadOnly', 'ariaRelevant',
		'ariaRequired', 'ariaRoleDescription', 'ariaRowCount', 'ariaRowIndex', 'ariaRowSpan', 'ariaSelected', 'ariaSetSize', 'ariaSort',
		'ariaValueMax', 'ariaValueMin', 'ariaValueNow', 'ariaValueText'])
		ariaProp(p, ariaName(p));
	Object.assign(m, {
		checkValidity() { return h.checkValidity(ref(face(this, running('checkValidity')))); },
		reportValidity() { return h.reportValidity(ref(face(this, running('reportValidity')))); },
		setFormValue(v, state = undefined) {
			needs1(arguments.length, 'setFormValue');
			v = value(v);
			state = arguments.length > 1 ? value(state) : v;
			const el = face(this, running('setFormValue'));
			setFaceValue(el, v, state);
		},
		setValidity(flags, message = undefined, anchor = undefined) {
			const what = running('setValidity');
			needs1(arguments.length, 'setValidity');
			if (flags !== null && flags !== undefined && typeof flags !== 'object' && typeof flags !== 'function')
				throw new TypeError(`${what}: The provided value is not of type 'ValidityStateFlags'.`);
			let bits = 0;
			if (flags != null) for (const [k, b] of flagBits) if (flags[k]) bits |= b;
			message = message === undefined ? '' : String(message);
			if (anchor !== undefined && !(anchor instanceof HTMLElement)) throw new TypeError(`${what}: parameter 3 is not of type 'HTMLElement'.`);
			const el = face(this, what);
			if (bits && message === '')
				throw new TypeError(`${what}: The second argument should not be empty if one or more flags in the first argument are true.`);
			if (anchor !== undefined) {
				let n = anchor;
				while (n && n !== el) n = n.parentNode ?? (n instanceof ShadowRoot ? n.host : null);
				if (!n) throw new DOMException(`${what}: The Element argument should be a shadow-including inclusive descendant of the target element.`, 'NotFoundError');
			}
			h.setFaceValidity(ref(el), bits, bits ? message : '', anchor === undefined ? 0 : ref(anchor));
		},
	});
	for (const p of ['ariaColIndexText', 'ariaRowIndexText']) ariaProp(p, ariaName(p));
	// The ARIA properties naming elements, each list the same array while
	// the elements in it are.
	const refs = S.internalsRefs ??= new WeakMap(); // ElementInternals → property → element or frozen list
	const notElement = p => new TypeError(`Failed to set the '${p}' property on 'ElementInternals': Failed to convert value to 'Element'.`);
	const refMap = i => {
		targetOf(i);
		let r = refs.get(i);
		if (!r) refs.set(i, r = {});
		return r;
	};
	Object.defineProperty(m, 'ariaActiveDescendantElement', {
		...accessors({
			get ariaActiveDescendantElement() { return refMap(this).ariaActiveDescendantElement ?? null; },
			set ariaActiveDescendantElement(v) {
				if (v !== null && v !== undefined && !(v instanceof Element)) throw notElement('ariaActiveDescendantElement');
				refMap(this).ariaActiveDescendantElement = v ?? null;
				h.setInternalsElements(ref(targetOf(this)), 'aria-activedescendant', v ? [ref(v)] : null);
			},
		}), enumerable: true,
	});
	for (const p of ['ariaControlsElements', 'ariaDescribedByElements', 'ariaDetailsElements', 'ariaErrorMessageElements',
		'ariaFlowToElements', 'ariaLabelledByElements'])
		Object.defineProperty(m, p, {
			...accessors({
				get [p]() { return refMap(this)[p] ?? null; },
				set [p](v) {
					const r = refMap(this), attr = 'aria-' + p.slice(4, -8).toLowerCase();
					if (v === null || v === undefined) {
						r[p] = null;
						h.setInternalsElements(ref(targetOf(this)), attr, null);
						return;
					}
					if (typeof v !== 'object' || typeof v[Symbol.iterator] !== 'function')
						throw new TypeError(`Failed to set the '${p}' property on 'ElementInternals': The provided value cannot be converted to a sequence.`);
					const els = [...v];
					for (const e of els) if (!(e instanceof Element)) throw notElement(p);
					r[p] = Object.freeze(els);
					h.setInternalsElements(ref(targetOf(this)), attr, els.map(ref));
				},
			}), enumerable: true,
		});
	def(ElementInternals.prototype, m);
}

// setFaceValue gives form-associated custom element el submission value
// v and state state, and the state a session history entry keeps of them,
// as Blink's ElementInternals' SaveFormControlState makes it.
function setFaceValue(el, v, state) {
	const list = v instanceof g.FormData;
	const entries = v === null ? null : list ? [...g.FormData.prototype.entries.call(v)] : [['', v]];
	faceFiles.set(el, entries ? entries.map(e => e[1]).filter(x => typeof x !== 'string') : []);
	faceStates.set(el, state instanceof g.FormData ? [...g.FormData.prototype.entries.call(state)] : state);
	// A File a script made has no file behind it, which Blink keeps
	// nothing of.
	const kept = x => typeof x === 'string' ? ['USVString', x] : x instanceof g.File ? ['File']
		: ['FormData', String([...g.FormData.prototype.entries.call(x)].length),
			...[...g.FormData.prototype.entries.call(x)].flatMap(([k, y]) => [k, ...typeof y === 'string' ? ['USVString', y] : ['File']])];
	const vec = [];
	if (v !== null) vec.push('Value', ...kept(v));
	if (state !== null && state !== undefined) vec.push('State', ...kept(state));
	faceValueHook(el, entries, list, vec);
}

// restoreFace restores form-associated custom element el from vec, the
// state a session history entry kept, as Blink's ElementInternals'
// RestoreFormControlState does: its submission value, and its
// formStateRestoreCallback with its state. A file comes back of the name
// kept, empty.
function restoreFace(el, vec) {
	let at = 0;
	const file = () => {
		if (at + 2 >= vec.length) {
			at = vec.length;
			return null;
		}
		const f = new g.File([], vec[at + 1]);
		at += 3;
		return f;
	};
	const section = title => {
		if (vec.length < at + 3 || vec[at] !== title) return null;
		const type = vec[at + 1];
		at += 2;
		if (type === 'USVString') return vec[at++];
		if (type === 'File') return file();
		if (type !== 'FormData' || !/^\d+$/.test(vec[at])) return null;
		const n = +vec[at++], fd = new g.FormData();
		for (let k = 0; k < n; k++) {
			if (at + 2 >= vec.length) return null;
			const name = vec[at++], t = vec[at++];
			if (t === 'File') {
				const f = file();
				if (!f) return null;
				fd.append(name, f);
			} else if (t === 'USVString') fd.append(name, vec[at++]);
			else return null;
		}
		return fd;
	};
	const v = section('Value');
	if (v !== null) setFaceValue(el, v, faceStates.get(el) ?? null);
	const st = section('State');
	const d = ceDefOf.get(el);
	if (st !== null && d?.formStateRestore) reaction(el, d.formStateRestore, [st, 'restore']);
}

// A CustomStateSet holds the custom states of the element of the
// ElementInternals it belongs to, which :state() matches; stateOf maps
// one to its element and its states.
const stateSetOf = new WeakMap();
class CustomStateSet {
	constructor() { illegal('CustomStateSet'); }
}
{
	const st = (s, m, n = 1, got = n) => {
		const v = stateSetOf.get(s);
		if (!v) throw new TypeError('Illegal invocation');
		if (got < n) throw new TypeError(`Failed to execute '${m}' on 'CustomStateSet': ${n} argument required, but only ${got} present.`);
		return v;
	};
	const sync = (el, set) => h.setStates(ref(el), [...set]);
	const m = {
		get size() { return st(this)[1].size; },
		add(v) {
			const [el, set] = st(this, 'add', 1, arguments.length);
			v = String(v);
			if (!set.has(v)) {
				set.add(v);
				sync(el, set);
			}
			return this;
		},
		clear() {
			const [el, set] = st(this);
			if (set.size) {
				set.clear();
				sync(el, set);
			}
		},
		delete(v) {
			const [el, set] = st(this, 'delete', 1, arguments.length);
			const had = set.delete(String(v));
			if (had) sync(el, set);
			return had;
		},
		entries() { return st(this)[1].entries(); },
		forEach(fn, self = undefined) {
			const [, set] = st(this, 'forEach', 1, arguments.length);
			if (typeof fn !== 'function') throw new TypeError("Failed to execute 'forEach' on 'CustomStateSet': The callback provided as parameter 1 is not a function.");
			for (const v of set) fn.call(self, v, v, this);
		},
		has(v) { return st(this, 'has', 1, arguments.length)[1].has(String(v)); },
		keys: null,
		values() { return st(this)[1].values(); },
	};
	m.keys = m.values;
	def(CustomStateSet.prototype, m);
	Object.defineProperty(CustomStateSet.prototype, Symbol.iterator, method(m.values));
}

// leavingCustom is the custom elements in the trees of nodes rs that are
// in the document, which leave it if rs do.
function leavingCustom(rs) {
	const out = [];
	for (const r of rs) {
		if (!h.connected(r)) continue;
		for (const e of h.customIn(r)) {
			const el = wrap(e);
			if (ceDefOf.has(el)) out.push(el);
		}
	}
	return out;
}

function disconnected(els) {
	for (const el of els) {
		const d = ceDefOf.get(el);
		if (d.disconnected) reaction(el, d.disconnected, []);
	}
}

// connected runs the reactions of the custom elements in the trees of
// nodes rs, inserted, if they are in the document.
function connected(rs) {
	for (const r of rs) {
		if (!h.connected(r)) continue;
		for (const e of h.customIn(r)) {
			const el = wrap(e);
			const d = ceDefOf.get(el);
			if (!d) tryUpgrade(el);
			else if (d.connected) reaction(el, d.connected, []);
		}
	}
}

class HTMLElement extends Element {
	// A custom element's constructor reaches this one: it gives back the
	// element its definition upgrades, or makes one.
	constructor() {
		const d = ceByCtor.get(new.target);
		if (!d) illegal(below(HTMLElement, new.target));
		const top = d.stack[d.stack.length - 1];
		if (top) {
			if (top.done) throw new DOMException("Failed to construct 'HTMLElement': This instance is already constructed", 'InvalidStateError');
			top.done = true;
			Object.setPrototypeOf(top.el, new.target.prototype);
			return top.el;
		}
		const el = wrap(call(h.createElement, d.localName));
		Object.setPrototypeOf(el, new.target.prototype);
		ceDefOf.set(el, d);
		h.define(ref(el));
		if (d.formAssociated) faceMade(el);
		return el;
	}
	attachInternals() {
		const fail = m => new DOMException("Failed to execute 'attachInternals' on 'HTMLElement': " + m, 'NotSupportedError');
		const own = ceDefOf.get(this);
		const is = validCustomName(this.localName) ? null : h.isValue(ref(this));
		if (is !== null || own && own.localName !== own.name) throw fail('Unable to attach ElementInternals to a customized built-in element.');
		const d = this.namespaceURI === xhtml ? ceDefs.get(this.localName) : undefined;
		if (!d || d.localName !== d.name) throw fail('Unable to attach ElementInternals to non-custom elements.');
		if (d.disableInternals) throw fail('ElementInternals is disabled by disabledFeature static field.');
		if (internals.has(this)) throw fail('ElementInternals for the specified element was already attached.');
		if (!own && !d.stack.some(t => t.el === this))
			throw fail('The attachInternals() function cannot be called prior to the execution of the custom element constructor.');
		const i = Object.create(ElementInternals.prototype);
		internalsOf.set(i, this);
		internals.set(this, i);
		return i;
	}
	get style() {
		let s = styles.get(this);
		if (!s) styles.set(this, s = styleProxy(this));
		return s;
	}
	set style(v) { this.setAttribute('style', v); }
	get attributeStyleMap() { return typedomModule().attributeStyleMap(this); }
	get dataset() {
		let d = datasets.get(this);
		if (!d) datasets.set(this, d = datasetProxy(this));
		return d;
	}
	get innerText() { return h.innerText(ref(this)); }
	set innerText(v) { this.replaceChildren(renderedText(this, v)); }
	get outerText() { return h.innerText(ref(this)); }
	get offsetWidth() { return Math.round(h.offset(ref(this))[3]); }
	get offsetHeight() { return Math.round(h.offset(ref(this))[4]); }
	get offsetLeft() { return Math.round(h.offset(ref(this))[1]); }
	get offsetTop() { return Math.round(h.offset(ref(this))[2]); }
	get offsetParent() { const p = h.offset(ref(this))[0]; return p ? wrap(p) : null; }
	get tabIndex() { return tabIndexOf(this); }
	set tabIndex(v) { this.setAttribute('tabindex', v | 0); }
	focus(options = undefined) { h.focus(ref(this), focusOptions('HTMLElement', options)); }
	blur() { h.blur(ref(this)); }
	click() {
		if (!ofClosed(this)) h.click(ref(this));
	}
	get isContentEditable() { return isEditable(this); }
	get popover() {
		const v = this.getAttribute('popover');
		if (v === null) return null;
		const l = v.toLowerCase();
		return l === '' || l === 'auto' ? 'auto' : l === 'hint' ? 'hint' : 'manual';
	}
	set popover(v) {
		if (v === null) this.removeAttribute('popover');
		else this.setAttribute('popover', v);
	}
	showPopover(options) { call(h.showPopover, ref(this), popoverSource('showPopover', 'ShowPopoverOptions', options)); }
	hidePopover() { call(h.hidePopover, ref(this)); }
	togglePopover(options) {
		let force = 0, src = 0;
		if (options !== null && (typeof options === 'object' || typeof options === 'function')) {
			src = popoverSource('togglePopover', 'TogglePopoverOptions', options);
			if (options.force !== undefined) force = options.force ? 1 : -1;
		} else if (options !== undefined && options !== null) force = options ? 1 : -1;
		return call(h.togglePopover, ref(this), force, src);
	}
}

// popoverSource is the element options give as the source of a popover
// method, as its options dictionary reads it.
// focusOptions is whether FocusOptions dictionary o asks focus to leave
// the scroll position alone.
function focusOptions(iface, o) {
	if (o === undefined || o === null) return false;
	if (typeof o !== 'object' && typeof o !== 'function')
		throw new TypeError(`Failed to execute 'focus' on '${iface}': The provided value is not of type 'FocusOptions'.`);
	return !!o.preventScroll;
}
function popoverSource(method, dict, o) {
	if (o === undefined || o === null) return 0;
	if (typeof o !== 'object' && typeof o !== 'function')
		throw new TypeError(`Failed to execute '${method}' on 'HTMLElement': The provided value is not of type '${dict}'.`);
	const s = o.source;
	if (s === undefined) return 0;
	if (!(s instanceof HTMLElement))
		throw new TypeError(`Failed to execute '${method}' on 'HTMLElement': Failed to read the 'source' property from '${dict}': Failed to convert value to 'HTMLElement'.`);
	return ref(s);
}

// textSelection is the selection of text field el, or throws as setting
// it on another element does.
// selectable reports whether el has the selection APIs: a text area, or an
// input of type text, search, url, tel or password.
const selectable = el => h.textField(ref(el)) && !(el.localName === 'input' && (el.type === 'email' || el.type === 'number'));
// textSelection is the selection of el, which what, an operation, needs
// el to have.
function textSelection(el, what) {
	if (!selectable(el))
		throw new DOMException(`${what} on 'HTMLInputElement': The input element's type ('${el.type}') does not support selection.`, 'InvalidStateError');
	return h.selection(ref(el));
}

for (const p of ['title', 'lang', 'accessKey']) reflectString(HTMLElement.prototype, p);
for (const p of ['autofocus', 'inert']) reflectBool(HTMLElement.prototype, p);
reflectEnum(HTMLElement.prototype, 'dir', 'ltr rtl auto');
reflectEnum(HTMLElement.prototype, 'autocapitalize', { '': '', off: 'none', none: 'none', on: 'sentences', sentences: 'sentences', words: 'words', characters: 'characters' }, { invalid: 'sentences' });
reflectEnum(HTMLElement.prototype, 'enterKeyHint', 'enter done go next previous search send');
reflectEnum(HTMLElement.prototype, 'inputMode', 'none text tel url email numeric decimal search');
reflectEnum(HTMLElement.prototype, 'virtualKeyboardPolicy', 'auto manual');
// inherited is the state an attribute gives el or the nearest element
// around it whose value is one of states', by keyword, else dflt.
const inherited = (el, attr, states, dflt) => {
	for (let e = el; e; e = e.parentElement) {
		const v = e.getAttribute(attr);
		if (v !== null && Object.hasOwn(states, asciiLower(v))) return states[asciiLower(v)];
	}
	return dflt;
};
def(HTMLElement.prototype, {
	get hidden() {
		const v = this.getAttribute('hidden');
		return v === null ? false : asciiLower(v) === 'until-found' ? 'until-found' : true;
	},
	set hidden(v) {
		if (typeof v === 'string' && asciiLower(v) === 'until-found') this.setAttribute('hidden', 'until-found');
		else this.toggleAttribute('hidden', !!v);
	},
	get draggable() {
		const v = asciiLower(this.getAttribute('draggable') ?? '');
		if (v === 'true' || v === 'false') return v === 'true';
		return this.localName === 'img' || this.localName === 'a' && this.hasAttribute('href');
	},
	set draggable(v) { this.setAttribute('draggable', v ? 'true' : 'false'); },
	get contentEditable() {
		const v = this.getAttribute('contenteditable');
		if (v === null) return 'inherit';
		const l = asciiLower(v);
		return l === '' || l === 'true' ? 'true' : l === 'false' || l === 'plaintext-only' ? l : 'inherit';
	},
	set contentEditable(v) {
		const l = asciiLower(String(v));
		if (l === 'inherit') this.removeAttribute('contenteditable');
		else if (l === 'true' || l === 'false' || l === 'plaintext-only') this.setAttribute('contenteditable', l);
		else throw new DOMException(`Failed to set the 'contentEditable' property on 'HTMLElement': The value provided ('${v}') is not one of 'true', 'false', 'plaintext-only', or 'inherit'.`, 'SyntaxError');
	},
	get spellcheck() { return inherited(this, 'spellcheck', { '': true, true: true, false: false }, true); },
	set spellcheck(v) { this.setAttribute('spellcheck', v ? 'true' : 'false'); },
	get translate() { return inherited(this, 'translate', { '': true, yes: true, no: false }, true); },
	set translate(v) { this.setAttribute('translate', v ? 'yes' : 'no'); },
	get writingSuggestions() { return inherited(this, 'writingsuggestions', { '': 'true', true: 'true', false: 'false' }, 'true'); },
	set writingSuggestions(v) { this.setAttribute('writingsuggestions', v); },
});
for (const p of ['slot', 'elementTiming']) reflectString(Element.prototype, p);
// ARIA's attributes, and those naming elements, which a script may set
// to elements.
for (const p of ['role', 'ariaAtomic', 'ariaAutoComplete', 'ariaBrailleLabel', 'ariaBrailleRoleDescription', 'ariaBusy', 'ariaChecked',
	'ariaColCount', 'ariaColIndex', 'ariaColIndexText', 'ariaColSpan', 'ariaCurrent', 'ariaDescription', 'ariaDisabled', 'ariaExpanded',
	'ariaHasPopup', 'ariaHidden', 'ariaInvalid', 'ariaKeyShortcuts', 'ariaLabel', 'ariaLevel', 'ariaLive', 'ariaModal', 'ariaMultiLine',
	'ariaMultiSelectable', 'ariaOrientation', 'ariaPlaceholder', 'ariaPosInSet', 'ariaPressed', 'ariaReadOnly', 'ariaRelevant',
	'ariaRequired', 'ariaRoleDescription', 'ariaRowCount', 'ariaRowIndex', 'ariaRowIndexText', 'ariaRowSpan', 'ariaSelected',
	'ariaSetSize', 'ariaSort', 'ariaValueMax', 'ariaValueMin', 'ariaValueNow', 'ariaValueText'])
	reflectNullable(Element.prototype, p, p === 'role' ? 'role' : 'aria-' + p.slice(4).toLowerCase());
{
	const notElement = prop => new TypeError(`Failed to set the '${prop}' property on 'Element': Failed to convert value to 'Element'.`);
	Object.defineProperty(Element.prototype, 'ariaActiveDescendantElement', accessors({
		get ariaActiveDescendantElement() { return wrap(h.attrElement(ref(this), 'aria-activedescendant')); },
		set ariaActiveDescendantElement(v) {
			if (v !== null && v !== undefined && !(v instanceof Element)) throw notElement('ariaActiveDescendantElement');
			h.setAttrElement(ref(this), 'aria-activedescendant', v ? ref(v) : 0);
		},
	}));
	// Each list is the same array while the elements in it are.
	const lists = S.ariaLists ??= new WeakMap();
	for (const [prop, attr] of [['ariaControlsElements', 'aria-controls'], ['ariaDescribedByElements', 'aria-describedby'],
		['ariaDetailsElements', 'aria-details'], ['ariaErrorMessageElements', 'aria-errormessage'],
		['ariaFlowToElements', 'aria-flowto'], ['ariaLabelledByElements', 'aria-labelledby']])
		Object.defineProperty(Element.prototype, prop, accessors({
			get [prop]() {
				const hs = h.attrElements(ref(this), attr);
				if (hs === null) return null;
				let m = lists.get(this);
				if (!m) lists.set(this, m = {});
				const key = hs.join();
				if (m[attr]?.key !== key) m[attr] = { key, list: Object.freeze(hs.map(wrap)) };
				return m[attr].list;
			},
			set [prop](v) {
				if (v === null || v === undefined) {
					h.setAttrElements(ref(this), attr, null);
					return;
				}
				if (typeof v !== 'object' || typeof v[Symbol.iterator] !== 'function')
					throw new TypeError(`Failed to set the '${prop}' property on 'Element': The provided value cannot be converted to a sequence.`);
				const els = [...v];
				for (const e of els) if (!(e instanceof Element)) throw notElement(prop);
				h.setAttrElements(ref(this), attr, els.map(ref));
			},
		}));
}

class SVGElement extends Element {
	get style() { return Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'style').get.call(this); }
	set style(v) { this.setAttribute('style', v); }
	get attributeStyleMap() { return typedomModule().attributeStyleMap(this); }
	get dataset() { return Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'dataset').get.call(this); }
	focus(options = undefined) { h.focus(ref(this), focusOptions('SVGElement', options)); }
	blur() { h.blur(ref(this)); }
	get className() { return svgdom().get(this, 'Element', 'className', 'S'); }
	get ownerSVGElement() { return svgAncestor(this, ['svg']); }
	get viewportElement() { return svgAncestor(this, ['svg', 'image', 'symbol']); }
}
class MathMLElement extends Element {
	get style() { return Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'style').get.call(this); }
	set style(v) { this.setAttribute('style', v); }
	get attributeStyleMap() { return typedomModule().attributeStyleMap(this); }
	get dataset() { return Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'dataset').get.call(this); }
	focus(options = undefined) { h.focus(ref(this), focusOptions('MathMLElement', options)); }
	blur() { h.blur(ref(this)); }
}
// svgAncestor is the nearest SVG element of one of names that holds el,
// in its tree or as its shadow tree's host.
// tabIndex is el's tabindex attribute as an integer, by the HTML
// standard's rules for parsing one, or if it has none that parses, 0 for
// the elements the standard has at 0 and media elements, as Chrome has
// them, and -1 for the others.
const tabbedAt0 = new Set(['a', 'area', 'button', 'frame', 'iframe', 'input', 'object', 'select', 'textarea', 'audio', 'video']);
function tabIndexOf(el) {
	const m = /^[\t\n\f\r ]*([+-]?[0-9]+)/.exec(el.getAttribute('tabindex') ?? '');
	if (m) return +m[1] | 0;
	switch (el.namespaceURI) {
	case 'http://www.w3.org/1999/xhtml':
		if (tabbedAt0.has(el.localName)) return 0;
		return el.localName === 'summary' && el.parentNode?.localName === 'details' && el.parentNode.namespaceURI === el.namespaceURI &&
			[...el.parentNode.children].find(c => c.localName === 'summary' && c.namespaceURI === el.namespaceURI) === el ? 0 : -1;
	case 'http://www.w3.org/2000/svg':
		return el.localName === 'a' ? 0 : -1;
	}
	return -1;
}
const svgAncestor = (el, names) => {
	for (let r = h.parent(ref(el)) || h.host(ref(el)); r; r = h.parent(r) || h.host(r))
		if (h.ns(r) === 'http://www.w3.org/2000/svg' && names.includes(h.local(r))) return wrap(r);
	return null;
};
for (const C of [SVGElement, MathMLElement]) {
	Object.defineProperty(C.prototype, 'tabIndex', accessors({
		get tabIndex() { return tabIndexOf(this); },
		set tabIndex(v) { this.setAttribute('tabindex', v | 0); },
	}));
	reflectBool(C.prototype, 'autofocus');
}

// The nonce of an HTML, SVG or MathML element, its [[CryptographicNonce]],
// is its nonce attribute's value but where nonces holds another: one a
// script set, or the one it had when its attribute was set empty, which
// leaves the nonce, as Chrome does, for CSP to hide the attribute. A MathML
// element's is only one a script set, Chrome not reading their attribute.
const nonces = new WeakMap();
let noncesSet = false;
const nonceAttr = (n, name) => {
	const ns = h.ns(n);
	return (ns === 'http://www.w3.org/1999/xhtml' ? String(name).toLowerCase() : ns === 'http://www.w3.org/2000/svg' ? String(name) : '') === 'nonce';
};
const nonceOf = el => {
	if (nonces.has(el)) return nonces.get(el);
	const r = ref(el);
	return h.ns(r) === 'http://www.w3.org/1998/Math/MathML' ? '' : h.getAttr(r, 'nonce') ?? '';
};
// copyNonces gives node b, a clone of a, the nonces of a, and of its
// descendants if deep.
const copyNonces = (a, b, deep) => {
	const w = loose.get(a), o = nodes.get(a) ?? (w && deref(w));
	if (o && nonces.has(o)) nonces.set(wrap(b), nonces.get(o));
	if (!deep) return;
	const as = h.children(a, false), bs = h.children(b, false);
	for (let i = 0; i < as.length && i < bs.length; i++) copyNonces(as[i], bs[i], true);
};
{
	const { setAttr, removeAttr, setAttrNS, removeAttrNS, clone } = h;
	const setting = (n, v) => {
		const el = wrap(n);
		if (String(v) !== '') nonces.delete(el);
		else if (!nonces.has(el)) {
			nonces.set(el, h.getAttr(n, 'nonce') ?? '');
			noncesSet = true;
		}
	};
	const plainNonce = (n, ns, local) => ns === '' && local === 'nonce' && nonceAttr(n, local);
	Object.assign(h, {
		setAttr(n, name, v) {
			if (nonceAttr(n, name)) setting(n, v);
			return setAttr(n, name, v);
		},
		removeAttr(n, name) {
			if (nonceAttr(n, name) && h.getAttr(n, 'nonce') !== null) nonces.delete(wrap(n));
			return removeAttr(n, name);
		},
		setAttrNS(n, ns, prefix, local, v) {
			if (plainNonce(n, ns, local)) setting(n, v);
			return setAttrNS(n, ns, prefix, local, v);
		},
		removeAttrNS(n, ns, local) {
			if (plainNonce(n, ns, local) && h.getAttr(n, 'nonce') !== null) nonces.delete(wrap(n));
			return removeAttrNS(n, ns, local);
		},
		clone(r, deep) {
			const c = clone(r, deep);
			if (noncesSet) copyNonces(r, c, deep);
			return c;
		},
	});
}
for (const C of [HTMLElement, SVGElement, MathMLElement])
	Object.defineProperty(C.prototype, 'nonce', accessors({
		get nonce() { return nonceOf(this); },
		set nonce(v) {
			nonces.set(this, String(v));
			noncesSet = true;
		},
	}));

// The SVG element interfaces, as Chrome has them, by name: the tag of the
// element each is the interface of, if any, its parent's name, its
// members and its constants. A member is name:K for an animated attribute
// or list of kind K, name= for an attribute scripts may set, name()N for a
// method of N arguments and name for a read-only attribute; the svgdom
// module, loaded as a script first reaches one, gives them.
const svgInterfaces = {
	A: ['a', 'Graphics', 'target:S rel= relList= href:S download= interestForElement='],
	Graphics: ['', 'Element', 'transform:T nearestViewportElement farthestViewportElement requiredExtensions:SL systemLanguage:SL getBBox()0 getCTM()0 getScreenCTM()0'],
	Animate: ['animate', 'Animation', ''],
	Animation: ['', 'Element', 'targetElement requiredExtensions:SL systemLanguage:SL beginElement()0 beginElementAt()1 endElement()0 endElementAt()1 getCurrentTime()0 getSimpleDuration()0 getStartTime()0'],
	AnimateMotion: ['animateMotion', 'Animation', ''],
	AnimateTransform: ['animateTransform', 'Animation', ''],
	Circle: ['circle', 'Geometry', 'cx:L cy:L r:L'],
	Geometry: ['', 'Graphics', 'pathLength:N getPointAtLength()1 getTotalLength()0 isPointInFill()0 isPointInStroke()0'],
	ClipPath: ['clipPath', 'Element', 'clipPathUnits:E transform:T'],
	Defs: ['defs', 'Graphics', ''],
	Desc: ['desc', 'Element', ''],
	Ellipse: ['ellipse', 'Geometry', 'cx:L cy:L rx:L ry:L'],
	FEBlend: ['feBlend', 'Element', 'in1:S in2:S mode:E x:L y:L width:L height:L result:S', 'SVG_FEBLEND_MODE_UNKNOWN=0 SVG_FEBLEND_MODE_NORMAL=1 SVG_FEBLEND_MODE_MULTIPLY=2 SVG_FEBLEND_MODE_SCREEN=3 SVG_FEBLEND_MODE_DARKEN=4 SVG_FEBLEND_MODE_LIGHTEN=5 SVG_FEBLEND_MODE_OVERLAY=6 SVG_FEBLEND_MODE_COLOR_DODGE=7 SVG_FEBLEND_MODE_COLOR_BURN=8 SVG_FEBLEND_MODE_HARD_LIGHT=9 SVG_FEBLEND_MODE_SOFT_LIGHT=10 SVG_FEBLEND_MODE_DIFFERENCE=11 SVG_FEBLEND_MODE_EXCLUSION=12 SVG_FEBLEND_MODE_HUE=13 SVG_FEBLEND_MODE_SATURATION=14 SVG_FEBLEND_MODE_COLOR=15 SVG_FEBLEND_MODE_LUMINOSITY=16'],
	FEColorMatrix: ['feColorMatrix', 'Element', 'in1:S type:E values:NL x:L y:L width:L height:L result:S', 'SVG_FECOLORMATRIX_TYPE_UNKNOWN=0 SVG_FECOLORMATRIX_TYPE_MATRIX=1 SVG_FECOLORMATRIX_TYPE_SATURATE=2 SVG_FECOLORMATRIX_TYPE_HUEROTATE=3 SVG_FECOLORMATRIX_TYPE_LUMINANCETOALPHA=4'],
	FEComponentTransfer: ['feComponentTransfer', 'Element', 'in1:S x:L y:L width:L height:L result:S'],
	FEComposite: ['feComposite', 'Element', 'in2:S in1:S operator:E k1:N k2:N k3:N k4:N x:L y:L width:L height:L result:S', 'SVG_FECOMPOSITE_OPERATOR_UNKNOWN=0 SVG_FECOMPOSITE_OPERATOR_OVER=1 SVG_FECOMPOSITE_OPERATOR_IN=2 SVG_FECOMPOSITE_OPERATOR_OUT=3 SVG_FECOMPOSITE_OPERATOR_ATOP=4 SVG_FECOMPOSITE_OPERATOR_XOR=5 SVG_FECOMPOSITE_OPERATOR_ARITHMETIC=6'],
	FEConvolveMatrix: ['feConvolveMatrix', 'Element', 'in1:S orderX:I orderY:I kernelMatrix:NL divisor:N bias:N targetX:I targetY:I edgeMode:E kernelUnitLengthX:N kernelUnitLengthY:N preserveAlpha:B x:L y:L width:L height:L result:S', 'SVG_EDGEMODE_UNKNOWN=0 SVG_EDGEMODE_DUPLICATE=1 SVG_EDGEMODE_WRAP=2 SVG_EDGEMODE_NONE=3'],
	FEDiffuseLighting: ['feDiffuseLighting', 'Element', 'in1:S surfaceScale:N diffuseConstant:N kernelUnitLengthX:N kernelUnitLengthY:N x:L y:L width:L height:L result:S'],
	FEDisplacementMap: ['feDisplacementMap', 'Element', 'in1:S in2:S scale:N xChannelSelector:E yChannelSelector:E x:L y:L width:L height:L result:S', 'SVG_CHANNEL_UNKNOWN=0 SVG_CHANNEL_R=1 SVG_CHANNEL_G=2 SVG_CHANNEL_B=3 SVG_CHANNEL_A=4'],
	FEDistantLight: ['feDistantLight', 'Element', 'azimuth:N elevation:N'],
	FEDropShadow: ['feDropShadow', 'Element', 'in1:S dx:N dy:N stdDeviationX:N stdDeviationY:N x:L y:L width:L height:L result:S setStdDeviation()2'],
	FEFlood: ['feFlood', 'Element', 'x:L y:L width:L height:L result:S'],
	FEFuncA: ['feFuncA', 'ComponentTransferFunction', ''],
	ComponentTransferFunction: ['', 'Element', 'type:E tableValues:NL slope:N intercept:N amplitude:N exponent:N offset:N', 'SVG_FECOMPONENTTRANSFER_TYPE_UNKNOWN=0 SVG_FECOMPONENTTRANSFER_TYPE_IDENTITY=1 SVG_FECOMPONENTTRANSFER_TYPE_TABLE=2 SVG_FECOMPONENTTRANSFER_TYPE_DISCRETE=3 SVG_FECOMPONENTTRANSFER_TYPE_LINEAR=4 SVG_FECOMPONENTTRANSFER_TYPE_GAMMA=5'],
	FEFuncB: ['feFuncB', 'ComponentTransferFunction', ''],
	FEFuncG: ['feFuncG', 'ComponentTransferFunction', ''],
	FEFuncR: ['feFuncR', 'ComponentTransferFunction', ''],
	FEGaussianBlur: ['feGaussianBlur', 'Element', 'in1:S stdDeviationX:N stdDeviationY:N x:L y:L width:L height:L result:S setStdDeviation()2'],
	FEImage: ['feImage', 'Element', 'preserveAspectRatio:P x:L y:L width:L height:L result:S href:S'],
	FEMerge: ['feMerge', 'Element', 'x:L y:L width:L height:L result:S'],
	FEMergeNode: ['feMergeNode', 'Element', 'in1:S'],
	FEMorphology: ['feMorphology', 'Element', 'in1:S operator:E radiusX:N radiusY:N x:L y:L width:L height:L result:S', 'SVG_MORPHOLOGY_OPERATOR_UNKNOWN=0 SVG_MORPHOLOGY_OPERATOR_ERODE=1 SVG_MORPHOLOGY_OPERATOR_DILATE=2'],
	FEOffset: ['feOffset', 'Element', 'in1:S dx:N dy:N x:L y:L width:L height:L result:S'],
	FEPointLight: ['fePointLight', 'Element', 'x:N y:N z:N'],
	FESpecularLighting: ['feSpecularLighting', 'Element', 'in1:S surfaceScale:N specularConstant:N specularExponent:N kernelUnitLengthX:N kernelUnitLengthY:N x:L y:L width:L height:L result:S'],
	FESpotLight: ['feSpotLight', 'Element', 'x:N y:N z:N pointsAtX:N pointsAtY:N pointsAtZ:N specularExponent:N limitingConeAngle:N'],
	FETile: ['feTile', 'Element', 'in1:S x:L y:L width:L height:L result:S'],
	FETurbulence: ['feTurbulence', 'Element', 'baseFrequencyX:N baseFrequencyY:N numOctaves:I seed:N stitchTiles:E type:E x:L y:L width:L height:L result:S', 'SVG_TURBULENCE_TYPE_UNKNOWN=0 SVG_TURBULENCE_TYPE_FRACTALNOISE=1 SVG_TURBULENCE_TYPE_TURBULENCE=2 SVG_STITCHTYPE_UNKNOWN=0 SVG_STITCHTYPE_STITCH=1 SVG_STITCHTYPE_NOSTITCH=2'],
	Filter: ['filter', 'Element', 'filterUnits:E primitiveUnits:E x:L y:L width:L height:L href:S'],
	ForeignObject: ['foreignObject', 'Graphics', 'x:L y:L width:L height:L'],
	G: ['g', 'Graphics', ''],
	Image: ['image', 'Graphics', 'x:L y:L width:L height:L preserveAspectRatio:P decoding= crossOrigin= href:S decode()0'],
	Line: ['line', 'Geometry', 'x1:L y1:L x2:L y2:L'],
	LinearGradient: ['linearGradient', 'Gradient', 'x1:L y1:L x2:L y2:L'],
	Gradient: ['', 'Element', 'gradientUnits:E gradientTransform:T spreadMethod:E href:S', 'SVG_SPREADMETHOD_UNKNOWN=0 SVG_SPREADMETHOD_PAD=1 SVG_SPREADMETHOD_REFLECT=2 SVG_SPREADMETHOD_REPEAT=3'],
	Marker: ['marker', 'Element', 'refX:L refY:L markerUnits:E markerWidth:L markerHeight:L orientType:E orientAngle:A viewBox:R preserveAspectRatio:P setOrientToAngle()1 setOrientToAuto()0', 'SVG_MARKERUNITS_UNKNOWN=0 SVG_MARKERUNITS_USERSPACEONUSE=1 SVG_MARKERUNITS_STROKEWIDTH=2 SVG_MARKER_ORIENT_UNKNOWN=0 SVG_MARKER_ORIENT_AUTO=1 SVG_MARKER_ORIENT_ANGLE=2'],
	Mask: ['mask', 'Element', 'maskUnits:E maskContentUnits:E x:L y:L width:L height:L requiredExtensions:SL systemLanguage:SL'],
	Metadata: ['metadata', 'Element', ''],
	MPath: ['mpath', 'Element', 'href:S'],
	Path: ['path', 'Geometry', ''],
	Pattern: ['pattern', 'Element', 'patternUnits:E patternContentUnits:E patternTransform:T x:L y:L width:L height:L viewBox:R preserveAspectRatio:P href:S requiredExtensions:SL systemLanguage:SL'],
	Polygon: ['polygon', 'Geometry', 'points:PL animatedPoints:PL'],
	Polyline: ['polyline', 'Geometry', 'points:PL animatedPoints:PL'],
	RadialGradient: ['radialGradient', 'Gradient', 'cx:L cy:L r:L fx:L fy:L fr:L'],
	Rect: ['rect', 'Geometry', 'x:L y:L width:L height:L rx:L ry:L'],
	Script: ['script', 'Element', 'type= href:S async='],
	Set: ['set', 'Animation', ''],
	Stop: ['stop', 'Element', 'offset:N'],
	Style: ['style', 'Element', 'type= media= title= sheet disabled='],
	SVG: ['svg', 'Graphics', 'x:L y:L width:L height:L currentScale= currentTranslate viewBox:R preserveAspectRatio:P zoomAndPan= animationsPaused()0 checkEnclosure()2 checkIntersection()2 createSVGAngle()0 createSVGLength()0 createSVGMatrix()0 createSVGNumber()0 createSVGPoint()0 createSVGRect()0 createSVGTransform()0 createSVGTransformFromMatrix()1 deselectAll()0 forceRedraw()0 getCurrentTime()0 getElementById()1 getEnclosureList()2 getIntersectionList()2 pauseAnimations()0 setCurrentTime()1 suspendRedraw()1 unpauseAnimations()0 unsuspendRedraw()1 unsuspendRedrawAll()0', 'SVG_ZOOMANDPAN_UNKNOWN=0 SVG_ZOOMANDPAN_DISABLE=1 SVG_ZOOMANDPAN_MAGNIFY=2'],
	Switch: ['switch', 'Graphics', ''],
	Symbol: ['symbol', 'Element', 'viewBox:R preserveAspectRatio:P'],
	Text: ['text', 'TextPositioning', ''],
	TextPositioning: ['', 'TextContent', 'x:LL y:LL dx:LL dy:LL rotate:NL'],
	TextContent: ['', 'Graphics', 'textLength:L lengthAdjust:E getCharNumAtPosition()0 getComputedTextLength()0 getEndPositionOfChar()1 getExtentOfChar()1 getNumberOfChars()0 getRotationOfChar()1 getStartPositionOfChar()1 getSubStringLength()2 selectSubString()2', 'LENGTHADJUST_UNKNOWN=0 LENGTHADJUST_SPACING=1 LENGTHADJUST_SPACINGANDGLYPHS=2'],
	TextPath: ['textPath', 'TextContent', 'startOffset:L method:E spacing:E href:S', 'TEXTPATH_METHODTYPE_UNKNOWN=0 TEXTPATH_METHODTYPE_ALIGN=1 TEXTPATH_METHODTYPE_STRETCH=2 TEXTPATH_SPACINGTYPE_UNKNOWN=0 TEXTPATH_SPACINGTYPE_AUTO=1 TEXTPATH_SPACINGTYPE_EXACT=2'],
	Title: ['title', 'Element', ''],
	TSpan: ['tspan', 'TextPositioning', ''],
	Use: ['use', 'Graphics', 'x:L y:L width:L height:L href:S'],
	View: ['view', 'Element', 'viewBox:R preserveAspectRatio:P zoomAndPan=', 'SVG_ZOOMANDPAN_UNKNOWN=0 SVG_ZOOMANDPAN_DISABLE=1 SVG_ZOOMANDPAN_MAGNIFY=2'],
};
const svgClasses = new Map();
let typedomModule, svgdomModule;
const svgdom = () => svgdomModule();
// svgOrders are the names of each SVG interface's members in Chrome's
// order, which svgOrder puts their prototypes in once the platform has
// added its own.
const svgOrders = new Map();
{
	const made = { Element: SVGElement };
	const make = name => {
		if (made[name]) return made[name];
		const [tag, parent, members, consts = ''] = svgInterfaces[name];
		const iface = 'SVG' + name + 'Element';
		const c = made[name] = { [iface]: class extends make(parent) {} }[iface];
		const p = c.prototype, fields = [], methods = [];
		for (const m of members.split(' ').filter(Boolean)) {
			const [, k, kind, n] = /^(\w+)(?::(\w+)|(?:\(\)(\d))|=)?$/.exec(m);
			if (n !== undefined) {
				methods.push(k);
				Object.defineProperty(p, k, { configurable: true, writable: true,
					value: { [k](...args) { return svgdom().call(this, name, k, args); } }[k] });
				Object.defineProperty(p[k], 'length', { value: +n });
				continue;
			}
			fields.push(k);
			const d = accessors({ get [k]() { return svgdom().get(this, name, k, kind); } });
			if (m.endsWith('=')) d.set = accessors({ set [k](v) { svgdom().set(this, name, k, v); } }).set;
			Object.defineProperty(p, k, d);
		}
		const names = consts.split(' ').filter(Boolean).map(e => e.split('='));
		for (const [k, v] of names) Object.defineProperty(c, k, { enumerable: true, value: +v });
		svgOrders.set(p, [fields, names, methods]);
		g[iface] = c;
		if (tag) svgClasses.set(tag, c);
		return c;
	};
	for (const name of Object.keys(svgInterfaces)) make(name);
	svgOrders.set(SVGElement.prototype, [['className', 'ownerSVGElement', 'viewportElement', 'dataset', 'nonce', 'autofocus', 'tabIndex', 'style',
		'attributeStyleMap'], [], ['blur', 'focus']]);
}
// Constants, which cannot be moved once defined, go on the prototypes
// here, after their attributes.
const svgOrder = () => {
	for (const [p, [fields, consts, methods]] of svgOrders) {
		const move = k => {
			const d = Object.getOwnPropertyDescriptor(p, k);
			if (!d) return;
			delete p[k];
			Object.defineProperty(p, k, d);
		};
		const named = new Set([...fields, ...methods, ...consts.map(c => c[0])]);
		const rest = Object.getOwnPropertyNames(p).filter(k => k !== 'constructor' && !named.has(k));
		fields.forEach(move);
		for (const [k, v] of consts) Object.defineProperty(p, k, { enumerable: true, value: +v });
		[...methods, ...rest].forEach(move);
	}
};

// TimeRanges are ranges of a media element's time.
const timeRanges = new WeakMap();
class TimeRanges {
	constructor(key, ranges) {
		if (key !== made) illegal('TimeRanges');
		timeRanges.set(this, ranges);
	}
	get length() { return timeRanges.get(this).length; }
	end(index) { return rangeAt(this, 'end', index, arguments.length)[1]; }
	start(index) { return rangeAt(this, 'start', index, arguments.length)[0]; }
}
function rangeAt(t, op, index, argc) {
	const ranges = timeRanges.get(t);
	if (!ranges) throw new TypeError('Illegal invocation');
	needs(`'${op}' on 'TimeRanges'`, 1, argc, true);
	const i = index >>> 0;
	if (i >= ranges.length)
		throw new DOMException(`Failed to execute '${op}' on 'TimeRanges': The index provided (${i}) is greater than ${op === 'start' ? 'or equal to ' : ''}the maximum bound (${ranges.length}).`, 'IndexSizeError');
	return ranges[i];
}
// HTMLMediaElement's members that play are web.js's, of
// js/web/playback.js; these hold their places.
class HTMLMediaElement extends HTMLElement {
	play() {}
	pause() {}
	load() {}
	canPlayType(type) {}
	get paused() {}
	get ended() {}
	get seeking() {}
	get duration() {}
	get readyState() {}
	get networkState() {}
	get error() {}
	get currentSrc() {}
	get buffered() {}
	get played() {}
	get seekable() {}
}
for (const p of ['currentTime', 'volume', 'playbackRate', 'defaultPlaybackRate', 'muted'])
	Object.defineProperty(HTMLMediaElement.prototype, p, accessors({ get [p]() {}, set [p](v) {} }));
for (const p of ['autoplay', 'loop', 'controls']) reflectBool(HTMLMediaElement.prototype, p);
reflectBool(HTMLMediaElement.prototype, 'defaultMuted', 'muted');
reflectString(HTMLMediaElement.prototype, 'preload');
['NETWORK_EMPTY', 'NETWORK_IDLE', 'NETWORK_LOADING', 'NETWORK_NO_SOURCE'].forEach((k, i) => HTMLMediaElement[k] = HTMLMediaElement.prototype[k] = i);
['HAVE_NOTHING', 'HAVE_METADATA', 'HAVE_CURRENT_DATA', 'HAVE_FUTURE_DATA', 'HAVE_ENOUGH_DATA'].forEach((k, i) => HTMLMediaElement[k] = HTMLMediaElement.prototype[k] = i);
g.HTMLMediaElement = HTMLMediaElement;

// The HTML element interfaces, by tag, for instanceof.
const htmlClasses = new Map();
const htmlNames = {
	a: 'Anchor', area: 'Area', audio: 'Audio', br: 'BR', base: 'Base', body: 'Body', button: 'Button',
	canvas: 'Canvas', dl: 'DList', data: 'Data', datalist: 'DataList', details: 'Details', dialog: 'Dialog',
	div: 'Div', embed: 'Embed', fieldset: 'FieldSet', form: 'Form', h1: 'Heading', h2: 'Heading',
	h3: 'Heading', h4: 'Heading', h5: 'Heading', h6: 'Heading', hr: 'HR', head: 'Head', html: 'Html',
	iframe: 'IFrame', img: 'Image', input: 'Input', li: 'LI', label: 'Label', legend: 'Legend',
	link: 'Link', map: 'Map', meta: 'Meta', meter: 'Meter', ol: 'OList', object: 'Object',
	optgroup: 'OptGroup', option: 'Option', output: 'Output', p: 'Paragraph', picture: 'Picture',
	pre: 'Pre', progress: 'Progress', q: 'Quote', blockquote: 'Quote', script: 'Script',
	select: 'Select', slot: 'Slot', source: 'Source', span: 'Span', style: 'Style', table: 'Table',
	caption: 'TableCaption', td: 'TableCell', th: 'TableCell', col: 'TableCol', colgroup: 'TableCol',
	tr: 'TableRow', thead: 'TableSection', tbody: 'TableSection', tfoot: 'TableSection',
	template: 'Template', textarea: 'TextArea', time: 'Time', title: 'Title', ul: 'UList', video: 'Video',
	del: 'Mod', ins: 'Mod', track: 'Track', dir: 'Directory', font: 'Font', marquee: 'Marquee', frame: 'Frame',
	frameset: 'FrameSet', param: 'Param', menu: 'Menu', fencedframe: 'FencedFrame', selectedcontent: 'SelectedContent',
	listing: 'Pre', xmp: 'Pre',
};
for (const name of new Set(Object.values(htmlNames))) {
	const iface = 'HTML' + name + 'Element';
	const base = name === 'Audio' || name === 'Video' ? HTMLMediaElement : HTMLElement;
	const c = { [iface]: class extends base {} }[iface];
	htmlClasses.set(name, c);
	g[iface] = c;
}
const HTMLUnknownElement = class HTMLUnknownElement extends HTMLElement {};
g.HTMLUnknownElement = HTMLUnknownElement;
// The names of the elements whose interface is HTMLElement, as HTML and
// Chrome have them, but for custom elements'.
const plainNames = new Set(('abbr acronym address article aside b basefont bdi bdo big center cite code dd dfn dt em ' +
	'figcaption figure footer header hgroup i kbd layer main mark nav nobr noembed noframes nolayer noscript plaintext ' +
	'rb rp rt rtc ruby s samp search section small strike strong sub summary sup tt u var wbr').split(' '));
// htmlClassOf is the interface of the HTML elements named name.
const htmlClassOf = name => {
	const n = htmlNames[name];
	if (n) return htmlClasses.get(n);
	return plainNames.has(name) || validCustomName(name) ? HTMLElement : HTMLUnknownElement;
};
// The members of the HTML element interfaces, each on the interfaces that
// have it rather than on every element, which a custom element's own
// properties of those names would meet.
{
	const C = n => n === 'Media' ? HTMLMediaElement : htmlClasses.get(n);
	const on = (names, props) => { for (const n of names) def(C(n).prototype, props); };
	const str = (names, prop, attr) => { for (const n of names) reflectString(C(n).prototype, prop, attr); };
	const bool = (names, prop, attr) => { for (const n of names) reflectBool(C(n).prototype, prop, attr); };
	// An integer attribute, its default when absent, not a number or
	// less than least.
	const int = (names, prop, dflt, least, attr = prop.toLowerCase()) => {
		for (const n of names)
			Object.defineProperty(C(n).prototype, prop, accessors({
				get [prop]() {
					const v = parseInt(this.getAttribute(attr), 10);
					return Number.isNaN(v) || v < least || v > 2147483647 ? dflt : v;
				},
				set [prop](v) { this.setAttribute(attr, String(Math.trunc(+v) || 0)); },
			}));
	};
	// An unsigned integer attribute, its default when absent, not a
	// number or too large, which setting too large a number sets.
	const uint = (names, prop, dflt, attr = prop.toLowerCase()) => {
		for (const n of names)
			Object.defineProperty(C(n).prototype, prop, accessors({
				get [prop]() {
					const v = parseInt(this.getAttribute(attr), 10);
					return Number.isNaN(v) || v < 0 || v > 2147483647 ? dflt : v;
				},
				set [prop](v) {
					v = +v >>> 0;
					this.setAttribute(attr, String(v > 2147483647 ? dflt : v));
				},
			}));
	};
	// A string attribute that null sets empty, [LegacyNullToEmptyString].
	const nullStr = (names, prop, attr = prop.toLowerCase()) => {
		for (const n of names)
			Object.defineProperty(C(n).prototype, prop, accessors({
				get [prop]() { return this.getAttribute(attr) ?? ''; },
				set [prop](v) { this.setAttribute(attr, v === null ? '' : v); },
			}));
	};
	const num = (el, attr) => {
		const v = parseFloat(el.getAttribute(attr));
		return Number.isFinite(v) ? v : null;
	};
	const setNum = attr => accessors({ set [attr](v) {
		v = +v;
		if (!Number.isFinite(v)) throw new TypeError(`Failed to set the '${attr}' property on '${this.constructor.name}': The provided double value is non-finite.`);
		this.setAttribute(attr, String(v));
	} }).set;

	str(['Anchor', 'Button', 'Details', 'Embed', 'FieldSet', 'Form', 'IFrame', 'Image', 'Input', 'Map', 'Meta', 'Object', 'Output', 'Select', 'TextArea'], 'name');
	str(['Input', 'TextArea'], 'placeholder');
	str(['Area', 'Image', 'Input'], 'alt');
	str(['Anchor', 'Area', 'Form', 'Link'], 'rel');
	str(['Anchor', 'Area', 'Base', 'Form'], 'target');
	str(['Form', 'Input', 'Select', 'TextArea'], 'autocomplete');
	for (const p of ['min', 'max', 'step', 'pattern', 'accept']) str(['Input'], p);
	str(['Anchor', 'Area'], 'download');
	str(['OptGroup', 'Track'], 'label');
	for (const p of ['srcset', 'sizes']) str(['Image', 'Source'], p);
	str(['Label'], 'htmlFor', 'for');
	str(['Input'], 'defaultValue', 'value');
	for (const p of ['width', 'height']) str(['Embed', 'IFrame', 'Object'], p);
	str(['Button', 'Data'], 'value');
	str(['Anchor', 'Embed', 'LI', 'Link', 'OList', 'Object', 'Script', 'Source', 'Style', 'UList'], 'type');
	for (const p of ['text', 'link', 'vLink', 'aLink', 'bgColor']) nullStr(['Body'], p);
	str(['Body'], 'background');
	bool(['Directory', 'Menu'], 'compact');
	nullStr(['Font'], 'color');
	for (const p of ['face', 'size']) str(['Font'], p);
	for (const p of ['name', 'value', 'type', 'valueType']) str(['Param'], p);
	for (const p of ['behavior', 'bgColor', 'direction', 'height']) str(['Marquee'], p);
	uint(['Marquee'], 'hspace', 0);
	on(['Marquee'], {
		get loop() {
			const v = parseInt(this.getAttribute('loop'), 10);
			return v > 0 && v <= 2147483647 ? v : -1;
		},
		set loop(v) {
			v = +v | 0;
			if (v <= 0 && v !== -1)
				throw new DOMException(`Failed to set the 'loop' property on 'HTMLMarqueeElement': The provided value (${v}) is neither positive nor -1.`, 'IndexSizeError');
			this.setAttribute('loop', String(v));
		},
	});
	uint(['Marquee'], 'scrollAmount', 6);
	uint(['Marquee'], 'scrollDelay', 85);
	bool(['Marquee'], 'trueSpeed');
	uint(['Marquee'], 'vspace', 0);
	str(['Marquee'], 'width');
	// A marquee does not scroll here, so has nothing to start or stop.
	on(['Marquee'], { start() {}, stop() {} });
	// A frame shows nothing: frame sets are not laid out.
	for (const p of ['name', 'scrolling', 'src', 'frameBorder', 'longDesc']) str(['Frame'], p);
	bool(['Frame'], 'noResize');
	on(['Frame'], { get contentDocument() { return null; }, get contentWindow() { return null; } });
	for (const p of ['marginHeight', 'marginWidth']) nullStr(['Frame'], p);
	for (const p of ['cols', 'rows']) str(['FrameSet'], p);
	bool(['Input'], 'defaultChecked', 'checked');
	on(['Input'], {
		get checked() { return h.checked(ref(this)); },
		set checked(v) { h.setChecked(ref(this), !!v); },
		get indeterminate() { return h.indeterminate(ref(this)); },
		set indeterminate(v) { h.setIndeterminate(ref(this), !!v); },
	});
	bool(['Button', 'FieldSet', 'Input', 'Link', 'OptGroup', 'Option', 'Select', 'TextArea'], 'disabled');
	bool(['Input', 'TextArea'], 'readOnly');
	bool(['Input', 'Select', 'TextArea'], 'required');
	bool(['Option'], 'defaultSelected', 'selected');
	bool(['Input', 'Select'], 'multiple');
	bool(['Details', 'Dialog'], 'open');
	const optStr = v => v === undefined ? null : String(v);
	on(['Dialog'], {
		get returnValue() { return h.returnValue(ref(this)); },
		set returnValue(v) { h.setReturnValue(ref(this), String(v)); },
		get closedBy() { return h.closedBy(ref(this)); },
		set closedBy(v) { this.setAttribute('closedby', v); },
		close(v) { h.closeDialog(ref(this), optStr(v)); },
		requestClose(v) { h.requestClose(ref(this), optStr(v)); },
		show() { call(h.showDialog, ref(this)); },
		showModal() { call(h.showModal, ref(this)); },
	});
	// attrElement reflects attribute attr as the element it names.
	const attrElement = (prop, attr) => ({
		get [prop]() { return wrap(h.attrElement(ref(this), attr)); },
		set [prop](v) {
			if (v !== null && v !== undefined && !(v instanceof Element))
				throw new TypeError(`Failed to set the '${prop}' property on '${this.constructor.name}': Failed to convert value to 'Element'.`);
			h.setAttrElement(ref(this), attr, v ? ref(v) : 0);
		},
	});
	on(['Button', 'Input'], attrElement('popoverTargetElement', 'popovertarget'));
	on(['Button', 'Input'], {
		get popoverTargetAction() { return h.popoverAction(ref(this)); },
		set popoverTargetAction(v) { this.setAttribute('popovertargetaction', v); },
	});
	on(['Button'], attrElement('commandForElement', 'commandfor'));
	on(['Button'], {
		get command() { return h.invokerCommand(ref(this)); },
		set command(v) { this.setAttribute('command', v); },
	});
	bool(['Form'], 'noValidate');
	for (const p of ['defer', 'async']) bool(['Script'], p);
	bool(['OList'], 'reversed');
	int(['TextArea'], 'rows', 2, 1);
	int(['TextArea'], 'cols', 20, 1);
	int(['Input'], 'size', 20, 1);
	int(['Select'], 'size', 0, 0);
	for (const p of ['maxLength', 'minLength']) int(['Input', 'TextArea'], p, -1, 0);
	int(['TableCell'], 'colSpan', 1, 1);
	int(['TableCell'], 'rowSpan', 1, 0);
	int(['OList'], 'start', 1, -2147483648);
	int(['LI'], 'value', 0, -2147483648);
	for (const p of ['width', 'height']) int(['Input', 'Source', 'Video'], p, 0, 0);
	bool(['Video'], 'playsInline', 'playsinline');
	// The token lists, with the tokens Chrome supports, but for the link
	// types whose load a page could wait for, which no link fetches here.
	const tokens = (protos, prop, attr, supported) => {
		for (const p of protos) def(p, {
			get [prop]() { return tokenList(this, attr, supported); },
			set [prop](v) { this.setAttribute(attr, String(v)); },
		});
	};
	const sandbox = new Set(['allow-downloads', 'allow-forms', 'allow-modals', 'allow-orientation-lock',
		'allow-pointer-lock', 'allow-popups', 'allow-popups-to-escape-sandbox', 'allow-presentation', 'allow-same-origin',
		'allow-scripts', 'allow-storage-access-by-user-activation', 'allow-top-navigation',
		'allow-top-navigation-by-user-activation']);
	tokens([C('IFrame').prototype], 'sandbox', 'sandbox', sandbox);
	for (const p of ['width', 'height']) str(['FencedFrame'], p);
	tokens([C('FencedFrame').prototype], 'sandbox', 'sandbox', sandbox);
	// There are no fenced frame configs to show.
	on(['FencedFrame'], {
		get config() { return null; },
		set config(v) {
			if (v != null) throw new TypeError("Failed to set the 'config' property on 'HTMLFencedFrameElement': Failed to convert value to 'FencedFrameConfig'.");
		},
	});
	str(['FencedFrame'], 'allow');
	tokens([C('Anchor').prototype, C('Area').prototype, C('Form').prototype, g.SVGAElement.prototype], 'relList', 'rel',
		new Set(['noopener', 'noreferrer', 'opener']));
	tokens([C('Link').prototype], 'relList', 'rel', new Set(['alternate', 'canonical', 'dns-prefetch', 'icon', 'manifest',
		'next', 'preconnect', 'stylesheet', 'apple-touch-icon', 'apple-touch-icon-precomposed', 'compression-dictionary']));
	tokens([C('Link').prototype], 'sizes', 'sizes');
	tokens([C('Link').prototype, C('Script').prototype, C('Style').prototype], 'blocking', 'blocking', new Set(['render']));
	tokens([C('Media').prototype], 'controlsList', 'controlslist', new Set(['nodownload', 'nofullscreen', 'noremoteplayback', 'noplaybackrate']));
	tokens([C('Output').prototype], 'htmlFor', 'for');
	tokens([Element.prototype], 'part', 'part');

	// The enumerated attributes, with the keywords Chrome takes.
	const enums = (names, prop, keywords, o) => { for (const n of names) reflectEnum(C(n).prototype, prop, keywords, o); };
	enums(['Image', 'Script', 'Link', 'Media'], 'crossOrigin', 'anonymous use-credentials', { invalid: 'anonymous', nullable: true });
	enums(['Image', 'IFrame'], 'loading', 'lazy eager', { missing: 'auto' });
	enums(['Image'], 'decoding', 'sync async auto', { missing: 'auto' });
	enums(['Image', 'Script', 'Link'], 'fetchPriority', 'high low auto', { missing: 'auto' });
	const policies = 'no-referrer no-referrer-when-downgrade origin origin-when-cross-origin unsafe-url';
	enums(['Anchor', 'Area', 'Image', 'IFrame', 'Link'], 'referrerPolicy', policies);
	enums(['Script'], 'referrerPolicy', policies + ' same-origin strict-origin strict-origin-when-cross-origin', { removable: true });
	enums(['Link'], 'as', 'fetch image script style track font');
	const enctypes = 'application/x-www-form-urlencoded multipart/form-data text/plain';
	enums(['Button', 'Input'], 'formEnctype', enctypes, { invalid: 'application/x-www-form-urlencoded' });
	enums(['Button', 'Input'], 'formMethod', 'get post dialog', { invalid: 'get' });
	for (const p of ['enctype', 'encoding']) enums(['Form'], p, enctypes, { attr: 'enctype', missing: 'application/x-www-form-urlencoded' });
	enums(['Form'], 'method', 'get post dialog', { missing: 'get' });
	enums(['Template'], 'shadowRootMode', 'open closed');
	enums(['Track'], 'kind', 'subtitles captions descriptions chapters metadata', { missing: 'subtitles', invalid: 'metadata' });

	bool(['Button', 'Input'], 'formNoValidate');
	str(['Button', 'Input'], 'formTarget');
	str(['Form'], 'acceptCharset', 'accept-charset');
	for (const p of ['shadowRootDelegatesFocus', 'shadowRootClonable', 'shadowRootSerializable']) bool(['Template'], p);
	str(['Track'], 'srclang');
	bool(['Track'], 'default');
	for (const p of ['ping', 'hrefTranslate', 'charset', 'coords', 'hreflang', 'rev', 'shape', 'attributionSrc']) str(['Anchor'], p);
	for (const p of ['coords', 'shape', 'ping', 'attributionSrc']) str(['Area'], p);
	bool(['Area'], 'noHref');
	for (const p of ['allowFullscreen', 'credentialless']) bool(['IFrame'], p);
	for (const p of ['srcdoc', 'align', 'allow', 'frameBorder', 'scrolling', 'csp']) str(['IFrame'], p);
	bool(['Script'], 'noModule');
	for (const p of ['charset', 'event', 'integrity', 'attributionSrc']) str(['Script'], p);
	str(['Script'], 'htmlFor', 'for');
	bool(['Video'], 'disablePictureInPicture');
	bool(['Media'], 'disableRemotePlayback');
	for (const p of ['webkitdirectory', 'incremental']) bool(['Input'], p);
	for (const p of ['align', 'dirName', 'useMap']) str(['Input'], p);
	bool(['Image'], 'isMap');
	for (const p of ['align', 'useMap', 'attributionSrc']) str(['Image'], p);
	bool(['Object'], 'declare');
	for (const p of ['align', 'archive', 'code', 'codeType', 'standby', 'useMap']) str(['Object'], p);
	for (const p of ['hspace', 'vspace']) uint(['Image', 'Object'], p, 0);
	bool(['HR'], 'noShade');
	for (const p of ['align', 'color', 'size', 'width']) str(['HR'], p);
	bool(['DList', 'OList', 'UList'], 'compact');
	nullStr(['Image', 'Object'], 'border');
	for (const p of ['marginHeight', 'marginWidth']) nullStr(['IFrame'], p);
	str(['BR'], 'clear');
	str(['Div', 'Embed', 'Heading', 'Legend', 'Paragraph', 'TableCaption'], 'align');
	str(['Html'], 'version');
	for (const p of ['charset', 'hreflang', 'imageSizes', 'imageSrcset', 'integrity', 'rev', 'target']) str(['Link'], p);
	str(['Mod', 'Time'], 'dateTime');
	int(['Pre'], 'width', 0, -2147483648);
	for (const p of ['align', 'vAlign', 'width']) str(['TableCol'], p);
	str(['TableCol'], 'ch', 'char');
	str(['TableCol'], 'chOff', 'charoff');
	on(['TableCol'], {
		get span() {
			const v = parseInt(this.getAttribute('span'), 10);
			return Number.isNaN(v) || v < 1 || v > 2147483647 ? 1 : Math.min(v, 1000);
		},
		set span(v) {
			v = +v >>> 0;
			this.setAttribute('span', String(v > 2147483647 ? 1 : v));
		},
	});
	for (const p of ['wrap', 'dirName']) str(['TextArea'], p);
	// A video loads no data: its natural size is 0 by 0, as at HAVE_NOTHING.
	on(['Video'], { get videoWidth() {}, get videoHeight() {} });
	// HTMLImageElement::width: its content box's, unzoomed and rounded, if
	// it has a box; else its attribute's, else its natural size.
	for (const p of ['width', 'height'])
		Object.defineProperty(C('Image').prototype, p, accessors({
			get [p]() {
				if (this.isConnected) {
					const v = parseFloat(getComputedStyle(this)[p]);
					if (v === v) return Math.round(v);
				}
				const v = parseInt(this.getAttribute(p), 10);
				if (v >= 0) return v;
				return p === 'width' ? this.naturalWidth : this.naturalHeight;
			},
			set [p](v) { this.setAttribute(p, String(v >>> 0)); },
		}));

	on(['Anchor', 'Script', 'Title'], { get text() { return this.textContent; }, set text(v) { this.textContent = v; } });
	def(C('Script'), {
		supports(type) {
			if (arguments.length < 1) throw new TypeError("Failed to execute 'supports' on 'HTMLScriptElement': 1 argument required, but only 0 present.");
			return ['classic', 'module', 'importmap', 'speculationrules'].includes(String(type));
		},
	});
	on(['TextArea'], {
		get defaultValue() {
			let s = '';
			for (let c = this.firstChild; c; c = c.nextSibling) if (c.nodeType === 3) s += c.data;
			return s;
		},
		set defaultValue(v) { this.textContent = v; },
	});
	on(['Option'], {
		// The text of an option, its whitespace stripped and collapsed.
		get text() { return this.textContent.replace(/[\t\n\f\r ]+/g, ' ').trim(); },
		set text(v) { this.textContent = v; },
		get label() { return this.getAttribute('label') ?? this.text; },
		set label(v) { this.setAttribute('label', v); },
		get form() {
			const s = h.ownerSelect(ref(this));
			return s ? wrap(s).form : null;
		},
		get selected() { return h.selected(ref(this)); },
		set selected(v) { h.setSelected(ref(this), !!v); },
		get index() { return h.optionIndex(ref(this)); },
	});
	on(['Output'], { get value() { return this.textContent; }, set value(v) { this.textContent = v; } });
	on(['Output'], { get defaultValue() { return this.textContent; }, set defaultValue(v) { this.textContent = v; } });
	on(['Input', 'Option', 'Select', 'TextArea'], {
		get value() {
			switch (this.localName) {
			case 'textarea': return h.controlValue(ref(this));
			case 'select': {
				const o = h.selectItem(ref(this), true, 0);
				return o ? wrap(o).value : '';
			}
			case 'option': return this.hasAttribute('value') ? this.getAttribute('value') : this.text;
			}
			const t = this.type;
			if (t === 'file') {
				const f = pickedFiles(this).list[0];
				return f ? 'C:\\fakepath\\' + f.name : '';
			}
			switch (t) {
			case 'checkbox': case 'radio': return this.getAttribute('value') ?? 'on';
			case 'hidden': case 'submit': case 'image': case 'reset': case 'button': return this.getAttribute('value') ?? '';
			}
			return h.controlValue(ref(this));
		},
		set value(v) {
			const control = this.localName === 'input' || this.localName === 'textarea';
			v = v === null && control ? '' : String(v);
			if (this.localName === 'textarea') { h.setValue(ref(this), v); return; }
			const t = this.localName === 'input' ? this.type : '';
			if (t && !defaultMode.has(t) && t !== 'file') { h.setValue(ref(this), v); return; }
			if (this.localName === 'input' && this.type === 'file') {
				if (v !== '') throw new DOMException("Failed to set the 'value' property on 'HTMLInputElement': This input element accepts a filename, which may only be programmatically set to the empty string.", 'InvalidStateError');
				fileLists.set(this, { gen: h.fileGen(ref(this)), list: fileList([]) });
				return;
			}
			if (this.localName === 'select') {
				const n = h.selectLength(ref(this), false);
				let i = 0;
				while (i < n && optionAt(this, i).value !== v) i++;
				h.setSelectedIndex(ref(this), i < n ? i : -1);
				return;
			}
			this.setAttribute('value', v);
		},
	});
	on(['Input'], {
		get files() { return this.type === 'file' ? pickedFiles(this).list : null; },
		set files(v) {
			if (this.type !== 'file' || !(v instanceof FileList)) return;
			giveFiles(this, v);
			if (!listInputs.has(v)) listInputs.set(v, new Set());
			listInputs.get(v).add(weak(this));
		},
		get type() {
			const t = (this.getAttribute('type') ?? '').toLowerCase();
			return inputTypes.has(t) ? t : 'text';
		},
		set type(v) { this.setAttribute('type', v); },
	});
	on(['Button'], {
		get type() {
			const t = (this.getAttribute('type') || '').toLowerCase();
			if (t === 'reset' || t === 'button' || t === 'submit') return t;
			return this.hasAttribute('commandfor') ? 'button' : 'submit';
		},
		set type(v) { this.setAttribute('type', v); },
	});
	on(['TextArea'], { get type() { return 'textarea'; }, get textLength() { return this.value.length; } });
	on(['Select'], {
		get type() { return this.multiple ? 'select-multiple' : 'select-one'; },
		get options() { return selectList(this, false); },
		get selectedOptions() { return selectList(this, true); },
		get length() { return h.selectLength(ref(this), false); },
		set length(n) { setOptionsLength(this, n); },
		item(index) { return optionAt(this, index >>> 0); },
		namedItem(name) { return selectList(this, false).namedItem(name); },
		add(element, before = null) { addOption(this, element, before, 'HTMLSelectElement'); },
		remove(...index) {
			if (index.length) removeOption(this, index[0]);
			else Element.prototype.remove.call(this);
		},
		get selectedIndex() { return h.selectedIndex(ref(this)); },
		set selectedIndex(i) { h.setSelectedIndex(ref(this), i | 0); },
	});
	on(['DataList'], { get options() { return live(this, 'datalist'); } });
	on(['FieldSet'], { get elements() { return live(this, 'fieldset'); }, get type() { return 'fieldset'; } });
	on(['Output'], { get type() { return 'output'; } });
	on(['Map'], { get areas() { return live(this, 'areas'); } });
	// Tables, their sections, rows and cells, as Blink has them.
	const isTag = (n, tag) => n?.nodeType === 1 && n.localName === tag && n.namespaceURI === 'http://www.w3.org/1999/xhtml';
	const childTag = (p, tag) => {
		for (let c = p.firstElementChild; c; c = c.nextElementSibling) if (isTag(c, tag)) return c;
		return null;
	};
	const isSection = n => isTag(n, 'thead') || isTag(n, 'tbody') || isTag(n, 'tfoot');
	const indexIn = (l, n) => Array.prototype.indexOf.call(l, n);
	const sizeError = (op, iface, m) => new DOMException(`Failed to execute '${op}' on '${iface}': ${m}`, 'IndexSizeError');
	// insertHead puts thead s in table t before its first element child
	// other than a caption or colgroup.
	const insertHead = (t, s) => {
		let c = t.firstElementChild;
		while (c && (isTag(c, 'caption') || isTag(c, 'colgroup'))) c = c.nextElementSibling;
		return t.insertBefore(s, c);
	};
	const setSection = (t, v, tag, prop) => {
		if (v !== null && !(v instanceof g.HTMLTableSectionElement))
			throw new TypeError(`Failed to set the '${prop}' property on 'HTMLTableElement': Failed to convert value to 'HTMLTableSectionElement'.`);
		if (v && !isTag(v, tag))
			throw new DOMException(`Failed to set the '${prop}' property on 'HTMLTableElement': Not a ${tag} element.`, 'HierarchyRequestError');
		childTag(t, tag)?.remove();
		if (v) tag === 'thead' ? insertHead(t, v) : t.appendChild(v);
	};
	on(['Table'], {
		get caption() { return childTag(this, 'caption'); },
		set caption(v) {
			if (v !== null && !(v instanceof g.HTMLTableCaptionElement))
				throw new TypeError("Failed to set the 'caption' property on 'HTMLTableElement': Failed to convert value to 'HTMLTableCaptionElement'.");
			this.deleteCaption();
			if (v) this.insertBefore(v, this.firstChild);
		},
		get tHead() { return childTag(this, 'thead'); },
		set tHead(v) { setSection(this, v, 'thead', 'tHead'); },
		get tFoot() { return childTag(this, 'tfoot'); },
		set tFoot(v) { setSection(this, v, 'tfoot', 'tFoot'); },
		get tBodies() { return live(this, 'tbodies'); },
		get rows() { return live(this, 'rows'); },
	});
	for (const p of ['align', 'border', 'frame', 'rules', 'summary', 'width', 'bgColor', 'cellPadding', 'cellSpacing']) str(['Table'], p);
	on(['Table'], {
		createCaption() { return this.caption ?? this.insertBefore(document.createElement('caption'), this.firstChild); },
		createTBody() {
			let last = null;
			for (let c = this.firstElementChild; c; c = c.nextElementSibling) if (isTag(c, 'tbody')) last = c;
			return this.insertBefore(document.createElement('tbody'), last ? last.nextSibling : null);
		},
		createTFoot() { return this.tFoot ?? this.appendChild(document.createElement('tfoot')); },
		createTHead() { return this.tHead ?? insertHead(this, document.createElement('thead')); },
		deleteCaption() { this.caption?.remove(); },
		deleteRow(index) {
			index |= 0;
			if (index < -1) throw sizeError('deleteRow', 'HTMLTableElement', `The index provided (${index}) is less than -1.`);
			const rows = this.rows, n = rows.length;
			if (index === -1) {
				if (n) rows[n - 1].remove();
				return;
			}
			if (index >= n) throw sizeError('deleteRow', 'HTMLTableElement', `The index provided (${index}) is greater than the number of rows in the table (${n}).`);
			rows[index].remove();
		},
		deleteTFoot() { this.tFoot?.remove(); },
		deleteTHead() { this.tHead?.remove(); },
		insertRow(index = -1) {
			index |= 0;
			if (index < -1) throw sizeError('insertRow', 'HTMLTableElement', `The index provided (${index}) is less than -1.`);
			const rows = this.rows, n = rows.length;
			if (index > n) throw sizeError('insertRow', 'HTMLTableElement', `The index provided (${index}) is greater than the number of rows in the table (${n}).`);
			const tr = document.createElement('tr');
			if (n === 0) {
				const bodies = this.tBodies;
				if (bodies.length) return bodies[bodies.length - 1].appendChild(tr);
				this.appendChild(document.createElement('tbody')).appendChild(tr);
				return tr;
			}
			if (index === -1 || index === n) return rows[n - 1].parentNode.appendChild(tr);
			return rows[index].parentNode.insertBefore(tr, rows[index]);
		},
	});
	on(['TableRow'], {
		get rowIndex() {
			const p = this.parentNode;
			const t = isTag(p, 'table') ? p : isSection(p) && isTag(p.parentNode, 'table') ? p.parentNode : null;
			return t ? indexIn(t.rows, this) : -1;
		},
		get sectionRowIndex() {
			const p = this.parentNode;
			return isTag(p, 'table') || isSection(p) ? indexIn(p.rows, this) : -1;
		},
		get cells() { return live(this, 'cells'); },
	});
	for (const [p, a] of [['align'], ['ch', 'char'], ['chOff', 'charoff'], ['vAlign'], ['bgColor']]) str(['TableRow'], p, a);
	on(['TableRow'], {
		deleteCell(index) {
			index |= 0;
			const cells = this.cells, n = cells.length;
			if (index === -1) {
				if (!n) return;
				index = n - 1;
			}
			if (index < 0 || index >= n) throw sizeError('deleteCell', 'HTMLTableRowElement', `The value provided (${index}) is outside the range [0, ${n}).`);
			cells[index].remove();
		},
		insertCell(index = -1) {
			index |= 0;
			const cells = this.cells, n = cells.length;
			if (index < -1 || index > n) throw sizeError('insertCell', 'HTMLTableRowElement', `The value provided (${index}) is outside the range [-1, ${n}].`);
			const td = document.createElement('td');
			return index === -1 || index === n ? this.appendChild(td) : this.insertBefore(td, cells[index]);
		},
	});
	on(['TableSection'], { get rows() { return live(this, 'rows'); } });
	for (const [p, a] of [['align'], ['ch', 'char'], ['chOff', 'charoff'], ['vAlign']]) str(['TableSection'], p, a);
	on(['TableSection'], {
		deleteRow(index) {
			index |= 0;
			const rows = this.rows, n = rows.length;
			if (index === -1) {
				if (!n) return;
				index = n - 1;
			}
			if (index < 0 || index >= n) throw sizeError('deleteRow', 'HTMLTableSectionElement', `The provided index (${index} is outside the range [-1, ${n}].`);
			rows[index].remove();
		},
		insertRow(index = -1) {
			index |= 0;
			const rows = this.rows, n = rows.length;
			if (index < -1 || index > n) throw sizeError('insertRow', 'HTMLTableSectionElement', `The provided index (${index} is outside the range [-1, ${n}].`);
			const tr = document.createElement('tr');
			return index === -1 || index === n ? this.appendChild(tr) : this.insertBefore(tr, rows[index]);
		},
	});
	str(['TableCell'], 'headers');
	on(['TableCell'], {
		get cellIndex() {
			const p = this.parentNode;
			return isTag(p, 'tr') ? indexIn(p.cells, this) : -1;
		},
	});
	for (const [p, a] of [['align'], ['axis'], ['height'], ['width'], ['ch', 'char'], ['chOff', 'charoff']]) str(['TableCell'], p, a);
	bool(['TableCell'], 'noWrap');
	for (const p of ['vAlign', 'bgColor', 'abbr']) str(['TableCell'], p);
	on(['TableCell'], {
		get scope() {
			const v = (this.getAttribute('scope') ?? '').toLowerCase();
			return v === 'row' || v === 'col' || v === 'rowgroup' || v === 'colgroup' ? v : '';
		},
		set scope(v) { this.setAttribute('scope', v); },
	});
	on(['Input', 'TextArea'], {
		get selectionStart() { return selectable(this) ? h.selection(ref(this))[0] : null; },
		set selectionStart(v) {
			const [, e, back] = textSelection(this, "Failed to set the 'selectionStart' property");
			v >>>= 0;
			h.setSelection(ref(this), v, Math.max(v, e), back);
			if (focused(this)) fieldSelected(this);
		},
		get selectionEnd() { return selectable(this) ? h.selection(ref(this))[1] : null; },
		set selectionEnd(v) {
			const [s, , back] = textSelection(this, "Failed to set the 'selectionEnd' property");
			h.setSelection(ref(this), s, v >>> 0, back);
			if (focused(this)) fieldSelected(this);
		},
		get selectionDirection() {
			if (!selectable(this)) return null;
			return h.selection(ref(this))[2] ? 'backward' : 'forward';
		},
		set selectionDirection(v) {
			const [s, e] = textSelection(this, "Failed to set the 'selectionDirection' property");
			h.setSelection(ref(this), s, e, v === 'backward');
			if (focused(this)) fieldSelected(this);
		},
		setSelectionRange(start, end, direction = undefined) {
			textSelection(this, "Failed to execute 'setSelectionRange'");
			h.setSelection(ref(this), start >>> 0, end >>> 0, direction === 'backward');
			if (focused(this)) fieldSelected(this);
		},
		// select selects all of a text field's value and focuses it, as
		// Chrome's does.
		select() {
			if (!h.textField(ref(this))) return;
			h.select(ref(this));
			this.focus();
			if (focused(this)) fieldSelected(this);
		},
		// setRangeText replaces the text from start to end, those of the
		// selection without them, and selects as selectionMode says.
		setRangeText(replacement, start = undefined, end = undefined, selectionMode = 'preserve') {
			const iface = this.localName === 'input' ? 'HTMLInputElement' : 'HTMLTextAreaElement';
			const on = `Failed to execute 'setRangeText' on '${iface}': `;
			needs(`'setRangeText' on '${iface}'`, 1, arguments.length, true);
			textSelection(this, "Failed to execute 'setRangeText'");
			replacement = String(replacement);
			if (!['select', 'start', 'end', 'preserve'].includes(selectionMode = String(selectionMode)))
				throw new TypeError(`${on}The provided value '${selectionMode}' is not a valid enum value of type SelectionMode.`);
			let [selStart, selEnd] = h.selection(ref(this));
			const value = this.value;
			if (arguments.length === 1) [start, end] = [selStart, selEnd];
			else {
				start >>>= 0;
				end >>>= 0;
			}
			if (start > end) throw new DOMException(`${on}The provided start value (${start}) is larger than the provided end value (${end}).`, 'IndexSizeError');
			start = Math.min(start, value.length);
			end = Math.min(end, value.length);
			const newValue = value.slice(0, start) + replacement + value.slice(end);
			const newEnd = start + replacement.length;
			switch (arguments.length === 1 ? 'preserve' : selectionMode) {
			case 'select': [selStart, selEnd] = [start, newEnd]; break;
			case 'start': selStart = selEnd = start; break;
			case 'end': selStart = selEnd = newEnd; break;
			default: {
				const delta = replacement.length - (end - start);
				if (selStart > end) selStart += delta;
				else if (selStart > start) selStart = start;
				if (selEnd > end) selEnd += delta;
				else if (selEnd > start) selEnd = newEnd;
			}
			}
			h.setRangeText(ref(this), newValue, selStart, selEnd);
			if (focused(this)) fieldSelected(this);
		},
	});
	// failing runs fn, a host call, with the DOMExceptions it throws said
	// to come from what.
	const failing = (what, fn) => {
		try {
			return call(fn);
		} catch (e) {
			if (e instanceof DOMException) throw new DOMException(`${what}: ${e.message}`, e.name);
			throw e;
		}
	};
	on(['Input'], {
		get valueAsNumber() { return h.valueAsNumber(ref(this)); },
		set valueAsNumber(v) {
			const what = "Failed to set the 'valueAsNumber' property on 'HTMLInputElement'";
			v = +v;
			if (v === Infinity || v === -Infinity) throw new TypeError(`${what}: The value provided is infinite.`);
			failing(what, () => h.setValueAsNumber(ref(this), v));
		},
		get valueAsDate() {
			const ms = h.valueAsDate(ref(this));
			return ms === null ? null : new Date(ms);
		},
		set valueAsDate(v) {
			const what = "Failed to set the 'valueAsDate' property on 'HTMLInputElement'";
			if (v !== null && typeof v !== 'object' && typeof v !== 'function') throw new TypeError(`${what}: The provided value is not of type 'object'.`);
			let ms = NaN;
			if (v !== null) {
				try { ms = Date.prototype.getTime.call(v); } catch { throw new TypeError(`${what}: The provided value is not a Date.`); }
			}
			failing(what, () => h.setValueAsDate(ref(this), ms));
		},
		stepUp(n = 1) { failing("Failed to execute 'stepUp' on 'HTMLInputElement'", () => h.stepUp(ref(this), n | 0)); },
		stepDown(n = 1) { failing("Failed to execute 'stepDown' on 'HTMLInputElement'", () => h.stepUp(ref(this), -(n | 0))); },
		get list() {
			const id = this.getAttribute('list');
			if (!id || /^(hidden|password|checkbox|radio|file|submit|image|reset|button)$/.test(this.type)) return null;
			const l = this.getRootNode().getElementById?.(id);
			return l?.localName === 'datalist' && l.namespaceURI === xhtml ? l : null;
		},
	});
	// An object or embed shows no document of its own here.
	on(['Object'], { get contentDocument() { return null; }, get contentWindow() { return null; } });
	on(['Object', 'Embed', 'IFrame'], { getSVGDocument() { return null; } });
	on(['Button', 'FieldSet', 'Input', 'Object', 'Output', 'Select', 'TextArea'], {
		get form() { return wrap(h.formOwner(ref(this))); },
	});
	for (const n of ['Button', 'FieldSet', 'Input', 'Object', 'Output', 'Select', 'TextArea'])
		def(C(n).prototype, validation('HTML' + n + 'Element'));
	on(['Label'], {
		get control() {
			const f = this.getAttribute('for');
			// Form-associated custom elements are labelable too.
			const face = c => facesMade && h.isFace(ref(c));
			let c;
			const scope = this.getRootNode();
			if (f !== null) c = scope instanceof Document || scope instanceof ShadowRoot ? scope.getElementById(f) : null;
			else if (!facesMade) c = this.querySelector('button, input:not([type=hidden i]), meter, output, progress, select, textarea');
			else c = [...this.querySelectorAll('*')].find(e => face(e) || /^(button|input|meter|output|progress|select|textarea)$/.test(e.localName) &&
				e.namespaceURI === xhtml && !(e.localName === 'input' && e.type === 'hidden'));
			return c && (face(c) || /^(button|input|meter|output|progress|select|textarea)$/.test(c.localName) && !(c.localName === 'input' && c.type === 'hidden')) ? c : null;
		},
		get form() { return this.control?.form ?? null; },
	});
	on(['Legend'], {
		get form() {
			const p = this.parentElement;
			return p && p.localName === 'fieldset' ? p.form : null;
		},
	});
	on(['Button', 'Input', 'Meter', 'Output', 'Progress', 'Select', 'TextArea'], {
		get labels() { return this.localName === 'input' && this.type === 'hidden' ? null : live(this, 'labels'); },
	});
	// The meter's numbers, each clamped to the range as HTML has them.
	on(['Meter'], {
		get min() { return num(this, 'min') ?? 0; },
		get max() { return Math.max(this.min, num(this, 'max') ?? 1); },
		get value() { return Math.min(Math.max(num(this, 'value') ?? 0, this.min), this.max); },
		get low() { return Math.min(Math.max(num(this, 'low') ?? this.min, this.min), this.max); },
		get high() { return Math.min(Math.max(num(this, 'high') ?? this.max, this.low), this.max); },
		get optimum() { return Math.min(Math.max(num(this, 'optimum') ?? (this.min + this.max) / 2, this.min), this.max); },
	});
	for (const p of ['min', 'max', 'value', 'low', 'high', 'optimum'])
		Object.defineProperty(C('Meter').prototype, p, { ...Object.getOwnPropertyDescriptor(C('Meter').prototype, p), set: setNum(p) });
	on(['Progress'], {
		get max() {
			const v = num(this, 'max');
			return v > 0 ? v : 1;
		},
		get value() {
			const v = num(this, 'value');
			return v === null || v < 0 ? 0 : Math.min(v, this.max);
		},
		get position() { return num(this, 'value') === null ? -1 : this.value / this.max; },
	});
	for (const p of ['max', 'value'])
		Object.defineProperty(C('Progress').prototype, p, { ...Object.getOwnPropertyDescriptor(C('Progress').prototype, p), set: setNum(p) });
}

// renderedText is the fragment the innerText setter puts in element e for
// v: its lines as text nodes, with a br between each two.
function renderedText(e, v) {
	const doc = e.ownerDocument, f = doc.createDocumentFragment();
	String(v === null ? '' : v).split(/\r\n|\r|\n/).forEach((line, i) => {
		if (i) f.appendChild(doc.createElement('br'));
		if (line) f.appendChild(doc.createTextNode(line));
	});
	return f;
}

// assigned is the nodes assigned to slot, or with flatten, the nodes it
// shows, those assigned to the slots in it, or its own if none is.
function assigned(slot, flatten) {
	const root = slot.getRootNode();
	let out = [];
	if (root instanceof ShadowRoot)
		out = [...root.host.childNodes].filter(n => (n.nodeType === 1 || n.nodeType === 3) && wrap(h.assignedSlot(ref(n))) === slot);
	if (!flatten) return out;
	if (!out.length) out = [...slot.childNodes].filter(n => n.nodeType === 1 || n.nodeType === 3);
	const flat = [];
	for (const n of out) {
		if (n instanceof g.HTMLSlotElement && n.getRootNode() instanceof ShadowRoot) flat.push(...assigned(n, true));
		else flat.push(n);
	}
	return flat;
}
formProto = g.HTMLFormElement.prototype;
selectProto = g.HTMLSelectElement.prototype;
def(g.HTMLFormElement.prototype, {
	get elements() { return controls(this); },
	get length() { return h.formLength(ref(this)); },
	// submit submits the form without a submit event; requestSubmit
	// fires one first, as submitter, which must be one of its buttons.
	submit() { h.submitForm(ref(this), 0, false); },
	reset() { h.formReset(ref(this)); },
	checkValidity() { return h.checkValidity(ref(this)); },
	reportValidity() { return h.reportValidity(ref(this)); },
	requestSubmit(submitter = undefined) {
		if (submitter !== undefined && submitter !== null) {
			const t = (submitter.getAttribute?.('type') || '').toLowerCase();
			const button = submitter.localName === 'button' ? t !== 'reset' && t !== 'button' : submitter.localName === 'input' && (t === 'submit' || t === 'image');
			if (!button) throw new TypeError("Failed to execute 'requestSubmit' on 'HTMLFormElement': The specified element is not a submit button.");
			if (submitter.form !== this) throw new DOMException("Failed to execute 'requestSubmit' on 'HTMLFormElement': The specified element is not owned by this form element.", 'NotFoundError');
		}
		h.submitForm(ref(this), submitter ? ref(submitter) : 0, true);
	},
});
def(g.HTMLTemplateElement.prototype, {
	get content() { return wrap(h.content(ref(this))); },
});
reflectString(g.HTMLMetaElement.prototype, 'content');
reflectString(g.HTMLMetaElement.prototype, 'httpEquiv', 'http-equiv');
reflectString(g.HTMLMetaElement.prototype, 'media');
reflectString(g.HTMLMetaElement.prototype, 'scheme');
def(g.HTMLSlotElement.prototype, {
	get name() { return this.getAttribute('name') ?? ''; },
	set name(v) { this.setAttribute('name', v); },
	assignedNodes(o = undefined) { return assigned(this, !!(o && o.flatten)); },
	assignedElements(o = undefined) { return assigned(this, !!(o && o.flatten)).filter(n => n.nodeType === 1); },
	assign() {},
});
g.Option = function Option(text = undefined, value = undefined, defaultSelected = false, selected = false) {
	if (!new.target) throw new TypeError("Failed to construct 'Option': Please use the 'new' operator, this DOM object constructor cannot be called as a function.");
	const el = document.createElement('option');
	text = text === undefined ? '' : String(text);
	if (text !== '') el.appendChild(document.createTextNode(text));
	if (value !== undefined) el.setAttribute('value', String(value));
	if (defaultSelected) el.setAttribute('selected', '');
	h.setSelectedness(ref(el), !!selected);
	return el;
};
Object.defineProperty(g.Option, 'prototype', { value: g.HTMLOptionElement.prototype, writable: false });
g.Audio = function Audio(src) {
	if (!new.target) throw new TypeError("Failed to construct 'Audio': Please use the 'new' operator, this DOM object constructor cannot be called as a function.");
	const el = document.createElement('audio');
	el.setAttribute('preload', 'auto');
	if (src !== undefined) el.setAttribute('src', String(src));
	return el;
};
Object.defineProperty(g.Audio, 'prototype', { value: g.HTMLAudioElement.prototype, writable: false });

function protoFor(r) {
	switch (h.type(r)) {
	case 1: {
		const ns = h.ns(r);
		if (ns === 'http://www.w3.org/1999/xhtml') {
			return htmlClassOf(h.local(r)).prototype;
		}
		if (ns === 'http://www.w3.org/2000/svg') return (svgClasses.get(h.local(r)) ?? SVGElement).prototype;
		if (ns === 'http://www.w3.org/1998/Math/MathML') return MathMLElement.prototype;
		return Element.prototype;
	}
	case 3: return Text.prototype;
	case 7: return ProcessingInstruction.prototype;
	case 8: return Comment.prototype;
	case 9: return HTMLDocument.prototype;
	case 10: return DocumentType.prototype;
	case 11: return (h.host(r) ? ShadowRoot : DocumentFragment).prototype;
	}
	return Node.prototype;
}

// ── the document ────────────────────────────────────────────────────────

let readyState = 'loading';
let currentScript = null;

// NodeFilter, TreeWalker and NodeIterator, as the DOM standard has them,
// NodeFilter a callback interface's object, a function with its
// constants.
const NodeFilter = { NodeFilter() { throw new TypeError('Illegal constructor'); } }.NodeFilter;
for (const [k, v] of Object.entries({
	FILTER_ACCEPT: 1, FILTER_REJECT: 2, FILTER_SKIP: 3,
	SHOW_ALL: 0xFFFFFFFF, SHOW_ELEMENT: 0x1, SHOW_ATTRIBUTE: 0x2, SHOW_TEXT: 0x4,
	SHOW_CDATA_SECTION: 0x8, SHOW_ENTITY_REFERENCE: 0x10, SHOW_ENTITY: 0x20,
	SHOW_PROCESSING_INSTRUCTION: 0x40, SHOW_COMMENT: 0x80, SHOW_DOCUMENT: 0x100,
	SHOW_DOCUMENT_TYPE: 0x200, SHOW_DOCUMENT_FRAGMENT: 0x400, SHOW_NOTATION: 0x800,
})) Object.defineProperty(NodeFilter, k, { enumerable: true, value: v });
const walkerKey = Symbol();
// traversal is the state a TreeWalker or NodeIterator keeps: its root,
// what it shows, its filter and whether that filter is running.
function traversal(root, whatToShow, filter, what) {
	if (!isNode(root)) throw new TypeError("Failed to execute '" + what + "' on 'Document': parameter 1 is not of type 'Node'.");
	return { root, show: whatToShow === undefined ? 0xFFFFFFFF : whatToShow >>> 0, filter: filter ?? null, active: false,
		cur: root, before: true };
}
function accept(s, n) {
	if (s.active) throw new DOMException('The filter is already running.', 'InvalidStateError');
	if (!(s.show & (1 << (n.nodeType - 1)))) return 3;
	const f = s.filter;
	if (f === null) return 1;
	s.active = true;
	try {
		return (typeof f === 'function' ? f.call(undefined, n) : f.acceptNode(n)) >>> 0;
	} finally {
		s.active = false;
	}
}
function walkChildren(s, first) {
	let n = first ? s.cur.firstChild : s.cur.lastChild;
	while (n) {
		const r = accept(s, n);
		if (r === 1) return s.cur = n;
		if (r === 3) {
			const c = first ? n.firstChild : n.lastChild;
			if (c) {
				n = c;
				continue;
			}
		}
		for (;;) {
			const sib = first ? n.nextSibling : n.previousSibling;
			if (sib) {
				n = sib;
				break;
			}
			const p = n.parentNode;
			if (!p || p === s.root || p === s.cur) return null;
			n = p;
		}
	}
	return null;
}
function walkSiblings(s, next) {
	let n = s.cur;
	if (n === s.root) return null;
	for (;;) {
		let sib = next ? n.nextSibling : n.previousSibling;
		while (sib) {
			n = sib;
			const r = accept(s, n);
			if (r === 1) return s.cur = n;
			sib = next ? n.firstChild : n.lastChild;
			if (r === 2 || !sib) sib = next ? n.nextSibling : n.previousSibling;
		}
		n = n.parentNode;
		if (!n || n === s.root) return null;
		if (accept(s, n) === 1) return null;
	}
}
class TreeWalker {
	#s;
	constructor(t, root, whatToShow, filter) {
		if (t !== walkerKey) illegal('TreeWalker');
		this.#s = traversal(root, whatToShow, filter, 'createTreeWalker');
	}
	get root() { return this.#s.root; }
	get whatToShow() { return this.#s.show; }
	get filter() { return this.#s.filter; }
	get currentNode() { return this.#s.cur; }
	set currentNode(n) {
		if (!isNode(n)) throw new TypeError("Failed to set the 'currentNode' property on 'TreeWalker': The provided value is not of type 'Node'.");
		this.#s.cur = n;
	}
	parentNode() {
		const s = this.#s;
		let n = s.cur;
		while (n && n !== s.root) {
			n = n.parentNode;
			if (n && accept(s, n) === 1) return s.cur = n;
		}
		return null;
	}
	firstChild() { return walkChildren(this.#s, true); }
	lastChild() { return walkChildren(this.#s, false); }
	previousSibling() { return walkSiblings(this.#s, false); }
	nextSibling() { return walkSiblings(this.#s, true); }
	previousNode() {
		const s = this.#s;
		let n = s.cur;
		while (n !== s.root) {
			let sib = n.previousSibling;
			while (sib) {
				n = sib;
				let r = accept(s, n);
				while (r !== 2 && n.lastChild) {
					n = n.lastChild;
					r = accept(s, n);
				}
				if (r === 1) return s.cur = n;
				sib = n.previousSibling;
			}
			if (n === s.root || !n.parentNode) return null;
			n = n.parentNode;
			if (accept(s, n) === 1) return s.cur = n;
		}
		return null;
	}
	nextNode() {
		const s = this.#s;
		let n = s.cur, r = 1;
		for (;;) {
			while (r !== 2 && n.firstChild) {
				n = n.firstChild;
				r = accept(s, n);
				if (r === 1) return s.cur = n;
			}
			let sib = null;
			for (let t = n; t; t = t.parentNode) {
				if (t === s.root) return null;
				sib = t.nextSibling;
				if (sib) break;
			}
			if (!sib) return null;
			n = sib;
			r = accept(s, n);
			if (r === 1) return s.cur = n;
		}
	}
}
function following(s, n) {
	if (n.firstChild) return n.firstChild;
	for (let t = n; t && t !== s.root; t = t.parentNode)
		if (t.nextSibling) return t.nextSibling;
	return null;
}
function preceding(s, n) {
	if (n === s.root) return null;
	let p = n.previousSibling;
	if (!p) return n.parentNode;
	while (p.lastChild) p = p.lastChild;
	return p;
}
function iterate(s, next) {
	let n = s.cur, before = s.before;
	for (;;) {
		if (next) {
			if (!before) {
				n = following(s, n);
				if (!n) return null;
			} else before = false;
		} else if (before) {
			n = preceding(s, n);
			if (!n) return null;
		} else before = true;
		if (accept(s, n) === 1) break;
	}
	s.cur = n;
	s.before = before;
	return n;
}
class NodeIterator {
	#s;
	constructor(t, root, whatToShow, filter) {
		if (t !== walkerKey) illegal('NodeIterator');
		this.#s = traversal(root, whatToShow, filter, 'createNodeIterator');
	}
	get root() { return this.#s.root; }
	get referenceNode() { return this.#s.cur; }
	get pointerBeforeReferenceNode() { return this.#s.before; }
	get whatToShow() { return this.#s.show; }
	get filter() { return this.#s.filter; }
	nextNode() { return iterate(this.#s, true); }
	previousNode() { return iterate(this.#s, false); }
	detach() {}
}

// viewportOf reports whether el is the document's scrolling element,
// whose scroll position is the viewport's.
function viewportOf(el) {
	return el === (h.quirks() ? document.body : document.documentElement);
}

// scrollViewport scrolls the viewport as window.scrollTo(x, y) does, or
// scrollBy if by: x may be a dictionary of behavior, left and top.
function scrollViewport(x, y, by) { scrollWith(null, x, y, by); }

// scrollWith scrolls el, or the viewport if el is null, as its
// scrollTo(x, y) does, or scrollBy if by: x may be a dictionary of
// behavior, left and top, read in that order as WebIDL reads
// ScrollToOptions. A behavior Chrome does not know scrolls nothing.
function scrollWith(el, x, y, by) {
	if (x !== null && typeof x === 'object') {
		const b = scrollBehavior(x.behavior);
		if (b < 0) return;
		let l = x.left;
		l = l === undefined ? undefined : +l || 0;
		let t = x.top;
		t = t === undefined ? undefined : +t || 0;
		scrollElement(el, l, t, by, b);
	} else if (x !== undefined) scrollElement(el, +x || 0, +y || 0, by);
}

// scrollBehavior is the h behavior of ScrollBehavior v: 0 for auto, as
// for undefined, 1 for instant, 2 for smooth, -1 for another.
function scrollBehavior(v) {
	return v === undefined ? 0 : ['auto', 'instant', 'smooth'].indexOf(String(v));
}

// scrollElement scrolls el, or the viewport if el is null or the
// scrolling element, to left and top, or by them if by, as behavior b
// says; either may be undefined to keep it.
function scrollElement(el, left, top, by, b = 0) {
	const port = !el || viewportOf(el);
	const sc = port ? h.scroll(true) : h.scrollBox(ref(el));
	if (!sc) return;
	let l = left === undefined ? sc[0] : by ? sc[0] + left : left;
	let t = top === undefined ? sc[1] : by ? sc[1] + top : top;
	if (port) h.scrollTo(l, t, b);
	else h.scrollBoxTo(ref(el), l, t, b);
}

// XPath, as Chrome's document.evaluate has it: h.xpath compiles an
// expression and evaluates it, and an XPathResult reads what it came to.
const xpathKey = Symbol();
const xpathTypes = ['ANY_TYPE', 'NUMBER_TYPE', 'STRING_TYPE', 'BOOLEAN_TYPE', 'UNORDERED_NODE_ITERATOR_TYPE',
	'ORDERED_NODE_ITERATOR_TYPE', 'UNORDERED_NODE_SNAPSHOT_TYPE', 'ORDERED_NODE_SNAPSHOT_TYPE', 'ANY_UNORDERED_NODE_TYPE',
	'FIRST_ORDERED_NODE_TYPE'];
// xpathFailed rethrows e, an error of h.xpath, as op, "'f' on 'X'", throws it.
function xpathFailed(e, op) {
	const m = /^(\w+Error): (.*)$/.exec(e && e.message || '');
	if (m) throw new DOMException(`Failed to execute ${op}: ${m[2]}`, m[1]);
	throw e;
}
// xpathResolver is the function h.xpath asks for the namespace of a
// prefix, of resolver r, parameter i of op: one that gives null resolves
// nothing, as does one that throws, whose exception is reported.
function xpathResolver(r, op, i) {
	if (r == null) return undefined;
	if (typeof r !== 'object' && typeof r !== 'function') throw new TypeError(`Failed to execute ${op}: parameter ${i} is not of type 'Object'.`);
	return p => {
		try {
			let u;
			if (typeof r === 'function') u = r.call(undefined, p);
			else {
				const f = r.lookupNamespaceURI;
				if (typeof f !== 'function') return undefined;
				u = f.call(r, p);
			}
			return u == null ? undefined : String(u);
		} catch (e) {
			reportError(e);
			return undefined;
		}
	};
}
// xpathCompile compiles src as op, with resolver r its parameter i, for
// an XPathExpression: the namespaces resolved, by prefix.
function xpathCompile(src, r, op, i) {
	const resolve = xpathResolver(r, op, i);
	const ns = new Map();
	try {
		h.xpath(src, resolve && (p => {
			const u = resolve(p);
			ns.set(p, u);
			return u;
		}));
	} catch (e) {
		xpathFailed(e, op);
	}
	return ns;
}
// xpathEvaluate evaluates src at node n as op, resolving its prefixes with
// resolve, into an XPathResult of type.
function xpathEvaluate(src, n, resolve, type, op) {
	if (n.nodeType === 10 || n.nodeType === 11)
		throw new DOMException(`Failed to execute ${op}: The node provided is '${n.nodeName}', which is not a valid context node type.`, 'NotSupportedError');
	let at = n, attr, value;
	if (n instanceof Attr) {
		const s = attrState(n);
		at = s.el, attr = s.name, value = attrValue(n);
	}
	const d = at === null ? document : at.nodeType === 9 ? at : at.ownerDocument;
	const as = type === 1 || type === 2 || type === 3 ? type : type === 5 || type === 7 || type === 9 ? 4 : 0;
	let v;
	try {
		v = h.xpath(src, resolve, at === null ? 0 : ref(at), attr, value, d.contentType === 'text/html', as);
	} catch (e) {
		xpathFailed(e, op);
	}
	if (type >= 4 && type <= 9 && v[0] !== 0)
		throw new TypeError(`Failed to execute ${op}: The result is not a node set, and therefore cannot be converted to the desired type.`);
	const s = { type: type >= 1 && type <= 9 ? type : v[0] === 0 ? 4 : v[0], value: v[1], nodes: null, pos: 0, version: 0 };
	if (v[0] === 0) {
		const hs = v[1], nodes = [];
		for (let i = 0; i < hs.length; i += 2) nodes.push(hs[i + 1] === '' ? wrap(hs[i]) : hs[i] === 0 ? n : attrNode(wrap(hs[i]), hs[i + 1]));
		s.nodes = nodes;
		s.version = h.treeVersion();
	}
	return new XPathResult(xpathKey, s);
}
const xpathRead = (s, types, prop, what) => {
	if (!types.includes(s.type)) throw new TypeError(`Failed to read the '${prop}' property from 'XPathResult': The result type is not ${what}.`);
};
const xpathIterating = s => (s.type === 4 || s.type === 5) && h.treeVersion() !== s.version;
class XPathResult {
	#s;
	constructor(...a) {
		if (a[0] !== xpathKey) illegal('XPathResult');
		this.#s = a[1];
	}
	get resultType() { return this.#s.type; }
	get numberValue() { xpathRead(this.#s, [1], 'numberValue', 'a number'); return this.#s.value; }
	get stringValue() { xpathRead(this.#s, [2], 'stringValue', 'a string'); return this.#s.value; }
	get booleanValue() { xpathRead(this.#s, [3], 'booleanValue', 'a boolean'); return this.#s.value; }
	get singleNodeValue() { xpathRead(this.#s, [8, 9], 'singleNodeValue', 'a single node'); return this.#s.nodes[0] ?? null; }
	get invalidIteratorState() { return xpathIterating(this.#s); }
	get snapshotLength() { xpathRead(this.#s, [6, 7], 'snapshotLength', 'a snapshot'); return this.#s.nodes.length; }
	iterateNext() {
		const s = this.#s;
		if (s.type !== 4 && s.type !== 5) throw new TypeError("Failed to execute 'iterateNext' on 'XPathResult': The result type is not an iterator.");
		if (xpathIterating(s))
			throw new DOMException("Failed to execute 'iterateNext' on 'XPathResult': The document has mutated since the result was returned.", 'InvalidStateError');
		return s.pos < s.nodes.length ? s.nodes[s.pos++] : null;
	}
	snapshotItem(index) {
		needs("'snapshotItem' on 'XPathResult'", 1, arguments.length, true);
		const s = this.#s;
		if (s.type !== 6 && s.type !== 7) throw new TypeError("Failed to execute 'snapshotItem' on 'XPathResult': The result type is not a snapshot.");
		return s.nodes[index >>> 0] ?? null;
	}
}
const xpathExpressions = new WeakMap();
class XPathExpression {
	constructor(...a) {
		if (a[0] !== xpathKey) illegal('XPathExpression');
		xpathExpressions.set(this, { src: a[1], ns: a[2] });
	}
	evaluate(contextNode, type = 0, result = null) {
		const op = "'evaluate' on 'XPathExpression'";
		const x = xpathExpressions.get(this);
		if (!x) throw new TypeError('Illegal invocation');
		needs(op, 1, arguments.length, true);
		if (!isNode(contextNode)) throw new TypeError(`Failed to execute ${op}: parameter 1 is not of type 'Node'.`);
		type = xpathType(type);
		xpathResultArg(result, op, 3);
		return xpathEvaluate(x.src, contextNode, x.ns.size ? p => x.ns.get(p) : undefined, type, op);
	}
}
// xpathType is type, an unsigned short.
const xpathType = type => (Number(type) >>> 0) & 0xFFFF;
const xpathResultArg = (r, op, i) => {
	if (r != null && !(r instanceof XPathResult)) throw new TypeError(`Failed to execute ${op}: parameter ${i} is not of type 'XPathResult'.`);
};
// xpathMethods are XPathEvaluator's, and Document's, as interface name
// has them.
const xpathMethods = name => ({
	createExpression(expression, resolver = null) {
		const op = `'createExpression' on '${name}'`;
		needs(op, 1, arguments.length, true);
		const src = String(expression);
		return new XPathExpression(xpathKey, src, xpathCompile(src, resolver, op, 2));
	},
	createNSResolver(nodeResolver) {
		const op = `'createNSResolver' on '${name}'`;
		needs(op, 1, arguments.length, true);
		if (!isNode(nodeResolver)) throw new TypeError(`Failed to execute ${op}: parameter 1 is not of type 'Node'.`);
		return nodeResolver;
	},
	evaluate(expression, contextNode, resolver = null, type = 0, result = null) {
		const op = `'evaluate' on '${name}'`;
		needs(op, 2, arguments.length, true);
		const src = String(expression);
		if (!isNode(contextNode)) throw new TypeError(`Failed to execute ${op}: parameter 2 is not of type 'Node'.`);
		const resolve = xpathResolver(resolver, op, 3);
		type = xpathType(type);
		xpathResultArg(result, op, 5);
		return xpathEvaluate(src, contextNode, resolve, type, op);
	},
});
class XPathEvaluator {}
// xpathShape gives class C's prototype Chrome's order: its attributes,
// constants, methods, then its constructor.
function xpathShape(C, methods, consts = []) {
	const p = C.prototype;
	for (const [k, v] of consts) {
		Object.defineProperty(C, k, { enumerable: true, value: v });
		Object.defineProperty(p, k, { enumerable: true, value: v });
	}
	for (const k of Object.keys(methods)) delete p[k];
	def(p, methods);
	const c = Object.getOwnPropertyDescriptor(p, 'constructor');
	delete p.constructor;
	Object.defineProperty(p, 'constructor', c);
	Object.defineProperty(p, Symbol.toStringTag, { value: C.name, configurable: true });
}
xpathShape(XPathResult, { iterateNext: XPathResult.prototype.iterateNext, snapshotItem: XPathResult.prototype.snapshotItem },
	xpathTypes.map((k, i) => [k, i]));
xpathShape(XPathExpression, { evaluate: XPathExpression.prototype.evaluate });
{
	const m = xpathMethods('XPathEvaluator');
	xpathShape(XPathEvaluator, { createExpression: m.createExpression, createNSResolver: m.createNSResolver, evaluate: m.evaluate });
}

// inertURL is the URL of each document apart from the page's, which
// DOMParser and DOMImplementation make: nothing renders them and their
// scripts do not run.
const inertURL = S.inertURL ??= new WeakMap();
const childOf = (n, names) => n ? [...n.childNodes].find(c => c.nodeType === 1 && names.includes(c.localName)) || null : null;

// docTypes holds the content type of each document apart from the page's
// that is not an HTML document.
const docTypes = S.docTypes ??= new WeakMap();
class Document extends Node {
	constructor() {
		const d = inert('', 'about:blank', Document.prototype);
		for (const c of [...d.childNodes]) c.remove();
		docTypes.set(d, 'application/xml');
		return Object.setPrototypeOf(d, new.target.prototype);
	}
	static parseHTMLUnsafe(html) {
		if (!arguments.length) throw new TypeError("Failed to execute 'parseHTMLUnsafe' on 'Document': 1 argument required, but only 0 present.");
		return inert(String(html), 'about:blank', HTMLDocument.prototype, true);
	}
	get scrollingElement() { return this !== document ? this.documentElement : h.quirks() ? this.body : this.documentElement; }
	get documentElement() { return this !== document ? [...this.childNodes].find(c => c.nodeType === 1) || null : wrap(h.documentElement()); }
	get head() { return this !== document ? childOf(this.documentElement, ['head']) : wrap(h.head()); }
	get body() { return this !== document ? childOf(this.documentElement, ['body', 'frameset']) : wrap(h.body()); }
	get all() {
		let all = allCollections.get(this);
		if (all === undefined) allCollections.set(this, all = allCollection(this));
		return all;
	}
	get implementation() {
		let i = implementations.get(this);
		if (!i) implementations.set(this, i = new DOMImplementation(implKey));
		return i;
	}
	get title() {
		const t = this.querySelector('title');
		return t ? t.textContent.replace(/[ \t\n\f\r]+/g, ' ').trim() : '';
	}
	set title(v) {
		let t = this.querySelector('title');
		if (!t) {
			if (!this.head) return;
			t = this.head.appendChild(this.createElement('title'));
		}
		t.textContent = v;
	}
	get readyState() { return this !== document ? 'complete' : readyState; }
	get currentScript() { return this !== document ? null : currentScript; }
	get defaultView() { return this !== document ? null : g; }
	get activeElement() {
		if (this !== document) return this.body;
		const a = wrap(h.active());
		return a && (retargetIn(a, this) ?? a);
	}
	get timeline() { return animations.timeline(this); }
	getAnimations() { return animations.getAnimations(this, { subtree: true }); }
	get doctype() { return [...this.childNodes].find(n => n.nodeType === 10) || null; }
	get compatMode() { return (this !== document ? !this.doctype && !templateDocs.has(this) : h.quirks()) ? 'BackCompat' : 'CSS1Compat'; }
	// The document Chrome shows a PDF in is made with no charset, which
	// it decodes as its default encoding's.
	get characterSet() { return this === document && h.pdf() ? 'windows-1252' : 'UTF-8'; }
	get charset() { return this === document && h.pdf() ? 'windows-1252' : 'UTF-8'; }
	get inputEncoding() { return this === document && h.pdf() ? 'windows-1252' : 'UTF-8'; }
	get xmlEncoding() { return null; }
	get xmlVersion() { return null; }
	get xmlStandalone() { return false; }
	set xmlStandalone(v) {}
	get rootElement() {
		const r = this.documentElement;
		return r?.namespaceURI === 'http://www.w3.org/2000/svg' && r.localName === 'svg' ? r : null;
	}
	get dir() {
		const r = this.documentElement;
		return r instanceof HTMLElement && r.localName === 'html' ? r.dir : '';
	}
	set dir(v) {
		const r = this.documentElement;
		if (r instanceof HTMLElement && r.localName === 'html') r.dir = v;
	}
	// The time the document was last modified, as its response has no
	// Last-Modified, now, in local time.
	get lastModified() {
		const d = new Date(), z = n => String(n).padStart(2, '0');
		return `${z(d.getMonth() + 1)}/${z(d.getDate())}/${d.getFullYear()} ${z(d.getHours())}:${z(d.getMinutes())}:${z(d.getSeconds())}`;
	}
	captureEvents() {}
	releaseEvents() {}
	clear() {}
	get contentType() { return docTypes.get(this) ?? (this === document && h.pdf() ? 'application/pdf' : 'text/html'); }
	get URL() { return inertURL.get(this) ?? h.url(); }
	get referrer() { return this === document ? h.referrer() : ''; }
	get documentURI() { return this.URL; }
	get forms() { return live(this, 'forms'); }
	get images() { return live(this, 'images'); }
	get links() { return live(this, 'links'); }
	get scripts() { return live(this, 'scripts'); }
	get anchors() { return live(this, 'anchors'); }
	get embeds() { return live(this, 'embeds'); }
	get plugins() { return live(this, 'embeds'); }
	get applets() { return live(this, 'none'); }
	hasFocus() { return this === document && h.hasFocus(); }
	get designMode() { return this === document && designOn ? 'on' : 'off'; }
	set designMode(v) {
		const k = String(v).toLowerCase();
		if (this !== document || k !== 'on' && k !== 'off' || designOn === (k === 'on')) return;
		designOn = k === 'on';
		h.setDesignMode(designOn);
	}
	createElement(name, o = undefined) {
		name = String(name);
		const is = isOption(o);
		// Only the window's document has its custom element registry.
		if (ceDefs.size && this === document) {
			const local = name.toLowerCase();
			let d = ceDefs.get(local);
			if (d && d.localName === d.name) {
				try {
					const el = Reflect.construct(d.ctor, []);
					if (!(el instanceof HTMLElement) || el.localName !== local)
						throw new TypeError("Failed to execute 'createElement' on 'Document': The result must implement HTMLElement interface");
					return el;
				} catch (e) {
					reportError(e);
					const el = wrap(call(h.createElement, name));
					ceFailed.add(el);
					return el;
				}
			}
			if (is !== null && (d = ceDefs.get(is)) && d.localName === local) {
				const el = wrap(call(h.createElement, name));
				h.setIsValue(ref(el), is);
				upgrade(el, d);
				return el;
			}
		}
		const el = wrap(call(h.createElement, name));
		if (el.namespaceURI === xhtml) h.setIsValue(ref(el), is);
		return owned(this, el);
	}
	createElementNS(ns, name, o = undefined) {
		const el = wrap(call(h.createElementNS, ns == null ? '' : String(ns), String(name).replace(/^.*:/, '')));
		if (el.namespaceURI === xhtml) {
			const is = isOption(o);
			h.setIsValue(ref(el), is);
			const d = is !== null && this === document ? ceDefs.get(is) : undefined;
			if (d && d.localName === el.localName) upgrade(el, d);
		}
		return owned(this, el);
	}
	createTextNode(s) { return owned(this, wrap(h.createText(String(s)))); }
	createAttribute(name) {
		name = String(name);
		if (!attrName.test(name)) throw new DOMException(`Failed to execute 'createAttribute' on 'Document': The localName provided ('${name}') contains the invalid characters.`, 'InvalidCharacterError');
		name = name.toLowerCase();
		return newAttr(null, name, '');
	}
	createAttributeNS(ns, name) {
		const [url, prefix, local] = nsName(ns, name, 'createAttributeNS', 'Document');
		return newAttr(null, String(name), '', local, url, prefix);
	}
	createComment(s) { return owned(this, wrap(h.createComment(String(s)))); }
	createCDATASection(data) {
		throw new DOMException("Failed to execute 'createCDATASection' on 'Document': This operation is not supported for HTML documents.", 'NotSupportedError');
	}
	createProcessingInstruction(target, data) {
		const pre = "Failed to execute 'createProcessingInstruction' on 'Document': ";
		needs("'createProcessingInstruction' on 'Document'", 2, arguments.length, true);
		target = String(target);
		data = String(data);
		if (!xmlName.test(target)) throw new DOMException(pre + `The target provided ('${target}') is not a valid name.`, 'InvalidCharacterError');
		if (data.includes('?>')) throw new DOMException(pre + `The data provided ('${data}') contains '?>'.`, 'InvalidCharacterError');
		return owned(this, wrap(h.createPI(target, data)));
	}
	createDocumentFragment() { return owned(this, wrap(h.createFragment())); }
	createTreeWalker(root, whatToShow = undefined, filter = undefined) { return new TreeWalker(walkerKey, root, whatToShow, filter); }
	createNodeIterator(root, whatToShow = undefined, filter = undefined) { return new NodeIterator(walkerKey, root, whatToShow, filter); }
	createEvent(kind) {
		needs("'createEvent' on 'Document'", 1, arguments.length, true);
		const name = createEventNames.get(String(kind).replace(/[A-Z]/g, c => c.toLowerCase()));
		const c = name && g[name];
		if (typeof c !== 'function')
			throw new DOMException(`Failed to execute 'createEvent' on 'Document': The provided event type ('${kind}') is invalid.`, 'NotSupportedError');
		return createdBy.get(c)?.() ?? new c('');
	}
	importNode(n, deep = undefined) {
		const c = vmWraps.size > 1 && refs.has(n) ? wrap(h.importNode(ref(this), ref(n), !!deep)) : n.cloneNode(deep);
		nodeDocs.delete(c);
		return owned(this, c);
	}
	adoptNode(n) {
		if (vmWraps.size > 1 && refs.has(n)) call(h.adoptNode, ref(this), ref(n));
		else n.remove();
		nodeDocs.delete(n);
		return owned(this, n);
	}
	getElementById(id) {
		id = String(id);
		if (this !== document) return id ? this.querySelector('#' + CSS.escape(id)) : null;
		return wrap(h.byId(id));
	}
	getElementsByName(name) { return live(this, 'name', String(name)); }
	elementFromPoint(x, y) { return this !== document ? null : elementAt(this, x, y); }
	elementsFromPoint(x, y) { return this !== document ? [] : elementsAt(this, x, y); }
	caretPositionFromPoint(x, y, options = undefined) {
		needs("'caretPositionFromPoint' on 'Document'", 2, arguments.length, true);
		const at = this === document && caretAt(x, y);
		if (!at) return null;
		const p = Object.create(CaretPosition.prototype);
		caretPositions.set(p, at);
		return p;
	}
	caretRangeFromPoint(x = undefined, y = undefined) {
		const at = this === document && caretAt(x, y);
		if (!at) return null;
		const r = new Range();
		r.setStart(...at);
		return r;
	}
	write(...s) {
		if (this !== document) return;
		const t = s.join('');
		switch (h.write(t)) {
		case 'parsed':
			return;
		case 'ignored':
			h.console('warn', "document.write from a script run after parsing was ignored");
			return;
		}
		const b = this.body;
		if (!b) return;
		const tpl = this.createElement('template');
		call(h.setInnerHTML, ref(tpl), t, true);
		b.appendChild(tpl.content);
	}
	writeln(...s) { this.write(...s, '\n'); }
	createRange() { return new Range(); }
	getSelection() { return theSelection; }
	open() {
		if (this === document) h.open();
		return this;
	}
	close() { if (this === document) h.close(); }
	execCommand(command, showUI = false, value = undefined) {
		needs("'execCommand' on 'Document'", 1, arguments.length, true);
		return this === document && execCommand(command, value);
	}
	queryCommandSupported(command) {
		needs("'queryCommandSupported' on 'Document'", 1, arguments.length, true);
		return knownCommands.has(String(command).toLowerCase());
	}
	queryCommandEnabled(command) {
		needs("'queryCommandEnabled' on 'Document'", 1, arguments.length, true);
		return this === document && queryCommandEnabled(command);
	}
	queryCommandState(command) {
		needs("'queryCommandState' on 'Document'", 1, arguments.length, true);
		return this === document && queryCommandState(command);
	}
	queryCommandIndeterm(command) {
		needs("'queryCommandIndeterm' on 'Document'", 1, arguments.length, true);
		const st = styleCommands[String(command).toLowerCase()];
		return this === document && !!st && !textStyles[st].value && stateOf(st) === 'mixed';
	}
	queryCommandValue(command) {
		needs("'queryCommandValue' on 'Document'", 1, arguments.length, true);
		return this === document ? queryCommandValue(command) : '';
	}
}
def(Document.prototype, parentNode);
// The colours of the document's body, as its attributes give them.
for (const [p, attr] of [['fgColor', 'text'], ['linkColor', 'link'], ['vlinkColor', 'vlink'], ['alinkColor', 'alink'], ['bgColor', 'bgcolor']])
	Object.defineProperty(Document.prototype, p, accessors({
		get [p]() {
			const b = this.body;
			return b?.localName === 'body' ? b.getAttribute(attr) ?? '' : '';
		},
		set [p](v) {
			const b = this.body;
			if (b?.localName === 'body') b.setAttribute(attr, v === null ? '' : v);
		},
	}));
def(Document.prototype, elementsBy);
def(Document.prototype, xpathMethods('Document'));
class HTMLDocument extends Document {
	constructor() { illegal('HTMLDocument'); }
}
// A document's location is its own: the window's for the window's
// document, null for any other.
const docLocation = p => ownMember(p, 'location', () => accessors({
	get location() {
		if (!(this instanceof Document)) throw new TypeError('Illegal invocation');
		return this === document ? g.location : null;
	},
	set location(v) { if (this === document) g.location = v; },
}));
class XMLDocument extends Document {
	constructor() { illegal('XMLDocument'); }
}
// xmlDocument is a new XML document of content type type, of src, at url.
function xmlDocument(src, type, url = 'about:blank') {
	const d = inert(src, url, XMLDocument.prototype);
	docTypes.set(d, type);
	return d;
}

const implKey = Symbol();
const implementations = S.implementations ??= new WeakMap();
// inert is a new document apart from the page's, of HTML src, at url, an
// instance of proto.
function inert(src, url, proto = HTMLDocument.prototype, shadows = false) {
	const d = wrapAs(h.createDocument(src, shadows), proto);
	inertURL.set(d, url);
	return d;
}

class DOMImplementation {
	constructor(key) { if (key !== implKey) illegal('DOMImplementation'); }
	createHTMLDocument(title = undefined) {
		const d = inert('<!DOCTYPE html>', 'about:blank');
		if (title !== undefined) {
			const t = d.createElement('title');
			t.textContent = String(title);
			d.head.appendChild(t);
		}
		return d;
	}
	createDocument(ns, qname, doctype = undefined) {
		const d = xmlDocument('', ns === 'http://www.w3.org/1999/xhtml' ? 'application/xhtml+xml' :
			ns === 'http://www.w3.org/2000/svg' ? 'image/svg+xml' : 'application/xml');
		for (const c of [...d.childNodes]) c.remove();
		if (doctype) d.appendChild(doctype);
		qname = qname == null ? '' : String(qname);
		if (qname) d.appendChild(d.createElementNS(ns, qname));
		return d;
	}
	createDocumentType(name, publicId, systemId) {
		const q = s => String(s).replace(/"/g, '');
		const d = inert(`<!DOCTYPE ${q(name)} PUBLIC "${q(publicId)}" "${q(systemId)}">`, 'about:blank');
		const t = d.doctype;
		t.remove();
		return t;
	}
	hasFeature() { return true; }
	get [Symbol.toStringTag]() { return 'DOMImplementation'; }
}

const parserTypes = ['text/html', 'text/xml', 'application/xml', 'application/xhtml+xml', 'image/svg+xml'];

// DOMParser parses HTML into a document apart from the page's. XML is
// parsed as HTML is, its first element taken as the document's.
class DOMParser {
	parseFromString(s, type) {
		if (arguments.length < 2) throw new TypeError(`Failed to execute 'parseFromString' on 'DOMParser': 2 arguments required, but only ${arguments.length} present.`);
		type = String(type);
		if (!parserTypes.includes(type))
			throw new TypeError(`Failed to execute 'parseFromString' on 'DOMParser': The provided value '${type}' is not a valid enum value of type DOMParserSupportedType.`);
		if (type === 'text/html') return inert(String(s), h.url());
		const d = xmlDocument(String(s), type, h.url());
		const root = d.body && [...d.body.childNodes].find(n => n.nodeType === 1);
		for (const c of [...d.childNodes]) c.remove();
		if (root) d.appendChild(root);
		return d;
	}
	get [Symbol.toStringTag]() { return 'DOMParser'; }
}

class XMLSerializer {
	serializeToString(n) {
		if (!isNode(n)) throw new TypeError("Failed to execute 'serializeToString' on 'XMLSerializer': parameter 1 is not of type 'Node'.");
		switch (n.nodeType) {
		case 1: {
			const o = h.outerMarkup(ref(n));
			if (n.namespaceURI !== 'http://www.w3.org/1999/xhtml' || n.hasAttribute('xmlns')) return o;
			const at = n.localName.length + 1;
			return o.slice(0, at) + ' xmlns="http://www.w3.org/1999/xhtml"' + o.slice(at);
		}
		case 3: return n.data.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
		case 7: return `<?${n.target} ${n.data}?>`;
		case 8: return `<!--${n.data}-->`;
		case 10: {
			const pub = n.publicId, sys = n.systemId;
			return `<!DOCTYPE ${n.name}${pub ? ` PUBLIC "${pub}"` : sys ? ' SYSTEM' : ''}${sys ? ` "${sys}"` : ''}>`;
		}
		}
		return [...n.childNodes].map(c => this.serializeToString(c)).join('');
	}
	get [Symbol.toStringTag]() { return 'XMLSerializer'; }
}

const document = wrap(h.document);
// The document's named properties are the element of the name, an
// iframe's window, or a collection of the elements if there are more.
h.namedDocument(document, hs => {
	if (hs.length > 1) return staticList(hs, false);
	const e = wrap(hs[0]);
	return e.localName === 'iframe' && e.contentWindow || e;
});

// ── the window ──────────────────────────────────────────────────────────

function format(x) {
	if (typeof x === 'string') return x;
	if (x instanceof Error) return x.stack || String(x);
	if (x === null || typeof x !== 'object' && typeof x !== 'function') return String(x);
	if (typeof x === 'function') return 'function ' + (x.name || '(anonymous)');
	if (refs.has(x)) return x.nodeType === 1 ? '<' + x.localName + '>' : x.nodeName;
	try {
		return JSON.stringify(x);
	} catch (e) {
		return String(x);
	}
}

function fmt(args) {
	if (typeof args[0] === 'string' && /%[sdifoOc%]/.test(args[0])) {
		let i = 1;
		const head = args[0].replace(/%[sdifoOc%]/g, m => {
			if (m === '%%') return '%';
			if (i >= args.length) return m;
			const a = args[i++];
			switch (m) {
			case '%d': case '%i': return String(parseInt(a, 10));
			case '%f': return String(Number(a));
			case '%c': return '';
			}
			return format(a);
		});
		return [head, ...args.slice(i).map(format)].join(' ');
	}
	return args.map(format).join(' ');
}

const counts = new Map();
const times = new Map();
const console = {
	log: (...a) => h.console('log', fmt(a)),
	info: (...a) => h.console('info', fmt(a)),
	debug: (...a) => h.console('debug', fmt(a)),
	warn: (...a) => h.console('warn', fmt(a)),
	error: (...a) => h.console('error', fmt(a)),
	trace: (...a) => h.console('log', fmt(a)),
	dir: x => h.console('log', format(x)),
	table: x => h.console('log', format(x)),
	group: (...a) => { if (a.length) h.console('log', fmt(a)); },
	groupCollapsed: (...a) => { if (a.length) h.console('log', fmt(a)); },
	groupEnd: () => {},
	assert: (ok, ...a) => { if (!ok) h.console('error', 'Assertion failed' + (a.length ? ': ' + fmt(a) : '')); },
	count: (l = 'default') => {
		counts.set(l, (counts.get(l) || 0) + 1);
		h.console('log', l + ': ' + counts.get(l));
	},
	countReset: (l = 'default') => counts.delete(l),
	time: (l = 'default') => times.set(l, h.now()),
	timeEnd: (l = 'default') => {
		if (times.has(l)) h.console('log', l + ': ' + (h.now() - times.get(l)) + ' ms');
		times.delete(l);
	},
	timeLog: (l = 'default') => {
		if (times.has(l)) h.console('log', l + ': ' + (h.now() - times.get(l)) + ' ms');
	},
};

// thrownAt is the script URL, line and column error e was thrown at, by
// its stack, or nothing known.
function thrownAt(e) {
	const at = h.syntaxAt(e);
	if (at) return [at[0] === 'inline script' ? String(g.location && g.location.href || '') : at[0], at[1], at[2]];
	let stack;
	try { stack = e !== null && typeof e === 'object' ? e.stack : undefined; } catch (_) {}
	if (typeof stack !== 'string') return ['', 0, 0];
	for (const line of stack.split('\n')) {
		const m = /^\s*at (?:.*? \()?(.+):(\d+):(\d+)\)?$/.exec(line);
		if (m) return [m[1] === 'inline script' ? String(g.location && g.location.href || '') : m[1], +m[2], +m[3]];
	}
	return ['', 0, 0];
}

// reporting is the global's error reporting mode: an error thrown while
// one is reported, by an error listener, goes to the console without an
// event of its own, which would recurse.
let reporting = false;
// fetchFailures are the errors of the modules whose files did not load.
const fetchFailures = new WeakSet();

function reportError(e) {
	if (!reporting) {
		reporting = true;
		let message = 'Uncaught', filename, lineno, colno;
		try {
			try { message += ' ' + String(e); } catch (_) {}
			[filename, lineno, colno] = thrownAt(e);
			const ev = new ErrorEvent('error', { message, filename, lineno, colno, error: e, cancelable: true });
			if (!g.dispatchEvent(ev)) return;
		} catch (_) {
		} finally {
			reporting = false;
		}
		// A worker's error goes on to its Worker.
		return h.reportError(format(e), message, filename ?? '', lineno ?? 0, colno ?? 0);
	}
	h.reportError(format(e));
}

class ErrorEvent extends Event {
	#message; #error; #filename; #lineno; #colno;
	constructor(type, init) {
		needs('ErrorEvent', 1, arguments.length);
		super(type, init);
		init = init || {};
		this.#message = init.message === undefined ? '' : String(init.message);
		this.#error = init.error;
		this.#filename = init.filename === undefined ? '' : String(init.filename);
		this.#lineno = init.lineno >>> 0;
		this.#colno = init.colno >>> 0;
	}
	get message() { return this.#message; }
	get error() { return this.#error; }
	get filename() { return this.#filename; }
	get lineno() { return this.#lineno; }
	get colno() { return this.#colno; }
}

// An IdleDeadline is how long the idle period an idle callback runs in
// lasts: 50ms, Chrome's longest.
const idleEnds = S.idleEnds ??= new WeakMap();
class IdleDeadline {
	constructor() { illegal('IdleDeadline'); }
	get didTimeout() { idleEnd(this); return false; }
	timeRemaining() { return Math.max(0, idleEnd(this) - h.now()); }
}
const idleEnd = d => idleEnds.get(d) ?? (() => { throw new TypeError('Illegal invocation'); })();
const idleDeadline = end => {
	const d = Object.create(IdleDeadline.prototype);
	idleEnds.set(d, end);
	return d;
};

const timers = S.timers ??= new Map();
// setTimer sets a timer that calls fn with args after ms, again every ms
// if repeat. A script's names invoker, the API it set it with, and user,
// the callback it gave it.
function setTimer(fn, ms, args, repeat, invoker = '', user = fn) {
	// A window that closed sets none, as Chrome's gives 0.
	if (!winOf.has(WINDOW)) return 0;
	const id = h.timer(+ms || 0, repeat, invoker !== '');
	timers.set(id, { fn, args, repeat, win: WINDOW, F: Function, invoker, user });
	return id;
}
function clearTimer(id) {
	id = id | 0;
	if (timers.delete(id)) h.clearTimer(id);
}
// fire runs timer id, timing the script of one a script set.
function fire(id) {
	const t = timers.get(id);
	if (!t) return;
	if (!t.repeat) timers.delete(id);
	const start = t.invoker ? h.scriptBegins() : -1;
	try {
		if (typeof t.fn === 'function') t.fn(...t.args);
		else t.F(String(t.fn))();
	} catch (e) {
		reportError(e);
	}
	if (!t.invoker) return;
	h.checkpoint();
	const end = h.scriptEnds(start);
	if (end >= 0) scriptTimed('user-callback', t.invoker, typeof t.user === 'function' ? t.user : null, start, end);
}

const rafs = S.rafs ??= { frames: new Map(), next: 1 };
function frame(ts) {
	const run = rafs.frames;
	rafs.frames = new Map();
	for (const cb of run.values()) {
		const start = h.scriptBegins();
		try {
			cb(ts);
		} catch (e) {
			reportError(e);
		}
		h.checkpoint();
		const end = h.scriptEnds(start);
		if (end >= 0) scriptTimed('user-callback', 'FrameRequestCallback', cb, start, end);
	}
}

let signalAbort;
// enforceULL is v as an [EnforceRange] unsigned long long, the TypeError
// thrown for one that is not prefixed by pre.
function enforceULL(v, pre) {
	const x = Number(v);
	if (Number.isNaN(x)) throw new TypeError(`${pre}Value is not of type 'unsigned long long'.`);
	if (!Number.isFinite(x)) throw new TypeError(`${pre}Value is infinite and not of type 'unsigned long long'.`);
	const n = Math.trunc(x);
	if (n < 0 || n > Number.MAX_SAFE_INTEGER) throw new TypeError(`${pre}Value is outside the 'unsigned long long' value range.`);
	return n;
}
// signalsOf is iterable v as a sequence of AbortSignals, for operation op.
function signalsOf(v, op) {
	if (v === null || typeof v !== 'object' && typeof v !== 'function' || v[Symbol.iterator] == null)
		throw new TypeError(`Failed to execute ${op}: The provided value cannot be converted to a sequence.`);
	const out = [];
	for (const s of v) {
		if (!(s instanceof AbortSignal)) throw new TypeError(`Failed to execute ${op}: Failed to convert value to 'AbortSignal'.`);
		out.push(s);
	}
	return out;
}

// An AbortSignal made by AbortSignal.any depends on the signals it was
// made of, or theirs if they depend on others: aborting one of those
// aborts it, its abort event fired after theirs.
let dependentSignal;
class AbortSignal extends EventTarget {
	#aborted = false;
	#reason;
	#sources = null;
	#dependents = null;
	constructor(key) {
		if (key !== made) illegal('AbortSignal');
		super();
	}
	get aborted() { return this.#aborted; }
	get reason() { return this.#reason; }
	throwIfAborted() { if (this.#aborted) throw this.#reason; }
	static {
		signalAbort = (s, reason, fire = fireTrusted) => {
			if (s.#aborted) return;
			s.#aborted = true;
			s.#reason = reason === undefined ? new DOMException('signal is aborted without reason', 'AbortError') : reason;
			const deps = [];
			for (const d of s.#dependents ?? []) {
				if (d.#aborted) continue;
				d.#aborted = true;
				d.#reason = s.#reason;
				deps.push(d);
			}
			s.#dependents = null;
			for (const d of [s, ...deps]) {
				for (const src of d.#sources ?? []) src.#dependents?.delete(d);
				d.#sources = null;
			}
			fire(s, new Event('abort'));
			for (const d of deps) fire(d, new Event('abort'));
		};
		dependentSignal = (signals, r) => {
			for (const s of signals) {
				if (s.#aborted) {
					r.#aborted = true;
					r.#reason = s.#reason;
					return r;
				}
			}
			r.#sources = new Set();
			for (const s of signals) {
				for (const src of s.#sources ?? [s]) {
					r.#sources.add(src);
					(src.#dependents ??= new Set()).add(r);
				}
			}
			return r;
		};
	}
	static abort(reason = undefined) {
		const c = new AbortController();
		c.abort(reason);
		return c.signal;
	}
	static any(signals) {
		needs("'any' on 'AbortSignal'", 1, arguments.length, true);
		return dependentSignal(signalsOf(signals, "'any' on 'AbortSignal'"), new AbortSignal(made));
	}
	static timeout(milliseconds) {
		needs("'timeout' on 'AbortSignal'", 1, arguments.length, true);
		const ms = enforceULL(milliseconds, "Failed to execute 'timeout' on 'AbortSignal': ");
		const s = new AbortSignal(made);
		setTimer(() => signalAbort(s, new DOMException('signal timed out', 'TimeoutError'), fireNative), ms, [], false);
		return s;
	}
}
eventHandlers(AbortSignal.prototype, ['abort']);
let signalClass = AbortSignal;
class AbortController {
	#signal;
	constructor() { this.#signal = new signalClass(made); }
	get signal() { return this.#signal; }
	abort(reason = undefined) { signalAbort(this.#signal, reason); }
}

// ── prioritized task scheduling ─────────────────────────────────────────

// A TaskSignal is an AbortSignal with a priority, which its
// TaskController sets, or which follows that of the TaskSignal
// TaskSignal.any made it with.
const priorities = ['user-blocking', 'user-visible', 'background'];
const taskPriority = (v, pre, member) => {
	const p = String(v);
	if (!priorities.includes(p))
		throw new TypeError(`${pre}${member ? `Failed to read the 'priority' property from '${member}': ` : ''}The provided value '${p}' is not a valid enum value of type TaskPriority.`);
	return p;
};
let setSignalPriority, followPriority;
class TaskSignal extends AbortSignal {
	#priority = 'user-visible';
	#changing = false;
	#followers = null;
	constructor(key) {
		if (key !== made) illegal('TaskSignal');
		super(made);
	}
	get priority() { return this.#priority; }
	static {
		setSignalPriority = (s, p, pre) => {
			if (s.#changing) throw new DOMException(`${pre}Cannot change priority when a prioritychange event is in progress.`, 'NotAllowedError');
			if (s.#priority === p) return;
			s.#changing = true;
			const previousPriority = s.#priority;
			s.#priority = p;
			try {
				fireTrusted(s, new TaskPriorityChangeEvent('prioritychange', { previousPriority }));
				for (const f of s.#followers ?? []) setSignalPriority(f, p, pre);
			} finally {
				s.#changing = false;
			}
		};
		followPriority = (s, src) => {
			if (typeof src === 'string') s.#priority = src;
			else {
				s.#priority = src.#priority;
				(src.#followers ??= new Set()).add(s);
			}
		};
	}
	static any(signals, init = undefined) {
		const op = "'any' on 'TaskSignal'";
		needs(op, 1, arguments.length, true);
		const list = signalsOf(signals, op);
		const p = init == null ? undefined : init.priority;
		const s = new TaskSignal(made);
		if (p instanceof TaskSignal) followPriority(s, p);
		else if (p !== undefined) followPriority(s, taskPriority(p, `Failed to execute ${op}: `, 'TaskSignalAnyInit'));
		return dependentSignal(list, s);
	}
}
eventHandlers(TaskSignal.prototype, ['prioritychange']);
class TaskController extends AbortController {
	constructor(init = undefined) {
		const p = init == null || init.priority === undefined ? 'user-visible' : taskPriority(init.priority, "Failed to construct 'TaskController': ", 'TaskControllerInit');
		signalClass = TaskSignal;
		try {
			super();
		} finally {
			signalClass = AbortSignal;
		}
		followPriority(this.signal, p);
	}
	setPriority(priority) {
		const pre = "Failed to execute 'setPriority' on 'TaskController': ";
		needs("'setPriority' on 'TaskController'", 1, arguments.length, true);
		setSignalPriority(this.signal, taskPriority(priority, pre), pre);
	}
}
class TaskPriorityChangeEvent extends Event {
	#previous;
	constructor(type, init) {
		needs('TaskPriorityChangeEvent', 2, arguments.length);
		const pre = "Failed to construct 'TaskPriorityChangeEvent': ";
		if (init == null || init.previousPriority === undefined)
			throw new TypeError(`${pre}Failed to read the 'previousPriority' property from 'TaskPriorityChangeEventInit': Required member is undefined.`);
		const p = taskPriority(init.previousPriority, pre, 'TaskPriorityChangeEventInit');
		super(type, init);
		this.#previous = p;
	}
	get previousPriority() { return this.#previous; }
}

// The scheduler runs the tasks posted to it, each as a task of its own:
// those of the highest priority first, a continuation of scheduler.yield
// before the tasks of its priority, and those of the same priority in the
// order they were posted, as other tasks are. A task of background
// priority waits for the others' and a timer's posted after it, as
// Chrome runs those when it has nothing else to.
const rank = (p, cont) => (p === 'user-blocking' ? 4 : p === 'user-visible' ? 2 : 0) + (cont ? 1 : 0);
const posted = [];
let running = null; // the priority and signal of the task running, which scheduler.yield inherits
function pumpTasks(foreground) {
	let best = -1, r = -1;
	for (let i = 0; i < posted.length; i++) {
		const k = rank(posted[i].priority(), posted[i].cont);
		if (k > r) [best, r] = [i, k];
	}
	if (best < 0) return;
	if (foreground && r < 2) {
		setTimer(pumpTasks, 1, [false], false);
		return;
	}
	posted.splice(best, 1)[0].run();
}
function postTask(t, delay) {
	const go = () => {
		posted.push(t);
		pumpTasks(rank(t.priority(), t.cont) >= 2);
	};
	if (delay > 0) setTimer(go, delay, [], false);
	else {
		posted.push(t);
		const fg = rank(t.priority(), t.cont) >= 2;
		setTimer(pumpTasks, fg ? 0 : 1, [fg], false);
	}
}
// schedule posts fn to run with the priority of priority, a function, and
// abort with signal, as a continuation if cont, settling the promise it
// returns with what fn returns or throws.
function schedule(fn, priority, signal, delay, cont) {
	return new Promise((resolve, reject) => {
		if (signal?.aborted) {
			reject(signal.reason);
			return;
		}
		const ctx = { priority, signal };
		const t = {
			priority, cont,
			run() {
				running = ctx;
				try {
					resolve(fn());
				} catch (e) {
					reject(e);
				} finally {
					signal?.removeEventListener('abort', onAbort);
				}
				queueMicrotask(() => { if (running === ctx) running = null; });
			},
		};
		const onAbort = () => {
			const i = posted.indexOf(t);
			if (i >= 0) {
				posted.splice(i, 1);
				t.run = () => {};
			}
			reject(signal.reason);
		};
		signal?.addEventListener('abort', onAbort);
		postTask(t, delay);
	});
}
class Scheduler {
	constructor(key) { if (key !== made) illegal('Scheduler'); }
	postTask(callback, options = undefined) {
		const pre = "Failed to execute 'postTask' on 'Scheduler': ";
		try {
			needs("'postTask' on 'Scheduler'", 1, arguments.length, true);
			if (typeof callback !== 'function') throw new TypeError(`${pre}parameter 1 is not of type 'Function'.`);
			let delay = 0, p, signal;
			if (options != null) {
				if (options.delay !== undefined) delay = enforceULL(options.delay, `${pre}Failed to read the 'delay' property from 'SchedulerPostTaskOptions': `);
				if (options.priority !== undefined) p = taskPriority(options.priority, pre, 'SchedulerPostTaskOptions');
				signal = options.signal;
				if (signal !== undefined && !(signal instanceof AbortSignal))
					throw new TypeError(`${pre}Failed to read the 'signal' property from 'SchedulerPostTaskOptions': Failed to convert value to 'AbortSignal'.`);
			}
			const priority = p !== undefined ? () => p : signal instanceof TaskSignal ? () => signal.priority : () => 'user-visible';
			return schedule(() => callback(), priority, signal, delay, false);
		} catch (e) {
			return Promise.reject(e);
		}
	}
	yield() {
		const { priority, signal } = running ?? { priority: () => 'user-visible', signal: undefined };
		return schedule(() => {}, priority, signal, 0, true);
	}
}
const scheduler = new Scheduler(made);
class Scheduling {
	constructor(key) { if (key !== made) illegal('Scheduling'); }
	isInputPending() { return false; }
}
const scheduling = new Scheduling(made);

// StyleSheet and CSSStyleSheet are the sheets of style sheet elements and
// those scripts construct, whose CSSOM web.js gives them. A constructed
// sheet keeps the media and disabled it is given, as Chrome reads them,
// and its document's base URL as it is constructed, which its rules
// resolve against.
class StyleSheet {
	constructor() { if (below(StyleSheet, new.target) === 'StyleSheet') illegal('StyleSheet'); }
	get type() { return 'text/css'; }
}
class CSSStyleSheet extends StyleSheet {
	constructor(options = undefined) {
		super();
		(S.constructedIn ??= new WeakMap()).set(this, document);
		(S.sheetBase ??= new WeakMap()).set(this, document.baseURI);
		if (options === undefined || options === null) return;
		if (typeof options !== 'object' && typeof options !== 'function')
			throw new TypeError("Failed to construct 'CSSStyleSheet': The provided value is not of type 'CSSStyleSheetInit'.");
		const { disabled, media } = options;
		if (disabled) (S.sheetDisabled ??= new WeakMap()).set(this, true);
		if (media !== undefined) (S.sheetMedia ??= new WeakMap()).set(this, String(media));
	}
}

// ── ranges and the selection ────────────────────────────────────────────

const bounds = S.bounds ??= new WeakMap(); // range → { sc, so, ec, eo }, its boundary points
const liveRanges = S.liveRanges ??= new Set(); // WeakRefs of the live ranges scripts made

// A range is live, its boundary points moved as the tree changes, while
// the page's scripts can reach it: one they made or were handed, or the
// selection's. Those made here for an edit are not, as every change of
// the tree walks the live ones until they are collected.
const listing = S.listing ??= new WeakMap(); // live range → its WeakRef in liveRanges
const ownRanges = S.ownRanges ??= new WeakSet(); // ranges made here
const shownRanges = S.shownRanges ??= new WeakSet(); // of those, ones handed to the page's scripts
let unlisted = false;
function newRange() {
	unlisted = true;
	try {
		return new Range();
	} finally {
		unlisted = false;
	}
}
function keepLive(r) {
	if (listing.has(r)) return;
	const w = weak(r);
	listing.set(r, w);
	liveRanges.add(w);
}
function dropLive(r) {
	const w = listing.get(r);
	if (!w) return;
	liveRanges.delete(w);
	listing.delete(r);
}

// setData sets character data n to v, leaving the ranges in it for the
// caller to move.
let quietRanges = false;
function setData(n, v) {
	quietRanges = true;
	try {
		h.setText(n, v);
	} finally {
		quietRanges = false;
	}
}

const isChar = n => { const t = n.nodeType; return t === 3 || t === 4 || t === 7 || t === 8; };

function nodeLength(n) {
	if (n.nodeType === 10) return 0;
	return isChar(n) ? n.data.length : h.children(ref(n), false).length;
}

function indexOf(n) {
	const p = h.parent(ref(n));
	return p ? h.children(p, false).indexOf(ref(n)) : 0;
}

// comparePoints is -1, 0 or 1 as boundary point (an, ao) is before, at or
// after (bn, bo), two points with the same root.
function comparePoints(an, ao, bn, bo) {
	if (an === bn) return ao === bo ? 0 : ao < bo ? -1 : 1;
	if (h.before(ref(bn), ref(an))) return -comparePoints(bn, bo, an, ao);
	if (h.contains(ref(an), ref(bn))) {
		let c = bn;
		while (c.parentNode !== an) c = c.parentNode;
		return indexOf(c) < ao ? 1 : -1;
	}
	return -1;
}

function checkPoint(node, offset) {
	if (!isNode(node)) throw new TypeError("parameter 1 is not of type 'Node'");
	if (node.nodeType === 10) throw new DOMException('The node provided is of type DocumentType', 'InvalidNodeTypeError');
	offset = offset >>> 0;
	if (offset > nodeLength(node)) throw new DOMException('There is no child at offset ' + offset + '.', 'IndexSizeError');
	return offset;
}

function parentOf(node) {
	if (!isNode(node)) throw new TypeError("parameter 1 is not of type 'Node'");
	const p = node.parentNode;
	if (!p) throw new DOMException('the given Node has no parent.', 'InvalidNodeTypeError');
	return p;
}

class AbstractRange {
	constructor() { if (below(AbstractRange, new.target) === 'AbstractRange') illegal('AbstractRange'); }
	get startContainer() { return bounds.get(this).sc; }
	get startOffset() { return bounds.get(this).so; }
	get endContainer() { return bounds.get(this).ec; }
	get endOffset() { return bounds.get(this).eo; }
	get collapsed() {
		const b = bounds.get(this);
		return b.sc === b.ec && b.so === b.eo;
	}
}

class StaticRange extends AbstractRange {
	get [Symbol.toStringTag]() { return 'StaticRange'; }
	constructor(init) {
		needs('StaticRange', 1, arguments.length);
		super();
		if (init == null || typeof init !== 'object') throw new TypeError("Failed to construct 'StaticRange': 1 argument required");
		const { startContainer: sc, startOffset: so, endContainer: ec, endOffset: eo } = init;
		for (const n of [sc, ec]) {
			if (!isNode(n)) throw new TypeError("Failed to construct 'StaticRange': member is not of type 'Node'");
			if (n.nodeType === 10 || n.nodeType === 2) throw new DOMException('The node is of an invalid type', 'InvalidNodeTypeError');
		}
		bounds.set(this, { sc, so: so >>> 0, ec, eo: eo >>> 0 });
	}
}

class Range extends AbstractRange {
	get [Symbol.toStringTag]() { return 'Range'; }
	constructor() {
		super();
		bounds.set(this, { sc: document, so: 0, ec: document, eo: 0 });
		if (unlisted) ownRanges.add(this);
		else keepLive(this);
	}
	get commonAncestorContainer() {
		const b = bounds.get(this);
		let n = b.sc;
		while (!n.contains(b.ec)) n = n.parentNode;
		return n;
	}
	setStart(node, offset) {
		offset = checkPoint(node, offset);
		const b = bounds.get(this);
		if (node.getRootNode() !== b.sc.getRootNode() || comparePoints(node, offset, b.ec, b.eo) > 0) b.ec = node, b.eo = offset;
		b.sc = node, b.so = offset;
		selectionTouched(this);
	}
	setEnd(node, offset) {
		offset = checkPoint(node, offset);
		const b = bounds.get(this);
		if (node.getRootNode() !== b.sc.getRootNode() || comparePoints(node, offset, b.sc, b.so) < 0) b.sc = node, b.so = offset;
		b.ec = node, b.eo = offset;
		selectionTouched(this);
	}
	setStartBefore(node) { this.setStart(parentOf(node), indexOf(node)); }
	setStartAfter(node) { this.setStart(parentOf(node), indexOf(node) + 1); }
	setEndBefore(node) { this.setEnd(parentOf(node), indexOf(node)); }
	setEndAfter(node) { this.setEnd(parentOf(node), indexOf(node) + 1); }
	collapse(toStart = false) {
		const b = bounds.get(this);
		if (toStart) b.ec = b.sc, b.eo = b.so;
		else b.sc = b.ec, b.so = b.eo;
		selectionTouched(this);
	}
	selectNode(node) {
		const p = parentOf(node), i = indexOf(node);
		Object.assign(bounds.get(this), { sc: p, so: i, ec: p, eo: i + 1 });
		selectionTouched(this);
	}
	selectNodeContents(node) {
		checkPoint(node, 0);
		Object.assign(bounds.get(this), { sc: node, so: 0, ec: node, eo: nodeLength(node) });
		selectionTouched(this);
	}
	compareBoundaryPoints(how, source) {
		how = Number(how);
		if (!(how >= 0 && how <= 3) || how !== Math.trunc(how)) throw new DOMException('The comparison method provided must be one of 0, 1, 2 or 3.', 'NotSupportedError');
		if (!(source instanceof Range)) throw new TypeError("Failed to execute 'compareBoundaryPoints' on 'Range': parameter 2 is not of type 'Range'.");
		const a = bounds.get(this), s = bounds.get(source);
		if (a.sc.getRootNode() !== s.sc.getRootNode()) throw new DOMException('The two Ranges are not in the same tree.', 'WrongDocumentError');
		switch (how) {
		case 0: return comparePoints(a.sc, a.so, s.sc, s.so);
		case 1: return comparePoints(a.ec, a.eo, s.sc, s.so);
		case 2: return comparePoints(a.ec, a.eo, s.ec, s.eo);
		default: return comparePoints(a.sc, a.so, s.ec, s.eo);
		}
	}
	comparePoint(node, offset) {
		const b = bounds.get(this);
		if (isNode(node) && node.getRootNode() !== b.sc.getRootNode()) throw new DOMException('The node provided and the Range are not in the same tree.', 'WrongDocumentError');
		offset = checkPoint(node, offset);
		if (comparePoints(node, offset, b.sc, b.so) < 0) return -1;
		return comparePoints(node, offset, b.ec, b.eo) > 0 ? 1 : 0;
	}
	isPointInRange(node, offset) {
		const b = bounds.get(this);
		if (isNode(node) && node.getRootNode() !== b.sc.getRootNode()) return false;
		offset = checkPoint(node, offset);
		return comparePoints(node, offset, b.sc, b.so) >= 0 && comparePoints(node, offset, b.ec, b.eo) <= 0;
	}
	intersectsNode(node) {
		if (!isNode(node)) throw new TypeError("parameter 1 is not of type 'Node'");
		const b = bounds.get(this);
		if (node.getRootNode() !== b.sc.getRootNode()) return false;
		const p = node.parentNode;
		if (!p) return true;
		const i = indexOf(node);
		return comparePoints(p, i, b.ec, b.eo) < 0 && comparePoints(p, i + 1, b.sc, b.so) > 0;
	}
	cloneRange() {
		const r = new Range();
		Object.assign(bounds.get(r), bounds.get(this));
		return r;
	}
	detach() {}
	deleteContents() {
		const b = bounds.get(this);
		if (this.collapsed) return;
		const { sc, so, ec, eo } = b;
		if (sc === ec && isChar(sc)) {
			sc.replaceData(so, eo - so, '');
			Object.assign(b, { ec: sc, eo: so });
			return;
		}
		const gone = [];
		walkContained(b, this.commonAncestorContainer, n => gone.push(n));
		const [nn, no] = afterStart(b);
		if (isChar(sc)) sc.replaceData(so, nodeLength(sc) - so, '');
		for (const n of gone) if (n.parentNode) n.parentNode.removeChild(n);
		if (isChar(ec)) ec.replaceData(0, eo, '');
		Object.assign(b, { sc: nn, so: no, ec: nn, eo: no });
	}
	extractContents() { return carve(this, true); }
	cloneContents() { return carve(this, false); }
	insertNode(node) {
		if (!isNode(node)) throw new TypeError("parameter 1 is not of type 'Node'");
		const b = bounds.get(this);
		const sc = b.sc, t = sc.nodeType;
		if (t === 7 || t === 8 || t === 3 && !sc.parentNode || sc === node)
			throw new DOMException('The node provided cannot be inserted here.', 'HierarchyRequestError');
		let at = t === 3 ? sc : sc.childNodes[b.so] || null;
		const p = at ? at.parentNode : sc;
		if (t === 3) at = sc.splitText(b.so);
		if (node === at) at = at.nextSibling;
		if (node.parentNode) node.parentNode.removeChild(node);
		const off = (at ? indexOf(at) : nodeLength(p)) + (node.nodeType === 11 ? nodeLength(node) : 1);
		p.insertBefore(node, at);
		if (this.collapsed) b.ec = p, b.eo = off;
		selectionTouched(this);
	}
	surroundContents(parent) {
		if (!isNode(parent)) throw new TypeError("parameter 1 is not of type 'Node'");
		const b = bounds.get(this);
		const partial = n => !isChar(n) && n.contains(b.sc) !== n.contains(b.ec);
		for (let n = b.sc; n; n = n.parentNode) if (partial(n)) throw new DOMException("The Range has partially selected a non-Text node.", 'InvalidStateError');
		for (let n = b.ec; n; n = n.parentNode) if (partial(n)) throw new DOMException("The Range has partially selected a non-Text node.", 'InvalidStateError');
		const t = parent.nodeType;
		if (t === 9 || t === 10 || t === 11) throw new DOMException('The node provided is of an invalid type', 'InvalidNodeTypeError');
		const f = this.extractContents();
		if (parent.firstChild) h.setText(ref(parent), '');
		this.insertNode(parent);
		parent.appendChild(f);
		this.selectNode(parent);
	}
	createContextualFragment(html) {
		const b = bounds.get(this);
		let el = b.sc.nodeType === 1 ? b.sc : isChar(b.sc) ? b.sc.parentElement : null;
		if (!el || el.localName === 'html' && el.namespaceURI === 'http://www.w3.org/1999/xhtml') el = null;
		const ctx = el ? document.createElementNS(el.namespaceURI, el.localName) : document.createElement('body');
		call(h.setInnerHTML, ref(ctx), String(html), true);
		const f = document.createDocumentFragment();
		while (ctx.firstChild) f.appendChild(ctx.firstChild);
		return f;
	}
	getClientRects() { return rectList(rangeRects(this)); }
	getBoundingClientRect() {
		const rs = rangeRects(this).filter(r => r.width || r.height);
		if (!rs.length) return new DOMRect();
		let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
		for (const r of rs) {
			x0 = Math.min(x0, r.left); y0 = Math.min(y0, r.top);
			x1 = Math.max(x1, r.right); y1 = Math.max(y1, r.bottom);
		}
		return new DOMRect(x0, y0, x1 - x0, y1 - y0);
	}
	toString() {
		const { sc, so, ec, eo } = bounds.get(this);
		if (sc === ec && sc.nodeType === 3) return sc.data.slice(so, eo);
		let s = sc.nodeType === 3 ? sc.data.slice(so) : '';
		const b = bounds.get(this);
		walkContained(b, this.commonAncestorContainer, n => {
			if (n.nodeType === 3) s += n.data;
			else if (n.nodeType !== 8) for (const t of textsIn(n)) s += t.data;
		});
		if (ec.nodeType === 3) s += ec.data.slice(0, eo);
		return s;
	}
}
for (const o of [Range, Range.prototype])
	def(o, { START_TO_START: 0, START_TO_END: 1, END_TO_END: 2, END_TO_START: 3 });

function contained(b, n) {
	return n.getRootNode() === b.sc.getRootNode() &&
		comparePoints(n, 0, b.sc, b.so) > 0 && comparePoints(n, nodeLength(n), b.ec, b.eo) < 0;
}

// walkContained calls f on each node range b contains whose parent it
// does not, in tree order, under root.
function walkContained(b, root, f) {
	for (let n = root.firstChild; n;) {
		if (contained(b, n)) {
			f(n);
		} else if (n.firstChild) {
			n = n.firstChild;
			continue;
		}
		while (n && !n.nextSibling && n !== root) n = n.parentNode;
		if (!n || n === root) break;
		n = n.nextSibling;
	}
}

function textsIn(n) {
	const out = [];
	for (const k of n.childNodes) {
		if (k.nodeType === 3) out.push(k);
		else if (k.nodeType === 1 || k.nodeType === 11) out.push(...textsIn(k));
	}
	return out;
}

// afterStart is where a range of b's is collapsed to once what it holds
// is taken out: its start, or just after the start's ancestor that does
// not hold its end.
function afterStart(b) {
	if (b.sc.contains(b.ec)) return [b.sc, b.so];
	let n = b.sc;
	while (n.parentNode && !n.parentNode.contains(b.ec)) n = n.parentNode;
	return [n.parentNode, indexOf(n) + 1];
}

// carve is the fragment of what range r holds, taken out of the tree if
// extract is set, cloned if not.
function carve(r, extract) {
	const f = document.createDocumentFragment();
	const b = bounds.get(r);
	if (r.collapsed) return f;
	const { sc, so, ec, eo } = b;
	const piece = (n, from, to) => {
		const c = n.cloneNode(false);
		c.data = n.data.slice(from, to);
		f.appendChild(c);
		if (extract) n.replaceData(from, to - from, '');
	};
	if (sc === ec && isChar(sc)) {
		piece(sc, so, eo);
		return f;
	}
	const common = r.commonAncestorContainer;
	const kids = [...common.childNodes];
	let first = null, last = null;
	if (!sc.contains(ec)) first = kids.find(k => k.contains(sc)) || null;
	if (!ec.contains(sc)) last = kids.findLast(k => k.contains(ec)) || null;
	const inside = kids.filter(k => contained(b, k));
	if (inside.some(k => k.nodeType === 10)) throw new DOMException('A DocumentType is in the range.', 'HierarchyRequestError');
	const [nn, no] = extract ? afterStart(b) : [];
	const sub = (n, s, so2, e, eo2) => {
		const c = n.cloneNode(false);
		f.appendChild(c);
		const q = newRange();
		Object.assign(bounds.get(q), { sc: s, so: so2, ec: e, eo: eo2 });
		c.appendChild(carve(q, extract));
	};
	if (first && isChar(first)) piece(sc, so, nodeLength(sc));
	else if (first) sub(first, sc, so, first, nodeLength(first));
	for (const k of inside) f.appendChild(extract ? k : k.cloneNode(true));
	if (last && isChar(last)) piece(ec, 0, eo);
	else if (last) sub(last, last, 0, ec, eo);
	if (extract) Object.assign(b, { sc: nn, so: no, ec: nn, eo: no });
	return f;
}

// nodeRects is the client rects of node n: its boxes', one for each line
// an inline box or text is on.
function nodeRects(n) {
	return domRects(h.rects(ref(n)));
}

// textRects is the client rects of the characters of text n from offset s
// to e, one for each line they are on.
function textRects(n, s, e) {
	return s === 0 && e === n.data.length ? nodeRects(n) : domRects(h.textRects(ref(n), s, e));
}

function domRects(a) {
	const out = [];
	for (let i = 0; a && i + 3 < a.length; i += 4) out.push(new DOMRect(a[i], a[i + 1], a[i + 2], a[i + 3]));
	return out;
}

function rangeRects(r) {
	const b = bounds.get(r);
	const out = [];
	const text = (t, s = 0, e = t.data.length) => out.push(...textRects(t, s, e));
	if (b.sc === b.ec && isChar(b.sc)) {
		if (b.sc.nodeType === 3) text(b.sc, b.so, b.eo);
		return out;
	}
	if (b.sc.nodeType === 3) text(b.sc, b.so);
	walkContained(b, r.commonAncestorContainer, n => {
		if (n.nodeType === 3) text(n);
		if (n.nodeType !== 1) return;
		out.push(...n.getClientRects());
		for (const t of textsIn(n)) out.push(...nodeRects(t));
	});
	if (b.ec.nodeType === 3 && b.ec !== b.sc) text(b.ec, 0, b.eo);
	return out;
}

// eachBoundary calls f on each boundary point of the live ranges, which
// returns the point to move it to, or nothing to leave it; a move of the
// selection's is a change selectionchange is for if loud, as for a change
// of text, and not as for nodes the tree gains or loses.
function eachBoundary(f, loud = false) {
	let moved = false;
	for (const w of liveRanges) {
		const r = deref(w);
		if (!r) {
			liveRanges.delete(w);
			continue;
		}
		const b = bounds.get(r);
		const s = f(b.sc, b.so), e = f(b.ec, b.eo);
		if (s) b.sc = s[0], b.so = s[1];
		if (e) b.ec = e[0], b.eo = e[1];
		moved ||= (s || e) && r === selection.range;
	}
	if (!moved) return;
	syncSelection();
	selectionNoted(!loud);
}

// dataReplaced moves the live ranges' boundary points in character data
// n past the count characters at offset that len took the place of.
function dataReplaced(n, offset, count, len) {
	if (!liveRanges.size) return;
	eachBoundary((c, o) => {
		if (c !== n || o <= offset) return;
		return [c, o <= offset + count ? offset : o + len - count];
	}, true);
}

// What moves the live ranges as the tree changes.
{
	const { insert, remove, replace, setText, setInnerHTML } = h;
	const kids = r => h.children(r, false);
	// removing moves the boundary points in child c of p, at index i, as c
	// leaves.
	const removing = (p, c, i) => eachBoundary((n, o) => {
		const r = ref(n);
		if (h.contains(c, r)) return [wrap(p), i];
		if (r === p && o > i) return [n, o - 1];
	});
	// leaving moves those in what c is now in as it leaves it.
	const leaving = c => {
		if (h.type(c) === 11) {
			emptied(c);
			return;
		}
		const p = h.parent(c);
		if (p) removing(p, c, kids(p).indexOf(c));
	};
	const emptied = (p, loud) => eachBoundary((n, o) => {
		const r = ref(n);
		if (r === p ? o > 0 : h.contains(p, r)) return [wrap(p), 0];
	}, loud);
	const added = (p, i, count) => eachBoundary((n, o) => {
		if (ref(n) === p && o > i) return [n, o + count];
	});
	Object.assign(h, {
		insert(p, c, before) {
			if (!liveRanges.size) return insert(p, c, before);
			const count = h.type(c) === 11 ? kids(c).length : 1;
			leaving(c);
			const i = before ? kids(p).filter(k => k !== c).indexOf(before) : kids(p).filter(k => k !== c).length;
			insert(p, c, before);
			added(p, i, count);
		},
		remove(p, c) {
			if (!liveRanges.size) return remove(p, c);
			const i = kids(p).indexOf(c);
			remove(p, c);
			if (i >= 0) removing(p, c, i);
		},
		replace(p, c, old) {
			if (!liveRanges.size || c === old) return replace(p, c, old);
			const count = h.type(c) === 11 ? kids(c).length : 1;
			leaving(c);
			const i = kids(p).filter(k => k !== c).indexOf(old);
			replace(p, c, old);
			if (i >= 0) {
				removing(p, old, i);
				added(p, i, count);
			}
		},
		// The children go before the new content comes, moving the
		// boundary points in them to the start; in text, a change of it.
		setText(n, v) {
			if (liveRanges.size && !quietRanges) emptied(n, h.type(n) === 3 || h.type(n) === 8);
			setText(n, v);
		},
		setInnerHTML(n, v, run, shadows) {
			const t = h.local(n) === 'template' && h.ns(n) === 'http://www.w3.org/1999/xhtml' ? h.content(n) : n;
			if (liveRanges.size) emptied(t);
			setInnerHTML(n, v, run, shadows);
		},
	});
}

// The selection is one range at most, which the page paints.
// recording is the step of the history of edits being made, and
// openTyping the step typing goes on in, while it is open: a change of
// the selection but by an edit closes it, as Chrome closes typing.
let recording = null, openTyping = null;

// selection is the document's selection: its range, which way it was
// made, and the text field it is in, if it is one's, a caret before it.
const selection = {
	r: null, f: true, fld: null,
	get range() { return this.r; },
	set range(r) { this.set(r, this.f, null); },
	get forward() { return this.f; },
	set forward(v) {
		this.f = v;
		selectionNoted();
	},
	get field() { return this.fld; },
	set(r, forward, field) {
		const old = this.r, was = this.fld;
		if (r) keepLive(r);
		this.r = r, this.f = forward, this.fld = field;
		if (was !== field) {
			if (was) h.selectionAway(ref(was), true);
			if (field) h.selectionAway(ref(field), false);
		}
		if (old && old !== r && ownRanges.has(old) && !shownRanges.has(old)) dropLive(old);
		if (!recording) openTyping = null;
		syncSelection();
		selectionNoted();
	},
};

// seen is the selection as selectionchange last had it: its boundary
// points, its way and its text field.
let seen = [null, 0, null, 0, true, null];

// selectionNoted queues selectionchange, at the selection's text field if
// it is one's, else at the document, if the selection changed since it
// last did, as Chrome does, which queues one for all the changes until it
// fires; quiet, it takes the selection as it is with none, as Chrome
// moves it for nodes that leave the tree.
function selectionNoted(quiet = false) {
	const r = selection.r;
	const now = r ? [r.startContainer, r.startOffset, r.endContainer, r.endOffset, r.collapsed || selection.f, selection.fld] : [null, 0, null, 0, true, null];
	if (now.every((v, i) => v === seen[i])) return;
	seen = now;
	if (!quiet) h.selectionChanged(ref(selection.fld ?? document));
}

// fieldSelected has the document's selection be text field f's, as
// Chrome's is once f is focused or its selection set while it is: a caret
// before f, or the shadow host it is in, whose type and text are those of
// f's selection.
function fieldSelected(f) {
	let n = f;
	for (let root = n.getRootNode(); root instanceof ShadowRoot; root = n.getRootNode()) n = root.host;
	if (!n.parentNode || n.getRootNode() !== document) return;
	const r = newRange();
	r.setStart(n.parentNode, indexOf(n));
	selection.set(r, true, f);
}
const focused = el => el.getRootNode().activeElement === el;

// selectionTouched paints the selection again if range r is its range.
function selectionTouched(r) {
	if (r !== selection.range) return;
	syncSelection();
	selectionNoted();
}

// syncSelection has the page paint the selection as it is once the job
// changing it ends.
let selectionQueued = false;
function syncSelection() {
	if (selectionQueued) return;
	selectionQueued = true;
	queueMicrotask(() => {
		selectionQueued = false;
		paintSelection();
	});
}

// paintSelection tells the page the selection to paint: its range and,
// collapsed in editable content, where its caret is drawn: in the text
// or before the <br> at its visible position, on the line before a wrap
// there when the last move by lines left it there.
function paintSelection() {
	const r = selection.range;
	if (!r) return h.paintSelection(0);
	let caret = null, up = false;
	if (r.collapsed && editingHost(r.startContainer)) {
		let at = [r.startContainer, r.startOffset];
		up = !!lineNav?.up && lineNav.n === at[0] && lineNav.o === at[1];
		if (!up) at = visiblePos(...at) ?? at;
		// An empty host is a line tall, which layout draws the caret on.
		caret = leafPos(...at) ?? (at[0].nodeType === 1 && !at[0].firstChild ? [at[0], 0] : null);
	}
	const last = r.collapsed ? null : lastShown(r);
	h.paintSelection(ref(r.startContainer), r.startOffset, ref(r.endContainer), r.endOffset, caret ? ref(caret[0]) : 0, caret ? caret[1] : 0, up, last ? ref(last) : 0);
}

// lastShown is the last text with a character selected that shows, <br>
// or atom that range r has, past which Chrome paints no line's end
// selected; or null.
function lastShown(r) {
	const sc = r.startContainer, so = r.startOffset, ec = r.endContainer, eo = r.endOffset;
	const lastIn = n => {
		while (n.lastChild) n = n.lastChild;
		return n;
	};
	const before = n => n.previousSibling ? lastIn(n.previousSibling) : n.parentNode;
	let n = ec.nodeType === 1 || ec.nodeType === 9 || ec.nodeType === 11 ? eo > 0 ? lastIn(ec.childNodes[eo - 1]) : before(ec) : ec;
	for (; n && r.intersectsNode(n); n = before(n)) {
		if (n.nodeType === 3) {
			if ((n === sc ? so : 0) < (n === ec ? eo : n.data.length) && rendered(n)) return n;
		} else if (n.nodeType === 1 && (isBr(n) || isAtom(n)) && rendered(n)) return n;
	}
	return null;
}
class Selection {
	get [Symbol.toStringTag]() { return 'Selection'; }
	constructor() { illegal('Selection'); }
	get rangeCount() { return selection.range ? 1 : 0; }
	get anchorNode() { const r = selection.range; return r ? selection.forward ? r.startContainer : r.endContainer : null; }
	get anchorOffset() { const r = selection.range; return r ? selection.forward ? r.startOffset : r.endOffset : 0; }
	get focusNode() { const r = selection.range; return r ? selection.forward ? r.endContainer : r.startContainer : null; }
	get focusOffset() { const r = selection.range; return r ? selection.forward ? r.endOffset : r.startOffset : 0; }
	get isCollapsed() { return !selection.range || selection.range.collapsed; }
	get type() {
		const f = selection.field;
		if (f) return f.selectionStart === f.selectionEnd ? 'Caret' : 'Range';
		return !selection.range ? 'None' : selection.range.collapsed ? 'Caret' : 'Range';
	}
	get direction() { return !selection.range || selection.range.collapsed ? 'none' : selection.forward ? 'forward' : 'backward'; }
	getRangeAt(i) {
		if ((i >>> 0) !== 0 || !selection.range) throw new DOMException('The index provided (' + i + ') is greater than or equal to the maximum bound (' + this.rangeCount + ').', 'IndexSizeError');
		shownRanges.add(selection.range);
		return selection.range;
	}
	addRange(r) {
		if (!(r instanceof Range)) throw new TypeError("Failed to execute 'addRange' on 'Selection': parameter 1 is not of type 'Range'.");
		if (selection.range || r.startContainer.getRootNode() !== document) return;
		selection.range = r, selection.forward = true;
		selectionMoved();
	}
	removeRange(r) {
		if (r !== selection.range) throw new DOMException('The given range isn\'t in document.', 'NotFoundError');
		selection.range = null;
	}
	removeAllRanges() { selection.range = null; }
	empty() { selection.range = null; }
	collapse(node, offset = 0) {
		if (node == null) {
			selection.range = null;
			return;
		}
		const r = newRange();
		r.setStart(node, offset);
		if (node.getRootNode() !== document) return;
		selection.range = r, selection.forward = true;
		selectionMoved();
	}
	setPosition(node, offset = undefined) { this.collapse(node, offset); }
	collapseToStart() {
		const r = this.getRangeAt(0).cloneRange();
		r.collapse(true);
		selection.range = r;
		selectionMoved();
	}
	collapseToEnd() {
		const r = this.getRangeAt(0).cloneRange();
		r.collapse(false);
		selection.range = r;
		selectionMoved();
	}
	extend(node, offset = 0) {
		const old = selection.range;
		if (!old) throw new DOMException('This Selection object doesn\'t have any Ranges.', 'InvalidStateError');
		if (node.getRootNode() !== document) return;
		offset = checkPoint(node, offset);
		const an = this.anchorNode, ao = this.anchorOffset;
		const r = newRange();
		if (comparePoints(an, ao, node, offset) <= 0) {
			r.setStart(an, ao);
			r.setEnd(node, offset);
			selection.forward = true;
		} else {
			r.setStart(node, offset);
			r.setEnd(an, ao);
			selection.forward = false;
		}
		selection.range = r;
		selectionMoved();
	}
	setBaseAndExtent(an, ao, fn, fo) {
		ao = checkPoint(an, ao);
		fo = checkPoint(fn, fo);
		if (an.getRootNode() !== document || fn.getRootNode() !== document) return;
		const r = newRange();
		const forward = comparePoints(an, ao, fn, fo) <= 0;
		r.setStart(forward ? an : fn, forward ? ao : fo);
		r.setEnd(forward ? fn : an, forward ? fo : ao);
		selection.range = r, selection.forward = forward;
		selectionMoved();
	}
	selectAllChildren(node) {
		if (node.nodeType === 10) throw new DOMException('The node provided is of type DocumentType', 'InvalidNodeTypeError');
		if (node.getRootNode() !== document) return;
		const r = newRange();
		r.selectNodeContents(node);
		selection.range = r, selection.forward = true;
		selectionMoved();
	}
	deleteFromDocument() { if (selection.range) selection.range.deleteContents(); }
	containsNode(node, partial = false) {
		const r = selection.range;
		if (!r || node.getRootNode() !== r.startContainer.getRootNode()) return false;
		if (partial) return r.intersectsNode(node);
		return r.comparePoint(node, 0) >= 0 && r.comparePoint(node, nodeLength(node)) <= 0;
	}
	modify() {}
	getComposedRanges() {
		const r = selection.range;
		return r ? [new StaticRange({ startContainer: r.startContainer, startOffset: r.startOffset, endContainer: r.endContainer, endOffset: r.endOffset })] : [];
	}
	toString() {
		const f = selection.field;
		if (f) return f.value.slice(f.selectionStart, f.selectionEnd);
		const r = selection.range;
		if (!r || r.collapsed) return '';
		const [a, b] = textEnds(r);
		return h.plainText(ref(a[0]), a[1], ref(b[0]), b[1]);
	}
}
const theSelection = Object.create(Selection.prototype);

// Editing is what the user's keys and document.execCommand do to content a
// contenteditable attribute makes editable, at the selection, as Chrome
// does it, as far as it goes here: text, paragraphs and line breaks,
// deleting, selecting and moving the caret, with no formatting and no
// undo. An empty line keeps a placeholder, as in Chrome: a <br>, or in a
// host that takes plain text, a last line break of its own.

// editKeyword is what element el's contenteditable attribute makes of its
// content: 'true', 'plaintext-only', 'false', or '' to inherit.
function editKeyword(el) {
	const v = el.getAttribute('contenteditable');
	if (v === null) return '';
	const k = v.trim().toLowerCase();
	return k === '' ? 'true' : k === 'true' || k === 'false' || k === 'plaintext-only' ? k : '';
}

// designOn is whether the document is in design mode, all of its content
// editable.
let designOn = false;

// isEditable reports whether element el's content is editable.
function isEditable(el) {
	for (let e = el; e?.nodeType === 1; e = e.parentNode) {
		const k = editKeyword(e);
		if (k) return k !== 'false';
	}
	return designOn && el?.ownerDocument === document && el.getRootNode({ composed: true }) === document;
}

// editingHost is the element whose editable content n is in, the farthest
// up so editable but no farther than the body, if n is in such content of
// the document.
function editingHost(n) {
	let e = n?.nodeType === 1 ? n : n?.parentNode;
	if (e?.nodeType !== 1 || e.ownerDocument !== document || !isEditable(e)) return null;
	for (let p = e.parentNode; e !== document.body && p?.nodeType === 1 && isEditable(p); p = p.parentNode) e = p;
	return e;
}

// isBlock reports whether n is a block, as Chrome edits: an element whose
// box is block-level, or out of the page, one HTML makes a block.
const blockTags = new Set(('address article aside blockquote body caption center dd details dialog dir div dl dt fieldset figcaption ' +
	'figure footer form h1 h2 h3 h4 h5 h6 header hgroup hr html legend li listing main menu nav ol p plaintext pre search section ' +
	'summary table tbody td tfoot th thead tr ul xmp').split(' '));
const atomTags = new Set('br img input textarea select button hr video audio canvas iframe embed object svg math meter progress'.split(' '));
const isBlock = n => {
	if (n?.nodeType !== 1) return false;
	const b = h.boxLevel(ref(n));
	return b < 0 ? blockTags.has(n.localName) : b === 2;
};
const isAtom = n => n?.nodeType === 1 && atomTags.has(n.localName);
// hidden reports whether n is an element that is not rendered, which the
// caret steps over.
const hidden = n => n.nodeType === 1 && h.boxLevel(ref(n)) === 0;
const isBr = n => n?.nodeType === 1 && n.localName === 'br';

// plainEdit is set while a host that takes plain text is edited, whose
// line breaks are characters.
let plainEdit = false;

// keepsSpaces reports whether the text of element el keeps its spaces, and
// keepsBreaks its line breaks, by its white-space.
function whiteSpace(el) {
	if (el?.nodeType !== 1) return 'normal';
	return g.getComputedStyle(el).whiteSpace;
}
const keepsSpaces = el => /^(pre|pre-wrap|break-spaces)$/.test(whiteSpace(el));
const keepsBreaks = el => /^(pre|pre-wrap|pre-line|break-spaces)$/.test(whiteSpace(el));

// shows reports whether node n has something a caret goes by: text that
// is not only spaces that collapse away, a line break, or an image or
// another element of no editable content of its own.
function shows(n) {
	if (n.nodeType === 3) return n.data.length > 0 && (plainEdit || /[^ \t\n\r\f]/.test(n.data) || keepsSpaces(n.parentNode));
	if (n.nodeType !== 1 && n.nodeType !== 11 || n.nodeType === 1 && h.boxLevel(ref(n)) === 0) return false;
	if (isAtom(n)) return true;
	for (let c = n.firstChild; c; c = c.nextSibling) if (shows(c)) return true;
	return false;
}

// isStop reports whether n is an inline block with a size and nothing in
// it that shows, which Chrome has a place for the caret in, apart from
// those before and after it: the caret steps into it rather than past it
// as past an inline element's edge.
function isStop(n) {
	if (n?.nodeType !== 1 || isAtom(n) || shows(n) || h.boxLevel(ref(n)) !== 1) return false;
	if (!/^inline-(block|flex|grid)$/.test(g.getComputedStyle(n).display)) return false;
	const r = n.getBoundingClientRect();
	return r.width > 0 && r.height > 0;
}

// showsBetween reports whether something shows between boundary points
// (an, ao) and (bn, bo).
function showsBetween(an, ao, bn, bo) {
	const r = newRange();
	r.setStart(an, ao);
	r.setEnd(bn, bo);
	return shows(r.cloneContents());
}

// firstPos and lastPos are the first and last places for the caret in n,
// down in what it holds.
function firstPos(n) {
	for (;;) {
		const c = n.firstChild;
		if (!c) return [n, 0];
		if (c.nodeType === 3) return [c, 0];
		if (c.nodeType !== 1 || isAtom(c)) return [n, 0];
		n = c;
	}
}
function lastPos(n) {
	for (;;) {
		const c = n.lastChild;
		if (!c) return [n, 0];
		if (c.nodeType === 3) return [c, c.data.length];
		if (c.nodeType !== 1 || isAtom(c)) return [n, n.childNodes.length];
		n = c;
	}
}

// downPos and upPos are boundary point (n, o) moved down into the node
// after it and before it, as far as text or an atom.
function downPos(n, o) {
	while (n.nodeType === 1 && o < n.childNodes.length) {
		const c = n.childNodes[o];
		if (c.nodeType === 3) return [c, 0];
		if (c.nodeType !== 1 || isAtom(c) || hidden(c) || !c.firstChild && isStop(c)) break;
		n = c, o = 0;
	}
	return [n, o];
}
function upPos(n, o) {
	while (n.nodeType === 1 && o > 0) {
		const c = n.childNodes[o - 1];
		if (c.nodeType === 3) return [c, c.data.length];
		if (c.nodeType !== 1 || isAtom(c) || hidden(c) || !c.firstChild && isStop(c)) break;
		n = c, o = c.childNodes.length;
	}
	return [n, o];
}

// blockOf is the block n is in, in host, or host.
function blockOf(n, host) {
	let e = n.nodeType === 1 ? n : n.parentNode;
	while (e !== host && !isBlock(e)) e = e.parentNode;
	return e;
}

// topIn is the child of b that n is in, or is.
function topIn(n, b) {
	while (n.parentNode !== b) n = n.parentNode;
	return n;
}

const caret = () => [selection.range.startContainer, selection.range.startOffset];
function setCaret(n, o) {
	const r = newRange();
	r.setStart(n, o);
	selection.range = r, selection.forward = true;
}
// caretBefore puts the caret right before node n: at the end of the text
// before it, if any.
function caretBefore(n) {
	const p = n.previousSibling;
	if (p?.nodeType === 3) setCaret(p, p.data.length);
	else setCaret(n.parentNode, indexOf(n));
}

// placeholder is what keeps an empty block open.
const placeholder = () => document.createElement('br');

// isPlaceholder reports whether n keeps an empty line open: a <br>
// alone on its line, or a host's last line break that ends a line break.
function isPlaceholder(n) {
	const after = s => { for (; s; s = s.nextSibling) if (shows(s)) return s; return null; };
	const before = s => { for (; s; s = s.previousSibling) if (shows(s)) return s; return null; };
	if (isBr(n)) {
		const p = before(n.previousSibling), q = after(n.nextSibling);
		return (!p || isBr(p) || isBlock(p)) && (!q || isBlock(q));
	}
	if (n.nodeType === 3 && n.data === '\n' && plainEdit) {
		const p = n.previousSibling;
		return !after(n.nextSibling) && p?.nodeType === 3 && p.data.endsWith('\n');
	}
	return false;
}

// tidy removes from block b the empty text and inline elements an edit
// left in it, then if nothing in it shows, puts a placeholder in it.
function tidy(b) {
	const sweep = n => {
		for (let c = n.firstChild; c;) {
			const next = c.nextSibling;
			if (c.nodeType === 3 && !c.data.length) c.remove();
			else if (c.nodeType === 1 && !isAtom(c) && !isBlock(c)) {
				sweep(c);
				if (!c.firstChild && !isStop(c)) c.remove();
			}
			c = next;
		}
	};
	sweep(b);
	if (!shows(b) && ![...b.querySelectorAll('*')].some(isStop)) b.replaceChildren(placeholder());
}

// rebalance has the run of spaces around offset in text node t alternate
// between spaces and no-break spaces, with no-break spaces at its ends if
// they are the text's, so that none collapses away, as Chrome's
// RebalanceWhitespaceAt does where white-space collapses.
function rebalance(t, offset) {
	if (plainEdit || t?.nodeType !== 3 || !t.data.length || keepsSpaces(t.parentNode)) return;
	const s = t.data;
	const ws = c => c === ' ' || c === ' ' || c === '\n' || c === '\t';
	if (!ws(s[offset]) && !ws(s[offset - 1])) return;
	const breaks = !keepsBreaks(t.parentNode);
	const run = c => c === '\n' ? breaks : ws(c);
	let up = offset, down = offset;
	while (up > 0 && run(s[up - 1])) up--;
	while (down < s.length && run(s[down])) down++;
	if (up === down) return;
	const nx = t.nextSibling;
	const textAfter = nx?.nodeType === 3 && nx.data.length > 0 && !ws(nx.data[0]);
	const end = down === s.length && !textAfter;
	let out = '', prev = '';
	for (let i = up; i < down; i++) {
		let c;
		if (i === up && up === 0 || i + 1 === down && end || prev === ' ') c = ' ';
		else if (prev === ' ') c = ' ';
		else c = i + 1 < down && ws(s[i + 1]) ? ' ' : ' ';
		out += c, prev = c;
	}
	if (out === s.slice(up, down)) return;
	const [cn, co] = caret();
	t.replaceData(up, down - up, out);
	setCaret(cn, co);
}
const rebalanceCaret = () => { const [n, o] = caret(); if (n.nodeType === 3) rebalance(n, o); };

// lineOf is the first and last nodes of the line of block b that boundary
// point (n, o) is on, of b's children, with the <br> that ends it, if any.
function lineOf(n, o, b) {
	let at, before;
	if (n === b) at = b.childNodes[o] ?? null, before = b.childNodes[o - 1] ?? null;
	else at = before = topIn(n, b);
	const inLine = c => c && !isBlock(c) && !isBr(c);
	let first = inLine(before) ? before : null, last = inLine(at) ? at : null;
	while (inLine(first?.previousSibling)) first = first.previousSibling;
	while (inLine(last?.nextSibling)) last = last.nextSibling;
	const end = last ? last.nextSibling : at;
	return { first: first ?? (inLine(at) ? at : null), last: last ?? (inLine(before) ? before : null), br: isBr(end) ? end : null };
}

// moveLine moves the nodes of the line that starts at node from to before
// node ref in parent, dropping the <br> that ends it, its first text
// joining text it lands after, and reports whether it moved any.
function moveLine(from, parent, ref) {
	const nodes = [];
	for (let c = from; c && !isBlock(c);) {
		const next = c.nextSibling;
		if (isBr(c)) {
			c.remove();
			break;
		}
		nodes.push(c);
		c = next;
	}
	for (const c of nodes) parent.insertBefore(c, ref);
	const t = nodes[0], prev = t?.previousSibling;
	if (t?.nodeType === 3 && prev?.nodeType === 3) {
		prev.appendData(t.data);
		t.remove();
	}
	return nodes.length > 0;
}

// lastBlock is the last block down in block b, where its last line is.
function lastBlock(b) {
	for (let c = b.lastChild; c; c = b.lastChild) {
		while (c && !shows(c)) c = c.previousSibling;
		if (!isBlock(c)) return b;
		b = c;
	}
	return b;
}

// joinInto moves the first line of block b to the end of block p,
// leaving the caret where they meet.
function joinInto(b, p) {
	p = lastBlock(p);
	const last = p.lastChild;
	if (last && isPlaceholder(last)) last.remove();
	const [n, o] = lastPos(p);
	moveLine(b.firstChild, p, null);
	setCaret(n, o);
	if (!shows(b)) b.remove();
}

// deleteSelected deletes what is selected in host, joining the lines it
// ends on, as Chrome does, reporting whether it deleted something.
function deleteSelected(host) {
	const r = selection.range;
	let [sn, so] = downPos(r.startContainer, r.startOffset), [en, eo] = upPos(r.endContainer, r.endOffset);
	if (comparePoints(sn, so, en, eo) >= 0) {
		setCaret(r.startContainer, r.startOffset);
		return false;
	}
	// What starts at the start of an inline element goes from the end of
	// the text before it on its line, the element with it, as Chrome
	// deletes.
	const before = sn.nodeType === 3 && so === 0 && lineLeaf(sn, true);
	if (before?.nodeType === 3) sn = before, so = before.data.length;
	const sb = blockOf(sn, host), eb = blockOf(en, host);
	const d = newRange();
	d.setStart(sn, so);
	d.setEnd(en, eo);
	d.deleteContents();
	if (sn.isConnected) setCaret(sn, Math.min(so, nodeLength(sn)));
	else setCaret(d.startContainer, d.startOffset);
	if (sb !== eb) {
		const from = eb !== host ? eb.isConnected && eb.firstChild : sb.isConnected && topIn(sb, host).nextSibling;
		const [n, o] = caret();
		if (from) {
			if (n.nodeType === 3) moveLine(from, n.parentNode, n.nextSibling);
			else moveLine(from, n, n.childNodes[o] ?? null);
		}
		if (eb !== host && eb.isConnected && !shows(eb)) eb.remove();
	}
	tidy(blockOf(caret()[0], host));
	const [cn, co] = caret();
	if (cn.nodeType === 1) setCaret(...inText(cn, co));
	rebalanceCaret();
	return true;
}

// inText is boundary point (n, o) in the text next to it in the same line,
// the text before it if any, as Chrome's canonical positions are, or (n,
// o).
function inText(n, o) {
	const walk = (n, o, up) => {
		for (;;) {
			const c = n.childNodes[up ? o - 1 : o];
			if (!c) return null;
			if (c.nodeType === 3) return c.data.length ? [c, up ? c.data.length : 0] : null;
			if (c.nodeType !== 1 || isAtom(c) || isBlock(c)) return null;
			n = c, o = up ? c.childNodes.length : 0;
		}
	};
	return walk(n, o, true) ?? walk(n, o, false) ?? [n, o];
}

const collapsed = () => selection.range.collapsed;

// insertText puts text in place of the selection in host.
function insertText(host, text) {
	if (!collapsed()) deleteSelected(host);
	const ty = typingAt();
	let [n, o] = caret();
	// Text goes in at the leftmost place the caret shows at, as Blink
	// inserts at the most backward caret position: at the end of the text
	// before, past what does not show, rather than at the start of a text
	// or in an empty one.
	if (n.nodeType === 3 && !plainEdit) {
		if (!n.data.length) {
			const at = visiblePos(n, o);
			if (at?.[0].nodeType === 3) [n, o] = at;
		}
		if (o === 0) {
			const back = besideBefore(n, 0, blockAround(n), host);
			if (back?.[0].nodeType === 3) [n, o] = back;
		}
	}
	if (n.nodeType === 1) {
		const before = n.childNodes[o - 1], at = n.childNodes[o];
		if (at && isPlaceholder(at)) {
			const t = document.createTextNode('');
			at.replaceWith(t);
			n = t, o = 0;
		} else if (before?.nodeType === 3) n = before, o = before.data.length;
		else if (at?.nodeType === 3) n = at, o = 0;
		else {
			const t = document.createTextNode('');
			n.insertBefore(t, at ?? null);
			n = t, o = 0;
		}
	} else if (isPlaceholder(n)) {
		n.data = '';
		o = 0;
	}
	o = dropCollapsed(n, o, blockOf(n, host));
	[n, o] = outOfLink(n, o, host);
	n.insertData(o, text);
	setCaret(n, o + text.length);
	rebalance(n, o + text.length);
	if (/[^ \t\n ]/.test(text)) {
		rebalance(n, o);
		setCaret(n, o + text.length);
	}
	if (ty) styleTyped(host, ty, n, o, o + text.length);
	return true;
}

// dropCollapsed removes from text t the white space around offset o that
// collapses away, as Blink deletes insignificant text where it inserts:
// a run's at the start or end of its line, or after its first space,
// which shows. It returns o where it lands.
function dropCollapsed(t, o, b) {
	if (plainEdit || keepsSpaces(t.parentNode)) return o;
	const s = t.data, br = keepsBreaks(t.parentNode);
	const ws = c => c === ' ' || c === '\t' || c === '\r' || c === '\f' || c === '\n' && !br;
	let up = o, down = o;
	while (up > 0 && ws(s[up - 1])) up--;
	while (down < s.length && ws(s[down])) down++;
	if (up === down) return o;
	const inLine = c => !!c && !isBlock(c) && !isBr(c);
	const prev = up > 0 ? null : leafBefore(t, 0, b), next = down < s.length ? null : leafAfter(t, s.length, b);
	const before = up > 0 || inLine(prev) && !(prev.nodeType === 3 && ws(prev.data.at(-1)));
	const after = down < s.length || inLine(next);
	const from = before && after ? up + 1 : up;
	if (from >= down || o < from) return o;
	t.deleteData(from, down - from);
	return from;
}

// outOfLink is boundary point (n, o) in text n moved out of the link it is
// at the start or end of, to a new text node before or after it, as Blink
// inserts text outside a link at its edge; or (n, o).
function outOfLink(n, o, host) {
	const a = n.parentNode;
	if (a?.localName !== 'a' || a.namespaceURI !== xhtml || !a.hasAttribute('href') || isBlock(a) || a === host || !host.contains(a)) return [n, o];
	const atEnd = !showsBetween(n, o, a, a.childNodes.length), atStart = !showsBetween(a, 0, n, o);
	if (atEnd === atStart) return [n, o];
	const t = document.createTextNode('');
	if (atEnd) a.after(t);
	else a.before(t);
	return [t, 0];
}

// insertAt puts node c at boundary point (n, o), splitting text there.
function insertAt(c, n, o) {
	if (n.nodeType !== 3) n.insertBefore(c, n.childNodes[o] ?? null);
	else if (o === 0) n.before(c);
	else if (o === n.data.length) n.after(c);
	else n.splitText(o).before(c);
}

// insertLineBreak puts a line break in place of the selection in host: a
// <br>, or a line break character where it takes plain text, with a
// placeholder after it if it ends its block.
function insertLineBreak(host) {
	if (!collapsed()) deleteSelected(host);
	const [n, o] = caret();
	const b = blockOf(n, host);
	const br = plainEdit ? document.createTextNode('\n') : document.createElement('br');
	insertAt(br, n, o);
	if (!showsBetween(br.parentNode, indexOf(br) + 1, b, b.childNodes.length)) {
		const ph = plainEdit ? document.createTextNode('\n') : document.createElement('br');
		br.after(ph);
		if (plainEdit) setCaret(ph, 0);
		else setCaret(br.parentNode, indexOf(br) + 1);
		return true;
	}
	const next = br.nextSibling;
	if (next?.nodeType === 3) setCaret(next, 0);
	else setCaret(br.parentNode, indexOf(br) + 1);
	return true;
}

// insertParagraph ends the paragraph at the selection in host, as Enter
// does: the rest of it goes to a new one after it, a block like its own,
// or a <div> for a line of host's own or after a heading's end; at the
// start of one, an empty one goes before it. A new empty paragraph has
// the inline elements the caret was in, as Blink recreates them.
function insertParagraph(host) {
	if (!collapsed()) deleteSelected(host);
	const [n, o] = caret();
	const b = blockOf(n, host);
	const line = lineOf(n, o, b);
	const start = line.first ? [b, indexOf(line.first)] : [b, n === b ? o : indexOf(topIn(n, b))];
	const end = line.last ? [b, indexOf(line.last) + 1] : start;
	if (b !== host ? endsBlock(n, o, b) : !showsBetween(n, o, b, b.childNodes.length) && !line.br) {
		const leaf = n.nodeType === 3 && o > 0 ? n : leafBefore(n, o, b) ?? (n.nodeType === 1 ? n.childNodes[o] : null) ?? n;
		const nb = b === host || /^h[1-5]$/.test(b.localName) && b.namespaceURI === xhtml ? document.createElement(paragraphTag) : b.cloneNode(false);
		const at = splitClones(nb, leaf, b);
		at.append(placeholder());
		if (b === host) b.append(nb);
		else (nb.localName === 'div' ? equivalentDiv(b, host) : b).after(nb);
		setCaret(at, 0);
		return true;
	}
	if (!showsBetween(start[0], start[1], n, o) && showsBetween(n, o, end[0], end[1])) {
		const leaf = n.nodeType === 3 && o < n.data.length ? n : leafAfter(n, o, b) ?? n;
		const nb = b === host ? document.createElement(paragraphTag) : b.cloneNode(false);
		splitClones(nb, leaf, b).append(placeholder());
		if (b !== host) b.before(nb);
		else {
			b.insertBefore(nb, line.first ?? b.childNodes[start[1]] ?? null);
			if (n === b) setCaret(b, o + 1);
		}
		return true;
	}
	const r = newRange();
	r.setStart(n, o);
	if (b !== host) {
		r.setEnd(b, b.childNodes.length);
		const nb = b.cloneNode(false);
		nb.append(r.extractContents());
		b.after(nb);
		tidy(b);
		tidy(nb);
		setCaret(...visiblePos(...firstPos(nb)) ?? firstPos(nb));
		return true;
	}
	r.setEnd(end[0], end[1]);
	const top = n === b ? null : topIn(n, b);
	const frag = r.extractContents();
	const nd = document.createElement(paragraphTag);
	nd.append(frag);
	if (top?.isConnected) top.after(nd);
	else b.insertBefore(nd, b.childNodes[o] ?? null);
	line.br?.remove();
	tidy(nd);
	for (let c = b.firstChild; c;) {
		const next = c.nextSibling;
		if (c.nodeType === 3 && !c.data.length) c.remove();
		c = next;
	}
	setCaret(...firstPos(nd));
	return true;
}

// endsBlock reports whether nothing shows after boundary point (n, o) in
// block b, but a <br> that ends its last line, as Blink's end of a block.
function endsBlock(n, o, b) {
	if (!showsBetween(n, o, b, b.childNodes.length)) return true;
	if (n.nodeType === 3 && showsBetween(n, o, n, n.data.length)) return false;
	const c = leafAfter(n, o, b);
	return isBr(c) && !showsBetween(c.parentNode, indexOf(c) + 1, b, b.childNodes.length);
}

// splitClones puts in nb, a new block for a paragraph split at the edge
// of block b, clones of the elements between b and leaf, what shows at
// the split, as Blink recreates them: from leaf's parent out, or for a
// leaf in a link, which the split moves out of, from the link's parent's
// parent, their ids left out. It returns the innermost, or nb.
function splitClones(nb, leaf, b) {
	let x = leaf;
	for (let a = leaf; a && a !== b; a = a.parentNode) {
		if (a.nodeType === 1 && a.localName === 'a' && a.namespaceURI === xhtml && a.hasAttribute('href') && !isBlock(a)) x = a.parentNode;
	}
	const chain = [];
	if (x !== b) for (let a = x.parentNode; a && a !== b; a = a.parentNode) chain.push(a);
	let at = nb;
	for (let i = chain.length - 1; i >= 0; i--) {
		const c = chain[i].cloneNode(false);
		c.removeAttribute('id');
		at.append(c);
		at = c;
	}
	return at;
}

// equivalentDiv is the highest div that block b is the last child of, or
// whose last child that is, but for host and divs with attributes, which
// a <div> after b goes after, as Blink keeps divs from nesting.
function equivalentDiv(b, host) {
	let x = b;
	for (let p = x.parentNode; !x.nextSibling && p !== host && p?.localName === 'div' && p.namespaceURI === xhtml && p.parentNode && !p.attributes.length; p = x.parentNode) x = p;
	return x;
}

// pairAt reports whether a surrogate pair starts at i in s.
const pairAt = (s, i) => /[\ud800-\udbff]/.test(s[i] ?? '') && /[\udc00-\udfff]/.test(s[i + 1] ?? '');

// prevOut and nextOut are the nodes before and after x in block b, in tree
// order but for what is in x: x's sibling, or its nearest ancestor's.
function prevOut(x, b) {
	while (x !== b && !x.previousSibling) x = x.parentNode;
	return x === b ? null : x.previousSibling;
}
function nextOut(x, b) {
	while (x !== b && !x.nextSibling) x = x.parentNode;
	return x === b ? null : x.nextSibling;
}

// leafBefore and leafAfter are what shows next to boundary point (n, o)
// in block b, going back or on: text, an atom or a block, or null at the
// edge of b. A text node n is left from its start or its end.
// leafBefore is the leaf that shows before (n, o) in b, a block, an atom,
// an element that is not editable, which is one, or text, adding the
// elements it steps over that are not rendered to skipped, if given.
function leafBefore(n, o, b, skipped) {
	let c = n.nodeType === 1 && o > 0 ? n.childNodes[o - 1] : prevOut(n, b);
	while (c) {
		while (c.nodeType === 1 && !isAtom(c) && !isBlock(c) && c.lastChild && !hidden(c) && isEditable(c)) c = c.lastChild;
		if (hidden(c)) skipped?.push(c);
		else if (isBlock(c) || isAtom(c) || shows(c) || c.nodeType === 1 && c.firstChild && !isEditable(c) || isStop(c)) return c;
		c = prevOut(c, b);
	}
	return null;
}
function leafAfter(n, o, b, skipped) {
	let c = n.nodeType === 1 && o < n.childNodes.length ? n.childNodes[o] : nextOut(n, b);
	while (c) {
		while (c.nodeType === 1 && !isAtom(c) && !isBlock(c) && c.firstChild && !hidden(c) && isEditable(c)) c = c.firstChild;
		if (hidden(c)) skipped?.push(c);
		else if (isBlock(c) || isAtom(c) || shows(c) || c.nodeType === 1 && c.firstChild && !isEditable(c) || isStop(c)) return c;
		c = nextOut(c, b);
	}
	return null;
}

// firstBlock is the first block down in block b, where its first line is.
function firstBlock(b) {
	for (let c = b.firstChild; c; c = b.firstChild) {
		while (c && !shows(c)) c = c.nextSibling;
		if (!isBlock(c)) return b;
		b = c;
	}
	return b;
}

// dropEmpty removes block b and then those it was in, up to but not
// including host, while nothing in them shows.
function dropEmpty(b, host) {
	while (b !== host && b.isConnected && !shows(b)) {
		const p = b.parentNode;
		b.remove();
		b = p;
	}
}

// deleteBackward deletes what is selected in host, or the character
// before the caret, joining its line to the one before at a line's start.
function deleteBackward(host) {
	if (!collapsed()) return deleteSelected(host);
	const [n, o] = upPos(...caret());
	// An inline block's place goes with the block, where Chrome deletes
	// nothing back into it.
	if (isStop(n)) {
		const p = n.parentNode, i = indexOf(n);
		n.remove();
		setCaret(...visiblePos(p, i) ?? [p, i]);
		tidy(blockOf(p, host));
		return true;
	}
	const b = blockOf(n, host), skipped = [];
	const c = n.nodeType === 3 && o > 0 ? n : leafBefore(n, o, b, skipped);
	if (isStop(c)) return false;
	if (c?.nodeType === 3) {
		const e = c === n ? o : c.data.length, k = e >= 2 && pairAt(c.data, e - 2) ? e - 2 : e - 1;
		c.deleteData(k, e - k);
		// Text the delete empties goes, the caret staying where it was.
		if (c !== n && !c.data.length && n.isConnected) setCaret(n, o);
		else setCaret(c, k);
	} else if (isBlock(c)) {
		// The caret's line joins the last of the block before it.
		const p = lastBlock(c);
		if (p.lastChild && isPlaceholder(p.lastChild)) p.lastChild.remove();
		const [pn, po] = lastPos(p);
		moveLine(lineOf(n, o, b).first, p, null);
		setCaret(pn, po);
	} else if (c) {
		caretBefore(c);
		c.remove();
	} else {
		// At the start of b, its first line joins the line before b.
		if (b === host) return false;
		let prev = b.previousSibling;
		while (prev && !shows(prev)) prev = prev.previousSibling;
		if (isBlock(prev)) joinInto(b, prev);
		else if (prev) {
			const first = b.firstChild, before = b.previousSibling, end = before?.nodeType === 3 ? before.data.length : 0, after = b.nextSibling;
			const moved = moveLine(first, b.parentNode, b);
			if (moved && !first.isConnected) setCaret(before, end);
			else caretBefore(moved ? first : b);
			dropEmpty(b, host);
			// With b gone, a line break keeps what was after it a line of
			// its own.
			if (!b.isConnected && after?.isConnected && !isBlock(after) && !isBr(after) && shows(after)) after.before(document.createElement('br'));
		} else return false;
	}
	// What is not rendered between the caret and what it deletes goes too.
	for (const x of skipped) x.remove();
	tidy(blockOf(caret()[0], host));
	rebalanceCaret();
	return true;
}

// deleteForward deletes what is selected in host, or the character after
// the caret, joining the next line to its own at a line's end.
function deleteForward(host) {
	if (!collapsed()) return deleteSelected(host);
	const [n, o] = downPos(...caret());
	if (isStop(n)) return false;
	const b = blockOf(n, host), skipped = [];
	const c = n.nodeType === 3 && o < n.data.length ? n : leafAfter(n, o, b, skipped);
	if (c?.nodeType === 3) {
		const k = c === n ? o : 0;
		c.deleteData(k, pairAt(c.data, k) ? 2 : 1);
		// The caret stays at the start of what it deleted.
		if (c !== n && n.nodeType === 3) setCaret(n, o);
		else setCaret(c, k);
	} else if (isBlock(c)) {
		// The first line of the block after the caret's line joins it.
		const f = firstBlock(c);
		if (n.nodeType === 3) moveLine(f.firstChild, n.parentNode, n.nextSibling);
		else moveLine(f.firstChild, n, n.childNodes[o] ?? null);
		setCaret(n, o);
		dropEmpty(f, b);
	} else if (c && !isPlaceholder(c)) {
		c.remove();
		setCaret(n, o);
	} else {
		// At the end of b, the line after b joins its last.
		if (b === host) return false;
		let next = b.nextSibling;
		while (next && !shows(next)) next = next.nextSibling;
		if (!next) return false;
		c?.remove();
		for (const x of skipped) x.remove();
		const [cn, co] = lastPos(b);
		if (isBlock(next)) {
			const f = firstBlock(next);
			moveLine(f.firstChild, b, null);
			dropEmpty(f, host);
		} else moveLine(next, b, null);
		setCaret(cn, co);
	}
	// What is not rendered between the caret and what it deletes goes too.
	for (const x of skipped) x.remove();
	tidy(blockOf(caret()[0], host));
	rebalanceCaret();
	return true;
}

// selectStarts fires selectstart at node n, where the user starts to
// select, reporting whether it was not canceled.
function selectStarts(n) {
	return fireTrusted(n, new Event('selectstart', { bubbles: true, cancelable: true }));
}

// userSelectAll selects all of host, or with none of the body, as
// Control+A and the selectAll command do once selectstart, fired there, is
// not canceled.
function userSelectAll(host) {
	const root = host ?? document.body;
	if (root && selectStarts(root)) selectAll(root);
}

// selectAll selects all of host.
function selectAll(host) {
	const [an, ao] = firstPos(host), [fn, fo] = lastPos(host);
	const r = newRange();
	r.setStart(an, ao);
	r.setEnd(fn, fo);
	selection.range = r, selection.forward = true;
}

// stepBack and stepOn are where the caret goes from (n, o) in block b of
// host by a character: within text, past an atom, or over the edge of a
// line or a block, which is a step of its own.
function stepBack(n, o, b, host) {
	[n, o] = upPos(n, o);
	if (n.nodeType === 3 && o > 0) return [n, o >= 2 && pairAt(n.data, o - 2) ? o - 2 : o - 1];
	// Out of an inline block's place, the edge of what is before it is a
	// step of its own.
	let c = leafBefore(n, o, b), edge = isStop(n);
	if (!c && b !== host) c = leafBefore(b.parentNode, indexOf(b), blockOf(b.parentNode, host)), edge = true;
	if (!c) return null;
	if (c.nodeType === 3) return [c, edge ? c.data.length : c.data.length >= 2 && pairAt(c.data, c.data.length - 2) ? c.data.length - 2 : c.data.length - 1];
	if (isBlock(c)) return lastPos(lastBlock(c));
	if (isStop(c)) return [c, 0];
	return upPos(c.parentNode, indexOf(c) + (edge ? 1 : 0));
}
function stepOn(n, o, b, host) {
	[n, o] = downPos(n, o);
	if (n.nodeType === 3 && o < n.data.length) return [n, o + (pairAt(n.data, o) ? 2 : 1)];
	let c = leafAfter(n, o, b), edge = isStop(n);
	if (!c && b !== host) c = leafAfter(b.parentNode, indexOf(b) + 1, blockOf(b.parentNode, host)), edge = true;
	if (!c) return null;
	if (c.nodeType === 3) return [c, edge ? 0 : pairAt(c.data, 0) ? 2 : 1];
	if (isBlock(c)) return firstPos(firstBlock(c));
	if (isStop(c)) return [c, 0];
	return downPos(c.parentNode, indexOf(c) + (edge ? 0 : 1));
}

// lineNav is where the last move by lines left the selection's focus,
// whether it is on the line before a wrap there, and the x that moves up
// and down keep to while they follow each other.
let lineNav = null;

// moveCaret moves the caret, or with extend the selection's focus, as key
// does: a character back or on, to its line's start or end, or to the
// line above or below, by the lines of layout.
function moveCaret(host, key, extend) {
	const r = selection.range;
	if (extend && r.collapsed && !selectStarts(upPos(r.startContainer, r.startOffset)[0])) return;
	const back = key === 'ArrowLeft' || key === 'Home' || key === 'ArrowUp';
	const nav = lineNav;
	lineNav = null;
	if (!extend && !r.collapsed && (key === 'ArrowLeft' || key === 'ArrowRight')) {
		if (back) setCaret(r.startContainer, r.startOffset);
		else setCaret(r.endContainer, r.endOffset);
		return;
	}
	let at = extend ? [theSelection.focusNode, theSelection.focusOffset] : back ? [r.startContainer, r.startOffset] : [r.endContainer, r.endOffset];
	const b = blockOf(at[0], host);
	const dir = { ArrowUp: -1, ArrowDown: 1, Home: -2, End: 2 }[key];
	if (key === 'ArrowLeft' || key === 'ArrowRight') {
		at = key === 'ArrowLeft' ? stepBack(...at, b, host) : stepOn(...at, b, host);
		if (at) at = visiblePos(...at) ?? at;
	} else if (dir) {
		const kept = nav && nav.n === at[0] && nav.o === at[1] ? nav : null;
		const leaf = leafPos(...at);
		const m = leaf && h.lineMove(ref(leaf[0]), leaf[1], !!kept?.up, dir, Math.abs(dir) === 1 ? kept?.x : undefined);
		if (m) {
			const [n, o, up, x] = [wrap(m[0]), m[1], m[2], m[3]];
			at = up ? [n, o] : visiblePos(n, o) ?? [n, o];
			lineNav = { n: at[0], o: at[1], up, x: Math.abs(dir) === 1 ? x : undefined };
		} else if (dir === -2 || dir === 2) {
			const line = lineOf(...at, b);
			if (dir < 0 && line.first) at = downPos(b, indexOf(line.first));
			if (dir > 0 && line.last) at = upPos(b, indexOf(line.last) + 1);
		} else return;
	} else return;
	if (!at) return;
	if (dir === -2 || dir === 2) at = pastStops(at, blockOf(at[0], host), dir < 0);
	if (extend) {
		theSelection.extend(...at);
		adjustRange();
	} else setCaret(...at);
	if (lineNav) lineNav.n = theSelection.focusNode, lineNav.o = theSelection.focusOffset;
}

// pastStops is line end at moved on, or with back line start at moved
// back, into the inline blocks with places of their own right beside it
// on its line in block b, as Chrome's line ends are.
function pastStops(at, b, back) {
	for (;;) {
		const c = back ? leafBefore(...at, b) : leafAfter(...at, b);
		if (!isStop(c)) return at;
		const p = back ? [c.parentNode, indexOf(c) + 1] : [c.parentNode, indexOf(c)];
		if (back ? showsBetween(...p, ...at) : showsBetween(...at, ...p)) return at;
		const rs = at[0].nodeType === 3 ? textRects(at[0], at[1], at[1]) : isStop(at[0]) ? [at[0].getBoundingClientRect()] : [];
		const a = rs.at(back ? 0 : -1), r = c.getBoundingClientRect();
		if (!a || Math.max(a.top, r.top) >= Math.min(a.bottom, r.bottom)) return at;
		at = [c, 0];
	}
}

// leafPos is boundary point (n, o) after the atom right before it, (atom,
// 1), as Blink draws the caret there; or else in the text or before the
// <br> it is next to, or else before the atom after it, (atom, 0), or
// after the one before it, as layout has the caret's lines; or null.
function leafPos(n, o) {
	if (n.nodeType === 3) return [n, o];
	if (isBr(n)) return [n, 0];
	const prev = n.childNodes[o - 1];
	if (isAtom(prev) && !isBr(prev)) return [prev, 1];
	if (isBr(n.childNodes[o])) return [n.childNodes[o], 0];
	const [dn, d] = downPos(n, o);
	if (dn.nodeType === 3) return [dn, d];
	if (isBr(dn.childNodes[d])) return [dn.childNodes[d], 0];
	const [un, u] = upPos(n, o);
	if (un.nodeType === 3) return [un, u];
	const a = dn.childNodes[d], z = un.childNodes[u - 1];
	if (isAtom(a) && !isBr(a)) return [a, 0];
	if (isAtom(z) && !isBr(z)) return [z, 1];
	return null;
}

// adjustRange moves the start of the selection on and its end back past
// what does not show, as Chrome adjusts a selection the keyboard extends.
function adjustRange() {
	const r = selection.range;
	if (!r || r.collapsed) return;
	const s = mostForward(r.startContainer, r.startOffset), e = mostBackward(r.endContainer, r.endOffset);
	const a = newRange();
	a.setStart(...s);
	a.setEnd(...e);
	if (!a.collapsed) selection.range = a;
}

// mostBackward and mostForward are boundary point (n, o) moved back or on
// past what does not show in its block: back to the end of the text
// before it, or to the start of the outermost node it starts, up to the
// block; on to the start of the text after it.
function mostBackward(n, o) {
	if (n.nodeType === 3 && o > caretMin(n) && rendered(n)) return [n, o];
	const b = blockAround(n);
	const back = besideBefore(n, o, b, editingHost(n));
	if (back) return back;
	if (o > 0 && n.nodeType === 1) return [n, o];
	while (n !== b && !n.previousSibling && n.parentNode) n = n.parentNode;
	return [n, 0];
}
function mostForward(n, o) {
	if (n.nodeType === 3 && o < n.data.length && rendered(n)) return [n, o];
	return besideAfter(n, o, blockAround(n), editingHost(n)) ?? [n, o];
}

// textEnds are the ends of range r that Chrome takes the text of a
// selection between: each at its visible position, or before or after a
// table it is at the edge of, then its start moved on and its end back
// past what does not show; or r's own if they cross.
function textEnds(r) {
	const at = (n, o, end) => {
		if (n.nodeType === 1 && /^(table|inline-table)$/.test(g.getComputedStyle(n).display) && o === (end ? n.childNodes.length : 0) && n.parentNode)
			return [n.parentNode, indexOf(n) + (end ? 1 : 0)];
		return visiblePos(n, o) ?? [n, o];
	};
	const s = mostForward(...at(r.startContainer, r.startOffset, false)), e = mostBackward(...at(r.endContainer, r.endOffset, true));
	return comparePoints(...s, ...e) < 0 ? [s, e] : [[r.startContainer, r.startOffset], [r.endContainer, r.endOffset]];
}

// mouseSel is the main button's selecting outside text fields, as
// Blink's SelectionController keeps it: gran, the granularity, 'word' or
// 'paragraph', of the selection a double or triple click made, made,
// which a drag and a click with Shift extend by while it stays; held
// while the button that pressed to select is down, extended once its
// drag or a double click over a range kept the selection, and inSel, the
// point it was pressed at inside a range, which a release there clears.
const mouseSel = { gran: null, made: null, held: false, extended: false, inSel: null };

// granularity is the granularity the mouse extends the selection by: by
// words or paragraphs if a double or triple click made it, else null.
function granularity() {
	const r = selection.range, m = mouseSel.made;
	return r && m && r.startContainer === m[0] && r.startOffset === m[1] && r.endContainer === m[2] && r.endOffset === m[3] ? mouseSel.gran : null;
}

// startsSelection reports whether a mouse press on node n may select, as
// Blink's Node::CanStartSelection has it: not on an image, and in
// editable content, or else not in a link, a control but a text field,
// or user-select: none, up to an element whose user-select is text or
// all.
function startsSelection(n) {
	if (n?.localName === 'img' && n.namespaceURI === xhtml) return false;
	for (let e = n?.nodeType === 1 ? n : n?.parentNode; e;) {
		if (e.nodeType === 11) {
			e = e.host;
			continue;
		}
		if (e.nodeType !== 1 || isEditable(e)) return true;
		if ((e.localName === 'a' || e.localName === 'area') && e.namespaceURI === xhtml && e.hasAttribute('href')) return false;
		if (e.localName === 'input' && e.namespaceURI === xhtml && !h.textField(ref(e))) return false;
		const us = g.getComputedStyle(e).userSelect;
		if (us === 'none') return false;
		if (us === 'text' || us === 'all') return true;
		e = e.assignedSlot ?? e.parentNode;
	}
	return true;
}

// unselectable is the outermost element around node n that cannot be
// selected, by user-select: none outside editable content, or null.
function unselectable(n) {
	let top = null;
	for (let e = n.nodeType === 1 ? n : n.parentNode; e?.nodeType === 1 && !isEditable(e) && g.getComputedStyle(e).userSelect === 'none'; e = e.parentNode) top = e;
	return top;
}

// pointPos is where a mouse press at x, y, in px of the viewport, on node
// n puts the caret, as Chrome does: at the place layout has there, as a
// place the caret shows at, or failing that the first such place in n,
// after content that cannot be selected rather than in it. In an editing
// host layout has no place in, it goes at the end of the text nearest
// the point on its line, or between its characters, spread evenly over
// the line.
function pointPos(n, x, y) {
	const hit = caretAt(x, y);
	const host = editingHost(n);
	let at = hit && visiblePos(...hit);
	if (!at && !hit && host) at = nearestIn(host, x, y);
	at ??= visiblePos(n, 0);
	const top = at && unselectable(at[0]);
	return top ? visiblePos(top.parentNode, indexOf(top) + 1) : at;
}

// dragPos is where a drag of the mouse to x, y moves the selection's
// focus: in the editing host the selection starts in, if it does, as
// Blink hit-tests the host, at its start above it and its end below.
function dragPos(x, y) {
	const r = selection.range, host = editingHost(r.startContainer);
	const t = elementAt(document, x, y) ?? document.documentElement;
	if (!host || host.contains(t)) return pointPos(t, x, y);
	const b = host.getBoundingClientRect();
	if (y < b.top) return firstPos(host);
	if (y >= b.bottom) return lastPos(host);
	const q = caretAt(Math.min(Math.max(x, b.left), b.right - 1), y);
	return q && host.contains(q[0]) ? visiblePos(...q) : nearestIn(host, x, y);
}

// runAt is the run of inline content that boundary point p is in or at
// the edge of, between the blocks and line breaks of its block around
// it: s, its text as it shows, its spaces collapsed and its atoms U+FFFC,
// with for each character at, the text node and offset, or the atom, it
// comes from; br, the line break that ends it, if one does; and i, p's
// index in s. It is null where no text or atom is beside p.
function runAt(p) {
	let leaf = null;
	if (p[0].nodeType === 3) leaf = p[0];
	else {
		const u = upPos(...p), d = downPos(...p);
		if (u[0].nodeType === 3) leaf = u[0];
		else if (d[0].nodeType === 3) leaf = d[0];
		else leaf = [u[0].childNodes[u[1] - 1], d[0].childNodes[d[1]]].find(c => isAtom(c)) ?? null;
	}
	if (!leaf) return null;
	const runs = [{ leaves: [], br: null }];
	const walk = e => {
		for (let c = e.firstChild; c; c = c.nextSibling) {
			if (c.nodeType === 3) runs.at(-1).leaves.push(c);
			else if (c.nodeType !== 1 || hidden(c)) continue;
			else if (isBr(c)) runs.at(-1).br = c, runs.push({ leaves: [], br: null });
			else if (isBlock(c)) runs.push({ leaves: [], br: null });
			else if (isAtom(c)) runs.at(-1).leaves.push(c);
			else walk(c);
		}
	};
	walk(blockAround(leaf));
	const run = runs.find(r => r.leaves.includes(leaf) || r.br === leaf);
	if (!run) return null;
	let s = '';
	const at = [];
	for (const c of run.leaves) {
		if (c.nodeType === 1) {
			s += '\ufffc', at.push([c, -1]);
			continue;
		}
		if (!rendered(c)) continue;
		const keep = keepsSpaces(c.parentNode);
		for (let k = 0; k < c.data.length; k++) {
			const ch = c.data[k];
			if (!keep && /[ \t\n\r\f]/.test(ch)) {
				if (s === '' || s.endsWith(' ')) continue;
				s += ' ';
			} else s += ch;
			at.push([c, k]);
		}
	}
	if (s.endsWith(' ') && at.at(-1)[1] >= 0 && !keepsSpaces(at.at(-1)[0].parentNode)) s = s.slice(0, -1), at.pop();
	let i = 0, seen = false;
	for (; i < at.length; i++) {
		const [c, k] = at[i];
		if (c === p[0]) {
			seen = true;
			if (k >= p[1]) break;
		} else if (seen || p[0].nodeType !== 3 && comparePoints(...(k < 0 ? [c.parentNode, indexOf(c)] : [c, k]), ...p) >= 0) break;
	}
	return { s, at, br: run.br, i };
}

// runStart and runEnd are the boundary points before character i of run
// r and after character j - 1.
function runStart(r, i) {
	if (i >= r.at.length) return runEnd(r, r.at.length);
	const [c, k] = r.at[i];
	return k < 0 ? [c.parentNode, indexOf(c)] : [c, k];
}
function runEnd(r, j) {
	if (j <= 0) return runStart(r, 0);
	const [c, k] = r.at[j - 1];
	return k < 0 ? [c.parentNode, indexOf(c) + 1] : [c, k + 1];
}

// afterRun is the place after the end of run r: past the line break that
// ends it, or the first place the caret shows at after it in a block on,
// past content that cannot be selected; or null.
function afterRun(r) {
	if (r.br) return [r.br.parentNode, indexOf(r.br) + 1];
	let q = candidateAfter(...runEnd(r, r.at.length));
	for (let top; q && (top = unselectable(q[0]));) q = candidateAfter(top.parentNode, indexOf(top) + 1);
	return q;
}

// wordSegments segments text into words as Blink's word breaker does.
let wordSegments;
function wordAround(s, i) {
	wordSegments ??= new Intl.Segmenter('en', { granularity: 'word' });
	const w = wordSegments.segment(s).containing(i);
	return w ? [w.index, w.index + w.segment.length] : [i, i];
}

// wordBefore reports whether Blink takes the word before boundary point
// p, at a boundary, rather than the one after: at the end of the content
// of the document, or of the editing host p is in.
function wordBefore(p, r) {
	if (r.i < r.s.length) return false;
	const q = afterRun(r);
	return !q || editingHost(q[0]) !== editingHost(p[0]);
}

// startBy and endBy are boundary point p moved to the start and to the
// end of its word, or its paragraph, by gran, as Blink's mouse extends a
// selection; a paragraph's end, and a word's that ends one, is the start
// of the next one.
function startBy(p, gran) {
	if (!gran) return p;
	const r = runAt(p);
	if (!r) return p;
	if (gran === 'paragraph') return runStart(r, 0);
	if (wordBefore(p, r)) return r.i > 0 ? runStart(r, wordAround(r.s, r.i - 1)[0]) : p;
	return r.i < r.s.length ? runStart(r, wordAround(r.s, r.i)[0]) : p;
}
function endBy(p, gran) {
	if (!gran) return p;
	const r = runAt(p);
	if (!r) return p;
	if (gran === 'paragraph' || r.i >= r.s.length) return afterRun(r) ?? runEnd(r, r.at.length);
	return runEnd(r, wordAround(r.s, r.i)[1]);
}

// prevPos is the place the caret shows at before boundary point p.
function prevPos(p) {
	const [n, o] = p;
	if (n.nodeType === 3 && o > caretMin(n)) return [n, o - (o > 1 && pairAt(n.data, o - 2) ? 2 : 1)];
	return candidateBefore(n, o);
}

// selectFrom selects from boundary point base to extent as Blink's mouse
// selects, by granularity gran: its start moved on past what does not
// show and its end back, and its focus kept in the editing host of its
// anchor, or out of the one it went into.
function selectFrom(base, extent, gran) {
	const hb = editingHost(base[0]), he = editingHost(extent[0]);
	const fwd = comparePoints(...base, ...extent) <= 0;
	if (hb !== he && !(hb && he && hb.contains(he))) {
		if (hb) extent = fwd ? lastPos(hb) : firstPos(hb);
		else extent = fwd ? [he, 0] : [he, he.childNodes.length];
	}
	let [s, e] = fwd ? [base, extent] : [extent, base];
	if (comparePoints(...s, ...e) < 0) {
		const s2 = mostForward(...s), e2 = mostBackward(...e);
		if (comparePoints(...s2, ...e2) < 0) s = s2, e = e2;
	}
	const r = newRange();
	r.setStart(...s);
	r.setEnd(...e);
	selection.set(r, fwd, null);
	mouseSel.gran = gran, mouseSel.made = [r.startContainer, r.startOffset, r.endContainer, r.endOffset];
	selectionMoved();
}

// extendTo extends the selection to boundary point p as Blink's mouse
// does, by granularity gran: back, from p's word or paragraph to its
// anchor, or the end of the anchor's word or paragraph if the anchor came
// first; on, from its anchor, or the start of the word or paragraph
// before it, to the end of p's.
function extendTo(p, gran) {
	const s = theSelection, anchor = [s.anchorNode, s.anchorOffset];
	const first = selection.range.collapsed || selection.forward;
	if (comparePoints(...p, ...anchor) < 0) selectFrom(first ? endBy(anchor, gran) : anchor, startBy(p, gran), gran);
	else selectFrom(first || !gran ? anchor : startBy(prevPos(anchor) ?? anchor, gran), endBy(p, gran), gran);
}

// mousePress selects as a press of the main button with clicks clicks in
// a row at x, y on node n does in Chrome, with Shift if shift: a caret
// there, or the selection extended there, or a word or a paragraph, each
// once selectstart, fired at the text there or else at n, is not
// canceled; nothing in a range, which the press may drag. It reports
// whether the press may go on to select by dragging.
function mousePress(n, x, y, shift, clicks) {
	mouseSel.held = mouseSel.extended = false, mouseSel.inSel = null;
	if (!startsSelection(n)) return false;
	const hit = caretAt(x, y);
	const over = hit?.[0].nodeType === 3 && nodeRects(hit[0]).some(r => x >= r.left && x < r.right && y >= r.top && y < r.bottom);
	const target = over ? hit[0] : n;
	const at = pointPos(n, x, y);
	const r = selection.range;
	mouseSel.held = true;
	if (clicks === 2 && r && !r.collapsed) {
		mouseSel.extended = true;
		return true;
	}
	if (clicks >= 2) {
		const gran = clicks === 2 ? 'word' : 'paragraph';
		if (at && selectStarts(target)) selectFrom(startBy(at, gran), endBy(at, gran), gran);
		return true;
	}
	if (shift && r) {
		if (at && selectStarts(target)) extendTo(at, granularity());
		return true;
	}
	if (r && !r.collapsed && hit && comparePoints(r.startContainer, r.startOffset, ...hit) <= 0 && comparePoints(...hit, r.endContainer, r.endOffset) <= 0) {
		mouseSel.inSel = [x, y];
		const data = copied(null), host = editingHost(r.startContainer);
		if (data) h.dragSelection(ref(target), data[1][1], data[0][1], host ? ref(host) : 0);
		return true;
	}
	if (!selectStarts(target)) return mouseSel.held = false;
	if (at) setCaret(...at);
	else selection.range = null;
	return true;
}

// mouseDrag moves the selection's focus to x, y as a drag of the button
// that pressed to select does, by the granularity of the selection.
function mouseDrag(x, y) {
	if (!mouseSel.held || mouseSel.inSel || !selection.range) return;
	const p = dragPos(x, y);
	if (!p) return;
	mouseSel.extended = true;
	extendTo(p, granularity());
}

// mouseRelease ends the press, at x, y on node n: a press in a range that
// did not move, released there, clears it, or puts the caret there in
// editable content.
function mouseRelease(n, x, y) {
	const at = mouseSel.inSel, kept = mouseSel.extended;
	mouseSel.held = false, mouseSel.inSel = null;
	const r = selection.range;
	if (!at || kept || Math.floor(at[0]) !== Math.floor(x) || Math.floor(at[1]) !== Math.floor(y) || !r || r.collapsed) return;
	const p = isEditable(n.nodeType === 1 ? n : n.parentNode) && pointPos(n, x, y);
	if (p) setCaret(...p);
	else selection.range = null;
}

// The drop of a drag on editable content is Chrome's: DragController
// concluding an edit drag.

// dropTakes reports whether editable content takes a drop at x, y on
// element n: where n is editable, and for a drag of the selection, fromSel,
// not over the selection.
function dropTakes(n, x, y, fromSel) {
	if (n.nodeType !== 1 || !isEditable(n)) return false;
	const r = selection.range, hit = fromSel && r && !r.collapsed && caretAt(x, y);
	return !hit || comparePoints(r.startContainer, r.startOffset, ...hit) >= 0 || comparePoints(...hit, r.endContainer, r.endOffset) >= 0;
}

// textInputAt fires textInput with data at n, as Chrome does before it
// drops text there, reporting whether it was not canceled.
function textInputAt(n, data) {
	const e = document.createEvent('TextEvent');
	e.initTextEvent('textInput', true, true, g, data);
	return fireNative(n, e);
}

// quiet runs fn, which fires events, so that what their listeners change
// is no part of the step being recorded.
function quiet(fn) {
	const r = recording;
	recording = null;
	try {
		return fn();
	} finally {
		recording = r;
	}
}

const staticOf = r => new StaticRange({ startContainer: r.startContainer, startOffset: r.startOffset, endContainer: r.endContainer, endOffset: r.endOffset });

// dropBegins keeps the selection as a drag and drop begins, as the step
// of the page's history it makes, telling the page the field or host
// the selection is in, if it is in one.
function dropBegins() {
	const r = selection.range, root = selection.field ?? (r && editingHost(r.startContainer));
	const st = { id: ++undoIds, host: root, ops: [], before: saveSelection(), after: null };
	undoSteps.set(st.id, st);
	h.dropBegins(st.id, root ? ref(root) : 0);
	return false;
}

// dragDelete takes the selection, in host, from where it is, as dropping
// it elsewhere moves it: beforeinput deleteByDrag at the element it
// starts in, which can cancel it, then input at host; a step of its own
// unless one is being recorded, and a host it empties left empty. It
// reports whether it took it.
function dragDelete(host) {
	const r = selection.range;
	if (!r || r.collapsed || !host.isConnected) return false;
	const at = r.startContainer.nodeType === 1 ? r.startContainer : r.startContainer.parentNode;
	const go = quiet(() => fireNative(at, new InputEvent('beforeinput', { bubbles: true, cancelable: true, composed: true, inputType: 'deleteByDrag', targetRanges: [staticOf(r)] })));
	if (!go || !host.isConnected) return false;
	const del = () => {
		deleteSelected(host);
		// Chrome's delete for a move leaves no placeholder in the host.
		if (host.childNodes.length === 1 && isPlaceholder(host.firstChild)) host.firstChild.remove();
		return true;
	};
	editIn(host, () => recording ? del() : recorded(host, undefined, del));
	quiet(() => fireNative(host, new InputEvent('input', { bubbles: true, composed: true, inputType: 'deleteByDrag' })));
	return true;
}

// dropOp drops what the drag carries at x, y on element n, in editable
// content: textInput at the element of the place there, which can cancel
// it, with the text if the content takes only text; if move, the
// selection dragged taken from where it was, in a text field if
// fromField; the caret put at the place; beforeinput insertFromDrop at
// n, which can cancel it; what the drag carries put there and selected,
// for a copy of a selection's text with spaces around it as Chrome's
// smart replace adds them; and input at the host. A move between hosts
// is one step of the history, which undoing fires input at both.
function dropOp(n, x, y, move, fromField) {
	const at = pointPos(n, x, y);
	const el = at && (at[0].nodeType === 1 ? at[0] : at[0].parentNode);
	if (!el || !isEditable(el)) return false;
	const types = h.dt('types').filter(t => t !== 'Files');
	const items = types.map(type => ({ kind: 'string', type, data: h.dt('get', type) }));
	const text = items.find(i => i.type === 'text/plain')?.data ?? '';
	const allowed = h.dt('allowed');
	const host = editingHost(el), rich = editKeyword(host) !== 'plaintext-only';
	if (!textInputAt(el, rich ? '' : text) || !rich && !text) return true;
	const place = new Range();
	place.setStart(...at);
	const src = move && !fromField && selection.range ? editingHost(selection.range.startContainer) : null;
	const st = beginStep(src ?? host);
	let made = false;
	try {
		if (move && fromField) quiet(() => h.deleteDragged());
		else if (src) made = dragDelete(src);
		setCaret(place.startContainer, place.startOffset);
		selectionMoved();
		const transfer = () => {
			const dt = clipTransfer('ro', items);
			storeOf(dt).allowed = allowed;
			return dt;
		};
		const init = rich ? { data: null, dataTransfer: transfer(), targetRanges: [staticOf(place)] } : { data: text, dataTransfer: null };
		if (!quiet(() => fireNative(n, new InputEvent('beforeinput', { bubbles: true, cancelable: true, composed: true, inputType: 'insertFromDrop', ...init }))) || !host.isConnected) return true;
		const smart = rich && !move && types.includes('text/plain') && !types.includes('text/uri-list');
		if (editIn(host, () => dropInto(host, items, text, smart))) made = true;
		if (src && src !== host) st.also = [host];
		quiet(() => fireNative(host, new InputEvent('input', { bubbles: true, composed: true, inputType: 'insertFromDrop', data: null, dataTransfer: transfer() })));
		return true;
	} finally {
		endStep(st, made, undefined);
	}
}

// dropping is set while a drop puts what it carries in place.
let dropping = false;

// dropInto puts what a drop carries, items, at the caret in host and
// selects it: its markup, else a link to its URL, named by its text,
// else its text, or the text where host takes only text; with smart,
// with spaces around it as smartSpaces adds them.
function dropInto(host, items, text, smart) {
	text = text.replace(/\r\n?/g, '\n');
	const [sn, so] = caret();
	const before = newRange();
	before.setStart(host, 0);
	before.setEnd(sn, so);
	const k = before.toString().length;
	if (plainEdit) {
		if (!text || !insertText(host, text)) return false;
	} else {
		const html = items.find(i => i.type === 'text/html')?.data;
		const url = items.find(i => i.type === 'text/uri-list')?.data.split(/\r?\n/).find(l => l && l[0] !== '#');
		if (!html && !url && !text) return false;
		dropping = true;
		try {
			if (html) pasteHTML(host, html);
			else if (url) {
				const f = document.createDocumentFragment(), a = f.appendChild(document.createElement('a'));
				a.href = url, a.textContent = text || url;
				insertFragment(host, f, false);
			} else insertFragment(host, textFragment(text, blockOf(sn, host), host), text.includes('\n') && text.endsWith('\n'));
		} finally {
			dropping = false;
		}
	}
	const r = newRange();
	r.setStart(...mostForward(...textPlace(host, k)));
	r.setEnd(...caret());
	keepLive(r);
	if (smart) smartSpaces(r);
	selection.range = r, selection.forward = true;
	selectionMoved();
	return true;
}

// textPlace is the place k characters of text into host's text nodes,
// at the end of a text node rather than the start of the one after.
function textPlace(host, k) {
	const w = document.createTreeWalker(host, NodeFilter.SHOW_TEXT);
	let last = null;
	for (let t = w.nextNode(); t; t = w.nextNode()) {
		if (k <= t.data.length) return [t, k];
		k -= t.data.length, last = t;
	}
	return last ? [last, last.data.length] : [host, 0];
}

// smartSpaces adds a space before range r of what went in, unless it
// starts a paragraph or is after white space or what opens, and after
// it, unless it ends one or is before white space or punctuation, as
// Chrome's smart replace does: a no-break space where white space
// collapses, but a space for the one after between two other
// characters of a text node. r takes them in.
function smartSpaces(r) {
	const cjk = c => /[\u1100-\u1200\u2e80-\u2fe0\u2ff0-\u31c0\u3200-\ua4d0\uac00-\ud7af\uf900-\ufa60\ufe30-\ufe50\uff00-\ufff0]/.test(c);
	const exempt = (c, before) => /\s/.test(c) || cjk(c) || (before ? '(["\'#$/-`{' : ')].,;:?\'!"%*-/}').includes(c) || !before && /\p{P}/u.test(c);
	const sp = n => keepsSpaces(n.nodeType === 1 ? n : n.parentNode) ? ' ' : '\u00a0';
	const after = runAt([r.endContainer, r.endOffset]);
	if (after && after.i < after.s.length && !exempt(after.s[after.i], false)) {
		let [n, o] = mostBackward(r.endContainer, r.endOffset);
		if (n.nodeType !== 3 && n.childNodes[o - 1]?.nodeType === 3) n = n.childNodes[o - 1], o = n.data.length;
		if (n.nodeType === 3) {
			const between = o > 0 && o < n.data.length && !/\s/.test(n.data[o - 1]) && !/\s/.test(n.data[o]);
			n.insertData(o, between ? ' ' : sp(n));
			r.setEnd(n, o + 1);
		} else {
			const t = document.createTextNode(sp(n));
			n.insertBefore(t, n.childNodes[o] ?? null);
			r.setEnd(t, 1);
		}
	}
	const before = runAt([r.startContainer, r.startOffset]);
	if (before && before.i > 0 && !exempt(before.s[before.i - 1], true)) {
		const [n, o] = mostForward(r.startContainer, r.startOffset);
		if (n.nodeType === 3) n.insertData(o, sp(n));
		else {
			const t = document.createTextNode(sp(n));
			n.insertBefore(t, n.childNodes[o] ?? null);
			r.setStart(t, 0);
		}
	}
}

// nearestIn is the place in host for x, y by the rects of its text.
function nearestIn(host, x, y) {
	let best = null, far = Infinity;
	const look = n => {
		for (let c = n.firstChild; c; c = c.nextSibling) {
			if (c.nodeType === 1 && !isAtom(c)) {
				look(c);
				continue;
			}
			if (!shows(c)) continue;
			const rects = c.nodeType === 3 ? nodeRects(c) : [...c.getClientRects()];
			let before = 0;
			const total = rects.reduce((w, r) => w + r.width, 0);
			for (const r of rects) {
				const dy = y < r.top ? r.top - y : y > r.bottom ? y - r.bottom : 0;
				const dx = x < r.left ? r.left - x : x > r.right ? x - r.right : 0;
				const d = dy * 1e6 + dx;
				if (d < far) far = d, best = { c, r, before, total };
				before += r.width;
			}
		}
	};
	look(host);
	if (!best) return firstPos(host);
	const { c, r, before, total } = best;
	if (c.nodeType !== 3) {
		const after = !isBr(c) && x > r.left + r.width / 2;
		return [c.parentNode, indexOf(c) + (after ? 1 : 0)];
	}
	const at = before + Math.min(Math.max(x - r.left, 0), r.width);
	let o = total > 0 ? Math.round(at / total * c.data.length) : 0;
	if (o > 0 && o < c.data.length && /[\udc00-\udfff]/.test(c.data[o])) o--;
	return [c, o];
}

// visiblePos is boundary point (n, o) as a place the caret shows at, as
// Blink makes a position canonical: the end of the text before it, or
// else the start of the text after it, if only what does not show is
// between them in their block and they are as editable; or else of the
// nearest text before and after it in the document, the one in the same
// editing host, or in the same block if both are; or null.
function visiblePos(n, o) {
	if (isStop(n)) return [n, 0];
	const host = editingHost(n), b = blockAround(n);
	if (n.nodeType === 3 && o > 0 && rendered(n) && o >= caretMin(n)) return [n, Math.min(spacesBack(n, o), n.data.length)];
	const back = besideBefore(n, o, b, host);
	if (back) return back;
	if (n.nodeType === 3 && rendered(n)) return [n, Math.max(o, caretMin(n))];
	const on = besideAfter(n, o, b, host);
	if (on) return on;
	const prev = candidateBefore(n, o), next = candidateAfter(n, o);
	const ps = !!prev && editingHost(prev[0]) === host, ns = !!next && editingHost(next[0]) === host;
	if (ps !== ns) return ps ? prev : next;
	if (!ps) return null;
	return !b.contains(next[0]) && b.contains(prev[0]) ? prev : next;
}

// spacesBack is offset o in text t moved back over the spaces that
// collapse away before it, to just after the one that shows.
function spacesBack(t, o) {
	if (keepsSpaces(t.parentNode)) return o;
	const ws = c => c === ' ' || c === '\t' || c === '\n' || c === '\r';
	while (o > 1 && ws(t.data[o - 1]) && ws(t.data[o - 2])) o--;
	return o;
}

// blockAround is the block n is in, or is: where the caret stops going
// back or on without passing what shows.
function blockAround(n) {
	let e = n.nodeType === 1 ? n : n.parentNode;
	while (e.parentNode?.nodeType === 1 && !isBlock(e) && editingHost(e) !== e) e = e.parentNode;
	return e;
}

// rendered reports whether text or atom n has a box: text that shows, or
// spaces that do not collapse away.
function rendered(n) {
	if (n.nodeType === 3 && !shows(n) && !/^[ \t\n\r\f]+$/.test(n.data)) return false;
	// Content the page does not lay out, a frame's with no src, is taken
	// to be rendered where it shows.
	const e = n.nodeType === 1 ? n : n.parentNode;
	if (e?.nodeType === 1 && h.boxLevel(ref(e)) < 0) return n.nodeType !== 3 || shows(n);
	const rs = n.nodeType === 3 ? nodeRects(n) : [...n.getClientRects()];
	return rs.length > 0 && (n.nodeType !== 3 || shows(n) || rs.some(r => r.width > 0));
}

// caretMin and caretMax are the first and last places for the caret in
// text t past spaces that collapse away, the last with one space kept
// where something shows after it on its line.
function caretMin(t) {
	return keepsSpaces(t.parentNode) ? 0 : /^[ \t\n\r\f]*/.exec(t.data)[0].length;
}
function caretMax(t, spaced) {
	if (keepsSpaces(t.parentNode)) return t.data.length;
	const m = /[ \t\n\r\f]+$/.exec(t.data);
	return m ? m.index + (spaced ? 1 : 0) : t.data.length;
}

// besideBefore and besideAfter are the place in block b at the end of
// the text or atom before (n, o), or the start of that after it, with
// only what does not show between, as editable as host has it; or null.
function besideBefore(n, o, b, host) {
	let c = n.nodeType === 1 && o > 0 ? n.childNodes[o - 1] : prevOut(n, b);
	while (c) {
		while (c.nodeType === 1 && !isAtom(c) && !isBlock(c) && c.lastChild) c = c.lastChild;
		if (isBlock(c) || isBr(c) || editingHost(c) !== host || isStop(c)) return null;
		if (isAtom(c)) return rendered(c) ? [c.parentNode, indexOf(c) + 1] : null;
		if (c.nodeType === 3 && rendered(c)) return [c, caretMax(c, true)];
		c = prevOut(c, b);
	}
	return null;
}
function besideAfter(n, o, b, host) {
	let c = n.nodeType === 1 && o < n.childNodes.length ? n.childNodes[o] : nextOut(n, b);
	while (c) {
		while (c.nodeType === 1 && !isAtom(c) && !isBlock(c) && c.firstChild) c = c.firstChild;
		if (isBlock(c) || editingHost(c) !== host || isStop(c)) return null;
		if (isAtom(c)) return rendered(c) ? [c.parentNode, indexOf(c)] : null;
		if (c.nodeType === 3 && rendered(c)) return [c, caretMin(c)];
		c = nextOut(c, b);
	}
	return null;
}

// candidateBefore and candidateAfter are the nearest place for the caret
// before and after (n, o) in the document, past blocks.
function candidateBefore(n, o) {
	let c = n.nodeType === 1 && o > 0 ? n.childNodes[o - 1] : prevOut(n, null);
	while (c) {
		while (c.nodeType === 1 && !isAtom(c) && c.lastChild) c = c.lastChild;
		if (isAtom(c) && !isBr(c) && rendered(c)) return [c.parentNode, indexOf(c) + 1];
		if (isStop(c)) return [c, 0];
		if (c.nodeType === 3 && rendered(c)) return [c, caretMax(c, false)];
		c = prevOut(c, null);
	}
	return null;
}
function candidateAfter(n, o) {
	let c = n.nodeType === 1 && o < n.childNodes.length ? n.childNodes[o] : nextOut(n, null);
	while (c) {
		while (c.nodeType === 1 && !isAtom(c) && c.firstChild) c = c.firstChild;
		if (isAtom(c) && rendered(c)) return [c.parentNode, indexOf(c)];
		if (isStop(c)) return [c, 0];
		if (c.nodeType === 3 && rendered(c)) return [c, caretMin(c)];
		c = nextOut(c, null);
	}
	return null;
}



// editOp is what the page has the user do in editing host n, by op, as
// page.OnEdit has it, reporting whether an edit changed it.
// shotOp readies the window for a screenshot as Playwright readies each
// frame (op 0): style, a style sheet, put last in the document and in each
// open shadow root, and with stop, animations that end finished and the
// rest canceled, as are those that start until it is put back. Op 1 lays
// Playwright's mask over els: a glass pane over the page holding a box of
// color style at each one's bounding client rect. Op 2 takes the mask away
// and puts all back.
const shotUndo = [];
let shotGlass = null;
function shotOp(op, els, style, stop) {
	if (op === 1) {
		const g = document.createElement('x-pw-glass');
		const gs = g.style;
		gs.position = 'fixed';
		gs.top = gs.right = gs.bottom = gs.left = '0';
		gs.zIndex = '2147483647';
		gs.pointerEvents = 'none';
		gs.display = 'flex';
		gs.backgroundColor = 'transparent';
		const point = document.createElement('x-pw-action-point');
		point.setAttribute('hidden', 'true');
		const sh = g.attachShadow({ mode: 'closed' });
		const sheet = new CSSStyleSheet();
		sheet.replaceSync(':host{font-size:13px;font-family:system-ui,Ubuntu,Droid Sans,sans-serif;color:#333}x-pw-highlight{position:absolute;top:0;left:0;width:0;height:0}x-pw-action-point{position:absolute;width:20px;height:20px;background:red;border-radius:10px;margin:-10px 0 0 -10px;z-index:2}');
		sh.adoptedStyleSheets = [sheet];
		sh.appendChild(point);
		document.documentElement?.appendChild(g);
		shotGlass = g;
		const boxes = els.map(() => sh.appendChild(document.createElement('x-pw-highlight')));
		const rects = els.map(e => e.getBoundingClientRect());
		boxes.forEach((h, i) => {
			const r = rects[i], hs = h.style;
			hs.backgroundColor = style;
			hs.left = r.x + 'px';
			hs.top = r.y + 'px';
			hs.width = r.width + 'px';
			hs.height = r.height + 'px';
			hs.display = 'block';
		});
		return;
	}
	if (op === 2) {
		shotGlass?.remove();
		shotGlass = null;
		for (const f of shotUndo.splice(0)) f();
		return;
	}
	if (!style && !stop) return;
	const roots = [];
	const collect = root => {
		roots.push(root);
		const w = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
		do {
			const n = w.currentNode;
			const s = n instanceof Element ? n.shadowRoot : null;
			if (s) collect(s);
		} while (w.nextNode());
	};
	collect(document);
	if (style) {
		for (const root of roots) {
			const tag = document.createElement('style');
			tag.textContent = style;
			if (root === document) document.documentElement.append(tag);
			else root.append(tag);
			shotUndo.push(() => tag.remove());
		}
	}
	if (stop) {
		const resume = new Set();
		const handle = root => {
			for (const a of root.getAnimations()) {
				if (!a.effect || a.playbackRate === 0 || resume.has(a)) continue;
				if (Number.isFinite(a.effect.getComputedTiming().endTime)) {
					try { a.finish(); } catch {}
				} else {
					try {
						a.cancel();
						resume.add(a);
					} catch {}
				}
			}
		};
		for (const root of roots) {
			const h = () => handle(root);
			h();
			root.addEventListener('transitionrun', h);
			root.addEventListener('animationstart', h);
			shotUndo.push(() => {
				root.removeEventListener('transitionrun', h);
				root.removeEventListener('animationstart', h);
			});
		}
		shotUndo.push(() => {
			for (const a of resume) {
				try { a.play(); } catch {}
			}
		});
	}
}

function editOp(id, op, data) {
	const n = wrap(id);
	if (op.startsWith('history')) return history(op, +data);
	if (op === 'dropBegins') return dropBegins();
	if (op === 'dropEnds') {
		const st = undoSteps.get(+data);
		if (st) st.after = saveSelection();
		return false;
	}
	if (op === 'copy' || op === 'cut' || op === 'paste' || op === 'pastePlain') return clipboardOp(op, false);
	if (op === 'fieldSelected') {
		fieldSelected(n);
		return false;
	}
	if (op === 'press') {
		const [x, y, shift, clicks] = data.split(' ');
		return mousePress(n, +x, +y, shift === '1', +clicks);
	}
	if (op === 'drag' || op === 'release') {
		const [x, y] = data.split(' ');
		if (op === 'drag') mouseDrag(+x, +y);
		else mouseRelease(n, +x, +y);
		return false;
	}
	if (op === 'selectAll') {
		userSelectAll(editingHost(n));
		return false;
	}
	if (op === 'dropAt' || op === 'drop') {
		const [x, y, a, b] = data.split(' ');
		return op === 'dropAt' ? dropTakes(n, +x, +y, a === '1') : dropOp(n, +x, +y, a === '1', b === '1');
	}
	if (op === 'textInput') return textInputAt(n, data);
	if (op === 'dragDelete') return dragDelete(n);
	const host = editingHost(n);
	if (!host) return false;
	const was = plainEdit;
	plainEdit = editKeyword(host) === 'plaintext-only';
	try {
		const r = selection.range;
		const inHost = r && host.contains(r.startContainer) && host.contains(r.endContainer);
		switch (op) {
		case 'focus':
			if (!inHost && !focusingSelection) setCaret(...firstPos(host));
			return false;
		case 'select': {
			const s = newRange();
			s.selectNodeContents(n);
			selection.range = s, selection.forward = true;
			selectionMoved();
			return false;
		}
		case 'move':
			if (inHost) moveCaret(host, data.replace('+shift', ''), data.endsWith('+shift'));
			return false;
		}
		if (!inHost) return false;
		if (op === 'insertLines') {
			const events = [];
			recorded(host, 'insert', () => {
				insertLines(host, data, (t, d) => events.push([t, d]));
				return events.length > 0;
			});
			for (const [t, d] of events) fireNative(host, new InputEvent('input', { bubbles: true, inputType: t, data: d }));
			return events.length > 0;
		}
		if (!recorded(host, typingKinds[op], () => edit(host, op, data))) return false;
		fireNative(host, new InputEvent('input', { bubbles: true, inputType: op, data: op === 'insertText' ? data : null }));
		return true;
	} finally {
		plainEdit = was;
	}
}

// insertLines puts text in place of the selection in host a line at a
// time, a paragraph between, giving fire the input event of each, as
// Chrome inserts text with line breaks.
function insertLines(host, text, fire) {
	text.split('\n').forEach((l, i) => {
		if (i > 0 && insertParagraph(host)) fire('insertText', null);
		if (l && insertText(host, l)) fire('insertText', l);
	});
}

// edit makes an edit of input type typ, inserting data, at the selection
// in host.
function edit(host, typ, data) {
	switch (typ) {
	case 'insertText': return insertText(host, data);
	case 'insertParagraph': return insertParagraph(host);
	case 'insertLineBreak': return insertLineBreak(host);
	case 'deleteContentBackward': return deleteBackward(host);
	case 'deleteContentForward': return deleteForward(host);
	case 'formatBold': return !plainEdit && formatText(host, 'bold');
	case 'formatItalic': return !plainEdit && formatText(host, 'italic');
	case 'formatUnderline': return !plainEdit && formatText(host, 'underline');
	}
	return false;
}

// An edit of a host is a step of the page's history of edits, which keeps
// it with those of text fields (page/undo.go): here are the changes to
// the DOM it made, in order, as Chrome's undo steps have them — the nodes
// it moved, from where to where, the text it replaced, the attributes it
// set — with the selection before and after it, so that undoing it puts
// all back as it was and redoing it makes it again, the same nodes in
// place. Typing goes on in the step it started until the selection moves
// or another step comes: text and line breaks join any typing, and a
// delete one of deletes the same way.

// undoSteps are the steps of hosts the page's history has, by id.
const undoSteps = new Map();
let undoIds = 0;
// typingKinds are the kinds of typing of the input types that type.
const typingKinds = { insertText: 'insert', insertParagraph: 'insert', insertLineBreak: 'insert', deleteContentBackward: 'delete', deleteContentForward: 'forwardDelete' };

// The changes to the DOM, recorded while a step is.
{
	const { insert, remove, replace, setText, setInnerHTML, setAttr, removeAttr } = h;
	const at = n => [n.parentNode, n.nextSibling];
	const nodesOf = n => n.nodeType === 11 ? [...n.childNodes] : [n];
	// moved records that nodes went from where they were, from, to parent
	// p before next, or out of the tree with no p.
	const moved = (nodes, from, p, next) => nodes.length && recording.ops.push({ nodes, from, p, next });
	Object.assign(h, {
		insert(p, c, before) {
			if (!recording) return insert(p, c, before);
			const nodes = nodesOf(wrap(c)), from = nodes.map(at);
			insert(p, c, before);
			moved(nodes, from, wrap(p), before ? wrap(before) : null);
		},
		remove(p, c) {
			if (!recording) return remove(p, c);
			const n = wrap(c), from = [at(n)];
			remove(p, c);
			moved([n], from, null, null);
		},
		replace(p, c, old) {
			if (!recording || c === old) return replace(p, c, old);
			const cn = wrap(c), on = wrap(old), pn = wrap(p);
			const nodes = nodesOf(cn), from = nodes.map(at);
			let next = on.nextSibling;
			if (next === cn) next = cn.nextSibling;
			replace(p, c, old);
			moved(nodes, from, pn, on);
			moved([on], [[pn, next]], null, null);
		},
		setText(n, s) {
			if (!recording) return setText(n, s);
			const node = wrap(n);
			if (isChar(node)) {
				const was = node.data;
				setText(n, s);
				const now = node.data;
				let i = 0, j = 0;
				while (i < was.length && i < now.length && was[i] === now[i]) i++;
				while (j < was.length - i && j < now.length - i && was[was.length - 1 - j] === now[now.length - 1 - j]) j++;
				if (was !== now) recording.ops.push({ node, at: i, was: was.slice(i, was.length - j), now: now.slice(i, now.length - j) });
				return;
			}
			const kids = [...node.childNodes], from = kids.map(at);
			setText(n, s);
			moved(kids, from, null, null);
			const added = [...node.childNodes];
			moved(added, added.map(() => [null, null]), node, null);
		},
		setInnerHTML(n, s, run, shadows) {
			if (!recording) return setInnerHTML(n, s, run, shadows);
			const el = wrap(n), t = el.localName === 'template' && el.content ? el.content : el;
			const kids = [...t.childNodes], from = kids.map(at);
			setInnerHTML(n, s, run, shadows);
			moved(kids, from, null, null);
			const added = [...t.childNodes];
			moved(added, added.map(() => [null, null]), t, null);
		},
		setAttr(n, name, v) {
			if (!recording) return setAttr(n, name, v);
			const was = h.getAttr(n, name);
			setAttr(n, name, v);
			recording.ops.push({ el: wrap(n), name, was, now: h.getAttr(n, name) });
		},
		removeAttr(n, name) {
			if (!recording) return removeAttr(n, name);
			const was = h.getAttr(n, name);
			removeAttr(n, name);
			if (was !== null) recording.ops.push({ el: wrap(n), name, was, now: null });
		},
	});
}

// moveTo puts node n in parent p before next, or in p's end if next is no
// longer in it, or with no p takes it out of the tree.
function moveTo(n, p, next) {
	if (!p) n.parentNode?.removeChild(n);
	else p.insertBefore(n, next?.parentNode === p ? next : null);
}

// replay puts the changes of step st back as they were, or with redo
// makes them again: each that the page's scripts left as it found it.
function replay(st, redo) {
	const ops = redo ? st.ops : st.ops.toReversed();
	for (const op of ops) {
		try {
			if (op.nodes) {
				if (redo) for (const n of op.nodes) moveTo(n, op.p, op.next);
				else for (let i = op.nodes.length - 1; i >= 0; i--) moveTo(op.nodes[i], ...op.from[i]);
			} else if (op.node) {
				const [from, to] = redo ? [op.was, op.now] : [op.now, op.was];
				if (op.node.data.substr(op.at, from.length) === from) op.node.replaceData(op.at, from.length, to);
			} else {
				const v = redo ? op.now : op.was;
				if (v === null) op.el.removeAttribute(op.name);
				else op.el.setAttribute(op.name, v);
			}
		} catch {
			// A change the page's scripts undid already.
		}
	}
}

// beginStep begins recording an edit of host, of typing kind, if it is
// typing, as more of the step typing goes on in, if it is host's and
// still the history's last, or else as a step of its own.
function beginStep(host, kind) {
	const t = openTyping;
	if (kind && t?.host === host && (kind === 'insert' || t.kind === kind) && h.undoTop() === t.id) return recording = t;
	return recording = { id: 0, host, kind, ops: [], before: saveSelection(), after: null };
}

// endStep ends recording step st, which the page's history has if its
// edit was made, typing going on in it if the edit was of typing kind.
function endStep(st, made, kind) {
	recording = null;
	if (!made) return;
	st.after = saveSelection();
	st.kind = kind;
	if (!st.id) {
		st.id = ++undoIds;
		undoSteps.set(st.id, st);
		h.undoPush(ref(st.host), st.id);
	}
	openTyping = kind ? st : null;
}

// recorded makes edit fn of host, of typing kind if it is typing, as a
// step, which the page's history has if fn reports it made the edit.
function recorded(host, kind, fn) {
	const st = beginStep(host, kind);
	let made = false;
	try {
		return made = fn();
	} finally {
		endStep(st, made, kind);
	}
}

// history undoes step id, or with op historyRedo redoes it, putting the
// selection where it was before it or after it, or for historyForget
// forgets it, as the page's history has it.
function history(op, id) {
	const st = undoSteps.get(id);
	if (!st) return false;
	if (op === 'historyForget') {
		undoSteps.delete(id);
		return false;
	}
	const redo = op.endsWith('Redo');
	openTyping = typing = null;
	// A drag and drop's step has the page replay the steps it is made of,
	// then put back the selection of its own.
	if (op.startsWith('historyReplay')) {
		replay(st, redo);
		return true;
	}
	if (op.startsWith('historySelect')) {
		const s = redo ? st.after : st.before;
		if (!s) selection.range = null;
		else if (s[0].isConnected && s[2].isConnected) restoreSelection(s);
		selectionMoved();
		return true;
	}
	replay(st, redo);
	const s = redo ? st.after : st.before;
	if (s && s[0].isConnected && s[2].isConnected) restoreSelection(s);
	else if (st.host.isConnected) setCaret(...firstPos(st.host));
	selectionMoved();
	for (const host of [st.host, ...st.also ?? []]) (byCommand ? fireTrusted : fireNative)(host, new InputEvent('input', { bubbles: true, inputType: op }));
	return true;
}

// byCommand is whether execCommand undoes or redoes, which fires input
// from a script.
let byCommand = false;
function undoCommand(redo) {
	byCommand = true;
	try {
		return h.undo(redo);
	} finally {
		byCommand = false;
	}
}

// Formatting is what the commands of execCommand that style text and
// shape blocks do to editable content, as Chrome does it. A style of text
// wraps the selected text in an element, or with styleWithCSS in a span
// with a style attribute, merged with the same element next to it, and
// comes off where all of the selected text has it: the element the text
// at an end of the selection is in is split there, those above give the
// style to what else they hold instead, and those in the selection lose
// it. At a caret, a style is what the text typed next takes. The
// commands of blocks work on the paragraphs the selection is in: blocks
// of one line, and lines of blocks of more.

let styleWithCSS = false;
// paragraphTag is the element insertParagraph makes for the line it
// splits off in a host, which defaultParagraphSeparator sets.
let paragraphTag = 'div';
// typing is the style the text typed at the caret takes, set where the
// caret was: by command, true or false for one turned on or off, or a
// value.
let typing = null;

const styleAt = n => g.getComputedStyle(n.nodeType === 1 ? n : n.parentNode);
const decorations = n => styleAt(n).getPropertyValue('-webkit-text-decorations-in-effect');

// alignOf is the vertical-align text at node n shows in: that of the
// nearest element up to its block that has one.
function alignOf(n) {
	for (let e = n.nodeType === 1 ? n : n.parentNode; e?.nodeType === 1 && !isBlock(e); e = e.parentNode) {
		const v = g.getComputedStyle(e).verticalAlign;
		if (v !== 'baseline') return v;
	}
	return 'baseline';
}

// backgroundOf is the background color node n shows on: that of the
// nearest element that has one.
function backgroundOf(n) {
	for (let e = n.nodeType === 1 ? n : n.parentNode; e?.nodeType === 1; e = e.parentNode) {
		const v = g.getComputedStyle(e).backgroundColor, c = h.cssColor(v);
		if (c !== -1 && c >>> 24) return v;
	}
	return 'rgba(0, 0, 0, 0)';
}

// legacySize is the font size, 1 to 7, whose px is nearest px.
const legacyPx = [9, 10, 13, 16, 18, 24, 32, 48];
function legacySize(px) {
	px = Math.trunc(px);
	for (let i = 1; i < 7; i++) if (px * 2 < legacyPx[i] + legacyPx[i + 1]) return i;
	return 7;
}
const sizeKeywords = ['x-small', 'small', 'medium', 'large', 'x-large', 'xx-large', 'xxx-large'];

// sizeValue is the font size, 1 to 7, fontSize takes v for, or 0 if it
// takes none: a number, or one added to or taken from 3.
function sizeValue(v) {
	const m = /^[ \t\n\f\r]*([+-]?)([0-9]+)/.exec(v);
	if (!m) return 0;
	const n = m[1] === '+' ? 3 + +m[2] : m[1] === '-' ? 3 - +m[2] : +m[2];
	return Math.min(7, Math.max(1, n));
}

// fontColor is CSS color v as the color of a <font> foreColor makes.
function fontColor(v) {
	const c = h.cssColor(String(v));
	const rgb = [c & 255, c >>> 8 & 255, c >>> 16 & 255], a = c >>> 24;
	if (a === 255) return '#' + rgb.map(x => x.toString(16).padStart(2, '0')).join('');
	return 'rgba(' + rgb.join(', ') + ', ' + Math.round(a / 255 * 1000) / 1000 + ')';
}
const sameColor = (a, b) => h.cssColor(String(a)) === h.cssColor(String(b));
const familyKey = s => String(s).toLowerCase().replace(/["']/g, '').replace(/\s*,\s*/g, ',').trim();

// textStyles are the styles of the commands of execCommand that style
// text: tags, the elements that give one, and prop, the property of a
// style attribute that does, or word, the keyword of it that does; tag,
// the element made to give it, or attr, the attribute of the <font> made
// to; css(v), the value of prop for value v; has(n), whether node n has
// it, or for a style of a value, value(n), its value at n, and same(a,
// b), whether two values are the same; other, the style it takes the
// place of; and input, the input type of the input event it fires.
const textStyles = {
	bold: { tags: ['b', 'strong'], prop: 'font-weight', tag: 'b', css: v => v ? 'bold' : 'normal', has: n => +styleAt(n).fontWeight >= 600, input: 'formatBold' },
	italic: { tags: ['i', 'em'], prop: 'font-style', tag: 'i', css: v => v ? 'italic' : 'normal', has: n => /italic|oblique/.test(styleAt(n).fontStyle), input: 'formatItalic' },
	underline: { tags: ['u'], prop: 'text-decoration-line', word: 'underline', tag: 'u', has: n => decorations(n).includes('underline'), input: 'formatUnderline' },
	strikethrough: { tags: ['s', 'strike'], prop: 'text-decoration-line', word: 'line-through', tag: 'strike', has: n => decorations(n).includes('line-through'), input: 'formatStrikeThrough' },
	subscript: { tags: ['sub'], prop: 'vertical-align', word: 'sub', tag: 'sub', has: n => alignOf(n) === 'sub', other: 'superscript', input: 'formatSubscript' },
	superscript: { tags: ['sup'], prop: 'vertical-align', word: 'super', tag: 'sup', has: n => alignOf(n) === 'super', other: 'subscript', input: 'formatSuperscript' },
	foreColor: { prop: 'color', attr: 'color', value: n => styleAt(n).color, same: sameColor },
	backColor: { prop: 'background-color', value: backgroundOf, same: sameColor },
	fontName: { prop: 'font-family', attr: 'face', value: n => styleAt(n).fontFamily, same: (a, b) => familyKey(a) === familyKey(b) },
	fontSize: { prop: 'font-size', attr: 'size', css: v => sizeKeywords[v - 1], value: n => legacySize(parseFloat(styleAt(n).fontSize)), same: (a, b) => +a === +b },
};
// typingOrder is the order Chrome nests the elements of a typing style
// in, outermost first.
const typingOrder = ['foreColor', 'fontName', 'fontSize', 'backColor', 'bold', 'italic', 'underline', 'strikethrough', 'subscript', 'superscript'];
// removeFormatTags are the elements removeFormat takes away.
const removeFormatTags = new Set('acronym b bdo big cite code dfn em font i ins kbd nobr q s samp small strike strong sub sup tt u var'.split(' '));
const cssOf = (c, v) => textStyles[c].css ? textStyles[c].css(v) : textStyles[c].word ?? String(v);
const decorating = st => st.prop === 'text-decoration-line';

// propOf is the value of the property of element el's style attribute
// that gives the style of command c, or ''.
function propOf(el, c) {
	const st = textStyles[c];
	if (!el.hasAttribute('style')) return '';
	const v = el.style.getPropertyValue(st.prop);
	if (!st.word) return v;
	const words = (v + ' ' + (decorating(st) ? el.style.getPropertyValue('text-decoration') : '')).split(/\s+/);
	return words.includes(st.word) ? st.word : '';
}

// dropProp takes the style of command c out of element el's style
// attribute.
function dropProp(el, c) {
	const st = textStyles[c], s = el.style;
	if (!decorating(st)) {
		s.removeProperty(st.prop);
		return;
	}
	for (const p of ['text-decoration-line', 'text-decoration']) {
		const v = s.getPropertyValue(p);
		if (!v) continue;
		const rest = v.split(/\s+/).filter(w => w && w !== st.word);
		if (rest.length && rest.join(' ') !== 'none') s.setProperty(p, rest.join(' '));
		else s.removeProperty(p);
	}
}

// addProp gives element el the style of command c, of value v, in its
// style attribute.
function addProp(el, c, v) {
	const st = textStyles[c];
	if (decorating(st)) {
		const words = el.style.getPropertyValue(st.prop).split(/\s+/).filter(w => w && w !== 'none');
		if (!words.includes(st.word)) words.push(st.word);
		el.style.setProperty(st.prop, words.join(' '));
	} else el.style.setProperty(st.prop, cssOf(c, v));
}

// gives reports whether element el gives the style of command c: a link,
// for 'link', and the styles removeFormat takes away, for 'removeFormat'.
function gives(el, c) {
	if (el?.nodeType !== 1) return false;
	if (c === 'link') return el.localName === 'a' && el.hasAttribute('href');
	if (c === 'removeFormat') return removeFormatTags.has(el.localName) || Object.keys(textStyles).some(k => propOf(el, k));
	const st = textStyles[c];
	return !!st.tags?.includes(el.localName) || !!st.attr && el.localName === 'font' && el.hasAttribute(st.attr) || !!propOf(el, c);
}

// unwrap puts what element el holds in its place.
const unwrap = el => el.replaceWith(...el.childNodes);
// bare reports whether element el has no attribute but an empty style.
const bare = el => [...el.attributes].every(a => a.name === 'style' && !a.value.trim());

// unwrapStyled puts what element el, which gives a style by its tag,
// holds in its place, or with attributes of its own makes it a span.
function unwrapStyled(el) {
	if (bare(el)) return unwrap(el);
	const s = document.createElement('span');
	for (const a of el.attributes) s.setAttribute(a.name, a.value);
	s.append(...el.childNodes);
	el.replaceWith(s);
}

// take takes the style of command c off element el, which gives it, and
// is the value it gave, unwrapping el where its tag gave it, or a span or
// <font> it leaves with no attribute.
function take(el, c) {
	if (c === 'link') {
		unwrap(el);
		return true;
	}
	let v = true;
	if (c === 'removeFormat') {
		if (removeFormatTags.has(el.localName)) {
			unwrap(el);
			return v;
		}
		for (const k in textStyles) if (propOf(el, k)) dropProp(el, k);
	} else {
		const st = textStyles[c];
		if (st.tags?.includes(el.localName)) {
			unwrapStyled(el);
			return v;
		}
		if (st.attr && el.localName === 'font' && el.hasAttribute(st.attr)) {
			v = el.getAttribute(st.attr);
			if (c === 'fontSize') v = sizeValue(v) || 3;
			el.removeAttribute(st.attr);
		}
		const p = propOf(el, c);
		if (p) {
			v = c === 'fontSize' ? sizeKeywords.indexOf(p) + 1 || legacySize(parseFloat(p) || 16) : p;
			dropProp(el, c);
		}
	}
	if ((el.localName === 'span' || el.localName === 'font') && bare(el)) unwrap(el);
	return v;
}

// wrapper is a new element that gives the style of command c with value
// v: a span with a style attribute with styleWithCSS, for a style turned
// off, or where no element gives it.
function wrapper(c, v) {
	const st = textStyles[c];
	if (!styleWithCSS && v !== false) {
		if (st.tag) return document.createElement(st.tag);
		if (st.attr) {
			const f = document.createElement('font');
			f.setAttribute(st.attr, c === 'foreColor' ? fontColor(v) : String(v));
			return f;
		}
	}
	const s = document.createElement('span');
	s.setAttribute('style', st.prop + ': ' + cssOf(c, v) + ';');
	return s;
}

// identical reports whether a and b are editable elements of the same
// name and attributes, which an edit merges when they meet.
function identical(a, b) {
	if (a?.nodeType !== 1 || b?.nodeType !== 1 || a.localName !== b.localName || a.attributes.length !== b.attributes.length) return false;
	for (const at of a.attributes) if (b.getAttribute(at.name) !== at.value) return false;
	return isEditable(a) && isEditable(b);
}

// surround puts sibling nodes first to last in element el, which it then
// merges with an identical element on either side, and is where they
// are.
function surround(first, last, el) {
	first.before(el);
	for (let c = first; c;) {
		const next = c === last ? null : c.nextSibling;
		el.append(c);
		c = next;
	}
	const nx = el.nextSibling;
	if (identical(el, nx)) {
		nx.prepend(...el.childNodes);
		el.remove();
		el = nx;
	}
	const pv = el.previousSibling;
	if (identical(pv, el)) {
		el.prepend(...pv.childNodes);
		pv.remove();
	}
	return el;
}

// nextNode is the node after n in tree order in root, past what it holds
// with skip.
function nextNode(n, root, skip) {
	if (!skip && n.firstChild) return n.firstChild;
	for (; n && n !== root; n = n.parentNode) if (n.nextSibling) return n.nextSibling;
	return null;
}
const isCharData = n => n.nodeType === 3 || n.nodeType === 4 || n.nodeType === 7 || n.nodeType === 8;
// firstNode is the first node at or after boundary point (n, o), and
// pastNode the first after the range that ends at it.
const firstNode = (n, o, root) => isCharData(n) ? (o < nodeLength(n) ? n : nextNode(n, root, true)) : n.childNodes[o] ?? nextNode(n, root, true);
const pastNode = (n, o, root) => isCharData(n) ? (o > 0 ? nextNode(n, root, true) : n) : n.childNodes[o] ?? nextNode(n, root, true);

// leavesBetween are the text nodes with text and the atoms from (sn, so)
// to (en, eo) in root.
function leavesBetween(sn, so, en, eo, root) {
	const out = [], past = pastNode(en, eo, root);
	for (let n = firstNode(sn, so, root); n && n !== past; n = nextNode(n, root)) {
		if (n.nodeType === 3 ? n.data.length > 0 : n.nodeType === 1 && isAtom(n)) out.push(n);
	}
	return out;
}

// leavesUnder are the text nodes with text and the atoms in n or n.
function leavesUnder(n) {
	if (n.nodeType === 3) return n.data.length ? [n] : [];
	if (n.nodeType !== 1) return [];
	if (isAtom(n)) return [n];
	const out = [];
	for (let c = n.firstChild; c; c = c.nextSibling) out.push(...leavesUnder(c));
	return out;
}

// splitEnds splits the text at the ends of the range from (sn, so) to
// (en, eo) where they fall in it, and is the range's ends then.
function splitEnds(sn, so, en, eo) {
	if (en.nodeType === 3 && eo > 0 && eo < en.data.length) en.splitText(eo);
	if (sn.nodeType === 3 && so > 0 && so < sn.data.length) {
		const t = sn.splitText(so);
		if (en === sn) en = t, eo -= so;
		sn = t, so = 0;
	}
	return [sn, so, en, eo];
}

// splitParent splits the element text t is in before t, at the start of
// a range, or after it, at its end, if it gives the style of command k
// and holds more.
function splitParent(t, k, host, atStart) {
	const p = t.parentNode;
	if (p === host || isBlock(p) || !gives(p, k) || (atStart ? !t.previousSibling : !t.nextSibling)) return;
	const q = p.cloneNode(false);
	p.before(q);
	if (atStart) while (p.firstChild !== t) q.append(p.firstChild);
	else for (let c = p.firstChild; ; c = p.firstChild) {
		q.append(c);
		if (c === t) break;
	}
}

// pushDown takes the style of command k off the elements in host above
// node n that give it, from the highest of them down, giving it instead
// to what else they hold: text by wrapping it, an element with what it
// holds by its style attribute. A link and what removeFormat takes away
// are given as copies of the element instead.
function pushDown(n, k, host) {
	let top = null;
	for (let a = n.parentNode; a && a !== host; a = a.parentNode) if (gives(a, k)) top = a;
	for (let cur = top; cur && cur !== n;) {
		const kids = [...cur.childNodes];
		let copy = null, v = null;
		if (gives(cur, k)) {
			if (k === 'link' || k === 'removeFormat') {
				copy = cur.cloneNode(false);
				copy.removeAttribute('id');
				if (k === 'link') copy.removeAttribute('style');
			}
			v = take(cur, k);
		}
		let next = null;
		for (const c of kids) {
			if (!c.parentNode) continue;
			const path = c === n || c.contains(n);
			if (copy) {
				if (!path) surround(c, c, copy.cloneNode(false));
			} else if (v !== null && c !== n) give(c, k, v);
			if (path) next = c;
		}
		cur = next;
	}
}

// give gives node n the style of command k, of value v, that an element
// above it pushed down.
function give(n, k, v) {
	if (n.nodeType === 3) {
		if (/[^ \t\n\r\f]/.test(n.data) || keepsSpaces(n.parentNode)) surround(n, n, wrapper(k, v));
	} else if (n.nodeType === 1) {
		if (n.firstChild || isBlock(n)) addProp(n, k, v);
		else surround(n, n, wrapper(k, v));
	}
}

// wholeIn are the elements wholly between (sn, so) and (en, eo) in root,
// in tree order.
function wholeIn(sn, so, en, eo, root) {
	const out = [], past = pastNode(en, eo, root);
	for (let n = firstNode(sn, so, root); n && n !== past; n = nextNode(n, root)) {
		if (n.nodeType === 1 && comparePoints(sn, so, n.parentNode, indexOf(n)) <= 0 && comparePoints(n.parentNode, indexOf(n) + 1, en, eo) <= 0) out.push(n);
	}
	return out;
}

// wraps reports whether the run of siblings a to b needs wrapping to have
// the style of command c with value v: whether text or an atom in it
// lacks it.
function wraps(a, b, c, v) {
	const st = textStyles[c];
	for (let n = a; ; n = n.nextSibling) {
		for (const l of leavesUnder(n)) if (st.value ? !st.same(st.value(l), v) : st.has(l) !== v) return true;
		if (n === b) return false;
	}
}

// styleRuns wraps the runs of siblings from node from to node past in
// host that need it in an element that gives the style of command c with
// value v, or for 'link' in a link to v.
function styleRuns(host, c, v, from, past) {
	const runs = [];
	for (let n = from; n && n !== past;) {
		if (n.nodeType !== 1 && n.nodeType !== 3) {
			n = nextNode(n, host, true);
			continue;
		}
		if (n.nodeType === 1 && (isBlock(n) || past && n.contains(past)) || !rendered(n)) {
			n = nextNode(n, host);
			continue;
		}
		let last = n;
		for (let s = n.nextSibling; s && s !== past && !(past && s.contains(past)) && !isBlock(s); s = s.nextSibling) last = s;
		if (c === 'link' || wraps(n, last, c, v)) runs.push([n, last]);
		n = nextNode(last, host, true);
	}
	for (const [a, b] of runs) {
		let el;
		if (c === 'link') {
			el = document.createElement('a');
			el.setAttribute('href', v);
		} else el = wrapper(c, v);
		surround(a, b, el);
	}
}

// mergeEnds merges the element text or atom first starts and the one
// last ends with an identical one next to it.
function mergeEnds(first, last, host) {
	let el = first;
	if (el.nodeType === 3 || isAtom(el)) el = el.previousSibling ? null : el.parentNode;
	if (el && el !== host && identical(el.previousSibling, el)) el.prepend(...el.previousSibling.childNodes), el.previousSibling.remove();
	el = last;
	if (el.nodeType === 3 || isAtom(el)) el = el.nextSibling ? null : el.parentNode;
	if (el && el !== host && identical(el, el.nextSibling)) el.nextSibling.prepend(...el.childNodes), el.remove();
}

// restyle gives the text from (sn, so) to (en, eo) in host the style of
// command c with value v, or with remove takes it away, and is the first
// and last text or atom it styled. c may be 'link', for a link to v, or
// 'removeFormat'.
function restyle(host, c, v, remove, sn, so, en, eo) {
	const st = textStyles[c], osn = sn;
	const inText = [sn.nodeType === 3, en.nodeType === 3];
	[sn, so, en, eo] = splitEnds(sn, so, en, eo);
	const leaves = leavesBetween(sn, so, en, eo, host);
	if (!leaves.length) return null;
	const first = leaves[0], last = leaves.at(-1);
	const whole = wholeIn(sn, so, en, eo, host);
	const off = remove ? [c] : st?.other ? [st.other] : st?.value || c === 'link' ? [c] : [];
	for (const k of off) {
		if (inText[0]) splitParent(first, k, host, true);
		if (inText[1]) splitParent(last, k, host, false);
		pushDown(first, k, host);
		pushDown(last, k, host);
	}
	if (first !== last) for (let n = nextNode(first, host); n && n !== last; n = nextNode(n, host)) if (n.nodeType === 1 && !n.contains(last)) whole.push(n);
	const takeOff = remove ? [c] : st?.other ? [c, st.other] : [c];
	for (const el of new Set(whole)) for (const k of takeOff) if (el.isConnected && gives(el, k)) take(el, k);
	let from = first;
	if (!inText[0]) while (from.parentNode !== host && !from.previousSibling && !isBlock(from.parentNode) && osn !== from.parentNode && osn.contains(from.parentNode)) from = from.parentNode;
	const past = nextNode(last, host, true);
	if (!remove) styleRuns(host, c, v, from, past);
	else if (st?.css && leaves.some(l => l.nodeType === 3 && st.has(l))) styleRuns(host, c, false, from, past);
	mergeEnds(first, last, host);
	return [first, last];
}

// selectBetween selects from the start of node first to the end of node
// last.
function selectBetween(first, last, forward = true) {
	const r = newRange();
	if (first.nodeType === 3) r.setStart(first, 0);
	else r.setStart(first.parentNode, indexOf(first));
	if (last.nodeType === 3) r.setEnd(last, last.data.length);
	else r.setEnd(last.parentNode, indexOf(last) + 1);
	selection.range = r, selection.forward = forward;
}

// typingAt is the typing style, if the caret is still where it was set.
function typingAt() {
	const r = selection.range;
	if (typing && r?.collapsed && r.startContainer === typing.n && r.startOffset === typing.o) return typing;
	typing = null;
	return null;
}

// setTyping has the text typed at the caret take the style of command c
// with value v.
function setTyping(c, v) {
	const [n, o] = caret();
	const t = typingAt() ?? (typing = { n, o, styles: new Map() });
	const other = textStyles[c].other;
	if (other) t.styles.delete(other);
	t.styles.set(c, v);
}

// styleTyped gives text node t, where text was typed from a to b, typing
// style ty, as Chrome does but for the styles it has there already, bold
// turned off being never one, in one <font> for those of a <font>.
function styleTyped(host, ty, t, a, b) {
	const keep = typingOrder.filter(c => {
		if (!ty.styles.has(c)) return false;
		const v = ty.styles.get(c), st = textStyles[c];
		if (st.value) return !st.same(st.value(t), v);
		return v ? !st.has(t) : c === 'bold' || st.has(t);
	});
	if (!keep.length) {
		typing = { n: t, o: b, styles: ty.styles };
		return;
	}
	const [x] = splitEnds(t, a, t, b);
	for (const c of keep) {
		const v = ty.styles.get(c);
		restyle(host, c, v, v === false, x, 0, x, x.data.length);
	}
	let f = x.parentNode;
	while (f !== host && f.localName !== 'font') f = f.parentNode;
	while (f.localName === 'font' && f.parentNode.localName === 'font' && f.parentNode.childNodes.length === 1) {
		const outer = f.parentNode;
		for (const at of f.attributes) outer.setAttribute(at.name, at.value);
		unwrap(f);
		f = outer;
	}
	setCaret(x, x.data.length);
	typing = { n: x, o: x.data.length, styles: ty.styles };
}

// stateOf is whether the selected text has the style of command c: true,
// false or 'mixed'.
function stateOf(c) {
	const r = selection.range, st = textStyles[c];
	if (!r) return false;
	if (r.collapsed) {
		const t = typingAt();
		if (t?.styles.has(c)) return t.styles.get(c);
		if (st.other && t?.styles.get(st.other)) return false;
		return st.has(r.startContainer);
	}
	const host = editingHost(r.startContainer) ?? document.documentElement;
	const ls = leavesBetween(r.startContainer, r.startOffset, r.endContainer, r.endOffset, host).filter(l => l.nodeType !== 3 || rendered(l));
	if (!ls.length) return st.has(r.startContainer);
	const n = ls.filter(st.has).length;
	return n === ls.length ? true : n ? 'mixed' : false;
}

// valueOf is the value of the style of command c where the selection
// starts.
function valueOf(c) {
	const r = selection.range, st = textStyles[c];
	if (!r) return '';
	const t = r.collapsed ? typingAt() : null;
	if (t?.styles.has(c)) return String(t.styles.get(c));
	let n = r.startContainer;
	if (!r.collapsed) {
		const host = editingHost(n) ?? document.documentElement;
		n = leavesBetween(n, r.startOffset, r.endContainer, r.endOffset, host)[0] ?? n;
	}
	return String(st.value(n));
}

// formatText runs command c, which styles text, with value v, in host,
// reporting whether it styled text, which a caret does not: it sets the
// style typed there.
function formatText(host, c, v) {
	const st = textStyles[c];
	if (st.value) {
		if (c === 'fontSize') v = sizeValue(v);
		else v = String(v);
	} else v = stateOf(c) !== true;
	if (collapsed()) {
		setTyping(c, v);
		return false;
	}
	const r = selection.range, fwd = selection.forward;
	const sel = saveSelection(), beside = [r.startContainer.childNodes[r.startOffset], r.endContainer.childNodes[r.endOffset - 1]];
	const got = restyle(host, c, v, v === false, r.startContainer, r.startOffset, r.endContainer, r.endOffset);
	if (got) selectBetween(got[0], got[1], fwd);
	// An end before or after a table stays there, as Chrome's, which does
	// not go into one.
	const isTable = n => n?.nodeType === 1 && /^(table|inline-table)$/.test(g.getComputedStyle(n).display);
	const keep = [isTable(beside[0]) && beside[0] === sel[0].childNodes?.[sel[1]], isTable(beside[1]) && beside[1] === sel[2].childNodes?.[sel[3] - 1]];
	if (got && (keep[0] || keep[1])) {
		const a = selection.range, k = newRange();
		k.setStart(...keep[0] ? [sel[0], sel[1]] : [a.startContainer, a.startOffset]);
		k.setEnd(...keep[1] ? [sel[2], sel[3]] : [a.endContainer, a.endOffset]);
		selection.range = k, selection.forward = fwd;
	}
	return true;
}

// createLink links the selected text in host to url, or at a caret puts
// a link to it with it as its text, reporting whether it did.
function createLink(host, url) {
	if (!url) return false;
	if (collapsed()) {
		const [n, o] = caret();
		const a = document.createElement('a');
		a.setAttribute('href', url);
		a.append(url);
		insertAt(a, n, o);
		selectBetween(a.firstChild, a.firstChild);
		return true;
	}
	const r = selection.range, fwd = selection.forward;
	const got = restyle(host, 'link', url, false, r.startContainer, r.startOffset, r.endContainer, r.endOffset);
	if (got) selectBetween(got[0], got[1], fwd);
	return true;
}

// unformat takes the links away from the selected text in host, for
// 'link', or the styles removeFormat does, reporting whether it did,
// which needs a range selected.
function unformat(host, c) {
	if (collapsed()) return false;
	const r = selection.range, fwd = selection.forward;
	const got = restyle(host, c, null, true, r.startContainer, r.startOffset, r.endContainer, r.endOffset);
	if (got) selectBetween(got[0], got[1], fwd);
	return true;
}

// endOf is the place right after the content of node n.
function endOf(n) {
	if (n.nodeType === 3) return [n, n.data.length];
	if (n.nodeType !== 1 || isAtom(n) || !n.firstChild) return [n.parentNode, indexOf(n) + 1];
	return lastPos(n);
}

// insertHTML puts the content of markup html in place of the selection in
// host, its scripts not run, as insertFragment does.
function insertHTML(host, html) {
	if (!collapsed()) deleteSelected(host);
	const t = document.createElement('template');
	t.innerHTML = html;
	const f = t.content, z = f.lastChild;
	if (z?.nodeType === 3 && !z.data.trim() && isBlock(z.previousSibling) && failsAtEnd(host, f)) return false;
	insertFragment(host, f, false, true);
	return true;
}

// failsAtEnd puts what fragment f holds after the line in host the caret
// ends, as it is, reporting whether it did: Chrome's insertion of markup
// that ends in white space after a block fails at the end of a line,
// after it has put its blocks there, the caret where it was.
function failsAtEnd(host, f) {
	const [n, o] = caret(), b = blockOf(n, host), line = lineOf(n, o, b);
	const le = line.last ? [b, indexOf(line.last) + 1] : [n, o];
	if (showsBetween(n, o, ...le)) return false;
	cleanFragment(f);
	if (b !== host) b.after(f);
	else insertAt(f, ...le);
	return true;
}

// keptBlocks are the blocks whose lines stay as they are when they go in,
// never joining the lines they land next to, as Chrome keeps lists,
// tables, quotes and rules; a heading joins only a heading's.
const keptBlocks = new Set('blockquote dd dl dt hr li ol table tbody td tfoot th thead tr ul'.split(' '));
const isHeading = n => /^h[1-6]$/.test(n?.localName);
// lineHolders are the blocks lines go into rather than split them, with
// the host.
const lineHolders = new Set('li td th dd dt'.split(' '));
// lineHoldersOff has a list item split, for a list that goes into one.
let lineHoldersOff = false;
const keepsWhite = n => /^(pre|textarea|listing|plaintext|xmp)$/.test(n.localName);

// cleanFragment drops from fragment f what Chrome does not insert of it:
// comments, unless keepComments, style sheets and what belongs in a head,
// spans that carry nothing, and white space that does not show at the
// ends of blocks and between them.
function cleanFragment(f, keepComments = false) {
	const walk = n => {
		for (let c = n.firstChild; c;) {
			const next = c.nextSibling;
			if (c.nodeType === 8 && !keepComments || c.nodeType === 7) c.remove();
			else if (c.nodeType === 1) {
				if (/^(style|meta|title|link|base)$/.test(c.localName)) c.remove();
				else if (c.localName !== 'template') {
					walk(c);
					if (c.localName === 'span' && !c.attributes.length) c.replaceWith(...c.childNodes);
				}
			}
			c = next;
		}
	};
	walk(f);
	const ws = /^[ \t\n\r\f]*$/;
	const trim = n => {
		const blocks = [...n.childNodes].some(isBlock);
		for (let c = n.firstChild; c;) {
			const next = c.nextSibling;
			if (c.nodeType === 3 && ws.test(c.data) && (blocks || n.nodeType === 1)) {
				const p = c.previousSibling;
				// Chrome keeps it between the blocks of what goes in.
				if (!p || !next || n !== f && (isBlock(p) || isBlock(next))) c.remove();
			}
			c = next;
		}
		if (n.nodeType === 1 && !keepsWhite(n)) {
			for (let c = n.firstChild; c; c = c.nextSibling) {
				if (c.nodeType === 3 && (!c.previousSibling || isBlock(c.previousSibling))) c.data = c.data.replace(/^[ \t\n\r\f]+/, '');
				if (c.nodeType === 3 && (!c.nextSibling || isBlock(c.nextSibling))) c.data = c.data.replace(/[ \t\n\r\f]+$/, '');
			}
			for (let c = n.firstChild; c;) {
				const next = c.nextSibling;
				if (c.nodeType === 3 && !c.data) c.remove();
				c = next;
			}
		}
		for (const c of n.childNodes) if (isBlock(c) && !keepsWhite(c)) trim(c);
	};
	trim(f);
}

// hasLines reports whether fragment f holds a block or, unless blocks is
// set, a line break.
function hasLines(f, blocks) {
	for (let n = f.firstChild; n; n = nextNode(n, f, isAtom(n))) if (isBlock(n) || !blocks && isBr(n)) return true;
	return false;
}

// insertionPoint is boundary point (n, o) in block b moved out of the
// inline elements around it that style it, splitting them, and out of a
// link at its ends but for text alone, or always for blocks; for a drop,
// only out of those it is at an end of.
function insertionPoint(n, o, b, single, blocks) {
	while (n !== b) {
		if (n.nodeType === 3) {
			const p = n.parentNode;
			if (p === b || dropping && !blocks && o > 0 && o < n.data.length) return [n, o];
			if (p.localName === 'a' && !blocks && (single || o > 0 && o < n.data.length)) return [n, o];
			if (o === 0) o = indexOf(n);
			else if (o === n.data.length) o = indexOf(n) + 1;
			else {
				n.splitText(o);
				o = indexOf(n) + 1;
			}
			n = p;
			continue;
		}
		const atStart = !showsBetween(n, 0, n, o), atEnd = !showsBetween(n, o, n, n.childNodes.length);
		if ((n.localName === 'a' || dropping) && !blocks && (single || !atStart && !atEnd)) return [n, o];
		const p = n.parentNode, i = indexOf(n);
		if (atStart) o = i;
		else if (atEnd) o = i + 1;
		else {
			const c = n.cloneNode(false);
			while (n.childNodes[o]) c.append(n.childNodes[o]);
			n.after(c);
			o = i + 1;
		}
		n = p;
	}
	return [n, o];
}

// lineDown is the first line down in node x, or with last its last: the
// run of inline nodes it starts or ends with, down in its first or last
// blocks, which chain lists, with the <br> that ends it; or null for none.
function lineDown(x, last) {
	const chain = [];
	while (isBlock(x) && !isAtom(x)) {
		chain.push(x);
		let c = last ? x.lastChild : x.firstChild;
		if (last && isBr(c) && c.previousSibling && !isBlock(c.previousSibling) && !isBr(c.previousSibling)) c = c.previousSibling;
		if (!c) return null;
		x = c;
	}
	if (isBlock(x) || isBr(x)) return null;
	const inLine = c => c && !isBlock(c) && !isBr(c);
	let first = x, end = x;
	if (last) while (inLine(first.previousSibling)) first = first.previousSibling;
	else while (inLine(end.nextSibling)) end = end.nextSibling;
	return { first, last: end, br: isBr(end.nextSibling) ? end.nextSibling : null, chain };
}

// takeLine takes the nodes of line l out of the tree, with the <br> that
// ends it, but for one that ends what went into c or with keep, and the
// blocks that leaves empty, reporting them, and the nodes that were around
// them in c if it was c they left.
function takeLine(l, c, keep) {
	const nodes = [];
	for (let x = l.first; ; x = x.nextSibling) {
		nodes.push(x);
		if (x === l.last) break;
	}
	let p = l.first.parentNode, prev = l.first.previousSibling, next = l.last.nextSibling;
	if (l.br && !keep && (l.br.parentNode !== c || l.br.nextSibling)) {
		if (next === l.br) next = l.br.nextSibling;
		l.br.remove();
	}
	for (const x of nodes) {
		x.remove();
		// Chrome moves a line as markup it writes anew.
		if (x.nodeType === 1) for (const el of [x, ...x.querySelectorAll('[style]')]) if (el.hasAttribute('style')) el.setAttribute('style', el.style.cssText);
	}
	while (p !== c && !p.firstChild) {
		const up = p.parentNode;
		prev = p.previousSibling, next = p.nextSibling;
		p.remove();
		p = up;
	}
	return { nodes, prev, next, at: p === c };
}

// insertFragment puts the nodes of fragment f in place of the caret in
// host, as Chrome's ReplaceSelectionCommand does, with the caret after
// the last of them that shows. Text alone goes into the text there, and
// anything else out of the inline elements around the caret that style
// it, which it splits. Lines or blocks split the block the caret is in,
// but for a list item, a cell or host; then the first line of what went
// in joins the line before the caret, and its last the line after, if
// the caret was not at the start or end of its own, the blocks they were
// in left out, but for lists, tables, quotes and rules, and headings
// that do not land in one; where a block taken out leaves two lines one,
// a <br> keeps them two. With endBreak, as for pasted text that ends in a
// line break, its last line joins none, and endLine ends it. With
// comments, markup with no lines keeps its comments, as Chrome's
// insertHTML does: where they go in, but in a block, whose line Chrome
// moves without them, where blockComments puts them.
function insertFragment(host, f, endBreak = false, comments = false) {
	if (!f.firstChild) return;
	const single = f.childNodes.length === 1 && f.firstChild.nodeType === 3;
	let [n, o] = caret();
	const n0 = n, o0 = o;
	let b = blockOf(n, host);
	if (!single && b !== host && n !== b && b.parentNode === host && !keptBlocks.has(b.localName) && !lineHolders.has(b.localName) &&
		hasLines(f, true) && [...b.childNodes].some(x => isBr(x) && showsBetween(b, indexOf(x) + 1, b, b.childNodes.length))) {
		// Chrome takes apart a block a line break parts that blocks go into,
		// its lines left in its place with a line break after them.
		b.after(document.createElement('br'));
		b.replaceWith(...b.childNodes);
		b = host;
	}
	// The inline elements the caret is in, from the innermost, unless it is
	// at their start.
	let styled = [];
	for (let e = n.nodeType === 3 ? n.parentNode : n; e !== b; e = e.parentNode) styled.push(e);
	if (styled.length && !showsBetween(styled.at(-1), 0, n, o)) styled = [];
	const atBlockStart = b !== host && !showsBetween(b, 0, n, o);
	// Chrome moves the line inline content goes into, writing it anew, but
	// in host or a list item.
	const movesLine = b !== host && b.localName !== 'li';
	if (!single) cleanFragment(f, comments && !hasLines(f) && (!lineHolders.has(b.localName) || b.localName === 'li'));
	if (!f.firstChild) return;
	if (b.localName === 'li' && f.childNodes.length === 1 && /^(ul|ol)$/.test(f.firstChild.localName)) {
		const list = f.firstChild;
		list.replaceWith(...list.childNodes);
		lineHoldersOff = true;
	}
	const ins = [...f.childNodes];
	const lone = ins.length === 1 && ins[0].nodeType === 3;
	const line = lineOf(n, o, b);
	const ls = line.first ? [b, indexOf(line.first)] : [n, o], le = line.last ? [b, indexOf(line.last) + 1] : [n, o];
	const atLineStart = !showsBetween(ls[0], ls[1], n, o), atLineEnd = !showsBetween(n, o, le[0], le[1]);
	if (atLineStart && atLineEnd && line.br && isPlaceholder(line.br)) {
		if (n === b && o > indexOf(line.br)) o--;
		line.br.remove();
	}
	const showsNothing = !ins.some(x => x.nodeType !== 8 && shows(x));
	if (showsNothing && !atLineStart && !atLineEnd && line.last && !lineHolders.has(b.localName) && (movesLine || ins.some(x => x.nodeType === 1))) {
		// What goes in mid-line shows nothing: Chrome puts it after the
		// line, splitting its block there, and the caret on an empty line
		// after it.
		const at = line.br ?? line.last.nextSibling;
		if (b === host) {
			const ref = at ?? b.appendChild(document.createElement('br'));
			b.insertBefore(f, ref);
			setCaret(b, indexOf(ref));
		} else {
			const nb = b.cloneNode(false);
			for (let x = at; x;) {
				const next = x.nextSibling;
				nb.append(x);
				x = next;
			}
			if (!nb.firstChild) nb.append(document.createElement('br'));
			b.after(f, nb);
			setCaret(nb, 0);
		}
		return;
	}
	const lines = !single && hasLines(f);
	[n, o] = insertionPoint(n, o, b, single, lines && hasLines(f, true));
	if (lone && n.nodeType === 3) {
		const s = ins[0].data;
		// Text that markup came down to joins the text before it alone, but
		// in a line Chrome moves.
		if (!single && !movesLine && o > 0 && o < n.data.length) n.splitText(o);
		n.insertData(o, s);
		let e = o + s.length;
		const next = n.nextSibling;
		if (e === n.data.length && !keepsSpaces(n.parentNode) && (!next || isBlock(next) || isBr(next))) e = Math.min(e, caretMax(n));
		setCaret(n, e);
		return;
	}
	if (n.nodeType === 3) {
		if (o === 0) o = indexOf(n);
		else if (o === n.data.length) o = indexOf(n) + 1;
		else {
			n.splitText(o);
			o = indexOf(n) + 1;
		}
		n = n.parentNode;
	}
	const split = lines && b !== host && (!lineHolders.has(b.localName) || lineHoldersOff) && n === b && showsBetween(b, 0, b, b.childNodes.length);
	lineHoldersOff = false;
	let c = n, ref = n.childNodes[o] ?? null, prevBlock = null, nextBlock = null;
	if (split) {
		const before = showsBetween(b, 0, b, o), after = showsBetween(b, o, b, b.childNodes.length);
		c = b.parentNode;
		if (!before) ref = nextBlock = b;
		else if (!after) ref = b.nextSibling, prevBlock = b;
		else {
			const nb = b.cloneNode(false);
			while (b.childNodes[o]) nb.append(b.childNodes[o]);
			b.after(nb);
			ref = nextBlock = nb, prevBlock = b;
			// The split ends the line now, not the <br> it was at.
			if (isBr(nb.firstChild)) nb.firstChild.remove();
			else if (isBr(b.lastChild) && !isPlaceholder(b.lastChild)) b.lastChild.remove();
		}
	}
	c.insertBefore(f, ref);
	const before = ins[0].previousSibling;
	const lastShown = ins.findLast(x => x.isConnected && x.nodeType !== 8 && rendered(x)) ?? ins.at(-1);
	// The end of what went in: a place in text, (en, eo), or else the end
	// of node endAt, found once all is in place.
	let en = null, eo = 0, endAt = null;
	const endAfter = z => {
		const [p, q] = endOf(z);
		if (p.nodeType === 3) en = p, eo = q, endAt = null;
		else endAt = z;
	};
	endAfter(lastShown);
	// join joins text node z to text node a before it, reporting what is
	// left of them.
	const join = (a, z) => {
		if (a?.nodeType !== 3 || z?.nodeType !== 3) return z;
		const off = a.data.length;
		a.appendData(z.data);
		z.remove();
		if (!endAt && en === z) en = a, eo += off;
		return a;
	};
	const mergeable = l => l.chain.every(x => !keptBlocks.has(x.localName) && (!isHeading(x) || isHeading(b)));
	const leadsText = x => {
		while (x.nodeType === 1 && !isAtom(x) && x.firstChild) x = x.firstChild;
		return x.nodeType === 3;
	};
	const inline = x => x && !isBlock(x) && !isBr(x) && shows(x);
	// Blocks that show nothing are no line of what goes in.
	const s0 = ins.find(x => !(isBlock(x) && !shows(x))) ?? ins[0];
	const fl = lineDown(s0, false), ll = isBr(ins.at(-1)) ? null : lineDown(ins.at(-1), true);
	if (fl && !fl.chain.length) {
		// A line of what goes in, not in a block of it, ends where it does.
		const mine = new Set(ins), inLine = x => mine.has(x) && !isBlock(x) && !isBr(x);
		let e = fl.first;
		while (inLine(e.nextSibling)) e = e.nextSibling;
		fl.last = e, fl.br = isBr(e.nextSibling) && mine.has(e.nextSibling) ? e.nextSibling : null;
	}
	const oneLine = fl && ll && fl.first === ll.first && fl.last === ll.last;
	let first = ins[0], moved = null;
	if (!atLineStart && fl && (fl.chain.length || split || s0 !== ins[0]) && mergeable(fl) && leadsText(fl.first)) {
		const endGone = fl.br === lastShown && (fl.br.parentNode !== c || fl.br.nextSibling);
		const t = takeLine(fl, c);
		moved = t.nodes;
		if (split) {
			const into = lastBlock(prevBlock);
			if (into.lastChild && isPlaceholder(into.lastChild)) into.lastChild.remove();
			const prev = into.lastChild;
			into.append(...moved);
			moved[0] = first = join(prev, moved[0]);
		} else {
			const at = t.at && s0 === ins[0] ? t.next : ins[0];
			for (const x of moved) c.insertBefore(x, at);
			moved[0] = first = join(moved[0].previousSibling, moved[0]);
			if (inline(moved.at(-1).nextSibling)) insertAt(document.createElement('br'), ...endOf(moved.at(-1)));
		}
		if (oneLine || endGone) endAfter(moved.at(-1));
	}
	if (!endBreak && !atLineEnd && ll && mergeable(ll)) {
		if (oneLine && moved) {
			const z = moved.at(-1);
			let next = null, keep = false;
			if (split) next = nextBlock && lineDown(nextBlock, false);
			else {
				const junction = isBr(z.nextSibling) ? z.nextSibling : null;
				const x = junction ? junction.nextSibling : z.nextSibling;
				if (inline(x)) next = lineDown(x, false);
				if (next?.br && junction) junction.remove(), keep = true;
			}
			if (next) {
				const t = takeLine(next, c, keep);
				z.after(...t.nodes);
				join(z, t.nodes[0]);
			}
		} else if (ll.chain.length || split) {
			const dest = split ? nextBlock && lineDown(nextBlock, false)?.first : ref;
			const t = takeLine(ll, c);
			let prev = t.prev;
			// White space kept between blocks that leaves two lines one goes,
			// as Chrome has a line break there.
			if (t.at && prev?.nodeType === 3 && !prev.data.trim() && inline(prev.previousSibling) && inline(t.next)) {
				const p = prev.previousSibling;
				prev.remove();
				prev = p;
			}
			if (t.at && inline(prev) && inline(t.next)) {
				const br = document.createElement('br');
				insertAt(br, ...endOf(prev));
				// Chrome leaves a line break in the style the caret was in
				// before it.
				if (b === host && styled.length && !styled.some(e => e.localName === 'a')) {
					let x = document.createElement('br');
					for (const e of styled) {
						const c = e.cloneNode(false);
						c.append(x);
						x = c;
					}
					br.before(x);
				}
			}
			if (dest?.isConnected) dest.before(...t.nodes);
			else if (nextBlock?.isConnected) firstBlock(nextBlock).prepend(...t.nodes);
			else c.append(...t.nodes);
			let z = t.nodes.at(-1);
			endAfter(z);
			// White space kept between blocks joins the line that lands after it.
			const pw = t.nodes[0].previousSibling;
			if (pw?.nodeType === 3 && !pw.data.trim()) {
				const j = join(pw, t.nodes[0]);
				if (t.nodes.length === 1) z = j;
			}
			if (t.nodes.length === 1) join(z, z.nextSibling);
		}
	}
	let head = first;
	if (first?.isConnected) {
		// Chrome joins the text nodes around where what went in starts: the
		// text before it, or, with nothing that shows before it on its
		// line, the first it put in, that only comments come before.
		const p = first.previousSibling;
		const shownBefore = x => {
			for (; x; x = x.previousSibling) {
				if (isBr(x) || isBlock(x)) return false;
				if (shows(x)) return true;
			}
			return false;
		};
		if (p?.nodeType === 3) head = join(p, first);
		else if (!shownBefore(p)) {
			const t = first.nodeType === 3 ? first : ins.find(x => x.isConnected && x.nodeType !== 8 && !(isBlock(x) && !shows(x)));
			if (t?.nodeType === 3) join(t, t.nextSibling);
		}
	}
	let outComments = null, gap = false, hadComments = false;
	if (!lines && movesLine) {
		const unshown = x => x.nodeType === 8 || x.localName === 'script';
		const i0 = ins.findIndex(x => !unshown(x)), i1 = ins.findLastIndex(x => !unshown(x));
		gap = ins.some((x, i) => i > i0 && i < i1 && unshown(x));
		// Inline content that goes into a block's line is that line's
		// anew, as Chrome moves it there: its scripts and comments are gone
		// and its texts join.
		outComments = ins.filter(x => x.nodeType === 8 && x.isConnected);
		hadComments = outComments.length > 0;
		for (const x of ins) {
			if (x.nodeType === 8 || x.localName === 'script') x.remove();
			else if (x.nodeType === 1) {
				for (const s of x.querySelectorAll('script')) s.remove();
				hadComments = dropComments(x) || hadComments;
			}
		}
		let z = null;
		for (const x of ins) if (x.isConnected) z = join(x.previousSibling, x);
		if (!z && head?.isConnected) z = head;
		if (!z && before?.isConnected) z = before;
		if (z) join(z, z.nextSibling);
		// A cell Chrome ends with a line break.
		if (/^t[dh]$/.test(b.localName) && !isBr(b.lastChild)) b.append(document.createElement('br'));
	}
	if (!split && line.br?.isConnected && isBlock(line.br.previousSibling)) line.br.remove();
	if (hadComments) blockComments(b, outComments, ins, atBlockStart, line.br);
	// Where what went in shows nothing, the caret stays where it was.
	if (showsNothing && n0.isConnected) en = n0, eo = Math.min(o0, nodeLength(n0)), endAt = null;
	if (endAt) [en, eo] = endAt.isConnected ? endOf(endAt) : caret();
	if (endAt === lastShown && isBr(lastShown) && lastShown.isConnected) {
		const br = lastShown, after = br.nextSibling;
		if (after && shows(after)) [en, eo] = isBlock(after) ? firstPos(firstBlock(after)) : downPos(br.parentNode, indexOf(br) + 1);
		else [en, eo] = br.previousSibling?.nodeType === 3 ? [br.previousSibling, br.previousSibling.data.length] : [br.parentNode, indexOf(br)];
	}
	setCaret(en, eo);
	// Chrome selects the rest of the line after what went in, when a script
	// or comment it dropped came between what went into a line it moved.
	if (gap && !atBlockStart && !atLineEnd && en.nodeType === 3 && eo < en.data.length) {
		const r = newRange();
		r.setStart(en, eo);
		r.setEnd(en, en.data.length);
		selection.range = r, selection.forward = true;
	}
	if (endBreak) endLine(host, atLineEnd);
}

// dropComments takes the comments out of element el, reporting whether
// it had any.
function dropComments(el) {
	let had = false;
	for (let c = el.firstChild; c;) {
		const next = c.nextSibling;
		if (c.nodeType === 8) c.remove(), had = true;
		else if (c.nodeType === 1) had = dropComments(c) || had;
		c = next;
	}
	return had;
}

// blockComments puts comments cs, which markup ins held, out of block b
// its line went into, as Chrome leaves them, but those between content
// that shows, which are gone: before b if the caret was at its start, the
// comments that come before that content only if something shows before
// b; or else after the line, which br ended, splitting b there, as any
// comment that went in does.
function blockComments(b, cs, ins, atStart, br) {
	const lead = ins.findIndex(x => x.nodeType !== 8), trail = ins.findLastIndex(x => x.nodeType !== 8);
	cs = cs.filter(c => lead < 0 || ins.indexOf(c) < lead || ins.indexOf(c) > trail);
	if (atStart) {
		if (!cs.length) return;
		let p = b.previousSibling;
		while (p && !shows(p)) p = p.previousSibling;
		b.before(...(p || lead < 0 ? cs : cs.filter(c => ins.indexOf(c) > lead)));
		return;
	}
	if (br?.parentNode === b && showsBetween(b, indexOf(br) + 1, b, b.childNodes.length)) {
		const nb = b.cloneNode(false);
		while (br.nextSibling) nb.append(br.nextSibling);
		br.remove();
		b.after(...cs, nb);
		return;
	}
	b.after(...cs);
}

// insertAtom puts element el in place of the selection in host, with the
// caret after it.
function insertAtom(host, el) {
	if (!collapsed()) deleteSelected(host);
	insertAt(el, ...caret());
	setCaret(el.parentNode, indexOf(el) + 1);
	return true;
}

// transpose swaps the characters on either side of the caret in host,
// or the two before it at the end of its text, firing beforeinput, and
// input by fire, as Chrome does.
function transpose(host, fire) {
	if (!collapsed()) return false;
	const [n, o] = caret();
	if (n.nodeType !== 3) return false;
	const a = o === n.data.length ? o - 1 : o;
	if (a < 1 || a >= n.data.length) return false;
	const s = n.data[a] + n.data[a - 1];
	if (!fireTrusted(host, new InputEvent('beforeinput', { bubbles: true, cancelable: true, inputType: 'insertTranspose', data: s }))) return true;
	n.replaceData(a - 1, 2, s);
	setCaret(n, a + 1);
	fire('insertTranspose', null);
	return true;
}

// The selection as it was, which a command that moves what it is in puts
// back.
const saveSelection = () => { const r = selection.range; return r && [r.startContainer, r.startOffset, r.endContainer, r.endOffset, selection.forward]; };
function restoreSelection(s) {
	if (!s || !s[0].isConnected || !s[2].isConnected) return;
	const r = newRange();
	r.setStart(s[0], Math.min(s[1], nodeLength(s[0])));
	r.setEnd(s[2], Math.min(s[3], nodeLength(s[2])));
	selection.range = r, selection.forward = s[4];
}

// oneLine reports whether block b holds one line: no block, and no <br>
// but one ending it.
function oneLine(b) {
	for (let c = b.firstChild; c; c = c.nextSibling) {
		if (isBlock(c)) return false;
		if (isBr(c)) for (let d = c.nextSibling; d; d = d.nextSibling) if (shows(d)) return false;
	}
	return true;
}

// paragraphAt is the paragraph of host boundary point (n, o) is in:
// {el}, a block of one line, or {box, first, last, br}, a line of block
// box, its first and last nodes, if any, and the <br> that ends it; with
// cells, a table cell is a root that holds its paragraphs, as host does.
function paragraphAt(n, o, host, cells) {
	const root = cells ? cellOf(n, host) : host, b = blockOf(n, root);
	if (b !== root && oneLine(b)) return { el: b, root };
	const l = lineOf(n, o, b);
	return { box: b, first: l.first, last: l.last, br: l.br, at: [n, o], root };
}

// cellOf is the table cell n is in, in host, or else host: what Chrome's
// commands that make blocks work in as at the top of a host.
function cellOf(n, host) {
	for (let e = n.nodeType === 1 ? n : n.parentNode; e && e !== host; e = e.parentNode) if (e.localName === 'td' || e.localName === 'th') return e;
	return host;
}

// byRoot splits paragraphs ps into runs of those of the same root.
function byRoot(ps) {
	const out = [];
	for (const p of ps) {
		if (out.at(-1)?.[0].root === p.root) out.at(-1).push(p);
		else out.push([p]);
	}
	return out;
}

// paragraphs are the paragraphs of host the selection is in, with cells
// those of table cells in theirs.
function paragraphs(host, cells) {
	const r = selection.range, out = [];
	const add = (n, o) => {
		const p = paragraphAt(n, o, host, cells), q = out.at(-1);
		if (q && (p.el ? q.el === p.el : q.box === p.box && q.first === p.first && q.last === p.last)) return;
		out.push(p);
	};
	add(r.startContainer, r.startOffset);
	if (!r.collapsed) for (const l of leavesBetween(r.startContainer, r.startOffset, r.endContainer, r.endOffset, host)) if (!isBr(l) && shows(l)) add(l, 0);
	return out;
}

// lineNodes are the nodes of the line of paragraph p.
function lineNodes(p) {
	const out = [];
	for (let c = p.first; c; c = c.nextSibling) {
		out.push(c);
		if (c === p.last) break;
	}
	return out;
}

// placeAt puts element el where the line of paragraph p is.
function placeAt(p, el) {
	const at = p.first ?? p.br;
	if (at) at.before(el);
	else p.box.insertBefore(el, p.at[0] === p.box ? p.box.childNodes[p.at[1]] ?? null : null);
}

// lineInto moves the line of paragraph p into element el, which takes
// its place, dropping the <br> that ends it.
function lineInto(p, el) {
	placeAt(p, el);
	contentOf(p, el);
	if (!el.firstChild) el.append(placeholder());
}

// contentOf moves what paragraph p holds into element el.
function contentOf(p, el) {
	if (p.el) el.append(...p.el.childNodes);
	else {
		el.append(...lineNodes(p));
		p.br?.remove();
	}
}

const formatBlockTags = new Set('address article aside blockquote dd div dl dt footer h1 h2 h3 h4 h5 h6 header hgroup main nav p pre section'.split(' '));
const closestIn = (n, tag, host) => { for (let e = n; e && e !== host; e = e.parentNode) if (e.localName === tag) return e; return null; };
const isList = n => n?.localName === 'ul' || n?.localName === 'ol';
const itemOf = (p, host) => closestIn(p.el ?? p.first ?? p.box, 'li', host);

// formatBlock puts the paragraphs of the selection in host in an element
// named tag, in place of a block they are, or joined by <br>s when more
// than one, reporting whether tag is one it takes.
function formatBlock(host, value) {
	const tag = String(value).trim().replace(/^<(.*)>$/, '$1').toLowerCase();
	if (!formatBlockTags.has(tag)) return false;
	const sel = saveSelection();
	for (const ps of byRoot(paragraphs(host, true))) formatIn(ps, tag);
	restoreSelection(sel);
	return true;
}

// isolate splits the ancestors of node n up to stop around it, so that
// the child of stop it is in holds only it, and is that child.
function isolate(n, stop) {
	for (; n.parentNode !== stop; n = n.parentNode) {
		const a = n.parentNode;
		if (n.previousSibling) {
			const b = a.cloneNode(false);
			while (a.firstChild !== n) b.append(a.firstChild);
			a.before(b);
		}
		if (n.nextSibling) {
			const c = a.cloneNode(false);
			while (n.nextSibling) c.append(n.nextSibling);
			a.after(c);
		}
	}
	return n;
}

// listed reports whether paragraph p is an item of a list, which a block
// made of it holds a list of its own around it in, as in Chrome.
const listed = p => p.el?.localName === 'li' && isList(p.el.parentNode);

// formatIn puts paragraphs ps, of one root, in an element named tag.
function formatIn(ps, tag) {
	const el = document.createElement(tag);
	const p0 = ps[0];
	if (ps.length === 1 && p0.el) {
		if (formatBlockTags.has(p0.el.localName)) {
			el.append(...p0.el.childNodes);
			p0.el.replaceWith(el);
		} else {
			const top = listed(p0) ? isolate(p0.el, p0.el.parentNode.parentNode) : topIn(p0.el, p0.root);
			top.before(el);
			el.append(top);
		}
	} else {
		ps.forEach((p, i) => {
			const top = listed(p) && isolate(p.el, p.el.parentNode.parentNode);
			if (!i) {
				if (top) top.before(el);
				else if (p.el) p.el.before(el);
				else placeAt(p, el);
			}
			if (top) return el.append(top);
			if (i && !isBlock(el.lastChild)) el.append(document.createElement('br'));
			contentOf(p, el);
			if (p.el) p.el.remove();
		});
		if (!el.firstChild) el.append(placeholder());
	}
}

// toggleList puts the paragraphs of the selection in host in items of a
// list named type, or takes them out of one, or makes the lists they are
// in of type. Paragraphs in lists go a paragraph at a time, as Chrome's
// do, the selection then put back by where it is in the text.
function toggleList(host, type) {
	const sel = saveSelection(), caretOnly = collapsed(), ps = paragraphs(host, true);
	if (ps.every(p => !listChild(paraNode(p), host))) {
		let first = null;
		for (const g of byRoot(ps)) {
			const li = listify(g, type);
			first ??= li;
		}
		if (caretOnly && first) setCaret(...firstPos(first));
		else restoreSelection(sel);
		return true;
	}
	if (ps.length === 1) {
		listParagraph(ps[0], host, type, false, sel);
		restoreSelection(sel);
		return true;
	}
	const force = !ps.every(p => listAround(paraNode(p), host)?.localName === type);
	const at = textAt(host, sel);
	for (const n of ps.map(paraNode)) if (n.isConnected) listParagraph(paragraphAt(n, 0, host, true), host, type, force, sel);
	restoreAt(host, at, sel);
	return true;
}

// paraNode is a node paragraph p starts with or is.
const paraNode = p => p.el ?? p.first ?? p.br ?? p.box;

// listChild is the list item n is in, or the child of a list it is or is
// in, in host, short of a table cell.
function listChild(n, host) {
	for (let c = n; c && c !== host; c = c.parentNode) {
		if (c.localName === 'li' || isList(c.parentNode)) return c;
		if (c.localName === 'td' || c.localName === 'th') return null;
	}
	return null;
}

// listAround is the list n is in, in host.
function listAround(n, host) {
	for (let e = n.parentNode; e && e !== host; e = e.parentNode) if (isList(e)) return e;
	return null;
}

// listParagraph puts paragraph p of host in an item of a list named
// type, or takes the item it is in out of its list, or with force leaves
// it in a list of type, and makes a list of the other type that the
// selection sel holds all of of type. It is the nodes it took out of a
// list, if it did.
function listParagraph(p, host, type, force, sel) {
	const item = listChild(paraNode(p), host);
	if (!item) return listify([p], type);
	let list = listAround(item, host);
	if (!list) {
		list = document.createElement('ul');
		item.before(list);
		list.append(item);
		mergeLists(list);
	}
	const change = list.localName !== type;
	if (!change && force) return null;
	if (change && sel && holds(sel, list)) {
		const n = document.createElement(type);
		n.append(...list.childNodes);
		list.replaceWith(n);
		mergeLists(n);
		return null;
	}
	return toggleItem(topIn(item, list), list, host, change ? type : null, sel);
}

// holds reports whether saved selection sel has all of node n in it.
function holds(sel, n) {
	const [a, ao] = firstPos(n), [z, zo] = lastPos(n);
	return comparePoints(sel[0], sel[1], a, ao) <= 0 && comparePoints(sel[2], sel[3], z, zo) >= 0;
}

// mergeLists merges list with a list of its type right before or after
// it, nothing showing between.
function mergeLists(list) {
	const a = listNear(list, 'previousSibling'), b = listNear(list, 'nextSibling');
	if (a?.localName === list.localName && isEditable(a)) {
		a.append(...list.childNodes);
		list.remove();
		list = a;
	}
	if (b?.localName === list.localName && isEditable(b)) {
		list.append(...b.childNodes);
		b.remove();
	}
}

// listNear is the element beside n, by step, with only text that does
// not show between.
function listNear(n, step) {
	for (let c = n[step]; c; c = c[step]) {
		if (c.nodeType === 1) return c;
		if (c.nodeType === 3 && shows(c)) return null;
	}
	return null;
}

// toggleItem takes item, a child of list in host, out of the list, as
// Chrome does: before the list when first, after it when last, else
// between its halves, split there; in an item of its own when the list
// is in a list, and with type in a list named type, which a list of type
// before it takes. Its content, put before the list after inline content,
// joins that line, as in Chrome, whose line break goes there. sel, a
// saved selection, follows text it joins.
function toggleItem(item, list, host, type, sel) {
	const wrap = listAround(list, host), prev = item.previousSibling, next = item.nextSibling;
	if (prev && next) {
		const rest = list.cloneNode(false);
		for (let c = next; c;) {
			const n = c.nextSibling;
			rest.append(c);
			c = n;
		}
		list.after(rest);
	}
	const before = !prev && !!next;
	const nodes = item.localName === 'li' ? [...item.childNodes] : [item];
	const put = (...ns) => before ? list.before(...ns) : list.after(...ns);
	if (type || wrap) {
		const li = document.createElement('li');
		li.append(...nodes);
		if (!li.firstChild) li.append(placeholder());
		const near = before ? listNear(list, 'previousSibling') : !wrap && listNear(list, 'nextSibling');
		if (type && near?.localName === type && isEditable(near)) {
			if (before) near.append(li);
			else near.prepend(li);
		} else if (type) {
			const l = document.createElement(type);
			l.append(li);
			put(l);
		} else put(li);
	} else put(...nodes);
	if (item !== nodes[0]) item.remove();
	if (!list.firstChild) list.remove();
	if (type || wrap || !nodes.length) return nodes;
	const first = nodes[0], last = nodes.at(-1);
	if (!isBlock(last) && !isBr(last) && last.nextSibling) last.after(document.createElement('br'));
	const lead = first.previousSibling;
	if (isBlock(first) || !lead || isBlock(lead) || isBr(lead) || !shows(lead)) return nodes;
	if (!before) first.before(document.createElement('br'));
	else if (lead.nodeType === 3 && first.nodeType === 3) {
		if (sel) for (const k of [0, 2]) if (sel[k] === first) sel[k] = lead, sel[k + 1] += lead.data.length;
		lead.appendData(first.data);
		first.remove();
	}
	return nodes;
}

// listify puts paragraphs ps, of one root, in items of a new list named
// type, which a list of type beside it takes, and is the first item.
function listify(ps, type) {
	const list = document.createElement(type);
	const p0 = ps[0], inFirst = p0.el && ps.length > 1;
	if (p0.el) {
		if (!inFirst) p0.el.before(list);
	} else placeAt(p0, list);
	const lis = ps.map(p => {
		const li = document.createElement('li');
		contentOf(p, li);
		if (p.el && !(inFirst && p === p0)) p.el.remove();
		if (!li.firstChild) li.append(placeholder());
		list.append(li);
		return li;
	});
	if (inFirst) p0.el.append(list);
	for (const [a, b] of [[list.previousSibling, list], [list, list.nextSibling]]) {
		if (a?.localName === type && b?.localName === type && identical(a, b)) {
			b.prepend(...a.childNodes);
			a.remove();
		}
	}
	return lis[0];
}

// textRuns are the text nodes and <br>s of host, each with the index of
// the character it starts at as Chrome's text iterator counts them, a
// newline for a <br> and one between blocks, and the count of them all.
function textRuns(host) {
	const runs = [];
	let len = 0, nl = true;
	const block = () => {
		if (!nl) len++, nl = true;
	};
	const walk = n => {
		for (let c = n.firstChild; c; c = c.nextSibling) {
			if (c.nodeType === 3) {
				if (!c.data || !shows(c)) continue;
				runs.push([c, len]);
				len += c.data.length;
				nl = c.data.endsWith('\n');
			} else if (isBr(c)) {
				runs.push([c, len]);
				len++, nl = true;
			} else if (c.nodeType === 1 && !hidden(c)) {
				const b = isBlock(c);
				if (b) block();
				walk(c);
				if (b) block();
			}
		}
	};
	walk(host);
	return { runs, len };
}

// textAt is where the ends of saved selection sel are in host's text.
function textAt(host, sel) {
	if (!sel) return null;
	const { runs, len } = textRuns(host);
	const at = (n, o) => {
		if (n.nodeType === 3) {
			const r = runs.find(r => r[0] === n);
			if (r) return r[1] + o;
		}
		const r = runs.find(r => comparePoints(r[0], 0, n, o) >= 0);
		return r ? r[1] : len;
	};
	return [at(sel[0], sel[1]), at(sel[2], sel[3])];
}

// restoreAt selects in host from text index at[0] to at[1], as Chrome
// puts back the selection of a command that moved what it was in; past
// the end of the text it leaves a caret where saved selection sel ended.
// Right after a <br>, it is at the start of the block the text after is
// in, if that block starts after the <br>, as Chrome's is.
function restoreAt(host, at, sel) {
	if (!at) return;
	const { runs, len } = textRuns(host);
	const pos = i => {
		if (i > len) return null;
		for (let k = 0; k < runs.length; k++) {
			const [c, s] = runs[k];
			if (c.nodeType === 3) {
				if (i >= s && i <= s + c.data.length) return [c, i - s];
			} else if (i === s) return [c.parentNode, indexOf(c)];
			else if (i === s + 1) {
				const t = runs[k + 1]?.[0];
				if (!t) return [c.parentNode, indexOf(c) + 1];
				if (t.nodeType !== 3) return [t.parentNode, indexOf(t)];
				const b = blockOf(t, host);
				return b !== host && !b.contains(c) ? [b, 0] : [t, 0];
			}
		}
		return lastPos(host);
	};
	const a = pos(at[0]), z = pos(at[1]);
	if (!a || !z) {
		if (sel?.[2].isConnected) setCaret(sel[2], Math.min(sel[3], nodeLength(sel[2])));
		return;
	}
	const r = newRange();
	r.setStart(...a);
	r.setEnd(...z);
	selection.range = r, selection.forward = true;
}

const indentStyle = 'margin: 0 0 0 40px; border: none; padding: 0px;';

// indent puts the paragraphs of the selection in host in a blockquote,
// or its list items in a list of their own in their list.
function indent(host) {
	const sel = saveSelection(), ps = paragraphs(host, true);
	const items = ps.map(p => itemOf(p, host));
	if (items[0]) {
		for (const li of new Set(items.filter(Boolean))) {
			const l = document.createElement(li.parentNode.localName);
			li.before(l);
			l.append(li);
		}
		restoreSelection(sel);
		return true;
	}
	const bq = () => {
		const b = document.createElement('blockquote');
		b.setAttribute('style', indentStyle);
		return b;
	};
	let group = [];
	const flush = () => {
		if (!group.length) return;
		const a = group[0], z = group.at(-1);
		const first = a.el ?? a.first ?? a.br, last = z.el ?? z.last ?? z.br;
		const b = bq();
		if (first) {
			first.before(b);
			for (let c = first; c;) {
				const next = c === last ? null : c.nextSibling;
				b.append(c);
				c = next;
			}
		} else lineInto(a, b);
		if (!z.el && z.br && z.br !== last) z.br.remove();
		group = [];
	};
	for (const p of ps) {
		const box = p.el ? p.el.parentNode : p.box;
		if (group.length && (group[0].el ? group[0].el.parentNode : group[0].box) !== box) flush();
		group.push(p);
	}
	flush();
	restoreSelection(sel);
	return true;
}

// outdent takes the paragraphs of the selection in host out of the
// blockquote or list they are nearest in, a list as turning it off does,
// a paragraph at a time. As Chrome's, it stops when taking one out of a
// list takes the paragraph after the selection with it, and puts the
// selection back by where it is in the text.
function outdent(host) {
	const sel = saveSelection(), ps = paragraphs(host, true), at = ps.length > 1 ? textAt(host, sel) : null;
	const beyond = pastParagraph(ps.at(-1), host);
	for (const n of ps.map(paraNode)) {
		if (!n.isConnected) continue;
		const p = paragraphAt(n, 0, host, true);
		let box = paraNode(p);
		while (box && box !== host && !isList(box) && box.localName !== 'blockquote') box = box.parentNode;
		if (!box || box === host) continue;
		if (isList(box)) {
			const moved = listParagraph(p, host, box.localName, false, sel);
			if (beyond && moved?.some(m => m.contains(beyond))) break;
			continue;
		}
		const bq = box;
		if (bq === p.el) {
			unwrap(bq);
			continue;
		}
		const nodes = p.el ? [p.el] : lineNodes(p);
		if (!nodes.length) continue;
		const top = topIn(nodes[0], bq);
		const showsOut = (c, step) => { for (c = c[step]; c; c = c[step]) if (shows(c)) return true; return false; };
		const before = showsOut(top, 'previousSibling'), after = showsOut(topIn(nodes.at(-1), bq), 'nextSibling');
		if (!before && !after) {
			unwrap(bq);
			continue;
		}
		if (!p.el) p.br?.remove();
		if (!after) bq.after(...nodes);
		else if (!before) bq.before(...nodes);
		else {
			const rest = bq.cloneNode(false);
			for (let c = topIn(nodes.at(-1), bq).nextSibling; c;) {
				const next = c.nextSibling;
				rest.append(c);
				c = next;
			}
			bq.after(rest);
			bq.after(...nodes);
		}
	}
	if (at) restoreAt(host, at, sel);
	else restoreSelection(sel);
	return true;
}

// pastParagraph is the first text, <br> or atom after paragraph p of
// host.
function pastParagraph(p, host) {
	for (let c = nextNode(p.el ?? p.br ?? p.last ?? p.box, host, true); c; c = nextNode(c, host)) if (c.nodeType === 3 && shows(c) || isBr(c) || c.nodeType === 1 && isAtom(c)) return c;
	return null;
}

// justify aligns the paragraphs of the selection in host as align, a
// block of its own by its style attribute, a line in a div made for it.
function justify(host, align) {
	const sel = saveSelection();
	for (const p of paragraphs(host)) {
		if (p.el) p.el.style.setProperty('text-align', align);
		else {
			const d = document.createElement('div');
			d.setAttribute('style', 'text-align: ' + align + ';');
			lineInto(p, d);
		}
	}
	restoreSelection(sel);
	return true;
}

// alignState is whether the paragraph the selection starts in is
// aligned as command c, justifyLeft and the rest, has it.
function alignState(c) {
	const r = selection.range;
	if (!r) return false;
	const n = r.startContainer, host = editingHost(n);
	const b = host ? blockOf(n, host) : n.nodeType === 1 ? n : n.parentNode;
	const a = g.getComputedStyle(b).textAlign;
	switch (c) {
	case 'justifyleft': return a === 'left' || a === 'start' || a === '-webkit-left';
	case 'justifycenter': return a === 'center' || a === '-webkit-center';
	case 'justifyright': return a === 'right' || a === 'end' || a === '-webkit-right';
	case 'justifyfull': return a === 'justify';
	}
	return false;
}

// listState is whether the selection starts in an item of a list named
// type.
function listState(type) {
	const r = selection.range, host = r && editingHost(r.startContainer);
	return !!host && closestIn(r.startContainer, 'li', host)?.parentNode.localName === type;
}

// blockValue is what queryCommandValue('formatBlock') is: the name of the
// block the selection starts in, if formatBlock makes such blocks.
function blockValue() {
	const r = selection.range, host = r && editingHost(r.startContainer);
	if (!host) return '';
	const b = blockOf(r.startContainer, host);
	return b !== host && formatBlockTags.has(b.localName) ? b.localName : '';
}

// The commands of blocks, by their names in lower case: what they do to
// the selection in a host, and their input types.
const blockCommands = {
	formatblock: (host, v) => formatBlock(host, v),
	insertorderedlist: host => toggleList(host, 'ol'),
	insertunorderedlist: host => toggleList(host, 'ul'),
	indent: host => indent(host),
	outdent: host => outdent(host),
	justifyleft: host => justify(host, 'left'),
	justifynone: host => justify(host, 'left'),
	justifycenter: host => justify(host, 'center'),
	justifyright: host => justify(host, 'right'),
	justifyfull: host => justify(host, 'justify'),
};
const blockInputs = { insertorderedlist: 'insertOrderedList', insertunorderedlist: 'insertUnorderedList', indent: 'formatIndent', outdent: 'formatOutdent',
	justifyleft: 'formatJustifyLeft', justifynone: 'formatJustifyLeft', justifycenter: 'formatJustifyCenter', justifyright: 'formatJustifyRight', justifyfull: 'formatJustifyFull' };
// styleCommands are the commands of styles of text by their names in
// lower case.
const styleCommands = { bold: 'bold', italic: 'italic', underline: 'underline', strikethrough: 'strikethrough', subscript: 'subscript',
	superscript: 'superscript', forecolor: 'foreColor', backcolor: 'backColor', hilitecolor: 'backColor', fontname: 'fontName', fontsize: 'fontSize' };

// The commands of execCommand: the input types of those avrid does, by
// their names in lower case, and the names of those Chrome takes.
const editCommands = { inserttext: 'insertText', delete: 'deleteContentBackward', forwarddelete: 'deleteContentForward',
	insertparagraph: 'insertParagraph', insertlinebreak: 'insertLineBreak' };
const knownCommands = new Set(('backColor bold copy createLink cut defaultParagraphSeparator delete fontName fontSize foreColor ' +
	'formatBlock forwardDelete hiliteColor indent insertHorizontalRule insertHTML insertImage insertLineBreak insertOrderedList ' +
	'insertParagraph insertText insertUnorderedList italic justifyCenter justifyFull justifyLeft justifyNone justifyRight outdent ' +
	'pasteAndMatchStyle print redo removeFormat selectAll strikethrough styleWithCSS subscript superscript transpose underline undo ' +
	'unlink unselect useCSS findString').toLowerCase().split(' '));
// alwaysCommands are enabled anywhere, and richCommands in a host that
// takes more than plain text.
const alwaysCommands = new Set('defaultparagraphseparator print selectall stylewithcss usecss findstring'.split(' '));
const richCommands = new Set([...Object.keys(styleCommands), ...Object.keys(blockCommands), 'createlink', 'inserthtml', 'insertimage', 'inserthorizontalrule']);

// commandTarget is what command c of execCommand would act on: the
// focused text field, or the editing host of the selection.
function commandTarget() {
	const a = document.activeElement;
	if (a && h.textField(ref(a))) return { field: a };
	const r = selection.range;
	const host = r && editingHost(r.startContainer);
	return host && host.contains(r.endContainer) ? { host } : {};
}

// The clipboard: what copy and cut put on it and paste takes from it, of
// the focused text field or the selection, as Chrome does it for the
// user's keys and execCommand.

// clipTarget is the element the clipboard's events fire at: the focused
// text field, else the element the selection starts in, a caret where
// Chrome canonically has it, or the body.
function clipTarget(field) {
	if (field) return field;
	const r = selection.range;
	const n = r?.collapsed ? (visiblePos(r.startContainer, r.startOffset) ?? [r.startContainer])[0] : r?.startContainer;
	return (n?.nodeType === 1 ? n : n?.parentNode?.nodeType === 1 ? n.parentNode : null) ?? document.body ?? document.documentElement;
}

// clipboardOp does op: copy, cut, paste or pastePlain, which pastes only
// text, as a key does, or as execCommand does if exec.
function clipboardOp(op, exec) {
	const { field, host } = commandTarget();
	const target = clipTarget(field), fire = exec ? fireTrusted : fireNative;
	if (op === 'paste' || op === 'pastePlain') return pasteOp(target, field, host, op === 'pastePlain', fire);
	const dt = clipTransfer('rw', []);
	const go = fire(target, new g.ClipboardEvent(op, { bubbles: true, cancelable: true, composed: true, clipboardData: dt }));
	const set = storeOf(dt).items.filter(i => i.kind === 'string');
	storeOf(dt).mode = 'off';
	if (!go) {
		if (set.length) h.clipWrite(set.map(i => [i.type, i.data]));
		return true;
	}
	const data = copied(field);
	if (!data || op === 'cut' && !(field ? !field.readOnly && !field.disabled : host)) return true;
	h.clipWrite(data);
	if (op === 'copy') return true;
	if (field) {
		h.clipField(ref(field), 'deleteByCut', '', exec);
		return true;
	}
	if (!exec && !fire(target, new InputEvent('beforeinput', { bubbles: true, cancelable: true, composed: true, inputType: 'deleteByCut' }))) return true;
	editIn(host, () => recorded(host, undefined, () => {
		deleteSelected(host);
		return true;
	}));
	fire(host, new InputEvent('input', { bubbles: true, composed: true, inputType: 'deleteByCut' }));
	return true;
}

// editIn runs fn with plainEdit as host has it.
function editIn(host, fn) {
	const was = plainEdit;
	plainEdit = editKeyword(host) === 'plaintext-only';
	try {
		return fn();
	} finally {
		plainEdit = was;
	}
}

// copied is the items copying puts on the clipboard, each [type, data]:
// the text selected in the focused text field, or the text the selection
// shows and its markup with the style it shows in; or null if nothing is
// selected.
function copied(field) {
	if (field) {
		const s = field.type === 'password' ? '' : field.value.slice(field.selectionStart ?? 0, field.selectionEnd ?? 0);
		return s ? [['text/plain', s]] : null;
	}
	const r = selection.range;
	if (!r || r.collapsed) return null;
	const [a, b] = textEnds(r);
	const text = h.copiedText(ref(a[0]), a[1], ref(b[0]), b[1]).replace(/\u00a0/g, ' ');
	return [['text/plain', text], ['text/html', styledMarkup(r)]];
}

// pasteOp fires paste at target, then puts what the clipboard holds in
// the focused text field, or in place of the selection in host, only its
// text if plain.
function pasteOp(target, field, host, plain, fire) {
	const items = pasteItems(h.clipRead(!plain), plain);
	const dt = clipTransfer('ro', items);
	const go = fire(target, new g.ClipboardEvent('paste', { bubbles: true, cancelable: true, composed: true, clipboardData: dt }));
	storeOf(dt).mode = 'off';
	if (!go) return true;
	const text = items.find(i => i.type === 'text/plain')?.data ?? null;
	if (field) {
		h.clipField(ref(field), 'insertFromPaste', text ?? '', false);
		return true;
	}
	if (!host) return true;
	const plainHost = editKeyword(host) === 'plaintext-only';
	const data = plainHost ? text : null;
	const transfer = () => plainHost ? null : clipTransfer('ro', items);
	if (!fire(target, new InputEvent('beforeinput', { bubbles: true, cancelable: true, composed: true, inputType: 'insertFromPaste', data, dataTransfer: transfer() }))) return true;
	editIn(host, () => recorded(host, undefined, () => pasteInto(host, items, plain)));
	fire(host, new InputEvent('input', { bubbles: true, composed: true, inputType: 'insertFromPaste', data, dataTransfer: plain ? null : transfer() }));
	return true;
}

// clipTypes are the types the clipboard's scripts read and write, but for
// their own, named "web " and a type.
const clipTypes = ['text/plain', 'text/html', 'image/png', 'image/svg+xml'];

// pasteItems are the items of a paste's DataTransfer of what the
// clipboard holds, held: its text, its markup, then the types scripts set
// on a copy, then its image as a file, then the files copied, which a
// paste does not put in place; only its text if plain.
function pasteItems(held, plain) {
	const items = [], of = t => held.find(x => x[0] === t);
	for (const t of plain ? ['text/plain'] : ['text/plain', 'text/html']) {
		const x = of(t);
		if (x) items.push({ kind: 'string', type: t, data: x[1] });
	}
	if (plain) return items;
	for (const [t, v] of held) if (!clipTypes.includes(t) && !t.startsWith('web ') && !t.startsWith('image/') && t !== 'Files') items.push({ kind: 'string', type: t, data: v });
	const png = of('image/png');
	if (png) items.push({ kind: 'file', type: 'image/png', data: new g.File([png[1]], 'image.png', { type: 'image/png' }), bytes: png[1] });
	for (const f of of('Files')?.[1] ?? []) items.push({ kind: 'file', type: f[1], data: fileOf(f), copied: true });
	return items;
}

// pasteInto puts in place of the selection in host what a paste takes of
// items: its markup, else its image, else its text, only its text if
// plain, or where host takes only text, that as it is.
function pasteInto(host, items, plain) {
	const of = t => items.find(i => i.type === t && !i.copied);
	const text = of('text/plain')?.data.replace(/\r\n?/g, '\n');
	if (plainEdit) return !!text && insertText(host, text);
	const html = !plain && of('text/html'), png = !plain && of('image/png');
	if (!html && !png && !text) return false;
	if (!collapsed()) deleteSelected(host);
	if (html) pasteHTML(host, html.data);
	else if (png) {
		const img = document.createElement('img');
		let s = '';
		for (const b of new Uint8Array(png.bytes)) s += String.fromCharCode(b);
		img.setAttribute('src', 'data:image/png;base64,' + g.btoa(s));
		img.setAttribute('alt', '');
		insertAtom(host, img);
	} else pasteText(host, text);
	return true;
}

// pasteText puts plain text in place of the caret in host as Chrome
// pastes it: as it is where white space keeps line breaks; else a line
// as pasteLine has it, or lines each a paragraph of their own, in which
// a run of what went in that starts with a tab and so lacks the white
// space there is put in a span that gives it.
function pasteText(host, text) {
	const [n] = caret();
	const ws = g.getComputedStyle(n.nodeType === 3 ? n.parentNode : n).whiteSpace;
	if (/^(pre|pre-wrap|pre-line|break-spaces)$/.test(ws)) return pasteRaw(host, text);
	if (!text.includes('\n')) return pasteLine(host, text, ws);
	const f = textFragment(text, blockOf(n, host), host);
	const tabs = [...f.childNodes].map(p => p.firstChild).filter(isTabSpan);
	insertFragment(host, f, text.endsWith('\n'));
	// Chrome's match of the style splits the text at the end of what went in.
	const [cn, co] = caret();
	if (cn.nodeType === 3 && co > 0 && co < cn.data.length) cn.splitText(co);
	for (const t of tabs) if (t.isConnected) wrapRun(t, ws);
}

const isTabSpan = n => n?.localName === 'span' && n.getAttribute('style') === 'white-space:pre';

// wrapRun puts the run of inline nodes that tab span t starts, to a block
// or the caret, in a span of white space ws, as Chrome matches the style
// where text goes, if t lacks it: the span t is if it is alone.
function wrapRun(t, ws) {
	const css = wsChange(ws, g.getComputedStyle(t).whiteSpace);
	if (!css) return;
	const [cn, co] = caret(), run = [t];
	for (let x = t.nextSibling; x && !isBlock(x); x = x.nextSibling) {
		if (x === cn || x.contains(cn)) {
			if (cn.nodeType === 3 && co < cn.data.length) cn.splitText(co);
			if (cn !== x || co > 0) run.push(x);
			break;
		}
		run.push(x);
	}
	if (run.length === 1) return void t.setAttribute('style', t.style.cssText + ' ' + css);
	const sp = document.createElement('span');
	sp.setAttribute('style', css);
	t.before(sp);
	sp.append(...run);
	setCaret(cn, co);
}

// wsChange is the declaration that gives text of white space have the
// white space want, or '' if it has it.
function wsChange(want, have) {
	return want === have ? '' : 'white-space: ' + want + ';';
}

// pasteRaw puts text as it is in place of the caret in host, into the
// text there, or for text that ends in a line break, in a text node of
// its own after the text before it, the caret after it.
function pasteRaw(host, text) {
	if (!text.endsWith('\n')) {
		const f = document.createDocumentFragment();
		f.append(text);
		return insertFragment(host, f);
	}
	const t = document.createTextNode(text);
	insertAt(t, ...caret());
	const prev = t.previousSibling, next = t.nextSibling;
	if (prev?.nodeType === 3) {
		prev.appendData(text);
		t.remove();
		return setCaret(...(next?.nodeType === 3 ? [next, 0] : [prev, prev.data.length]));
	}
	setCaret(...(next?.nodeType === 3 ? [next, 0] : [t, text.length]));
}

// styledTag reports whether element e gives text a style as an element
// Chrome's editing knows does, or as a span with a style attribute alone.
const styledTag = e => /^(b|strong|i|em|u|s|strike|sub|sup|font)$/.test(e.localName) || e.localName === 'span' && e.attributes.length === 1 && e.hasAttribute('style');

// pushedDown reports whether Chrome's paste takes the style of styled
// element e off it to put it back on all but what went in: a <b>, whose
// weight in the style it matches is a number, not "bold", or an element
// whose style attribute sets a style of text.
const pushedDown = e => /^(b|strong)$/.test(e.localName) || !!e.getAttribute?.('style') && ['color', 'font-weight', 'font-style', 'font-family', 'font-size'].some(p => e.style.getPropertyValue(p));

// pasteLine puts text of one line in place of the caret in host as
// Chrome's paste matches the style of where it goes, whose white space is
// ws: into the text at the caret where no element that styles text holds
// it; else where the caret is but after elements it is at the end of,
// out of a link at its edge, what goes in then in elements that give it
// the styles of text where it went that it lacks at its start, those of a
// <font> in one, the white space outside the others, the outermost
// merged with one like it beside it, or if an element Chrome pushes its
// style down from holds it, in it, which a run with a tab that lacks the
// white space splits, the caret at its end.
function pasteLine(host, text, ws) {
	let [n, o] = caret();
	[n, o] = visiblePos(n, o) ?? [n, o];
	setCaret(n, o);
	const b = blockOf(n, host), f = textFragment(text, b, host);
	const styledAt = (n, o) => {
		let top = null;
		for (let e = n.nodeType === 3 ? n.parentNode : n; e && e !== b && e !== host; e = e.parentNode) if (styledTag(e)) top = e;
		return top;
	};
	if (f.childNodes.length === 1 && f.firstChild.nodeType === 3 && !styledAt(n, o)) return insertFragment(host, f);
	const at0 = n.nodeType === 3 ? n.parentNode : n;
	const want = new Map(typingOrder.filter(c => c !== 'backColor').map(c => [c, textStyles[c].value ? valueOf(c) : stateOf(c)]));
	for (let e = at0; e !== b && e; e = e.parentNode) {
		if (e.localName !== 'a') continue;
		if (!showsBetween(e, 0, n, o)) [n, o] = [e.parentNode, indexOf(e)];
		else if (!showsBetween(n, o, e, e.childNodes.length)) [n, o] = [e.parentNode, indexOf(e) + 1];
		break;
	}
	while (n !== b && !isBr(n.childNodes?.[o]) && !showsBetween(n, o, n, nodeLength(n))) [n, o] = [n.parentNode, indexOf(n) + 1];
	let pushed = null;
	for (let e = n.nodeType === 3 ? n.parentNode : n; e && e !== b; e = e.parentNode) if (styledTag(e) && pushedDown(e)) pushed = e;
	if (n.nodeType === 3) {
		if (o === 0) o = indexOf(n);
		else if (o === n.data.length) o = indexOf(n) + 1;
		else {
			n.splitText(o);
			o = indexOf(n) + 1;
		}
		n = n.parentNode;
	}
	const ph = n.childNodes[o];
	if (ph && isPlaceholder(ph)) ph.remove();
	const ins = [...f.childNodes];
	n.insertBefore(f, n.childNodes[o] ?? null);
	const first = ins[0], last = ins.at(-1);
	const tabFirst = isTabSpan(first) && !!wsChange(ws, g.getComputedStyle(first).whiteSpace);
	if (pushed) return pushInto(pushed, ins, tabFirst ? ws : '');
	const lead = first.nodeType === 3 ? first : first.firstChild;
	const add = typingOrder.filter(c => {
		const st = textStyles[c], v = want.get(c);
		if (!want.has(c)) return false;
		return st.value ? !st.same(st.value(lead), v) : v === true && !st.has(lead);
	});
	let outer = null, inner = null;
	const nest = el => {
		if (inner) inner.append(el);
		else outer = el;
		inner = el;
	};
	const fonts = add.filter(c => textStyles[c].attr);
	if (fonts.length) {
		const ft = document.createElement('font');
		for (const c of fonts) ft.setAttribute(textStyles[c].attr, c === 'foreColor' ? fontColor(want.get(c)) : String(want.get(c)));
		nest(ft);
	}
	if (tabFirst) {
		if (ins.length === 1) first.setAttribute('style', first.style.cssText + ' ' + wsChange(ws, g.getComputedStyle(first).whiteSpace));
		else {
			const sp = document.createElement('span');
			sp.setAttribute('style', wsChange(ws, g.getComputedStyle(first).whiteSpace));
			nest(sp);
		}
	}
	for (const c of add) if (textStyles[c].tag) nest(document.createElement(textStyles[c].tag));
	if (outer) {
		first.before(outer);
		inner.append(...ins);
		let w = outer;
		if (identical(w, w.nextSibling)) {
			const nx = w.nextSibling;
			nx.prepend(...w.childNodes);
			w.remove();
			w = nx;
		}
		if (identical(w.previousSibling, w)) {
			const pv = w.previousSibling;
			w.prepend(...pv.childNodes);
			pv.remove();
		}
		return setCaret(...endOf(last));
	}
	const end = endOf(last);
	if (first.nodeType === 3 && first.previousSibling?.nodeType === 3) {
		const pv = first.previousSibling;
		if (end[0] === first) end[0] = pv, end[1] += pv.data.length;
		pv.appendData(first.data);
		first.remove();
	}
	setCaret(...end);
}

// pushInto finishes putting nodes ins in element e, whose style Chrome's
// paste pushes down off them and puts back: the text around them stays
// apart, their style attributes are written anew, and e becomes the
// element that gives its style; with a run that lacks white space ws,
// that element splits around them, which go in a span of ws holding
// another, and the caret lands at the end of e, where Chrome's paste
// leaves it.
function pushInto(e, ins, ws) {
	for (const x of ins) if (x.nodeType === 1) for (const el of [x, ...x.querySelectorAll('[style]')]) if (el.hasAttribute('style')) el.setAttribute('style', el.style.cssText);
	let el = e;
	if (!/^(b|strong)$/.test(e.localName)) {
		const c = e.style.getPropertyValue('color');
		if (!c || e.style.length !== 1) return void setCaret(...lastPos(e));
		el = document.createElement('font');
		el.setAttribute('color', fontColor(c));
		e.replaceWith(el);
		el.append(...e.childNodes);
	} else if (e.localName === 'strong') {
		el = document.createElement('b');
		e.replaceWith(el);
		el.append(...e.childNodes);
	}
	if (ws && ins[0].parentNode === el) {
		const after = el.cloneNode(false), mid = el.cloneNode(false), sp = document.createElement('span');
		sp.setAttribute('style', wsChange(ws, g.getComputedStyle(ins[0]).whiteSpace));
		while (ins.at(-1).nextSibling) after.append(ins.at(-1).nextSibling);
		mid.append(...ins);
		sp.append(mid);
		el.after(sp, after);
		el = after;
	}
	setCaret(...lastPos(el));
}

// pasteHTML puts the content of markup in place of the caret in host, as
// Chrome pastes it: a space Chrome copies in a span of its own a no-break
// space, then the properties of the style of what went in that change
// nothing where it is gone, and spans that are left with no attributes.
function pasteHTML(host, markup) {
	const t = document.createElement('template');
	t.innerHTML = markup;
	for (const s of [...t.content.querySelectorAll('span')])
		if (!s.attributes.length && s.childNodes.length === 1 && /^[ \u00a0]$/.test(s.textContent)) s.replaceWith('\u00a0');
	const before = new Set(host.querySelectorAll('*'));
	insertFragment(host, t.content);
	let [cn, co] = caret();
	const added = [...host.querySelectorAll('*')].filter(e => !before.has(e));
	for (const e of added) {
		if (!e.hasAttribute('style')) continue;
		const st = e.style;
		for (const p of Array.from({ length: st.length }, (_, i) => st.item(i))) {
			const v = st.getPropertyValue(p), pri = st.getPropertyPriority(p), was = g.getComputedStyle(e).getPropertyValue(p);
			st.removeProperty(p);
			if (g.getComputedStyle(e).getPropertyValue(p) !== was) st.setProperty(p, v, pri);
		}
		if (!st.length) e.removeAttribute('style');
	}
	const join = (a, z) => {
		if (a?.nodeType !== 3 || z?.nodeType !== 3) return;
		if (cn === z) cn = a, co += a.data.length;
		a.appendData(z.data);
		z.remove();
	};
	for (const e of added) {
		if (e.localName !== 'span' || e.attributes.length || !e.isConnected) continue;
		const kids = [...e.childNodes];
		if (cn === e) [cn, co] = [e.parentNode, indexOf(e) + co];
		e.replaceWith(...kids);
		if (kids.length) {
			join(kids.at(-1), kids.at(-1).nextSibling);
			join(kids[0].previousSibling, kids[0]);
		}
	}
	setCaret(cn, co);
}

// textFragment is plain text as Chrome pastes it in block b of host: as
// it is if it has no line break, else each line a paragraph of its own,
// a copy of b if b is not the host, and the line break at its end none;
// its tabs in spans that keep them, and its spaces such that they show.
function textFragment(text, b, host) {
	const f = document.createDocumentFragment();
	const fill = (p, s) => {
		if (!s) return void p.append(placeholder());
		const parts = s.split(/(\t+)/).filter(Boolean);
		parts.forEach((x, i) => {
			if (x[0] !== '\t') return void p.append(spacedOut(x, i === 0, i === parts.length - 1));
			const span = document.createElement('span');
			span.setAttribute('style', 'white-space:pre');
			span.textContent = x;
			p.append(span);
		});
	};
	const lines = text.split('\n');
	if (lines.length === 1) {
		fill(f, text);
		return f;
	}
	if (lines.at(-1) === '') lines.pop();
	for (const l of lines) {
		const p = b !== host && b !== document.body ? b.cloneNode(false) : document.createElement(paragraphTag);
		fill(p, l);
		f.append(p);
	}
	return f;
}

// spacedOut is text s with each space a space would collapse with, or
// that is at an end of a line, first or last, a no-break space, the rest
// spaces, as Chrome pastes text.
function spacedOut(s, first, last) {
	let out = '';
	for (let i = 0; i < s.length; i++) {
		const c = s[i], prev = out.at(-1);
		if (c !== ' ') out += c;
		else if (i === 0 && first || i === s.length - 1 && last || prev === ' ') out += '\u00a0';
		else if (prev === '\u00a0') out += ' ';
		else out += s[i + 1] === ' ' ? '\u00a0' : ' ';
	}
	return out;
}

// endLine ends the line that pasted text ending in a line break went
// into, the caret at the end of what went in: at what was the end of a
// line, with a paragraph of its own after it, the caret in it, unless the
// caret starts a line; else the caret goes to the start of the next line,
// which a <br> starts if the line goes on.
function endLine(host, wasEnd) {
	const [n, o] = caret();
	const b = blockOf(n, host), line = lineOf(n, o, b);
	const ls = line.first ? [b, indexOf(line.first)] : [n, o], le = line.last ? [b, indexOf(line.last) + 1] : [n, o];
	if (wasEnd) {
		if (showsBetween(...ls, n, o)) insertParagraph(host);
		return;
	}
	if (showsBetween(n, o, ...le)) {
		const br = document.createElement('br');
		insertAt(br, n, o);
		setCaret(...downPos(br.parentNode, indexOf(br) + 1));
		return;
	}
	let x = line.br ?? line.last ?? (n.nodeType === 3 ? n : n.childNodes[o - 1] ?? n);
	for (;;) {
		while (x !== host && !x.nextSibling) x = x.parentNode;
		if (x === host) return void insertParagraph(host);
		x = x.nextSibling;
		if (isBr(x) || shows(x)) break;
	}
	setCaret(...(isBlock(x) ? firstPos(firstBlock(x)) : downPos(x.parentNode, indexOf(x))));
}

// copiedStyles are the properties of the style Chrome copies with each
// node at the top of what it copies, in its order, as computed; and
// impliedStyles those an element's own name gives.
const copiedStyles = ['color', 'font-family', 'font-size', 'font-style', 'font-variant-ligatures', 'font-variant-caps', 'font-weight',
	'letter-spacing', 'orphans', 'text-align', 'text-indent', 'text-transform', 'widows', 'word-spacing', '-webkit-text-stroke-width', 'white-space'];
const impliedStyles = { b: 'font-weight', strong: 'font-weight', i: 'font-style', em: 'font-style' };
// initialStyles are the values of the copied properties avrid does not
// compute, which are their initial values.
const initialStyles = { 'font-variant-ligatures': 'normal', 'font-variant-caps': 'normal', orphans: '2', widows: '2', '-webkit-text-stroke-width': '0px' };
// wrapTags are the elements Chrome copies around what it copies in them.
const wrapTags = new Set('a b em i s strike strong u'.split(' '));
const wrapBlocks = new Set('h1 h2 h3 h4 h5 h6 listing ol pre table ul xmp'.split(' '));
const voidTags = new Set('area base br col embed hr img input link meta source track wbr'.split(' '));

// styledMarkup is the markup Chrome copies of range r: what r holds, the
// elements it is in that style or hold it around it, and the nodes at the
// top with the style they show in, as attributes.
function styledMarkup(r) {
	const esc = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
	const attr = s => s.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/\u00a0/g, '&nbsp;');
	const styleOf = (el, own) => {
		const cs = g.getComputedStyle(el), skip = own ? impliedStyles[el.localName] : null;
		const st = own ? el.style : null, ownProps = new Set(st ? Array.from({ length: st.length }, (_, i) => st.item(i)) : []);
		let out = '';
		for (const p of copiedStyles) {
			if (p === skip || ownProps.has(p)) continue;
			let v = cs.getPropertyValue(p) || initialStyles[p] || '';
			if (p === 'font-size') v = h.fontSizeKeyword(ref(el)) || v;
			if (v) out += `${p}: ${v}; `;
		}
		out += 'text-decoration-thickness: initial; text-decoration-style: initial; text-decoration-color: initial;';
		const css = st?.cssText;
		return css ? out + ' ' + css : out;
	};
	const tag = (el, style) => {
		let s = '<' + el.localName;
		for (const a of el.attributes) if (style === null || a.name !== 'style') s += ` ${a.name}="${attr(a.value)}"`;
		if (style !== null) s += ` style="${attr(style)}"`;
		return s + '>';
	};
	const close = el => voidTags.has(el.localName) ? '' : `</${el.localName}>`;
	const text = (t, a, b) => esc(shownText(t, a, b)).replace(/^ | $/g, '<span>\u00a0</span>');
	// inner is the markup of node n, of what of it r holds.
	const inner = n => {
		if (n.nodeType === 3) return text(n, n === r.startContainer ? r.startOffset : 0, n === r.endContainer ? r.endOffset : n.data.length);
		if (n.nodeType !== 1 || /^(script|style|template)$/.test(n.localName)) return '';
		return tag(n, null) + kids(n) + close(n);
	};
	const kids = n => {
		let s = '';
		for (const c of n.childNodes) if (r.intersectsNode(c)) s += inner(c);
		return s;
	};
	const top = n => {
		if (n.nodeType === 3) {
			const s = inner(n);
			return s && `<span style="${attr(styleOf(n.parentNode, false) + ' display: inline !important; float: none;')}">${s}</span>`;
		}
		if (n.nodeType !== 1 || /^(script|style|template)$/.test(n.localName)) return '';
		return tag(n, styleOf(n, true)) + kids(n) + close(n);
	};
	let ca = r.commonAncestorContainer;
	const host = editingHost(ca) ?? document.body;
	let wrap = null;
	for (let e = ca.nodeType === 1 ? ca : ca.parentNode; e && e !== host && e.nodeType === 1; e = e.parentNode) {
		const name = e.localName === 'tbody' || e.localName === 'tr' ? 'table' : e.localName;
		if (wrapTags.has(name) || wrapBlocks.has(name)) wrap = e.localName === name ? e : e.closest('table');
	}
	if (wrap) {
		let s = ca.nodeType === 1 ? kids(ca) : inner(ca);
		for (let e = ca.nodeType === 1 ? ca : ca.parentNode; e !== wrap; e = e.parentNode) s = tag(e, null) + s + close(e);
		return tag(wrap, styleOf(wrap, true)) + s + close(wrap);
	}
	if (ca.nodeType !== 1) return top(ca);
	let s = '';
	for (const c of ca.childNodes) if (r.intersectsNode(c)) s += top(c);
	return s;
}

// shownText is the text of text node t from a to b as it shows: its white
// space collapsed, with what is before and after it on its line.
function shownText(t, a, b) {
	const s = t.data;
	if (keepsSpaces(t.parentNode)) return s.slice(a, b);
	const ws = c => c === ' ' || c === '\t' || c === '\n' || c === '\r' || c === '\f';
	let space = true;
	for (let p = lineLeaf(t, true); p; p = lineLeaf(p, true)) {
		if (p.nodeType === 3 && !p.data) continue;
		space = p.nodeType === 3 && ws(p.data.at(-1));
		break;
	}
	let out = '';
	for (let i = 0; i < s.length; i++) {
		const c = s[i], w = ws(c);
		if (i >= a && i < b && !(w && space)) out += w ? ' ' : c;
		space = w;
	}
	if (out.endsWith(' ') && !/[^ \t\n\r\f]/.test(s.slice(b))) {
		let after = false;
		for (let p = lineLeaf(t, false); p && !after; p = lineLeaf(p, false)) after = p.nodeType !== 3 || /[^ \t\n\r\f]/.test(p.data);
		if (!after) out = out.slice(0, -1);
	}
	return out;
}

// lineLeaf is the text or atom before node x, if back, or after it, on its
// line, or null if the line ends first.
function lineLeaf(x, back) {
	for (;;) {
		let y = back ? x.previousSibling : x.nextSibling;
		while (!y) {
			x = x.parentNode;
			if (x?.nodeType !== 1 || isBlock(x) || x === document.body || x === editingHost(x)) return null;
			y = back ? x.previousSibling : x.nextSibling;
		}
		while (y.nodeType === 1 && !isAtom(y) && !isBlock(y) && (back ? y.lastChild : y.firstChild)) y = back ? y.lastChild : y.firstChild;
		if (isBr(y) || isBlock(y)) return null;
		if (y.nodeType === 3 || isAtom(y)) return y;
		x = y;
	}
}

function execCommand(command, value) {
	const c = String(command).toLowerCase();
	const { field, host } = commandTarget();
	value = value === undefined ? '' : String(value);
	switch (c) {
	case 'selectall':
		if (field) field.select();
		else userSelectAll(host);
		return true;
	case 'stylewithcss':
		styleWithCSS = value.toLowerCase() !== 'false';
		return true;
	case 'usecss':
		styleWithCSS = value.toLowerCase() === 'false';
		return true;
	case 'defaultparagraphseparator': {
		const v = value.toLowerCase();
		if (v !== 'div' && v !== 'p') return false;
		paragraphTag = v;
		return true;
	}
	case 'unselect':
		theSelection.removeAllRanges();
		return true;
	case 'undo':
		return undoCommand(false);
	case 'redo':
		return undoCommand(true);
	case 'copy':
	case 'cut':
		// Scripts copy and cut only for the user.
		return h.userActive() && clipboardOp(c, true);
	case 'paste':
	case 'pasteandmatchstyle':
		return false;
	}
	const typ = editCommands[c];
	if (field) {
		if (c === 'inserthtml') {
			const t = document.createElement('template');
			t.innerHTML = value;
			return h.execField(ref(field), 'insertText', t.content.textContent);
		}
		return !!typ && h.execField(ref(field), typ, value);
	}
	if (!host) return false;
	const was = plainEdit;
	plainEdit = editKeyword(host) === 'plaintext-only';
	const events = [];
	let ret = false;
	try {
		recorded(host, typingKinds[typ], () => {
			ret = hostCommand(host, c, typ, value, (t, d) => events.push([t, d]));
			return events.length > 0;
		});
	} finally {
		plainEdit = was;
	}
	for (const [t, d] of events) fireTrusted(host, new InputEvent('input', { bubbles: true, inputType: t, data: d }));
	return ret;
}

// hostCommand runs command c, of input type typ if it is an edit of
// text, with value in host, reporting what execCommand does, and gives
// fire the input events it fires, which a step that fires none is not.
function hostCommand(host, c, typ, value, fire) {
	if (typ === 'insertText') {
		insertLines(host, value, fire);
		return true;
	}
	if (typ) {
		if (edit(host, typ, '')) fire(typ, null);
		return true;
	}
	if (c === 'transpose') return transpose(host, fire);
	if (plainEdit) return false;
	const st = styleCommands[c];
	if (st) {
		if (st === 'fontSize' && !sizeValue(value)) return false;
		if ((st === 'foreColor' || st === 'backColor') && h.cssColor(value) === -1) {
			if (!collapsed()) fire('', null);
			return true;
		}
		if (formatText(host, st, value)) fire(textStyles[st].input ?? '', null);
		return true;
	}
	switch (c) {
	case 'createlink':
		if (!createLink(host, value)) return false;
		fire('insertLink', value);
		return true;
	case 'unlink':
		if (!unformat(host, 'link')) return false;
		fire('', null);
		return true;
	case 'removeformat':
		if (!unformat(host, 'removeFormat')) return false;
		fire('formatRemove', null);
		return true;
	case 'inserthtml': {
		// Chrome fires input for its insertion that fails all the same.
		const ok = insertHTML(host, value);
		fire('', null);
		return ok;
	}
	case 'insertimage': {
		const img = document.createElement('img');
		if (value) img.setAttribute('src', value);
		insertAtom(host, img);
		fire('', null);
		return true;
	}
	case 'inserthorizontalrule': {
		const hr = document.createElement('hr');
		if (value) hr.id = value;
		insertAtom(host, hr);
		fire('', null);
		return true;
	}
	case 'formatblock': {
		const ok = formatBlock(host, value);
		// Chrome runs the command for any name, which does nothing
		// for one formatBlock does not make.
		if (ok || /^<?[A-Za-z_][\w.-]*>?$/.test(value.trim())) fire('', null);
		return ok;
	}
	}
	const b = blockCommands[c];
	if (!b || !b(host, value)) return false;
	if (blockInputs[c]) fire(blockInputs[c], null);
	return true;
}

function queryCommandEnabled(command) {
	const c = String(command).toLowerCase();
	if (alwaysCommands.has(c)) return true;
	if (c === 'undo' || c === 'redo') return h.canUndo(c === 'redo');
	const { field, host } = commandTarget();
	if (c === 'unselect') return !!selection.range || !!field;
	if (c === 'copy' || c === 'cut') {
		const some = field ? field.selectionStart !== field.selectionEnd : !!selection.range && !collapsed();
		return some && (c === 'copy' || (field ? !field.readOnly && !field.disabled : !!host));
	}
	if (c === 'paste' || c === 'pasteandmatchstyle') return false;
	if (field) return !field.readOnly && !field.disabled && (!!editCommands[c] || c === 'inserthtml' || c === 'transpose');
	if (!host) return false;
	if (editCommands[c] || c === 'transpose') return true;
	if (editKeyword(host) === 'plaintext-only') return false;
	if (c === 'removeformat' || c === 'unlink') return !collapsed();
	return richCommands.has(c);
}

// queryCommandState is whether the selection has what command c does.
function queryCommandState(command) {
	const c = String(command).toLowerCase(), st = styleCommands[c];
	if (st) return !textStyles[st].value && stateOf(st) === true;
	if (c === 'insertorderedlist') return listState('ol');
	if (c === 'insertunorderedlist') return listState('ul');
	if (c.startsWith('justify')) return alignState(c);
	return c === 'stylewithcss' && styleWithCSS;
}

function queryCommandValue(command) {
	const c = String(command).toLowerCase(), st = styleCommands[c];
	if (st) return textStyles[st].value ? valueOf(st) : String(stateOf(st) === true);
	switch (c) {
	case 'formatblock': return blockValue();
	case 'defaultparagraphseparator': return paragraphTag;
	case 'insertorderedlist': case 'insertunorderedlist': case 'stylewithcss':
	case 'justifyleft': case 'justifycenter': case 'justifyright': case 'justifyfull':
		return String(queryCommandState(c));
	}
	return '';
}

// selectionMoved focuses the editing host a script or the mouse put the
// start of the selection in, as Chrome does, leaving the selection as it
// is.
let focusingSelection = false;
function selectionMoved() {
	const r = selection.range;
	const host = r && editingHost(r.startContainer);
	if (!host || document.activeElement === host) return;
	focusingSelection = true;
	try {
		host.focus({ preventScroll: true });
	} finally {
		focusingSelection = false;
	}
}

class PromiseRejectionEvent extends Event {
	#promise; #reason;
	constructor(type, init) {
		needs('PromiseRejectionEvent', 2, arguments.length);
		super(type, init);
		if (init == null || !('promise' in init)) throw new TypeError("Failed to construct 'PromiseRejectionEvent': required member promise is undefined.");
		this.#promise = init.promise;
		this.#reason = init.reason;
	}
	get promise() { return this.#promise; }
	get reason() { return this.#reason; }
}

const told = S.told ??= new WeakSet(); // the promises unhandledrejection was fired for

// rejections fires unhandledrejection for the promises rejected with no
// handler that still have none, reporting the reason of each not
// canceled, and rejectionhandled for those it told of that have one now:
// list is a promise, its reason and whether it is handled, for each report.
function rejections(...list) {
	const waiting = new Map();
	for (let i = 0; i < list.length; i += 3) {
		const [p, reason, handled] = list.slice(i, i + 3);
		if (!handled) {
			waiting.set(p, reason);
		} else if (waiting.has(p)) {
			waiting.delete(p);
		} else if (told.has(p)) {
			told.delete(p);
			try {
				fireNative(g, new PromiseRejectionEvent('rejectionhandled', { promise: p, reason }));
			} catch (e) {
				reportError(e);
			}
		}
	}
	for (const [p, reason] of waiting) {
		told.add(p);
		let report = true;
		try {
			report = fireNative(g, new PromiseRejectionEvent('unhandledrejection', { promise: p, reason, cancelable: true }));
		} catch (e) {
			reportError(e);
		}
		if (report) h.reportError('(in promise) ' + format(reason));
	}
}

const CSS = {
	escape(s) {
		return String(s).replace(/[\0-\x1f\x7f]|^-?\d|^-$|[^\w -￿-]/g, (c, i) => {
			if (c === '\0') return '�';
			if (/[\0-\x1f\x7f]/.test(c) || /^-?\d$/.test(c) && i === 0) {
				const d = c.length === 2 ? c[1] : c;
				return (c.length === 2 ? '-' : '') + '\\' + d.charCodeAt(0).toString(16) + ' ';
			}
			return '\\' + c;
		});
	},
	supports(...a) {
		if (a.length === 0) throw new TypeError("Failed to execute 'supports' on 'CSS': 1 argument required, but only 0 present.");
		return a.length === 1 ? h.supports(String(a[0])) : h.supportsDecl(String(a[0]), String(a[1]));
	},
};

// Window is the window's class.
class Window extends EventTarget {
	constructor() { illegal('Window'); super(); }
	get [Symbol.toStringTag]() { return 'Window'; }
}
// The window inherits from Window.prototype, then its named properties
// object, then EventTarget.prototype, as WebIDL has a [Global] interface's.
// The named properties are the elements the document names, one by
// itself and more in a collection, hidden by a property of the name the
// window or another object of its prototype chain has, which
// h.windowProperties looks for past this object.
const windowProperties = h.windowProperties(EventTarget.prototype, (name, hs) =>
	Object.hasOwn(g, name) || Object.hasOwn(Window.prototype, name) ? undefined : hs.length === 1 ? wrap(hs[0]) : staticList(hs, false));
Object.defineProperty(windowProperties, Symbol.toStringTag, { configurable: true, value: 'WindowProperties' });
Object.setPrototypeOf(Window.prototype, windowProperties);
Object.setPrototypeOf(g, Window.prototype);

const globals = {
	window: g, self: g, globalThis: g, document, console,
	// A page is the top level browsing context, with no frames of its own
	// to script.
	top: g, parent: g, frames: g, length: 0, opener: null, frameElement: null,
	EventTarget, Event, CustomEvent, UIEvent, MouseEvent, PointerEvent, WheelEvent, KeyboardEvent,
	DragEvent, TransitionEvent, AnimationEvent, ContentVisibilityAutoStateChangeEvent, DataTransfer, DataTransferItem, DataTransferItemList, FileList, DOMImplementation, DOMParser, XMLSerializer, Window,
	FocusEvent, InputEvent, SubmitEvent, ErrorEvent, Node, Attr, NamedNodeMap, CharacterData, Text, Comment, CDATASection, ProcessingInstruction, DocumentType,
	DocumentFragment, Element, HTMLElement, SVGElement, MathMLElement, Document, DOMException, QuotaExceededError, DOMTokenList,
	CSSStyleDeclaration, NodeList, HTMLCollection, HTMLOptionsCollection, HTMLFormControlsCollection, RadioNodeList, ValidityState, ElementInternals, CustomStateSet, HTMLAllCollection, DOMRect, DOMRectReadOnly, DOMRectList, DOMPoint, DOMPointReadOnly, DOMQuad, AbortController, AbortSignal, CSS, HTMLDocument, XMLDocument,
	NodeFilter, TreeWalker, NodeIterator, XPathResult, XPathExpression, XPathEvaluator, StyleSheet, CSSStyleSheet, ShadowRoot, customElements, CustomElementRegistry,
	AbstractRange, Range, StaticRange, Selection, CaretPosition, PromiseRejectionEvent, IdleDeadline,
	TaskController, TaskSignal, TaskPriorityChangeEvent, Scheduler, Scheduling, TimeRanges, DOMStringMap,
	getSelection: () => theSelection,
	setTimeout(handler, timeout = 0, ...args) { return setTimer(handler, timeout, args, false, 'TimerHandler:setTimeout'); },
	setInterval(handler, timeout = 0, ...args) { return setTimer(handler, timeout, args, true, 'TimerHandler:setInterval'); },
	clearTimeout(id = 0) { clearTimer(id); },
	clearInterval(id = 0) { clearTimer(id); },
	requestAnimationFrame(cb) {
		if (!winOf.has(WINDOW)) return 0;
		const id = rafs.next++;
		rafs.frames.set(id, cb);
		h.wantFrame();
		return id;
	},
	cancelAnimationFrame(id) { rafs.frames.delete(id); },
	requestIdleCallback(cb) { return setTimer(() => cb(idleDeadline(h.now() + 50)), 1, [], false, 'IdleRequestCallback', cb); },
	cancelIdleCallback(handle) { clearTimer(handle); },
	queueMicrotask(fn) {
		Promise.resolve().then(() => {
			try {
				fn();
			} catch (e) {
				reportError(e);
			}
		});
	},
	reportError(e) { reportError(e); },
	alert(message = '') { h.dialog('alert', String(message), ''); },
	confirm(message = '') { return h.dialog('confirm', String(message), '') !== null; },
	prompt(message = '', defaultValue = '') { return h.dialog('prompt', String(message), String(defaultValue)); },
	getComputedStyle(el) {
		// An element of any window's realm, as WebIDL checks its brand.
		const r = refs.get(el), pseudo = arguments[1];
		if (r === undefined || h.type(r) !== 1) throw new TypeError("getComputedStyle's argument is not an Element");
		return computedProxy(el, pseudo == null ? undefined : String(pseudo));
	},
	scrollTo() { scrollViewport(arguments[0], arguments[1], false); },
	scroll() { scrollViewport(arguments[0], arguments[1], false); },
	scrollBy() { scrollViewport(arguments[0], arguments[1], true); },
	focus() { h.focusWindow(); }, blur() {},
	devicePixelRatio: 1,
};
for (const [k, i] of [['scrollX', 0], ['scrollY', 1], ['pageXOffset', 0], ['pageYOffset', 1]]) {
	Object.defineProperty(globals, k, accessors({ get [k]() { return h.scroll(true)[i]; } }));
}
for (const k of Object.keys(globals)) {
	const d = Object.getOwnPropertyDescriptor(globals, k);
	d.enumerable = false;
	d.configurable = true;
	Object.defineProperty(g, k, d);
}
Object.defineProperty(g, Symbol.toStringTag, { configurable: true, value: 'Window' });
Object.defineProperty(g, 'event', accessors({
	get event() {
		for (let i = invoking.length - 2; i >= 0; i -= 2) {
			const t = invoking[i + 1];
			if (!isNode(t) || !(t.getRootNode() instanceof ShadowRoot)) return invoking[i];
		}
		return undefined;
	},
	set event(v) { Object.defineProperty(g, 'event', { configurable: true, enumerable: true, writable: true, value: v }); },
}));
Object.defineProperty(g, 'innerWidth', { ...accessors({ get innerWidth() { return h.viewport()[0]; } }), enumerable: false });
Object.defineProperty(g, 'innerHeight', { ...accessors({ get innerHeight() { return h.viewport()[1]; } }), enumerable: false });
eventHandlers(g, windowHandlers);
eventHandlers(HTMLElement.prototype, elementHandlers);
eventHandlers(SVGElement.prototype, elementHandlers);
eventHandlers(MathMLElement.prototype, elementHandlers);
eventHandlers(Document.prototype, documentHandlers);
eventHandlers(Element.prototype, ['beforecopy', 'beforecut', 'beforepaste', 'fullscreenchange', 'fullscreenerror', 'search',
	'webkitfullscreenchange', 'webkitfullscreenerror']);
eventHandlers(HTMLMediaElement.prototype, ['encrypted', 'waitingforkey']);
eventHandlers(htmlClasses.get('Video').prototype, ['enterpictureinpicture', 'leavepictureinpicture']);
eventHandlers(ShadowRoot.prototype, ['slotchange']);
for (const type of bodyHandlers)
	for (const n of ['Body', 'FrameSet'])
		Object.defineProperty(htmlClasses.get(n).prototype, 'on' + type, accessors({
			get ['on' + type]() { return g['on' + type]; },
			set ['on' + type](fn) { g['on' + type] = fn; },
		}));

// Custom element reactions to what changes the tree and attributes.
{
	const { insert, remove, replace, setText, setInnerHTML, setAttr, removeAttr, clone } = h;
	const kids = r => h.children(r, false);
	const inserted = c => h.type(c) === 11 ? kids(c) : [c];
	const observed = (n, name) => {
		const el = ceDefs.size ? wrap(n) : null;
		const d = el && ceDefOf.get(el);
		if (!d || !d.attributeChanged) return null;
		const a = h.ns(n) === 'http://www.w3.org/1999/xhtml' ? String(name).toLowerCase() : String(name);
		return d.observed.has(a) ? [el, d, a] : null;
	};
	// A node moved is taken out of its parent first, which resets the form
	// owners of the form-associated custom elements in it.
	const moving = c => facesMade && h.type(c) !== 11 && h.parent(c) ? faceChanges(c) : [];
	// Attributes that change form owners or disabledness.
	const faceAttr = name => facesMade && /^(disabled|form|id)$/i.test(name);
	Object.assign(h, {
		insert(p, c, before) {
			if (!ceDefs.size) return insert(p, c, before);
			const ks = inserted(c);
			const gone = leavingCustom(ks);
			const out = moving(c);
			insert(p, c, before);
			disconnected(gone);
			faceReact(out);
			connected(ks);
			if (facesMade) faceReact(faceChanges());
		},
		remove(p, c) {
			if (!ceDefs.size) return remove(p, c);
			const gone = leavingCustom([c]);
			remove(p, c);
			disconnected(gone);
			if (facesMade) faceReact(faceChanges());
		},
		replace(p, c, old) {
			if (!ceDefs.size) return replace(p, c, old);
			const ks = inserted(c);
			const gone = leavingCustom(c === old ? ks : [old, ...ks]);
			const out = moving(c);
			replace(p, c, old);
			disconnected(gone);
			faceReact(out);
			connected(ks);
			if (facesMade) faceReact(faceChanges());
		},
		setText(n, v) {
			if (!ceDefs.size) return setText(n, v);
			const gone = leavingCustom(kids(n));
			setText(n, v);
			disconnected(gone);
			if (facesMade) faceReact(faceChanges());
		},
		setInnerHTML(n, v, run, shadows) {
			if (!ceDefs.size) return setInnerHTML(n, v, run, shadows);
			const t = h.local(n) === 'template' && h.ns(n) === 'http://www.w3.org/1999/xhtml' ? h.content(n) : n;
			const gone = leavingCustom(kids(t));
			setInnerHTML(n, v, run, shadows);
			disconnected(gone);
			if (t === n) for (const k of kids(t)) upgradeIn(k);
			if (facesMade) faceReact(faceChanges());
		},
		setAttr(n, name, v) {
			const o = observed(n, name);
			if (!o) {
				setAttr(n, name, v);
				if (faceAttr(name)) faceReact(faceChanges());
				return;
			}
			const old = h.getAttr(n, name);
			setAttr(n, name, v);
			reaction(o[0], o[1].attributeChanged, [o[2], old, h.getAttr(n, name)]);
			if (faceAttr(name)) faceReact(faceChanges());
		},
		removeAttr(n, name) {
			const o = observed(n, name);
			if (!o) {
				removeAttr(n, name);
				if (faceAttr(name)) faceReact(faceChanges());
				return;
			}
			const old = h.getAttr(n, name);
			removeAttr(n, name);
			if (old !== null) reaction(o[0], o[1].attributeChanged, [o[2], old, null]);
			if (faceAttr(name)) faceReact(faceChanges());
		},
		clone(r, deep) {
			const c = clone(r, deep);
			if (ceDefs.size) upgradeIn(c);
			return c;
		},
	});
}

// linkHook is called with each link element put in the document,
// imageHook with each image element whose image data is to be updated
// that no script changed the source of, and mediaHook with each media
// element the parser made.
let linkHook, imageHook, mediaHook, loadDelayHook;
// filesHook is called with each file input a script gives files, and
// those files.
let filesHook;
// animations makes animations, as web.js sets it.
let animations;

function fireTrusted(t, ev) {
	trust.next = true;
	try {
		return t.dispatchEvent(ev);
	} finally {
		trust.next = false;
	}
}

// fireNative is fireTrusted for a dispatch with no script running below
// it, whose listeners' microtasks run as each returns.
function fireNative(t, ev) {
	const n = native;
	native = true;
	try {
		return fireTrusted(t, ev);
	} finally {
		native = n;
	}
}

// What the Go side calls.
return {
	api: {
		DOMException, QuotaExceededError, Event, EventTarget, Element, Node, Document, DOMRect, document, setTimer, clearTimer, reportError, eventHandlers, builtins, onListen, accessors, unforgeable, shared: S,
		illegal, below, interfaceOf, needs, platform, fileList, listFiles, DOMRectReadOnly, DOMPoint, DOMPointReadOnly, DOMQuad, svgOrder,
		// typedomHost is what CSS Typed OM reads and writes styles with.
		typedomHost: {
			declarations, setDeclarations, expanded, isShorthand, longhands, propName,
			isProperty: p => h.isProperty(p),
			shorthandValue: (m, p) => h.declValue(flat(m), p),
			mathText: s => h.mathText(s),
			computedValue: (el, p) => h.computedValue(ref(el), p),
			customProperties: el => {
				const s = h.customProperties(ref(el));
				return s ? s.split(' ') : [];
			},
		},
		setEventClass(f) { eventClass = f; },
		// setModules gives the window's loaders of CSS Typed OM and of the
		// SVG DOM, which load them in its realm.
		setModules(typedom, svgdom) { typedomModule = typedom; svgdomModule = svgdom; },
		setFileOf(f) { fileOf = f; },
		// interfacesMade notes the window's interfaces made, those on it.
		interfacesMade() {
			for (const k of Object.getOwnPropertyNames(g)) {
				const v = Object.getOwnPropertyDescriptor(g, k)?.value;
				if (typeof v === 'function') platform.add(v);
			}
			madeAll = true;
		},
		// fireTrusted dispatches event ev at target t as the platform does,
		// trusted.
		fireTrusted,
		fireNative,
		// setEventParent makes parent(ev) the event target events at t go
		// on to, and listenersThrew reports whether a listener threw as ev
		// was last dispatched.
		setEventParent(t, parent) { jsParents.set(t, parent); },
		listenersThrew: ev => !!state.get(ev)?.threw,
		dispatching: ev => !!state.get(ev)?.dispatching,
		isWindow: o => winRefs.has(o),
		wrap, AbortController, weak, deref, scheduler, scheduling, eventCounts, host: h, ref: o => refs.get(o) || 0, declarations: declProxy, declBlock, declText: blockText,
		peek: r => nodes.get(r) || (loose.has(r) ? deref(loose.get(r)) : undefined),
		onLink: f => { linkHook = f; },
		filesOf: el => faceFiles.get(el) ?? pickedFiles(el).list,
		onFaceValue: f => { faceValueHook = f; },
		onFiles: f => { filesHook = f; },
		onImage: f => { imageHook = f; },
		onMedia: f => { mediaHook = f; },
		timeRanges: list => new TimeRanges(made, list),
		// onLoadDelay gives what reports whether something delays the
		// document's load event, of it or, given true, of the document of
		// its window alone.
		onLoadDelay: f => { loadDelayHook = f; },
		// onAnimations gives element.animate, getAnimations and
		// document.timeline what makes them.
		onAnimations: o => { animations = o; },
		onScriptTimed: f => { scriptTimed = f; },
	},
	wrap,
	sweep, loosen,
	// yieldNodes gives up the objects of the nodes of handles rs, which
	// moved to another page's document, and takeNodes takes them, os, for
	// the nodes of its page they now are.
	yieldNodes(rs) {
		return rs.map(r => {
			let o = nodes.get(r);
			nodes.delete(r);
			const w = loose.get(r);
			loose.delete(r);
			if (!o && w) o = deref(w);
			return o;
		});
	},
	takeNodes(rs, os) {
		rs.forEach((r, i) => {
			const o = os[i];
			if (!o) return;
			h.hold(o, r);
			if (h.connected(r)) nodes.set(r, o);
			else loose.set(r, weak(o));
		});
	},
	// forgetWindow forgets the window of a frame whose event target is
	// handle target and document doc, which closed, and its timers.
	forgetWindow(target, doc, id) {
		for (const [tid, t] of timers) if (t.win === target) clearTimer(tid);
		const held = loose.get(doc), d = nodes.get(doc) ?? (held && deref(held));
		if (d) {
			closedDocs.add(d);
			S.closedCount = (S.closedCount ?? 0) + 1;
			if (outDocs.has(d)) S.closedOut = true;
		}
		const w = winOf.get(target);
		for (const e of S.windows ?? []) {
			if (e.g !== w) continue;
			e.closed();
			S.windows.delete(e);
		}
		winOf.delete(target);
		makers.delete(doc);
		S.sameVM?.delete(id);
	},
	refOf: o => (winRefs.get(o) ?? refs.get(o)) || 0,
	// eraseListeners takes away the listeners and event handlers of the
	// node or window whose handle is r, as document.open does.
	eraseListeners(r) {
		const t = winOf.get(r) ?? wrap(r);
		for (const l of [...(lists.get(t) ?? [])]) t.removeEventListener(l.type, l.cb, l.capture);
		handlers.delete(t);
	},
	invoke,
	mkEvent,
	fire,
	frame,
	// listenerTimed lists the script of the listener invoke last called,
	// for an event of type, which ran from start to end.
	listenerTimed(type, start, end) {
		if (invoked) scriptTimed('event-listener', targetName(invoked[0]) + '.on' + type, sourceOf(invoked[1], type), start, end);
	},
	bindInline: r => bindInline(wrap(r)),
	linked: r => linkHook?.(wrap(r)),
	imaged: r => imageHook?.(wrap(r)),
	mediaed: r => mediaHook?.(wrap(r)),
	// faceReset runs the formResetCallback of form-associated custom
	// element r, which its form reset.
	faceReset: r => {
		const el = wrap(r), d = ceDefOf.get(el);
		if (d?.formReset) reaction(el, d.formReset, []);
	},
	faceRestore: (r, vec) => restoreFace(wrap(r), vec),
	loadDelayed: own => !!loadDelayHook?.(own),
	// pattern matches value v against pattern attribute p as Chrome does,
	// with the v flag and anchored, with the engine's own RegExp and exec:
	// 0 if it matches, 1 if not, 2 if p is no valid pattern.
	pattern: (() => {
		const RE = RegExp, exec = RegExp.prototype.exec, cache = new Map();
		return (p, v) => {
			let re = cache.get(p);
			if (re === undefined) {
				try { re = new RE('^(?:' + p + ')$', 'v'); } catch { re = null; }
				if (cache.size >= 64) cache.clear();
				cache.set(p, re);
			}
			return re === null ? 2 : exec.call(re, v) !== null ? 0 : 1;
		};
	})(),
	inline: [...new Set([...elementHandlers, ...bodyHandlers])].map(t => `[on${t}]`).join(', '),
	setCurrent: r => {
		if (r && ceDefs.size) parsedIn();
		currentScript = wrap(r);
	},
	setReady: s => {
		readyState = s;
		if (ceDefs.size) parsedIn();
	},
	rejections,
	settle: (p, s, external) => p.then(() => { if (external) fireTrusted(wrap(s), new Event('load')); }, e => {
		if (fetchFailures.has(e)) fireTrusted(wrap(s), new Event('error'));
		else reportError(e);
	}),
	reportError,
	// evaluated reports what the module graph whose evaluation is p threw.
	evaluated: p => { p.then(undefined, reportError); },
	// automate settles what a script that automates the page gave, v, the
	// id'th: called with the value arg, JSON, gives if it is a function,
	// after els, an element for mode 1 or an array of them for 2, and
	// awaited, it comes to h.automated as JSON, undefined for undefined,
	// or what it threw to h.automateFailed as its message and stack. For
	// mode 3 function v is called at each animation frame until what it
	// gives is truthy, as Playwright's waitForFunction polls; if v is not a
	// function, its script, els, is evaluated anew each time after it.
	automate(v, arg, id, mode, els) {
		const done = s => h.automated(id, s);
		const thrown = e => e instanceof Error ? h.automateFailed(id, String(e.message), String(e.stack ?? '')) : h.automateFailed(id, String(e), '');
		const a = arg === undefined ? undefined : fromJSON(arg);
		if (mode === 3) {
			const fn = typeof v === 'function' ? v : null;
			let first = !fn;
			const poll = () => {
				let r;
				try {
					if (first) r = v, first = false;
					else r = fn ? fn(a) : globalEval(els);
				} catch (e) {
					thrown(e);
					return;
				}
				if (r) settle(r);
				else {
					rafs.frames.set(rafs.next++, poll);
					h.wantFrame();
				}
			};
			poll();
			return;
		}
		try {
			if (typeof v === 'function') v = mode ? v(els, a) : v(a);
		} catch (e) {
			thrown(e);
			return;
		}
		settle(v);
		function settle(v) {
			thenOf.call(resolved(v), x => {
				let s;
				try {
					s = asJSON(x);
				} catch (e) {
					thrown(e);
					return;
				}
				done(s);
			}, thrown);
		}
	},
	// moduleFetchFailed is the error of a module whose file at url did not
	// load, which fires error at the module script whose graph holds it.
	moduleFetchFailed: url => {
		const e = new TypeError(`Failed to fetch dynamically imported module: ${url}`);
		fetchFailures.add(e);
		return e;
	},
	// metaResolve is import.meta.resolve of the module whose key is key.
	metaResolve: key => ({ resolve(specifier) { return h.resolveSpecifier(key, String(specifier)); } }).resolve,
	importMapError: (syntax, msg) => reportError(new (syntax ? SyntaxError : TypeError)(msg)),
	fireLater: (s, type) => setTimer(() => fireNative(wrap(s), new Event(type)), 0, []),
	edit: editOp,
	shot: shotOp,
	// bind defines each function of fns, which call Go, on the window by
	// its name.
	bind: fns => {
		for (const [name, fn] of Object.entries(fns))
			Object.defineProperty(g, name, { configurable: true, writable: true, value: fn });
	},
};
})
