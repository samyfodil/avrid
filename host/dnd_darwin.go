//go:build darwin

package host

import (
	"runtime"

	"github.com/samyfodil/jit/cfunc"
)

// dnd is how windows take what other apps drag over them: a class
// of their content views' that is a dragging destination, and the window
// each such view is in.
var dnd struct {
	class uintptr
	base  uintptr
	views map[uintptr]*cocoaWindow
}

// The pasteboard types of the data Chrome reads of a drag.
const (
	fileURLType = "public.file-url"
	urlType     = "public.url"
	textType    = "public.utf8-plain-text"
	htmlType    = "public.html"
)

// acceptDrops makes the window's view take data dragged over it.
func (w *cocoaWindow) acceptDrops() {
	base := cocoa.getObjClass(w.view)
	if dnd.class == 0 {
		dnd.class = cocoa.allocClass(base, &cstring("AvridDropView")[0], 0)
		if dnd.class == 0 {
			return
		}
		boolType := "c"
		if runtime.GOARCH == "arm64" {
			boolType = "B"
		}
		for _, m := range []struct {
			sel, types string
			fn         func(self, cmd, sender uintptr) uintptr
		}{
			{"draggingEntered:", "Q@:@", dragUpdated},
			{"draggingUpdated:", "Q@:@", dragUpdated},
			{"draggingExited:", "v@:@", dragExited},
			{"performDragOperation:", boolType + "@:@", dragPerformed},
		} {
			cocoa.addMethod(dnd.class, sel(m.sel), cfunc.Callback3(m.fn), &cstring(m.types)[0])
		}
		// The view is the source of the drags out of the window, as
		// NSDraggingSource has it.
		cocoa.addMethod(dnd.class, sel("draggingSession:sourceOperationMaskForDraggingContext:"),
			cfunc.Callback4(dragOutOps), &cstring("Q@:@q")[0])
		cocoa.addMethod(dnd.class, sel("draggingSession:endedAtPoint:operation:"),
			cfunc.Callback6(dragOutEnded), &cstring("v@:@{CGPoint=dd}Q")[0])
		cocoa.registerClass(dnd.class)
		dnd.base, dnd.views = base, map[uintptr]*cocoaWindow{}
	}
	if base != dnd.base {
		return
	}
	cocoa.setObjClass(w.view, dnd.class)
	types := send(class("NSMutableArray"), "array")
	for _, t := range []string{fileURLType, urlType, textType, htmlType} {
		send(types, "addObject:", nsString(t))
	}
	send(w.view, "registerForDraggedTypes:", types)
	dnd.views[w.view] = w
}

// draggedData is what drag info sender carries.
func draggedData(sender uintptr) dropped {
	pb := send(sender, "draggingPasteboard")
	str := func(o uintptr, typ string) (string, bool) {
		v := send(o, "stringForType:", nsString(typ))
		return goString(v), v != 0
	}
	var items []pbItem
	all := send(pb, "pasteboardItems")
	for i := range send(all, "count") {
		item := send(all, "objectAtIndex:", i)
		var it pbItem
		it.url, it.hasURL = str(item, urlType)
		it.text, it.hasText = str(item, textType)
		var f string
		if f, it.file = str(item, fileURLType); it.file {
			it.path = goString(send(send(send(class("NSURL"), "URLWithString:", nsString(f)), "filePathURL"), "path"))
		}
		items = append(items, it)
	}
	html, hasHTML := str(pb, htmlType)
	return macDrop(items, html, hasHTML)
}

// dragged queues event kind of what drag info sender carries over
// view self, and wakes the window's poll for it.
func dragged(self, sender uintptr, kind Kind) bool {
	w := dnd.views[self]
	if w == nil {
		return false
	}
	e := Event{Kind: kind}
	if kind != DragLeave {
		d := draggedData(sender)
		if d.empty() {
			return false
		}
		e = d.event(e)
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
// waiting for one returns what the dragging callbacks queued. It is called
// from any goroutine, as Window.Wake is: postEvent:atStart: may be sent
// on any thread.
func wake() {
	defer newPool().drain()
	const applicationDefined = 15
	e := cocoa.sendOtherEvent(class("NSEvent"), sel("otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:"),
		applicationDefined, point{}, 0, 0, 0, 0, 0, 0, 0)
	if e != 0 {
		send(cocoa.app, "postEvent:atStart:", e, 0)
	}
}
