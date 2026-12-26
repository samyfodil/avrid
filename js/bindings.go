package js

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/panics"
	wjs "github.com/samyfodil/warp/js"
)

// A Func is a Go function the page's scripts call by name
// (Options.Bindings). It runs there and then, on the page's goroutine,
// so it may read and change the document; what it returns is what the
// call returns, converted as Call.Value converts it. Its error is thrown,
// and so is its panic, which is reported too.
type Func func(c *Call) (any, error)

// A Call is a script's call of a Func: its arguments, the document of the
// window whose script made it, and that window's URL and origin.
type Call struct {
	Args        []Value
	Page        *page.Page
	URL, Origin string
	name        string
	r           *Runtime
}

// Arg is argument i, undefined past the last.
func (c *Call) Arg(i int) Value {
	if i < len(c.Args) {
		return c.Args[i]
	}
	return Value{r: c.r}
}

// Context is done once the window is closed.
func (c *Call) Context() context.Context { return c.r.bindingsContext() }

// Value is x as a value of the page's scripts: nil null, a Value itself,
// a bool, number, string or *big.Int as it is, a []byte a Uint8Array, a
// time.Time a Date, an error an Error, a page.Node its element or other
// node, a Func a function, []any and the other slices arrays, an Object
// and map[string]any and map[string]string objects, the maps' keys
// sorted, map[any]any a Map, and a Valuer what its JSValue is. It is an
// error for another type.
func (c *Call) Value(x any) (Value, error) {
	v, err := c.r.toJS(x, 0)
	return Value{r: c.r, v: v}, err
}

// A Valuer is a Go value that says what it is to the page's scripts: a
// value Call.Value converts.
type Valuer interface{ JSValue() any }

// An Object is an object of the page's scripts with these properties, in
// this order, as encoding/json writes a struct's fields.
type Object []Prop

// A Prop is a property of an Object.
type Prop struct {
	Name  string
	Value any
}

// Async is fn as a Func the scripts call as an async function, as JS's
// own async functions are: fn runs there and then, on the page's
// goroutine, and the call returns a promise, which what fn returns
// fulfills, or follows if it is a Pending, and its error or panic
// rejects.
func Async(fn Func) Func {
	return func(c *Call) (any, error) {
		r := c.r
		p, err := r.vm.NewPendingPromise()
		if err != nil {
			return nil, err
		}
		x, err := c.run(fn)
		var v wjs.Value
		if err == nil {
			if v, err = r.toJS(x, 0); err == nil {
				err = r.vm.ResolvePromise(p, v)
			}
		}
		if err != nil {
			err = r.vm.RejectPromise(p, r.reason(err))
		}
		return Value{r: r, v: p}, err
	}
}

// reason is what a promise err rejects is rejected with: the value a
// script threw, a TypeError for a TypeError, or an Error of err's
// message.
func (r *Runtime) reason(err error) wjs.Value {
	if e, ok := errors.AsType[*wjs.Exception](err); ok {
		return e.Value()
	}
	ctor := "Error"
	if _, ok := errors.AsType[*typeError](err); ok {
		ctor = "TypeError"
	}
	v, verr := r.vm.NewError(ctor, err.Error())
	if verr != nil {
		r.report(verr)
	}
	return v
}

// TypeError is an error a Func returns to throw a TypeError, as for an
// argument of the wrong type, with the message format and args make.
func TypeError(format string, args ...any) error {
	return &typeError{fmt.Sprintf(format, args...)}
}

type typeError struct{ msg string }

func (e *typeError) Error() string { return e.msg }

// A Pending is a promise a Func returns for what Go answers later, from
// any goroutine of the program's: avrid starts none. Its answer settles
// it on the page's goroutine, as the page's main loop runs its tasks.
type Pending struct {
	r    *Runtime
	p    wjs.Value
	once sync.Once
}

// Pending is a pending promise for the Func to return.
func (c *Call) Pending() *Pending {
	p, err := c.r.vm.NewPendingPromise()
	if err != nil {
		panic(err)
	}
	return &Pending{r: c.r, p: p.Keep()}
}

