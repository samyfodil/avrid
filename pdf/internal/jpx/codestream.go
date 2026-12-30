package jpx

import (
	"encoding/binary"
	"sort"
)

// Markers (T.800 Table A.2).
const (
	mSOC = 0xff4f
	mSOT = 0xff90
	mSOD = 0xff93
	mEOC = 0xffd9
	mSIZ = 0xff51
	mCOD = 0xff52
	mCOC = 0xff53
	mRGN = 0xff5e
	mQCD = 0xff5c
	mQCC = 0xff5d
	mPOC = 0xff5f
	mPPM = 0xff60
	mPPT = 0xff61
	mSOP = 0xff91
	mEPH = 0xff92
)

const (
	maxComps   = 4096
	maxTiles   = 65535
	maxLevels  = 32
	maxPrec    = 24
	maxBands   = 3*maxLevels + 1
	maxCblks   = 1 << 20
	maxPrcs    = 1 << 20
	maxPasses  = 164
	maxBPlanes = 30
)

// Code-block styles (T.800 Table A.19).
const (
	cbBypass  = 1
	cbReset   = 2
	cbTermAll = 4
	cbVSC     = 8
	cbPTerm   = 16
	cbSegSym  = 32
)

type sizComp struct {
	prec   int
	signed bool
	dx, dy int64
}

type compParams struct {
	nl       int
	xcb, ycb int
	cbsty    uint8
	rev      bool
	pp       [maxLevels + 1]uint8 // PPx | PPy<<4
	qsty     uint8
	guard    int
	steps    [maxBands]uint16 // exponent<<11 | mantissa
	roi      int
	codFrom  uint8 // 1 COD, 2 COC: which marker set the coding style
	qcdFrom  uint8
}

type poc struct {
	rs, re int
	cs, ce int
	le     int
	prog   uint8
}

type tileParams struct {
	prog     uint8
	layers   int
	mct      uint8
	sop, eph bool
	comps    []compParams
	pocs     []poc
}

func (p *tileParams) clone() *tileParams {
	q := *p
	q.comps = append([]compParams(nil), p.comps...)
	q.pocs = append([]poc(nil), p.pocs...)
	return &q
}

type tileData struct {
	params *tileParams
	own    bool // params is the tile's own copy
	ownPOC bool
	cocSet []bool
	qccSet []bool
	bodies [][]byte
	ppt    []pptSeg
	hdr    []byte // the packet headers, from PPM or PPT
	hasHdr bool
}

type pptSeg struct {
	z    uint8
	data []byte
}

type partRef struct{ tile, part int }

type decoder struct {
	opt Options

	x0, y0, x1, y1   int64
	tw, th, tx0, ty0 int64
	ntx, nty         int
	comps            []sizComp
	main             tileParams
	tiles            []tileData
	order            []partRef
	ppm              [][]byte // by Zppm
	ppmSeen          bool
	out              []Component
	ts               tileState
	workers          []*worker
}

func be16(b []byte) int   { return int(binary.BigEndian.Uint16(b)) }
func be32(b []byte) int64 { return int64(binary.BigEndian.Uint32(b)) }

func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }

