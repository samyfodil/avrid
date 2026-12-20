package gpu

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// A decl is a declarator of an attribute, varying, uniform or output:
// its precision, type and name, and its array suffix ("[4]") if it has
// one; for GLSL ES 3.00, its interpolation qualifiers and its location,
// -1 if it has none.
type decl struct {
	prec, typ, name, array string
	interp                 string
	loc                    int
	// rm is the type a row-major matrix member of a uniform block has in
	// GLSL, whose typ is then the matrix transposed, its data laid out
	// alike.
	rm string
}

// source is a GLSL ES 1.00 or 3.00 shader taken apart for translate: its
// text without comments, split into top-level statements.
type source struct {
	stmts                       []string // top-level statements, each with its terminator
	attrs, varyings, uniforms   []decl
	outputs                     []decl // a 3.00 fragment shader's
	blocks                      []uniformBlock
	rmDecls, rmInit             string // of the blocks' members copied
	usesFragCoord, usesFragData bool
	es3                         bool
	fragment                    bool
}

// es3Renames are the identifiers translate gives a GLSL ES 3.00 shader:
// gl_FragCoord for GL's rows, and naga's names for the vertex and
// instance indices, which it makes unsigned.
var es3Renames = map[string]string{"gl_FragCoord": "gs_FragCoord", "gl_VertexID": "int(gl_VertexIndex)", "gl_InstanceID": "int(gl_InstanceIndex)",
	"modf": "gs_modf"}

// es3Builtins are the GLSL ES 3.00 built-in functions naga lacks, defined
// as the spec gives them, by the name es3Renames gives them.
var es3Builtins = map[string]string{
	"gs_modf": `highp float gs_modf(highp float x, out highp float i) { i = trunc(x); return x - i; }
highp vec2 gs_modf(highp vec2 x, out highp vec2 i) { i = trunc(x); return x - i; }
highp vec3 gs_modf(highp vec3 x, out highp vec3 i) { i = trunc(x); return x - i; }
highp vec4 gs_modf(highp vec4 x, out highp vec4 i) { i = trunc(x); return x - i; }
`,
}

// builtins are the definitions of the es3Builtins stmts use.
func builtins(stmts []string) string {
	var b strings.Builder
	for _, name := range slices.Sorted(maps.Keys(es3Builtins)) {
		if slices.ContainsFunc(stmts, func(st string) bool { return strings.Contains(st, name+"(") }) {
			b.WriteString(es3Builtins[name])
		}
	}
	return b.String()
}

// shaderVersion is the GLSL ES version text, without comments, is in:
// 300 when its first line is "#version 300 es", else 100.
func shaderVersion(text string) (int, error) {
	t := strings.TrimLeft(text, " \t\r\n")
	rest, ok := strings.CutPrefix(t, "#")
	if !ok {
		return 100, nil
	}
	rest = strings.TrimLeft(rest, " \t")
	rest, ok = strings.CutPrefix(rest, "version")
	if !ok {
		return 100, nil
	}
	line, _, _ := strings.Cut(rest, "\n")
	switch strings.Join(strings.Fields(line), " ") {
	case "100":
		return 100, nil
	case "300 es":
		return 300, nil
	}
	return 0, fmt.Errorf("'%s' : version number not supported", strings.TrimSpace(line))
}

// es3Reserved are the identifiers GLSL ES 3.00 reserves that a 1.00
// shader may use as names.
var es3Reserved = map[string]bool{
	"texture": true, "sample": true, "layout": true, "flat": true, "smooth": true, "centroid": true,
	"uint": true, "uvec2": true, "uvec3": true, "uvec4": true, "switch": true, "case": true, "default": true,
	"in": false, "out": false, "patch": true, "packed": true, "resource": true, "coherent": true,
}

var renames = map[string]string{
	"texture2D": "texture", "textureCube": "texture", "texture2DProj": "textureProj",
	"texture2DLod": "textureLod", "textureCubeLod": "textureLod", "texture2DProjLod": "textureProjLod",
	"texture2DLodEXT": "textureLod", "textureCubeLodEXT": "textureLod", "texture2DGradEXT": "textureGrad",
	"gl_FragColor": "gs_FragColor", "gl_FragCoord": "gs_FragCoord",
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// stripComments removes comments, keeping line breaks.
func stripComments(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case strings.HasPrefix(s[i:], "//"):
			for i < len(s) && s[i] != '\n' {
				i++
			}
			if i < len(s) {
				b.WriteByte('\n')
			}
		case strings.HasPrefix(s[i:], "/*"):
			j := strings.Index(s[i+2:], "*/")
			if j < 0 {
				return b.String()
			}
			b.WriteString(strings.Repeat("\n", strings.Count(s[i:i+2+j], "\n")))
			b.WriteByte(' ')
			i += j + 3
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// renameIdents rewrites the identifiers of s that differ between GLSL ES
// 1.00 and 3.00, or for an es3 shader those of es3Renames.
func renameIdents(s string, es3 bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if !isIdent(s[i]) || s[i] >= '0' && s[i] <= '9' {
			if s[i] >= '0' && s[i] <= '9' {
				j := i
				for j < len(s) && (isIdent(s[j]) || s[j] == '.') {
					j++
				}
				b.WriteString(s[i:j])
				i = j
				continue
			}
			b.WriteByte(s[i])
			i++
			continue
		}
		j := i
		for j < len(s) && isIdent(s[j]) {
			j++
		}
		w := s[i:j]
		switch {
		case es3:
			if r := es3Renames[w]; r != "" {
				w = r
			}
		case es3Reserved[w]:
			w = "gs_" + w
		case renames[w] != "":
			w = renames[w]
		case w == "gl_FragData":
			// gl_FragData[0] is the only output a WebGL 1 shader without
			// WEBGL_draw_buffers has.
			k := j
			for k < len(s) && s[k] == ' ' {
				k++
			}
			if e := strings.IndexByte(s[k:], ']'); k < len(s) && s[k] == '[' && e > 0 {
				j = k + e + 1
			}
			w = "gs_FragColor"
		}
		b.WriteString(w)
		i = j
	}
	return b.String()
}

// parse splits shader text, of a fragment shader or not, into its
// directives and top-level statements and records the declarations
// translate rewrites. A GLSL ES 3.00 shader is taken only when es3 is
// set, as WebGL 2 takes them.
func parse(text string, fragment, es3 bool) (*source, error) {
	s := &source{fragment: fragment}
	text = stripComments(text)
	v, err := shaderVersion(text)
	if err != nil {
		return nil, err
	}
	if v == 300 && !es3 {
		return nil, errors.New("'300' : version number not supported")
	}
	s.es3 = v == 300
	if text, err = preprocessVersion(text, v); err != nil {
		return nil, err
	}
	s.usesFragCoord = strings.Contains(text, "gl_FragCoord")
	s.usesFragData = !s.es3 && (strings.Contains(text, "gl_FragColor") || strings.Contains(text, "gl_FragData"))
	text = renameIdents(text, s.es3)
	depth, start := 0, 0
	lineStart := true
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case lineStart && c == '#' && depth == 0 && strings.TrimSpace(text[start:i]) == "":
			e := strings.IndexByte(text[i:], '\n')
			if e < 0 {
				e = len(text) - i
			}
			// A directive is a statement of its own; line continuations are
			// not handled.
			d := strings.TrimSpace(text[i : i+e])
			if !strings.HasPrefix(d, "#version") && !strings.HasPrefix(d, "#extension") {
				s.stmts = append(s.stmts, d+"\n")
			}
			i += e
			start = i + 1
			lineStart = true
			continue
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				st := strings.TrimSpace(text[start : i+1])
				// A struct declaration goes on to its declarators and ';'.
				if _, block := blockDef(st); !strings.HasPrefix(st, "struct") && !block {
					s.stmts = append(s.stmts, st+"\n")
					start = i + 1
				}
			}
		case c == ';' && depth == 0:
			st := strings.TrimSpace(text[start : i+1])
			start = i + 1
			if err := s.statement(st); err != nil {
				return nil, err
			}
		}
		if c == '\n' {
			lineStart = true
		} else if c != ' ' && c != '\t' && c != '\r' {
			lineStart = false
		}
	}
	if rest := strings.TrimSpace(text[start:]); rest != "" {
		return nil, fmt.Errorf("unexpected end of shader after %q", rest)
	}
	arrays, err := samplerArrays(s.uniforms)
	if err != nil {
		return nil, err
	}
	if len(arrays) > 0 {
		if _, err := splitSamplerArrays(s.stmts, arrays, s.es3); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// samplerArrays are the lengths of the arrays of samplers of us.
func samplerArrays(us []decl) (map[string]int, error) {
	arrays := map[string]int{}
	for _, u := range us {
		if isSamplerType(u.typ) && u.array != "" {
			n, err := strconv.Atoi(strings.Trim(u.array, "[]"))
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("the array of samplers %s has no constant length", u.name)
			}
			arrays[u.name] = n
		}
	}
	return arrays, nil
}

