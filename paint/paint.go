// Package paint rasterizes a display list into an RGBA framebuffer in page
// memory. The canvas is cut into horizontal bands painted by parallel
// goroutines; every pixel write goes through the kern kernels, row by row, so
// the work between Go preemption points stays small.
package paint

import (
	"bytes"
	"cmp"
	"math"
	"math/bits"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/panics"
	"github.com/samyfodil/avrid/scan"
)

// BandRows is the height of one unit of paint work.
const BandRows = 32

// A band's rows are the bits of a uint64.
const _ uint = 64 - BandRows

var opaque = func() []byte {
	b := make([]byte, 4096)
	for i := range b {
		b[i] = 0xff
	}
	return b
}()

// bandSpan is the range of bands a command touches; ok is false if it
// draws nothing or is off canvas.
func bandSpan(c *layout.Cmd, w, h int) (b0, b1 int, ok bool) {
	y0, y1 := max(int(c.Y), 0), min(int(c.Y+c.H), h)
	if y0 >= y1 || c.X >= int32(w) || c.X+c.W <= 0 || !c.Draws() {
		return 0, 0, false
	}
	return y0 / BandRows, (y1 - 1) / BandRows, true
}

// Options are how Paint draws a list.
type Options struct {
	Workers int // goroutines (0: GOMAXPROCS)
	// Over draws the list over what fb holds, rather than over its
	// background, as a frame's document is drawn over its page; LCD
	// draws its text LCD antialiased there. Shift is the page pixel of
	// fb's first, to sample images as the page's tiles do.
	Over, LCD bool
	Shift     [2]int
	// Org, for a buffer Chrome rasterizes as a layer of its own, is the
	// layer pixel of fb's first, from which its tiles start: gradients
	// are dithered in them. Tile is the size of those tiles, across and
	// down, 0 for the page's (see scan.TileSize), and Size the layer's,
	// where its last tile ends, 0 for no end.
	Org, Tile, Size [2]int
	// Top, for a buffer that holds only part of the w×h canvas, its rows
	// from Top on, a multiple of BandRows, is the canvas row of fb's
	// first: only its bands are painted.
	Top int
	// Bands, if not nil, is the set of fb's bands to paint, bit b of
	// Bands[b/64] band b (see Bands); the others are left as they are.
	// Paint adds the bands that a backdrop over those needs.
	Bands []uint64
	// Frame paints the document of l.Frames[f], whose image is drawn at
	// canvas pixel (x, y), into the image: over what the w×h canvas fb
	// holds under it, the canvas painted up to it, with lcd if text is
	// LCD antialiased there. fb is nil for a frame drawn in a layer,
	// which is painted over nothing first.
	Frame func(f int, x, y int32, fb []byte, w, h int, lcd bool)
	// Layers, if not nil, keeps transformed groups' layers for the next
	// paints of the page to use again.
	Layers *Layers
}

// Paint draws l into fb, a w×h RGBA buffer (stride 4w). Images are in mem.
// Transformed groups are drawn into their layers first.
func Paint(l *layout.List, fc *font.Cache, mem *pagemem.Memory, fb []byte, w, h int, scratch *pagemem.Arena, opt Options) {
	p := painter{l: l, glyphs: fc.Memory(), mem: mem, scratch: scratch, clips: l.Clips.Slice(), pool: workerPool(), onFrame: opt.Frame, kept: opt.Layers}
	workers := opt.Workers
	if workers <= 0 {
		workers = cap(p.pool)
	}
	p.max = workers
	// One closure for all workers and layers: the Go heap cost stays fixed.
	p.work = func() { p.bands() }
	if opt.Over && opt.LCD || !opt.Over && !l.GrayText && l.Background>>24 == 0xff {
		p.fb = fb
	}
	p.frame.org, p.frame.shift = opt.Org, opt.Shift
	p.frame.folds = l.Folds.Slice()
	p.frame.grid = scan.Grid{W: opt.Size[0], H: opt.Size[1], TW: opt.Tile[0], TH: opt.Tile[1]}
	for _, c := range l.Composited.Slice() {
		org := [2]int{opt.Org[0] - int(c.Org[0]), opt.Org[1] - int(c.Org[1])}
		shift := [2]int{opt.Shift[0] - int(c.Org[0]), opt.Shift[1] - int(c.Org[1])}
		t := scan.TileSize(int(c.Size[0]), int(c.Size[1]))
		g := scan.Grid{W: int(c.Size[0]), H: int(c.Size[1]), TW: t[0], TH: t[1]}
		p.frame.lone = append(p.frame.lone, lone{c.Lo, c.Hi, frame{org: org, shift: shift, grid: g}})
	}
	p.top, p.set, p.topRow = fb, opt.Bands, opt.Top
	if p.set != nil {
		p.widen(p.set, w, h)
	}
	p.layerFrames()
	p.xformLayers(w, h)
	p.addRuns(l.Order.Slice(), fb, w, h, premultiply(l.Background), opt.Over)
	p.run()
}

// maxJobs is the most buffers painted together.
const maxJobs = 64

// painter paints runs of a display list into buffers, band by band: the
// bands of up to maxJobs buffers at once, shared out among the workers.
type painter struct {
	l           *layout.List
	glyphs, mem *pagemem.Memory
	scratch     *pagemem.Arena
	clips       []layout.Clip
	pool        chan func()
	work        func()
	// fault is what a worker panicked with, which the painter panics
	// with once the others are done.
	fault      atomic.Pointer[panics.Error]
	max        int
	jobs       [maxJobs]job
	njobs      int
	units      int // bands in all the jobs
	maxW       int
	layers     []byte
	layerBytes int
	next, ids  atomic.Int64
	wg         sync.WaitGroup
	task       uint8
	n          int // units of a task other than painting bands
	fjobs      [maxJobs]filterJob
	nf         int
	st         stage
	frame      frame  // that of the buffers queued
	pads       []byte // the row paddings of st's workers, padSize bytes each
	padSize    int
	fb         []byte // the page's framebuffer, the one opaque buffer
	top        []byte // the buffer Paint was given, whose bands set limits
	topRow     int    // the canvas row of top's first (see Options.Top)
	kept       *Layers
	set        []uint64
	onFrame    func(f int, x, y int32, fb []byte, w, h int, lcd bool)
}

// job is a buffer to paint: fb, w×h, filled with bg first unless keep; the commands of
// its band b are order[start[b]:start[b+1]], and its bands are units
// first.. of the batch.
type job struct {
	order, start []uint32
	fb           []byte
	w, h, nb     int
	lo, hi       int // the bands painted
	set          []uint64
	first        int
	bg           uint32
	stream, keep bool
	lcd          bool // fb is the page's: glyphs are drawn LCD antialiased
	row          int  // the canvas row of fb's first
	frame        frame
}

