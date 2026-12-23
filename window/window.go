// Package window is the input and native handles of a window that shows
// pages avrid renders: the events a browser.Window reports, and the
// handle a GPU surface is made on. Package host opens such windows on the
// system; a program with no native window, an agent's, makes its own.
package window

import "errors"

// Kind is what an Event reports.
type Kind uint8

const (
	// Close is the user asking to close the window, which stays open
	// until the program closes it.
	Close Kind = iota + 1
	// Resize is the window's size changing to Width×Height.
	Resize
	// Expose is part of the window needing to be shown again.
	Expose
	// MouseMove is the pointer moving to (X, Y).
	MouseMove
	// MouseLeave is the pointer leaving the window.
	MouseLeave
	// MouseDown and MouseUp are Button pressed and released at (X, Y).
	MouseDown
	MouseUp
	// Wheel is the wheel turned at (X, Y) by DX, DY px.
	Wheel
	// KeyDown and KeyUp are a key pressed and released: Key its DOM key
	// value, as "a", "A" or "Enter", and Code its physical key, as "KeyA".
	KeyDown
	KeyUp
	// Focus and Blur are the window gaining and losing the keyboard.
	Focus
	Blur
	// Hidden is the window no longer seen, minimized or, where the
	// system tells, covered; Visible is it seen again.
	Hidden
	Visible
	// DragOver is files from another program dragged over the window to
	// (X, Y), Paths their paths; DragLeave is them dragged out of it,
	// and Drop them dropped at (X, Y).
	DragOver
	DragLeave
	Drop
	// Windowed is the window taken out of fullscreen by the user or the
	// system rather than by SetFullscreen.
	Windowed
	// Closed is the window gone without the program closing it, its
	// window system gone, say. Poll returns it from then on.
	Closed
	// Move is the window moved, by the user, the system or SetPosition,
	// to (X, Y), as Position has it.
	Move
	// Menu is the user choosing the item of the window's menu whose ID
	// is Item, from the menu or with its shortcut.
	Menu
)

// Event is input to the window, or a change to it.
type Event struct {
	Kind Kind
	// X and Y are the pointer's position in the window, px.
	X, Y float64
	// Button is the mouse button numbered as the DOM's: 0 the main one,
	// 1 the middle, 2 the secondary, 3 back and 4 forward.
	Button int
	// Clicks is how many presses in a row a MouseDown is, 2 for the
	// second of a double click, or 0 to count them as Chrome does: a
	// press of the same button with the same modifiers within 500ms and
	// 2px of the last repeats it, up to 3.
	Clicks int
	// DX and DY are how far the wheel scrolls, px.
	DX, DY float64
	// Width and Height are the window's new size.
	Width, Height int
	Key, Code     string
	Mods          Mods
	Paths         []string
	// Item is the ID of the menu item a Menu event chose.
	Item int
}

// Mods are the modifier keys held.
type Mods struct{ Alt, Ctrl, Meta, Shift bool }

// ErrUnsupported is the error Open returns where the package has no
// window system yet.
var ErrUnsupported = errors.New("window: not supported on this system yet")
