package page

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/samyfodil/avrid/layout"
)

const sizesPage = `<!doctype html><style>
body{margin:0;font:14px sans-serif}
.row{display:flex;gap:4px}
.col{display:flex;flex-direction:column}
.grid{display:grid;grid-template-columns:auto 1fr auto}
.ib{display:inline-block;border:1px solid}
.big{font-size:22px}
.wide{padding:0 9px}
.gone{display:none}
.fl{float:left;width:30px;height:20px;background:teal}
.bfc{overflow:hidden;background:#eee}
li.in{list-style-position:inside}
table{border-collapse:collapse}td{border:1px solid}
</style><body>
<div class=row id=r0><div id=a0>alpha</div><div class=col id=c0><span id=s0>one</span><span>two words</span></div><div id=a1 class=ib>beta gamma</div></div>
<div class=grid id=g0><div id=g1>left</div><div>middle text here</div><div id=g2>right</div></div>
<div class=row><div class=fl></div><div class=bfc id=b0>beside the float</div></div>
<div class=row><ol id=o0 class=col><li class=in>first</li><li class=in>second</li></ol><div id=e0 class=row><i style="display:block"><b style="display:block;padding:1em 0 0 1em;background:red"></b></i></div></div>
<div class=row id=r1><table><tr><td id=t0>cell</td><td>more</td></tr></table><div class=col><b id=w0>w</b><div id=d0 class=gone>hidden</div></div></div>
<div class=row><div id=h0 style="height:20px"><span id=h1 style="display:inline-block;height:100%;background:navy"><svg viewBox="0 0 2 1" style="height:100%;display:block"></svg></span></div></div>
<div class=row id=r2><span class=ib id=i0>x</span><span class=ib>yy</span></div>
</body>`

func TestKeptSizes(t *testing.T) {
	layout.CheckSizes = true
	defer func() { layout.CheckSizes = false }()
	opt := Options{Width: goldenWidth}
	p, err := Open([]byte(sizesPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	q, err := Open([]byte(sizesPage), opt)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	q.full = true
	p.Image()
	q.Image()
	ids := []string{"a0", "a1", "c0", "s0", "g1", "g2", "b0", "t0", "w0", "d0", "i0", "r2"}
	r := rand.New(rand.NewPCG(3, 11))
	const steps = 300
	for step := range steps {
		var log []string
		for range 1 + r.IntN(3) {
			k, id := r.IntN(9), ids[r.IntN(len(ids))]
			log = append(log, fmt.Sprint(k, id))
			for _, x := range []*Page{p, q} {
				el := x.ElementByID(id)
				switch k {
				case 0:
					el.SetText(fmt.Sprint("t", step%7, " ", step%3))
				case 1:
					el.SetClass("big", step%2 == 0)
				case 2:
					el.SetClass("wide", step%3 == 0)
				case 3:
					el.SetClass("gone", step%2 == 1)
				case 4:
					s, err := x.CreateElement("li")
					if err != nil {
						t.Fatal(err)
					}
					s.SetText(fmt.Sprint("item ", step))
					s.SetClass("in", true)
					o := x.ElementByID("o0")
					o.InsertBefore(s, o.FirstChild())
				case 5:
					s, err := x.CreateElement("span")
					if err != nil {
						t.Fatal(err)
					}
					s.SetText(fmt.Sprint("s", step))
					el.AppendChild(s)
				case 6:
					if c := el.LastChild(); c.node() {
						el.RemoveChild(c)
					}
				case 7:
					el.SetAttr("style", fmt.Sprintf("width:%dpx", 20+step%5*10))
				case 8:
					x.ElementByID("o0").SetAttr("start", fmt.Sprint(step%12*9))
				}
			}
		}
		if step%10 == 5 {
			// Only the styles of #e0's descendants change with it.
			p.ElementByID("e0").SetClass("big", step%20 == 5)
			q.ElementByID("e0").SetClass("big", step%20 == 5)
		}
		if step%7 == 3 {
			// Only the height #h1's percentages resolve against changes.
			p.ElementByID("h0").SetAttr("style", fmt.Sprintf("height:%dpx", 20+step%14))
			q.ElementByID("h0").SetAttr("style", fmt.Sprintf("height:%dpx", 20+step%14))
		}
		if step%2 == 0 {
			_, _, _, pw, ph := p.ElementByID("r2").Offset()
			_, _, _, qw, qh := q.ElementByID("r2").Offset()
			if pw != qw || ph != qh {
				t.Fatalf("step %d (%v): forced layout sizes #r2 %vx%v, from scratch %vx%v", step, log, pw, ph, qw, qh)
			}
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if err := q.Render(); err != nil {
			t.Fatal(err)
		}
		if got, want := p.Image(), q.Image(); got.Rect != want.Rect || !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("step %d (%v): paints otherwise than from scratch", step, log)
		}
	}
}