// frame places a buffer paint draws into where Chrome rasterizes it, which
// Skia's gradients depend on: its first pixel is page pixel org, on
// Chrome's tiles, or, if layer, in a layer Skia allocates from page pixel
// corner, less a pixel, and at most a pixel past each tile's edge.
type frame struct {
	org, corner, reach [2]int
	layer              bool
	// unbounded says Blink saves the layer with no bounds, as it does a
	// box's mask drawn by its luminance, through a luma color filter
	// (ScopedMaskLuminanceLayer), and one of its images drawn so or with
	// a blend mode: Skia allocates it from the corner of the clip, the
	// border box, not a pixel before it.
	unbounded bool
	// grid is Chrome's tiles, from org's first pixel.
	grid scan.Grid
	// shift is where a layer that Chrome draws in the page's tiles is on
	// the page, to sample images as those tiles do.
	shift [2]int
	// pipe says that Skia draws into it through its raster pipeline,
	// blending each color in one rounding unless lowp, as it draws a
	// pattern's tile, which has not the N32 pixels its legacy blitters
	// draw.
	pipe bool
	// lowp says that the pipeline is the lowp one, as in a picture
	// shader's tile, RGBA pixels of its own.
	lowp bool
	// lone are the frames of the commands of boxes Chrome composites in
	// layers of their own that are painted with the rest, sorted.
	lone []lone
	// folds are the list's Folds.
	folds []layout.Fold
}

// lone is the frame of commands [lo, hi).
type lone struct {
	lo, hi uint32
	fr     frame
}

// of is the frame command i is drawn in.
func (fr *frame) of(i uint32) *frame {
	k, _ := slices.BinarySearchFunc(fr.lone, i+1, func(l lone, v uint32) int { return cmp.Compare(l.lo, v) })
	if k > 0 && i < fr.lone[k-1].hi {
		return &fr.lone[k-1].fr
	}
	return fr
}

// origin is the page column (axis 0) or row of the first pixel of the
// bitmap Skia draws page pixel v into.
func (fr *frame) origin(v, axis int) int {
	o := fr.grid.TileOrigin(axis, v)
	switch {
	case fr.unbounded:
		o = max(fr.corner[axis], o)
	case fr.layer:
		o = max(fr.corner[axis]-1, o-1-fr.reach[axis])
	}
	return o
}

// add queues the commands of runs to be drawn into fb, a w×h RGBA buffer
// filled with bg first. At a backdrop, what comes before it is painted
// first, so that it can be filtered.
func (p *painter) add(runs []layout.Run, fb []byte, w, h int, bg uint32) {
	p.addRuns(runs, fb, w, h, bg, false)
}

// addRuns is add, keeping what fb holds if keep.
func (p *painter) addRuns(runs []layout.Run, fb []byte, w, h int, bg uint32, keep bool) {
	var cp []layout.Run
	skip := false
	for p.l.Backdrops > 0 || p.l.Frames.Len() > 0 {
		k, i, ok := p.nextBackdrop(runs, skip)
		if !ok {
			break
		}
		if cp == nil {
			v := pagemem.MakeVec[layout.Run](p.scratch, len(runs))
			cp = v.Slice()
			copy(cp, runs)
			runs = cp
		}
		hi := runs[k].Hi
		runs[k].Hi = i
		p.queue(runs[:k+1], fb, w, h, bg, keep)
		p.run()
		// A transformed box's layer is drawn now; its CmdXform stays, to
		// composite it. So does a frame's image, its document painted.
		if c := &p.l.Cmds.Slice()[i]; c.Kind == layout.CmdImage {
			if f := p.frameOf(c); f >= 0 && p.onFrame != nil && p.drawsIn(c, fb, w, h) {
				p.onFrame(f, c.X, c.Y, fb, w, h, len(fb) > 0 && len(p.fb) > 0 && &fb[0] == &p.fb[0])
			}
			runs[k] = layout.Run{Lo: i, Hi: hi}
			skip = true
		} else if c.Kind == layout.CmdXform {
			if p.drawsIn(c, fb, w, h) {
				p.backdropLayer((*layout.Xform)(p.mem.Ptr(c.Mask)), c.Clip, fb, w, h)
			}
			runs[k] = layout.Run{Lo: i, Hi: hi}
			skip = true
		} else {
			if p.drawsIn(c, fb, w, h) {
				p.backdrop(c, fb, w, h)
			}
			runs[k] = layout.Run{Lo: i + 1, Hi: hi}
			skip = false
		}
		runs, keep = runs[k:], true
	}
	p.queue(runs, fb, w, h, bg, keep)
}

// queue queues the commands of runs to be drawn into fb, filled with bg
// first unless keep, running the queue first if it is full. The
// per-band command index is built in scratch by a counting sort:
// start[b]..start[b+1] indexes order, which lists command indices in
// paint order.
func (p *painter) queue(runs []layout.Run, fb []byte, w, h int, bg uint32, keep bool) {
	if p.njobs == maxJobs {
		p.run()
	}
	nb := Bands(h)
	lo, hi := 0, nb
	var set []uint64
	row := 0
	if len(fb) > 0 && len(p.top) > 0 && &fb[0] == &p.top[0] && (p.topRow > 0 || len(fb) < 4*w*h) {
		row = p.topRow
		lo, hi = min(row/BandRows, nb), min((row+len(fb)/(4*w)+BandRows-1)/BandRows, nb)
	}
	if p.set != nil && len(fb) > 0 && len(p.top) > 0 && &fb[0] == &p.top[0] {
		set = p.set
		for lo < hi && !has(set, lo) {
			lo++
		}
		for hi > lo && !has(set, hi-1) {
			hi--
		}
	}
	cmds := p.l.Cmds.Slice()
	startV := pagemem.MakeVec[uint32](p.scratch, nb+1)
	start := startV.Slice()
	// With bands left out, the commands in those painted are noted on the
	// way, for the second pass to go through them alone.
	var hits pagemem.Vec[uint32]
	if set != nil {
		hits = pagemem.NewVec[uint32](p.scratch, 64)
	}
	for _, r := range runs {
		for i := r.Lo; i < r.Hi; i++ {
			if b0, b1, ok := bandSpan(&cmds[i], w, h); ok {
				in := false
				for b := max(b0, lo); b <= min(b1, hi-1); b++ {
					if has(set, b) {
						start[b+1]++
						in = true
					}
				}
				if in && set != nil {
					hits.Push(i)
				}
			}
		}
	}
	for b := range nb {
		start[b+1] += start[b]
	}
	orderV := pagemem.MakeVec[uint32](p.scratch, int(start[nb]))
	order := orderV.Slice()
	fillV := pagemem.MakeVec[uint32](p.scratch, nb)
	fill := fillV.Slice()
	copy(fill, start[:nb])
	put := func(i uint32, b0, b1 int) {
		for b := max(b0, lo); b <= min(b1, hi-1); b++ {
			if has(set, b) {
				order[fill[b]] = i
				fill[b]++
			}
		}
	}
	if set != nil {
		for _, i := range hits.Slice() {
			b0, b1, _ := bandSpan(&cmds[i], w, h)
			put(i, b0, b1)
		}
	} else {
		for _, r := range runs {
			for i := r.Lo; i < r.Hi; i++ {
				if b0, b1, ok := bandSpan(&cmds[i], w, h); ok {
					put(i, b0, b1)
				}
			}
		}
	}
	// A framebuffer larger than the caches is written once and not read back
	// soon, so each worker paints a band into its own band-sized buffer,
	// which stays in cache, and streams it out.
	p.jobs[p.njobs] = job{order: order, start: start, fb: fb, w: w, h: h, nb: nb, lo: lo, hi: hi, set: set, first: p.units, bg: bg, stream: !keep && len(fb) > streamBytes, keep: keep,
		lcd: len(fb) > 0 && len(p.fb) > 0 && &fb[0] == &p.fb[0], frame: p.frame, row: row}
	p.njobs++
	p.units += nb
	p.maxW = max(p.maxW, w)
}

