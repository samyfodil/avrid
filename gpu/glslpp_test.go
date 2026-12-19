package gpu

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestPreprocess(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"ifdef", "#define A\n#ifdef A\nyes\n#else\nno\n#endif\n#ifndef A\nno2\n#endif\n", "yes"},
		{"elif", "#define N 3\n#if N > 4\na\n#elif N == 3 && (defined(N) || defined M)\nb\n#else\nc\n#endif\n", "b"},
		{"nested off", "#if 0\n#if 1\na\n#else\nb\n#endif\n#elif 1\nc\n#endif\n", "c"},
		{"undefined is 0", "#if FOO\na\n#else\nb\n#endif\n", "b"},
		{"arithmetic", "#if (1 << 4) - 0x10 + 010 % 5 == 3 && ~0 == -1 && !0\nok\n#endif\n", "ok"},
		{"object macro", "#define PI 3.14\nfloat x = PI;\n", "float x = 3.14 ;"},
		{"function macro", "#define sat( a ) clamp( a, 0.0, 1.0 )\nx = sat(f(1, 2));\n", "x = clamp( f(1, 2) , 0.0, 1.0 ) ;"},
		{"recursion stops", "#define a a + 1\nx = a;\n", "x = a + 1 ;"},
		{"undef", "#define A 1\n#undef A\n#ifdef A\nno\n#endif\nA\n", "A"},
		{"predefined", "#if defined(GL_ES) && __VERSION__ == 100 && GL_OES_standard_derivatives\nes\n#endif\n", "es"},
		{"line", "a\n__LINE__\n", "a 2"},
		{"kept directives", "#version 100\n#extension GL_OES_standard_derivatives : enable\nx\n", "#version 100 #extension GL_OES_standard_derivatives : enable x"},
		{"member not a number", "#define x y\nv.x = 1.5e3;\n", "v. y = 1.5e3;"},
	} {
		got, err := preprocess(c.src)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if g := strings.Join(strings.Fields(got), " "); g != strings.Join(strings.Fields(c.want), " ") {
			t.Errorf("%s: got %q, want %q", c.name, g, c.want)
		}
		if strings.Count(got, "\n") > strings.Count(c.src, "\n") {
			t.Errorf("%s: %d lines from %d", c.name, strings.Count(got, "\n"), strings.Count(c.src, "\n"))
		}
	}
	for _, src := range []string{"#if 1\n", "#endif\n", "#error stop\n", "#if 1/0\n#endif\n", "#bogus\n", "#if\n#endif\n", "#define f(a) a\nf(1, 2)\n"} {
		if _, err := preprocess(src); err == nil {
			t.Errorf("%q: no error", src)
		}
	}
	if _, err := preprocess("#define a a a a a a a a\n#define b a a a a a a a a\n#define c b b b b b b b b\n#define d c c c c c c c c\n#define e d d d d d d d d\n#define g e e e e e e e e\n#define h g g g g g g g g\nh h h h h h h h\n"); err == nil {
		t.Error("macros grew without bound")
	}
}

