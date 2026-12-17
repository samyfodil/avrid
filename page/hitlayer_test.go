package page

import (
	"fmt"
	"strings"
	"testing"
)

// TestHitInEmptyLayerChrome finds the element at points over boxes in a
// layer, for opacity, a blend mode, isolation or a rounded clip, that
// draws nothing, by ElementAt and as the mouse's target, against Chrome
// 143's elementFromPoint and mousemove targets: Blink hit-tests the boxes
// laid out there, whatever paints.
func TestHitInEmptyLayerChrome(t *testing.T) {
	const head = `<!DOCTYPE html><style>body{margin:0} div{height:40px;width:100px}</style>`
	for i, c := range []struct{ src, want string }{
		{`<div id=a><div id=b style="opacity:.5"><div id=c style="height:20px"></div></div></div>`, "c b body html c c b"},
		{`<div id=a><div id=b style="opacity:.5;position:relative"><div id=c style="height:20px"></div></div></div>`, "c b body html c c b"},
		{`<div id=a><div id=b style="position:absolute;top:0"><div id=c style="height:20px;opacity:.5"></div></div></div>`, "c b body html c c b"},
		{`<div id=a><div id=b style="mix-blend-mode:multiply"><div id=c style="height:20px"></div></div></div>`, "c b body html c c b"},
		{`<div id=a><div id=b style="opacity:.5;border-radius:5px;overflow:hidden"><div id=c style="height:20px"></div></div></div>`, "c b body html c c b"},
		{`<div id=a><div id=b style="isolation:isolate;position:relative"><div id=c style="height:20px;mix-blend-mode:screen"></div></div></div>`, "c b body html c c b"},
		{`<div id=a><div id=b style="opacity:.5"><div id=c style="height:20px;transform:rotate(10deg)"></div></div></div>`, "c b body html c c c"},
		{`<div id=a><div id=b style="opacity:.5"><div id=c style="height:20px;opacity:.5"><span id=d>x</span></div></div></div>`, "c b body html d c b"},
		{`<div id=a style="opacity:.3"><div id=b style="opacity:.5"><div id=c style="height:20px"></div></div></div>`, "c b body html c c b"},
		{`<div id=a style="opacity:.5;background:#eee"><div id=b style="opacity:.5"><div id=c style="height:20px"></div></div></div>`, "c b body html c c b"},
	} {
		p, err := Open([]byte(head+c.src), Options{Width: 800, Height: 600})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		var target Node
		p.Document().AddEventListener("mousemove", func(e *Event) { target = e.Target }, ListenerOptions{})
		name := func(n Node) string {
			if id := n.ID(); id != "" {
				return id
			}
			return n.LocalName()
		}
		var got []string
		for _, pt := range [][2]float64{{50, 10}, {50, 30}, {150, 10}, {50, 100}, {4, 1}, {97, 18}, {95, 25}} {
			at := name(p.ElementAt(pt[0], pt[1]))
			p.MouseMove(799, 599, Mods{})
			p.MouseMove(pt[0], pt[1], Mods{})
			if m := name(target); m != at {
				at += "/" + m
			}
			got = append(got, at)
		}
		if g := strings.Join(got, " "); g != c.want {
			t.Errorf("%d: %s", i, fmt.Sprintf("%q, Chrome %q", g, c.want))
		}
		p.Close()
	}
}
