package paint

import (
	"reflect"
	"testing"
	"unsafe"

	"github.com/samyfodil/avrid/layout"
)

// The records hashed whole have no padding, whose bytes are what page
// memory held before them.
func TestHashedWhole(t *testing.T) {
	for _, ty := range []reflect.Type{reflect.TypeFor[layout.Cmd](), reflect.TypeFor[layout.Clip](), reflect.TypeFor[layout.Gradient](),
		reflect.TypeFor[layout.Backdrop](), reflect.TypeFor[layout.ClipShape](), reflect.TypeFor[layout.Xform]()} {
		if padded(ty) {
			t.Errorf("%s has padding: hash it by its fields", ty.Name())
		}
	}
}

// A record with padding hashes the same whatever its padding holds.
func TestHashFields(t *testing.T) {
	a := layout.MaskFill{Cov: 3, LCD: true, Org: [2]int32{5, -7}}
	b := a
	pb := unsafe.Slice((*byte)(unsafe.Pointer(&b)), unsafe.Sizeof(b))
	pa := bytesOf(&a)
	for i := range pb {
		pb[i] = 0xa5
	}
	for _, s := range maskFillFields {
		copy(pb[s[0]:s[1]], pa[s[0]:s[1]])
	}
	if b != a {
		t.Fatal("the fields' spans leave out a field")
	}
	if hashFields(&a, maskFillFields) != hashFields(&b, maskFillFields) {
		t.Error("a mask fill hashes differently with other bytes in its padding")
	}
	if !padded(reflect.TypeFor[layout.MaskFill]()) || len(maskFillFields) < 2 {
		t.Error("the mask fill's padding is not found")
	}
}