// run paints the queued jobs and empties the queue.
func (p *painter) run() {
	if p.units == 0 {
		p.njobs = 0
		return
	}
	// A worker per few bands at most: on a small page, waking more workers
	// costs more than they save, and on hybrid CPUs a band left to a slow
	// core holds up the whole frame.
	workers := max(1, min(p.max, (p.units+bandsPerWorker-1)/bandsPerWorker, cap(p.pool)+1))
	// Each worker has a band-sized buffer to stream from, above it a stack
	// of band-sized layers for opacity groups, and below them, a row's
	// shape coverage and gradient colors.
	p.layerBytes = (1+p.l.Layers)*BandRows*4*p.maxW + rowScratch(p.maxW)
	size := uint32(workers * p.layerBytes)
	p.layers = p.scratch.Memory().Slice(p.scratch.AllocUninit(size, 64), size)
	p.start(taskBands, workers)
	p.njobs, p.units, p.maxW = 0, 0, 0
}

// Tasks the workers share out.
const (
	taskBands  = iota // the bands of the queued jobs
	taskLayers        // the queued filter jobs, a layer each
	taskStage         // the units of stage st
)

// dispatch shares n units of task out among the workers and waits for
// them.
func (p *painter) dispatch(task uint8, n int) {
	p.n = n
	p.start(task, max(1, min(p.max, n, cap(p.pool)+1)))
}

// start runs task on workers goroutines, this one among them, and waits.
func (p *painter) start(task uint8, workers int) {
	p.task = task
	p.next.Store(0)
	p.ids.Store(0)
	p.wg.Add(workers)
	for range workers - 1 {
		p.pool <- p.work
	}
	p.bands()
	p.wg.Wait()
	if e := p.fault.Swap(nil); e != nil {
		panic(e)
	}
}

// bands is one worker's loop: it paints bands until none are left, or
// does units of another task.
func (p *painter) bands() {
	defer p.wg.Done()
	// A worker that panics leaves its panic to the painter's goroutine,
	// and the buffers to it once all are done with them.
	defer func() {
		if v := recover(); v != nil {
			p.fault.CompareAndSwap(nil, panics.Of(v).(*panics.Error))
		}
	}()
	id := int(p.ids.Add(1) - 1)
	switch p.task {
	case taskLayers, taskStage:
		pad := p.pads
		if p.task == taskStage && p.padSize > 0 {
			pad = p.pads[id*p.padSize : (id+1)*p.padSize]
		}
		for {
			u := int(p.next.Add(1) - 1)
			if u >= p.n {
				return
			}
			if p.task == taskLayers {
				p.fjobs[u].filter(p.mem)
			} else {
				p.st.run(u, pad)
			}
		}
	}
	lb := p.layers[id*p.layerBytes : (id+1)*p.layerBytes]
	cmds := p.l.Cmds.Slice()
	j := 0
	for {
		u := int(p.next.Add(1) - 1)
		if u >= p.units {
			return
		}
		for u >= p.jobs[j].first+p.jobs[j].nb {
			j++
		}
		jb := &p.jobs[j]
		b := u - jb.first
		if b < jb.lo || b >= jb.hi || !has(jb.set, b) {
			continue
		}
		band(cmds, p.clips, jb.order[jb.start[b]:jb.start[b+1]], p.glyphs, p.mem, jb.fb, lb, jb.stream, jb.keep, jb.w, b*BandRows, min((b+1)*BandRows, jb.h), jb.row, jb.bg, jb.lcd, &jb.frame)
	}
}

const bandsPerWorker = 6

// rowScratch is the bytes a worker keeps for one row of a shape: coverage
// (2 bytes a pixel), mask (1) and colors or shadow coverage (4, aligned).
func rowScratch(w int) int { return (11*w + 3 + 63) &^ 63 }

// streamBytes is the framebuffer size past which bands are streamed out:
// about a last-level cache.
const streamBytes = 16 << 20

var (
	poolOnce sync.Once
	poolCh   chan func()
)

// workerPool is GOMAXPROCS paint goroutines started once, so painting a frame
// spawns no goroutines. Each runs the band loops it is handed.
func workerPool() chan func() {
	poolOnce.Do(func() {
		n := runtime.GOMAXPROCS(0)
		poolCh = make(chan func(), n)
		for range n {
			go func() {
				debug.SetPanicOnFault(true)
				for f := range poolCh {
					f()
				}
			}()
		}
	})
	return poolCh
}

