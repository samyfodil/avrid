package js

import (
	"strings"
	"testing"

	"github.com/samyfodil/avrid/page"
)

// TestViewportScroll checks what scripts see of a scrolled viewport: the
// scroll position, client rectangles and mouse coordinates relative to
// it, scrolling from scripts, and a scroll event at the next frame.
func TestViewportScroll(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<!doctype html><style>body{margin:0}div{height:100px}</style><body>`+
		strings.Repeat("<div></div>", 9)+`<div id=t>t</div><script>
const t = document.getElementById('t');
const de = document.documentElement;
document.addEventListener('scroll', () => console.log('scroll', scrollY));
window.addEventListener('scroll', () => console.log('window scroll', pageYOffset));
t.addEventListener('mousedown', e => console.log('down', e.clientY, e.pageY));
</script></body>`), page.Options{Width: 300, Height: 200, MinHeight: 200, Scrolled: true}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	run := func(src string) {
		t.Helper()
		if _, err := r.Run("t", src); err != nil {
			t.Fatal(err)
		}
	}
	run(`console.log(scrollY, de.clientWidth, de.clientHeight, de.scrollHeight, document.scrollingElement === de)`)
	run(`scrollTo(0, 300); console.log(scrollY, de.scrollTop, t.getBoundingClientRect().top)`)
	if !r.WantsFrame() {
		t.Fatal("no frame wanted for the scroll event")
	}
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	run(`scrollBy({top: 50}); de.scrollTop += 10; console.log(scrollY)`)
	run(`t.scrollIntoView(); console.log(scrollY, t.getBoundingClientRect().top)`)
	run(`scrollTo({top: 1e9}); console.log(scrollY, document.elementFromPoint(10, 150) === t)`)
	r.Page().MouseDown(10, 950, 0, 1, page.Mods{})
	want := []string{
		"log: 0 285 200 1000 true",
		"log: 300 300 600",
		"log: scroll 300",
		"log: window scroll 300",
		"log: 360",
		"log: 800 100",
		"log: 800 true",
		"log: down 150 950",
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("console:\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

// TestBoxScrollJS checks what scripts see of a box that scrolls its
// overflow: its scroll position and sizes, its content's client
// rectangles, scrolling it, a scroll event at it at the next frame, and
// scrollIntoView scrolling it and then the viewport.
func TestBoxScrollJS(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<!doctype html><style>body{margin:0}#b{height:100px;overflow:auto}#b div{height:50px}</style><body>
<div id=b><div></div><div></div><div></div><div id=t>t</div><div></div></div><div style="height:1000px"></div><script>
const b = document.getElementById('b'), t = document.getElementById('t');
b.addEventListener('scroll', () => console.log('box scroll', b.scrollTop));
document.addEventListener('scroll', () => console.log('document scroll', scrollY));
</script></body>`), page.Options{Width: 300, Height: 200, MinHeight: 200, Scrolled: true}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	run := func(src string) {
		t.Helper()
		if _, err := r.Run("t", src); err != nil {
			t.Fatal(err)
		}
	}
	run(`console.log(b.scrollTop, b.clientHeight, b.scrollHeight, t.getBoundingClientRect().top)`)
	run(`b.scrollTop = 60; console.log(b.scrollTop, t.getBoundingClientRect().top, scrollY)`)
	if !r.WantsFrame() {
		t.Fatal("no frame wanted for the scroll event")
	}
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	run(`b.scrollBy(0, 1000); console.log(b.scrollTop)`)
	run(`b.scrollTo({top: 0}); t.scrollIntoView(); console.log(b.scrollTop, t.getBoundingClientRect().top, scrollY)`)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"log: 0 100 250 150",
		"log: 60 90 0",
		"log: box scroll 60",
		"log: 150",
		"log: 150 0 0",
		"log: box scroll 150",
	}
	if got := strings.Join(l.out, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("console:\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

// TestScrollRounding checks that a fractional scroll lands on the nearest
// pixel, half a pixel up, in the viewport and in a box, by scrollTo,
// scrollBy, scrollTop and scrollIntoView, as Chrome 143 has it at a
// device scale of 1.
func TestScrollRounding(t *testing.T) {
	l := &logger{t: t}
	r, err := Open([]byte(`<!doctype html><body style="margin:0;height:5000px">
<div id=t style="position:absolute;top:2000px;height:21px;width:10px"></div>
<div id=u style="position:absolute;top:3000px;height:23px;width:10px"></div>
<div id=s style="height:100px;width:100px;overflow:auto"><div style="height:1000px;width:1000px"></div></div>`),
		page.Options{Width: 800, Height: 600, MinHeight: 600, Scrolled: true}, l.opt())
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run("t", `const out = [];
for (const y of [1710.3, 1710.5, 1710.7, 1711.5, -0.5]) { scrollTo(0, y); out.push(scrollY); }
scrollTo(0, 100); scrollBy(0, 0.5); out.push(scrollY);
scrollTo(0, 0); t.scrollIntoView({block: 'center'}); out.push(scrollY);
scrollTo(0, 0); u.scrollIntoView({block: 'center'}); out.push(scrollY);
document.scrollingElement.scrollTop = 1710.5; out.push(scrollY);
scrollTo(0, 0);
for (const v of [10.3, 10.5, 10.7, 11.5]) { s.scrollTop = v; s.scrollLeft = v; out.push(s.scrollTop + '/' + s.scrollLeft); }
s.scrollTo(0, 0); s.scrollBy(0.5, 0.5); out.push(s.scrollTop + '/' + s.scrollLeft);
console.log(out.join(' '))`); err != nil {
		t.Fatal(err)
	}
	want := "log: 1710 1711 1711 1712 0 101 1711 2712 1711 10/10 11/11 11/11 12/12 1/1"
	if got := strings.Join(l.out, "\n"); got != want {
		t.Errorf("console:\n%s\nwant\n%s", got, want)
	}
}

// TestPlacedOverflowChrome checks scrollWidth, scrollHeight, offsetWidth
// and offsetHeight of a box 200px wide whose overflow is auto, or the
// root's scrollWidth and scrollHeight, in a 600×400 viewport, against
// Chrome 143's: the issue's svg in a right-to-left box and its variants,
// and the boxes laid out at the origin and then moved into place, as an
// svg is, whose scrollable overflow goes with them: replaced elements,
// inline-blocks, floats, flex and grid items, block and absolutely
// positioned replaced elements, table cells and math, overflowing their
// boxes or not, either way.
func TestPlacedOverflowChrome(t *testing.T) {
	const box = `width: 200px; overflow: auto; border: 1px solid`
	const svg = `<svg width="16" height="16"><path d="M0 0h16v16z" /></svg>`
	const measure = `<script>
const b = document.getElementById("box"), d = document.documentElement;
console.log(b ? [b.scrollWidth, b.scrollHeight, b.offsetWidth, b.offsetHeight].join() : d.scrollWidth + "," + d.scrollHeight);
</script>`
	for _, c := range []struct{ name, dir, body, want string }{
		{"the issue's page", "rtl", `<div id="box" style="` + box + `">` + svg + `</div>`, "200,20,202,22"},
		{"a rect for the path", "rtl", `<div id="box" style="` + box + `"><svg width="16" height="16"><rect width="16" height="16" /></svg></div>`, "200,20,202,22"},
		{"the box 100px from the right", "rtl", `<div id="box" style="` + box + `; margin-right: 100px">` + svg + `</div>`, "200,20,202,22"},
		{"overflow hidden", "rtl", `<div id="box" style="width: 200px; overflow: hidden; border: 1px solid">` + svg + `</div>`, "200,20,202,22"},
		{"left to right", "ltr", `<div id="box" style="` + box + `">` + svg + `</div>`, "200,20,202,22"},
		{"an img", "rtl", `<div id="box" style="` + box + `"><img width=16 height=16 src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"></div>`, "200,20,202,22"},
		{"a canvas", "rtl", `<div id="box" style="` + box + `"><canvas width=16 height=16></canvas></div>`, "200,20,202,22"},
		{"a video", "rtl", `<div id="box" style="` + box + `"><video width=16 height=16></video></div>`, "200,20,202,22"},
		{"an iframe", "rtl", `<div id="box" style="` + box + `"><iframe width=16 height=16></iframe></div>`, "200,24,202,26"},
		{"an inline-block", "rtl", `<div id="box" style="` + box + `"><span style="display:inline-block;width:16px;height:16px"></span></div>`, "200,20,202,22"},
		{"an input", "rtl", `<div id="box" style="` + box + `"><input size=2></div>`, "200,21,202,23"},
		{"a button and a select", "rtl", `<div id="box" style="` + box + `"><button>a</button><select><option>a</select></div>`, "200,21,202,23"},
		{"an inline-block that scrolls", "rtl", `<div id="box" style="` + box + `">abc <span style="display:inline-block;width:50px;height:20px;overflow:auto"><span style="display:block;width:300px;height:5px"></span></span></div>`, "200,24,202,26"},
		{"an svg shape past its root, overflow visible", "ltr", `<div id="box" style="` + box + `; margin-left: 100px">x<svg width="16" height="16" style="overflow:visible"><path d="M0 0h300v300z" /></svg></div>`, "200,20,202,22"},
		{"that right to left", "rtl", `<div id="box" style="` + box + `">x<svg width="16" height="16" style="overflow:visible"><path d="M0 0h-300v300z" /></svg></div>`, "200,20,202,22"},
		{"a foreignObject past its root", "ltr", `<div id="box" style="` + box + `; margin-left: 100px">x<svg width="16" height="16" style="overflow:visible"><foreignObject width="300" height="20" style="overflow:visible"><div style="width:300px;height:20px"></div></foreignObject></svg></div>`, "200,20,202,22"},
		{"a foreignObject cut by its root", "rtl", `<div id="box" style="` + box + `">x<svg width="16" height="16"><foreignObject width="300" height="20"><div style="width:300px;height:20px;background:red"></div></foreignObject></svg></div>`, "200,20,202,22"},
		{"a viewBox, a transform, a nested svg and text", "rtl", `<div id="box" style="` + box + `">x<svg width="16" height="16" viewBox="0 0 160 160"><g transform="translate(10 10)"><svg x="20" width="100" height="100"><rect width="400" height="400"/></svg><text y="50" font-size="40">abc</text></g></svg></div>`, "200,20,202,22"},
		{"an svg in an inline-block", "rtl", `<div id="box" style="` + box + `">x<span style="display:inline-block;width:20px;height:10px">x` + svg + `</span></div>`, "200,38,202,40"},
		{"a right float", "rtl", `<div id="box" style="` + box + `"><div style="float:right;width:16px;height:16px"></div></div>`, "200,16,202,18"},
		{"a left float", "rtl", `<div id="box" style="` + box + `"><div style="float:left;width:16px;height:16px"></div></div>`, "200,16,202,18"},
		{"a float overflowing right", "ltr", `<div id="box" style="` + box + `"><div style="float:right;width:20px;height:10px"><div style="width:300px;height:5px"></div></div></div>`, "480,10,202,27"},
		{"a float overflowing down", "ltr", `<div id="box" style="` + box + `; height:100px; margin-top: 50px">abc<br>def<div style="float:left;width:20px;height:10px"><div style="width:5px;height:300px"></div></div></div>`, "185,318,202,102"},
		{"an inline-block in a float", "ltr", `<div id="box" style="` + box + `"><div style="float:right;width:30px"><span style="display:inline-block;width:20px;height:10px"><span style=display:block;width:300px;height:5px></span></span></div></div>`, "470,18,202,35"},
		{"an inline-block overflowing right", "ltr", `<div id="box" style="` + box + `">abc<span style="display:inline-block;width:20px;height:10px"><span style="display:block;width:300px;height:5px"></span></span></div>`, "322,18,202,35"},
		{"that right to left", "rtl", `<div id="box" style="` + box + `">abc<span style="display:inline-block;width:20px;height:10px"><span style="display:block;width:300px;height:5px;margin-right:-280px"></span></span></div>`, "200,18,202,20"},
		{"an inline-block overflowing left", "rtl", `<div id="box" style="` + box + `">abc<span style="display:inline-block;width:20px;height:10px"><span style=display:block;width:300px;height:5px></span></span></div>`, "322,18,202,35"},
		{"an inline-block overflowing down", "ltr", `<div id="box" style="` + box + `; height:100px; margin-top: 50px">abc<br>def<span style="display:inline-block;width:20px;height:10px"><span style="display:block;width:5px;height:300px"></span></span></div>`, "185,322,202,102"},
		{"an inline-block in a relatively positioned span", "ltr", `<div id="box" style="` + box + `">abc <span style="position:relative;left:50px"><span style="display:inline-block;width:20px;height:10px"><span style="display:block;width:150px;height:5px"></span></span></span></div>`, "226,18,202,35"},
		{"a block svg", "rtl", `<div id="box" style="` + box + `"><svg width="16" height="16" style="display:block"><rect width="16" height="16"/></svg></div>`, "200,16,202,18"},
		{"an absolutely positioned img", "rtl", `<div id="box" style="` + box + `; position:relative; height:30px"><img src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7" width=16 height=16 style="position:absolute;right:0;top:0"></div>`, "200,30,202,32"},
		{"an svg in a flex row", "rtl", `<div id="box" style="` + box + `; display:flex">` + svg + `</div>`, "200,16,202,18"},
		{"an svg in a grid", "rtl", `<div id="box" style="` + box + `; display:grid">` + svg + `</div>`, "200,16,202,18"},
		{"an img in a grid", "rtl", `<div id="box" style="` + box + `; display:grid"><img src="data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7" width=16 height=16></div>`, "200,16,202,18"},
		{"a row-reverse flex row", "ltr", `<div id="box" style="` + box + `; display:flex; flex-direction: row-reverse; margin-left: 100px">` + svg + `</div>`, "200,16,202,18"},
		{"a column-reverse flex column", "ltr", `<div id="box" style="` + box + `; height: 100px; display:flex; flex-direction: column-reverse; margin-top: 100px">` + svg + `</div>`, "200,100,202,102"},
		{"a flex item overflowing right", "rtl", `<div id="box" style="` + box + `; display:flex"><span style="display:inline-block;width:16px;height:16px"><span style="display:block;width:5px;height:5px;margin-right:-300px"></span></span></div>`, "200,16,202,18"},
		{"an svg in a table cell", "rtl", `<div id="box" style="` + box + `"><table><tr><td>` + svg + `</td></tr></table></div>`, "200,26,202,28"},
		{"a cell overflowing right", "ltr", `<div id="box" style="` + box + `; height:100px"><table style="margin-left:50px"><tr><td style="height:80px;vertical-align:bottom"><div style="width:10px;height:10px"><div style="width:400px;height:5px"></div></div></td></tr></table></div>`, "453,86,202,102"},
		{"a cell overflowing down", "ltr", `<div id="box" style="` + box + `; height:100px"><table><tr><td style="height:60px">a</td></tr><tr><td><div style="width:10px;height:10px"><div style="width:5px;height:300px"></div></div></td></tr></table></div>`, "185,367,202,102"},
		{"inline math", "ltr", `<div id="box" style="` + box + `"><math><mi>x</mi></math></div>`, "185,21,202,20"},
		{"that right to left", "rtl", `<div id="box" style="` + box + `"><math><mi>x</mi></math></div>`, "185,21,202,20"},
		{"block math, a fraction", "rtl", `<div id="box" style="` + box + `"><math display="block"><mfrac><mi>a</mi><mi>b</mi></mfrac></math></div>`, "185,32,202,27"},
		{"a row and a superscript", "rtl", `<div id="box" style="` + box + `"><math><mrow><mi>x</mi><mo>+</mo><msup><mi>y</mi><mn>2</mn></msup></mrow></math></div>`, "185,21,202,20"},
		{"an mspace overflowing a fraction", "ltr", `<div id="box" style="` + box + `; height: 60px; margin-left: 50px"><math><mfrac><mi>a</mi><mrow><mspace height="100px" width="300px"></mspace></mrow></mfrac></math></div>`, "302,112,202,62"},
		{"the page: an svg", "rtl", `<p>` + svg + `</p>`, "600,400"},
		{"the page: an inline-block overflowing left", "rtl", `<p style="margin-right: 300px">abc<span style="display:inline-block;width:20px;height:10px"><span style=display:block;width:500px;height:5px></span></span></p>`, "830,385"},
		{"the page left to right: one overflowing right", "ltr", `<p style="margin-left: 300px">abc<span style="display:inline-block;width:20px;height:10px"><span style="display:block;width:5px;height:5px;margin-left:500px"></span></span></p>`, "835,385"},
		{"the page: a right float", "rtl", `<div style="float:right;width:20px;height:10px"><div style="width:5px;height:5px;margin-right:-50px"></div></div>`, "600,400"},
		{"the page: an inline-block that clips", "rtl", `<p style="margin-right: 300px">abc<span style="display:inline-block;width:20px;height:10px;overflow:hidden"><span style="display:block;width:500px;height:5px"></span></span></p>`, "600,400"},
		{"the page: a float overflowing left", "rtl", `<div style="float:right;width:20px;height:10px"><div style="width:700px;height:5px"></div></div>`, "708,385"},
		{"the page: an inline-block overflowing down", "ltr", `<p style="margin-top: 300px"><span style="display:inline-block;width:20px;height:10px"><span style="display:block;width:5px;height:500px"></span></span></p>`, "585,804"},
		{"the page: a float overflowing down", "ltr", `<div style="float:right;width:20px;height:10px"><div style="width:5px;height:700px"></div></div>`, "585,708"},
	} {
		l := &logger{t: t}
		r, err := Open([]byte(`<!doctype html><meta charset="utf-8"><body dir="`+c.dir+`">`+c.body+measure),
			page.Options{Width: 600, Height: 400, MinHeight: 400, Scrolled: true}, l.opt())
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(l.out, "|"); got != "log: "+c.want {
			t.Errorf("%s: %s, Chrome's %s", c.name, got, c.want)
		}
		r.Close()
	}
}
