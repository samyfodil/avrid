package browser

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/samyfodil/avrid/window"
)

// TestWindowPage runs a page NewWindowPage made in a window, under a
// chrome: its calls wait for Run, its viewport is the window's less the
// chrome, Close ends Run, a page closed before Run never runs, and a
// headless page has no Run. A context in a child process has no window
// pages.
func TestWindowPage(t *testing.T) {
	b, err := Launch(LaunchOptions{Process: os.Getenv(inChildEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	c, err := b.NewContext(ContextOptions{Fetch: func(r *Request) ([]byte, error) {
		if p, ok := pages[r.URL]; ok {
			return []byte(p), nil
		}
		return nil, errors.New("no such page")
	}})
	if err != nil {
		t.Fatal(err)
	}
	win := func() *wakingWindow {
		return &wakingWindow{w: 640, h: 300, events: make(chan window.Event, 8), wakes: make(chan struct{}, 1)}
	}
	p, err := c.NewWindowPage(win(), WindowOptions{Chrome: newTestChrome(t, 640)})
	if b.opt.Process {
		if !errors.Is(err, ErrWindowInProcess) {
			t.Fatalf("a window page in a child process: %v, want ErrWindowInProcess", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	went := make(chan error, 1)
	go func() {
		_, err := p.Goto(ctx, "http://test/a", GotoOptions{})
		went <- err
	}()
	select {
	case err := <-went:
		t.Fatalf("Goto before Run: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	ran := make(chan error, 1)
	go func() { ran <- p.Run() }()
	if err := <-went; err != nil {
		t.Fatal(err)
	}
	if v, err := p.Evaluate(ctx, "innerWidth + 'x' + innerHeight + ' ' + document.title", nil); err != nil || string(v) != `"640x260 A"` {
		t.Errorf("the page: %s %v, want 640x260 A", v, err)
	}
	if err := p.Run(); err == nil || errors.Is(err, ErrClosed) {
		t.Errorf("a second Run: %v", err)
	}
	p.Close()
	select {
	case err := <-ran:
		if err != nil {
			t.Errorf("Run after Close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end Run")
	}

	q, err := c.NewWindowPage(win(), WindowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	q.Close()
	if d := time.Since(start); d > time.Second {
		t.Errorf("closing a page never run took %v", d)
	}
	if err := q.Run(); !errors.Is(err, ErrClosed) {
		t.Errorf("Run after Close: %v, want ErrClosed", err)
	}
	if _, err := q.Goto(ctx, "http://test/a", GotoOptions{}); !errors.Is(err, ErrClosed) {
		t.Errorf("Goto after Close: %v, want ErrClosed", err)
	}

	h, err := c.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.Run(); err == nil {
		t.Error("Run ran a headless page")
	}
}
