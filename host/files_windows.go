//go:build windows

package host

import (
	"fmt"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32                       = windows.NewLazySystemDLL("ole32.dll")
	coInitializeEx              = ole32.NewProc("CoInitializeEx")
	coUninitialize              = ole32.NewProc("CoUninitialize")
	shCreateItemFromParsingName = shell32.NewProc("SHCreateItemFromParsingName")
)

const coinitApartment = 0x2

// dialogParent is the HWND of a dialog's window.
type dialogParent = uintptr

var (
	clsidFileOpenDialog = windows.GUID{Data1: 0xdc1c5a9c, Data2: 0xe88a, Data3: 0x4dde, Data4: [8]byte{0xa5, 0xa1, 0x60, 0xf8, 0x2a, 0x20, 0xae, 0xf7}}
	iidFileOpenDialog   = windows.GUID{Data1: 0xd57c7288, Data2: 0xd4ad, Data3: 0x4768, Data4: [8]byte{0xbe, 0x02, 0x9d, 0x96, 0x95, 0x32, 0xd9, 0x60}}
	clsidFileSaveDialog = windows.GUID{Data1: 0xc0b4e2f3, Data2: 0xba21, Data3: 0x4773, Data4: [8]byte{0x8d, 0xba, 0x33, 0x5e, 0xc9, 0x46, 0xeb, 0x8b}}
	iidFileSaveDialog   = windows.GUID{Data1: 0x84bccd23, Data2: 0x5fde, Data3: 0x4cdb, Data4: [8]byte{0xae, 0xa4, 0xaf, 0x64, 0xb8, 0x3d, 0x78, 0xab}}
	iidShellItem        = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
)

// The methods of IFileDialog, IUnknown's and IModalWindow's first, then
// IFileOpenDialog's, and those of IShellItem and IShellItemArray.
const (
	fdRelease        = 2
	fdShow           = 3
	fdSetFileTypes   = 4
	fdSetFileTypeIdx = 5
	fdSetOptions     = 9
	fdGetOptions     = 10
	fdSetFolder      = 12
	fdSetFileName    = 15
	fdSetTitle       = 17
	fdGetResult      = 20
	fdGetResults     = 27
	siGetDisplayName = 5
	siaGetCount      = 7
	siaGetItemAt     = 8
	sigdnFileSysPath = 0x80058000
	errCancelled     = 0x800704c7
	clsctxInproc     = 0x1
	fosOverwrite     = 0x2
	fosNoChangeDir   = 0x8
	fosPickFolders   = 0x20
	fosForceFS       = 0x40
	fosMultiSelect   = 0x200
	fosPathMustExist = 0x800
	fosFileMustExist = 0x1000
)

func openFiles(d FileDialog, owner uintptr) ([]string, error) { return shellDialog(false, d, owner) }

func saveFile(d FileDialog, owner uintptr) (string, error) {
	paths, err := shellDialog(true, d, owner)
	if len(paths) == 0 {
		return "", err
	}
	return paths[0], err
}

