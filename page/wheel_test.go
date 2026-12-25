package page

import (
	"testing"
	"time"
)

// TestWheelTurnAnimates turns a mouse's wheel over a box that scrolls:
// each notch eases the box along over the frames after it, as Chrome's
// do, while WheelAt, a touchpad's exact scroll, moves it at once.
func TestWheelTurnAnimates(t *testing.T) {
	p := openScrolled(t, boxSrc("auto", "", ""), 300, 250)
	b := p.ElementByID("b")
	top := func() int { sb, _ := b.ScrollBox(); return sb.Top }
	p.AnimateScrolls(0)
	p.WheelTurned(100, 100, 0, 100, Mods{}, true)
	if got := top(); got != 0 {
		t.Fatalf("the notch scrolled the box to %d at once", got)
	}
	if !p.Animating() {
		t.Fatal("the page does not ask for frames while the box glides")
	}
	p.AnimateScrolls(100 * time.Millisecond)
	if got := top(); got != 50 {
		t.Errorf("halfway through the notch's 200ms, the box is at %d, want 50", got)
	}
	p.AnimateScrolls(250 * time.Millisecond)
	if got := top(); got != 100 || p.Animating() {
		t.Errorf("after the notch, the box is at %d (animating %v), want 100", got, p.Animating())
	}
	if _, y := p.ScrollPosition(); y != 0 {
		t.Errorf("the viewport scrolled to %v", y)
	}
	p.WheelAt(100, 100, 0, -30, Mods{})
	if got := top(); got != 70 {
		t.Errorf("WheelAt scrolled the box to %d, want 70 at once", got)
	}
}

// TestWheelTurnLatches checks a turn of the wheel stays with the box it
// began on once the box can go no farther, as Chrome latches it, and that
// the next turn goes on to the viewport.
func TestWheelTurnLatches(t *testing.T) {
	p := openScrolled(t, boxSrc("auto", "", ""), 300, 250)
	b := p.ElementByID("b")
	sb, _ := b.ScrollBox()
	end := sb.ScrollH - sb.H
	b.ScrollBoxTo(0, float64(end-20))
	p.AnimateScrolls(0)
	p.WheelTurned(100, 100, 0, 100, Mods{}, true)
	p.WheelTurned(100, 100, 0, 100, Mods{}, false)
	p.AnimateScrolls(time.Second)
	if sb, _ := b.ScrollBox(); sb.Top != end {
		t.Fatalf("the box is at %d, want its end %d", sb.Top, end)
	}
	if _, y := p.ScrollPosition(); y != 0 {
		t.Fatalf("the turn latched to the box scrolled the viewport to %v", y)
	}
	p.WheelTurned(100, 100, 0, 100, Mods{}, true)
	p.AnimateScrolls(2 * time.Second)
	if _, y := p.ScrollPosition(); y != 100 {
		t.Fatalf("the next turn scrolled the viewport to %v, want 100", y)
	}
}

// TestWheelTurnBack checks a turn that scrolled nothing, up at the top,
// latches anew as it turns back down, as Chrome's does.
func TestWheelTurnBack(t *testing.T) {
	p := openScrolled(t, boxSrc("auto", "", ""), 300, 250)
	b := p.ElementByID("b")
	p.AnimateScrolls(0)
	p.WheelTurned(100, 100, 0, -100, Mods{}, true)
	p.WheelTurned(100, 100, 0, 100, Mods{}, false)
	p.AnimateScrolls(time.Second)
	if sb, _ := b.ScrollBox(); sb.Top != 100 {
		t.Fatalf("turned back down, the box is at %d, want 100", sb.Top)
	}
}

// TestWheelTurnStopped checks a script's scroll stops the wheel's
// animation of a box where the script puts it, as in Blink.
func TestWheelTurnStopped(t *testing.T) {
	p := openScrolled(t, boxSrc("auto", "", ""), 300, 250)
	b := p.ElementByID("b")
	p.AnimateScrolls(0)
	p.WheelTurned(100, 100, 0, 100, Mods{}, true)
	p.AnimateScrolls(50 * time.Millisecond)
	b.ScrollBoxTo(0, 10)
	p.AnimateScrolls(time.Second)
	if sb, _ := b.ScrollBox(); sb.Top != 10 || p.Animating() {
		t.Fatalf("the box is at %d (animating %v), want 10 where the script put it", sb.Top, p.Animating())
	}
}

// TestWheelRegions checks the regions of a page with a box that scrolls
// down but not up, and a listener that may cancel the wheel.
func TestWheelRegions(t *testing.T) {
	p := openScrolled(t, boxSrc("auto", "", ""), 300, 250)
	rs := p.WheelRegions(nil)
	if len(rs) != 1 || rs[0].Up || !rs[0].Down || rs[0].Always || rs[0].X0 != 20 || rs[0].Y0 != 20 {
		t.Fatalf("regions %+v, want the box's, down only", rs)
	}
	p.DocumentElement().AddEventListener("wheel", func(*Event) {}, ListenerOptions{})
	rs = p.WheelRegions(nil)
	if len(rs) != 2 || !rs[0].Always || rs[0].X1 != 300 {
		t.Fatalf("regions %+v, want the whole viewport first", rs)
	}
}

