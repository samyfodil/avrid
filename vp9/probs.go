package vp9

// mvProbs is libvpx's nmv_context.
type mvProbs struct {
	joints   [3]uint8
	sign     [2]uint8
	classes  [2][10]uint8
	class0   [2][1]uint8
	bits     [2][10]uint8
	class0Fp [2][2][3]uint8
	fp       [2][3]uint8
	class0Hp [2]uint8
	hp       [2]uint8
}

// probs is a frame context, libvpx's FRAME_CONTEXT.
type probs struct {
	yMode      [4][9]uint8
	uvMode     [10][9]uint8
	partition  [16][3]uint8
	coef       [4][2][2][6][6][3]uint8
	interp     [4][2]uint8
	interMode  [7][3]uint8
	intraInter [4]uint8
	compInter  [5]uint8
	singleRef  [5][2]uint8
	compRef    [5]uint8
	tx8        [2][1]uint8
	tx16       [2][2]uint8
	tx32       [2][3]uint8
	skip       [3]uint8
	mv         mvProbs
}

// counts are the symbols a frame decoded, libvpx's FRAME_COUNTS.
type counts struct {
	yMode      [4][10]uint32
	uvMode     [10][10]uint32
	partition  [16][4]uint32
	coef       [4][2][2][6][6][4]uint32
	eob        [4][2][2][6][6]uint32
	interp     [4][3]uint32
	interMode  [7][4]uint32
	intraInter [4][2]uint32
	compInter  [5][2]uint32
	singleRef  [5][2][2]uint32
	compRef    [5][2]uint32
	tx8        [2][2]uint32
	tx16       [2][3]uint32
	tx32       [2][4]uint32
	skip       [3][2]uint32
	mvJoints   [4]uint32
	mvComp     [2]mvCounts
}

type mvCounts struct {
	sign     [2]uint32
	classes  [11]uint32
	class0   [2]uint32
	bits     [10][2]uint32
	class0Fp [2][4]uint32
	fp       [4]uint32
	class0Hp [2]uint32
	hp       [2]uint32
}

var defaultMVProbs = mvProbs{
	joints:   [3]uint8{32, 64, 96},
	sign:     [2]uint8{128, 128},
	classes:  [2][10]uint8{{224, 144, 192, 168, 192, 176, 192, 198, 198, 245}, {216, 128, 176, 160, 176, 176, 192, 198, 198, 208}},
	class0:   [2][1]uint8{{216}, {208}},
	bits:     [2][10]uint8{{136, 140, 148, 160, 176, 192, 224, 234, 234, 240}, {136, 140, 148, 160, 176, 192, 224, 234, 234, 240}},
	class0Fp: [2][2][3]uint8{{{128, 128, 64}, {96, 112, 64}}, {{128, 128, 64}, {96, 112, 64}}},
	fp:       [2][3]uint8{{64, 96, 64}, {64, 96, 64}},
	class0Hp: [2]uint8{160, 160},
	hp:       [2]uint8{128, 128},
}

// setDefaults is vp9_default_coef_probs, init_mode_probs and
// vp9_init_mv_probs.
func (p *probs) setDefaults() {
	p.yMode = defaultYModeProbs
	p.uvMode = defaultUVModeProbs
	p.partition = defaultPartitionProbs
	p.coef = defaultCoefProbs
	p.interp = defaultInterpProbs
	p.interMode = defaultInterModeProbs
	p.intraInter = defaultIntraInterProbs
	p.compInter = defaultCompInterProbs
	p.singleRef = defaultSingleRefProbs
	p.compRef = defaultCompRefProbs
	p.tx8 = defaultTx8Probs
	p.tx16 = defaultTx16Probs
	p.tx32 = defaultTx32Probs
	p.skip = defaultSkipProbs
	p.mv = defaultMVProbs
}

