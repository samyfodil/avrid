package host

import (
	"image"
	"runtime"
	"slices"
	"testing"
	"time"
)

// menuBackend is a backend whose poll returns what is queued, keeping the
// menu it was given and the roles it was asked to do.
type menuBackend struct {
	offers []offer
	ops    []int
	queued []Event
	items  []MenuItem
	done   []Role
	drags  []Edge
}

func (b *menuBackend) poll(_ time.Duration, into []Event) []Event {
	into = append(into, b.queued...)
	b.queued = nil
	return into
}
func (b *menuBackend) show(*image.RGBA, image.Point) error { return nil }
func (b *menuBackend) setTitle(string) error               { return nil }
func (b *menuBackend) setIcon(*image.NRGBA) error          { return nil }
func (b *menuBackend) setCursor(string) error              { return nil }
func (b *menuBackend) setFullscreen(bool) error            { return nil }
func (b *menuBackend) size() (int, int)                    { return 1, 1 }
func (b *menuBackend) setSize(int, int) error              { return nil }
func (b *menuBackend) setSizeLimits(_, _ [2]int) error     { return nil }
func (b *menuBackend) position() (int, int, error)         { return 0, 0, nil }
func (b *menuBackend) setPosition(int, int) error          { return nil }
func (b *menuBackend) center() error                       { return nil }
func (b *menuBackend) close() error                        { return nil }
func (b *menuBackend) wake()                               {}
func (b *menuBackend) setMenu(items []MenuItem) error      { b.items = items; return nil }
func (b *menuBackend) do(r Role) error                     { b.done = append(b.done, r); return nil }
func (b *menuBackend) drag(e Edge) error                   { b.drags = append(b.drags, e); return nil }
func (b *menuBackend) dragOut(o offer, ops int) error {
	b.offers = append(b.offers, o)
	b.ops = append(b.ops, ops)
	return nil
}

func TestParseKey(t *testing.T) {
	cmd := Mods{Ctrl: true}
	if runtime.GOOS == "darwin" {
		cmd = Mods{Meta: true}
	}
	for s, want := range map[string]shortcut{
		"Ctrl+S":            {Mods{Ctrl: true}, "s"},
		"CmdOrCtrl+Shift+Z": {Mods{Ctrl: cmd.Ctrl, Meta: cmd.Meta, Shift: true}, "z"},
		"Alt+F4":            {Mods{Alt: true}, "F4"},
		"Ctrl+Plus":         {Mods{Ctrl: true}, "+"},
		"Ctrl++":            {Mods{Ctrl: true}, "+"},
		"Option+Cmd+Esc":    {Mods{Alt: true, Meta: true}, "Escape"},
		"F11":               {Mods{}, "F11"},
	} {
		if got, ok := parseKey(s); !ok || got != want {
			t.Errorf("%q: %+v, %v, want %+v", s, got, ok, want)
		}
	}
	for _, s := range []string{"", "Hyper+S", "Ctrl+"} {
		if _, ok := parseKey(s); ok {
			t.Errorf("%q parsed", s)
		}
	}
}

// TestMenuChosen checks what a window makes of its menu's events: an
// item's ID for its number, a typed role's keys, a role done, and a
// shortcut's KeyDown as the item's choosing, its KeyUp left out.
func TestMenuChosen(t *testing.T) {
	b := &menuBackend{}
	w := &Window{b: b}
	if err := w.SetMenu([]MenuItem{
		{Label: "&File", Items: []MenuItem{
			{Label: "Save", ID: 7, Key: "Ctrl+S"},
			{Separator: true},
			{Label: "Off", ID: 8, Key: "Ctrl+O", Disabled: true},
		}},
		{Label: "Edit", Items: []MenuItem{{Label: "Copy", Role: Copy}, {Label: "Min", Role: Minimize, Key: "Ctrl+M"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(b.items) != 2 || b.items[1].Items[0].Key != "CmdOrCtrl+C" {
		t.Fatalf("the backend got %+v", b.items)
	}
	// Numbered File 0, Save 1, separator 2, Off 3, Edit 4, Copy 5, Min 6.
	cmd := Mods{Ctrl: true}
	if runtime.GOOS == "darwin" {
		cmd = Mods{Meta: true}
	}
	b.queued = []Event{
		{Kind: Menu, Item: 1},
		{Kind: Menu, Item: 3},
		{Kind: KeyDown, Key: "s", Code: "KeyS", Mods: Mods{Ctrl: true}},
		{Kind: KeyUp, Key: "s", Code: "KeyS", Mods: Mods{Ctrl: true}},
		{Kind: KeyDown, Key: "o", Code: "KeyO", Mods: Mods{Ctrl: true}},
		{Kind: KeyDown, Key: "c", Code: "KeyC", Mods: cmd},
		{Kind: KeyDown, Key: "m", Code: "KeyM", Mods: Mods{Ctrl: true}},
		{Kind: KeyUp, Key: "m", Code: "KeyM", Mods: Mods{Ctrl: true}},
		{Kind: Menu, Item: 5},
		{Kind: Menu, Item: 6},
	}
	got := w.Poll(0)
	want := []Event{
		{Kind: Menu, Item: 7},
		{Kind: Menu, Item: 7},
		{Kind: KeyDown, Key: "o", Code: "KeyO", Mods: Mods{Ctrl: true}},
		{Kind: KeyDown, Key: "c", Code: "KeyC", Mods: cmd},
		{Kind: KeyDown, Key: "c", Code: "KeyC", Mods: cmd},
		{Kind: KeyUp, Key: "c", Code: "KeyC", Mods: cmd},
	}
	if !slices.EqualFunc(got, want, func(a, b Event) bool {
		return a.Kind == b.Kind && a.Item == b.Item && a.Key == b.Key && a.Code == b.Code && a.Mods == b.Mods
	}) {
		t.Errorf("events:\n%+v\nwant\n%+v", got, want)
	}
	if !slices.Equal(b.done, []Role{Minimize, Minimize}) {
		t.Errorf("done %v, want Minimize twice", b.done)
	}
	// Shift changes a letter's key; its physical key matches.
	w.SetMenu([]MenuItem{{Label: "M", Items: []MenuItem{{Label: "Redo", ID: 3, Key: "Ctrl+Shift+Z"}}}})
	b.queued = []Event{{Kind: KeyDown, Key: "Z", Code: "KeyZ", Mods: Mods{Ctrl: true, Shift: true}}}
	if got := w.Poll(0); len(got) != 1 || got[0].Kind != Menu || got[0].Item != 3 {
		t.Errorf("Ctrl+Shift+Z: %+v", got)
	}
	w.SetMenu(nil)
	b.queued = []Event{{Kind: KeyDown, Key: "z", Code: "KeyZ", Mods: Mods{Ctrl: true, Shift: true}}}
	if got := w.Poll(0); len(got) != 1 || got[0].Kind != KeyDown {
		t.Errorf("with no menu: %+v", got)
	}
}