func band(cmds []layout.Cmd, clips []layout.Clip, order []uint32, glyphs, mem *pagemem.Memory, fb, layers []byte, stream, keep bool, w, y0, y1, row int, bg uint32, lcd bool, page *frame) {
	stride := 4 * w
	layerSize := BandRows * stride
	cov := layers[len(layers)-rowScratch(w):]
	acc := unsafe.Slice((*uint16)(unsafe.Pointer(unsafe.SliceData(cov))), w)
	mask := cov[2*w : 3*w]
	rgba := cov[(3*w+3)&^3:][:4*w]
	prof := unsafe.Slice((*float32)(unsafe.Pointer(&cov[(3*w+3)&^3+4*w])), w)
	// layers[0] is the band's buffer when streaming, and the rest are
	// opacity layers.
	base := fb[(y0-row)*stride : (y1-row)*stride]
	if stream {
		base = layers[:(y1-y0)*stride]
	} else if !keep {
		kern.Fill(base, bg)
	}
	// filled, when streaming, has bit y-y0 set once base's row y holds
	// the background: rows no command reaches are streamed out as it
	// without going through base.
	var filled uint64
	depth := 0
	var lcdScale [3][256]uint8
	var lcdColor uint32
	lcdSet := false
	var grads gradCache
	// fold is the opacity of the LayerFold layer the commands are in, 255
	// outside one, and faded the gradient it draws with that alpha.
	fold := float32(1)
	var faded kern.Grad
	// dst holds rows y0..y1: the band's, or the innermost layer's.
	dst := base
	// A clip-path shape clips each command drawn in its layer, at depth d
	// with draws[d] set, on its own, as Skia's antialiased clip does: the
	// last one drew in pend's rows and columns.
	var draws [16]*layout.LayerMask
	// saves[d] is the layer at depth d if Skia saves it, with savesAt[d].
	var saves [16]saved
	var savesAt [16]bool
	var pend struct{ d, x0, x1, r0, r1 int }
	layerAt := func(d int) []byte {
		if d == 0 {
			return base
		}
		return layers[d*layerSize:][:(y1-y0)*stride]
	}
	for _, i := range order {
		if pend.d > 0 {
			drawn(draws[pend.d], mem, layerAt(pend.d-1), layerAt(pend.d), stride, y0, pend.x0, pend.x1, pend.r0, pend.r1)
			pend.d = 0
		}
		fr := page
		if len(page.lone) > 0 {
			fr = page.of(i)
		}
		c := &cmds[i]
		box := c
		if c.Kind == layout.CmdLayer && c.Color&layout.LayerBlend != 0 {
			box = &cmds[i+1]
		}
		x0, x1 := max(int(box.X), 0), min(int(box.X+box.W), w)
		r0, r1 := max(int(box.Y), y0), min(int(box.Y+box.H), y1)
		if c.Clip != 0 {
			k := &clips[c.Clip-1]
			x0, x1 = max(x0, int(k.X0)), min(x1, int(k.X1))
			r0, r1 = max(r0, int(k.Y0)), min(r1, int(k.Y1))
		}
		if x0 >= x1 || r0 >= r1 {
			continue
		}
		if stream {
			if m := (1<<(r1-y0) - 1) &^ (1<<(r0-y0) - 1) &^ filled; m != 0 {
				fillRows(base, stride, m, bg)
				filled |= m
			}
		}
		t := depth
		if c.Kind == layout.CmdLayerEnd {
			t--
		}
		if c.Kind != layout.CmdLayer && t > 0 && t < len(draws) && draws[t] != nil {
			pend.d, pend.x0, pend.x1, pend.r0, pend.r1 = t, x0, x1, r0, r1
		}
		switch c.Kind {
		case layout.CmdRect:
			if c.Color>>24 == 0xff {
				for y := r0; y < r1; y++ {
					kern.Fill(dst[(y-y0)*stride+4*x0:(y-y0)*stride+4*x1], c.Color)
				}
				continue
			}
			if page.lowp {
				for y := r0; y < r1; y++ {
					for x := x0; x < x1; x += len(opaque) {
						n := min(x1-x, len(opaque))
						kern.BlendMaskLowp(dst[(y-y0)*stride+4*x:], opaque[:n], c.Color)
					}
				}
				continue
			}
			if page.pipe {
				for x := x0; x < x1; x += len(opaque) {
					n := min(x1-x, len(opaque))
					kern.BlendRect(dst[(r0-y0)*stride+4*x:], stride, opaque[:n], 0, n, r1-r0, c.Color)
				}
				continue
			}
			for y := r0; y < r1; y++ {
				kern.BlitSpan(dst[(y-y0)*stride+4*x0:(y-y0)*stride+4*x1], c.Color)
			}
		case layout.CmdMask, layout.CmdMaskTwo, layout.CmdMaskPipe:
			w := int(c.W)
			if page.lowp {
				for y := r0; y < r1; y++ {
					mrow := c.Mask + uint32((y-int(c.Y))*w+(x0-int(c.X)))
					kern.BlendMaskLowp(dst[(y-y0)*stride+4*x0:], mem.Slice(mrow, uint32(x1-x0)), c.Color)
				}
				continue
			}
			if page.pipe || c.Kind == layout.CmdMaskPipe {
				mrow := c.Mask + uint32((r0-int(c.Y))*w+(x0-int(c.X)))
				kern.BlendRect(dst[(r0-y0)*stride+4*x0:], stride, mem.Slice(mrow, uint32((r1-r0-1)*w+x1-x0)), w, x1-x0, r1-r0, c.Color)
				continue
			}
			for y := r0; y < r1; y++ {
				mrow := c.Mask + uint32((y-int(c.Y))*w+(x0-int(c.X)))
				var two []byte
				if c.Kind == layout.CmdMaskTwo {
					two = mem.Slice(mrow+uint32(w)*uint32(c.H), uint32(x1-x0))
				}
				kern.BlitMask(dst[(y-y0)*stride+4*x0:(y-y0)*stride+4*x1], mem.Slice(mrow, uint32(x1-x0)), two, c.Color)
			}
		case layout.CmdGlyph:
			w := int(c.W)
			for y := r0; y < r1; y++ {
				mrow := c.Mask + uint32((y-int(c.Y))*w+(x0-int(c.X)))
				kern.BlitMask(dst[(y-y0)*stride+4*x0:(y-y0)*stride+4*x1], glyphs.Slice(mrow, uint32(x1-x0)), nil, c.Color)
			}
		case layout.CmdGlyphColor:
			// Skia draws a color glyph as a sprite, through the paint's
			// alpha.
			w := int(c.W)
			for y := r0; y < r1; y++ {
				row := glyphs.Slice(c.Mask+uint32(4*((y-int(c.Y))*w+x0-int(c.X))), uint32(4*(x1-x0)))
				out := dst[(y-y0)*stride+4*x0 : (y-y0)*stride+4*x1]
				if a := c.Color >> 24; a == 0xff {
					kern.RestoreLayer(out, row, a)
				} else {
					kern.RestoreSaved(out, row, a)
				}
			}
		case layout.CmdGlyphLCD, layout.CmdGlyphLCDMask, layout.CmdGlyphGray, layout.CmdGlyphGrayMask:
			w := int(c.W)
			ms := font.LCDStride(w)
			row := c.Mask + uint32((r0-int(c.Y))*ms)
			m := glyphs
			if c.Kind == layout.CmdGlyphLCDMask || c.Kind == layout.CmdGlyphGrayMask {
				m = mem
			}
			lcd := lcd && (c.Kind == layout.CmdGlyphLCD || c.Kind == layout.CmdGlyphLCDMask)
			if depth == 0 && lcd {
				if !lcdSet || c.Color != lcdColor {
					font.LCDScales(&lcdScale, c.Color)
					lcdColor, lcdSet = c.Color, true
				}
				mrow := row + uint32(3*(x0-int(c.X)))
				mask := m.Slice(mrow, uint32((r1-r0-1)*ms+3*(x1-x0)))
				kern.BlendLCD(dst[(r0-y0)*stride+4*x0:], stride, mask, ms, x1-x0, r1-r0, c.Color, &lcdScale)
				continue
			}
			if lcd {
				// Chrome keeps LCD text in an opacity layer, over what the
				// layer already covers.
				if !lcdSet || c.Color != lcdColor {
					font.LCDScales(&lcdScale, c.Color)
					lcdColor, lcdSet = c.Color, true
				}
				mask := m.Slice(row, uint32((r1-r0)*ms))
				kern.BlendLCDLayer(dst[(r0-y0)*stride+4*x0:], stride, mask, ms, x0-int(c.X), w, x1-x0, r1-r0, c.Color,
					&lcdScale, &font.MaskGamma[font.Luminance(c.Color)])
				continue
			}
			g0, g1 := max(x0, int(c.X)+1), min(x1, int(c.X)+w-1)
			if g0 >= g1 {
				continue
			}
			mrow := row + uint32(3*w+g0-int(c.X)-1)
			mask := m.Slice(mrow, uint32((r1-r0-1)*ms+g1-g0))
			kern.BlendGlyph(dst[(r0-y0)*stride+4*g0:], stride, mask, ms, g1-g0, r1-r0, c.Color, &font.MaskGamma[font.Luminance(c.Color)])
		case layout.CmdImage:
			image(c, mem, dst, stride, y0, x0, x1, r0, r1, depth == 0, fr)
		case layout.CmdImageXf:
			var sv *saved
			if depth < len(saves) && savesAt[depth] {
				sv = &saves[depth]
			}
			imageXf(c, mem, dst, stride, y0, x0, x1, r0, r1, fr, sv)
		case layout.CmdMaskFill:
			maskFill(c, mem, glyphs, dst, stride, y0, x0, x1, r0, r1, rgba, lcd, fr, &grads)
		case layout.CmdShape:
			sh := (*layout.Shape)(mem.Ptr(c.Mask))
			f := filler{c: c, sh: sh, tiled: depth == 0, fr: fr}
			if depth < len(saves) && savesAt[depth] {
				f.tiled, f.sv = true, &saves[depth]
			}
			switch {
			case sh.Fill != 0 && sh.FillImage != 0:
				f.im = (*layout.Image)(mem.Ptr(sh.Fill))
				f.pix = mem.Slice(f.im.Pix, 4*(f.im.W+1)*(f.im.H+1))
			case sh.Fill != 0:
				f.g = (*layout.Gradient)(mem.Ptr(sh.Fill))
				f.kg = grads.get(sh.Fill, f.g)
				if fold < 1 && f.kg != nil {
					faded = *f.kg
					faded.Faded = 1
					for l := range faded.Alpha {
						faded.Alpha[l] = fold
					}
					f.kg = &faded
				}
			}
			shape(&f, mem, dst, stride, y0, x0, x1, r0, r1, acc, mask, rgba)
		case layout.CmdXform:
			xform((*layout.Xform)(mem.Ptr(c.Mask)), mem, dst, stride, y0, x0, x1, r0, r1, rgba)
		case layout.CmdShadow:
			b := (*layout.BoxShadow)(mem.Ptr(c.Mask))
			shadow(c, b, mem, dst, stride, y0, x0, x1, r0, r1, acc, mask, unsafe.Slice((*float32)(unsafe.Pointer(unsafe.SliceData(rgba))), w), prof)
		case layout.CmdLayer:
			if c.Color&layout.LayerFold != 0 {
				fold = 1
				fs := page.folds
				if k, ok := slices.BinarySearchFunc(fs, i, func(f layout.Fold, i uint32) int { return cmp.Compare(f.Cmd, i) }); ok {
					fold = fs[k].Alpha
				}
				continue
			}
			depth++
			init := c.Color&layout.LayerInit != 0 && lcd && fr == page
			if depth < len(saves) {
				savesAt[depth] = c.Color&(layout.LayerSaved|layout.LayerBlend) != 0
				if c.Color&layout.LayerBlend != 0 {
					saves[depth] = saved{end: c, all: true}
				} else if savesAt[depth] {
					end := &cmds[i+1]
					saves[depth] = saved{end: end, ops: layout.LayerOpRects(mem, end.Mask)}
				} else if c.Color&layout.LayerClipBounds != 0 && depth > 1 {
					savesAt[depth], saves[depth] = savesAt[depth-1], saves[depth-1]
				}
			}
			under := dst
			dst = layers[depth*layerSize:][:(y1-y0)*stride]
			if depth < len(draws) {
				draws[depth] = nil
				if c.Mask != 0 && c.Color>>24 == 255 && (*layout.LayerMask)(mem.Ptr(c.Mask)).Shape != 0 {
					draws[depth] = (*layout.LayerMask)(mem.Ptr(c.Mask))
				}
			}
			if c.Mask != 0 && c.Color>>24 == 255 && c.Color&layout.LayerBleed == 0 {
				// Chrome draws what a rounded rectangle clips straight onto
				// what is under it, through an antialiased clip: a layer
				// that starts as a copy of that keeps text LCD antialiased.
				for y := r0; y < r1; y++ {
					o := (y-y0)*stride + 4*x0
					copy(dst[o:o+4*(x1-x0)], under[o:o+4*(x1-x0)])
				}
				continue
			}
			if init {
				initTiles(&cmds[i+1], mem, fr, dst, under, stride, y0, x0, x1, r0, r1)
				continue
			}
			for y := r0; y < r1; y++ {
				kern.Fill(dst[(y-y0)*stride+4*x0:(y-y0)*stride+4*x1], 0)
			}
		case layout.CmdLayerEnd:
			if c.Color&layout.LayerFold != 0 {
				fold = 1
				continue
			}
			src := dst
			depth--
			dst = base
			if depth > 0 {
				dst = layers[depth*layerSize:][:(y1-y0)*stride]
			}
			if c.Color&layout.LayerBlend != 0 {
				mode, a := layout.LayerBlendMode(c), c.Color>>24
				op := float32(1)
				if fs := page.folds; a < 255 {
					if k, ok := slices.BinarySearchFunc(fs, i, func(f layout.Fold, i uint32) int { return cmp.Compare(f.Cmd, i) }); ok {
						op = fs[k].Alpha
					}
				}
				for y := r0; y < r1; y++ {
					o := (y-y0)*stride + 4*x0
					switch {
					case c.Color&layout.LayerHighp != 0:
						kern.BlendLayerHighp(dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)], mode, op)
					case mode == kern.BlendNormal:
						kern.RestoreSaved(dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)], a)
					default:
						kern.BlendLayer(dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)], mode, op)
					}
				}
				continue
			}
			if c.Color&layout.LayerSaved != 0 {
				restoreTiles(c, mem, fr, dst, src, stride, y0, x0, x1, r0, r1)
				continue
			}
			if c.Color&layout.LayerSurface != 0 {
				for y := r0; y < r1; y++ {
					o := (y-y0)*stride + 4*x0
					kern.RestoreSurface(dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)], c.Color>>24)
				}
				continue
			}
			if a := c.Color >> 24; c.Color&layout.LayerComposited != 0 && a < 255 {
				restore := kern.RestoreSaved
				if c.Color&layout.LayerScaled != 0 {
					restore = kern.RestoreScaled
				}
				for y := r0; y < r1; y++ {
					o := (y-y0)*stride + 4*x0
					restore(dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)], a)
				}
				continue
			}
			if c.Mask != 0 {
				lm := (*layout.LayerMask)(mem.Ptr(c.Mask))
				if c.Color&layout.LayerBleed != 0 {
					bled(lm, mem, dst, src, stride, y0, x0, x1, r0, r1, c.Color>>24, acc)
					continue
				}
				if c.Color>>24 == 255 {
					clipped(lm, mem, dst, src, stride, y0, x0, x1, r0, r1, acc)
					continue
				}
				masked(lm, mem, dst, src, stride, y0, x0, x1, r0, r1, c.Color>>24, acc)
				continue
			}
			for y := r0; y < r1; y++ {
				o := (y-y0)*stride + 4*x0
				kern.RestoreLayer(dst[o:o+4*(x1-x0)], src[o:o+4*(x1-x0)], c.Color>>24)
			}
		}
	}
	if stream {
		kern.StreamRows(fb[(y0-row)*stride:(y1-row)*stride], base, stride, filled, bg)
	}
}

