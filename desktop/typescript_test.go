package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type Base struct {
	ID      int    `json:"id"`
	Created string `json:"created"`
}

type Color string

type Person struct {
	Base
	Name    string             `json:"name"`
	Nick    string             `json:"nick,omitempty"`
	Age     int                `json:",string"`
	Color   Color              `json:"color"`
	Friends []*Person          `json:"friends"`
	Tags    map[string]bool    `json:"tags"`
	ByYear  map[int][]string   `json:"byYear"`
	Avatar  []byte             `json:"avatar"`
	Born    time.Time          `json:"born"`
	Extra   json.RawMessage    `json:"extra"`
	Any     any                `json:"any"`
	Point   struct{ X, Y int } `json:"point"`
	Created int                `json:"created"`
	private int
	Skipped int `json:"-"`
	Dash    int `json:"-,"`
	Spaced  int `json:"with space"`
}

func TestTSTypes(t *testing.T) {
	ts := newTSTypes()
	for _, c := range []struct {
		v    any
		want string
	}{
		{true, "boolean"},
		{int8(1), "number"},
		{1.5, "number"},
		{"", "string"},
		{Color(""), "string"},
		{[]byte(nil), "number[] | null"},
		{[2]byte{}, "number[]"},
		{[]*int(nil), "(number | null)[] | null"},
		{map[string][]string(nil), "Record<string, string[] | null> | null"},
		{time.Time{}, "Date"},
		{json.RawMessage(nil), "number[] | null"},
		{func(int) {}, "((...args: any[]) => any) | null"},
		{struct {
			A int `json:"a,omitempty"`
		}{}, "{ a?: number; }"},
		{Person{}, "desktop.Person"},
	} {
		got, err := ts.of(reflect.TypeOf(c.v))
		if err != nil || got != c.want {
			t.Errorf("%T: got %q, %v, want %q", c.v, got, err, c.want)
		}
	}
	if _, err := ts.of(reflect.TypeFor[map[[2]int]string]()); err == nil {
		t.Error("a map with array keys gave no error")
	}
	if _, err := ts.of(reflect.TypeFor[chan int]()); err == nil {
		t.Error("a channel gave no error")
	}
	decls, err := ts.declare()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"export interface Person { id: number; name: string; nick?: string; Age: number; color: string; friends: (desktop.Person | null)[] | null; " +
		"tags: Record<string, boolean> | null; byYear: Record<string, string[] | null> | null; avatar: number[] | null; born: Date; extra: number[] | null; any: any; " +
		"point: { X: number; Y: number; }; created: number; \"-\": number; \"with space\": number; }"}
	if !reflect.DeepEqual(decls["desktop"], want) {
		t.Errorf("declarations:\n got %q\nwant %q", decls["desktop"], want)
	}
}

type People struct{}

// Folks is bound for TestBridge to check the fields of a Person a script
// gets against those the TypeScript declares.
type Folks struct{}

func (Folks) One() Person { return Person{Name: "n"} }

func (People) Find(name string, limit int) ([]Person, error) { return nil, nil }
func (People) Save(p *Person) error                          { return nil }
func (People) Count() int                                    { return 0 }

func TestBindings(t *testing.T) {
	bs, _, err := bindAll([]any{&People{}})
	if err != nil {
		t.Fatal(err)
	}
	files, err := bindings(bs)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"desktop/People.js": generated + `
export function Count() {
	return window.go["desktop"]["People"]["Count"]();
}

export function Find(arg1, arg2) {
	return window.go["desktop"]["People"]["Find"](arg1, arg2);
}

export function Save(arg1) {
	return window.go["desktop"]["People"]["Save"](arg1);
}
`,
		"desktop/People.d.ts": generated + `import type {desktop} from '../models';

export function Count(): number;

export function Find(arg1: string, arg2: number): desktop.Person[] | null;

export function Save(arg1: desktop.Person | null): void;
`,
	}
	for name, w := range want {
		if files[name] != w {
			t.Errorf("%s:\n%s\nwant\n%s", name, files[name], w)
		}
	}
	if m := files["models.d.ts"]; !strings.Contains(m, "export namespace desktop {\n\texport interface Person { id: number;") {
		t.Errorf("models.d.ts:\n%s", m)
	}
	for _, name := range []string{"runtime.js", "runtime.d.ts"} {
		if !strings.Contains(files[name], "EventsOn") {
			t.Errorf("%s:\n%s", name, files[name])
		}
	}
}

// TestGenerate checks that Run writes the bindings where BindingsEnv
// says, rather than open a window.
func TestGenerate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(BindingsEnv, dir)
	if err := Run(Options{Assets: frontend, Bind: []any{&People{}}}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"runtime.js", "runtime.d.ts", "models.d.ts", "desktop/People.js", "desktop/People.d.ts"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
}
