package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
)

// A bound is a Go value bound to the page: its exported methods are
// window.go.<Pkg>.<Type>.<Method> there.
type bound struct {
	pkg, typ string
	methods  []*method
}

// A method is one method of a bound value, called with JSON arguments.
type method struct {
	name string
	fn   reflect.Value
	// ctx is set when the method takes a context.Context first, and err
	// when its last result is an error; out is its other result, if any.
	ctx, err bool
	in       []reflect.Type
	out      reflect.Type
}

var (
	contextType = reflect.TypeFor[context.Context]()
	errorType   = reflect.TypeFor[error]()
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
		if i == 0 && in == contextType {
			m.ctx = true
			continue
		}
		if _, err := ts.of(in); err != nil {
			return nil, fmt.Errorf("desktop: %s: argument %d: %w", m.name, i+1, err)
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

// call calls the method with args, each its argument as JSON, and is its
// result. A panic in the method is its error.
func (m *method) call(ctx context.Context, args []json.RawMessage) (result any, err error) {
	if len(args) != len(m.in) {
		return nil, fmt.Errorf("%s takes %d arguments, not %d", m.name, len(m.in), len(args))
	}
	in := make([]reflect.Value, 0, len(m.in)+1)
	if m.ctx {
		in = append(in, reflect.ValueOf(ctx))
	}
	for i, t := range m.in {
		p := reflect.New(t)
		if err := json.Unmarshal(args[i], p.Interface()); err != nil {
			return nil, fmt.Errorf("%s: argument %d: %w", m.name, i+1, err)
		}
		in = append(in, p.Elem())
	}
	defer func() {
		if p := recover(); p != nil {
			result, err = nil, &panicked{fmt.Errorf("%s panicked: %v", m.name, p), debug.Stack()}
		}
	}()
	outs := m.fn.Call(in)
	if m.err {
		if e := outs[len(outs)-1]; !e.IsNil() {
			return nil, e.Interface().(error)
		}
	}
	if m.out != nil {
		return outs[0].Interface(), nil
	}
	return nil, nil
}

// panicked is a bound method's panic, with the stack it panicked on.
type panicked struct {
	error
	stack []byte
}
