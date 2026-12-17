package page

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// hoverPage has rules whose subjects' styles hover and active change
// through descendant, child and sibling combinators, :has(), :is(),
// :where(), :not(), nth-child, @scope, and shadow trees' :host() and
// ::slotted(), one in another, of elements drawn and not.
const hoverPage = `<!DOCTYPE html><style>
body{margin:0}
div{position:absolute;top:10px;width:50px;height:40px}
#a,#b,#c,#d,#e,#f{top:0;height:60px;width:300px}
#a,#c,#e{left:0;width:200px} #b,#d,#f{left:220px} #c,#d{top:80px} #e,#f{top:160px}
#a1,#c1,#e1{left:10px} #a2,#c2,#e2{left:70px} #c3,#e3{left:130px}
#a3,#c5{left:5px;top:5px;width:20px;height:20px}
#b1,#d1,#f1{left:0} #b2,#d2,#f2{left:60px} #b3,#d3,#f3{left:120px} #b4,#f4{left:180px}
#g{left:0;top:240px;width:300px;height:80px} #g1{left:150px;width:80px;height:60px}
.menu:hover .item{color:rgb(1,0,0)}
.menu:hover>.item{background-color:rgb(2,0,0)}
.item:hover{flex-grow:1}
.menu:active .deep{z-index:3}
.item:active{text-indent:4px}
#b1:hover+div{color:rgb(3,0,0)}
#b1:hover~div{background-color:rgb(4,0,0)}
#b div:hover+div+div{order:2}
#b:hover>div:last-child{flex-grow:2}
#c:has(.t:hover){background-color:rgb(5,0,0)}
#c:has(>.t:active) .u{color:rgb(6,0,0)}
#c>div:has(+div:hover){order:3}
#c .t:has(:hover){z-index:4}
:is(#d1,#d2):hover{color:rgb(7,0,0)}
:where(#d):hover>:is(div){background-color:rgb(8,0,0)}
#d :is(:hover)+div{text-indent:5px}
#e>:not(:hover){color:rgb(9,0,0)}
#e:not(:hover){background-color:rgb(10,0,0)}
#e :not(#e2):hover{flex-grow:3}
#f>div:nth-child(2n):hover{color:rgb(11,0,0)}
#f:hover>div:nth-child(3){background-color:rgb(12,0,0)}
#f>div:hover~:nth-last-child(1){order:4}
#g:hover{z-index:5}
#g .lit:hover{text-indent:6px}
#h{left:320px;top:240px;width:100px;height:60px} .sub{display:none}
.hx:hover>.sub{display:block} .hx:hover #h1{color:rgb(16,0,0)} .hx:hover #h2{background-color:rgb(17,0,0)}
#k{left:540px;top:0;width:250px;height:200px} #m{left:0;top:340px;width:300px;height:60px} #m1{left:10px} #m2{left:70px} #m3{left:130px}
@scope (#m:hover) { .ms{color:rgb(20,0,0)} }
#m:not(:has(:hover)){background-color:rgb(21,0,0)}
#m>:nth-child(1 of :hover){order:7}
</style><body><div id=a class=menu><div id=a1 class=item></div><div id=a2 class=item><div id=a3 class="item deep"></div></div></div><div id=b><div id=b1></div><div id=b2></div><div id=b3></div><div id=b4></div></div><div id=c><div id=c1 class=t></div><div id=c2 class=u></div><div id=c3 class=t><div id=c5></div></div></div><div id=d><div id=d1></div><div id=d2></div><div id=d3></div></div><div id=e><div id=e1></div><div id=e2></div><div id=e3></div></div><div id=f><div id=f1></div><div id=f2></div><div id=f3></div><div id=f4></div></div><div id=g><template shadowrootmode=open><style>#in{position:absolute;left:10px;top:10px;width:80px;height:60px}
:host(:hover){color:rgb(13,0,0)}
:host(:hover) #in{background-color:rgb(14,0,0)}
::slotted(:hover){background-color:rgb(15,0,0)}
:host(:active) #in{order:5}
#in:hover{flex-grow:4}</style><div id=in></div><slot></slot></template><div id=g1 class=lit></div></div><div id=h class=hx><div class=sub><div id=h1></div></div><div style=display:none><div id=h2></div></div></div><div id=k><template shadowrootmode=open><style>div{position:absolute;top:10px;left:10px;width:200px;height:150px} #k3{left:60px;width:100px;height:100px} :host(:hover) #k2{color:rgb(18,0,0)} #k2:hover>#k3{background-color:rgb(19,0,0)}</style><div id=k2><template shadowrootmode=open><style>:host(:hover){text-indent:7px} ::slotted(:hover){order:6} #k4{position:absolute;left:0;top:0;width:40px;height:40px} #k4:hover{flex-grow:5}</style><div id=k4></div><slot></slot></template><div id=k3></div></div></template></div><div id=m><div id=m1></div><div id=m2 class=ms></div><div id=m3 class=ms></div></div></body>`

