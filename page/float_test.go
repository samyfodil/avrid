package page

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// floatPage is a float- and position-heavy page: n cards, each a floated
// image box with text around it, a cleared footer, a relatively positioned
// badge with an absolutely positioned dot, a z-indexed overlay, an
// overflow-clipped strip and a translucent caption.
func floatPage(n int) []byte {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><style>
.card { position: relative; margin: 8px; border: 1px solid #ccc; padding: 6px }
.pic { float: left; width: 80px; height: 60px; margin: 0 8px 4px 0; background: #9bd }
.side { float: right; width: 25%; background: #eee; padding: 4px }
.foot { clear: both; border-top: 1px solid #ddd }
.badge { position: relative; top: -2px; left: 4px; background: #fd8 }
.dot { position: absolute; right: 4px; top: 4px; width: 8px; height: 8px; background: red; z-index: 2 }
.strip { overflow: hidden; height: 20px; white-space: nowrap }
.cap { opacity: .7; background: #333; color: #fff }
</style>`)
	for i := range n {
		fmt.Fprintf(&b, `<div class=card><div class=pic></div><div class=side>side %d with a few words</div>`+
			`<p>Card %d text flows around the floats on both sides <span class=badge>new</span> and wraps `+
			`over several lines when the card is narrow enough to need it.</p>`+
			`<div class=strip>a clipped strip of text that is much longer than the card is wide, a clipped strip of text</div>`+
			`<div class=cap>caption %d</div><div class=foot>footer</div><span class=dot></span></div>`, i, i, i)
	}
	return []byte(b.String())
}

func BenchmarkRenderFloats(b *testing.B) {
	src := floatPage(200)
	for b.Loop() {
		p, err := Load(src, Options{Width: 800})
		if err != nil {
			b.Fatal(err)
		}
		p.Close()
	}
}

// TestManyFloats keeps pathological float stacks polynomial: thousands of
// floats of varied sizes, in one formatting context and in inline content.
func TestManyFloats(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><body style="width:900px">`)
	for i := range 3000 {
		side := "left"
		if i%3 == 0 {
			side = "right"
		}
		fmt.Fprintf(&b, `<div style="float:%s;width:%dpx;height:%dpx;clear:%s"></div>`, side, 20+i*37%200, 5+i*53%90,
			map[bool]string{true: "left"}[i%97 == 0])
		if i%10 == 0 {
			b.WriteString(`text between the floats <span style="float:left;width:30px;height:10px"></span> more text `)
		}
	}
	b.WriteString(`<div style="overflow:hidden">a formatting context root after them</div><div style="width:900px">`)
	for i := range 2000 {
		// Narrow right floats of varied heights and wide left ones that
		// must walk down past them.
		fmt.Fprintf(&b, `<div style="float:right;width:60px;height:%dpx"></div><div style="float:left;width:%dpx;height:3px"></div>`,
			1+i*29%40, 800+i%90)
	}
	b.WriteString(`</div>`)
	start := time.Now()
	p, err := Load([]byte(b.String()), Options{Width: 1000, MaxHeight: 1 << 14})
	if err != nil {
		t.Fatal(err)
	}
	h := p.Image().Rect.Dy()
	p.Close()
	if h < 2000 {
		t.Errorf("the floats make a canvas only %d px tall", h)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("3000 floats took %v", d)
	}
}
