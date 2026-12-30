package page

import (
	"weak"

	"github.com/samyfodil/avrid/dom"
)

// collectFloor is how many pages of memory the document of a live page
// takes before Render reclaims those of nodes it no longer holds, and
// collectNodeFloor how many nodes it makes.
const (
	collectFloor     = 64
	collectNodeFloor = 4096
)

// OnCollect sets fn to be called as Collect starts, with the Handles of
// the nodes no Node is held of any more: a binding forgets them, and lets
// go of Nodes it held only to give them out.
func (p *Page) OnCollect(fn func(dead []uint32)) { p.onCollect = fn }

// Collect reclaims the memory of the nodes the document no longer has
// and no Node is held of, copying the others to fresh memory. Render
// collects when the document's memory or the number of nodes it has made
// has doubled since it last did, as the tables styling and layout keep
// are sized by that number. It
// does nothing while a listener or a script the parser runs is running,
// or for a page of shadow trees.
func (p *Page) Collect() {
	if !p.live || p.failed != nil || p.busy > 0 || !p.doc.Compactable() {
		return
	}
	p.ungenerate()
	// The author sheet reads the text of <style> elements in place,
	// which compaction moves.
	p.sheetKey = 0
	dead := p.handles.dead()
	p.dropCanvases(dead)
	p.dropVideos(dead)
	if p.onCollect != nil {
		p.onCollect(dead)
	}
	hs := &p.handles
	var live []*handle
	for _, w := range hs.byRef {
		if h := w.Value(); h != nil {
			live = append(live, h)
		}
	}
	roots := make([]dom.Ref, len(live), len(live)+len(p.toggles)+len(p.selChanges)+len(p.toplayer.frameEvents))
	for i, h := range live {
		roots[i] = h.r
	}
	for r := range p.toggles {
		roots = append(roots, r)
	}
	for r := range p.selChanges {
		roots = append(roots, r)
	}
	for _, f := range p.toplayer.frameEvents {
		roots = append(roots, f.r)
	}
	fwd := p.doc.Compact(&p.docSpare, &p.scratch, roots)
	hs.byRef = make(map[dom.Ref]weak.Pointer[handle], len(live))
	for _, h := range live {
		h.r = fwd(h.r)
		hs.byRef[h.r] = weak.Make(h)
	}
	hs.swept = len(hs.byRef)
	byNode := make(map[dom.Ref][]*listener, len(p.events.byNode))
	for r, ls := range p.events.byNode {
		if r == windowRef {
			byNode[r] = ls
		} else if r = fwd(r); r != 0 {
			byNode[r] = ls
		}
	}
	p.events.byNode = byNode
	gone := p.gone[:0]
	for _, r := range p.gone {
		if r = fwd(r); r != 0 {
			gone = append(gone, r)
		}
	}
	p.gone = gone
	sels := p.sels[:0]
	for _, s := range p.sels {
		if s.n = fwd(s.n); s.n != 0 {
			sels = append(sels, s)
		}
	}
	clear(p.sels[len(sels):])
	p.sels = sels
	p.unchanged.n = fwd(p.unchanged.n)
	p.docSel, p.treeDocSel = p.docSel.forward(fwd), p.treeDocSel.forward(fwd)
	p.adopted = forwardKeys(p.adopted, fwd)
	p.cssom = forwardKeys(p.cssom, fwd)
	p.sheetEpochs = forwardKeys(p.sheetEpochs, fwd)
	p.liveFrames = forwardKeys(p.liveFrames, fwd)
	p.objPDFs = forwardKeys(p.objPDFs, fwd)
	p.closedDocs = forwardKeys(p.closedDocs, fwd)
	p.scrolls = forwardKeys(p.scrolls, fwd)
	p.flat = forwardKeys(p.flat, fwd)
	p.bars = forwardKeys(p.bars, fwd)
	p.scrollerAt = nil
	moved := p.boxScrolled[:0]
	for _, r := range p.boxScrolled {
		if r = fwd(r); r != 0 {
			moved = append(moved, r)
		}
	}
	p.boxScrolled = moved
	p.forwardFrames(fwd)
	p.forwardLayers(fwd)
	if len(p.toggles) > 0 {
		toggles := make(map[dom.Ref]*toggleTask, len(p.toggles))
		for r, t := range p.toggles {
			if r = fwd(r); r != 0 {
				toggles[r] = t
			}
		}
		p.toggles = toggles
	}
	if len(p.selChanges) > 0 {
		changes := make(map[dom.Ref]*selChange, len(p.selChanges))
		for r, t := range p.selChanges {
			if r = fwd(r); r != 0 {
				changes[r] = t
			}
		}
		p.selChanges = changes
	}
	if len(p.pending) > 0 {
		pending := make(map[dom.Ref]struct{}, len(p.pending))
		for r := range p.pending {
			if r = fwd(r); r != 0 {
				pending[r] = struct{}{}
			}
		}
		p.pending = pending
	}
	if len(p.opt.bases) > 0 {
		bases := make(map[heldKey]string, len(p.opt.bases))
		for k, b := range p.opt.bases {
			if k.n = fwd(k.n); k.n != 0 {
				bases[k] = b
			}
		}
		p.opt.bases = bases
	}
	if len(p.opt.sheetLoads) > 0 {
		loads := make(map[sheetKey]sheetLoad, len(p.opt.sheetLoads))
		for k, l := range p.opt.sheetLoads {
			if k.n = fwd(k.n); k.n != 0 {
				loads[k] = l
			}
		}
		p.opt.sheetLoads = loads
	}
	if len(p.files) > 0 {
		files := make(map[dom.Ref]pickedFiles, len(p.files))
		for r, f := range p.files {
			if r = fwd(r); r != 0 {
				files[r] = f
			}
		}
		p.files = files
	}
	p.faceValues = forwardKeys(p.faceValues, fwd)
	p.internalsAria = forwardKeys(p.internalsAria, fwd)
	p.internalsRefs = forwardKeys(p.internalsRefs, fwd)
	p.faceStates = forwardKeys(p.faceStates, fwd)
	p.styler.Forward(fwd)
	// The copies of <use> elements are out of the tree: they are made
	// again.
	p.useClones.Truncate(0)
	p.useCopies.Truncate(0)
	p.usesAt = 0
	p.docArena, p.docSpare = p.docSpare, p.docArena
	p.docSpare.Reset()
	p.scratch.Reset()
	p.forgetStyles()
	p.containers.reset()
	p.content.forward(fwd)
	p.setList(nil)
	p.collected, p.collectedNodes = p.docArena.Pages(), p.doc.Nodes
	p.dirty, p.touchedAll = true, true
}

