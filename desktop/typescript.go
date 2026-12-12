package desktop

import (
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

var (
	timeType    = reflect.TypeFor[time.Time]()
	bigType     = reflect.TypeFor[*big.Int]()
	nodeType    = reflect.TypeFor[page.Node]()
	promiseType = reflect.TypeFor[*js.Promise]()
)

// tsTypes writes Go types as the TypeScript types of the values a script
// sees for them, as js converts them, and keeps the named struct types
// they refer to, which are declared once by name.
type tsTypes struct {
	structs []reflect.Type
	names   map[reflect.Type]string
	byName  map[string]reflect.Type
}

func newTSTypes() *tsTypes {
	return &tsTypes{names: map[reflect.Type]string{}, byName: map[string]reflect.Type{}}
}

// of is t as a TypeScript type, or an error if a script cannot have a
// value of it.
func (w *tsTypes) of(t reflect.Type) (string, error) {
	switch t {
	case timeType:
		return "Date", nil
	case bigType:
		return "bigint", nil
	case nodeType:
		return "Node | null", nil
	case promiseType:
		return "Promise<any>", nil
	}
	switch t.Kind() {
	case reflect.Bool:
		return "boolean", nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return "number", nil
	case reflect.String:
		return "string", nil
	case reflect.Interface:
		return "any", nil
	case reflect.Func:
		return "((...args: any[]) => any) | null", nil
	case reflect.Pointer:
		e, err := w.of(t.Elem())
		if err != nil {
			return "", err
		}
		return e + " | null", nil
	case reflect.Slice, reflect.Array:
		e, err := w.of(t.Elem())
		if err != nil {
			return "", err
		}
		if strings.Contains(e, " ") {
			e = "(" + e + ")"
		}
		if t.Kind() == reflect.Slice {
			return e + "[] | null", nil
		}
		return e + "[]", nil
	case reflect.Map:
		switch k := t.Key().Kind(); {
		case k == reflect.String, k >= reflect.Int && k <= reflect.Uintptr:
		default:
			return "", fmt.Errorf("%s: an object cannot have %s keys", t, t.Key())
		}
		e, err := w.of(t.Elem())
		if err != nil {
			return "", err
		}
		return "Record<string, " + e + "> | null", nil
	case reflect.Struct:
		if t.Name() == "" {
			return w.object(t)
		}
		return w.named(t)
	}
	return "", fmt.Errorf("a script cannot have a %s", t)
}

// named is the name t, a named struct type, is declared by: its package's
// name, a dot and its own.
func (w *tsTypes) named(t reflect.Type) (string, error) {
	if n, ok := w.names[t]; ok {
		return n, nil
	}
	pkg, name, _ := strings.Cut(t.String(), ".")
	name = strings.Map(func(r rune) rune {
		if r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '_'
	}, name)
	n := pkg + "." + strings.TrimRight(name, "_")
	if o, ok := w.byName[n]; ok {
		return "", fmt.Errorf("%s and %s are both %s", o.PkgPath()+"."+o.Name(), t.PkgPath()+"."+t.Name(), n)
	}
	w.names[t], w.byName[n] = n, t
	w.structs = append(w.structs, t)
	return n, nil
}

// object is the fields of t, a struct, as a TypeScript object type.
func (w *tsTypes) object(t reflect.Type) (string, error) {
	fs := js.Fields(t)
	if len(fs) == 0 {
		return "{}", nil
	}
	var b strings.Builder
	b.WriteString("{ ")
	for _, f := range fs {
		ts, err := w.of(f.Type)
		if err != nil {
			return "", fmt.Errorf("%s.%s: %w", t, f.Name, err)
		}
		b.WriteString(tsKey(f.Name))
		if f.Optional {
			b.WriteByte('?')
		}
		b.WriteString(": " + ts + "; ")
	}
	b.WriteByte('}')
	return b.String(), nil
}

// declare is the declarations of the named struct types met so far, and
// those they refer to, by package.
func (w *tsTypes) declare() (map[string][]string, error) {
	decls := map[string][]string{}
	for i := 0; i < len(w.structs); i++ {
		t := w.structs[i]
		obj, err := w.object(t)
		if err != nil {
			return nil, err
		}
		pkg, name, _ := strings.Cut(w.names[t], ".")
		decls[pkg] = append(decls[pkg], "export interface "+name+" "+obj)
	}
	return decls, nil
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
