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
