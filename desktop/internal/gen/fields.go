package gen

import (
	"cmp"
	"go/types"
	"reflect"
	"slices"
	"strings"
)

// A field is a struct's field as a property of the object the page has
// for the struct.
type field struct {
	name string
	// path is the field and the embedded fields it is promoted through,
	// outermost first.
	path                []*types.Var
	typ                 types.Type
	omitEmpty, omitZero bool
	tagged              bool
	depth               int
}

func (f field) optional() bool { return f.omitEmpty || f.omitZero }

func (f field) goPath() string {
	names := make([]string, len(f.path))
	for i, v := range f.path {
		names[i] = v.Name()
	}
	return "." + strings.Join(names, ".")
}

// fields are the properties of the object the page has for a struct s,
// as encoding/json names a struct's: by their js tag, else their json
// tag, else their name, with omitempty and omitzero, and the fields of
// embedded structs promoted unless a shallower field, or a tagged one as
// deep, has their name.
func (g *gen) fields(s *types.Struct) []field {
	var all []field
	var walk func(s *types.Struct, path []*types.Var, seen []*types.Struct)
	walk = func(s *types.Struct, path []*types.Var, seen []*types.Struct) {
		if slices.Contains(seen, s) {
			return
		}
		seen = append(seen, s)
		for i := range s.NumFields() {
			f := s.Field(i)
			ft := f.Type()
			if p, ok := ft.(*types.Pointer); ok && f.Embedded() {
				ft = p.Elem()
			}
			st, isStruct := ft.Underlying().(*types.Struct)
			embedded := f.Embedded() && isStruct
			if !f.Exported() && !embedded {
				continue
			}
			tag := reflect.StructTag(s.Tag(i))
			v, ok := tag.Lookup("js")
			if !ok {
				v = tag.Get("json")
			}
			if v == "-" {
				continue
			}
			name, opts, _ := strings.Cut(v, ",")
			at := append(slices.Clip(path), f)
			if name == "" && embedded {
				if f.Exported() || f.Pkg() == g.pkg {
					walk(st, at, seen)
				}
				continue
			}
			if !f.Exported() {
				continue
			}
			jf := field{name: cmp.Or(name, f.Name()), path: at, typ: f.Type(), tagged: name != "", depth: len(path)}
			for o := range strings.SplitSeq(opts, ",") {
				switch o {
				case "omitempty":
					jf.omitEmpty = true
				case "omitzero":
					jf.omitZero = true
				}
			}
			all = append(all, jf)
		}
	}
	walk(s, nil, nil)
	var fs []field
	for i, f := range all {
		keep := true
		for j, o := range all {
			if j != i && o.name == f.name && (o.depth < f.depth || o.depth == f.depth && (o.tagged || !f.tagged)) {
				keep = false
			}
		}
		if keep {
			fs = append(fs, f)
		}
	}
	return fs
}
