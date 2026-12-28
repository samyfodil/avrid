package h264

import "math/bits"

// cavlcBlock reads a residual_block_cavlc (7.3.5.3.2, 9.2) of up to
// maxCoeff coefficients whose coeff_token table nC selects (-1 and -2 for
// chroma DC), into lv in reverse scan order: lv[i] is the level at scan
// position pos[i]. It gives the number of coefficients, or -1 for data that
// is no code.
func cavlcBlock(r *bitReader, nC, maxCoeff int, lv *[16]int32, pos *[16]uint8) int {
	var tok int
	switch {
	case nC == -1:
		tok = chromaDCTokenVLC.read(r)
	case nC == -2:
		tok = chroma422DCVLC.read(r)
	case nC < 2:
		tok = coeffTokenVLC[0].read(r)
	case nC < 4:
		tok = coeffTokenVLC[1].read(r)
	case nC < 8:
		tok = coeffTokenVLC[2].read(r)
	default:
		tok = coeffTokenVLC[3].read(r)
	}
	if tok < 0 {
		return -1
	}
	total, t1 := tok>>2, tok&3
	if total == 0 {
		return 0
	}
	if total > maxCoeff {
		return -1
	}
	for i := range t1 {
		lv[i] = 1 - 2*int32(r.u1())
	}
	suffixLen := 0
	if total > 10 && t1 < 3 {
		suffixLen = 1
	}
	for i := t1; i < total; i++ {
		v := r.peek32()
		prefix := bits.LeadingZeros32(v)
		if prefix > 28 {
			return -1
		}
		r.pos = min(r.pos+prefix+1, r.lim)
		size := suffixLen
		switch {
		case prefix == 14 && suffixLen == 0:
			size = 4
		case prefix >= 15:
			size = prefix - 3
		}
		code := min(15, prefix) << suffixLen
		if size > 0 {
			code += int(r.u(size))
		}
		if prefix >= 15 && suffixLen == 0 {
			code += 15
		}
		if prefix >= 16 {
			code += 1<<(prefix-3) - 4096
		}
		if i == t1 && t1 < 3 {
			code += 2
		}
		var l int32
		if code&1 == 0 {
			l = int32((code + 2) >> 1)
		} else {
			l = int32((-code - 1) >> 1)
		}
		lv[i] = l
		if suffixLen == 0 {
			suffixLen = 1
		}
		if (l > 3<<(suffixLen-1) || l < -(3<<(suffixLen-1))) && suffixLen < 6 {
			suffixLen++
		}
	}
	zeros := 0
	if total < maxCoeff {
		switch {
		case nC == -1:
			zeros = chromaDCTZVLC[total-1].read(r)
		case nC == -2:
			zeros = chroma422TZVLC[total-1].read(r)
		default:
			zeros = totalZerosVLC[total-1].read(r)
		}
		if zeros < 0 || zeros > maxCoeff-total {
			return -1
		}
	}
	p := zeros + total - 1
	pos[0] = uint8(p)
	i := 1
	for ; i < total && zeros > 0; i++ {
		run := runVLC[min(zeros, 7)-1].read(r)
		if run < 0 {
			return -1
		}
		zeros -= run
		p -= 1 + run
		if p < 0 {
			return -1
		}
		pos[i] = uint8(p)
	}
	for ; i < total; i++ {
		p--
		if p < 0 {
			return -1
		}
		pos[i] = uint8(p)
	}
	if zeros < 0 {
		return -1
	}
	return total
}

// predNZ is nC for a luma or 4:4:4 chroma block (9.2.1): the rounded mean
// of the coefficient counts of the blocks left and above, those available.
func (s *slice) predNZ(p, idx int) int {
	a, b := s.nzCache[p][idx-1], s.nzCache[p][idx-8]
	switch {
	case a != nzNA && b != nzNA:
		return (int(a) + int(b) + 1) >> 1
	case a != nzNA:
		return int(a)
	case b != nzNA:
		return int(b)
	}
	return 0
}

// nzNA marks a neighbouring block that is not available in nzCache.
const nzNA = 0x40

