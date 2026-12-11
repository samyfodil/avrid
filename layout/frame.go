package layout

import (
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// A frame (an iframe, or an object or embed showing a document) is drawn
// as Chrome draws one that is not composited: in the page's own tiles, at
// its place in paint order, its document's canvas over what the page
// painted under it. Layout gives it an image the size of its content box,
// which the page paints the document into when painting reaches it.

// Frame is a frame element Node and the image its document is painted
// into, which a CmdImage draws. Placeholder is set for an object or embed
// of a plugin type, whose document is Chrome's placeholder for a plugin
// it does not have.
type Frame struct {
	Node        dom.Ref
	Image       pagemem.Ref
	Placeholder bool
}

// What a laid out document is: the page, or the document of a frame whose
// element's color scheme is light or dark. A frame's canvas is
// transparent unless its color scheme is not its element's.
const (
	FramePage = iota
	FrameLight
	FrameDark
)

// frameImage draws frame element n's document, or the plugin
// placeholder's, into its content box at (x, y), w×h.
func (e *engine) frameImage(n dom.Ref, x, y, w, h float32, plugin bool) {
	x0, y0, x1, y1 := snap(x), snap(y), snap(x+w), snap(y+h)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	bw, bh := uint32(x1-x0), uint32(y1-y0)
	ref := e.frame.Alloc(uint32(unsafe.Sizeof(Image{})), 4)
	*(*Image)(e.mem.Ptr(ref)) = Image{Pix: e.frame.Alloc(4*(bw+1)*(bh+1), 4), W: bw, H: bh}
	e.list.add(CmdImage, x0, y0, int32(bw), int32(bh), 0, ref)
	if e.list.Frames.Cap() == 0 {
		e.list.Frames = pagemem.NewVec[Frame](e.frame, 4)
	}
	e.list.Frames.Push(Frame{Node: n, Image: ref, Placeholder: plugin})
}