// Resolve fulfills p with a copy of x made now, converted as Port.Post
// converts what it sends. Only the first of Resolve and Reject counts.
func (p *Pending) Resolve(x any) {
	d, err := copyData(x, 0)
	if err != nil {
		p.Reject(fmt.Errorf("js: resolve: %w", err))
		return
	}
	p.settle(func() error {
		v, err := p.r.toJS(d, 0)
		if err != nil {
			return p.r.vm.RejectPromise(p.p, p.r.reason(err))
		}
		return p.r.vm.ResolvePromise(p.p, v)
	})
}

// Reject rejects p with an Error of err's message.
func (p *Pending) Reject(err error) {
	p.settle(func() error { return p.r.vm.RejectPromise(p.p, p.r.reason(err)) })
}

// A Promise is a Pending answered with a T. NewPromise makes one.
type Promise[T any] struct{ p *Pending }

// NewPromise is a pending promise for the Func to return, answered with
// a T.
func NewPromise[T any](c *Call) Promise[T] { return Promise[T]{c.Pending()} }

// Resolve fulfills p with x, as Pending.Resolve would.
func (p Promise[T]) Resolve(x T) { p.p.Resolve(x) }

// Reject rejects p, as Pending.Reject would.
func (p Promise[T]) Reject(err error) { p.p.Reject(err) }

// JSValue is p's promise.
func (p Promise[T]) JSValue() any { return p.p }

var encoders struct {
	sync.RWMutex
	fns []func(any) (any, bool)
}

// Encode registers fn as the conversion of a T, of a type no other rule
// converts, to a value that one does: a desktop app's generated glue
// registers those of its types. A Func's result, a Pending's answer, a
// Go worker's message and Copy convert with it.
func Encode[T any](fn func(T) any) {
	encoders.Lock()
	defer encoders.Unlock()
	encoders.fns = append(encoders.fns, func(x any) (any, bool) {
		t, ok := x.(T)
		if !ok {
			return nil, false
		}
		return fn(t), true
	})
}

func encoded(x any) (any, bool) {
	encoders.RLock()
	fns := encoders.fns
	encoders.RUnlock()
	for _, f := range fns {
		if v, ok := f(x); ok {
			return v, true
		}
	}
	return nil, false
}

// Copy is x as Pending.Resolve and a Go worker's Post send it: copied
// now, so that the goroutine that had it may change it after.
func Copy(x any) (any, error) { return copyData(x, 0) }

func (p *Pending) settle(fn func() error) {
	p.once.Do(func() {
		p.r.toMail(func() {
			if err := fn(); err != nil {
				p.r.report(err)
			}
		})
	})
}

// run calls fn with c, its panic reported and made its error.
func (c *Call) run(fn Func) (x any, err error) {
	err = panics.Try(func() (err error) {
		x, err = fn(c)
		return err
	})
	if p, ok := errors.AsType[*panics.Error](err); ok {
		c.r.report(fmt.Errorf("js: %s panicked: %w", c.name, err))
		err = fmt.Errorf("%s panicked: %v", c.name, p.Value)
	}
	return x, err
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
		f, err := r.newFunc(name, r.opt.Bindings[name])
		if err == nil {
			err = o.SetValue(name, f)
		}
		if err != nil {
			r.report(err)
		}
	}
	r.call(r.bind, o)
}

