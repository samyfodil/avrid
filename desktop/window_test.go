package desktop

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// sizedWindow is a fakeWindow that sizes and moves, saying so on calls
// and with the events a window sends.
type sizedWindow struct {
	*fakeWindow
	calls chan string
}

func (w *sizedWindow) SetSize(width, height int) error {
	w.calls <- fmt.Sprint("size ", width, " ", height)
	w.evs <- window.Event{Kind: window.Resize, Width: width, Height: height}
	return nil
}

func (w *sizedWindow) SetMinSize(width, height int) error {
	w.calls <- fmt.Sprint("min ", width, " ", height)
	return nil
}

func (w *sizedWindow) SetMaxSize(width, height int) error {
	w.calls <- fmt.Sprint("max ", width, " ", height)
	return nil
}

func (w *sizedWindow) Position() (int, int, error) { return 10, 20, nil }

func (w *sizedWindow) SetPosition(x, y int) error {
	w.calls <- fmt.Sprint("move ", x, " ", y)
	w.evs <- window.Event{Kind: window.Move, X: float64(x), Y: float64(y)}
	return nil
}

func (w *sizedWindow) Center() error {
	w.calls <- "center"
	return window.ErrUnsupported
}

func (w *sizedWindow) Minimize() error {
	w.calls <- "minimize"
	return nil
}

func (w *sizedWindow) ToggleMaximize() error {
	w.calls <- "maximize"
	return nil
}

func (w *sizedWindow) StartMove() error {
	w.calls <- "start move"
	return nil
}

func (w *sizedWindow) StartResize(edge window.Edge) error {
	w.calls <- fmt.Sprint("start resize ", edge)
	return nil
}

// TestWindow checks that the window does what the app asks of it, from
// another goroutine, that the app knows its size and position, and that
// OnBeforeClose keeps it open.
func TestWindow(t *testing.T) {
	var asked atomic.Int32
	a, err := New(Options{Assets: frontend, MinWidth: 300, MinHeight: 200, OnBeforeClose: func(ctx context.Context) bool {
		if FromContext(ctx) == nil {
			t.Error("no app in OnBeforeClose's context")
		}
		return asked.Add(1) == 1
	}})
	if err != nil {
		t.Fatal(err)
	}
	if w, h := a.Size(); w != 1024 || h != 768 {
		t.Errorf("before the window opens, the size is %d×%d", w, h)
	}
	if _, _, ok := a.Position(); ok {
		t.Error("the position is known before the window opens")
	}
	w := &sizedWindow{fakeWindow: newFakeWindow(), calls: make(chan string, 16)}
	done := make(chan error, 1)
	go func() { done <- a.run(w, false) }()
	defer a.Quit()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-w.calls:
			if got != want {
				t.Errorf("the window was asked %q, want %q", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("the window was not asked %q", want)
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	expect("min 300 200")
	if x, y, ok := a.Position(); x != 10 || y != 20 || !ok {
		t.Errorf("as it opened, the position is %d, %d, %v", x, y, ok)
	}
	if w, h := a.Size(); w != 640 || h != 400 {
		t.Errorf("as it opened, the size is %d×%d", w, h)
	}
	a.SetSize(800, 600)
	expect("size 800 600")
	until("the app did not see the new size", func() bool { w, h := a.Size(); return w == 800 && h == 600 })
	a.SetPosition(5, 6)
	expect("move 5 6")
	until("the app did not see the window move", func() bool { x, y, _ := a.Position(); return x == 5 && y == 6 })
	a.Center()
	expect("center")
	a.Minimize()
	expect("minimize")
	a.ToggleMaximize()
	expect("maximize")
	a.StartMove()
	expect("start move")
	a.StartResize(EdgeTop | EdgeLeft)
	expect("start resize 5")
	a.SetMaxSize(1000, 900)
	expect("max 1000 900")

	// The page's runtime does the same.
	eval := func(src string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a.mu.Lock()
		b := a.main.tab
		a.mu.Unlock()
		v, err := b.Evaluate(ctx, src, nil)
		if err != nil {
			t.Fatal(err)
		}
		return string(v)
	}
	until("the runtime did not load", func() bool { return eval(`typeof runtime`) == `"object"` })
	eval(`runtime.WindowSetSize(700, 500)`)
	expect("size 700 500")
	until("the app did not see the page's size", func() bool { w, h := a.Size(); return w == 700 && h == 500 })
	for src, want := range map[string]string{
		`runtime.WindowGetSize()`:     `{"w":700,"h":500}`,
		`runtime.WindowGetPosition()`: `{"x":5,"y":6}`,
	} {
		if got := eval(src); got != want {
			t.Errorf("%s: %s, want %s", src, got, want)
		}
	}
	for src, want := range map[string]string{
		`runtime.WindowSetPosition(7, 8)`:           "move 7 8",
		`runtime.WindowCenter()`:                    "center",
		`runtime.WindowMinimize()`:                  "minimize",
		`runtime.WindowToggleMaximize()`:            "maximize",
		`runtime.WindowStartMove()`:                 "start move",
		`runtime.WindowStartResize('bottom-right')`: "start resize 10",
		`runtime.WindowSetMinSize(1, 2)`:            "min 1 2",
		`runtime.WindowSetMaxSize(3, 4)`:            "max 3 4",
	} {
		eval(src)
		expect(want)
	}

	w.evs <- window.Event{Kind: window.Close}
	until("OnBeforeClose was not asked", func() bool { return asked.Load() == 1 })
	select {
	case err := <-done:
		t.Fatalf("the window closed though OnBeforeClose kept it open: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	w.evs <- window.Event{Kind: window.Close}
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the window did not close once OnBeforeClose let it")
	}
	if asked.Load() != 2 {
		t.Errorf("OnBeforeClose was asked %d times, want 2", asked.Load())
	}
}
