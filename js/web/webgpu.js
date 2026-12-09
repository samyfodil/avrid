// navigator.gpu, the WebGPU device and its objects, drawing through
// package gpu. Commands are recorded here and run on the Go side as the
// queue submits them.
(function (h, g, api, shared) {
'use strict';
const token = Symbol();

function flags(name, o) {
	const c = class { constructor() { api.illegal(name); } };
	Object.defineProperty(c, 'name', { value: name });
	for (const [k, v] of Object.entries(o)) Object.defineProperty(c, k, { enumerable: true, value: v });
	return c;
}
const GPUBufferUsage = flags('GPUBufferUsage', { MAP_READ: 1, MAP_WRITE: 2, COPY_SRC: 4, COPY_DST: 8, INDEX: 16, VERTEX: 32,
	UNIFORM: 64, STORAGE: 128, INDIRECT: 256, QUERY_RESOLVE: 512 });
const GPUTextureUsage = flags('GPUTextureUsage', { COPY_SRC: 1, COPY_DST: 2, TEXTURE_BINDING: 4, STORAGE_BINDING: 8,
	RENDER_ATTACHMENT: 16 });
const GPUShaderStage = flags('GPUShaderStage', { VERTEX: 1, FRAGMENT: 2, COMPUTE: 4 });
const GPUMapMode = flags('GPUMapMode', { READ: 1, WRITE: 2 });
const GPUColorWrite = flags('GPUColorWrite', { RED: 1, GREEN: 2, BLUE: 4, ALPHA: 8, ALL: 15 });

// st is the state of each object here: for a GPU object its number on the
// Go side, label and device, and what its interface keeps.
const st = new WeakMap();
const init = (o, t, s) => {
	if (t !== token) api.illegal(api.interfaceOf(o.constructor));
	st.set(o, s);
};

// label gives interface C the label of GPUObjectBase.
function label(C) {
	Object.defineProperty(C.prototype, 'label', api.accessors({
		get label() { return st.get(this).label; }, set label(v) { st.get(this).label = String(v); } }));
	return C;
}
// object is a GPU object's interface with no members but its label.
const object = name => label({ [name]: class { constructor(t, s) { init(this, t, s); } } }[name]);
const idOf = o => (o == null ? 0 : st.get(o)?.id ?? 0);
// create makes a GPU object of interface C on device dev.
const create = (dev, C, id, name, more) => new C(token, { id, label: name === undefined ? '' : String(name), dev, ...more });

class GPUError {
	#message;
	constructor(message) {
		if (api.below(GPUError, new.target) === 'GPUError') api.illegal('GPUError');
		this.#message = String(message);
	}
	get message() { return this.#message; }
}
class GPUValidationError extends GPUError { constructor(...args) { api.needs('GPUValidationError', 1, arguments.length); super(...args); } }
class GPUOutOfMemoryError extends GPUError { constructor(...args) { api.needs('GPUOutOfMemoryError', 1, arguments.length); super(...args); } }
class GPUInternalError extends GPUError { constructor(...args) { api.needs('GPUInternalError', 1, arguments.length); super(...args); } }
class GPUUncapturedErrorEvent extends api.Event {
	#error;
	constructor(type, init) {
		api.needs('GPUUncapturedErrorEvent', 2, arguments.length);
		super(type, init);
		this.#error = init?.error;
	}
	get error() { return this.#error; }
}
class GPUDeviceLostInfo {
	constructor(t, reason, message) { init(this, t, { reason, message }); }
	get reason() { return st.get(this).reason; }
	get message() { return st.get(this).message; }
}
class GPUCompilationMessage {
	constructor(t, message) { init(this, t, { message }); }
	get message() { return st.get(this).message; }
	get type() { return 'error'; }
	get lineNum() { return 0; }
	get linePos() { return 0; }
	get offset() { return 0; }
	get length() { return 0; }
}
class GPUCompilationInfo {
	constructor(t, messages) { init(this, t, { messages: Object.freeze(messages) }); }
	get messages() { return st.get(this).messages; }
}

const limits = {
	maxTextureDimension1D: 8192, maxTextureDimension2D: 8192, maxTextureDimension3D: 2048, maxTextureArrayLayers: 256,
	maxBindGroups: 4, maxBindGroupsPlusVertexBuffers: 24, maxBindingsPerBindGroup: 1000,
	maxDynamicUniformBuffersPerPipelineLayout: 8, maxDynamicStorageBuffersPerPipelineLayout: 4,
	maxSampledTexturesPerShaderStage: 16, maxSamplersPerShaderStage: 16, maxStorageBuffersPerShaderStage: 8,
	maxStorageTexturesPerShaderStage: 4, maxUniformBuffersPerShaderStage: 12, maxUniformBufferBindingSize: 65536,
	maxStorageBufferBindingSize: 134217728, minUniformBufferOffsetAlignment: 256, minStorageBufferOffsetAlignment: 256,
	maxVertexBuffers: 8, maxBufferSize: 268435456, maxVertexAttributes: 16, maxVertexBufferArrayStride: 2048,
	maxInterStageShaderVariables: 16, maxColorAttachments: 8, maxColorAttachmentBytesPerSample: 32,
	maxComputeWorkgroupStorageSize: 16384, maxComputeInvocationsPerWorkgroup: 256, maxComputeWorkgroupSizeX: 256,
	maxComputeWorkgroupSizeY: 256, maxComputeWorkgroupSizeZ: 64, maxComputeWorkgroupsPerDimension: 65535,
};
class GPUSupportedLimits {
	constructor(t) { init(this, t, {}); }
}
for (const [k, v] of Object.entries(limits))
	Object.defineProperty(GPUSupportedLimits.prototype, k, api.accessors({ get [k]() { return v; } }));

// setlike is a read-only setlike interface over the strings it is made
// with.
function setlike(name) {
	const c = { [name]: class {
		constructor(t, items) { init(this, t, { set: new Set(items) }); }
		get size() { return st.get(this).set.size; }
		entries() { return st.get(this).set.entries(); }
		forEach(f, self) {
			if (typeof f !== 'function') throw new TypeError(`Failed to execute 'forEach' on '${name}': The callback provided as parameter 1 is not a function.`);
			for (const v of st.get(this).set) f.call(self, v, v, this);
		}
		has(v) { return st.get(this).set.has(String(v)); }
		keys() { return st.get(this).set.values(); }
		values() { return st.get(this).set.values(); }
	} }[name];
	Object.defineProperty(c.prototype, 'keys', { value: c.prototype.values });
	Object.defineProperty(c.prototype, Symbol.iterator, { configurable: true, writable: true, value: c.prototype.values });
	return c;
}
const GPUSupportedFeatures = setlike('GPUSupportedFeatures');
const WGSLLanguageFeatures = setlike('WGSLLanguageFeatures');

class GPUAdapterInfo {
	constructor(t, name) {
		const nvidia = /nvidia/i.test(name), intel = /intel/i.test(name), amd = /amd|radeon/i.test(name);
		init(this, t, { vendor: nvidia ? 'nvidia' : intel ? 'intel' : amd ? 'amd' : '', fallback: /software|cpu/i.test(name) });
	}
	get vendor() { return st.get(this).vendor; }
	get architecture() { return ''; }
	get device() { return ''; }
	get description() { return ''; }
	get subgroupMinSize() { return 4; }
	get subgroupMaxSize() { return 128; }
	get isFallbackAdapter() { return st.get(this).fallback; }
}

// deviceError tells device dev of a validation error with message, as
// WebGPU reports one: to its innermost error scope, else as an
// uncapturederror event.
function deviceError(dev, message) {
	const s = st.get(dev), e = new GPUValidationError(message);
	const scope = s.scopes.at(-1);
	if (scope) {
		scope.error ??= e;
		return;
	}
	const ev = new GPUUncapturedErrorEvent('uncapturederror', { error: e, cancelable: true });
	if (dev.dispatchEvent(ev) && s.warned++ < 32) console.warn(message);
}

// call runs op on the Go side, a GPU error the device is told of.
function call(device, op, ...a) {
	const r = h.gpu(op, ...a);
	if (typeof r === 'string') {
		if (device) deviceError(device, r);
		return 0;
	}
	return r;
}

const GPUShaderModule = object('GPUShaderModule');
GPUShaderModule.prototype.getCompilationInfo = async function () {
	const e = st.get(this).error;
	return new GPUCompilationInfo(token, e ? [new GPUCompilationMessage(token, e)] : []);
};
const GPUBindGroupLayout = object('GPUBindGroupLayout');
const GPUPipelineLayout = object('GPUPipelineLayout');
const GPUBindGroup = object('GPUBindGroup');
const GPUSampler = object('GPUSampler');
const GPUTextureView = object('GPUTextureView');
const GPUCommandBuffer = object('GPUCommandBuffer');
const GPURenderPipeline = object('GPURenderPipeline');
GPURenderPipeline.prototype.getBindGroupLayout = function (i) {
	const s = st.get(this);
	return create(s.dev, GPUBindGroupLayout, call(s.dev, 'getBindGroupLayout', s.id, i >>> 0));
};
const GPUComputePipeline = object('GPUComputePipeline');

class GPUBuffer {
	constructor(t, s) { init(this, t, s); }
	get size() { return st.get(this).size; }
	get usage() { return st.get(this).usage; }
	get mapState() { return st.get(this).state; }
	destroy() {
		const s = st.get(this);
		if (s.destroyed) return;
		s.destroyed = true;
		h.gpu('release', s.id);
	}
	getMappedRange(offset = 0, size) {
		const s = st.get(this);
		if (s.state !== 'mapped') throw new g.DOMException('Buffer is not mapped', 'OperationError');
		size ??= s.base + s.data.length - offset;
		const ab = s.data.buffer.slice(offset - s.base, offset - s.base + size);
		s.ranges.push([offset, ab]);
		return ab;
	}
	async mapAsync(mode, offset = 0, size) {
		const s = st.get(this);
		if (s.state !== 'unmapped') throw new g.DOMException('Buffer is already mapped or pending', 'OperationError');
		size ??= s.size - offset;
		s.state = 'pending';
		s.mode = mode;
		s.base = offset;
		if (mode & GPUMapMode.READ) {
			const r = h.gpu('readBuffer', s.id, offset, size);
			if (typeof r === 'string') {
				s.state = 'unmapped';
				throw new g.DOMException(r, 'OperationError');
			}
			s.data = new Uint8Array(r);
		} else {
			s.data = new Uint8Array(size);
		}
		s.ranges = [];
		s.state = 'mapped';
	}
	unmap() {
		const s = st.get(this);
		if (s.state !== 'mapped') {
			s.state = 'unmapped';
			return;
		}
		if (s.mode & GPUMapMode.WRITE || s.mode === 0) {
			for (const [off, ab] of s.ranges) call(s.dev, 'writeBuffer', s.id, off, ab);
		}
		for (const [, ab] of s.ranges) {
			try { structuredClone(ab, { transfer: [ab] }); } catch {}
		}
		s.state = 'unmapped';
		s.data = s.ranges = null;
	}
}
label(GPUBuffer);

class GPUTexture {
	constructor(t, s) { init(this, t, s); }
	get width() { return st.get(this).size[0]; }
	get height() { return st.get(this).size[1]; }
	get depthOrArrayLayers() { return st.get(this).size[2]; }
	get mipLevelCount() { return st.get(this).mipLevelCount; }
	get sampleCount() { return st.get(this).sampleCount; }
	get dimension() { return st.get(this).dimension; }
	get format() { return st.get(this).format; }
	get usage() { return st.get(this).usage; }
	createView(desc) {
		const s = st.get(this);
		return create(s.dev, GPUTextureView, call(s.dev, 'view', s.id), desc?.label);
	}
	destroy() {
		const s = st.get(this);
		if (s.destroyed || s.canvas) return;
		s.destroyed = true;
		h.gpu('release', s.id);
	}
}
label(GPUTexture);

function extent(e) {
	if (e == null) return [1, 1, 1];
	if (Symbol.iterator in Object(e)) {
		const a = [...e];
		return [a[0] >>> 0, (a[1] ?? 1) >>> 0, (a[2] ?? 1) >>> 0];
	}
	return [e.width >>> 0, (e.height ?? 1) >>> 0, (e.depthOrArrayLayers ?? 1) >>> 0];
}
function origin(o) {
	if (o == null) return [0, 0, 0];
	if (Symbol.iterator in Object(o)) {
		const a = [...o];
		return [(a[0] ?? 0) >>> 0, (a[1] ?? 0) >>> 0, (a[2] ?? 0) >>> 0];
	}
	return [(o.x ?? 0) >>> 0, (o.y ?? 0) >>> 0, (o.z ?? 0) >>> 0];
}
function color(c) {
	if (c == null) return [0, 0, 0, 0];
	if (Symbol.iterator in Object(c)) return [...c].map(Number);
	return [+c.r, +c.g, +c.b, +c.a];
}
// ids is d's JSON, the GPU objects in it as their numbers.
const ids = d => JSON.stringify(d, (k, v) => (v && typeof v === 'object' && st.get(v)?.id !== undefined ? st.get(v).id : v));
const bytes = d => (ArrayBuffer.isView(d) ? new Uint8Array(d.buffer, d.byteOffset, d.byteLength) : new Uint8Array(d));

// passCmds are the commands render pass encoder e records.
const passCmds = e => st.get(e).pass.cmds;
class GPURenderPassEncoder {
	constructor(t, s) { init(this, t, s); }
	draw(n, inst = 1, first = 0, firstInst = 0) { passCmds(this).push(['draw', n >>> 0, inst >>> 0, first >>> 0, firstInst >>> 0]); }
	drawIndexed(n, inst = 1, first = 0, base = 0, firstInst = 0) {
		passCmds(this).push(['drawIndexed', n >>> 0, inst >>> 0, first >>> 0, base | 0, firstInst >>> 0]);
	}
	end() {}
	insertDebugMarker() {}
	popDebugGroup() {}
	pushDebugGroup() {}
	setBindGroup(i, bg, offsets) { passCmds(this).push(['setBindGroup', i >>> 0, idOf(bg), offsets ? [...offsets] : []]); }
	setBlendConstant(c) { passCmds(this).push(['setBlendConstant', ...color(c)]); }
	setIndexBuffer(b, format, offset = 0) { passCmds(this).push(['setIndexBuffer', idOf(b), String(format), +offset]); }
	setPipeline(p) { passCmds(this).push(['setPipeline', idOf(p)]); }
	setScissorRect(x, y, w, hgt) { passCmds(this).push(['setScissorRect', x >>> 0, y >>> 0, w >>> 0, hgt >>> 0]); }
	setStencilReference(r) { passCmds(this).push(['setStencilReference', r >>> 0]); }
	setVertexBuffer(slot, b, offset = 0) { passCmds(this).push(['setVertexBuffer', slot >>> 0, idOf(b), +offset]); }
	setViewport(x, y, w, hgt, min, max) { passCmds(this).push(['setViewport', +x, +y, +w, +hgt, +min, +max]); }
}
label(GPURenderPassEncoder);

class GPUCommandEncoder {
	constructor(t, s) { init(this, t, s); }
	beginComputePass() {
		deviceError(st.get(this).dev, 'webgpu: compute passes are not supported yet');
		const noop = () => {};
		return { setPipeline: noop, setBindGroup: noop, dispatchWorkgroups: noop, dispatchWorkgroupsIndirect: noop, end: noop,
			pushDebugGroup: noop, popDebugGroup: noop, insertDebugMarker: noop };
	}
	beginRenderPass(d) {
		const s = st.get(this);
		const p = {
			op: 'pass',
			color: [...(d.colorAttachments ?? [])].map(a => a && {
				view: idOf(a.view), resolveTarget: idOf(a.resolveTarget), clearValue: color(a.clearValue),
				loadOp: a.loadOp, storeOp: a.storeOp,
			}),
			cmds: [],
		};
		const ds = d.depthStencilAttachment;
		if (ds) {
			p.depth = { view: idOf(ds.view), depthClearValue: +(ds.depthClearValue ?? 0), depthLoadOp: ds.depthLoadOp ?? '',
				depthStoreOp: ds.depthStoreOp ?? '', stencilClearValue: (ds.stencilClearValue ?? 0) >>> 0,
				stencilLoadOp: ds.stencilLoadOp ?? '', stencilStoreOp: ds.stencilStoreOp ?? '', depthReadOnly: !!ds.depthReadOnly };
		}
		s.cmds.push(p);
		return create(s.dev, GPURenderPassEncoder, 0, d.label, { pass: p });
	}
	clearBuffer(b, offset = 0, size) {
		st.get(this).cmds.push({ op: 'clearBuffer', args: [idOf(b), +offset, +(size ?? b.size - offset)] });
	}
	copyBufferToBuffer(src, so, dst, d, size) {
		if (typeof so === 'object') [so, dst, d, size] = [0, so, 0, dst];
		st.get(this).cmds.push({ op: 'copyBufferToBuffer', args: [idOf(src), +so, idOf(dst), +d, +(size ?? src.size - so)] });
	}
	copyBufferToTexture() { deviceError(st.get(this).dev, 'webgpu: copyBufferToTexture is not supported yet'); }
	copyTextureToBuffer() { deviceError(st.get(this).dev, 'webgpu: copyTextureToBuffer is not supported yet'); }
	copyTextureToTexture() { deviceError(st.get(this).dev, 'webgpu: copyTextureToTexture is not supported yet'); }
	finish(d) {
		const s = st.get(this);
		return create(s.dev, GPUCommandBuffer, 0, d?.label, { json: JSON.stringify(s.cmds) });
	}
	insertDebugMarker() {}
	popDebugGroup() {}
	pushDebugGroup() {}
}
label(GPUCommandEncoder);

class GPUQueue {
	constructor(t, s) { init(this, t, s); }
	copyExternalImageToTexture() { deviceError(st.get(this).dev, 'webgpu: copyExternalImageToTexture is not supported yet'); }
	onSubmittedWorkDone() { return Promise.resolve(); }
	submit(buffers) {
		const js = [...buffers].map(b => st.get(b)?.json).filter(Boolean);
		if (js.length) call(st.get(this).dev, 'submit', ...js);
	}
	writeBuffer(b, offset, data, dataOffset = 0, size) {
		const unit = ArrayBuffer.isView(data) ? data.BYTES_PER_ELEMENT ?? 1 : 1;
		const start = dataOffset * unit, u8 = bytes(data);
		call(st.get(this).dev, 'writeBuffer', idOf(b), +offset, u8.slice(start, size === undefined ? u8.length : start + size * unit));
	}
	writeTexture(dst, data, layout, size) {
		const e = extent(size);
		call(st.get(this).dev, 'writeTexture', idOf(dst.texture), (dst.mipLevel ?? 0) >>> 0, ...origin(dst.origin), bytes(data).slice(),
			+(layout.offset ?? 0), (layout.bytesPerRow ?? 0) >>> 0, (layout.rowsPerImage ?? e[1]) >>> 0, ...e);
	}
}
label(GPUQueue);

class GPUDevice extends api.EventTarget {
	constructor(t, s) {
		super();
		init(this, t, s);
	}
	get features() { return st.get(this).features; }
	get limits() { return st.get(this).limits; }
	get adapterInfo() { return st.get(this).info; }
	get lost() { return st.get(this).lost; }
	get queue() { return st.get(this).queue; }
	get onuncapturederror() { return st.get(this).onerror ?? null; }
	set onuncapturederror(f) {
		const s = st.get(this);
		if (s.onerror) this.removeEventListener('uncapturederror', s.onerror);
		s.onerror = typeof f === 'function' ? f : null;
		if (s.onerror) this.addEventListener('uncapturederror', s.onerror);
	}
	createBindGroup(d) {
		const entries = [...d.entries].map(e => {
			const r = e.resource;
			if (r instanceof GPUSampler) return { binding: e.binding, sampler: idOf(r) };
			if (r instanceof GPUTextureView) return { binding: e.binding, view: idOf(r) };
			if (r instanceof GPUBuffer) return { binding: e.binding, buffer: idOf(r) };
			return { binding: e.binding, buffer: idOf(r.buffer), offset: r.offset ?? 0, size: r.size ?? 0 };
		});
		return create(this, GPUBindGroup, call(this, 'bindGroup', JSON.stringify({ layout: idOf(d.layout), entries })), d.label);
	}
	createBindGroupLayout(d) {
		return create(this, GPUBindGroupLayout, call(this, 'bindGroupLayout', ids({ entries: [...d.entries] })), d.label);
	}
	createBuffer(d) {
		const size = +d.size, usage = d.usage >>> 0;
		const s = { size, usage, state: 'unmapped' };
		if (d.mappedAtCreation) Object.assign(s, { state: 'mapped', mode: 0, base: 0, data: new Uint8Array(size), ranges: [] });
		return create(this, GPUBuffer, call(this, 'buffer', size, usage), d.label, s);
	}
	createCommandEncoder(d) { return create(this, GPUCommandEncoder, 0, d?.label, { cmds: [] }); }
	createComputePipeline() {
		deviceError(this, 'webgpu: compute pipelines are not supported yet');
		return create(this, GPUComputePipeline, 0);
	}
	async createComputePipelineAsync(d) { return this.createComputePipeline(d); }
	createPipelineLayout(d) {
		return create(this, GPUPipelineLayout, call(this, 'pipelineLayout', ids({ bindGroupLayouts: [...d.bindGroupLayouts] })), d.label);
	}
	createQuerySet() {
		deviceError(this, 'webgpu: query sets are not supported yet');
		return null;
	}
	createRenderPipeline(d) {
		const v = d.vertex ?? {};
		const desc = { ...d, vertex: { ...v, buffers: v.buffers ? [...v.buffers].map(b => b && { ...b, attributes: [...b.attributes] }) : [] } };
		if (d.fragment) desc.fragment = { ...d.fragment, targets: [...d.fragment.targets] };
		return create(this, GPURenderPipeline, call(this, 'renderPipeline', ids(desc)), d.label);
	}
	async createRenderPipelineAsync(d) { return this.createRenderPipeline(d); }
	createSampler(d = {}) { return create(this, GPUSampler, call(this, 'sampler', JSON.stringify(d)), d.label); }
	createShaderModule(d) {
		const r = h.gpu('shader', String(d.code));
		if (typeof r !== 'string') return create(this, GPUShaderModule, r, d.label);
		const m = create(this, GPUShaderModule, 0, d.label, { error: r });
		deviceError(this, r);
		return m;
	}
	createTexture(d) {
		const size = extent(d.size);
		const s = { size, format: d.format, usage: d.usage >>> 0, mipLevelCount: d.mipLevelCount ?? 1, sampleCount: d.sampleCount ?? 1,
			dimension: d.dimension ?? '2d' };
		return create(this, GPUTexture, call(this, 'texture', JSON.stringify(s)), d.label, s);
	}
	destroy() {}
	async popErrorScope() {
		const s = st.get(this).scopes.pop();
		if (!s) throw new g.DOMException('No error scope to pop', 'OperationError');
		return s.error;
	}
	pushErrorScope(filter) { st.get(this).scopes.push({ filter, error: null }); }
}
label(GPUDevice);

class GPUAdapter {
	constructor(t, name) {
		init(this, t, { name, info: new GPUAdapterInfo(token, name), features: new GPUSupportedFeatures(token, []),
			limits: new GPUSupportedLimits(token) });
	}
	get features() { return st.get(this).features; }
	get limits() { return st.get(this).limits; }
	get info() { return st.get(this).info; }
	async requestDevice(d) {
		const a = st.get(this);
		const dev = new GPUDevice(token, { id: 0, label: d?.label === undefined ? '' : String(d.label), features: a.features,
			limits: a.limits, info: a.info, scopes: [], warned: 0, lost: new Promise(() => {}) });
		st.get(dev).queue = create(dev, GPUQueue, 0, d?.defaultQueue?.label);
		return dev;
	}
}

class GPU {
	constructor(t) { init(this, t, {}); }
	get wgslLanguageFeatures() { return wgslFeatures; }
	getPreferredCanvasFormat() { return 'bgra8unorm'; }
	async requestAdapter() {
		const name = h.gpu('adapter');
		return typeof name === 'string' ? new GPUAdapter(token, name) : null;
	}
}
const wgslFeatures = new WGSLLanguageFeatures(token, ['readonly_and_readwrite_storage_textures', 'packed_4x8_integer_dot_product',
	'unrestricted_pointer_parameters', 'pointer_composite_access']);

const contexts = new WeakMap();
class GPUCanvasContext {
	constructor(t, canvas) { init(this, t, { canvas, ref: api.ref(canvas), config: null }); }
	get canvas() { return st.get(this).canvas; }
	configure(c) {
		const s = st.get(this);
		s.config = { ...c };
		h.gpu('configure', s.ref, String(c.format), (c.usage ?? GPUTextureUsage.RENDER_ATTACHMENT) >>> 0, (c.alphaMode ?? 'opaque') === 'opaque');
	}
	getConfiguration() {
		const s = st.get(this);
		return s.config ? { ...s.config } : null;
	}
	getCurrentTexture() {
		const s = st.get(this);
		if (!s.config) throw new g.DOMException('The context is not configured', 'InvalidStateError');
		const dev = s.config.device;
		return create(dev, GPUTexture, call(dev, 'current', s.ref), undefined, { size: [s.canvas.width, s.canvas.height, 1],
			format: s.config.format, usage: s.config.usage ?? 16, mipLevelCount: 1, sampleCount: 1, dimension: '2d', canvas: true });
	}
	unconfigure() {
		const s = st.get(this);
		s.config = null;
		h.gpu('unconfigure', s.ref);
	}
}

shared.webgpuOf = canvas => contexts.get(canvas);
shared.webgpu = canvas => {
	let c = contexts.get(canvas);
	if (!c) {
		c = new GPUCanvasContext(token, canvas);
		contexts.set(canvas, c);
	}
	return c;
};

return { gpu: new GPU(token), GPU, GPUAdapter, GPUAdapterInfo, GPUDevice, GPUQueue, GPUBuffer, GPUTexture, GPUTextureView, GPUSampler,
	GPUShaderModule, GPUBindGroupLayout, GPUPipelineLayout, GPUBindGroup, GPURenderPipeline, GPUComputePipeline, GPUCommandEncoder,
	GPURenderPassEncoder, GPUCommandBuffer, GPUCanvasContext, GPUSupportedLimits, GPUSupportedFeatures, GPUBufferUsage,
	GPUTextureUsage, GPUShaderStage, GPUMapMode, GPUColorWrite, GPUCompilationInfo, GPUCompilationMessage, GPUError,
	GPUValidationError, GPUOutOfMemoryError, GPUInternalError, GPUDeviceLostInfo, GPUUncapturedErrorEvent, WGSLLanguageFeatures };
})
