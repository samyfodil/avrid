package vp9

// readModeInfo is vp9_read_mode_info.
func (t *tile) readModeInfo() {
	d := t.d
	if d.h.intraOnlyFrame() {
		t.readIntraFrameMode()
		return
	}
	t.readInterFrameMode()
	if t.err != nil {
		return
	}
	mi := t.mi
	mvs := d.bufs[d.cur].mvs
	r := mvRef{ref: mi.ref, mv: mi.mv}
	for y := range t.ymis {
		row := mvs[t.idx+y*d.miCols : t.idx+y*d.miCols+t.xmis]
		for x := range row {
			row[x] = r
		}
	}
}

func (t *tile) segIntra() uint8 {
	d := t.d
	s := &d.seg
	if !s.enabled {
		return 0
	}
	if !s.updateMap {
		t.copySeg()
		return 0
	}
	id := uint8(t.b.tree(segmentTree, s.treeProbs[:]))
	t.setSeg(id)
	return id
}

func (t *tile) copySeg() {
	d := t.d
	for y := range t.ymis {
		o := t.idx + y*d.miCols
		copy(d.segMaps[0][o:o+t.xmis], d.segMaps[1][o:o+t.xmis])
	}
}

func (t *tile) setSeg(id uint8) {
	d := t.d
	for y := range t.ymis {
		row := d.segMaps[0][t.idx+y*d.miCols : t.idx+y*d.miCols+t.xmis]
		for x := range row {
			row[x] = id
		}
	}
}

// segInter is read_inter_segment_id.
func (t *tile) segInter() uint8 {
	d := t.d
	s := &d.seg
	if !s.enabled {
		return 0
	}
	pred := uint8(255)
	for y := range t.ymis {
		for _, v := range d.segMaps[1][t.idx+y*d.miCols : t.idx+y*d.miCols+t.xmis] {
			pred = min(pred, v)
		}
	}
	if !s.updateMap {
		t.copySeg()
		return pred
	}
	var id uint8
	if s.temporal {
		ctx := 0
		if t.above != nil && t.above.segPred {
			ctx++
		}
		if t.leftMi != nil && t.leftMi.segPred {
			ctx++
		}
		t.mi.segPred = t.b.bit(s.predProbs[ctx])
		if t.mi.segPred {
			id = pred
		} else {
			id = uint8(t.b.tree(segmentTree, s.treeProbs[:]))
		}
	} else {
		id = uint8(t.b.tree(segmentTree, s.treeProbs[:]))
	}
	t.setSeg(id)
	return id
}

func (t *tile) readSkip() bool {
	d := t.d
	if d.seg.active(int(t.mi.segID), segSkip) {
		return true
	}
	ctx := 0
	if t.above != nil && t.above.skip {
		ctx++
	}
	if t.leftMi != nil && t.leftMi.skip {
		ctx++
	}
	s := t.b.bitInt(d.fc.skip[ctx])
	d.counts.skip[ctx][s]++
	return s == 1
}

// readTxSize is read_tx_size.
func (t *tile) readTxSize(allowSelect bool) uint8 {
	d := t.d
	bs := t.mi.sbType
	maxTx := int(maxTxSize[bs])
	if !allowSelect || d.h.txMode != txModeSelect || bs < block8x8 {
		return uint8(min(maxTx, int(txModeMax[d.h.txMode])))
	}
	above, left := maxTx, maxTx
	if t.above != nil && !t.above.skip {
		above = int(t.above.txSize)
	}
	if t.leftMi != nil && !t.leftMi.skip {
		left = int(t.leftMi.txSize)
	}
	if t.leftMi == nil {
		left = above
	}
	if t.above == nil {
		above = left
	}
	ctx := 0
	if above+left > maxTx {
		ctx = 1
	}
	var p []uint8
	switch maxTx {
	case 1:
		p = d.fc.tx8[ctx][:]
	case 2:
		p = d.fc.tx16[ctx][:]
	default:
		p = d.fc.tx32[ctx][:]
	}
	tx := t.b.bitInt(p[0])
	if tx != 0 && maxTx >= 2 {
		tx += t.b.bitInt(p[1])
		if tx != 1 && maxTx >= 3 {
			tx += t.b.bitInt(p[2])
		}
	}
	switch maxTx {
	case 1:
		d.counts.tx8[ctx][tx]++
	case 2:
		d.counts.tx16[ctx][tx]++
	default:
		d.counts.tx32[ctx][tx]++
	}
	return uint8(tx)
}

