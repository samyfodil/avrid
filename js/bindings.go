package js

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// A Call is the call of a binding that takes it as its first parameter:
// the document of the window whose script made it, and that window's URL
// and origin.
type Call struct {
	Page        *page.Page
	URL, Origin string
	r           *Runtime
}

// Context is done once the window is closed: the context of the work a
// binding leaves to other goroutines.
func (c *Call) Context() context.Context { return c.r.bindingsContext() }

// Promise is a pending promise for the binding to return, which Go
// settles later, from any goroutine: how a binding leaves slow work to
// another goroutine instead of keeping the page waiting. It is made in
// the binding, on the page's goroutine.
func (c *Call) Promise() *Promise {
	v, resolve, reject, err := c.r.vm.NewPromise()
	if err != nil {
		panic(err)
	}
	return &Promise{r: c.r, v: v.Keep(), resolve: resolve, reject: reject}
}

// A Promise is a promise a binding made with Call.Promise.
type Promise struct {
	r               *Runtime
	v               wjs.Value
	resolve, reject func(any) error
	once            sync.Once
}

// Resolve fulfills p with x, converted as a binding's result is, on the
// page's goroutine. It may be called from any goroutine; only the first of
// Resolve and Reject counts.
func (p *Promise) Resolve(x any) {
	p.settle(func() error {
		v, err := p.r.toJS(reflect.ValueOf(x), 0)
		if err != nil {
			return p.reject(err)
		}
		return p.resolve(v)
	})
}

// Reject rejects p with an Error of err's message, as Resolve fulfills it.
func (p *Promise) Reject(err error) {
	p.settle(func() error { return p.reject(err) })
}

func (p *Promise) settle(fn func() error) {
	p.once.Do(func() {
		p.r.toMail(func() {
			if err := fn(); err != nil {
				p.r.report(err)
			}
		})
	})
}

// CheckBinding reports why fn cannot be the binding name, if it cannot.
func CheckBinding(name string, fn any) error {
	t := reflect.TypeOf(fn)
	if t == nil || t.Kind() != reflect.Func || reflect.ValueOf(fn).IsNil() {
		return fmt.Errorf("js: binding %s is %T, not a func", name, fn)
	}
	_, err := signature(t)
	if err != nil {
		return fmt.Errorf("js: binding %s: %w", name, err)
	}
	return nil
}

// A sig is what calling a Go func from a script needs to know of its type.
type sig struct {
	t          reflect.Type
	call, fail bool
	out        bool
}

var (
	callType    = reflect.TypeFor[*Call]()
	errorType   = reflect.TypeFor[error]()
	nodeType    = reflect.TypeFor[page.Node]()
	promiseType = reflect.TypeFor[*Promise]()
	valueType   = reflect.TypeFor[wjs.Value]()
	anyType     = reflect.TypeFor[any]()
	timeType    = reflect.TypeFor[time.Time]()
	bigType     = reflect.TypeFor[*big.Int]()
	anyFunc     = reflect.TypeFor[func(...any) (any, error)]()
)

// signature is the sig of a func of type t: one that may take a *Call
// first and returns nothing, a value, an error, or a value and an error.
func signature(t reflect.Type) (sig, error) {
	s := sig{t: t, call: t.NumIn() > 0 && t.In(0) == callType}
	n := t.NumOut()
	if n > 0 && t.Out(n-1) == errorType {
		s.fail = true
		n--
	}
	switch n {
	case 0:
	case 1:
		s.out = true
	default:
		return s, errors.New("returns more than a value and an error")
	}
	return s, nil
}

// bindGo puts Options.Bindings on the window, each as a function that
// calls its Go func there and then.
func (r *Runtime) bindGo() {
	if len(r.opt.Bindings) == 0 {
		return
	}
	o, err := r.vm.NewObject()
	if err != nil {
		panic(err)
	}
	for _, name := range slices.Sorted(maps.Keys(r.opt.Bindings)) {
		fn := reflect.ValueOf(r.opt.Bindings[name])
		f, err := r.goFunc(name, fn)
		if err == nil {
			err = o.SetValue(name, f)
		}
		if err != nil {
			r.report(err)
		}
	}
	r.call(r.bind, o)
}

