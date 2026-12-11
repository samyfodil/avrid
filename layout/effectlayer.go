package layout

import (
	"slices"

	"github.com/samyfodil/avrid/pagemem"
)

// compositeEffects marks composited the boxes with an opacity that Blink
// cannot draw in the layer of what is under them. It puts the paint
// chunks of each effect, in order, in layers: one goes in the last layer
// before it that takes it (see caretLayer.merge), unless one it reaches
// comes first, and else in a new layer. An effect left with one layer is
// drawn in the layer it goes in, and one left with more is composited.
// A chunk is what a box with a layer of its own paints, within one
// overflow clip, and the commands are taken in the stream's order, n0
// long. An effect around a transform, a mask, a backdrop filter or a
// composited box or in the top layer is left drawn as one layer; a box
// composited for itself is drawn in a surface if it has more than one.
func (e *engine) compositeEffects(n0 uint32) {
	e.lcdKept = pagemem.NewVec[uint32](e.scratch, 0)
	l := e.list
	groups := e.groups.Slice()
	for g := range groups {
		if gr := &groups[g]; gr.surface {
			gr.comp, gr.surface = gr.direct, false
		}
	}
	runs := l.runs.Slice()
	z := effectLayers{e: e, groups: groups, cmds: l.Cmds.Slice()}
	fades := false
	tainted := pagemem.MakeVec[bool](e.scratch, len(groups))
	z.tainted = tainted.Slice()
	for g := 1; g < len(groups); g++ {
		gr := &groups[g]
		fades = fades || gr.alpha != 255
		from := uint32(g)
		if gr.direct && gr.xform == 0 && gr.mask == 0 && gr.backdrop == 0 && gr.top == 0 {
			from = gr.parent
		} else if !gr.comp && gr.xform == 0 && gr.mask == 0 && gr.backdrop == 0 && gr.top == 0 {
			continue
		}
		for k := from; k != 0 && !z.tainted[k]; k = groups[k].parent {
			z.tainted[k] = true
		}
	}
	if !fades {
		return
	}
	effect := pagemem.MakeVec[uint32](e.scratch, len(groups))
	z.effect = effect.Slice()
	for g := 1; g < len(groups); g++ {
		if gr := &groups[g]; gr.alpha != 255 || gr.comp {
			z.effect[g] = uint32(g)
		} else {
			z.effect[g] = z.effect[gr.parent]
		}
	}
	end := func(r uint32) uint32 {
		if int(r)+1 < len(runs) {
			return runs[r+1].start
		}
		return n0
	}
	items := pagemem.NewVec[drawn](e.scratch, 64)
	add := func(r uint32) {
		g := runs[r].key / nPhases
		for i := runs[r].start; i < end(r); i++ {
			if z.cmds[i].Draws() {
				items.Push(drawn{i, g})
			}
		}
	}
	for r := range uint32(len(runs)) {
		if runs[r].anchor != 0 {
			continue
		}
		add(r)
		for m := runs[r].after; m != 0; m = runs[m-1].after {
			add(m - 1)
		}
	}
	z.items = items.Slice()
	z.natives = e.natives.Slice()
	slices.Sort(z.natives)
	z.layers = pagemem.NewVec[effectLayer](e.scratch, 16)
	z.into = pagemem.NewVec[uint32](e.scratch, 16)
	z.glyphs = pagemem.NewVec[[2]uint32](e.scratch, 16)
	z.comps = pagemem.NewVec[uint32](e.scratch, 4)
	z.layerize(0)
	z.composite()
}

// effectLayers lays out the paint chunks of the effects of a page in
// layers, as Blink does.
type effectLayers struct {
	e       *engine
	groups  []group
	cmds    []Cmd
	items   []drawn
	k       int
	natives []uint32
	// effect is each group's nearest box with an opacity or composited,
	// itself or an ancestor, 0 for none.
	effect []uint32
	// tainted is set for a group around a transform, a mask, a backdrop
	// filter or a composited box.
	tainted []bool
	// layers are the layers so far. Each new one gets an id, and into
	// has, for each id, 1 + the id of the layer it went into, if any;
	// glyphs are the glyphs drawn, each with the id of its first layer.
	layers pagemem.Vec[effectLayer]
	into   pagemem.Vec[uint32]
	glyphs pagemem.Vec[[2]uint32]
	// comps are the effects left with more than one layer.
	comps pagemem.Vec[uint32]
}

// effectLayer is a layer and the effect it is in.
type effectLayer struct {
	caretLayer
	of, id uint32
}

// drawn is a drawing command of the stream and its group.
type drawn struct{ i, g uint32 }

