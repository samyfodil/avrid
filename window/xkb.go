//go:build linux && (amd64 || arm64)

package window

import (
	"errors"
	"unicode"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
)

// xkb is libxkbcommon, which reads the keyboard layouts Wayland
// compositors send.
var xkb struct {
	loaded bool
	err    error
	ctx    unsafe.Pointer

	contextNew, keymapFromString, keymapUnref, stateNew, stateUnref *cfunc
	updateMask, keyGetOneSym, keysymToUTF32, keyRepeats, modActive  *cfunc
}

func loadXKB() error {
	if xkb.loaded {
		return xkb.err
	}
	xkb.loaded = true
	xkb.err = func() error {
		lib, err := ffi.LoadLibrary("libxkbcommon.so.0")
		if err != nil {
			return errors.New("window: no libxkbcommon for the Wayland keyboard: " + err.Error())
		}
		sym := func(name string) unsafe.Pointer {
			p, e := ffi.GetSymbol(lib, name)
			if e != nil && err == nil {
				err = e
			}
			return p
		}
		xkb.contextNew = newCfunc(sym("xkb_context_new"), ptrT, i32T)
		xkb.keymapFromString = newCfunc(sym("xkb_keymap_new_from_string"), ptrT, ptrT, ptrT, i32T, i32T)
		xkb.keymapUnref = newCfunc(sym("xkb_keymap_unref"), voidT, ptrT)
		xkb.stateNew = newCfunc(sym("xkb_state_new"), ptrT, ptrT)
		xkb.stateUnref = newCfunc(sym("xkb_state_unref"), voidT, ptrT)
		xkb.updateMask = newCfunc(sym("xkb_state_update_mask"), i32T, ptrT, u32T, u32T, u32T, u32T, u32T, u32T)
		xkb.keyGetOneSym = newCfunc(sym("xkb_state_key_get_one_sym"), u32T, ptrT, u32T)
		xkb.keysymToUTF32 = newCfunc(sym("xkb_keysym_to_utf32"), u32T, u32T)
		xkb.keyRepeats = newCfunc(sym("xkb_keymap_key_repeats"), i32T, ptrT, u32T)
		xkb.modActive = newCfunc(sym("xkb_state_mod_name_is_active"), i32T, ptrT, ptrT, i32T)
		if err != nil {
			return err
		}
		flags := int32(0)
		xkb.contextNew.call(unsafe.Pointer(&xkb.ctx), unsafe.Pointer(&flags))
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
	k := &xkbKeymap{}
	p, format, flags := unsafe.Pointer(&text[0]), int32(1), int32(0)
	xkb.keymapFromString.call(unsafe.Pointer(&k.keymap), unsafe.Pointer(&xkb.ctx), unsafe.Pointer(&p),
		unsafe.Pointer(&format), unsafe.Pointer(&flags))
	if k.keymap == nil {
		return nil
	}
	xkb.stateNew.call(unsafe.Pointer(&k.state), unsafe.Pointer(&k.keymap))
	if k.state == nil {
		xkb.keymapUnref.call(nil, unsafe.Pointer(&k.keymap))
		return nil
	}
	return k
}

func (k *xkbKeymap) free() {
	xkb.stateUnref.call(nil, unsafe.Pointer(&k.state))
	xkb.keymapUnref.call(nil, unsafe.Pointer(&k.keymap))
}

// key is the DOM key value of evdev key code pressed in the current state.
func (k *xkbKeymap) key(code uint32) string {
	code += 8
	var sym, r uint32
	xkb.keyGetOneSym.call(unsafe.Pointer(&sym), unsafe.Pointer(&k.state), unsafe.Pointer(&code))
	xkb.keysymToUTF32.call(unsafe.Pointer(&r), unsafe.Pointer(&sym))
	if r >= 0x20 && r != 0x7f && unicode.IsPrint(rune(r)) {
		return string(rune(r))
	}
	return keysymKey(sym)
}

func (k *xkbKeymap) repeats(code uint32) bool {
	code += 8
	var r int32
	xkb.keyRepeats.call(unsafe.Pointer(&r), unsafe.Pointer(&k.keymap), unsafe.Pointer(&code))
	return r != 0
}

var xkbModNames = [4][]byte{[]byte("Shift\x00"), []byte("Control\x00"), []byte("Mod1\x00"), []byte("Mod4\x00")}

// update sets the modifier state and returns the modifiers held.
func (k *xkbKeymap) update(depressed, latched, locked, group uint32) Mods {
	var r int32
	var z uint32
	xkb.updateMask.call(unsafe.Pointer(&r), unsafe.Pointer(&k.state), unsafe.Pointer(&depressed),
		unsafe.Pointer(&latched), unsafe.Pointer(&locked), unsafe.Pointer(&z), unsafe.Pointer(&z), unsafe.Pointer(&group))
	var on [4]bool
	effective := int32(8)
	for i, name := range xkbModNames {
		p := unsafe.Pointer(&name[0])
		xkb.modActive.call(unsafe.Pointer(&r), unsafe.Pointer(&k.state), unsafe.Pointer(&p), unsafe.Pointer(&effective))
		on[i] = r > 0
	}
	return Mods{Shift: on[0], Ctrl: on[1], Alt: on[2], Meta: on[3]}
}