// newFunc is fn, named name, as a function scripts call.
func (r *Runtime) newFunc(name string, fn Func) (wjs.Value, error) {
	if fn == nil {
		return wjs.Value{}, fmt.Errorf("js: binding %s is nil", name)
	}
	l := r.held(nil, func(fc wjs.FunctionCall) (wjs.Value, error) {
		c := &Call{Args: make([]Value, len(fc.Arguments)), Page: r.page, URL: r.page.URL(), Origin: r.origin(), name: name, r: r}
		for i, a := range fc.Arguments {
			c.Args[i] = Value{r: r, v: a}
		}
		x, err := c.run(fn)
		if _, ok := errors.AsType[*typeError](err); ok {
			return wjs.Value{}, r.vm.ThrowTypeError("%s: %v", name, err)
		}
		if err != nil {
			return wjs.Value{}, err
		}
		v, err := r.toJS(x, 0)
		if err != nil {
			return wjs.Value{}, r.vm.ThrowTypeError("%s: result: %v", name, err)
		}
		return v, nil
	}, nil)
	return r.vm.NewFunction(name, func(fc wjs.FunctionCall) (wjs.Value, error) {
		if fn := l.fn; fn != nil {
			return fn(fc)
		}
		return wjs.Value{}, errWindowGone
	})
}

// maxDepth is how deep a value converted between Go and JS may nest.
const maxDepth = 1000

var (
	errDepth = errors.New("nested too deep")
	errCycle = errors.New("it holds itself")
)

// toJS is x as a value of the page's scripts, as Call.Value has it.
func (r *Runtime) toJS(x any, depth int) (wjs.Value, error) {
	if depth > maxDepth {
		return wjs.Value{}, errDepth
	}
	list := func(n int, at func(int) any) (wjs.Value, error) {
		vs := make([]wjs.Value, n)
		for i := range vs {
			v, err := r.toJS(at(i), depth+1)
			if err != nil {
				return wjs.Value{}, fmt.Errorf("[%d]: %w", i, err)
			}
			vs[i] = v
		}
		return r.vm.NewArray(vs...)
	}
	switch x := x.(type) {
	case nil:
		return r.vm.ToValue(nil)
	case Valuer:
		return r.toJS(x.JSValue(), depth+1)
	case *Pending:
		if x.r != r {
			return wjs.Value{}, errors.New("a promise of another window")
		}
		return x.p, nil
	case Value:
		if x.r != r && x.r != nil {
			return wjs.Value{}, errors.New("a value of another window")
		}
		return x.v, nil
	case wjs.Value:
		return x, nil
	case bool, string, float64, int, *big.Int:
		return r.vm.ToValue(x)
	case int8:
		return r.vm.ToValue(float64(x))
	case int16:
		return r.vm.ToValue(float64(x))
	case int32:
		return r.vm.ToValue(float64(x))
	case int64:
		return r.vm.ToValue(float64(x))
	case uint:
		return r.vm.ToValue(float64(x))
	case uint8:
		return r.vm.ToValue(float64(x))
	case uint16:
		return r.vm.ToValue(float64(x))
	case uint32:
		return r.vm.ToValue(float64(x))
	case uint64:
		return r.vm.ToValue(float64(x))
	case uintptr:
		return r.vm.ToValue(float64(x))
	case float32:
		return r.vm.ToValue(float64(x))
	case []byte:
		if x == nil {
			return r.vm.ToValue(nil)
		}
		ab, err := r.vm.NewArrayBuffer(x)
		if err != nil {
			return wjs.Value{}, err
		}
		return r.goHooks.bytes.Call(wjs.Value{}, ab)
	case time.Time:
		return r.vm.NewDate(x)
	case error:
		return r.vm.NewGoError(x)
	case page.Node:
		if x.IsZero() {
			return r.vm.ToValue(nil)
		}
		return r.Value(x)
	case Func:
		return r.newFunc("", x)
	case func(*Call) (any, error):
		return r.newFunc("", x)
	case []any:
		return list(len(x), func(i int) any { return x[i] })
	case []string:
		return list(len(x), func(i int) any { return x[i] })
	case []int:
		return list(len(x), func(i int) any { return x[i] })
	case []float64:
		return list(len(x), func(i int) any { return x[i] })
	case []int8:
		return list(len(x), func(i int) any { return x[i] })
	case []int16:
		return list(len(x), func(i int) any { return x[i] })
	case []uint16:
		return list(len(x), func(i int) any { return x[i] })
	case []int32:
		return list(len(x), func(i int) any { return x[i] })
	case []uint32:
		return list(len(x), func(i int) any { return x[i] })
	case []int64:
		return list(len(x), func(i int) any { return x[i] })
	case []uint64:
		return list(len(x), func(i int) any { return x[i] })
	case []float32:
		return list(len(x), func(i int) any { return x[i] })
	case Object:
		o, err := r.vm.NewObject()
		if err != nil {
			return wjs.Value{}, err
		}
		for _, p := range x {
			v, err := r.toJS(p.Value, depth+1)
			if err == nil {
				err = o.SetValue(p.Name, v)
			}
			if err != nil {
				return wjs.Value{}, fmt.Errorf("[%q]: %w", p.Name, err)
			}
		}
		return o, nil
	case map[string]any:
		return r.newObject(slices.Sorted(maps.Keys(x)), func(k string) any { return x[k] }, depth)
	case map[string]string:
		return r.newObject(slices.Sorted(maps.Keys(x)), func(k string) any { return x[k] }, depth)
	case map[any]any:
		vs := make([]wjs.Value, 0, 2*len(x))
		for k, v := range x {
			kv, err := r.toJS(k, depth+1)
			if err != nil {
				return wjs.Value{}, err
			}
			vv, err := r.toJS(v, depth+1)
			if err != nil {
				return wjs.Value{}, fmt.Errorf("[%v]: %w", k, err)
			}
			vs = append(vs, kv, vv)
		}
		es, err := r.vm.NewArray(vs...)
		if err != nil {
			return wjs.Value{}, err
		}
		return r.goHooks.mapOf.Call(wjs.Value{}, es)
	}
	if v, ok := encoded(x); ok {
		return r.toJS(v, depth+1)
	}
	return wjs.Value{}, fmt.Errorf("a %T cannot go to a script", x)
}

