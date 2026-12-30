package jpx

import (
	"math"
	"math/bits"
	"sort"
)

// Tier-2: tiles, resolutions, bands, precincts and code-blocks (T.800
// Annex B), and the packets that carry code-block data.

type tcomp struct {
	x0, y0, x1, y1 int64
	cp             *compParams
	top            int // the resolution decoded: all but Options.Reduce
	res0           int // first of the component's resolutions in tileState.res
}

type tres struct {
	x0, y0, x1, y1 int64
	ppx, ppy       int
	pw, ph         int64
	nb             int
	bands          [3]tband
	prec0          int // first of its precincts in tileState.precs
	prc0           int // first precinct-band record: precinct p, band b at prc0 + p*nb + b
}

type tband struct {
	x0, y0, x1, y1 int64
	orient         int
	cbw, cbh       int // code-block size exponents
	mb             int // magnitude bit-planes (E-2)
	step           float32
}

// tprc is one band of one precinct: its code-blocks and tag trees.
type tprc struct {
	nw, nh    int32
	cb0       int32
	incl, zbp int32 // tag tree nodes
}

type cblk struct {
	x0, y0, x1, y1 int32 // relative to the band
	included       bool
	zbp            int32
	lblock         int32
	npasses        int32
	seg0, segL     int32
	ch0, chL       int32
}

type segment struct {
	passes, max, len int32
	next             int32
}

type chunk struct {
	off, n, next int32
}

type ttNode struct{ val, low int32 }

type precinct struct {
	comp, res int32
	idx       int32
	x, y      int64 // where position progressions meet it (B.12.1.3)
	layers    int32 // packets decoded
}