// aboveMode and leftMode are vp9_above_block_mode and vp9_left_block_mode.
func (t *tile) aboveMode(b int) uint8 {
	if b >= 2 {
		return t.mi.bmi[b-2].mode
	}
	if t.above == nil || t.above.inter() {
		return dcPred
	}
	return t.above.yMode(b + 2)
}

func (t *tile) leftMode(b int) uint8 {
	if b&1 != 0 {
		return t.mi.bmi[b-1].mode
	}
	if t.leftMi == nil || t.leftMi.inter() {
		return dcPred
	}
	return t.leftMi.yMode(b + 1)
}

func (t *tile) kfMode(b int) uint8 {
	return uint8(t.b.tree(intraModeTree, kfYModeProbs[t.aboveMode(b)][t.leftMode(b)][:]))
}

// readIntraFrameMode is read_intra_frame_mode_info.
func (t *tile) readIntraFrameMode() {
	mi := t.mi
	mi.segID = t.segIntra()
	mi.skip = t.readSkip()
	mi.txSize = t.readTxSize(true)
	mi.ref = [2]int8{0, -1}
	switch mi.sbType {
	case block4x4:
		for i := range 4 {
			mi.bmi[i].mode = t.kfMode(i)
		}
		mi.mode = mi.bmi[3].mode
	case block4x8:
		m := t.kfMode(0)
		mi.bmi[0].mode, mi.bmi[2].mode = m, m
		m = t.kfMode(1)
		mi.bmi[1].mode, mi.bmi[3].mode, mi.mode = m, m, m
	case block8x4:
		m := t.kfMode(0)
		mi.bmi[0].mode, mi.bmi[1].mode = m, m
		m = t.kfMode(2)
		mi.bmi[2].mode, mi.bmi[3].mode, mi.mode = m, m, m
	default:
		mi.mode = t.kfMode(0)
	}
	mi.uvMode = uint8(t.b.tree(intraModeTree, kfUVModeProbs[mi.mode][:]))
}

func (t *tile) yModeInter(group int) uint8 {
	d := t.d
	m := t.b.tree(intraModeTree, d.fc.yMode[group][:])
	d.counts.yMode[group][m]++
	return uint8(m)
}

// readInterFrameMode is read_inter_frame_mode_info.
func (t *tile) readInterFrameMode() {
	d := t.d
	mi := t.mi
	mi.segID = t.segInter()
	mi.skip = t.readSkip()
	var inter bool
	if d.seg.active(int(mi.segID), segRef) {
		inter = d.seg.data[mi.segID][segRef] != 0
	} else {
		ctx := t.intraInterCtx()
		v := t.b.bitInt(d.fc.intraInter[ctx])
		d.counts.intraInter[ctx][v]++
		inter = v == 1
	}
	mi.txSize = t.readTxSize(!mi.skip || !inter)
	if inter {
		t.readInterBlock()
		return
	}
	switch mi.sbType {
	case block4x4:
		for i := range 4 {
			mi.bmi[i].mode = t.yModeInter(0)
		}
		mi.mode = mi.bmi[3].mode
	case block4x8:
		m := t.yModeInter(0)
		mi.bmi[0].mode, mi.bmi[2].mode = m, m
		m = t.yModeInter(0)
		mi.bmi[1].mode, mi.bmi[3].mode, mi.mode = m, m, m
	case block8x4:
		m := t.yModeInter(0)
		mi.bmi[0].mode, mi.bmi[1].mode = m, m
		m = t.yModeInter(0)
		mi.bmi[2].mode, mi.bmi[3].mode, mi.mode = m, m, m
	default:
		mi.mode = t.yModeInter(int(sizeGroup[mi.sbType]))
	}
	m := t.b.tree(intraModeTree, d.fc.uvMode[mi.mode][:])
	d.counts.uvMode[mi.mode][m]++
	mi.uvMode = uint8(m)
	mi.interp = 3
	mi.ref = [2]int8{0, -1}
}

