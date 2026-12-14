package mono

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	qpc      = kernel32.NewProc("QueryPerformanceCounter")
	qpf      = kernel32.NewProc("QueryPerformanceFrequency")
	start    = time.Now()
	count0   = read(qpc)
	freq     = read(qpf)
)

func read(p *windows.LazyProc) int64 {
	var v int64
	p.Call(uintptr(unsafe.Pointer(&v)))
	return v
}

// Now is time.Now with its monotonic reading advanced by the performance
// counter since the process started.
func Now() time.Time {
	d := read(qpc) - count0
	return start.Add(time.Duration(d/freq)*time.Second + time.Duration(d%freq*int64(time.Second)/freq))
}
