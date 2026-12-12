package glue

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/samyfodil/avrid/js"
)

type counter struct{ n int }

type unbound struct{}

type level int

func TestOf(t *testing.T) {
	Bind("glue", "counter", func(x *counter) []Method {
		return []Method{{Name: "Next", Func: func(context.Context, *js.Call) (any, error) {
			x.n++
			return x.n, nil
		}}}
	})
	c := &counter{n: 41}
	ty, err := Of(c)
	if err != nil || ty.Pkg != "glue" || ty.Name != "counter" || len(ty.Methods) != 1 {
		t.Fatalf("Of: %+v, %v", ty, err)
	}
	if n, err := ty.Methods[0].Func(context.Background(), nil); n != 42 || err != nil {
		t.Errorf("Next: %v, %v, want 42 from the value bound", n, err)
	}
	for _, c := range []struct {
		x    any
		want string
	}{
		{(*counter)(nil), "cannot bind a nil *glue.counter"},
		{&unbound{}, "*glue.unbound has no bindings: run go generate"},
	} {
		if _, err := Of(c.x); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Of(%T): %v, want %q", c.x, err, c.want)
		}
	}
}

func TestData(t *testing.T) {
	Out(func(l level) any { return fmt.Sprintf("level %d", l) })
	if got := Data(level(3)); got != "level 3" {
		t.Errorf("Data(level(3)) = %v", got)
	}
	if got := Data(3); got != 3 {
		t.Errorf("Data(3) = %v, want it as it is", got)
	}
}