// decodeMBCavlc reads a macroblock_layer, or a skipped macroblock, of a
// CAVLC slice, as FFmpeg's ff_h264_decode_mb_cavlc does.
func (d *Decoder) decodeMBCavlc(r *bitReader) bool {
	s := &d.s
	sh := &s.sh
	s.typ, s.cbp, s.cbpHi = 0, 0, 0
	if sh.nos != sliceI {
		if s.skipRun == -1 {
			n := r.ue()
			if int(n) > d.mbW*d.mbH {
				return false
			}
			s.skipRun = int(n)
		}
		if s.skipRun > 0 {
			s.skipRun--
			if s.mbaff && s.mbY&1 == 0 && s.skipRun == 0 {
				s.mbField = r.flag()
			}
			d.decodeSkip()
			return true
		}
		s.skipRun = -1
	}
	if s.mbaff && s.mbY&1 == 0 {
		s.mbField = r.flag()
	}
	d.fillNeighbours()
	t := int(r.ue())
	var typ uint32
	partCount := 0
	switch sh.nos {
	case sliceB:
		if t < 23 {
			typ, partCount = bMbTypes[t].typ, bMbTypes[t].parts
			goto decodeType
		}
		t -= 23
	case sliceP:
		if t < 5 {
			typ, partCount = pMbTypes[t].typ, pMbTypes[t].parts
			goto decodeType
		}
		t -= 5
	}
	if sh.typ == sliceSI && t > 0 {
		t--
	}
	if t > 25 {
		return false
	}
	typ = d.intraType(t)
decodeType:
	if s.mbField {
		typ |= mbInterlaced
	}
	s.typ = typ
	if typ&mbIntraPCM != 0 {
		return d.decodePCM(r)
	}
	return d.mbBody(r, typ, partCount, false)
}

// intraType sets up an intra macroblock of I slice type t (Table 7-11).
func (d *Decoder) intraType(t int) uint32 {
	s := &d.s
	switch {
	case t == 0:
		return mbIntra4x4
	case t == 25:
		return mbIntraPCM
	}
	t--
	s.i16 = t % 4
	s.cbp = (t / 4 % 3) << 4
	if t >= 12 {
		s.cbp |= 15
	}
	return mbIntra16x16
}

// decodePCM reads the samples of an I_PCM macroblock.
func (d *Decoder) decodePCM(r *bitReader) bool {
	s := &d.s
	r.pos = (r.pos + 7) &^ 7
	n := 256
	switch d.chroma {
	case 1:
		n += 128
	case 2:
		n += 256
	case 3:
		n += 512
	}
	if r.left() < n*d.bitDepth {
		return false
	}
	d.pcm(r)
	for p := range 3 {
		for i := range s.nzCache[p] {
			s.nzCache[p][i] = 16
		}
	}
	s.cbp = 0x1ef
	s.chromaPred = 0
	d.writeBackPCM()
	return true
}

// mbBody reads the rest of a macroblock_layer after mb_type, for CAVLC
// and CABAC, and reconstructs the macroblock.
func (d *Decoder) mbBody(r *bitReader, typ uint32, partCount int, cabac bool) bool {
	s := &d.s
	pps := d.pps
	s.transform8 = false
	if typ&mbIntra != 0 {
		if typ&mbIntra4x4 != 0 {
			if pps.transform8x8 && d.flag8x8(r, cabac) {
				typ |= mb8x8DCT
				s.transform8 = true
			}
			if !d.readIntraModes(r, cabac, s.transform8) {
				return false
			}
		} else if !d.checkI16() {
			return false
		}
		if d.chroma == 1 || d.chroma == 2 {
			m := d.readChromaPred(r, cabac)
			if m < 0 || !d.checkChromaPred(m) {
				return false
			}
		}
	} else if partCount == 4 {
		s.chromaPred = 0
		if !d.readSubMB(r, typ, cabac) {
			return false
		}
	} else {
		s.chromaPred = 0
		if !d.readPartitions(r, typ, partCount, cabac) {
			return false
		}
		if typ&mbDirect2 != 0 {
			typ = s.directType
		}
	}
	if typ&mbIntra16x16 == 0 {
		cbp := d.readCBP(r, typ, cabac)
		if cbp < 0 {
			return false
		}
		s.cbp = cbp
		if typ&mbIntra == 0 && pps.transform8x8 && cbp&15 != 0 && d.dct8Allowed(typ) && d.flag8x8(r, cabac) {
			typ |= mb8x8DCT
			s.transform8 = true
		}
	} else if d.chroma == 0 && s.cbp > 15 {
		return false
	}
	if cabac && d.chroma == 3 && typ&mb8x8DCT != 0 {
		d.cabac444NZ(typ)
	}
	s.typ = typ
	if s.cbp != 0 || typ&mbIntra16x16 != 0 {
		dq := d.readQPDelta(r, cabac)
		if !d.applyQPDelta(dq) {
			return false
		}
		if !d.readResidual(r, cabac) {
			return false
		}
	} else {
		s.lastDQ = 0
		d.clearNZ()
	}
	d.reconstruct()
	d.writeBack()
	return true
}

