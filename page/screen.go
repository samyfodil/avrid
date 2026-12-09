package page

import (
	"image"

	"github.com/samyfodil/avrid/css"
)

// Screen is where a page is shown, in CSS px: the screen's size, the part
// of it windows may take, less task bars and docks, and the window, its
// frame and the browser's bars included, on the screen.
type Screen struct {
	Size   image.Point
	Avail  image.Rectangle
	Window image.Rectangle
}

// Screen is the screen and window the page is shown in, as Options.Screen
// has them: a window not given is the viewport, at the screen's top left,
// a screen not given the window's size, and an available area not given
// all of the screen.
func (p *Page) Screen() Screen { return p.opt.screen() }

// SetScreen sets the screen and window the page is shown in, as
// Options.Screen does, for the next render.
func (p *Page) SetScreen(s Screen) {
	if s != p.opt.Screen {
		p.opt.Screen = s
		p.dirty, p.touchedAll = true, true
	}
}

func (o *Options) screen() Screen {
	s := o.Screen
	if s.Window.Empty() {
		s.Window = image.Rect(0, 0, o.Width, o.Height)
	}
	if s.Size == (image.Point{}) {
		s.Size = s.Window.Max
	}
	if s.Avail.Empty() {
		s.Avail = image.Rectangle{Max: s.Size}
	}
	return s
}

// media is what the page's media queries match: its viewport, its
// screen's size and whether the system is in dark mode.
func (o *Options) media() css.Media {
	s := o.screen().Size
	return css.Media{Width: float64(o.Width), Height: float64(o.Height), DeviceWidth: float64(s.X), DeviceHeight: float64(s.Y), Dark: o.Dark}
}
