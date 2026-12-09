//go:build windows

package window

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	comdlg32        = windows.NewLazySystemDLL("comdlg32.dll")
	getOpenFileName = comdlg32.NewProc("GetOpenFileNameW")
	commDlgError    = comdlg32.NewProc("CommDlgExtendedError")
	ole32           = windows.NewLazySystemDLL("ole32.dll")
	coInitializeEx  = ole32.NewProc("CoInitializeEx")
	coUninitialize  = ole32.NewProc("CoUninitialize")
)

// openFileName is Win32's OPENFILENAMEW.
type openFileName struct {
	structSize    uint32
	owner         uintptr
	instance      uintptr
	filter        *uint16
	customFilter  *uint16
	maxCustFilter uint32
	filterIndex   uint32
	file          *uint16
	maxFile       uint32
	fileTitle     *uint16
	maxFileTitle  uint32
	initialDir    *uint16
	title         *uint16
	flags         uint32
	fileOffset    uint16
	fileExtension uint16
	defExt        *uint16
	custData      uintptr
	hook          uintptr
	templateName  *uint16
	reserved      uintptr
	reserved2     uint32
	flagsEx       uint32
}

const (
	ofnNoChangeDir      = 0x8
	ofnHideReadOnly     = 0x4
	ofnAllowMultiSelect = 0x200
	ofnPathMustExist    = 0x800
	ofnFileMustExist    = 0x1000
	ofnExplorer         = 0x80000
	coinitApartment     = 0x2
)

// pickFiles shows the common open dialog, on a thread of its own with COM
// set up, as the shell's dialog needs.
func pickFiles(f filter, multiple bool) ([]string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if r, _, _ := coInitializeEx.Call(0, coinitApartment); int32(r) >= 0 {
		defer coUninitialize.Call()
	}
	var spec []uint16
	add := func(s string) { spec = append(append(spec, utf16.Encode([]rune(s))...), 0) }
	if !f.all() {
		var globs []string
		for _, e := range f.allExts() {
			globs = append(globs, "*."+e)
		}
		add(f.name())
		add(strings.Join(globs, ";"))
	}
	add("All files")
	add("*.*")
	spec = append(spec, 0)
	buf := make([]uint16, 32768)
	title, err := windows.UTF16PtrFromString("Open")
	if err != nil {
		return nil, err
	}
	o := openFileName{filter: &spec[0], filterIndex: 1, file: &buf[0], maxFile: uint32(len(buf)), title: title,
		flags: ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir | ofnHideReadOnly}
	o.structSize = uint32(unsafe.Sizeof(o))
	if multiple {
		o.flags |= ofnAllowMultiSelect
	}
	if r, _, _ := getOpenFileName.Call(uintptr(unsafe.Pointer(&o))); r == 0 {
		runtime.KeepAlive(spec)
		if code, _, _ := commDlgError.Call(); code != 0 {
			return nil, fmt.Errorf("window: file dialog: error %#x", code)
		}
		return nil, nil
	}
	runtime.KeepAlive(spec)
	// The dialog leaves the path picked, or the folder and then the names
	// of those picked, each ended by a NUL, and a NUL after them.
	var parts []string
	for at := 0; at < len(buf) && buf[at] != 0; {
		end := at
		for end < len(buf) && buf[end] != 0 {
			end++
		}
		parts = append(parts, windows.UTF16ToString(buf[at:end]))
		at = end + 1
	}
	if len(parts) <= 1 {
		return parts, nil
	}
	paths := make([]string, len(parts)-1)
	for i, name := range parts[1:] {
		paths[i] = filepath.Join(parts[0], name)
	}
	return paths, nil
}