// dct8Allowed is whether an inter macroblock may use the 8×8 transform:
// not one with partitions smaller than 8×8, nor a direct one without
// direct_8x8_inference (7.3.5).
func (d *Decoder) dct8Allowed(typ uint32) bool {
	if typ&mb8x8 == 0 {
		return typ&mbDirect2 == 0 || d.sps.direct8x8
	}
	return d.noSub8x8(typ)
}

func (d *Decoder) noSub8x8(typ uint32) bool {
	s := &d.s
	for i := range 4 {
		st := s.sub[i]
		if st&mbDirect2 != 0 {
			if !d.sps.direct8x8 {
				return false
			}
		} else if st&mb16x16 == 0 {
			return false
		}
	}
	return true
}

func (d *Decoder) applyQPDelta(dq int) bool {
	s := &d.s
	maxQP := 51 + 6*(d.bitDepth-8)
	if dq == noQPDelta {
		return false
	}
	s.qp += dq
	if s.qp < 0 || s.qp > maxQP {
		if s.qp < 0 {
			s.qp += maxQP + 1
		} else {
			s.qp -= maxQP + 1
		}
		if s.qp < 0 || s.qp > maxQP {
			return false
		}
	}
	s.lastDQ = dq
	d.setChromaQP()
	return true
}

const noQPDelta = 1 << 20

func (d *Decoder) setChromaQP() {
	s := &d.s
	for c := range 2 {
		s.qpc[c] = d.chromaQP(c, s.qp)
	}
}

// chromaQP is QP'c of component c for QP'Y qp (8.5.8), as FFmpeg's
// chroma_qp_table gives it.
func (d *Decoder) chromaQP(c, qp int) int {
	bd := 6 * (d.bitDepth - 8)
	q := min(max(qp+d.pps.chromaOffset[c], 0), 51+bd)
	qpi := q - bd
	if qpi < 0 {
		return q
	}
	return int(chromaQPTable[qpi]) + bd
}

func (d *Decoder) flag8x8(r *bitReader, cabac bool) bool {
	if cabac {
		return d.cabacTransform8x8()
	}
	return r.flag()
}

func (d *Decoder) readQPDelta(r *bitReader, cabac bool) int {
	if cabac {
		return d.cabacQPDelta()
	}
	v := r.se()
	bd := 6 * (d.bitDepth - 8)
	if v < -int32(26+bd/2) || v > int32(25+bd/2) {
		return noQPDelta
	}
	return int(v)
}

// readIntraModes reads prev_intra4x4_pred_mode and rem_intra4x4_pred_mode
// (or the 8×8 ones) and derives each block's mode (8.3.1.1, 8.3.2.1).
func (d *Decoder) readIntraModes(r *bitReader, cabac, eight bool) bool {
	s := &d.s
	if eight {
		for i := range 4 {
			idx := int(scan8[4*i])
			pred := min(s.i4Cache[idx-1], s.i4Cache[idx-8])
			if pred < 0 {
				pred = 2
			}
			mode := d.readPredMode(r, cabac, pred)
			s.i4Cache[idx] = mode
			s.i4Cache[idx+1] = mode
			s.i4Cache[idx+8] = mode
			s.i4Cache[idx+9] = mode
		}
	} else {
		for i := range 16 {
			idx := int(scan8[i])
			pred := min(s.i4Cache[idx-1], s.i4Cache[idx-8])
			if pred < 0 {
				pred = 2
			}
			s.i4Cache[idx] = d.readPredMode(r, cabac, pred)
		}
	}
	return d.checkI4()
}