type tileState struct {
	comps  []tcomp
	res    []tres
	prcs   []tprc
	cbs    []cblk
	tt     []ttNode
	segs   []segment
	chunks []chunk
	precs  []precinct
	order  []int32
	body   []byte
	bpos   int
	hdr    []byte
	hpos   int
	ownHdr bool
	joined []byte
	jobs   []job
	bufs   [][]int32
	done   bool // the packet data ran out
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func ceilDivS(a, b int64) int64 { return -floorDiv(-a, b) }

// setup lays out tile i: the geometry of B.5–B.7 for each component.
func (d *decoder) setup(i int) error {
	ts := &d.ts
	td := &d.tiles[i]
	tp := td.params
	p, q := int64(i%d.ntx), int64(i/d.ntx)
	tx0 := max(d.tx0+p*d.tw, d.x0)
	ty0 := max(d.ty0+q*d.th, d.y0)
	tx1 := min(d.tx0+(p+1)*d.tw, d.x1)
	ty1 := min(d.ty0+(q+1)*d.th, d.y1)
	ts.comps = ts.comps[:0]
	ts.res = ts.res[:0]
	ts.prcs = ts.prcs[:0]
	ts.cbs = ts.cbs[:0]
	ts.tt = ts.tt[:0]
	ts.segs = ts.segs[:0]
	ts.chunks = ts.chunks[:0]
	ts.precs = ts.precs[:0]
	ts.done = false
	for c := range d.comps {
		sc := &d.comps[c]
		cp := &tp.comps[c]
		tc := tcomp{
			x0: ceilDiv(tx0, sc.dx), y0: ceilDiv(ty0, sc.dy),
			x1: ceilDiv(tx1, sc.dx), y1: ceilDiv(ty1, sc.dy),
			cp: cp, res0: len(ts.res),
		}
		if d.opt.Reduce > cp.nl {
			// OpenJPEG cannot drop more resolutions than a component has
			// (opj_j2k_read_SPCod_SPCoc).
			return errFormat
		}
		tc.top = cp.nl - d.opt.Reduce
		ts.comps = append(ts.comps, tc)
		for r := 0; r <= cp.nl; r++ {
			if err := d.setupRes(c, r, tx0, ty0); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *decoder) setupRes(c, r int, tx0, ty0 int64) error {
	ts := &d.ts
	tc := &ts.comps[c]
	cp := tc.cp
	sc := &d.comps[c]
	s := uint(cp.nl - r)
	var rs tres
	rs.x0, rs.y0 = ceilDiv(tc.x0, 1<<s), ceilDiv(tc.y0, 1<<s)
	rs.x1, rs.y1 = ceilDiv(tc.x1, 1<<s), ceilDiv(tc.y1, 1<<s)
	rs.ppx, rs.ppy = int(cp.pp[r]&0xf), int(cp.pp[r]>>4)
	if rs.x1 > rs.x0 && rs.y1 > rs.y0 {
		rs.pw = ceilDiv(rs.x1, 1<<rs.ppx) - floorDiv(rs.x0, 1<<rs.ppx)
		rs.ph = ceilDiv(rs.y1, 1<<rs.ppy) - floorDiv(rs.y0, 1<<rs.ppy)
	}
	if len(ts.precs)+int(rs.pw*rs.ph) > maxPrcs {
		return errLimit
	}
	rs.nb = 3
	if r == 0 {
		rs.nb = 1
	}
	for b := range rs.nb {
		bd := &rs.bands[b]
		var bi int
		if r == 0 {
			bd.x0, bd.y0, bd.x1, bd.y1 = rs.x0, rs.y0, rs.x1, rs.y1
			bd.cbw, bd.cbh = min(cp.xcb, rs.ppx), min(cp.ycb, rs.ppy)
		} else {
			bd.orient = b + 1
			nb := uint(cp.nl - r + 1)
			xo, yo := int64(bd.orient&1), int64(bd.orient>>1)
			bd.x0 = ceilDivS(tc.x0-xo<<(nb-1), 1<<nb)
			bd.y0 = ceilDivS(tc.y0-yo<<(nb-1), 1<<nb)
			bd.x1 = ceilDivS(tc.x1-xo<<(nb-1), 1<<nb)
			bd.y1 = ceilDivS(tc.y1-yo<<(nb-1), 1<<nb)
			bd.cbw, bd.cbh = min(cp.xcb, rs.ppx-1), min(cp.ycb, rs.ppy-1)
			bi = 3*(r-1) + bd.orient
		}
		// Quantization (E.1): derived exponents come from the LL one.
		v := cp.steps[bi]
		if cp.qsty == 1 {
			v = cp.steps[0]
			e := int(v>>11) - max(r-1, 0)
			v = uint16(max(e, 0))<<11 | v&0x7ff
		}
		e, mu := int(v>>11), int(v&0x7ff)
		bd.mb = cp.guard + e - 1
		gain := [4]int{0, 1, 1, 2}[bd.orient]
		if !cp.rev {
			gain = 0 // see highScale97
		}
		bd.step = float32(math.Ldexp(1+float64(mu)/2048, sc.prec+gain-e))
	}
	ts.res = append(ts.res, rs)
	rp := &ts.res[len(ts.res)-1]
	rp.prc0 = len(ts.prcs)
	rp.prec0 = len(ts.precs)
	for py := int64(0); py < rs.ph; py++ {
		for px := int64(0); px < rs.pw; px++ {
			prx := (floorDiv(rs.x0, 1<<rs.ppx) + px) << rs.ppx
			pry := (floorDiv(rs.y0, 1<<rs.ppy) + py) << rs.ppy
			for b := range rs.nb {
				if err := ts.addPrc(&rs.bands[b], r, prx, pry, rs.ppx, rs.ppy); err != nil {
					return err
				}
			}
			ts.precs = append(ts.precs, precinct{
				comp: int32(c), res: int32(r), idx: int32(py*rs.pw + px),
				x: max(tx0, prx<<s*sc.dx), y: max(ty0, pry<<s*sc.dy),
			})
		}
	}
	return nil
}

// addPrc adds the code-blocks of band bd inside the precinct at (prx, pry)
// of its resolution.
func (ts *tileState) addPrc(bd *tband, r int, prx, pry int64, ppx, ppy int) error {
	x0, y0, sw, sh := prx, pry, int64(1)<<ppx, int64(1)<<ppy
	if r > 0 {
		x0, y0, sw, sh = prx>>1, pry>>1, sw>>1, sh>>1
	}
	bx0, by0 := max(x0, bd.x0), max(y0, bd.y0)
	bx1, by1 := min(x0+sw, bd.x1), min(y0+sh, bd.y1)
	pr := tprc{cb0: int32(len(ts.cbs))}
	if bx1 > bx0 && by1 > by0 {
		cx0, cy0 := bx0>>bd.cbw, by0>>bd.cbh
		cx1, cy1 := ceilDiv(bx1, 1<<bd.cbw), ceilDiv(by1, 1<<bd.cbh)
		pr.nw, pr.nh = int32(cx1-cx0), int32(cy1-cy0)
		n := int(pr.nw) * int(pr.nh)
		if len(ts.cbs)+n > maxCblks {
			return errLimit
		}
		for cy := cy0; cy < cy1; cy++ {
			for cx := cx0; cx < cx1; cx++ {
				ts.cbs = append(ts.cbs, cblk{
					x0: int32(max(cx<<bd.cbw, bd.x0) - bd.x0), y0: int32(max(cy<<bd.cbh, bd.y0) - bd.y0),
					x1: int32(min((cx+1)<<bd.cbw, bd.x1) - bd.x0), y1: int32(min((cy+1)<<bd.cbh, bd.y1) - bd.y0),
					seg0: -1, segL: -1, ch0: -1, chL: -1,
				})
			}
		}
		pr.incl = ts.newTree(pr.nw, pr.nh)
		pr.zbp = ts.newTree(pr.nw, pr.nh)
	}
	ts.prcs = append(ts.prcs, pr)
	return nil
}

func (ts *tileState) newTree(w, h int32) int32 {
	off := int32(len(ts.tt))
	for {
		for range w * h {
			ts.tt = append(ts.tt, ttNode{val: math.MaxInt32})
		}
		if w == 1 && h == 1 {
			break
		}
		w, h = (w+1)/2, (h+1)/2
	}
	return off
}

type bitReader struct {
	b   []byte
	pos int
	buf uint32
	ct  int
}

// bit reads a header bit; a byte after 0xFF carries 7 (B.10.1).
func (r *bitReader) bit() int {
	if r.ct == 0 {
		r.ct = 8
		if r.buf == 0xff {
			r.ct = 7
		}
		r.buf = 0
		if r.pos < len(r.b) {
			r.buf = uint32(r.b[r.pos])
		}
		r.pos++
	}
	r.ct--
	return int(r.buf>>r.ct) & 1
}

func (r *bitReader) bits(n int) int {
	v := 0
	for range n {
		v = v<<1 | r.bit()
	}
	return v
}

func (r *bitReader) align() {
	if r.buf == 0xff && r.ct >= 0 {
		r.pos++
	}
	r.ct = 0
	r.buf = 0
}

// treeDecode decodes whether leaf (x, y) of a tag tree is below thresh
// (B.10.2).
func (ts *tileState) treeDecode(br *bitReader, off, w, h, x, y, thresh int32) bool {
	var path [20]int32
	n := 0
	for {
		path[n] = off + y*w + x
		n++
		if w == 1 && h == 1 || n == len(path) {
			break
		}
		off += w * h
		w, h, x, y = (w+1)/2, (h+1)/2, x/2, y/2
	}
	low := int32(0)
	for i := n - 1; i >= 0; i-- {
		nd := &ts.tt[path[i]]
		if low > nd.low {
			nd.low = low
		} else {
			low = nd.low
		}
		for low < thresh && low < nd.val {
			if br.bit() != 0 {
				nd.val = low
			} else {
				low++
			}
		}
		nd.low = low
	}
	return ts.tt[path[0]].val < thresh
}

// segMax is how many passes the codeword segment starting at pass n can
// hold (D.4.1, Table D.9).
func segMax(n int32, cbsty uint8) int32 {
	switch {
	case cbsty&cbTermAll != 0:
		return 1
	case cbsty&cbBypass != 0:
		if n < 10 {
			return 10 - n
		}
		if n%3 == 1 {
			return 2
		}
		return 1
	}
	return math.MaxInt32
}

type contrib struct {
	cb  int32
	len int32
}

// packet reads the packet of layer l of precinct pr (B.9, B.10).
func (d *decoder) packet(pr *precinct, l int, tp *tileParams, list []contrib) ([]contrib, error) {
	ts := &d.ts
	if tp.sop && ts.bpos+6 <= len(ts.body) && ts.body[ts.bpos] == 0xff && ts.body[ts.bpos+1] == 0x91 {
		ts.bpos += 6
	}
	br := bitReader{b: ts.body, pos: ts.bpos}
	if ts.ownHdr {
		br = bitReader{b: ts.hdr, pos: ts.hpos}
	}
	if br.pos >= len(br.b) {
		ts.done = true
		return list, nil
	}
	tc := &ts.comps[pr.comp]
	rs := &ts.res[tc.res0+int(pr.res)]
	cbsty := tc.cp.cbsty
	list = list[:0]
	if br.bit() != 0 {
		for b := range rs.nb {
			pc := &ts.prcs[rs.prc0+int(pr.idx)*rs.nb+b]
			for j := range pc.nh {
				for i := range pc.nw {
					cb := &ts.cbs[pc.cb0+j*pc.nw+i]
					var in bool
					if cb.included {
						in = br.bit() != 0
					} else {
						in = ts.treeDecode(&br, pc.incl, pc.nw, pc.nh, i, j, int32(l+1))
					}
					if !in {
						continue
					}
					if !cb.included {
						t := int32(1)
						for !ts.treeDecode(&br, pc.zbp, pc.nw, pc.nh, i, j, t) {
							t++
							if t > 64 || br.pos > len(br.b) {
								return nil, errFormat
							}
						}
						cb.zbp = ts.tt[pc.zbp+j*pc.nw+i].val
						cb.included = true
						cb.lblock = 3
					}
					// Number of passes (Table B.4).
					np := int32(1)
					if br.bit() != 0 {
						np = 2
						if br.bit() != 0 {
							np = 3 + int32(br.bits(2))
							if np == 6 {
								np = 6 + int32(br.bits(5))
								if np == 37 {
									np = 37 + int32(br.bits(7))
								}
							}
						}
					}
					if cb.npasses+np > maxPasses {
						return nil, errFormat
					}
					for br.bit() != 0 {
						cb.lblock++
						if cb.lblock > 32 {
							return nil, errFormat
						}
					}
					total := int32(0)
					for np > 0 {
						var s *segment
						if cb.segL >= 0 && ts.segs[cb.segL].passes < ts.segs[cb.segL].max {
							s = &ts.segs[cb.segL]
						} else {
							ts.segs = append(ts.segs, segment{max: segMax(cb.npasses, cbsty), next: -1})
							k := int32(len(ts.segs) - 1)
							if cb.segL >= 0 {
								ts.segs[cb.segL].next = k
							} else {
								cb.seg0 = k
							}
							cb.segL = k
							s = &ts.segs[k]
						}
						k := min(np, s.max-s.passes)
						n := br.bits(int(cb.lblock) + bits.Len32(uint32(k)) - 1)
						if n > math.MaxInt32-int(total) || int(s.len)+n > math.MaxInt32 {
							return nil, errFormat
						}
						s.passes += k
						s.len += int32(n)
						total += int32(n)
						cb.npasses += k
						np -= k
					}
					list = append(list, contrib{pc.cb0 + j*pc.nw + i, total})
				}
			}
		}
	}
	br.align()
	if br.pos > len(br.b) {
		return nil, errFormat
	}
	if tp.eph && br.pos+2 <= len(br.b) && br.b[br.pos] == 0xff && br.b[br.pos+1] == 0x92 {
		br.pos += 2
	}
	if ts.ownHdr {
		ts.hpos = br.pos
	} else {
		ts.bpos = br.pos
	}
	for _, c := range list {
		if int(c.len) > len(ts.body)-ts.bpos {
			// OpenJPEG in strict mode fails on a code-block longer than
			// its tile's data (opj_t2_read_packet_data).
			return nil, errFormat
		}
		cb := &ts.cbs[c.cb]
		if c.len == 0 {
			continue
		}
		ts.chunks = append(ts.chunks, chunk{off: int32(ts.bpos), n: c.len, next: -1})
		k := int32(len(ts.chunks) - 1)
		if cb.chL >= 0 {
			ts.chunks[cb.chL].next = k
		} else {
			cb.ch0 = k
		}
		cb.chL = k
		ts.bpos += int(c.len)
	}
	return list, nil
}

// packets reads the tile's packets in its progression orders: those of
// its POC entries, then the COD's for the rest (B.12).
func (d *decoder) packets(tp *tileParams) error {
	ts := &d.ts
	maxRes := 0
	for _, tc := range ts.comps {
		maxRes = max(maxRes, tc.cp.nl+1)
	}
	budget := 1 << 26
	var list []contrib
	// one decodes the packets of precinct k up to layer le.
	one := func(k int32, le int) error {
		pr := &ts.precs[k]
		for int(pr.layers) < le {
			var err error
			list, err = d.packet(pr, int(pr.layers), tp, list)
			if err != nil || ts.done {
				return err
			}
			pr.layers++
		}
		return nil
	}
	run := func(q poc) error {
		le := min(q.le, tp.layers)
		re := min(q.re, maxRes)
		ce := min(q.ce, len(ts.comps))
		if q.rs >= re || q.cs >= ce || le <= 0 {
			return nil
		}
		if q.prog <= 1 {
			// LRCP and RLCP.
			nl, nr := le, re-q.rs
			for a := range nl * nr {
				l, r := a/nr, q.rs+a%nr
				if q.prog == 1 {
					r, l = q.rs+a/nl, a%nl
				}
				for c := q.cs; c < ce; c++ {
					tc := &ts.comps[c]
					if r > tc.cp.nl {
						continue
					}
					rs := &ts.res[tc.res0+r]
					n := int(rs.pw * rs.ph)
					if budget -= n + 1; budget < 0 {
						return errLimit
					}
					for p := range n {
						k := int32(rs.prec0 + p)
						if int(ts.precs[k].layers) != l {
							continue
						}
						if err := one(k, l+1); err != nil || ts.done {
							return err
						}
					}
				}
			}
			return nil
		}
		ts.order = ts.order[:0]
		for c := q.cs; c < ce; c++ {
			tc := &ts.comps[c]
			for r := q.rs; r < re && r <= tc.cp.nl; r++ {
				rs := &ts.res[tc.res0+r]
				for p := range int(rs.pw * rs.ph) {
					ts.order = append(ts.order, int32(rs.prec0+p))
				}
			}
		}
		pk := ts.precs
		sort.Slice(ts.order, func(i, j int) bool {
			a, b := &pk[ts.order[i]], &pk[ts.order[j]]
			switch q.prog {
			case 2: // RPCL
				if a.res != b.res {
					return a.res < b.res
				}
			case 4: // CPRL
				if a.comp != b.comp {
					return a.comp < b.comp
				}
			}
			if a.y != b.y {
				return a.y < b.y
			}
			if a.x != b.x {
				return a.x < b.x
			}
			if a.comp != b.comp {
				return a.comp < b.comp
			}
			return a.res < b.res
		})
		for _, k := range ts.order {
			if err := one(k, le); err != nil || ts.done {
				return err
			}
		}
		return nil
	}
	for _, q := range tp.pocs {
		if err := run(q); err != nil || ts.done {
			return err
		}
	}
	return run(poc{rs: 0, re: maxRes, cs: 0, ce: len(ts.comps), le: tp.layers, prog: tp.prog})
}
