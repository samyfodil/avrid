package js

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var globalMemoryStatusEx = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

// physicalMemory is the device's physical memory, bytes, 0 if unknown.
func physicalMemory() uint64 {
	var m struct {
		length, load               uint32
		totalPhys, availPhys       uint64
		totalPage, availPage       uint64
		totalVirtual, availVirtual uint64
		availExtendedVirtual       uint64
	}
	m.length = uint32(unsafe.Sizeof(m))
	if ok, _, _ := globalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m))); ok == 0 {
		return 0
	}
	return m.totalPhys
}
