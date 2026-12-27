package h264

// Macroblock and sub-macroblock type bits, as FFmpeg's MB_TYPE_* lay
// them out.
const (
	mbIntra4x4   = 0x1
	mbIntra16x16 = 0x2
	mbIntraPCM   = 0x4
	mb16x16      = 0x8
	mb16x8       = 0x10
	mb8x16       = 0x20
	mb8x8        = 0x40
	mbInterlaced = 0x80
	mbDirect2    = 0x100
	mbSkip       = 0x800
	mbP0L0       = 0x1000
	mbP1L0       = 0x2000
	mbP0L1       = 0x4000
	mbP1L1       = 0x8000
	mbL0         = mbP0L0 | mbP1L0
	mbL1         = mbP0L1 | mbP1L1
	mbL0L1       = mbL0 | mbL1
	mbRef0       = 0x10000
	mb8x8DCT     = 0x1000000
	mbIntra      = mbIntra4x4 | mbIntra16x16 | mbIntraPCM
)

// usesList is IS_DIR: whether partition part of a macroblock or
// sub-macroblock of type t predicts from list l.
func usesList(t uint32, part, l int) bool { return t&(mbP0L0<<(part+2*l)) != 0 }

type mbInfo struct {
	typ   uint32
	parts int
}

var (
	pMbTypes = [5]mbInfo{
		{mb16x16 | mbP0L0, 1},
		{mb16x8 | mbP0L0 | mbP1L0, 2},
		{mb8x16 | mbP0L0 | mbP1L0, 2},
		{mb8x8 | mbP0L0 | mbP1L0, 4},
		{mb8x8 | mbP0L0 | mbP1L0 | mbRef0, 4},
	}
	pSubTypes = [4]mbInfo{
		{mb16x16 | mbP0L0, 1},
		{mb16x8 | mbP0L0, 2},
		{mb8x16 | mbP0L0, 2},
		{mb8x8 | mbP0L0, 4},
	}
	bMbTypes = [23]mbInfo{
		{mbDirect2 | mbL0L1, 1},
		{mb16x16 | mbP0L0, 1},
		{mb16x16 | mbP0L1, 1},
		{mb16x16 | mbP0L0 | mbP0L1, 1},
		{mb16x8 | mbP0L0 | mbP1L0, 2},
		{mb8x16 | mbP0L0 | mbP1L0, 2},
		{mb16x8 | mbP0L1 | mbP1L1, 2},
		{mb8x16 | mbP0L1 | mbP1L1, 2},
		{mb16x8 | mbP0L0 | mbP1L1, 2},
		{mb8x16 | mbP0L0 | mbP1L1, 2},
		{mb16x8 | mbP0L1 | mbP1L0, 2},
		{mb8x16 | mbP0L1 | mbP1L0, 2},
		{mb16x8 | mbP0L0 | mbP1L0 | mbP1L1, 2},
		{mb8x16 | mbP0L0 | mbP1L0 | mbP1L1, 2},
		{mb16x8 | mbP0L1 | mbP1L0 | mbP1L1, 2},
		{mb8x16 | mbP0L1 | mbP1L0 | mbP1L1, 2},
		{mb16x8 | mbP0L0 | mbP0L1 | mbP1L0, 2},
		{mb8x16 | mbP0L0 | mbP0L1 | mbP1L0, 2},
		{mb16x8 | mbP0L0 | mbP0L1 | mbP1L1, 2},
		{mb8x16 | mbP0L0 | mbP0L1 | mbP1L1, 2},
		{mb16x8 | mbP0L0 | mbP0L1 | mbP1L0 | mbP1L1, 2},
		{mb8x16 | mbP0L0 | mbP0L1 | mbP1L0 | mbP1L1, 2},
		{mb8x8 | mbP0L0 | mbP0L1 | mbP1L0 | mbP1L1, 4},
	}
	bSubTypes = [13]mbInfo{
		{mbDirect2, 1},
		{mb16x16 | mbP0L0, 1},
		{mb16x16 | mbP0L1, 1},
		{mb16x16 | mbP0L0 | mbP0L1, 1},
		{mb16x8 | mbP0L0 | mbP1L0, 2},
		{mb8x16 | mbP0L0 | mbP1L0, 2},
		{mb16x8 | mbP0L1 | mbP1L1, 2},
		{mb8x16 | mbP0L1 | mbP1L1, 2},
		{mb16x8 | mbP0L0 | mbP0L1 | mbP1L0 | mbP1L1, 2},
		{mb8x16 | mbP0L0 | mbP0L1 | mbP1L0 | mbP1L1, 2},
		{mb8x8 | mbP0L0 | mbP1L0, 4},
		{mb8x8 | mbP0L1 | mbP1L1, 4},
		{mb8x8 | mbP0L0 | mbP0L1 | mbP1L0 | mbP1L1, 4},
	}
	golombIntraCBP = [48]uint8{
		47, 31, 15, 0, 23, 27, 29, 30, 7, 11, 13, 14, 39, 43, 45, 46,
		16, 3, 5, 10, 12, 19, 21, 26, 28, 35, 37, 42, 44, 1, 2, 4,
		8, 17, 18, 20, 24, 6, 9, 22, 25, 32, 33, 34, 36, 40, 38, 41,
	}
	golombInterCBP = [48]uint8{
		0, 16, 1, 2, 4, 8, 32, 3, 5, 10, 12, 15, 47, 7, 11, 13,
		14, 6, 9, 31, 35, 37, 42, 44, 33, 34, 36, 40, 39, 43, 45, 46,
		17, 18, 20, 24, 19, 21, 26, 28, 23, 27, 29, 30, 22, 25, 38, 41,
	}
	golombIntraCBPGray = [16]uint8{15, 0, 7, 11, 13, 14, 3, 5, 10, 12, 1, 2, 4, 8, 6, 9}
	golombInterCBPGray = [16]uint8{0, 1, 2, 4, 8, 3, 5, 10, 12, 15, 7, 11, 13, 14, 6, 9}
)