// declarators parses "[prec] type a, b[2]" after the qualifier.
func declarators(rest string) []decl {
	f := strings.Fields(strings.ReplaceAll(rest, ",", " , "))
	var prec string
	if len(f) > 0 && (f[0] == "highp" || f[0] == "mediump" || f[0] == "lowp") {
		prec, f = f[0], f[1:]
	}
	if len(f) < 2 {
		return nil
	}
	typ := f[0]
	var out []decl
	for _, n := range strings.Split(strings.Join(f[1:], " "), ",") {
		n = strings.ReplaceAll(strings.TrimSpace(n), " ", "")
		d := decl{prec: prec, typ: typ, name: n, loc: -1}
		if i := strings.IndexByte(n, '['); i >= 0 {
			d.name, d.array = n[:i], n[i:]
		}
		if d.name != "" {
			out = append(out, d)
		}
	}
	return out
}

// qualified splits the qualifiers off a GLSL ES 3.00 declaration: its
// layout location, -1 for none, its interpolation qualifiers, its storage
// qualifier, in, out or uniform, and the declarators after them.
func qualified(st string) (loc int, interp, storage, rest string, ok bool) {
	loc, t := -1, strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(st), ";"))
	if r, isLayout := strings.CutPrefix(t, "layout"); isLayout {
		r = strings.TrimSpace(r)
		c := strings.IndexByte(r, ')')
		if !strings.HasPrefix(r, "(") || c < 0 {
			return 0, "", "", "", false
		}
		for id := range strings.SplitSeq(r[1:c], ",") {
			k, v, _ := strings.Cut(id, "=")
			if strings.TrimSpace(k) == "location" {
				n, err := strconv.Atoi(strings.TrimSpace(v))
				if err != nil {
					return 0, "", "", "", false
				}
				loc = n
			}
		}
		t = strings.TrimSpace(r[c+1:])
	}
	var quals []string
	for {
		w, r, _ := strings.Cut(t, " ")
		switch w {
		case "invariant", "flat", "smooth", "centroid":
			quals = append(quals, w)
		case "in", "out", "uniform":
			return loc, strings.Join(quals, " "), w, strings.TrimSpace(r), true
		default:
			return 0, "", "", "", false
		}
		t = strings.TrimSpace(r)
	}
}

// statement3 records st if it declares a GLSL ES 3.00 shader's inputs
// or outputs, which translate declares anew.
func (s *source) statement3(st string) bool {
	loc, interp, storage, rest, ok := qualified(st)
	if !ok || storage == "uniform" || strings.Contains(rest, "{") {
		return false
	}
	ds := declarators(rest)
	for i := range ds {
		ds[i].interp, ds[i].loc = interp, loc
		if loc >= 0 {
			ds[i].loc = loc + i
		}
	}
	switch {
	case storage == "in" && !s.fragment:
		s.attrs = append(s.attrs, ds...)
	case storage == "out" && s.fragment:
		s.outputs = append(s.outputs, ds...)
	default:
		s.varyings = append(s.varyings, ds...)
	}
	s.stmts = append(s.stmts, "")
	return true
}

func (s *source) statement(st string) error {
	if s.es3 && s.statement3(st) {
		return nil
	}
	if b, ok := blockDef(st); ok && s.es3 {
		elems := []uniformBlock{b}
		if b.n > 0 {
			_, rest, _ := strings.Cut(st[strings.LastIndexByte(st, '}'):], "[")
			if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimRight(strings.TrimSpace(rest), "];"))); err != nil || n != b.n {
				return fmt.Errorf("the array of uniform blocks %s has no constant length", b.name)
			}
			elems = elems[:0]
			for k := range b.n {
				e := b
				e.elem, e.inst = k, samplerElem(b.ref, k)
				elems = append(elems, e)
			}
		}
		for _, e := range elems {
			s.blocks = append(s.blocks, e)
			s.stmts = append(s.stmts, e.glsl())
			decls, init := e.copies()
			s.rmDecls += decls
			s.rmInit += init
		}
		return nil
	}
	first, rest, _ := strings.Cut(st, " ")
	rest = strings.TrimSuffix(strings.TrimSpace(rest), ";")
	switch first {
	case "attribute":
		s.attrs = append(s.attrs, declarators(rest)...)
		s.stmts = append(s.stmts, "")
		return nil
	case "varying":
		s.varyings = append(s.varyings, declarators(rest)...)
		s.stmts = append(s.stmts, "")
		return nil
	case "invariant":
		if strings.HasPrefix(rest, "varying ") {
			s.varyings = append(s.varyings, declarators(strings.TrimPrefix(rest, "varying "))...)
			s.stmts = append(s.stmts, "")
			return nil
		}
	case "uniform":
		if !strings.Contains(rest, "{") {
			s.uniforms = append(s.uniforms, declarators(rest)...)
		}
	}
	s.stmts = append(s.stmts, st+"\n")
	return nil
}

