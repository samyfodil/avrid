// Package glue is what the code avrid-desktop generate writes for an app
// calls: the bound types' methods, registered by type, and the
// conversions of the page's values to the methods' parameters and of
// their results to the page's values. A program does not call it itself.
package glue

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/samyfodil/avrid/js"
	"github.com/samyfodil/avrid/page"
)

// A Method is a method of a bound value, as the page calls it: Func
// calls it with the app's context and the page's call.
type Method struct {
	Name string
	Func func(ctx context.Context, c *js.Call) (any, error)
}

// A Type is a bound type: the name of its package, its own, and the
// methods of a value of it.
type Type struct {
	Pkg, Name string
	Methods   []Method
}

var (
	mu    sync.Mutex
	bound []func(any) (Type, bool)
)

// Bind registers the methods of a *T, package pkg's type name: methods
// gives those of a value.
func Bind[T any](pkg, name string, methods func(x *T) []Method) {
	mu.Lock()
	defer mu.Unlock()
	bound = append(bound, func(x any) (Type, bool) {
		p, ok := x.(*T)
		if !ok {
			return Type{}, false
		}
		t := Type{Pkg: pkg, Name: name}
		if p != nil {
			t.Methods = methods(p)
		}
		return t, true
	})
}

// Of is the bound type of x, with x's methods.
func Of(x any) (Type, error) {
	mu.Lock()
	fs := slices.Clip(bound)
	mu.Unlock()
	for _, f := range fs {
		if t, ok := f(x); ok {
			if t.Methods == nil {
				return Type{}, fmt.Errorf("cannot bind a nil %T", x)
			}
			return t, nil
		}
	}
	return Type{}, fmt.Errorf("%T has no bindings: run go generate", x)
}

var outs []func(any) (any, bool)

// Out registers fn as the conversion of the data of a T the app emits
// as an event, for the page.
func Out[T any](fn func(T) any) {
	mu.Lock()
	defer mu.Unlock()
	outs = append(outs, func(x any) (any, bool) {
		t, ok := x.(T)
		if !ok {
			return nil, false
		}
		return fn(t), true
	})
}

// Data is x, an event's data, as Out's conversion of its type has it
// for the page, or x if there is none.
func Data(x any) any {
	mu.Lock()
	fs := slices.Clip(outs)
	mu.Unlock()
	for _, f := range fs {
		if v, ok := f(x); ok {
			return v
		}
	}
	return x
}

// Arg is err, the conversion of argument i's, as the TypeError the page
// gets.
func Arg(i int, err error) error { return js.TypeError("argument %d: %v", i+1, err) }

// Field is err, the conversion of field name's value, as part of its
// object's.
func Field(name string, err error) error { return fmt.Errorf(".%s: %w", name, err) }

func not(v js.Value, what string) error { return fmt.Errorf("%s is not %s", v.Type(), what) }

// Bool is v, a boolean, as a T: false for null and undefined.
func Bool[T ~bool](v js.Value) (T, error) {
	if v.IsNull() {
		return false, nil
	}
	if v.Type() != "boolean" {
		return false, not(v, "a boolean")
	}
	return T(v.Bool()), nil
}

// String is v, a string, as a T: empty for null and undefined.
func String[T ~string](v js.Value) (T, error) {
	if v.IsNull() {
		return "", nil
	}
	if v.Type() != "string" {
		return "", not(v, "a string")
	}
	return T(v.String()), nil
}

// Signed are the signed integer types.
type Signed interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64
}

// Unsigned are the unsigned integer types.
type Unsigned interface {
	~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr
}

// Int is v, a whole number, as a T: 0 for null and undefined.
func Int[T Signed](v js.Value) (T, error) {
	f, err := number(v)
	if err != nil {
		return 0, err
	}
	t := T(f)
	if f != math.Trunc(f) || float64(t) != f {
		return 0, fmt.Errorf("%v is not a %T", f, t)
	}
	return t, nil
}

// Uint is v, a whole number not below 0, as a T: 0 for null and
// undefined.
func Uint[T Unsigned](v js.Value) (T, error) {
	f, err := number(v)
	if err != nil {
		return 0, err
	}
	t := T(f)
	if f < 0 || f != math.Trunc(f) || float64(t) != f {
		return 0, fmt.Errorf("%v is not a %T", f, t)
	}
	return t, nil
}

// Float is v as a T: 0 for null and undefined.
func Float[T ~float32 | ~float64](v js.Value) (T, error) {
	f, err := number(v)
	return T(f), err
}

func number(v js.Value) (float64, error) {
	if v.IsNull() {
		return 0, nil
	}
	if v.Type() != "number" {
		return 0, not(v, "a number")
	}
	return v.Float(), nil
}

// BigInt is v, a bigint or a whole number, as a *big.Int: nil for null
// and undefined.
func BigInt(v js.Value) (*big.Int, error) {
	switch {
	case v.IsNull():
		return nil, nil
	case v.Type() == "number":
		f := v.Float()
		if f != math.Trunc(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("%v is not a whole number", f)
		}
		b, _ := new(big.Float).SetFloat64(f).Int(nil)
		return b, nil
	case v.Type() != "bigint":
		return nil, not(v, "a bigint")
	}
	b, ok := new(big.Int).SetString(v.String(), 10)
	if !ok {
		return nil, fmt.Errorf("%s is not a bigint", v.String())
	}
	return b, nil
}