// hoverSteps are mouse moves, some with the button held, presses and
// releases at points of hoverPage, each with the computed styles Chrome
// 143 gives its elements then, those of color, background-color,
// flex-grow, z-index, text-indent and order that are not the initial
// ones (zz_loc/rec_hover.mjs records them).
var hoverSteps = []struct {
	op   string
	x, y float64
	want string
}{
	{"move", 700, 500, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 35, 30, "a1:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0),flex-grow=1 a2:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0) a3:color=rgb(1, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 110, 45, "a1:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0) a2:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0),flex-grow=1 a3:color=rgb(1, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 80, 20, "a1:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0) a2:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0),flex-grow=1 a3:color=rgb(1, 0, 0),flex-grow=1 e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"down", 80, 20, "a1:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0) a2:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0),flex-grow=1,text-indent=4px a3:color=rgb(1, 0, 0),flex-grow=1,z-index=3,text-indent=4px e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"up", 80, 20, "a1:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0) a2:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0),flex-grow=1 a3:color=rgb(1, 0, 0),flex-grow=1 e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 150, 30, "a1:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0) a2:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0) a3:color=rgb(1, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 245, 30, "b2:color=rgb(3, 0, 0),background-color=rgb(4, 0, 0) b3:background-color=rgb(4, 0, 0),order=2 b4:background-color=rgb(4, 0, 0),flex-grow=2 e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 365, 30, "b4:flex-grow=2 e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 35, 110, "c:background-color=rgb(5, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"down", 35, 110, "c:background-color=rgb(5, 0, 0) c2:color=rgb(6, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"up", 35, 110, "c:background-color=rgb(5, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 145, 105, "c:background-color=rgb(5, 0, 0) c2:order=3 c3:z-index=4 e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 95, 110, "c1:order=3 e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 245, 110, "d1:color=rgb(7, 0, 0),background-color=rgb(8, 0, 0) d2:background-color=rgb(8, 0, 0),text-indent=5px d3:background-color=rgb(8, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 305, 110, "d1:background-color=rgb(8, 0, 0) d2:color=rgb(7, 0, 0),background-color=rgb(8, 0, 0) d3:background-color=rgb(8, 0, 0),text-indent=5px e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 365, 110, "d1:background-color=rgb(8, 0, 0) d2:background-color=rgb(8, 0, 0) d3:background-color=rgb(8, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 35, 190, "e1:flex-grow=3 e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 95, 190, "e1:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 190, 190, "e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 305, 190, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) f2:color=rgb(11, 0, 0) f3:background-color=rgb(12, 0, 0) f4:order=4 m:background-color=rgb(21, 0, 0)"},
	{"move", 365, 190, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) f3:background-color=rgb(12, 0, 0) f4:order=4 m:background-color=rgb(21, 0, 0)"},
	{"move", 425, 190, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) f3:background-color=rgb(12, 0, 0) f4:color=rgb(11, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 50, 280, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) g:color=rgb(13, 0, 0),z-index=5 g1:color=rgb(13, 0, 0) m:background-color=rgb(21, 0, 0) in:color=rgb(13, 0, 0),background-color=rgb(14, 0, 0),flex-grow=4"},
	{"down", 50, 280, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) g:color=rgb(13, 0, 0),z-index=5 g1:color=rgb(13, 0, 0) m:background-color=rgb(21, 0, 0) in:color=rgb(13, 0, 0),background-color=rgb(14, 0, 0),flex-grow=4,order=5"},
	{"up", 50, 280, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) g:color=rgb(13, 0, 0),z-index=5 g1:color=rgb(13, 0, 0) m:background-color=rgb(21, 0, 0) in:color=rgb(13, 0, 0),background-color=rgb(14, 0, 0),flex-grow=4"},
	{"move", 190, 280, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) g:color=rgb(13, 0, 0),z-index=5 g1:color=rgb(13, 0, 0),background-color=rgb(15, 0, 0),text-indent=6px m:background-color=rgb(21, 0, 0) in:color=rgb(13, 0, 0),background-color=rgb(14, 0, 0)"},
	{"move", 270, 280, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) g:color=rgb(13, 0, 0),z-index=5 g1:color=rgb(13, 0, 0) m:background-color=rgb(21, 0, 0) in:color=rgb(13, 0, 0),background-color=rgb(14, 0, 0)"},
	{"move", 370, 270, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) h1:color=rgb(16, 0, 0) h2:background-color=rgb(17, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 570, 30, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0) k2:color=rgb(18, 0, 0),text-indent=7px k3:color=rgb(18, 0, 0),background-color=rgb(19, 0, 0),text-indent=7px k4:color=rgb(18, 0, 0),flex-grow=5,text-indent=7px"},
	{"move", 650, 60, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0) k2:color=rgb(18, 0, 0),text-indent=7px k3:color=rgb(18, 0, 0),background-color=rgb(19, 0, 0),text-indent=7px,order=6 k4:color=rgb(18, 0, 0),text-indent=7px"},
	{"move", 560, 150, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0) k2:color=rgb(18, 0, 0),text-indent=7px k3:color=rgb(18, 0, 0),background-color=rgb(19, 0, 0),text-indent=7px k4:color=rgb(18, 0, 0),text-indent=7px"},
	{"move", 770, 190, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0) k2:color=rgb(18, 0, 0) k3:color=rgb(18, 0, 0) k4:color=rgb(18, 0, 0)"},
	{"move", 35, 370, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m1:order=7 m2:color=rgb(20, 0, 0) m3:color=rgb(20, 0, 0)"},
	{"move", 95, 370, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m2:color=rgb(20, 0, 0),order=7 m3:color=rgb(20, 0, 0)"},
	{"move", 250, 370, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0) m2:color=rgb(20, 0, 0) m3:color=rgb(20, 0, 0)"},
	{"move", 700, 500, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"down", 80, 20, "a1:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0) a2:color=rgb(1, 0, 0),background-color=rgb(2, 0, 0),flex-grow=1,text-indent=4px a3:color=rgb(1, 0, 0),flex-grow=1,z-index=3,text-indent=4px e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 245, 30, "a2:text-indent=4px a3:z-index=3,text-indent=4px b2:color=rgb(3, 0, 0),background-color=rgb(4, 0, 0) b3:background-color=rgb(4, 0, 0),order=2 b4:background-color=rgb(4, 0, 0),flex-grow=2 e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"move", 35, 110, "a2:text-indent=4px a3:z-index=3,text-indent=4px c:background-color=rgb(5, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"up", 35, 110, "c:background-color=rgb(5, 0, 0) e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) m:background-color=rgb(21, 0, 0)"},
	{"down", 50, 280, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) g:color=rgb(13, 0, 0),z-index=5 g1:color=rgb(13, 0, 0) m:background-color=rgb(21, 0, 0) in:color=rgb(13, 0, 0),background-color=rgb(14, 0, 0),flex-grow=4,order=5"},
	{"move", 190, 280, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) g:color=rgb(13, 0, 0),z-index=5 g1:color=rgb(13, 0, 0),background-color=rgb(15, 0, 0),text-indent=6px m:background-color=rgb(21, 0, 0) in:color=rgb(13, 0, 0),background-color=rgb(14, 0, 0),order=5"},
	{"up", 190, 280, "e:background-color=rgb(10, 0, 0) e1:color=rgb(9, 0, 0) e2:color=rgb(9, 0, 0) e3:color=rgb(9, 0, 0) g:color=rgb(13, 0, 0),z-index=5 g1:color=rgb(13, 0, 0),background-color=rgb(15, 0, 0),text-indent=6px m:background-color=rgb(21, 0, 0) in:color=rgb(13, 0, 0),background-color=rgb(14, 0, 0)"},
}

// hoverStyles is what hoverSteps records of p's elements with ids, those
// of the document and then of each shadow tree in tree order.
func hoverStyles(t *testing.T, p *Page) string {
	t.Helper()
	var els []Node
	var collect func(root Node)
	collect = func(root Node) {
		ids, err := root.QuerySelectorAll("[id]")
		if err != nil {
			t.Fatal(err)
		}
		els = append(els, ids...)
		all, err := root.QuerySelectorAll("*")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range all {
			if sr, _ := e.ShadowRoot(); !sr.IsZero() {
				collect(sr)
			}
		}
	}
	collect(p.Document())
	initial := []string{"color", "rgb(0, 0, 0)", "background-color", "rgba(0, 0, 0, 0)", "flex-grow", "0", "z-index", "auto", "text-indent", "0px", "order", "0"}
	var out []string
	for _, e := range els {
		var vs []string
		for j := 0; j < len(initial); j += 2 {
			if v := e.ComputedStyle(initial[j]); v != initial[j+1] {
				vs = append(vs, initial[j]+"="+v)
			}
		}
		if len(vs) > 0 {
			out = append(out, e.ID()+":"+strings.Join(vs, ","))
		}
	}
	return strings.Join(out, " ")
}

// TestHoverStylesChrome moves the mouse over and presses on hoverPage's
// elements and checks their styles against Chrome's after each step.
func TestHoverStylesChrome(t *testing.T) {
	p, err := Open([]byte(hoverPage), Options{Width: 800, Height: 600})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	for i, s := range hoverSteps {
		switch s.op {
		case "move":
			p.MouseMove(s.x, s.y, Mods{})
		case "down":
			p.MouseMove(s.x, s.y, Mods{})
			p.MouseDown(s.x, s.y, 0, 1, Mods{})
		case "up":
			p.MouseUp(s.x, s.y, 0, Mods{})
		}
		if got := hoverStyles(t, p); got != s.want {
			t.Errorf("step %d, %s at (%v, %v):\n got %s\nwant %s", i, s.op, s.x, s.y, got, s.want)
		}
	}
}

// TestHoverRestylesReaders moves the mouse over a page whose rules read
// the hover state of some elements only, and checks that a move between
// elements none reads leaves the page as it was rendered, with nothing to
// restyle or render, while one onto or off an element read restyles only
// the elements that read it.
func TestHoverRestylesReaders(t *testing.T) {
	p, err := Open([]byte(`<!DOCTYPE html><style>body{margin:0} div{height:20px} .r:hover{background:red} .s:hover+div{color:blue} a:active{color:red}</style><body><div id=a></div><div id=b></div><div id=c class=r></div><div id=d class=s></div><div id=e></div><div id=f></div>`), Options{Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	renders := p.Stats.Renders
	for i, c := range []struct {
		y    float64
		want []string
	}{
		{5, nil}, {25, nil}, {105, nil}, {150, nil},
		{45, []string{"c"}}, {25, []string{"c"}}, {65, []string{"e"}}, {85, []string{"e"}}, {5, nil},
	} {
		p.MouseMove(10, c.y, Mods{})
		var got []string
		for _, n := range p.touched {
			got = append(got, p.node(n).ID())
		}
		slices.Sort(got)
		if !slices.Equal(got, c.want) || p.Dirty() != (c.want != nil) || p.touchedAll || p.relayout {
			t.Errorf("move %d to y %v: restyles %v, dirty %v, all %v, relayout %v, want %v", i, c.y, got, p.Dirty(), p.touchedAll, p.relayout, c.want)
		}
		if p.Dirty() {
			if err := p.Render(); err != nil {
				t.Fatal(err)
			}
			renders++
		}
		if p.Stats.Renders != renders {
			t.Fatalf("move %d: %d renders, want %d", i, p.Stats.Renders, renders)
		}
	}
	p.MouseDown(10, 5, 0, 1, Mods{})
	p.MouseUp(10, 5, 0, Mods{})
	if p.Dirty() {
		t.Error("a press on an element no rule reads the active state of is to render")
	}
}

// TestHoverReadersBounded moves the mouse in and out of an element whose
// hover 500 others read, 2000 times, and checks that the readers the
// matches kept note, which each move matches again, stay in bounded
// memory.
func TestHoverReadersBounded(t *testing.T) {
	p := openLive(t, `<!DOCTYPE html><style>body{margin:0} .m{height:100px} .m:hover .x{color:red} .x{display:inline-block;width:2px;height:2px}</style><div class=m>`+strings.Repeat(`<i class=x></i>`, 500)+`</div><div style="height:100px"></div>`)
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		p.MouseMove(10, float64(50+100*(i%2)), Mods{})
		if !p.Dirty() {
			t.Fatalf("move %d: nothing to render", i)
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if n := p.matchArena.Pages(); n > 64 {
			t.Fatalf("move %d: the matches kept take %d pages", i, n)
		}
	}
}

const hoverPixelsPage = `<!DOCTYPE html><style>
body{margin:4px;font:12px sans-serif}
div,section{width:60px;height:9px;background:#ccc;margin:1px}
section{height:auto;width:120px;padding:2px}
.m:hover .i{background:navy} .m:active>.i{width:30px}
.i:hover{background:red} .i:hover+div{background:green} .i:hover~.j{outline:1px solid}
section:has(> .i:hover){background:#eee} section:has(.k:active){padding-left:8px}
:is(.j,.k):hover{width:80px} :where(section):hover>div:nth-child(2n){height:12px}
section>:not(:hover){color:gray}
.h:hover{transform:translateX(5px)} .o:hover{opacity:0.5}
button:hover{color:red} input{width:40px}
</style><body><section class=m id=s0><div class=i id=d0>x</div><div id=d1></div><div class=j id=d2></div><div class=k id=d3></div></section><section id=s1><div class="i h" id=d4></div><div class=o id=d5></div><button id=b0>b</button><input id=i0 type=range></section><section id=s2><div id=g0><template shadowrootmode=open><style>:host(:hover){background:orange} .x{height:6px;background:#888} .x:hover{width:20px} ::slotted(:hover){background:pink}</style><div class=x></div><slot></slot></template><div id=d6></div></div></section>`

// TestHoverPixels moves the mouse over, and presses on, two copies of a
// page alike, one restyling only what the hover and active states read
// and the other the whole page each time, while their elements change
// classes, come and go, and checks that their styles and every render
// are alike.
func TestHoverPixels(t *testing.T) {
	pa, pb := openLive(t, hoverPixelsPage), openLive(t, hoverPixelsPage)
	r := rand.New(rand.NewPCG(3, 4))
	held, next := false, 7
	for step := range 400 {
		x, y := float64(r.IntN(140)), float64(r.IntN(190))
		k := r.IntN(12)
		id := fmt.Sprint("d", r.IntN(next))
		if pa.ElementByID(id).IsZero() {
			k = 0
		}
		for _, p := range []*Page{pa, pb} {
			n := p.ElementByID(id)
			switch {
			case k < 6:
				p.MouseMove(x, y, Mods{})
			case k < 8 && !held:
				p.MouseDown(x, y, 0, 1, Mods{})
			case k < 8:
				p.MouseUp(x, y, 0, Mods{})
			case k == 8:
				n.SetClass("i", step%2 == 0)
			case k == 9:
				n.SetClass("j", step%2 == 0)
			case k == 10:
				n.Remove()
			default:
				d, err := p.CreateElement("div")
				if err != nil {
					t.Fatal(err)
				}
				d.SetAttr("id", fmt.Sprint("d", next))
				d.SetAttr("class", []string{"i", "k", "j"}[step%3])
				p.ElementByID(fmt.Sprint("s", step%3)).InsertBefore(d, p.ElementByID(fmt.Sprint("s", step%3)).FirstChild())
			}
		}
		switch {
		case k >= 6 && k < 8:
			held = !held
		case k == 11:
			next++
		}
		pb.changed()
		for i := range next {
			n, m := pa.ElementByID(fmt.Sprint("d", i)), pb.ElementByID(fmt.Sprint("d", i))
			for _, prop := range []string{"background-color", "width", "color"} {
				if a, b := n.ComputedStyle(prop), m.ComputedStyle(prop); a != b {
					t.Fatalf("step %d (%d): %s of d%d %s, restyled whole %s", step, k, prop, i, a, b)
				}
			}
		}
		if err := pa.Render(); err != nil {
			t.Fatal(err)
		}
		if err := pb.Render(); err != nil {
			t.Fatal(err)
		}
		if a, b := pa.Image(), pb.Image(); !bytes.Equal(a.Pix, b.Pix) {
			t.Fatalf("step %d (%d at %v, %v): the page restyled for what read the states paints otherwise", step, k, x, y)
		}
	}
}

// hoverBenchPage is a page of about 10k elements, rows of cells, whose
// rules read the hover state of links and buttons only, or, with cell
// set, of its cells too.
func hoverBenchPage(cell bool) string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE html><style>body{margin:0;font:10px sans-serif} .r{display:flex;height:12px} .c{width:7px;height:10px;margin-right:1px;background:#ddd}
a:hover{color:red} button:hover{outline:1px solid}`)
	if cell {
		b.WriteString(` .c:hover{background:#333}`)
	}
	b.WriteString(`</style><body>`)
	for range 100 {
		b.WriteString(`<div class=r>`)
		for range 99 {
			b.WriteString(`<div class=c></div>`)
		}
		b.WriteString(`</div>`)
	}
	return b.String()
}

// BenchmarkHoverMove moves the mouse from cell to cell of a page of
// about 10k elements and renders what that changed, as a window does.
func BenchmarkHoverMove(b *testing.B) {
	for _, cell := range []bool{false, true} {
		name := "unread"
		if cell {
			name = "cells"
		}
		b.Run(name, func(b *testing.B) {
			p, err := Open([]byte(hoverBenchPage(cell)), Options{Width: 800, Height: 600})
			if err != nil {
				b.Fatal(err)
			}
			defer p.Close()
			i := 0
			for b.Loop() {
				p.MouseMove(float64(3+8*(i%99)), float64(5+12*(i/99%48)), Mods{})
				if p.Dirty() {
					if err := p.Render(); err != nil {
						b.Fatal(err)
					}
				}
				i++
			}
		})
	}
}
