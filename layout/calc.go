package layout

import (
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// binding is the style element n is laid out with while it is bound: its
// computed style with the lengths in Ext.Calc resolved.
type binding struct {
	n   dom.Ref
	ref pagemem.Ref
}

// ref is the style element or text n is laid out with.
func (e *engine) ref(n dom.Ref) pagemem.Ref {
	if n == e.turnRoot && n != 0 {
		return e.turnRef
	}
	if n == e.phHost && n != 0 {
		return e.phRef
	}
	r := e.doc.Aux(n)
	if e.binds.Len() != 0 && bound(e.style(r)) {
		bs := e.binds.Slice()
		for i := len(bs) - 1; i >= 0; i-- {
			if bs[i].n == n {
				return bs[i].ref
			}
		}
	}
	return e.turned(r)
}

// bound reports whether an element with style s may be laid out with a
// style of its own: calc() lengths resolved, or a table's collapsed borders.
func bound(s *style.Style) bool {
	return s.Flags&style.Calc != 0 || s.Flags&style.Collapse != 0 &&
		(s.Display == style.DisplayCell || s.Display == style.DisplayTable || s.Display == style.DisplayInlineTable)
}

// bind resolves the Ext.Calc lengths of element n against a containing
// block cbw wide and cbh high (style.Auto if indefinite), until unbind is
// called with the mark it returns. Unbound, n has its computed style,
// whose fields hold what applies when the percentages can't be resolved,
// as in intrinsic sizes.
func (e *engine) bind(n dom.Ref, cbw, cbh float32) int {
	mark := e.binds.Len()
	if !e.isElement(n) {
		return mark
	}
	s := e.style(e.turned(e.doc.Aux(n)))
	if s.Flags&style.Calc == 0 {
		return mark
	}
	r := e.frame.Alloc(uint32(unsafe.Sizeof(style.Style{})), uint32(unsafe.Alignof(style.Style{})))
	u := e.style(r)
	*u = *s
	resolveCalc(u, s.X(e.mem), e.mem, cbw, cbh)
	e.binds.Push(binding{n: n, ref: r})
	return mark
}

func (e *engine) unbind(mark int) { e.binds.Truncate(mark) }

// resolveCalc writes the lengths in x.Calc, resolved, to u.
func resolveCalc(u *style.Style, x *style.Ext, m *pagemem.Memory, cbw, cbh float32) {
	u.Flags &^= style.Calc
	for slot := range style.NumSlots {
		if x.CalcSet&(1<<slot) == 0 || slot == style.SlotBasis {
			continue
		}
		base := cbw
		vertical := slot == style.SlotHeight || slot == style.SlotMinHeight || slot == style.SlotMaxHeight ||
			slot == style.SlotInset+style.Top || slot == style.SlotInset+style.Bottom
		if vertical {
			if cbh == style.Auto {
				if slot >= style.SlotInset {
					// As a percentage of an indefinite height, auto.
					u.Inset[slot-style.SlotInset] = 0
					u.Flags |= style.AutoTop << (slot - style.SlotInset)
				}
				continue
			}
			base = cbh
		}
		v := style.LU(reach(x.CalcAt(m, slot, base)))
		switch {
		case slot == style.SlotWidth:
			u.Width = max(v, 0)
			u.Flags &^= style.PctWidth
		case slot == style.SlotHeight:
			u.Height = max(v, 0)
			u.Flags &^= style.PctHeight
		case slot == style.SlotMinWidth:
			u.MinWidth = max(v, 0)
			u.Flags &^= style.PctMinWidth
		case slot == style.SlotMaxWidth:
			u.MaxWidth = max(v, 0)
			u.Flags &^= style.PctMaxWidth
		case slot == style.SlotMinHeight:
			u.MinHeight = max(v, 0)
		case slot == style.SlotMaxHeight:
			u.MaxHeight = max(v, 0)
		case slot < style.SlotPad:
			u.Margin[slot-style.SlotMargin] = v
		case slot < style.SlotInset:
			side := slot - style.SlotPad
			u.Pad[side] = max(v, 0)
			gx, gy := u.Gutters()
			switch {
			case side == style.Bottom:
				u.Pad[side] += gy
			case side == style.Right && !u.RTL(), side == style.Left && u.RTL():
				u.Pad[side] += gx
			}
		default:
			u.Inset[slot-style.SlotInset] = v
		}
	}
}