// fillRows fills with bg the rows of band whose bits are set in m.
func fillRows(band []byte, stride int, m uint64, bg uint32) {
	for m != 0 {
		r0 := bits.TrailingZeros64(m)
		r1 := r0 + bits.TrailingZeros64(^(m >> r0))
		kern.Fill(band[r0*stride:r1*stride], bg)
		m &^= 1<<r1 - 1
	}
}

// saved is a layer whose CmdLayerEnd, end, has LayerSaved, and end's
// LayerOps. Where Skia saves it, it draws into a bitmap from the layer's
// corner, or from its tile's if that is further.
type saved struct {
	end *layout.Cmd
	ops [][4]int32
	all bool // Skia saves it in every tile
}

// in reports whether Skia saves s's layer in the tile of band pixel (x,
// y) of frame fr: whether two of its draws reach that tile grown by a
// pixel, as restoreTiles restores it.
func (s *saved) in(fr *frame, x, y int) bool {
	if s.all {
		return true
	}
	g, sx, sy := &fr.grid, fr.shift[0], fr.shift[1]
	tlo, thi := g.TileRect(1, y+sy)
	llo, lhi := g.TileRect(0, x+sx)
	tlo, thi, llo, lhi = tlo-sy-1, thi-sy+1, llo-sx-1, lhi-sx+1
	n, c := 0, s.end
	for _, r := range s.ops {
		if int(c.X+r[0]) < lhi && int(c.X+r[2]) > llo && int(c.Y+r[1]) < thi && int(c.Y+r[3]) > tlo {
			if n++; n > 1 {
				return true
			}
		}
	}
	return false
}