// collectDue reports whether Render should Collect first.
func (p *Page) collectDue() bool {
	return p.docArena.Pages() > max(2*p.collected, collectFloor) || p.doc.Nodes > max(2*p.collectedNodes, collectNodeFloor)
}

// Disconnected gives the Handles of the nodes that left the document
// since it was last called, and are out of it now, of those a Node is
// held of that was given its Handle: a binding lets go of what it kept
// of them for the document. The first call starts the record.
func (p *Page) Disconnected() []uint32 {
	p.tracking = true
	if len(p.gone) == 0 {
		return nil
	}
	p.ungenerate()
	d := p.doc
	var out []uint32
	for _, top := range p.gone {
		if p.connected(top) {
			continue
		}
		for r := top; r != 0; r = nextNode(d, r, top) {
			if w, ok := p.handles.byRef[r]; ok {
				if h := w.Value(); h != nil && h.id != 0 {
					out = append(out, h.id)
				}
			}
		}
	}
	p.gone = p.gone[:0]
	return out
}

// connected reports whether node r is in the document, or in a shadow
// tree whose host is.
func (p *Page) connected(r dom.Ref) bool {
	d := p.doc
	for r != 0 {
		if r == d.Root {
			return true
		}
		if pr := d.Parent(r); pr != 0 {
			r = pr
		} else {
			r = d.ShadowHost(r)
		}
	}
	return false
}

// OnLeaving sets fn to be called as subtree n is about to leave its
// parent, still in it, as Blink disconnects the frames in a node it
// removes: what fn runs may not change the tree.
func (p *Page) OnLeaving(fn func(n Node)) { p.onLeaving = fn }

// leaving records that node r may leave the document, for Disconnected,
// and drops the styles of its subtree: out of the document it has none,
// and the ones it had may be freed before it is put back.
func (p *Page) leaving(r dom.Ref) {
	d := p.doc
	if d.Parent(r) == 0 {
		return
	}
	if p.onLeaving != nil {
		p.onLeaving(p.node(r))
	}
	if p.tracking {
		p.gone = append(p.gone, r)
	}
	if len(p.cssom) > 0 {
		p.cssomLeaving(r)
	}
	p.layersLeaving(r)
	// A style sheet put in the document again loads against its base URL
	// then.
	held := len(p.opt.bases) > 0
	for n := r; n != 0; n = nextNode(d, n, r) {
		d.SetAux(n, 0)
		if held && (d.Tag(n) == dom.TagStyle || d.IsHTML(n, dom.TagLink)) {
			delete(p.opt.bases, heldKey{n, heldLoad})
		}
	}
}