// goFunc is fn, named name, as a function scripts call: called with their
// arguments converted to its parameters' types, on the page's goroutine,
// its result converted back, its error and its panic thrown.
func (r *Runtime) goFunc(name string, fn reflect.Value) (wjs.Value, error) {
	s, err := signature(fn.Type())
	if err != nil {
		return wjs.Value{}, fmt.Errorf("js: binding %s: %w", name, err)
	}
	return r.vm.NewFunction(name, func(c wjs.FunctionCall) (wjs.Value, error) {
		return r.callGo(name, fn, s, c.Arguments)
	})
}

func (r *Runtime) callGo(name string, fn reflect.Value, s sig, args []wjs.Value) (wjs.Value, error) {
	t := s.t
	in := make([]reflect.Value, 0, t.NumIn())
	if s.call {
		in = append(in, reflect.ValueOf(&Call{Page: r.page, URL: r.page.URL(), Origin: r.origin(), r: r}))
	}
	k := 0
	for i := len(in); i < t.NumIn(); i++ {
		pt := t.In(i)
		if t.IsVariadic() && i == t.NumIn()-1 {
			rest := reflect.MakeSlice(pt, 0, max(len(args)-k, 0))
			for ; k < len(args); k++ {
				v, err := r.fromJS(args[k], pt.Elem(), 0)
				if err != nil {
					return wjs.Value{}, r.vm.ThrowTypeError("%s: argument %d: %v", name, k+1, err)
				}
				rest = reflect.Append(rest, v)
			}
			in = append(in, rest)
			break
		}
		var a wjs.Value
		if k < len(args) {
			a = args[k]
		}
		v, err := r.fromJS(a, pt, 0)
		if err != nil {
			return wjs.Value{}, r.vm.ThrowTypeError("%s: argument %d: %v", name, k+1, err)
		}
		in = append(in, v)
		k++
	}
	var outs []reflect.Value
	if err := panics.Try(func() error {
		if t.IsVariadic() {
			outs = fn.CallSlice(in)
		} else {
			outs = fn.Call(in)
		}
		return nil
	}); err != nil {
		p, _ := errors.AsType[*panics.Error](err)
		r.report(fmt.Errorf("js: %s panicked: %w", name, err))
		return wjs.Value{}, fmt.Errorf("%s panicked: %v", name, p.Value)
	}
	if s.fail {
		if e := outs[len(outs)-1]; !e.IsNil() {
			return wjs.Value{}, e.Interface().(error)
		}
	}
	if !s.out {
		return wjs.Value{}, nil
	}
	return r.toJS(outs[0], 0)
}

// maxDepth is how deep a value converted between Go and JS may nest.
const maxDepth = 1000

var errDepth = errors.New("nested too deep, or in a cycle")

// toJS is Go value v for a script: a Node its object, a Promise its
// promise, a func a function calling it as a binding is called, a struct
// an object of its exported fields, named as encoding/json names them
// unless a js tag names them, slices and arrays arrays, maps objects, nil
// null, and the rest as warp converts it.
func (r *Runtime) toJS(v reflect.Value, depth int) (wjs.Value, error) {
	if depth > maxDepth {
		return wjs.Value{}, errDepth
	}
	if !v.IsValid() {
		return r.vm.ToValue(nil)
	}
	switch v.Type() {
	case nodeType:
		n := v.Interface().(page.Node)
		if n.IsZero() {
			return r.vm.ToValue(nil)
		}
		return r.Value(n)
	case promiseType:
		if v.IsNil() {
			return r.vm.ToValue(nil)
		}
		return v.Interface().(*Promise).v, nil
	case valueType:
		return v.Interface().(wjs.Value), nil
	case timeType, bigType:
		return r.vm.ToValue(v.Interface())
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return r.vm.ToValue(nil)
		}
		return r.toJS(v.Elem(), depth+1)
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return r.vm.ToValue(nil)
		}
		vs := make([]wjs.Value, v.Len())
		for i := range vs {
			x, err := r.toJS(v.Index(i), depth+1)
			if err != nil {
				return wjs.Value{}, fmt.Errorf("[%d]: %w", i, err)
			}
			vs[i] = x
		}
		return r.vm.NewArray(vs...)
	case reflect.Map:
		if v.IsNil() {
			return r.vm.ToValue(nil)
		}
		o, err := r.vm.NewObject()
		if err != nil {
			return wjs.Value{}, err
		}
		it := v.MapRange()
		for it.Next() {
			k := fmt.Sprint(it.Key().Interface())
			x, err := r.toJS(it.Value(), depth+1)
			if err == nil {
				err = o.SetValue(k, x)
			}
			if err != nil {
				return wjs.Value{}, fmt.Errorf("[%q]: %w", k, err)
			}
		}
		return o, nil
	case reflect.Struct:
		o, err := r.vm.NewObject()
		if err != nil {
			return wjs.Value{}, err
		}
		for _, f := range Fields(v.Type()) {
			fv, err := v.FieldByIndexErr(f.Index)
			if err != nil || f.omit(fv) {
				continue
			}
			x, err := r.toJS(fv, depth+1)
			if err == nil {
				err = o.SetValue(f.Name, x)
			}
			if err != nil {
				return wjs.Value{}, fmt.Errorf(".%s: %w", f.Name, err)
			}
		}
		return o, nil
	case reflect.Func:
		if v.IsNil() {
			return r.vm.ToValue(nil)
		}
		return r.goFunc("", v)
	}
	return r.vm.ToValue(v.Interface())
}

