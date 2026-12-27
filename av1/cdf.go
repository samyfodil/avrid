package av1

import (
	"reflect"
	"unsafe"
)

type mvCompCdfs struct {
	class     [12]uint16
	class0Bit [3]uint16
	class0Fr  [2][5]uint16
	class0Hp  [3]uint16
	sign      [3]uint16
	bits      [10][3]uint16
	fr        [5]uint16
	hp        [3]uint16
}

type mvCdfs struct {
	joint [5]uint16
	comp  [2]mvCompCdfs
}

// cdfs is the set of CDFs a frame saves and the next ones load (spec
// init_non_coeff_cdfs and init_coeff_cdfs), inverted as dav1d keeps them:
// each array is 32768 minus the spec's values, then the count.
type cdfs struct {
	yMode           [4][14]uint16
	uvModeCflNo     [13][14]uint16
	uvModeCfl       [13][15]uint16
	angleDelta      [8][8]uint16
	intrabc         [3]uint16
	partitionW8     [4][5]uint16
	partitionW16    [4][11]uint16
	partitionW32    [4][11]uint16
	partitionW64    [4][11]uint16
	partitionW128   [4][9]uint16
	segmentID       [3][9]uint16
	segmentIDPred   [3][3]uint16
	tx8x8           [3][3]uint16
	tx16x16         [3][4]uint16
	tx32x32         [3][4]uint16
	tx64x64         [3][4]uint16
	txfmSplit       [21][3]uint16
	filterIntraMode [6]uint16
	filterIntra     [22][3]uint16
	interpFilter    [16][4]uint16
	motionMode      [22][4]uint16
	newMv           [6][3]uint16
	zeroMv          [2][3]uint16
	refMv           [6][3]uint16
	compoundMode    [8][9]uint16
	drlMode         [3][3]uint16
	isInter         [4][3]uint16
	compMode        [5][3]uint16
	skipMode        [3][3]uint16
	skip            [3][3]uint16
	compRef         [3][3][3]uint16
	compBwdRef      [3][2][3]uint16
	singleRef       [3][6][3]uint16
	mv              [2]mvCdfs
	paletteYMode    [7][3][3]uint16
	paletteUVMode   [2][3]uint16
	paletteYSize    [7][8]uint16
	paletteUVSize   [7][8]uint16
	paletteYColor2  [5][3]uint16
	paletteYColor3  [5][4]uint16
	paletteYColor4  [5][5]uint16
	paletteYColor5  [5][6]uint16
	paletteYColor6  [5][7]uint16
	paletteYColor7  [5][8]uint16
	paletteYColor8  [5][9]uint16
	paletteUVColor2 [5][3]uint16
	paletteUVColor3 [5][4]uint16
	paletteUVColor4 [5][5]uint16
	paletteUVColor5 [5][6]uint16
	paletteUVColor6 [5][7]uint16
	paletteUVColor7 [5][8]uint16
	paletteUVColor8 [5][9]uint16
	deltaQ          [5]uint16
	deltaLF         [5]uint16
	deltaLFMulti    [4][5]uint16
	intraTxSet1     [2][13][8]uint16
	intraTxSet2     [3][13][6]uint16
	interTxSet1     [2][17]uint16
	interTxSet2     [13]uint16
	interTxSet3     [4][3]uint16
	useObmc         [22][3]uint16
	interIntra      [3][3]uint16
	compRefType     [5][3]uint16
	cflSign         [9]uint16
	uniCompRef      [3][3][3]uint16
	wedgeInterIntra [22][3]uint16
	compGroupIdx    [6][3]uint16
	compoundIdx     [6][3]uint16
	compoundType    [22][3]uint16
	interIntraMode  [3][5]uint16
	wedgeIndex      [22][17]uint16
	cflAlpha        [6][17]uint16
	useWiener       [3]uint16
	useSgrproj      [3]uint16
	restorationType [4]uint16
	txbSkip         [5][13][3]uint16
	eobPt16         [2][2][6]uint16
	eobPt32         [2][2][7]uint16
	eobPt64         [2][2][8]uint16
	eobPt128        [2][2][9]uint16
	eobPt256        [2][2][10]uint16
	eobPt512        [2][11]uint16
	eobPt1024       [2][12]uint16
	eobExtra        [5][2][9][3]uint16
	dcSign          [2][3][3]uint16
	coeffBaseEob    [5][2][4][4]uint16
	coeffBase       [5][2][42][5]uint16
	coeffBr         [5][2][21][5]uint16
	intraFrameYMode [5][5][14]uint16
}

