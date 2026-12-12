package paint

import (
	"math"
	"unsafe"

	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// filterJob is a layer to filter, with the scratch buffers its filters
// need, each as large as its pixels, and the row padding of its blurs.
type filterJob struct {
	xf   *layout.Xform
	pix  []byte
	tmp  [2][]byte
	bufs []byte // all the scratch buffers, for SVG filters
	pad  []byte
}

// bigLayer is the size, in pixels, from which a layer is filtered by all
// the workers together, a stage at a time; smaller ones get a worker each.
const bigLayer = 1 << 18

// filterNeeds is what layer xf's filters need besides its pixels: how
// many scratch buffers as large, and the row padding of the widest blur.
func filterNeeds(mem *pagemem.Memory, xf *layout.Xform) (bufs, pad int) {
	box := 0
	for _, op := range style.Filters(mem, xf.Filter) {
		switch op.Kind {
		case style.FilterBlur:
			bufs = max(bufs, 1)
		case style.FilterDropShadow:
			bufs = max(bufs, 2)
		case style.FilterSVG:
			b, p := svgNeeds(mem, pagemem.Ref(op.Color), int(xf.W))
			bufs, pad = max(bufs, b), max(pad, p)
			continue
		default:
			continue
		}
		box = max(box, kern.BlurBox(op.A))
	}
	return bufs, max(pad, blurPad(int(xf.W), box))
}

// newFilterJob allocates the buffers layer xf's filters need, with room
// for workers row paddings.
func (p *painter) newFilterJob(xf *layout.Xform, workers int) filterJob {
	n := uint32(4 * xf.W * xf.H)
	j := filterJob{xf: xf, pix: p.mem.Slice(xf.Buf, n)}
	bufs, pad := filterNeeds(p.mem, xf)
	if bufs > 0 {
		size := uint32(bufs) * n
		j.bufs = p.mem.Slice(p.scratch.AllocUninit(size, 64), size)
		for i := range min(bufs, 2) {
			j.tmp[i] = j.bufs[uint32(i)*n : uint32(i+1)*n]
		}
	}
	if pad > 0 {
		size := uint32(workers * pad)
		j.pad = p.mem.Slice(p.scratch.AllocUninit(size, 64), size)
	}
	return j
}

// addFilter queues layer xf's filters, running the queue first if full,
// or filters a big layer with all the workers now.
func (p *painter) addFilter(xf *layout.Xform) {
	if int(xf.W)*int(xf.H) >= bigLayer {
		p.filterBig(xf)
		return
	}
	if p.nf == maxJobs {
		p.runFilters()
	}
	p.fjobs[p.nf] = p.newFilterJob(xf, 1)
	p.nf++
}

// runFilters filters the queued layers, a worker to a layer.
func (p *painter) runFilters() {
	if p.nf == 0 {
		return
	}
	p.dispatch(taskLayers, p.nf)
	p.nf = 0
}

// filter applies a layer's filters to its pixels, in order, by itself.
func (j *filterJob) filter(mem *pagemem.Memory) {
	var st [maxStages]stage
	linear := false
	for _, op := range style.Filters(mem, j.xf.Filter) {
		if prog, ok := svgOp(&op); ok {
			linear = j.svg(mem, prog, linear)
			continue
		}
		for i := range j.stages(&op, &st) {
			s := &st[i]
			for u := range s.units() {
				s.run(u, j.pad)
			}
		}
	}
	if linear {
		toSRGB(j.pix)
	}
}

// svg runs SVG filter prog on the layer by itself, its pixels in linear
// RGB if linear, and reports whether the result is.
func (j *filterJob) svg(mem *pagemem.Memory, prog pagemem.Ref, linear bool) bool {
	w, h := int(j.xf.W), int(j.xf.H)
	pad := j.pad
	if len(pad) > 0 {
		_, n := filterNeeds(mem, j.xf)
		pad = pad[:n]
	}
	return svgFilter(mem, prog, j.pix, w, h, j.bufs, pad, linear)
}

// filterBig applies a big layer's filters, each stage split among the
// workers.
func (p *painter) filterBig(xf *layout.Xform) {
	workers := max(1, min(p.max, cap(p.pool)+1))
	j := p.newFilterJob(xf, workers)
	_, pad := filterNeeds(p.mem, xf)
	p.padSize = pad
	var st [maxStages]stage
	linear := false
	for _, op := range style.Filters(p.mem, xf.Filter) {
		if prog, ok := svgOp(&op); ok {
			linear = j.svg(p.mem, prog, linear)
			continue
		}
		for i := range j.stages(&op, &st) {
			p.st, p.pads = st[i], j.pad
			p.dispatch(taskStage, p.st.units())
		}
	}
	if linear {
		toSRGB(j.pix)
	}
}

// A stage is one step of a filter that splits into independent units:
// blocks of rows, or for column blurs, strips of columns.
type stage struct {
	kind          uint8
	w, h          int
	pix, buf, tmp []byte
	m             [20]int32
	boxes         [3][2]int
	dx, dy        int
}

const (
	stColor    = iota // buf's rows through m
	stTint            // pix's rows moved by dx, dy and through m, into buf
	stBlurRows        // buf's rows box-blurred three times, into tmp
	stBlurCols        // tmp's columns box-blurred three times, into buf
	stShadow          // pix over buf, through tmp
)

const (
	maxStages = 4
	rowBlock  = 16  // rows in a unit
	colStrip  = 256 // bytes of each row in a column unit
)

// stages lists the stages of filter op on the job's layer in st, returning
// how many.
func (j *filterJob) stages(op *style.FilterOp, st *[maxStages]stage) int {
	w, h := int(j.xf.W), int(j.xf.H)
	base := stage{w: w, h: h, pix: j.pix}
	switch op.Kind {
	case style.FilterBlur:
		d := kern.BlurBox(op.A)
		if d < 2 {
			return 0
		}
		base.buf, base.tmp, base.boxes = j.pix, j.tmp[0], kern.GaussBoxes(d)
		st[0], st[1] = base, base
		st[0].kind, st[1].kind = stBlurRows, stBlurCols
		return 2
	case style.FilterDropShadow:
		// The shadow is the color, its alpha times the layer's.
		c := op.Color
		base.buf, base.tmp = j.tmp[0], j.tmp[1]
		for k := range 3 {
			base.m[5*k+4] = int32(c>>(8*k)&0xff) * kern.MatrixOne
		}
		base.m[18] = int32(math.Round(float64(c>>24) * kern.MatrixOne / 255))
		base.dx = int(math.Round(float64(min(max(op.X, -1<<20), 1<<20))))
		base.dy = int(math.Round(float64(min(max(op.Y, -1<<20), 1<<20))))
		n := 0
		st[n], n = base, n+1
		st[0].kind = stTint
		if d := kern.BlurBox(op.A); d >= 2 {
			base.boxes = kern.GaussBoxes(d)
			st[n], st[n+1] = base, base
			st[n].kind, st[n+1].kind = stBlurRows, stBlurCols
			// The blurred shadow ends up back in buf.
			n += 2
		}
		st[n] = base
		st[n].kind = stShadow
		return n + 1
	case style.FilterURL, style.FilterSVG:
		return 0
	default:
		base.buf, base.m = j.pix, colorMatrix(op)
		st[0] = base
		st[0].kind = stColor
		return 1
	}
}

// gaussPass matches Skia's GaussPass: the three box blurs of a box size d, as
// boxes describes them, run at once on running sums, so that each output
// is rounded once, by a 32-bit reciprocal of the kernel's total.
type gaussPass struct {
	d, border int
	factor    uint64
	half      uint32
	ring      []uint32
}

// maxLanes is how many adjacent bytes gaussPass.lines blurs at once.
const maxLanes = 32

// blurPad is the scratch a worker needs to blur rows w wide, and
// columns, with a box of size box: rounded up so that each worker's
// starts word aligned.
func blurPad(w, box int) int {
	if box < 2 {
		return 0
	}
	pad := kern.BoxPad(w, box/2, box/2)
	if box < kern.GaussMax {
		pad = max(pad, gaussRing(box))
	}
	return (pad + 63) &^ 63
}

// gaussRing is the bytes of scratch a gaussPass of box size d needs.
func gaussRing(d int) int { return 4 * 3 * d * maxLanes }

// init sets g up for box size d, its running sums kept in scratch.
func (g *gaussPass) init(d int, scratch []byte) {
	g.ring = unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(scratch))), len(scratch)/4)
	g.d = d
	g.border, g.factor, g.half = kern.GaussParams(d)
}