func (d *decoder) decode(cs []byte) ([]Component, error) {
	if len(cs) < 4 || be16(cs) != mSOC || be16(cs[2:]) != mSIZ {
		return nil, errFormat
	}
	pos := 2
	tilePos := -1
	for tilePos < 0 {
		if len(cs)-pos < 4 {
			return nil, errFormat
		}
		m := be16(cs[pos:])
		if m == mSOT {
			tilePos = pos
			break
		}
		if m == mEOC || m < 0xff00 {
			return nil, errFormat
		}
		l := be16(cs[pos+2:])
		if l < 2 || pos+2+l > len(cs) {
			return nil, errFormat
		}
		seg := cs[pos+4 : pos+2+l]
		var err error
		switch m {
		case mSIZ:
			err = d.readSIZ(seg)
		case mPPM:
			if len(seg) < 1 {
				return nil, errFormat
			}
			d.ppmSeen = true
			z := int(seg[0])
			for len(d.ppm) <= z {
				d.ppm = append(d.ppm, nil)
			}
			d.ppm[z] = seg[1:]
		default:
			if d.comps == nil {
				return nil, errFormat
			}
			err = d.readParam(m, seg, &d.main, nil, false)
		}
		if err != nil {
			return nil, err
		}
		pos += 2 + l
	}
	if d.comps == nil || d.main.layers == 0 {
		return nil, errFormat
	}
	for i := range d.main.comps {
		if d.main.comps[i].codFrom == 0 || d.main.comps[i].qcdFrom == 0 {
			return nil, errFormat
		}
	}
	if err := d.readTiles(cs, tilePos); err != nil {
		return nil, err
	}
	if err := d.assignPPM(); err != nil {
		return nil, err
	}
	d.out = make([]Component, len(d.comps))
	for c, sc := range d.comps {
		w := ceilDiv(ceilDiv(d.x1, sc.dx), 1<<d.opt.Reduce) - ceilDiv(ceilDiv(d.x0, sc.dx), 1<<d.opt.Reduce)
		h := ceilDiv(ceilDiv(d.y1, sc.dy), 1<<d.opt.Reduce) - ceilDiv(ceilDiv(d.y0, sc.dy), 1<<d.opt.Reduce)
		d.out[c] = Component{W: int(w), H: int(h), DX: int(sc.dx), DY: int(sc.dy), Prec: sc.prec, Signed: sc.signed}
	}
	for c := range d.out {
		d.out[c].Data = d.opt.Alloc(d.out[c].W * d.out[c].H)
	}
	for i := range d.tiles {
		if len(d.tiles[i].bodies) == 0 {
			continue
		}
		if err := d.decodeTile(i); err != nil {
			return nil, err
		}
	}
	return d.out, nil
}

func (d *decoder) readSIZ(s []byte) error {
	if d.comps != nil || len(s) < 36 {
		return errFormat
	}
	d.x1, d.y1, d.x0, d.y0 = be32(s[2:]), be32(s[6:]), be32(s[10:]), be32(s[14:])
	d.tw, d.th, d.tx0, d.ty0 = be32(s[18:]), be32(s[22:]), be32(s[26:]), be32(s[30:])
	n := be16(s[34:])
	if n < 1 || n > maxComps || len(s) < 36+3*n {
		return errFormat
	}
	if d.x1 <= d.x0 || d.y1 <= d.y0 || d.tw == 0 || d.th == 0 || d.tx0 > d.x0 || d.ty0 > d.y0 ||
		d.tx0+d.tw <= d.x0 || d.ty0+d.th <= d.y0 {
		return errFormat
	}
	ntx, nty := ceilDiv(d.x1-d.tx0, d.tw), ceilDiv(d.y1-d.ty0, d.th)
	if ntx*nty > maxTiles {
		return errLimit
	}
	d.ntx, d.nty = int(ntx), int(nty)
	d.comps = make([]sizComp, n)
	total := int64(0)
	for i := range n {
		b := s[36+3*i:]
		c := sizComp{prec: int(b[0]&0x7f) + 1, signed: b[0]&0x80 != 0, dx: int64(b[1]), dy: int64(b[2])}
		if c.dx == 0 || c.dy == 0 || c.prec > maxPrec {
			return errFormat
		}
		w := ceilDiv(d.x1, c.dx) - ceilDiv(d.x0, c.dx)
		h := ceilDiv(d.y1, c.dy) - ceilDiv(d.y0, c.dy)
		if w <= 0 || h <= 0 {
			return errFormat
		}
		total += w * h
		if total > int64(d.opt.MaxSamples) {
			return errLimit
		}
		d.comps[i] = c
	}
	d.main.comps = make([]compParams, n)
	d.tiles = make([]tileData, d.ntx*d.nty)
	return nil
}

func (d *decoder) compIndex(s []byte) (int, []byte, error) {
	if len(d.comps) < 257 {
		if len(s) < 1 {
			return 0, nil, errFormat
		}
		c := int(s[0])
		if c >= len(d.comps) {
			return 0, nil, errFormat
		}
		return c, s[1:], nil
	}
	if len(s) < 2 {
		return 0, nil, errFormat
	}
	c := be16(s)
	if c >= len(d.comps) {
		return 0, nil, errFormat
	}
	return c, s[2:], nil
}

