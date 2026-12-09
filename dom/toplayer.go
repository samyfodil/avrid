package dom

// Layered is an element in the top layer: a dialog shown modally, with
// Modal set, a popover showing, with Popover set, or an element shown
// fullscreen, with Fullscreen set, and Frame if it is a frame element
// whose document shows an element of its own fullscreen.
type Layered struct {
	Ref               Ref
	Modal, Popover    bool
	Fullscreen, Frame bool
}

// Layer is element n's place in the top layer, if it is in it.
func (d *Document) Layer(n Ref) (Layered, bool) {
	for _, l := range d.TopLayer {
		if l.Ref == n {
			return l, true
		}
	}
	return Layered{}, false
}

// AddTopLayer puts l's element on top of the top layer, or if it is in it
// already sets how it is there.
func (d *Document) AddTopLayer(l Layered) {
	for i := range d.TopLayer {
		if d.TopLayer[i].Ref == l.Ref {
			d.TopLayer[i] = l
			d.layerChanged(l.Ref)
			return
		}
	}
	d.TopLayer = append(d.TopLayer, l)
	d.layerChanged(l.Ref)
}

// Modal is the topmost dialog shown modally, which makes the rest of the
// document inert, or 0 if none.
func (d *Document) Modal() Ref {
	for i := len(d.TopLayer) - 1; i >= 0; i-- {
		if d.TopLayer[i].Modal {
			return d.TopLayer[i].Ref
		}
	}
	return 0
}

// FullscreenElement is the element shown fullscreen last of those in the
// top layer, or 0 if none.
func (d *Document) FullscreenElement() Ref {
	for i := len(d.TopLayer) - 1; i >= 0; i-- {
		if d.TopLayer[i].Fullscreen {
			return d.TopLayer[i].Ref
		}
	}
	return 0
}

// RemoveTopLayer takes element n out of the top layer.
func (d *Document) RemoveTopLayer(n Ref) {
	for i, l := range d.TopLayer {
		if l.Ref == n {
			d.TopLayer = append(d.TopLayer[:i], d.TopLayer[i+1:]...)
			d.layerChanged(n)
			return
		}
	}
}

var popoverAttr = []byte("popover")

// layerChanged records that n entered or left the top layer, which changes
// what :modal, :popover-open and :fullscreen match, as a change of its popover
// attribute, which reaches all elements' styles.
func (d *Document) layerChanged(n Ref) {
	d.record(Change{Kind: ChangeAttr, Node: n, name: d.arena.Bytes(popoverAttr), nameLen: uint32(len(popoverAttr))})
}
