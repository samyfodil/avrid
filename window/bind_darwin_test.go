//go:build darwin

package window

import (
	"testing"

	"github.com/samyfodil/jit/cfunc"
)

// TestCocoaBindings calls each kind of C binding the windows use on objects
// that need no window server, so it runs without a login session.
func TestCocoaBindings(t *testing.T) {
	if err := loadRuntime(); err != nil {
		t.Fatal(err)
	}
	pool := send(class("NSAutoreleasePool"), "new")
	defer send(pool, "drain")

	if s := goString(nsString("avrid é")); s != "avrid é" {
		t.Errorf("NSString round trip: %q", s)
	}

	date := cocoa.sendF(class("NSDate"), sel("dateWithTimeIntervalSinceReferenceDate:"), 12345.5)
	if got := sendFloat(date, "timeIntervalSinceReferenceDate"); got != 12345.5 {
		t.Errorf("NSDate interval %v", got)
	}

	img := send(class("NSImage"), "new")
	defer send(img, "release")
	sendWithPoint(img, "setSize:", point{30, 40})
	if got := sendPoint(img, "size"); got != (point{30, 40}) {
		t.Errorf("NSImage size %v", got)
	}
	if got := sendRect(img, "alignmentRect"); got != (rect{Size: point{30, 40}}) {
		t.Errorf("NSImage alignment rect %v", got)
	}

	const applicationDefined = 15
	e := cocoa.sendOtherEvent(class("NSEvent"), sel("otherEventWithType:location:modifierFlags:timestamp:windowNumber:context:subtype:data1:data2:"),
		applicationDefined, point{3, 4}, 0, 1.5, 0, 0, 0, 7, 9)
	if e == 0 {
		t.Fatal("no NSEvent")
	}
	if typ, at, d1, d2 := send(e, "type"), sendPoint(e, "locationInWindow"), send(e, "data1"), send(e, "data2"); typ != applicationDefined || at != (point{3, 4}) || d1 != 7 || d2 != 9 {
		t.Errorf("other event: type %d at %v data %d %d", typ, at, d1, d2)
	}
	const leftMouseDown = 1
	m := cocoa.sendMouseEvent(class("NSEvent"), sel("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:"),
		leftMouseDown, point{10, 20}, macShift, 2.5, 0, 0, 0, 2, 0.5)
	if m == 0 {
		t.Fatal("no mouse NSEvent")
	}
	if at, clicks, flags, stamp := sendPoint(m, "locationInWindow"), send(m, "clickCount"), send(m, "modifierFlags"), sendFloat(m, "timestamp"); at != (point{10, 20}) || clicks != 2 || flags&macShift == 0 || stamp != 2.5 {
		t.Errorf("mouse event: at %v clicks %d flags %#x timestamp %v", at, clicks, flags, stamp)
	}

	ctx := cocoa.bitmapContext(nil, 5, 3, 8, 20, cocoa.colorSpace, 5)
	if ctx == nil {
		t.Fatal("no bitmap context")
	}
	defer cocoa.contextRelease(ctx)
	if cocoa.contextData(ctx) == nil || cocoa.contextRowBytes(ctx) < 20 {
		t.Errorf("bitmap context data %p, row bytes %d", cocoa.contextData(ctx), cocoa.contextRowBytes(ctx))
	}
	cg := cocoa.contextImg(ctx)
	if cg == nil {
		t.Fatal("no CGImage")
	}
	cocoa.imageRelease(cg)

	// A class whose method is Go, which AppKit calls back from inside a
	// call of objc_msgSend.
	var got uintptr
	probe := cocoa.allocClass(class("NSObject"), &cstring("AvridBindingProbe")[0], 0)
	if probe == 0 {
		t.Fatal("no class")
	}
	cocoa.addMethod(probe, sel("avridProbe:"), cfunc.Callback3(func(self, cmd, arg uintptr) uintptr {
		got = arg
		return arg + 1
	}), &cstring("Q@:Q")[0])
	cocoa.registerClass(probe)
	obj := send(probe, "new")
	defer send(obj, "release")
	if cocoa.getObjClass(obj) != probe {
		t.Error("object_getClass")
	}
	if r := send(obj, "performSelector:withObject:", sel("avridProbe:"), 41); got != 41 || r != 42 {
		t.Errorf("callback got %d, returned %d", got, r)
	}
	plain := send(class("NSObject"), "new")
	defer send(plain, "release")
	cocoa.setObjClass(plain, probe)
	if send(plain, "avridProbe:", 5) != 6 {
		t.Error("object_setClass")
	}
}