// defaultCdfs holds the non-coefficient defaults (init_non_coeff_cdfs).
var defaultCdfs = func() (c cdfs) {
	c.yMode = defaultYModeCdf
	c.uvModeCflNo = defaultUvModeCflNotAllowedCdf
	c.uvModeCfl = defaultUvModeCflAllowedCdf
	c.angleDelta = defaultAngleDeltaCdf
	c.intrabc = defaultIntrabcCdf
	c.partitionW8 = defaultPartitionW8Cdf
	c.partitionW16 = defaultPartitionW16Cdf
	c.partitionW32 = defaultPartitionW32Cdf
	c.partitionW64 = defaultPartitionW64Cdf
	c.partitionW128 = defaultPartitionW128Cdf
	c.segmentID = defaultSegmentIdCdf
	c.segmentIDPred = defaultSegmentIdPredictedCdf
	c.tx8x8 = defaultTx8x8Cdf
	c.tx16x16 = defaultTx16x16Cdf
	c.tx32x32 = defaultTx32x32Cdf
	c.tx64x64 = defaultTx64x64Cdf
	c.txfmSplit = defaultTxfmSplitCdf
	c.filterIntraMode = defaultFilterIntraModeCdf
	c.filterIntra = defaultFilterIntraCdf
	c.interpFilter = defaultInterpFilterCdf
	c.motionMode = defaultMotionModeCdf
	c.newMv = defaultNewMvCdf
	c.zeroMv = defaultZeroMvCdf
	c.refMv = defaultRefMvCdf
	c.compoundMode = defaultCompoundModeCdf
	c.drlMode = defaultDrlModeCdf
	c.isInter = defaultIsInterCdf
	c.compMode = defaultCompModeCdf
	c.skipMode = defaultSkipModeCdf
	c.skip = defaultSkipCdf
	c.compRef = defaultCompRefCdf
	c.compBwdRef = defaultCompBwdRefCdf
	c.singleRef = defaultSingleRefCdf
	for i := range c.mv {
		m := &c.mv[i]
		m.joint = defaultMvJointCdf
		for comp := range m.comp {
			mc := &m.comp[comp]
			mc.class = defaultMvClassCdf[comp]
			mc.class0Bit = defaultMvClass0BitCdf
			mc.class0Fr = defaultMvClass0FrCdf[comp]
			mc.class0Hp = defaultMvClass0HpCdf
			mc.sign = defaultMvSignCdf
			mc.bits = defaultMvBitCdf
			mc.fr = defaultMvFrCdf[comp]
			mc.hp = defaultMvHpCdf
		}
	}
	c.paletteYMode = defaultPaletteYModeCdf
	c.paletteUVMode = defaultPaletteUvModeCdf
	c.paletteYSize = defaultPaletteYSizeCdf
	c.paletteUVSize = defaultPaletteUvSizeCdf
	c.paletteYColor2 = defaultPaletteSize2YColorCdf
	c.paletteYColor3 = defaultPaletteSize3YColorCdf
	c.paletteYColor4 = defaultPaletteSize4YColorCdf
	c.paletteYColor5 = defaultPaletteSize5YColorCdf
	c.paletteYColor6 = defaultPaletteSize6YColorCdf
	c.paletteYColor7 = defaultPaletteSize7YColorCdf
	c.paletteYColor8 = defaultPaletteSize8YColorCdf
	c.paletteUVColor2 = defaultPaletteSize2UvColorCdf
	c.paletteUVColor3 = defaultPaletteSize3UvColorCdf
	c.paletteUVColor4 = defaultPaletteSize4UvColorCdf
	c.paletteUVColor5 = defaultPaletteSize5UvColorCdf
	c.paletteUVColor6 = defaultPaletteSize6UvColorCdf
	c.paletteUVColor7 = defaultPaletteSize7UvColorCdf
	c.paletteUVColor8 = defaultPaletteSize8UvColorCdf
	c.deltaQ = defaultDeltaQCdf
	c.deltaLF = defaultDeltaLfCdf
	for i := range c.deltaLFMulti {
		c.deltaLFMulti[i] = defaultDeltaLfCdf
	}
	c.intraTxSet1 = defaultIntraTxTypeSet1Cdf
	c.intraTxSet2 = defaultIntraTxTypeSet2Cdf
	c.interTxSet1 = defaultInterTxTypeSet1Cdf
	c.interTxSet2 = defaultInterTxTypeSet2Cdf
	c.interTxSet3 = defaultInterTxTypeSet3Cdf
	c.useObmc = defaultUseObmcCdf
	c.interIntra = defaultInterIntraCdf
	c.compRefType = defaultCompRefTypeCdf
	c.cflSign = defaultCflSignCdf
	c.uniCompRef = defaultUniCompRefCdf
	c.wedgeInterIntra = defaultWedgeInterIntraCdf
	c.compGroupIdx = defaultCompGroupIdxCdf
	c.compoundIdx = defaultCompoundIdxCdf
	c.compoundType = defaultCompoundTypeCdf
	c.interIntraMode = defaultInterIntraModeCdf
	c.wedgeIndex = defaultWedgeIndexCdf
	c.cflAlpha = defaultCflAlphaCdf
	c.useWiener = defaultUseWienerCdf
	c.useSgrproj = defaultUseSgrprojCdf
	c.restorationType = defaultRestorationTypeCdf
	c.intraFrameYMode = defaultIntraFrameYModeCdf
	return
}()