func (d *Decoder) readPredMode(r *bitReader, cabac bool, pred int8) int8 {
	var rem int
	if cabac {
		rem = d.cabacPredMode()
	} else if r.flag() {
		rem = -1
	} else {
		rem = int(r.u(3))
	}
	if rem < 0 {
		return pred
	}
	if int8(rem) >= pred {
		rem++
	}
	return int8(rem)
}

func (d *Decoder) readChromaPred(r *bitReader, cabac bool) int {
	if cabac {
		return d.cabacChromaPred()
	}
	v := r.ue()
	if v > 3 {
		return -1
	}
	return int(v)
}

// readPartitions reads the ref_idx and mvd of a 16×16, 16×8 or 8×16
// macroblock and predicts its motion vectors.
func (d *Decoder) readPartitions(r *bitReader, typ uint32, parts int, cabac bool) bool {
	s := &d.s
	sh := &s.sh
	if typ&mbDirect2 != 0 {
		d.predDirect(typ)
		for l := range 2 {
			s.fillMVD(l, c8(0, 0), 4, 4, [2]uint8{})
		}
		return true
	}
	var refs [2][2]int
	for l := range sh.listCount {
		n := sh.refCount[l]
		if s.mbaff && s.mbField {
			n <<= 1
		}
		for i := range parts {
			idx, w, h := partGeom(typ, i)
			if !usesList(typ, i, l) {
				refs[l][i] = refUnused
				s.fillRef(l, idx, w, h, refUnused)
				continue
			}
			v := d.readRefIdx(r, cabac, l, idx, n)
			if v < 0 {
				return false
			}
			refs[l][i] = v
			s.fillRef(l, idx, w, h, v)
		}
	}
	for l := range sh.listCount {
		for i := range parts {
			idx, w, h := partGeom(typ, i)
			ref := refs[l][i]
			if ref == refUnused {
				s.fillRef(l, idx, w, h, refUnused)
				s.fillMV(l, idx, w, h, mvec{})
				s.fillMVD(l, idx, w, h, [2]uint8{})
				continue
			}
			s.fillRef(l, idx, w, h, ref)
			px, py := s.predPartMV(typ, i, l, ref)
			dx, dy, ok := d.readMVD(r, cabac, l, idx)
			if !ok {
				return false
			}
			s.fillMVD(l, idx, w, h, [2]uint8{clipMVD(dx), clipMVD(dy)})
			s.fillMV(l, idx, w, h, mvec{int16(px + dx), int16(py + dy)})
		}
	}
	return true
}

func clipMVD(v int) uint8 {
	if v < 0 {
		v = -v
	}
	return uint8(min(v, 70))
}

// partGeom gives the first block, width and height in blocks of
// partition i of a 16×16, 16×8 or 8×16 macroblock.
func partGeom(typ uint32, i int) (idx, w, h int) {
	switch {
	case typ&mb16x8 != 0:
		return c8(0, 2*i), 4, 2
	case typ&mb8x16 != 0:
		return c8(2*i, 0), 2, 4
	}
	return c8(0, 0), 4, 4
}

