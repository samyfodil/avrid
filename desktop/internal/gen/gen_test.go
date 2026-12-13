package gen

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestRefused checks the types and methods Generate refuses to bind, as
// the page could not call them.
func TestRefused(t *testing.T) {
	for _, c := range []struct{ typ, want string }{
		{"", "cannot bind a *map[string]int: not a pointer to a named type"},
		{"Variadic", "bad.Variadic.Join: variadic funcs cannot be bound"},
		{"Chan", "bad.Chan.Send: argument 1: a script cannot give a chan int"},
		{"Two", "bad.Two.Pair: funcs the page calls return at most a value and an error"},
		{"ErrFirst", "bad.ErrFirst.Load: funcs the page calls return at most a value and an error"},
		{"Keys", "bad.Keys.Look: argument 1: an object cannot have [2]int keys"},
		{"Complex", "bad.Complex.Root: result: a script cannot have a complex128"},
		{"Hidden", "cannot bind bad.Hidden: it has no exported methods"},
		{"Generic", "a generic type"},
		{"Nope", "-type: github.com/samyfodil/avrid/desktop/internal/gen/testdata/bad has no type Nope"},
	} {
		o := Options{Dir: "testdata/notnamed"}
		if c.typ != "" {
			o = Options{Dir: "testdata/bad", Types: []string{c.typ}}
		}
		_, err := Generate(o)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", c.typ, err, c.want)
		}
	}
}

// TestTree checks that an avrid.json is the root of the bindings: a
// type of its package is avrid.<Type> in the page and one of a package
// under it avrid.<path>.<Type>, as their modules are at <path>/<Type>.js,
// two of one name in two packages both bound; that each package's struct
// types are declared in its models.d.ts, which the declarations of
// another import as a namespace; and that its bindings and tags count.
func TestTree(t *testing.T) {
	out, err := Generate(Options{Dir: "testdata/tree"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs("testdata/tree")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "web", "bindings"); out.Bindings != want {
		t.Errorf("Bindings %s, want %s", out.Bindings, want)
	}
	if want := filepath.Join(root, ConfigFile); out.Config != want {
		t.Errorf("Config %s, want %s", out.Config, want)
	}
	for _, want := range []string{`glue.Bind("", "Calc"`, `glue.Bind("store", "Calc"`} {
		if !strings.Contains(string(out.Go), want) {
			t.Errorf("the glue has no %s", want)
		}
	}
	for name, want := range map[string]string{
		"Calc.js": Header + `
export function Last() {
	return window.avrid["Calc"]["Last"]();
}

export function Sub(a, b) {
	return window.avrid["Calc"]["Sub"](a, b);
}
`,
		"Calc.d.ts": Header + `import type * as store from './store/models';

export function Last(): store.Item;

export function Sub(a: number, b: number): number;
`,
		"store/Calc.js": Header + `
export function Add(a, b) {
	return window.avrid["store"]["Calc"]["Add"](a, b);
}

export function Keep(it) {
	return window.avrid["store"]["Calc"]["Keep"](it);
}
`,
		"store/Calc.d.ts": Header + `import type {Item} from './models';

export function Add(a: number, b: number): number;

export function Keep(it: Item): void;
`,
		"store/models.d.ts": Header + `
export interface Item { name: string; }
`,
	} {
		if got := out.Modules[name]; got != want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, want)
		}
	}
	if _, err := Generate(Options{Dir: "testdata/badcfg"}); err == nil || !strings.Contains(err.Error(), `unknown field "binding"`) {
		t.Errorf("a misspelt field: got %v", err)
	}
}

func TestRelTo(t *testing.T) {
	for _, c := range [][3]string{
		{"", "models", "./models"},
		{"", "store/models", "./store/models"},
		{"store", "models", "../models"},
		{"store", "store/models", "./models"},
		{"a/b", "a/c/models", "../c/models"},
		{"a", "a/b/models", "./b/models"},
	} {
		if got := relTo(c[0], c[1]); got != c[2] {
			t.Errorf("relTo(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// TestDynamic checks that a value of Bind whose type only the running app
// knows is warned of.
func TestDynamic(t *testing.T) {
	_, err := Generate(Options{Dir: "testdata/dynamic"})
	if err == nil || !strings.Contains(err.Error(), "binds no values") {
		t.Errorf("got %v, want binds no values", err)
	}
}

// TestModules checks the JavaScript modules and TypeScript declarations
// of the desktop package's tests' bound types, at desktop in the module.
func TestModules(t *testing.T) {
	g, err := Generate(Options{Dir: "../..", Tests: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"desktop/Calc.js": Header + `
export function Add(a, b) {
	return window.avrid["desktop"]["Calc"]["Add"](a, b);
}

export function Crash() {
	return window.avrid["desktop"]["Calc"]["Crash"]();
}

export function Div(a, b) {
	return window.avrid["desktop"]["Calc"]["Div"](a, b);
}

export function Sum(terms) {
	return window.avrid["desktop"]["Calc"]["Sum"](terms);
}
`,
		"desktop/Calc.d.ts": Header + `import type {Sum} from './models';

export function Add(a: number, b: number): number;

export function Crash(): void;

export function Div(a: number, b: number): number;

export function Sum(terms: number[] | null): Sum | null;
`,
		"desktop/Doc.d.ts": Header + `
export function Each(ns: number[] | null, fn: ((arg1: number) => void) | null): void;

export function Later(n: number): Promise<any>;

export function Mark(el: Node | null, text: string): Node | null;
`,
		"desktop/models.d.ts": Header + `
export interface Person { id: number; name: string; nick?: string; Age: number; color: string; friends: (Person | null)[] | null; ` +
			`tags: Record<string, boolean> | null; byYear: Record<string, string[] | null> | null; avatar: Uint8Array | null; born: Date; extra: Uint8Array | null; any: any; ` +
			`point: { X: number; Y: number; }; created: number; "-": number; "with space": number; }
export interface Sum { total: number; terms?: number[] | null; note: string | null; }
`,
	}
	for name, w := range want {
		if g.Modules[name] != w {
			t.Errorf("%s:\n%s\nwant\n%s", name, g.Modules[name], w)
		}
	}
	for _, name := range []string{"runtime.js", "runtime.d.ts"} {
		if !strings.Contains(g.Modules[name], "EventsOn") {
			t.Errorf("%s:\n%s", name, g.Modules[name])
		}
	}
}
