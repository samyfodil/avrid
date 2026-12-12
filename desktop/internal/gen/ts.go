package gen

import (
	"encoding/json"
	"fmt"
	"go/types"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// tsTypes writes Go types as the TypeScript types of the values the page
// has for them, and keeps the named struct types they refer to, which are
// declared once by name.
type tsTypes struct {
	g       *gen
	names   typeutil.Map
	byName  map[string]types.Type
	structs []*types.Named
}

// of is t as a TypeScript type, or an error if the page cannot have a
// value of it.
func (w *tsTypes) of(t types.Type) (string, error) {
	switch {
	case isNamed(t, "time", "Time"):
		return "Date", nil
	case isPtrTo(t, "math/big", "Int"):
		return "bigint | null", nil
	case isNamed(t, pagePath, "Node"):
		return "Node | null", nil
	case isNamed(t, jsPath, "Value"):
		return "any", nil
	case isNamed(t, jsPath, "Object"):
		return "Record<string, any>", nil
	case isNamed(t, jsPath, "Func"):
		return "((...args: any[]) => any) | null", nil
	case isPtrTo(t, jsPath, "Pending"):
		return "Promise<any>", nil
	case isError(t):
		return "Error | null", nil
	case hasJSValue(t):
		return "any", nil
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch i := u.Info(); {
		case i&types.IsBoolean != 0:
			return "boolean", nil
		case i&types.IsString != 0:
			return "string", nil
		case i&(types.IsInteger|types.IsFloat) != 0:
			return "number", nil
		}
	case *types.Interface:
		return "any", nil
	case *types.Pointer:
		e, err := w.of(u.Elem())
		if err != nil {
			return "", err
		}
		return nullable(e), nil
	case *types.Slice:
		if types.Identical(u.Elem(), types.Typ[types.Byte]) {
			return "Uint8Array | null", nil
		}
		e, err := w.of(u.Elem())
		if err != nil {
			return "", err
		}
		return elems(e) + "[] | null", nil
	case *types.Array:
		e, err := w.of(u.Elem())
		if err != nil {
			return "", err
		}
		return elems(e) + "[]", nil
	case *types.Map:
		if _, err := w.g.key(u.Key()); err != nil {
			return "", err
		}
		e, err := w.of(u.Elem())
		if err != nil {
			return "", err
		}
		return "Record<string, " + e + "> | null", nil
	case *types.Struct:
		if n, ok := t.(*types.Named); ok {
			return w.named(n)
		}
		return w.object(u)
	case *types.Signature:
		s, err := w.g.sig(u, true, types.TypeString(t, nil))
		if err != nil {
			return "", err
		}
		params := make([]string, len(s.params))
		for i, p := range s.params {
			pt, err := w.of(p)
			if err != nil {
				return "", err
			}
			params[i] = tsParam(s.names[i], i) + ": " + pt
		}
		out := "void"
		if s.result != nil {
			if out, err = w.of(s.result); err != nil {
				return "", err
			}
		}
		return "((" + strings.Join(params, ", ") + ") => " + out + ") | null", nil
	}
	return "", fmt.Errorf("a script cannot have a %s", types.TypeString(t, nil))
}

func nullable(t string) string {
	if strings.HasSuffix(t, "| null") {
		return t
	}
	return t + " | null"
}

func elems(t string) string {
	if strings.Contains(t, " ") {
		return "(" + t + ")"
	}
	return t
}

// named is the name n, a named struct type, is declared by: its
// package's name, a dot and its own.
func (w *tsTypes) named(n *types.Named) (string, error) {
	if name, ok := w.names.At(n).(string); ok {
		return name, nil
	}
	own := types.TypeString(n, func(p *types.Package) string { return p.Name() })
	own = own[len(n.Obj().Pkg().Name())+1:]
	own = strings.TrimRight(strings.Map(func(r rune) rune {
		if r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, own), "_")
	name := n.Obj().Pkg().Name() + "." + own
	if o, ok := w.byName[name]; ok {
		return "", fmt.Errorf("%s and %s are both %s", types.TypeString(o, nil), types.TypeString(n, nil), name)
	}
	w.names.Set(n, name)
	w.byName[name] = n
	w.structs = append(w.structs, n)
	return name, nil
}

// object is the fields of s as a TypeScript object type.
func (w *tsTypes) object(s *types.Struct) (string, error) {
	fs := w.g.fields(s)
	if len(fs) == 0 {
		return "{}", nil
	}
	var b strings.Builder
	b.WriteString("{ ")
	for _, f := range fs {
		t, err := w.of(f.typ)
		if err != nil {
			return "", fmt.Errorf("%s: %w", f.goPath(), err)
		}
		b.WriteString(tsKey(f.name))
		if f.optional() {
			b.WriteByte('?')
		}
		b.WriteString(": " + t + "; ")
	}
	b.WriteByte('}')
	return b.String(), nil
}

// declare is the declarations of the named struct types met so far, and
// of those they refer to, by package.
func (w *tsTypes) declare() (map[string][]string, error) {
	decls := map[string][]string{}
	for i := 0; i < len(w.structs); i++ {
		n := w.structs[i]
		obj, err := w.object(n.Underlying().(*types.Struct))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", types.TypeString(n, nil), err)
		}
		pkg, name, _ := strings.Cut(w.names.At(n).(string), ".")
		decls[pkg] = append(decls[pkg], "export interface "+name+" "+obj)
	}
	return decls, nil
}

var reserved = strings.Fields(`break case catch class const continue debugger default delete do else enum
	export extends false finally for function if import in instanceof new null return super switch this
	throw true try typeof var void while with yield let static implements interface package private
	protected public await arguments eval`)

// tsParam is a parameter's name in a module: its Go name, unless that
// is none or cannot be a JavaScript one.
func tsParam(name string, i int) string {
	if name == "" || name == "_" || slices.Contains(reserved, name) || tsKey(name) != name {
		return fmt.Sprintf("arg%d", i+1)
	}
	return name
}

// tsKey is name as an object type's key.
func tsKey(name string) string {
	for i, r := range name {
		if !(r == '_' || r == '$' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9') {
			return jsString(name)
		}
	}
	if name == "" {
		return `""`
	}
	return name
}

func jsString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(b)
}