// The trees of libvpx's vp9_entropymode.c and vp9_entropymv.c.
var (
	intraModeTree = []int8{-dcPred, 2, -tmPred, 4, -vPred, 6, 8, 12, -hPred, 10, -d135Pred, -d117Pred, -d45Pred, 14, -d63Pred, 16, -d153Pred, -d207Pred}
	// interModeTree gives the mode less nearestMV.
	interModeTree = []int8{-2, 2, -0, 4, -1, -3}
	partitionTree = []int8{-0, 2, -1, 4, -2, -3}
	interpTree    = []int8{-0, 2, -1, -2}
	segmentTree   = []int8{2, 4, 6, 8, 10, 12, -0, -1, -2, -3, -4, -5, -6, -7}
	mvJointTree   = []int8{-0, 2, -1, 4, -2, -3}
	mvClassTree   = []int8{-0, 2, -1, 4, 6, 8, -2, -3, 10, 12, -4, -5, -6, 14, 16, 18, -7, -8, -9, -10}
	mvClass0Tree  = []int8{-0, -1}
	mvFpTree      = []int8{-0, 2, -1, 4, -2, -3}
)

// diffUpdate is vp9_diff_update_prob.
func diffUpdate(b *boolDec, p *uint8) {
	if !b.bit(252) {
		return
	}
	var v int
	switch {
	case !b.bit(128):
		v = b.lit(4)
	case !b.bit(128):
		v = b.lit(4) + 16
	case !b.bit(128):
		v = b.lit(5) + 32
	default:
		// decode_uniform
		v = b.lit(7)
		if v >= 65 {
			v = v<<1 - 65 + b.bitInt(128)
		}
		v += 64
	}
	if v >= len(invMapTable) {
		v = len(invMapTable) - 1
	}
	v = int(invMapTable[v])
	m := int(*p) - 1
	if m<<1 <= 255 {
		*p = uint8(1 + invRecenter(v, m))
	} else {
		*p = uint8(255 - invRecenter(v, 254-m))
	}
}

func invRecenter(v, m int) int {
	if v > 2*m {
		return v
	}
	if v&1 != 0 {
		return m - (v+1)>>1
	}
	return m + v>>1
}

// getProb is libvpx's get_prob, clipped to [1, 255].
func getProb(num, den uint32) uint8 {
	p := (uint64(num)*256 + uint64(den>>1)) / uint64(den)
	switch {
	case p == 0:
		return 1
	case p > 255:
		return 255
	}
	return uint8(p)
}

func weighted(p1, p2 uint8, factor uint32) uint8 {
	return uint8((uint32(p1)*(256-factor) + uint32(p2)*factor + 128) >> 8)
}

// mergeProbs is merge_probs, which adapts coefficient probabilities.
func mergeProbs(pre uint8, c0, c1, countSat, maxFactor uint32) uint8 {
	den := c0 + c1
	prob := uint8(128)
	if den != 0 {
		prob = getProb(c0, den)
	}
	count := min(den, countSat)
	return weighted(pre, prob, maxFactor*count/countSat)
}

var countToUpdateFactor = [21]uint32{0, 6, 12, 19, 25, 32, 38, 44, 51, 57, 64, 70, 76, 83, 89, 96, 102, 108, 115, 121, 128}

// modeMerge is mode_mv_merge_probs.
func modeMerge(pre uint8, c0, c1 uint32) uint8 {
	den := c0 + c1
	if den == 0 {
		return pre
	}
	return weighted(pre, getProb(c0, den), countToUpdateFactor[min(den, 20)])
}

func treeMergeAt(i int, t []int8, pre []uint8, cts []uint32, out []uint8) uint32 {
	var c [2]uint32
	for k := range 2 {
		if l := int(t[i+k]); l <= 0 {
			c[k] = cts[-l]
		} else {
			c[k] = treeMergeAt(l, t, pre, cts, out)
		}
	}
	out[i>>1] = modeMerge(pre[i>>1], c[0], c[1])
	return c[0] + c[1]
}

// merge is vpx_tree_merge_probs.
func merge(t []int8, pre []uint8, cts []uint32, out []uint8) {
	treeMergeAt(0, t, pre, cts, out)
}

// adaptCoef is vp9_adapt_coef_probs.
func (d *Decoder) adaptCoef() {
	var countSat, factor uint32 = 24, 112
	if !d.h.intraOnlyFrame() && d.lastFrameType == keyFrame {
		factor = 128
	}
	pre := &d.ctxs[d.h.ctxIdx].coef
	c := &d.counts
	p := &d.fc.coef
	for t := range 4 {
		for i := range 2 {
			for j := range 2 {
				for k := range 6 {
					n := 6
					if k == 0 {
						n = 3
					}
					for l := range n {
						ct := &c.coef[t][i][j][k][l]
						n0, n1, n2, neob := ct[0], ct[1], ct[2], ct[3]
						e := c.eob[t][i][j][k][l]
						pp := &pre[t][i][j][k][l]
						q := &p[t][i][j][k][l]
						q[0] = mergeProbs(pp[0], neob, e-neob, countSat, factor)
						q[1] = mergeProbs(pp[1], n0, n1+n2, countSat, factor)
						q[2] = mergeProbs(pp[2], n1, n2, countSat, factor)
					}
				}
			}
		}
	}
}

