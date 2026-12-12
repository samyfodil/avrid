package desktop

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/window"
)

// fakeTray is a tray icon that keeps what it was given.
type fakeTray struct {
	opt     window.TrayOptions
	mu      sync.Mutex
	icon    image.Image
	tooltip string
	menu    []window.MenuItem
	closed  bool
}

func (f *fakeTray) SetIcon(img image.Image) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.icon = img
	return nil
}

func (f *fakeTray) SetTooltip(text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tooltip = text
	return nil
}

func (f *fakeTray) SetMenu(items []window.MenuItem) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.menu = items
	return nil
}

func (f *fakeTray) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeTray) state() (image.Image, string, []window.MenuItem, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.icon, f.tooltip, f.menu, f.closed
}

// TestTray checks that the app shows its tray icons once it runs, that
// their clicks and menus' Actions run with the first window's context,
// that they change and close as asked, that Quit in a tray's menu asks
// OnBeforeClose, and that the icons go as the app quits.
func TestTray(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 4, 3)))
	clicked, ran := make(chan string, 4), make(chan string, 4)
	errs := make(chan error, 4)
	var asked atomic.Int32
	opt := Options{Title: "Main", Assets: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}},
		Tray: &TrayOptions{Icon: buf.Bytes(), Tooltip: "tip",
			Menu: []MenuItem{
				{Label: "Show", Action: func(ctx context.Context) { ran <- WindowFromContext(ctx).Title() }},
				{Separator: true},
				{Label: "Quit", Role: Quit},
			},
			OnClick: func(ctx context.Context) { clicked <- WindowFromContext(ctx).Title() }},
		OnBeforeClose: func(context.Context) bool { return asked.Add(1) == 1 },
	}
	opt.Browser.Error = func(err error) { errs <- err }
	a, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	trays := make(chan *fakeTray, 4)
	a.openTray = func(opt window.TrayOptions) (trayNative, error) {
		f := &fakeTray{opt: opt, icon: opt.Icon, tooltip: opt.Tooltip, menu: opt.Menu}
		trays <- f
		return f, nil
	}
	main := &closingWindow{fakeWindow: newFakeWindow()}
	done := make(chan error, 1)
	go func() { done <- a.run(main, false) }()
	defer func() {
		a.Quit()
		<-done
	}()
	next := func() *fakeTray {
		t.Helper()
		select {
		case f := <-trays:
			return f
		case <-time.After(10 * time.Second):
			t.Fatal("no tray shown")
			return nil
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	got := func(ch chan string) string {
		t.Helper()
		select {
		case s := <-ch:
			return s
		case <-time.After(10 * time.Second):
			t.Fatal("nothing ran")
			return ""
		}
	}

	f := next()
	if icon, tip, menu, _ := f.state(); icon == nil || icon.Bounds().Dx() != 4 || tip != "tip" || len(menu) != 3 || menu[0].Label != "Show" {
		t.Fatalf("tray: icon %v, tooltip %q, menu %+v", icon, tip, menu)
	}
	f.opt.OnClick()
	if s := got(clicked); s != "Main" {
		t.Errorf("OnClick ran in %q's context", s)
	}
	_, _, menu, _ := f.state()
	f.opt.OnMenu(menu[0].ID)
	if s := got(ran); s != "Main" {
		t.Errorf("Show ran in %q's context", s)
	}

	second := a.NewTray(TrayOptions{Tooltip: "second"})
	g := next()
	second.SetTooltip("changed")
	until("SetTooltip", func() bool { _, tip, _, _ := g.state(); return tip == "changed" })
	second.SetIcon([]byte("not an image"))
	select {
	case <-errs:
	case <-time.After(10 * time.Second):
		t.Error("a bad icon was not reported")
	}
	second.Close()
	until("Close", func() bool { _, _, _, closed := g.state(); return closed })

	a.Tray().SetMenu([]MenuItem{{Label: "Quit", Role: Quit}})
	until("SetMenu", func() bool { _, _, menu, _ := f.state(); return len(menu) == 1 })
	_, _, menu, _ = f.state()
	f.opt.OnMenu(menu[0].ID)
	until("Quit did not ask OnBeforeClose", func() bool { return asked.Load() == 1 })
	f.opt.OnMenu(menu[0].ID)
	select {
	case err := <-done:
		done <- err
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Quit did not end the app once OnBeforeClose let it")
	}
	if _, _, _, closed := f.state(); !closed {
		t.Error("the tray outlived the app")
	}
}
