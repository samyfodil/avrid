package desktop

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/window"
)

// menuWindow is a closingWindow that shows a menu, keeping the last it
// was given.
type menuWindow struct {
	*closingWindow
	mu   sync.Mutex
	menu []window.MenuItem
}

func (w *menuWindow) SetMenu(items []window.MenuItem) error {
	w.mu.Lock()
	w.menu = items
	w.mu.Unlock()
	return nil
}

func (w *menuWindow) items() []window.MenuItem {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.menu
}

// TestMenu checks that the app's windows get its menu bar, that choosing
// an item calls its Action in the window it was chosen in, and that the
// CloseWindow and Quit roles ask to close the window and the app.
func TestMenu(t *testing.T) {
	saved := make(chan string, 4)
	var asked atomic.Int32
	save := MenuItem{Label: "&Save", Key: "CmdOrCtrl+S", Action: func(ctx context.Context) {
		saved <- WindowFromContext(ctx).Title()
	}}
	a, err := New(Options{Title: "Main", Assets: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}},
		Menu: []MenuItem{AppMenu(), {Label: "&File", Items: []MenuItem{save}}, EditMenu(), WindowMenu()},
		OnBeforeClose: func(context.Context) bool {
			asked.Add(1)
			return false
		}})
	if err != nil {
		t.Fatal(err)
	}
	main := &menuWindow{closingWindow: &closingWindow{fakeWindow: newFakeWindow()}}
	var mu sync.Mutex
	var opened []*menuWindow
	a.openNative = func(string, int, int) (browser.Window, error) {
		w := &menuWindow{closingWindow: &closingWindow{fakeWindow: &fakeWindow{evs: make(chan window.Event, 16), wakes: main.wakes}}}
		mu.Lock()
		opened = append(opened, w)
		mu.Unlock()
		return w, nil
	}
	done := make(chan error, 1)
	go func() { done <- a.run(main, false) }()
	defer func() {
		a.Quit()
		<-done
	}()
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	until("the window got no menu", func() bool { return len(main.items()) == 4 })
	m := main.items()
	file, quit, closeItem := m[1].Items[0], m[0].Items[len(m[0].Items)-1], m[3].Items[1]
	if file.Label != "&Save" || file.Key != "CmdOrCtrl+S" || file.ID < 0 {
		t.Errorf("Save is %+v", file)
	}
	if m[2].Items[4].Role != window.Copy || m[2].Items[4].ID != -1 {
		t.Errorf("Copy is %+v", m[2].Items[4])
	}
	if quit.Key != "CmdOrCtrl+Q" || closeItem.Key != "CmdOrCtrl+W" || quit.Role != window.NoRole {
		t.Errorf("Quit is %+v, Close %+v", quit, closeItem)
	}
	choose := func(w *fakeWindow, id int) {
		w.evs <- window.Event{Kind: window.Menu, Item: id}
		w.Wake()
	}
	choose(main.fakeWindow, file.ID)
	if got := <-saved; got != "Main" {
		t.Errorf("Save chosen in the first window ran in %q's", got)
	}

	second := a.NewWindow(WindowOptions{Title: "Second"})
	until("the second window got no menu", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(opened) == 1 && len(opened[0].items()) == 4
	})
	choose(opened[0].fakeWindow, file.ID)
	if got := <-saved; got != "Second" {
		t.Errorf("Save chosen in the second window ran in %q's", got)
	}
	choose(opened[0].fakeWindow, closeItem.ID)
	until("Close did not close the second window", func() bool { return opened[0].closed.Load() })
	if !second.closed {
		t.Error("the second window is not closed")
	}

	a.SetMenu([]MenuItem{{Label: "Only", Items: []MenuItem{{Label: "Quit", Role: Quit}}}})
	until("the window did not get the new menu", func() bool { return len(main.items()) == 1 })
	choose(main.fakeWindow, main.items()[0].Items[0].ID)
	until("Quit did not ask OnBeforeClose", func() bool { return asked.Load() == 1 })
	select {
	case err := <-done:
		done <- err
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Quit did not end the app once OnBeforeClose let it")
	}
}
