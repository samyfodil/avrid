package host

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// TestStartDrag checks that StartMove and StartResize hand the window
// system the drag, give the MouseUp of the press they took at once, and
// leave out the window system's, should it give it too.
func TestStartDrag(t *testing.T) {
	b := &menuBackend{}
	w := &Window{b: b}
	down := Event{Kind: MouseDown, X: 10, Y: 5}
	up := Event{Kind: MouseUp, X: 10, Y: 5}
	check := func(what string, got []Event, want ...Event) {
		t.Helper()
		if len(got) != 0 || len(want) != 0 {
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %+v, want %+v", what, got, want)
			}
		}
	}

	if err := w.StartMove(); err != nil {
		t.Fatal(err)
	}
	check("with no press", w.Poll(0))
	b.queued = []Event{down}
	check("press", w.Poll(0), down)
	if err := w.StartMove(); err != nil {
		t.Fatal(err)
	}
	if err := w.StartMove(); err != nil {
		t.Fatal(err)
	}
	b.queued = []Event{{Kind: MouseMove, X: 40, Y: 30}}
	check("moving", w.Poll(-1), up, Event{Kind: MouseMove, X: 40, Y: 30})
	b.queued = []Event{{Kind: MouseUp, X: 40, Y: 30}, {Kind: MouseUp, Button: 2}}
	check("the system's release", w.Poll(0), Event{Kind: MouseUp, Button: 2})

	b.queued = []Event{down}
	w.Poll(0)
	if err := w.StartResize(EdgeBottom | EdgeRight); err != nil {
		t.Fatal(err)
	}
	b.queued = []Event{down, up}
	check("resizing, then a click", w.Poll(0), up, down, up)
	if !slices.Equal(b.drags, []Edge{0, 0, 0, EdgeBottom | EdgeRight}) {
		t.Errorf("drags %v", b.drags)
	}
	for _, e := range []Edge{0, EdgeTop | EdgeBottom, EdgeLeft | EdgeRight | EdgeTop, 16} {
		if err := w.StartResize(e); err == nil {
			t.Errorf("resized from edge %d", e)
		}
	}
	if err := w.ToggleMaximize(); err != nil || !slices.Equal(b.done, []Role{Maximize}) {
		t.Errorf("ToggleMaximize did %v, %v", b.done, err)
	}
}

// TestStartDragOut checks that StartDrag hands the window system what a
// page drags out, as Chrome puts it to its exchange data, only while the
// main button is held, and gives the press's MouseUp at once.
func TestStartDragOut(t *testing.T) {
	b := &menuBackend{}
	w := &Window{b: b}
	abs, err := filepath.Abs("f.txt")
	if err != nil {
		t.Fatal(err)
	}
	d := DragData{Items: []DragItem{{Type: "text/uri-list", Data: "#c\nnot a url\nhttps://a.test/x\nhttps://b.test/"}, {Type: "text/html", Data: "<a>x</a>"}},
		Files: []string{"rel.txt", abs}}
	if err := w.StartDrag(d, "copyMove"); err == nil {
		t.Error("a drag out with no press")
	}
	b.queued = []Event{{Kind: MouseDown, X: 3, Y: 4}}
	w.Poll(0)
	if err := w.StartDrag(d, "copyMove"); err != nil {
		t.Fatal(err)
	}
	if err := w.StartDrag(d, "all"); err == nil {
		t.Error("a second drag out of the press")
	}
	want := offer{text: "https://a.test/x", url: "https://a.test/x", hasText: true, html: "<a>x</a>", hasHTML: true, files: []string{abs}}
	if !reflect.DeepEqual(b.offers, []offer{want}) || !slices.Equal(b.ops, []int{opCopy | opMove}) {
		t.Errorf("offered %+v %v, want %+v copy and move", b.offers, b.ops, want)
	}
	if got := w.Poll(0); !reflect.DeepEqual(got, []Event{{Kind: MouseUp, X: 3, Y: 4}}) {
		t.Errorf("after the drag started: %+v", got)
	}
	for v, want := range map[string]int{"": 7, "uninitialized": 7, "none": 0, "link": opLink, "copyLink": opCopy | opLink, "linkMove": opLink | opMove} {
		if got := opsAllowed(v); got != want {
			t.Errorf("opsAllowed(%q) = %d, want %d", v, got, want)
		}
	}
}
