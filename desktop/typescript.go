package desktop

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

var (
	timeType        = reflect.TypeFor[time.Time]()
	rawMessageType  = reflect.TypeFor[json.RawMessage]()
	marshalerType   = reflect.TypeFor[json.Marshaler]()
	unmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	textType        = reflect.TypeFor[encoding.TextMarshaler]()
)

// tsTypes writes Go types as the TypeScript types of their JSON, as
// encoding/json gives it, and keeps the named struct types they refer to,
// which are declared once by name.
type tsTypes struct {
	structs []reflect.Type
	names   map[reflect.Type]string
	byName  map[string]reflect.Type
}

func newTSTypes() *tsTypes {
	return &tsTypes{names: map[reflect.Type]string{}, byName: map[string]reflect.Type{}}
}

func implements(t, iface reflect.Type) bool {
	return t.Implements(iface) || t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(iface)
}

// of is t as a TypeScript type, or an error if encoding/json cannot
// carry it.
func (w *tsTypes) of(t reflect.Type) (string, error) {
	switch {
	case t == timeType:
		return "string", nil
	case t == rawMessageType, implements(t, marshalerType), implements(t, unmarshalerType):
		return "any", nil
	case implements(t, textType):
		return "string", nil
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
	case reflect.Pointer:
		e, err := w.of(t.Elem())
		if err != nil {
			return "", err
		}
		return e + " | null", nil
	case reflect.Slice, reflect.Array:
		if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 && !implements(t.Elem(), marshalerType) && !implements(t.Elem(), textType) {
			return "string", nil
		}
		e, err := w.of(t.Elem())
		if err != nil {
			return "", err
		}
		if strings.Contains(e, " ") {
			e = "(" + e + ")"
		}
		return e + "[]", nil
	case reflect.Map:
		switch k := t.Key(); {
		case k.Kind() == reflect.String, implements(k, textType):
		case k.Kind() >= reflect.Int && k.Kind() <= reflect.Uintptr:
		default:
			return "", fmt.Errorf("%s: JSON objects cannot have %s keys", t, k)
		}
		e, err := w.of(t.Elem())
		if err != nil {
			return "", err
		}
		return "Record<string, " + e + ">", nil
	case reflect.Struct:
		if t.Name() == "" {
			return w.object(t)
		}
		return w.named(t)
	}
	return "", fmt.Errorf("%s cannot be carried as JSON", t)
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
	fs := jsonFields(t)
	if len(fs) == 0 {
		return "{}", nil
	}
	var b strings.Builder
	b.WriteString("{ ")
	for _, f := range fs {
		ts := "string"
		if !f.quoted {
			var err error
			if ts, err = w.of(f.typ); err != nil {
				return "", fmt.Errorf("%s.%s: %w", t, f.goName, err)
			}
		}
		b.WriteString(tsKey(f.name))
		if f.optional {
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

// A jsonField is a field of a struct as encoding/json encodes it.
type jsonField struct {
	name, goName string
	typ          reflect.Type
	// optional is set for a field encoding/json may leave out, and
	// quoted for one it encodes as a string.
	optional, quoted bool
	tagged           bool
	depth            int
}

// jsonFields are the fields encoding/json encodes a value of struct type
// t with, under its rules for tags, embedded structs and fields of the
// same name.
func jsonFields(t reflect.Type) []jsonField {
	var all []jsonField
	var walk func(t reflect.Type, depth int, seen map[reflect.Type]bool)
	walk = func(t reflect.Type, depth int, seen map[reflect.Type]bool) {
		if seen[t] {
			return
		}
		seen[t] = true
		for i := range t.NumField() {
			f := t.Field(i)
			if f.Anonymous {
				et := f.Type
				if et.Kind() == reflect.Pointer {
					et = et.Elem()
				}
				if !f.IsExported() && et.Kind() != reflect.Struct {
					continue
				}
			} else if !f.IsExported() {
				continue
			}
			ft := f.Type
			if ft.Name() == "" && ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if name == "" && f.Anonymous && ft.Kind() == reflect.Struct {
				walk(ft, depth+1, seen)
				continue
			}
			jf := jsonField{name: name, goName: f.Name, typ: f.Type, tagged: name != "", depth: depth}
			if name == "" {
				jf.name = f.Name
			}
			for o := range strings.SplitSeq(opts, ",") {
				switch o {
				case "omitempty", "omitzero":
					jf.optional = true
				case "string":
					switch ft.Kind() {
					case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
						reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
						reflect.Float32, reflect.Float64, reflect.String:
						jf.quoted = true
					}
				}
			}
			all = append(all, jf)
		}
		delete(seen, t)
	}
	walk(t, 0, map[reflect.Type]bool{})
	// Of the fields of one name, encoding/json keeps the shallowest, and
	// of those as shallow the tagged one; if that leaves more than one,
	// it keeps none.
	var fs []jsonField
	for i, f := range all {
		keep := true
		for j, g := range all {
			if j != i && g.name == f.name && (g.depth < f.depth || g.depth == f.depth && (g.tagged || !f.tagged)) {
				keep = false
			}
		}
		if keep {
			fs = append(fs, f)
		}
	}
	return fs
}