// initCoef sets the coefficient CDFs for a frame of base_q_idx q
// (init_coeff_cdfs).
func (c *cdfs) initCoef(q int) {
	i := 3
	switch {
	case q <= 20:
		i = 0
	case q <= 60:
		i = 1
	case q <= 120:
		i = 2
	}
	c.txbSkip = defaultTxbSkipCdf[i]
	c.eobPt16 = defaultEobPt16Cdf[i]
	c.eobPt32 = defaultEobPt32Cdf[i]
	c.eobPt64 = defaultEobPt64Cdf[i]
	c.eobPt128 = defaultEobPt128Cdf[i]
	c.eobPt256 = defaultEobPt256Cdf[i]
	c.eobPt512 = defaultEobPt512Cdf[i]
	c.eobPt1024 = defaultEobPt1024Cdf[i]
	c.eobExtra = defaultEobExtraCdf[i]
	c.dcSign = defaultDcSignCdf[i]
	c.coeffBaseEob = defaultCoeffBaseEobCdf[i]
	c.coeffBase = defaultCoeffBaseCdf[i]
	c.coeffBr = defaultCoeffBrCdf[i]
}

// cdfCounts holds where, in a cdfs seen as uint16s, each array's count is.
var cdfCounts = func() []uint16 {
	var out []uint16
	var walk func(t reflect.Type, off uintptr)
	walk = func(t reflect.Type, off uintptr) {
		switch t.Kind() {
		case reflect.Struct:
			for i := range t.NumField() {
				f := t.Field(i)
				walk(f.Type, off+f.Offset)
			}
		case reflect.Array:
			e := t.Elem()
			if e.Kind() == reflect.Uint16 {
				out = append(out, uint16((off+uintptr(t.Len()-1)*2)/2))
				return
			}
			for i := range t.Len() {
				walk(e, off+uintptr(i)*e.Size())
			}
		}
	}
	walk(reflect.TypeFor[cdfs](), 0)
	return out
}()

// clearCounts zeroes the count of every CDF, as load_cdfs does.
func (c *cdfs) clearCounts() {
	u := (*[unsafe.Sizeof(cdfs{}) / 2]uint16)(unsafe.Pointer(c))
	for _, o := range cdfCounts {
		u[o] = 0
	}
}
