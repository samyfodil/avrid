package page

import "testing"

// TestGridItemPercentages checks against Chrome's pixels that the calc()
// widths and the percentage margins and padding of grid items are of their
// grid areas, not of the grid.
func TestGridItemPercentages(t *testing.T) {
	const src = `<!doctype html><style>body{margin:0;background:#fff}
.g{display:grid;grid-template-columns:repeat(3,100px);width:300px}
.g>div{height:20px;background:#36c;border-right:2px solid #c33}
i{display:block;height:10px;background:#3a3}
</style>
<div class=g><div style="width:calc(100% + 1px)"></div><div style="width:calc(50% + 10px)"></div><div style="width:25%"></div></div>
<div class=g><div style="margin-left:10%"></div><div style="padding-left:20%"><i></i></div><div style="grid-column:span 2;width:calc(100% - 30px);margin-left:5%"></div></div>
<div class=g style="grid-template-columns:50px 1fr"><div style="padding:10%"><i></i></div><div style="width:calc(100% - 10%)"></div></div>`
	p, err := Load([]byte(src), Options{Width: 300, MinHeight: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chromeBands(t, p, 100, 0xde83ad829f89c36d)
}
