package page

import (
	"strconv"
	"testing"

	cssomx "github.com/samyfodil/avrid/cssom"
)

// BenchmarkStyleSet expands declarations a script sets on an element's
// style, as el.style.prop = value does, each checked as CSS.supports
// would.
func BenchmarkStyleSet(b *testing.B) {
	p, err := Open([]byte(`<p>x`), Options{Width: 100, Height: 100})
	if err != nil {
		b.Fatal(err)
	}
	defer p.Close()
	sets := [][2]string{{"transform", "translateX(12px)"}, {"color", "rgb(10, 20, 30)"}, {"margin", "4px 8px"},
		{"opacity", "0.5"}, {"width", "calc(100% - 20px)"}, {"background-color", "#eef"}}
	for b.Loop() {
		for _, s := range sets {
			if _, ok := cssomx.Expand(s[0], s[1], false, p.SupportsDecl); !ok {
				b.Fatal(s)
			}
		}
	}
}

// BenchmarkStyleSetAnimated expands values an animation sets, a new one
// each time.
func BenchmarkStyleSetAnimated(b *testing.B) {
	p, err := Open([]byte(`<p>x`), Options{Width: 100, Height: 100})
	if err != nil {
		b.Fatal(err)
	}
	defer p.Close()
	vs := make([]string, 4096)
	for i := range vs {
		vs[i] = "translate(" + strconv.FormatFloat(float64(i)*0.37, 'f', -1, 64) + "px, " + strconv.Itoa(i%97) + "px) rotate(" + strconv.Itoa(i) + "deg)"
	}
	i := 0
	for b.Loop() {
		if _, ok := cssomx.Expand("transform", vs[i%len(vs)], false, p.SupportsDecl); !ok {
			b.Fatal(vs[i%len(vs)])
		}
		i++
	}
}
