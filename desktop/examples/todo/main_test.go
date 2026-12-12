package main

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/samyfodil/avrid/desktop"
	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/window"
)

// unseen is a window no one sees, which waits for nothing but Wake and
// Close.
type unseen struct{ wake, closed chan struct{} }

func (w *unseen) Poll(timeout time.Duration) []window.Event {
	var wait <-chan time.Time
	if timeout >= 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		wait = t.C
	}
	select {
	case <-w.closed:
		return []window.Event{{Kind: window.Close}}
	case <-w.wake:
	case <-wait:
	}
	return nil
}

func (w *unseen) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *unseen) Show(*image.RGBA, image.Point) error { return nil }
func (w *unseen) SetTitle(string) error               { return nil }
func (w *unseen) SetCursor(string) error              { return nil }
func (w *unseen) Size() (int, int)                    { return 560, 640 }

// TestTodo checks the app's list as a user changes it: an item added
// through the form, ticked off and removed by clicks, and the done ones
// cleared, all in Go.
func TestTodo(t *testing.T) {
	a, err := desktop.New(options())
	if err != nil {
		t.Fatal(err)
	}
	w := &unseen{wake: make(chan struct{}, 1), closed: make(chan struct{})}
	ran := make(chan error, 1)
	go func() { ran <- a.RunIn(w) }()
	defer func() {
		close(w.closed)
		if err := <-ran; err != nil {
			t.Error(err)
		}
	}()
	do := func(fn func(p *page.Page)) {
		t.Helper()
		done := make(chan struct{})
		a.Do(func(p *page.Page) {
			defer close(done)
			fn(p)
		})
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("App.Do did not run")
		}
	}
	q := func(p *page.Page, sel string) page.Node {
		t.Helper()
		n, err := p.Document().QuerySelector(sel)
		if err != nil || n.IsZero() {
			t.Fatalf("no %s: %v", sel, err)
		}
		return n
	}
	// state is the list as the page shows it: each item, a + before
	// those done, then what the footer says.
	state := func(p *page.Page) string {
		var s []string
		lis, _ := p.Document().QuerySelectorAll("#items li")
		for _, li := range lis {
			mark := ""
			if li.HasClass("done") {
				mark = "+"
			}
			span, _ := li.QuerySelector("span")
			s = append(s, mark+span.Text())
		}
		return strings.Join(s, ", ") + " | " + q(p, "#left").Text()
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var ready bool
		do(func(p *page.Page) {
			lis, _ := p.Document().QuerySelectorAll("#items li")
			ready = p.URL() == desktop.Origin+"/" && len(lis) > 0
		})
		if ready {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the list was never shown")
		}
	}
	for _, step := range []struct {
		name string
		act  func(p *page.Page)
		want string
	}{
		{"shown", func(*page.Page) {}, "Write the app in Go, Ship it | 2 left"},
		{"added", func(p *page.Page) {
			q(p, "#text").SetValue("Test it")
			q(p, "#new button").Click()
		}, "Write the app in Go, Ship it, Test it | 3 left"},
		{"emptied field", func(p *page.Page) {
			if v := q(p, "#text").Value(); v != "" {
				t.Errorf("the field holds %q after adding", v)
			}
		}, "Write the app in Go, Ship it, Test it | 3 left"},
		{"nothing to add", func(p *page.Page) { q(p, "#new button").Click() }, "Write the app in Go, Ship it, Test it | 3 left"},
		{"ticked", func(p *page.Page) { q(p, "#items li:first-child input").Click() }, "+Write the app in Go, Ship it, Test it | 2 left"},
		{"removed", func(p *page.Page) { q(p, "#items li:nth-child(2) .remove").Click() }, "+Write the app in Go, Test it | 1 left"},
		{"cleared", func(p *page.Page) { q(p, "#clear").Click() }, "Test it | 1 left"},
	} {
		var got string
		do(func(p *page.Page) {
			step.act(p)
			got = state(p)
		})
		if got != step.want {
			t.Errorf("%s: %s, want %s", step.name, got, step.want)
		}
	}
	var clock string
	for end := time.Now().Add(3 * time.Second); clock == "" && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		do(func(p *page.Page) { clock = q(p, "#clock").Text() })
	}
	if _, err := time.Parse(time.TimeOnly, clock); err != nil {
		t.Errorf("the clock shows %q", clock)
	}
}