// moveInitializers takes the initializers of the global variables of
// stmts that are not const, which GLSL ES 3.00 allows only when constant
// and WebGL lets be anything, out into assignments main makes first.
func moveInitializers(stmts []string) (out []string, inits string) {
	for _, st := range stmts {
		t := strings.TrimSpace(st)
		if !strings.HasSuffix(t, ";") || !strings.Contains(t, "=") || strings.Contains(t, "{") || strings.Contains(t, "(") && !strings.Contains(t[:strings.IndexByte(t, '(')], "=") {
			out = append(out, st)
			continue
		}
		f := strings.Fields(t)
		if len(f) == 0 || f[0] == "const" || f[0] == "uniform" || f[0] == "precision" || f[0] == "#define" {
			out = append(out, st)
			continue
		}
		body := strings.TrimSuffix(t, ";")
		i := 0
		for i < len(body) && (isIdent(body[i]) || body[i] == ' ') {
			i++
		}
		head := strings.Fields(body[:i])
		if len(head) < 2 {
			out = append(out, st)
			continue
		}
		typ := strings.Join(head[:len(head)-1], " ")
		var names []string
		for _, part := range splitTop(body[len(strings.Join(head[:len(head)-1], " ")):]) {
			n, v, has := strings.Cut(part, "=")
			n = strings.TrimSpace(n)
			names = append(names, n)
			if has {
				inits += n + " = " + strings.TrimSpace(v) + ";\n"
			}
		}
		out = append(out, typ+" "+strings.Join(names, ", ")+";\n")
	}
	return out, inits
}

// splitTop splits s at the commas outside parentheses and brackets.
func splitTop(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// A samplerFunc is a function that takes samplers, which naga takes only
// as globals: its return type, its parameters, which of them are
// samplers and their names, and its body.
type samplerFunc struct {
	typ     string
	params  []string
	sampler []bool
	names   []string
	body    string
}

var paramQualifiers = map[string]bool{"in": true, "out": true, "inout": true, "const": true, "highp": true, "mediump": true, "lowp": true}

// function parses statement st as a function definition, or as a
// prototype when body is false.
func function(st string) (name string, f *samplerFunc, body bool) {
	t := strings.TrimSpace(st)
	o := strings.IndexByte(t, '(')
	b := strings.IndexByte(t, '{')
	if o < 0 || b >= 0 && b < o || strings.HasPrefix(t, "struct") || strings.HasPrefix(t, "uniform") || strings.HasPrefix(t, "#") {
		return "", nil, false
	}
	depth, c := 0, -1
	for i := o; i < len(t) && c < 0; i++ {
		switch t[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				c = i
			}
		}
	}
	if c < 0 {
		return "", nil, false
	}
	head := strings.Fields(t[:o])
	if len(head) < 2 {
		return "", nil, false
	}
	after := strings.TrimSpace(t[c+1:])
	switch {
	case strings.HasPrefix(after, "{"):
		body = true
	case after != ";":
		return "", nil, false
	}
	f = &samplerFunc{typ: strings.Join(head[:len(head)-1], " ")}
	if body {
		f.body = after
	}
	for _, p := range splitTop(t[o+1 : c]) {
		var fs []string
		for _, w := range strings.Fields(p) {
			if !paramQualifiers[w] {
				fs = append(fs, w)
			}
		}
		if len(fs) == 0 || fs[0] == "void" {
			continue
		}
		n := ""
		if len(fs) > 1 {
			n, _, _ = strings.Cut(fs[1], "[")
		}
		f.params = append(f.params, strings.TrimSpace(p))
		f.sampler = append(f.sampler, strings.HasPrefix(fs[0], "sampler"))
		f.names = append(f.names, n)
	}
	return head[len(head)-1], f, body
}

// monomorphize replaces each function of stmts that takes samplers with
// copies of it for the samplers its calls pass, each reading its sampler
// as the global it is, as ANGLE does for backends that take no sampler
// parameters. The copies go just above the first statement that calls
// them, where the samplers they read are declared, as everything the
// function itself uses is.
func monomorphize(stmts []string) ([]string, error) {
	funcs := map[string]*samplerFunc{}
	drop := map[int]bool{}
	for i, st := range stmts {
		name, f, body := function(st)
		if f == nil || !slices.Contains(f.sampler, true) {
			continue
		}
		drop[i] = true
		if body {
			funcs[name] = f
		}
	}
	if len(drop) == 0 {
		return stmts, nil
	}
	made := map[string]bool{}
	copies := map[int][]string{}
	cur := 0
	var rewrite func(s string, depth int) (string, error)
	rewrite = func(s string, depth int) (string, error) {
		if depth > 32 {
			return "", fmt.Errorf("functions taking samplers nest too deep")
		}
		var b strings.Builder
		for i := 0; i < len(s); {
			if !isIdent(s[i]) {
				b.WriteByte(s[i])
				i++
				continue
			}
			j := i
			for j < len(s) && isIdent(s[j]) {
				j++
			}
			w := s[i:j]
			f := funcs[w]
			k := j
			for k < len(s) && (s[k] == ' ' || s[k] == '\t' || s[k] == '\n') {
				k++
			}
			if f == nil || k >= len(s) || s[k] != '(' {
				b.WriteString(w)
				i = j
				continue
			}
			args, end, err := macroArgs(s, k)
			if err != nil {
				return "", err
			}
			if len(args) == 1 && strings.TrimSpace(args[0]) == "" {
				args = nil
			}
			if len(args) != len(f.params) {
				return "", fmt.Errorf("%s takes %d arguments, not %d", w, len(f.params), len(args))
			}
			key := w
			vals := map[string]string{}
			var rest []string
			for n, a := range args {
				a = strings.TrimSpace(a)
				if !f.sampler[n] {
					r, err := rewrite(a, depth+1)
					if err != nil {
						return "", err
					}
					rest = append(rest, r)
					continue
				}
				if firstIdent(a) != a {
					return "", fmt.Errorf("the sampler %s passes to %s is no sampler variable", a, w)
				}
				key += "_gs_" + a
				vals[f.names[n]] = a
			}
			if !made[key] {
				made[key] = true
				var ps []string
				for n, p := range f.params {
					if !f.sampler[n] {
						ps = append(ps, p)
					}
				}
				c, err := rewrite(f.typ+" "+key+"("+strings.Join(ps, ", ")+") "+substitute(f.body, vals), depth+1)
				if err != nil {
					return "", err
				}
				copies[cur] = append(copies[cur], c+"\n")
			}
			b.WriteString(key + "(" + strings.Join(rest, ", ") + ")")
			i = end
		}
		return b.String(), nil
	}
	out := make([]string, len(stmts))
	for i, st := range stmts {
		if drop[i] {
			continue
		}
		cur = i
		r, err := rewrite(st, 0)
		if err != nil {
			return nil, err
		}
		out[i] = strings.Join(copies[i], "") + r
	}
	return out, nil
}

// identifiers are the names stmts use.
func identifiers(stmts []string) map[string]bool {
	names := map[string]bool{}
	for _, st := range stmts {
		for i := 0; i < len(st); {
			if !isIdent(st[i]) {
				i++
				continue
			}
			j := i
			for j < len(st) && isIdent(st[j]) {
				j++
			}
			names[st[i:j]] = true
			i = j
		}
	}
	return names
}