func (t *tile) intraInterCtx() int {
	a, l := t.above, t.leftMi
	switch {
	case a != nil && l != nil:
		ai, li := !a.inter(), !l.inter()
		if ai && li {
			return 3
		}
		if ai || li {
			return 1
		}
		return 0
	case a != nil:
		if !a.inter() {
			return 2
		}
	case l != nil:
		if !l.inter() {
			return 2
		}
	}
	return 0
}

// refModeCtx is vp9_get_reference_mode_context.
func (t *tile) refModeCtx() int {
	h := &t.d.h
	fixed := int8(h.fixedRef)
	a, l := t.above, t.leftMi
	switch {
	case a != nil && l != nil:
		switch {
		case !a.compound() && !l.compound():
			return b2i(a.ref[0] == fixed) ^ b2i(l.ref[0] == fixed)
		case !a.compound():
			return 2 + b2i(a.ref[0] == fixed || !a.inter())
		case !l.compound():
			return 2 + b2i(l.ref[0] == fixed || !l.inter())
		}
		return 4
	case a != nil || l != nil:
		e := a
		if e == nil {
			e = l
		}
		if !e.compound() {
			return b2i(e.ref[0] == fixed)
		}
		return 3
	}
	return 1
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// compRefCtx is vp9_get_pred_context_comp_ref_p.
func (t *tile) compRefCtx() int {
	h := &t.d.h
	fixed := int8(h.fixedRef)
	var0, var1 := int8(h.varRef[0]), int8(h.varRef[1])
	fixIdx := b2i(h.signBias[h.fixedRef])
	varIdx := 1 - fixIdx
	a, l := t.above, t.leftMi
	switch {
	case a != nil && l != nil:
		ai, li := !a.inter(), !l.inter()
		switch {
		case ai && li:
			return 2
		case ai || li:
			e := a
			if ai {
				e = l
			}
			if !e.compound() {
				return 1 + 2*b2i(e.ref[0] != var1)
			}
			return 1 + 2*b2i(e.ref[varIdx] != var1)
		}
		lsg, asg := !l.compound(), !a.compound()
		vrfa := a.ref[varIdx]
		if asg {
			vrfa = a.ref[0]
		}
		vrfl := l.ref[varIdx]
		if lsg {
			vrfl = l.ref[0]
		}
		switch {
		case vrfa == vrfl && var1 == vrfa:
			return 0
		case lsg && asg:
			if (vrfa == fixed && vrfl == var0) || (vrfl == fixed && vrfa == var0) {
				return 4
			}
			if vrfa == vrfl {
				return 3
			}
			return 1
		case lsg || asg:
			vrfc, rfs := vrfl, vrfl
			if lsg {
				vrfc = vrfa
			}
			if asg {
				rfs = vrfa
			}
			if vrfc == var1 && rfs != var1 {
				return 1
			}
			if rfs == var1 && vrfc != var1 {
				return 2
			}
			return 4
		case vrfa == vrfl:
			return 4
		}
		return 2
	case a != nil || l != nil:
		e := a
		if e == nil {
			e = l
		}
		if !e.inter() {
			return 2
		}
		if e.compound() {
			return 4 * b2i(e.ref[varIdx] != var1)
		}
		return 3 * b2i(e.ref[0] != var1)
	}
	return 2
}

// singleRefCtx1 is vp9_get_pred_context_single_ref_p1.
func (t *tile) singleRefCtx1() int {
	const last = 1
	a, l := t.above, t.leftMi
	switch {
	case a != nil && l != nil:
		ai, li := !a.inter(), !l.inter()
		switch {
		case ai && li:
			return 2
		case ai || li:
			e := a
			if ai {
				e = l
			}
			if !e.compound() {
				return 4 * b2i(e.ref[0] == last)
			}
			return 1 + b2i(e.ref[0] == last || e.ref[1] == last)
		}
		a2, l2 := a.compound(), l.compound()
		a0, a1, l0, l1 := a.ref[0], a.ref[1], l.ref[0], l.ref[1]
		switch {
		case a2 && l2:
			return 1 + b2i(a0 == last || a1 == last || l0 == last || l1 == last)
		case a2 || l2:
			rfs, crf1, crf2 := l0, l0, l1
			if !a2 {
				rfs = a0
			}
			if a2 {
				crf1, crf2 = a0, a1
			}
			if rfs == last {
				return 3 + b2i(crf1 == last || crf2 == last)
			}
			return b2i(crf1 == last || crf2 == last)
		}
		return 2*b2i(a0 == last) + 2*b2i(l0 == last)
	case a != nil || l != nil:
		e := a
		if e == nil {
			e = l
		}
		if !e.inter() {
			return 2
		}
		if !e.compound() {
			return 4 * b2i(e.ref[0] == last)
		}
		return 1 + b2i(e.ref[0] == last || e.ref[1] == last)
	}
	return 2
}

// singleRefCtx2 is vp9_get_pred_context_single_ref_p2.
func (t *tile) singleRefCtx2() int {
	const last, golden, altref = 1, 2, 3
	a, l := t.above, t.leftMi
	switch {
	case a != nil && l != nil:
		ai, li := !a.inter(), !l.inter()
		switch {
		case ai && li:
			return 2
		case ai || li:
			e := a
			if ai {
				e = l
			}
			if !e.compound() {
				if e.ref[0] == last {
					return 3
				}
				return 4 * b2i(e.ref[0] == golden)
			}
			return 1 + 2*b2i(e.ref[0] == golden || e.ref[1] == golden)
		}
		a2, l2 := a.compound(), l.compound()
		a0, a1, l0, l1 := a.ref[0], a.ref[1], l.ref[0], l.ref[1]
		switch {
		case a2 && l2:
			if a0 == l0 && a1 == l1 {
				return 3 * b2i(a0 == golden || a1 == golden || l0 == golden || l1 == golden)
			}
			return 2
		case a2 || l2:
			rfs, crf1, crf2 := l0, l0, l1
			if !a2 {
				rfs = a0
			}
			if a2 {
				crf1, crf2 = a0, a1
			}
			switch rfs {
			case golden:
				return 3 + b2i(crf1 == golden || crf2 == golden)
			case altref:
				return b2i(crf1 == golden || crf2 == golden)
			}
			return 1 + 2*b2i(crf1 == golden || crf2 == golden)
		}
		switch {
		case a0 == last && l0 == last:
			return 3
		case a0 == last || l0 == last:
			e0 := a0
			if a0 == last {
				e0 = l0
			}
			return 4 * b2i(e0 == golden)
		}
		return 2*b2i(a0 == golden) + 2*b2i(l0 == golden)
	case a != nil || l != nil:
		e := a
		if e == nil {
			e = l
		}
		switch {
		case !e.inter() || (e.ref[0] == last && !e.compound()):
			return 2
		case !e.compound():
			return 4 * b2i(e.ref[0] == golden)
		}
		return 3 * b2i(e.ref[0] == golden || e.ref[1] == golden)
	}
	return 2
}

// readRefs is read_ref_frames.
func (t *tile) readRefs() {
	d := t.d
	h := &d.h
	mi := t.mi
	if d.seg.active(int(mi.segID), segRef) {
		mi.ref = [2]int8{int8(d.seg.data[mi.segID][segRef]), -1}
		return
	}
	mode := h.refMode
	if mode == refSelect {
		ctx := t.refModeCtx()
		mode = t.b.bitInt(d.fc.compInter[ctx])
		d.counts.compInter[ctx][mode]++
	}
	if mode == compoundRef {
		idx := b2i(h.signBias[h.fixedRef])
		ctx := t.compRefCtx()
		bit := t.b.bitInt(d.fc.compRef[ctx])
		d.counts.compRef[ctx][bit]++
		mi.ref[idx] = int8(h.fixedRef)
		mi.ref[1-idx] = int8(h.varRef[bit])
		return
	}
	ctx := t.singleRefCtx1()
	b0 := t.b.bitInt(d.fc.singleRef[ctx][0])
	d.counts.singleRef[ctx][0][b0]++
	mi.ref = [2]int8{1, -1}
	if b0 == 1 {
		ctx = t.singleRefCtx2()
		b1 := t.b.bitInt(d.fc.singleRef[ctx][1])
		d.counts.singleRef[ctx][1][b1]++
		mi.ref[0] = int8(2 + b1)
	}
}

func (t *tile) interpCtx() int {
	lt, at := 3, 3
	if t.leftMi != nil {
		lt = int(t.leftMi.interp)
	}
	if t.above != nil {
		at = int(t.above.interp)
	}
	switch {
	case lt == at:
		return lt
	case lt == 3:
		return at
	case at == 3:
		return lt
	}
	return 3
}

func (t *tile) interMode(ctx int) uint8 {
	d := t.d
	m := t.b.tree(interModeTree, d.fc.interMode[ctx][:])
	d.counts.interMode[ctx][m]++
	return uint8(nearestMV + m)
}

// modeCtx is get_mode_context.
func (t *tile) modeCtx(refs *[8][2]int8) int {
	c := 0
	for i := range 2 {
		if m := t.candidate(refs[i]); m != nil {
			c += int(mode2Counter[m.mode])
		}
	}
	return int(counterToContext[c])
}

// candidate is the mode info at a neighbour position if it is inside the
// tile (is_inside).
func (t *tile) candidate(pos [2]int8) *modeInfo {
	d := t.d
	r, c := t.miRow+int(pos[0]), t.miCol+int(pos[1])
	if r < 0 || c < t.colStart || r >= d.miRows || c >= t.colEnd {
		return nil
	}
	return &d.mis[d.grid[r*d.miCols+c]]
}

// readInterBlock is read_inter_block_mode_info.
func (t *tile) readInterBlock() {
	d := t.d
	h := &d.h
	mi := t.mi
	bs := int(mi.sbType)
	t.readRefs()
	compound := mi.compound()
	refs := &mvRefBlocks[bs]
	ctx := t.modeCtx(refs)
	if d.seg.active(int(mi.segID), segSkip) {
		mi.mode = zeroMV
		if bs < block8x8 {
			t.err = ErrUnsupported
			return
		}
	} else if bs >= block8x8 {
		mi.mode = t.interMode(ctx)
	}
	if h.interp == switchable {
		c := t.interpCtx()
		f := t.b.tree(interpTree, d.fc.interp[c][:])
		d.counts.interp[c][f]++
		mi.interp = uint8(f)
	} else {
		mi.interp = uint8(h.interp)
	}
	nref := 1 + b2i(compound)
	var best [2]mv
	if bs < block8x8 {
		w4, h4 := 1<<t.bmodeWl, 1<<t.bmodeHl
		gotNew := false
		var sub [2]mv
		sub[1] = mv{-32768, -32768}
		var bm uint8
		for idy := 0; idy < 2; idy += h4 {
			for idx := 0; idx < 2; idx += w4 {
				j := idy*2 + idx
				bm = t.interMode(ctx)
				switch {
				case bm == nearestMV || bm == nearMV:
					for r := range nref {
						sub[r] = t.appendSub8x8(refs, int(bm), j, r)
					}
				case bm == newMV && !gotNew:
					for r := range nref {
						var list [2]mv
						t.findMVRefs(newMV, mi.ref[r], refs, -1, &list)
						lowerPrecision(&list[0], h.allowHP)
						best[r] = list[0]
					}
					gotNew = true
				}
				if !t.assignMV(int(bm), &mi.bmi[j].mv, &best, &sub, compound) {
					t.err = ErrFormat
					return
				}
				mi.bmi[j].mode = bm
				if h4 == 2 {
					mi.bmi[j+2] = mi.bmi[j]
				}
				if w4 == 2 {
					mi.bmi[j+1] = mi.bmi[j]
				}
			}
		}
		mi.mode = bm
		mi.mv = mi.bmi[3].mv
		return
	}
	if mi.mode != zeroMV {
		for r := range nref {
			var list [2]mv
			n := t.findMVRefs(int(mi.mode), mi.ref[r], refs, -1, &list)
			lowerPrecision(&list[n-1], h.allowHP)
			best[r] = list[n-1]
		}
	}
	if !t.assignMV(int(mi.mode), &mi.mv, &best, &best, compound) {
		t.err = ErrFormat
	}
}

func useHP(m mv) bool { return abs(int(m.row)) < 64 && abs(int(m.col)) < 64 }

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func lowerPrecision(m *mv, allowHP bool) {
	if allowHP && useHP(*m) {
		return
	}
	if m.row&1 != 0 {
		if m.row > 0 {
			m.row--
		} else {
			m.row++
		}
	}
	if m.col&1 != 0 {
		if m.col > 0 {
			m.col--
		} else {
			m.col++
		}
	}
}

// assignMV is assign_mv.
func (t *tile) assignMV(mode int, out *[2]mv, ref, nearest *[2]mv, compound bool) bool {
	switch mode {
	case newMV:
		ok := true
		for i := range 1 + b2i(compound) {
			out[i] = t.readMV(ref[i])
			ok = ok && out[i].row > -(1<<14) && out[i].row < 1<<14 && out[i].col > -(1<<14) && out[i].col < 1<<14
		}
		return ok
	case nearMV, nearestMV:
		*out = *nearest
	case zeroMV:
		*out = [2]mv{}
	default:
		return false
	}
	return true
}

// readMV is read_mv.
func (t *tile) readMV(ref mv) mv {
	d := t.d
	j := t.b.tree(mvJointTree, d.fc.mv.joints[:])
	d.counts.mvJoints[j]++
	hp := d.h.allowHP && useHP(ref)
	var diff mv
	if j == 2 || j == 3 {
		diff.row = int16(t.mvComponent(0, hp))
	}
	if j == 1 || j == 3 {
		diff.col = int16(t.mvComponent(1, hp))
	}
	return mv{ref.row + diff.row, ref.col + diff.col}
}

// mvComponent is read_mv_component, counting as vp9_inc_mv does.
func (t *tile) mvComponent(i int, useHP bool) int {
	d := t.d
	p := &d.fc.mv
	c := &d.counts.mvComp[i]
	b := &t.b
	sign := b.bitInt(p.sign[i])
	c.sign[sign]++
	class := b.tree(mvClassTree, p.classes[i][:])
	c.classes[class]++
	var mag, dd, fr, hp int
	if class == 0 {
		dd = b.bitInt(p.class0[i][0])
		c.class0[dd]++
		fr = b.tree(mvFpTree, p.class0Fp[i][dd][:])
		c.class0Fp[dd][fr]++
		hp = 1
		if useHP {
			hp = b.bitInt(p.class0Hp[i])
		}
		c.class0Hp[hp]++
	} else {
		n := class
		for k := range n {
			bit := b.bitInt(p.bits[i][k])
			dd |= bit << k
			c.bits[k][bit]++
		}
		mag = 2 << (class + 2)
		fr = b.tree(mvFpTree, p.fp[i][:])
		c.fp[fr]++
		hp = 1
		if useHP {
			hp = b.bitInt(p.hp[i])
		}
		c.hp[hp]++
	}
	mag += (dd<<3 | fr<<1 | hp) + 1
	if sign == 1 {
		return -mag
	}
	return mag
}

// appendSub8x8 is append_sub8x8_mvs_for_idx.
func (t *tile) appendSub8x8(refs *[8][2]int8, mode, block, r int) mv {
	bmi := &t.mi.bmi
	ref := t.mi.ref[r]
	var list [2]mv
	switch block {
	case 0:
		n := t.findMVRefs(mode, ref, refs, block, &list)
		return list[n-1]
	case 1, 2:
		if mode == nearestMV {
			return bmi[0].mv[r]
		}
		t.findMVRefs(mode, ref, refs, block, &list)
		for _, m := range list {
			if m != bmi[0].mv[r] {
				return m
			}
		}
		return mv{}
	}
	if mode == nearestMV {
		return bmi[2].mv[r]
	}
	if bmi[2].mv[r] != bmi[1].mv[r] {
		return bmi[1].mv[r]
	}
	if bmi[2].mv[r] != bmi[0].mv[r] {
		return bmi[0].mv[r]
	}
	t.findMVRefs(mode, ref, refs, block, &list)
	for _, m := range list {
		if m != bmi[2].mv[r] {
			return m
		}
	}
	return mv{}
}

// findMVRefs is dec_find_mv_refs: it fills list and returns how many of
// its entries count.
func (t *tile) findMVRefs(mode int, ref int8, refs *[8][2]int8, block int, list *[2]mv) int {
	d := t.d
	bias := &d.h.signBias
	*list = [2]mv{}
	n := 0
	early := mode != nearMV
	// add is ADD_MV_REF_LIST_EB: it reports whether the search is done.
	add := func(m mv) bool {
		if n > 0 {
			if m != list[0] {
				list[n] = m
				n++
				return true
			}
			return false
		}
		list[0] = m
		n = 1
		return early
	}
	scaled := func(m mv, r int8) mv {
		if bias[r] != bias[ref] {
			return mv{-m.row, -m.col}
		}
		return m
	}
	var prev *mvRef
	if d.usePrevMVs {
		prev = &d.bufs[d.prev].mvs[t.idx]
	}
	differentRef := false
	done := func() int {
		for i := range n {
			t.clampMVRef(&list[i])
		}
		return n
	}
	i := 0
	if block >= 0 {
		for ; i < 2; i++ {
			c := t.candidate(refs[i])
			if c == nil {
				continue
			}
			differentRef = true
			col := refs[i][1]
			sub := func(w int) mv {
				if c.sbType < block8x8 {
					k := 0
					if col == 0 {
						k = 1
					}
					return c.bmi[subblockOfColumn[block][k]].mv[w]
				}
				return c.mv[w]
			}
			if c.ref[0] == ref {
				if add(sub(0)) {
					return done()
				}
			} else if c.ref[1] == ref {
				if add(sub(1)) {
					return done()
				}
			}
		}
	}
	for ; i < 8; i++ {
		c := t.candidate(refs[i])
		if c == nil {
			continue
		}
		differentRef = true
		if c.ref[0] == ref {
			if add(c.mv[0]) {
				return done()
			}
		} else if c.ref[1] == ref {
			if add(c.mv[1]) {
				return done()
			}
		}
	}
	if prev != nil {
		if prev.ref[0] == ref {
			if add(prev.mv[0]) {
				return done()
			}
		} else if prev.ref[1] == ref {
			if add(prev.mv[1]) {
				return done()
			}
		}
	}
	if differentRef {
		for i := range 8 {
			c := t.candidate(refs[i])
			if c == nil || !c.inter() {
				continue
			}
			if c.ref[0] != ref {
				if add(scaled(c.mv[0], c.ref[0])) {
					return done()
				}
			}
			if c.compound() && c.ref[1] != ref && c.mv[1] != c.mv[0] {
				if add(scaled(c.mv[1], c.ref[1])) {
					return done()
				}
			}
		}
	}
	if prev != nil {
		if prev.ref[0] != ref && prev.ref[0] > 0 {
			if add(scaled(prev.mv[0], prev.ref[0])) {
				return done()
			}
		}
		if prev.ref[1] > 0 && prev.ref[1] != ref && prev.mv[1] != prev.mv[0] {
			if add(scaled(prev.mv[1], prev.ref[1])) {
				return done()
			}
		}
	}
	if mode == nearMV {
		n = 2
	} else {
		n = 1
	}
	return done()
}

// clampMVRef is clamp_mv_ref.
func (t *tile) clampMVRef(m *mv) {
	const border = 16 << 3
	m.col = int16(min(max(int(m.col), t.toLeft-border), t.toRight+border))
	m.row = int16(min(max(int(m.row), t.toTop-border), t.toBot+border))
}
