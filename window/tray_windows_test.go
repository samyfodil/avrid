package window

import (
	"image"
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"
)

// TestWin32Tray makes a tray's window, icon and menu, and has the
// notification area's messages click it and choose its menu's items.
// The icon is shown only where the session has a notification area.
func TestWin32Tray(t *testing.T) {
	if os.Getenv("AVRID_WIN32_TEST") == "" {
		t.Skip("set AVRID_WIN32_TEST to open a window")
	}
	onMain(func() {
		w, err := Open("avrid tray test", 64, 48)
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		var clicks int
		var chosen []int
		tr := &Tray{onClick: func() { clicks++ }, onMenu: func(id int) { chosen = append(chosen, id) }}
		menu := []MenuItem{{Label: "&Open", ID: 5, Key: "Ctrl+O"}, {Separator: true}, {Label: "Off", ID: 6, Disabled: true}}
		tr.items = trayItems(&menu)
		b, err := openWin32Tray(tr)
		if err != nil {
			t.Error(err)
			return
		}
		defer b.close()
		if err := b.setIconOnly(image.NewNRGBA(image.Rect(0, 0, 40, 40))); err != nil || b.data.icon == 0 {
			t.Errorf("icon: %v", err)
		}
		if err := b.setMenu(menu); err != nil || b.menu == 0 {
			t.Errorf("menu: %v", err)
		}
		r, _, _ := shellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&b.data)))
		t.Logf("in the notification area: %v", r != 0)
		postMessage.Call(b.hwnd, trayMessage, 1, 0x0202)
		postMessage.Call(b.hwnd, wmCommand, 1, 0)
		postMessage.Call(b.hwnd, wmCommand, 3, 0)
		for deadline := time.Now().Add(2 * time.Second); (clicks < 1 || len(chosen) < 1) && time.Now().Before(deadline); {
			w.Poll(50 * time.Millisecond)
		}
		w.Poll(50 * time.Millisecond)
		if clicks != 1 || !slices.Equal(chosen, []int{5}) {
			t.Errorf("clicks %d, chosen %v", clicks, chosen)
		}

		tray, err := NewTray(TrayOptions{Icon: image.NewNRGBA(image.Rect(0, 0, 16, 16)), Tooltip: "tip", Menu: menu})
		if err != nil {
			t.Logf("NewTray: %v", err)
			return
		}
		if err := tray.SetTooltip("new"); err != nil {
			t.Error(err)
		}
		if err := tray.SetIcon(image.NewNRGBA(image.Rect(0, 0, 8, 8))); err != nil {
			t.Error(err)
		}
		if err := tray.Close(); err != nil {
			t.Error(err)
		}
	})
}