// restoreTiles composites the rows r0..r1, columns x0..x1, of layer src
// onto dst as Chrome does in each of its tiles: as Skia restores the saved
// layer where two of the draws of the layer, a CmdLayerEnd with its
// LayerOps, reach the tile grown by a pixel, and else as the one draw
// takes the layer's opacity.
func restoreTiles(c *layout.Cmd, mem *pagemem.Memory, fr *frame, dst, src []byte, stride, y0, x0, x1, r0, r1 int) {
	sv := saved{end: c, ops: layout.LayerOpRects(mem, c.Mask)}
	alpha := c.Color >> 24
	g, sx, sy := &fr.grid, fr.shift[0], fr.shift[1]
	for ty := r0; ty < r1; {
		ry := min(r1, g.TileCoreEnd(1, ty+sy)-sy)
		for tx := x0; tx < x1; {
			rx := min(x1, g.TileCoreEnd(0, tx+sx)-sx)
			in := sv.in(fr, tx, ty)
			for y := ty; y < ry; y++ {
				o := (y-y0)*stride + 4*tx
				if in {
					kern.RestoreSaved(dst[o:o+4*(rx-tx)], src[o:o+4*(rx-tx)], alpha)
				} else {
					kern.RestoreLayer(dst[o:o+4*(rx-tx)], src[o:o+4*(rx-tx)], alpha)
				}
			}
			tx = rx
		}
		ty = ry
	}
}

// initTiles starts the rows r0..r1, columns x0..x1, of layer dst, which
// c, a CmdLayerEnd with LayerInit, ends, as Chrome does in each of its
// tiles: as a copy of under where Skia saves the layer (see
// restoreTiles), and else empty, for the one draw that takes the layer's
// opacity.
func initTiles(c *layout.Cmd, mem *pagemem.Memory, fr *frame, dst, under []byte, stride, y0, x0, x1, r0, r1 int) {
	sv := saved{end: c, ops: layout.LayerOpRects(mem, c.Mask)}
	g, sx, sy := &fr.grid, fr.shift[0], fr.shift[1]
	for ty := r0; ty < r1; {
		ry := min(r1, g.TileCoreEnd(1, ty+sy)-sy)
		for tx := x0; tx < x1; {
			rx := min(x1, g.TileCoreEnd(0, tx+sx)-sx)
			in := sv.in(fr, tx, ty)
			for y := ty; y < ry; y++ {
				o := (y-y0)*stride + 4*tx
				if in {
					copy(dst[o:o+4*(rx-tx)], under[o:o+4*(rx-tx)])
				} else {
					kern.Fill(dst[o:o+4*(rx-tx)], 0)
				}
			}
			tx = rx
		}
		ty = ry
	}
}

// maskFill draws a CmdMaskFill's rows r0..r1, columns x0..x1; rgba is
// scratch for a row's colors. An LCD glyph mask, in glyphs, is drawn as
// Skia's raster pipeline blits LCD text with a shader, onto the page if
// lcd, or else by its gray coverage.
func maskFill(c *layout.Cmd, mem, glyphs *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, rgba []byte, lcd bool, fr *frame, grads *gradCache) {
	mf := (*layout.MaskFill)(mem.Ptr(c.Mask))
	g := (*layout.Gradient)(mem.Ptr(mf.Grad))
	kg := grads.get(mf.Grad, g)
	var sh layout.Shape
	sh.Tile = [4]int32{mf.Org[0], mf.Org[1], 1 << 30, 1 << 30}
	w := int(c.W)
	if mf.LCD {
		ms := font.LCDStride(w)
		for y := r0; y < r1; y++ {
			row := glyphs.Slice(mf.Cov+uint32((y-int(c.Y))*ms), uint32(ms))
			src := rgba[:4*(x1-x0)]
			gradientColors(g, kg, &sh, c, src, x0, y, fr, nil)
			o := (y-y0)*stride + 4*x0
			if lcd && !mf.Gray {
				gamma := [3]*[256]uint8{&font.MaskGamma[g.Lum&0xff>>5], &font.MaskGamma[g.Lum>>8&0xff>>5], &font.MaskGamma[g.Lum>>16&0xff>>5]}
				kern.LerpLCD(dst[o:o+4*(x1-x0)], src, row[3*(x0-int(c.X)):3*(x1-int(c.X))], &gamma)
				continue
			}
			for i := range x1 - x0 {
				gx := x0 - int(c.X) + i
				m := byte(0)
				if gx >= 1 && gx < w-1 {
					m = row[3*w+gx-1]
				}
				p := src[4*i : 4*i+4]
				for k := range p {
					p[k] = byte((uint32(p[k])*uint32(m) + 127) / 255)
				}
			}
			kern.Composite(dst[o:o+4*(x1-x0)], src, 255)
		}
		return
	}
	cm := mem
	if mf.Font {
		cm = glyphs
	}
	for y := r0; y < r1; y++ {
		o := (y - y0) * stride
		if mf.Cov == 0 {
			// The shape covers its rectangle.
			gradientSpan(g, kg, &sh, c, dst[o+4*x0:o+4*x1], rgba, x0, y, fr, nil)
			continue
		}
		cov := cm.Slice(mf.Cov+uint32((y-int(c.Y))*w+x0-int(c.X)), uint32(x1-x0))
		for i := 0; i < len(cov); {
			j := len(cov)
			if cov[i] == 255 {
				j = i + kern.FullRun(cov[i:])
			} else if k := bytes.IndexByte(cov[i+1:], 255); k >= 0 {
				j = i + 1 + k
			}
			row := dst[o+4*(x0+i) : o+4*(x0+j)]
			if cov[i] == 255 {
				gradientSpan(g, kg, &sh, c, row, rgba, x0+i, y, fr, nil)
			} else {
				gradientCovered(g, &sh, c, row, cov[i:j], rgba, x0+i, y, fr, nil)
			}
			i = j
		}
	}
}

