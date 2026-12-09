package paint

import "github.com/samyfodil/avrid/pagemem"

// Layers keeps the layers of transformed groups from one paint to the
// next, drawn and filtered, for a later paint of the same page to use
// those whose content is the same rather than draw them again, as a
// compositor keeps a layer's tiles while only its matrix changes. A layer
// is kept once the same content is drawn in two paints in a row, so that
// one changing every paint, as an animated canvas's does, is not copied
// out of the paint's scratch memory for nothing.
type Layers struct {
	mem   *pagemem.Memory
	paint uint32
	kept  map[uint64]*keptLayer
	seen  map[uint64]uint32
	new   []uint64
	bytes uint64
	used  int
	// framed is set once Frame is called: the paints between two calls
	// share a count, as those of one frame's canvas and planes do.
	framed bool
}

type keptLayer struct {
	a     pagemem.Arena
	buf   pagemem.Ref
	size  uint32
	last  uint32
	ready bool
}

// Layers kept and unused for keepPaints paints are dropped, and at most
// maxKept are kept, in at most a keptShare of the page's memory.
const (
	keepPaints = 4
	maxKept    = 128
	keptShare  = 8
)

// begin starts a paint in mem: it drops the layers unused too long, or
// all of them if they are in another memory, and reports whether l can
// be used.
func (l *Layers) begin(mem *pagemem.Memory) bool {
	if l == nil {
		return false
	}
	if l.mem != mem {
		l.Drop()
		l.mem = mem
	}
	if l.kept == nil {
		l.kept, l.seen = map[uint64]*keptLayer{}, map[uint64]uint32{}
	}
	l.new = l.new[:0]
	if !l.framed {
		l.next()
	}
	return true
}

// Frame starts a frame: the paints until the next call count as one, so
// that a layer drawn in any of them is kept for the paints of the next.
func (l *Layers) Frame() {
	l.framed = true
	if l.kept != nil {
		l.next()
	}
}

func (l *Layers) next() {
	l.paint++
	for k, e := range l.kept {
		// One taken by a paint that failed before it was drawn is not
		// ready.
		if !e.ready || l.paint-e.last > keepPaints {
			l.drop(k, e)
		}
	}
	for k, at := range l.seen {
		if l.paint-at > 1 {
			delete(l.seen, k)
		}
	}
	l.used = 0
}

// get is the buffer of the layer of content key, size bytes, kept drawn.
func (l *Layers) get(key uint64, size uint32) (pagemem.Ref, bool) {
	e := l.kept[key]
	if e == nil || !e.ready || e.size != size {
		return 0, false
	}
	e.last = l.paint
	l.used++
	return e.buf, true
}

// take is where to draw the layer of content key, size bytes, to keep
// it: 0 if it is not to be kept, having not been drawn the paint before,
// or if the memory left would not hold it.
func (l *Layers) take(key uint64, size uint32) pagemem.Ref {
	at, ok := l.seen[key]
	l.seen[key] = l.paint
	if !ok || at != l.paint-1 || len(l.kept) >= maxKept {
		return 0
	}
	if e := l.kept[key]; e != nil {
		l.drop(key, e)
	}
	room, largest := l.mem.Room()
	if uint64(size)+xformReserve > largest || int64(room)-int64(size) < 2*xformReserve || l.bytes+uint64(size) > l.mem.Max()/keptShare {
		return 0
	}
	e := &keptLayer{}
	e.a.Init(l.mem)
	l.kept[key] = e
	l.bytes += uint64(size)
	e.buf, e.size, e.last = e.a.AllocUninit(size, 64), size, l.paint
	l.new = append(l.new, key)
	return e.buf
}

// done marks the layers taken this paint drawn.
func (l *Layers) done() {
	for _, k := range l.new {
		if e := l.kept[k]; e != nil {
			e.ready = true
		}
	}
	l.new = l.new[:0]
}

func (l *Layers) drop(k uint64, e *keptLayer) {
	e.a.Reset()
	l.bytes -= uint64(e.size)
	delete(l.kept, k)
}

// Used is how many kept layers the last paint drew from.
func (l *Layers) Used() int { return l.used }

// Drop gives back the memory of the layers kept.
func (l *Layers) Drop() {
	for k, e := range l.kept {
		l.drop(k, e)
	}
	clear(l.seen)
	l.new = l.new[:0]
}