// adaptMode is vp9_adapt_mode_probs.
func (d *Decoder) adaptMode() {
	pre := &d.ctxs[d.h.ctxIdx]
	c := &d.counts
	p := &d.fc
	for i := range 4 {
		p.intraInter[i] = modeMerge(pre.intraInter[i], c.intraInter[i][0], c.intraInter[i][1])
	}
	for i := range 5 {
		p.compInter[i] = modeMerge(pre.compInter[i], c.compInter[i][0], c.compInter[i][1])
		p.compRef[i] = modeMerge(pre.compRef[i], c.compRef[i][0], c.compRef[i][1])
		for j := range 2 {
			p.singleRef[i][j] = modeMerge(pre.singleRef[i][j], c.singleRef[i][j][0], c.singleRef[i][j][1])
		}
	}
	for i := range 7 {
		merge(interModeTree, pre.interMode[i][:], c.interMode[i][:], p.interMode[i][:])
	}
	for i := range 4 {
		merge(intraModeTree, pre.yMode[i][:], c.yMode[i][:], p.yMode[i][:])
	}
	for i := range 10 {
		merge(intraModeTree, pre.uvMode[i][:], c.uvMode[i][:], p.uvMode[i][:])
	}
	for i := range 16 {
		merge(partitionTree, pre.partition[i][:], c.partition[i][:], p.partition[i][:])
	}
	if d.h.interp == switchable {
		for i := range 4 {
			merge(interpTree, pre.interp[i][:], c.interp[i][:], p.interp[i][:])
		}
	}
	if d.h.txMode == txModeSelect {
		for i := range 2 {
			t := &c.tx8[i]
			p.tx8[i][0] = modeMerge(pre.tx8[i][0], t[0], t[1])
			u := &c.tx16[i]
			p.tx16[i][0] = modeMerge(pre.tx16[i][0], u[0], u[1]+u[2])
			p.tx16[i][1] = modeMerge(pre.tx16[i][1], u[1], u[2])
			v := &c.tx32[i]
			p.tx32[i][0] = modeMerge(pre.tx32[i][0], v[0], v[1]+v[2]+v[3])
			p.tx32[i][1] = modeMerge(pre.tx32[i][1], v[1], v[2]+v[3])
			p.tx32[i][2] = modeMerge(pre.tx32[i][2], v[2], v[3])
		}
	}
	for i := range 3 {
		p.skip[i] = modeMerge(pre.skip[i], c.skip[i][0], c.skip[i][1])
	}
}

// adaptMV is vp9_adapt_mv_probs.
func (d *Decoder) adaptMV() {
	pre := &d.ctxs[d.h.ctxIdx].mv
	p := &d.fc.mv
	c := &d.counts
	merge(mvJointTree, pre.joints[:], c.mvJoints[:], p.joints[:])
	for i := range 2 {
		m := &c.mvComp[i]
		p.sign[i] = modeMerge(pre.sign[i], m.sign[0], m.sign[1])
		merge(mvClassTree, pre.classes[i][:], m.classes[:], p.classes[i][:])
		merge(mvClass0Tree, pre.class0[i][:], m.class0[:], p.class0[i][:])
		for j := range 10 {
			p.bits[i][j] = modeMerge(pre.bits[i][j], m.bits[j][0], m.bits[j][1])
		}
		for j := range 2 {
			merge(mvFpTree, pre.class0Fp[i][j][:], m.class0Fp[j][:], p.class0Fp[i][j][:])
		}
		merge(mvFpTree, pre.fp[i][:], m.fp[:], p.fp[i][:])
		if d.h.allowHP {
			p.class0Hp[i] = modeMerge(pre.class0Hp[i], m.class0Hp[0], m.class0Hp[1])
			p.hp[i] = modeMerge(pre.hp[i], m.hp[0], m.hp[1])
		}
	}
}