// lines blurs the n samples of each of the l adjacent lanes of src, step
// apart, into dst, those beyond its ends being 0. Each lane is blurred
// on its own; doing them together reads memory in order.
func (g *gaussPass) lines(dst, src []byte, n, step, l int) {
	kern.GaussLines(dst, src, n, step, l, g.d, g.border, g.factor, g.half, g.ring)
}

// rows blurs the h rows of n pixels of src, stride apart, into dst.
func (g *gaussPass) rows(dst, src []byte, stride, h, n int) {
	kern.GaussRows(dst, src, stride, h, n, g.d, g.border, g.factor, g.half, g.ring)
}

func (s *stage) units() int {
	if s.kind == stBlurCols {
		return (4*s.w + colStrip - 1) / colStrip
	}
	return (s.h + rowBlock - 1) / rowBlock
}

// run does unit u of the stage; pad is row padding for the blurs.
func (s *stage) run(u int, pad []byte) {
	stride := 4 * s.w
	d := s.boxes[0][0] + s.boxes[0][1] + 1
	if s.kind == stBlurCols && d < kern.GaussMax {
		var g gaussPass
		g.init(d, pad)
		for x, x1 := u*colStrip, min((u+1)*colStrip, stride); x < x1; x += maxLanes {
			g.lines(s.buf[x:], s.tmp[x:], s.h, stride, min(maxLanes, x1-x))
		}
		return
	}
	if s.kind == stBlurCols {
		x0 := u * colStrip
		x1 := min(x0+colStrip, stride)
		var acc [colStrip]uint32
		b := &s.boxes
		kern.BoxColumns(s.buf, s.tmp, stride, x0, x1, s.h, b[0][0], b[0][1], acc[:])
		kern.BoxColumns(s.tmp, s.buf, stride, x0, x1, s.h, b[1][0], b[1][1], acc[:])
		kern.BoxColumns(s.buf, s.tmp, stride, x0, x1, s.h, b[2][0], b[2][1], acc[:])
		return
	}
	y0, y1 := u*rowBlock, min((u+1)*rowBlock, s.h)
	if s.kind == stBlurRows && d < kern.GaussMax {
		var g gaussPass
		g.init(d, pad)
		g.rows(s.tmp[stride*y0:], s.buf[stride*y0:], stride, y1-y0, s.w)
		return
	}
	row := func(b []byte, y int) []byte { return b[stride*y : stride*(y+1)] }
	for y := y0; y < y1; y++ {
		switch s.kind {
		case stColor:
			kern.ColorMatrix(row(s.buf, y), &s.m)
		case stTint:
			out := row(s.buf, y)
			clear(out)
			if sy := y - s.dy; sy >= 0 && sy < s.h {
				x0, x1 := max(s.dx, 0), min(s.w+s.dx, s.w)
				if x0 < x1 {
					copy(out[4*x0:4*x1], s.pix[stride*sy+4*(x0-s.dx):])
				}
			}
			kern.ColorMatrix(out, &s.m)
		case stBlurRows:
			b, t, buf := &s.boxes, row(s.tmp, y), row(s.buf, y)
			kern.BoxRow(t, buf, pad, b[0][0], b[0][1])
			kern.BoxRow(buf, t, pad, b[1][0], b[1][1])
			kern.BoxRow(t, buf, pad, b[2][0], b[2][1])
		case stShadow:
			out := row(s.tmp, y)
			copy(out, row(s.buf, y))
			px := row(s.pix, y)
			kern.Composite(out, px, 255)
			copy(px, out)
		}
	}
}

