package h264

const (
	sliceP = iota
	sliceB
	sliceI
	sliceSP
	sliceSI
)

// Picture structures, as bits of the fields a picture covers.
const (
	picTop    = 1
	picBottom = 2
	picFrame  = 3
)

type modOp struct {
	op  uint8
	val uint32
}

type mmcoOp struct {
	op      uint8
	picNum  int // short-term picture number for ops 1 and 3
	longArg int
}

const (
	mmcoEnd = iota
	mmcoShort2Unused
	mmcoLong2Unused
	mmcoShort2Long
	mmcoSetMaxLong
	mmcoReset
	mmcoLong
)

// weights is a pred_weight_table: for each list and reference (48 for
// the field references of MBAFF), the weight and offset of luma and of
// each chroma component.
type weights struct {
	lumaDenom, chromaDenom int
	luma                   [2][48][2]int16
	chroma                 [2][48][2][2]int16
	use, useChroma         int // 0 none, 1 explicit, 2 implicit
	lumaFlag, chromaFlag   [2]bool
}

// sliceHeader is a slice_header (7.3.3).
type sliceHeader struct {
	nalType, refIdc int
	firstMB         int
	typ             int // sliceP..sliceSI
	nos             int // sliceP, sliceB or sliceI: SP decodes as P, SI as I, as FFmpeg does
	ppsID           int
	frameNum        int
	structure       int
	idrPicID        int
	pocLsb          int
	deltaPocBottom  int32
	deltaPoc        [2]int32
	redundant       int
	directSpatial   bool
	refCount        [2]int
	listCount       int
	nMods           [2]int
	mods            [2][32]modOp
	wt              weights
	explicitMarking bool
	nMMCO           int
	mmco            [66]mmcoOp
	cabacInit       int
	qp              int // QP'Y: QPY + QpBdOffsetY
	deblock         int // 0 off, 1 on, 2 on but not across slices, FFmpeg's encoding of disable_deblocking_filter_idc
	alphaOff        int
	betaOff         int
	currPicNum      int
	maxPicNum       int
}

// parseSliceHeader reads a slice header up to slice_data, refusing what
// FFmpeg's h264_slice_header_parse refuses.
func (d *Decoder) parseSliceHeader(r *bitReader, sh *sliceHeader, nalType, refIdc int) bool {
	sh.nalType, sh.refIdc = nalType, refIdc
	first := r.ue()
	st := r.ue()
	if st > 9 {
		return false
	}
	sh.firstMB = int(first)
	sh.typ = int(st % 5)
	sh.nos = sh.typ
	switch sh.typ {
	case sliceSP:
		sh.nos = sliceP
	case sliceSI:
		sh.nos = sliceI
	}
	if nalType == 5 && sh.nos != sliceI {
		return false
	}
	pid := r.ue()
	if pid >= 256 || !d.ppss[pid].valid {
		return false
	}
	sh.ppsID = int(pid)
	p := &d.ppss[pid]
	s := &d.spss[p.spsID]
	sh.frameNum = int(r.u(s.log2MaxFrameNum))
	sh.structure = picFrame
	if !s.frameMbsOnly {
		if !s.direct8x8 && sh.typ == sliceB {
			return false
		}
		if r.flag() {
			sh.structure = picTop
			if r.flag() {
				sh.structure = picBottom
			}
		}
	}
	if sh.structure == picFrame {
		sh.currPicNum = sh.frameNum
		sh.maxPicNum = 1 << s.log2MaxFrameNum
	} else {
		sh.currPicNum = 2*sh.frameNum + 1
		sh.maxPicNum = 1 << (s.log2MaxFrameNum + 1)
	}
	if nalType == 5 {
		if id := r.ue(); id < 65536 {
			sh.idrPicID = int(id)
		}
	}
	sh.pocLsb, sh.deltaPocBottom, sh.deltaPoc = 0, 0, [2]int32{}
	if s.pocType == 0 {
		sh.pocLsb = int(r.u(s.log2MaxPocLsb))
		if p.bottomPresent && sh.structure == picFrame {
			sh.deltaPocBottom = r.se()
		}
	}
	if s.pocType == 1 && !s.deltaPicOrderZero {
		sh.deltaPoc[0] = r.se()
		if p.bottomPresent && sh.structure == picFrame {
			sh.deltaPoc[1] = r.se()
		}
	}
	sh.redundant = 0
	if p.redundant {
		sh.redundant = int(r.ue())
	}
	sh.directSpatial = false
	if sh.nos == sliceB {
		sh.directSpatial = r.flag()
	}
	sh.refCount = p.refIdxDefault
	sh.listCount = 0
	if sh.nos != sliceI {
		max := 16
		if sh.structure != picFrame {
			max = 32
		}
		if r.flag() {
			sh.refCount[0] = int(r.ue()) + 1
			if sh.nos == sliceB {
				sh.refCount[1] = int(r.ue()) + 1
			} else {
				sh.refCount[1] = 1
			}
		}
		sh.listCount = 1
		if sh.nos == sliceB {
			sh.listCount = 2
		}
		if sh.refCount[0]-1 >= max || sh.refCount[0] < 1 || (sh.listCount == 2 && (sh.refCount[1]-1 >= max || sh.refCount[1] < 1)) {
			return false
		}
		if sh.refCount[1]-1 >= max || sh.refCount[1] < 1 {
			sh.refCount[1] = 1
		}
	} else {
		sh.refCount = [2]int{}
	}
	if sh.nos == sliceP {
		sh.refCount[1] = 0
	}
	sh.nMods = [2]int{}
	if sh.nos != sliceI {
		for l := range sh.listCount {
			if !r.flag() {
				continue
			}
			for i := 0; ; i++ {
				op := r.ue()
				if op == 3 {
					break
				}
				if i >= sh.refCount[l] || op > 2 || r.over() {
					return false
				}
				sh.mods[l][i] = modOp{uint8(op), r.ue()}
				sh.nMods[l]++
			}
		}
	}
	sh.wt.use, sh.wt.useChroma = 0, 0
	sh.wt.lumaFlag, sh.wt.chromaFlag = [2]bool{}, [2]bool{}
	if (p.weighted && sh.nos == sliceP) || (p.bipred == 1 && sh.nos == sliceB) {
		if !predWeightTable(r, s, sh) {
			return false
		}
	}
	sh.explicitMarking = false
	sh.nMMCO = 0
	if refIdc != 0 {
		// A broken marking keeps the operations before the break, as
		// FFmpeg does without AV_EF_EXPLODE.
		d.parseMarking(r, sh)
	}
	sh.cabacInit = 0
	if sh.nos != sliceI && p.cabac {
		c := r.ue()
		if c > 2 {
			return false
		}
		sh.cabacInit = int(c)
	}
	qp := p.initQP + 6*(s.bitDepth-8) + int(r.se())
	if qp < 0 || qp > 51+6*(s.bitDepth-8) {
		return false
	}
	sh.qp = qp
	if sh.typ == sliceSP {
		r.skip(1)
	}
	if sh.typ == sliceSP || sh.typ == sliceSI {
		r.se()
	}
	sh.deblock, sh.alphaOff, sh.betaOff = 1, 0, 0
	if p.deblockControl {
		idc := r.ue()
		if idc > 2 {
			return false
		}
		sh.deblock = int(idc)
		if sh.deblock < 2 {
			sh.deblock ^= 1
		}
		if sh.deblock != 0 {
			a, b := r.se(), r.se()
			if a > 6 || a < -6 || b > 6 || b < -6 {
				return false
			}
			sh.alphaOff, sh.betaOff = int(a)*2, int(b)*2
		}
	}
	return !r.over()
}

