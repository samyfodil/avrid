package page

import (
	"fmt"
	"strings"
	"testing"
)

// TestSVGStrokeMemory draws 40 thin strokes across a 1280×800 SVG, a box
// each covers little of, and checks that the page's memory is bounded by
// what they cover: kept as large as its box, each would take 2 MB. Each
// page asks for memory of a size of its own, which no page before it
// left resident in the pool.
func TestSVGStrokeMemory(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!doctype html><body style="margin:0"><svg width="1280" height="800">`)
	for i := range 40 {
		fmt.Fprintf(&b, `<path d="M%d 10 L%d 790" stroke="hsl(%d 60%% 40%%)" stroke-width="1.3" fill="none"/>`, 10+i*13, 1270-i*29, i*17)
	}
	b.WriteString(`</svg>`)
	for k, live := range []bool{false, true} {
		open := Load
		if live {
			open = Open
		}
		p, err := open([]byte(b.String()), Options{Width: 1280, Height: 800, MaxMemory: 3<<28 + k<<20})
		if err != nil {
			t.Fatal(err)
		}
		p.Image()
		if p.Stats.PageBytes > 24<<20 {
			t.Errorf("live %v: %d MiB of page memory", live, p.Stats.PageBytes>>20)
		}
		p.Close()
	}
}
