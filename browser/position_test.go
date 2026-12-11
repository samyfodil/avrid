package browser

import (
	"context"
	"testing"
)

// TestPositionPrintChrome checks background-position, mask-position and
// object-position against Chrome 143: as the style attribute serializes
// them, a position of one value as two, and computed, where an axis given
// as a length alone, zero too, is in px and one with a keyword or a
// percentage is a percentage, for each layer; mask-position and
// object-position refuse three values, the mask shorthand takes them.
func TestPositionPrintChrome(t *testing.T) {
	p, srv := newAutomated(t, ContextOptions{Width: 400, Height: 300}, map[string]string{"/": `<!doctype html><div id=d></div><div id=l style="background-image: linear-gradient(red, red), none, none; mask-image: linear-gradient(red, red), none; background-position: 0 0, right 5px top, 3px; mask-position: 0 0, left 2px bottom 0"></div>`})
	if _, err := p.Goto(context.Background(), srv.URL+"/", GotoOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ v, want string }{
		{"0 0", "0px 0px | 0px 0px | 0px | 0px | 0px 0px | 0px 0px"},
		{"0px 0", "0px 0px | 0px 0px | 0px | 0px | 0px 0px | 0px 0px"},
		{"0 0%", "0px 0% | 0px 0% | 0px | 0% | 0px 0% | 0px 0%"},
		{"0% 0", "0% 0px | 0% 0px | 0% | 0px | 0% 0px | 0% 0px"},
		{"left top", "left top | 0% 0% | 0% | 0% | 0% 0% | 0% 0%"},
		{"center", "center center | 50% 50% | 50% | 50% | 50% 50% | 50% 50%"},
		{"10px", "10px center | 10px 50% | 10px | 50% | 10px 50% | 10px 50%"},
		{"right 0 top 0", "right 0px top 0px | 100% 0px | 100% | 0px | 100% 0px | 100% 0px"},
		{"right 10px bottom 0px", "right 10px bottom 0px | calc(100% - 10px) 100% | calc(100% - 10px) | 100% | calc(100% - 10px) 100% | calc(100% - 10px) 100%"},
		{"left 0 top 5px", "left 0px top 5px | 0px 5px | 0px | 5px | 0px 5px | 0px 5px"},
		{"0 0, 1px 2%", "0px 0px, 1px 2% | 0px 0px | 0px | 0px | 0px 0px | 0px 0px"},
		{"top", "center top | 50% 0% | 50% | 0% | 50% 0% | 50% 0%"},
		{"right 0px top", "right 0px top | 100% 0% | 100% | 0% | 0% 0% | 50% 50%"},
		{"calc(0px) 0", "calc(0px) 0px | 0px 0px | 0px | 0px | 0px 0px | 0px 0px"},
		{"left", "left center | 0% 50% | 0% | 50% | 0% 50% | 0% 50%"},
		{"right 10px top 5%", "right 10px top 5% | calc(100% - 10px) 5% | calc(100% - 10px) | 5% | calc(100% - 10px) 5% | calc(100% - 10px) 5%"},
		{"center, 10px top", "center center, 10px top | 50% 50% | 50% | 50% | 50% 50% | 50% 50%"},
	} {
		got := evalString(t, p, `v => { const d = document.getElementById('d'); d.style.cssText = ''; d.style.backgroundPosition = v; d.style.maskPosition = v; d.style.objectPosition = v.split(',')[0]; const c = getComputedStyle(d); return [d.style.backgroundPosition, c.backgroundPosition, c.backgroundPositionX, c.backgroundPositionY, c.maskPosition, c.objectPosition].join(' | ') }`, c.v)
		if got != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.v, got, c.want)
		}
	}
	got := evalString(t, p, `() => { const d = document.getElementById('d'); d.style.cssText = 'background-position: calc(0px + 0%) 0'; return getComputedStyle(d).backgroundPosition }`, nil)
	if want := "0% 0px"; got != want {
		t.Errorf("calc(0px + 0%%) 0: %s, want %s", got, want)
	}
	got = evalString(t, p, `() => { const d = document.getElementById('d'); const out = []; for (const prop of ['mask-position', 'object-position']) { d.style.cssText = ''; d.style.setProperty(prop, 'right 10px top'); out.push(d.style.getPropertyValue(prop)) } return out.join(' | ') }`, nil)
	if want := " | "; got != want {
		t.Errorf("three values: %q, want %q", got, want)
	}
	got = evalString(t, p, `() => { const d = document.getElementById('d'); d.style.cssText = 'mask: linear-gradient(red, red) left 5px top'; return getComputedStyle(d).maskPosition }`, nil)
	if want := "5px 0%"; got != want {
		t.Errorf("mask shorthand of three values: %q, want %q", got, want)
	}
	got = evalString(t, p, `() => { const l = document.getElementById('l'), c = getComputedStyle(l); return [c.backgroundPosition, c.backgroundPositionX, c.backgroundPositionY, c.maskPosition, l.style.backgroundPosition, l.style.maskPosition].join(' | ') }`, nil)
	if want := "0px 0px, calc(100% - 5px) 0%, 3px 50% | 0px, calc(100% - 5px), 3px | 0px, 0%, 50% | 0px 0px, 2px 100% | 0px 0px, right 5px top, 3px center | 0px 0px, left 2px bottom 0px"; got != want {
		t.Errorf("layers:\n got %s\nwant %s", got, want)
	}
}
