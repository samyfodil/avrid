package browser

import (
	"errors"
	"image"
	"io"

	"github.com/samyfodil/avrid/page"
	"github.com/samyfodil/avrid/video"
	"github.com/samyfodil/avrid/window"
)

// A Chrome is what a tab shows above its page, as a browser's toolbar:
// a page of its own, as wide as the window and Height px tall, which the
// tab draws above the page and gives the mouse over it to, and the keys
// while an element in it has the keyboard. The tab calls its methods on
// the page's goroutine, so they must not wait for a Page's methods, which
// wait for that goroutine; they may call them on goroutines of their own.
type Chrome interface {
	// Page is the chrome's page, which the tab sizes to the window's
	// width.
	Page() *page.Page
	// Height is how tall the chrome is, px.
	Height() int
	// Shortcut takes the input the chrome acts on whatever has the
	// keyboard: a key going down, or the mouse's back or forward button
	// (3 and 4) going down or up. It reports whether it took e, which the
	// page then does not get.
	Shortcut(e window.Event) bool
	// Location shows url, the page's or the one it is going to, and
	// whether the page has history to go back and forward to.
	Location(url string, back, forward bool)
}

// chromeImage is the chrome's pixels, rendered again if they changed.
func (b *Tab) chromeImage() *image.RGBA {
	p := b.chrome.Page()
	if p.Dirty() {
		p.Render()
	}
	return p.Image()
}

func (b *Tab) chromeDirty() bool { return b.chrome != nil && b.chrome.Page().Dirty() }

// chromeFocused reports whether an element of the chrome has the
// keyboard.
func (b *Tab) chromeFocused() bool {
	return b.chrome != nil && !b.chrome.Page().Focused().IsZero()
}

// location tells the chrome where the tab is, or is going.
func (b *Tab) location() {
	if b.chrome == nil {
		return
	}
	at, here := b.entries()
	b.chrome.Location(b.target(), len(b.back) > 0 || at > 0, len(b.forward) > 0 || at < len(here)-1)
}

// WindowOptions configure a page NewWindowPage shows in a window.
type WindowOptions struct {
	// Chrome is shown above the page, as a browser's toolbar; nil shows
	// the page alone.
	Chrome Chrome
	// GPU and Frames are as Options has them.
	GPU    GPUMode
	Frames io.Writer
	// HWVideo and MuteAudio are as Options has them.
	HWVideo   video.HWMode
	MuteAudio bool
	// Picker shows the dialogs of the page's file inputs, as Options has
	// it.
	Picker FilePicker
}

// ErrWindowInProcess is NewWindowPage's error for a context in a process
// of its own, whose pages no window shows yet.
var ErrWindowInProcess = errors.New("browser: a window shows only the pages of a context in this process")

// NewWindowPage makes a page of the context shown in win, which Run then
// runs: its viewport is win's size, less the chrome's, and its input
// comes from win. Its other methods may be called before Run and while it
// runs, from any goroutine; those that wait for the page wait for Run.
func (c *Context) NewWindowPage(win Window, opt WindowOptions) (*Page, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClosed
	}
	if c.child != nil {
		return nil, ErrWindowInProcess
	}
	p := &Page{c: c, ended: make(chan struct{}), dead: make(chan struct{})}
	o := c.tabOptions(p)
	o.Chrome, o.GPU, o.Frames, o.Picker, o.HWVideo, o.MuteAudio = opt.Chrome, opt.GPU, opt.Frames, opt.Picker, opt.HWVideo, opt.MuteAudio
	// A window's first page takes the place of its blank one, as a
	// browser's does.
	o.blankEntry = false
	t, err := newTab(win, o, c.jar, c.origins)
	if err != nil {
		return nil, err
	}
	p.tab = t
	c.add(p)
	c.opened.tell(p)
	return p, nil
}

// Run runs a page NewWindowPage made, on the calling goroutine, which
// must be the one its window's events come to, the program's main one on
// macOS and Windows, until the window closes or the page does. A page
// runs once: Run fails for one that runs already, and returns ErrClosed
// for one closed before it ran.
func (p *Page) Run() error {
	if _, ok := p.tab.win.(*headless); ok {
		return errors.New("browser: Run runs a page NewWindowPage made")
	}
	run := false
	p.start.Do(func() { run = true })
	if !run {
		select {
		case <-p.dead:
			return p.err
		default:
			return errors.New("browser: the page runs already")
		}
	}
	var err error
	defer func() { p.end(err) }()
	err = p.tab.Run("")
	return err
}
