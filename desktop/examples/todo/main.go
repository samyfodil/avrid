// Command todo is a desktop app with no JavaScript: its page is HTML and
// CSS, and Go adds, ticks off and removes its items, answering the
// page's clicks and its form, and keeps the clock in its corner.
//
//	go run ./examples/todo
package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/samyfodil/avrid/desktop"
	"github.com/samyfodil/avrid/page"
)

//go:embed frontend
var frontend embed.FS

type item struct {
	text string
	done bool
}

// todo is the app's list. Only the page's goroutine touches it: the
// listeners Go adds to the page and the functions App.Do runs are called
// there.
type todo struct {
	items []item
}

// show puts the list in the page p.
func (t *todo) show(p *page.Page) {
	d := p.Document()
	ul, _ := d.QuerySelector("#items")
	for c := ul.FirstChild(); !c.IsZero(); c = ul.FirstChild() {
		ul.RemoveChild(c)
	}
	left := 0
	for i, it := range t.items {
		li, _ := p.CreateElement("li")
		li.SetAttr("data-i", strconv.Itoa(i))
		box, _ := p.CreateElement("input")
		box.SetAttr("type", "checkbox")
		text, _ := p.CreateElement("span")
		text.SetText(it.text)
		remove, _ := p.CreateElement("button")
		remove.SetAttr("class", "remove")
		remove.SetAttr("title", "Remove")
		remove.SetText("✕")
		if it.done {
			li.SetAttr("class", "done")
			box.SetChecked(true)
		} else {
			left++
		}
		li.AppendChild(box)
		li.AppendChild(text)
		li.AppendChild(remove)
		ul.AppendChild(li)
	}
	n, _ := d.QuerySelector("#left")
	n.SetText(fmt.Sprintf("%d left", left))
}

// listen has Go answer the page p's form and clicks.
func (t *todo) listen(p *page.Page) {
	d := p.Document()
	form, _ := d.QuerySelector("#new")
	form.AddEventListener("submit", func(e *page.Event) {
		e.PreventDefault()
		in, _ := d.QuerySelector("#text")
		if s := strings.TrimSpace(in.Value()); s != "" {
			t.items = append(t.items, item{text: s})
			in.SetValue("")
			t.show(p)
		}
	}, page.ListenerOptions{})
	// The items change as the list does, so their list takes their clicks.
	ul, _ := d.QuerySelector("#items")
	ul.AddEventListener("click", func(e *page.Event) {
		li, _ := e.Target.Closest("li")
		i, err := strconv.Atoi(attr(li, "data-i"))
		if err != nil || i >= len(t.items) {
			return
		}
		switch {
		case is(e.Target, "button.remove"):
			t.items = append(t.items[:i], t.items[i+1:]...)
		case is(e.Target, "input[type=checkbox]"):
			t.items[i].done = e.Target.Checked()
		default:
			return
		}
		t.show(p)
	}, page.ListenerOptions{})
	clear, _ := d.QuerySelector("#clear")
	clear.AddEventListener("click", func(*page.Event) {
		kept := t.items[:0]
		for _, it := range t.items {
			if !it.done {
				kept = append(kept, it)
			}
		}
		t.items = kept
		t.show(p)
	}, page.ListenerOptions{})
}

func attr(n page.Node, name string) string {
	v, _ := n.Attr(name)
	return v
}

func is(n page.Node, sel string) bool {
	ok, _ := n.Matches(sel)
	return ok
}

// tick shows the time in the page's corner every second, from a
// goroutine of its own, until ctx is done.
func tick(ctx context.Context, app *desktop.App) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case now := <-t.C:
			app.Do(func(p *page.Page) {
				if c, _ := p.Document().QuerySelector("#clock"); !c.IsZero() {
					c.SetText(now.Format(time.TimeOnly))
				}
			})
		case <-ctx.Done():
			return
		}
	}
}

func options() desktop.Options {
	assets, err := fs.Sub(frontend, "frontend")
	if err != nil {
		panic(err)
	}
	t := &todo{items: []item{{text: "Write the app in Go"}, {text: "Ship it"}}}
	return desktop.Options{
		Title:  "Todo",
		Width:  560,
		Height: 640,
		Assets: assets,
		OnStartup: func(ctx context.Context) {
			go tick(ctx, desktop.FromContext(ctx))
		},
		OnDomReady: func(_ context.Context, p *page.Page) {
			t.listen(p)
			t.show(p)
		},
	}
}

func main() {
	if err := desktop.Run(options()); err != nil {
		fmt.Fprintln(os.Stderr, "todo:", err)
		os.Exit(1)
	}
}
