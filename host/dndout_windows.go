//go:build windows

package host

import (
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shCreateDataObject = shell32.NewProc("SHCreateDataObject")
	shDoDragDrop       = shell32.NewProc("SHDoDragDrop")
	iidDataObject      = windows.GUID{Data1: 0x10e, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// OLE's DROPEFFECT bits, and DoDragDrop's result for a drop.
const (
	dropEffectCopy = 1
	dropEffectMove = 2
	dropEffectLink = 4
	dragDropSDrop  = 0x40100
)

// winFormat is data of a clipboard format a drag out offers.
type winFormat struct {
	format uint16
	data   []byte
}

// winOffer is the data a drag out offers by clipboard format, in the
// order Chrome's Windows exchange data provider adds it: the text, the
// URL, the markup and the files.
func winOffer(o offer) []winFormat {
	formats := dragFormats()
	var out []winFormat
	add := func(name string, b []byte) {
		if f, ok := formats[name]; ok {
			out = append(out, winFormat{f, b})
		}
	}
	if o.hasText {
		add("CF_UNICODETEXT", wideZ(o.text))
		add("CF_TEXT", append([]byte(o.text), 0))
	}
	if o.url != "" {
		add("text/x-moz-url", wideZ(o.url+"\n"+o.title))
		add("UniformResourceLocatorW", wideZ(o.url))
		add("UniformResourceLocator", append([]byte(o.url), 0))
	}
	if o.hasHTML {
		add("HTML Format", cfHTML(o.html))
		add("text/html", []byte(o.html))
	}
	if len(o.files) > 0 {
		out = append(out, winFormat{cfHDrop, hdropData(o.files)})
	}
	return out
}

// wideZ is s as UTF-16 ending with a NUL, bytes.
func wideZ(s string) []byte {
	us := utf16.Encode([]rune(s + "\x00"))
	return unsafe.Slice((*byte)(unsafe.Pointer(&us[0])), 2*len(us))
}

// hdropData is the DROPFILES of an HDROP of paths, wide.
func hdropData(paths []string) []byte {
	b := make([]byte, 20)
	b[0], b[16] = 20, 1 // pFiles, fWide
	for _, p := range paths {
		b = append(b, wideZ(p)...)
	}
	return append(b, 0, 0)
}

// dataObject is a data object of the shell's holding formats, as OLE
// takes one for a drag.
func dataObject(formats []winFormat) (*comObject, error) {
	var obj *comObject
	if r, _, _ := shCreateDataObject.Call(0, 0, 0, 0, uintptr(unsafe.Pointer(&iidDataObject)), uintptr(unsafe.Pointer(&obj))); r != sOK || obj == nil {
		return nil, ErrUnsupported
	}
	// SetData is the IDataObject method after IUnknown's and six others.
	vtbl := (*[12]uintptr)(unsafe.Pointer(obj.vtbl))
	for _, f := range formats {
		h, _, _ := globalAlloc.Call(2, uintptr(len(f.data))) // GMEM_MOVEABLE
		if h == 0 {
			continue
		}
		if p, _, _ := globalLock.Call(h); p != 0 {
			copy(unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), len(f.data)), f.data)
			globalUnlock.Call(h)
		}
		fe := formatEtc{format: f.format, aspect: dvAspect, index: -1, tymed: tymedHGlobal}
		m := stgMedium{tymed: tymedHGlobal, handle: h}
		if r, _, _ := syscall.SyscallN(vtbl[7], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(&fe)), uintptr(unsafe.Pointer(&m)), 1); r != sOK {
			globalFree.Call(h)
		}
	}
	return obj, nil
}

// dragOut drags o out of the window with OLE's drag loop, from the press
// of the main button held, the shell's drop source following the mouse
// and keys. The loop runs until the drop, the window's messages going on
// meanwhile, so DragEnd is queued as it returns.
func (w *win32Window) dragOut(o offer, ops int) error {
	if !held(0x01) { // VK_LBUTTON
		return errNotHeld
	}
	if w.dragging {
		return errDragging
	}
	obj, err := dataObject(winOffer(o))
	if err != nil {
		return err
	}
	defer syscall.SyscallN(obj.vtbl[2], uintptr(unsafe.Pointer(obj)))
	var allowed uint32
	for op, e := range map[int]uint32{opCopy: dropEffectCopy, opMove: dropEffectMove, opLink: dropEffectLink} {
		if ops&op != 0 {
			allowed |= e
		}
	}
	var effect uint32
	w.dragging = true
	r, _, _ := shDoDragDrop.Call(w.hwnd, uintptr(unsafe.Pointer(obj)), 0, uintptr(allowed), uintptr(unsafe.Pointer(&effect)))
	w.dragging = false
	e := "none"
	if r == dragDropSDrop {
		switch {
		case effect&dropEffectCopy != 0:
			e = "copy"
		case effect&dropEffectMove != 0:
			e = "move"
		case effect&dropEffectLink != 0:
			e = "link"
		}
	}
	w.queue = append(w.queue, Event{Kind: DragEnd, Effect: e})
	return nil
}
