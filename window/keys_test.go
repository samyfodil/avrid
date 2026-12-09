package window

import "testing"

func TestMacKeys(t *testing.T) {
	for _, c := range []struct {
		code       uint16
		chars      string
		key, dcode string
	}{
		{0, "a", "a", "KeyA"}, {0, "A", "A", "KeyA"}, {18, "!", "!", "Digit1"}, {36, "\r", "Enter", "Enter"},
		{123, "\uf702", "ArrowLeft", "ArrowLeft"}, {49, " ", " ", "Space"}, {82, "0", "0", "Numpad0"},
		{14, "", "Dead", "KeyE"}, {105, "\uf710", "F13", "F13"}, {51, "\x7f", "Backspace", "Backspace"},
	} {
		if key, code := macKey(c.code, c.chars), macCodes[c.code]; key != c.key || code != c.dcode {
			t.Errorf("key code %d %q: %q %q, want %q %q", c.code, c.chars, key, code, c.key, c.dcode)
		}
	}
	for _, c := range []struct {
		code        uint16
		flags       uint64
		down, isMod bool
	}{
		{56, macShift | macLeftShift, true, true}, {56, macShift | macRightShift, false, true},
		{55, macCommand | macLeftCommand, true, true}, {0, macShift, false, false},
	} {
		if down, ok := macModifierDown(c.code, c.flags); down != c.down || ok != c.isMod {
			t.Errorf("modifier %d %#x: %v %v", c.code, c.flags, down, ok)
		}
	}
}

func TestWinKeys(t *testing.T) {
	for _, c := range []struct {
		vk          uint32
		ch          rune
		ctrl, shift bool
		want        string
	}{
		{'A', 'a', false, false, "a"}, {'A', 'A', false, true, "A"}, {'A', 1, true, false, "a"},
		{'A', 1, true, true, "A"}, {'1', '!', false, true, "!"}, {0x0d, '\r', false, false, "Enter"},
		{0x25, 0, false, false, "ArrowLeft"}, {0x70, 0, false, false, "F1"}, {0x87, 0, false, false, "F24"},
		{0xde, -1, false, false, "Dead"}, {'Q', '@', true, false, "@"},
	} {
		if got := winKey(c.vk, c.ch, c.ctrl, c.shift); got != c.want {
			t.Errorf("vk %#x %q: %q, want %q", c.vk, c.ch, got, c.want)
		}
	}
	for _, c := range []struct {
		scan uint32
		ext  bool
		want string
	}{
		{0x1e, false, "KeyA"}, {0x1c, false, "Enter"}, {0x1c, true, "NumpadEnter"}, {0x1d, true, "ControlRight"},
		{0x4b, true, "ArrowLeft"}, {0x4b, false, "Numpad4"}, {0x45, false, "Pause"}, {0x45, true, "NumLock"},
		{0x57, false, "F11"}, {0x5b, true, "MetaLeft"},
	} {
		if got := winCode(c.scan, c.ext); got != c.want {
			t.Errorf("scan %#x ext %v: %q, want %q", c.scan, c.ext, got, c.want)
		}
	}
}
