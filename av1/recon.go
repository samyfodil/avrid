package av1

// qindex is get_qindex(0, segment_id) (7.12.2).
func (t *tileDec[T]) qindex() int {
	h := t.f.h
	seg := t.b.segID
	if h.Seg.Enabled && h.Seg.FeatureEnabled[seg][SegLvlAltQ] {
		q := h.Quant.BaseQIdx + h.Seg.FeatureData[seg][SegLvlAltQ]
		if h.DeltaQPresent {
			q = t.currentQIndex + h.Seg.FeatureData[seg][SegLvlAltQ]
		}
		return min(max(q, 0), 255)
	}
	if h.DeltaQPresent {
		return t.currentQIndex
	}
	return h.Quant.BaseQIdx
}

// reconstruct dequantizes and inverse transforms t.quant into the
// transform block at (x, y) of plane: the reconstruction process (7.12.3)
// with get_dc_quant and get_ac_quant.
func (t *tileDec[T]) reconstruct(plane, x, y, txSz, eob int) {
	f := t.f
	h := f.h
	q := &h.Quant
	bd := f.bitDepth
	qi := t.qindex()
	p := &t.txp
	switch plane {
	case 0:
		p.dcQ, p.acQ = dcQ(qi, q.DeltaQYDc, bd), acQ(qi, 0, bd)
	case 1:
		p.dcQ, p.acQ = dcQ(qi, q.DeltaQUDc, bd), acQ(qi, q.DeltaQUAc, bd)
	default:
		p.dcQ, p.acQ = dcQ(qi, q.DeltaQVDc, bd), acQ(qi, q.DeltaQVAc, bd)
	}
	p.qmLevel = h.SegQMLevel[plane][t.b.segID]
	p.usingQmatrix = q.UsingQmatrix
	p.chroma = plane > 0
	p.lossless = t.b.lossless
	p.bitDepth = bd
	pix, stride := f.cur.plane(plane)
	reconstruct(&t.itx, pix[y*stride+x:], stride, t.quant[:], eob, txSz, t.planeTxType, p)
}