// colorMatrix is the matrix of a color filter, on straight RGBA in 0..1,
// in kern.ColorMatrix's fixed point: rows r, g, b, a of four coefficients
// and an offset. The matrices are those of Filter Effects 1, section 13.
func colorMatrix(op *style.FilterOp) [20]int32 {
	a := float64(op.A)
	var m [20]float64
	m[18] = 1
	lin := func(c [9]float64) {
		for r := range 3 {
			copy(m[5*r:5*r+3], c[3*r:3*r+3])
		}
	}
	diag := func(slope, off float64) {
		for r := range 3 {
			m[6*r], m[5*r+4] = slope, off
		}
	}
	switch op.Kind {
	case style.FilterBrightness:
		diag(a, 0)
	case style.FilterContrast:
		diag(a, 0.5-0.5*a)
	case style.FilterInvert:
		diag(1-2*a, a)
	case style.FilterOpacity:
		diag(1, 0)
		m[18] = a
	case style.FilterGrayscale:
		b := 1 - a
		lin([9]float64{0.2126 + mul64(0.7874, b), 0.7152 - mul64(0.7152, b), 0.0722 - mul64(0.0722, b),
			0.2126 - mul64(0.2126, b), 0.7152 + mul64(0.2848, b), 0.0722 - mul64(0.0722, b),
			0.2126 - mul64(0.2126, b), 0.7152 - mul64(0.7152, b), 0.0722 + mul64(0.9278, b)})
	case style.FilterSepia:
		b := 1 - a
		lin([9]float64{0.393 + mul64(0.607, b), 0.769 - mul64(0.769, b), 0.189 - mul64(0.189, b),
			0.349 - mul64(0.349, b), 0.686 + mul64(0.314, b), 0.168 - mul64(0.168, b),
			0.272 - mul64(0.272, b), 0.534 - mul64(0.534, b), 0.131 + mul64(0.869, b)})
	case style.FilterSaturate:
		lin([9]float64{0.213 + mul64(0.787, a), 0.715 - mul64(0.715, a), 0.072 - mul64(0.072, a),
			0.213 - mul64(0.213, a), 0.715 + mul64(0.285, a), 0.072 - mul64(0.072, a),
			0.213 - mul64(0.213, a), 0.715 - mul64(0.715, a), 0.072 + mul64(0.928, a)})
	case style.FilterHueRotate:
		s, c := math.Sincos(a * math.Pi / 180)
		lin([9]float64{0.213 + mul64(c, 0.787) - mul64(s, 0.213), 0.715 - mul64(c, 0.715) - mul64(s, 0.715), 0.072 - mul64(c, 0.072) + mul64(s, 0.928),
			0.213 - mul64(c, 0.213) + mul64(s, 0.143), 0.715 + mul64(c, 0.285) + mul64(s, 0.140), 0.072 - mul64(c, 0.072) - mul64(s, 0.283),
			0.213 - mul64(c, 0.213) - mul64(s, 0.787), 0.715 - mul64(c, 0.715) + mul64(s, 0.715), 0.072 + mul64(c, 0.928) + mul64(s, 0.072)})
	}
	var out [20]int32
	for i, v := range m {
		if i%5 == 4 {
			v *= 255
		}
		out[i] = int32(math.Round(min(max(v, -kern.MatrixMax), kern.MatrixMax) * kern.MatrixOne))
	}
	return out
}
