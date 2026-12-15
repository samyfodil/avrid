package gpu

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// A decl is a declarator of an attribute, varying or uniform: its
// precision, type and name, and its array suffix ("[4]") if it has one.
type decl struct {
	prec, typ, name, array string
}

// source is a GLSL ES 1.00 shader taken apart for translate: its text
// without comments, split into top-level statements.
type source struct {
	stmts                       []string // top-level statements, each with its terminator
	attrs, varyings, uniforms   []decl
	usesFragCoord, usesFragData bool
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
// 1.00 and 3.00.
func renameIdents(s string) string {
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

// parse splits shader text into its directives and top-level statements
// and records the declarations translate rewrites.
func parse(text string) (*source, error) {
	s := &source{}
	text, err := preprocess(stripComments(text))
	if err != nil {
		return nil, err
	}
	s.usesFragCoord = strings.Contains(text, "gl_FragCoord")
	s.usesFragData = strings.Contains(text, "gl_FragColor") || strings.Contains(text, "gl_FragData")
	text = renameIdents(text)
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
				if !strings.HasPrefix(st, "struct") && !strings.HasPrefix(st, "uniform") {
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
	return s, nil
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
		d := decl{prec: prec, typ: typ, name: n}
		if i := strings.IndexByte(n, '['); i >= 0 {
			d.name, d.array = n[:i], n[i:]
		}
		if d.name != "" {
			out = append(out, d)
		}
	}
	return out
}

func (s *source) statement(st string) error {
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
	if prec == "" && !strings.HasPrefix(d.typ, "sampler") && d.typ != "bool" {
		prec = "highp"
	}
	return strings.TrimSpace(qual+" "+prec+" "+d.typ) + " " + d.name + d.array + ";\n"
}

// program is the GLSL ES 3.00 a linked pair of WebGL shaders becomes.
type program struct {
	vs, fs   string
	attrs    []decl
	locs     map[string]int
	uniforms []decl // of either stage, the vertex shader's first
	fragH    bool   // the fragment shader reads gs_H, which turns gl_FragCoord.y into GL's
	// samplerArrays are the lengths of the arrays of samplers, whose
	// elements the shaders declare as samplers of their own.
	samplerArrays map[string]int
	structs       map[string][]decl // the fields of the shaders' structs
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

// samplerElem names element k of the array of samplers name.
func samplerElem(name string, k int) string { return name + "_gs" + strconv.Itoa(k) }

// splitSamplerArrays declares each element of the arrays of samplers of
// stmts as a sampler of its own, as naga has no arrays of them, and has
// the uses of an element, which WebGL 1 indexes with constants, name it.
func splitSamplerArrays(stmts []string, arrays map[string]int) ([]string, error) {
	out := make([]string, len(stmts))
	for i, st := range stmts {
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
		for j := 0; j < len(st); {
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
			c := strings.IndexByte(st[o:], ']')
			if o >= len(st) || st[o] != '[' || c < 0 {
				return nil, fmt.Errorf("the array of samplers %s is used whole", w)
			}
			e, err := strconv.Atoi(strings.TrimSpace(st[o+1 : o+c]))
			if err != nil || e < 0 || e >= n {
				return nil, fmt.Errorf("the array of samplers %s is indexed with %q, not a constant index within it", w, strings.TrimSpace(st[o+1:o+c]))
			}
			b.WriteString(samplerElem(w, e))
			j = o + c + 1
		}
		out[i] = b.String()
	}
	return out, nil
}

// translate turns a WebGL vertex and fragment shader into GLSL ES 3.00
// naga parses, placing the attributes at the locations bound, the rest
// after them in order.
func translate(vsText, fsText string, bound map[string]int) (*program, error) {
	vs, err := parse(vsText)
	if err != nil {
		return nil, fmt.Errorf("vertex shader: %w", err)
	}
	fs, err := parse(fsText)
	if err != nil {
		return nil, fmt.Errorf("fragment shader: %w", err)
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
	p := &program{attrs: vs.attrs, locs: map[string]int{}, samplerArrays: map[string]int{}, structs: map[string][]decl{}}
	for _, st := range append(append([]string(nil), vs.stmts...), fs.stmts...) {
		if name, fields, ok := structDef(st); ok {
			p.structs[name] = fields
		}
	}
	for _, u := range append(append([]decl(nil), vs.uniforms...), fs.uniforms...) {
		if strings.HasPrefix(u.typ, "sampler") && u.array != "" {
			n, err := strconv.Atoi(strings.Trim(u.array, "[]"))
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("the array of samplers %s has no constant length", u.name)
			}
			p.samplerArrays[u.name] = n
		}
	}
	if len(p.samplerArrays) > 0 {
		if vs.stmts, err = splitSamplerArrays(vs.stmts, p.samplerArrays); err != nil {
			return nil, fmt.Errorf("vertex shader: %w", err)
		}
		if fs.stmts, err = splitSamplerArrays(fs.stmts, p.samplerArrays); err != nil {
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
		if l, ok := bound[a.name]; ok {
			p.locs[a.name] = l
			used[l] = true
		}
	}
	next := 0
	for _, a := range vs.attrs {
		if _, ok := p.locs[a.name]; ok {
			continue
		}
		for used[next] {
			next++
		}
		p.locs[a.name] = next
		used[next] = true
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
	fsPrec := map[string]string{}
	for _, v := range fs.varyings {
		fsPrec[v.name] = v.prec
	}

	var vh, fh strings.Builder
	vh.WriteString("#version 300 es\n")
	for _, a := range vs.attrs {
		fmt.Fprintf(&vh, "layout(location = %d) %s", p.locs[a.name], declare("in", a))
	}
	for _, v := range vary {
		vh.WriteString(declare("out", v))
	}
	fh.WriteString("#version 300 es\n")
	for _, v := range vary {
		d := v
		if pr, ok := fsPrec[v.name]; ok && pr != "" {
			d.prec = pr
		}
		fh.WriteString(declare("in", d))
	}
	if fs.usesFragData {
		fh.WriteString("out highp vec4 gs_FragColor;\n")
	}
	// gogpu's software rasterizer runs no fragment shader for a draw from
	// vertex buffers whose vertex shader writes no varying: it takes the
	// color from the first uniform buffer. One that is never read keeps it
	// running the shader.
	vout := ""
	if len(vary) == 0 {
		vh.WriteString("out highp float gs_V;\n")
		fh.WriteString("in highp float gs_V;\n")
		vout = " gs_V = 0.0;\n"
	}

	vstmts, vinit := moveInitializers(vs.stmts)
	vstmts = insertIntoMain(vstmts, "gs_main", vinit)
	// gs_Y is -1 when drawing into a framebuffer, whose row 0 is the
	// bottom one in GL and the top one in WebGPU.
	vh.WriteString("uniform highp float gs_Y;\n")
	vstmts = append(vstmts, "void main() {\n gs_main();\n"+vout+" gl_Position.z = (gl_Position.z + gl_Position.w) * 0.5;\n gl_Position.y *= gs_Y;\n}\n")

	fstmts, finit := moveInitializers(fs.stmts)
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
