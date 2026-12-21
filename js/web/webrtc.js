// WebRTC, as Chrome has it: RTCPeerConnection and what it hands out, over
// the webrtc package's offers, answers and session descriptions (through
// js/webrtc.go).
(function (h, g, api, shared) {
'use strict';
const { DOMException, illegal, setTimer } = api;
const made = Symbol();
const task = fn => setTimer(fn, 0, [], false);

// ── conversions and errors ─────────────────────────────────────────────

const exec = (op, iface = 'RTCPeerConnection') => `Failed to execute '${op}' on '${iface}': `;
const setting = (attr, iface) => `Failed to set the '${attr}' property on '${iface}': `;
const making = iface => `Failed to construct '${iface}': `;
const fail = (pre, name, msg) => {
	const m = pre + msg;
	if (name === 'TypeError') return new TypeError(m);
	if (name === 'RangeError') return new RangeError(m);
	return new DOMException(m, name);
};
const failed = v => Array.isArray(v) && v[0] === '!';
const required = (pre, n, got) => {
	if (got < n) throw new TypeError(`${pre}${n} argument${n > 1 ? 's' : ''} required, but only ${got} present.`);
};
const str = v => {
	if (typeof v === 'symbol') throw new TypeError('Cannot convert a Symbol value to a string');
	return String(v);
};
const ushort = v => {
	const n = Math.trunc(Number(v));
	return Number.isFinite(n) ? (n % 65536 + 65536) % 65536 : 0;
};
const ulong = v => {
	const n = Math.trunc(Number(v));
	return Number.isFinite(n) ? (n % 2 ** 32 + 2 ** 32) % 2 ** 32 : 0;
};
const enforce = (type, max) => (v, at) => {
	const n = Number(v);
	if (!Number.isFinite(n)) throw new TypeError(at + `Value is not of type '${type}'.`);
	const t = Math.trunc(n);
	if (t < 0 || t > max) throw new TypeError(at + `Value is outside the '${type}' value range.`);
	return t;
};
const oneOf = (values, type) => (v, at) => {
	const s = str(v);
	if (!values.includes(s)) throw new TypeError(at + `The provided value '${s}' is not a valid enum value of type ${type}.`);
	return s;
};
const asBool = v => !!v;
const asStr = v => str(v);
const asNullableStr = v => v === null ? null : str(v);
const asNullableUshort = v => v === null ? null : ushort(v);
const sequence = convert => (v, at) => {
	if (v === null || typeof v !== 'object' && typeof v !== 'function' || typeof v[Symbol.iterator] !== 'function')
		throw new TypeError(at + 'The provided value cannot be converted to a sequence.');
	return Array.from(v, x => convert(x, at));
};
// dict converts init, a dictionary named name, as WebIDL does: members
// are [name, convert, default, required], in the order of their names.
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

// Each interface's objects keep their state in a WeakMap of their own.
const states = new Map();
const state = C => {
	let m = states.get(C);
	if (!m) states.set(C, m = new WeakMap());
	return m;
};
const of = (C, o) => {
	const s = state(C).get(o);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
};
const instance = (C, name) => (v, at) => {
	if (!state(C).has(v)) throw new TypeError(at + `Failed to convert value to '${name}'.`);
	return v;
};
const fire = (target, e) => api.fireNative(target, e);
const event = type => new g.Event(type);

const closedMessage = "The RTCPeerConnection's signalingState is 'closed'.";

// ── RTCSessionDescription ──────────────────────────────────────────────

const sdpTypes = ['offer', 'pranswer', 'answer', 'rollback'];
const descriptionInit = (pre, init) => dict(pre, 'RTCSessionDescriptionInit', init, [
	['sdp', asStr, ''], ['type', oneOf(sdpTypes, 'RTCSdpType')],
]);
class RTCSessionDescription {
	constructor(descriptionInitDict = undefined) {
		const o = descriptionInit(making('RTCSessionDescription'), descriptionInitDict);
		state(RTCSessionDescription).set(this, { type: o.type ?? null, sdp: o.sdp });
	}
	get type() { return of(RTCSessionDescription, this).type; }
	set type(v) {
		const s = of(RTCSessionDescription, this);
		const t = str(v);
		if (sdpTypes.includes(t)) s.type = t;
	}
	get sdp() { return of(RTCSessionDescription, this).sdp; }
	set sdp(v) { of(RTCSessionDescription, this).sdp = str(v); }
	toJSON() {
		const s = of(RTCSessionDescription, this);
		return { type: s.type, sdp: s.sdp };
	}
}
const description = (type, sdp) => {
	const d = Object.create(RTCSessionDescription.prototype);
	state(RTCSessionDescription).set(d, { type, sdp });
	return d;
};

// ── RTCIceCandidate ────────────────────────────────────────────────────

const candidateInit = (pre, init) => dict(pre, 'RTCIceCandidateInit', init, [
	['candidate', asStr, ''], ['sdpMLineIndex', asNullableUshort, null], ['sdpMid', asNullableStr, null],
	['usernameFragment', asNullableStr, null],
]);
class RTCIceCandidate {
	constructor(candidateInitDict = undefined) {
		const pre = making('RTCIceCandidate');
		const o = candidateInit(pre, candidateInitDict);
		if (o.sdpMid === null && o.sdpMLineIndex === null) throw new TypeError(pre + 'sdpMid and sdpMLineIndex are both null.');
		state(RTCIceCandidate).set(this, candidateState(o));
	}
	get candidate() { return of(RTCIceCandidate, this).candidate; }
	get sdpMid() { return of(RTCIceCandidate, this).sdpMid; }
	get sdpMLineIndex() { return of(RTCIceCandidate, this).sdpMLineIndex; }
	get foundation() { return field(this, 0); }
	get component() {
		const c = field(this, 1);
		return c === 1 ? 'rtp' : c === 2 ? 'rtcp' : null;
	}
	get priority() { return field(this, 3); }
	get address() { return field(this, 4); }
	get protocol() { return field(this, 2); }
	get port() { return field(this, 5); }
	get type() { return field(this, 6); }
	get tcpType() { return field(this, 7); }
	get relatedAddress() { return field(this, 8); }
	get relatedPort() { return field(this, 9); }
	get usernameFragment() { return of(RTCIceCandidate, this).usernameFragment; }
	get relayProtocol() { return null; }
	get url() { return of(RTCIceCandidate, this).url; }
	toJSON() {
		const s = of(RTCIceCandidate, this);
		const o = { candidate: s.candidate };
		if (s.sdpMid !== null) o.sdpMid = s.sdpMid;
		if (s.sdpMLineIndex !== null) o.sdpMLineIndex = s.sdpMLineIndex;
		o.usernameFragment = s.usernameFragment ?? '';
		return o;
	}
}
function candidateState(o, url = null) {
	return { candidate: o.candidate, sdpMid: o.sdpMid, sdpMLineIndex: o.sdpMLineIndex, usernameFragment: o.usernameFragment,
		url, fields: o.candidate === '' ? null : h.rtcCandidate(o.candidate) };
}
const field = (c, i) => of(RTCIceCandidate, c).fields?.[i] ?? null;
const candidate = (o, url) => {
	const c = Object.create(RTCIceCandidate.prototype);
	state(RTCIceCandidate).set(c, candidateState(o, url));
	return c;
};

// ── RTCCertificate ─────────────────────────────────────────────────────

class RTCCertificate {
	constructor() { illegal('RTCCertificate'); }
	get expires() { return of(RTCCertificate, this).expires; }
	getFingerprints() {
		const s = of(RTCCertificate, this);
		return [{ algorithm: s.algorithm, value: s.fingerprint }];
	}
}
const generateKeyNames = ['AES-CTR', 'AES-CBC', 'AES-GCM', 'AES-KW', 'HMAC', 'ECDSA', 'ECDH', 'RSASSA-PKCS1-v1_5', 'RSA-PSS',
	'RSA-OAEP', 'Ed25519', 'X25519'];
// keyParams is the key generateCertificate makes for algorithm, as
// [modulus bits, 0 for ECDSA P-256], or throws.
function keyParams(pre, alg) {
	if (typeof alg === 'string') alg = { name: alg };
	if (alg === null || typeof alg !== 'object') throw new TypeError(pre + 'Algorithm: Not an object');
	if (alg.name === undefined) throw new TypeError(pre + 'Algorithm: name: Missing or not a string');
	const name = generateKeyNames.find(n => n.toLowerCase() === str(alg.name).toLowerCase());
	if (!name) throw new DOMException(pre + 'Algorithm: Unrecognized name', 'NotSupportedError');
	const unsupported = () => new DOMException(pre + 'The 1st argument provided is an AlgorithmIdentifier with a supported algorithm name, but the parameters are not supported.', 'NotSupportedError');
	if (name === 'ECDSA') {
		if (alg.namedCurve === undefined) throw new TypeError(pre + 'EcKeyGenParams: namedCurve: Missing or not a string');
		if (str(alg.namedCurve) !== 'P-256') throw unsupported();
		return 0;
	}
	if (name === 'RSASSA-PKCS1-v1_5') {
		const bits = ulong(alg.modulusLength);
		const e = alg.publicExponent;
		if (!(e instanceof Uint8Array)) throw new TypeError(pre + 'RsaHashedKeyGenParams: publicExponent: Missing or not a Uint8Array');
		let exp = 0;
		for (const b of e) exp = exp * 256 + b;
		const hash = typeof alg.hash === 'string' ? alg.hash : alg.hash?.name;
		if (exp > 2 ** 32 - 1 || String(hash).toUpperCase() !== 'SHA-256' || bits < 1024 || bits > 8192 || exp <= bits || exp !== 65537)
			throw unsupported();
		return bits;
	}
	throw new DOMException(pre + 'The 1st argument provided is an AlgorithmIdentifier, but the algorithm is not supported.', 'NotSupportedError');
}
function generateCertificate(keygenAlgorithm) {
	const pre = exec('generateCertificate');
	try {
		required(pre, 1, arguments.length);
		const bits = keyParams(pre, keygenAlgorithm);
		let lifetime = 30 * 24 * 3600 * 1000;
		if (keygenAlgorithm !== null && typeof keygenAlgorithm === 'object' && 'expires' in keygenAlgorithm) {
			const v = keygenAlgorithm.expires;
			if (typeof v !== 'number') throw new TypeError(pre + 'Invalid type for expires attribute.');
			if (v < 0) throw new TypeError(pre + 'Negative value for expires attribute.');
			lifetime = Math.min(v, 2 ** 53);
		}
		return new Promise((resolve, reject) => task(() => {
			const r = h.rtcCert(bits, lifetime);
			if (failed(r)) return reject(fail(pre, r[1], r[2]));
			resolve(certificate(r));
		}));
	} catch (e) {
		return Promise.reject(e);
	}
}
const certificate = ([id, expires, algorithm, fingerprint]) => {
	const c = Object.create(RTCCertificate.prototype);
	state(RTCCertificate).set(c, { id, expires, algorithm, fingerprint });
	return c;
};

// ── RTCStatsReport ─────────────────────────────────────────────────────

class RTCStatsReport {
	constructor() { illegal('RTCStatsReport'); }
	get size() { return of(RTCStatsReport, this).size; }
	entries() { return of(RTCStatsReport, this).entries(); }
	forEach(callback, thisArg = undefined) {
		const m = of(RTCStatsReport, this);
		required(exec('forEach', 'RTCStatsReport'), 1, arguments.length);
		if (typeof callback !== 'function') throw new TypeError(exec('forEach', 'RTCStatsReport') + "The callback provided as parameter 1 is not a function.");
		for (const [k, v] of m) callback.call(thisArg, v, k, this);
	}
	get(key) {
		required(exec('get', 'RTCStatsReport'), 1, arguments.length);
		return of(RTCStatsReport, this).get(str(key));
	}
	has(key) {
		required(exec('has', 'RTCStatsReport'), 1, arguments.length);
		return of(RTCStatsReport, this).has(str(key));
	}
	keys() { return of(RTCStatsReport, this).keys(); }
	values() { return of(RTCStatsReport, this).values(); }
}
Object.defineProperty(RTCStatsReport.prototype, Symbol.iterator, { configurable: true, writable: true, value: RTCStatsReport.prototype.entries });
const statsReport = stats => {
	const r = Object.create(RTCStatsReport.prototype);
	state(RTCStatsReport).set(r, new Map(stats.map(s => [s.id, s])));
	return r;
};

// ── transports ─────────────────────────────────────────────────────────

class RTCIceTransport extends g.EventTarget {
	constructor(key, pc) {
		if (key !== made) illegal('RTCIceTransport');
		super();
		state(RTCIceTransport).set(this, { pc, state: 'new', gathering: 'new' });
	}
	get role() { return of(RTCIceTransport, this), null; }
	get state() { return of(RTCIceTransport, this).state; }
	get gatheringState() { return of(RTCIceTransport, this).gathering; }
	getLocalCandidates() { return [...of(RTCIceTransport, this).pc.localCandidates]; }
	getLocalParameters() { return of(RTCIceTransport, this), null; }
	getRemoteCandidates() { return of(RTCIceTransport, this), []; }
	getRemoteParameters() { return of(RTCIceTransport, this), null; }
	getSelectedCandidatePair() {
		const p = of(RTCIceTransport, this).pc.pair;
		return p ? { local: p.local, remote: p.remote } : null;
	}
}
api.eventHandlers(RTCIceTransport.prototype, ['statechange', 'gatheringstatechange', 'selectedcandidatepairchange']);
order(RTCIceTransport, 'getLocalCandidates getLocalParameters getRemoteCandidates getRemoteParameters getSelectedCandidatePair');

class RTCDtlsTransport extends g.EventTarget {
	constructor(key, pc) {
		if (key !== made) illegal('RTCDtlsTransport');
		super();
		state(RTCDtlsTransport).set(this, { ice: new RTCIceTransport(made, pc), state: 'new', cert: null });
	}
	get iceTransport() { return of(RTCDtlsTransport, this).ice; }
	get state() { return of(RTCDtlsTransport, this).state; }
	getRemoteCertificates() {
		const c = of(RTCDtlsTransport, this).cert;
		return c ? [c.slice(0)] : [];
	}
}
api.eventHandlers(RTCDtlsTransport.prototype, ['statechange', 'error']);
order(RTCDtlsTransport, 'getRemoteCertificates');

class RTCSctpTransport extends g.EventTarget {
	constructor(key, pc) {
		if (key !== made) illegal('RTCSctpTransport');
		super();
		state(RTCSctpTransport).set(this, { pc, state: 'connecting', maxChannels: null });
	}
	get transport() { return of(RTCSctpTransport, this).pc.transport; }
	get state() { return of(RTCSctpTransport, this).state; }
	// maxMessageSize is what the remote description lets the connection
	// send, any size until there is one.
	get maxMessageSize() {
		const s = of(RTCSctpTransport, this).pc;
		const remote = s.descs.pendingRemote ?? s.descs.currentRemote;
		if (!remote) return Infinity;
		const m = /\r\na=max-message-size:(\d+)/.exec(remote.sdp);
		const max = m ? Number(m[1]) : 65536;
		return max === 0 ? Infinity : Math.min(max, 262144);
	}
	get maxChannels() { return of(RTCSctpTransport, this).maxChannels; }
}
api.eventHandlers(RTCSctpTransport.prototype, ['statechange']);

// ── RTCDTMFSender ──────────────────────────────────────────────────────

class RTCDTMFSender extends g.EventTarget {
	constructor(key) {
		if (key !== made) illegal('RTCDTMFSender');
		super();
		state(RTCDTMFSender).set(this, { buffer: '' });
	}
	get canInsertDTMF() { return of(RTCDTMFSender, this), false; }
	get toneBuffer() { return of(RTCDTMFSender, this).buffer; }
	insertDTMF(tones, duration = 100, interToneGap = 70) {
		of(RTCDTMFSender, this);
		const pre = exec('insertDTMF', 'RTCDTMFSender');
		required(pre, 1, arguments.length);
		throw new DOMException(pre + 'The DTMF sender cannot send tones', 'InvalidStateError');
	}
}
api.eventHandlers(RTCDTMFSender.prototype, ['tonechange']);
order(RTCDTMFSender, 'canInsertDTMF toneBuffer insertDTMF');

// ── RTCRtpSender, RTCRtpReceiver, RTCRtpTransceiver ────────────────────

const kinds = ['audio', 'video'];
function capabilities(kind, receiver) {
	const json = h.rtcCaps(str(kind), receiver);
	return json === '' ? null : JSON.parse(json);
}
// order moves the members names of C's prototype after the others, in
// that order.
function order(C, names) {
	const p = C.prototype;
	for (const k of names.split(' ')) {
		const d = Object.getOwnPropertyDescriptor(p, k);
		delete p[k];
		Object.defineProperty(p, k, d);
	}
}

class RTCRtpSender {
	constructor() { illegal('RTCRtpSender'); }
	static getCapabilities(kind) {
		required(exec('getCapabilities', 'RTCRtpSender'), 1, arguments.length);
		return capabilities(kind, false);
	}
	get track() { return of(RTCRtpSender, this).track; }
	get transport() {
		const t = of(RTCRtpSender, this).t;
		return t.mid === null ? null : t.pc.transport;
	}
	get rtcpTransport() { return of(RTCRtpSender, this), null; }
	get dtmf() {
		const s = of(RTCRtpSender, this);
		if (s.t.kind !== 'audio') return null;
		return s.dtmf ??= new RTCDTMFSender(made);
	}
	get transform() { return of(RTCRtpSender, this).transform; }
	set transform(v) { of(RTCRtpSender, this).transform = v; }
	createEncodedStreams() {
		of(RTCRtpSender, this);
		throw new DOMException(exec('createEncodedStreams', 'RTCRtpSender') + 'Encoded audio streams not requested at PC initialization', 'InvalidStateError');
	}
	getParameters() {
		const s = of(RTCRtpSender, this);
		const encodings = s.t.rids.length ? s.t.rids.map(rid => ({ active: true, adaptivePtime: false, networkPriority: 'low', priority: 'low', rid }))
			: [{ active: true, adaptivePtime: false, networkPriority: 'low', priority: 'low' }];
		s.transactionId = g.crypto.randomUUID();
		return { codecs: [], headerExtensions: [], rtcp: { cname: '', reducedSize: false }, encodings, transactionId: s.transactionId };
	}
	getStats() { return of(RTCRtpSender, this), Promise.resolve(statsReport([])); }
	replaceTrack(withTrack) {
		const s = of(RTCRtpSender, this);
		const pre = exec('replaceTrack', 'RTCRtpSender');
		if (arguments.length < 1) return Promise.reject(new TypeError(`${pre}1 argument required, but only 0 present.`));
		if (withTrack !== null && !isTrack(withTrack)) return Promise.reject(new TypeError(pre + "parameter 1 is not of type 'MediaStreamTrack'."));
		if (s.t.pc.closed) return Promise.reject(new DOMException(pre + closedMessage, 'InvalidStateError'));
		if (withTrack !== null && shared.trackKind(withTrack) !== s.t.kind) return Promise.reject(new TypeError(pre + 'Track kind does not match Sender kind'));
		return new Promise(resolve => task(() => {
			s.track = withTrack;
			resolve();
		}));
	}
	setParameters(parameters) {
		const s = of(RTCRtpSender, this);
		const pre = exec('setParameters', 'RTCRtpSender');
		if (arguments.length < 1) return Promise.reject(new TypeError(`${pre}1 argument required, but only 0 present.`));
		if (!s.transactionId || parameters?.transactionId !== s.transactionId)
			return Promise.reject(new DOMException(pre + 'Failed to set parameters since getParameters() has never been called on this sender', 'InvalidStateError'));
		s.transactionId = null;
		return Promise.resolve();
	}
	setStreams(...streams) {
		const s = of(RTCRtpSender, this);
		const pre = exec('setStreams', 'RTCRtpSender');
		const ids = streamIds(pre, streams, 1);
		if (s.t.pc.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		h.rtcSetStreams(s.t.pc.id, s.t.id, ids);
		updateNegotiationNeeded(s.t.pc);
	}
}

class RTCRtpReceiver {
	constructor() { illegal('RTCRtpReceiver'); }
	static getCapabilities(kind) {
		required(exec('getCapabilities', 'RTCRtpReceiver'), 1, arguments.length);
		return capabilities(kind, true);
	}
	get track() { return of(RTCRtpReceiver, this).track; }
	get transport() {
		const t = of(RTCRtpReceiver, this).t;
		return t.mid === null ? null : t.pc.transport;
	}
	get rtcpTransport() { return of(RTCRtpReceiver, this), null; }
	get playoutDelayHint() { return of(RTCRtpReceiver, this).playoutDelayHint; }
	set playoutDelayHint(v) { of(RTCRtpReceiver, this).playoutDelayHint = v === null ? null : Number(v); }
	get jitterBufferTarget() { return of(RTCRtpReceiver, this).jitterBufferTarget; }
	set jitterBufferTarget(v) { of(RTCRtpReceiver, this).jitterBufferTarget = v === null ? null : Number(v); }
	get transform() { return of(RTCRtpReceiver, this).transform; }
	set transform(v) { of(RTCRtpReceiver, this).transform = v; }
	createEncodedStreams() {
		of(RTCRtpReceiver, this);
		throw new DOMException(exec('createEncodedStreams', 'RTCRtpReceiver') + 'Encoded audio streams not requested at PC initialization', 'InvalidStateError');
	}
	getContributingSources() { return of(RTCRtpReceiver, this), []; }
	getParameters() { return of(RTCRtpReceiver, this), { codecs: [], headerExtensions: [], rtcp: { reducedSize: false }, encodings: [] }; }
	getStats() { return of(RTCRtpReceiver, this), Promise.resolve(statsReport([])); }
	getSynchronizationSources() { return of(RTCRtpReceiver, this), []; }
}

order(RTCRtpSender, 'transform');
order(RTCRtpReceiver, 'jitterBufferTarget transform');

const transceiverDirections = ['sendrecv', 'sendonly', 'recvonly', 'inactive', 'stopped'];
class RTCRtpTransceiver {
	constructor() { illegal('RTCRtpTransceiver'); }
	get mid() { return of(RTCRtpTransceiver, this).mid; }
	get sender() { return of(RTCRtpTransceiver, this).sender; }
	get receiver() { return of(RTCRtpTransceiver, this).receiver; }
	get stopped() { return of(RTCRtpTransceiver, this).stopped; }
	get direction() { return of(RTCRtpTransceiver, this).direction; }
	set direction(v) {
		const t = of(RTCRtpTransceiver, this);
		const pre = setting('direction', 'RTCRtpTransceiver');
		const d = str(v);
		if (!transceiverDirections.slice(0, 4).includes(d)) return;
		if (t.pc.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		if (t.stopping) throw new DOMException(pre + 'The transceiver is stopping.', 'InvalidStateError');
		if (d === t.direction) return;
		h.rtcSetDirection(t.pc.id, t.id, d);
		t.direction = d;
		updateNegotiationNeeded(t.pc);
	}
	get currentDirection() { return of(RTCRtpTransceiver, this).current; }
	getHeaderExtensionsToNegotiate() {
		const t = of(RTCRtpTransceiver, this);
		return t.extensions.map(e => ({ ...e }));
	}
	getNegotiatedHeaderExtensions() {
		const t = of(RTCRtpTransceiver, this);
		return t.extensions.map(e => ({ direction: t.mid === null ? 'stopped' : e.direction, uri: e.uri }));
	}
	setCodecPreferences(codecs) {
		const t = of(RTCRtpTransceiver, this);
		const pre = exec('setCodecPreferences', 'RTCRtpTransceiver');
		required(pre, 1, arguments.length);
		sequence(x => x)(codecs, pre);
	}
	setHeaderExtensionsToNegotiate(extensions) {
		of(RTCRtpTransceiver, this);
		required(exec('setHeaderExtensionsToNegotiate', 'RTCRtpTransceiver'), 1, arguments.length);
	}
	stop() {
		const t = of(RTCRtpTransceiver, this);
		if (t.pc.closed) throw new DOMException(exec('stop', 'RTCRtpTransceiver') + closedMessage, 'InvalidStateError');
		if (t.stopping) return;
		h.rtcStop(t.pc.id, t.id);
		refresh(t.pc);
		const r = of(RTCRtpReceiver, t.receiver);
		r.trackState?.end();
		updateNegotiationNeeded(t.pc);
	}
}

// transceiver is the RTCRtpTransceiver of host state x of connection s,
// made if s has none for it yet.
function transceiver(s, x) {
	let o = s.transceivers.get(x[0]);
	if (!o) {
		o = Object.create(RTCRtpTransceiver.prototype);
		g.MediaStreamTrack;
		const t = { pc: s, id: x[0], kind: x.kind, rids: x.rids ?? [], extensions: [], fired: false };
		const sender = Object.create(RTCRtpSender.prototype);
		state(RTCRtpSender).set(sender, { t, track: null, streams: [], dtmf: null, transform: null, transactionId: null });
		const receiver = Object.create(RTCRtpReceiver.prototype);
		const track = shared.remoteTrack(x.kind, x[7]);
		state(RTCRtpReceiver).set(receiver, { t, track: track.track, trackState: track, streams: [], playoutDelayHint: null, jitterBufferTarget: null, transform: null });
		t.sender = sender;
		t.receiver = receiver;
		t.extensions = JSON.parse(h.rtcCaps(x.kind, false)).headerExtensions;
		state(RTCRtpTransceiver).set(o, t);
		s.transceivers.set(x[0], o);
	}
	const t = of(RTCRtpTransceiver, o);
	[, t.mid, t.direction, t.current, t.stopped, t.stopping] = x;
	t.remoteStreams = x[8] ?? [];
	t.remoteSends = x[10];
	t.senderId = x[6];
	t.everSent = x[11];
	return o;
}

// refresh brings s's transceivers to the host's state, dropping those a
// rollback took away, and is them in order.
function refresh(s) {
	const xs = h.rtcTransceivers(s.id);
	const seen = new Set();
	const out = xs.map(x => {
		x.kind = x[9];
		seen.add(x[0]);
		return transceiver(s, x);
	});
	for (const id of s.transceivers.keys()) if (!seen.has(id)) s.transceivers.delete(id);
	return out;
}

// ── RTCDataChannel ─────────────────────────────────────────────────────

const binaryTypes = ['blob', 'arraybuffer'];
class RTCDataChannel extends g.EventTarget {
	constructor(key, pc, o) {
		if (key !== made) illegal('RTCDataChannel');
		super();
		state(RTCDataChannel).set(this, { pc, ...o, readyState: o.readyState ?? 'connecting', buffered: 0, threshold: 0, binaryType: 'arraybuffer',
			sent: 0, bytesSent: 0, received: 0, bytesReceived: 0 });
	}
	get label() { return of(RTCDataChannel, this).label; }
	get ordered() { return of(RTCDataChannel, this).ordered; }
	get maxPacketLifeTime() { return of(RTCDataChannel, this).maxPacketLifeTime; }
	get maxRetransmits() { return of(RTCDataChannel, this).maxRetransmits; }
	get protocol() { return of(RTCDataChannel, this).protocol; }
	get negotiated() { return of(RTCDataChannel, this).negotiated; }
	get id() { return of(RTCDataChannel, this).id; }
	get readyState() { return of(RTCDataChannel, this).readyState; }
	get bufferedAmount() { return of(RTCDataChannel, this).buffered; }
	get bufferedAmountLowThreshold() { return of(RTCDataChannel, this).threshold; }
	set bufferedAmountLowThreshold(v) { of(RTCDataChannel, this).threshold = ulong(v); }
	get binaryType() { return of(RTCDataChannel, this).binaryType; }
	set binaryType(v) {
		const s = of(RTCDataChannel, this);
		const t = str(v);
		if (binaryTypes.includes(t)) s.binaryType = t;
	}
	get reliable() {
		const s = of(RTCDataChannel, this);
		return s.maxPacketLifeTime === null && s.maxRetransmits === null;
	}
	close() {
		const s = of(RTCDataChannel, this);
		if (s.readyState === 'closing' || s.readyState === 'closed') return;
		s.readyState = 'closing';
		if (s.created && !s.pc.closed) {
			h.rtcCloseChannel(s.pc.id, s.handle);
			return;
		}
		task(() => channelClosed(this, s));
	}
	send(data) {
		const s = of(RTCDataChannel, this);
		const pre = exec('send', 'RTCDataChannel');
		required(pre, 1, arguments.length);
		let out, size;
		if (data instanceof ArrayBuffer) {
			out = data.slice(0);
			size = data.byteLength;
		} else if (ArrayBuffer.isView(data)) {
			out = new Uint8Array(data.buffer, data.byteOffset, data.byteLength).slice().buffer;
			size = data.byteLength;
		} else if (data instanceof g.Blob) {
			throw new DOMException(pre + 'Sending a Blob is not supported yet', 'NotSupportedError');
		} else {
			out = str(data);
			size = new g.TextEncoder().encode(out).length;
		}
		if (s.readyState !== 'open') throw new DOMException(pre + "RTCDataChannel.readyState is not 'open'", 'InvalidStateError');
		s.buffered += size;
		s.sent++;
		s.bytesSent += size;
		h.rtcSend(s.pc.id, s.handle, out);
	}
}
api.eventHandlers(RTCDataChannel.prototype, ['open', 'bufferedamountlow', 'error', 'closing', 'close', 'message']);
{
	const p = RTCDataChannel.prototype;
	for (const k of ['binaryType', 'reliable', 'close', 'send']) {
		const d = Object.getOwnPropertyDescriptor(p, k);
		delete p[k];
		Object.defineProperty(p, k, d);
	}
}

// ── events ─────────────────────────────────────────────────────────────

class RTCPeerConnectionIceEvent extends g.Event {
	constructor(type, eventInitDict = undefined) {
		const pre = making('RTCPeerConnectionIceEvent');
		required(pre, 1, arguments.length);
		const o = dict(pre, 'RTCPeerConnectionIceEventInit', eventInitDict, [
			['candidate', (v, at) => v === null ? null : instance(RTCIceCandidate, 'RTCIceCandidate')(v, at), null],
			['url', asNullableStr, null],
		]);
		super(type, eventInitDict);
		state(RTCPeerConnectionIceEvent).set(this, o);
	}
	get candidate() { return of(RTCPeerConnectionIceEvent, this).candidate; }
}

class RTCPeerConnectionIceErrorEvent extends g.Event {
	constructor(type, eventInitDict) {
		const pre = making('RTCPeerConnectionIceErrorEvent');
		required(pre, 2, arguments.length);
		const o = dict(pre, 'RTCPeerConnectionIceErrorEventInit', eventInitDict, [
			['address', asNullableStr, null], ['errorCode', ushort, undefined, true], ['errorText', asStr, ''],
			['port', asNullableUshort, null], ['url', asStr, ''],
		]);
		super(type, eventInitDict);
		state(RTCPeerConnectionIceErrorEvent).set(this, o);
	}
	get address() { return of(RTCPeerConnectionIceErrorEvent, this).address; }
	get port() { return of(RTCPeerConnectionIceErrorEvent, this).port; }
	get hostCandidate() {
		const o = of(RTCPeerConnectionIceErrorEvent, this);
		return o.address === null ? '' : `${o.address}:${o.port ?? 0}`;
	}
	get url() { return of(RTCPeerConnectionIceErrorEvent, this).url; }
	get errorCode() { return of(RTCPeerConnectionIceErrorEvent, this).errorCode; }
	get errorText() { return of(RTCPeerConnectionIceErrorEvent, this).errorText; }
}

class RTCDataChannelEvent extends g.Event {
	constructor(type, eventInitDict) {
		const pre = making('RTCDataChannelEvent');
		required(pre, 2, arguments.length);
		const o = dict(pre, 'RTCDataChannelEventInit', eventInitDict, [
			['channel', instance(RTCDataChannel, 'RTCDataChannel'), undefined, true],
		]);
		super(type, eventInitDict);
		state(RTCDataChannelEvent).set(this, o);
	}
	get channel() { return of(RTCDataChannelEvent, this).channel; }
}

class RTCTrackEvent extends g.Event {
	constructor(type, eventInitDict) {
		const pre = making('RTCTrackEvent');
		required(pre, 2, arguments.length);
		const o = dict(pre, 'RTCTrackEventInit', eventInitDict, [
			['receiver', instance(RTCRtpReceiver, 'RTCRtpReceiver'), undefined, true],
			['streams', sequence(x => x), []],
			['track', (v, at) => {
				if (!(v instanceof g.MediaStreamTrack)) throw new TypeError(at + "Failed to convert value to 'MediaStreamTrack'.");
				return v;
			}, undefined, true],
			['transceiver', instance(RTCRtpTransceiver, 'RTCRtpTransceiver'), undefined, true],
		]);
		super(type, eventInitDict);
		o.streams = Object.freeze(o.streams);
		state(RTCTrackEvent).set(this, o);
	}
	get receiver() { return of(RTCTrackEvent, this).receiver; }
	get track() { return of(RTCTrackEvent, this).track; }
	get streams() { return of(RTCTrackEvent, this).streams; }
	get transceiver() { return of(RTCTrackEvent, this).transceiver; }
}

const errorDetails = ['data-channel-failure', 'dtls-failure', 'fingerprint-failure', 'sctp-failure', 'sdp-syntax-error',
	'hardware-encoder-not-available', 'hardware-encoder-error'];
class RTCError extends DOMException {
	constructor(init, message = undefined) {
		const pre = making('RTCError');
		required(pre, 1, arguments.length);
		const o = dict(pre, 'RTCErrorInit', init, [
			['errorDetail', oneOf(errorDetails, 'RTCErrorDetailType'), undefined, true], ['httpRequestStatusCode', ulong, null],
			['receivedAlert', ulong, null], ['sctpCauseCode', ulong, null], ['sdpLineNumber', v => Math.trunc(Number(v)) | 0, null],
			['sentAlert', ulong, null],
		]);
		super(message === undefined ? '' : str(message), 'OperationError');
		state(RTCError).set(this, o);
	}
	get errorDetail() { return of(RTCError, this).errorDetail; }
	get sdpLineNumber() { return of(RTCError, this).sdpLineNumber; }
	get httpRequestStatusCode() { return of(RTCError, this).httpRequestStatusCode; }
	get sctpCauseCode() { return of(RTCError, this).sctpCauseCode; }
	get receivedAlert() { return of(RTCError, this).receivedAlert; }
	get sentAlert() { return of(RTCError, this).sentAlert; }
}

class RTCErrorEvent extends g.Event {
	constructor(type, eventInitDict) {
		const pre = making('RTCErrorEvent');
		required(pre, 2, arguments.length);
		const o = dict(pre, 'RTCErrorEventInit', eventInitDict, [['error', instance(RTCError, 'RTCError'), undefined, true]]);
		super(type, eventInitDict);
		state(RTCErrorEvent).set(this, o);
	}
	get error() { return of(RTCErrorEvent, this).error; }
}

class RTCDTMFToneChangeEvent extends g.Event {
	constructor(type, eventInitDict) {
		const pre = making('RTCDTMFToneChangeEvent');
		required(pre, 2, arguments.length);
		const o = dict(pre, 'RTCDTMFToneChangeEventInit', eventInitDict, [['tone', asStr, '']]);
		super(type, eventInitDict);
		state(RTCDTMFToneChangeEvent).set(this, o);
	}
	get tone() { return of(RTCDTMFToneChangeEvent, this).tone; }
}

// Encoded frames come only from encoded transforms, which run on media
// this browser never sends or receives.
const encodedFrame = (name, members) => {
	const C = class {
		constructor(originalFrame, options = undefined) {
			const pre = making(name);
			required(pre, 1, arguments.length);
			throw new TypeError(pre + `parameter 1 is not of type '${name}'.`);
		}
	};
	Object.defineProperty(C, 'name', { value: name });
	for (const k of members) Object.defineProperty(C.prototype, k, api.accessors({ get [k]() { throw new TypeError('Illegal invocation'); } }));
	Object.defineProperty(C.prototype, 'data', api.accessors({
		get data() { throw new TypeError('Illegal invocation'); },
		set data(v) { throw new TypeError('Illegal invocation'); },
	}));
	for (const k of ['getMetadata', 'toString']) {
		const f = { [k]() { throw new TypeError('Illegal invocation'); } }[k];
		Object.defineProperty(C.prototype, k, { configurable: true, enumerable: true, writable: true, value: f });
	}
	return C;
};
const RTCEncodedAudioFrame = encodedFrame('RTCEncodedAudioFrame', ['timestamp']);
const RTCEncodedVideoFrame = encodedFrame('RTCEncodedVideoFrame', ['type', 'timestamp']);

class RTCRtpScriptTransform {
	constructor(worker, options = undefined, transfer = undefined) {
		const pre = making('RTCRtpScriptTransform');
		required(pre, 1, arguments.length);
		if (!(worker instanceof g.Worker)) throw new TypeError(pre + "parameter 1 is not of type 'Worker'.");
		state(RTCRtpScriptTransform).set(this, { worker });
	}
}

// ── RTCPeerConnection ──────────────────────────────────────────────────

const bundlePolicies = ['balanced', 'max-compat', 'max-bundle'];
const iceTransportPolicies = ['relay', 'all'];
const rtcpMuxPolicies = ['negotiate', 'require'];

const iceServerInit = (v, at) => dict(at, 'RTCIceServer', v, [
	['credential', asStr], ['url', asStr],
	['urls', (u, a) => typeof u === 'object' && u !== null && typeof u[Symbol.iterator] === 'function' ? sequence(asStr)(u, a) : str(u)],
	['username', asStr],
]);

// configuration is ParseConfiguration of init, with its errors as pre has
// them.
function configuration(pre, init) {
	const o = dict(pre, 'RTCConfiguration', init, [
		['bundlePolicy', oneOf(bundlePolicies, 'RTCBundlePolicy'), 'balanced'],
		['certificates', sequence(instance(RTCCertificate, 'RTCCertificate'))],
		['encodedInsertableStreams', asBool, false],
		['iceCandidatePoolSize', enforce('octet', 255), 0],
		['iceServers', sequence(iceServerInit)],
		['iceTransportPolicy', oneOf(iceTransportPolicies, 'RTCIceTransportPolicy')],
		['iceTransports', oneOf(iceTransportPolicies, 'RTCIceTransportPolicy')],
		['rtcpMuxPolicy', oneOf(rtcpMuxPolicies, 'RTCRtcpMuxPolicy'), 'require'],
	]);
	const servers = [];
	for (const s of o.iceServers ?? []) {
		let urls;
		if (s.urls !== undefined) urls = typeof s.urls === 'string' ? [s.urls] : s.urls;
		else if (s.url !== undefined) urls = [s.url];
		else throw new TypeError(pre + 'Malformed RTCIceServer');
		for (const u of urls) {
			let url;
			try { url = new g.URL(u); } catch {
				throw new DOMException(`${pre}'${u}' is not a valid URL.`, 'SyntaxError');
			}
			const scheme = url.protocol.slice(0, -1);
			const query = url.search.slice(1);
			const turn = (scheme === 'turn' || scheme === 'turns') && (query === '' || query.split('=').length >= 2 && query.split('=')[0] === 'transport');
			const stun = (scheme === 'stun' || scheme === 'stuns') && query === '';
			if (!turn && !stun) throw new DOMException(`${pre}'${u}' is not a valid stun or turn URL.`, 'SyntaxError');
			if (turn && (s.username === undefined || s.credential === undefined))
				throw new DOMException(pre + 'Both username and credential are required when the URL scheme is "turn" or "turns".', 'InvalidAccessError');
		}
		servers.push({ credential: s.credential ?? '', urls, username: s.username ?? '' });
	}
	for (const s of servers) {
		if (s.urls.length === 0) throw new DOMException(pre + 'ICE server parsing failed: Empty uri.', 'SyntaxError');
		for (const u of s.urls) {
			const r = h.rtcIceURL(u, s.username, s.credential);
			if (failed(r)) throw fail(pre, r[1], r[2]);
		}
	}
	const c = {
		bundlePolicy: o.bundlePolicy, encodedInsertableStreams: o.encodedInsertableStreams, iceCandidatePoolSize: o.iceCandidatePoolSize,
		iceServers: servers, iceTransportPolicy: o.iceTransportPolicy ?? o.iceTransports ?? 'all', rtcpMuxPolicy: o.rtcpMuxPolicy,
	};
	if (o.certificates !== undefined) c.certificates = o.certificates;
	return c;
}
function configurationCopy(c) {
	const out = { bundlePolicy: c.bundlePolicy };
	if (c.certificates) out.certificates = [...c.certificates];
	Object.assign(out, {
		encodedInsertableStreams: c.encodedInsertableStreams, iceCandidatePoolSize: c.iceCandidatePoolSize,
		iceServers: c.iceServers.map(s => ({ credential: s.credential, urls: [...s.urls], username: s.username })),
		iceTransportPolicy: c.iceTransportPolicy, rtcpMuxPolicy: c.rtcpMuxPolicy,
	});
	return out;
}

const pcOf = o => {
	const s = state(RTCPeerConnection).get(o);
	if (!s) throw new TypeError('Illegal invocation');
	return s;
};
const freed = new FinalizationRegistry(id => h.rtcFree(id));

class RTCPeerConnection extends g.EventTarget {
	constructor(configuration_ = undefined, legacy = undefined) {
		const pre = making('RTCPeerConnection');
		const config = configuration(pre, configuration_);
		super();
		const cert = config.certificates?.[0];
		listen();
		const id = h.rtcNew(cert ? of(RTCCertificate, cert).id : 0);
		const s = {
			id, self: this, config, closed: false, sig: 'stable', gathering: 'new', ice: 'new', conn: 'new', dtls: 'new',
			lastOffer: '', lastAnswer: '', descs: {}, transceivers: new Map(), observed: new Map(), channels: [], ids: new Set(), handles: 0,
			chain: Promise.resolve(), busy: 0, nnId: 0, nnFlag: false, nnLater: false, transport: null, sctp: null, local: false,
			remote: false, opened: 0, closedChannels: 0, localCandidates: [], pair: null,
		};
		state(RTCPeerConnection).set(this, s);
		connections.set(id, new WeakRef(s));
		freed.register(this, id);
	}
	static generateCertificate(keygenAlgorithm) { return generateCertificate.apply(this, arguments); }

	get localDescription() { return desc(pcOf(this), 'pendingLocal') ?? desc(pcOf(this), 'currentLocal'); }
	get currentLocalDescription() { return desc(pcOf(this), 'currentLocal'); }
	get pendingLocalDescription() { return desc(pcOf(this), 'pendingLocal'); }
	get remoteDescription() { return desc(pcOf(this), 'pendingRemote') ?? desc(pcOf(this), 'currentRemote'); }
	get currentRemoteDescription() { return desc(pcOf(this), 'currentRemote'); }
	get pendingRemoteDescription() { return desc(pcOf(this), 'pendingRemote'); }
	get signalingState() { return pcOf(this).sig; }
	get iceGatheringState() { return pcOf(this).gathering; }
	get iceConnectionState() { return pcOf(this).ice; }
	get connectionState() { return pcOf(this).conn; }
	get canTrickleIceCandidates() {
		const s = pcOf(this);
		const d = desc(s, 'pendingRemote') ?? desc(s, 'currentRemote');
		return d === null ? null : /\na=ice-options:[^\r\n]*\btrickle\b/.test(d.sdp);
	}
	get sctp() { return pcOf(this).sctp; }

	addIceCandidate(candidate = undefined, successCallback = undefined, failureCallback = undefined) {
		const s = pcOf(this);
		const pre = exec('addIceCandidate');
		return legacyPromise(successCallback, failureCallback, () => {
			if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
			let c = null;
			if (candidate != null) {
				c = state(RTCIceCandidate).has(candidate) ? of(RTCIceCandidate, candidate) : candidateInit(pre, candidate);
				if (c.candidate !== '' && c.sdpMid === null && c.sdpMLineIndex === null)
					throw new TypeError(pre + 'Candidate missing values for both sdpMid and sdpMLineIndex');
			}
			return operation(s, () => {
				if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
				if (c === null) {
					if (!s.remote) throw new DOMException(pre + 'The remote description was null', 'InvalidStateError');
					return undefined;
				}
				const r = h.rtcAddCandidate(s.id, c.candidate, c.sdpMid, c.sdpMLineIndex);
				if (failed(r)) throw fail(pre, r[1], r[2]);
				return undefined;
			});
		});
	}
	// addStream is the legacy addStream: addTrack of each of stream's
	// tracks, in the stream, and of those it gains, as
	// RTCPeerConnection::OnStreamAddTrack has them, while removeStream
	// removes them.
	addStream(stream) {
		const s = pcOf(this);
		const pre = exec('addStream');
		required(pre, 1, arguments.length);
		if (!shared.isStream(stream)) throw new TypeError(pre + "parameter 1 is not of type 'MediaStream'.");
		if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		const { audio, video } = shared.streamTracks(stream);
		for (const track of [...audio, ...video]) {
			try {
				this.addTrack(track, stream);
			} catch {}
		}
		if (s.observed.has(stream)) return;
		s.observed.set(stream, shared.watchStream(stream, {
			added: track => this.addTrack(track, stream),
			removed: track => {
				const x = senderFor(s, track, stream);
				if (x) this.removeTrack(x);
			},
		}));
	}
	addTrack(track, ...streams) {
		const s = pcOf(this);
		const pre = exec('addTrack');
		required(pre, 1, arguments.length);
		if (!isTrack(track)) throw new TypeError(pre + "parameter 1 is not of type 'MediaStreamTrack'.");
		const ids = streamIds(pre, streams, 2);
		if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		const ts = refresh(s);
		if (ts.some(t => of(RTCRtpSender, of(RTCRtpTransceiver, t).sender).track === track))
			throw new DOMException(pre + 'A sender already exists for the track.', 'InvalidAccessError');
		const kind = shared.trackKind(track);
		// A transceiver of the kind that never sent and has no track takes
		// it, as PeerConnection::FindFirstTransceiverForAddedTrack finds.
		const reuse = ts.find(t => {
			const x = of(RTCRtpTransceiver, t);
			return x.kind === kind && !of(RTCRtpSender, x.sender).track && !x.everSent && !x.stopped && !x.stopping;
		});
		if (reuse) {
			const x = of(RTCRtpTransceiver, reuse);
			of(RTCRtpSender, x.sender).track = track;
			of(RTCRtpSender, x.sender).streams = [...new Set(streams)];
			h.rtcSetStreams(s.id, x.id, ids);
			if (x.direction === 'recvonly' || x.direction === 'inactive') {
				h.rtcSetDirection(s.id, x.id, x.direction === 'recvonly' ? 'sendrecv' : 'sendonly');
				refresh(s);
			}
			updateNegotiationNeeded(s);
			return x.sender;
		}
		const t = newTransceiver(s, kind, 'sendrecv', [], track, ids, true);
		of(RTCRtpSender, of(RTCRtpTransceiver, t).sender).streams = [...new Set(streams)];
		updateNegotiationNeeded(s);
		return of(RTCRtpTransceiver, t).sender;
	}
	addTransceiver(trackOrKind, init = undefined) {
		const s = pcOf(this);
		const pre = exec('addTransceiver');
		required(pre, 1, arguments.length);
		const track = isTrack(trackOrKind) ? trackOrKind : null;
		if (!track && typeof trackOrKind === 'object' && trackOrKind !== null) throw new TypeError(pre + "parameter 1 is not of type 'MediaStreamTrack'.");
		const kind = track ? shared.trackKind(track) : str(trackOrKind);
		const o = dict(pre, 'RTCRtpTransceiverInit', init, [
			['direction', oneOf(transceiverDirections, 'RTCRtpTransceiverDirection'), 'sendrecv'],
			['sendEncodings', sequence((v, at) => dict(at, 'RTCRtpEncodingParameters', v, [['rid', asStr]])), []],
			['streams', sequence((v, at) => {
				if (!shared.isStream(v)) throw new TypeError(at + "Failed to convert value to 'MediaStream'.");
				return v;
			}), []],
		]);
		if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		if (!kinds.includes(kind)) throw new TypeError(pre + "The argument provided as parameter 1 is not a valid MediaStreamTrack kind ('audio' or 'video').");
		if (o.direction === 'stopped') throw new TypeError(pre + "The provided value 'stopped' is not an allowed value for RTCRtpTransceiverDirection.");
		const rids = o.sendEncodings.filter(e => e.rid !== undefined).map(e => e.rid);
		const t = newTransceiver(s, kind, o.direction, rids, track, [...new Set(o.streams.map(shared.streamId))], false);
		updateNegotiationNeeded(s);
		return t;
	}
	close() {
		const s = pcOf(this);
		if (s.closed) return;
		s.closed = true;
		s.sig = 'closed';
		s.ice = 'closed';
		s.conn = 'closed';
		h.rtcClose(s.id);
		active.delete(s);
		refresh(s);
		for (const t of s.transceivers.values()) {
			of(RTCRtpSender, of(RTCRtpTransceiver, t).sender).track = null;
			of(RTCRtpReceiver, of(RTCRtpTransceiver, t).receiver).trackState.end();
		}
		// Chrome tells the transports at once, without the ICE one, and
		// closes the channels after.
		if (s.sctp) {
			of(RTCSctpTransport, s.sctp).state = 'closed';
			fire(s.sctp, event('statechange'));
		}
		if (s.transport) {
			const d = of(RTCDtlsTransport, s.transport);
			of(RTCIceTransport, d.ice).state = 'closed';
			if (d.state !== 'new' && d.state !== 'closed') {
				d.state = 'closed';
				fire(s.transport, event('statechange'));
			}
			d.state = 'closed';
		}
		const open = s.channels.filter(dc => { const d = of(RTCDataChannel, dc); return d.readyState === 'open' || d.readyState === 'connecting'; });
		if (open.length) task(() => {
			for (const dc of open) {
				const d = of(RTCDataChannel, dc);
				d.readyState = 'closing';
				fire(dc, event('closing'));
			}
			for (const dc of open) channelClosed(dc, of(RTCDataChannel, dc));
		});
	}
	createAnswer(options = undefined, failureCallback = undefined) {
		const s = pcOf(this);
		const pre = exec('createAnswer');
		const legacy = typeof options === 'function';
		return legacyPromise(legacy ? options : undefined, legacy ? failureCallback : undefined, () => {
			if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
			return operation(s, () => {
				if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
				if (s.sig !== 'have-remote-offer' && s.sig !== 'have-local-pranswer')
					throw new DOMException(pre + 'PeerConnection cannot create an answer in a state other than have-remote-offer or have-local-pranswer.', 'InvalidStateError');
				const sdp = h.rtcAnswer(s.id);
				s.lastAnswer = sdp;
				return { sdp, type: 'answer' };
			}, legacy);
		});
	}
	createDTMFSender(track) {
		pcOf(this);
		required(exec('createDTMFSender'), 1, arguments.length);
		throw new TypeError(exec('createDTMFSender') + "parameter 1 is not of type 'MediaStreamTrack'.");
	}
	createDataChannel(label, dataChannelDict = undefined) {
		const s = pcOf(this);
		const pre = exec('createDataChannel');
		required(pre, 1, arguments.length);
		label = str(label);
		const o = dict(pre, 'RTCDataChannelInit', dataChannelDict, [
			['id', enforce('unsigned short', 65535)], ['maxPacketLifeTime', ushort], ['maxRetransmits', ushort],
			['negotiated', asBool, false], ['ordered', asBool, true],
			['priority', oneOf(['very-low', 'low', 'medium', 'high'], 'RTCPriorityType')], ['protocol', asStr, ''],
		]);
		if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		const bytes = t => new g.TextEncoder().encode(t).length;
		if (bytes(label) > 65535) throw new TypeError(pre + 'RTCDataChannel label too long');
		if (bytes(o.protocol) > 65535) throw new TypeError(pre + 'RTCDataChannel protocol too long');
		if (o.negotiated && o.id === undefined) throw new TypeError(pre + 'RTCDataChannel must have id set if negotiated is true');
		if (o.maxPacketLifeTime !== undefined && o.maxRetransmits !== undefined)
			throw new TypeError(pre + 'RTCDataChannel cannot have both max retransmits and max lifetime');
		if (o.id >= 65535) throw new TypeError(pre + 'RTCDataChannel cannot have id > 65534');
		const id = o.negotiated ? o.id : null;
		if (id !== null && s.ids.has(id)) throw new DOMException(pre + 'RTCDataChannel creation failed', 'OperationError');
		if (id !== null) s.ids.add(id);
		const dc = new RTCDataChannel(made, s, {
			label, ordered: o.ordered, maxPacketLifeTime: o.maxPacketLifeTime ?? null, maxRetransmits: o.maxRetransmits ?? null,
			protocol: o.protocol, negotiated: o.negotiated, id, priority: o.priority ?? 'low', handle: ++s.handles, created: false,
		});
		s.channels.push(dc);
		h.rtcWantData(s.id);
		if (id !== null) createChannel(s, dc);
		else assignIds(s);
		updateNegotiationNeeded(s);
		return dc;
	}
	createOffer(options = undefined, failureCallback = undefined, legacyOptions = undefined) {
		const s = pcOf(this);
		const pre = exec('createOffer');
		const legacy = typeof options === 'function';
		return legacyPromise(legacy ? options : undefined, legacy ? failureCallback : undefined, () => {
			const o = dict(pre, 'RTCOfferOptions', legacy ? legacyOptions : options, [
				['iceRestart', asBool, false], ['offerToReceiveAudio', asBool], ['offerToReceiveVideo', asBool],
				['voiceActivityDetection', asBool, true],
			]);
			if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
			return operation(s, () => {
				if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
				for (const kind of kinds) {
					const want = kind === 'audio' ? o.offerToReceiveAudio : o.offerToReceiveVideo;
					if (want === undefined) continue;
					const ts = refresh(s).filter(t => of(RTCRtpTransceiver, t).kind === kind && !of(RTCRtpTransceiver, t).stopping);
					if (want && ts.length === 0) this.addTransceiver(kind, { direction: 'recvonly' });
					for (const t of ts) {
						const x = of(RTCRtpTransceiver, t);
						const d = x.direction;
						const next = want ? { sendonly: 'sendrecv', inactive: 'recvonly' }[d] : { sendrecv: 'sendonly', recvonly: 'inactive' }[d];
						if (next) {
							h.rtcSetDirection(s.id, x.id, next);
							x.direction = next;
						}
					}
				}
				const sdp = h.rtcOffer(s.id, o.iceRestart);
				s.lastOffer = sdp;
				refresh(s);
				return { sdp, type: 'offer' };
			}, legacy);
		});
	}
	getConfiguration() { return configurationCopy(pcOf(this).config); }
	getLocalStreams() {
		const out = [];
		for (const t of refresh(pcOf(this))) {
			const x = of(RTCRtpTransceiver, t);
			if (x.direction !== 'sendrecv' && x.direction !== 'sendonly') continue;
			for (const o of of(RTCRtpSender, x.sender).streams) if (!out.includes(o)) out.push(o);
		}
		return out;
	}
	getReceivers() { return refresh(pcOf(this)).map(t => of(RTCRtpTransceiver, t).receiver); }
	getRemoteStreams() {
		const s = pcOf(this);
		refresh(s);
		return remoteStreams(s);
	}
	getSenders() { return refresh(pcOf(this)).map(t => of(RTCRtpTransceiver, t).sender); }
	getStats(selector = undefined) {
		const s = pcOf(this);
		return Promise.resolve(statsReport(stats(s)));
	}
	getTransceivers() { return refresh(pcOf(this)); }
	removeStream(stream) {
		const s = pcOf(this);
		const pre = exec('removeStream');
		required(pre, 1, arguments.length);
		if (!shared.isStream(stream)) throw new TypeError(pre + "parameter 1 is not of type 'MediaStream'.");
		if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		const { audio, video } = shared.streamTracks(stream);
		for (const track of [...audio, ...video]) {
			const x = senderFor(s, track, stream);
			if (x) {
				try {
					this.removeTrack(x);
				} catch {}
			}
		}
		s.observed.get(stream)?.();
		s.observed.delete(stream);
	}
	removeTrack(sender) {
		const s = pcOf(this);
		const pre = exec('removeTrack');
		required(pre, 1, arguments.length);
		if (!state(RTCRtpSender).has(sender)) throw new TypeError(pre + "parameter 1 is not of type 'RTCRtpSender'.");
		if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		const x = of(RTCRtpSender, sender);
		if (x.t.pc !== s) throw new DOMException(pre + 'The sender was not created by this peer connection.', 'InvalidAccessError');
		if (!x.track) return;
		x.track = null;
		refresh(s);
		const t = x.t;
		if (t.direction === 'sendrecv' || t.direction === 'sendonly') {
			h.rtcSetDirection(s.id, t.id, t.direction === 'sendrecv' ? 'recvonly' : 'inactive');
			refresh(s);
		}
		updateNegotiationNeeded(s);
	}
	restartIce() {
		const s = pcOf(this);
		if (s.closed) return;
		h.rtcRestartIce(s.id);
		updateNegotiationNeeded(s);
	}
	setConfiguration(configuration_ = undefined) {
		const s = pcOf(this);
		const pre = exec('setConfiguration');
		const c = configuration(pre, configuration_);
		if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
		const old = s.config;
		const certs = (a, b) => (a ?? []).length === (b ?? []).length && (a ?? []).every((x, i) => x === b[i]);
		if (c.bundlePolicy !== old.bundlePolicy || c.rtcpMuxPolicy !== old.rtcpMuxPolicy || c.certificates !== undefined && !certs(c.certificates, old.certificates) ||
			c.iceCandidatePoolSize !== old.iceCandidatePoolSize && s.local)
			throw new DOMException(pre + "Attempted to modify the PeerConnection's configuration in an unsupported way.", 'InvalidModificationError');
		if (c.certificates === undefined && old.certificates) c.certificates = old.certificates;
		s.config = c;
	}
	setLocalDescription(description = undefined, successCallback = undefined, failureCallback = undefined) {
		const s = pcOf(this);
		const pre = exec('setLocalDescription');
		return legacyPromise(successCallback, failureCallback, () => {
			if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
			const d = description == null ? {} : state(RTCSessionDescription).has(description) ? of(RTCSessionDescription, description)
				: descriptionInit(pre, description);
			let type = d.type ?? null, sdp = d.sdp ?? '';
			if (type !== null && sdp === '') sdp = type === 'offer' ? s.lastOffer : type === 'rollback' ? '' : s.lastAnswer;
			if (type !== null && type !== 'rollback') {
				const last = type === 'offer' ? s.lastOffer : s.lastAnswer;
				if (sdp !== last && fingerprintMismatch(last, sdp))
					throw new DOMException(pre + 'The SDP does not match the previously generated SDP for this type', 'InvalidModificationError');
			}
			return operation(s, () => {
				if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
				if (type === null) {
					if (s.sig === 'have-remote-offer' || s.sig === 'have-local-pranswer') {
						type = 'answer';
						sdp = s.lastAnswer = h.rtcAnswer(s.id);
					} else {
						type = 'offer';
						sdp = s.lastOffer = h.rtcOffer(s.id, false);
					}
				}
				apply(s, true, type, sdp, pre);
				return undefined;
			});
		});
	}
	setRemoteDescription(description, successCallback = undefined, failureCallback = undefined) {
		const s = pcOf(this);
		const pre = exec('setRemoteDescription');
		return legacyPromise(successCallback, failureCallback, () => {
			required(pre, 1, arguments.length);
			if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
			const d = state(RTCSessionDescription).has(description) ? of(RTCSessionDescription, description) : descriptionInit(pre, description);
			const type = d.type ?? null, sdp = d.sdp;
			if (type === null) throw new TypeError(pre + "Failed to read the 'type' property from 'RTCSessionDescriptionInit': Required member is undefined.");
			return operation(s, () => {
				if (s.closed) throw new DOMException(pre + closedMessage, 'InvalidStateError');
				apply(s, false, type, sdp, pre);
				return undefined;
			});
		});
	}
}
api.eventHandlers(RTCPeerConnection.prototype, ['negotiationneeded', 'icecandidate', 'signalingstatechange', 'iceconnectionstatechange',
	'connectionstatechange', 'icegatheringstatechange', 'icecandidateerror', 'track']);
{
	const p = RTCPeerConnection.prototype;
	const move = k => {
		const d = Object.getOwnPropertyDescriptor(p, k);
		delete p[k];
		Object.defineProperty(p, k, d);
	};
	move('sctp');
	api.eventHandlers(p, ['datachannel', 'addstream', 'removestream']);
	for (const k of ['addIceCandidate', 'addStream', 'addTrack', 'addTransceiver', 'close', 'createAnswer', 'createDTMFSender',
		'createDataChannel', 'createOffer', 'getConfiguration', 'getLocalStreams', 'getReceivers', 'getRemoteStreams', 'getSenders',
		'getStats', 'getTransceivers', 'removeStream', 'removeTrack', 'restartIce', 'setConfiguration', 'setLocalDescription',
		'setRemoteDescription']) move(k);
	const lengths = { addTransceiver: 1, addTrack: 1, addStream: 1, createDTMFSender: 1, createDataChannel: 1, removeStream: 1,
		removeTrack: 1, setRemoteDescription: 1 };
	for (const k of ['addIceCandidate', 'createAnswer', 'createOffer', 'setConfiguration', 'setLocalDescription', 'getStats'])
		Object.defineProperty(p[k], 'length', { value: 0 });
	for (const [k, n] of Object.entries(lengths)) Object.defineProperty(p[k], 'length', { value: n });
}

// stats are what getStats reports, as RTCStatsCollector does, sorted
// by id as its report is.
function stats(s) {
	const timestamp = g.performance.timeOrigin + g.performance.now();
	const out = [{ id: 'P', timestamp, type: 'peer-connection', dataChannelsClosed: s.closedChannels, dataChannelsOpened: s.opened }];
	for (const dc of s.channels) {
		const d = of(RTCDataChannel, dc);
		d.statsId ??= ++channelStats;
		const o = { id: 'D' + d.statsId, timestamp, type: 'data-channel', bytesReceived: d.bytesReceived, bytesSent: d.bytesSent };
		if (d.id !== null) o.dataChannelIdentifier = d.id;
		Object.assign(o, { label: d.label, messagesReceived: d.received, messagesSent: d.sent, protocol: d.protocol, state: d.readyState });
		out.push(o);
	}
	const l = s.closed ? null : h.rtcStats(s.id);
	if (l) {
		const [localDER, remoteDER, iceState, dtlsState, controlling, client, ufrag, changes, tls, cipher, srtp, locals, pair] = l;
		const cert = der => {
			const b = new Uint8Array(der);
			let bin = '';
			for (const x of b) bin += String.fromCharCode(x);
			const fp = Array.from(new Uint8Array(h.rtcDigest(der)), x => x.toString(16).toUpperCase().padStart(2, '0')).join(':');
			out.push({ id: 'CF' + fp, timestamp, type: 'certificate', base64Certificate: g.btoa(bin), fingerprint: fp, fingerprintAlgorithm: 'sha-256' });
			return 'CF' + fp;
		};
		const localCert = cert(localDER);
		const remoteCert = remoteDER ? cert(remoteDER) : undefined;
		s.candidateIds ??= new Map();
		const candidateId = line => {
			const key = line.replace(/ generation.*/, '');
			let id = s.candidateIds.get(key);
			if (!id) s.candidateIds.set(key, id = 'I' + h.rtcRandom(8));
			return id;
		};
		const cand = (line, remote, url) => {
			const f = h.rtcCandidate(line);
			const o = { id: candidateId(line), timestamp, type: remote ? 'remote-candidate' : 'local-candidate' };
			const hidden = f[4].endsWith('.local');
			Object.assign(o, { address: hidden ? '' : f[4], candidateType: f[6], foundation: f[0], ip: hidden ? '' : f[4], isRemote: remote });
			if (!remote) o.networkType = 'unknown';
			Object.assign(o, { port: f[5], priority: f[3], protocol: f[2], transportId: 'T01' });
			if (url) o.url = url;
			const ufrag = / ufrag (\S+)/.exec(line)?.[1];
			if (ufrag) o.usernameFragment = ufrag;
			out.push(o);
			return o.id;
		};
		for (const [line, url] of locals) cand(line, false, url);
		let pairId;
		if (pair) {
			const [local, remote, bs, br, ps, pr, qs, qr, rs, rr, rtt, total, lastSent, lastRecv, nominated, writable, priority] = pair;
			const localId = candidateId(local);
			const remoteId = cand(remote, true);
			pairId = 'CP' + localId + '_' + remoteId;
			const o = { id: pairId, timestamp, type: 'candidate-pair', bytesDiscardedOnSend: 0, bytesReceived: br, bytesSent: bs,
				consentRequestsSent: Math.max(0, qs - 1) };
			if (rr) o.currentRoundTripTime = rtt;
			if (lastRecv !== null) o.lastPacketReceivedTimestamp = lastRecv;
			if (lastSent !== null) o.lastPacketSentTimestamp = lastSent;
			Object.assign(o, { localCandidateId: localId, nominated, packetsDiscardedOnSend: 0, packetsReceived: pr, packetsSent: ps,
				priority, remoteCandidateId: remoteId, requestsReceived: qr, requestsSent: qs, responsesReceived: rr, responsesSent: rs,
				state: writable ? 'succeeded' : 'in-progress', totalRoundTripTime: total, transportId: 'T01', writable });
			out.push(o);
		}
		const t = { id: 'T01', timestamp, type: 'transport', bytesReceived: pair ? pair[3] : 0, bytesSent: pair ? pair[2] : 0 };
		if (cipher) t.dtlsCipher = cipher;
		if (dtlsState === 'connected') t.dtlsRole = client ? 'client' : 'server';
		Object.assign(t, { dtlsState: dtlsState || 'new', iceLocalUsernameFragment: ufrag, iceRole: controlling ? 'controlling' : 'controlled',
			iceState, localCertificateId: localCert, packetsReceived: pair ? pair[5] : 0, packetsSent: pair ? pair[4] : 0 });
		if (remoteCert) t.remoteCertificateId = remoteCert;
		t.selectedCandidatePairChanges = changes;
		if (pairId) t.selectedCandidatePairId = pairId;
		if (srtp) t.srtpCipher = srtp;
		if (tls) t.tlsVersion = tls;
		out.push(t);
	}
	return out.sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}
let channelStats = 0;

function fingerprintMismatch(old, next) {
	const at = next.indexOf('\na=fingerprint:');
	if (at < 0) return false;
	const was = old.indexOf('\na=fingerprint:');
	if (was < 0) return true;
	const line = (s, i) => {
		let e = s.indexOf('\r\n', i + 1);
		if (e < 0) e = s.indexOf('\n', i + 1);
		return s.slice(i, e < 0 ? undefined : e);
	};
	return line(old, was) !== line(next, at);
}

// legacyPromise runs fn, which is a promise or throws, as a method with
// legacy callbacks: with them it calls one and is a promise of undefined.
function legacyPromise(success, failure, fn) {
	let p;
	try { p = fn(); } catch (e) { p = Promise.reject(e); }
	if (typeof success !== 'function' && typeof failure !== 'function') return p;
	return p.then(v => { if (typeof success === 'function') success(v); }, e => { if (typeof failure === 'function') failure(e); });
}

// operation chains fn onto s's operations, each run in a task of its own
// once those before it are done.
function operation(s, fn) {
	s.busy++;
	const run = () => new Promise((resolve, reject) => task(() => {
		try { resolve(fn()); } catch (e) { reject(e); }
	}));
	const p = s.chain.then(run, run);
	s.chain = p.then(() => {}, () => {}).then(() => {
		s.busy--;
		if (s.busy === 0 && s.nnLater) {
			s.nnLater = false;
			updateNegotiationNeeded(s);
		}
	});
	return p;
}

// desc is s's description of kind, as an RTCSessionDescription that stays
// the same until the description changes.
function desc(s, kind) {
	const d = s.descs[kind];
	return d ? d.object ??= description(d.type, d.sdp) : null;
}

const descKinds = ['pendingLocal', 'currentLocal', 'pendingRemote', 'currentRemote'];
// apply sets a description and fires what it changes.
function apply(s, local, type, sdp, pre) {
	const was = s.sig;
	const r = h.rtcSet(s.id, local, type, sdp);
	if (failed(r)) {
		if (!local && type === 'offer' && was === 'have-local-offer') afterSet(s, was, false);
		throw fail(pre, r[1], r[2]);
	}
	afterSet(s, was, local, type);
}

// descriptions brings s's descriptions to the host's, and is them.
function descriptions(s) {
	const ds = h.rtcDescriptions(s.id);
	descKinds.forEach((k, i) => {
		const d = ds[i];
		const old = s.descs[k];
		s.descs[k] = d === null ? null : old && old.type === d[0] && old.sdp === d[1] ? old : { type: d[0], sdp: d[1] };
	});
	s.local = ds[0] !== null || ds[1] !== null;
	s.remote = ds[2] !== null || ds[3] !== null;
	return ds;
}

function afterSet(s, was, local, type) {
	const now = h.rtcSignaling(s.id);
	const ds = descriptions(s);
	const ts = refresh(s);
	if ((s.local || s.remote) && !s.transport) s.transport = new RTCDtlsTransport(made, s);
	if (!s.sctp && ds.some(d => d && /\r\nm=application [1-9][^\r\n]*webrtc-datachannel/.test(d[1]))) s.sctp = new RTCSctpTransport(made, s);
	if (was === 'have-local-offer' && now === 'have-remote-offer') signaling(s, 'stable');
	if (now !== was || was === 'have-local-offer' && now === 'have-remote-offer') signaling(s, now);
	if (!local && type !== 'rollback') tracks(s, ts);
	if (now === 'stable') assignIds(s);
	// Negotiation needed before and after a description that ends in
	// stable fires again, as SdpOfferAnswerHandler has it.
	const wasNeeded = s.nnFlag;
	if (now === 'stable') updateNegotiationNeeded(s);
	if (now === 'stable' && wasNeeded && s.nnFlag) negotiationNeeded(s);
	if (local && type !== 'rollback') gather(s);
}

// dtlsClient is whether s is the DTLS client, as its current descriptions
// settle it, or null while they do not.
function dtlsClient(s) {
	const setup = d => d && /\r\na=setup:(\w+)/.exec(d.sdp)?.[1];
	const local = setup(s.descs.currentLocal), remote = setup(s.descs.currentRemote);
	if (local === 'active' || local === 'passive') return local === 'active';
	if (remote === 'active' || remote === 'passive') return remote === 'passive';
	return null;
}

// assignIds gives the channels without a stream id one, once the DTLS
// role is known: the lowest free, even for the client, odd for the
// server, as AllocateSctpSids does.
function assignIds(s) {
	if (!s.sctp && !s.channels.some(dc => of(RTCDataChannel, dc).negotiated)) return;
	const client = dtlsClient(s);
	if (client === null) return;
	const used = new Set(s.channels.map(dc => of(RTCDataChannel, dc).id).filter(id => id !== null));
	for (const dc of s.channels) {
		const d = of(RTCDataChannel, dc);
		if (d.id !== null || d.readyState === 'closed') continue;
		let id = client ? 0 : 1;
		while (used.has(id)) id += 2;
		if (id > 65534) continue;
		used.add(id);
		d.id = id;
		createChannel(s, dc);
	}
}

const priorities = { 'very-low': 128, low: 256, medium: 512, high: 1024 };
function createChannel(s, dc) {
	const d = of(RTCDataChannel, dc);
	if (d.created || s.closed) return;
	d.created = true;
	const opened = h.rtcChannel(s.id, d.handle, d.label, d.protocol, d.ordered, d.maxRetransmits ?? -1, d.maxPacketLifeTime ?? -1,
		priorities[d.priority] ?? 256, d.negotiated, d.id);
	if (opened) task(() => linkEvent(s.id, EvChannelOpen, '', d.handle));
}

function channelClosed(dc, d, error = null) {
	if (d.readyState === 'closed') return;
	d.readyState = 'closed';
	d.pc.closedChannels++;
	if (error) fire(dc, new RTCErrorEvent('error', { error }));
	fire(dc, event('close'));
}

// ── the link's events ─────────────────────────────────────────────────

const connections = new Map();
// active holds the connections whose links run, which Chrome keeps
// however their scripts drop them, until they close.
const active = new Set();
let listening = false;
function listen() {
	if (listening) return;
	listening = true;
	h.rtcListen(linkEvent);
}

const EvIceState = 0, EvSelectedPair = 1, EvDtlsState = 2, EvSctpState = 3, EvChannelID = 4, EvChannelOpen = 5,
	EvRemoteChannel = 6, EvMessage = 7, EvSent = 8, EvChannelClosing = 9, EvChannelClosed = 10, EvCandidate = 11,
	EvCandidateError = 12, EvGatherDone = 13;

function linkEvent(pc, kind, st, handle, id, data, binary, size, open, err, local, remote, detail) {
	const s = connections.get(pc)?.deref();
	if (!s || s.closed) return;
	const channel = () => s.channels.find(dc => of(RTCDataChannel, dc).handle === handle);
	switch (kind) {
	case EvIceState: {
		s.ice = st;
		const ice = s.transport && of(RTCDtlsTransport, s.transport).ice;
		if (ice) of(RTCIceTransport, ice).state = st;
		fire(s.self, event('iceconnectionstatechange'));
		if (ice) fire(ice, event('statechange'));
		connectionState(s);
		break;
	}
	case EvSelectedPair: {
		const cand = line => candidate({ candidate: line, sdpMid: '', sdpMLineIndex: 0, usernameFragment: / ufrag (\S+)/.exec(line)?.[1] ?? null });
		s.pair = { local: cand(local), remote: cand(remote) };
		// A peer-reflexive remote the signaled candidate replaces changes
		// the pair Chrome reports, without an event.
		if (s.transport && detail !== 'update') fire(of(RTCDtlsTransport, s.transport).ice, event('selectedcandidatepairchange'));
		break;
	}
	case EvDtlsState: {
		s.dtls = st;
		if (s.transport) {
			const d = of(RTCDtlsTransport, s.transport);
			d.state = st;
			if (data) d.cert = data;
			fire(s.transport, event('statechange'));
		}
		connectionState(s);
		break;
	}
	case EvSctpState: {
		if (!s.sctp) break;
		const t = of(RTCSctpTransport, s.sctp);
		t.state = st;
		if (st === 'connected') t.maxChannels = 65535;
		fire(s.sctp, event('statechange'));
		break;
	}
	case EvChannelOpen: {
		const dc = channel();
		if (!dc) break;
		const d = of(RTCDataChannel, dc);
		if (d.readyState !== 'connecting') break;
		d.readyState = 'open';
		s.opened++;
		fire(dc, event('open'));
		break;
	}
	case EvRemoteChannel: {
		const [label, protocol, ordered, maxRetx, maxLife, priority, negotiated] = open;
		const dc = new RTCDataChannel(made, s, {
			label, protocol, ordered, maxRetransmits: maxRetx < 0 ? null : maxRetx, maxPacketLifeTime: maxLife < 0 ? null : maxLife,
			negotiated, id, priority: Object.keys(priorities).find(k => priorities[k] >= priority) ?? 'high', handle, created: true,
			readyState: 'open',
		});
		s.channels.push(dc);
		s.opened++;
		fire(s.self, new RTCDataChannelEvent('datachannel', { channel: dc }));
		fire(dc, event('open'));
		break;
	}
	case EvMessage: {
		const dc = channel();
		if (!dc) break;
		const d = of(RTCDataChannel, dc);
		if (d.readyState !== 'open') break;
		d.received++;
		d.bytesReceived += binary ? data.byteLength : new g.TextEncoder().encode(data).length;
		const v = binary && d.binaryType === 'blob' ? new g.Blob([data]) : data;
		fire(dc, new g.MessageEvent('message', { data: v }));
		break;
	}
	case EvSent: {
		const dc = channel();
		if (!dc) break;
		const d = of(RTCDataChannel, dc);
		const was = d.buffered;
		d.buffered = Math.max(0, d.buffered - size);
		if (was > d.threshold && d.buffered <= d.threshold) fire(dc, event('bufferedamountlow'));
		break;
	}
	case EvChannelClosing: {
		const dc = channel();
		if (!dc) break;
		const d = of(RTCDataChannel, dc);
		if (d.readyState === 'closed') break;
		d.readyState = 'closing';
		fire(dc, event('closing'));
		break;
	}
	case EvChannelClosed: {
		const dc = channel();
		if (!dc) break;
		const error = err ? new RTCError({ errorDetail: detail, sctpCauseCode: size || null }, st) : null;
		channelClosed(dc, of(RTCDataChannel, dc), error);
		break;
	}
	case EvCandidate:
		s.gathered?.({ id, url: st });
		break;
	case EvCandidateError:
		s.gathered?.({ error: new RTCPeerConnectionIceErrorEvent('icecandidateerror', { address: '0.0.0.x', port: size, url: st, errorCode: id, errorText: detail }) });
		break;
	case EvGatherDone:
		s.gathered?.({ done: true });
		break;
	}
}

// connectionState works out s's connectionState from its ICE and DTLS
// states, as RTCPeerConnection's does, and fires its change.
function connectionState(s) {
	const ice = s.ice, dtls = s.dtls;
	let st = 'connected';
	if (ice === 'failed' || dtls === 'failed') st = 'failed';
	else if (ice === 'disconnected') st = 'disconnected';
	else if ((ice === 'new' || ice === 'closed') && (dtls === 'new' || dtls === 'closed')) st = 'new';
	else if (ice === 'new' || ice === 'checking' || dtls === 'new' || dtls === 'connecting') st = 'connecting';
	if (st === s.conn) return;
	s.conn = st;
	fire(s.self, event('connectionstatechange'));
}

// gather gathers s's candidates as its local description is set, and
// fires what Chrome fires as it does: the gathering state, each candidate
// as the local description takes it, then the end of them.
function gather(s) {
	// Once for each set of local ICE credentials: again as ICE restarts.
	const d = s.descs.pendingLocal ?? s.descs.currentLocal;
	const ufrag = d && /\r\na=ice-ufrag:(\S+)/.exec(d.sdp)?.[1];
	if (s.gatheredUfrag === ufrag) return;
	s.gatheredUfrag = ufrag;
	active.add(s);
	// The STUN servers of the configuration are asked for each host
	// candidate's address outside; what they answer comes as it does.
	const stun = s.config.iceTransportPolicy === 'relay' ? [] : s.config.iceServers.flatMap(v => v.urls);
	const [cands, pending] = h.rtcGather(s.id, stun);
	const iceEvent = c => new RTCPeerConnectionIceEvent('icecandidate', { candidate: c });
	// Gathering completes once the allocator's relay and TCP phases are
	// done, 50 ms apart, as Chrome sets its step delay, and each STUN
	// request has ended.
	let hosts = false, phases = false, left = pending;
	const late = [];
	const complete = () => {
		if (s.closed || !hosts || !phases || left > 0 || late.length || s.gathering === 'complete') return;
		s.gathered = null;
		iceGathering('complete');
		s.gathering = 'complete';
		fire(s.self, event('icegatheringstatechange'));
		fire(s.self, iceEvent(null));
	};
	const add = (k, url) => {
		const c = h.rtcLocalCandidate(s.id, k);
		if (!c) return;
		descriptions(s);
		s.localCandidates.push(candidate({ candidate: c[0], sdpMid: '', sdpMLineIndex: 0, usernameFragment: c[3] }, url));
		fire(s.self, iceEvent(candidate({ candidate: c[0], sdpMid: c[1], sdpMLineIndex: c[2], usernameFragment: c[3] }, url)));
	};
	const flush = () => {
		if (s.closed) return;
		const e = late.shift();
		if (!e) return complete();
		if (e.error) fire(s.self, e.error);
		else if (e.done) left = 0;
		else add(e.id, e.url);
		task(flush);
	};
	s.gathered = e => {
		late.push(e);
		if (hosts && late.length === 1) task(flush);
	};
	const next = i => {
		if (s.closed) return;
		if (i === cands.length) {
			hosts = true;
			setTimer(() => {
				phases = true;
				complete();
			}, 100, [], false);
			if (late.length) task(flush);
			return;
		}
		add(cands[i], '');
		task(() => next(i + 1));
	};
	const iceGathering = st => {
		if (!s.transport) return;
		const ice = of(RTCDtlsTransport, s.transport).ice;
		of(RTCIceTransport, ice).gathering = st;
		fire(ice, event('gatheringstatechange'));
	};
	task(() => {
		if (s.closed) return;
		iceGathering('gathering');
		s.gathering = 'gathering';
		fire(s.self, event('icegatheringstatechange'));
		task(() => next(0));
	});
}

function signaling(s, st) {
	s.sig = st;
	fire(s.self, event('signalingstatechange'));
}

// tracks updates the remote streams of s's receivers and fires track for
// each transceiver the remote side now sends on that it did not before,
// or sends in a stream it did not, as RTCPeerConnection's
// DidModifyTransceivers does: the streams lose and gain their tracks, the
// legacy addstream and removestream fire, then track. A track is muted
// as none of its media arrives, so none is muted here.
function tracks(s, ts) {
	const before = remoteStreams(s);
	const remove = [], add = [], events = [];
	for (const t of ts) {
		const x = of(RTCRtpTransceiver, t);
		const r = of(RTCRtpReceiver, x.receiver);
		const recv = x.current === null ? x.remoteSends : x.current === 'sendrecv' || x.current === 'recvonly';
		// Set the associated remote streams.
		const known = remoteStreams(s);
		const streams = x.remoteStreams.map(id => known.find(o => shared.streamId(o) === id) ?? shared.remoteStream(id));
		for (const o of r.streams) if (!streams.includes(o)) remove.push([o, r.track]);
		const n = add.length;
		for (const o of streams) if (!r.streams.includes(o)) add.push([o, r.track]);
		r.streams = streams;
		if ((recv && !x.fired || add.length !== n) && !x.stopped) events.push(t);
		x.fired = recv;
	}
	for (const [o, track] of remove) shared.streamRemove(o, track);
	for (const [o, track] of add) shared.streamAdd(o, track);
	const after = remoteStreams(s);
	for (const o of after) if (!before.includes(o)) fire(s.self, new g.MediaStreamEvent('addstream', { stream: o }));
	for (const o of before) if (!after.includes(o)) fire(s.self, new g.MediaStreamEvent('removestream', { stream: o }));
	for (const t of events) {
		const r = of(RTCRtpReceiver, of(RTCRtpTransceiver, t).receiver);
		fire(s.self, new RTCTrackEvent('track', { receiver: of(RTCRtpTransceiver, t).receiver, track: r.track, streams: r.streams, transceiver: t }));
	}
}

// remoteStreams are the streams of the receivers of s's transceivers
// whose direction receives, as getRemoteStreams has them.
function remoteStreams(s) {
	const out = [];
	for (const t of s.transceivers.values()) {
		const x = of(RTCRtpTransceiver, t);
		if (x.direction !== 'sendrecv' && x.direction !== 'recvonly') continue;
		for (const o of of(RTCRtpReceiver, x.receiver).streams) if (!out.includes(o)) out.push(o);
	}
	return out;
}

// senderFor is the sender of s sending track in stream, as
// FindSenderForTrackAndStream finds it.
function senderFor(s, track, stream) {
	for (const t of refresh(s)) {
		const sender = of(RTCRtpTransceiver, t).sender, x = of(RTCRtpSender, sender);
		if (x.track === track && x.streams.includes(stream)) return sender;
	}
	return null;
}

const isTrack = v => (g.MediaStreamTrack, shared.trackKind(v) !== null);

// streamIds are the ids of streams, given from argument at on, which
// must be streams.
function streamIds(pre, streams, at) {
	g.MediaStream;
	streams.forEach((o, i) => {
		if (!shared.isStream(o)) throw new TypeError(`${pre}parameter ${at + i} is not of type 'MediaStream'.`);
	});
	return [...new Set(streams.map(shared.streamId))];
}

// newTransceiver adds a transceiver of kind to s, sending track in the
// streams of ids: its sender's id is track's, unless a sender of s has
// it, as RtpSenderBase does.
function newTransceiver(s, kind, dir, rids, track, ids, byTrack) {
	let id = '';
	if (track) {
		id = shared.trackId(track);
		if (refresh(s).some(t => of(RTCRtpTransceiver, t).senderId === id)) id = '';
	}
	const x = h.rtcAddTransceiver(s.id, kind, dir, rids, id, ids, byTrack);
	x.kind = kind;
	x.rids = rids;
	const t = transceiver(s, x);
	of(RTCRtpSender, of(RTCRtpTransceiver, t).sender).track = track;
	return t;
}

// updateNegotiationNeeded is UpdateNegotiationNeeded: it queues
// negotiationneeded once negotiation is needed and was not before.
function updateNegotiationNeeded(s) {
	if (s.closed) return;
	if (s.busy) {
		s.nnLater = true;
		return;
	}
	if (s.sig !== 'stable') return;
	if (!h.rtcNeeded(s.id)) {
		s.nnFlag = false;
		return;
	}
	if (s.nnFlag) return;
	s.nnFlag = true;
	negotiationNeeded(s);
}

// negotiationNeeded queues negotiationneeded, which a newer one or a
// change of state cancels, as GenerateNegotiationNeededEvent does.
function negotiationNeeded(s) {
	const id = ++s.nnId;
	task(() => {
		if (s.closed || s.nnId !== id || s.busy || s.sig !== 'stable' || !h.rtcNeeded(s.id)) return;
		fire(s.self, event('negotiationneeded'));
	});
}

return {
	RTCPeerConnection, webkitRTCPeerConnection: RTCPeerConnection, RTCSessionDescription, RTCIceCandidate, RTCDataChannel,
	RTCRtpSender, RTCRtpReceiver, RTCRtpTransceiver, RTCDtlsTransport, RTCIceTransport, RTCSctpTransport, RTCCertificate,
	RTCStatsReport, RTCError, RTCErrorEvent, RTCTrackEvent, RTCDataChannelEvent, RTCPeerConnectionIceEvent,
	RTCPeerConnectionIceErrorEvent, RTCDTMFSender, RTCDTMFToneChangeEvent, RTCEncodedAudioFrame, RTCEncodedVideoFrame,
	RTCRtpScriptTransform,
};
})
