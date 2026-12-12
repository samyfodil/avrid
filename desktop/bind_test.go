package desktop

//go:generate go run ./cmd/avrid-desktop generate -test -o ""

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/desktop/glue"
	"github.com/samyfodil/avrid/desktop/internal/gen"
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

type Base struct {
	ID      int    `json:"id"`
	Created string `json:"created"`
}

type Color string

type Person struct {
	Base
	Name    string             `json:"name"`
	Nick    string             `json:"nick,omitempty"`
	Age     int                `json:",string"`
	Color   Color              `json:"color"`
	Friends []*Person          `json:"friends"`
	Tags    map[string]bool    `json:"tags"`
	ByYear  map[int][]string   `json:"byYear"`
	Avatar  []byte             `json:"avatar"`
	Born    time.Time          `json:"born"`
	Extra   json.RawMessage    `json:"extra"`
	Any     any                `json:"any"`
	Point   struct{ X, Y int } `json:"point"`
	Created int                `json:"created"`
	private int
	Skipped int `json:"-"`
	Dash    int `json:"-,"`
	Spaced  int `json:"with space"`
}

// Folks is bound for TestBridge to check the fields of a Person the page
// gets.
type Folks struct{}

func (Folks) One() Person { return Person{Name: "n"} }

// Some answers with n folks, as Go settles the promise of them it gives
// the page.
func (Folks) Some(c *js.Call, n int) js.Promise[[]Person] {
	p := js.NewPromise[[]Person](c)
	var ps []Person
	for i := range n {
		ps = append(ps, Person{Name: fmt.Sprint("n", i)})
	}
	p.Resolve(ps)
	return p
}

// TestGlue checks that desktop_gen_test.go is what go generate writes for
// the tests' bound values.
func TestGlue(t *testing.T) {
	g, err := gen.Generate(gen.Options{Tests: true})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(g.GoFile); err != nil || string(got) != string(g.Go) {
		t.Error("desktop_gen_test.go is not what go generate writes: run it")
	}
}

// TestClash checks that a bound type where a package of another is in
// the page is refused.
func TestClash(t *testing.T) {
	ok := []glue.Type{{Name: "Calc"}, {Path: "store", Name: "Calc"}, {Path: "store/deep", Name: "Calc"}}
	if err := clash(ok); err != nil {
		t.Errorf("%v", err)
	}
	for _, bound := range [][]glue.Type{
		{{Name: "store"}, {Path: "store", Name: "Calc"}},
		{{Path: "a", Name: "b"}, {Path: "a/b/c", Name: "Calc"}},
	} {
		if err := clash(bound); err == nil || !strings.Contains(err.Error(), "is both a bound type and a package of") {
			t.Errorf("%v: got %v", bound, err)
		}
	}
}

func TestBindTwice(t *testing.T) {
	if _, err := New(Options{Assets: frontend, Bind: []any{&Calc{}, &Calc{}}}); err == nil || !strings.Contains(err.Error(), "bound twice") {
		t.Errorf("binding a type twice: got %v", err)
	}
	if _, err := New(Options{Assets: frontend, Bind: []any{(*Calc)(nil)}}); err == nil || !strings.Contains(err.Error(), "nil *desktop.Calc") {
		t.Errorf("binding a nil *Calc: got %v", err)
	}
}
