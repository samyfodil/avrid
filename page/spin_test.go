package page

import (
	"strings"
	"testing"
	"time"
)

// TestSpinButtonHeld holds a number input's spin button: it steps once
// pressed, again repeatDelay later, then every repeatEvery, down once the
// mouse is over the lower half, wherever it is across, and fires change
// once released; the page animates while it is held, to time the
// repeats.
func TestSpinButtonHeld(t *testing.T) {
	p := openScrolled(t, `<body style="margin:8px"><input id=n type=number value=5>`, 300, 200)
	n := p.ElementByID("n")
	var events []string
	for _, typ := range []string{"input", "change"} {
		n.AddEventListener(typ, func(e *Event) { events = append(events, e.Type+" "+n.Value()) }, ListenerOptions{})
	}
	x, y, w, h, _ := n.Bounds()
	sx := x + w - 2 - 2 - 7
	p.MouseMove(sx, y+h/2-3, Mods{})
	p.MouseDown(sx, y+h/2-3, 0, 1, Mods{})
	if n.Value() != "6" || p.Focused() != n || !p.Animating() {
		t.Fatalf("pressed: value %q, focused %v, animating %v", n.Value(), p.Focused() == n, p.Animating())
	}
	p.SetTime(repeatDelay - time.Millisecond)
	if n.Value() != "6" {
		t.Fatalf("held, it stepped too soon, to %q", n.Value())
	}
	p.SetTime(repeatDelay + repeatEvery)
	if n.Value() != "8" {
		t.Fatalf("held, it stepped to %q, want 8", n.Value())
	}
	p.MouseMove(sx+100, y+h/2+3, Mods{})
	p.SetTime(repeatDelay + 2*repeatEvery)
	if n.Value() != "7" {
		t.Fatalf("held over the lower half, it stepped to %q, want 7", n.Value())
	}
	p.MouseUp(sx+100, y+h/2+3, 0, Mods{})
	p.SetTime(time.Second)
	if n.Value() != "7" || p.Animating() {
		t.Fatalf("released: value %q, animating %v", n.Value(), p.Animating())
	}
	want := "input 6,input 7,input 8,input 7,change 7"
	if got := strings.Join(events, ","); got != want {
		t.Fatalf("events %s, want %s", got, want)
	}
}
