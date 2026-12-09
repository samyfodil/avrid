package gpu

import (
	"fmt"
	"sort"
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
	text = stripComments(text)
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
	fragH    bool   // the fragment shader reads gs_H, the drawing buffer height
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
	p := &program{attrs: vs.attrs, locs: map[string]int{}}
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

	vstmts, vinit := moveInitializers(vs.stmts)
	vstmts = insertIntoMain(vstmts, "gs_main", vinit)
	vstmts = append(vstmts, "void main() {\n gs_main();\n gl_Position.z = (gl_Position.z + gl_Position.w) * 0.5;\n}\n")

	fstmts, finit := moveInitializers(fs.stmts)
	if fs.usesFragCoord {
		fh.WriteString("uniform highp float gs_H;\nhighp vec4 gs_FragCoord;\n")
		finit = "gs_FragCoord = vec4(gl_FragCoord.x, gs_H - gl_FragCoord.y, gl_FragCoord.z, gl_FragCoord.w);\n" + finit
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
