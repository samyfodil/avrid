package page

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"runtime"
	"strings"
	"testing"
)

// openListBoxes opens testdata/controls/name.html in an 800×200 viewport
// with shot, if any, the PNG Chrome 143 rendered of it after the steps its
// test takes.
func openListBoxes(t *testing.T, name, shot string) (*Page, image.Image) {
	t.Helper()
	src, err := os.ReadFile("testdata/controls/" + name + ".html")
	if err != nil {
		t.Fatal(err)
	}
	var want image.Image
	if shot != "" {
		f, err := os.Open("testdata/controls/" + shot + ".png")
		if err != nil {
			t.Fatal(err)
		}
		want, err = png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err := Open(src, Options{Width: 800, Height: 200, MinHeight: 200})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, want
}

// listBoxState is which options of list box id are selected, its
// scrollTop, how many input and change events it fired, unless counts is
// nil, and the id of the focused element, as the Chrome recorders print
// them.
func listBoxState(p *Page, id string, counts map[string]*[2]int) string {
	n := p.ElementByID(id)
	var sel []string
	for i := range p.SelectLength(n, false) {
		if o, _ := p.SelectItem(n, false, i); o.Selected() {
			sel = append(sel, fmt.Sprint(i))
		}
	}
	b, _ := n.ScrollBox()
	focused, _ := p.Focused().Attr("id")
	if counts == nil {
		return fmt.Sprintf("%s %d %s", strings.Join(sel, ","), b.Top, focused)
	}
	return fmt.Sprintf("%s %d %d/%d %s", strings.Join(sel, ","), b.Top, counts[id][0], counts[id][1], focused)
}

// TestListBoxChrome lays out list boxes, multiple and of a size, with
// options that fit and that overflow them, dark, padded, right to left,
// centered, with overflow: auto and with scrollbar-color, each with
// Chrome's scroll bar, scrolled to show its first selected option, and by
// scrollTop, and checks their sizes, scroll positions and overflow, and
// their pixels, against Chrome 143's (zz_loc/lbs.mjs).
func TestListBoxChrome(t *testing.T) {
	p, want := openListBoxes(t, "listbox", "listbox")
	sizes := func() string {
		var b strings.Builder
		for _, id := range strings.Fields("a b c d e f g h i j k l n o") {
			n := p.ElementByID(id)
			_, _, _, ow, oh := n.Offset()
			k, _ := n.ScrollBox()
			fmt.Fprintf(&b, "%s %.0f %.0f %d %d %d %d %d; ", id, ow, oh, k.W, k.H, k.ScrollW, k.ScrollH, k.Top)
		}
		return b.String()
	}
	const before = "a 51 70 34 68 34 68 0; b 57 70 40 68 40 136 0; c 65 53 48 51 48 170 0; d 65 53 48 51 48 119 34; " +
		"e 28 87 11 85 11 102 0; f 68 70 51 68 51 102 0; g 82 95 65 93 65 153 0; h 47 70 30 68 30 85 0; " +
		"i 32 70 30 68 30 68 0; j 51 70 34 68 34 85 0; k 35 70 18 68 18 153 0; l 57 70 40 68 40 102 0; " +
		"n 47 70 30 68 30 68 0; o 90 36 73 34 73 34 0; "
	if got := sizes(); got != before {
		t.Errorf("sizes and scrollTop\n%s\nChrome's\n%s", got, before)
	}
	for id, want := range map[string]string{"a": "hidden scroll", "i": "auto auto", "n": "hidden scroll"} {
		n := p.ElementByID(id)
		if got := n.ComputedStyle("overflow-x") + " " + n.ComputedStyle("overflow-y"); got != want {
			t.Errorf("#%s overflow %q, Chrome %q", id, got, want)
		}
	}
	p.ElementByID("k").ScrollBoxTo(0, 30)
	p.ElementByID("l").ScrollBoxTo(0, 1000)
	p.ElementByID("h").ScrollBoxTo(0, 7)
	after := strings.NewReplacer("h 47 70 30 68 30 85 0", "h 47 70 30 68 30 85 7", "k 35 70 18 68 18 153 0", "k 35 70 18 68 18 153 30",
		"l 57 70 40 68 40 102 0", "l 57 70 40 68 40 102 34").Replace(before)
	if got := sizes(); got != after {
		t.Errorf("sizes and scrollTop scrolled\n%s\nChrome's\n%s", got, after)
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// control is the key a list box reads as Control: Command on a Mac, as
// with Chrome there.
var control = func() Mods {
	if runtime.GOOS == "darwin" {
		return Mods{Meta: true}
	}
	return Mods{Ctrl: true}
}()

// TestListBoxKeysChrome presses keys at a list box and a select multiple
// focused by Tab, the arrows, Page Up and Page Down, Home and End, with
// Shift, with Control and Control with Space, and checks the options
// selected, scrollTop, input and change events and focus after each, and
// the pixels of the focused list box, against Chrome 143's
// (zz_loc/lbi.mjs).
func TestListBoxKeysChrome(t *testing.T) {
	p, want := openListBoxes(t, "listboxinput", "listboxkeys")
	counts := map[string]*[2]int{}
	for _, id := range []string{"s", "m"} {
		c := &[2]int{}
		counts[id] = c
		n := p.ElementByID(id)
		n.AddEventListener("input", func(*Event) { c[0]++ }, ListenerOptions{})
		n.AddEventListener("change", func(*Event) { c[1]++ }, ListenerOptions{})
	}
	press := func(k string) {
		if rest, ok := strings.CutPrefix(k, "Tab+"); ok {
			p.KeyDown("Tab", "", Mods{})
			p.KeyUp("Tab", "", Mods{})
			k = rest
		}
		var m Mods
		mod, key, ok := strings.Cut(k, "+")
		if !ok {
			key = mod
		}
		m.Shift = mod == "Shift"
		if mod == "Control" {
			m = control
		}
		if key == "Space" {
			key = " "
		}
		p.KeyDown(key, "", m)
		p.KeyUp(key, "", m)
	}
	press("Tab")
	for i, c := range []struct{ id, key, want string }{
		{"s", "ArrowDown", "0 0 1/1 s"},
		{"s", "ArrowDown", "1 0 2/2 s"},
		{"s", "ArrowDown", "2 0 3/3 s"},
		{"s", "ArrowDown", "3 0 4/4 s"},
		{"s", "ArrowDown", "4 17 5/5 s"},
		{"s", "PageDown", "7 68 6/6 s"},
		{"s", "PageDown", "10 119 7/7 s"},
		{"s", "End", "11 136 8/8 s"},
		{"s", "PageUp", "8 136 9/9 s"},
		{"s", "Home", "0 0 10/10 s"},
		{"s", "ArrowUp", "0 0 10/10 s"},
		{"s", "End", "11 136 11/11 s"},
		{"s", "ArrowUp", "10 136 12/12 s"},
		{"m", "Tab+ArrowDown", "0 0 1/1 m"},
		{"m", "Shift+ArrowDown", "0,1 0 2/2 m"},
		{"m", "Shift+ArrowDown", "0,1,2 0 3/3 m"},
		{"m", "Control+ArrowDown", "0,1,2 0 3/3 m"},
		{"m", "Control+ArrowDown", "0,1,2 17 3/3 m"},
		{"m", "Control+ArrowDown", "0,1,2 34 3/3 m"},
		{"m", "Control+Space", "0,1,2,5 34 4/4 m"},
		{"m", "Shift+End", "0,1,2,5,7,8,9 102 5/5 m"},
		{"m", "ArrowUp", "8 102 6/6 m"},
		{"m", "PageDown", "9 102 7/7 m"},
		{"m", "Shift+PageUp", "5,7,8,9 85 8/8 m"},
		{"m", "Control+Home", "5,7,8,9 0 8/8 m"},
		{"m", "Control+Space", "0,5,7,8,9 0 9/9 m"},
		{"m", "Home", "0 0 10/10 m"},
	} {
		press(c.key)
		if got := listBoxState(p, c.id, counts); got != c.want {
			t.Errorf("%d: #%s after %s: %q, Chrome %q", i, c.id, c.key, got, c.want)
		}
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestListBoxMouseChrome turns the wheel over a list box, presses its
// scroll bar's arrow, thumb and track, drags its thumb, and clicks one of
// its options, then clicks options of a select multiple, alone, with
// Control and with Shift, and checks scrollTop, selection, input and
// change and focus after each, and the pixels, against Chrome 143's
// (zz_loc/lbbar.mjs).
func TestListBoxMouseChrome(t *testing.T) {
	p, want := openListBoxes(t, "listboxinput", "listboxmouse")
	counts := map[string]*[2]int{"w": {}}
	w := p.ElementByID("w")
	w.AddEventListener("input", func(*Event) { counts["w"][0]++ }, ListenerOptions{})
	w.AddEventListener("change", func(*Event) { counts["w"][1]++ }, ListenerOptions{})
	const x = 196
	click := func(x, y float64) {
		p.MouseMove(x, y, Mods{})
		p.MouseDown(x, y, 0, 1, Mods{})
		p.MouseUp(x, y, 0, Mods{})
	}
	drag := func(y0, y1 float64) {
		p.MouseMove(x, y0, Mods{})
		p.MouseDown(x, y0, 0, 1, Mods{})
		p.MouseMove(x, y1, Mods{})
		p.MouseUp(x, y1, 0, Mods{})
	}
	for _, c := range []struct {
		step string
		do   func()
		want string
	}{
		{"wheel 100", func() { p.WheelAt(171, 45, 0, 100, Mods{}) }, " 100 0/0 "},
		{"wheel -40", func() { p.WheelAt(171, 45, 0, -40, Mods{}) }, " 60 0/0 "},
		{"down arrow", func() { click(x, 74) }, " 100 0/0 w"},
		{"thumb press", func() { click(x, 49) }, " 100 0/0 w"},
		{"track", func() { click(x, 62) }, " 140 0/0 w"},
		{"thumb 5", func() { w.ScrollBoxTo(0, 0); drag(37, 42) }, " 91 0/0 w"},
		{"thumb end", func() { drag(42, 72) }, " 272 0/0 w"},
		{"click option", func() { click(171, 40) }, "17 272 1/1 w"},
	} {
		c.do()
		if got := listBoxState(p, "w", counts); got != c.want {
			t.Errorf("after %s: %q, Chrome %q", c.step, got, c.want)
		}
	}
	m := p.ElementByID("m")
	counts["m"] = &[2]int{}
	m.AddEventListener("input", func(*Event) { counts["m"][0]++ }, ListenerOptions{})
	m.AddEventListener("change", func(*Event) { counts["m"][1]++ }, ListenerOptions{})
	for _, c := range []struct {
		m    Mods
		y    float64
		want string
	}{
		{Mods{}, 36, "1 0 1/1 m"},
		{control, 70, "1,3 0 2/2 m"},
		{Mods{Shift: true}, 20, "0,1,2,3 0 3/3 m"},
		{control, 53, "0,1,3 0 4/4 m"},
		{Mods{}, 53, "2 0 5/5 m"},
	} {
		p.MouseMove(90, c.y, c.m)
		p.MouseDown(90, c.y, 0, 1, c.m)
		p.MouseUp(90, c.y, 0, c.m)
		if got := listBoxState(p, "m", counts); got != c.want {
			t.Errorf("after a click at %v with %+v: %q, Chrome %q", c.y, c.m, got, c.want)
		}
	}
	p.MouseMove(400, 150, Mods{})
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestListBoxScriptChrome has scripts select options of a list box and a
// select multiple by selectedIndex, selected, value and scrollTop, and
// checks where each scrolls to show the option its selection ends at and
// the options selected against Chrome 143's (zz_loc/lbscript.mjs), which
// scrolls a task later.
func TestListBoxScriptChrome(t *testing.T) {
	p, _ := openListBoxes(t, "listboxinput", "listboxkeys")
	w, m := p.ElementByID("w"), p.ElementByID("m")
	option := func(s Node, i int) Node {
		o, _ := p.SelectItem(s, false, i)
		return o
	}
	for _, c := range []struct {
		step string
		s    Node
		do   func()
		want string
	}{
		{"w.selectedIndex = 15", w, func() { w.SetSelectedIndex(15) }, "15 204"},
		{"w.options[2].selected = true", w, func() { option(w, 2).SetSelected(true) }, "2 34"},
		{"w.options[19].selected = true", w, func() { option(w, 19).SetSelected(true) }, "19 272"},
		{"w.options[19].selected = false", w, func() { option(w, 19).SetSelected(false) }, " 272"},
		{"m.options[8].selected = true", m, func() { option(m, 8).SetSelected(true) }, "8 85"},
		{"m.options[1].selected = true", m, func() { option(m, 1).SetSelected(true) }, "1,8 85"},
		{"m.options[9].selected = true", m, func() { option(m, 9).SetSelected(true) }, "1,8,9 85"},
		{"m.scrollTop = 0", m, func() { m.ScrollBoxTo(0, 0) }, "1,8,9 0"},
		{"m.options[8].selected = false", m, func() { option(m, 8).SetSelected(false) }, "1,9 85"},
		{"m.selectedIndex = 3", m, func() { m.SetSelectedIndex(3) }, "3 51"},
		// prelude.js sets a select's value by its selectedIndex.
		{`m.value = "m9"`, m, func() { m.SetSelectedIndex(9) }, "9 102"},
	} {
		c.do()
		var sel []string
		for i := range p.SelectLength(c.s, false) {
			if option(c.s, i).Selected() {
				sel = append(sel, fmt.Sprint(i))
			}
		}
		b, _ := c.s.ScrollBox()
		if got := fmt.Sprintf("%s %d", strings.Join(sel, ","), b.Top); got != c.want {
			t.Errorf("after %s: %q, Chrome %q", c.step, got, c.want)
		}
	}
}

// TestListBoxDarkChrome draws list boxes in a dark color scheme, one
// focused by Tab with options selected by the keys, without its focus
// ring, and checks the selection and the pixels against Chrome 143's
// (zz_loc/lbdark.mjs).
func TestListBoxDarkChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controls/listboxdark.html")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("testdata/controls/listboxdark.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open(src, Options{Width: 800, Height: 100, MinHeight: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, k := range []struct {
		key string
		m   Mods
	}{{"Tab", Mods{}}, {"ArrowDown", Mods{}}, {"ArrowDown", Mods{Shift: true}}} {
		p.KeyDown(k.key, "", k.m)
		p.KeyUp(k.key, "", k.m)
	}
	for id, want := range map[string]string{"a": "2,3 0 a", "b": "2 0 a"} {
		if got := listBoxState(p, id, nil); got != want {
			t.Errorf("#%s: %q, Chrome %q", id, got, want)
		}
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestListBoxDragChrome drags the mouse across the options of a select
// multiple and of a list box, clear of the edges where Chrome scrolls them
// as it goes, and checks the options selected, input and change and focus
// after each move, and the pixels, against Chrome 143's
// (zz_loc/lbdrag.mjs).
func TestListBoxDragChrome(t *testing.T) {
	p, want := openListBoxes(t, "listboxinput", "listboxdrag")
	counts := map[string]*[2]int{}
	for _, id := range []string{"m", "w"} {
		c := &[2]int{}
		counts[id] = c
		n := p.ElementByID(id)
		n.AddEventListener("input", func(*Event) { c[0]++ }, ListenerOptions{})
		n.AddEventListener("change", func(*Event) { c[1]++ }, ListenerOptions{})
	}
	for _, c := range []struct {
		id   string
		x    float64
		ys   []float64
		want []string
	}{
		{"m", 90, []float64{36, 50, 36, 52}, []string{"1 0 0/0 m", "1,2 0 0/0 m", "1 0 0/0 m", "1,2 0 0/0 m", "1,2 0 1/1 m"}},
		{"w", 171, []float64{36, 50, 40}, []string{"1 0 0/0 w", "2 0 0/0 w", "1 0 0/0 w", "1 0 1/1 w"}},
	} {
		for i, y := range c.ys {
			p.MouseMove(c.x, y, Mods{})
			if i == 0 {
				p.MouseDown(c.x, y, 0, 1, Mods{})
			}
			if got := listBoxState(p, c.id, counts); got != c.want[i] {
				t.Errorf("#%s at %v: %q, Chrome %q", c.id, y, got, c.want[i])
			}
		}
		y := c.ys[len(c.ys)-1]
		p.MouseUp(c.x, y, 0, Mods{})
		if got, want := listBoxState(p, c.id, counts), c.want[len(c.want)-1]; got != want {
			t.Errorf("#%s released: %q, Chrome %q", c.id, got, want)
		}
	}
	p.MouseMove(400, 150, Mods{})
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestListBoxEnterChrome presses Enter at a list box in a form with a
// submit button, at a menu list in it, and at a select multiple in a form
// with a text field and no button, and checks the clicks and submits each
// fires against Chrome 143's (zz_loc/lbenter.mjs): only the list box
// with a default button submits, by clicking it.
func TestListBoxEnterChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controls/listboxenter.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open(src, Options{Width: 800, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var log []string
	for _, id := range []string{"f", "g"} {
		p.ElementByID(id).AddEventListener("submit", func(e *Event) {
			log = append(log, "submit "+id)
			e.PreventDefault()
		}, ListenerOptions{})
	}
	p.Document().AddEventListener("click", func(e *Event) {
		id, _ := e.Target.Attr("id")
		log = append(log, "click "+id)
	}, ListenerOptions{Capture: true})
	for _, c := range []struct{ id, want string }{{"s", "click go,submit f"}, {"t", ""}, {"u", ""}} {
		p.ElementByID(c.id).Focus()
		p.KeyDown("Enter", "Enter", Mods{})
		p.KeyUp("Enter", "Enter", Mods{})
		if got := strings.Join(log, ","); got != c.want {
			t.Errorf("Enter at #%s: %q, Chrome %q", c.id, got, c.want)
		}
		log = log[:0]
	}
}

// TestListBoxBarHoverChrome moves the mouse over a list box's thumb, which
// Chrome darkens, and checks the pixels against Chrome 143's
// (zz_loc/lbhover.mjs).
func TestListBoxBarHoverChrome(t *testing.T) {
	p, want := openListBoxes(t, "listboxinput", "listboxhover")
	p.MouseMove(196, 37, Mods{})
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestListBoxGroupsChrome lays out list boxes whose optgroups take rows of
// their own, one disabled, with disabled options, right to left too,
// presses keys at one, whose Page Up and Page Down count those rows, and
// clicks its rows, labels as well as options, and checks the options
// selected, scrollTop and focus after each, and the pixels as loaded and
// after, against Chrome 143's (zz_loc/lbgroups.mjs).
func TestListBoxGroupsChrome(t *testing.T) {
	p, loaded := openListBoxes(t, "listboxgroups", "listboxgroups")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), loaded); n > 0 {
		t.Errorf("as loaded, %d pixels unlike Chrome's, first at %v", n, at)
	}
	if got, want := listBoxState(p, "g", nil), "5 51 "; got != want {
		t.Errorf("as loaded: %q, Chrome %q", got, want)
	}
	p.KeyDown("Tab", "", Mods{})
	p.KeyUp("Tab", "", Mods{})
	for i, c := range []struct{ key, want string }{
		{"ArrowDown", "5 51 g"}, {"Home", "0 17 g"}, {"ArrowDown", "1 17 g"}, {"ArrowDown", "2 17 g"},
		{"ArrowDown", "4 34 g"}, {"ArrowUp", "2 34 g"}, {"PageDown", "5 51 g"}, {"PageUp", "2 51 g"},
		{"End", "5 51 g"}, {"PageUp", "2 51 g"}, {"ArrowUp", "1 34 g"},
	} {
		p.KeyDown(c.key, "", Mods{})
		p.KeyUp(c.key, "", Mods{})
		if got := listBoxState(p, "g", nil); got != c.want {
			t.Errorf("%d: after %s: %q, Chrome %q", i, c.key, got, c.want)
		}
	}
	p.ElementByID("g").ScrollBoxTo(0, 0)
	for _, c := range []struct {
		y    float64
		want string
	}{{20, "1 0 g"}, {36, "0 0 g"}, {88, "0 0 g"}} {
		p.MouseMove(40, c.y, Mods{})
		p.MouseDown(40, c.y, 0, 1, Mods{})
		p.MouseUp(40, c.y, 0, Mods{})
		if got := listBoxState(p, "g", nil); got != c.want {
			t.Errorf("after a click at %v: %q, Chrome %q", c.y, got, c.want)
		}
	}
	p.MouseMove(400, 150, Mods{})
	f, err := os.Open("testdata/controls/listboxgroupsinput.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err := png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("after the input, %d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestListBoxDisabledChrome lays out disabled list boxes, which Chrome
// draws at 0.7 opacity, over white, a color and a dark scheme, and list
// boxes with disabled options, some selected, and checks the pixels
// against Chrome 143's.
func TestListBoxDisabledChrome(t *testing.T) {
	p, want := openListBoxes(t, "listboxdisabled", "listboxdisabled")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
	for _, c := range []struct{ id, want string }{{"a", "0.7"}, {"c", "1"}} {
		if got := p.ElementByID(c.id).ComputedStyle("opacity"); got != c.want {
			t.Errorf("#%s's opacity: %s, Chrome %s", c.id, got, c.want)
		}
	}
}

// TestListBoxRingChrome moves the active option of a select multiple off
// its selection with Control and the arrow keys, which rings it, toggles
// it, and clicks another option, which the ring follows while the
// selection is not contiguous, and checks the selection, focus, scrollTop
// and pixels against Chrome 143's (zz_loc/lbring.mjs, lbring2.mjs).
func TestListBoxRingChrome(t *testing.T) {
	p, want := openListBoxes(t, "listboxinput", "listboxring")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	press := func(key string, ctrl bool) {
		var m Mods
		if ctrl {
			m = control
		}
		p.KeyDown(key, "", m)
		p.KeyUp(key, "", m)
	}
	press("Tab", false)
	press("Tab", false)
	press("ArrowDown", false)
	press("ArrowDown", true)
	press("ArrowDown", true)
	check := func(want image.Image, state string) {
		t.Helper()
		if got := listBoxState(p, "m", nil); got != state {
			t.Errorf("#m: %q, Chrome %q", got, state)
		}
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		if n, at := unlikePixels(p.Image(), want); n > 0 {
			t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
		}
	}
	check(want, "0 0 m")
	press(" ", true)
	press("ArrowDown", true)
	p.MouseMove(90, 36, Mods{})
	p.MouseDown(90, 36, 0, 1, Mods{})
	p.MouseUp(90, 36, 0, Mods{})
	p.MouseMove(400, 150, Mods{})
	f, err := os.Open("testdata/controls/listboxring2.png")
	if err != nil {
		t.Fatal(err)
	}
	want, err = png.Decode(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	check(want, "1 0 m")
}

// TestListBoxStyledChrome lays out list boxes whose options have colors
// and backgrounds of their own, selected or not, disabled, in a focused
// list box, whose rules win over the author's, and in a dark scheme, and
// checks the options' computed colors and the pixels against Chrome 143's
// (zz_loc/lbstyled.mjs).
func TestListBoxStyledChrome(t *testing.T) {
	p, want := openListBoxes(t, "listboxstyled", "listboxstyled")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	p.ElementByID("q").Focus()
	chrome := []string{
		"rgb(255, 0, 0) rgba(0, 0, 0, 0)", "rgb(0, 0, 0) rgb(255, 255, 0)", "rgb(0, 128, 0) rgb(255, 255, 0)",
		"rgb(0, 128, 0) rgb(206, 206, 206)", "rgb(0, 0, 0) rgba(0, 0, 0, 0)", "rgb(255, 255, 255) rgb(200, 200, 200)",
		"rgb(255, 255, 255) rgb(25, 103, 210)", "rgb(0, 0, 255) rgba(0, 0, 0, 0)", "rgb(255, 255, 255) rgba(0, 0, 0, 0)",
		"rgb(170, 170, 170) rgb(84, 84, 84)", "rgb(255, 165, 0) rgb(84, 84, 84)", "rgb(255, 255, 255) rgb(0, 0, 128)",
	}
	opts, err := p.Document().QuerySelectorAll("option")
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range opts {
		if got := o.ComputedStyle("color") + " " + o.ComputedStyle("background-color"); i >= len(chrome) || got != chrome[i] {
			t.Errorf("option %d: %q, Chrome %q", i, got, chrome[min(i, len(chrome)-1)])
		}
	}
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestListBoxTypeChrome types letters at a list box and a select multiple
// on a clock it moves past the second after which Chrome starts the
// type-ahead over where its recorder paused, and checks the options
// selected, scrollTop, input and change, focus and the page's scroll
// after each key against Chrome 143's (zz_loc/lbtype.mjs).
func TestListBoxTypeChrome(t *testing.T) {
	p, _ := openListBoxes(t, "listboxtype", "")
	now := 1000.0
	p.SetEventTiming(func() float64 { return now }, nil, nil)
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	counts := map[string]*[2]int{}
	for _, id := range []string{"t", "u"} {
		c := &[2]int{}
		counts[id] = c
		n := p.ElementByID(id)
		n.AddEventListener("input", func(*Event) { c[0]++ }, ListenerOptions{})
		n.AddEventListener("change", func(*Event) { c[1]++ }, ListenerOptions{})
	}
	p.KeyDown("Tab", "", Mods{})
	p.KeyUp("Tab", "", Mods{})
	for i, c := range []struct{ key, want string }{
		{"b", "2 0 0/1 t"}, {"b", "3 0 0/2 t"}, {"b", "2 0 0/3 t"}, {"wait", ""},
		{"c", "5 34 0/4 t"}, {"r", "6 51 0/5 t"}, {"wait", ""}, {"C", "8 85 0/6 t"}, {"a", "8 85 0/7 t"},
		{"wait", ""}, {"d", "7 85 0/8 t"}, {" ", "7 85 0/8 t"}, {"wait", ""}, {" ", "7 85 0/8 t"},
		{"Tab", "1,2 0 0/0 u"}, {"f", "3 0 0/1 u"}, {"ArrowUp", "2 0 1/2 u"}, {"o", "3 0 2/3 u"},
	} {
		if c.key == "wait" {
			now += 1100
			continue
		}
		now += 30
		p.KeyDown(c.key, "", Mods{Shift: c.key == "C"})
		p.KeyUp(c.key, "", Mods{Shift: c.key == "C"})
		id := p.Focused().ID()
		if got := listBoxState(p, id, counts); got != c.want {
			t.Errorf("%d: after %q: %q, Chrome %q", i, c.key, got, c.want)
		}
		if _, y := p.ScrollPosition(); y != 0 {
			t.Errorf("%d: after %q the page scrolled to %v, Chrome 0", i, c.key, y)
		}
	}
}

// TestListBoxPaddedChrome lays out list boxes with padding, one styled
// as Bootstrap's .form-select with a line-height its options do not take,
// one of an author's height and one without its native look, scrolls each
// to its end, and checks their sizes, scrollTop and scrollHeight and the
// pixels against Chrome 143's (zz_loc/lbpadded.mjs).
func TestListBoxPaddedChrome(t *testing.T) {
	p, want := openListBoxes(t, "listboxpadded", "listboxpadded")
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ id, want string }{
		{"a", "200 94.75 60 153 93"}, {"b", "70.796875 82 51 131 80"}, {"c", "58.796875 120 35 153 118"},
	} {
		n := p.ElementByID(c.id)
		r := n.Rects()
		n.ScrollBoxTo(0, 1000)
		b, _ := n.ScrollBox()
		if got := fmt.Sprint(r[0][2], r[0][3], b.Top, b.ScrollH, b.H); got != c.want {
			t.Errorf("#%s: %s, Chrome %s", c.id, got, c.want)
		}
	}
	p.ElementByID("d").ScrollBoxTo(0, 1000)
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	if n, at := unlikePixels(p.Image(), want); n > 0 {
		t.Errorf("%d pixels unlike Chrome's, first at %v", n, at)
	}
}

// TestListBoxRulesChrome lays out list boxes with empty optgroups, which
// take a row of their own, and hr elements, which take html.css's 0.5em
// top margin between rows, and checks the pixels against Chrome 143's and
// that clicks on rows past them, and in their gaps, select as Chrome's do.
func TestListBoxRulesChrome(t *testing.T) {
	shapesChrome(t, "listhr")
	src, err := os.ReadFile("testdata/shapes/listhr.html")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Open(src, Options{Width: 280, Height: 180, MinHeight: 180})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.Render(); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, at := range [][2]float64{{30, 64}, {30, 60}, {30, 100}, {30, 118}, {30, 122}, {30, 10}, {150, 40}, {150, 62}, {150, 90}, {150, 100}, {150, 30}} {
		p.MouseMove(at[0], at[1], Mods{})
		p.MouseDown(at[0], at[1], 0, 1, Mods{})
		p.MouseUp(at[0], at[1], 0, Mods{})
		a, _, _ := strings.Cut(listBoxState(p, "a", nil), " ")
		c, _, _ := strings.Cut(listBoxState(p, "c", nil), " ")
		got = append(got, a+"|"+c)
	}
	if want := "2|1,2 2|1,2 3|1,2 3|1,2 4|1,2 0|1,2 0|1 0|2 0|3 0|3 0|3"; strings.Join(got, " ") != want {
		t.Errorf("after the clicks: %q, Chrome %q", strings.Join(got, " "), want)
	}
}

// TestListBoxAccentsChrome types into a list box whose options start with
// accented letters, letters with strokes, ligatures and other
// compatibility forms and checks the option each sequence selects against
// Chrome 143's, which matches them at ICU's primary strength.
func TestListBoxAccentsChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/controls/listboxaccents.html")
	if err != nil {
		t.Fatal(err)
	}
	want := "ev=1 eco=2 e=1 stras=3 strass=3 fi=4 f=5 full=5 ae=6 ab=-1 o=7 or=7 l=8 lo=8 v=-1 viii=9 et=10 dz=11 dzem=11 de=-1 i=12 is=12 d=-1 -=13"
	var got []string
	for _, f := range strings.Fields(want) {
		seq, _, _ := strings.Cut(f, "=")
		p, err := Open(src, Options{Width: 300, Height: 300})
		if err != nil {
			t.Fatal(err)
		}
		now := 1000.0
		p.SetEventTiming(func() float64 { return now }, nil, nil)
		if err := p.Render(); err != nil {
			t.Fatal(err)
		}
		s := p.ElementByID("s")
		s.Focus()
		for _, c := range seq {
			now += 30
			p.KeyDown(string(c), "", Mods{})
			p.KeyUp(string(c), "", Mods{})
		}
		got = append(got, fmt.Sprintf("%s=%d", seq, s.SelectedIndex()))
		p.Close()
	}
	if g := strings.Join(got, " "); g != want {
		t.Errorf("got  %s\nChrome %s", g, want)
	}
}
