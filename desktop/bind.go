package desktop

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/samyfodil/avrid/js"
)

// A bound is a Go value bound to the page: its exported methods are
// window.go.<Pkg>.<Type>.<Method> there.
type bound struct {
	pkg, typ string
	methods  []*method
}

// A method is one method of a bound value.
type method struct {
	name string
	fn   reflect.Value
	// ctx is set when the method takes a context.Context first, call when
	// it takes a *js.Call (after the context, if it takes one), and err
	// when its last result is an error; out is its other result, if any.
	ctx, call, err bool
	in             []reflect.Type
	out            reflect.Type
}

var (
	contextType = reflect.TypeFor[context.Context]()
	errorType   = reflect.TypeFor[error]()
	callType    = reflect.TypeFor[*js.Call]()
)

// bindAll makes the bindings of objs, which are pointers to named types,
// by qualified method name, "main.Greeter.Greet".
func bindAll(objs []any) ([]*bound, map[string]*method, error) {
	var bs []*bound
	byName := map[string]*method{}
	types := map[string]bool{}
	ts := newTSTypes()
	for _, obj := range objs {
		b, err := bind(ts, obj)
		if err != nil {
			return nil, nil, err
		}
		if types[b.pkg+"."+b.typ] {
			return nil, nil, fmt.Errorf("desktop: %s.%s is bound twice", b.pkg, b.typ)
		}
		types[b.pkg+"."+b.typ] = true
		for _, m := range b.methods {
			byName[m.name] = m
		}
		bs = append(bs, b)
	}
	if _, err := ts.declare(); err != nil {
		return nil, nil, fmt.Errorf("desktop: %w", err)
	}
	sort.Slice(bs, func(i, j int) bool { return bs[i].pkg+"."+bs[i].typ < bs[j].pkg+"."+bs[j].typ })
	return bs, byName, nil
}

func bind(ts *tsTypes, obj any) (*bound, error) {
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil, fmt.Errorf("desktop: cannot bind %T: not a non-nil pointer", obj)
	}
	et := v.Type().Elem()
	if et.Name() == "" || strings.Contains(et.Name(), "[") {
		return nil, fmt.Errorf("desktop: cannot bind %T: not a pointer to a named, non-generic type", obj)
	}
	name := et.String()
	pkg, typ, _ := strings.Cut(name, ".")
	b := &bound{pkg: pkg, typ: typ}
	t := v.Type()
	for i := range t.NumMethod() {
		m, err := newMethod(ts, name, t.Method(i).Name, v.Method(i))
		if err != nil {
			return nil, err
		}
		b.methods = append(b.methods, m)
	}
	if len(b.methods) == 0 {
		return nil, fmt.Errorf("desktop: cannot bind %T: it has no exported methods", obj)
	}
	return b, nil
}

func newMethod(ts *tsTypes, typ, name string, fn reflect.Value) (*method, error) {
	m := &method{name: typ + "." + name, fn: fn}
	ft := fn.Type()
	if ft.IsVariadic() {
		return nil, fmt.Errorf("desktop: %s: variadic methods cannot be bound", m.name)
	}
	for i := range ft.NumIn() {
		in := ft.In(i)
		switch {
		case i == 0 && in == contextType:
			m.ctx = true
			continue
		case in == callType && i == btoi(m.ctx):
			m.call = true
			continue
		}
		if _, err := ts.of(in); err != nil {
			return nil, fmt.Errorf("desktop: %s: argument %d: %w", m.name, len(m.in)+1, err)
		}
		m.in = append(m.in, in)
	}
	outs := ft.NumOut()
	if outs > 0 && ft.Out(outs-1) == errorType {
		m.err = true
		outs--
	}
	switch outs {
	case 0:
	case 1:
		m.out = ft.Out(0)
		if m.out == errorType {
			return nil, fmt.Errorf("desktop: %s: an error must be the last result", m.name)
		}
		if _, err := ts.of(m.out); err != nil {
			return nil, fmt.Errorf("desktop: %s: result: %w", m.name, err)
		}
	default:
		return nil, fmt.Errorf("desktop: %s: methods return at most a value and an error", m.name)
	}
	return m, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// binding is the method as a binding of the page: a func that takes the
// *js.Call and the method's arguments, refuses a call from a document
// not the app's, calls the method there and then, and returns what it
// returns.
func (m *method) binding(a *App) any {
	in := append([]reflect.Type{callType}, m.in...)
	var out []reflect.Type
	if m.out != nil {
		out = append(out, m.out)
	}
	out = append(out, errorType)
	ft := reflect.FuncOf(in, out, false)
	return reflect.MakeFunc(ft, func(args []reflect.Value) []reflect.Value {
		res := make([]reflect.Value, len(out))
		for i, t := range out {
			res[i] = reflect.Zero(t)
		}
		c := args[0].Interface().(*js.Call)
		if err := a.own(c); err != nil {
			res[len(res)-1] = reflect.ValueOf(&err).Elem()
			return res
		}
		call := make([]reflect.Value, 0, len(args)+1)
		if m.ctx {
			call = append(call, reflect.ValueOf(a.ctx))
		}
		if m.call {
			call = append(call, args[0])
		}
		call = append(call, args[1:]...)
		outs := m.fn.Call(call)
		if m.out != nil {
			res[0] = outs[0]
		}
		if m.err {
			res[len(res)-1] = outs[len(outs)-1]
		}
		return res
	}).Interface()
}
