package window

import "unicode"

// winCode is the DOM code of the key with scan code scan, extended if
// ext: the set 1 scan codes Windows reports, which for keys with no E0
// prefix are the Linux evdev numbers.
func winCode(scan uint32, ext bool) string {
	if ext {
		return winExtendedCodes[scan]
	}
	if scan == 0x45 {
		return "Pause"
	}
	if int(scan) < len(evdevCodes) {
		return evdevCodes[scan]
	}
	return ""
}

var winExtendedCodes = map[uint32]string{
	0x1c: "NumpadEnter", 0x1d: "ControlRight", 0x35: "NumpadDivide", 0x37: "PrintScreen", 0x38: "AltRight",
	0x45: "NumLock", 0x47: "Home", 0x48: "ArrowUp", 0x49: "PageUp", 0x4b: "ArrowLeft", 0x4d: "ArrowRight",
	0x4f: "End", 0x50: "ArrowDown", 0x51: "PageDown", 0x52: "Insert", 0x53: "Delete", 0x5b: "MetaLeft",
	0x5c: "MetaRight", 0x5d: "ContextMenu", 0x20: "AudioVolumeMute", 0x2e: "AudioVolumeDown",
	0x30: "AudioVolumeUp",
}

// winNamedKeys are the DOM key values of Windows virtual keys that type no
// character.
var winNamedKeys = map[uint32]string{
	0x08: "Backspace", 0x09: "Tab", 0x0c: "Clear", 0x0d: "Enter", 0x10: "Shift", 0x11: "Control", 0x12: "Alt",
	0x13: "Pause", 0x14: "CapsLock", 0x1b: "Escape", 0x21: "PageUp", 0x22: "PageDown", 0x23: "End",
	0x24: "Home", 0x25: "ArrowLeft", 0x26: "ArrowUp", 0x27: "ArrowRight", 0x28: "ArrowDown",
	0x2c: "PrintScreen", 0x2d: "Insert", 0x2e: "Delete", 0x5b: "Meta", 0x5c: "Meta", 0x5d: "ContextMenu",
	0x90: "NumLock", 0x91: "ScrollLock", 0xa0: "Shift", 0xa1: "Shift", 0xa2: "Control", 0xa3: "Control",
	0xa4: "Alt", 0xa5: "Alt", 0xad: "AudioVolumeMute", 0xae: "AudioVolumeDown", 0xaf: "AudioVolumeUp",
}

// winKey is the DOM key value of virtual key vk pressed, which typed the
// character ch, or 0 for none, -1 for a dead key.
func winKey(vk uint32, ch rune, ctrl, shift bool) string {
	if k, ok := winNamedKeys[vk]; ok {
		return k
	}
	if vk >= 0x70 && vk <= 0x87 {
		return "F" + itoa(int(vk-0x70+1))
	}
	switch {
	case ch < 0:
		return "Dead"
	case ch >= 0x20 && unicode.IsPrint(ch):
		return string(ch)
	}
	// Control turns letters into control characters, which the key
	// value does not keep.
	if ctrl {
		switch {
		case vk >= 'A' && vk <= 'Z' && shift:
			return string(rune(vk))
		case vk >= 'A' && vk <= 'Z':
			return string(rune(vk + 'a' - 'A'))
		case vk >= '0' && vk <= '9':
			return string(rune(vk))
		}
	}
	return "Unidentified"
}
