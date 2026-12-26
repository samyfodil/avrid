package page

import (
	"weak"

	"github.com/samyfodil/avrid/dom"
)

// handle holds a node for the Nodes of it: the page moves r when it
// compacts its document, and Adopt moves it to another page's document,
// doc. A node has one handle while Go holds a Node of it, which keeps the
// node; id is its Handle once asked for.
type handle struct {
	r   dom.Ref
	id  uint32
	doc *dom.Document
}

// handles are the page's handles, by node and by Handle, held weakly.
type handles struct {
	byRef  map[dom.Ref]weak.Pointer[handle]
	byID   map[uint32]weak.Pointer[handle]
	ids    *ids // the last Handle and listener given
	swept  int  // how many byRef held after it was last swept
	window *handle
}

// ids are the last Handle and ListenerID given by the pages that share
// them (see ShareHandles).
type ids struct {
	handle   uint32
	listener ListenerID
}

// counters are the ids p gives from.
func (p *Page) counters() *ids {
	if p.handles.ids == nil {
		p.handles.ids = new(ids)
	}
	return p.handles.ids
}

// ShareHandles has p give Handles and ListenerIDs from those o gives, so
// that one names a node or a listener of either page, as Adopt needs. p
// must have given none yet.
func (p *Page) ShareHandles(o *Page) { p.handles.ids = o.counters() }

// node is the Node of r.
func (p *Page) node(r dom.Ref) Node {
	hs := &p.handles
	switch r {
	case 0:
		return Node{}
	case windowRef:
		if hs.window == nil {
			hs.window = &handle{r: windowRef, doc: p.doc}
		}
		return Node{p, hs.window}
	}
	if w, ok := hs.byRef[r]; ok {
		if h := w.Value(); h != nil {
			return Node{p, h}
		}
	}
	if hs.byRef == nil {
		hs.byRef = make(map[dom.Ref]weak.Pointer[handle])
	}
	if len(hs.byRef) >= 2*hs.swept+64 {
		for k, w := range hs.byRef {
			if w.Value() == nil {
				delete(hs.byRef, k)
			}
		}
		hs.swept = len(hs.byRef)
	}
	h := &handle{r: r, doc: p.doc}
	hs.byRef[r] = weak.Make(h)
	return Node{p, h}
}

// Hold is a value that keeps n's handle, and so n's Handle, alive while it
// is held, for a binding to keep with its object of n. It is a pointer, so
// putting it in an interface does not allocate.
func (n Node) Hold() any {
	if n.h == nil {
		return nil
	}
	return n.h
}

// ref is n's node, none once Adopt moved it out of n's page.
func (n Node) ref() dom.Ref {
	if n.h == nil || n.h.doc != n.p.doc {
		return 0
	}
	return n.h.r
}

// Handle is a number that names n in its page, for a binding to keep in
// place of n: NodeOf gives n back for it while a Node of it is held. The
// zero Node's is 0. A Handle is never given again.
func (n Node) Handle() uint32 {
	if n.h == nil {
		return 0
	}
	hs := &n.p.handles
	if n.h.id == 0 {
		c := n.p.counters()
		c.handle++
		n.h.id = c.handle
		if hs.byID == nil {
			hs.byID = make(map[uint32]weak.Pointer[handle])
		}
		hs.byID[n.h.id] = weak.Make(n.h)
	}
	return n.h.id
}

// NodeOf is the node Handle h names, or the zero Node if no Node of it is
// held any more.
func (p *Page) NodeOf(h uint32) Node {
	w, ok := p.handles.byID[h]
	if !ok {
		return Node{}
	}
	if k := w.Value(); k != nil {
		return Node{p, k}
	}
	return Node{}
}

// dead takes out the Handles of the nodes no Node is held of, and returns
// them.
func (hs *handles) dead() []uint32 {
	var out []uint32
	for id, w := range hs.byID {
		if w.Value() == nil {
			delete(hs.byID, id)
			out = append(out, id)
		}
	}
	return out
}

// Flags are six bits a binding keeps on a node, which stay with it, as
// package js marks the scripts it ran.
type Flags = dom.Flags

// Flags are n's Flags.
func (n Node) Flags() Flags {
	if !n.node() {
		return 0
	}
	return n.p.doc.Flags(n.ref())
}

// SetFlags sets n's Flags to f.
func (n Node) SetFlags(f Flags) {
	if n.node() {
		n.p.doc.SetFlags(n.ref(), f)
	}
}