var namespaceRef = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\.`)

// modules are the JavaScript modules and TypeScript declarations of the
// bound types bts, by path: for each, <package>/<Type>.js, an ES module
// with a function calling each of its methods, and <package>/<Type>.d.ts
// declaring them; models.d.ts, declaring the struct types they take and
// return as interfaces in a namespace for each package; and runtime.js
// and runtime.d.ts, the runtime's functions as a module.
func (g *gen) modules(bts []*boundType) (map[string]string, error) {
	files := map[string]string{"runtime.js": Header + runtimeModule, "runtime.d.ts": Header + runtimeDecls}
	for _, bt := range bts {
		var js, decls strings.Builder
		js.WriteString(Header)
		for _, m := range bt.methods {
			args := strings.Join(m.params, ", ")
			fmt.Fprintf(&js, "\nexport function %s(%s) {\n\treturn window.go[%s][%s][%s](%[2]s);\n}\n",
				m.name, args, jsString(bt.pkg), jsString(bt.name), jsString(m.name))
			fmt.Fprintf(&decls, "\nexport function %s(%s): %s;\n", m.name, strings.Join(m.tsArgs, ", "), m.result)
		}
		var used []string
		for _, ref := range namespaceRef.FindAllStringSubmatch(decls.String(), -1) {
			if !slices.Contains(used, ref[1]) {
				used = append(used, ref[1])
			}
		}
		dts := Header
		if len(used) > 0 {
			slices.Sort(used)
			dts += fmt.Sprintf("import type {%s} from '../models';\n", strings.Join(used, ", "))
		}
		files[bt.pkg+"/"+bt.name+".js"] = js.String()
		files[bt.pkg+"/"+bt.name+".d.ts"] = dts + decls.String()
	}
	decls, err := g.ts.declare()
	if err != nil {
		return nil, err
	}
	if len(decls) > 0 {
		var m strings.Builder
		m.WriteString(Header)
		pkgs := make([]string, 0, len(decls))
		for p := range decls {
			pkgs = append(pkgs, p)
		}
		slices.Sort(pkgs)
		for _, p := range pkgs {
			fmt.Fprintf(&m, "\nexport namespace %s {\n", p)
			ds := decls[p]
			slices.Sort(ds)
			for _, d := range ds {
				fmt.Fprintf(&m, "\t%s\n", d)
			}
			m.WriteString("}\n")
		}
		files["models.d.ts"] = m.String()
	}
	return files, nil
}

const runtimeModule = `
export const EventsOn = (name, callback) => window.runtime.EventsOn(name, callback);
export const EventsOnce = (name, callback) => window.runtime.EventsOnce(name, callback);
export const EventsOnMultiple = (name, callback, times) => window.runtime.EventsOnMultiple(name, callback, times);
export const EventsOff = (...names) => window.runtime.EventsOff(...names);
export const EventsEmit = (name, data) => window.runtime.EventsEmit(name, data);
export const WindowSetTitle = title => window.runtime.WindowSetTitle(title);
export const Quit = () => window.runtime.Quit();
`

const runtimeDecls = `
export function EventsOn(name: string, callback: (data: any) => void): () => void;
export function EventsOnce(name: string, callback: (data: any) => void): () => void;
export function EventsOnMultiple(name: string, callback: (data: any) => void, times: number): () => void;
export function EventsOff(...names: string[]): void;
export function EventsEmit(name: string, data?: any): void;
export function WindowSetTitle(title: string): void;
export function Quit(): void;
`
