//go:build darwin || (linux && (amd64 || arm64))

package window

import (
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
	"github.com/go-webgpu/goffi/types"
)

var (
	ptrT  = types.PointerTypeDescriptor
	u64T  = types.UInt64TypeDescriptor
	u32T  = types.UInt32TypeDescriptor
	i32T  = types.SInt32TypeDescriptor
	f64T  = types.DoubleTypeDescriptor
	voidT = types.VoidTypeDescriptor
)

// cfunc is a C function and how it is called.
type cfunc struct {
	fn  unsafe.Pointer
	cif types.CallInterface
}

func newCfunc(fn unsafe.Pointer, ret *types.TypeDescriptor, args ...*types.TypeDescriptor) *cfunc {
	f := &cfunc{fn: fn}
	if err := ffi.PrepareCallInterface(&f.cif, types.DefaultCall, ret, args); err != nil {
		panic(err)
	}
	return f
}

// call calls f with the values args point to, storing its result in ret.
func (f *cfunc) call(ret unsafe.Pointer, args ...unsafe.Pointer) {
	if ret == nil {
		ret = unsafe.Pointer(new(uint64))
	}
	ffi.CallFunction(&f.cif, f.fn, ret, args)
}
