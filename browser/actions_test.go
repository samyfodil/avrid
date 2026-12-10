package browser

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// TestActionsChrome acts on testdata/actions/events.html as its steps
// file has Chrome 143 act on it, through CDP's input as Playwright sends
// it for each action, and checks the events the page records against
// Chrome's in events.want. The steps focus the select before choosing,
// as Chrome's choice by key needs, and leave out the key events of that
// choice.
func TestActionsChrome(t *testing.T) {
	src, err := os.ReadFile("testdata/actions/events.html")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/actions/events.want")
	if err != nil {
		t.Fatal(err)
	}
	p, srv := newAutomated(t, ContextOptions{Width: 800, Height: 600}, map[string]string{"/": string(src)})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ref := func(what string) string { return refNamed(t, snap, what) }
	b, tf, ta, s, c, h, far := ref(`button "Push"`), ref(`textbox "Name"`), ref(`textbox "Notes"`), ref(`combobox "Plan"`),
		ref(`checkbox "Agree"`), ref(`button "Hover me"`), ref(`button "Far"`)
	mark := func(m string) { eval(t, p, "mark('"+m+"')") }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mark("click b")
	must(p.Click(ctx, b))
	mark("fill t hi")
	must(p.Fill(ctx, tf, "hi"))
	mark("fill t empty")
	must(p.Fill(ctx, tf, ""))
	mark("press t Control+a")
	must(p.Press(ctx, tf, "Control+a"))
	mark("press t Shift+A")
	must(p.Press(ctx, tf, "Shift+A"))
	mark("press t Tab")
	must(p.Press(ctx, tf, "Tab"))
	mark("fill t lines")
	must(p.Fill(ctx, tf, "x\ny"))
	mark("fill ta")
	must(p.Fill(ctx, ta, "a\nb"))
	mark("select s Two")
	eval(t, p, "s.focus()")
	if v, err := p.SelectOption(ctx, s, "Two"); err != nil || !slices.Equal(v, []string{"2"}) {
		t.Fatalf("select option: %v, %v", v, err)
	}
	mark("select s Two again")
	if v, err := p.SelectOption(ctx, s, "2"); err != nil || !slices.Equal(v, []string{"2"}) {
		t.Fatalf("select option again: %v, %v", v, err)
	}
	mark("check c")
	must(p.Check(ctx, c))
	must(p.Check(ctx, c))
	mark("hover h")
	must(p.Hover(ctx, h))
	mark("click far")
	must(p.Click(ctx, far))
	var got string
	if err := json.Unmarshal([]byte(eval(t, p, "result()")), &got); err != nil {
		t.Fatal(err)
	}
	g, w := strings.Split(got, "\n"), strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	for i := range max(len(g), len(w)) {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			t.Errorf("line %d: got %q, want %q", i+1, gl, wl)
		}
	}
}

// TestActionWaits checks that an action waits for its element to become
// visible and enabled, and to stop being covered, and fails naming what
// it waited for once its timeout passes; that Check fails on what is not
// a checkbox; and that Fill refuses editable content and inputs without
// text.
func TestActionWaits(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{ActionTimeout: 2 * time.Second}, map[string]string{"/": `<!doctype html>
<button id=late style="visibility:hidden" onclick="this.textContent='clicked'">Late</button>
<button id=off disabled onclick="this.textContent='clicked'">Off</button>
<button id=under onclick="this.textContent='clicked'">Under</button>
<div id=cover style="position:fixed;inset:0"></div>
<div contenteditable aria-label="Editor" role=textbox>text</div>
<input type=checkbox aria-label="Box"><input type=file aria-label="File">
<script>
setTimeout(() => late.style.visibility = 'visible', 300);
setTimeout(() => off.disabled = false, 300);
setTimeout(() => cover.remove(), 300);
</script>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Off", "Under"} {
		if err := p.Click(ctx, refNamed(t, snap, `button "`+name+`"`)); err != nil {
			t.Fatalf("click %s: %v", name, err)
		}
	}
	if got := eval(t, p, "[off.textContent, under.textContent].join()"); got != `"clicked,clicked"` {
		t.Errorf("after the clicks: %s", got)
	}
	// Late is out of the tree while hidden, so the snapshot gave no ref:
	// take one now.
	snap, err = p.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	late := refNamed(t, snap, `button "Late"`)
	eval(t, p, "late.style.visibility = 'hidden'")
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if err := p.Click(short, late); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "not visible") {
		t.Errorf("a click on a hidden button: %v", err)
	}
	if err := p.Check(ctx, refNamed(t, snap, `button "Late"`)); err == nil || !strings.Contains(err.Error(), "not a checkbox") {
		t.Errorf("checking a button: %v", err)
	}
	if err := p.Fill(ctx, refNamed(t, snap, `textbox "Editor"`), "x"); err != nil {
		t.Errorf("filling editable content: %v", err)
	} else if got := eval(t, p, "document.querySelector('[contenteditable]').innerHTML"); got != `"x"` {
		t.Errorf("editable content filled with x: %s", got)
	}
	if err := p.Fill(ctx, refNamed(t, snap, `button "File"`), "x"); err == nil || !strings.Contains(err.Error(), "cannot be filled") {
		t.Errorf("filling a file input: %v", err)
	}
}

// TestActionNavigates checks that a click on a link returns once the
// navigation it starts has committed, so the snapshot after it is of the
// new document.
func TestActionNavigates(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{}, map[string]string{"/": `<!doctype html><a href="/next">Next</a>`,
		"/next": `<!doctype html><title>Next</title><h1>Arrived</h1>`})
	ctx := context.Background()
	if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Click(ctx, refNamed(t, snap, `link "Next"`)); err != nil {
		t.Fatal(err)
	}
	if u, err := p.URL(ctx); err != nil || u != srv.URL+"/next" {
		t.Errorf("URL after the click: %s, %v", u, err)
	}
}

// TestParsePress checks the key names Press takes.
func TestParsePress(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"Enter", "down Enter Enter|up Enter Enter"},
		{"a", "down a KeyA|up a KeyA"},
		{"KeyA", "down a KeyA|up a KeyA"},
		{"A", "down A KeyA|up A KeyA"},
		{"Shift+a", "down Shift ShiftLeft shift|down A KeyA shift|up A KeyA shift|up Shift ShiftLeft"},
		{"Control+Shift+ArrowLeft", "down Control ControlLeft ctrl|down Shift ShiftLeft ctrl shift|down ArrowLeft ArrowLeft ctrl shift|" +
			"up ArrowLeft ArrowLeft ctrl shift|up Shift ShiftLeft ctrl|up Control ControlLeft"},
		{"+", "down + Equal|up + Equal"},
		{"Shift++", "down Shift ShiftLeft shift|down + Equal shift|up + Equal shift|up Shift ShiftLeft"},
		{"!", "down ! Digit1|up ! Digit1"},
		{"é", "down é |up é "},
		{"Space", "down   Space|up   Space"},
	} {
		k, err := parsePress(c.name)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		var got []string
		evs, _ := k.events(window.Mods{})
		for _, e := range evs {
			s := "down"
			if e.Kind == window.KeyUp {
				s = "up"
			}
			s += " " + e.Key + " " + e.Code
			if e.Mods.Ctrl {
				s += " ctrl"
			}
			if e.Mods.Shift {
				s += " shift"
			}
			got = append(got, s)
		}
		if g := strings.Join(got, "|"); g != c.want {
			t.Errorf("%s: %s, want %s", c.name, g, c.want)
		}
	}
	for _, bad := range []string{"Nope", "Hyper+a", "Control+"} {
		if _, err := parsePress(bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}
