// The Payment Request API, as Chrome has it: PaymentRequest checks what it
// is given as Blink's payment_request.cc does, and looks for the apps of
// its methods as Chrome's browser does, downloading the manifests of
// those named by URL (through js/payment.go). There are no payment apps
// here to install or show, so none is ever found: canMakePayment() is
// false and show() fails with the reason Chrome gives.
(function (h, g, api, shared) {
'use strict';
const { DOMException, illegal, setTimer } = api;
const made = Symbol();
const task = fn => setTimer(fn, 0, [], false);

// ── conversions and errors ─────────────────────────────────────────────

const exec = (op, iface = 'PaymentRequest') => `Failed to execute '${op}' on '${iface}': `;
const making = iface => `Failed to construct '${iface}': `;
const required = (pre, n, got) => {
	if (got < n) throw new TypeError(`${pre}${n} argument${n > 1 ? 's' : ''} required, but only ${got} present.`);
};
const str = v => {
	if (typeof v === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
	return String(v);
};
const asStr = v => str(v);
const asBool = v => !!v;
const asObject = (v, at) => {
	if (v === null || typeof v !== 'object' && typeof v !== 'function') throw new TypeError(at + "Failed to convert value to 'object'.");
	return v;
};
const oneOf = (values, type) => (v, at) => {
	const s = str(v);
	if (!values.includes(s)) throw new TypeError(at + `The provided value '${s}' is not a valid enum value of type ${type}.`);
	return s;
};
const sequence = convert => (v, at) => {
	if (v === null || typeof v !== 'object' && typeof v !== 'function' || typeof v[Symbol.iterator] !== 'function')
		throw new TypeError(at + 'The provided value cannot be converted to a sequence.');
	return Array.from(v, x => convert(x, at));
};
// dict converts init, a dictionary named name, as WebIDL does: members
// are [name, convert, default, required], those it inherits first, each
// dictionary's in the order of their names.
function dict(pre, name, init, members) {
	if (init != null && typeof init !== 'object' && typeof init !== 'function')
		throw new TypeError(pre + `The provided value is not of type '${name}'.`);
	const out = {};
	for (const [k, convert, fallback, need] of members) {
		const v = init == null ? undefined : init[k];
		const at = `${pre}Failed to read the '${k}' property from '${name}': `;
		if (v === undefined) {
			if (need) throw new TypeError(at + 'Required member is undefined.');
			if (fallback !== undefined) out[k] = fallback;
		} else out[k] = convert(v, at);
	}
	return out;
}
const amount = (v, at) => dict(at, 'PaymentCurrencyAmount', v, [['currency', asStr, undefined, true], ['value', asStr, undefined, true]]);
const item = (v, at) => dict(at, 'PaymentItem', v, [['amount', amount, undefined, true], ['label', asStr, undefined, true], ['pending', asBool, false]]);
const shippingOption = (v, at) => dict(at, 'PaymentShippingOption', v, [
	['amount', amount, undefined, true], ['id', asStr, undefined, true], ['label', asStr, undefined, true], ['selected', asBool, false],
]);
const modifier = (v, at) => dict(at, 'PaymentDetailsModifier', v, [
	['additionalDisplayItems', sequence(item)], ['data', asObject], ['supportedMethods', asStr, undefined, true], ['total', item],
]);
const methodData = (v, at) => dict(at, 'PaymentMethodData', v, [['data', asObject], ['supportedMethods', asStr, undefined, true]]);
const base = [['displayItems', sequence(item)], ['modifiers', sequence(modifier)], ['shippingOptions', sequence(shippingOption)]];
const detailsInit = (pre, v) => dict(pre, 'PaymentDetailsInit', v, [...base, ['id', asStr], ['total', item]]);
const addressErrors = (v, at) => dict(at, 'AddressErrors', v, ['addressLine', 'city', 'country', 'dependentLocality', 'organization',
	'phone', 'postalCode', 'recipient', 'region', 'sortingCode'].map(k => [k, asStr]));
const detailsUpdate = (pre, v) => dict(pre, 'PaymentDetailsUpdate', v, [...base, ['error', asStr], ['paymentMethodErrors', asObject],
	['shippingAddressErrors', addressErrors], ['total', item]]);
const shippingTypes = ['shipping', 'delivery', 'pickup'];
const options = (pre, v) => dict(pre, 'PaymentOptions', v, [
	['requestPayerEmail', asBool, false], ['requestPayerName', asBool, false], ['requestPayerPhone', asBool, false],
	['requestShipping', asBool, false], ['shippingType', oneOf(shippingTypes, 'PaymentShippingType'), 'shipping'],
]);

// ── what PaymentsValidators and payment_request.cc check ──────────────

const maxString = 1024, maxList = 1024;
const console = (level, msg) => h.payConsole(level, msg);

// validMethod is IsValidMethodFormat: a standardized identifier, or an
// https URL, or http on the local host, without credentials.
function validMethod(id) {
	let u;
	try {
		u = new g.URL(id);
	} catch {
		return /^[a-z]+[0-9a-z]*(-[a-z]+[0-9a-z]*)*$/.test(id);
	}
	if (u.username || u.password) return false;
	return u.protocol === 'https:' || u.protocol === 'http:' && local(u.hostname);
}
const local = host => host === 'localhost' || host.endsWith('.localhost') || host === '[::1]' || /^127(\.\d+){3}$/.test(host);

// item validates a total, display item or shipping option, named name.
function checkItem(it, name) {
	if (it.label.length > maxString) throw new TypeError(`The label for ${name} cannot be longer than 1024 characters`);
	if (it.amount.currency.length > maxString) throw new TypeError(`The currency code for ${name} cannot be longer than 1024 characters`);
	if (it.amount.value.length > maxString) throw new TypeError(`The amount value for ${name} cannot be longer than 1024 characters`);
	if (!/^[A-Z]{3}$/i.test(it.amount.currency))
		throw new RangeError(`'${it.amount.currency}' is not a valid ISO 4217 currency code, should be well-formed 3-letter alphabetic code.`);
	if (!/^-?[0-9]+(\.[0-9]+)?$/.test(it.amount.value)) throw new TypeError(`'${it.amount.value}' is not a valid amount format for ${name}`);
	if (it.label === '') console('error', `Empty ${name} label may be confusing the user`);
}
function checkTotal(it, name) {
	checkItem(it, name);
	if (it.amount.value[0] === '-') throw new TypeError('Total amount value should be non-negative');
}
function checkItems(items, names) {
	if (items.length > maxList) throw new TypeError(`At most 1024 ${names} allowed`);
	for (const it of items) checkItem(it, names);
}
function stringify(data) {
	let s;
	try {
		s = data !== null && typeof data === 'object' ? JSON.stringify(data) : undefined;
	} catch {}
	if (typeof s !== 'string') throw new TypeError('PaymentRequest objects should be JSON-serializable objects');
	if (s.length > 1024 * 1024)
		throw new TypeError('JSON serialization of PaymentRequest objects should be no longer than 1048576 characters');
	return s;
}
// checkBase is ValidateAndConvertPaymentDetailsBase: what it gives is the
// shipping option selected.
function checkBase(d, o) {
	if (d.displayItems) checkItems(d.displayItems, 'display items');
	let selected = null;
	if (o.requestShipping && d.shippingOptions) {
		if (d.shippingOptions.length > maxList) throw new TypeError('At most 1024 shipping options allowed');
		const ids = new Set();
		for (const opt of d.shippingOptions) {
			checkItem(opt, 'shippingOptions');
			if (opt.id.length > maxString) throw new TypeError('Shipping option ID cannot be longer than 1024 characters');
			// Blink stops looking at the options at one without an id.
			if (opt.id === '') {
				console('warn', 'Empty shipping option ID may be hard to debug');
				break;
			}
			if (ids.has(opt.id)) throw new TypeError('Cannot have duplicate shipping option identifiers');
			if (opt.selected) selected = opt.id;
			ids.add(opt.id);
		}
	}
	if (d.modifiers) {
		if (d.modifiers.length > maxList) throw new TypeError('At most 1024 modifiers allowed');
		for (const m of d.modifiers) {
			if (m.total) checkTotal(m.total, 'modifier total');
			if (m.additionalDisplayItems) checkItems(m.additionalDisplayItems, 'additional display items in modifier');
			if (!validMethod(m.supportedMethods)) throw new RangeError('Invalid payment method identifier format');
			if (m.data !== undefined) stringify(m.data);
		}
	}
	return selected;
}
function checkUpdate(d, o) {
	const selected = checkBase(d, o);
	if (d.total) checkTotal(d.total, 'total');
	const longError = 'Error message should be at most 2048 characters long';
	if (d.error !== undefined && d.error.length > 2048) throw new TypeError(longError);
	if (d.shippingAddressErrors && Object.values(d.shippingAddressErrors).some(e => e.length > 2048)) throw new TypeError(longError);
	if (d.paymentMethodErrors !== undefined) stringify(d.paymentMethodErrors);
	return selected;
}

// ── finding the methods' apps ─────────────────────────────────────────

// Chrome's browser strings for why an app was not found.
const errors = {
	status: (u, code) => `Unable to download payment manifest "${u}". HTTP ${code} ${h.payReason(code)}.`,
	network: (u, e) => `Unable to download payment manifest "${u}". ${e}`,
	noLink: u => `No "Link: rel=payment-method-manifest" HTTP header found at "${u}".`,
	noContent: u => `No content found in payment manifest "${u}".`,
	invalid: u => `"${u}" is not a valid payment manifest URL with HTTPS scheme (or HTTP scheme for localhost).`,
	crossOrigin: (m, u) => `Cross-origin payment method manifest "${m}" not allowed for the payment method "${u}".`,
	crossSite: (u, to) => `Cross-site redirect from "${u}" to "${to}" not allowed for payment manifests.`,
	redirects: 'Unable to download the payment manifest because reached the maximum number of redirects.',
	crossOriginApp: (a, m) => `Cross-origin default application ${a} not allowed in payment method manifest ${m}.`,
};
const validManifest = u => u.protocol === 'https:' || u.protocol === 'http:' && local(u.hostname);
const download = (head, url) => new Promise(resolve => h.payFetch(head, url, (...a) => resolve(a)));
const origin = u => new g.URL(u).origin;

// methodManifest is PaymentManifestDownloader's download of the payment
// method manifest of url: [final URL, content, error].
async function methodManifest(url) {
	const got = await download(true, url);
	if (got.length === 1) return [url, '', errors.network(url, got[0])];
	const [status, final, link] = got;
	if (final !== url && !h.paySameSite(url, final)) return [url, '', errors.crossSite(url, final)];
	if (status !== 200 && status !== 204) return [final, '', errors.status(final, status)];
	for (const value of link.split(/,(?=\s*<)/)) {
		const m = /^\s*<([^>]*)>(.*)$/.exec(value);
		if (!m) continue;
		const rel = /;\s*rel\s*=\s*("([^"]*)"|[^;\s]*)/i.exec(m[2]);
		if (!rel || !(rel[2] ?? rel[1]).split(/[ \t]+/).includes('payment-method-manifest')) continue;
		let at;
		try {
			at = new g.URL(m[1], final);
		} catch {
			continue;
		}
		if (!validManifest(at)) return [final, '', errors.invalid(at.href)];
		if (at.origin !== origin(final)) return [final, '', errors.crossOrigin(at.href, final)];
		return body(at.href);
	}
	return [final, '', errors.noLink(final)];
}
// body is the download of the response body at url, a payment method's
// manifest or an app's.
async function body(url) {
	const got = await download(false, url);
	if (got.length === 1) return [url, '', errors.network(url, got[0])];
	const [status, final, , content] = got;
	if (final !== url) return [url, '', errors.redirects];
	if (status !== 200) return [final, '', errors.status(final, status)];
	if (content === '') return [final, '', errors.noContent(final)];
	return [final, content, ''];
}
// defaultApplications are the web app manifests a payment method manifest
// names, none if any is not a valid manifest URL, as PaymentManifestParser
// has them.
function defaultApplications(content) {
	let m;
	try {
		m = JSON.parse(content);
	} catch {
		return [];
	}
	const apps = m && typeof m === 'object' ? m.default_applications : undefined;
	if (!Array.isArray(apps) || apps.length > 100) return [];
	const out = [];
	for (const a of apps) {
		if (typeof a !== 'string') return [];
		let u;
		try {
			u = new g.URL(a);
		} catch {
			return [];
		}
		if (!validManifest(u)) return [];
		out.push(u.href);
	}
	return out;
}

// crawl is InstallablePaymentAppCrawler's look for the apps of methods,
// the methods named by URL: the first reason one was not found, '' if
// none. An app it finds would need installing, which nothing here can.
function crawl(methods) {
	const urls = [...new Set(methods.filter(m => {
		try {
			return !!new g.URL(m);
		} catch {
			return false;
		}
	}))].sort();
	let first = '';
	const fail = e => {
		if (e && !first) first = e;
	};
	const apps = new Set();
	return Promise.all(urls.map(async url => {
		const [final, content, error] = await methodManifest(url);
		if (!content) return fail(error);
		await Promise.all(defaultApplications(content).map(async app => {
			if (apps.has(app)) return;
			if (origin(app) !== origin(final)) return fail(errors.crossOriginApp(app, final));
			apps.add(app);
			if (app === final) return;
			const [, , error] = await body(app);
			fail(error);
		}));
	})).then(() => first);
}

// ── PaymentRequest ─────────────────────────────────────────────────────

const states = new WeakMap();
const of = (o, op) => {
	const s = states.get(o);
	if (!s) throw new TypeError((op ? exec(op) : '') + 'Illegal invocation');
	return s;
};
// promised runs op of a PaymentRequest, its exceptions rejecting the
// promise it returns, as an operation that returns one does.
const promised = (op, fn) => Object.defineProperties(function () {
	try {
		return fn.apply(this, arguments);
	} catch (e) {
		return Promise.reject(e);
	}
}, { name: { value: op }, length: { value: 0 } });
const rejection = (op, msg, name = 'InvalidStateError') => Promise.reject(new DOMException(exec(op) + msg, name));
const deferred = () => {
	let resolve, reject;
	const promise = new Promise((a, b) => {
		resolve = a;
		reject = b;
	});
	return { promise, resolve, reject };
};

class PaymentRequest extends g.EventTarget {
	constructor(methodData, details = undefined, opts = undefined) {
		const pre = making('PaymentRequest');
		required(pre, 1, arguments.length);
		const methods = sequence(methodData_)(methodData, pre);
		const d = detailsInit(pre, details);
		const o = options(pre, opts);
		super();
		if (!h.payAllowed()) throw new DOMException(pre + 'Must be in a top-level browsing context or an iframe needs to specify allow="payment" explicitly', 'SecurityError');
		const fail = e => {
			e.message = pre + e.message;
			throw e;
		};
		try {
			if (d.id !== undefined && d.id.length > maxString) throw new TypeError('ID cannot be longer than 1024 characters');
			if (!methods.length) throw new TypeError('At least one payment method is required');
			if (methods.length > maxList) throw new TypeError('At most 1024 payment methods are supported');
			const names = new Set();
			for (const m of methods) {
				if (!validMethod(m.supportedMethods)) throw new RangeError('Invalid payment method identifier format');
				if (names.has(m.supportedMethods)) throw new RangeError('Cannot have duplicate payment method identifiers');
				names.add(m.supportedMethods);
				if (m.data !== undefined) stringify(m.data);
			}
			if (d.total === undefined && d.id === undefined) throw new TypeError('required member details is undefined.');
			if (d.total === undefined) throw new TypeError('required member total is undefined.');
			checkTotal(d.total, 'total');
			var selected = checkBase(d, o);
		} catch (e) {
			fail(e);
		}
		const s = {
			id: d.id ?? g.crypto.randomUUID(), methods: methods.map(m => m.supportedMethods), options: o,
			shippingOption: selected, shippingType: o.requestShipping ? o.shippingType : null,
			bound: true, accept: null, abort: null, query: null, enrolled: null,
		};
		s.apps = crawl(s.methods);
		states.set(this, s);
	}
	get id() { return of(this).id; }
	get shippingAddress() { return of(this), null; }
	get shippingOption() { return of(this).shippingOption; }
	get shippingType() { return of(this).shippingType; }
	static securePaymentConfirmationAvailability() { return Promise.resolve('unavailable-feature-not-enabled'); }
}
const methodData_ = methodData;
api.eventHandlers(PaymentRequest.prototype, ['shippingaddresschange', 'shippingoptionchange']);

// close ends s's connection to the browser, as
// ClearResolversAndCloseMojoConnection does.
function close(s) {
	s.bound = false;
	s.accept = s.abort = s.query = s.enrolled = null;
}
// failed is OnError: the pending show, abort and queries rejected with
// msg, a DOMException named name.
function failed(s, name, msg) {
	const e = () => new DOMException(msg, name);
	s.accept?.reject(e());
	s.abort?.reject(e());
	s.query?.reject(e());
	s.enrolled?.reject(e());
	close(s);
}

const methods = {
	abort: promised('abort', function abort() {
		const s = of(this, 'abort');
		if (s.abort) return rejection('abort', 'Cannot abort() again until the previous abort() has resolved or rejected');
		if (!s.accept) return rejection('abort', 'No show() or retry() in progress, so nothing to abort');
		const a = s.abort = deferred();
		task(() => {
			if (s.abort !== a) return;
			s.accept.reject(new DOMException('The website has aborted the payment', 'AbortError'));
			a.resolve();
			close(s);
		});
		return a.promise;
	}),
	canMakePayment: promised('canMakePayment', function canMakePayment() {
		const s = of(this, 'canMakePayment');
		if (!s.bound || s.accept || s.query) return rejection('canMakePayment', 'Cannot query payment request');
		const q = s.query = deferred();
		s.apps.then(() => task(() => {
			if (s.query !== q) return;
			s.query = null;
			q.resolve(false);
		}));
		return q.promise;
	}),
	hasEnrolledInstrument: promised('hasEnrolledInstrument', function hasEnrolledInstrument() {
		const s = of(this, 'hasEnrolledInstrument');
		if (!s.bound || s.accept || s.enrolled) return rejection('hasEnrolledInstrument', 'Cannot query payment request');
		const q = s.enrolled = deferred();
		s.apps.then(() => task(() => {
			if (s.enrolled !== q) return;
			s.enrolled = null;
			q.resolve(false);
		}));
		return q.promise;
	}),
	show: promised('show', function show(detailsPromise = undefined) {
		const s = of(this, 'show');
		if (!s.bound || s.accept) return rejection('show', 'Already called show() once');
		const allowed = h.payShow();
		const a = s.accept = deferred();
		if (!allowed) {
			task(() => {
				if (s.accept === a) failed(s, 'SecurityError',
					'PaymentRequest.show() calls after the first (per page load) require either transient user activation or delegated payment request capability.');
			});
			return a.promise;
		}
		if (detailsPromise !== undefined) {
			const timer = setTimer(() => {
				if (s.accept === a) failed(s, 'AbortError', 'Timed out waiting for a PaymentRequest.show(promise) to resolve.');
			}, 10000, [], false);
			Promise.resolve(detailsPromise).then(v => {
				g.clearTimeout(timer);
				if (s.accept !== a) return;
				try {
					const d = detailsUpdate('', v);
					checkUpdate(d, s.options);
					if (d.error !== undefined && d.error !== '') failed(s, 'InvalidStateError', "Cannot specify 'error' when resolving the promise passed into PaymentRequest.show()");
				} catch (e) {
					a.reject(e);
					close(s);
				}
			}, e => {
				g.clearTimeout(timer);
				if (s.accept === a) failed(s, 'AbortError', String(e));
			});
		}
		s.apps.then(first => task(() => {
			if (s.accept !== a) return;
			const names = [...new Set(s.methods)].sort().map(m => `"${m}"`);
			const msg = names.length === 1 ? `The payment method ${names[0]} is not supported.` : `The payment methods ${names.join(', ')} are not supported.`;
			failed(s, 'NotSupportedError', first ? msg + ' ' + first : msg);
		}));
		return a.promise;
	}),
};
for (const k of ['abort', 'canMakePayment', 'hasEnrolledInstrument', 'show'])
	Object.defineProperty(PaymentRequest.prototype, k, { configurable: true, writable: true, value: methods[k] });
api.eventHandlers(PaymentRequest.prototype, ['paymentmethodchange']);

// ── the events ─────────────────────────────────────────────────────────

class PaymentRequestUpdateEvent extends g.Event {
	constructor(type, eventInitDict = undefined) {
		required(making('PaymentRequestUpdateEvent'), 1, arguments.length);
		super(type, eventInitDict);
	}
	updateWith(detailsPromise) {
		const pre = exec('updateWith', 'PaymentRequestUpdateEvent');
		if (!(this instanceof PaymentRequestUpdateEvent)) throw new TypeError(pre + 'Illegal invocation');
		required(pre, 1, arguments.length);
		Promise.resolve(detailsPromise).catch(() => {});
		// The browser fires none of these, so none is trusted.
		throw new DOMException(pre + 'Cannot update details when the event is not trusted', 'InvalidStateError');
	}
}

const changes = new WeakMap();
class PaymentMethodChangeEvent extends PaymentRequestUpdateEvent {
	constructor(type, eventInitDict = undefined) {
		const pre = making('PaymentMethodChangeEvent');
		required(pre, 1, arguments.length);
		const o = dict(pre, 'PaymentMethodChangeEventInit', eventInitDict, [
			['methodDetails', (v, at) => v === null ? null : asObject(v, at), null], ['methodName', asStr, ''],
		]);
		super(type, eventInitDict);
		changes.set(this, o);
	}
	get methodName() { return changeOf(this).methodName; }
	get methodDetails() { return changeOf(this).methodDetails; }
}
const changeOf = o => changes.get(o) ?? (() => { throw new TypeError('Illegal invocation'); })();

// ── what a payment app would answer with ──────────────────────────────

// No app answers here, so there are no PaymentAddress or PaymentResponse
// objects, only their interfaces.
const invalid = () => { throw new TypeError('Illegal invocation'); };
class PaymentAddress {
	constructor() { illegal('PaymentAddress'); }
	get city() { return invalid(); }
	get country() { return invalid(); }
	get dependentLocality() { return invalid(); }
	get organization() { return invalid(); }
	get phone() { return invalid(); }
	get postalCode() { return invalid(); }
	get recipient() { return invalid(); }
	get region() { return invalid(); }
	get sortingCode() { return invalid(); }
	get addressLine() { return invalid(); }
}
Object.defineProperty(PaymentAddress.prototype, 'toJSON', { configurable: true, writable: true, value: function toJSON() { return invalid(); } });
order(PaymentAddress, 'city country dependentLocality organization phone postalCode recipient region sortingCode addressLine toJSON');

class PaymentResponse extends g.EventTarget {
	constructor() { illegal('PaymentResponse'); super(); }
	toJSON() { return invalid(); }
	get requestId() { return invalid(); }
	get methodName() { return invalid(); }
	get details() { return invalid(); }
	get shippingAddress() { return invalid(); }
	get shippingOption() { return invalid(); }
	get payerName() { return invalid(); }
	get payerEmail() { return invalid(); }
	get payerPhone() { return invalid(); }
	complete() { return Promise.reject(new TypeError(exec('complete', 'PaymentResponse') + 'Illegal invocation')); }
	retry() { return Promise.reject(new TypeError(exec('retry', 'PaymentResponse') + 'Illegal invocation')); }
}
api.eventHandlers(PaymentResponse.prototype, ['payerdetailchange']);
order(PaymentResponse, 'requestId methodName details shippingAddress shippingOption payerName payerEmail payerPhone onpayerdetailchange complete retry toJSON');

class PaymentManager {
	constructor() { illegal('PaymentManager'); }
	get userHint() { return invalid(); }
	set userHint(v) { invalid(); }
	enableDelegations(delegations) { return Promise.reject(new TypeError(exec('enableDelegations', 'PaymentManager') + 'Illegal invocation')); }
}

function order(C, names) {
	const p = C.prototype;
	for (const k of names.split(' ')) {
		const d = Object.getOwnPropertyDescriptor(p, k);
		delete p[k];
		Object.defineProperty(p, k, d);
	}
}

return { PaymentRequest, PaymentRequestUpdateEvent, PaymentMethodChangeEvent, PaymentAddress, PaymentResponse, PaymentManager };
})
