package browser

import (
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/samyfodil/avrid/window"
)

// A usKey is a key of a US keyboard: its key value without and with Shift,
// and its code, as UI Events names them.
type usKey struct{ key, shifted, code string }

// keys are the keys by the names Press takes: key values, and codes.
var keys = func() map[string]usKey {
	m := map[string]usKey{}
	add := func(k usKey) {
		m[k.code] = k
		if _, ok := m[k.key]; !ok {
			m[k.key] = k
		}
	}
	for c := 'a'; c <= 'z'; c++ {
		add(usKey{string(c), strings.ToUpper(string(c)), "Key" + strings.ToUpper(string(c))})
	}
	for i, s := range ")!@#$%^&*(" {
		add(usKey{fmt.Sprint(i), string(s), fmt.Sprint("Digit", i)})
	}
	for _, k := range []usKey{
		{"-", "_", "Minus"}, {"=", "+", "Equal"}, {"[", "{", "BracketLeft"}, {"]", "}", "BracketRight"},
		{"\\", "|", "Backslash"}, {";", ":", "Semicolon"}, {"'", "\"", "Quote"}, {"`", "~", "Backquote"},
		{",", "<", "Comma"}, {".", ">", "Period"}, {"/", "?", "Slash"}, {" ", " ", "Space"},
		{"Enter", "Enter", "Enter"}, {"Tab", "Tab", "Tab"}, {"Escape", "Escape", "Escape"},
		{"Backspace", "Backspace", "Backspace"}, {"Delete", "Delete", "Delete"}, {"Insert", "Insert", "Insert"},
		{"Home", "Home", "Home"}, {"End", "End", "End"}, {"PageUp", "PageUp", "PageUp"}, {"PageDown", "PageDown", "PageDown"},
		{"ArrowUp", "ArrowUp", "ArrowUp"}, {"ArrowDown", "ArrowDown", "ArrowDown"},
		{"ArrowLeft", "ArrowLeft", "ArrowLeft"}, {"ArrowRight", "ArrowRight", "ArrowRight"},
		{"Shift", "Shift", "ShiftLeft"}, {"Control", "Control", "ControlLeft"}, {"Alt", "Alt", "AltLeft"},
		{"Meta", "Meta", "MetaLeft"}, {"CapsLock", "CapsLock", "CapsLock"}, {"ContextMenu", "ContextMenu", "ContextMenu"},
	} {
		add(k)
	}
	for i := 1; i <= 12; i++ {
		f := fmt.Sprint("F", i)
		add(usKey{f, f, f})
	}
	// Shifted characters name the key that types them.
	for _, k := range m {
		if _, ok := m[k.shifted]; !ok {
			m[k.shifted] = k
		}
	}
	return m
}()

// A press is a key to press with modifiers held, from a name such as
// "Enter", "a", "KeyA" or "Control+Shift+ArrowLeft".
type press struct {
	key  usKey
	mods []string
	// shift is set for a key named by what it types with Shift held.
	shift bool
	// insert is, for a character no key types, the text to insert.
	insert string
}

// parsePress parses s, the name of a key after the names of the
// modifiers to hold, joined by "+": Alt, Control, Meta, Shift, and
// ControlOrMeta, which is Meta on macOS and Control elsewhere. A single
// character not on a US keyboard is a key with no code.
func parsePress(s string) (press, error) {
	parts := strings.Split(s, "+")
	name, mods := parts[len(parts)-1], parts[:len(parts)-1]
	if name == "" && len(mods) > 0 && mods[len(mods)-1] == "" {
		// "+" itself, alone or after modifiers.
		name, mods = "+", mods[:len(mods)-1]
	}
	var p press
	for _, m := range mods {
		switch m {
		case "ControlOrMeta":
			m = "Control"
			if runtime.GOOS == "darwin" {
				m = "Meta"
			}
		case "Alt", "Control", "Meta", "Shift":
		default:
			return press{}, fmt.Errorf("browser: no such modifier %q in %q", m, s)
		}
		p.mods = append(p.mods, m)
	}
	k, ok := keys[name]
	switch {
	case ok:
		p.key, p.shift = k, name == k.shifted && name != k.key
	case utf8.RuneCountInString(name) == 1:
		p.key = usKey{name, name, ""}
	default:
		return press{}, fmt.Errorf("browser: no such key %q", name)
	}
	return p, nil
}

// events are the key events of pressing p with the modifiers held held:
// a key down for each modifier, then for the key and its key up, then a
// key up for each modifier, last first, each with the modifiers held as
// it happens; and the modifiers held after.
func (p press) events(held window.Mods) ([]window.Event, window.Mods) {
	set := func(m string, on bool) {
		switch m {
		case "Alt":
			held.Alt = on
		case "Control":
			held.Ctrl = on
		case "Meta":
			held.Meta = on
		case "Shift":
			held.Shift = on
		}
	}
	var evs []window.Event
	for _, m := range p.mods {
		set(m, true)
		k := keys[m]
		evs = append(evs, window.Event{Kind: window.KeyDown, Key: k.key, Code: k.code, Mods: held})
	}
	name := p.key.key
	if held.Shift || p.shift {
		name = p.key.shifted
	}
	// A modifier is held as it goes down, as Chrome reports it.
	set(p.key.key, true)
	evs = append(evs, window.Event{Kind: window.KeyDown, Key: name, Code: p.key.code, Mods: held})
	set(p.key.key, false)
	evs = append(evs, window.Event{Kind: window.KeyUp, Key: name, Code: p.key.code, Mods: held})
	for i := len(p.mods) - 1; i >= 0; i-- {
		set(p.mods[i], false)
		k := keys[p.mods[i]]
		evs = append(evs, window.Event{Kind: window.KeyUp, Key: k.key, Code: k.code, Mods: held})
	}
	return evs, held
}