// readSPcod reads the coding style of a component (T.800 A.6.1, A.6.2).
func readSPcod(s []byte, precincts bool, cp *compParams) error {
	if len(s) < 5 {
		return errFormat
	}
	nl := int(s[0])
	xcb, ycb := int(s[1]&0xf)+2, int(s[2]&0xf)+2
	if nl > maxLevels || xcb > 10 || ycb > 10 || xcb+ycb > 12 || s[4] > 1 {
		return errFormat
	}
	cp.nl, cp.xcb, cp.ycb, cp.cbsty, cp.rev = nl, xcb, ycb, s[3], s[4] == 1
	if precincts {
		if len(s) < 5+nl+1 {
			return errFormat
		}
		for r := 0; r <= nl; r++ {
			v := s[5+r]
			if r > 0 && (v&0xf == 0 || v>>4 == 0) {
				return errFormat
			}
			cp.pp[r] = v
		}
	} else {
		for r := range cp.pp {
			cp.pp[r] = 0xff
		}
	}
	return nil
}

// readSPqcd reads the quantization of a component (T.800 A.6.4, A.6.5).
func readSPqcd(s []byte, cp *compParams) error {
	if len(s) < 1 {
		return errFormat
	}
	cp.qsty = s[0] & 0x1f
	cp.guard = int(s[0] >> 5)
	s = s[1:]
	cp.steps = [maxBands]uint16{}
	switch cp.qsty {
	case 0:
		for i := 0; i < len(s) && i < maxBands; i++ {
			cp.steps[i] = uint16(s[i]>>3) << 11
		}
	case 1, 2:
		if len(s) < 2 {
			return errFormat
		}
		for i := 0; 2*i+1 < len(s) && i < maxBands; i++ {
			cp.steps[i] = uint16(be16(s[2*i:]))
		}
	default:
		return errFormat
	}
	return nil
}

// readParam reads a coding parameter marker segment into p: the main
// header's, or a tile's when td is not nil. Tile values override main
// values and COC/QCC override COD/QCD of the same header (T.800 A.6).
func (d *decoder) readParam(m int, s []byte, p *tileParams, td *tileData, tile bool) error {
	switch m {
	case mCOD:
		if len(s) < 5 {
			return errFormat
		}
		scod := s[0]
		p.prog, p.layers, p.mct = s[1], be16(s[2:]), s[4]
		p.sop, p.eph = scod&2 != 0, scod&4 != 0
		if p.prog > 4 || p.layers == 0 {
			return errFormat
		}
		var cp compParams
		if err := readSPcod(s[5:], scod&1 != 0, &cp); err != nil {
			return err
		}
		for c := range p.comps {
			if tile && td.cocSet[c] || !tile && p.comps[c].codFrom == 2 {
				continue
			}
			setCod(&p.comps[c], &cp, 1)
		}
	case mCOC:
		c, rest, err := d.compIndex(s)
		if err != nil || len(rest) < 1 {
			return errFormat
		}
		var cp compParams
		if err := readSPcod(rest[1:], rest[0]&1 != 0, &cp); err != nil {
			return err
		}
		setCod(&p.comps[c], &cp, 2)
		if tile {
			td.cocSet[c] = true
		}
	case mQCD:
		var cp compParams
		if err := readSPqcd(s, &cp); err != nil {
			return err
		}
		for c := range p.comps {
			if tile && td.qccSet[c] || !tile && p.comps[c].qcdFrom == 2 {
				continue
			}
			setQcd(&p.comps[c], &cp, 1)
		}
	case mQCC:
		c, rest, err := d.compIndex(s)
		if err != nil {
			return err
		}
		var cp compParams
		if err := readSPqcd(rest, &cp); err != nil {
			return err
		}
		setQcd(&p.comps[c], &cp, 2)
		if tile {
			td.qccSet[c] = true
		}
	case mRGN:
		c, rest, err := d.compIndex(s)
		if err != nil || len(rest) < 2 || rest[0] != 0 {
			return errFormat
		}
		p.comps[c].roi = int(rest[1])
	case mPOC:
		wide := len(d.comps) >= 257
		n := 7
		if wide {
			n = 9
		}
		if len(s) < n || len(s)%n != 0 {
			return errFormat
		}
		for i := 0; i+n <= len(s); i += n {
			e := s[i:]
			var q poc
			q.rs = int(e[0])
			if wide {
				q.cs, q.le, q.re, q.ce, q.prog = be16(e[1:]), be16(e[3:]), int(e[5]), be16(e[6:]), e[8]
			} else {
				q.cs, q.le, q.re, q.ce, q.prog = int(e[1]), be16(e[2:]), int(e[4]), int(e[5]), e[6]
				if q.ce == 0 {
					q.ce = 256
				}
			}
			if q.prog > 4 {
				return errFormat
			}
			p.pocs = append(p.pocs, q)
		}
	}
	return nil
}