// insertIntoMain puts code at the start of the body of the function main
// of stmts, renamed to name.
func insertIntoMain(stmts []string, name, code string) []string {
	for i, st := range stmts {
		t := strings.TrimSpace(st)
		if !strings.HasPrefix(t, "void") {
			continue
		}
		rest := strings.TrimSpace(t[4:])
		if !strings.HasPrefix(rest, "main") {
			continue
		}
		after := strings.TrimSpace(rest[4:])
		if !strings.HasPrefix(after, "(") {
			continue
		}
		b := strings.IndexByte(t, '{')
		if b < 0 {
			continue
		}
		stmts[i] = "void " + name + strings.TrimSpace(t[strings.Index(t, "main")+4:b]) + "{\n" + code + t[b+1:] + "\n"
	}
	return stmts
}

func declare(qual string, d decl) string {
	prec := d.prec
	if prec == "" && !isSamplerType(d.typ) && !strings.HasPrefix(d.typ, "bool") {
		prec = "highp"
	}
	return strings.TrimSpace(d.interp+" "+qual+" "+prec+" "+d.typ) + " " + d.name + d.array + ";\n"
}

// isSamplerType is whether typ is one of GLSL ES 3.00's sampler types.
func isSamplerType(typ string) bool {
	t := strings.TrimLeft(typ, "iu")
	return strings.HasPrefix(t, "sampler")
}

// slots is how many attribute locations an attribute of typ takes: one
// for each column of a matrix.
func slots(typ string) int {
	if strings.HasPrefix(typ, "mat") && len(typ) >= 4 {
		return int(typ[3] - '0')
	}
	return 1
}

// program is the GLSL ES 3.00 a linked pair of WebGL shaders becomes.
type program struct {
	// capture is the vertex shader with its outputs as globals and no
	// main yet, which transform feedback adds one to that writes them out.
	capture  string
	outs     []decl // the vertex shader's outputs
	vs, fs   string
	attrs    []decl
	locs     map[string]int
	uniforms []decl // of either stage, the vertex shader's first
	fragH    bool   // the fragment shader reads gs_H, which turns gl_FragCoord.y into GL's
	// samplerArrays are the lengths of the arrays of samplers, whose
	// elements the shaders declare as samplers of their own.
	samplerArrays map[string]int
	structs       map[string][]decl // the fields of the shaders' structs
	outputs       []decl            // a GLSL ES 3.00 fragment shader's, by location
	outMask       uint32            // the locations the fragment shader writes
	blocks        []block           // the vertex shader's uniform blocks, then those only the fragment shader declares
	es3           bool
}

// free is whether the n locations from l are free of used.
func free(used map[int]bool, l, n int) bool {
	for k := range n {
		if used[l+k] {
			return false
		}
	}
	return true
}

// A uniformBlock is a uniform block a shader declares: its name, its
// instance name, if any, and its members. Each element of an array of
// blocks is one, of its own name and instance, n long, ref the instance
// its shader names them by and elem its index; elem is -1 for no array.
type uniformBlock struct {
	name, inst string
	members    []decl
	ref        string
	n, elem    int
}

// blockDef parses st as the declaration of a uniform block.
func blockDef(st string) (uniformBlock, bool) {
	_, _, storage, rest, ok := qualified(st)
	if !ok || storage != "uniform" {
		return uniformBlock{}, false
	}
	o, c := strings.IndexByte(rest, '{'), strings.LastIndexByte(rest, '}')
	if o < 0 || c < o {
		return uniformBlock{}, false
	}
	b := uniformBlock{name: strings.TrimSpace(rest[:o]), inst: strings.TrimSpace(rest[c+1:]), elem: -1}
	b.ref = b.inst
	if i := strings.IndexByte(b.inst, '['); i >= 0 {
		b.ref, b.n = strings.TrimSpace(b.inst[:i]), arrayLen(strings.ReplaceAll(b.inst[i:], " ", ""))
		b.inst = b.ref
	}
	rowMajor, _ := majorness(strings.TrimSpace(st), false)
	for f := range strings.SplitSeq(rest[o+1:c], ";") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		rm, f := majorness(f, rowMajor)
		for _, d := range declarators(f) {
			if t := transposed(d.typ); rm && t != "" {
				d.rm, d.typ = d.typ, t
			}
			b.members = append(b.members, d)
		}
	}
	return b, b.name != ""
}

// majorness is whether a matrix declared by st, row major unless it says
// otherwise if rowMajor, is row major, and st without its layout.
func majorness(st string, rowMajor bool) (bool, string) {
	r, ok := strings.CutPrefix(st, "layout")
	if !ok {
		return rowMajor, st
	}
	r = strings.TrimSpace(r)
	c := strings.IndexByte(r, ')')
	if !strings.HasPrefix(r, "(") || c < 0 {
		return rowMajor, st
	}
	for id := range strings.SplitSeq(r[1:c], ",") {
		switch strings.TrimSpace(id) {
		case "row_major":
			rowMajor = true
		case "column_major":
			rowMajor = false
		}
	}
	return rowMajor, strings.TrimSpace(r[c+1:])
}

// transposed is the matrix type typ transposed, "" if typ is none.
func transposed(typ string) string {
	if !strings.HasPrefix(typ, "mat") {
		return ""
	}
	c, r, ok := strings.Cut(typ[3:], "x")
	if !ok {
		return typ
	}
	return "mat" + r + "x" + c
}

// apiName is the name WebGL gives b.
func (b uniformBlock) apiName() string {
	if b.elem < 0 {
		return b.name
	}
	return b.name + "[" + strconv.Itoa(b.elem) + "]"
}

// glsl is b declared as naga reads it: std140, the members it copies
// held in another type of the same data, renamed by copiedName.
func (b uniformBlock) glsl() string {
	var s strings.Builder
	name := b.name
	if b.elem >= 0 {
		name = samplerElem(name, b.elem)
	}
	fmt.Fprintf(&s, "layout(std140) uniform %s {\n", name)
	for _, d := range b.members {
		if copied(d) {
			d.name = copiedName(d.name)
			if cols, rows := matrixSize(d.typ); rows == 2 {
				d.typ, d.array = "vec4", "["+strconv.Itoa(cols*arrayLen(d.array))+"]"
			}
		}
		s.WriteString(declare("", d))
	}
	fmt.Fprintf(&s, "} %s;\n", b.inst)
	return s.String()
}

// copied is whether member d of a uniform block is held in the block in
// another type, and copied to a variable of its own as main starts: a
// row-major matrix, as its transpose, and a matrix of two rows, which
// naga cannot lay out as std140 does, as a vec4 for each column.
func copied(d decl) bool {
	_, rows := matrixSize(d.typ)
	return d.rm != "" || rows == 2
}

// copiedName is the name a member of a uniform block copied takes in the
// block.
func copiedName(name string) string { return "gs_u_" + name }

