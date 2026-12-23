//go:build darwin

package host

// NSDragOperation's bits.
const (
	nsDragCopy    = 1
	nsDragLink    = 2
	nsDragGeneric = 4
	nsDragMove    = 16
)

// dragOut starts a dragging session of o out of the window from the
// press of the main button held, its view the source, with a pasteboard
// item of o's text, URL and markup and one of each file, as Chrome's Mac
// exchange data provider writes them.
func (w *cocoaWindow) dragOut(o offer, ops int) error {
	if dnd.views[w.view] != w {
		return ErrUnsupported
	}
	if w.outOps != 0 {
		return errDragging
	}
	if send(class("NSEvent"), "pressedMouseButtons")&1 == 0 || w.down == 0 {
		return errNotHeld
	}
	if w.beginDrag(o, ops) == 0 {
		return ErrUnsupported
	}
	return nil
}

// beginDrag begins the dragging session of dragOut from the press w.down
// is, returning it, 0 if AppKit began none.
func (w *cocoaWindow) beginDrag(o offer, ops int) uintptr {
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	set := func(item uintptr, v, typ string) { send(item, "setString:forType:", nsString(v), nsString(typ)) }
	var writers []uintptr
	if o.hasText || o.url != "" || o.hasHTML {
		item := send(send(class("NSPasteboardItem"), "alloc"), "init")
		if o.hasText {
			set(item, o.text, textType)
		}
		if o.url != "" {
			set(item, o.url, urlType)
			if o.title != "" {
				set(item, o.title, "public.url-name")
			}
		}
		if o.hasHTML {
			set(item, o.html, htmlType)
		}
		writers = append(writers, item)
	}
	for _, f := range o.files {
		item := send(send(class("NSPasteboardItem"), "alloc"), "init")
		set(item, goString(send(send(class("NSURL"), "fileURLWithPath:", nsString(f)), "absoluteString")), fileURLType)
		writers = append(writers, item)
	}
	if len(writers) == 0 {
		return 0
	}
	at := sendPoint(w.down, "locationInWindow")
	items := send(class("NSMutableArray"), "array")
	for _, wr := range writers {
		di := send(send(class("NSDraggingItem"), "alloc"), "initWithPasteboardWriter:", wr)
		cocoa.sendWithRect(di, sel("setDraggingFrame:contents:"), rect{Origin: at, Size: point{1, 1}}, 0)
		send(items, "addObject:", di)
		send(di, "release")
		send(wr, "release")
	}
	var mask uint64
	for op, m := range map[int]uint64{opCopy: nsDragCopy, opLink: nsDragLink, opMove: nsDragMove} {
		if ops&op != 0 {
			mask |= m
		}
	}
	w.outOps = mask
	s := send(w.view, "beginDraggingSessionWithItems:event:source:", items, w.down, w.view)
	if s == 0 {
		w.outOps = 0
	}
	return s
}

// dragOutOps is the operations the drag out of view self allows.
func dragOutOps(self, _, _, _ uintptr) uintptr {
	if w := dnd.views[self]; w != nil {
		return uintptr(w.outOps)
	}
	return 0
}

// dragOutEnded queues the DragEnd of the drag out of view self, which
// the drop that ended it did op with, and wakes the window's poll for
// it.
func dragOutEnded(self, _, _ uintptr, _, _ float64, op uintptr) uintptr {
	w := dnd.views[self]
	if w == nil || w.outOps == 0 {
		return 0
	}
	w.outOps = 0
	effect := "none"
	switch {
	case op&nsDragCopy != 0, op&nsDragGeneric != 0:
		effect = "copy"
	case op&nsDragMove != 0:
		effect = "move"
	case op&nsDragLink != 0:
		effect = "link"
	}
	w.pending = append(w.pending, Event{Kind: DragEnd, Effect: effect})
	wake()
	return 0
}