// newObject is an object of properties keys, in their order, of the
// values at gives, as encoding/json orders a map's keys.
func (r *Runtime) newObject(keys []string, at func(string) any, depth int) (wjs.Value, error) {
	o, err := r.vm.NewObject()
	if err != nil {
		return wjs.Value{}, err
	}
	for _, k := range keys {
		v, err := r.toJS(at(k), depth+1)
		if err == nil {
			err = o.SetValue(k, v)
		}
		if err != nil {
			return wjs.Value{}, fmt.Errorf("[%q]: %w", k, err)
		}
	}
	return o, nil
}

// data is a copy of v as data, as Value.Data gives it.
func (r *Runtime) data(v wjs.Value) (any, error) {
	clone, err := r.cloneValue(v, wjs.Value{})
	if err != nil {
		return nil, err
	}
	c := conv{r: r, path: map[int]bool{}, seen: map[int]any{}}
	return c.value(clone, 0)
}

// cloneValue is the structured clone of v, as postMessage sends it, with
// the ArrayBuffers of the array buffers transferred to it.
func (r *Runtime) cloneValue(v, buffers wjs.Value) (wjs.Value, error) {
	data, abs, err := r.serialize(v, buffers)
	if err != nil {
		return wjs.Value{}, err
	}
	ports, err := r.vm.NewArray()
	if err != nil {
		return wjs.Value{}, err
	}
	return r.deserialize(data, abs, ports)
}

// What kind of object a script's value is, as web.js's goKind tells.
const (
	kindObject = iota
	kindArray
	kindDate
	kindMap
	kindSet
	kindBuffer
	kindDataView
	kindInt8
	kindUint8
	kindUint8Clamped
	kindInt16
	kindUint16
	kindInt32
	kindUint32
	kindFloat32
	kindFloat64
	kindBigInt64
	kindBigUint64
	kindFloat16
	kindError
	kindRegExp
	kindBoxed
	kindOther = 31
)

// goHooks are web.js's functions that tell Go about a script's values
// and make them: kind gives an object's kind and an id of it, entries the
// entries of a Map, a Set or a Float16Array, unbox the primitive a
// Boolean, Number, String or BigInt object holds or a Date's time, bytes
// a Uint8Array of an ArrayBuffer, and mapOf a Map of entries.
type goHooks struct{ kind, entries, unbox, bytes, mapOf wjs.Value }