// matrixSize is the columns and rows of the matrix type typ, 0, 0 if it
// is no matrix.
func matrixSize(typ string) (cols, rows int) {
	t, ok := strings.CutPrefix(typ, "mat")
	if !ok || t == "" {
		return 0, 0
	}
	c, r, ok := strings.Cut(t, "x")
	if !ok {
		r = c
	}
	cols, err1 := strconv.Atoi(c)
	rows, err2 := strconv.Atoi(r)
	if err1 != nil || err2 != nil {
		return 0, 0
	}
	return cols, rows
}

// copies are the declarations of the variables the members of b copied
// go to, and the code that fills them.
func (b uniformBlock) copies() (decls, init string) {
	for _, d := range b.members {
		if !copied(d) {
			continue
		}
		g, from := d.name, copiedName(d.name)
		if b.inst != "" {
			g, from = copiedName(b.inst+"_"+d.name), b.inst+"."+from
		}
		typ := d.typ
		if d.rm != "" {
			typ = d.rm
		}
		decls += declare("", decl{prec: d.prec, typ: typ, name: g, array: d.array})
		cols, rows := matrixSize(d.typ)
		for e := range arrayLen(d.array) {
			to, v := g, from
			if d.array != "" {
				to, v = fmt.Sprintf("%s[%d]", g, e), fmt.Sprintf("%s[%d]", from, e)
			}
			if rows == 2 {
				cs := make([]string, cols)
				for c := range cols {
					cs[c] = fmt.Sprintf("%s[%d].xy", from, e*cols+c)
				}
				v = d.typ + "(" + strings.Join(cs, ", ") + ")"
			}
			if d.rm != "" {
				v = "transpose(" + v + ")"
			}
			init += to + " = " + v + ";\n"
		}
	}
	return decls, init
}

// A block is a uniform block of a program: the stages that declare it,
// by what instance name, and that use it, and the binding the bind group
// holds it at, its data at the binding point point.
type block struct {
	name    string
	members []decl
	// base is the name of b's members' prefix, and elem b's index in its
	// array of blocks, -1 for none.
	base    string
	elem    int
	inst    [2]string
	decl    [2]bool
	refs    [2]bool
	binding uint32
	point   uint32
}

// key is the name naga binds b by in stage st.
func (b *block) key(st int) string {
	if b.inst[st] != "" {
		return b.inst[st]
	}
	return b.name
}

func (b *block) active() bool { return b.refs[0] || b.refs[1] }

// A blockMember is a member of a uniform block, as WebGL names it, with
// its place in the block's std140 data.
type blockMember struct {
	name, typ                         string
	size                              int
	offset, arrayStride, matrixStride int
	rowMajor                          bool
}

// layout is the members of b, those of its structs each on its own, and
// the size of its data, which ends where its last member does.
func (b *block) layout(structs map[string][]decl) (members []blockMember, size int) {
	prefix := ""
	if b.inst[0] != "" || b.inst[1] != "" {
		prefix = b.base
	}
	structLayout(prefix, b.members, structs, func(name string, d decl, off int) {
		if strings.Contains(name, "."+padPrefix) {
			return
		}
		m := blockMember{name: strings.TrimPrefix(name, "."), typ: d.typ, size: 1, offset: off, rowMajor: d.rm != ""}
		if m.rowMajor {
			m.typ = d.rm
		}
		if d.array != "" {
			_, all := std140(d.typ, d.array, structs)
			m.name += "[0]"
			m.size = arrayLen(d.array)
			m.arrayStride = all / m.size
		}
		if _, cols := elemSize(d.typ); cols > 1 {
			m.matrixStride = 16
		}
		members = append(members, m)
	})
	off := 0
	for _, f := range b.members {
		align, n := std140(f.typ, f.array, structs)
		off = (off+align-1)&^(align-1) + n
	}
	return members, off
}

// structDef parses st as the definition of a struct.
func structDef(st string) (name string, fields []decl, ok bool) {
	t, ok := strings.CutPrefix(strings.TrimSpace(st), "struct")
	if !ok {
		return "", nil, false
	}
	o, c := strings.IndexByte(t, '{'), strings.LastIndexByte(t, '}')
	if o < 0 || c < o {
		return "", nil, false
	}
	name = strings.TrimSpace(t[:o])
	for f := range strings.SplitSeq(t[o+1:c], ";") {
		if f = strings.TrimSpace(f); f != "" {
			fields = append(fields, declarators(f)...)
		}
	}
	return name, fields, name != ""
}

