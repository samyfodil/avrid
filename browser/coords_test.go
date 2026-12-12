package browser

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestEventCoordinates checks the coordinates of the mouse and pointer
// events a click dispatches, and of those scripts make, against what
// Chrome 143 gives when Playwright 1.58 clicks the same button: whole
// for a MouseEvent and a click, floats for the other pointer events, the
// offset from the target's padding edge. Screen coordinates are taken
// less the window's place on the screen, which headless Chrome has at
// 10, 10.
func TestEventCoordinates(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 600}, map[string]string{
		"/click": `<body style="margin:0;height:3000px"><button id=b1 style="margin:10px;margin-top:310.3px">inner</button><script>
window.log = [];
for (const t of ['pointermove','pointerdown','mousemove','mousedown','pointerup','mouseup','click'])
  b1.addEventListener(t, e => log.push([t, e.clientX, e.clientY, e.pageX, e.pageY, e.screenX - screenX, e.offsetX, e.offsetY].join(' ')));
</script>`,
		"/made": `<body style="margin:0;height:3000px"><div id=d style="margin:20.5px;border:3px solid;padding:4px;width:100px;height:50px"></div><span id=s style="border-left:5px solid">inline text</span>`,
	})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/click", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Evaluate(ctx, "() => scrollTo(0, 100.5)", nil); err != nil {
		t.Fatal(err)
	}
	if err := p.Locator("#b1").Click(ctx); err != nil {
		t.Fatal(err)
	}
	const pointer = " 32.81999969482422 219.7899932861328 32.81999969482422 320.7899932861328 32.81999969482422 20.81999969482422 8.493118286132812"
	const mouse = " 32 219 32 320 32 21 8"
	wantLog(t, p, "log", "pointermove"+pointer, "mousemove"+mouse, "pointerdown"+pointer, "mousedown"+mouse,
		"pointerup"+pointer, "mouseup"+mouse, "click"+mouse)

	if _, err := p.Goto(ctx, srv.URL+"/made", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Evaluate(ctx, `() => {
  scrollTo(0, 50);
  const r = window.log = [];
  const e = new MouseEvent('mousedown', { clientX: 30.7, clientY: 40.2, screenX: 5.5, screenY: 6.5 });
  r.push('made ' + [e.clientX, e.clientY, e.pageX, e.pageY, e.screenX, e.screenY, e.offsetX, e.offsetY].join(' '));
  d.addEventListener('mousedown', e => r.push('mousedown ' + [e.clientX, e.clientY, e.pageX, e.pageY, e.screenX, e.screenY, e.offsetX, e.offsetY].join(' ')));
  d.addEventListener('pointerdown', e => r.push('pointerdown ' + [e.clientX, e.clientY, e.pageX, e.pageY, e.screenX, e.screenY, e.offsetX, e.offsetY].join(' ')));
  d.dispatchEvent(e);
  d.dispatchEvent(new PointerEvent('pointerdown', { clientX: 30.7, clientY: 40.2, screenX: 5.5 }));
  s.addEventListener('mousedown', e => r.push('inline ' + [e.offsetX, e.offsetY].join(' ')));
  const sr = s.getBoundingClientRect();
  s.dispatchEvent(new MouseEvent('mousedown', { clientX: sr.left + 10.4, clientY: sr.top + 3.3 }));
  for (const C of [MouseEvent, PointerEvent, WheelEvent, DragEvent]) {
    const e = new C('click', { clientX: 1.7, clientY: -1.2, screenX: 2.5 });
    const f = new C('pointerdown', { clientX: 1.7, clientY: -1.2, screenX: 2.5 });
    r.push(C.name + ' ' + [e.clientX, e.clientY, e.screenX, e.pageX, e.x, e.offsetX].join(',') + ' | ' + [f.clientX, f.clientY, f.screenX, f.pageX, f.x, f.offsetX].join(','));
  }
}`, nil); err != nil {
		t.Fatal(err)
	}
	wantLog(t, p, "log",
		"made 30 40 30 40 5 6 31 40",
		"mousedown 30 40 30 40 5 6 7 67",
		"pointerdown 30.7 40.2 30.7 40.2 5.5 0 7.200000762939453 66.69999694824219",
		"inline 5 3",
		"MouseEvent 1,-2,2,1,1,2 | 1,-2,2,1,1,2",
		"PointerEvent 1,-2,2,1,1,2 | 1.7,-1.2,2.5,1.7,1.7,1.7",
		"WheelEvent 1,-2,2,1,1,2 | 1,-2,2,1,1,2",
		"DragEvent 1,-2,2,1,1,2 | 1,-2,2,1,1,2")
}

// wantLog checks the lines of the page's array global name.
func wantLog(t *testing.T, p *Page, name string, want ...string) {
	t.Helper()
	v, err := p.Evaluate(context.Background(), "() => "+name, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(v, &got); err != nil {
		t.Fatal(err)
	}
	if g, w := strings.Join(got, "\n"), strings.Join(want, "\n"); g != w {
		t.Errorf("%s:\n%s\nwant:\n%s", name, g, w)
	}
}

// TestScrollWhileParsingChrome scrolls the viewport from a script the
// parser runs, before the page has been rendered, and checks scrollY
// then, at the load event and after against Chrome 143: the page is laid
// out for the scroll, which is not clamped to nothing.
func TestScrollWhileParsingChrome(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 330, Height: 150}, map[string]string{
		"/": `<!doctype html><body style="margin:0"><div style="height:1000px"></div><p>text</p><div style="height:1000px"></div>
<script>var log = [scrollY]; scrollTo(0, 950); log.push(scrollY); addEventListener('load', () => log.push('load ' + scrollY));</script>`,
	})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	if got, want := evalString(t, p, "() => log.join(', ') + ' | ' + scrollY", nil), "0, 950, load 950 | 950"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestLayerXYChrome clicks boxes in and out of others that make paint
// layers, scrolled and not, and checks each click's layerX and layerY,
// with its other coordinates, against testdata/layerxy/layer.want, what
// Chrome 143 gives Playwright 1.58 clicking the same points
// (zz_loc/layerxy/rec.mjs).
func TestLayerXYChrome(t *testing.T) {
	ctx := context.Background()
	src, err := os.ReadFile("testdata/layerxy/page.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/layerxy/layer.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": string(src)})
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, scroll := range []int{0, 37} {
		for i := range 23 {
			v, err := p.Evaluate(ctx, `([i, s]) => { document.getElementById('c4').scrollTop = 17; scrollTo(0, 0); let r = document.getElementById('t' + i).getBoundingClientRect(); scrollTo(0, Math.max(0, r.top - 100 + s)); r = document.getElementById('t' + i).getBoundingClientRect(); return [r.left, r.top, r.width, r.height]; }`, []int{i, scroll})
			if err != nil {
				t.Fatal(err)
			}
			var r [4]float64
			if err := json.Unmarshal(v, &r); err != nil {
				t.Fatal(err)
			}
			if err := p.Mouse().Click(ctx, r[0]+min(r[2], 40)/2+0.3, r[1]+r[3]/2+0.6); err != nil {
				t.Fatal(err)
			}
		}
	}
	got := evalString(t, p, `() => zz.join('\n')`, nil)
	g, w := strings.Split(got, "\n"), strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	for i := range max(len(g), len(w)) {
		var a, b string
		if i < len(g) {
			a = g[i]
		}
		if i < len(w) {
			b = w[i]
		}
		if a != b {
			t.Errorf("click %d: got %q, want %q", i+1, a, b)
		}
	}
}