// gradientCovered draws g over row, the pixels from column x on row y,
// through their coverage cov, as Skia's raster pipeline blits a shader
// where it partly covers pixels, in floats: an opaque gradient, drawn as
// Src, lerped to by the coverage, any other scaled by it before it is
// blended.
func gradientCovered(g *layout.Gradient, sh *layout.Shape, c *layout.Cmd, row, cov, rgba []byte, x, y int, fr *frame, sv *saved) {
	lo, hi := 0, len(cov)
	for lo < hi && cov[lo] == 0 {
		lo++
	}
	for hi > lo && cov[hi-1] == 0 {
		hi--
	}
	if lo == hi {
		return
	}
	if g.Blend != 0 {
		gradientBlend(g, sh, c, row[4*lo:4*hi], cov[lo:hi], rgba, x+lo, y, fr, sv)
		return
	}
	if p, ok := flatBytes(g, nil); ok {
		kern.BlendMaskLowpPremul(row[4*lo:4*hi], cov[lo:hi], p)
		return
	}
	ts := floats(rgba[:4*(hi-lo)])
	gradientTs(g, sh, c, ts, x+lo, y, fr)
	d := newDither(g, sh, c, x+lo, y, fr, sv)
	for i, m := range cov[lo:hi] {
		if m != 0 {
			col := g.Float(ts[i], d.x, d.y)
			k := float32(m) * (1.0 / 255)
			p := row[4*(lo+i) : 4*(lo+i)+4]
			if g.Opaque != 0 {
				for ch := range col {
					dc := float32(p[ch]) * (1.0 / 255)
					p[ch] = byte(layout.Unorm(kern.FMA32(col[ch]-dc, k, dc)))
				}
			} else {
				for ch := range col {
					col[ch] *= k
				}
				layout.SrcOver(p, col)
			}
		}
		d.next()
	}
}

// image draws an image command's rows r0..r1, columns x0..x1 as Chrome's
// tiles draw it with Skia's legacy bitmap shader (SkBitmapProcState) and
// bilinear filtering, unless the image is moved by whole pixels only.
// Each tile's row of it is shaded in spans of at most 127 pixels, each
// starting from its first pixel center mapped into the image in floats
// and stepping in 32.32 fixed point; the weights are the top four bits
// of the fraction. Into a layer Skia draws through its raster pipeline,
// like a pattern's tile, the image is sampled as pipeBilerp samples it.
// tiled says whether dst is the page's canvas, drawn in tiles, rather
// than a layer.
func image(c *layout.Cmd, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int, tiled bool, fr *frame) {
	shift, grid := fr.shift, &fr.grid
	img := (*layout.Image)(mem.Ptr(c.Mask))
	sw, sh := int(img.W), int(img.H)
	rowBytes := 4 * (sw + 1)
	pix := mem.Slice(img.Pix, uint32(rowBytes*(sh+1)))
	// The inverse of SkMatrix::RectToRect from the image to the command.
	isx := 1 / float32(float32(c.W)/float32(sw))
	isy := 1 / float32(float32(c.H)/float32(sh))
	filter := int(c.W) != sw || int(c.H) != sh
	add := img.Unclamped
	for y := r0; y < r1; y++ {
		ty := 0
		if tiled {
			ty = grid.TileOrigin(1, y+shift[1]) - shift[1]
		}
		out := dst[(y-y0)*stride : (y-y0)*stride+4*x1]
		if !filter {
			// Columns left and right of the image repeat its edge pixels;
			// those over it read its row in order, which RestoreLayer
			// draws over as srcOver does.
			row := pix[min(max(y-int(c.Y), 0), sh-1)*rowBytes:]
			in0, in1 := min(max(int(c.X), x0), x1), max(min(int(c.X)+sw, x1), x0)
			if add {
				for x := x0; x < x1; x++ {
					sx := min(max(x-int(c.X), 0), sw-1)
					srcOverAdd(out[4*x:4*x+4], row[4*sx:4*sx+4])
				}
				continue
			}
			for x := x0; x < in0; x++ {
				srcOver(out[4*x:4*x+4], row[:4])
			}
			if in0 < in1 {
				kern.RestoreLayer(out[4*in0:4*in1], row[4*(in0-int(c.X)):4*(in1-int(c.X))], 255)
			}
			for x := max(in1, in0); x < x1; x++ {
				srcOver(out[4*x:4*x+4], row[4*(sw-1):4*sw])
			}
			continue
		}
		if img.Video && !img.Alpha && !add {
			o := fr.org
			v := float32(float32(float32(y+o[1])+0.5)*isy) + -float32(int(c.Y)+o[1])*isy
			videoBilerp(out[4*x0:], pix, rowBytes, sw, sh, x0+o[0], isx, -float32(int(c.X)+o[0])*isx, v)
			continue
		}
		if fr.pipe && !add {
			o := fr.org
			v := kern.FMA32(float32(y+o[1])+0.5, isy, -float32(int(c.Y)+o[1])*isy)
			pipeBilerp(out[4*x0:], pix, rowBytes, 0, sw, 0, sh, x0+o[0], isx, -float32(int(c.X)+o[0])*isx, v, nil)
			continue
		}
		py := float32(float32(float32(y-ty)+0.5)*isy) + float32(-float32(int(c.Y)-ty)*isy)
		fy := int32((fixed3232(py) - 1<<31) >> 16)
		yA, yB := min(max(int(fy>>16), 0), sh-1), min(max(int((fy+1<<16)>>16), 0), sh-1)
		wy := uint32(fy>>12) & 15
		rowA, rowB := pix[yA*rowBytes:], pix[yB*rowBytes:]
		for x := x0; x < x1; {
			tx := 0
			if tiled {
				tx = grid.TileOrigin(0, x+shift[0]) - shift[0]
			}
			start := max(x0, tx)
			end := x1
			if tiled {
				end = min(x1, grid.TileCoreEnd(0, x+shift[0])-shift[0])
			}
			// The span of 127 holding x, from the tile's first pixel.
			s0 := start + (x-start)/127*127
			end = min(end, s0+127)
			px := float32(float32(float32(s0-tx)+0.5)*isx) + float32(-float32(int(c.X)-tx)*isx)
			fx := fixed3232(px) - 1<<31 + int64(x-s0)*fixed3232(isx)
			dx := fixed3232(isx)
			for ; x < end; x++ {
				f := int32(fx >> 16)
				xA, xB := min(max(int(f>>16), 0), sw-1), min(max(int((f+1<<16)>>16), 0), sw-1)
				wx := uint32(f>>12) & 15
				var s [4]byte
				bilerp(&s, rowA[4*xA:4*xA+4], rowA[4*xB:4*xB+4], rowB[4*xA:4*xA+4], rowB[4*xB:4*xB+4], wx, wy)
				if add {
					srcOverAdd(out[4*x:4*x+4], s[:])
				} else {
					srcOver(out[4*x:4*x+4], s[:])
				}
				fx += dx
			}
		}
	}
}

