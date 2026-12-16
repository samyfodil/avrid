//go:build linux && (amd64 || arm64)

package window

import (
	"errors"
	"unicode"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
)

// xkb is libxkbcommon, which reads the keyboard layouts Wayland
// compositors send.
var xkb struct {
	loaded bool
	err    error
	ctx    unsafe.Pointer

	contextNew       func(flags int32) unsafe.Pointer
	keymapFromString func(ctx unsafe.Pointer, text *byte, format, flags int32) unsafe.Pointer
	keymapUnref      func(unsafe.Pointer) cfunc.Void
	stateNew         func(keymap unsafe.Pointer) unsafe.Pointer
	stateUnref       func(unsafe.Pointer) cfunc.Void
	updateMask       func(state unsafe.Pointer, depressed, latched, locked, depressedLayout, latchedLayout, lockedLayout uint32) int32
	keyGetOneSym     func(state unsafe.Pointer, code uint32) uint32
	keysymToUTF32    func(sym uint32) uint32
	keyRepeats       func(keymap unsafe.Pointer, code uint32) int32
	modActive        func(state unsafe.Pointer, name *byte, kind int32) int32
}

func loadXKB() error {
	if xkb.loaded {
		return xkb.err
	}
	xkb.loaded = true
	xkb.err = func() error {
		lib, err := cfunc.Open("libxkbcommon.so.0")
		if err != nil {
			return errors.New("window: no libxkbcommon for the Wayland keyboard: " + err.Error())
		}
		if err := bindC(func() {
			xkb.contextNew = cfunc.Fn1[unsafe.Pointer, int32](lib, "xkb_context_new")
			xkb.keymapFromString = cfunc.Fn4[unsafe.Pointer, unsafe.Pointer, *byte, int32, int32](lib, "xkb_keymap_new_from_string")
			xkb.keymapUnref = cfunc.Fn1[cfunc.Void, unsafe.Pointer](lib, "xkb_keymap_unref")
			xkb.stateNew = cfunc.Fn1[unsafe.Pointer, unsafe.Pointer](lib, "xkb_state_new")
			xkb.stateUnref = cfunc.Fn1[cfunc.Void, unsafe.Pointer](lib, "xkb_state_unref")
			xkb.updateMask = cfunc.Fn7[int32, unsafe.Pointer, uint32, uint32, uint32, uint32, uint32, uint32](lib, "xkb_state_update_mask")
			xkb.keyGetOneSym = cfunc.Fn2[uint32, unsafe.Pointer, uint32](lib, "xkb_state_key_get_one_sym")
			xkb.keysymToUTF32 = cfunc.Fn1[uint32, uint32](lib, "xkb_keysym_to_utf32")
			xkb.keyRepeats = cfunc.Fn2[int32, unsafe.Pointer, uint32](lib, "xkb_keymap_key_repeats")
			xkb.modActive = cfunc.Fn3[int32, unsafe.Pointer, *byte, int32](lib, "xkb_state_mod_name_is_active")
		}); err != nil {
			return err
		}
		xkb.ctx = xkb.contextNew(0)
		if xkb.ctx == nil {
			return errors.New("window: no xkb context")
		}
		return nil
	}()
	return xkb.err
}

// xkbKeymap is a keyboard layout and the state of its modifiers.
type xkbKeymap struct{ keymap, state unsafe.Pointer }

// newXKBKeymap reads the layout in text, the XKB text format, or is nil
// for one libxkbcommon cannot read.
func newXKBKeymap(text []byte) *xkbKeymap {
	if len(text) == 0 || text[len(text)-1] != 0 {
		text = append(text[:len(text):len(text)], 0)
	}
	k := &xkbKeymap{keymap: xkb.keymapFromString(xkb.ctx, &text[0], 1, 0)}
	if k.keymap == nil {
		return nil
	}
	k.state = xkb.stateNew(k.keymap)
	if k.state == nil {
		xkb.keymapUnref(k.keymap)
		return nil
	}
	return k
}

func (k *xkbKeymap) free() {
	xkb.stateUnref(k.state)
	xkb.keymapUnref(k.keymap)
}

// key is the DOM key value of evdev key code pressed in the current state.
func (k *xkbKeymap) key(code uint32) string {
	sym := xkb.keyGetOneSym(k.state, code+8)
	r := xkb.keysymToUTF32(sym)
	if r >= 0x20 && r != 0x7f && unicode.IsPrint(rune(r)) {
		return string(rune(r))
	}
	return keysymKey(sym)
}

func (k *xkbKeymap) repeats(code uint32) bool {
	return xkb.keyRepeats(k.keymap, code+8) != 0
}

var xkbModNames = [4][]byte{[]byte("Shift\x00"), []byte("Control\x00"), []byte("Mod1\x00"), []byte("Mod4\x00")}

// update sets the modifier state and returns the modifiers held.
func (k *xkbKeymap) update(depressed, latched, locked, group uint32) Mods {
	xkb.updateMask(k.state, depressed, latched, locked, 0, 0, group)
	var on [4]bool
	const effective = 8
	for i, name := range xkbModNames {
		on[i] = xkb.modActive(k.state, &name[0], effective) > 0
	}
	return Mods{Shift: on[0], Ctrl: on[1], Alt: on[2], Meta: on[3]}
}