// shellDialog shows the shell's open dialog, or its save dialog if save,
// with d's title, folder, file types and name, in front of window owner
// if it is not 0, and returns the paths chosen.
func shellDialog(save bool, d FileDialog, owner uintptr) ([]string, error) {
	clsid, iid, what, title := &clsidFileOpenDialog, &iidFileOpenDialog, "file dialog", "Open"
	if save {
		clsid, iid, what, title = &clsidFileSaveDialog, &iidFileSaveDialog, "save dialog", "Save"
	}
	if d.Title != "" {
		title = d.Title
	}
	var paths []string
	var err error
	fail := func(step string, hr uint32) { err = fmt.Errorf("window: %s: %s %#x", what, step, hr) }
	onDialogThread(func() {
		var fd uintptr
		if hr, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, clsctxInproc, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&fd))); int32(hr) < 0 {
			fail("CoCreateInstance", uint32(hr))
			return
		}
		defer comCall(fd, fdRelease)
		var opts uint32
		comCall(fd, fdGetOptions, uintptr(unsafe.Pointer(&opts)))
		opts |= fosForceFS | fosNoChangeDir | fosPathMustExist
		switch {
		case save:
			opts |= fosOverwrite
		case d.Directory:
			opts |= fosPickFolders
		default:
			opts |= fosFileMustExist
		}
		if d.Multiple && !save {
			opts |= fosMultiSelect
		}
		comCall(fd, fdSetOptions, uintptr(opts))
		var keep [][]uint16
		wide := func(s string) uintptr {
			w := windows.StringToUTF16(strings.ReplaceAll(s, "\x00", ""))
			keep = append(keep, w)
			return uintptr(unsafe.Pointer(&w[0]))
		}
		comCall(fd, fdSetTitle, wide(title))
		if !d.Directory {
			// COMDLG_FILTERSPEC: a name and its patterns.
			var specs [][2]uintptr
			for _, f := range dialogFilters(d) {
				globs := []string{"*.*"}
				if f.exts != nil {
					globs = globs[:0]
					for _, e := range f.exts {
						globs = append(globs, "*."+e)
					}
				}
				specs = append(specs, [2]uintptr{wide(f.name), wide(strings.Join(globs, ";"))})
			}
			comCall(fd, fdSetFileTypes, uintptr(len(specs)), uintptr(unsafe.Pointer(&specs[0])))
			comCall(fd, fdSetFileTypeIdx, 1)
			runtime.KeepAlive(specs)
		}
		if d.Folder != "" {
			var item uintptr
			if hr, _, _ := shCreateItemFromParsingName.Call(wide(d.Folder), 0, uintptr(unsafe.Pointer(&iidShellItem)), uintptr(unsafe.Pointer(&item))); int32(hr) >= 0 {
				comCall(fd, fdSetFolder, item)
				comCall(item, fdRelease)
			}
		}
		if save && d.Name != "" {
			comCall(fd, fdSetFileName, wide(d.Name))
		}
		switch hr := comCall(fd, fdShow, owner); {
		case hr == errCancelled:
			return
		case int32(hr) < 0:
			fail("Show", hr)
			return
		}
		runtime.KeepAlive(keep)
		if save {
			var item uintptr
			if hr := comCall(fd, fdGetResult, uintptr(unsafe.Pointer(&item))); int32(hr) < 0 {
				fail("GetResult", hr)
				return
			}
			defer comCall(item, fdRelease)
			var p string
			p, err = itemPath(item)
			paths = []string{p}
			return
		}
		var items uintptr
		if hr := comCall(fd, fdGetResults, uintptr(unsafe.Pointer(&items))); int32(hr) < 0 {
			fail("GetResults", hr)
			return
		}
		defer comCall(items, fdRelease)
		var n uint32
		comCall(items, siaGetCount, uintptr(unsafe.Pointer(&n)))
		for i := range n {
			var item uintptr
			if hr := comCall(items, siaGetItemAt, uintptr(i), uintptr(unsafe.Pointer(&item))); int32(hr) < 0 {
				fail("GetItemAt", hr)
				return
			}
			p, perr := itemPath(item)
			comCall(item, fdRelease)
			if perr != nil {
				err = perr
				return
			}
			paths = append(paths, p)
		}
	})
	return paths, err
}

// itemPath is the file system path of shell item item.
func itemPath(item uintptr) (string, error) {
	var name *uint16
	if hr := comCall(item, siGetDisplayName, sigdnFileSysPath, uintptr(unsafe.Pointer(&name))); int32(hr) < 0 {
		return "", fmt.Errorf("window: dialog: GetDisplayName %#x", hr)
	}
	defer coTaskMemFree.Call(uintptr(unsafe.Pointer(name)))
	return windows.UTF16PtrToString(name), nil
}