// readSubMB reads the sub_mb_pred of a P_8x8 or B_8x8 macroblock and
// predicts its motion vectors.
func (d *Decoder) readSubMB(r *bitReader, typ uint32, cabac bool) bool {
	s := &d.s
	sh := &s.sh
	for i := range 4 {
		v := d.readSubType(r, cabac)
		if sh.nos == sliceB {
			if v < 0 || v > 12 {
				return false
			}
			s.sub[i], s.subParts[i] = bSubTypes[v].typ, bSubTypes[v].parts
		} else {
			if v < 0 || v > 3 {
				return false
			}
			s.sub[i], s.subParts[i] = pSubTypes[v].typ, pSubTypes[v].parts
		}
	}
	direct := false
	for i := range 4 {
		var v uint8
		if s.sub[i]&mbDirect2 != 0 {
			direct = true
			v = 1
		}
		b := int(scan8[4*i])
		s.dirCache[b], s.dirCache[b+1], s.dirCache[b+8], s.dirCache[b+9] = v, v, v, v
	}
	if direct {
		d.predDirect(typ)
		for l := range 2 {
			s.refCache[l][scan8[4]], s.refCache[l][scan8[12]] = refNA, refNA
		}
	}
	var refs [2][4]int
	for l := range sh.listCount {
		n := sh.refCount[l]
		if s.mbaff && s.mbField {
			n <<= 1
		}
		if typ&mbRef0 != 0 {
			n = 1
		}
		for i := range 4 {
			if s.sub[i]&mbDirect2 != 0 {
				continue
			}
			if !usesList(s.sub[i], 0, l) {
				refs[l][i] = refUnused
				b := int(scan8[4*i])
				s.refCache[l][b+1], s.refCache[l][b+8], s.refCache[l][b+9] = refUnused, refUnused, refUnused
				continue
			}
			b := int(scan8[4*i])
			v := d.readRefIdx(r, cabac, l, b, n)
			if v < 0 {
				return false
			}
			refs[l][i] = v
			s.refCache[l][b+1], s.refCache[l][b+8], s.refCache[l][b+9] = int8(v), int8(v), int8(v)
		}
	}
	for l := range sh.listCount {
		for i := range 4 {
			b := int(scan8[4*i])
			if s.sub[i]&mbDirect2 != 0 {
				s.refCache[l][b] = s.refCache[l][b+1]
				s.fillMVD(l, b, 2, 2, [2]uint8{})
				continue
			}
			ref := refs[l][i]
			s.fillRef(l, b, 2, 2, ref)
			if ref == refUnused {
				s.fillMV(l, b, 2, 2, mvec{})
				s.fillMVD(l, b, 2, 2, [2]uint8{})
				continue
			}
			st := s.sub[i]
			bw, bh := 1, 1
			if st&(mb16x16|mb16x8) != 0 {
				bw = 2
			}
			if st&(mb16x16|mb8x16) != 0 {
				bh = 2
			}
			for j := range s.subParts[i] {
				blk := 4*i + bw*j
				idx := int(scan8[blk])
				px, py := s.predMotion(idx, bw, l, ref)
				dx, dy, ok := d.readMVD(r, cabac, l, idx)
				if !ok {
					return false
				}
				s.fillMVD(l, idx, bw, bh, [2]uint8{clipMVD(dx), clipMVD(dy)})
				s.fillMV(l, idx, bw, bh, mvec{int16(px + dx), int16(py + dy)})
			}
		}
	}
	return true
}

func (d *Decoder) readSubType(r *bitReader, cabac bool) int {
	if cabac {
		return d.cabacSubType()
	}
	v := r.ue()
	if v > 12 {
		return -1
	}
	return int(v)
}

func (d *Decoder) readRefIdx(r *bitReader, cabac bool, l, idx, n int) int {
	if n == 1 {
		return 0
	}
	if cabac {
		v := d.cabacRefIdx(l, idx)
		if v >= n {
			return -1
		}
		return v
	}
	v := r.te(n - 1)
	if int(v) >= n {
		return -1
	}
	return int(v)
}

func (d *Decoder) readMVD(r *bitReader, cabac bool, l, idx int) (int, int, bool) {
	if cabac {
		return d.cabacMVD(l, idx)
	}
	x, y := r.se(), r.se()
	if x < -(1<<15) || x >= 1<<15 || y < -(1<<15) || y >= 1<<15 {
		return 0, 0, false
	}
	return int(x), int(y), true
}

// readCBP reads coded_block_pattern.
func (d *Decoder) readCBP(r *bitReader, typ uint32, cabac bool) int {
	if cabac {
		return d.cabacCBP()
	}
	v := r.ue()
	intra := typ&mbIntra4x4 != 0
	if d.chroma == 1 || d.chroma == 2 {
		if v > 47 {
			return -1
		}
		if intra {
			return int(golombIntraCBP[v])
		}
		return int(golombInterCBP[v])
	}
	if v > 15 {
		return -1
	}
	if intra {
		return int(golombIntraCBPGray[v])
	}
	return int(golombInterCBPGray[v])
}
