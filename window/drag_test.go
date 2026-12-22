package window

import (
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
