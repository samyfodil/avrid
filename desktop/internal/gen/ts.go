package gen

import (
	"encoding/json"
	"fmt"
	"go/types"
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
	// used are the names of the struct types written since it was last
	// emptied.
	used map[string]bool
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
	case isNamed(t, jsPath, "Promise"):
		v, _ := promised(t)
		e, err := w.of(v)
		if err != nil {
			return "", err
		}
		return "Promise<" + e + ">", nil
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

// named is the name n, a named struct type, is declared by: its own,
// with its type arguments'.
func (w *tsTypes) named(n *types.Named) (string, error) {
	if name, ok := w.names.At(n).(string); ok {
		w.use(name)
		return name, nil
	}
	own := types.TypeString(n, func(p *types.Package) string { return p.Name() })
	own = own[len(n.Obj().Pkg().Name())+1:]
	name := strings.TrimRight(strings.Map(func(r rune) rune {
		if r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, own), "_")
	if o, ok := w.byName[name]; ok {
		return "", fmt.Errorf("%s and %s are both %s in the TypeScript: rename one", types.TypeString(o, nil), types.TypeString(n, nil), name)
	}
	w.use(name)
	w.names.Set(n, name)
	w.byName[name] = n
	w.structs = append(w.structs, n)
	return name, nil
}

func (w *tsTypes) use(name string) {
	if w.used != nil {
		w.used[name] = true
	}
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
// of those they refer to, sorted.
func (w *tsTypes) declare() ([]string, error) {
	var decls []string
	for i := 0; i < len(w.structs); i++ {
		n := w.structs[i]
		obj, err := w.object(n.Underlying().(*types.Struct))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", types.TypeString(n, nil), err)
		}
		decls = append(decls, "export interface "+w.names.At(n).(string)+" "+obj)
	}
	slices.Sort(decls)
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

// modules are the JavaScript modules and TypeScript declarations of the
// bound types bts, by path: for each, <Type>.js, an ES module with a
// function calling each of its methods, and <Type>.d.ts declaring them;
// models.d.ts, declaring the struct types they take and return as
// interfaces; and runtime.js and runtime.d.ts, the runtime's functions as
// a module.
func (g *gen) modules(bts []*boundType) (map[string]string, error) {
	files := map[string]string{"runtime.js": Header + runtimeModule, "runtime.d.ts": Header + runtimeDecls}
	for _, bt := range bts {
		var js, decls strings.Builder
		js.WriteString(Header)
		for _, m := range bt.methods {
			args := strings.Join(m.params, ", ")
			fmt.Fprintf(&js, "\nexport function %s(%s) {\n\treturn window.avrid[%s][%s](%[2]s);\n}\n",
				m.name, args, jsString(bt.name), jsString(m.name))
			fmt.Fprintf(&decls, "\nexport function %s(%s): %s;\n", m.name, strings.Join(m.tsArgs, ", "), m.result)
		}
		dts := Header
		if len(bt.models) > 0 {
			dts += fmt.Sprintf("import type {%s} from './models';\n", strings.Join(bt.models, ", "))
		}
		files[bt.name+".js"] = js.String()
		files[bt.name+".d.ts"] = dts + decls.String()
	}
	decls, err := g.ts.declare()
	if err != nil {
		return nil, err
	}
	if len(decls) > 0 {
		files["models.d.ts"] = Header + "\n" + strings.Join(decls, "\n") + "\n"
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
