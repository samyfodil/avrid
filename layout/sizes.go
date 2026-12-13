package layout

import (
	"encoding/binary"
	"math"
	"math/bits"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// CheckSizes has every content size and flex measurement kept from an
// earlier layout measured again, panicking if they differ.
var CheckSizes bool

// sizes keeps the content sizes and flex measurements one layout of a live
// page found for the next, as Blink keeps the intrinsic sizes and layout
// results of boxes not marked for layout. An entry is keyed by its box's
// node and a hash of what in the box's subtree they depend on: its nodes,
// their style records, text, attributes and images, so that a box whose
// subtree changed is measured again.
type sizes struct {
	arena     pagemem.Arena
	intrinsic pagemem.Vec[intrinsic]
	measures  pagemem.Vec[measured]
	on        sizesOn
}

// sizesOn is what all the entries depend on.
type sizesOn struct {
	doc    *dom.Document
	fonts  *WebFonts
	cjk    [2]int
	emoji  int
	w, h   int
	vw, vh float32
	rootWM uint8
	frame  uint8
	slots  int
	ok     bool
}

// nodeHash is the cache entry of the hash of node's subtree, and whether
// a box there has a height that may be a percentage, which the height
// percentages resolve against changes, as in Blink's
// depends_on_block_constraints.
type nodeHash struct {
	node dom.Ref
	pct  bool
	h    uint64
}

// begin readies s for a layout by e, emptying it if what its entries
// depend on changed.
func (s *sizes) begin(e *engine, mem *pagemem.Memory, w, h int) {
	if s.arena.Memory() == nil {
		s.arena.Init(mem)
	}
	var cjk [2]int
	var fonts *WebFonts
	var frame uint8
	emoji := 0
	if e.res != nil {
		fonts, cjk, emoji, frame = e.res.Fonts, e.res.CJK, e.res.Emoji, e.res.Frame
	}
	on := sizesOn{doc: e.doc, fonts: fonts, cjk: cjk, emoji: emoji, w: w, h: h, vw: e.vw, vh: e.vh, rootWM: e.rootWM, frame: frame,
		slots: 1 << bits.Len(uint(max(1024, min(1<<16, 2*e.doc.Nodes))-1)), ok: true}
	if on == s.on {
		return
	}
	s.on = on
	s.arena.Reset()
	s.intrinsic = pagemem.MakeVec[intrinsic](&s.arena, on.slots)
	s.measures = pagemem.MakeVec[measured](&s.arena, on.slots)
}

// forget empties s.
func (s *sizes) forget() { s.on = sizesOn{} }

// sizeKey keys the entries of box n: n and what of the layout's state its
// sizes read, the height percentages in its subtree resolve against if it
// has any, and when they are kept for later layouts, its subtree's hash.
func (e *engine) sizeKey(n dom.Ref) uint64 {
	k := uint64(n)
	if e.turn != 0 {
		k |= 1 << 32
	}
	if n == e.turnRoot {
		k |= 1 << 33
	}
	t := e.subtree(n)
	if e.sz != nil {
		k = mix(k ^ t.h)
	}
	if t.pct {
		k = mix(k ^ uint64(math.Float32bits(e.cbh)))
	}
	return max(k, 1)
}

// subtree is the hash of what in n's subtree its boxes' sizes depend on,
// and whether it holds a percentage height, kept for the rest of the
// layout.
func (e *engine) subtree(n dom.Ref) nodeHash {
	if e.hashes.Len() == 0 {
		e.hashes = pagemem.MakeVec[nodeHash](e.scratch, 1<<bits.Len(uint(max(1024, min(1<<16, 2*e.doc.Nodes))-1)))
	}
	slot := int(uint64(n) * 0x9e3779b97f4a7c15 >> (65 - bits.Len(uint(e.hashes.Len()))))
	if c := e.hashes.At(slot); c.node == n {
		return *c
	}
	t := e.hashNode(n)
	*e.hashes.At(slot) = t
	return t
}

func (e *engine) hashNode(n dom.Ref) nodeHash {
	d := e.doc
	k := d.Kind(n)
	switch k {
	case dom.KindText:
		return nodeHash{node: n, h: hashBytes(mix(uint64(k)<<56^uint64(d.Aux(n))), d.Data(n))}
	case dom.KindElement:
	default:
		return nodeHash{node: n, h: mix(uint64(k) << 56)}
	}
	pct := false
	ns, tag := d.NS(n), d.Tag(n)
	ref := pagemem.Ref(d.Aux(n))
	h := mix(uint64(k)<<56 ^ uint64(ns)<<48 ^ uint64(tag)<<32 ^ uint64(ref))
	// Attribute values are never written over: a new value is new memory.
	for _, a := range d.Attrs(n) {
		h = mix(h ^ uint64(a.Name)<<32 ^ uint64(a.Value))
		h = mix(h ^ uint64(a.NameLen)<<32 ^ uint64(a.ValueLen) ^ uint64(a.NS)<<56)
	}
	if ns == dom.NSSVG || ns == dom.NSHTML && (tag == dom.TagImg || tag == dom.TagInput || tag == dom.TagObject ||
		tag == dom.TagEmbed || tag == dom.TagVideo || tag == dom.TagCanvas) {
		if ie := e.imageEntry(n); ie != nil {
			var w, h2 uint32
			if ie.Image != 0 {
				img := (*Image)(e.mem.Ptr(ie.Image))
				w, h2 = img.W, img.H
			}
			h = mix(h ^ uint64(w)<<32 ^ uint64(h2))
			h = mix(h ^ uint64(ie.SVG) ^ uint64(b2u(ie.Loading))<<32 ^ uint64(b2u(ie.Doc))<<33 ^ uint64(b2u(ie.Image != 0))<<34)
			h = mix(h ^ uint64(ie.Density*65536))
		}
	}
	all := ns != dom.NSHTML
	switch tag {
	case dom.TagSelect, dom.TagDatalist, dom.TagOptgroup, dom.TagPicture, dom.TagVideo, dom.TagAudio, dom.TagObject,
		dom.TagEmbed, dom.TagIframe, dom.TagFrame, dom.TagFrameset, dom.TagTextarea:
		all = true
	}
	if ref != 0 {
		s := e.style(ref)
		pct = s.Flags&(style.PctHeight|style.Calc) != 0
		if s.Ext != 0 {
			x := s.X(e.mem)
			const heights = 1<<style.SlotHeight | 1<<style.SlotMinHeight | 1<<style.SlotMaxHeight
			pct = pct || x.CalcSet&heights != 0 || x.SizeFn[style.SlotHeight] != 0 ||
				x.SizeFn[style.SlotMinHeight] != 0 || x.SizeFn[style.SlotMaxHeight] != 0
			if e.res != nil && (x.ContentVis == style.CVAuto || x.IntrinsicAuto != 0) {
				r := e.res.Remembered[n]
				h = mix(h ^ uint64(b2u(e.res.Shown[n])) ^ uint64(r[0]*64)<<8 ^ uint64(r[1]*64)<<36)
			}
		}
	}
	for c := d.FirstChild(n); c != 0; c = d.Next(c) {
		if !all && d.Kind(c) == dom.KindElement && d.NS(c) == dom.NSHTML {
			// An element that makes no box shows nothing of its subtree.
			if r := pagemem.Ref(d.Aux(c)); r != 0 && e.style(r).Display == style.DisplayNone {
				h = mix(h ^ uint64(c)<<32 ^ uint64(r))
				continue
			}
		}
		t := e.subtree(c)
		h, pct = mix(h^t.h), pct || t.pct
	}
	return nodeHash{node: n, pct: pct, h: h}
}

func b2u(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func mix(h uint64) uint64 {
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	h *= 0xc4ceb9fe1a85ec53
	h ^= h >> 33
	return h
}

func hashBytes(h uint64, b []byte) uint64 {
	h ^= uint64(len(b))
	for len(b) >= 8 {
		h = mix(h ^ binary.LittleEndian.Uint64(b))
		b = b[8:]
	}
	var t uint64
	for i, c := range b {
		t |= uint64(c) << (8 * i)
	}
	return mix(h ^ t)
}

// subKey mixes into k the subgrid sg an item is laid out in.
func (e *engine) subKey(k uint64, sg *subgrid) uint64 {
	k = mix(k ^ uint64(sg.node) ^ uint64(b2u(sg.on[0]))<<32 ^ uint64(b2u(sg.on[1]))<<33)
	for a := range 2 {
		k = mix(k ^ uint64(sg.t[a])<<32 ^ uint64(sg.n[a]))
		k = mix(k ^ uint64(math.Float32bits(sg.gap[a]))<<32 ^ uint64(math.Float32bits(sg.mbp[a][0])))
		k = mix(k ^ uint64(math.Float32bits(sg.mbp[a][1])))
		l := &sg.lines[a]
		k = mix(k ^ uint64(l.rep)<<32 ^ uint64(l.repN) ^ uint64(l.repK)<<16 ^ uint64(l.areas)<<40 ^ uint64(l.at)<<48)
		k = mix(k ^ uint64(len(l.list.Tracks))<<32 ^ uint64(len(l.list.Names)) ^ uint64(l.list.Rep)<<16 ^ uint64(l.list.RepN)<<48)
	}
	return k
}