// fromJS is a, from a script, as a Go value of type t: undefined and null
// the zero value, an element or other node a Node, a function a func of
// t that calls it, an array-like a slice or array, an object a struct of
// t's fields, named as toJS names them, or a map, any what export gives,
// and the rest as warp's ExportTo converts it.
func (r *Runtime) fromJS(a wjs.Value, t reflect.Type, depth int) (reflect.Value, error) {
	if depth > maxDepth {
		return reflect.Value{}, errDepth
	}
	if a.IsNullish() {
		return reflect.Zero(t), nil
	}
	switch t {
	case valueType:
		return reflect.ValueOf(a), nil
	case nodeType:
		n, ok := r.Node(a)
		if !ok {
			return reflect.Value{}, fmt.Errorf("%s is not a node", a.TypeOf())
		}
		return reflect.ValueOf(n), nil
	case anyType:
		x, err := r.export(a, depth)
		if err != nil || x == nil {
			return reflect.Zero(t), err
		}
		return reflect.ValueOf(&x).Elem(), nil
	}
	switch t.Kind() {
	case reflect.Pointer:
		if t != bigType {
			e, err := r.fromJS(a, t.Elem(), depth+1)
			if err != nil {
				return reflect.Value{}, err
			}
			p := reflect.New(t.Elem())
			p.Elem().Set(e)
			return p, nil
		}
	case reflect.Slice, reflect.Array:
		if !a.IsObject() {
			return reflect.Value{}, fmt.Errorf("%s is not an array", a.TypeOf())
		}
		n, err := a.Length()
		if err != nil {
			return reflect.Value{}, err
		}
		out := reflect.New(t).Elem()
		if t.Kind() == reflect.Slice {
			out = reflect.MakeSlice(t, int(n), int(n))
		}
		for i := range min(int(n), out.Len()) {
			x, err := a.GetIndex(int64(i))
			if err != nil {
				return reflect.Value{}, err
			}
			e, err := r.fromJS(x, t.Elem(), depth+1)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("[%d]: %w", i, err)
			}
			out.Index(i).Set(e)
		}
		return out, nil
	case reflect.Map:
		if !a.IsObject() {
			return reflect.Value{}, fmt.Errorf("%s is not an object", a.TypeOf())
		}
		keys, err := a.Keys()
		if err != nil {
			return reflect.Value{}, err
		}
		out := reflect.MakeMapWithSize(t, len(keys))
		for _, k := range keys {
			kv, err := mapKey(k, t.Key())
			if err != nil {
				return reflect.Value{}, err
			}
			x, err := a.Get(k)
			if err != nil {
				return reflect.Value{}, err
			}
			e, err := r.fromJS(x, t.Elem(), depth+1)
			if err != nil {
				return reflect.Value{}, fmt.Errorf("[%q]: %w", k, err)
			}
			out.SetMapIndex(kv, e)
		}
		return out, nil
	case reflect.Struct:
		if t == timeType {
			break
		}
		if !a.IsObject() {
			return reflect.Value{}, fmt.Errorf("%s is not an object", a.TypeOf())
		}
		out := reflect.New(t).Elem()
		for _, f := range Fields(t) {
			if has, err := a.Has(f.Name); err != nil || !has {
				continue
			}
			x, err := a.Get(f.Name)
			if err != nil {
				return reflect.Value{}, err
			}
			e, err := r.fromJS(x, f.Type, depth+1)
			if err != nil {
				return reflect.Value{}, fmt.Errorf(".%s: %w", f.Name, err)
			}
			if fv, ok := fieldAt(out, f.Index); ok {
				fv.Set(e)
			}
		}
		return out, nil
	case reflect.Func:
		if !a.IsFunction() {
			return reflect.Value{}, fmt.Errorf("%s is not a function", a.TypeOf())
		}
		return r.jsFunc(a.Keep(), t), nil
	}
	p := reflect.New(t)
	if err := r.vm.ExportTo(a, p.Interface()); err != nil {
		return reflect.Value{}, err
	}
	return p.Elem(), nil
}

