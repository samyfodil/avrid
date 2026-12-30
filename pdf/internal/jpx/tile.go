package jpx

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/samyfodil/avrid/panics"
)

// decodeTile decodes tile i into the output components.
func (d *decoder) decodeTile(i int) error {
	ts := &d.ts
	td := &d.tiles[i]
	tp := td.params
	if err := d.setup(i); err != nil {
		return err
	}
	ts.body = td.bodies[0]
	if len(td.bodies) > 1 {
		ts.joined = ts.joined[:0]
		for _, b := range td.bodies {
			ts.joined = append(ts.joined, b...)
		}
		ts.body = ts.joined
	}
	ts.bpos, ts.hpos = 0, 0
	ts.ownHdr, ts.hdr = td.hasHdr, td.hdr
	if err := d.packets(tp); err != nil {
		return err
	}
	if len(ts.bufs) < len(ts.comps) {
		ts.bufs = make([][]int32, len(ts.comps))
	}
	for c := range ts.comps {
		tc := &ts.comps[c]
		n := int((tc.x1 - tc.x0) * (tc.y1 - tc.y0))
		if cap(ts.bufs[c]) < n {
			// Tile buffers come from the caller's memory: at most the
			// image's samples, the largest tile's once.
			ts.bufs[c] = d.opt.Alloc(n)
		}
		ts.bufs[c] = ts.bufs[c][:n]
		clear(ts.bufs[c])
		if err := d.decodeComp(c); err != nil {
			return err
		}
	}
	d.mct(tp)
	for c := range ts.comps {
		d.output(c)
	}
	return nil
}

func floats(b []int32) []float32 {
	if len(b) == 0 {
		return nil
	}
	return unsafe.Slice((*float32)(unsafe.Pointer(&b[0])), len(b))
}

// decodeComp decodes the code-blocks of component c into its tile buffer
// and inverts the wavelet transform.
func (d *decoder) decodeComp(c int) error {
	ts := &d.ts
	tc := &ts.comps[c]
	cp := tc.cp
	w := int(tc.x1 - tc.x0)
	buf := ts.bufs[c]
	ts.jobs = ts.jobs[:0]
	for r := 0; r <= tc.top; r++ {
		rs := &ts.res[tc.res0+r]
		var lw, lh int
		if r > 0 {
			lr := &ts.res[tc.res0+r-1]
			lw, lh = int(lr.x1-lr.x0), int(lr.y1-lr.y0)
		}
		for p := range int(rs.pw * rs.ph) {
			for b := range rs.nb {
				bd := &rs.bands[b]
				pc := &ts.prcs[rs.prc0+p*rs.nb+b]
				ox, oy := 0, 0
				if bd.orient&1 != 0 {
					ox = lw
				}
				if bd.orient&2 != 0 {
					oy = lh
				}
				for k := pc.cb0; k < pc.cb0+pc.nw*pc.nh; k++ {
					cb := &ts.cbs[k]
					numbps := bd.mb + cp.roi - int(cb.zbp)
					if cb.ch0 < 0 || cb.seg0 < 0 || numbps <= 0 {
						continue
					}
					if numbps > maxBPlanes {
						return errFormat
					}
					ts.jobs = append(ts.jobs, job{cb: k, band: bd, ox: int32(ox), oy: int32(oy), numbps: int32(numbps)})
				}
			}
		}
	}
	if err := d.runJobs(cp, buf, w); err != nil {
		return err
	}
	if cp.rev {
		idwt53(ts, buf, w, tc)
	} else {
		idwt97(ts, floats(buf), w, tc)
	}
	return nil
}

// A job is a code-block to decode and where its band is in the tile
// buffer.
type job struct {
	cb     int32
	band   *tband
	ox, oy int32
	numbps int32
}

// worker is one goroutine's tier-1 state.
type worker struct {
	t    t1
	cbuf []byte
	segs []segment
}

// minParallel is the code-blocks from which a component's tier-1 decoding
// is shared among goroutines; each code-block is independent (D.1) and
// writes its own part of the tile buffer.
const minParallel = 64

func (d *decoder) runJobs(cp *compParams, buf []int32, w int) error {
	ts := &d.ts
	n := 1
	if len(ts.jobs) >= minParallel {
		n = min(runtime.GOMAXPROCS(0), len(ts.jobs)/16, 16)
	}
	for len(d.workers) < n {
		d.workers = append(d.workers, &worker{})
	}
	if n <= 1 {
		for _, j := range ts.jobs {
			d.workers[0].run(ts, &j, cp, buf, w)
		}
		return nil
	}
	var next atomic.Int64
	var fault atomic.Pointer[panics.Error]
	var wg sync.WaitGroup
	for i := range n {
		wk := d.workers[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if v := recover(); v != nil {
					fault.CompareAndSwap(nil, panics.Of(v).(*panics.Error))
				}
			}()
			for {
				k := int(next.Add(1)) - 1
				if k >= len(ts.jobs) || fault.Load() != nil {
					return
				}
				wk.run(ts, &ts.jobs[k], cp, buf, w)
			}
		}()
	}
	wg.Wait()
	if e := fault.Load(); e != nil {
		return e
	}
	return nil
}

