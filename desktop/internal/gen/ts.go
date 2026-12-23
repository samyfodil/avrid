package gen

import (
	"encoding/json"
	"fmt"
	"go/types"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// tsTypes writes Go types as the TypeScript types of the values the page
// has for them, and keeps the named struct types they refer to, which are
// declared once by name, in their package's models.d.ts. It writes such
// a type as a ref, which resolve makes its name as a file sees it.
type tsTypes struct {
	g       *gen
	names   typeutil.Map
	byName  map[string]types.Type
	structs []model
	// pkgs are the names of the packages of the struct types, by path.
	pkgs map[string]string
}

// A model is a named struct type, declared in dir's models.d.ts.
type model struct {
	n         *types.Named
	dir, name string
}

// ref is how a tsTypes writes the struct type name of the package at
// dir; refs finds them.
func ref(dir, name string) string { return "\x00" + dir + "\x00" + name + "\x01" }

var refs = regexp.MustCompile("\x00([^\x00]*)\x00([^\x01]*)\x01")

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

// named is the ref of n, a named struct type, declared by its own name,
// with its type arguments'.
func (w *tsTypes) named(n *types.Named) (string, error) {
	if r, ok := w.names.At(n).(string); ok {
		return r, nil
	}
	own := types.TypeString(n, func(p *types.Package) string { return p.Name() })
	own = own[len(n.Obj().Pkg().Name())+1:]
	name := strings.TrimRight(strings.Map(func(r rune) rune {
		if r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, own), "_")
	dir := w.g.dir(n.Obj().Pkg())
	if o, ok := w.byName[dir+"/"+name]; ok {
		return "", fmt.Errorf("%s and %s are both %s in the TypeScript: rename one", types.TypeString(o, nil), types.TypeString(n, nil), name)
	}
	r := ref(dir, name)
	w.names.Set(n, r)
	w.byName[dir+"/"+name] = n
	w.pkgs[dir] = n.Obj().Pkg().Name()
	w.structs = append(w.structs, model{n, dir, name})
	return r, nil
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
// of those they refer to, by their packages' paths, sorted.
func (w *tsTypes) declare() (map[string][]string, error) {
	decls := map[string][]string{}
	for i := 0; i < len(w.structs); i++ {
		m := w.structs[i]
		obj, err := w.object(m.n.Underlying().(*types.Struct))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", types.TypeString(m.n, nil), err)
		}
		decls[m.dir] = append(decls[m.dir], "export interface "+m.name+" "+obj)
	}
	for _, ds := range decls {
		slices.Sort(ds)
	}
	return decls, nil
}

// resolve is src, declarations in the bindings' file at dir, with the
// refs in it made the names of their types: their own for one of the
// file's package, which a file other than its models.d.ts imports, and
// one of another package's namespace, which it imports from that
// package's models.d.ts.
func (w *tsTypes) resolve(src, dir string, models bool) string {
	taken := map[string]bool{}
	var own, others []string
	for _, m := range refs.FindAllStringSubmatch(src, -1) {
		switch {
		case m[1] == dir && !slices.Contains(own, m[2]):
			own = append(own, m[2])
			taken[m[2]] = true
		case m[1] != dir && !slices.Contains(others, m[1]):
			others = append(others, m[1])
		}
	}
	if models {
		for _, m := range w.structs {
			if m.dir == dir {
				taken[m.name] = true
			}
		}
	}
	slices.Sort(own)
	slices.Sort(others)
	alias := map[string]string{}
	for _, d := range others {
		a := w.pkgs[d]
		if slices.Contains(reserved, a) {
			a += "_"
		}
		for i := 2; taken[a]; i++ {
			a = fmt.Sprint(w.pkgs[d], i)
		}
		taken[a] = true
		alias[d] = a
	}
	var head strings.Builder
	if !models && len(own) > 0 {
		fmt.Fprintf(&head, "import type {%s} from './models';\n", strings.Join(own, ", "))
	}
	for _, d := range others {
		fmt.Fprintf(&head, "import type * as %s from '%s';\n", alias[d], relTo(dir, path.Join(d, "models")))
	}
	return head.String() + refs.ReplaceAllStringFunc(src, func(r string) string {
		m := refs.FindStringSubmatch(r)
		if m[1] == dir {
			return m[2]
		}
		return alias[m[1]] + "." + m[2]
	})
}

// relTo is the module specifier of the file at to, slash-separated from
// the bindings' root, as the module in directory from imports it.
func relTo(from, to string) string {
	var f []string
	if from != "" {
		f = strings.Split(from, "/")
	}
	t := strings.Split(to, "/")
	i := 0
	for i < len(f) && i < len(t)-1 && f[i] == t[i] {
		i++
	}
	var parts []string
	for range f[i:] {
		parts = append(parts, "..")
	}
	r := strings.Join(append(parts, t[i:]...), "/")
	if !strings.HasPrefix(r, "../") {
		r = "./" + r
	}
	return r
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
// bound types bts, by path: for each, <path>/<Type>.js, an ES module with
// a function calling each of its methods, and <path>/<Type>.d.ts
// declaring them, the path being its package's; <path>/models.d.ts,
// declaring the struct types of the package at path they take and return
// as interfaces; and runtime.js and runtime.d.ts, the runtime's functions
// as a module.
func (g *gen) modules(bts []*boundType) (map[string]string, error) {
	files := map[string]string{"runtime.js": Header + runtimeModule, "runtime.d.ts": Header + runtimeDecls}
	for _, bt := range bts {
		at := "window.avrid"
		if bt.dir != "" {
			for _, s := range strings.Split(bt.dir, "/") {
				at += "[" + jsString(s) + "]"
			}
		}
		var js, decls strings.Builder
		js.WriteString(Header)
		for _, m := range bt.methods {
			args := strings.Join(m.params, ", ")
			fmt.Fprintf(&js, "\nexport function %s(%s) {\n\treturn %s[%s][%s](%[2]s);\n}\n",
				m.name, args, at, jsString(bt.name), jsString(m.name))
			fmt.Fprintf(&decls, "\nexport function %s(%s): %s;\n", m.name, strings.Join(m.tsArgs, ", "), m.result)
		}
		file := path.Join(bt.dir, bt.name)
		files[file+".js"] = js.String()
		files[file+".d.ts"] = Header + g.ts.resolve(decls.String(), bt.dir, false)
	}
	decls, err := g.ts.declare()
	if err != nil {
		return nil, err
	}
	for dir, ds := range decls {
		files[path.Join(dir, "models.d.ts")] = Header + g.ts.resolve("\n"+strings.Join(ds, "\n")+"\n", dir, true)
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
export const WindowSetSize = (width, height) => window.runtime.WindowSetSize(width, height);
export const WindowGetSize = () => window.runtime.WindowGetSize();
export const WindowSetMinSize = (width, height) => window.runtime.WindowSetMinSize(width, height);
export const WindowSetMaxSize = (width, height) => window.runtime.WindowSetMaxSize(width, height);
export const WindowSetPosition = (x, y) => window.runtime.WindowSetPosition(x, y);
export const WindowGetPosition = () => window.runtime.WindowGetPosition();
export const WindowCenter = () => window.runtime.WindowCenter();
export const WindowMinimize = () => window.runtime.WindowMinimize();
export const WindowToggleMaximize = () => window.runtime.WindowToggleMaximize();
export const WindowStartMove = () => window.runtime.WindowStartMove();
export const WindowStartResize = edge => window.runtime.WindowStartResize(edge);
export const WindowClose = () => window.runtime.WindowClose();
export const OpenFileDialog = options => window.runtime.OpenFileDialog(options);
export const OpenMultipleFilesDialog = options => window.runtime.OpenMultipleFilesDialog(options);
export const OpenDirectoryDialog = options => window.runtime.OpenDirectoryDialog(options);
export const SaveFileDialog = options => window.runtime.SaveFileDialog(options);
export const MessageDialog = options => window.runtime.MessageDialog(options);
export const OpenURL = url => window.runtime.OpenURL(url);
export const OnDrop = callback => window.runtime.OnDrop(callback);
export const Quit = () => window.runtime.Quit();
`

const runtimeDecls = `
export function EventsOn(name: string, callback: (data: any) => void): () => void;
export function EventsOnce(name: string, callback: (data: any) => void): () => void;
export function EventsOnMultiple(name: string, callback: (data: any) => void, times: number): () => void;
export function EventsOff(...names: string[]): void;
export function EventsEmit(name: string, data?: any): void;
export function WindowSetTitle(title: string): void;
export function WindowSetSize(width: number, height: number): void;
export function WindowGetSize(): Promise<{w: number, h: number}>;
export function WindowSetMinSize(width: number, height: number): void;
export function WindowSetMaxSize(width: number, height: number): void;
export function WindowSetPosition(x: number, y: number): void;
export function WindowGetPosition(): Promise<{x: number, y: number} | null>;
export function WindowCenter(): void;
export function WindowMinimize(): void;
export function WindowToggleMaximize(): void;
export function WindowStartMove(): void;
export function WindowStartResize(edge: 'top' | 'bottom' | 'left' | 'right' | 'top-left' | 'top-right' | 'bottom-left' | 'bottom-right'): void;
export function WindowClose(): void;
export interface FileDialogOptions {title?: string, folder?: string, filters?: {name?: string, types: string}[]}
export function OpenFileDialog(options?: string | FileDialogOptions): Promise<string>;
export function OpenMultipleFilesDialog(options?: string | FileDialogOptions): Promise<string[]>;
export function OpenDirectoryDialog(options: {title?: string, folder?: string, multiple: true}): Promise<string[]>;
export function OpenDirectoryDialog(options?: {title?: string, folder?: string}): Promise<string>;
export function SaveFileDialog(options?: string | (FileDialogOptions & {name?: string})): Promise<string>;
export function MessageDialog(options: {type?: 'info' | 'warning' | 'error' | 'question', title?: string, message?: string, cancel?: boolean}): Promise<boolean>;
export function OpenURL(url: string): Promise<void>;
export function OnDrop(callback: (drop: {x: number, y: number, items: {type: 'text/plain' | 'text/uri-list' | 'text/html', data: string}[], files: string[]}) => void): () => void;
export function Quit(): void;
`
