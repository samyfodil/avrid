package browser

import (
	"context"
	"fmt"
	"testing"
)

// TestOverscrollBehaviorChrome checks overscroll-behavior against Chrome
// 143: a wheel over a box scrolled to its end goes on to the page unless
// the box's overscroll-behavior along the wheel's axis is contain or none,
// which it is not for a box the wheel does not scroll; and its computed
// values.
func TestOverscrollBehaviorChrome(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		osb, overflow, scrollY, computed, block string
	}{
		{"auto", "auto", "100", "auto", "auto"},
		{"contain", "auto", "0", "contain", "contain"},
		{"none", "auto", "0", "none", "none"},
		{"auto contain", "auto", "0", "auto contain", "contain"},
		{"contain auto", "auto", "100", "contain auto", "auto"},
		{"contain", "hidden", "100", "contain", "contain"},
		{"contain", "visible", "100", "contain", "contain"},
	} {
		page := fmt.Sprintf(`<!doctype html><body style="margin:0;height:3000px"><div id=b style="width:200px;height:100px;overflow:%s;overscroll-behavior:%s"><div style="height:300px"></div></div>`, c.overflow, c.osb)
		p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": page})
		if _, err := p.Goto(ctx, srv.URL+"/", GotoOptions{}); err != nil {
			t.Fatal(err)
		}
		evalString(t, p, `() => { document.getElementById('b').scrollTop = 1e6; return '' }`, nil)
		m := p.Mouse()
		if err := m.Move(ctx, 50, 50); err != nil {
			t.Fatal(err)
		}
		if err := m.Wheel(ctx, 0, 100); err != nil {
			t.Fatal(err)
		}
		got := evalString(t, p, `() => [scrollY, getComputedStyle(document.getElementById('b')).overscrollBehavior, getComputedStyle(document.getElementById('b')).overscrollBehaviorBlock].join(' | ')`, nil)
		if want := c.scrollY + " | " + c.computed + " | " + c.block; got != want {
			t.Errorf("%s, overflow %s: %s, want %s", c.osb, c.overflow, got, want)
		}
	}
}
