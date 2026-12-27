package av1

const (
	maxFrameDistance = 31
	refmvsLimit      = 1<<12 - 1
)

// motionFieldEstimation is the motion field estimation process (7.9).
func (f *frameDec[T]) motionFieldEstimation() {
	h := f.h
	n := (f.miRows >> 1) * (f.miCols >> 1)
	for i := range f.motionFieldMvs {
		f.motionFieldMvs[i] = resize(f.motionFieldMvs[i], n)
		for j := range f.motionFieldMvs[i] {
			f.motionFieldMvs[i][j] = mvec{invalidMv, invalidMv}
		}
	}
	last := f.refs[0]
	if last.hdr.OrderHints[AltrefFrame] != h.OrderHints[GoldenFrame] {
		f.project(LastFrame, -1)
	}
	refStamp := 1
	for _, src := range [...]int{BwdrefFrame, Altref2Frame, AltrefFrame} {
		if relDist(f.seq, h.OrderHints[src], h.OrderHint) <= 0 || src == AltrefFrame && refStamp < 0 {
			continue
		}
		if f.project(src, 1) {
			refStamp--
		}
	}
	if refStamp >= 0 {
		f.project(Last2Frame, -1)
	}
}

// project is the projection process (7.9.2).
func (f *frameDec[T]) project(src, dstSign int) bool {
	h := f.h
	r := f.refs[src-LastFrame]
	if r.miRows != f.miRows || r.miCols != f.miCols || r.hdr.FrameIsIntra() {
		return false
	}
	w8, h8 := f.miCols>>1, f.miRows>>1
	refToCur := relDist(f.seq, h.OrderHints[src], h.OrderHint)
	var refToDst [refsPerFrame]int
	for dst := LastFrame; dst <= AltrefFrame; dst++ {
		refToDst[dst-LastFrame] = relDist(f.seq, h.OrderHint, h.OrderHints[dst])
	}
	for y8 := range h8 {
		for x8 := range w8 {
			i := y8*w8 + x8
			srcRef := int(r.mfRef[i])
			if srcRef <= IntraFrame {
				continue
			}
			refOffset := relDist(f.seq, h.OrderHints[src], r.hdr.OrderHints[srcRef])
			if abs(refToCur) > maxFrameDistance || abs(refOffset) > maxFrameDistance || refOffset <= 0 {
				continue
			}
			mv := r.mfMv[i]
			projMv := mvProjection(mv, refToCur*dstSign, refOffset)
			posY8, okY := projectPos(y8, int(projMv[0]), dstSign, h8, 0)
			posX8, okX := projectPos(x8, int(projMv[1]), dstSign, w8, 8)
			if !okY || !okX {
				continue
			}
			for d := range refsPerFrame {
				f.motionFieldMvs[d][posY8*w8+posX8] = mvProjection(mv, refToDst[d], refOffset)
			}
		}
	}
	return true
}

// mvProjection is the get MV projection process (7.9.3).
func mvProjection(mv mvec, numerator, denominator int) mvec {
	den := min(maxFrameDistance, denominator)
	num := min(max(numerator, -maxFrameDistance), maxFrameDistance)
	var p mvec
	for i := range mv {
		scaled := round2Signed64(int64(mv[i])*int64(num)*int64(divMult[den]), 14)
		p[i] = int32(min(max(scaled, -(1<<14)+1), 1<<14-1))
	}
	return p
}

// projectPos is project of the get block position process (7.9.4).
func projectPos(v8, delta, dstSign, max8, maxOff8 int) (int, bool) {
	base8 := v8 >> 3 << 3
	offset8 := delta >> 6
	if delta < 0 {
		offset8 = -(-delta >> 6)
	}
	v8 += dstSign * offset8
	return v8, v8 >= 0 && v8 < max8 && v8 >= base8-maxOff8 && v8 < base8+8+maxOff8
}

// storeMotionField is the motion field motion vector storage process
// (7.19), at the odd positions motion field estimation reads.
func (f *frameDec[T]) storeMotionField(p *picture[T]) {
	h := f.h
	w8, h8 := f.miCols>>1, f.miRows>>1
	p.mfRef = resize(p.mfRef, w8*h8)
	p.mfMv = resize(p.mfMv, w8*h8)
	var dist [numRefFrames]int
	for r := LastFrame; r <= AltrefFrame; r++ {
		if !h.FrameIsIntra() {
			dist[r] = relDist(f.seq, f.refs[r-LastFrame].hdr.OrderHint, h.OrderHint)
		}
	}
	for y8 := range h8 {
		for x8 := range w8 {
			b := f.block(2*y8+1, 2*x8+1)
			i := y8*w8 + x8
			p.mfRef[i] = refNone
			p.mfMv[i] = mvec{}
			for list := range 2 {
				r := int(b.refFrame[list])
				if r <= IntraFrame || dist[r] >= 0 {
					continue
				}
				mv := b.mv[list]
				if abs(int(mv[0])) <= refmvsLimit && abs(int(mv[1])) <= refmvsLimit {
					p.mfRef[i] = int8(r)
					p.mfMv[i] = mv
				}
			}
		}
	}
}