// Bytes is a copy of the bytes of v, an ArrayBuffer, a typed array or a
// DataView: nil for null and undefined.
func Bytes(v js.Value) ([]byte, error) {
	if v.IsNull() {
		return nil, nil
	}
	b, ok := v.Bytes()
	if !ok {
		return nil, not(v, "an ArrayBuffer or a view of one")
	}
	return b, nil
}

// Time is v, a Date, as a time.Time: the zero time for null and
// undefined.
func Time(v js.Value) (time.Time, error) {
	if v.IsNull() {
		return time.Time{}, nil
	}
	t, ok := v.Time()
	if !ok {
		return time.Time{}, not(v, "a Date")
	}
	return t, nil
}

// Node is v, a node of the document, as a page.Node: the zero Node for
// null and undefined.
func Node(v js.Value) (page.Node, error) {
	if v.IsNull() {
		return page.Node{}, nil
	}
	n, ok := v.Node()
	if !ok {
		return page.Node{}, not(v, "a node")
	}
	return n, nil
}

// Value is v as it is.
func Value(v js.Value) (js.Value, error) { return v, nil }

// Any is a copy of v as data, as js.Value.Data has it.
func Any(v js.Value) (any, error) { return v.Data() }

// Error is v, an Error, as an error with its message: nil for null and
// undefined.
func Error(v js.Value) (error, error) {
	x, err := v.Data()
	if err != nil || x == nil {
		return nil, err
	}
	e, ok := x.(error)
	if !ok {
		return nil, not(v, "an Error")
	}
	return e, nil
}

// Func is v, a function, kept to be called later on the page's
// goroutine: ok is false for null and undefined.
func Func(v js.Value) (fn js.Value, ok bool, err error) {
	if v.IsNull() {
		return js.Value{}, false, nil
	}
	if v.Type() != "function" {
		return js.Value{}, false, not(v, "a function")
	}
	return v.Keep(), true, nil
}

// Object reports whether v is an object, and is an error for v neither
// an object nor null or undefined.
func Object(v js.Value) (bool, error) {
	switch {
	case v.IsNull():
		return false, nil
	case v.Type() != "object" && v.Type() != "function":
		return false, not(v, "an object")
	}
	return true, nil
}

// Slice is v, an array, as a []T of its elements as elem converts them:
// nil for null and undefined.
func Slice[T any](v js.Value, elem func(js.Value) (T, error)) ([]T, error) {
	if v.IsNull() {
		return nil, nil
	}
	if v.Type() != "object" || v.Get("length").Type() != "number" {
		return nil, not(v, "an array")
	}
	out := make([]T, v.Len())
	for i := range out {
		e, err := elem(v.Index(i))
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out[i] = e
	}
	return out, nil
}

// Array sets out's elements to those of v, an array, as elem converts
// them, leaving those v has none for: none for null and undefined.
func Array[T any](v js.Value, out []T, elem func(js.Value) (T, error)) error {
	s, err := Slice(v, elem)
	copy(out, s)
	return err
}

// Map is v, an object, as a map of its own enumerable properties, their
// names as key converts them and their values as elem does: nil for null
// and undefined.
func Map[K comparable, T any](v js.Value, key func(string) (K, error), elem func(js.Value) (T, error)) (map[K]T, error) {
	if ok, err := Object(v); !ok {
		return nil, err
	}
	ks := v.Keys()
	out := make(map[K]T, len(ks))
	for _, k := range ks {
		kk, err := key(k)
		if err != nil {
			return nil, fmt.Errorf("[%q]: %w", k, err)
		}
		e, err := elem(v.Get(k))
		if err != nil {
			return nil, fmt.Errorf("[%q]: %w", k, err)
		}
		out[kk] = e
	}
	return out, nil
}

// Key is a map's key k as a string.
func Key[K ~string](k string) (K, error) { return K(k), nil }

// IntKey is a map's key k as a signed integer.
func IntKey[K Signed](k string) (K, error) {
	n, err := strconv.ParseInt(k, 10, 64)
	if err != nil || int64(K(n)) != n {
		return 0, fmt.Errorf("%q is not a %T", k, K(0))
	}
	return K(n), nil
}

// UintKey is a map's key k as an unsigned integer.
func UintKey[K Unsigned](k string) (K, error) {
	n, err := strconv.ParseUint(k, 10, 64)
	if err != nil || uint64(K(n)) != n {
		return 0, fmt.Errorf("%q is not a %T", k, K(0))
	}
	return K(n), nil
}

// Ptr is v as a *T to a value elem converts it to: nil for null and
// undefined.
func Ptr[T any](v js.Value, elem func(js.Value) (T, error)) (*T, error) {
	if v.IsNull() {
		return nil, nil
	}
	e, err := elem(v)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// List is s's elements as elem converts them, for an array: nil for a
// nil s.
func List[T any](s []T, elem func(T) any) any {
	if s == nil {
		return nil
	}
	out := make([]any, len(s))
	for i, e := range s {
		out[i] = elem(e)
	}
	return out
}

// Record is m's entries, their keys as key converts them and their
// values as elem does, for an object: nil for a nil m.
func Record[K comparable, T any](m map[K]T, key func(K) string, elem func(T) any) any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, e := range m {
		out[key(k)] = elem(e)
	}
	return out
}

// Zero reports whether x is its type's zero value.
func Zero[T comparable](x T) bool {
	var z T
	return x == z
}