// The caches of a macroblock and its neighbours: 8 entries a row, the
// row above the macroblock first; block (x, y) is at c8(x, y), its left
// neighbour column at x = -1.
const (
	refNA     = -2 // FFmpeg's PART_NOT_AVAILABLE
	refUnused = -1 // LIST_NOT_USED
)

func c8(x, y int) int { return (y+1)*8 + x + 4 }

// scan8 is c8 of each 4×4 luma block in decoding order.
var scan8 = [16]uint8{
	12, 13, 20, 21, 14, 15, 22, 23, 28, 29, 36, 37, 30, 31, 38, 39,
}

// slice is the state of the slice being decoded.
type slice struct {
	sh       sliceHeader
	refList  [2][48]ref
	num      int32
	qp       int
	qpc      [2]int
	lastDQ   int
	skipRun  int
	mbX, mbY int
	addr     int
	mbField  bool
	mbaff    bool
	pic      *picture
	mbW      int

	cab      cabac
	ctx      [1024]uint8
	prevSkip bool // FFmpeg's prev_mb_skipped and next_mb_skipped
	nextSkip bool

	// The macroblock being decoded.
	typ                                                      uint32
	cbp                                                      int
	cbpHi                                                    int // what cbp_table holds beyond cbp
	leftCBP, topCBP                                          int // CABAC: the cbp of the neighbours
	leftBot                                                  int // the left neighbour of the lower half
	leftBotType                                              uint32
	leftOpt                                                  int    // which leftRows maps the left neighbours' rows
	leftBlock                                                [2]int // the shift of their cbp bits, for CABAC
	topLeftMid                                               bool   // FFmpeg's topleft_partition 0
	nbTransform                                              int    // how many neighbours use the 8×8 transform
	sub                                                      [4]uint32
	subParts                                                 [4]int
	i16                                                      int      // Intra16x16PredMode
	i16Mode                                                  int      // and as FFmpeg numbers it, once checked
	i4Mode                                                   [16]int8 // the checked intra 4×4 or 8×8 modes in decoding order
	chromaPred                                               int
	chromaMode                                               int  // the checked chroma mode
	leftSamplesTop, leftSamplesBot                           bool // the left samples of each half of the macroblock
	transform8                                               bool
	left, top, topLeft, topRight                             int // neighbour addresses, -1 if unavailable
	leftType, topType, topLeftType, topRightType             uint32
	topSamples, leftSamples, topRightSamples, topLeftSamples bool

	refCache [2][40]int8
	mvCache  [2][40]mvec
	mvdCache [2][40][2]uint8
	nzCache  [3][40]uint8
	i4Cache  [40]int8
	dirCache [40]uint8

	coef [3][256]int32
	dc   [3][16]int32
	dcNZ [3]int

	directType     uint32           // the type a direct macroblock takes
	implicit       [48][48][2]int16 // implicit bi-prediction weights
	useImplicit    bool
	distScale      [32]int
	distScaleField [2][32]int
	mapCol         [2][48]int
	mapColField    [2][2][48]int
	colParity      int
	colFieldOff    int
}

// ensureTables sizes the per-macroblock tables of the current picture.
func (d *Decoder) ensureTables() {
	mbs := d.mbW * d.mbH
	if len(d.sliceTable) == mbs {
		return
	}
	d.sliceTable = allocSlice[int32](d, mbs)
	d.qpTab = allocSlice[uint8](d, mbs)
	d.cbpTab = allocSlice[uint16](d, mbs)
	d.nzTab = allocSlice[uint8](d, 48*mbs)
	d.i4Tab = allocSlice[int8](d, 16*mbs)
	d.chromaTab = allocSlice[uint8](d, mbs)
	d.mvdTab = allocSlice[[2]uint8](d, 2*16*mbs)
	d.dirTab = allocSlice[uint8](d, 4*mbs)
}
