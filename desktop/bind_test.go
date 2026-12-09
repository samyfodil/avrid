package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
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
		{&chanArg{}, "chan int cannot be carried as JSON"},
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

func TestCall(t *testing.T) {
	bs, ms, err := bindAll([]any{&Calc{base: 10}})
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 1 || bs[0].pkg != "desktop" || bs[0].typ != "Calc" || len(bs[0].methods) != 4 {
		t.Fatalf("bound %+v", bs)
	}
	ctx := context.WithValue(context.Background(), appKey{}, &App{})
	raw := func(s ...string) []json.RawMessage {
		var r []json.RawMessage
		for _, a := range s {
			r = append(r, json.RawMessage(a))
		}
		return r
	}
	for _, c := range []struct {
		method string
		args   []json.RawMessage
		want   string
		err    string
	}{
		{"desktop.Calc.Add", raw("1", "2"), "13", ""},
		{"desktop.Calc.Div", raw("1", "4"), "0.25", ""},
		{"desktop.Calc.Div", raw("1", "0"), "", "division by zero"},
		{"desktop.Calc.Sum", raw("[1,2,3]"), `{"total":6,"terms":[1,2,3],"note":null}`, ""},
		{"desktop.Calc.Crash", nil, "", "desktop.Calc.Crash panicked: boom"},
		{"desktop.Calc.Add", raw("1"), "", "takes 2 arguments, not 1"},
		{"desktop.Calc.Add", raw(`"x"`, "2"), "", "argument 1"},
	} {
		v, err := ms[c.method].call(ctx, c.args)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s%s: got error %v, want %q", c.method, c.args, err, c.err)
			}
			continue
		}
		got, merr := json.Marshal(v)
		if err != nil || merr != nil || string(got) != c.want {
			t.Errorf("%s%s: got %s, %v, want %s", c.method, c.args, got, err, c.want)
		}
	}
}