// export is a as a Go value of no type given: nil, a bool, float64,
// string or *big.Int, a time.Time for a Date, a Node for a node, []any
// for an array, map[string]any for another object, and for a function a
// func(...any) (any, error) calling it.
func (r *Runtime) export(a wjs.Value, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errDepth
	}
	switch {
	case a.IsNullish():
		return nil, nil
	case a.IsFunction():
		return r.jsFunc(a.Keep(), anyFunc).Interface(), nil
	case !a.IsObject():
		return a.Export(), nil
	case a.IsArray():
		n, err := a.Length()
		if err != nil {
			return nil, err
		}
		out := make([]any, n)
		for i := range out {
			x, err := a.GetIndex(int64(i))
			if err == nil {
				out[i], err = r.export(x, depth+1)
			}
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
		}
		return out, nil
	}
	if n, ok := r.Node(a); ok {
		return n, nil
	}
	var d time.Time
	if r.vm.ExportTo(a, &d) == nil {
		return d, nil
	}
	keys, err := a.Keys()
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		x, err := a.Get(k)
		if err == nil {
			out[k], err = r.export(x, depth+1)
		}
		if err != nil {
			return nil, fmt.Errorf("[%q]: %w", k, err)
		}
	}
	return out, nil
}

// jsFunc is script function fn as a Go func of type t, which converts its
// arguments as a binding's result is converted and its result as a
// binding's argument is. An exception it throws is its error, if t ends
// in one, and is reported otherwise. It must be called on the page's
// goroutine: in a binding, a listener of the page or what Tab.Do runs.
func (r *Runtime) jsFunc(fn wjs.Value, t reflect.Type) reflect.Value {
	return reflect.MakeFunc(t, func(in []reflect.Value) []reflect.Value {
		if t.IsVariadic() {
			last := in[len(in)-1]
			in = in[:len(in)-1]
			for i := range last.Len() {
				in = append(in, last.Index(i))
			}
		}
		outs := make([]reflect.Value, t.NumOut())
		for i := range outs {
			outs[i] = reflect.Zero(t.Out(i))
		}
		fail := t.NumOut() > 0 && t.Out(t.NumOut()-1) == errorType
		done := func(err error) []reflect.Value {
			if fail {
				outs[len(outs)-1] = reflect.ValueOf(&err).Elem()
			} else {
				r.report(err)
			}
			return outs
		}
		args := make([]wjs.Value, len(in))
		for i, x := range in {
			v, err := r.toJS(x, 0)
			if err != nil {
				return done(fmt.Errorf("argument %d: %w", i+1, err))
			}
			args[i] = v
		}
		res, err := fn.Call(wjs.Value{}, args...)
		if err != nil {
			return done(err)
		}
		if len(outs) > 0 && !(fail && len(outs) == 1) {
			v, err := r.fromJS(res, t.Out(0), 0)
			if err != nil {
				return done(fmt.Errorf("result: %w", err))
			}
			outs[0] = v
		}
		return outs
	})
}