// run gathers a code-block's data, runs tier-1 on it and dequantizes it
// into the tile buffer (E.1).
func (wk *worker) run(ts *tileState, j *job, cp *compParams, buf []int32, w int) {
	cb := &ts.cbs[j.cb]
	var data []byte
	if ch := &ts.chunks[cb.ch0]; ch.next < 0 {
		data = ts.body[ch.off : ch.off+ch.n]
	} else {
		wk.cbuf = wk.cbuf[:0]
		for k := cb.ch0; k >= 0; k = ts.chunks[k].next {
			ch := &ts.chunks[k]
			wk.cbuf = append(wk.cbuf, ts.body[ch.off:ch.off+ch.n]...)
		}
		data = wk.cbuf
	}
	wk.segs = wk.segs[:0]
	for k := cb.seg0; k >= 0; k = ts.segs[k].next {
		wk.segs = append(wk.segs, ts.segs[k])
	}
	t := &wk.t
	t.setup(int(cb.x1-cb.x0), int(cb.y1-cb.y0), j.band.orient, cp.cbsty&cbVSC != 0)
	t.decode(data, wk.segs, int(j.numbps)-1, cp.cbsty)

	fbuf := floats(buf)
	ox, oy := int(j.ox), int(j.oy)
	roi := uint(cp.roi)
	thresh := int32(1) << (roi + 1)
	half := j.band.step / 2
	for y := range t.h {
		o := (oy+int(cb.y0)+y)*w + ox + int(cb.x0)
		row := buf[o : o+t.w]
		frow := fbuf[o : o+t.w]
		src := t.data[y*t.w : (y+1)*t.w]
		ci := t.cstride*(y/4+1) + 1
		sh := 16 * (y & 3)
		for x, m := range src {
			if m == 0 {
				continue
			}
			if roi > 0 && m >= thresh {
				m >>= roi
			}
			neg := t.cols[ci+x]>>sh&fNeg != 0
			if cp.rev {
				v := m >> 1
				if neg {
					v = -v
				}
				row[x] = v
			} else {
				v := float32(m) * half
				if neg {
					v = -v
				}
				frow[x] = v
			}
		}
	}
}

// mct inverts the multiple component transform (G.2, G.3) on the first
// three components.
func (d *decoder) mct(tp *tileParams) {
	ts := &d.ts
	if tp.mct != 1 || len(ts.comps) < 3 {
		return
	}
	c0, c1, c2 := &ts.comps[0], &ts.comps[1], &ts.comps[2]
	r0, r1, r2 := ts.top(0), ts.top(1), ts.top(2)
	if r0.x1-r0.x0 != r1.x1-r1.x0 || r0.x1-r0.x0 != r2.x1-r2.x0 || r0.y1-r0.y0 != r1.y1-r1.y0 || r0.y1-r0.y0 != r2.y1-r2.y0 ||
		c0.x1-c0.x0 != c1.x1-c1.x0 || c0.x1-c0.x0 != c2.x1-c2.x0 {
		return
	}
	if c0.cp.rev != c1.cp.rev || c0.cp.rev != c2.cp.rev {
		return
	}
	b0, b1, b2 := ts.bufs[0], ts.bufs[1], ts.bufs[2]
	n := len(b0)
	b1, b2 = b1[:n], b2[:n]
	if c0.cp.rev {
		for i := range n {
			y, u, v := b0[i], b1[i], b2[i]
			g := y - (u+v)>>2
			b0[i], b1[i], b2[i] = v+g, g, u+g
		}
		return
	}
	f0, f1, f2 := floats(b0), floats(b1), floats(b2)
	for i := range n {
		y, u, v := f0[i], f1[i], f2[i]
		// The products are rounded alone, as OpenJPEG's are
		// (opj_mct_decode_real): no fused multiply-add.
		f0[i] = y + float32(1.402*v)
		f1[i] = y - float32(0.34413*u) - float32(0.71414*v)
		f2[i] = y + float32(1.772*u)
	}
}

// output level-shifts and clips component c's tile into the image (G.1).
func (d *decoder) output(c int) {
	ts := &d.ts
	tc := &ts.comps[c]
	sc := &d.comps[c]
	oc := &d.out[c]
	st := int(tc.x1 - tc.x0)
	rs := ts.top(c)
	w, h := int(rs.x1-rs.x0), int(rs.y1-rs.y0)
	ox := int(rs.x0 - ceilDiv(ceilDiv(d.x0, sc.dx), 1<<d.opt.Reduce))
	oy := int(rs.y0 - ceilDiv(ceilDiv(d.y0, sc.dy), 1<<d.opt.Reduce))
	lo, hi := int32(0), int32(1)<<sc.prec-1
	shift := int32(1) << (sc.prec - 1)
	if sc.signed {
		lo, hi, shift = -shift, shift-1, 0
	}
	buf := ts.bufs[c]
	fbuf := floats(buf)
	for y := range h {
		dst := oc.Data[(oy+y)*oc.W+ox : (oy+y)*oc.W+ox+w]
		if tc.cp.rev {
			for x, v := range buf[y*st : y*st+w] {
				dst[x] = max(lo, min(hi, v+shift))
			}
			continue
		}
		for x, f := range fbuf[y*st : y*st+w] {
			// Nearest, ties to even, as lrintf in opj_dc_level_shift_decode.
			var v int32
			switch {
			case f >= 1<<30:
				v = 1 << 30
			case f <= -(1 << 30):
				v = -(1 << 30)
			default:
				v = int32(math.RoundToEven(float64(f)))
			}
			dst[x] = max(lo, min(hi, v+shift))
		}
	}
}

// top is the resolution of component c the tile is decoded to.
func (ts *tileState) top(c int) *tres {
	tc := &ts.comps[c]
	return &ts.res[tc.res0+tc.top]
}