// TestTranslateConditionals checks shaders whose declarations sit in
// preprocessor conditionals, as three.js writes them: only the branch
// taken declares, and an attribute the shader does not use is not active.
func TestTranslateConditionals(t *testing.T) {
	vs := `#define USE_COLOR
#if defined( USE_COLOR_ALPHA )
attribute vec4 color;
#elif defined( USE_COLOR )
attribute vec3 color;
#endif
#ifdef USE_INSTANCING
attribute mat4 instanceMatrix;
#endif
attribute vec3 position;
attribute vec2 uv;
varying vec3 vColor;
void main() {
	vColor = color;
#ifdef USE_INSTANCING
	gl_Position = instanceMatrix * vec4(position, 1.0);
#else
	gl_Position = vec4(position, 1.0);
#endif
}`
	fs := `precision mediump float;
#define USE_COLOR
varying vec3 vColor;
void main() {
#ifdef USE_COLOR
	gl_FragColor = vec4(vColor, 1.0);
#else
	gl_FragColor = vec4(1.0);
#endif
}`
	p, err := translate(vs, fs, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range p.attrs {
		got = append(got, a.typ+" "+a.name)
	}
	if strings.Join(got, ", ") != "vec3 color, vec3 position" {
		t.Errorf("attributes %v, want the vec3 color and position, not uv or instanceMatrix", got)
	}
	if _, ok := p.locs["instanceMatrix"]; ok {
		t.Error("instanceMatrix has a location")
	}
	if strings.Contains(p.vs, "instanceMatrix") || strings.Count(p.vs, "in highp vec3 color;") != 1 || strings.Contains(p.vs, "vec4 color") {
		t.Errorf("translated vertex shader:\n%s", p.vs)
	}
}

// TestSamplerArray checks an array of samplers: its elements' units set
// with one uniform1iv, an element read with a constant index, and the
// array reported active as WebGL reports it.
func TestSamplerArray(t *testing.T) {
	g, err := New(8, 8, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	p := linkTest(t, g, `attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }`,
		`precision mediump float; uniform sampler2D tex[ 2 ];
void main() { gl_FragColor = texture2D(tex[1], vec2(0.5)) + 0.0 * texture2D(tex[ 0 ], vec2(0.5)); }`)
	for unit, px := range [][]byte{{255, 0, 0, 255}, {0, 0, 255, 255}} {
		g.ActiveTexture(uint32(Texture0 + unit))
		g.BindTexture(Texture2D, g.CreateTexture())
		g.TexParameter(Texture2D, MinFilter, Nearest)
		g.TexImage(Texture2D, 0, RGBA, 1, 1, 1, RGBA, UnsignedByte, Source{Pix: px, Stride: 4, Kind: Array})
	}
	var names []string
	for _, u := range g.ActiveUniforms(p) {
		names = append(names, fmt.Sprintf("%s %s %d", u.Name, u.Type, u.Size))
	}
	if strings.Join(names, ", ") != "tex[0] sampler2D 2" {
		t.Errorf("active uniforms %v, want tex[0] sampler2D 2", names)
	}
	i, e, ok := g.UniformLocation(p, "tex[0]")
	if !ok {
		t.Fatal("no location for tex[0]")
	}
	if _, _, ok := g.UniformLocation(p, "tex[2]"); ok {
		t.Error("tex[2] has a location")
	}
	g.Uniform(p, i, e, nil, []int32{0, 1}, false)
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	g.BufferData(ArrayBuffer, floats(-1, -1, 3, -1, -1, 3), 0)
	pos := g.AttribLocation(p, "pos")
	g.EnableVertexAttrib(pos, true)
	g.VertexAttribPointer(pos, 2, Float, false, 8, 0)
	g.Draw(Triangles, 0, 3, false, 0, 1)
	if e := g.Error(); e != NoError {
		t.Fatalf("error %#x", e)
	}
	if c := g.ReadPixels(0, 0, 8, 8, RGBA, UnsignedByte)[:4]; c[0] != 0 || c[2] != 255 {
		t.Errorf("drew %v, want the blue of tex[1]'s unit 1", c)
	}
}

// TestSamplerParams checks functions that take samplers, called with a
// sampler and with an element of an array of them, one through another.
func TestSamplerParams(t *testing.T) {
	const funcs = `
vec4 read(sampler2D s, vec2 uv) { return texture2D(s, uv); }
vec4 twice(in vec2 uv, sampler2D s) { return read(s, uv) * 0.5 + read( s , uv) * 0.5; }
`
	const uniforms = `uniform sampler2D a; uniform sampler2D b[2];
`
	const main = `void main() { gl_FragColor = twice(vec2(0.5), b[ 1 ]) + 0.0 * read(a, vec2(0.5)); }`
	// three.js defines its functions taking samplers above the uniforms
	// its main passes them.
	for _, fs := range []string{uniforms + funcs + main, funcs + uniforms + main} {
		samplerParams(t, "precision mediump float;\n"+fs)
	}
}

func samplerParams(t *testing.T, fs string) {
	t.Helper()
	g, err := New(8, 8, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	p := linkTest(t, g, `attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }`, fs)
	for unit, px := range [][]byte{{255, 0, 0, 255}, {0, 0, 255, 255}} {
		g.ActiveTexture(uint32(Texture0 + unit))
		g.BindTexture(Texture2D, g.CreateTexture())
		g.TexParameter(Texture2D, MinFilter, Nearest)
		g.TexImage(Texture2D, 0, RGBA, 1, 1, 1, RGBA, UnsignedByte, Source{Pix: px, Stride: 4, Kind: Array})
	}
	i, e, ok := g.UniformLocation(p, "b")
	if !ok {
		t.Fatal("no location for b")
	}
	g.Uniform(p, i, e, nil, []int32{0, 1}, false)
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	g.BufferData(ArrayBuffer, floats(-1, -1, 3, -1, -1, 3), 0)
	pos := g.AttribLocation(p, "pos")
	g.EnableVertexAttrib(pos, true)
	g.VertexAttribPointer(pos, 2, Float, false, 8, 0)
	g.Draw(Triangles, 0, 3, false, 0, 1)
	if e := g.Error(); e != NoError {
		t.Fatalf("error %#x", e)
	}
	if c := g.ReadPixels(0, 0, 8, 8, RGBA, UnsignedByte)[:4]; c[0] != 0 || c[2] < 250 {
		t.Errorf("drew %v, want the blue of b[1]'s unit 1", c)
	}
}

// TestStructUniforms checks uniforms of struct types, which WebGL names
// member by member: arrays of them, a struct in a struct and an array in
// a struct, each member set through its own location.
func TestStructUniforms(t *testing.T) {
	g, err := New(8, 8, Attributes{Alpha: true})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	p := linkTest(t, g, `attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }`,
		`precision mediump float;
struct L { vec3 dir; vec3 color; float k; };
struct M { float w[2]; L l; vec2 v; };
uniform L lights[2]; uniform L one; uniform vec3 amb; uniform M m;
void main() { gl_FragColor = vec4(m.w[1] * m.l.k + m.v.y, lights[1].color.b * lights[0].k, one.color.g + amb.r, 1.0); }`)
	var names []string
	for _, u := range g.ActiveUniforms(p) {
		names = append(names, fmt.Sprintf("%s %d", u.Name, u.Size))
	}
	for _, want := range []string{"lights[0].dir 1", "lights[1].color 1", "one.k 1", "amb 1", "m.w[0] 2", "m.l.color 1", "m.v 1"} {
		if !slices.Contains(names, want) {
			t.Errorf("no active uniform %q in %v", want, names)
		}
	}
	set := func(name string, v ...float32) {
		t.Helper()
		i, e, ok := g.UniformLocation(p, name)
		if !ok {
			t.Fatalf("no location for %s", name)
		}
		g.Uniform(p, i, e, v, nil, false)
	}
	set("m.w[1]", 1)
	set("m.l.k", 0.75)
	set("m.v", 0, 0.25)
	set("lights[1].color", 0, 0, 1)
	set("lights[0].k", 0.5)
	set("one.color", 0, 0.25, 0)
	set("amb", 0.25, 0, 0)
	b := g.CreateBuffer()
	g.BindBuffer(ArrayBuffer, b)
	g.BufferData(ArrayBuffer, floats(-1, -1, 3, -1, -1, 3), 0)
	pos := g.AttribLocation(p, "pos")
	g.EnableVertexAttrib(pos, true)
	g.VertexAttribPointer(pos, 2, Float, false, 8, 0)
	g.Draw(Triangles, 0, 3, false, 0, 1)
	if e := g.Error(); e != NoError {
		t.Fatalf("error %#x", e)
	}
	c := g.ReadPixels(0, 0, 8, 8, RGBA, UnsignedByte)[:4]
	for k, want := range []int{255, 128, 128} {
		if d := int(c[k]) - want; d < -1 || d > 1 {
			t.Errorf("drew %v, want 255,128,128", c)
			break
		}
	}
}
