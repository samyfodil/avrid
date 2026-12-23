// The Storage Standard's StorageManager, navigator.storage, and the origin
// private file system its getDirectory gives, whose files the host keeps
// (js/opfs.go) for the origin's pages, frames and workers, as Chrome has
// them; and the File System Access pickers, whose handles name files and
// folders the user picked (js/fsaccess.go).
(function (h, g, api, shared) {
'use strict';
const { DOMException, needs, illegal, setTimer } = api;
const made = Symbol();
const fail = (iface, op) => `Failed to execute '${op}' on '${iface}': `;
// tick settles as a task does, as the host answers.
const tick = () => new Promise(resolve => setTimer(resolve, 0, [], false));
const worker = h.workerScope() !== null;
const sandboxed = h.sandboxed();

const notFound = () => new DOMException('A requested file or directory could not be found at the time an operation was processed.', 'NotFoundError');
const mismatch = () => new DOMException('The path supplied exists, but was not an entry of requested type.', 'TypeMismatchError');
const invalid = () => new DOMException('The object can not be modified in this way.', 'InvalidModificationError');
const noModification = (iface, op, msg = 'An attempt was made to modify an object where modifications are not allowed.') =>
	new DOMException(fail(iface, op) + msg, 'NoModificationAllowedError');
// refused is the error of a host answer that is not "".
const refused = (why, iface, op) => why === 'mismatch' ? mismatch() : why === 'invalid' ? invalid() : why === 'locked' ? noModification(iface, op)
	: why === 'denied' ? new DOMException('The request is not allowed by the user agent or the platform in the current context.', 'NotAllowedError') : notFound();

// dict reads WebIDL dictionary v of type, an argument of interface
// iface's operation op, its members by name in turn.
function dict(v, iface, op, type) {
	if (v === undefined || v === null) return {};
	if (typeof v !== 'object' && typeof v !== 'function') throw new TypeError(`${fail(iface, op)}The provided value is not of type '${type}'.`);
	return v;
}
// oneOf converts member key of dictionary type to one of the values of
// enumeration en.
function oneOf(v, values, iface, op, type, key, en) {
	v = String(v);
	if (!values.includes(v)) throw new TypeError(`${fail(iface, op)}Failed to read the '${key}' property from '${type}': The provided value '${v}' is not a valid enum value of type ${en}.`);
	return v;
}
// offset converts v to an [EnforceRange] unsigned long long, as member
// key of type reads it if key is given.
function offset(v, iface, op, type, key) {
	const n = Math.trunc(Number(v));
	if (!Number.isFinite(Number(v)) || n < 0 || n > Number.MAX_SAFE_INTEGER)
		throw new TypeError(fail(iface, op) + (key ? `Failed to read the '${key}' property from '${type}': ` : '') + "Value is outside the 'unsigned long long' value range.");
	return n;
}
// unsigned converts v to an unsigned long long as WebIDL does without
// [EnforceRange]: modulo 2 ** 64.
function unsigned(v) {
	const n = Math.trunc(Number(v));
	if (!Number.isFinite(n)) return 0;
	return n < 0 ? 2 ** 64 + n : n;
}

// ── StorageManager ──────────────────────────────────────────────────────

const managers = new WeakSet();
const manage = (o, op) => {
	if (!managers.has(o)) throw new TypeError(fail('StorageManager', op) + 'Illegal invocation');
};
const unsupported = op => new TypeError(fail('StorageManager', op) + 'The operation is not supported in this context.');
class StorageManager {
	constructor(key) {
		if (key !== made) illegal('StorageManager');
		managers.add(this);
	}
	async estimate() {
		manage(this, 'estimate');
		await tick();
		const e = h.storageEstimate();
		if (e === undefined) throw unsupported('estimate');
		const { quota, usage, usageDetails } = JSON.parse(e);
		const details = {};
		for (const k of Object.keys(usageDetails).sort()) details[k] = usageDetails[k];
		return { quota, usage, usageDetails: details };
	}
	async persisted() {
		manage(this, 'persisted');
		if (sandboxed) throw unsupported('persisted');
		await tick();
		return false;
	}
}
api.shape('StorageManager', StorageManager);
Object.defineProperties(StorageManager.prototype, {
	getDirectory: { configurable: true, enumerable: true, writable: true, value: { async getDirectory() {
		manage(this, 'getDirectory');
		if (sandboxed) throw new DOMException("Storage directory access is denied because the context is sandboxed and lacks the 'allow-same-origin' flag.", 'SecurityError');
		await tick();
		return handle(FileSystemDirectoryHandle, []);
	} }.getDirectory },
});
if (!worker) Object.defineProperty(StorageManager.prototype, 'persist', { configurable: true, enumerable: true, writable: true, value: { async persist() {
	manage(this, 'persist');
	if (sandboxed) throw unsupported('persist');
	await tick();
	return false;
} }.persist });

// ── handles ─────────────────────────────────────────────────────────────

// A handle names an entry of the file system by its path from the root,
// which it keeps when the entry goes, and which moving it changes. A file
// or folder the user picked is a root of its own, its path's first name
// a NUL and the id the host gave it, and name its own name.
const handles = new WeakMap();
const handle = (C, path, name) => {
	const o = Object.create(C.prototype);
	handles.set(o, { kind: C === FileSystemDirectoryHandle ? 'directory' : 'file', path, name });
	return o;
};
const picked = s => s.path.length === 1 && s.path[0][0] === '\0';
const nameOf = s => picked(s) ? s.name : s.path.at(-1) ?? '';
const stateOf = (o, iface, op) => {
	const s = handles.get(o);
	if (s === undefined || iface === 'FileSystemDirectoryHandle' && s.kind !== 'directory' || iface === 'FileSystemFileHandle' && s.kind !== 'file')
		throw new TypeError(fail(iface, op) + 'Illegal invocation');
	return s;
};
const joined = path => path.join('/');
const allowed = name => name !== '' && name !== '.' && name !== '..' && !name.includes('/') && !name.includes('\\');
// permission is the state of the permission a handle's page has to read,
// or write, what it names, asked for if request, as Chrome answers for
// the private file system, and for what the user picked: reading granted,
// writing granted to what they picked to save or to write in, else to be
// asked for, which a page the user lately acted on gets.
const permission = async (o, op, descriptor, request) => {
	const s = stateOf(o, 'FileSystemHandle', op);
	const d = dict(descriptor, 'FileSystemHandle', op, 'FileSystemHandlePermissionDescriptor');
	const mode = d.mode === undefined ? 'read' : oneOf(d.mode, ['read', 'readwrite'], 'FileSystemHandle', op, 'FileSystemHandlePermissionDescriptor', 'mode', 'FileSystemPermissionMode');
	await tick();
	const state = h.fsPermission(joined(s.path), mode, request);
	if (state === 'activation') throw new DOMException('User activation is required to request permissions.', 'SecurityError');
	return state;
};

class FileSystemHandle {
	constructor(key) { illegal('FileSystemHandle'); }
	get kind() { return stateOf(this, 'FileSystemHandle', 'kind').kind; }
	get name() { return nameOf(stateOf(this, 'FileSystemHandle', 'name')); }
	async isSameEntry(other) {
		const s = stateOf(this, 'FileSystemHandle', 'isSameEntry');
		needs("'isSameEntry' on 'FileSystemHandle'", 1, arguments.length, true);
		const o = handles.get(other);
		if (o === undefined) throw new TypeError(fail('FileSystemHandle', 'isSameEntry') + "parameter 1 is not of type 'FileSystemHandle'.");
		return s.kind === o.kind && joined(s.path) === joined(o.path);
	}
	queryPermission(descriptor = undefined) { return permission(this, 'queryPermission', descriptor, false); }
	async remove(options = undefined) {
		const s = stateOf(this, 'FileSystemHandle', 'remove');
		const o = dict(options, 'FileSystemHandle', 'remove', 'FileSystemRemoveOptions');
		const recursive = !!o.recursive;
		await tick();
		const why = h.opfsRemove(joined(s.path), recursive);
		if (why) throw refused(why, 'FileSystemHandle', 'remove');
	}
	requestPermission(descriptor = undefined) { return permission(this, 'requestPermission', descriptor, true); }
}

// typeOf is the MIME type Chrome gives a file of the private file
// system by the extension of its name, "" for one it does not know.
const types = new Map();
for (const [type, exts] of Object.entries({
	'text/plain': 'txt text', 'text/html': 'html htm shtml shtm ehtml', 'application/json': 'json', 'text/javascript': 'js mjs',
	'text/css': 'css', 'image/png': 'png', 'image/jpeg': 'jpg jpeg jfif pjpeg pjp jpe', 'image/gif': 'gif', 'image/webp': 'webp',
	'image/svg+xml': 'svg svgz', 'application/wasm': 'wasm', 'application/octet-stream': 'bin exe com', 'text/csv': 'csv',
	'text/xml': 'xml xsl xbl xslt', 'application/pdf': 'pdf', 'application/zip': 'zip', 'video/mp4': 'mp4 m4v', 'video/webm': 'webm',
	'audio/mpeg': 'mp3', 'audio/ogg': 'ogg oga opus', 'audio/wav': 'wav', 'audio/webm': 'weba', 'image/x-icon': 'ico',
	'image/avif': 'avif', 'application/x-tar': 'tar', 'application/gzip': 'gz tgz', 'application/xhtml+xml': 'xhtml xht xhtm',
	'multipart/related': 'mhtml mht', 'audio/flac': 'flac', 'audio/x-m4a': 'm4a', 'image/bmp': 'bmp', 'image/tiff': 'tif tiff',
	'image/apng': 'apng', 'video/ogg': 'ogv ogm', 'video/mpeg': 'mpeg mpg mpe', 'message/rfc822': 'eml',
	'application/x-chrome-extension': 'crx', 'application/rss+xml': 'rss', 'application/rdf+xml': 'rdf',
	'application/x-shockwave-flash': 'swf swl', 'text/x-sh': 'sh', 'application/msword': 'doc dot',
	'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet': 'xlsx',
	'application/vnd.openxmlformats-officedocument.presentationml.presentation': 'pptx',
	'application/vnd.openxmlformats-officedocument.wordprocessingml.document': 'docx', 'application/epub+zip': 'epub',
	'application/x-mpegurl': 'm3u8', 'text/vtt': 'vtt', 'text/calendar': 'ics', 'application/font-woff': 'woff',
	'application/pkcs7-mime': 'p7m p7c p7z', 'application/pkcs7-signature': 'p7s', 'application/postscript': 'ps eps ai',
	'application/rtf': 'rtf', 'application/vnd.android.package-archive': 'apk', 'application/vnd.mozilla.xul+xml': 'xul',
	'application/vnd.ms-excel': 'xls', 'application/vnd.ms-powerpoint': 'ppt', 'application/x-x509-ca-cert': 'cer crt',
	'image/x-xbitmap': 'xbm',
})) for (const e of exts.split(' ')) types.set(e, type);
const typeOf = name => {
	const i = name.lastIndexOf('.');
	return i < 0 ? '' : types.get(name.slice(i + 1).toLowerCase()) ?? '';
};

class FileSystemFileHandle extends FileSystemHandle {
	constructor(key) { illegal('FileSystemFileHandle'); }
	async createWritable(options = undefined) {
		const s = stateOf(this, 'FileSystemFileHandle', 'createWritable');
		const o = dict(options, 'FileSystemFileHandle', 'createWritable', 'FileSystemCreateWritableOptions');
		const keep = !!o.keepExistingData;
		const mode = o.mode === undefined ? 'siloed' : oneOf(o.mode, ['exclusive', 'siloed'], 'FileSystemFileHandle', 'createWritable',
			'FileSystemCreateWritableOptions', 'mode', 'FileSystemWritableFileStreamMode');
		await tick();
		const id = h.opfsOpen(joined(s.path), mode, keep);
		if (typeof id === 'string') throw refused(id, 'FileSystemFileHandle', 'createWritable');
		return new FileSystemWritableFileStream(made, id, mode);
	}
	async getFile() {
		const s = stateOf(this, 'FileSystemFileHandle', 'getFile');
		await tick();
		const got = h.opfsFile(joined(s.path));
		if (typeof got === 'string') throw refused(got);
		const name = nameOf(s);
		return new g.File([got[0]], name, { type: typeOf(name), lastModified: got[1] });
	}
	async move(destination, name = undefined) {
		const s = stateOf(this, 'FileSystemFileHandle', 'move');
		needs("'move' on 'FileSystemFileHandle'", 1, arguments.length, true);
		const d = handles.get(destination);
		let dir = s.path.slice(0, -1);
		if (d?.kind === 'directory') {
			dir = d.path;
			name = name === undefined ? nameOf(s) : String(name);
		} else name = String(destination);
		if (!allowed(name)) throw new TypeError("Failed to execute 'move' on 'FileSystemFileHandle'");
		await tick();
		const why = h.opfsMove(joined(s.path), joined(dir), name);
		if (why === 'locked')
			throw noModification('FileSystemFileHandle', 'move', `Failed to move ${nameOf(s)}. A FileSystemHandle cannot be moved while it is locked.`);
		if (why) throw refused(why);
		// A file picked, renamed where it is, keeps its id.
		if (picked(s) && !dir.length) s.name = name;
		else s.path = [...dir, name];
	}
}
api.shape('FileSystemFileHandle', FileSystemFileHandle);

// ── directories ─────────────────────────────────────────────────────────

const asyncIteratorProto = Object.getPrototypeOf(Object.getPrototypeOf(async function* () {}).prototype);
const iteratorProto = Object.create(asyncIteratorProto, {
	next: { configurable: true, enumerable: true, writable: true, value: { async next() {
		const it = iterators.get(this);
		if (it === undefined) throw new TypeError('Illegal invocation');
		if (it.list === undefined) {
			await tick();
			const l = h.opfsList(joined(it.path));
			if (l === undefined) throw notFound();
			it.list = JSON.parse(l);
		}
		if (it.at >= it.list.length) return { value: undefined, done: true };
		const [name, dir] = it.list[it.at++];
		const v = handle(dir ? FileSystemDirectoryHandle : FileSystemFileHandle, [...it.path, name]);
		return { value: it.kind === 'keys' ? name : it.kind === 'values' ? v : [name, v], done: false };
	} }.next },
	[Symbol.toStringTag]: { configurable: true, value: 'FileSystemDirectoryHandle AsyncIterator' },
});
const iterators = new WeakMap();
const iterate = (o, kind) => {
	const it = Object.create(iteratorProto);
	iterators.set(it, { path: stateOf(o, 'FileSystemDirectoryHandle', kind).path, kind, at: 0 });
	return it;
};

// get finds or makes entry name, a directory if dir, in directory o.
async function get(o, op, name, options, dir) {
	const s = stateOf(o, 'FileSystemDirectoryHandle', op);
	name = String(name);
	const opts = dict(options, 'FileSystemDirectoryHandle', op, dir ? 'FileSystemGetDirectoryOptions' : 'FileSystemGetFileOptions');
	const create = !!opts.create;
	if (!allowed(name)) throw new TypeError(fail('FileSystemDirectoryHandle', op) + 'Name is not allowed.');
	await tick();
	const why = h.opfsGet(joined(s.path), name, dir, create);
	if (why) throw refused(why);
	return handle(dir ? FileSystemDirectoryHandle : FileSystemFileHandle, [...s.path, name]);
}

class FileSystemDirectoryHandle extends FileSystemHandle {
	constructor(key) { illegal('FileSystemDirectoryHandle'); }
	getDirectoryHandle(name, options = undefined) {
		if (arguments.length === 0) return Promise.reject(new TypeError(fail('FileSystemDirectoryHandle', 'getDirectoryHandle') + '1 argument required, but only 0 present.'));
		return get(this, 'getDirectoryHandle', name, options, true);
	}
	getFileHandle(name, options = undefined) {
		if (arguments.length === 0) return Promise.reject(new TypeError(fail('FileSystemDirectoryHandle', 'getFileHandle') + '1 argument required, but only 0 present.'));
		return get(this, 'getFileHandle', name, options, false);
	}
	async removeEntry(name, options = undefined) {
		const s = stateOf(this, 'FileSystemDirectoryHandle', 'removeEntry');
		needs("'removeEntry' on 'FileSystemDirectoryHandle'", 1, arguments.length, true);
		name = String(name);
		const recursive = !!dict(options, 'FileSystemDirectoryHandle', 'removeEntry', 'FileSystemRemoveOptions').recursive;
		if (!allowed(name)) throw new TypeError(fail('FileSystemDirectoryHandle', 'removeEntry') + 'Name is not allowed.');
		await tick();
		const why = h.opfsRemove(joined([...s.path, name]), recursive);
		if (why) throw refused(why, 'FileSystemDirectoryHandle', 'removeEntry');
	}
	async resolve(possibleDescendant) {
		const s = stateOf(this, 'FileSystemDirectoryHandle', 'resolve');
		needs("'resolve' on 'FileSystemDirectoryHandle'", 1, arguments.length, true);
		const d = handles.get(possibleDescendant);
		if (d === undefined) throw new TypeError(fail('FileSystemDirectoryHandle', 'resolve') + "parameter 1 is not of type 'FileSystemHandle'.");
		if (d.path.length < s.path.length || s.path.some((n, i) => d.path[i] !== n)) return null;
		return d.path.slice(s.path.length);
	}
	entries() { return iterate(this, 'entries'); }
	keys() { return iterate(this, 'keys'); }
	values() { return iterate(this, 'values'); }
}
FileSystemDirectoryHandle.prototype[Symbol.asyncIterator] = FileSystemDirectoryHandle.prototype.entries;

// ── writable streams ────────────────────────────────────────────────────

const writeFail = 'FileSystemWritableFileStream';
// bytesOf is the bytes of data a write writes.
async function bytesOf(data) {
	if (data instanceof g.Blob) return new Uint8Array(await data.arrayBuffer());
	if (data instanceof ArrayBuffer) return new Uint8Array(data.slice(0));
	if (ArrayBuffer.isView(data)) return new Uint8Array(data.buffer.slice(data.byteOffset, data.byteOffset + data.byteLength));
	return new g.TextEncoder().encode(String(data));
}
// command is chunk, what a writable stream's write takes, as a command.
function command(chunk) {
	const pre = fail(writeFail, 'write');
	if (chunk === undefined || chunk === null) throw new TypeError(pre + "The provided value is not of type 'WriteParams'.");
	if (typeof chunk !== 'object' && typeof chunk !== 'function' || chunk instanceof g.Blob || chunk instanceof ArrayBuffer || ArrayBuffer.isView(chunk))
		return { type: 'write', data: chunk };
	const { data, position, size, type } = chunk;
	if (type === undefined) throw new TypeError(pre + "Failed to read the 'type' property from 'WriteParams': Required member is undefined.");
	const t = oneOf(type, ['write', 'seek', 'truncate'], writeFail, 'write', 'WriteParams', 'type', 'WriteCommandType');
	const invalid = what => new DOMException(`${pre}Invalid params passed. ${what}`, 'SyntaxError');
	const pos = position === undefined || position === null ? null : unsigned(position);
	switch (t) {
	case 'write':
		if (data === undefined) throw invalid('write requires a data argument');
		if (data === null) throw new TypeError(`${pre}Invalid params passed. write requires a non-null data`);
		return { type: t, data, position: pos };
	case 'seek':
		if (pos === null) throw invalid('seek requires a position argument');
		return { type: t, position: pos };
	default:
		if (size === undefined || size === null) throw invalid('truncate requires a size argument');
		return { type: t, size: unsigned(size) };
	}
}
const quota = (iface, op) => new DOMException(fail(iface, op) + 'No space available for this operation', 'QuotaExceededError');

class FileSystemWritableFileStream extends g.WritableStream {
	#mode;
	constructor(key, id, mode) {
		if (key !== made) illegal('FileSystemWritableFileStream');
		let open = true;
		const close = commit => {
			if (open) h.opfsClose(id, commit);
			open = false;
		};
		super({
			async write(chunk) {
				try {
					const c = command(chunk);
					if (c.type === 'seek') return h.opfsSeek(id, c.position);
					if (c.type === 'truncate') {
						if (h.opfsTruncate(id, c.size) === 'quota') throw quota(writeFail, 'write');
						return;
					}
					const b = await bytesOf(c.data);
					if (h.opfsWrite(id, b, c.position ?? -1) === 'quota') throw quota(writeFail, 'write');
				} catch (e) {
					close(false);
					throw e;
				}
			},
			close() { close(true); },
			abort() { close(false); },
		});
		this.#mode = mode;
	}
	seek(position) {
		needs("'seek' on 'FileSystemWritableFileStream'", 1, arguments.length, true);
		return this.write({ type: 'seek', position });
	}
	truncate(size) {
		needs("'truncate' on 'FileSystemWritableFileStream'", 1, arguments.length, true);
		return this.write({ type: 'truncate', size });
	}
	write(data) {
		needs("'write' on 'FileSystemWritableFileStream'", 1, arguments.length, true);
		const w = this.getWriter();
		try {
			return w.write(data);
		} finally {
			w.releaseLock();
		}
	}
	get mode() { return this.#mode; }
}

const exported = { StorageManager, FileSystemHandle, FileSystemFileHandle, FileSystemDirectoryHandle, FileSystemWritableFileStream, manager: new StorageManager(made) };

// ── access handles ──────────────────────────────────────────────────────

// A dedicated worker's file handles open access handles, which read and
// write their files in place.
if (worker) {
	const syncFail = 'FileSystemSyncAccessHandle';
	const syncs = new WeakMap();
	const open = (o, op, closed = 'The file was already closed') => {
		const s = syncs.get(o);
		if (s === undefined) throw new TypeError(fail(syncFail, op) + 'Illegal invocation');
		if (s.closed) throw new DOMException(fail(syncFail, op) + closed, 'InvalidStateError');
		return s;
	};
	const writable = (s, op) => {
		if (s.mode === 'read-only') throw noModification(syncFail, op, "Cannot write to access handle in 'read-only' mode");
	};
	const buffer = (v, op) => {
		if (v instanceof ArrayBuffer || typeof SharedArrayBuffer === 'function' && v instanceof SharedArrayBuffer) return new Uint8Array(v);
		if (ArrayBuffer.isView(v)) return new Uint8Array(v.buffer, v.byteOffset, v.byteLength);
		throw new TypeError(fail(syncFail, op) + "The provided value is not of type '([AllowShared] ArrayBuffer or [AllowShared] ArrayBufferView)'.");
	};
	const at = (s, options, op) => {
		const o = dict(options, syncFail, op, 'FileSystemReadWriteOptions');
		return o.at === undefined ? s.cursor : offset(o.at, syncFail, op, 'FileSystemReadWriteOptions', 'at');
	};
	class FileSystemSyncAccessHandle {
		constructor(key, id, mode) {
			if (key !== made) illegal('FileSystemSyncAccessHandle');
			syncs.set(this, { id, mode, closed: false, cursor: 0 });
		}
		close() {
			const s = syncs.get(this);
			if (s === undefined) throw new TypeError(fail(syncFail, 'close') + 'Illegal invocation');
			if (!s.closed) h.opfsClose(s.id, false);
			s.closed = true;
		}
		flush() { writable(open(this, 'flush'), 'flush'); }
		getSize() { return h.opfsSize(open(this, 'getSize').id); }
		read(buf, options = undefined) {
			needs("'read' on 'FileSystemSyncAccessHandle'", 1, arguments.length, true);
			const b = buffer(buf, 'read');
			const s = syncs.get(this);
			const from = s === undefined ? 0 : at(s, options, 'read');
			open(this, 'read', 'The access handle was already closed');
			const got = new Uint8Array(h.opfsRead(s.id, from, b.length));
			b.set(got);
			s.cursor = from + got.length;
			return got.length;
		}
		truncate(newSize) {
			needs("'truncate' on 'FileSystemSyncAccessHandle'", 1, arguments.length, true);
			const size = offset(newSize, syncFail, 'truncate');
			const s = open(this, 'truncate');
			writable(s, 'truncate');
			if (h.opfsTruncate(s.id, size) === 'quota') throw quota(syncFail, 'truncate');
			s.cursor = Math.min(s.cursor, size);
		}
		write(buf, options = undefined) {
			needs("'write' on 'FileSystemSyncAccessHandle'", 1, arguments.length, true);
			const b = buffer(buf, 'write');
			const s = syncs.get(this);
			const from = s === undefined ? 0 : at(s, options, 'write');
			open(this, 'write', 'The access handle was already closed');
			writable(s, 'write');
			const n = h.opfsWrite(s.id, b.slice(), from);
			if (n === 'quota') throw quota(syncFail, 'write');
			s.cursor = from + n;
			return n;
		}
		get mode() {
			const s = syncs.get(this);
			if (s === undefined) throw new TypeError('Illegal invocation');
			return s.mode;
		}
	}
	Object.defineProperty(FileSystemFileHandle.prototype, 'createSyncAccessHandle', { configurable: true, enumerable: true, writable: true, value: { async createSyncAccessHandle(options = undefined) {
		const s = stateOf(this, 'FileSystemFileHandle', 'createSyncAccessHandle');
		const o = dict(options, 'FileSystemFileHandle', 'createSyncAccessHandle', 'FileSystemCreateSyncAccessHandleOptions');
		const mode = o.mode === undefined ? 'readwrite' : oneOf(o.mode, ['readwrite', 'read-only', 'readwrite-unsafe'], 'FileSystemFileHandle',
			'createSyncAccessHandle', 'FileSystemCreateSyncAccessHandleOptions', 'mode', 'FileSystemSyncAccessHandleMode');
		await tick();
		const id = h.opfsOpen(joined(s.path), mode, false);
		if (id === 'locked')
			throw noModification('FileSystemFileHandle', 'createSyncAccessHandle', 'Access Handles cannot be created if there is another open Access Handle or Writable stream associated with the same file.');
		if (typeof id === 'string') throw refused(id);
		return new FileSystemSyncAccessHandle(made, id, mode);
	} }.createSyncAccessHandle });
	exported.FileSystemSyncAccessHandle = FileSystemSyncAccessHandle;
}

// ── navigator.webkitTemporaryStorage ────────────────────────────────────

// The deprecated quota of navigator.webkitTemporaryStorage and
// webkitPersistentStorage, one object, as Chrome has it: the origin's
// usage and quota, which it grants as much of as is asked.
const callback = (v, op, i, optional) => {
	if (typeof v === 'function' || optional && v === undefined) return v;
	throw new TypeError(`${fail('DeprecatedStorageQuota', op)}parameter ${i} is not of type 'Function'.`);
};
const quotaProto = Object.create(Object.prototype);
Object.defineProperties(quotaProto, {
	queryUsageAndQuota: { configurable: true, enumerable: true, writable: true, value: { queryUsageAndQuota(usageCallback, errorCallback = undefined) {
		needs("'queryUsageAndQuota' on 'DeprecatedStorageQuota'", 1, arguments.length, true);
		callback(usageCallback, 'queryUsageAndQuota', 1);
		callback(errorCallback, 'queryUsageAndQuota', 2, true);
		setTimer(() => {
			const e = h.storageEstimate();
			const { usage, quota } = e === undefined ? { usage: 0, quota: 0 } : JSON.parse(e);
			usageCallback(usage, quota);
		}, 0, [], false);
	} }.queryUsageAndQuota },
	requestQuota: { configurable: true, enumerable: true, writable: true, value: { requestQuota(newQuotaInBytes, quotaCallback = undefined, errorCallback = undefined) {
		needs("'requestQuota' on 'DeprecatedStorageQuota'", 1, arguments.length, true);
		callback(quotaCallback, 'requestQuota', 2, true);
		callback(errorCallback, 'requestQuota', 3, true);
		const asked = unsigned(newQuotaInBytes);
		if (quotaCallback) setTimer(() => quotaCallback(Math.min(asked, h.storageQuota())), 0, [], false);
	} }.requestQuota },
	[Symbol.toStringTag]: { configurable: true, value: 'DeprecatedStorageQuota' },
});
exported.deprecatedQuota = Object.create(quotaProto);

shared.serializable(o => {
	const s = handles.get(o);
	return s && [s.kind === 'directory' ? 'FileSystemDirectoryHandle' : 'FileSystemFileHandle', [[...s.path], s.name]];
}, {
	FileSystemFileHandle: ([path, name]) => handle(FileSystemFileHandle, path, name),
	FileSystemDirectoryHandle: ([path, name]) => handle(FileSystemDirectoryHandle, path, name),
});

// ── pickers ─────────────────────────────────────────────────────────────

// pick shows the picker op names, showOpenFilePicker, showSaveFilePicker
// or showDirectoryPicker, for options, as Chrome 143's
// GlobalFileSystemAccess takes them, and is the handles of what the user
// picked.
const httpToken = /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/;
const wellKnown = ['desktop', 'documents', 'downloads', 'music', 'pictures', 'videos'];
exported.pick = async (op, options) => {
	const pre = fail('Window', op);
	const kind = op === 'showSaveFilePicker' ? 'save' : op === 'showDirectoryPicker' ? 'directory' : 'open';
	const type = kind === 'save' ? 'SaveFilePickerOptions' : kind === 'directory' ? 'DirectoryPickerOptions' : 'OpenFilePickerOptions';
	if (options !== undefined && options !== null && typeof options !== 'object' && typeof options !== 'function')
		throw new TypeError(`${pre}The provided value is not of type '${type}'.`);
	const o = options ?? {};
	const base = kind === 'directory' ? 'DirectoryPickerOptions' : 'FilePickerOptions';
	const member = (key, of = base) => `${pre}Failed to read the '${key}' property from '${of}': `;
	const req = { kind, types: [] };
	if (kind !== 'directory') req.noAllFiles = !!o.excludeAcceptAllOption;
	const id = o.id === undefined ? undefined : String(o.id);
	let startIn;
	if (o.startIn !== undefined) {
		const sh = handles.get(o.startIn);
		if (sh) startIn = sh;
		else {
			const v = String(o.startIn);
			if (!wellKnown.includes(v)) throw new TypeError(`${member('startIn')}The provided value '${v}' is not a valid enum value of type WellKnownDirectory.`);
			startIn = v;
		}
	}
	let types = [];
	if (kind !== 'directory' && o.types !== undefined) {
		const t = o.types;
		if (t === null || typeof t !== 'object' && typeof t !== 'function' || typeof t[Symbol.iterator] !== 'function')
			throw new TypeError(`${member('types')}The provided value cannot be converted to a sequence.`);
		for (const e of t) {
			if (e !== undefined && e !== null && typeof e !== 'object' && typeof e !== 'function')
				throw new TypeError(`${member('types')}The provided value is not of type 'FilePickerAcceptType'.`);
			const accept = e?.accept;
			let record;
			if (accept !== undefined) {
				if (accept === null || typeof accept !== 'object' && typeof accept !== 'function')
					throw new TypeError(`${member('types')}Failed to read the 'accept' property from 'FilePickerAcceptType': Only objects can be converted to record<K,V> types`);
				record = Object.keys(accept).map(k => {
					const v = accept[k];
					return [k, v !== null && typeof v === 'object' && typeof v[Symbol.iterator] === 'function' ? [...v].map(String) : String(v)];
				});
			}
			types.push({ description: e?.description === undefined ? '' : String(e.description), record });
		}
	}
	if (kind === 'open') req.multiple = !!o.multiple;
	if (kind === 'save') req.name = o.suggestedName === undefined || o.suggestedName === null ? '' : String(o.suggestedName);
	if (kind === 'directory')
		req.write = (o.mode === undefined ? 'read' : oneOf(o.mode, ['read', 'readwrite'], 'Window', op, 'DirectoryPickerOptions', 'mode', 'FileSystemPermissionMode')) === 'readwrite';
	for (const t of types) {
		if (!t.record) continue;
		const accept = [];
		for (const [k, v] of t.record) {
			const m = k.replace(/^[ \t\n\r]+|[ \t\n\r]+$/g, '');
			const parts = m.split('/');
			if (!m || parts.length !== 2 || !httpToken.test(parts[0]) || !httpToken.test(parts[1])) throw new TypeError(`${pre}Invalid type: ${k}`);
			accept.push(m);
			for (const ext of typeof v === 'string' ? [v] : v) {
				if (!ext.startsWith('.')) throw new TypeError(`${pre}Extension '${ext}' must start with '.'.`);
				if (!/^[A-Za-z0-9+.]*$/.test(ext)) throw new TypeError(`${pre}Extension '${ext}' contains invalid characters.`);
				if (ext.endsWith('.')) throw new TypeError(`${pre}Extension '${ext}' must not end with '.'.`);
				if (ext.length > 16) throw new TypeError(`${pre}Extension '${ext}' cannot be longer than 16 characters.`);
				accept.push(ext);
			}
		}
		req.types.push({ Description: t.description, Accept: accept });
	}
	if (req.noAllFiles && !req.types.length) throw new TypeError(`${pre}Need at least one accepted type`);
	if (id !== undefined) {
		if (!/^[A-Za-z0-9_-]*$/.test(id)) throw new TypeError(`${pre}ID '${id}' contains invalid characters.`);
		if (id.length > 32) throw new TypeError(`${pre}ID '${id}' cannot be longer than 32 characters.`);
		req.id = id;
	}
	if (typeof startIn === 'string') req.startIn = startIn;
	else if (startIn) req.handle = joined(startIn.path);
	if (g.origin === 'null')
		throw new DOMException(pre + (sandboxed ? "Sandboxed documents aren't allowed to show a file picker." : "This document isn't allowed to show a file picker."), 'SecurityError');
	if (h.fsCrossOrigin()) throw new DOMException(`${pre}Cross origin sub frames aren't allowed to show a file picker.`, 'SecurityError');
	if (!h.activation()[1]) throw new DOMException(`${pre}Must be handling a user gesture to show a file picker.`, 'SecurityError');
	// The browser is asked after, which takes the activation.
	await tick();
	const got = await new Promise(resolve => h.fsPick(JSON.stringify({ Kind: kind, Multiple: !!req.multiple, Write: !!req.write, Types: req.types,
		NoAllFiles: !!req.noAllFiles, Name: req.name ?? '', ID: req.id ?? '', StartIn: req.startIn ?? '', Handle: req.handle ?? '' }), resolve));
	switch (got) {
	case 'abort': throw new DOMException(`${pre}The user aborted a request.`, 'AbortError');
	case 'intercepted': throw new DOMException(`${pre}Intercepted by Page.setInterceptFileChooserDialog().`, 'AbortError');
	case 'activation': throw new DOMException(`${pre}User activation is required to show a file picker.`, 'NotAllowedError');
	case 'active': throw new DOMException(`${pre}File picker already active.`, 'NotAllowedError');
	case 'failed': throw new DOMException(`${pre}Failed to create or truncate file`, 'AbortError');
	}
	const made = JSON.parse(got).map(([id, name, dir]) => handle(dir ? FileSystemDirectoryHandle : FileSystemFileHandle, ['\0' + id], name));
	return kind === 'open' ? made : made[0];
};

return exported;
})
