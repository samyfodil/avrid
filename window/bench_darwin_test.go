//go:build darwin

package window

import (
	"runtime"
	"testing"
)

// benchCocoa locks the thread, as autorelease pools belong to one.
func benchCocoa(b *testing.B) {
	runtime.LockOSThread()
	b.Cleanup(runtime.UnlockOSThread)
	if err := loadRuntime(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
}

func BenchmarkCocoaSend0(b *testing.B) {
	benchCocoa(b)
	obj := send(class("NSObject"), "new")
	for b.Loop() {
		send(obj, "hash")
	}
}

func BenchmarkCocoaSend1(b *testing.B) {
	benchCocoa(b)
	obj := send(class("NSObject"), "new")
	for b.Loop() {
		send(obj, "isEqual:", obj)
	}
}

func BenchmarkCocoaPoint(b *testing.B) {
	benchCocoa(b)
	img := send(class("NSImage"), "new")
	for b.Loop() {
		sendWithPoint(img, "setSize:", point{30, 40})
		sendPoint(img, "size")
	}
}

func BenchmarkCocoaRect(b *testing.B) {
	benchCocoa(b)
	img := send(class("NSImage"), "new")
	sendWithPoint(img, "setSize:", point{30, 40})
	for b.Loop() {
		sendRect(img, "alignmentRect")
	}
}

func BenchmarkCocoaFloat(b *testing.B) {
	benchCocoa(b)
	date := send(send(class("NSDate"), "date"), "retain")
	for b.Loop() {
		sendFloat(date, "timeIntervalSinceReferenceDate")
	}
}

func BenchmarkCocoaString(b *testing.B) {
	benchCocoa(b)
	for b.Loop() {
		pool := send(class("NSAutoreleasePool"), "new")
		goString(nsString("avrid é"))
		send(pool, "drain")
	}
}

// BenchmarkCocoaBitmap makes the Core Graphics calls that show makes for a
// frame.
func BenchmarkCocoaBitmap(b *testing.B) {
	benchCocoa(b)
	for b.Loop() {
		ctx := cocoa.bitmapContext(nil, 64, 48, 8, 256, cocoa.colorSpace, 5)
		cocoa.contextData(ctx)
		cocoa.contextRowBytes(ctx)
		img := cocoa.contextImg(ctx)
		cocoa.imageRelease(img)
		cocoa.contextRelease(ctx)
	}
}

// BenchmarkCocoaCallback has AppKit's runtime call the menus' Go method.
func BenchmarkCocoaCallback(b *testing.B) {
	benchCocoa(b)
	menuTarget()
	for b.Loop() {
		send(menus.target, "avridMenu:", 0)
	}
}
