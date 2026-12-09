//go:build darwin

package window

import (
	"runtime"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
)

// dnd is how windows take the files other apps drag over them: a class
// of their content views' that is a dragging destination, and the window
// each such view is in.
var dnd struct {
	class uintptr
	base  uintptr
	views map[uintptr]*cocoaWindow
}

// fileURLType is the pasteboard type of file URLs.
const fileURLType = "public.file-url"

// objc calls Objective-C runtime function f with integer or pointer args.
func objc(f *cfunc, args ...uintptr) uintptr {
	ptrs := make([]unsafe.Pointer, len(args))
	for i := range args {
		ptrs[i] = unsafe.Pointer(&args[i])
	}
	var ret uintptr
	f.call(unsafe.Pointer(&ret), ptrs...)
	return ret
}

// acceptDrops makes the window's view take files dragged over it.
func (w *cocoaWindow) acceptDrops() {
	base := objc(cocoa.getObjClass, w.view)
	if dnd.class == 0 {
		name := cstring("AvridDropView")
		dnd.class = objc(cocoa.allocClass, base, uintptr(unsafe.Pointer(&name[0])), 0)
		runtime.KeepAlive(name)
		if dnd.class == 0 {
			return
		}
		boolType := "c"
		if runtime.GOARCH == "arm64" {
			boolType = "B"
		}
		for _, m := range []struct {
			sel, types string
			fn         any
		}{
			{"draggingEntered:", "Q@:@", dragUpdated},
			{"draggingUpdated:", "Q@:@", dragUpdated},
			{"draggingExited:", "v@:@", dragExited},
			{"performDragOperation:", boolType + "@:@", dragPerformed},
		} {
			types := cstring(m.types)
			objc(cocoa.addMethod, dnd.class, sel(m.sel), ffi.NewCallback(m.fn), uintptr(unsafe.Pointer(&types[0])))
			runtime.KeepAlive(types)
		}
		objc(cocoa.registerClass, dnd.class)
		dnd.base, dnd.views = base, map[uintptr]*cocoaWindow{}
	}
	if base != dnd.base {
		return
	}
	objc(cocoa.setObjClass, w.view, dnd.class)
	send(w.view, "registerForDraggedTypes:", send(class("NSArray"), "arrayWithObject:", nsString(fileURLType)))
	dnd.views[w.view] = w
}

// draggedPaths are the paths of the files drag info sender carries.
func draggedPaths(sender uintptr) []string {
	pb := send(sender, "draggingPasteboard")
	classes := send(class("NSArray"), "arrayWithObject:", class("NSURL"))
	yes := send(class("NSNumber"), "numberWithBool:", 1)
	opts := send(class("NSDictionary"), "dictionaryWithObject:forKey:", yes, nsString("NSPasteboardURLReadingFileURLsOnlyKey"))
	urls := send(pb, "readObjectsForClasses:options:", classes, opts)
	var paths []string
	for i := range send(urls, "count") {
		if p := goString(send(send(urls, "objectAtIndex:", i), "path")); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// dragged queues event kind of the files drag info sender carries over
// view self, and wakes the window's poll for it.
func dragged(self, sender uintptr, kind Kind) bool {
	w := dnd.views[self]
	if w == nil {
		return false
	}
	e := Event{Kind: kind}
	if kind != DragLeave {
		if e.Paths = draggedPaths(sender); len(e.Paths) == 0 {
			return false
		}
		p := sendPoint(sender, "draggingLocation")
		e.X, e.Y = p.X, float64(w.h)-p.Y
	}
	w.pending = append(w.pending, e)
	wake()
	return true
}

func dragUpdated(self, _, sender uintptr) uintptr {
	if dragged(self, sender, DragOver) {
		return 1 // NSDragOperationCopy
	}
	return 0
}

func dragExited(self, _, sender uintptr) uintptr {
	dragged(self, sender, DragLeave)
	return 0
}

func dragPerformed(self, _, sender uintptr) uintptr {
	if dragged(self, sender, Drop) {
		return 1
	}
	return 0
}

// wake posts an event for nextEvent to return with, so that a poll
// waiting for one returns what the dragging callbacks queued.
func wake() {
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	c, s := class("NSEvent"), sel("otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:")
	var at point
	typ, zero, ts := uint64(15), uint64(0), 0.0 // NSEventTypeApplicationDefined
	var e uintptr
	cocoa.sendOtherEvent.call(unsafe.Pointer(&e), unsafe.Pointer(&c), unsafe.Pointer(&s), unsafe.Pointer(&typ), unsafe.Pointer(&at),
		unsafe.Pointer(&zero), unsafe.Pointer(&ts), unsafe.Pointer(&zero), unsafe.Pointer(&zero), unsafe.Pointer(&zero),
		unsafe.Pointer(&zero), unsafe.Pointer(&zero))
	if e != 0 {
		send(cocoa.app, "postEvent:atStart:", e, 0)
	}
}
