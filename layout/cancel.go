package layout

import (
	_ "embed"
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Blink's search cancel button resources at 1x: IDR_SEARCH_CANCEL, pressed,
// and their dark scheme versions.
var (
	//go:embed search_cancel.png
	cancelPNG []byte
	//go:embed search_cancel_pressed.png
	cancelPressedPNG []byte
	//go:embed search_cancel_dark_mode.png
	cancelDarkPNG []byte
	//go:embed search_cancel_pressed_dark_mode.png
	cancelDarkPressedPNG []byte
)

// CancelButton is where the cancel button of a search field with style s
// is in its content box, cw wide: x from the box's left, size the side of
// its square, and take the width it keeps from the text with its margins,
// 1px before it and 3px after, shown or not. Chrome scales it with the
// font, 9px at 13px, within 5 to 21px. The author's style for it drops
// its box with display:none, or only its look, reported by look, with
// appearance:none.
func CancelButton(mem *pagemem.Memory, s *style.Style, cw float32) (x, size, take float32, look bool) {
	look = true
	if r := s.X(mem).Inner; r != 0 {
		c := style.Get(mem, r)
		if c.Display == style.DisplayNone {
			return 0, 0, 0, false
		}
		look = !c.X(mem).NoAppearance
	}
	size = float32(math.Round(float64(min(max(5, 9*(s.Size/13)), 21))))
	take = min(size+4, cw)
	x = cw - 3 - size
	if s.RTL() {
		x = 3
	}
	return x, size, take, look
}

// cancel draws search field n's cancel button in its content box at (cx,
// cy), cw×ch, while it shows: with a value, enabled and not read-only,
// focused or under the mouse. Blink draws its image stretched over the
// button, centered in the box, pressed while a press on it lasts.
func (e *engine) cancel(n dom.Ref, s *style.Style, cx, cy, cw, ch float32) {
	x, size, _, look := CancelButton(e.mem, s, cw)
	if !look || size <= 0 || !e.hasValue(n) || !e.spinShown(n) {
		return
	}
	i := 0
	if e.partState(n) == ctlPress {
		i = 1
	}
	if s.Scheme == style.SchemeDark {
		i += 2
	}
	ref := e.cancelImg[i]
	if ref == 0 {
		img, err := imgdec.Decode([4][]byte{cancelPNG, cancelPressedPNG, cancelDarkPNG, cancelDarkPressedPNG}[i], e.frame, e.scratch, 1<<10)
		if err != nil {
			return
		}
		ref = e.frame.Alloc(uint32(unsafe.Sizeof(Image{})), 4)
		*(*Image)(e.mem.Ptr(ref)) = Image{Pix: img.Pix, W: img.W, H: img.H}
		e.cancelImg[i] = ref
	}
	side := int32(size)
	fill, _ := e.imageLevel(ref, (*Image)(e.mem.Ptr(ref)), [4]int32{0, 0, side, side})
	e.list.add(CmdImage, snap(cx+x), snap(cy+(ch-size)/2), side, side, 0, fill)
}