// arrayLen is the length array, as "[4]", gives, 1 if it is empty.
func arrayLen(array string) int {
	if array == "" {
		return 1
	}
	n, err := strconv.Atoi(strings.Trim(array, "[]"))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

// std140 is the alignment and size GLSL's std140 rules give a member of
// type typ, array its array suffix, in a uniform block, the size of a
// struct coming from structs.
func std140(typ, array string, structs map[string][]decl) (align, size int) {
	if fields, ok := structs[typ]; ok {
		align, size = 16, structLayout("", fields, structs, nil)
	} else {
		col, cols := elemSize(typ)
		switch {
		case cols > 1:
			align, size = 16, 16*cols
		case col == 12:
			align, size = 16, 12
		default:
			align, size = col, col
		}
		if array != "" {
			align, size = 16, (size+15)&^15
		}
	}
	return align, size * arrayLen(array)
}

// structLayout lays out fields as std140 does, giving leaf each member
// that is no struct, with its name under prefix and its offset, and
// returns the struct's size.
func structLayout(prefix string, fields []decl, structs map[string][]decl, leaf func(name string, d decl, off int)) int {
	off := 0
	for _, f := range fields {
		align, size := std140(f.typ, f.array, structs)
		off = (off + align - 1) &^ (align - 1)
		if sub, ok := structs[f.typ]; ok {
			n := arrayLen(f.array)
			for e := range n {
				name := prefix + "." + f.name
				if f.array != "" {
					name += "[" + strconv.Itoa(e) + "]"
				}
				at := off + e*size/n
				structLayout(name, sub, structs, func(name string, d decl, o int) {
					if leaf != nil {
						leaf(name, d, at+o)
					}
				})
			}
		} else if leaf != nil {
			leaf(prefix+"."+f.name, f, off)
		}
		off += size
	}
	return (off + 15) &^ 15
}

// padPrefix names the members padStructs adds.
const padPrefix = "gs_pad"

// padStructs pads each struct of structs whose members end short of a
// multiple of 16 bytes with floats up to it, in stmts too, whose
// constructors of it it gives zeros for them. naga's GLSL frontend lays a
// struct inside a uniform or another struct out as std140, its size
// rounded up to 16, as a type of its own: the struct itself, which a
// function takes or a variable holds, is then another type than the one
// a uniform or a member gives it. Padded, the two are the same.
func padStructs(stmts [2][]string, structs map[string][]decl) [2][]string {
	pads := map[string]int{}
	var pad func(name string)
	pad = func(name string) {
		if _, done := pads[name]; done {
			return
		}
		pads[name] = 0
		off := 0
		for _, f := range structs[name] {
			if structs[f.typ] != nil {
				pad(f.typ)
			}
			align, size := std140(f.typ, f.array, structs)
			off = (off+align-1)&^(align-1) + size
		}
		n := (16 - off%16) % 16 / 4
		pads[name] = n
		for k := range n {
			structs[name] = append(structs[name], decl{typ: "float", name: padPrefix + strconv.Itoa(k)})
		}
	}
	for name := range structs {
		pad(name)
	}
	var out [2][]string
	for st, ss := range stmts {
		for _, t := range ss {
			if name, _, ok := structDef(t); ok && pads[name] > 0 {
				c := strings.LastIndexByte(t, '}')
				var b strings.Builder
				for k := range pads[name] {
					fmt.Fprintf(&b, " float %s%d;", padPrefix, k)
				}
				t = t[:c] + b.String() + " " + t[c:]
			}
			out[st] = append(out[st], padConstructors(t, pads))
		}
	}
	return out
}

// padConstructors is st with the constructors of the structs pads pads
// given zeros for the padding.
func padConstructors(st string, pads map[string]int) string {
	var b strings.Builder
	for j := 0; j < len(st); {
		if !isIdent(st[j]) || j > 0 && isIdent(st[j-1]) {
			b.WriteByte(st[j])
			j++
			continue
		}
		e := j
		for e < len(st) && isIdent(st[e]) {
			e++
		}
		w := st[j:e]
		b.WriteString(w)
		n := pads[w]
		k := e
		for k < len(st) && (st[k] == ' ' || st[k] == '\t' || st[k] == '\n') {
			k++
		}
		if n == 0 || k >= len(st) || st[k] != '(' || strings.HasSuffix(strings.TrimSpace(st[:j]), "struct") {
			j = e
			continue
		}
		depth, c := 0, k
		for ; c < len(st); c++ {
			if st[c] == '(' {
				depth++
			} else if st[c] == ')' {
				if depth--; depth == 0 {
					break
				}
			}
		}
		if c >= len(st) {
			j = e
			continue
		}
		b.WriteString(padConstructors(st[e:c], pads))
		b.WriteString(strings.Repeat(", 0.0", n))
		j = c
	}
	return b.String()
}

// rewriteBlockRefs has stmts name each element of an array of blocks
// by its own instance, and the members of blocks with an instance that
// are copied by the variables they are copied to.
func rewriteBlockRefs(stmts []string, blocks []uniformBlock) ([]string, error) {
	arrays, rm := map[string]int{}, map[string]bool{}
	for _, b := range blocks {
		if b.elem >= 0 {
			arrays[b.ref] = b.n
		}
		for _, d := range b.members {
			if copied(d) && b.inst != "" {
				rm[b.inst+"."+d.name] = true
			}
		}
	}
	if len(arrays) == 0 && len(rm) == 0 {
		return stmts, nil
	}
	out := make([]string, len(stmts))
	skip := func(st string, o int) int {
		for o < len(st) && (st[o] == ' ' || st[o] == '\t' || st[o] == '\n') {
			o++
		}
		return o
	}
	for i, st := range stmts {
		if _, ok := blockDef(st); ok {
			out[i] = st
			continue
		}
		var b strings.Builder
		for j := 0; j < len(st); {
			if !isIdent(st[j]) || j > 0 && (isIdent(st[j-1]) || st[j-1] == '.') {
				b.WriteByte(st[j])
				j++
				continue
			}
			k := j
			for k < len(st) && isIdent(st[k]) {
				k++
			}
			w := st[j:k]
			if n := arrays[w]; n > 0 {
				o := skip(st, k)
				c := strings.IndexByte(st[o:], ']')
				if o >= len(st) || st[o] != '[' || c < 0 {
					return nil, fmt.Errorf("the array of uniform blocks %s is used whole", w)
				}
				e, err := strconv.Atoi(strings.TrimSpace(st[o+1 : o+c]))
				if err != nil || e < 0 || e >= n {
					return nil, fmt.Errorf("the array of uniform blocks %s is indexed with %q, not a constant index within it", w, strings.TrimSpace(st[o+1:o+c]))
				}
				w, k = samplerElem(w, e), o+c+1
			}
			if d := skip(st, k); d < len(st) && st[d] == '.' {
				m := skip(st, d+1)
				e := m
				for e < len(st) && isIdent(st[e]) {
					e++
				}
				if rm[w+"."+st[m:e]] {
					w, k = copiedName(w+"_"+st[m:e]), e
				}
			}
			b.WriteString(w)
			j = k
		}
		out[i] = b.String()
	}
	return out, nil
}

// samplerElem names element k of the array of samplers name.
func samplerElem(name string, k int) string { return name + "_gs" + strconv.Itoa(k) }

// splitSamplerArrays declares each element of the arrays of samplers of
// stmts as a sampler of its own, as naga has no arrays of them, and has
// the uses of an element, which WebGL 1 indexes with constants, name it.
func splitSamplerArrays(stmts []string, arrays map[string]int, es3 bool) ([]string, error) {
	consts := map[string]bool{}
	for _, st := range stmts {
		if !strings.Contains(st, "{") {
			maps.Copy(consts, indexNames(st))
		}
	}
	out := make([]string, len(stmts))
	for i, st := range stmts {
		var indices map[string]bool
		if !es3 {
			indices = indexNames(st)
			maps.Copy(indices, consts)
		}
		t := strings.TrimSpace(st)
		if rest, ok := strings.CutPrefix(t, "uniform "); ok && !strings.Contains(rest, "{") {
			ds := declarators(strings.TrimSuffix(strings.TrimSpace(rest), ";"))
			split := false
			for _, d := range ds {
				split = split || arrays[d.name] > 0
			}
			if split {
				var b strings.Builder
				for _, d := range ds {
					n := arrays[d.name]
					if n == 0 {
						b.WriteString(declare("uniform", d))
						continue
					}
					for k := range n {
						e := d
						e.name, e.array = samplerElem(d.name, k), ""
						b.WriteString(declare("uniform", e))
					}
				}
				out[i] = b.String()
				continue
			}
		}
		var b strings.Builder
		for j, expanded := 0, 0; j < len(st); {
			if !isIdent(st[j]) {
				b.WriteByte(st[j])
				j++
				continue
			}
			k := j
			for k < len(st) && isIdent(st[k]) {
				k++
			}
			w := st[j:k]
			n := arrays[w]
			if n == 0 || st[j] >= '0' && st[j] <= '9' {
				b.WriteString(w)
				j = k
				continue
			}
			o := k
			for o < len(st) && (st[o] == ' ' || st[o] == '\t' || st[o] == '\n') {
				o++
			}
			c := -1
			if o < len(st) && st[o] == '[' {
				c = closing(st, o, '[', ']')
			}
			if c < 0 {
				return nil, fmt.Errorf("the array of samplers %s is used whole", w)
			}
			index := strings.TrimSpace(st[o+1 : c])
			if e, err := strconv.Atoi(index); err == nil && e >= 0 && e < n {
				b.WriteString(samplerElem(w, e))
				j = c + 1
				continue
			}
			call, end := enclosingCall(st, j)
			if !constantIndex(index, indices) || call < 0 || expanded >= 64 {
				return nil, fmt.Errorf("the array of samplers %s is indexed with %q, not a constant index within it", w, index)
			}
			// GLSL ES 1.00 lets loop indices index samplers: the call is
			// made with each element in turn, the one index picks taken.
			var alt strings.Builder
			alt.WriteString("(")
			for e := range n - 1 {
				fmt.Fprintf(&alt, "(%s) == %d ? %s%s[%d]%s : ", index, e, st[call:j], w, e, st[c+1:end])
			}
			fmt.Fprintf(&alt, "%s%s[%d]%s)", st[call:j], w, n-1, st[c+1:end])
			st = st[:call] + alt.String() + st[end:]
			b.Reset()
			j, expanded = 0, expanded+1
		}
		out[i] = b.String()
	}
	return out, nil
}

// closing is the index of the bracket close that closes the one open at
// i of s, -1 if none does.
func closing(s string, i int, open, close byte) int {
	depth := 0
	for k := i; k < len(s); k++ {
		switch s[k] {
		case open:
			depth++
		case close:
			if depth--; depth == 0 {
				return k
			}
		}
	}
	return -1
}

// enclosingCall is where the call whose arguments hold s[i] starts, its
// name, and ends, after its closing parenthesis; -1 if s[i] is in none.
func enclosingCall(s string, i int) (int, int) {
	depth := 0
	for p := i - 1; p >= 0; p-- {
		switch s[p] {
		case ')':
			depth++
		case '(':
			if depth > 0 {
				depth--
				continue
			}
			n := p
			for n > 0 && (s[n-1] == ' ' || s[n-1] == '\t' || s[n-1] == '\n') {
				n--
			}
			start := n
			for start > 0 && isIdent(s[start-1]) {
				start--
			}
			if start == n || keywords[s[start:n]] {
				return -1, -1
			}
			end := closing(s, p, '(', ')')
			if end < 0 {
				return -1, -1
			}
			return start, end + 1
		}
	}
	return -1, -1
}

var keywords = map[string]bool{"if": true, "for": true, "while": true, "return": true}

// indexNames are the names a GLSL ES 1.00 constant-index-expression may
// use: the indices of loops and constants.
func indexNames(text string) map[string]bool {
	names := map[string]bool{"int": true, "float": true}
	for _, m := range loopIndex.FindAllStringSubmatch(text, -1) {
		names[m[1]] = true
	}
	for _, m := range constDecl.FindAllStringSubmatch(text, -1) {
		for part := range strings.SplitSeq(m[1], ",") {
			part = strings.TrimSpace(part)
			k := 0
			for k < len(part) && isIdent(part[k]) {
				k++
			}
			if k > 0 && (part[0] < '0' || part[0] > '9') {
				names[part[:k]] = true
			}
		}
	}
	return names
}

var (
	loopIndex = regexp.MustCompile(`\bfor\s*\(\s*(?:(?:highp|mediump|lowp)\s+)?(?:int|float)\s+(\w+)`)
	constDecl = regexp.MustCompile(`\bconst\s+(?:(?:highp|mediump|lowp)\s+)?\w+\s+([^;]*);`)
)

// constantIndex is whether index uses no names but those of names, as a
// GLSL ES 1.00 constant-index-expression; nil names allow none.
func constantIndex(index string, names map[string]bool) bool {
	if names == nil {
		return false
	}
	for j := 0; j < len(index); {
		if !isIdent(index[j]) || index[j] >= '0' && index[j] <= '9' {
			k := j + 1
			for k < len(index) && isIdent(index[k]) && index[j] >= '0' && index[j] <= '9' {
				k++
			}
			j = k
			continue
		}
		k := j
		for k < len(index) && isIdent(index[k]) {
			k++
		}
		if !names[index[j:k]] {
			return false
		}
		j = k
	}
	return true
}

// translate turns a WebGL vertex and fragment shader into GLSL ES 3.00
// naga parses, placing the attributes at the locations their layouts or
// bound give them, the rest after them in order. GLSL ES 3.00 shaders
// are taken when es3 is set, as WebGL 2 takes them.
func translate(vsText, fsText string, bound map[string]int, es3 bool) (*program, error) {
	vs, err := parse(vsText, false, es3)
	if err != nil {
		return nil, fmt.Errorf("vertex shader: %w", err)
	}
	fs, err := parse(fsText, true, es3)
	if err != nil {
		return nil, fmt.Errorf("fragment shader: %w", err)
	}
	if vs.es3 != fs.es3 {
		return nil, errors.New("Version mismatch between vertex and fragment shaders")
	}
	// The attributes are those the vertex shader uses, as ANGLE's
	// translator reports them active; the others are left out.
	usedNames := identifiers(vs.stmts)
	var attrs []decl
	for _, a := range vs.attrs {
		if usedNames[a.name] {
			attrs = append(attrs, a)
		}
	}
	vs.attrs = attrs
	p := &program{attrs: vs.attrs, locs: map[string]int{}, samplerArrays: map[string]int{}, structs: map[string][]decl{}, es3: vs.es3}
	for _, st := range append(append([]string(nil), vs.stmts...), fs.stmts...) {
		if name, fields, ok := structDef(st); ok {
			p.structs[name] = fields
		}
	}
	for st, src := range [2]*source{vs, fs} {
		var rest []string
		for _, t := range src.stmts {
			if _, ok := blockDef(t); !ok {
				rest = append(rest, t)
			}
		}
		ids := identifiers(rest)
		// Chrome lists a stage's arrays of blocks after its other blocks.
		blocks := slices.Clone(src.blocks)
		slices.SortStableFunc(blocks, func(a, b uniformBlock) int { return min(a.elem+1, 1) - min(b.elem+1, 1) })
		for _, ub := range blocks {
			i := slices.IndexFunc(p.blocks, func(b block) bool { return b.name == ub.apiName() })
			if i < 0 {
				i = len(p.blocks)
				p.blocks = append(p.blocks, block{name: ub.apiName(), members: ub.members, base: ub.name, elem: ub.elem})
			}
			b := &p.blocks[i]
			b.inst[st], b.decl[st] = ub.inst, true
			if ub.ref != "" {
				b.refs[st] = ids[ub.ref]
			} else {
				b.refs[st] = slices.ContainsFunc(ub.members, func(d decl) bool { return ids[d.name] })
			}
		}
		if src.stmts, err = rewriteBlockRefs(src.stmts, src.blocks); err != nil {
			return nil, fmt.Errorf("%s shader: %w", [2]string{"vertex", "fragment"}[st], err)
		}
	}
	if p.samplerArrays, err = samplerArrays(append(append([]decl(nil), vs.uniforms...), fs.uniforms...)); err != nil {
		return nil, err
	}
	if len(p.samplerArrays) > 0 {
		if vs.stmts, err = splitSamplerArrays(vs.stmts, p.samplerArrays, vs.es3); err != nil {
			return nil, fmt.Errorf("vertex shader: %w", err)
		}
		if fs.stmts, err = splitSamplerArrays(fs.stmts, p.samplerArrays, fs.es3); err != nil {
			return nil, fmt.Errorf("fragment shader: %w", err)
		}
	}
	if vs.stmts, err = monomorphize(vs.stmts); err != nil {
		return nil, fmt.Errorf("vertex shader: %w", err)
	}
	if fs.stmts, err = monomorphize(fs.stmts); err != nil {
		return nil, fmt.Errorf("fragment shader: %w", err)
	}
	used := map[int]bool{}
	for _, a := range vs.attrs {
		l, ok := a.loc, a.loc >= 0
		if !ok {
			l, ok = bound[a.name]
		}
		if ok {
			p.locs[a.name] = l
			for k := range slots(a.typ) {
				used[l+k] = true
			}
		}
	}
	next := 0
	for _, a := range vs.attrs {
		if _, ok := p.locs[a.name]; ok {
			continue
		}
		n := slots(a.typ)
		for !free(used, next, n) {
			next++
		}
		p.locs[a.name] = next
		for k := range n {
			used[next+k] = true
		}
	}

	// Varyings: every one the vertex shader writes, in its order, then
	// those only the fragment shader declares, in both shaders alike.
	vary := append([]decl(nil), vs.varyings...)
	seen := map[string]bool{}
	for _, v := range vary {
		seen[v.name] = true
	}
	for _, v := range fs.varyings {
		if !seen[v.name] {
			vary = append(vary, v)
		}
	}
	fsDecl := map[string]decl{}
	for _, v := range fs.varyings {
		fsDecl[v.name] = v
	}

	var vh, fh strings.Builder
	vh.WriteString("#version 300 es\n")
	// A matrix attribute comes in as a vector input per column, which the
	// matrix is made of before main runs: SPIR-V's matrix inputs are not
	// read the same way by every backend.
	var matInit strings.Builder
	for _, a := range vs.attrs {
		a.interp = ""
		n := slots(a.typ)
		if n == 1 {
			fmt.Fprintf(&vh, "layout(location = %d) %s", p.locs[a.name], declare("in", a))
			continue
		}
		col := a
		col.typ = "vec" + a.typ[len(a.typ)-1:]
		cols := make([]string, n)
		for k := range n {
			col.name = fmt.Sprintf("gs_%s_%d", a.name, k)
			cols[k] = col.name
			fmt.Fprintf(&vh, "layout(location = %d) %s", p.locs[a.name]+k, declare("in", col))
		}
		vh.WriteString(declare("", a))
		fmt.Fprintf(&matInit, "%s = %s(%s);\n", a.name, a.typ, strings.Join(cols, ", "))
	}
	outsAt := vh.Len()
	var private strings.Builder
	for _, v := range vary {
		vh.WriteString(declare("out", v))
		v.interp = ""
		private.WriteString(declare("", v))
	}
	outsEnd := vh.Len()
	fh.WriteString("#version 300 es\n")
	for _, v := range vary {
		d := v
		if f, ok := fsDecl[v.name]; ok {
			if f.prec != "" {
				d.prec = f.prec
			}
			d.interp = f.interp
		}
		fh.WriteString(declare("in", d))
	}
	if fs.usesFragData {
		fh.WriteString("out highp vec4 gs_FragColor;\n")
	}
	// naga takes no location on a fragment output, as GLSL ES 3.00 gives
	// one, but places the outputs in the order they are declared: they are
	// declared in their locations' order, a gap held by an output of its own.
	if fs.es3 {
		outs := append([]decl(nil), fs.outputs...)
		if len(outs) == 1 && outs[0].loc < 0 {
			outs[0].loc = 0
		}
		sort.SliceStable(outs, func(i, j int) bool { return outs[i].loc < outs[j].loc })
		at := 0
		for _, o := range outs {
			for ; at < o.loc; at++ {
				fmt.Fprintf(&fh, "out highp vec4 gs_out%d;\n", at)
			}
			l := o.loc
			o.loc = -1
			fh.WriteString(declare("out", o))
			at = l + arrayLen(o.array)
			for k := l; k < at && k < 32; k++ {
				p.outMask |= 1 << k
			}
			o.loc = l
			p.outputs = append(p.outputs, o)
		}
	} else {
		p.outMask = 1
	}
	padded := padStructs([2][]string{vs.stmts, fs.stmts}, p.structs)
	vs.stmts, fs.stmts = padded[0], padded[1]
	vstmts, vinit := moveInitializers(vs.stmts)
	vstmts = insertIntoMain(vstmts, "gs_main", matInit.String()+vs.rmInit+vinit)
	// gs_V is the viewport's size. Chrome snaps vertices to 1/16 of a
	// pixel, as SwiftShader does, which decides the edge pixels and samples
	// of what it draws. Every image is drawn upside down, its row 0 the
	// bottom one GL counts from.
	vh.WriteString("uniform highp vec2 gs_V;\n")
	vh.WriteString(vs.rmDecls)
	vh.WriteString(builtins(vstmts))
	head := vh.String()
	p.capture = head[:outsAt] + private.String() + head[outsEnd:] + strings.Join(vstmts, "")
	p.outs = vs.varyings
	vstmts = append(vstmts, `void main() {
 gs_main();
 if (gl_Position.w > 0.0) {
  highp vec2 gs_w = floor((gl_Position.xy / gl_Position.w * 0.5 + 0.5) * gs_V * 16.0 + 0.5) / 16.0;
  gl_Position.xy = (gs_w / gs_V * 2.0 - 1.0) * gl_Position.w;
 }
 gl_Position.z = (gl_Position.z + gl_Position.w) * 0.5;
 gl_Position.y = -gl_Position.y;
}
`)

	fstmts, finit := moveInitializers(fs.stmts)
	finit = fs.rmInit + finit
	fh.WriteString(fs.rmDecls)
	fh.WriteString(builtins(fstmts))
	if fs.usesFragCoord {
		fh.WriteString("uniform highp vec2 gs_H;\nhighp vec4 gs_FragCoord;\n")
		finit = "gs_FragCoord = vec4(gl_FragCoord.x, gs_H.x + gs_H.y * gl_FragCoord.y, gl_FragCoord.z, gl_FragCoord.w);\n" + finit
		p.fragH = true
	}
	fstmts = insertIntoMain(fstmts, "main", finit)

	p.vs = vh.String() + strings.Join(vstmts, "")
	p.fs = fh.String() + strings.Join(fstmts, "")
	names := map[string]bool{}
	for _, u := range append(append([]decl(nil), vs.uniforms...), fs.uniforms...) {
		if !names[u.name] {
			names[u.name] = true
			p.uniforms = append(p.uniforms, u)
		}
	}
	sort.SliceStable(p.attrs, func(i, j int) bool { return p.locs[p.attrs[i].name] < p.locs[p.attrs[j].name] })
	return p, nil
}
