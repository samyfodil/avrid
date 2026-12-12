package gen

import (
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

// TestTwins checks that two bound types of one name are refused: they
// would be one object in the page.
func TestTwins(t *testing.T) {
	_, err := Generate(Options{Dir: "testdata/twin"})
	if err == nil || !strings.Contains(err.Error(), "are both avrid.Calc in the page") {
		t.Errorf("got %v, want are both avrid.Calc in the page", err)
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
// of the desktop package's tests' bound types.
func TestModules(t *testing.T) {
	g, err := Generate(Options{Dir: "../..", Tests: true})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"Calc.js": Header + `
export function Add(a, b) {
	return window.avrid["Calc"]["Add"](a, b);
}

export function Crash() {
	return window.avrid["Calc"]["Crash"]();
}

export function Div(a, b) {
	return window.avrid["Calc"]["Div"](a, b);
}

export function Sum(terms) {
	return window.avrid["Calc"]["Sum"](terms);
}
`,
		"Calc.d.ts": Header + `import type {Sum} from './models';

export function Add(a: number, b: number): number;

export function Crash(): void;

export function Div(a: number, b: number): number;

export function Sum(terms: number[] | null): Sum | null;
`,
		"Doc.d.ts": Header + `
export function Each(ns: number[] | null, fn: ((arg1: number) => void) | null): void;

export function Later(n: number): Promise<any>;

export function Mark(el: Node | null, text: string): Node | null;
`,
		"models.d.ts": Header + `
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