// A conv converts a structured clone to Go data, and fails on an object
// that holds itself.
type conv struct {
	r *Runtime
	// path are the objects being converted, by id, and seen those
	// converted, which another place they are in shares.
	path map[int]bool
	seen map[int]any
}

// value is a as Go data: nil, a bool, float64, string or *big.Int, a
// time.Time for a Date, an error for an Error, a string for a RegExp, a
// []byte for an ArrayBuffer, DataView or Uint8Array, a slice of another
// typed array's element type, []any for an array or Set, map[any]any for
// a Map, and map[string]any for another object.
func (c *conv) value(a wjs.Value, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errDepth
	}
	if a.IsNullish() {
		return nil, nil
	}
	if !a.IsObject() {
		return a.Export(), nil
	}
	f, err := c.r.goHooks.kind.Call(wjs.Value{}, a)
	if err != nil {
		return nil, err
	}
	n, _ := f.ToInteger()
	kind, id := int(n%32), int(n/32)
	if c.path[id] {
		return nil, errCycle
	}
	if x, ok := c.seen[id]; ok {
		return x, nil
	}
	c.path[id] = true
	x, err := c.object(a, kind, depth)
	delete(c.path, id)
	if err == nil {
		c.seen[id] = x
	}
	return x, err
}

func (c *conv) object(a wjs.Value, kind, depth int) (any, error) {
	switch kind {
	case kindArray, kindSet:
		var items []wjs.Value
		var err error
		if kind == kindSet {
			items, err = c.entries(a)
		} else {
			items, err = list(a)
		}
		if err != nil {
			return nil, err
		}
		out := make([]any, len(items))
		for i, x := range items {
			if out[i], err = c.value(x, depth+1); err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
		}
		return out, nil
	case kindMap:
		es, err := c.entries(a)
		if err != nil {
			return nil, err
		}
		out := make(map[any]any, len(es)/2)
		for i := 0; i+1 < len(es); i += 2 {
			k, err := c.value(es[i], depth+1)
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case nil, bool, float64, string, *big.Int, time.Time, error:
			default:
				return nil, fmt.Errorf("a Map key that is a %T cannot be a key in Go", k)
			}
			if out[k], err = c.value(es[i+1], depth+1); err != nil {
				return nil, fmt.Errorf("[%v]: %w", k, err)
			}
		}
		return out, nil
	case kindDate:
		ms, err := c.unbox(a)
		if err != nil {
			return nil, err
		}
		f, _ := ms.(float64)
		if math.IsNaN(f) {
			return time.Time{}, nil
		}
		return time.UnixMilli(int64(f)), nil
	case kindBuffer, kindDataView, kindUint8, kindUint8Clamped:
		b, _ := c.r.vm.Bytes(a)
		return append([]byte{}, b...), nil
	case kindInt8:
		return typed[int8](c.r, a)
	case kindInt16:
		return typed[int16](c.r, a)
	case kindUint16:
		return typed[uint16](c.r, a)
	case kindInt32:
		return typed[int32](c.r, a)
	case kindUint32:
		return typed[uint32](c.r, a)
	case kindFloat32:
		return typed[float32](c.r, a)
	case kindFloat64:
		return typed[float64](c.r, a)
	case kindBigInt64:
		return typed[int64](c.r, a)
	case kindBigUint64:
		return typed[uint64](c.r, a)
	case kindFloat16:
		es, err := c.entries(a)
		if err != nil {
			return nil, err
		}
		out := make([]float32, len(es))
		for i, x := range es {
			f, err := x.ToNumber()
			if err != nil {
				return nil, err
			}
			out[i] = float32(f)
		}
		return out, nil
	case kindError:
		name, err := a.Get("name")
		if err != nil {
			return nil, err
		}
		msg, err := a.Get("message")
		if err != nil {
			return nil, err
		}
		s := name.String()
		if m := msg.String(); m != "" {
			s += ": " + m
		}
		return errors.New(s), nil
	case kindRegExp:
		return a.String(), nil
	case kindBoxed:
		return c.unbox(a)
	case kindOther:
		return nil, fmt.Errorf("%s cannot go to Go", strings.TrimSuffix(strings.TrimPrefix(a.String(), "[object "), "]"))
	}
	keys, err := a.Keys()
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		x, err := a.Get(k)
		if err == nil {
			out[k], err = c.value(x, depth+1)
		}
		if err != nil {
			return nil, fmt.Errorf("[%q]: %w", k, err)
		}
	}
	return out, nil
}

