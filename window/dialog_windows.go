//go:build windows

package window

import (
	"fmt"
	"runtime"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	messageBox       = user32.NewProc("MessageBoxW")
	getSaveFileName  = comdlg32.NewProc("GetSaveFileNameW")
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

func saveFile(name string) (string, error) {
	const ofnOverwritePrompt = 0x2
	// Pairs of a name and its patterns, each ended by a NUL, and a NUL
	// after them.
	spec := utf16.Encode([]rune("All files\x00*.*\x00\x00"))
	buf := make([]uint16, 32768)
	copy(buf[:len(buf)-1], utf16.Encode([]rune(name)))
	title, err := windows.UTF16PtrFromString("Save")
	if err != nil {
		return "", err
	}
	o := openFileName{filter: &spec[0], filterIndex: 1, file: &buf[0], maxFile: uint32(len(buf)), title: title,
		flags: ofnExplorer | ofnOverwritePrompt | ofnPathMustExist | ofnNoChangeDir | ofnHideReadOnly}
	o.structSize = uint32(unsafe.Sizeof(o))
	var r, code uintptr
	onDialogThread(func() {
		if r, _, _ = getSaveFileName.Call(uintptr(unsafe.Pointer(&o))); r == 0 {
			code, _, _ = commDlgError.Call()
		}
	})
	runtime.KeepAlive(spec)
	if r == 0 {
		if code != 0 {
			return "", fmt.Errorf("window: save dialog: error %#x", code)
		}
		return "", nil
	}
	return windows.UTF16ToString(buf), nil
}

// comCall calls method i of COM object obj with args, and is its HRESULT.
func comCall(obj uintptr, i int, args ...uintptr) uint32 {
	// obj is the object's address, in memory COM owns; its first word is
	// the address of its methods.
	vtbl := (*[32]uintptr)(*(*unsafe.Pointer)(*(*unsafe.Pointer)(unsafe.Pointer(&obj))))
	r, _, _ := syscall.SyscallN(vtbl[i], append([]uintptr{obj}, args...)...)
	return uint32(r)
}

// pickFolder shows the shell's open dialog, IFileOpenDialog, picking
// folders.
func pickFolder() (string, error) {
	const (
		fosNoChangeDir, fosPickFolders, fosForceFileSystem = 0x8, 0x20, 0x40
		sigdnFileSysPath                                   = 0x80058000
		errCancelled                                       = 0x800704c7
		clsctxInproc                                       = 0x1
		// IFileOpenDialog's methods, IUnknown's and IModalWindow's first.
		release, show, setOptions, setTitle, getResult = 2, 3, 9, 17, 20
		// IShellItem's.
		getDisplayName = 5
	)
	clsid := windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iid := windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	var path string
	var err error
	onDialogThread(func() {
		var d uintptr
		if hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, clsctxInproc, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&d))); int32(hr) < 0 {
			err = fmt.Errorf("window: folder dialog: CoCreateInstance %#x", uint32(hr))
			return
		}
		defer comCall(d, release)
		title := windows.StringToUTF16("Open")
		comCall(d, setTitle, uintptr(unsafe.Pointer(&title[0])))
		comCall(d, setOptions, fosPickFolders|fosForceFileSystem|fosNoChangeDir)
		switch hr := comCall(d, show, 0); {
		case hr == errCancelled:
			return
		case int32(hr) < 0:
			err = fmt.Errorf("window: folder dialog: %#x", hr)
			return
		}
		var item uintptr
		if hr := comCall(d, getResult, uintptr(unsafe.Pointer(&item))); int32(hr) < 0 {
			err = fmt.Errorf("window: folder dialog: GetResult %#x", hr)
			return
		}
		defer comCall(item, release)
		var name *uint16
		if hr := comCall(item, getDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name))); int32(hr) < 0 {
			err = fmt.Errorf("window: folder dialog: GetDisplayName %#x", hr)
			return
		}
		defer coTaskMemFree.Call(uintptr(unsafe.Pointer(name)))
		path = windows.UTF16PtrToString(name)
	})
	return path, err
}
