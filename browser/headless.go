package browser

import (
	"image"
	"sync"
	"time"

	"github.com/samyfodil/avrid/window"
)

// NewHeadless is a browser whose pages no window shows: a viewport width
// by height px, bare, as Options.Bare has it. Its input is what reaches
// it from Go, and Run runs it on the calling goroutine until Stop.
func NewHeadless(width, height int, opt Options) (*Browser, error) {
	opt.Bare = true
	h := &headless{w: max(width, 1), h: max(height, 1)}
	b, err := New(h, opt)
	if err != nil {
		return nil, err
	}
	h.wake = b.wake
	return b, nil
}

// headless is the window of a browser no one sees. It takes the events
// send queues, waits for them as the page's goroutine waits for a
// window's, woken as well by what comes for the page from elsewhere, and
// keeps the last frame shown.
type headless struct {
	w, h int
	wake chan struct{}

	mu     sync.Mutex
	queue  []window.Event
	frame  *image.RGBA
	title  string
	cursor string
}

func (h *headless) Poll(wait time.Duration) []window.Event {
	h.mu.Lock()
	if len(h.queue) == 0 && wait != 0 {
		h.mu.Unlock()
		var timeout <-chan time.Time
		if wait > 0 {
			t := time.NewTimer(wait)
			defer t.Stop()
			timeout = t.C
		}
		select {
		case <-h.wake:
		case <-timeout:
		}
		h.mu.Lock()
	}
	evs := h.queue
	h.queue = nil
	h.mu.Unlock()
	return evs
}

// send queues e for the page's goroutine, from any goroutine.
func (h *headless) send(e window.Event) {
	h.mu.Lock()
	h.queue = append(h.queue, e)
	h.mu.Unlock()
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *headless) Show(img *image.RGBA, at image.Point) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.frame == nil || h.frame.Rect != img.Rect {
		h.frame = image.NewRGBA(img.Rect)
	}
	copy(h.frame.Pix, img.Pix)
	return nil
}

// shown is a copy of the last frame shown, nil before the first.
func (h *headless) shown() *image.RGBA {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.frame == nil {
		return nil
	}
	f := image.NewRGBA(h.frame.Rect)
	copy(f.Pix, h.frame.Pix)
	return f
}

func (h *headless) SetTitle(t string) error {
	h.mu.Lock()
	h.title = t
	h.mu.Unlock()
	return nil
}

func (h *headless) SetCursor(c string) error {
	h.mu.Lock()
	h.cursor = c
	h.mu.Unlock()
	return nil
}

func (h *headless) Size() (int, int) { return h.w, h.h }