// A Field is a field of a struct as scripts see it, in an object a
// binding takes or gives back.
type Field struct {
	// Name is the property it is: that of its js tag, else of its json
	// tag, else its Go name.
	Name  string
	Index []int
	Type  reflect.Type
	// Optional is set for a field left out of an object where it is
	// empty (omitempty) or zero (omitzero).
	Optional        bool
	omitEmpty, zero bool
	tagged          bool
	depth           int
}

// omit reports whether f, with value v, is left out of an object.
func (f Field) omit(v reflect.Value) bool {
	if f.zero && v.IsZero() {
		return true
	}
	if !f.omitEmpty {
		return false
	}
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Interface, reflect.Pointer:
		return v.IsZero()
	}
	return false
}

var fieldCache sync.Map

// Fields are the fields of struct type t that scripts see: its exported
// fields and those of the structs it embeds without naming them, under
// encoding/json's rules for which of the fields of one name is seen.
func Fields(t reflect.Type) []Field {
	if fs, ok := fieldCache.Load(t); ok {
		return fs.([]Field)
	}
	var all []Field
	var walk func(t reflect.Type, index []int, seen map[reflect.Type]bool)
	walk = func(t reflect.Type, index []int, seen map[reflect.Type]bool) {
		if seen[t] {
			return
		}
		seen[t] = true
		for i := range t.NumField() {
			f := t.Field(i)
			ft := f.Type
			if ft.Name() == "" && ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if !f.IsExported() && !(f.Anonymous && ft.Kind() == reflect.Struct) {
				continue
			}
			tag, ok := f.Tag.Lookup("js")
			if !ok {
				tag = f.Tag.Get("json")
			}
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			at := append(slices.Clip(index), i)
			if name == "" && f.Anonymous && ft.Kind() == reflect.Struct {
				walk(ft, at, seen)
				continue
			}
			if !f.IsExported() {
				continue
			}
			jf := Field{Name: name, Index: at, Type: f.Type, tagged: name != "", depth: len(index)}
			if name == "" {
				jf.Name = f.Name
			}
			for o := range strings.SplitSeq(opts, ",") {
				switch o {
				case "omitempty":
					jf.omitEmpty, jf.Optional = true, true
				case "omitzero":
					jf.zero, jf.Optional = true, true
				}
			}
			all = append(all, jf)
		}
		delete(seen, t)
	}
	walk(t, nil, map[reflect.Type]bool{})
	// Of the fields of one name, the shallowest is seen, and of those as
	// shallow the tagged one; if that leaves more than one, none is.
	var fs []Field
	for i, f := range all {
		keep := true
		for j, g := range all {
			if j != i && g.Name == f.Name && (g.depth < f.depth || g.depth == f.depth && (g.tagged || !f.tagged)) {
				keep = false
			}
		}
		if keep {
			fs = append(fs, f)
		}
	}
	fieldCache.Store(t, fs)
	return fs
}

// fieldAt is the field of struct v at index, the embedded structs on the
// way made as needed, or false if one of them cannot be: a nil pointer to
// an unexported struct.
func fieldAt(v reflect.Value, index []int) (reflect.Value, bool) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				if !v.CanSet() {
					return reflect.Value{}, false
				}
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, true
}

// mapKey is object key k as a key of type t.
func mapKey(k string, t reflect.Type) (reflect.Value, error) {
	switch t.Kind() {
	case reflect.String:
		return reflect.ValueOf(k).Convert(t), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(k, 10, t.Bits())
		return reflect.ValueOf(n).Convert(t), err
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, err := strconv.ParseUint(k, 10, t.Bits())
		return reflect.ValueOf(n).Convert(t), err
	}
	return reflect.Value{}, fmt.Errorf("a map with %s keys", t)
}

// bindingsContext is the context of the window's calls of its bindings,
// done once it is closed.
func (r *Runtime) bindingsContext() context.Context {
	r.bindOnce.Do(func() { r.bindCtx, r.bindStop = context.WithCancel(context.Background()) })
	return r.bindCtx
}

// bindingsClose ends the context of the window's calls of its bindings.
func (r *Runtime) bindingsClose() {
	r.bindingsContext()
	r.bindStop()
}