// layerize lays out in layers the chunks from the next one on that are in
// effect cur, as LayerizeGroup does, compositing those of its effects it
// must.
func (z *effectLayers) layerize(cur uint32) {
	first := z.layers.Len()
	for z.k < len(z.items) {
		it := z.items[z.k]
		if ce := z.effect[it.g]; ce == cur {
			if !z.chunk(cur) {
				continue
			}
		} else {
			sub := z.under(cur, ce)
			if sub == 0 {
				break
			}
			at := z.layers.Len()
			z.layerize(sub)
			n := z.layers.Len() - at
			if n > 1 && z.tainted[sub] {
				z.join(at)
				n = 1
			}
			if n == 0 {
				continue
			}
			if n > 1 {
				z.comps.Push(sub)
				continue
			}
			if z.groups[sub].comp {
				continue
			}
			z.layers.At(at).of = cur
		}
		ls := z.layers.Slice()
		last := &ls[len(ls)-1]
		for k := len(ls) - 2; k >= first; k-- {
			if ls[k].of == cur && ls[k].merge(&last.caretLayer) {
				*z.into.At(int(last.id)) = ls[k].id + 1
				z.layers.Truncate(len(ls) - 1)
				break
			}
			if overlap(ls[k].bounds, last.bounds) {
				break
			}
		}
	}
}

// under is the effect in cur that effect ce is in, or is, if any.
func (z *effectLayers) under(cur, ce uint32) uint32 {
	for ce != 0 {
		p := z.effect[z.groups[ce].parent]
		if p == cur {
			return ce
		}
		ce = p
	}
	return 0
}

// chunk adds a layer of the next chunk, in effect cur: the commands from
// the next on in the same box with a layer of its own and overflow clip.
// It reports whether the chunk draws anything.
func (z *effectLayers) chunk(cur uint32) bool {
	l := effectLayer{caretLayer{bounds: [4]int32{1 << 30, 1 << 30, -1 << 30, -1 << 30}, onOpaque: true}, cur, uint32(z.into.Len())}
	var key [2]uint32
	for n := 0; z.k < len(z.items); n++ {
		it := z.items[z.k]
		if z.effect[it.g] != cur {
			break
		}
		c := &z.cmds[it.i]
		k := [2]uint32{z.owner(it.g, cur), c.Clip}
		if n > 0 && k != key {
			break
		}
		key = k
		z.k++
		b := [4]int32{c.X, c.Y, c.X + c.W, c.Y + c.H}
		if c.Clip != 0 {
			q := &z.cmds[c.Clip-1]
			b = [4]int32{max(b[0], q.X), max(b[1], q.Y), min(b[2], q.X+q.W), min(b[3], q.Y+q.H)}
		}
		if b[0] >= b[2] || b[1] >= b[3] {
			continue
		}
		l.bounds = spanRect(l.bounds, b)
		if z.e.takeIn(&l.caretLayer, c, it.i, b, z.natives) {
			z.glyphs.Push([2]uint32{it.i, l.id})
		}
	}
	if l.bounds[0] >= l.bounds[2] {
		return false
	}
	z.into.Push(0)
	z.layers.Push(l)
	return true
}

// owner is the box with a layer of its own that group g paints in, up to
// effect cur.
func (z *effectLayers) owner(g, cur uint32) uint32 {
	for g != cur && g != 0 {
		gr := &z.groups[g]
		if gr.pos || gr.phase == phasePos || gr.phase == phaseNeg {
			break
		}
		g = gr.parent
	}
	return g
}

// join makes the layers from at on one.
func (z *effectLayers) join(at int) {
	ls := z.layers.Slice()
	j := &ls[at]
	for _, l := range ls[at+1:] {
		j.bounds = spanRect(j.bounds, l.bounds)
		j.text, j.onOpaque = j.text || l.text, j.onOpaque && l.onOpaque
		*z.into.At(int(l.id)) = j.id + 1
	}
	j.opaque = [4]int32{}
	z.layers.Truncate(at + 1)
}

// composite marks the effects left with more than one layer as drawn in
// surfaces, composited if outermost, and lists in e.lcdKept the glyphs of
// each of their layers that keeps its text LCD antialiased, sorted: the
// compositor draws those layers whole, then the effect's opacity.
func (z *effectLayers) composite() {
	comps := z.comps.Slice()
	for _, g := range comps {
		outer := true
		for p := z.effect[z.groups[g].parent]; p != 0 && outer; p = z.effect[z.groups[p].parent] {
			outer = !slices.Contains(comps, p) && !z.groups[p].comp
		}
		if gr := &z.groups[g]; gr.from < gr.end {
			gr.comp, gr.surface = gr.comp || outer, true
		}
	}
	// A kept layer's id goes into none.
	const kept = ^uint32(0)
	for _, l := range z.layers.Slice() {
		if !l.lcd() {
			continue
		}
		for p := l.of; p != 0; p = z.effect[z.groups[p].parent] {
			if gr := &z.groups[p]; gr.comp || gr.surface {
				if gr.surface {
					*z.into.At(int(l.id)) = kept
				}
				break
			}
		}
	}
	into := z.into.Slice()
	for _, g := range z.glyphs.Slice() {
		id := g[1]
		for into[id] != 0 && into[id] != kept {
			id = into[id] - 1
		}
		if into[id] == kept {
			z.e.lcdKept.Push(g[0])
		}
	}
	slices.Sort(z.e.lcdKept.Slice())
}