// feImage draws an image command's rows r0..r1, columns x0..x1, scaling
// the source with pixel centers mapped onto pixel centers: up, with the
// Mitchell cubic Blink's high filter quality asks Skia for, else
// bilinearly.
func feImage(c *layout.Cmd, mem *pagemem.Memory, dst []byte, stride, y0, x0, x1, r0, r1 int) {
	img := (*layout.Image)(mem.Ptr(c.Mask))
	sw, sh, dw, dh := int64(img.W), int64(img.H), int64(c.W), int64(c.H)
	rowBytes := 4 * (uint32(img.W) + 1)
	pix := mem.Slice(img.Pix, rowBytes*(img.H+1))
	if dw >= sw && dh >= sh {
		mitchell(c, img, pix, dst, stride, y0, x0, x1, r0, r1)
		return
	}
	// sample(i, d, s) is the 16.16 source coordinate of destination pixel i.
	sample := func(i, d, s int64) int64 { return (2*i+1)*s<<16/(2*d) - 1<<15 }
	dx := int(sw << 16 / dw)
	i0 := int64(x0) - int64(c.X)
	split := i0 // first column whose sample is not left of the first source pixel
	for split < int64(x1)-int64(c.X) && sample(split, dw, sw) < 0 {
		split++
	}
	for y := r0; y < r1; y++ {
		sy := max(sample(int64(y)-int64(c.Y), dh, sh), 0)
		row0 := pix[uint32(sy>>16)*rowBytes:]
		row1 := pix[uint32(sy>>16+1)*rowBytes:]
		fy := int(sy>>9) & 127
		out := dst[(y-y0)*stride+4*x0 : (y-y0)*stride+4*x1]
		left := 4 * int(split-i0)
		kern.ScaleRow(out[:left], row0, row1, 0, 0, fy)
		if left < len(out) {
			kern.ScaleRow(out[left:], row0, row1, int(sample(split, dw, sw)), dx, fy)
		}
	}
}

// mitchell draws image img, pixels pix, scaled into command c's box as
// Skia's raster pipeline samples it with the Mitchell-Netravali cubic
// (B = C = 1/3): 4×4 premultiplied pixels around each mapped pixel
// center, the edges repeated, clamped to the alpha and rounded.
func mitchell(c *layout.Cmd, img *layout.Image, pix, dst []byte, stride, y0, x0, x1, r0, r1 int) {
	sw, sh := int(img.W), int(img.H)
	rowBytes := 4 * (sw + 1)
	kx := float32(float32(sw) / float32(c.W))
	ky := float32(float32(sh) / float32(c.H))
	weights := func(t float32) [4]float32 {
		near := func(t float32) float32 {
			return (mul32(mul32(mul32(7, t), t), t) - mul32(mul32(12, t), t) + 16.0/3) / 6
		}
		far := func(t float32) float32 {
			return (mul32(mul32(mul32(-7.0/3, t), t), t) + mul32(mul32(12, t), t) - mul32(20, t) + 32.0/3) / 6
		}
		return [4]float32{far(t + 1), near(t), near(1 - t), far(2 - t)}
	}
	for y := r0; y < r1; y++ {
		sy := float32(float32(float32(y-int(c.Y))+0.5)*ky) - 0.5
		fy := float32(math.Floor(float64(sy)))
		wy := weights(sy - fy)
		var rows [4]int
		for j := range 4 {
			rows[j] = min(max(int(fy)-1+j, 0), sh-1) * rowBytes
		}
		out := dst[(y-y0)*stride:]
		for x := x0; x < x1; x++ {
			sx := float32(float32(float32(x-int(c.X))+0.5)*kx) - 0.5
			fx := float32(math.Floor(float64(sx)))
			wx := weights(sx - fx)
			var acc [4]float32
			for j := range 4 {
				for i := range 4 {
					o := rows[j] + 4*min(max(int(fx)-1+i, 0), sw-1)
					w := float32(wx[i] * wy[j])
					for k := range 4 {
						acc[k] += float32(w * float32(pix[o+k]))
					}
				}
			}
			a := min(max(acc[3], 0), 255)
			for k := range 3 {
				out[4*x+k] = byte(float32(min(max(acc[k], 0), a)) + 0.5)
			}
			out[4*x+3] = byte(a + 0.5)
		}
	}
}

// fixed3232 matches SkFloatToFixed3232: v in 32.32 fixed point, truncated.
func fixed3232(v float32) int64 { return int64(float32(v * (1 << 32))) }

// bilerp matches Skia's legacy filter of pixels a, b over p, q with 4-bit
// weights wx and wy.
func bilerp(s *[4]byte, a, b, p, q []byte, wx, wy uint32) {
	for k := range 4 {
		top := uint32(a[k])*(16-wx) + uint32(b[k])*wx
		bot := uint32(p[k])*(16-wx) + uint32(q[k])*wx
		s[k] = byte((top*(16-wy) + bot*wy) >> 8)
	}
}

// srcOver matches Skia's SkPMSrcOver of premultiplied s onto d.
// srcOverAdd is srcOver for a pixel whose colors may be above its alpha:
// they add to d, saturating, even at alpha 0.
func srcOverAdd(d, s []byte) {
	k := 256 - uint32(s[3])
	for i := range 4 {
		d[i] = byte(min(uint32(s[i])+uint32(d[i])*k>>8, 255))
	}
}

func srcOver(d, s []byte) {
	switch s[3] {
	case 255:
		copy(d, s)
	case 0:
	default:
		k := 256 - uint32(s[3])
		for i := range 4 {
			d[i] = s[i] + byte(uint32(d[i])*k>>8)
		}
	}
}
