//go:build linux

package window

import (
	"sync"
	"unicode"
)

// keymap is the server's keyboard mapping: the keysyms of each keycode
// from min to max, per of them each.
type keymap struct {
	mu       sync.Mutex
	min, max uint8
	per      int
	syms     []uint32
}

// load reads the keyboard mapping from the server.
func (k *keymap) load(w *x11Window) error {
	body := []byte{k.min, k.max - k.min + 1, 0, 0}
	rep, err := w.call(request(101, 0, body))
	if err != nil {
		return err
	}
	per := int(rep[1])
	syms := make([]uint32, (len(rep)-32)/4)
	for i := range syms {
		syms[i] = le.Uint32(rep[32+4*i:])
	}
	k.mu.Lock()
	k.per, k.syms = per, syms
	k.mu.Unlock()
	return nil
}

// lookup is the DOM key value and code of keycode code pressed with
// modifier state state.
func (k *keymap) lookup(code uint8, state uint16) (key, dcode string) {
	if int(code)-8 >= 0 && int(code)-8 < len(evdevCodes) {
		dcode = evdevCodes[code-8]
	}
	k.mu.Lock()
	i := (int(code) - int(k.min)) * k.per
	var s0, s1 uint32
	if code >= k.min && i+k.per <= len(k.syms) && k.per > 0 {
		s0 = k.syms[i]
		if k.per > 1 {
			s1 = k.syms[i+1]
		}
	}
	k.mu.Unlock()
	if s1 == 0 {
		s1 = s0
		if r := keysymRune(s0); unicode.IsLetter(r) {
			s0, s1 = uint32(unicode.ToLower(r)), uint32(unicode.ToUpper(r))
			if r >= 0x100 {
				s0, s1 = 0x01000000|s0, 0x01000000|s1
			}
		}
	}
	shift, caps, numlock := state&1 != 0, state&2 != 0, state&16 != 0
	sym := s0
	switch {
	case s1 >= 0xff80 && s1 <= 0xffbd:
		// A keypad key gives its digit with Num Lock on, unless shifted.
		if numlock != shift {
			sym = s1
		}
	case shift != (caps && unicode.IsLetter(keysymRune(s0))):
		sym = s1
	}
	return keysymKey(sym), dcode
}

// keysymRune is the character keysym s types, or 0.
func keysymRune(s uint32) rune {
	switch {
	case s >= 0x20 && s <= 0x7e || s >= 0xa0 && s <= 0xff:
		return rune(s)
	case s&0xff000000 == 0x01000000:
		return rune(s & 0xffffff)
	case s >= 0xffb0 && s <= 0xffb9:
		return rune('0' + s - 0xffb0)
	}
	if r, ok := keypadRunes[s]; ok {
		return r
	}
	return 0
}

var keypadRunes = map[uint32]rune{0xffaa: '*', 0xffab: '+', 0xffac: ',', 0xffad: '-', 0xffae: '.', 0xffaf: '/', 0xffbd: '=', 0xff80: ' '}

// keysymKey is keysym s as a DOM key value.
func keysymKey(s uint32) string {
	if r := keysymRune(s); r != 0 {
		return string(r)
	}
	if s >= 0xffbe && s <= 0xffd5 {
		return "F" + itoa(int(s-0xffbe+1))
	}
	if k, ok := namedKeys[s]; ok {
		return k
	}
	return "Unidentified"
}

var namedKeys = map[uint32]string{
	0xff08: "Backspace", 0xff09: "Tab", 0xfe20: "Tab", 0xff0d: "Enter", 0xff8d: "Enter", 0xff1b: "Escape",
	0xffff: "Delete", 0xff9f: "Delete", 0xff50: "Home", 0xff95: "Home", 0xff51: "ArrowLeft", 0xff96: "ArrowLeft",
	0xff52: "ArrowUp", 0xff97: "ArrowUp", 0xff53: "ArrowRight", 0xff98: "ArrowRight", 0xff54: "ArrowDown",
	0xff99: "ArrowDown", 0xff55: "PageUp", 0xff9a: "PageUp", 0xff56: "PageDown", 0xff9b: "PageDown",
	0xff57: "End", 0xff9c: "End", 0xff63: "Insert", 0xff9e: "Insert", 0xff9d: "Clear", 0xff0b: "Clear",
	0xff61: "PrintScreen", 0xff13: "Pause", 0xff14: "ScrollLock", 0xff7f: "NumLock", 0xffe5: "CapsLock",
	0xffe1: "Shift", 0xffe2: "Shift", 0xffe3: "Control", 0xffe4: "Control", 0xffe9: "Alt", 0xffea: "Alt",
	0xfe03: "AltGraph", 0xffeb: "Meta", 0xffec: "Meta", 0xffe7: "Meta", 0xffe8: "Meta", 0xff67: "ContextMenu",
}
