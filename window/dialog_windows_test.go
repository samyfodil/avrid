//go:build windows

package window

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
)

// press clicks button id of the dialog titled title once it shows, again
// until the dialog goes, as the shell's take a moment after they show to
// take clicks: with BM_CLICK where the button is the dialog's child, as a
// message box's are, else with WM_COMMAND.
func press(t *testing.T, title string, id uintptr) {
	t.Helper()
	class, name := windows.StringToUTF16Ptr("#32770"), windows.StringToUTF16Ptr(title)
	var hwnd uintptr
	deadline := time.Now().Add(15 * time.Second)
	for ; hwnd == 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		hwnd, _, _ = findWindow.Call(uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(name)))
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
	path, err := SaveFile(name)
	if err != nil || filepath.Base(path) != name {
		t.Errorf("SaveFile: %q, %v, want a path to %s", path, err, name)
	}
	go press(t, "Save", idCancel)
	if path, err := SaveFile(name); path != "" || err != nil {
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
