//go:build linux && (amd64 || arm64)

package window

import (
	"testing"
	"unsafe"

	"github.com/samyfodil/jit/cfunc"
	"golang.org/x/sys/unix"
)

// defaultKeymap is the text of libxkbcommon's default keyboard layout.
func defaultKeymap(tb testing.TB) string {
	tb.Helper()
	if err := loadXKB(); err != nil {
		tb.Skip(err)
	}
	lib, err := cfunc.Open("libxkbcommon.so.0")
	if err != nil {
		tb.Fatal(err)
	}
	var fromNames func(ctx, names unsafe.Pointer, flags int32) unsafe.Pointer
	var asString func(keymap unsafe.Pointer, format int32) *byte
	if err := bindC(func() {
		fromNames = cfunc.Fn3[unsafe.Pointer, unsafe.Pointer, unsafe.Pointer, int32](lib, "xkb_keymap_new_from_names")
		asString = cfunc.Fn2[*byte, unsafe.Pointer, int32](lib, "xkb_keymap_get_as_string")
	}); err != nil {
		tb.Fatal(err)
	}
	keymap := fromNames(xkb.ctx, nil, 0)
	if keymap == nil {
		tb.Skip("libxkbcommon has no default layout here")
	}
	return unix.BytePtrToString(asString(keymap, 1))
}

func benchKeymap(b *testing.B) *xkbKeymap {
	k := newXKBKeymap([]byte(defaultKeymap(b)))
	if k == nil {
		b.Fatal("libxkbcommon read no keymap")
	}
	b.ReportAllocs()
	return k
}

func BenchmarkXKBKey(b *testing.B) {
	k := benchKeymap(b)
	for b.Loop() {
		if k.key(30) != "a" {
			b.Fatal("key 30 is not a")
		}
	}
}

func BenchmarkXKBUpdate(b *testing.B) {
	k := benchKeymap(b)
	for b.Loop() {
		k.update(1, 0, 0, 0)
	}
}

func BenchmarkXKBRepeats(b *testing.B) {
	k := benchKeymap(b)
	for b.Loop() {
		k.repeats(30)
	}
}
