package window

import "unicode"

// macCodes are the DOM codes of macOS virtual key codes.
var macCodes = map[uint16]string{
	0: "KeyA", 1: "KeyS", 2: "KeyD", 3: "KeyF", 4: "KeyH", 5: "KeyG", 6: "KeyZ", 7: "KeyX", 8: "KeyC", 9: "KeyV",
	10: "IntlBackslash", 11: "KeyB", 12: "KeyQ", 13: "KeyW", 14: "KeyE", 15: "KeyR", 16: "KeyY", 17: "KeyT",
	18: "Digit1", 19: "Digit2", 20: "Digit3", 21: "Digit4", 22: "Digit6", 23: "Digit5", 24: "Equal", 25: "Digit9",
	26: "Digit7", 27: "Minus", 28: "Digit8", 29: "Digit0", 30: "BracketRight", 31: "KeyO", 32: "KeyU",
	33: "BracketLeft", 34: "KeyI", 35: "KeyP", 36: "Enter", 37: "KeyL", 38: "KeyJ", 39: "Quote", 40: "KeyK",
	41: "Semicolon", 42: "Backslash", 43: "Comma", 44: "Slash", 45: "KeyN", 46: "KeyM", 47: "Period", 48: "Tab",
	49: "Space", 50: "Backquote", 51: "Backspace", 53: "Escape", 54: "MetaRight", 55: "MetaLeft", 56: "ShiftLeft",
	57: "CapsLock", 58: "AltLeft", 59: "ControlLeft", 60: "ShiftRight", 61: "AltRight", 62: "ControlRight",
	63: "Fn", 64: "F17", 65: "NumpadDecimal", 67: "NumpadMultiply", 69: "NumpadAdd", 71: "NumLock",
	72: "AudioVolumeUp", 73: "AudioVolumeDown", 74: "AudioVolumeMute", 75: "NumpadDivide", 76: "NumpadEnter",
	78: "NumpadSubtract", 79: "F18", 80: "F19", 81: "NumpadEqual", 82: "Numpad0", 83: "Numpad1", 84: "Numpad2",
	85: "Numpad3", 86: "Numpad4", 87: "Numpad5", 88: "Numpad6", 89: "Numpad7", 90: "F20", 91: "Numpad8",
	92: "Numpad9", 93: "IntlYen", 94: "IntlRo", 95: "NumpadComma", 96: "F5", 97: "F6", 98: "F7", 99: "F3",
	100: "F8", 101: "F9", 102: "Lang2", 103: "F11", 104: "Lang1", 105: "F13", 106: "F16", 107: "F14", 109: "F10",
	110: "ContextMenu", 111: "F12", 113: "F15", 114: "Insert", 115: "Home", 116: "PageUp", 117: "Delete",
	118: "F4", 119: "End", 120: "F2", 121: "PageDown", 122: "F1", 123: "ArrowLeft", 124: "ArrowRight",
	125: "ArrowDown", 126: "ArrowUp",
}

// macNamedKeys are the DOM key values of the macOS keys that type no
// character.
var macNamedKeys = map[uint16]string{
	36: "Enter", 76: "Enter", 48: "Tab", 51: "Backspace", 53: "Escape", 117: "Delete", 114: "Insert",
	115: "Home", 119: "End", 116: "PageUp", 121: "PageDown", 123: "ArrowLeft", 124: "ArrowRight",
	125: "ArrowDown", 126: "ArrowUp", 71: "Clear", 110: "ContextMenu", 54: "Meta", 55: "Meta", 56: "Shift",
	60: "Shift", 57: "CapsLock", 58: "Alt", 61: "Alt", 59: "Control", 62: "Control", 63: "Fn",
	122: "F1", 120: "F2", 99: "F3", 118: "F4", 96: "F5", 97: "F6", 98: "F7", 100: "F8", 101: "F9",
	109: "F10", 103: "F11", 111: "F12", 105: "F13", 107: "F14", 113: "F15", 106: "F16", 64: "F17",
	79: "F18", 80: "F19", 90: "F20", 72: "AudioVolumeUp", 73: "AudioVolumeDown", 74: "AudioVolumeMute",
}

// macKey is the DOM key value of the key with virtual key code code that
// typed chars.
func macKey(code uint16, chars string) string {
	if k, ok := macNamedKeys[code]; ok {
		return k
	}
	for _, r := range chars {
		// AppKit types the keys it has no character for in the private
		// use area from U+F700.
		if r >= 0xf700 && r <= 0xf8ff || !unicode.IsPrint(r) {
			return "Unidentified"
		}
		return chars
	}
	return "Dead"
}

// Device-dependent modifier flags of NSEvent, left and right keys apart.
const (
	macLeftControl  = 0x1
	macLeftShift    = 0x2
	macRightShift   = 0x4
	macLeftCommand  = 0x8
	macRightCommand = 0x10
	macLeftOption   = 0x20
	macRightOption  = 0x40
	macRightControl = 0x2000
	macCapsLock     = 1 << 16
	macShift        = 1 << 17
	macControl      = 1 << 18
	macOption       = 1 << 19
	macCommand      = 1 << 20
)

// macModifierDown reports whether the modifier key with virtual key code
// code is held under flags, and false for a key that is no modifier.
func macModifierDown(code uint16, flags uint64) (down, ok bool) {
	bit := macModifierBits[code]
	return flags&bit != 0, bit != 0
}

func macMods(flags uint64) Mods {
	return Mods{Alt: flags&macOption != 0, Ctrl: flags&macControl != 0, Meta: flags&macCommand != 0, Shift: flags&macShift != 0}
}

var macModifierBits = map[uint16]uint64{
	56: macLeftShift, 60: macRightShift, 59: macLeftControl, 62: macRightControl, 58: macLeftOption,
	61: macRightOption, 55: macLeftCommand, 54: macRightCommand, 57: macCapsLock,
}
