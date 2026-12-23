//go:build windows

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	findWindow = user32.NewProc("FindWindowW")
	getDlgItem = user32.NewProc("GetDlgItem")
	getWindow  = user32.NewProc("GetWindow")
)

// press clicks button id of the dialog titled title once it shows, again
// until the dialog goes, as the shell's take a moment after they show to
// take clicks: with BM_CLICK where the button is the dialog's child, as a
// message box's are, else with WM_COMMAND.
func press(t *testing.T, title string, id uintptr) { pressOwned(t, title, id, nil) }

// pressOwned is press, sending the window that owns the dialog on owner
// once it shows, if owner is not nil.
func pressOwned(t *testing.T, title string, id uintptr, owner chan<- uintptr) {
	t.Helper()
	class, name := windows.StringToUTF16Ptr("#32770"), windows.StringToUTF16Ptr(title)
	var hwnd uintptr
	deadline := time.Now().Add(15 * time.Second)
	for ; hwnd == 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		hwnd, _, _ = findWindow.Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(name)))
	}
	if owner != nil {
		const gwOwner = 4
		o, _, _ := getWindow.Call(hwnd, gwOwner)
		owner <- o
	}
	for ; hwnd != 0 && time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		if ok, _, _ := isWindow.Call(hwnd); ok == 0 {
			return
		}
		if b, _, _ := getDlgItem.Call(hwnd, id); b != 0 {
			postMessage.Call(b, 0xf5, 0, 0) // BM_CLICK
		} else {
			postMessage.Call(hwnd, 0x0111, id, 0) // WM_COMMAND
		}
	}
	t.Errorf("no dialog %q took button %d", title, id)
}

// TestWin32Dialogs opens the dialogs and clicks their buttons. It runs
// with AVRID_WIN32_TEST set.
func TestWin32Dialogs(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open dialogs")
	}
	const idOK, idCancel, idNo = 1, 2, 7
	for _, c := range []struct {
		kind   MessageKind
		cancel bool
		button uintptr
		want   bool
	}{
		// A box with OK alone has it as IDCANCEL's button.
		{InfoMessage, false, idCancel, true},
		{WarningMessage, true, idCancel, false},
		{QuestionMessage, false, idNo, false},
	} {
		title := fmt.Sprintf("avrid message %d", c.kind)
		go press(t, title, c.button)
		if ok, err := Message(c.kind, title, "text", c.cancel); ok != c.want || err != nil {
			t.Errorf("%s: %v, %v, want %v", title, ok, err, c.want)
		}
	}
	if _, ok, err := Prompt("t", "x", ""); ok || err != ErrUnsupported {
		t.Errorf("Prompt: %v, %v", ok, err)
	}

	name := fmt.Sprintf("avrid-save-test-%d.txt", os.Getpid())
	go press(t, "Save", idOK)
	path, err := SaveFile(FileDialog{Name: name})
	if err != nil || filepath.Base(path) != name {
		t.Errorf("SaveFile: %q, %v, want a path to %s", path, err, name)
	}
	go press(t, "Save", idCancel)
	if path, err := SaveFile(FileDialog{Name: name}); path != "" || err != nil {
		t.Errorf("SaveFile cancelled: %q, %v", path, err)
	}

	go press(t, "Open", idCancel)
	if path, err := PickFolder(); path != "" || err != nil {
		t.Errorf("PickFolder cancelled: %q, %v", path, err)
	}
	go press(t, "Open", idOK)
	path, err = PickFolder()
	if st, serr := os.Stat(path); err != nil || serr != nil || !st.IsDir() {
		t.Errorf("PickFolder: %q, %v, %v", path, err, serr)
	}
	t.Logf("picked %s", strings.TrimSpace(path))
}

// TestWin32FileDialogOptions opens the shell's dialogs with options: a
// save dialog's title, folder and name, and a folder dialog in front of
// a window, which owns it, starting in its folder.
func TestWin32FileDialogOptions(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open dialogs")
	}
	const idOK = 1
	dir := t.TempDir()
	go press(t, "avrid export", idOK)
	path, err := SaveFile(FileDialog{Title: "avrid export", Folder: dir, Name: "out.md", Filters: []FileFilter{{Name: "Notes", Types: ".md"}}})
	if want := filepath.Join(dir, "out.md"); err != nil || !strings.EqualFold(path, want) {
		t.Errorf("SaveFile: %q, %v, want %s", path, err, want)
	}
	onMain(func() {
		w, err := openWin32(Options{Title: "avrid owner", Width: 200, Height: 100})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.close()
		owner := make(chan uintptr, 1)
		go pressOwned(t, "avrid folder", idOK, owner)
		type result struct {
			paths []string
			err   error
		}
		res := make(chan result, 1)
		go func() {
			paths, err := openFiles(FileDialog{Title: "avrid folder", Folder: dir, Directory: true}, w.hwnd)
			res <- result{paths, err}
		}()
		for {
			w.poll(50*time.Millisecond, nil)
			select {
			case r := <-res:
				if r.err != nil || len(r.paths) != 1 || !strings.EqualFold(r.paths[0], dir) {
					t.Errorf("folder dialog: %q, %v, want %s", r.paths, r.err, dir)
				}
				select {
				case o := <-owner:
					if o != w.hwnd {
						t.Errorf("the dialog's owner is %#x, want the window %#x", o, w.hwnd)
					}
				default:
					t.Error("the dialog was not seen")
				}
				return
			default:
			}
		}
	})
}
