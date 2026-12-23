package host

import (
	"errors"
	"runtime"
	"unsafe"
)

// The pasteboard's types of text, NSPasteboardTypeString's and
// NSPasteboardTypeHTML's, and of PNG images, NSPasteboardTypePNG's.
const (
	pbText = "public.utf8-plain-text"
	pbHTML = "public.html"
	pbPNG  = "public.png"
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

func sysClipboard() (clipData, error) {
	if err := loadRuntime(); err != nil {
		return clipData{}, err
	}
	var c clipData
	onThread(func() {
		pb := send(class("NSPasteboard"), "generalPasteboard")
		c.Text = goString(send(pb, "stringForType:", nsString(pbText)))
		c.HTML = goString(send(pb, "stringForType:", nsString(pbHTML)))
		if d := send(pb, "dataForType:", nsString(pbPNG)); d != 0 {
			if n := send(d, "length"); n > 0 && n <= clipLimit {
				c.PNG = make([]byte, n)
				send(d, "getBytes:length:", uintptr(unsafe.Pointer(&c.PNG[0])), n)
			}
		}
		// A file manager puts each file it copies on an item of its own.
		all := send(pb, "pasteboardItems")
		for i := range send(all, "count") {
			f := goString(send(send(all, "objectAtIndex:", i), "stringForType:", nsString(fileURLType)))
			if f == "" {
				continue
			}
			if p := goString(send(send(send(class("NSURL"), "URLWithString:", nsString(f)), "filePathURL"), "path")); p != "" {
				c.Files = append(c.Files, p)
			}
		}
	})
	return c, nil
}

func setSysClipboard(c clipData) error {
	if err := loadRuntime(); err != nil {
		return err
	}
	ok := true
	onThread(func() {
		pb := send(class("NSPasteboard"), "generalPasteboard")
		send(pb, "clearContents")
		set := func(item uintptr, v, typ string) { send(item, "setString:forType:", nsString(v), nsString(typ)) }
		items := send(class("NSMutableArray"), "array")
		add := func(item uintptr) {
			send(items, "addObject:", item)
			send(item, "release")
		}
		if c.hasText() || c.HTML != "" || len(c.PNG) > 0 {
			item := send(send(class("NSPasteboardItem"), "alloc"), "init")
			if c.hasText() {
				set(item, c.Text, pbText)
			}
			if c.HTML != "" {
				set(item, c.HTML, pbHTML)
			}
			if len(c.PNG) > 0 {
				data := send(class("NSData"), "dataWithBytes:length:", uintptr(unsafe.Pointer(&c.PNG[0])), uintptr(len(c.PNG)))
				send(item, "setData:forType:", data, nsString(pbPNG))
			}
			add(item)
		}
		for _, f := range c.Files {
			item := send(send(class("NSPasteboardItem"), "alloc"), "init")
			set(item, goString(send(send(class("NSURL"), "fileURLWithPath:", nsString(f)), "absoluteString")), fileURLType)
			add(item)
		}
		ok = send(pb, "writeObjects:", items)&0xff != 0
	})
	if !ok {
		return errors.New("window: the pasteboard did not take the data")
	}
	return nil
}

// keepClipboard does nothing: the pasteboard keeps what the program put
// there once it has gone.
func keepClipboard() {}