func setCod(dst, src *compParams, from uint8) {
	dst.nl, dst.xcb, dst.ycb, dst.cbsty, dst.rev, dst.pp = src.nl, src.xcb, src.ycb, src.cbsty, src.rev, src.pp
	dst.codFrom = from
}

func setQcd(dst, src *compParams, from uint8) {
	dst.qsty, dst.guard, dst.steps = src.qsty, src.guard, src.steps
	dst.qcdFrom = from
}

// readTiles splits the codestream into tile-parts (T.800 A.4.2) and reads
// their headers.
func (d *decoder) readTiles(cs []byte, pos int) error {
	for pos+2 <= len(cs) {
		m := be16(cs[pos:])
		if m == mEOC {
			break
		}
		if m != mSOT || len(cs)-pos < 12 || be16(cs[pos+2:]) != 10 {
			return errFormat
		}
		start := pos
		isot := be16(cs[pos+4:])
		psot := be32(cs[pos+6:])
		if isot >= len(d.tiles) {
			return errFormat
		}
		end := int64(len(cs))
		if psot == 0 {
			if end-int64(start) >= 14 && be16(cs[len(cs)-2:]) == mEOC {
				end -= 2
			}
		} else {
			if psot < 14 {
				return errFormat
			}
			end = int64(start) + psot
			if end > int64(len(cs)) {
				// OpenJPEG in strict mode, as PDFium runs it, fails on a
				// tile-part longer than the stream (opj_j2k_read_sot).
				return errFormat
			}
		}
		td := &d.tiles[isot]
		first := len(td.bodies) == 0
		pos += 12
		for {
			if int64(pos)+2 > end {
				return errFormat
			}
			m := be16(cs[pos:])
			if m == mSOD {
				pos += 2
				break
			}
			if int64(pos)+4 > end || m < 0xff00 {
				return errFormat
			}
			l := be16(cs[pos+2:])
			if l < 2 || int64(pos+2+l) > end {
				return errFormat
			}
			seg := cs[pos+4 : pos+2+l]
			switch m {
			case mCOD, mCOC, mQCD, mQCC, mRGN, mPOC:
				// Only POC may change in a tile's later parts (A.4.2).
				if !first && m != mPOC {
					break
				}
				if !td.own {
					td.params = d.main.clone()
					td.own = true
					td.cocSet = make([]bool, len(d.comps))
					td.qccSet = make([]bool, len(d.comps))
				}
				if m == mPOC && !td.ownPOC {
					td.params.pocs = td.params.pocs[:0]
					td.ownPOC = true
				}
				if err := d.readParam(m, seg, td.params, td, true); err != nil {
					return err
				}
			case mPPT:
				if len(seg) < 1 || d.ppmSeen {
					return errFormat
				}
				td.ppt = append(td.ppt, pptSeg{seg[0], seg[1:]})
				td.hasHdr = true
			}
			pos += 2 + l
		}
		d.order = append(d.order, partRef{isot, len(td.bodies)})
		td.bodies = append(td.bodies, cs[pos:end])
		pos = int(end)
	}
	if len(d.order) == 0 {
		return errFormat
	}
	for i := range d.tiles {
		td := &d.tiles[i]
		if td.params == nil {
			td.params = &d.main
		}
		if td.ppt != nil {
			sort.SliceStable(td.ppt, func(a, b int) bool { return td.ppt[a].z < td.ppt[b].z })
			for _, s := range td.ppt {
				td.hdr = append(td.hdr, s.data...)
			}
		}
	}
	return nil
}

// assignPPM gives each tile its packet headers from the main header's PPM
// segments: Nppm bytes for each tile-part in codestream order (T.800
// A.7.4).
func (d *decoder) assignPPM() error {
	if !d.ppmSeen {
		return nil
	}
	var all []byte
	for _, s := range d.ppm {
		all = append(all, s...)
	}
	for _, ref := range d.order {
		if len(all) < 4 {
			return errFormat
		}
		n := be32(all)
		all = all[4:]
		if n > int64(len(all)) {
			return errFormat
		}
		td := &d.tiles[ref.tile]
		td.hdr = append(td.hdr, all[:n]...)
		td.hasHdr = true
		all = all[n:]
	}
	return nil
}
