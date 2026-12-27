// WebGLRenderingContext and its objects, drawing through package gpu.
(function (h, g, api, shared) {
'use strict';
const token = Symbol();

const enums = `DEPTH_BUFFER_BIT=0x100 STENCIL_BUFFER_BIT=0x400 COLOR_BUFFER_BIT=0x4000 POINTS=0 LINES=1 LINE_LOOP=2
LINE_STRIP=3 TRIANGLES=4 TRIANGLE_STRIP=5 TRIANGLE_FAN=6 ZERO=0 ONE=1 SRC_COLOR=0x300 ONE_MINUS_SRC_COLOR=0x301
SRC_ALPHA=0x302 ONE_MINUS_SRC_ALPHA=0x303 DST_ALPHA=0x304 ONE_MINUS_DST_ALPHA=0x305 DST_COLOR=0x306
ONE_MINUS_DST_COLOR=0x307 SRC_ALPHA_SATURATE=0x308 FUNC_ADD=0x8006 BLEND_EQUATION=0x8009 BLEND_EQUATION_RGB=0x8009
BLEND_EQUATION_ALPHA=0x883D FUNC_SUBTRACT=0x800A FUNC_REVERSE_SUBTRACT=0x800B BLEND_DST_RGB=0x80C8
BLEND_SRC_RGB=0x80C9 BLEND_DST_ALPHA=0x80CA BLEND_SRC_ALPHA=0x80CB CONSTANT_COLOR=0x8001
ONE_MINUS_CONSTANT_COLOR=0x8002 CONSTANT_ALPHA=0x8003 ONE_MINUS_CONSTANT_ALPHA=0x8004 BLEND_COLOR=0x8005
ARRAY_BUFFER=0x8892 ELEMENT_ARRAY_BUFFER=0x8893 ARRAY_BUFFER_BINDING=0x8894 ELEMENT_ARRAY_BUFFER_BINDING=0x8895
STREAM_DRAW=0x88E0 STATIC_DRAW=0x88E4 DYNAMIC_DRAW=0x88E8 BUFFER_SIZE=0x8764 BUFFER_USAGE=0x8765
CURRENT_VERTEX_ATTRIB=0x8626 FRONT=0x404 BACK=0x405 FRONT_AND_BACK=0x408 CULL_FACE=0xB44 BLEND=0xBE2 DITHER=0xBD0
STENCIL_TEST=0xB90 DEPTH_TEST=0xB71 SCISSOR_TEST=0xC11 POLYGON_OFFSET_FILL=0x8037 SAMPLE_ALPHA_TO_COVERAGE=0x809E
SAMPLE_COVERAGE=0x80A0 NO_ERROR=0 INVALID_ENUM=0x500 INVALID_VALUE=0x501 INVALID_OPERATION=0x502 OUT_OF_MEMORY=0x505
CW=0x900 CCW=0x901 LINE_WIDTH=0xB21 ALIASED_POINT_SIZE_RANGE=0x846D ALIASED_LINE_WIDTH_RANGE=0x846E
CULL_FACE_MODE=0xB45 FRONT_FACE=0xB46 DEPTH_RANGE=0xB70 DEPTH_WRITEMASK=0xB72 DEPTH_CLEAR_VALUE=0xB73
DEPTH_FUNC=0xB74 STENCIL_CLEAR_VALUE=0xB91 STENCIL_FUNC=0xB92 STENCIL_FAIL=0xB94 STENCIL_PASS_DEPTH_FAIL=0xB95
STENCIL_PASS_DEPTH_PASS=0xB96 STENCIL_REF=0xB97 STENCIL_VALUE_MASK=0xB93 STENCIL_WRITEMASK=0xB98
STENCIL_BACK_FUNC=0x8800 STENCIL_BACK_FAIL=0x8801 STENCIL_BACK_PASS_DEPTH_FAIL=0x8802
STENCIL_BACK_PASS_DEPTH_PASS=0x8803 STENCIL_BACK_REF=0x8CA3 STENCIL_BACK_VALUE_MASK=0x8CA4
STENCIL_BACK_WRITEMASK=0x8CA5 VIEWPORT=0xBA2 SCISSOR_BOX=0xC10 COLOR_CLEAR_VALUE=0xC22 COLOR_WRITEMASK=0xC23
UNPACK_ALIGNMENT=0xCF5 PACK_ALIGNMENT=0xD05 MAX_TEXTURE_SIZE=0xD33 MAX_VIEWPORT_DIMS=0xD3A SUBPIXEL_BITS=0xD50
RED_BITS=0xD52 GREEN_BITS=0xD53 BLUE_BITS=0xD54 ALPHA_BITS=0xD55 DEPTH_BITS=0xD56 STENCIL_BITS=0xD57
POLYGON_OFFSET_UNITS=0x2A00 POLYGON_OFFSET_FACTOR=0x8038 TEXTURE_BINDING_2D=0x8069 SAMPLE_BUFFERS=0x80A8
SAMPLES=0x80A9 SAMPLE_COVERAGE_VALUE=0x80AA SAMPLE_COVERAGE_INVERT=0x80AB COMPRESSED_TEXTURE_FORMATS=0x86A3
DONT_CARE=0x1100 FASTEST=0x1101 NICEST=0x1102 GENERATE_MIPMAP_HINT=0x8192 BYTE=0x1400 UNSIGNED_BYTE=0x1401
SHORT=0x1402 UNSIGNED_SHORT=0x1403 INT=0x1404 UNSIGNED_INT=0x1405 FLOAT=0x1406 DEPTH_COMPONENT=0x1902 ALPHA=0x1906
RGB=0x1907 RGBA=0x1908 LUMINANCE=0x1909 LUMINANCE_ALPHA=0x190A UNSIGNED_SHORT_4_4_4_4=0x8033
UNSIGNED_SHORT_5_5_5_1=0x8034 UNSIGNED_SHORT_5_6_5=0x8363 FRAGMENT_SHADER=0x8B30 VERTEX_SHADER=0x8B31
MAX_VERTEX_ATTRIBS=0x8869 MAX_VERTEX_UNIFORM_VECTORS=0x8DFB MAX_VARYING_VECTORS=0x8DFC
MAX_COMBINED_TEXTURE_IMAGE_UNITS=0x8B4D MAX_VERTEX_TEXTURE_IMAGE_UNITS=0x8B4C MAX_TEXTURE_IMAGE_UNITS=0x8872
MAX_FRAGMENT_UNIFORM_VECTORS=0x8DFD SHADER_TYPE=0x8B4F DELETE_STATUS=0x8B80 LINK_STATUS=0x8B82
VALIDATE_STATUS=0x8B83 ATTACHED_SHADERS=0x8B85 ACTIVE_UNIFORMS=0x8B86 ACTIVE_ATTRIBUTES=0x8B89
SHADING_LANGUAGE_VERSION=0x8B8C CURRENT_PROGRAM=0x8B8D NEVER=0x200 LESS=0x201 EQUAL=0x202 LEQUAL=0x203
GREATER=0x204 NOTEQUAL=0x205 GEQUAL=0x206 ALWAYS=0x207 KEEP=0x1E00 REPLACE=0x1E01 INCR=0x1E02 DECR=0x1E03
INVERT=0x150A INCR_WRAP=0x8507 DECR_WRAP=0x8508 VENDOR=0x1F00 RENDERER=0x1F01 VERSION=0x1F02 NEAREST=0x2600
LINEAR=0x2601 NEAREST_MIPMAP_NEAREST=0x2700 LINEAR_MIPMAP_NEAREST=0x2701 NEAREST_MIPMAP_LINEAR=0x2702
LINEAR_MIPMAP_LINEAR=0x2703 TEXTURE_MAG_FILTER=0x2800 TEXTURE_MIN_FILTER=0x2801 TEXTURE_WRAP_S=0x2802
TEXTURE_WRAP_T=0x2803 TEXTURE_2D=0xDE1 TEXTURE=0x1702 TEXTURE_CUBE_MAP=0x8513 TEXTURE_BINDING_CUBE_MAP=0x8514
TEXTURE_CUBE_MAP_POSITIVE_X=0x8515 TEXTURE_CUBE_MAP_NEGATIVE_X=0x8516 TEXTURE_CUBE_MAP_POSITIVE_Y=0x8517
TEXTURE_CUBE_MAP_NEGATIVE_Y=0x8518 TEXTURE_CUBE_MAP_POSITIVE_Z=0x8519 TEXTURE_CUBE_MAP_NEGATIVE_Z=0x851A
MAX_CUBE_MAP_TEXTURE_SIZE=0x851C TEXTURE0=0x84C0 ACTIVE_TEXTURE=0x84E0 REPEAT=0x2901 CLAMP_TO_EDGE=0x812F
MIRRORED_REPEAT=0x8370 FLOAT_VEC2=0x8B50 FLOAT_VEC3=0x8B51 FLOAT_VEC4=0x8B52 INT_VEC2=0x8B53 INT_VEC3=0x8B54
INT_VEC4=0x8B55 BOOL=0x8B56 BOOL_VEC2=0x8B57 BOOL_VEC3=0x8B58 BOOL_VEC4=0x8B59 FLOAT_MAT2=0x8B5A FLOAT_MAT3=0x8B5B
FLOAT_MAT4=0x8B5C SAMPLER_2D=0x8B5E SAMPLER_CUBE=0x8B60 VERTEX_ATTRIB_ARRAY_ENABLED=0x8622
VERTEX_ATTRIB_ARRAY_SIZE=0x8623 VERTEX_ATTRIB_ARRAY_STRIDE=0x8624 VERTEX_ATTRIB_ARRAY_TYPE=0x8625
VERTEX_ATTRIB_ARRAY_NORMALIZED=0x886A VERTEX_ATTRIB_ARRAY_POINTER=0x8645
VERTEX_ATTRIB_ARRAY_BUFFER_BINDING=0x889F IMPLEMENTATION_COLOR_READ_TYPE=0x8B9A
IMPLEMENTATION_COLOR_READ_FORMAT=0x8B9B COMPILE_STATUS=0x8B81 LOW_FLOAT=0x8DF0 MEDIUM_FLOAT=0x8DF1
HIGH_FLOAT=0x8DF2 LOW_INT=0x8DF3 MEDIUM_INT=0x8DF4 HIGH_INT=0x8DF5 FRAMEBUFFER=0x8D40 RENDERBUFFER=0x8D41
RGBA4=0x8056 RGB5_A1=0x8057 RGB565=0x8D62 DEPTH_COMPONENT16=0x81A5 STENCIL_INDEX8=0x8D48 DEPTH_STENCIL=0x84F9
RENDERBUFFER_WIDTH=0x8D42 RENDERBUFFER_HEIGHT=0x8D43 RENDERBUFFER_INTERNAL_FORMAT=0x8D44
RENDERBUFFER_RED_SIZE=0x8D50 RENDERBUFFER_GREEN_SIZE=0x8D51 RENDERBUFFER_BLUE_SIZE=0x8D52
RENDERBUFFER_ALPHA_SIZE=0x8D53 RENDERBUFFER_DEPTH_SIZE=0x8D54 RENDERBUFFER_STENCIL_SIZE=0x8D55
FRAMEBUFFER_ATTACHMENT_OBJECT_TYPE=0x8CD0 FRAMEBUFFER_ATTACHMENT_OBJECT_NAME=0x8CD1
FRAMEBUFFER_ATTACHMENT_TEXTURE_LEVEL=0x8CD2 FRAMEBUFFER_ATTACHMENT_TEXTURE_CUBE_MAP_FACE=0x8CD3
COLOR_ATTACHMENT0=0x8CE0 DEPTH_ATTACHMENT=0x8D00 STENCIL_ATTACHMENT=0x8D20 DEPTH_STENCIL_ATTACHMENT=0x821A NONE=0
FRAMEBUFFER_COMPLETE=0x8CD5 FRAMEBUFFER_INCOMPLETE_ATTACHMENT=0x8CD6
FRAMEBUFFER_INCOMPLETE_MISSING_ATTACHMENT=0x8CD7 FRAMEBUFFER_INCOMPLETE_DIMENSIONS=0x8CD9
FRAMEBUFFER_UNSUPPORTED=0x8CDD FRAMEBUFFER_BINDING=0x8CA6 RENDERBUFFER_BINDING=0x8CA7 MAX_RENDERBUFFER_SIZE=0x84E8
INVALID_FRAMEBUFFER_OPERATION=0x506 UNPACK_FLIP_Y_WEBGL=0x9240 UNPACK_PREMULTIPLY_ALPHA_WEBGL=0x9241
CONTEXT_LOST_WEBGL=0x9242 UNPACK_COLORSPACE_CONVERSION_WEBGL=0x9243 BROWSER_DEFAULT_WEBGL=0x9244 RGB8=0x8051
RGBA8=0x8058`;
const E = {};
// WebGL 2's pixel store parameters: the unpack field each sets, null for
// the pack ones readPixels reads.
const unpackParams = { 0x0CF2: 'rowLength', 0x806E: 'imageHeight', 0x0CF4: 'skipPixels', 0x0CF3: 'skipRows', 0x806D: 'skipImages',
	0x0D02: null, 0x0D03: null, 0x0D04: null };
for (const kv of enums.split(/\s+/)) {
	const [k, v] = kv.split('=');
	E[k] = Number(v);
}
for (let i = 1; i < 32; i++) E['TEXTURE' + i] = E.TEXTURE0 + i;

const types = { float: E.FLOAT, vec2: E.FLOAT_VEC2, vec3: E.FLOAT_VEC3, vec4: E.FLOAT_VEC4, int: E.INT, ivec2: E.INT_VEC2,
	ivec3: E.INT_VEC3, ivec4: E.INT_VEC4, bool: E.BOOL, bvec2: E.BOOL_VEC2, bvec3: E.BOOL_VEC3, bvec4: E.BOOL_VEC4,
	mat2: E.FLOAT_MAT2, mat3: E.FLOAT_MAT3, mat4: E.FLOAT_MAT4, sampler2D: E.SAMPLER_2D, samplerCube: E.SAMPLER_CUBE };

class WebGLObject {
	constructor(t) { if (t !== token) api.illegal(api.below(WebGLObject, new.target)); }
}
const object = name => ({ [name]: class extends WebGLObject {} })[name];
const WebGLBuffer = object('WebGLBuffer'), WebGLShader = object('WebGLShader'), WebGLProgram = object('WebGLProgram'),
	WebGLTexture = object('WebGLTexture'), WebGLFramebuffer = object('WebGLFramebuffer'),
	WebGLRenderbuffer = object('WebGLRenderbuffer'),
	// Not a global, as in Chrome.
	WebGLVertexArrayObjectOES = object('WebGLVertexArrayObjectOES');
class WebGLUniformLocation {
	constructor(t) { if (t !== token) api.illegal('WebGLUniformLocation'); }
}
class WebGLActiveInfo {
	#name; #type; #size;
	constructor(t, name, type, size) {
		if (t !== token) api.illegal('WebGLActiveInfo');
		this.#name = name;
		this.#type = type;
		this.#size = size;
	}
	get size() { return this.#size; }
	get type() { return this.#type; }
	get name() { return this.#name; }
}
class WebGLShaderPrecisionFormat {
	#min; #max; #precision;
	constructor(t, min, max, p) {
		if (t !== token) api.illegal('WebGLShaderPrecisionFormat');
		this.#min = min;
		this.#max = max;
		this.#precision = p;
	}
	get rangeMin() { return this.#min; }
	get rangeMax() { return this.#max; }
	get precision() { return this.#precision; }
}
class WebGLContextEvent extends api.Event {
	#statusMessage;
	constructor(type, init) {
		api.needs('WebGLContextEvent', 1, arguments.length);
		super(type, init);
		this.#statusMessage = String(init?.statusMessage ?? '');
	}
	get statusMessage() { return this.#statusMessage; }
}

const objs = new WeakMap(); // a WebGL object → its number on the Go side and what else it keeps
function make(cls, id, extra) {
	const o = new cls(token);
	objs.set(o, { id, ...extra });
	return o;
}
const idOf = o => (o == null ? 0 : objs.get(o)?.id ?? 0);

const states = new WeakMap(); // WebGLRenderingContext → its state
const contexts = new WeakMap();

function f32(v) { return v instanceof Float32Array ? v : new Float32Array(v); }
function i32(v) { return v instanceof Int32Array ? v : new Int32Array(v); }

// glCall runs operation op of context c on the Go side.
const glCall = (c, op, ...a) => h.gl(states.get(c).ref, op, ...a);
function uniform(c, op, l, v) {
	const u = l && objs.get(l);
	if (u) glCall(c, op, u.p, u.i, u.e, v);
}
const uniformF = (c, l, v) => uniform(c, 'uniformf', l, f32(v));
const uniformI = (c, l, v) => uniform(c, 'uniformi', l, i32(v));
const HALF_FLOAT_OES = 0x8D61;
const SRGB_EXT = 0x8C40, SRGB_ALPHA_EXT = 0x8C42, SRGB8_ALPHA8_EXT = 0x8C43, COLOR_ENCODING_EXT = 0x8210;
const isSRGB = f => f === SRGB_EXT || f === SRGB_ALPHA_EXT;
// boundTexture is the texture bound to target, a 2D target or a cube
// map's, on context c's active unit.
const boundTexture = (c, target) => {
	const s = states.get(c);
	return (target === E.TEXTURE_2D ? s.textures : s.cubes)[s.unit];
};
// texType is whether context c takes texture pixels of type in format,
// failing as WebGL 1 does if not: the float types only once their
// extensions are enabled.
function texType(c, type, format) {
	const s = states.get(c);
	switch (type) {
	case E.UNSIGNED_BYTE:
		return true;
	case E.UNSIGNED_SHORT_5_6_5:
	case E.UNSIGNED_SHORT_4_4_4_4:
	case E.UNSIGNED_SHORT_5_5_5_1:
		if (format === (type === E.UNSIGNED_SHORT_5_6_5 ? E.RGB : E.RGBA)) return true;
		glCall(c, 'fail', E.INVALID_OPERATION);
		return false;
	case E.FLOAT:
		if (s.exts.OES_texture_float) return true;
		break;
	case HALF_FLOAT_OES:
		if (s.exts.OES_texture_half_float) return true;
		break;
	}
	glCall(c, 'fail', E.INVALID_ENUM);
	return false;
}
// texImage loads the pixels of a, as texImage2D or texSubImage2D take
// them, into the bound texture of context c.
function texImage(c, op, target, level, x, y, internal, format, a) {
	// a: [width, height, border, format, type, pixels] or [format, type, source].
	// Chrome's errors: an internal format not enabled is a bad value, a
	// type other than bytes for one that is a bad enum.
	if (isSRGB(format) && !states.get(c).exts.EXT_sRGB) {
		glCall(c, 'fail', E.INVALID_VALUE);
		return;
	}
	if (isSRGB(format) && (a.length >= 6 ? a[4] : a[1]) !== E.UNSIGNED_BYTE) {
		glCall(c, 'fail', E.INVALID_ENUM);
		return;
	}
	if (op === 'texImage') {
		const t = boundTexture(c, target);
		if (t) objs.get(t).srgb = isSRGB(format);
	}
	const call = (type, w, hgt, kind, src) => glCall(c, op, target, level, internal, x, y, 0, w, hgt, 1, format, type, kind, src);
	if (a.length >= 6) {
		const [w, hgt, , , type, pixels] = a;
		if (!texType(c, type, format)) return;
		call(type, w, hgt, 'data', pixels ?? null);
		return;
	}
	let [, type, src] = a;
	if (!texType(c, type, format) || !src) return;
	const what = op === 'texImage' ? 'texImage2D' : 'texSubImage2D';
	const crossOrigin = msg => new g.DOMException(`Failed to execute '${what}' on 'WebGLRenderingContext': ${msg}`, 'SecurityError');
	if (src instanceof g.HTMLImageElement && h.cvImageSize('image', api.ref(src))?.[2] === false)
		throw crossOrigin('The image element contains cross-origin data, and may not be loaded.');
	if ((src instanceof g.HTMLCanvasElement || shared.offscreenOf?.(src)) && shared.taintedCanvas?.(src)) throw crossOrigin('Tainted canvases may not be loaded.');
	src = shared.offscreenOf?.(src) ?? src;
	if (g.ImageBitmap && src instanceof g.ImageBitmap && shared.bitmapOf?.(src)?.tainted)
		throw crossOrigin('The ImageBitmap contains cross-origin data, and may not be loaded.');
	if (src instanceof g.ImageData) {
		call(type, src.width, src.height, 'bytes', src.data);
	} else if (src instanceof g.HTMLImageElement) {
		call(type, 0, 0, 'image', api.ref(src));
	} else if (src instanceof g.HTMLCanvasElement) {
		call(type, 0, 0, 'canvas', api.ref(src));
	} else if (g.HTMLVideoElement && src instanceof g.HTMLVideoElement) {
		const v = shared.videoImage?.(src);
		if (v?.[2]) throw crossOrigin('The video element contains cross-origin data, and may not be loaded.');
		if (v) call(type, 0, 0, 'video', api.ref(src));
	} else if (g.ImageBitmap && src instanceof g.ImageBitmap) {
		// A bitmap's own options, not the pixel store, say how it is
		// oriented and whether it is premultiplied.
		const b = shared.bitmapOf?.(src), s = states.get(c);
		if (!b) return;
		if (s.flipY || s.premul !== !!b.premul) glCall(c, 'pixelStore', false, !!b.premul);
		call(type, b.width, b.height, 'bytes', b.data);
		if (s.flipY || s.premul !== !!b.premul) glCall(c, 'pixelStore', s.flipY, s.premul);
	}
}
// newState is the state of a new context on canvas.
const newState = (canvas, attrs, shown) => ({
			canvas: shown, ref: api.ref(canvas), attrs, buffers: { [E.ARRAY_BUFFER]: null, [E.ELEMENT_ARRAY_BUFFER]: null },
			program: null, textures: [], cubes: [], unit: 0, clearColor: [0, 0, 0, 0], clearDepth: 1, viewport: null, scissor: null,
			depthFunc: E.LESS, depthMask: true, colorMask: [true, true, true, true], blend: [E.ONE, E.ZERO, E.ONE, E.ZERO],
			stencil: { front: newStencil(), back: newStencil() }, clearStencil: 0,
			blendEq: [E.FUNC_ADD, E.FUNC_ADD], cullFace: E.BACK, frontFace: E.CCW, flipY: false, premul: false,
			framebuffer: null, renderbuffer: null, lineWidth: 1, enabled: new Set([E.DITHER]), exts: {},
			unpack: { align: 4, rowLength: 0, imageHeight: 0, skipPixels: 0, skipRows: 0, skipImages: 0 }, packAlign: 4,
});
class WebGLRenderingContext {
	constructor(t, canvas, attrs, shown) {
		if (t !== token) api.illegal('WebGLRenderingContext');
		states.set(this, newState(canvas, attrs, shown));
	}
	get canvas() { return states.get(this).canvas; }
	get drawingBufferWidth() { return glCall(this, 'size')?.[0] ?? 0; }
	get drawingBufferHeight() { return glCall(this, 'size')?.[1] ?? 0; }
	get drawingBufferColorSpace() { return 'srgb'; }
	getContextAttributes() { return { ...states.get(this).attrs }; }
	isContextLost() { return false; }
	getSupportedExtensions() {
		const l = ['ANGLE_instanced_arrays', 'EXT_blend_minmax', 'EXT_color_buffer_half_float', 'EXT_float_blend', 'EXT_sRGB', 'OES_element_index_uint',
			'OES_standard_derivatives', 'OES_texture_float', 'OES_texture_half_float', 'OES_texture_half_float_linear',
			'OES_vertex_array_object', 'WEBGL_color_buffer_float', 'WEBGL_lose_context'];
		if (glCall(this, 'floatLinear')) l.splice(l.indexOf('OES_texture_half_float'), 0, 'OES_texture_float_linear');
		return l;
	}
	getExtension(name) {
		const s = states.get(this), gl = this;
		name = String(name);
		if (s.exts[name]) return s.exts[name];
		let e = null;
		switch (name) {
		case 'OES_element_index_uint':
		case 'OES_standard_derivatives':
			e = name === 'OES_standard_derivatives' ? { FRAGMENT_SHADER_DERIVATIVE_HINT_OES: 0x8B8B } : {};
			break;
		case 'WEBGL_lose_context':
			e = { loseContext() {}, restoreContext() {} };
			break;
		case 'EXT_blend_minmax':
			e = { MIN_EXT: 0x8007, MAX_EXT: 0x8008 };
			break;
		case 'EXT_sRGB':
			e = { SRGB_EXT, SRGB_ALPHA_EXT, SRGB8_ALPHA8_EXT, FRAMEBUFFER_ATTACHMENT_COLOR_ENCODING_EXT: COLOR_ENCODING_EXT };
			break;
		case 'OES_texture_float':
		case 'EXT_float_blend':
			e = {};
			break;
		case 'OES_texture_half_float':
			e = { HALF_FLOAT_OES };
			break;
		case 'OES_texture_float_linear':
		case 'OES_texture_half_float_linear':
			e = glCall(gl, 'enableLinear', name === 'OES_texture_float_linear' ? E.FLOAT : HALF_FLOAT_OES) ? {} : null;
			break;
		case 'WEBGL_color_buffer_float':
			e = { RGBA32F_EXT: 0x8814, FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE_EXT: 0x8211, UNSIGNED_NORMALIZED_EXT: 0x8C17 };
			break;
		case 'EXT_color_buffer_half_float':
			e = { RGBA16F_EXT: 0x881A, RGB16F_EXT: 0x881B, FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE_EXT: 0x8211, UNSIGNED_NORMALIZED_EXT: 0x8C17 };
			break;
		case 'OES_vertex_array_object':
			// A vertex array object keeps the element buffer bound, as getParameter
			// tells it, with the attributes' arrays the Go side keeps.
			e = {
				VERTEX_ARRAY_BINDING_OES: 0x85B5,
				createVertexArrayOES: () => make(WebGLVertexArrayObjectOES, glCall(gl, 'createVertexArray'), { elem: null }),
				deleteVertexArrayOES(v) {
					if (!v) return;
					if (s.vao === v) this.bindVertexArrayOES(null);
					glCall(gl, 'deleteVertexArray', idOf(v));
				},
				isVertexArrayOES: v => v instanceof WebGLVertexArrayObjectOES,
				bindVertexArrayOES(v) {
					const to = v ? objs.get(v) : s.defaultVAO;
					(s.vao ? objs.get(s.vao) : s.defaultVAO).elem = s.buffers[E.ELEMENT_ARRAY_BUFFER];
					glCall(gl, 'bindVertexArray', idOf(v));
					s.buffers[E.ELEMENT_ARRAY_BUFFER] = to.elem;
					s.vao = v ?? null;
				},
			};
			s.defaultVAO = { elem: null };
			break;
		case 'ANGLE_instanced_arrays':
			e = {
				VERTEX_ATTRIB_ARRAY_DIVISOR_ANGLE: 0x88FE,
				drawArraysInstancedANGLE: (m, f, c, n) => gl._('draw', m, f, c, false, 0, n),
				drawElementsInstancedANGLE: (m, c, t, o, n) => gl._('draw', m, o, c, true, t, n),
				vertexAttribDivisorANGLE: (i, d) => gl._('attribDivisor', i, d),
			};
			break;
		}
		if (e) s.exts[name] = e;
		return e;
	}
	getError() { return glCall(this, 'error'); }
	getParameter(p) {
		const s = states.get(this);
		switch (p) {
		case E.VERSION: return 'WebGL 1.0 (OpenGL ES 2.0 Chromium)';
		case E.SHADING_LANGUAGE_VERSION: return 'WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0 Chromium)';
		case E.VENDOR: return 'WebKit';
		case E.RENDERER: return 'WebKit WebGL';
		case E.MAX_TEXTURE_SIZE: case E.MAX_RENDERBUFFER_SIZE: case E.MAX_CUBE_MAP_TEXTURE_SIZE: return 8192;
		case E.MAX_VIEWPORT_DIMS: return new Int32Array([8192, 8192]);
		case E.MAX_VERTEX_ATTRIBS: return 16;
		case E.MAX_VERTEX_UNIFORM_VECTORS: return 4096;
		case E.MAX_FRAGMENT_UNIFORM_VECTORS: return 1024;
		case E.MAX_VARYING_VECTORS: return 30;
		case E.MAX_TEXTURE_IMAGE_UNITS: case E.MAX_VERTEX_TEXTURE_IMAGE_UNITS: return 16;
		case E.MAX_COMBINED_TEXTURE_IMAGE_UNITS: return 32;
		case E.ALIASED_POINT_SIZE_RANGE: return new Float32Array([1, 1024]);
		case E.ALIASED_LINE_WIDTH_RANGE: return new Float32Array([1, 1]);
		case E.RED_BITS: case E.GREEN_BITS: case E.BLUE_BITS: case E.ALPHA_BITS: return 8;
		case E.DEPTH_BITS: return glCall(this, 'depthStencilBits')[0];
		case E.STENCIL_BITS: return glCall(this, 'depthStencilBits')[1];
		case E.SAMPLES: case E.SAMPLE_BUFFERS: case E.SUBPIXEL_BITS: return 0;
		case E.STENCIL_FUNC: return s.stencil.front.fn;
		case E.STENCIL_REF: return s.stencil.front.ref;
		case E.STENCIL_VALUE_MASK: return s.stencil.front.valueMask;
		case E.STENCIL_WRITEMASK: return s.stencil.front.writeMask;
		case E.STENCIL_FAIL: return s.stencil.front.fail;
		case E.STENCIL_PASS_DEPTH_FAIL: return s.stencil.front.zfail;
		case E.STENCIL_PASS_DEPTH_PASS: return s.stencil.front.zpass;
		case E.STENCIL_BACK_FUNC: return s.stencil.back.fn;
		case E.STENCIL_BACK_REF: return s.stencil.back.ref;
		case E.STENCIL_BACK_VALUE_MASK: return s.stencil.back.valueMask;
		case E.STENCIL_BACK_WRITEMASK: return s.stencil.back.writeMask;
		case E.STENCIL_BACK_FAIL: return s.stencil.back.fail;
		case E.STENCIL_BACK_PASS_DEPTH_FAIL: return s.stencil.back.zfail;
		case E.STENCIL_BACK_PASS_DEPTH_PASS: return s.stencil.back.zpass;
		case E.STENCIL_CLEAR_VALUE: return s.clearStencil;
		case E.VIEWPORT: return new Int32Array(s.viewport ?? [0, 0, this.drawingBufferWidth, this.drawingBufferHeight]);
		case E.SCISSOR_BOX: return new Int32Array(s.scissor ?? [0, 0, this.drawingBufferWidth, this.drawingBufferHeight]);
		case E.CURRENT_PROGRAM: return s.program;
		case E.ARRAY_BUFFER_BINDING: return s.buffers[E.ARRAY_BUFFER];
		case E.ELEMENT_ARRAY_BUFFER_BINDING: return s.buffers[E.ELEMENT_ARRAY_BUFFER];
		case 0x85B5: return s.exts.OES_vertex_array_object ? s.vao ?? null : null; // VERTEX_ARRAY_BINDING_OES
		case E.TEXTURE_BINDING_2D: return s.textures[s.unit] ?? null;
		case E.TEXTURE_BINDING_CUBE_MAP: return s.cubes[s.unit] ?? null;
		case E.ACTIVE_TEXTURE: return E.TEXTURE0 + s.unit;
		case E.COLOR_CLEAR_VALUE: return new Float32Array(s.clearColor);
		case E.DEPTH_CLEAR_VALUE: return s.clearDepth;
		case E.DEPTH_FUNC: return s.depthFunc;
		case E.DEPTH_WRITEMASK: return s.depthMask;
		case E.COLOR_WRITEMASK: return s.colorMask.slice();
		case E.BLEND_SRC_RGB: return s.blend[0];
		case E.BLEND_DST_RGB: return s.blend[1];
		case E.BLEND_SRC_ALPHA: return s.blend[2];
		case E.BLEND_DST_ALPHA: return s.blend[3];
		case E.BLEND_EQUATION_RGB: return s.blendEq[0];
		case E.BLEND_EQUATION_ALPHA: return s.blendEq[1];
		case E.CULL_FACE_MODE: return s.cullFace;
		case E.FRONT_FACE: return s.frontFace;
		case E.LINE_WIDTH: return s.lineWidth;
		case E.UNPACK_FLIP_Y_WEBGL: return s.flipY;
		case E.UNPACK_PREMULTIPLY_ALPHA_WEBGL: return s.premul;
		case E.UNPACK_COLORSPACE_CONVERSION_WEBGL: return s.colorspace ?? E.BROWSER_DEFAULT_WEBGL;
		case E.UNPACK_ALIGNMENT: return s.unpack.align;
		case E.PACK_ALIGNMENT: return s.packAlign;
		case E.FRAMEBUFFER_BINDING: return s.framebuffer;
		case E.RENDERBUFFER_BINDING: return s.renderbuffer;
		case E.COMPRESSED_TEXTURE_FORMATS: return new Uint32Array(0);
		case E.IMPLEMENTATION_COLOR_READ_FORMAT: return E.RGBA;
		case E.IMPLEMENTATION_COLOR_READ_TYPE: return E.UNSIGNED_BYTE;
		case E.CULL_FACE: case E.BLEND: case E.DEPTH_TEST: case E.SCISSOR_TEST: case E.STENCIL_TEST: case E.DITHER:
		case E.POLYGON_OFFSET_FILL: case E.SAMPLE_ALPHA_TO_COVERAGE: case E.SAMPLE_COVERAGE:
			return s.enabled.has(p);
		case 0x9245: return 'WebKit'; // UNMASKED_VENDOR_WEBGL
		case 0x9246: return 'WebKit WebGL'; // UNMASKED_RENDERER_WEBGL
		}
		glCall(this, 'enable', 0, false);
		return null;
	}
	getShaderPrecisionFormat(shaderType, precisionType) {
		const int = precisionType >= E.LOW_INT;
		return int ? new WebGLShaderPrecisionFormat(token, 31, 30, 0) : new WebGLShaderPrecisionFormat(token, 127, 127, 23);
	}
	enable(c) { states.get(this).enabled.add(c); glCall(this, 'enable', c, true); }
	disable(c) { states.get(this).enabled.delete(c); glCall(this, 'enable', c, false); }
	isEnabled(c) { return states.get(this).enabled.has(c); }
	clearColor(r, gr, b, a) { states.get(this).clearColor = [+r, +gr, +b, +a]; glCall(this, 'clearColor', +r, +gr, +b, +a); }
	clearDepth(d) { states.get(this).clearDepth = +d; glCall(this, 'clearDepth', +d); }
	clearStencil(v) { states.get(this).clearStencil = v | 0; glCall(this, 'clearStencil', v | 0); }
	clear(mask) { glCall(this, 'clear', mask >>> 0); }
	depthFunc(f) { states.get(this).depthFunc = f; glCall(this, 'depthFunc', f); }
	depthMask(m) { states.get(this).depthMask = !!m; glCall(this, 'depthMask', !!m); }
	depthRange() {}
	colorMask(r, gr, b, a) { states.get(this).colorMask = [!!r, !!gr, !!b, !!a]; glCall(this, 'colorMask', !!r, !!gr, !!b, !!a); }
	blendFunc(s, d) { this.blendFuncSeparate(s, d, s, d); }
	blendFuncSeparate(sr, dr, sa, da) { states.get(this).blend = [sr, dr, sa, da]; glCall(this, 'blendFunc', sr, dr, sa, da); }
	blendEquation(m) { this.blendEquationSeparate(m, m); }
	blendEquationSeparate(rgb, a) { states.get(this).blendEq = [rgb, a]; glCall(this, 'blendEquation', rgb, a); }
	blendColor(r, gr, b, a) { glCall(this, 'blendColor', +r, +gr, +b, +a); }
	cullFace(m) { states.get(this).cullFace = m; glCall(this, 'cullFace', m); }
	frontFace(m) { states.get(this).frontFace = m; glCall(this, 'frontFace', m); }
	viewport(x, y, w, hgt) { states.get(this).viewport = [x | 0, y | 0, w | 0, hgt | 0]; glCall(this, 'viewport', x | 0, y | 0, w | 0, hgt | 0); }
	scissor(x, y, w, hgt) { states.get(this).scissor = [x | 0, y | 0, w | 0, hgt | 0]; glCall(this, 'scissor', x | 0, y | 0, w | 0, hgt | 0); }
	lineWidth(w) { states.get(this).lineWidth = +w; }
	polygonOffset() {}
	stencilFunc(fn, ref, mask) { this.stencilFuncSeparate(E.FRONT_AND_BACK, fn, ref, mask); }
	stencilFuncSeparate(face, fn, ref, mask) {
		if (!stencilFaces(face) || !(fn >= E.NEVER && fn <= E.ALWAYS)) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		for (const f of stencilFaces(face)) Object.assign(f(states.get(this).stencil), { fn, ref: ref | 0, valueMask: mask >>> 0 });
		glCall(this, 'stencilFunc', face, fn, ref | 0, mask >>> 0);
	}
	stencilMask(mask) { this.stencilMaskSeparate(E.FRONT_AND_BACK, mask); }
	stencilMaskSeparate(face, mask) {
		if (!stencilFaces(face)) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		for (const f of stencilFaces(face)) f(states.get(this).stencil).writeMask = mask >>> 0;
		glCall(this, 'stencilMask', face, mask >>> 0);
	}
	stencilOp(fail, zfail, zpass) { this.stencilOpSeparate(E.FRONT_AND_BACK, fail, zfail, zpass); }
	stencilOpSeparate(face, fail, zfail, zpass) {
		if (!stencilFaces(face) || ![fail, zfail, zpass].every(op => stencilOps.has(op))) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		for (const f of stencilFaces(face)) Object.assign(f(states.get(this).stencil), { fail, zfail, zpass });
		glCall(this, 'stencilOp', face, fail, zfail, zpass);
	}
	sampleCoverage() {}
	hint() {}
	flush() {}
	finish() {}
	pixelStorei(p, v) {
		const s = states.get(this);
		v |= 0;
		if (p === E.UNPACK_FLIP_Y_WEBGL) s.flipY = !!v;
		else if (p === E.UNPACK_PREMULTIPLY_ALPHA_WEBGL) s.premul = !!v;
		else if (p === E.UNPACK_COLORSPACE_CONVERSION_WEBGL) {
			if (v !== E.BROWSER_DEFAULT_WEBGL && v !== E.NONE) glCall(this, 'fail', E.INVALID_VALUE);
			else s.colorspace = v;
			return;
		} else if (p === E.UNPACK_ALIGNMENT || p === E.PACK_ALIGNMENT) {
			if (v !== 1 && v !== 2 && v !== 4 && v !== 8) {
				glCall(this, 'fail', E.INVALID_VALUE);
				return;
			}
			if (p === E.PACK_ALIGNMENT) {
				s.packAlign = v;
				return;
			}
			s.unpack.align = v;
		} else if (s.gl2 && p in unpackParams) {
			if (v < 0) {
				glCall(this, 'fail', E.INVALID_VALUE);
				return;
			}
			if (unpackParams[p] === null) {
				s.pack[p] = v;
				return;
			}
			s.unpack[unpackParams[p]] = v;
		} else {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		glCall(this, 'pixelStore', s.flipY, s.premul);
		const u = s.unpack;
		glCall(this, 'unpack', u.align, u.rowLength, u.imageHeight, u.skipPixels, u.skipRows, u.skipImages);
	}

	// Buffers.
	createBuffer() { return make(WebGLBuffer, glCall(this, 'createBuffer')); }
	deleteBuffer(b) { if (b) glCall(this, 'deleteBuffer', idOf(b)); }
	isBuffer(b) { return b instanceof WebGLBuffer; }
	bindBuffer(t, b) { states.get(this).buffers[t] = b ?? null; glCall(this, 'bindBuffer', t, idOf(b)); }
	bufferData(t, data, usage) {
		if (typeof data === 'number') glCall(this, 'bufferData', t, null, data);
		else if (data instanceof ArrayBuffer || ArrayBuffer.isView(data)) glCall(this, 'bufferData', t, data, 0);
	}
	bufferSubData(t, offset, data) { glCall(this, 'bufferSubData', t, offset, data); }
	getBufferParameter() { return null; }

	// Attributes.
	enableVertexAttribArray(i) { glCall(this, 'enableAttrib', i, true); }
	disableVertexAttribArray(i) { glCall(this, 'enableAttrib', i, false); }
	vertexAttribPointer(i, size, type, norm, stride, offset) { glCall(this, 'attribPointer', i, size, type, !!norm, stride, offset); }
	vertexAttrib1f(i, x) { glCall(this, 'attrib', i, x, 0, 0, 1); }
	vertexAttrib2f(i, x, y) { glCall(this, 'attrib', i, x, y, 0, 1); }
	vertexAttrib3f(i, x, y, z) { glCall(this, 'attrib', i, x, y, z, 1); }
	vertexAttrib4f(i, x, y, z, w) { glCall(this, 'attrib', i, x, y, z, w); }
	vertexAttrib1fv(i, v) { this.vertexAttrib1f(i, v[0]); }
	vertexAttrib2fv(i, v) { this.vertexAttrib2f(i, v[0], v[1]); }
	vertexAttrib3fv(i, v) { this.vertexAttrib3f(i, v[0], v[1], v[2]); }
	vertexAttrib4fv(i, v) { this.vertexAttrib4f(i, v[0], v[1], v[2], v[3]); }
	getVertexAttrib() { return null; }
	getVertexAttribOffset() { return 0; }

	// Shaders and programs.
	createShader(type) {
		const id = glCall(this, 'createShader', type);
		return id ? make(WebGLShader, id) : null;
	}
	shaderSource(s, src) { glCall(this, 'shaderSource', idOf(s), String(src)); }
	compileShader(s) { glCall(this, 'compileShader', idOf(s)); }
	getShaderParameter(s, p) {
		const st = glCall(this, 'shader', idOf(s));
		if (!st) return null;
		if (p === E.SHADER_TYPE) return st[0];
		if (p === E.COMPILE_STATUS) return st[1];
		if (p === E.DELETE_STATUS) return false;
		return null;
	}
	getShaderInfoLog(s) { return glCall(this, 'shader', idOf(s))?.[2] ?? null; }
	getShaderSource(s) { return glCall(this, 'getShaderSource', idOf(s)); }
	deleteShader(s) {
		if (!s) return;
		glCall(this, 'deleteShader', idOf(s));
		objs.get(s).deleted = true;
	}
	isShader(s) { return s instanceof WebGLShader && !objs.get(s).deleted; }
	createProgram() { return make(WebGLProgram, glCall(this, 'createProgram'), { shaders: [] }); }
	deleteProgram(p) {
		if (!p) return;
		glCall(this, 'deleteProgram', idOf(p));
		objs.get(p).deleted = true;
	}
	isProgram(p) { return p instanceof WebGLProgram && !objs.get(p).deleted; }
	attachShader(p, s) {
		const o = objs.get(p);
		if (s && !o.shaders.includes(s) && !objs.get(s).deleted) o.shaders.push(s);
		glCall(this, 'attachShader', idOf(p), idOf(s));
	}
	detachShader(p, s) {
		const o = objs.get(p);
		o.shaders = o.shaders.filter(x => x !== s);
		glCall(this, 'detachShader', idOf(p), idOf(s));
	}
	getAttachedShaders(p) { return objs.get(p).shaders.slice(); }
	bindAttribLocation(p, i, name) { glCall(this, 'bindAttribLocation', idOf(p), i, String(name)); }
	linkProgram(p) { glCall(this, 'linkProgram', idOf(p)); }
	validateProgram() {}
	getProgramParameter(p, q) {
		const st = glCall(this, 'program', idOf(p));
		if (!st) return null;
		switch (q) {
		case E.LINK_STATUS: case E.VALIDATE_STATUS: return st[0];
		case E.DELETE_STATUS: return false;
		case E.ATTACHED_SHADERS: return objs.get(p).shaders.length;
		case E.ACTIVE_ATTRIBUTES: return st[2];
		case E.ACTIVE_UNIFORMS: return st[3];
		}
		return null;
	}
	getProgramInfoLog(p) { return glCall(this, 'program', idOf(p))?.[1] ?? null; }
	useProgram(p) { states.get(this).program = p ?? null; glCall(this, 'useProgram', idOf(p)); }
	getAttribLocation(p, name) { return glCall(this, 'attribLocation', idOf(p), String(name)); }
	getActiveAttrib(p, i) {
		const a = glCall(this, 'activeAttrib', idOf(p), i);
		return a ? new WebGLActiveInfo(token, a[0], types[a[1]] ?? E.FLOAT, a[2]) : null;
	}
	getActiveUniform(p, i) {
		const a = glCall(this, 'activeUniform', idOf(p), i);
		return a ? new WebGLActiveInfo(token, a[0], types[a[1]] ?? E.FLOAT, a[2]) : null;
	}
	getUniformLocation(p, name) {
		const l = glCall(this, 'uniformLocation', idOf(p), String(name));
		return l ? make(WebGLUniformLocation, 0, { p: idOf(p), i: l[0], e: l[1] }) : null;
	}
	getUniform() { return null; }
	uniform1f(l, x) { uniformF(this, l, [x]); }
	uniform2f(l, x, y) { uniformF(this, l, [x, y]); }
	uniform3f(l, x, y, z) { uniformF(this, l, [x, y, z]); }
	uniform4f(l, x, y, z, w) { uniformF(this, l, [x, y, z, w]); }
	uniform1i(l, x) { uniformI(this, l, [x]); }
	uniform2i(l, x, y) { uniformI(this, l, [x, y]); }
	uniform3i(l, x, y, z) { uniformI(this, l, [x, y, z]); }
	uniform4i(l, x, y, z, w) { uniformI(this, l, [x, y, z, w]); }
	uniform1fv(l, v) { uniformF(this, l, v); }
	uniform2fv(l, v) { uniformF(this, l, v); }
	uniform3fv(l, v) { uniformF(this, l, v); }
	uniform4fv(l, v) { uniformF(this, l, v); }
	uniform1iv(l, v) { uniformI(this, l, v); }
	uniform2iv(l, v) { uniformI(this, l, v); }
	uniform3iv(l, v) { uniformI(this, l, v); }
	uniform4iv(l, v) { uniformI(this, l, v); }
	uniformMatrix2fv(l, t, v) { uniformF(this, l, v); }
	uniformMatrix3fv(l, t, v) { uniformF(this, l, v); }
	uniformMatrix4fv(l, t, v) { uniformF(this, l, v); }

	// Drawing.
	drawArrays(mode, first, count) { glCall(this, 'draw', mode, first, count, false, 0, 1); }
	drawElements(mode, count, type, offset) { glCall(this, 'draw', mode, offset, count, true, type, 1); }
	readPixels(x, y, w, hgt, format, type, out, offset = 0) {
		if (!out) return;
		readPixels(this, x | 0, y | 0, w | 0, hgt | 0, format, type, out, offset);
	}

	// Textures.
	createTexture() { return make(WebGLTexture, glCall(this, 'createTexture')); }
	deleteTexture(t) { if (t) glCall(this, 'deleteTexture', idOf(t)); }
	isTexture(t) { return t instanceof WebGLTexture; }
	bindTexture(target, t) {
		glCall(this, 'bindTexture', target, idOf(t));
		const s = states.get(this);
		if (target === E.TEXTURE_2D) s.textures[s.unit] = t ?? null;
		else if (target === E.TEXTURE_CUBE_MAP) s.cubes[s.unit] = t ?? null;
	}
	activeTexture(u) { states.get(this).unit = u - E.TEXTURE0; glCall(this, 'activeTexture', u); }
	texParameteri(target, p, v) { glCall(this, 'texParameter', target, p, v | 0); }
	texParameterf(target, p, v) { glCall(this, 'texParameter', target, p, +v); }
	getTexParameter(target, p) {
		const v = glCall(this, 'texParam', target, p);
		return p === 0x912F && v !== null ? !!v : v; // TEXTURE_IMMUTABLE_FORMAT
	}
	generateMipmap(target) {
		const t = boundTexture(this, target);
		if (t && objs.get(t).srgb && !states.get(this).gl2) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		glCall(this, 'generateMipmap', target);
	}
	texImage2D(target, level, internal, ...a) {
		if (a.length >= 6) texImage(this, 'texImage', target, level, 0, 0, internal, a[3], a);
		else texImage(this, 'texImage', target, level, 0, 0, internal, a[0], a);
	}
	texSubImage2D(target, level, x, y, ...a) {
		if (a.length >= 5) texImage(this, 'texSubImage', target, level, x, y, 0, a[2], [a[0], a[1], 0, a[2], a[3], a[4]]);
		else texImage(this, 'texSubImage', target, level, x, y, 0, a[0], a);
	}
	copyTexImage2D(target, level, internal, x, y, w, hgt, border) {
		if (border) glCall(this, 'fail', E.INVALID_VALUE);
		else glCall(this, 'copyTexImage', target, level, internal, x | 0, y | 0, w | 0, hgt | 0);
	}
	copyTexSubImage2D(target, level, xoff, yoff, x, y, w, hgt) {
		glCall(this, 'copyTexSubImage', target, level, xoff | 0, yoff | 0, 0, x | 0, y | 0, w | 0, hgt | 0);
	}
	compressedTexImage2D() {}
	compressedTexSubImage2D() {}

	// Framebuffers and renderbuffers. A framebuffer's object keeps what is
	// attached to it, for getFramebufferAttachmentParameter.
	createFramebuffer() { return make(WebGLFramebuffer, glCall(this, 'createFramebuffer'), { atts: new Map() }); }
	bindFramebuffer(t, f) {
		glCall(this, 'bindFramebuffer', t, idOf(f));
		if (t === E.FRAMEBUFFER) states.get(this).framebuffer = f ?? null;
	}
	deleteFramebuffer(f) {
		if (!f) return;
		glCall(this, 'deleteFramebuffer', idOf(f));
		const s = states.get(this);
		if (s.framebuffer === f) s.framebuffer = null;
	}
	isFramebuffer(f) { return f instanceof WebGLFramebuffer; }
	framebufferTexture2D(t, at, tt, tex, level) {
		glCall(this, 'framebufferTexture2D', t, at, tt, idOf(tex), level);
		attached(this, at, tex ? { obj: tex, type: E.TEXTURE, face: tt === E.TEXTURE_2D ? 0 : tt } : null);
	}
	framebufferRenderbuffer(t, at, rt, rb) {
		glCall(this, 'framebufferRenderbuffer', t, at, rt, idOf(rb));
		attached(this, at, rb ? { obj: rb, type: E.RENDERBUFFER, face: 0 } : null);
	}
	checkFramebufferStatus(t) { return glCall(this, 'checkFramebufferStatus', t); }
	getFramebufferAttachmentParameter(t, at, p) {
		const f = states.get(this).framebuffer;
		const a = f && objs.get(f).atts.get(at === E.DEPTH_STENCIL_ATTACHMENT ? E.DEPTH_ATTACHMENT : at);
		switch (p) {
		case E.FRAMEBUFFER_ATTACHMENT_OBJECT_TYPE: return a ? a.type : E.NONE;
		case E.FRAMEBUFFER_ATTACHMENT_OBJECT_NAME: return a ? a.obj : null;
		case E.FRAMEBUFFER_ATTACHMENT_TEXTURE_LEVEL: return a?.type === E.TEXTURE ? 0 : null;
		case E.FRAMEBUFFER_ATTACHMENT_TEXTURE_CUBE_MAP_FACE: return a?.type === E.TEXTURE ? a.face : null;
		case COLOR_ENCODING_EXT:
			if (!states.get(this).exts.EXT_sRGB) break;
			return a ? (objs.get(a.obj)?.srgb ? SRGB_EXT : E.LINEAR) : null;
		}
		return null;
	}
	createRenderbuffer() { return make(WebGLRenderbuffer, glCall(this, 'createRenderbuffer')); }
	bindRenderbuffer(t, r) {
		glCall(this, 'bindRenderbuffer', t, idOf(r));
		if (t === E.RENDERBUFFER) states.get(this).renderbuffer = r ?? null;
	}
	deleteRenderbuffer(r) {
		if (!r) return;
		glCall(this, 'deleteRenderbuffer', idOf(r));
		const s = states.get(this);
		if (s.renderbuffer === r) s.renderbuffer = null;
	}
	isRenderbuffer(r) { return r instanceof WebGLRenderbuffer; }
	renderbufferStorage(t, f, w, h) {
		// The float formats come with the extensions that draw into them.
		const s = states.get(this), x = s.exts;
		if (f === 0x8814 && !x.WEBGL_color_buffer_float && !x.OES_texture_float
			|| f === 0x881A && !x.EXT_color_buffer_half_float && !x.OES_texture_half_float
			|| f === SRGB8_ALPHA8_EXT && !x.EXT_sRGB) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		if (t === E.RENDERBUFFER && s.renderbuffer) objs.get(s.renderbuffer).srgb = f === SRGB8_ALPHA8_EXT;
		glCall(this, 'renderbufferStorage', t, f, w, h, 0);
	}
	getRenderbufferParameter(t, p) { return glCall(this, 'renderbufferParameter', t, p) ?? null; }
}

// readPixels reads the w×h rectangle at x, y of what context c reads
// into out, a view of the type type asks, from element offset, its rows
// padded to PACK_ALIGNMENT.
function readPixels(c, x, y, w, hgt, format, type, out, offset) {
	const s = states.get(c);
	const want = { [E.UNSIGNED_BYTE]: Uint8Array, [E.FLOAT]: Float32Array, [E.INT]: Int32Array, [E.UNSIGNED_INT]: Uint32Array }[type];
	if (!ArrayBuffer.isView(out) || !want || !(out instanceof want)) {
		glCall(c, 'fail', want ? E.INVALID_OPERATION : E.INVALID_ENUM);
		return;
	}
	if (w < 0 || hgt < 0) {
		glCall(c, 'fail', E.INVALID_VALUE);
		return;
	}
	const r = glCall(c, 'readPixels', x, y, w, hgt, format, type);
	if (!r) return;
	const px = new Uint8Array(r), row = hgt ? px.length / hgt : 0;
	const a = s.packAlign, stride = Math.ceil(row / a) * a;
	const pk = s.pack ?? {};
	const rowLen = pk[0x0D02] ? Math.ceil(pk[0x0D02] * (row / Math.max(w, 1)) / a) * a : stride; // PACK_ROW_LENGTH
	const skip = (pk[0x0D03] ?? 0) * rowLen + (pk[0x0D04] ?? 0) * (row / Math.max(w, 1)); // PACK_SKIP_ROWS, PACK_SKIP_PIXELS
	const dst = new Uint8Array(out.buffer, out.byteOffset + offset * out.BYTES_PER_ELEMENT, out.byteLength - offset * out.BYTES_PER_ELEMENT);
	if (hgt && skip + (hgt - 1) * rowLen + row > dst.length) {
		glCall(c, 'fail', E.INVALID_OPERATION);
		return;
	}
	for (let i = 0; i < hgt; i++) dst.set(px.subarray(i * row, (i + 1) * row), skip + i * rowLen);
}

// attached records what attachment point at of the framebuffer bound to
// c now has.
function attached(c, at, a, t) {
	const s = states.get(c), f = t === 0x8CA8 ? s.readFramebuffer : s.framebuffer; // READ_FRAMEBUFFER
	if (!f) return;
	const atts = objs.get(f).atts;
	for (const p of at === E.DEPTH_STENCIL_ATTACHMENT ? [E.DEPTH_ATTACHMENT, E.STENCIL_ATTACHMENT] : [at]) {
		if (a) atts.set(p, a);
		else atts.delete(p);
	}
}
for (const [k, v] of Object.entries(E)) {
	Object.defineProperty(WebGLRenderingContext, k, { enumerable: true, value: v });
	Object.defineProperty(WebGLRenderingContext.prototype, k, { enumerable: true, value: v });
}
Object.defineProperty(WebGLRenderingContext.prototype, Symbol.toStringTag, { configurable: true, value: 'WebGLRenderingContext' });

// WebGL 2: WebGL2RenderingContext has WebGL 1's methods, some of which
// take more there, and its own.
const enums2 = `READ_BUFFER=0xC02 UNPACK_ROW_LENGTH=0xCF2 UNPACK_SKIP_ROWS=0xCF3 UNPACK_SKIP_PIXELS=0xCF4 PACK_ROW_LENGTH=0xD02
PACK_SKIP_ROWS=0xD03 PACK_SKIP_PIXELS=0xD04 COLOR=0x1800 DEPTH=0x1801 STENCIL=0x1802 RED=0x1903 RGB10_A2=0x8059
TEXTURE_BINDING_3D=0x806A UNPACK_SKIP_IMAGES=0x806D UNPACK_IMAGE_HEIGHT=0x806E TEXTURE_3D=0x806F
TEXTURE_WRAP_R=0x8072 MAX_3D_TEXTURE_SIZE=0x8073 UNSIGNED_INT_2_10_10_10_REV=0x8368 MAX_ELEMENTS_VERTICES=0x80E8
MAX_ELEMENTS_INDICES=0x80E9 TEXTURE_MIN_LOD=0x813A TEXTURE_MAX_LOD=0x813B TEXTURE_BASE_LEVEL=0x813C
TEXTURE_MAX_LEVEL=0x813D MIN=0x8007 MAX=0x8008 DEPTH_COMPONENT24=0x81A6 MAX_TEXTURE_LOD_BIAS=0x84FD
TEXTURE_COMPARE_MODE=0x884C TEXTURE_COMPARE_FUNC=0x884D CURRENT_QUERY=0x8865 QUERY_RESULT=0x8866
QUERY_RESULT_AVAILABLE=0x8867 STREAM_READ=0x88E1 STREAM_COPY=0x88E2 STATIC_READ=0x88E5 STATIC_COPY=0x88E6
DYNAMIC_READ=0x88E9 DYNAMIC_COPY=0x88EA MAX_DRAW_BUFFERS=0x8824 DRAW_BUFFER0=0x8825 DRAW_BUFFER1=0x8826
DRAW_BUFFER2=0x8827 DRAW_BUFFER3=0x8828 DRAW_BUFFER4=0x8829 DRAW_BUFFER5=0x882A DRAW_BUFFER6=0x882B
DRAW_BUFFER7=0x882C DRAW_BUFFER8=0x882D DRAW_BUFFER9=0x882E DRAW_BUFFER10=0x882F DRAW_BUFFER11=0x8830
DRAW_BUFFER12=0x8831 DRAW_BUFFER13=0x8832 DRAW_BUFFER14=0x8833 DRAW_BUFFER15=0x8834
MAX_FRAGMENT_UNIFORM_COMPONENTS=0x8B49 MAX_VERTEX_UNIFORM_COMPONENTS=0x8B4A SAMPLER_3D=0x8B5F
SAMPLER_2D_SHADOW=0x8B62 FRAGMENT_SHADER_DERIVATIVE_HINT=0x8B8B PIXEL_PACK_BUFFER=0x88EB
PIXEL_UNPACK_BUFFER=0x88EC PIXEL_PACK_BUFFER_BINDING=0x88ED PIXEL_UNPACK_BUFFER_BINDING=0x88EF SRGB=0x8C40
SRGB8=0x8C41 SRGB8_ALPHA8=0x8C43 COMPARE_REF_TO_TEXTURE=0x884E RGBA32F=0x8814 RGB32F=0x8815 RGBA16F=0x881A
RGB16F=0x881B VERTEX_ATTRIB_ARRAY_INTEGER=0x88FD MAX_ARRAY_TEXTURE_LAYERS=0x88FF MIN_PROGRAM_TEXEL_OFFSET=0x8904
MAX_PROGRAM_TEXEL_OFFSET=0x8905 MAX_VARYING_COMPONENTS=0x8B4B TEXTURE_2D_ARRAY=0x8C1A
TEXTURE_BINDING_2D_ARRAY=0x8C1D R11F_G11F_B10F=0x8C3A UNSIGNED_INT_10F_11F_11F_REV=0x8C3B RGB9_E5=0x8C3D
UNSIGNED_INT_5_9_9_9_REV=0x8C3E TRANSFORM_FEEDBACK_BUFFER_MODE=0x8C7F
MAX_TRANSFORM_FEEDBACK_SEPARATE_COMPONENTS=0x8C80 TRANSFORM_FEEDBACK_VARYINGS=0x8C83
TRANSFORM_FEEDBACK_BUFFER_START=0x8C84 TRANSFORM_FEEDBACK_BUFFER_SIZE=0x8C85
TRANSFORM_FEEDBACK_PRIMITIVES_WRITTEN=0x8C88 RASTERIZER_DISCARD=0x8C89
MAX_TRANSFORM_FEEDBACK_INTERLEAVED_COMPONENTS=0x8C8A MAX_TRANSFORM_FEEDBACK_SEPARATE_ATTRIBS=0x8C8B
INTERLEAVED_ATTRIBS=0x8C8C SEPARATE_ATTRIBS=0x8C8D TRANSFORM_FEEDBACK_BUFFER=0x8C8E
TRANSFORM_FEEDBACK_BUFFER_BINDING=0x8C8F RGBA32UI=0x8D70 RGB32UI=0x8D71 RGBA16UI=0x8D76 RGB16UI=0x8D77
RGBA8UI=0x8D7C RGB8UI=0x8D7D RGBA32I=0x8D82 RGB32I=0x8D83 RGBA16I=0x8D88 RGB16I=0x8D89 RGBA8I=0x8D8E
RGB8I=0x8D8F RED_INTEGER=0x8D94 RGB_INTEGER=0x8D98 RGBA_INTEGER=0x8D99 SAMPLER_2D_ARRAY=0x8DC1
SAMPLER_2D_ARRAY_SHADOW=0x8DC4 SAMPLER_CUBE_SHADOW=0x8DC5 UNSIGNED_INT_VEC2=0x8DC6 UNSIGNED_INT_VEC3=0x8DC7
UNSIGNED_INT_VEC4=0x8DC8 INT_SAMPLER_2D=0x8DCA INT_SAMPLER_3D=0x8DCB INT_SAMPLER_CUBE=0x8DCC
INT_SAMPLER_2D_ARRAY=0x8DCF UNSIGNED_INT_SAMPLER_2D=0x8DD2 UNSIGNED_INT_SAMPLER_3D=0x8DD3
UNSIGNED_INT_SAMPLER_CUBE=0x8DD4 UNSIGNED_INT_SAMPLER_2D_ARRAY=0x8DD7 DEPTH_COMPONENT32F=0x8CAC
DEPTH32F_STENCIL8=0x8CAD FLOAT_32_UNSIGNED_INT_24_8_REV=0x8DAD FRAMEBUFFER_ATTACHMENT_COLOR_ENCODING=0x8210
FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE=0x8211 FRAMEBUFFER_ATTACHMENT_RED_SIZE=0x8212
FRAMEBUFFER_ATTACHMENT_GREEN_SIZE=0x8213 FRAMEBUFFER_ATTACHMENT_BLUE_SIZE=0x8214
FRAMEBUFFER_ATTACHMENT_ALPHA_SIZE=0x8215 FRAMEBUFFER_ATTACHMENT_DEPTH_SIZE=0x8216
FRAMEBUFFER_ATTACHMENT_STENCIL_SIZE=0x8217 FRAMEBUFFER_DEFAULT=0x8218 UNSIGNED_INT_24_8=0x84FA
DEPTH24_STENCIL8=0x88F0 UNSIGNED_NORMALIZED=0x8C17 DRAW_FRAMEBUFFER_BINDING=0x8CA6 READ_FRAMEBUFFER=0x8CA8
DRAW_FRAMEBUFFER=0x8CA9 READ_FRAMEBUFFER_BINDING=0x8CAA RENDERBUFFER_SAMPLES=0x8CAB
FRAMEBUFFER_ATTACHMENT_TEXTURE_LAYER=0x8CD4 MAX_COLOR_ATTACHMENTS=0x8CDF COLOR_ATTACHMENT1=0x8CE1
COLOR_ATTACHMENT2=0x8CE2 COLOR_ATTACHMENT3=0x8CE3 COLOR_ATTACHMENT4=0x8CE4 COLOR_ATTACHMENT5=0x8CE5
COLOR_ATTACHMENT6=0x8CE6 COLOR_ATTACHMENT7=0x8CE7 COLOR_ATTACHMENT8=0x8CE8 COLOR_ATTACHMENT9=0x8CE9
COLOR_ATTACHMENT10=0x8CEA COLOR_ATTACHMENT11=0x8CEB COLOR_ATTACHMENT12=0x8CEC COLOR_ATTACHMENT13=0x8CED
COLOR_ATTACHMENT14=0x8CEE COLOR_ATTACHMENT15=0x8CEF FRAMEBUFFER_INCOMPLETE_MULTISAMPLE=0x8D56 MAX_SAMPLES=0x8D57
HALF_FLOAT=0x140B RG=0x8227 RG_INTEGER=0x8228 R8=0x8229 RG8=0x822B R16F=0x822D R32F=0x822E RG16F=0x822F
RG32F=0x8230 R8I=0x8231 R8UI=0x8232 R16I=0x8233 R16UI=0x8234 R32I=0x8235 R32UI=0x8236 RG8I=0x8237 RG8UI=0x8238
RG16I=0x8239 RG16UI=0x823A RG32I=0x823B RG32UI=0x823C VERTEX_ARRAY_BINDING=0x85B5 R8_SNORM=0x8F94
RG8_SNORM=0x8F95 RGB8_SNORM=0x8F96 RGBA8_SNORM=0x8F97 SIGNED_NORMALIZED=0x8F9C COPY_READ_BUFFER=0x8F36
COPY_WRITE_BUFFER=0x8F37 COPY_READ_BUFFER_BINDING=0x8F36 COPY_WRITE_BUFFER_BINDING=0x8F37 UNIFORM_BUFFER=0x8A11
UNIFORM_BUFFER_BINDING=0x8A28 UNIFORM_BUFFER_START=0x8A29 UNIFORM_BUFFER_SIZE=0x8A2A
MAX_VERTEX_UNIFORM_BLOCKS=0x8A2B MAX_FRAGMENT_UNIFORM_BLOCKS=0x8A2D MAX_COMBINED_UNIFORM_BLOCKS=0x8A2E
MAX_UNIFORM_BUFFER_BINDINGS=0x8A2F MAX_UNIFORM_BLOCK_SIZE=0x8A30 MAX_COMBINED_VERTEX_UNIFORM_COMPONENTS=0x8A31
MAX_COMBINED_FRAGMENT_UNIFORM_COMPONENTS=0x8A33 UNIFORM_BUFFER_OFFSET_ALIGNMENT=0x8A34
ACTIVE_UNIFORM_BLOCKS=0x8A36 UNIFORM_TYPE=0x8A37 UNIFORM_SIZE=0x8A38 UNIFORM_BLOCK_INDEX=0x8A3A
UNIFORM_OFFSET=0x8A3B UNIFORM_ARRAY_STRIDE=0x8A3C UNIFORM_MATRIX_STRIDE=0x8A3D UNIFORM_IS_ROW_MAJOR=0x8A3E
UNIFORM_BLOCK_BINDING=0x8A3F UNIFORM_BLOCK_DATA_SIZE=0x8A40 UNIFORM_BLOCK_ACTIVE_UNIFORMS=0x8A42
UNIFORM_BLOCK_ACTIVE_UNIFORM_INDICES=0x8A43 UNIFORM_BLOCK_REFERENCED_BY_VERTEX_SHADER=0x8A44
UNIFORM_BLOCK_REFERENCED_BY_FRAGMENT_SHADER=0x8A46 INVALID_INDEX=0xFFFFFFFF MAX_VERTEX_OUTPUT_COMPONENTS=0x9122
MAX_FRAGMENT_INPUT_COMPONENTS=0x9125 MAX_SERVER_WAIT_TIMEOUT=0x9111 OBJECT_TYPE=0x9112 SYNC_CONDITION=0x9113
SYNC_STATUS=0x9114 SYNC_FLAGS=0x9115 SYNC_FENCE=0x9116 SYNC_GPU_COMMANDS_COMPLETE=0x9117 UNSIGNALED=0x9118
SIGNALED=0x9119 ALREADY_SIGNALED=0x911A TIMEOUT_EXPIRED=0x911B CONDITION_SATISFIED=0x911C WAIT_FAILED=0x911D
SYNC_FLUSH_COMMANDS_BIT=0x1 VERTEX_ATTRIB_ARRAY_DIVISOR=0x88FE ANY_SAMPLES_PASSED=0x8C2F
ANY_SAMPLES_PASSED_CONSERVATIVE=0x8D6A SAMPLER_BINDING=0x8919 RGB10_A2UI=0x906F INT_2_10_10_10_REV=0x8D9F
TRANSFORM_FEEDBACK=0x8E22 TRANSFORM_FEEDBACK_PAUSED=0x8E23 TRANSFORM_FEEDBACK_ACTIVE=0x8E24
TRANSFORM_FEEDBACK_BINDING=0x8E25 TEXTURE_IMMUTABLE_FORMAT=0x912F MAX_ELEMENT_INDEX=0x8D6B
TEXTURE_IMMUTABLE_LEVELS=0x82DF TIMEOUT_IGNORED=-1 MAX_CLIENT_WAIT_TIMEOUT_WEBGL=0x9247`;
const E2 = {};
for (const kv of enums2.split(/\s+/)) {
	const [k, v] = kv.split('=');
	E2[k] = Number(v);
}
Object.assign(types, { uint: E.UNSIGNED_INT, uvec2: 0x8DC6, uvec3: 0x8DC7, uvec4: 0x8DC8, mat2x2: E.FLOAT_MAT2, mat3x3: E.FLOAT_MAT3,
	mat4x4: E.FLOAT_MAT4, mat2x3: 0x8B65, mat2x4: 0x8B66, mat3x2: 0x8B67, mat3x4: 0x8B68, mat4x2: 0x8B69, mat4x3: 0x8B6A,
	sampler3D: 0x8B5F, sampler2DShadow: 0x8B62, sampler2DArray: 0x8DC1, sampler2DArrayShadow: 0x8DC4, samplerCubeShadow: 0x8DC5,
	isampler2D: 0x8DCA, isampler3D: 0x8DCB, isamplerCube: 0x8DCC, isampler2DArray: 0x8DCF, usampler2D: 0x8DD2,
	usampler3D: 0x8DD3, usamplerCube: 0x8DD4, usampler2DArray: 0x8DD7 });
const WebGLVertexArrayObject = object('WebGLVertexArrayObject'), WebGLSampler = object('WebGLSampler'),
	WebGLQuery = object('WebGLQuery'), WebGLSync = object('WebGLSync'), WebGLTransformFeedback = object('WebGLTransformFeedback');

// The array view a type's pixels come in, in WebGL 2.
const pixelArray = {
	[E.UNSIGNED_BYTE]: [Uint8Array, Uint8ClampedArray], [E.BYTE]: [Int8Array], [E.UNSIGNED_SHORT]: [Uint16Array],
	[E.SHORT]: [Int16Array], [E.UNSIGNED_INT]: [Uint32Array], [E.INT]: [Int32Array], [E.FLOAT]: [Float32Array],
	[E2.HALF_FLOAT]: [Uint16Array], [E.UNSIGNED_SHORT_5_6_5]: [Uint16Array], [E.UNSIGNED_SHORT_4_4_4_4]: [Uint16Array],
	[E.UNSIGNED_SHORT_5_5_5_1]: [Uint16Array], [E2.UNSIGNED_INT_2_10_10_10_REV]: [Uint32Array],
	[E2.UNSIGNED_INT_10F_11F_11F_REV]: [Uint32Array], [E2.UNSIGNED_INT_5_9_9_9_REV]: [Uint32Array],
	[E2.UNSIGNED_INT_24_8]: [Uint32Array], [E2.FLOAT_32_UNSIGNED_INT_24_8_REV]: [],
};
// view is the bytes of v from element offset, or of length elements of
// them if it is not 0.
function viewBytes(v, offset = 0, length = 0) {
	const n = v.BYTES_PER_ELEMENT ?? 1;
	const end = length ? offset + length : v.length ?? v.byteLength;
	if (offset > (v.length ?? v.byteLength) || end > (v.length ?? v.byteLength)) return null;
	return new Uint8Array(v.buffer, v.byteOffset + offset * n, (end - offset) * n);
}
// texImage2 loads into the bound texture of WebGL 2 context c the pixels
// the arguments a after the image's size and format and type give: an
// array with an offset, null, a pixel unpack buffer's offset, or an image
// source.
function texImage2(c, op, target, level, internal, x, y, z, w, hgt, d, format, type, a) {
	const s = states.get(c);
	if (!(type in pixelArray)) {
		glCall(c, 'fail', E.INVALID_ENUM);
		return;
	}
	const call = (w, hgt, d, kind, src) => glCall(c, op, target, level, internal, x, y, z, w, hgt, d, format, type, kind, src);
	const pbo = s.buffers[E2.PIXEL_UNPACK_BUFFER];
	const [src, off = 0] = a;
	if (typeof src === 'number' || src === undefined && pbo) {
		if (!pbo) {
			glCall(c, 'fail', E.INVALID_OPERATION);
			return;
		}
		const data = glCall(c, 'getBufferSubData', E2.PIXEL_UNPACK_BUFFER, +src || 0, -1);
		if (!data) return;
		call(w, hgt, d, 'data', new Uint8Array(data));
		return;
	}
	if (pbo) {
		glCall(c, 'fail', E.INVALID_OPERATION);
		return;
	}
	if (src === null || src === undefined) {
		call(w, hgt, d, 'data', null);
		return;
	}
	if (ArrayBuffer.isView(src)) {
		if (!pixelArray[type].some(k => src instanceof k)) {
			glCall(c, 'fail', E.INVALID_OPERATION);
			return;
		}
		const b = viewBytes(src, off);
		if (!b) {
			glCall(c, 'fail', E.INVALID_VALUE);
			return;
		}
		call(w, hgt, d, 'data', b);
		return;
	}
	if (op === 'texImage' && (w || hgt) || d > 1) {
		// A source's own size, as texImage3D gives it, must be its size.
		texSource(c, src, (sw, sh) => sw === w && sh === hgt, (sw, sh, kind, ref) => call(sw, sh, 1, kind, ref));
		return;
	}
	texSource(c, src, () => true, (sw, sh, kind, ref) => call(sw, sh, 1, kind, ref));
}
// texSource passes image source src of context c to load, with its size,
// kind and handle or bytes, if fits takes the size; throwing as Chrome
// does for cross-origin sources.
function texSource(c, src, fits, load) {
	const crossOrigin = msg => new g.DOMException(`Failed to execute 'texImage2D' on 'WebGL2RenderingContext': ${msg}`, 'SecurityError');
	if (src instanceof g.HTMLImageElement && h.cvImageSize('image', api.ref(src))?.[2] === false)
		throw crossOrigin('The image element contains cross-origin data, and may not be loaded.');
	if ((src instanceof g.HTMLCanvasElement || shared.offscreenOf?.(src)) && shared.taintedCanvas?.(src)) throw crossOrigin('Tainted canvases may not be loaded.');
	src = shared.offscreenOf?.(src) ?? src;
	if (src instanceof g.ImageData) {
		load(src.width, src.height, 'bytes', src.data);
	} else if (src instanceof g.HTMLImageElement) {
		load(0, 0, 'image', api.ref(src));
	} else if (src instanceof g.HTMLCanvasElement) {
		load(0, 0, 'canvas', api.ref(src));
	} else if (g.HTMLVideoElement && src instanceof g.HTMLVideoElement) {
		const v = shared.videoImage?.(src);
		if (v?.[2]) throw crossOrigin('The video element contains cross-origin data, and may not be loaded.');
		if (v) load(0, 0, 'video', api.ref(src));
	} else if (g.ImageBitmap && src instanceof g.ImageBitmap) {
		const b = shared.bitmapOf?.(src), s = states.get(c);
		if (!b) return;
		if (b.tainted) throw crossOrigin('The ImageBitmap contains cross-origin data, and may not be loaded.');
		if (s.flipY || s.premul !== !!b.premul) glCall(c, 'pixelStore', false, !!b.premul);
		load(b.width, b.height, 'bytes', b.data);
		if (s.flipY || s.premul !== !!b.premul) glCall(c, 'pixelStore', s.flipY, s.premul);
	} else {
		throw new TypeError("Failed to execute 'texImage2D' on 'WebGL2RenderingContext': Overload resolution failed.");
	}
}
// uniformArray is v from element offset, length elements of it if not 0.
function uniformArray(c, v, cls, offset = 0, length = 0) {
	const a = v instanceof cls ? v : new cls(v);
	const end = length ? offset + length : a.length;
	if (offset < 0 || end > a.length || offset > a.length) {
		glCall(c, 'fail', E.INVALID_VALUE);
		return null;
	}
	return offset || length ? a.subarray(offset, end) : a;
}
// transposed is the columns of m, rows×cols matrices stored by rows.
function transposed(m, cols, rows) {
	const out = new Float32Array(m.length);
	for (let k = 0; k + cols * rows <= m.length; k += cols * rows)
		for (let r = 0; r < rows; r++) for (let col = 0; col < cols; col++) out[k + col * rows + r] = m[k + r * cols + col];
	return out;
}
const matrixShape = { 2: [2, 2], 3: [3, 3], 4: [4, 4], '2x3': [2, 3], '2x4': [2, 4], '3x2': [3, 2], '3x4': [3, 4], '4x2': [4, 2], '4x3': [4, 3] };
const gl1 = WebGLRenderingContext.prototype;

class WebGL2RenderingContext {
	constructor(t, canvas, attrs, shown) {
		if (t !== token) api.illegal('WebGL2RenderingContext');
		const s = newState(canvas, attrs, shown);
		Object.assign(s, { gl2: true, pack: {}, tex3d: [], texArrays: [], samplers: [], readFramebuffer: null, vao: null,
			defaultVAO: { elem: null }, indexed: {}, queries: {}, tf: null, draws: 0 });
		for (const t of [E2.COPY_READ_BUFFER, E2.COPY_WRITE_BUFFER, E2.UNIFORM_BUFFER, E2.PIXEL_PACK_BUFFER, E2.PIXEL_UNPACK_BUFFER,
			E2.TRANSFORM_FEEDBACK_BUFFER]) s.buffers[t] = null;
		states.set(this, s);
	}
	getSupportedExtensions() {
		const l = ['EXT_color_buffer_float', 'EXT_color_buffer_half_float', 'EXT_float_blend', 'WEBGL_lose_context'];
		if (glCall(this, 'floatLinear')) l.splice(3, 0, 'OES_texture_float_linear');
		return l;
	}
	getExtension(name) {
		const s = states.get(this);
		name = String(name);
		if (s.exts[name]) return s.exts[name];
		let e = null;
		switch (name) {
		case 'EXT_color_buffer_float':
			glCall(this, 'colorBufferFloat');
			e = {};
			break;
		case 'EXT_color_buffer_half_float':
			e = { RGBA16F_EXT: 0x881A, RGB16F_EXT: 0x881B, FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE_EXT: 0x8211, UNSIGNED_NORMALIZED_EXT: 0x8C17 };
			break;
		case 'EXT_float_blend':
			e = {};
			break;
		case 'OES_texture_float_linear':
			e = glCall(this, 'enableLinear', E.FLOAT) ? {} : null;
			break;
		case 'WEBGL_lose_context':
			e = { loseContext() {}, restoreContext() {} };
			break;
		}
		if (e) s.exts[name] = e;
		return e;
	}
	getParameter(p) {
		const s = states.get(this);
		switch (p) {
		case E.VERSION: return 'WebGL 2.0 (OpenGL ES 3.0 Chromium)';
		case E.SHADING_LANGUAGE_VERSION: return 'WebGL GLSL ES 3.00 (OpenGL ES GLSL ES 3.0 Chromium)';
		case E.MAX_VARYING_VECTORS: return 31;
		case E.MAX_COMBINED_TEXTURE_IMAGE_UNITS: return 64;
		case E.MAX_VERTEX_TEXTURE_IMAGE_UNITS: case E.MAX_TEXTURE_IMAGE_UNITS: return 32;
		case E.MAX_FRAGMENT_UNIFORM_VECTORS: return 4096;
		case E.MAX_CUBE_MAP_TEXTURE_SIZE: return 16384;
		case E.ALIASED_POINT_SIZE_RANGE: return new Float32Array([1, 1023]);
		case E.SAMPLES: return glCall(this, 'samples');
		case E.SAMPLE_BUFFERS: return glCall(this, 'samples') ? 1 : 0;
		case E.SUBPIXEL_BITS: return 4;
		case E.FRAMEBUFFER_BINDING: return s.framebuffer;
		case E2.READ_FRAMEBUFFER_BINDING: return s.readFramebuffer;
		case E2.READ_BUFFER: return glCall(this, 'readBufferOf');
		case E2.UNPACK_ROW_LENGTH: return s.unpack.rowLength;
		case E2.UNPACK_SKIP_ROWS: return s.unpack.skipRows;
		case E2.UNPACK_SKIP_PIXELS: return s.unpack.skipPixels;
		case E2.UNPACK_SKIP_IMAGES: return s.unpack.skipImages;
		case E2.UNPACK_IMAGE_HEIGHT: return s.unpack.imageHeight;
		case E2.PACK_ROW_LENGTH: case E2.PACK_SKIP_ROWS: case E2.PACK_SKIP_PIXELS: return s.pack[p] ?? 0;
		case E2.TEXTURE_BINDING_3D: return s.tex3d[s.unit] ?? null;
		case E2.TEXTURE_BINDING_2D_ARRAY: return s.texArrays[s.unit] ?? null;
		case E2.MAX_3D_TEXTURE_SIZE: case E2.MAX_ARRAY_TEXTURE_LAYERS: return 2048;
		case E2.MAX_ELEMENTS_VERTICES: case E2.MAX_ELEMENTS_INDICES: return 2147483647;
		case E2.MAX_TEXTURE_LOD_BIAS: return 15;
		case E2.MAX_DRAW_BUFFERS: case E2.MAX_COLOR_ATTACHMENTS: return 6;
		case E2.MAX_FRAGMENT_UNIFORM_COMPONENTS: case E2.MAX_VERTEX_UNIFORM_COMPONENTS: return 16384;
		case E2.FRAGMENT_SHADER_DERIVATIVE_HINT: return E.DONT_CARE;
		case E2.PIXEL_PACK_BUFFER_BINDING: return s.buffers[E2.PIXEL_PACK_BUFFER];
		case E2.PIXEL_UNPACK_BUFFER_BINDING: return s.buffers[E2.PIXEL_UNPACK_BUFFER];
		case E2.MIN_PROGRAM_TEXEL_OFFSET: return -8;
		case E2.MAX_PROGRAM_TEXEL_OFFSET: return 7;
		case E2.MAX_VARYING_COMPONENTS: return 124;
		case E2.MAX_TRANSFORM_FEEDBACK_SEPARATE_COMPONENTS: case E2.MAX_TRANSFORM_FEEDBACK_SEPARATE_ATTRIBS: return 4;
		case E2.MAX_TRANSFORM_FEEDBACK_INTERLEAVED_COMPONENTS: return 128;
		case E2.RASTERIZER_DISCARD: return s.enabled.has(p);
		case E2.TRANSFORM_FEEDBACK_BUFFER_BINDING: return s.buffers[E2.TRANSFORM_FEEDBACK_BUFFER];
		case E2.MAX_SAMPLES: return 4;
		case E2.VERTEX_ARRAY_BINDING: return s.vao;
		case E2.COPY_READ_BUFFER_BINDING: return s.buffers[E2.COPY_READ_BUFFER];
		case E2.COPY_WRITE_BUFFER_BINDING: return s.buffers[E2.COPY_WRITE_BUFFER];
		case E2.UNIFORM_BUFFER_BINDING: return s.buffers[E2.UNIFORM_BUFFER];
		case E2.MAX_VERTEX_UNIFORM_BLOCKS: case E2.MAX_FRAGMENT_UNIFORM_BLOCKS: return 14;
		case E2.MAX_COMBINED_UNIFORM_BLOCKS: return 60;
		case E2.MAX_UNIFORM_BUFFER_BINDINGS: return 72;
		case E2.MAX_UNIFORM_BLOCK_SIZE: return 65536;
		case E2.MAX_COMBINED_VERTEX_UNIFORM_COMPONENTS: case E2.MAX_COMBINED_FRAGMENT_UNIFORM_COMPONENTS: return 245760;
		case E2.UNIFORM_BUFFER_OFFSET_ALIGNMENT: return 256;
		case E2.MAX_VERTEX_OUTPUT_COMPONENTS: case E2.MAX_FRAGMENT_INPUT_COMPONENTS: return 128;
		case E2.MAX_SERVER_WAIT_TIMEOUT: case E2.MAX_CLIENT_WAIT_TIMEOUT_WEBGL: return 0;
		case E2.SAMPLER_BINDING: return s.samplers[s.unit] ?? null;
		case E2.TRANSFORM_FEEDBACK_PAUSED: return !!tfOf(s).paused;
		case E2.TRANSFORM_FEEDBACK_ACTIVE: return !!tfOf(s).active;
		case E2.TRANSFORM_FEEDBACK_BINDING: return s.tf;
		case E2.MAX_ELEMENT_INDEX: return 1073741823;
		}
		if (p >= E2.DRAW_BUFFER0 && p < E2.DRAW_BUFFER0 + 6) return glCall(this, 'drawBuffer', p - E2.DRAW_BUFFER0);
		return gl1.getParameter.call(this, p);
	}
	getIndexedParameter(target, index) {
		const uniform = [E2.UNIFORM_BUFFER_BINDING, E2.UNIFORM_BUFFER_START, E2.UNIFORM_BUFFER_SIZE].includes(target);
		const s = states.get(this);
		const b = uniform ? s.indexed[E2.UNIFORM_BUFFER_BINDING]?.[index] : tfOf(s).bindings[index];
		switch (target) {
		case E2.UNIFORM_BUFFER_BINDING: case E2.TRANSFORM_FEEDBACK_BUFFER_BINDING:
			return b?.buffer ?? null;
		case E2.UNIFORM_BUFFER_START: case E2.TRANSFORM_FEEDBACK_BUFFER_START:
			return b?.offset ?? 0;
		case E2.UNIFORM_BUFFER_SIZE: case E2.TRANSFORM_FEEDBACK_BUFFER_SIZE:
			return b?.size ?? 0;
		}
		glCall(this, 'fail', E.INVALID_ENUM);
		return null;
	}
	enable(c) {
		if (c === E2.RASTERIZER_DISCARD) states.get(this).enabled.add(c);
		else gl1.enable.call(this, c);
	}
	disable(c) {
		if (c === E2.RASTERIZER_DISCARD) states.get(this).enabled.delete(c);
		else gl1.disable.call(this, c);
	}
	clear(mask) { if (!states.get(this).enabled.has(E2.RASTERIZER_DISCARD)) gl1.clear.call(this, mask); }

	// Buffers.
	bindBuffer(t, b) {
		const s = states.get(this);
		if (!(t in s.buffers)) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		// A buffer transform feedback writes to is bound to nothing else.
		if (b && t !== E2.TRANSFORM_FEEDBACK_BUFFER && (s.buffers[E2.TRANSFORM_FEEDBACK_BUFFER] === b || tfOf(s).bindings.some(r => r?.buffer === b))) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		s.buffers[t] = b ?? null;
		glCall(this, 'bindBuffer', t, idOf(b));
	}
	bindBufferBase(t, i, b) { bindRange(this, t, i, b, 0, 0); }
	bindBufferRange(t, i, b, offset, size) {
		if (b && size <= 0) glCall(this, 'fail', E.INVALID_VALUE);
		else bindRange(this, t, i, b, offset, size);
	}
	bufferData(t, data, usage, srcOffset = 0, length = 0) {
		if (ArrayBuffer.isView(data) && (srcOffset || length)) {
			const b = viewBytes(data, srcOffset, length);
			if (!b) glCall(this, 'fail', E.INVALID_VALUE);
			else glCall(this, 'bufferData', t, b, 0);
			return;
		}
		gl1.bufferData.call(this, t, data, usage);
	}
	bufferSubData(t, offset, data, srcOffset = 0, length = 0) {
		if (ArrayBuffer.isView(data) && (srcOffset || length)) {
			const b = viewBytes(data, srcOffset, length);
			if (!b) glCall(this, 'fail', E.INVALID_VALUE);
			else glCall(this, 'bufferSubData', t, offset, b);
			return;
		}
		gl1.bufferSubData.call(this, t, offset, data);
	}
	getBufferSubData(t, offset, dst, dstOffset = 0, length = 0) {
		const b = ArrayBuffer.isView(dst) && viewBytes(dst, dstOffset, length);
		if (!b) {
			glCall(this, 'fail', E.INVALID_VALUE);
			return;
		}
		const r = glCall(this, 'getBufferSubData', t, offset, b.length);
		if (r) b.set(new Uint8Array(r));
	}
	copyBufferSubData(rt, wt, ro, wo, size) { glCall(this, 'copyBufferSubData', rt, wt, ro, wo, size); }

	// Vertex arrays and attributes.
	createVertexArray() { return make(WebGLVertexArrayObject, glCall(this, 'createVertexArray'), { elem: null }); }
	deleteVertexArray(v) {
		if (!v) return;
		const s = states.get(this);
		if (s.vao === v) this.bindVertexArray(null);
		glCall(this, 'deleteVertexArray', idOf(v));
		objs.get(v).deleted = true;
	}
	isVertexArray(v) { return v instanceof WebGLVertexArrayObject && !objs.get(v).deleted && !!objs.get(v).bound; }
	bindVertexArray(v) {
		const s = states.get(this);
		const to = v ? objs.get(v) : s.defaultVAO;
		(s.vao ? objs.get(s.vao) : s.defaultVAO).elem = s.buffers[E.ELEMENT_ARRAY_BUFFER];
		glCall(this, 'bindVertexArray', idOf(v));
		s.buffers[E.ELEMENT_ARRAY_BUFFER] = to.elem;
		to.bound = true;
		s.vao = v ?? null;
	}
	vertexAttribDivisor(i, d) { glCall(this, 'attribDivisor', i, d); }
	vertexAttribIPointer(i, size, type, stride, offset) { glCall(this, 'attribIPointer', i, size, type, stride, offset); }
	vertexAttribI4i(i, x, y, z, w) { glCall(this, 'attribI', i, x | 0, y | 0, z | 0, w | 0, false); }
	vertexAttribI4ui(i, x, y, z, w) { glCall(this, 'attribI', i, x >>> 0, y >>> 0, z >>> 0, w >>> 0, true); }
	vertexAttribI4iv(i, v) { this.vertexAttribI4i(i, v[0], v[1], v[2], v[3]); }
	vertexAttribI4uiv(i, v) { this.vertexAttribI4ui(i, v[0], v[1], v[2], v[3]); }

	// Drawing.
	drawArrays(mode, first, count) { this.drawArraysInstanced(mode, first, count, 1); }
	drawElements(mode, count, type, offset) { this.drawElementsInstanced(mode, count, type, offset, 1); }
	drawArraysInstanced(mode, first, count, n) {
		const s = states.get(this), o = tfOf(s);
		if (o.active && !o.paused) {
			if (mode !== o.mode) {
				glCall(this, 'fail', E.INVALID_OPERATION);
				return;
			}
			const binds = [];
			for (let i = 0; i < (o.separate ? o.k : 1); i++) {
				const r = o.bindings[i];
				binds.push(idOf(r?.buffer), r?.offset ?? 0, r?.size ?? 0);
			}
			const w = glCall(this, 'capture', mode, first | 0, count | 0, n | 0, new Int32Array(binds), o.written);
			if (w < 0) return;
			o.written += w;
			s.primitives = (s.primitives ?? 0) + w / (mode === E.TRIANGLES ? 3 : mode === E.LINES ? 2 : 1);
		}
		if (s.enabled.has(E2.RASTERIZER_DISCARD)) return;
		s.draws++;
		glCall(this, 'draw', mode, first, count, false, 0, n);
	}
	drawElementsInstanced(mode, count, type, offset, n) {
		const s = states.get(this), o = tfOf(s);
		if (o.active && !o.paused) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		if (s.enabled.has(E2.RASTERIZER_DISCARD)) return;
		s.draws++;
		glCall(this, 'draw', mode, offset, count, true, type, n);
	}
	drawRangeElements(mode, start, end, count, type, offset) {
		if (end < start) glCall(this, 'fail', E.INVALID_VALUE);
		else this.drawElementsInstanced(mode, count, type, offset, 1);
	}
	drawBuffers(bufs) { glCall(this, 'drawBuffers', new Int32Array([...bufs].map(b => b >>> 0))); }
	readBuffer(src) { glCall(this, 'readBuffer', src); }
	clearBufferfv(buffer, i, v, off = 0) { clearBuffer(this, buffer, i, 'f', v, off); }
	clearBufferiv(buffer, i, v, off = 0) { clearBuffer(this, buffer, i, 'i', v, off); }
	clearBufferuiv(buffer, i, v, off = 0) { clearBuffer(this, buffer, i, 'u', v, off); }
	clearBufferfi(buffer, i, depth, stencil) {
		if (buffer !== E.DEPTH_STENCIL) glCall(this, 'fail', E.INVALID_ENUM);
		else if (!states.get(this).enabled.has(E2.RASTERIZER_DISCARD)) glCall(this, 'clearBuffer', buffer, i, 'f', 0, 0, 0, 0, +depth, stencil | 0);
	}
	readPixels(x, y, w, hgt, format, type, out, offset = 0) {
		const s = states.get(this), pbo = s.buffers[E2.PIXEL_PACK_BUFFER];
		if ((typeof out === 'number') !== !!pbo) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		if (pbo) {
			const at = +out || 0;
			if (at < 0) {
				glCall(this, 'fail', E.INVALID_VALUE);
				return;
			}
			const T = { [E.UNSIGNED_BYTE]: Uint8Array, [E.FLOAT]: Float32Array, [E.INT]: Int32Array, [E.UNSIGNED_INT]: Uint32Array }[type];
			if (T && at % T.BYTES_PER_ELEMENT) {
				glCall(this, 'fail', E.INVALID_OPERATION);
				return;
			}
			const buf = new Uint8Array(glCall(this, 'getBufferSubData', E2.PIXEL_PACK_BUFFER, 0, -1) ?? new ArrayBuffer(0));
			const view = T ? new T(buf.buffer, 0, buf.length / T.BYTES_PER_ELEMENT | 0) : buf;
			const before = glCall(this, 'error');
			readPixels(this, x | 0, y | 0, w | 0, hgt | 0, format, type, view, T ? at / T.BYTES_PER_ELEMENT : at);
			const err = glCall(this, 'error');
			if (before) glCall(this, 'fail', before);
			if (err) glCall(this, 'fail', err);
			else glCall(this, 'bufferSubData', E2.PIXEL_PACK_BUFFER, 0, buf);
			return;
		}
		if (!out) {
			glCall(this, 'fail', E.INVALID_VALUE);
			return;
		}
		readPixels(this, x | 0, y | 0, w | 0, hgt | 0, format, type, out, offset);
	}
	blitFramebuffer(sx0, sy0, sx1, sy1, dx0, dy0, dx1, dy1, mask, filter) {
		glCall(this, 'blitFramebuffer', sx0 | 0, sy0 | 0, sx1 | 0, sy1 | 0, dx0 | 0, dy0 | 0, dx1 | 0, dy1 | 0, mask >>> 0, filter >>> 0);
	}
	invalidateFramebuffer() {}
	invalidateSubFramebuffer() {}

	// Uniforms.
	uniform1fv(l, v, o, n) { const a = uniformArray(this, v, Float32Array, o, n); if (a) uniformF(this, l, a); }
	uniform2fv(l, v, o, n) { this.uniform1fv(l, v, o, n); }
	uniform3fv(l, v, o, n) { this.uniform1fv(l, v, o, n); }
	uniform4fv(l, v, o, n) { this.uniform1fv(l, v, o, n); }
	uniform1iv(l, v, o, n) { const a = uniformArray(this, v, Int32Array, o, n); if (a) uniformI(this, l, a); }
	uniform2iv(l, v, o, n) { this.uniform1iv(l, v, o, n); }
	uniform3iv(l, v, o, n) { this.uniform1iv(l, v, o, n); }
	uniform4iv(l, v, o, n) { this.uniform1iv(l, v, o, n); }
	uniform1ui(l, x) { uniform(this, 'uniformi', l, new Int32Array(new Uint32Array([x]).buffer)); }
	uniform2ui(l, x, y) { uniform(this, 'uniformi', l, new Int32Array(new Uint32Array([x, y]).buffer)); }
	uniform3ui(l, x, y, z) { uniform(this, 'uniformi', l, new Int32Array(new Uint32Array([x, y, z]).buffer)); }
	uniform4ui(l, x, y, z, w) { uniform(this, 'uniformi', l, new Int32Array(new Uint32Array([x, y, z, w]).buffer)); }
	uniform1uiv(l, v, o, n) {
		const a = uniformArray(this, v, Uint32Array, o, n);
		if (a) uniform(this, 'uniformi', l, new Int32Array(a.buffer, a.byteOffset, a.length));
	}
	uniform2uiv(l, v, o, n) { this.uniform1uiv(l, v, o, n); }
	uniform3uiv(l, v, o, n) { this.uniform1uiv(l, v, o, n); }
	uniform4uiv(l, v, o, n) { this.uniform1uiv(l, v, o, n); }
	getFragDataLocation(p, name) { return glCall(this, 'fragDataLocation', idOf(p), String(name)) ?? -1; }
	getUniformIndices(p, names) {
		const n = this.getProgramParameter(p, E.ACTIVE_UNIFORMS) ?? 0, all = [];
		for (let i = 0; i < n; i++) all.push(this.getActiveUniform(p, i)?.name);
		return [...names].map(name => {
			const i = all.indexOf(String(name));
			return i >= 0 ? i : (all.indexOf(String(name) + '[0]') >= 0 ? all.indexOf(String(name) + '[0]') : E2.INVALID_INDEX);
		});
	}
	getActiveUniforms(p, indices, pname) {
		const layouts = glCall(this, 'uniformLayouts', idOf(p)) ?? [];
		return [...indices].map(i => {
			const u = this.getActiveUniform(p, i), l = layouts[i];
			switch (pname) {
			case E2.UNIFORM_TYPE: return u?.type ?? 0;
			case E2.UNIFORM_SIZE: return u?.size ?? 0;
			case E2.UNIFORM_BLOCK_INDEX: return l?.[0] ?? -1;
			case E2.UNIFORM_OFFSET: return l?.[1] ?? -1;
			case E2.UNIFORM_ARRAY_STRIDE: return l?.[2] ?? -1;
			case E2.UNIFORM_MATRIX_STRIDE: return l?.[3] ?? -1;
			case E2.UNIFORM_IS_ROW_MAJOR: return l?.[4] ?? false;
			}
			return null;
		});
	}
	getUniformBlockIndex(p, name) {
		const i = (glCall(this, 'uniformBlocks', idOf(p)) ?? []).findIndex(b => b[0] === String(name));
		return i >= 0 ? i : E2.INVALID_INDEX;
	}
	getActiveUniformBlockParameter(p, i, pname) {
		const b = (glCall(this, 'uniformBlocks', idOf(p)) ?? [])[i];
		if (!b) {
			glCall(this, 'fail', E.INVALID_VALUE);
			return null;
		}
		switch (pname) {
		case E2.UNIFORM_BLOCK_BINDING: return b[2];
		case E2.UNIFORM_BLOCK_DATA_SIZE: return b[1];
		case E2.UNIFORM_BLOCK_ACTIVE_UNIFORMS: return b[5].length;
		case E2.UNIFORM_BLOCK_ACTIVE_UNIFORM_INDICES: return new Uint32Array(b[5]);
		case E2.UNIFORM_BLOCK_REFERENCED_BY_VERTEX_SHADER: return b[3];
		case E2.UNIFORM_BLOCK_REFERENCED_BY_FRAGMENT_SHADER: return b[4];
		}
		glCall(this, 'fail', E.INVALID_ENUM);
		return null;
	}
	getActiveUniformBlockName(p, i) {
		const b = (glCall(this, 'uniformBlocks', idOf(p)) ?? [])[i];
		if (!b) glCall(this, 'fail', E.INVALID_VALUE);
		return b ? b[0] : null;
	}
	uniformBlockBinding(p, i, point) { glCall(this, 'uniformBlockBinding', idOf(p), i >>> 0, point >>> 0); }
	getProgramParameter(p, q) {
		switch (q) {
		case E2.ACTIVE_UNIFORM_BLOCKS: return glCall(this, 'program', idOf(p)) ? glCall(this, 'uniformBlocks', idOf(p))?.length ?? 0 : null;
		case E2.TRANSFORM_FEEDBACK_BUFFER_MODE: return glCall(this, 'tfCount', idOf(p))[1] ? E2.SEPARATE_ATTRIBS : E2.INTERLEAVED_ATTRIBS;
		case E2.TRANSFORM_FEEDBACK_VARYINGS: return glCall(this, 'tfCount', idOf(p))[0];
		}
		return gl1.getProgramParameter.call(this, p, q);
	}

	// Textures.
	bindTexture(target, t) {
		const s = states.get(this);
		glCall(this, 'bindTexture', target, idOf(t));
		if (target === E2.TEXTURE_3D) s.tex3d[s.unit] = t ?? null;
		else if (target === E2.TEXTURE_2D_ARRAY) s.texArrays[s.unit] = t ?? null;
		else gl1.bindTexture.call(this, target, t);
	}
	texImage2D(target, level, internal, ...a) {
		if (a.length >= 6) {
			const [w, hgt, border, format, type, ...rest] = a;
			if (border) glCall(this, 'fail', E.INVALID_VALUE);
			else texImage2(this, 'texImage', target, level, internal, 0, 0, 0, w, hgt, 1, format, type, rest);
			return;
		}
		const [format, type, src] = a;
		texImage2(this, 'texImage', target, level, internal, 0, 0, 0, 0, 0, 1, format, type, [src]);
	}
	texSubImage2D(target, level, x, y, ...a) {
		if (a.length >= 5) {
			const [w, hgt, format, type, ...rest] = a;
			texImage2(this, 'texSubImage', target, level, 0, x, y, 0, w, hgt, 1, format, type, rest);
			return;
		}
		const [format, type, src] = a;
		texImage2(this, 'texSubImage', target, level, 0, x, y, 0, 0, 0, 1, format, type, [src]);
	}
	texImage3D(target, level, internal, w, hgt, d, border, format, type, ...rest) {
		if (border) glCall(this, 'fail', E.INVALID_VALUE);
		else texImage2(this, 'texImage', target, level, internal, 0, 0, 0, w, hgt, d, format, type, rest);
	}
	texSubImage3D(target, level, x, y, z, w, hgt, d, format, type, ...rest) {
		texImage2(this, 'texSubImage', target, level, 0, x, y, z, w, hgt, d, format, type, rest);
	}
	texStorage2D(target, levels, internal, w, hgt) { glCall(this, 'texStorage', target, levels, internal, w, hgt, 1); }
	texStorage3D(target, levels, internal, w, hgt, d) { glCall(this, 'texStorage', target, levels, internal, w, hgt, d); }
	copyTexSubImage3D(target, level, xoff, yoff, zoff, x, y, w, hgt) {
		glCall(this, 'copyTexSubImage', target, level, xoff | 0, yoff | 0, zoff | 0, x | 0, y | 0, w | 0, hgt | 0);
	}
	compressedTexImage3D() { glCall(this, 'fail', E.INVALID_ENUM); }
	compressedTexSubImage3D() { glCall(this, 'fail', E.INVALID_ENUM); }

	// Samplers.
	createSampler() { return make(WebGLSampler, glCall(this, 'createSampler')); }
	deleteSampler(sm) {
		if (!sm) return;
		const s = states.get(this);
		glCall(this, 'deleteSampler', idOf(sm));
		objs.get(sm).deleted = true;
		s.samplers = s.samplers.map(x => (x === sm ? null : x));
	}
	isSampler(sm) { return sm instanceof WebGLSampler && !objs.get(sm).deleted; }
	bindSampler(unit, sm) {
		const s = states.get(this);
		glCall(this, 'bindSampler', unit, idOf(sm));
		s.samplers[unit] = sm ?? null;
	}
	samplerParameteri(sm, p, v) { glCall(this, 'samplerParameter', idOf(sm), p, v | 0); }
	samplerParameterf(sm, p, v) { glCall(this, 'samplerParameter', idOf(sm), p, +v); }
	getSamplerParameter(sm, p) { return glCall(this, 'samplerParam', idOf(sm), p); }

	// Framebuffers and renderbuffers.
	bindFramebuffer(t, f) {
		const s = states.get(this);
		glCall(this, 'bindFramebuffer', t, idOf(f));
		if (t === E.FRAMEBUFFER || t === E2.DRAW_FRAMEBUFFER) s.framebuffer = f ?? null;
		if (t === E.FRAMEBUFFER || t === E2.READ_FRAMEBUFFER) s.readFramebuffer = f ?? null;
	}
	deleteFramebuffer(f) {
		if (!f) return;
		gl1.deleteFramebuffer.call(this, f);
		const s = states.get(this);
		if (s.readFramebuffer === f) s.readFramebuffer = null;
	}
	framebufferTexture2D(t, at, tt, tex, level) {
		glCall(this, 'framebufferTexture2D', t, at, tt, idOf(tex), level);
		attached(this, at, tex ? { obj: tex, type: E.TEXTURE, face: tt === E.TEXTURE_2D ? 0 : tt, level, layer: 0 } : null, t);
	}
	framebufferTextureLayer(t, at, tex, level, layer) {
		glCall(this, 'framebufferTextureLayer', t, at, idOf(tex), level, layer);
		attached(this, at, tex ? { obj: tex, type: E.TEXTURE, face: 0, level, layer } : null, t);
	}
	framebufferRenderbuffer(t, at, rt, rb) {
		glCall(this, 'framebufferRenderbuffer', t, at, rt, idOf(rb));
		attached(this, at, rb ? { obj: rb, type: E.RENDERBUFFER, face: 0 } : null, t);
	}
	getFramebufferAttachmentParameter(t, at, p) {
		const s = states.get(this);
		const f = t === E2.READ_FRAMEBUFFER ? s.readFramebuffer : s.framebuffer;
		if (!f) {
			if (p === E.FRAMEBUFFER_ATTACHMENT_OBJECT_TYPE) return at === E.BACK || at === E.DEPTH || at === E.STENCIL ? E2.FRAMEBUFFER_DEFAULT : E.NONE;
			if (p === E.FRAMEBUFFER_ATTACHMENT_OBJECT_NAME) return null;
		}
		const a = f && objs.get(f).atts.get(at === E.DEPTH_STENCIL_ATTACHMENT ? E.DEPTH_ATTACHMENT : at);
		switch (p) {
		case E2.FRAMEBUFFER_ATTACHMENT_TEXTURE_LAYER: return a?.type === E.TEXTURE ? a.layer ?? 0 : null;
		case E.FRAMEBUFFER_ATTACHMENT_TEXTURE_LEVEL: return a?.type === E.TEXTURE ? a.level ?? 0 : null;
		case E2.FRAMEBUFFER_ATTACHMENT_COLOR_ENCODING: return a ? E.LINEAR : null;
		case E2.FRAMEBUFFER_ATTACHMENT_DEPTH_SIZE: return a ? glCall(this, 'attachmentBits', t, at)[0] : null;
		case E2.FRAMEBUFFER_ATTACHMENT_STENCIL_SIZE: return a ? glCall(this, 'attachmentBits', t, at)[1] : null;
		}
		return gl1.getFramebufferAttachmentParameter.call(this, t, at, p);
	}
	renderbufferStorage(t, f, w, hgt) { glCall(this, 'renderbufferStorage', t, f, w, hgt, 0); }
	renderbufferStorageMultisample(t, samples, f, w, hgt) { glCall(this, 'renderbufferStorage', t, f, w, hgt, samples); }
	getInternalformatParameter(target, f, p) {
		if (target !== E.RENDERBUFFER) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return null;
		}
		if (p !== E.SAMPLES) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return null;
		}
		const ints = [E2.R8I, E2.R8UI, E2.R16I, E2.R16UI, E2.R32I, E2.R32UI, E2.RG8I, E2.RG8UI, E2.RG16I, E2.RG16UI, E2.RG32I, E2.RG32UI,
			E2.RGBA8I, E2.RGBA8UI, E2.RGB10_A2UI, E2.RGBA16I, E2.RGBA16UI, E2.RGBA32I, E2.RGBA32UI];
		return new Int32Array(ints.includes(f) ? [] : [4]);
	}

	// Queries, syncs and transform feedback: an occlusion query counts
	// draws rather than samples, and a fence is signaled once the task ends.
	createQuery() { return make(WebGLQuery, 0, {}); }
	deleteQuery(q) { if (q) objs.get(q).deleted = true; }
	isQuery(q) { return q instanceof WebGLQuery && !objs.get(q).deleted && !!objs.get(q).target; }
	beginQuery(target, q) {
		const s = states.get(this), o = q && objs.get(q);
		if (!o || s.queries[target] || o.target && o.target !== target) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		const tf = target === E2.TRANSFORM_FEEDBACK_PRIMITIVES_WRITTEN;
		Object.assign(o, { target, from: tf ? s.primitives ?? 0 : s.draws, available: false });
		s.queries[target] = q;
	}
	endQuery(target) {
		const s = states.get(this), q = s.queries[target];
		if (!q) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		const o = objs.get(q);
		o.result = target === E2.TRANSFORM_FEEDBACK_PRIMITIVES_WRITTEN ? (s.primitives ?? 0) - o.from : s.draws > o.from ? 1 : 0;
		s.queries[target] = null;
		g.setTimeout(() => { o.available = true; }, 0);
	}
	getQuery(target, p) { return p === E2.CURRENT_QUERY ? states.get(this).queries[target] ?? null : null; }
	getQueryParameter(q, p) {
		const o = q && objs.get(q);
		if (!o) return null;
		if (p === E2.QUERY_RESULT_AVAILABLE) return !!o.available;
		if (p === E2.QUERY_RESULT) return o.available ? o.result : 0;
		return null;
	}
	fenceSync(cond, flags) {
		if (cond !== E2.SYNC_GPU_COMMANDS_COMPLETE || flags) {
			glCall(this, 'fail', cond !== E2.SYNC_GPU_COMMANDS_COMPLETE ? E.INVALID_ENUM : E.INVALID_VALUE);
			return null;
		}
		const sy = make(WebGLSync, 0, { signaled: false });
		g.setTimeout(() => { objs.get(sy).signaled = true; }, 0);
		return sy;
	}
	isSync(sy) { return sy instanceof WebGLSync && !objs.get(sy).deleted; }
	deleteSync(sy) { if (sy) objs.get(sy).deleted = true; }
	clientWaitSync(sy, flags, timeout) { return objs.get(sy)?.signaled ? E2.ALREADY_SIGNALED : E2.TIMEOUT_EXPIRED; }
	waitSync() {}
	getSyncParameter(sy, p) {
		const o = sy && objs.get(sy);
		switch (p) {
		case E2.OBJECT_TYPE: return E2.SYNC_FENCE;
		case E2.SYNC_STATUS: return o?.signaled ? E2.SIGNALED : E2.UNSIGNALED;
		case E2.SYNC_CONDITION: return E2.SYNC_GPU_COMMANDS_COMPLETE;
		case E2.SYNC_FLAGS: return 0;
		}
		return null;
	}
	createTransformFeedback() { return make(WebGLTransformFeedback, 0, { bindings: [] }); }
	deleteTransformFeedback(t) {
		if (!t) return;
		const o = objs.get(t), s = states.get(this);
		if (o.active) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		o.deleted = true;
		if (s.tf === t) s.tf = null;
	}
	isTransformFeedback(t) { return t instanceof WebGLTransformFeedback && !objs.get(t).deleted && !!objs.get(t).bound; }
	bindTransformFeedback(target, t) {
		const s = states.get(this), o = tfOf(s);
		if (target !== E2.TRANSFORM_FEEDBACK) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		if (o.active && !o.paused || t && objs.get(t).deleted) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		if (t) objs.get(t).bound = true;
		s.tf = t ?? null;
	}
	beginTransformFeedback(mode) {
		const s = states.get(this), o = tfOf(s);
		if (mode !== E.POINTS && mode !== E.LINES && mode !== E.TRIANGLES) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		const [k, separate] = s.program ? glCall(this, 'tfCount', idOf(s.program)) : [0, false];
		let missing = false;
		for (let i = 0; i < (separate ? k : 1); i++) missing ||= !o.bindings[i]?.buffer;
		if (o.active || !k || missing) {
			glCall(this, 'fail', E.INVALID_OPERATION);
			return;
		}
		Object.assign(o, { active: true, paused: false, mode, program: s.program, written: 0, separate, k });
	}
	endTransformFeedback() {
		const o = tfOf(states.get(this));
		if (!o.active) glCall(this, 'fail', E.INVALID_OPERATION);
		else Object.assign(o, { active: false, paused: false, program: null });
	}
	pauseTransformFeedback() {
		const o = tfOf(states.get(this));
		if (!o.active || o.paused) glCall(this, 'fail', E.INVALID_OPERATION);
		else o.paused = true;
	}
	resumeTransformFeedback() {
		const s = states.get(this), o = tfOf(s);
		if (!o.active || !o.paused || s.program !== o.program) glCall(this, 'fail', E.INVALID_OPERATION);
		else o.paused = false;
	}
	transformFeedbackVaryings(p, varyings, mode) {
		if (mode !== E2.INTERLEAVED_ATTRIBS && mode !== E2.SEPARATE_ATTRIBS) {
			glCall(this, 'fail', E.INVALID_ENUM);
			return;
		}
		const names = [...varyings].map(String);
		if (mode === E2.SEPARATE_ATTRIBS && names.length > 4) {
			glCall(this, 'fail', E.INVALID_VALUE);
			return;
		}
		glCall(this, 'tfVaryings', idOf(p), names.join('\n'), mode === E2.SEPARATE_ATTRIBS);
	}
	getTransformFeedbackVarying(p, i) {
		const v = glCall(this, 'tfVarying', idOf(p), i);
		if (!v) {
			glCall(this, 'fail', E.INVALID_VALUE);
			return null;
		}
		return new WebGLActiveInfo(token, v[0], types[v[1]] ?? E.FLOAT, v[2]);
	}
	useProgram(p) {
		const o = tfOf(states.get(this));
		if (o.active && !o.paused) glCall(this, 'fail', E.INVALID_OPERATION);
		else gl1.useProgram.call(this, p);
	}
	linkProgram(p) {
		const o = tfOf(states.get(this));
		if (o.active && p && o.program === p) glCall(this, 'fail', E.INVALID_OPERATION);
		else gl1.linkProgram.call(this, p);
	}
}
for (const n of ['2x3', '2x4', '3x2', '3x4', '4x2', '4x3', 2, 3, 4]) {
	const [cols, rows] = matrixShape[n];
	Object.defineProperty(WebGL2RenderingContext.prototype, `uniformMatrix${n}fv`, {
		configurable: true, enumerable: true, writable: true,
		value: function (l, t, v, o, len) {
			let a = uniformArray(this, v, Float32Array, o, len);
			if (!a) return;
			if (t) a = transposed(a, rows, cols);
			uniformF(this, l, a);
		},
	});
}
// tfOf is the transform feedback object of state s: the one bound, or
// the context's own.
function newStencil() {
	return { fn: E.ALWAYS, ref: 0, valueMask: 0xFFFFFFFF, writeMask: 0xFFFFFFFF, fail: E.KEEP, zfail: E.KEEP, zpass: E.KEEP };
}
const stencilOps = new Set([E.KEEP, E.ZERO, E.REPLACE, E.INCR, E.DECR, E.INVERT, E.INCR_WRAP, E.DECR_WRAP]);
// stencilFaces are the getters of the faces face names of a stencil
// state, null for no face.
function stencilFaces(face) {
	const front = st => st.front, back = st => st.back;
	return face === E.FRONT ? [front] : face === E.BACK ? [back] : face === E.FRONT_AND_BACK ? [front, back] : null;
}
function tfOf(s) {
	return s.tf ? objs.get(s.tf) : (s.tfDefault ??= { bindings: [] });
}
// bindRange binds the range of buffer b from offset, size bytes, or all
// of it if size is 0, to binding point i of target t of context c.
function bindRange(c, t, i, b, offset, size) {
	const s = states.get(c);
	if (t === E2.TRANSFORM_FEEDBACK_BUFFER && tfOf(s).active) {
		glCall(c, 'fail', E.INVALID_OPERATION);
		return;
	}
	glCall(c, 'bindBufferRange', t, i >>> 0, idOf(b), offset, size);
	if (t !== E2.UNIFORM_BUFFER && t !== E2.TRANSFORM_FEEDBACK_BUFFER || i < 0 || i >= (t === E2.UNIFORM_BUFFER ? 72 : 4)) return;
	const r = b ? { buffer: b, offset, size } : null;
	if (t === E2.UNIFORM_BUFFER) (s.indexed[E2.UNIFORM_BUFFER_BINDING] ??= [])[i] = r;
	else tfOf(s).bindings[i] = r;
	s.buffers[t] = b ?? null;
}
// clearBuffer clears buffer i of context c to the values v from offset,
// of kind, as clearBufferfv, iv and uiv do.
function clearBuffer(c, buffer, i, kind, v, off) {
	const n = buffer === E2.COLOR ? 4 : 1;
	if (!v || off < 0 || (v.length ?? 0) - off < n) {
		glCall(c, 'fail', E.INVALID_VALUE);
		return;
	}
	if (buffer === E2.DEPTH && kind !== 'f' || buffer === E2.STENCIL && kind !== 'i' || buffer === E.DEPTH_STENCIL) {
		glCall(c, 'fail', E.INVALID_ENUM);
		return;
	}
	if (states.get(c).enabled.has(E2.RASTERIZER_DISCARD)) return;
	const x = [0, 1, 2, 3].map(k => (k < n ? v[off + k] : 0));
	glCall(c, 'clearBuffer', buffer, i, kind, x[0], x[1], x[2], x[3], buffer === E2.DEPTH ? x[0] : 0, buffer === E2.STENCIL ? x[0] | 0 : 0);
}
for (const k of Object.getOwnPropertyNames(gl1)) {
	if (k === 'constructor' || Object.hasOwn(WebGL2RenderingContext.prototype, k)) continue;
	Object.defineProperty(WebGL2RenderingContext.prototype, k, Object.getOwnPropertyDescriptor(gl1, k));
}
for (const [k, v] of Object.entries({ ...E, ...E2 })) {
	Object.defineProperty(WebGL2RenderingContext, k, { enumerable: true, value: v });
	Object.defineProperty(WebGL2RenderingContext.prototype, k, { enumerable: true, value: v });
}
Object.defineProperty(WebGL2RenderingContext.prototype, Symbol.toStringTag, { configurable: true, value: 'WebGL2RenderingContext' });

// webgl is canvas's context, made on first use, which gives shown, an
// OffscreenCanvas drawing into canvas, as its canvas.
shared.webglOf = canvas => contexts.get(canvas);
shared.webgl = (canvas, attrs, shown = canvas, gl2 = false) => {
	let c = contexts.get(canvas);
	if (c) return c instanceof (gl2 ? WebGL2RenderingContext : WebGLRenderingContext) ? c : null;
	const a = {
		alpha: attrs?.alpha ?? true, antialias: attrs?.antialias ?? true, depth: attrs?.depth ?? true,
		desynchronized: false, failIfMajorPerformanceCaveat: false, powerPreference: attrs?.powerPreference ?? 'default',
		premultipliedAlpha: attrs?.premultipliedAlpha ?? true, preserveDrawingBuffer: attrs?.preserveDrawingBuffer ?? false,
		stencil: attrs?.stencil ?? false, xrCompatible: false,
	};
	for (const k of ['alpha', 'antialias', 'depth', 'premultipliedAlpha', 'preserveDrawingBuffer', 'stencil']) a[k] = !!a[k];
	if (!h.gl(api.ref(canvas), 'new', a.alpha, a.depth, a.stencil, a.antialias, a.premultipliedAlpha, a.preserveDrawingBuffer, gl2)) return null;
	c = new (gl2 ? WebGL2RenderingContext : WebGLRenderingContext)(token, canvas, a, shown);
	contexts.set(canvas, c);
	return c;
};

return { WebGLRenderingContext, WebGL2RenderingContext, WebGLVertexArrayObject, WebGLSampler, WebGLQuery, WebGLSync,
	WebGLTransformFeedback, WebGLBuffer, WebGLShader, WebGLProgram, WebGLTexture, WebGLUniformLocation, WebGLActiveInfo,
	WebGLShaderPrecisionFormat, WebGLFramebuffer, WebGLRenderbuffer, WebGLContextEvent, WebGLObject };
})
