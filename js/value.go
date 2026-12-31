package js

import (
	"bytes"
	"errors"
	"math"
	"time"

	"github.com/samyfodil/avrid/page"
	wjs "github.com/samyfodil/warp/js"
)

// A Value is a value of the page's scripts, as a Func's call has it. It
// is used on the page's goroutine, during that call, or later if kept
// (Keep): once its window has closed it is undefined, and Call and Set
// on it fail.
type Value struct {
	r *Runtime
	v wjs.Value
}

// errClosed is the error of a call on a value of a window that has
// closed, as Go may keep one past its window.
var errClosed = errors.New("js: the value's window has closed")

// val is v as warp has it, undefined once its window has closed and
// released its memory.
func (v Value) val() wjs.Value {
	if v.r == nil || v.r.closed.Load() {
		return wjs.Value{}
	}
	return v.v
}

// IsUndefined reports whether v is undefined.
func (v Value) IsUndefined() bool { return v.val().IsUndefined() }

// IsNull reports whether v is null or undefined.
func (v Value) IsNull() bool { return v.val().IsNullish() }

// Type is typeof v.
func (v Value) Type() string {
	if v.r == nil {
		return "undefined"
	}
	return v.val().TypeOf()
}

// Bool is whether v is truthy.
func (v Value) Bool() bool { return v.r != nil && v.val().ToBoolean() }

// Float is v as a number, NaN if it is none.
func (v Value) Float() float64 {
	if v.r == nil {
		return math.NaN()
	}
	f, err := v.val().ToNumber()
	if err != nil {
		return math.NaN()
	}
	return f
}

// Int is v as a number, truncated: 0 for NaN, the nearest int for one
// past the range.
func (v Value) Int() int {
	f := v.Float()
	switch {
	case math.IsNaN(f):
		return 0
	case f >= math.MaxInt:
		return math.MaxInt
	case f <= math.MinInt:
		return math.MinInt
	}
	return int(f)
}

// String is v as a string, as String(v) has it.
func (v Value) String() string {
	if v.r == nil {
		return "undefined"
	}
	return v.val().String()
}

// Get is property key of v, undefined if v has none or is no object.
func (v Value) Get(key string) Value {
	if !v.val().IsObject() {
		return Value{r: v.r}
	}
	x, err := v.val().Get(key)
	if err != nil {
		return Value{r: v.r}
	}
	return Value{r: v.r, v: x}
}

// Set sets property key of object v to x, converted as Call.Value has it.
func (v Value) Set(key string, x any) error {
	if v.r != nil && v.r.closed.Load() {
		return errClosed
	}
	if !v.val().IsObject() {
		return errors.New("js: Set on a " + v.Type())
	}
	xv, err := v.r.toJS(x, 0)
	if err != nil {
		return err
	}
	return v.val().SetValue(key, xv)
}

// Index is element i of v, undefined if it has none.
func (v Value) Index(i int) Value {
	if !v.val().IsObject() {
		return Value{r: v.r}
	}
	x, err := v.val().GetIndex(int64(i))
	if err != nil {
		return Value{r: v.r}
	}
	return Value{r: v.r, v: x}
}

// Len is v's length, 0 if it has none.
func (v Value) Len() int {
	if !v.val().IsObject() {
		return 0
	}
	n, err := v.val().Length()
	if err != nil {
		return 0
	}
	return int(n)
}

// Keys are the names of v's own enumerable properties.
func (v Value) Keys() []string {
	if !v.val().IsObject() {
		return nil
	}
	ks, err := v.val().Keys()
	if err != nil {
		return nil
	}
	return ks
}

// Call calls function v with args, converted as Call.Value has them. Its
// error is what the function threw.
func (v Value) Call(args ...any) (Value, error) {
	if v.r != nil && v.r.closed.Load() {
		return Value{r: v.r}, errClosed
	}
	if !v.val().IsFunction() {
		return Value{r: v.r}, errors.New("js: Call on a " + v.Type())
	}
	vs := make([]wjs.Value, len(args))
	for i, a := range args {
		x, err := v.r.toJS(a, 0)
		if err != nil {
			return Value{r: v.r}, err
		}
		vs[i] = x
	}
	x, err := v.val().Call(wjs.Value{}, vs...)
	return Value{r: v.r, v: x}, err
}

// Node is the node v is, if it is one.
func (v Value) Node() (page.Node, bool) {
	if !v.val().IsObject() {
		return page.Node{}, false
	}
	return v.r.Node(v.val())
}

// Bytes is a copy of the bytes of ArrayBuffer or typed array v, if it is
// one.
func (v Value) Bytes() ([]byte, bool) {
	if !v.val().IsObject() {
		return nil, false
	}
	b, ok := v.r.vm.Bytes(v.val())
	return bytes.Clone(b), ok
}

// Time is the time of Date v, if it is one.
func (v Value) Time() (time.Time, bool) {
	if !v.val().IsObject() {
		return time.Time{}, false
	}
	x, err := v.Data()
	t, ok := x.(time.Time)
	return t, ok && err == nil
}

// Data is a copy of v as data, structured cloned as postMessage clones
// it: nil, a bool, float64, string or *big.Int, a time.Time for a Date,
// an error for an Error, a string for a RegExp, a []byte for an
// ArrayBuffer, DataView or Uint8Array, a slice of another typed array's
// element type, []any for an array or Set, map[any]any for a Map, and
// map[string]any for another object. Its error is a DataCloneError for
// what cannot be cloned, a function or a node, or for an object that holds
// itself.
func (v Value) Data() (any, error) {
	if v.r == nil || v.r.closed.Load() {
		return nil, nil
	}
	return v.r.data(v.val())
}

// Keep is v, kept for use after the call that gave it, on the page's
// goroutine, until Go drops it.
func (v Value) Keep() Value {
	if v.r == nil {
		return v
	}
	return Value{r: v.r, v: v.val().Keep()}
}