// TestKeysAnimate checks a scroll the keys ask for eases the viewport
// over 150ms, as Chrome's does, a key pressed while it runs moves its end
// on, and it ends as the frame after its last step renders.
func TestKeysAnimate(t *testing.T) {
	p := openScrolled(t, boxSrc("auto", "", ""), 300, 250)
	y := func() float64 { _, y := p.ScrollPosition(); return y }
	p.AnimateScrolls(0)
	p.KeyDown("ArrowDown", "ArrowDown", Mods{})
	if got := y(); got != 0 {
		t.Fatalf("the key scrolled the viewport to %v at once", got)
	}
	p.AnimateScrolls(75 * time.Millisecond)
	if got := y(); got != 20 {
		t.Errorf("halfway through the key's 150ms, the viewport is at %v, want 20", got)
	}
	p.KeyDown("ArrowDown", "ArrowDown", Mods{})
	p.AnimateScrolls(time.Second)
	if got := y(); got != 80 {
		t.Errorf("after two keys, the viewport is at %v, want 80", got)
	}
	if p.ScrollEnds(p.Document()) || len(p.EndedScrolls()) > 0 {
		t.Error("the scroll ended as the frame its last step shows")
	}
	p.AnimateScrolls(time.Second + 16*time.Millisecond)
	if ns := p.EndedScrolls(); len(ns) != 1 || ns[0] != p.Document() || p.Animating() {
		t.Errorf("the next frame ends the scrolls of %v (animating %v), want the document's", ns, p.Animating())
	}
}

// TestSmoothScroll checks a script's smooth scroll waits for the next
// frame, then glides as Chrome's does, 290px of 340 150ms on, and ends
// as the frame after it comes to rest renders.
func TestSmoothScroll(t *testing.T) {
	p := openScrolled(t, boxSrc("auto", "", ""), 300, 250)
	y := func() float64 { _, y := p.ScrollPosition(); return y }
	p.AnimateScrolls(0)
	p.Scrolling(ScrollSmooth, func() { p.ScrollTo(0, 340) })
	if got := y(); got != 0 {
		t.Fatalf("the scroll moved to %v at once", got)
	}
	p.AnimateScrolls(10 * time.Millisecond)
	if got := y(); got != 0 {
		t.Errorf("the scroll moved to %v as its first frame began", got)
	}
	p.AnimateScrolls(160 * time.Millisecond)
	if got := y(); got < 288 || got > 292 {
		t.Errorf("150ms on, the scroll is at %v, Chrome's at 290", got)
	}
	p.AnimateScrolls(330 * time.Millisecond)
	if got := y(); got != 340 {
		t.Errorf("the scroll came to rest at %v, want 340", got)
	}
	p.AnimateScrolls(346 * time.Millisecond)
	if ns := p.EndedScrolls(); len(ns) != 1 || ns[0] != p.Document() {
		t.Errorf("the scrolls of %v ended, want the document's", ns)
	}
}

// TestSmoothScrollIntoView checks a smooth scrollIntoView glides each
// box and viewport it moves to where an instant one puts them.
func TestSmoothScrollIntoView(t *testing.T) {
	where := func(b ScrollBehavior) (int, float64) {
		p := openScrolled(t, boxSrc("auto", "#b{margin-top:600px}", ""), 300, 250)
		el := p.ElementByID("b").FirstChild()
		for el.Type() != ElementNode {
			el = el.NextSibling()
		}
		for range 6 {
			el = el.NextSibling()
			for el.Type() != ElementNode {
				el = el.NextSibling()
			}
		}
		p.AnimateScrolls(0)
		p.Scrolling(b, func() { el.ScrollIntoView(ScrollStart, ScrollNearest) })
		if b == ScrollSmooth {
			if sb, _ := p.ElementByID("b").ScrollBox(); sb.Top != 0 {
				t.Errorf("the box moved to %d at once", sb.Top)
			}
			p.AnimateScrolls(time.Millisecond)
			p.AnimateScrolls(2 * time.Second)
		}
		sb, _ := p.ElementByID("b").ScrollBox()
		_, y := p.ScrollPosition()
		return sb.Top, y
	}
	bi, vi := where(ScrollInstant)
	bs, vs := where(ScrollSmooth)
	if bi == 0 || vi == 0 || bs != bi || vs != vi {
		t.Errorf("smooth, the box and viewport came to %d %v; instant, to %d %v", bs, vs, bi, vi)
	}
}
