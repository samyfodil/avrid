package av1

// pixel is a sample: uint8 for 8-bit streams, uint16 for 10- and 12-bit.
type pixel interface{ ~uint8 | ~uint16 }

// Block sizes (spec 6.10.4, subSize).
const (
	block4x4 = iota
	block4x8
	block8x4
	block8x8
	block8x16
	block16x8
	block16x16
	block16x32
	block32x16
	block32x32
	block32x64
	block64x32
	block64x64
	block64x128
	block128x64
	block128x128
	block4x16
	block16x4
	block8x32
	block32x8
	block16x64
	block64x16
	blockSizes
	blockInvalid = blockSizes
)

// Partitions (spec 6.10.4).
const (
	partitionNone = iota
	partitionHorz
	partitionVert
	partitionSplit
	partitionHorzA
	partitionHorzB
	partitionVertA
	partitionVertB
	partitionHorz4
	partitionVert4
)

// Transform sizes (spec 6.10.18).
const (
	tx4x4 = iota
	tx8x8
	tx16x16
	tx32x32
	tx64x64
	tx4x8
	tx8x4
	tx8x16
	tx16x8
	tx16x32
	tx32x16
	tx32x64
	tx64x32
	tx4x16
	tx16x4
	tx8x32
	tx32x8
	tx16x64
	tx64x16
	txSizesAll
)

// Transform types (spec 6.10.19).
const (
	dctDct = iota
	adstDct
	dctAdst
	adstAdst
	flipadstDct
	dctFlipadst
	flipadstFlipadst
	adstFlipadst
	flipadstAdst
	idtx
	vDct
	hDct
	vAdst
	hAdst
	vFlipadst
	hFlipadst
	txTypes
)

// Intra prediction modes (spec 6.10.22) and inter modes (6.10.23), which
// share YMode.
const (
	dcPred = iota
	vPred
	hPred
	d45Pred
	d135Pred
	d113Pred
	d157Pred
	d203Pred
	d67Pred
	smoothPred
	smoothVPred
	smoothHPred
	paethPred
	uvCflPred
	nearestMv
	nearMv
	globalMv
	newMv
	nearestNearestMv
	nearNearMv
	nearestNewMv
	newNearestMv
	nearNewMv
	newNearMv
	globalGlobalMv
	newNewMv
)

// Filter intra modes (spec 6.10.24).
const (
	filterDcPred = iota
	filterVPred
	filterHPred
	filterD157Pred
	filterPaethPred
)

// Motion modes, inter-intra modes and compound types (spec 6.10.26-28).
const (
	motionSimple = iota
	motionObmc
	motionLocalWarp
)

const (
	iiDcPred = iota
	iiVPred
	iiHPred
	iiSmoothPred
)

const (
	compoundWedge = iota
	compoundDiffwtd
	compoundAverage
	compoundIntra
	compoundDistance
)

// Wedge directions (spec 7.11.3.11).
const (
	wedgeHorizontal = iota
	wedgeVertical
	wedgeOblique27
	wedgeOblique63
	wedgeOblique117
	wedgeOblique153
)

var maxTxSizeRect = [blockSizes]uint8{
	tx4x4, tx4x8, tx8x4, tx8x8, tx8x16, tx16x8, tx16x16, tx16x32, tx32x16, tx32x32,
	tx32x64, tx64x32, tx64x64, tx64x64, tx64x64, tx64x64, tx4x16, tx16x4, tx8x32,
	tx32x8, tx16x64, tx64x16,
}

// partitionSubsize is Partition_Subsize, for the square sizes it is read at.
var partitionSubsize = func() (t [10][blockSizes]uint8) {
	sq := [...]uint8{block8x8, block16x16, block32x32, block64x64, block128x128}
	sub := [10][5]uint8{
		{block8x8, block16x16, block32x32, block64x64, block128x128},
		{block8x4, block16x8, block32x16, block64x32, block128x64},
		{block4x8, block8x16, block16x32, block32x64, block64x128},
		{block4x4, block8x8, block16x16, block32x32, block64x64},
		{block8x4, block16x8, block32x16, block64x32, block128x64},
		{block8x4, block16x8, block32x16, block64x32, block128x64},
		{block4x8, block8x16, block16x32, block32x64, block64x128},
		{block4x8, block8x16, block16x32, block32x64, block64x128},
		{blockInvalid, block16x4, block32x8, block64x16, blockInvalid},
		{blockInvalid, block4x16, block8x32, block16x64, blockInvalid},
	}
	for p := range t {
		for b := range t[p] {
			t[p][b] = blockInvalid
		}
		for i, b := range sq {
			t[p][b] = sub[p][i]
		}
	}
	t[partitionNone][block4x4] = block4x4
	return
}()

var splitTxSize = [txSizesAll]uint8{
	tx4x4, tx4x4, tx8x8, tx16x16, tx32x32, tx4x4, tx4x4, tx8x8, tx8x8, tx16x16,
	tx16x16, tx32x32, tx32x32, tx4x8, tx8x4, tx8x16, tx16x8, tx16x32, tx32x16,
}

var modeToTxfm = [uvCflPred + 1]uint8{
	dctDct, adstDct, dctAdst, dctDct, adstAdst, adstDct, dctAdst, dctAdst, adstDct,
	adstAdst, adstDct, dctAdst, adstAdst, dctDct,
}

var txSizeSqr = [txSizesAll]uint8{
	tx4x4, tx8x8, tx16x16, tx32x32, tx64x64, tx4x4, tx4x4, tx8x8, tx8x8, tx16x16,
	tx16x16, tx32x32, tx32x32, tx4x4, tx4x4, tx8x8, tx8x8, tx16x16, tx16x16,
}

var txSizeSqrUp = [txSizesAll]uint8{
	tx4x4, tx8x8, tx16x16, tx32x32, tx64x64, tx8x8, tx8x8, tx16x16, tx16x16, tx32x32,
	tx32x32, tx64x64, tx64x64, tx16x16, tx16x16, tx32x32, tx32x32, tx64x64, tx64x64,
}

var adjustedTxSize = [txSizesAll]uint8{
	tx4x4, tx8x8, tx16x16, tx32x32, tx32x32, tx4x8, tx8x4, tx8x16, tx16x8, tx16x32,
	tx32x16, tx32x32, tx32x32, tx4x16, tx16x4, tx8x32, tx32x8, tx16x32, tx32x16,
}

var quantDistWeight = [4][2]int{{2, 3}, {2, 5}, {2, 7}, {1, 31}}

var refFrameList = [5]int{Last2Frame, Last3Frame, BwdrefFrame, Altref2Frame, AltrefFrame}

var wedgeCodebook = [3][16][3]uint8{
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeHorizontal, 4, 2}, {wedgeHorizontal, 4, 4}, {wedgeHorizontal, 4, 6}, {wedgeVertical, 4, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeVertical, 2, 4}, {wedgeVertical, 4, 4}, {wedgeVertical, 6, 4}, {wedgeHorizontal, 4, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeHorizontal, 4, 2}, {wedgeHorizontal, 4, 6}, {wedgeVertical, 2, 4}, {wedgeVertical, 6, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
}