func (c *conv) unbox(a wjs.Value) (any, error) {
	v, err := c.r.goHooks.unbox.Call(wjs.Value{}, a)
	if err != nil {
		return nil, err
	}
	return v.Export(), nil
}

// typed is the elements of typed array a, of Go type T.
func typed[T int8 | int16 | uint16 | int32 | uint32 | int64 | uint64 | float32 | float64](r *Runtime, a wjs.Value) (any, error) {
	b, _ := r.vm.Bytes(a)
	var x T
	out := make([]T, len(b)/binary.Size(x))
	_, err := binary.Decode(b, binary.NativeEndian, out)
	return out, err
}

// entries are the entries of a Map, keys and values in turn, or the
// values of a Set or a Float16Array.
func (c *conv) entries(a wjs.Value) ([]wjs.Value, error) {
	es, err := c.r.goHooks.entries.Call(wjs.Value{}, a)
	if err != nil {
		return nil, err
	}
	return list(es)
}

// list is the elements of array a.
func list(a wjs.Value) ([]wjs.Value, error) {
	n, err := a.Length()
	if err != nil {
		return nil, err
	}
	out := make([]wjs.Value, n)
	for i := range out {
		if out[i], err = a.GetIndex(int64(i)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// copyData is a copy of x, for a script on another goroutine than x's:
// what Call.Value takes, but for what only the page's goroutine can use,
// a page.Node, a Value or a Func.
func copyData(x any, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errDepth
	}
	switch x := x.(type) {
	case nil, bool, string, float64, float32, int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64, uintptr, time.Time:
		return x, nil
	case Valuer:
		return copyData(x.JSValue(), depth+1)
	case *big.Int:
		return new(big.Int).Set(x), nil
	case error:
		return errors.New(x.Error()), nil
	case []byte:
		return bytes.Clone(x), nil
	case []string:
		return slices.Clone(x), nil
	case []int:
		return slices.Clone(x), nil
	case []float64:
		return slices.Clone(x), nil
	case []int8:
		return slices.Clone(x), nil
	case []int16:
		return slices.Clone(x), nil
	case []uint16:
		return slices.Clone(x), nil
	case []int32:
		return slices.Clone(x), nil
	case []uint32:
		return slices.Clone(x), nil
	case []int64:
		return slices.Clone(x), nil
	case []uint64:
		return slices.Clone(x), nil
	case []float32:
		return slices.Clone(x), nil
	case map[string]string:
		return maps.Clone(x), nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			v, err := copyData(e, depth+1)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %w", i, err)
			}
			out[i] = v
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			v, err := copyData(e, depth+1)
			if err != nil {
				return nil, fmt.Errorf("[%q]: %w", k, err)
			}
			out[k] = v
		}
		return out, nil
	case map[any]any:
		out := make(map[any]any, len(x))
		for k, e := range x {
			v, err := copyData(e, depth+1)
			if err != nil {
				return nil, fmt.Errorf("[%v]: %w", k, err)
			}
			out[k] = v
		}
		return out, nil
	case Object:
		out := make(Object, len(x))
		for i, p := range x {
			v, err := copyData(p.Value, depth+1)
			if err != nil {
				return nil, fmt.Errorf("[%q]: %w", p.Name, err)
			}
			out[i] = Prop{p.Name, v}
		}
		return out, nil
	}
	if v, ok := encoded(x); ok {
		return copyData(v, depth+1)
	}
	return nil, fmt.Errorf("a %T cannot go to a script from another goroutine", x)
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
