// Package viewer shows a browser page in a window, with a toolbar to go
// back, forward, reload and to other addresses, for a person to review
// what avrid renders. It drives the page through the browser package's
// Page API, as any program does; the window is no part of the engine.
package viewer

import (
	"io"

	"github.com/samyfodil/avrid/browser"
	"github.com/samyfodil/avrid/host"
	"github.com/samyfodil/avrid/video"
)

// Options configure a Viewer.
type Options struct {
	// Width and Height are the window's size, px (0: 1280 by 800).
	Width, Height int
	// GPU, HWVideo, MuteAudio and Frames are as browser.Options has them.
	GPU       browser.GPUMode
	HWVideo   video.HWMode
	MuteAudio bool
	Frames    io.Writer
	// CJKFonts are the fonts for the toolbar's Chinese, Japanese and
	// Korean text, as browser.ContextOptions has them for pages.
	CJKFonts [2][]byte
}

// A Viewer is a window that shows a page, with a toolbar above it.
type Viewer struct {
	win  *host.Window
	bar  *toolbar
	page *browser.Page
}

// Open opens a window showing a page of context c, blank until it goes
// elsewhere, which Run then runs.
func Open(c *browser.Context, opt Options) (*Viewer, error) {
	if opt.Width <= 0 || opt.Height <= 0 {
		opt.Width, opt.Height = 1280, 800
	}
	win, err := host.Open("avrid", opt.Width, opt.Height)
	if err != nil {
		return nil, err
	}
	v, err := open(c, win, opt)
	if err != nil {
		win.Close()
		return nil, err
	}
	v.win = win
	return v, nil
}

// open is Open in window win.
func open(c *browser.Context, win browser.Window, opt Options) (*Viewer, error) {
	w, _ := win.Size()
	bar, err := newToolbar(w, opt.CJKFonts)
	if err != nil {
		return nil, err
	}
	p, err := c.NewWindowPage(win, browser.WindowOptions{Chrome: bar, GPU: opt.GPU, HWVideo: opt.HWVideo, MuteAudio: opt.MuteAudio, Frames: opt.Frames})
	if err != nil {
		bar.p.Close()
		return nil, err
	}
	bar.page = p
	bar.closed = func() { go p.Close() }
	return &Viewer{bar: bar, page: p}, nil
}

// Page is the page the viewer shows, which a program drives as it does
// any other.
func (v *Viewer) Page() *browser.Page { return v.page }

// Run shows the page until the window is closed or the page is, and then
// closes both. It runs on the calling goroutine, which must be the
// program's main one, as macOS and Windows give a window's events only to
// the thread that made it.
func (v *Viewer) Run() error {
	err := v.page.Run()
	v.page.Close()
	v.bar.p.Close()
	if v.win != nil {
		v.win.Close()
	}
	return err
}
