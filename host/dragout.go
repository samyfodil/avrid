package host

import (
	"errors"
	"net/url"
	"path/filepath"
	"strings"
)

// StartDrag drags d out of the window, as a page's drag the mouse takes
// out of it does: called with the main mouse button held, it hands the
// drag to the window system, for the program it is dropped on, or the
// window, to take. allowed are the operations it allows, as a page's
// effectAllowed names them, "uninitialized" or "" all. Poll gives the
// MouseUp at once, as StartMove does, and a DragEnd once the drag is
// over, whose Effect is what the drop did with it. With the button not
// held it starts nothing, and says so.
func (w *Window) StartDrag(d DragData, allowed string) error {
	if w.down.Kind != MouseDown || w.dragged {
		return errNotHeld
	}
	if err := w.b.dragOut(offerOf(d), opsAllowed(allowed)); err != nil {
		return err
	}
	w.dragged = true
	up := w.down
	up.Kind = MouseUp
	w.ups = append(w.ups, up)
	return nil
}

var (
	errDragging = errors.New("window: a drag out of the window is under way")
	errNotHeld  = errors.New("window: a drag out with the main button not held")
)

// Drag operations, as a mask of those a drag allows.
const (
	opCopy = 1 << iota
	opLink
	opMove
)

// opsAllowed is the operations effectAllowed v allows.
func opsAllowed(v string) int {
	switch v {
	case "copy":
		return opCopy
	case "link":
		return opLink
	case "move":
		return opMove
	case "copyLink":
		return opCopy | opLink
	case "copyMove":
		return opCopy | opMove
	case "linkMove":
		return opLink | opMove
	case "none":
		return 0
	}
	return opCopy | opLink | opMove
}

// effectOf is the effect a drop that did op did, the first of copy,
// move and link in op, as Chrome's drag sources read the operation
// their target picked.
func effectOf(op int) string {
	switch {
	case op&opCopy != 0:
		return "copy"
	case op&opMove != 0:
		return "move"
	case op&opLink != 0:
		return "link"
	}
	return "none"
}

// offer is what a drag out of a window offers other programs, as
// Chrome's PrepareDragData puts a page's drag to its exchange data: the
// string, which is the URL's where the drag has no text, the URL and
// its title, the markup and the files.
type offer struct {
	text, url, title, html string
	hasText, hasHTML       bool
	files                  []string
}

func offerOf(d DragData) offer {
	var o offer
	for _, it := range d.Items {
		switch it.Type {
		case "text/plain":
			o.text, o.hasText = it.Data, true
		case "text/uri-list":
			for _, l := range strings.Split(it.Data, "\n") {
				if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
					continue
				}
				if u := webURL(l); u != "" && o.url == "" {
					o.url = u
				}
			}
		case "text/html":
			o.html, o.hasHTML = it.Data, it.Data != ""
		}
	}
	if !o.hasText && o.url != "" {
		o.text, o.hasText = o.url, true
	}
	for _, f := range d.Files {
		if filepath.IsAbs(f) {
			o.files = append(o.files, f)
		}
	}
	return o
}

// fileURLs are the file: URLs of paths, sep between them.
func fileURLs(paths []string, sep string) string {
	us := make([]string, len(paths))
	for i, p := range paths {
		us[i] = (&url.URL{Scheme: "file", Path: filepath.ToSlash(p)}).String()
	}
	return strings.Join(us, sep)
}
