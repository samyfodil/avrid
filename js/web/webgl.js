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
function texImage(c, op, target, level, x, y, format, a) {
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
	const rgba = isSRGB(format) ? SRGB_ALPHA_EXT : E.RGBA;
	if (a.length >= 6) {
		const [w, hgt, , , type, pixels] = a;
		if (!texType(c, type, format)) return;
		glCall(c, op, target, level, x, y, format, type, w, hgt, 'data', pixels ?? null);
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
		glCall(c, op, target, level, x, y, rgba, type, src.width, src.height, 'bytes', src.data);
	} else if (src instanceof g.HTMLImageElement) {
		glCall(c, op, target, level, x, y, rgba, type, 0, 0, 'image', api.ref(src));
	} else if (src instanceof g.HTMLCanvasElement) {
		glCall(c, op, target, level, x, y, rgba, type, 0, 0, 'canvas', api.ref(src));
	} else if (g.ImageBitmap && src instanceof g.ImageBitmap) {
		// A bitmap's own options, not the pixel store, say how it is
		// oriented and whether it is premultiplied.
		const b = shared.bitmapOf?.(src), s = states.get(c);
		if (!b) return;
		if (s.flipY || s.premul !== !!b.premul) glCall(c, 'pixelStore', false, !!b.premul);
		glCall(c, op, target, level, x, y, rgba, type, b.width, b.height, 'bytes', b.data);
		if (s.flipY || s.premul !== !!b.premul) glCall(c, 'pixelStore', s.flipY, s.premul);
	}
}
class WebGLRenderingContext {
	constructor(t, canvas, attrs, shown) {
		if (t !== token) api.illegal('WebGLRenderingContext');
		states.set(this, {
			canvas: shown, ref: api.ref(canvas), attrs, buffers: { [E.ARRAY_BUFFER]: null, [E.ELEMENT_ARRAY_BUFFER]: null },
			program: null, textures: [], cubes: [], unit: 0, clearColor: [0, 0, 0, 0], clearDepth: 1, viewport: null, scissor: null,
			depthFunc: E.LESS, depthMask: true, colorMask: [true, true, true, true], blend: [E.ONE, E.ZERO, E.ONE, E.ZERO],
			blendEq: [E.FUNC_ADD, E.FUNC_ADD], cullFace: E.BACK, frontFace: E.CCW, flipY: false, premul: false,
			framebuffer: null, renderbuffer: null, lineWidth: 1, enabled: new Set([E.DITHER]), exts: {},
		});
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
		case E.DEPTH_BITS: return s.attrs.depth ? 24 : 0;
		case E.STENCIL_BITS: case E.SAMPLES: case E.SAMPLE_BUFFERS: case E.SUBPIXEL_BITS: return 0;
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
		case E.UNPACK_ALIGNMENT: case E.PACK_ALIGNMENT: return 4;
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
	clearStencil() {}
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
	stencilFunc() {}
	stencilFuncSeparate() {}
	stencilMask() {}
	stencilMaskSeparate() {}
	stencilOp() {}
	stencilOpSeparate() {}
	sampleCoverage() {}
	hint() {}
	flush() {}
	finish() {}
	pixelStorei(p, v) {
		const s = states.get(this);
		if (p === E.UNPACK_FLIP_Y_WEBGL) s.flipY = !!v;
		else if (p === E.UNPACK_PREMULTIPLY_ALPHA_WEBGL) s.premul = !!v;
		else return;
		glCall(this, 'pixelStore', s.flipY, s.premul);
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
	readPixels(x, y, w, hgt, format, type, out) {
		if (!out) return;
		const px = new Uint8Array(glCall(this, 'readPixels', x, y, w, hgt, type));
		new Uint8Array(out.buffer, out.byteOffset, Math.min(out.byteLength, px.length)).set(px.subarray(0, out.byteLength));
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
	texParameteri(target, p, v) { glCall(this, 'texParameter', target, p, v); }
	texParameterf(target, p, v) { glCall(this, 'texParameter', target, p, v); }
	getTexParameter() { return null; }
	generateMipmap(target) {
		const t = boundTexture(this, target);
		if (t && objs.get(t).srgb) glCall(this, 'fail', E.INVALID_OPERATION);
	}
	texImage2D(target, level, internal, ...a) {
		if (a.length >= 6) texImage(this, 'texImage', target, level, 0, 0, a[3], a);
		else texImage(this, 'texImage', target, level, 0, 0, a[0], a);
	}
	texSubImage2D(target, level, x, y, ...a) {
		if (a.length >= 5) texImage(this, 'texSubImage', target, level, x, y, a[2], [a[0], a[1], 0, a[2], a[3], a[4]]);
		else texImage(this, 'texSubImage', target, level, x, y, a[0], a);
	}
	copyTexImage2D() {}
	copyTexSubImage2D() {}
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
		glCall(this, 'renderbufferStorage', t, f, w, h);
	}
	getRenderbufferParameter(t, p) { return glCall(this, 'renderbufferParameter', t, p) ?? null; }
}

// attached records what attachment point at of the framebuffer bound to
// c now has.
function attached(c, at, a) {
	const f = states.get(c).framebuffer;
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

// webgl is canvas's context, made on first use, which gives shown, an
// OffscreenCanvas drawing into canvas, as its canvas.
shared.webglOf = canvas => contexts.get(canvas);
shared.webgl = (canvas, attrs, shown = canvas) => {
	let c = contexts.get(canvas);
	if (c) return c;
	const a = {
		alpha: attrs?.alpha ?? true, antialias: attrs?.antialias ?? true, depth: attrs?.depth ?? true,
		desynchronized: false, failIfMajorPerformanceCaveat: false, powerPreference: attrs?.powerPreference ?? 'default',
		premultipliedAlpha: attrs?.premultipliedAlpha ?? true, preserveDrawingBuffer: attrs?.preserveDrawingBuffer ?? false,
		stencil: attrs?.stencil ?? false, xrCompatible: false,
	};
	for (const k of ['alpha', 'antialias', 'depth', 'premultipliedAlpha', 'preserveDrawingBuffer', 'stencil']) a[k] = !!a[k];
	if (!h.gl(api.ref(canvas), 'new', a.alpha, a.depth, a.stencil, a.antialias, a.premultipliedAlpha, a.preserveDrawingBuffer)) return null;
	c = new WebGLRenderingContext(token, canvas, a, shown);
	contexts.set(canvas, c);
	return c;
};

return { WebGLRenderingContext, WebGLBuffer, WebGLShader, WebGLProgram, WebGLTexture, WebGLUniformLocation, WebGLActiveInfo,
	WebGLShaderPrecisionFormat, WebGLFramebuffer, WebGLRenderbuffer, WebGLContextEvent, WebGLObject };
})
