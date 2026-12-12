package desktop

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/js"
)

type Calc struct{ base int }

type Sum struct {
	Total int      `json:"total"`
	Terms []int    `json:"terms,omitempty"`
	Note  *string  `json:"note"`
	Inner struct{} `json:"-"`
}

func (c *Calc) Add(a, b int) int { return c.base + a + b }
func (c *Calc) Div(a, b float64) (float64, error) {
	if b == 0 {
		return 0, errors.New("division by zero")
	}
	return a / b, nil
}
func (c *Calc) Sum(ctx context.Context, terms []int) (*Sum, error) {
	if FromContext(ctx) == nil {
		return nil, errors.New("no app in the context")
	}
	s := &Sum{Terms: terms}
	for _, t := range terms {
		s.Total += t
	}
	return s, nil
}
func (c *Calc) Crash() { panic("boom") }

type variadic struct{}

func (variadic) Join(s ...string) string { return strings.Join(s, "") }

type chanArg struct{}

func (chanArg) Send(c chan int) {}

type twoResults struct{}

func (twoResults) Pair() (int, int) { return 1, 2 }

type unexportedOnly struct{}

func (unexportedOnly) hidden() {}

func TestBindErrors(t *testing.T) {
	for _, c := range []struct {
		obj  any
		want string
	}{
		{Calc{}, "not a non-nil pointer"},
		{(*Calc)(nil), "not a non-nil pointer"},
		{&variadic{}, "variadic"},
		{&chanArg{}, "a script cannot have a chan int"},
		{&twoResults{}, "at most a value and an error"},
		{&unexportedOnly{}, "no exported methods"},
		{new(map[string]int), "not a pointer to a named"},
	} {
		_, _, err := bindAll([]any{c.obj})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%T: got %v, want an error with %q", c.obj, err, c.want)
		}
	}
	if _, _, err := bindAll([]any{&Calc{}, &Calc{}}); err == nil || !strings.Contains(err.Error(), "bound twice") {
		t.Errorf("binding a type twice: got %v", err)
	}
}

// TestCall checks a bound method as the binding the page calls: with the
// app's context and the arguments as their types have them, refusing
// documents that are not the app's.
func TestCall(t *testing.T) {
	bs, ms, err := bindAll([]any{&Calc{base: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 || bs[0].pkg != "desktop" || bs[0].typ != "Calc" || len(bs[0].methods) != 4 {
		t.Fatalf("bound %+v", bs)
	}
	a := &App{ctx: context.WithValue(context.Background(), appKey{}, &App{})}
	call := func(origin, method string, args ...any) (any, error) {
		in := []reflect.Value{reflect.ValueOf(&js.Call{Origin: origin})}
		for _, x := range args {
			in = append(in, reflect.ValueOf(x))
		}
		outs := reflect.ValueOf(ms[method].binding(a)).Call(in)
		var v any
		if len(outs) == 2 {
			v = outs[0].Interface()
		}
		err, _ := outs[len(outs)-1].Interface().(error)
		return v, err
	}
	for _, c := range []struct {
		origin, method string
		args           []any
		want, err      string
	}{
		{Origin, "desktop.Calc.Add", []any{1, 2}, "13", ""},
		{Origin, "desktop.Calc.Div", []any{1.0, 4.0}, "0.25", ""},
		{Origin, "desktop.Calc.Div", []any{1.0, 0.0}, "", "division by zero"},
		{Origin, "desktop.Calc.Sum", []any{[]int{1, 2, 3}}, "&{6 [1 2 3] <nil> {}}", ""},
		{"https://example.com", "desktop.Calc.Add", []any{1, 2}, "", "desktop: https://example.com is not the app's"},
	} {
		v, err := call(c.origin, c.method, c.args...)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%s%v from %s: got error %v, want %q", c.method, c.args, c.origin, err, c.err)
			}
			continue
		}
		if got := fmt.Sprint(v); err != nil || got != c.want {
			t.Errorf("%s%v: got %s, %v, want %s", c.method, c.args, got, err, c.want)
		}
	}
	func() {
		defer func() {
			if p := recover(); p != "boom" {
				t.Errorf("Crash panicked with %v, want boom, for the page to throw", p)
			}
		}()
		call(Origin, "desktop.Calc.Crash")
	}()
}