// predWeightTable reads pred_weight_table (7.3.3.2) as FFmpeg's
// ff_h264_pred_weight_table does.
func predWeightTable(r *bitReader, s *sps, sh *sliceHeader) bool {
	w := &sh.wt
	w.lumaDenom = int(r.ue())
	if w.lumaDenom > 7 {
		w.lumaDenom = 0
	}
	ld := int16(1 << w.lumaDenom)
	var cd int16
	if s.chromaFormat != 0 {
		w.chromaDenom = int(r.ue())
		if w.chromaDenom > 7 {
			w.chromaDenom = 0
		}
		cd = int16(1 << w.chromaDenom)
	}
	fits := func(v int32) bool { return v >= -128 && v <= 127 }
	for l := range 2 {
		for i := range sh.refCount[l] {
			w.luma[l][i] = [2]int16{ld, 0}
			if r.flag() {
				a, b := r.se(), r.se()
				if !fits(a) || !fits(b) {
					return false
				}
				w.luma[l][i] = [2]int16{int16(a), int16(b)}
				if int16(a) != ld || b != 0 {
					w.use = 1
					w.lumaFlag[l] = true
				}
			}
			if s.chromaFormat != 0 {
				w.chroma[l][i] = [2][2]int16{{cd, 0}, {cd, 0}}
				if r.flag() {
					for j := range 2 {
						a, b := r.se(), r.se()
						if !fits(a) || !fits(b) {
							return false
						}
						w.chroma[l][i][j] = [2]int16{int16(a), int16(b)}
						if int16(a) != cd || b != 0 {
							w.useChroma = 1
							w.chromaFlag[l] = true
						}
					}
				}
			}
			if sh.structure == picFrame {
				w.luma[l][16+2*i] = w.luma[l][i]
				w.luma[l][16+2*i+1] = w.luma[l][i]
				w.chroma[l][16+2*i] = w.chroma[l][i]
				w.chroma[l][16+2*i+1] = w.chroma[l][i]
			}
		}
		if sh.nos != sliceB {
			break
		}
	}
	if w.useChroma != 0 {
		w.use = 1
	}
	return true
}

// parseMarking reads dec_ref_pic_marking (7.3.3.3) as FFmpeg's
// ff_h264_decode_ref_pic_marking does.
func (d *Decoder) parseMarking(r *bitReader, sh *sliceHeader) bool {
	if sh.nalType == 5 {
		r.skip(1) // no_output_of_prior_pics_flag
		if r.flag() {
			sh.mmco[0] = mmcoOp{op: mmcoLong, longArg: 0}
			sh.nMMCO = 1
		}
		sh.explicitMarking = true
		return true
	}
	sh.explicitMarking = r.flag()
	if !sh.explicitMarking {
		return true
	}
	for i := 0; i < len(sh.mmco); i++ {
		op := r.ue()
		m := mmcoOp{op: uint8(min(op, 255))}
		if op == mmcoShort2Unused || op == mmcoShort2Long {
			m.picNum = (sh.currPicNum - int(r.ue()) - 1) & (sh.maxPicNum - 1)
		}
		if op == mmcoShort2Long || op == mmcoLong2Unused || op == mmcoLong || op == mmcoSetMaxLong {
			a := r.ue()
			if a >= 32 || (a >= 16 && !(op == mmcoSetMaxLong && a == 16) && !(op == mmcoLong2Unused && sh.structure != picFrame)) {
				return false
			}
			m.longArg = int(a)
		}
		if op > mmcoLong {
			return false
		}
		if op == mmcoEnd {
			break
		}
		sh.mmco[i] = m
		sh.nMMCO = i + 1
		if r.over() {
			return false
		}
	}
	return true
}
