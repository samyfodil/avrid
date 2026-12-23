package host

import "github.com/samyfodil/avrid/window"

// The window's events and handles are package window's, which the
// browser and programs with no native window use too.
type (
	Event      = window.Event
	Kind       = window.Kind
	Mods       = window.Mods
	Handle     = window.Handle
	HandleKind = window.HandleKind
)

const (
	Close      = window.Close
	Resize     = window.Resize
	Expose     = window.Expose
	MouseMove  = window.MouseMove
	MouseLeave = window.MouseLeave
	MouseDown  = window.MouseDown
	MouseUp    = window.MouseUp
	Wheel      = window.Wheel
	KeyDown    = window.KeyDown
	KeyUp      = window.KeyUp
	Focus      = window.Focus
	Blur       = window.Blur
	Hidden     = window.Hidden
	Visible    = window.Visible
	DragOver   = window.DragOver
	DragLeave  = window.DragLeave
	Drop       = window.Drop
	Windowed   = window.Windowed
	Closed     = window.Closed
	Move       = window.Move
	Menu       = window.Menu
	DragEnd    = window.DragEnd

	NoHandle = window.NoHandle
	Xlib     = window.Xlib
	Win32    = window.Win32
	Metal    = window.Metal
)

// ErrUnsupported is the error Open returns where the package has no
// window system yet.
var ErrUnsupported = window.ErrUnsupported
