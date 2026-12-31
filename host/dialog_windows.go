//go:build windows

package host

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	messageBox       = user32.NewProc("MessageBoxW")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	coTaskMemFree    = ole32.NewProc("CoTaskMemFree")
)

// onDialogThread runs fn on a thread of its own with COM set up, as the
// shell's dialogs need.
func onDialogThread(fn func()) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := coInitializeEx.Call(0, coinitApartment); int32(r) >= 0 {
		defer coUninitialize.Call()
	}
	fn()
}

func message(kind MessageKind, title, text string, cancel bool) (bool, error) {
	const (
		mbOK, mbOKCancel, mbYesNo = 0x0, 0x1, 0x4
		mbSetForeground           = 0x10000
		idOK, idYes               = 1, 6
	)
	flags := uintptr(map[MessageKind]uintptr{InfoMessage: 0x40, WarningMessage: 0x30, ErrorMessage: 0x10, QuestionMessage: 0x20}[kind]) | mbSetForeground
	switch {
	case kind == QuestionMessage:
		flags |= mbYesNo
	case cancel:
		flags |= mbOKCancel
	}
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return false, err
	}
	m, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return false, err
	}
	var r uintptr
	onDialogThread(func() { r, _, err = messageBox.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), flags) })
	if r == 0 {
		return false, fmt.Errorf("window: message dialog: %w", err)
	}
	return r == idOK || r == idYes, nil
}

func prompt(string, string, string) (string, bool, error) { return "", false, ErrUnsupported }

// comCall calls method i of COM object obj with args, and is its HRESULT.
//
//go:uintptrescapes
func comCall(obj uintptr, i int, args ...uintptr) uint32 {
	// obj is the object's address, in memory COM owns; its first word is
	// the address of its methods.
	vtbl := (*[32]uintptr)(*(*unsafe.Pointer)(*(*unsafe.Pointer)(unsafe.Pointer(&obj))))
	r, _, _ := syscall.SyscallN(vtbl[i], append([]uintptr{obj}, args...)...)
	return uint32(r)
}
