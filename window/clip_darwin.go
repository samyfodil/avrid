package window

import (
	"errors"
	"runtime"
)

// The pasteboard's types of text, NSPasteboardTypeString's and
// NSPasteboardTypeHTML's.
const (
	pbText = "public.utf8-plain-text"
	pbHTML = "public.html"
)

// onThread runs fn on one thread, in an autorelease pool of its own, as
// the clipboard's calls come from any goroutine.
func onThread(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")
	fn()
}

func (w *cocoaWindow) clipboard() (Clip, error) {
	var c Clip
	onThread(func() {
		pb := send(class("NSPasteboard"), "generalPasteboard")
		c.Text = goString(send(pb, "stringForType:", nsString(pbText)))
		c.HTML = goString(send(pb, "stringForType:", nsString(pbHTML)))
	})
	return c, nil
}

func (w *cocoaWindow) setClipboard(c Clip) error {
	ok := true
	onThread(func() {
		pb := send(class("NSPasteboard"), "generalPasteboard")
		send(pb, "clearContents")
		ok = send(pb, "setString:forType:", nsString(c.Text), nsString(pbText))&0xff != 0
		if ok && c.HTML != "" {
			ok = send(pb, "setString:forType:", nsString(c.HTML), nsString(pbHTML))&0xff != 0
		}
	})
	if !ok {
		return errors.New("window: the pasteboard did not take the text")
	}
	return nil
}
