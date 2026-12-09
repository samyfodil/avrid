//go:build windows

package window

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	oleInitialize    = ole32.NewProc("OleInitialize")
	oleUninitialize  = ole32.NewProc("OleUninitialize")
	registerDragDrop = ole32.NewProc("RegisterDragDrop")
	revokeDragDrop   = ole32.NewProc("RevokeDragDrop")
	releaseStgMedium = ole32.NewProc("ReleaseStgMedium")
)

const (
	sOK          = 0
	eNoInterface = 0x80004002
	cfHDrop      = 15
	dvAspect     = 1
	tymedHGlobal = 1
	dropNone     = 0
	dropCopy     = 1
)

var (
	iidUnknown    = windows.GUID{Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidDropTarget = windows.GUID{Data1: 0x122, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// comObject is a COM object as its callers see it: a pointer to its
// methods.
type comObject struct{ vtbl *[4]uintptr }

// dropTarget is the IDropTarget OLE tells of the files dragged over a
// window, and paths those of the files of the drag over it.
type dropTarget struct {
	vtbl  *[7]uintptr
	refs  uintptr
	w     *win32Window
	paths []string
}

var (
	dropTargetMethods = [7]uintptr{
		syscall.NewCallback(dropQueryInterface), syscall.NewCallback(dropAddRef), syscall.NewCallback(dropRelease),
		syscall.NewCallback(dropEnter), syscall.NewCallback(dropOver), syscall.NewCallback(dropLeave), syscall.NewCallback(dropDrop),
	}
	dropTargets = map[uintptr]*dropTarget{}
)

// formatEtc and stgMedium are OLE's FORMATETC and STGMEDIUM.
type formatEtc struct {
	format uint16
	ptd    uintptr
	aspect uint32
	index  int32
	tymed  uint32
}

type stgMedium struct {
	tymed   uint32
	handle  uintptr
	release uintptr
}

// acceptDrops has OLE tell the window of the files dragged over it, or,
// failing that, the shell of those dropped on it.
func (w *win32Window) acceptDrops() {
	// POINTL comes by value in one register only on 64-bit Windows.
	if runtime.GOARCH != "386" {
		if r, _, _ := oleInitialize.Call(0); int32(r) >= 0 {
			t := &dropTarget{vtbl: &dropTargetMethods, w: w}
			dropTargets[uintptr(unsafe.Pointer(t))] = t
			if r, _, _ := registerDragDrop.Call(w.hwnd, uintptr(unsafe.Pointer(t))); r == sOK {
				w.target = t
				return
			}
			delete(dropTargets, uintptr(unsafe.Pointer(t)))
			oleUninitialize.Call()
		}
	}
	dragAcceptFiles.Call(w.hwnd, 1)
}

// revokeDrops undoes acceptDrops.
func (w *win32Window) revokeDrops() {
	if w.target == nil {
		return
	}
	revokeDragDrop.Call(w.hwnd)
	delete(dropTargets, uintptr(unsafe.Pointer(w.target)))
	w.target = nil
	oleUninitialize.Call()
}

func dropQueryInterface(this uintptr, iid *windows.GUID, out *uintptr) uintptr {
	if *iid != iidUnknown && *iid != iidDropTarget {
		*out = 0
		return eNoInterface
	}
	*out = this
	dropAddRef(this)
	return sOK
}

func dropAddRef(this uintptr) uintptr {
	t := dropTargets[this]
	if t == nil {
		return 1
	}
	t.refs++
	return t.refs
}

func dropRelease(this uintptr) uintptr {
	t := dropTargets[this]
	if t == nil {
		return 0
	}
	if t.refs > 0 {
		t.refs--
	}
	return t.refs
}

func dropEnter(this uintptr, data *comObject, _, pt uintptr, effect *uint32) uintptr {
	t := dropTargets[this]
	if t == nil {
		*effect = dropNone
		return sOK
	}
	t.paths = dataPaths(data)
	t.dragged(DragOver, pt, effect)
	return sOK
}

func dropOver(this, _, pt uintptr, effect *uint32) uintptr {
	if t := dropTargets[this]; t != nil {
		t.dragged(DragOver, pt, effect)
	} else {
		*effect = dropNone
	}
	return sOK
}

func dropLeave(this uintptr) uintptr {
	if t := dropTargets[this]; t != nil && len(t.paths) > 0 {
		t.w.queue = append(t.w.queue, Event{Kind: DragLeave})
		t.paths = nil
	}
	return sOK
}

func dropDrop(this uintptr, _ *comObject, _, pt uintptr, effect *uint32) uintptr {
	if t := dropTargets[this]; t != nil {
		t.dragged(Drop, pt, effect)
		t.paths = nil
	} else {
		*effect = dropNone
	}
	return sOK
}

// dragged queues event kind of the drag's files at screen point pt, and
// sets the effect the drop would have.
func (t *dropTarget) dragged(kind Kind, pt uintptr, effect *uint32) {
	if len(t.paths) == 0 {
		*effect = dropNone
		return
	}
	*effect &= dropCopy
	at := [2]int32{int32(uint32(pt)), int32(uint32(pt >> 32))}
	screenToClient.Call(t.w.hwnd, uintptr(unsafe.Pointer(&at)))
	t.w.queue = append(t.w.queue, Event{Kind: kind, X: float64(at[0]), Y: float64(at[1]), Paths: t.paths})
}

// dataPaths are the paths of the files data object carries as an HDROP.
func dataPaths(data *comObject) []string {
	f := formatEtc{format: cfHDrop, aspect: dvAspect, index: -1, tymed: tymedHGlobal}
	var m stgMedium
	if r, _, _ := syscall.SyscallN(data.vtbl[3], uintptr(unsafe.Pointer(data)), uintptr(unsafe.Pointer(&f)), uintptr(unsafe.Pointer(&m))); r != sOK {
		return nil
	}
	defer releaseStgMedium.Call(uintptr(unsafe.Pointer(&m)))
	if m.tymed != tymedHGlobal {
		return nil
	}
	return hdropPaths(m.handle)
}
