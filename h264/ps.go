package h264

// sps is a sequence parameter set (7.3.2.1.1).
type sps struct {
	valid               bool
	profile, level      int
	constraints         int
	id                  int
	chromaFormat        int // chroma_format_idc
	bitDepth            int // luma and chroma, which FFmpeg requires equal
	bypass              bool
	scalingPresent      bool
	scaling4            [6][16]uint8 // in raster order
	scaling8            [6][64]uint8
	log2MaxFrameNum     int
	pocType             int
	log2MaxPocLsb       int
	deltaPicOrderZero   bool
	offsetNonRef        int32
	offsetTopToBottom   int32
	offsetRefFrame      [256]int32
	pocCycle            int
	maxRefs             int
	gapsAllowed         bool
	mbW, mbH            int // mbH in frame macroblocks
	frameMbsOnly        bool
	mbaff               bool
	direct8x8           bool
	cropL, cropR        int // in samples
	cropT, cropB        int
	vui                 bool
	colour              Colour
	sarNum, sarDen      int
	restriction         bool
	numReorder          int
	maxDecFrameBuffer   int
	timing              bool
	unitsInTick, timeSc uint32
}

// pps is a picture parameter set (7.3.2.2).
type pps struct {
	valid           bool
	id, spsID       int
	cabac           bool
	bottomPresent   bool // bottom_field_pic_order_in_frame_present_flag
	sliceGroups     int
	refIdxDefault   [2]int
	weighted        bool
	bipred          int
	initQP, initQS  int
	chromaOffset    [2]int
	deblockControl  bool
	constrainedIntr bool
	redundant       bool
	transform8x8    bool
	scalingPresent  bool
	scaling4        [6][16]uint8
	scaling8        [6][64]uint8
}

var (
	defaultScaling4 = [2][16]uint8{
		{6, 13, 13, 20, 20, 20, 28, 28, 28, 28, 32, 32, 32, 37, 37, 42},
		{10, 14, 14, 20, 20, 20, 24, 24, 24, 24, 27, 27, 27, 30, 30, 34},
	}
	defaultScaling8 = [2][64]uint8{
		{6, 10, 10, 13, 11, 13, 16, 16, 16, 16, 18, 18, 18, 18, 18, 23,
			23, 23, 23, 23, 23, 25, 25, 25, 25, 25, 25, 25, 27, 27, 27, 27,
			27, 27, 27, 27, 29, 29, 29, 29, 29, 29, 29, 31, 31, 31, 31, 31,
			31, 33, 33, 33, 33, 33, 36, 36, 36, 36, 38, 38, 38, 40, 40, 42},
		{9, 13, 13, 15, 13, 15, 17, 17, 17, 17, 19, 19, 19, 19, 19, 21,
			21, 21, 21, 21, 21, 22, 22, 22, 22, 22, 22, 22, 24, 24, 24, 24,
			24, 24, 24, 24, 25, 25, 25, 25, 25, 25, 25, 27, 27, 27, 27, 27,
			27, 28, 28, 28, 28, 28, 30, 30, 30, 30, 32, 32, 32, 33, 33, 35},
	}
)

// defaultScaling4/8 are Tables 7-3 and 7-4 in zigzag order; scaling
// lists are kept in raster order.

// scalingList reads a scaling_list (7.3.2.1.1.1) into m, in raster order,
// and reports false where it is invalid. A list not sent is fallback; one
// whose first delta makes it zero is def.
func scalingList(r *bitReader, m []uint8, def, fallback []uint8) bool {
	scan := zigzag4[:]
	if len(m) == 64 {
		scan = zigzag8[:]
	}
	if !r.flag() {
		copy(m, fallback)
		return true
	}
	last, next := 8, 8
	for i := range m {
		if next != 0 {
			d := r.se()
			if d < -128 || d > 127 {
				return false
			}
			next = (last + int(d)) & 0xff
		}
		if i == 0 && next == 0 {
			for j := range m {
				m[scan[j]] = def[j]
			}
			return true
		}
		if next != 0 {
			last = next
		}
		m[scan[i]] = uint8(last)
	}
	return true
}

// scalingMatrices reads the scaling lists of an SPS or a PPS, with the
// fall-back rules of Table 7-2, as FFmpeg's decode_scaling_matrices does.
func scalingMatrices(r *bitReader, s4 *[6][16]uint8, s8 *[6][64]uint8, fb4 [2][]uint8, fb8 [2][]uint8, eight bool, chroma444 bool) bool {
	var d4 [2][16]uint8
	var d8 [2][64]uint8
	for i := range 2 {
		for j := range 16 {
			d4[i][zigzag4[j]] = defaultScaling4[i][j]
		}
		for j := range 64 {
			d8[i][zigzag8[j]] = defaultScaling8[i][j]
		}
	}
	ok := true
	ok = ok && scalingListRaw(r, s4[0][:], defaultScaling4[0][:], fb4[0])
	ok = ok && scalingListRaw(r, s4[1][:], defaultScaling4[0][:], s4[0][:])
	ok = ok && scalingListRaw(r, s4[2][:], defaultScaling4[0][:], s4[1][:])
	ok = ok && scalingListRaw(r, s4[3][:], defaultScaling4[1][:], fb4[1])
	ok = ok && scalingListRaw(r, s4[4][:], defaultScaling4[1][:], s4[3][:])
	ok = ok && scalingListRaw(r, s4[5][:], defaultScaling4[1][:], s4[4][:])
	if eight {
		ok = ok && scalingListRaw(r, s8[0][:], defaultScaling8[0][:], fb8[0])
		ok = ok && scalingListRaw(r, s8[3][:], defaultScaling8[1][:], fb8[1])
		if chroma444 {
			ok = ok && scalingListRaw(r, s8[1][:], defaultScaling8[0][:], s8[0][:])
			ok = ok && scalingListRaw(r, s8[4][:], defaultScaling8[1][:], s8[3][:])
			ok = ok && scalingListRaw(r, s8[2][:], defaultScaling8[0][:], s8[1][:])
			ok = ok && scalingListRaw(r, s8[5][:], defaultScaling8[1][:], s8[4][:])
		}
	}
	return ok
}

// scalingListRaw is scalingList with def in zigzag order and fallback in
// raster order.
func scalingListRaw(r *bitReader, m []uint8, defZigzag, fallback []uint8) bool {
	var tmp [64]uint8
	f := tmp[:len(m)]
	copy(f, fallback)
	return scalingList(r, m, defZigzag, f)
}

// flat16 is the flat scaling list.
var flat16 = func() (f [64]uint8) {
	for i := range f {
		f[i] = 16
	}
	return
}()

// defaultRaster gives the default lists of Tables 7-3 and 7-4 in raster
// order.
func defaultRaster4(i int) []uint8 {
	var m [16]uint8
	for j := range 16 {
		m[zigzag4[j]] = defaultScaling4[i][j]
	}
	return m[:]
}

func defaultRaster8(i int) []uint8 {
	var m [64]uint8
	for j := range 64 {
		m[zigzag8[j]] = defaultScaling8[i][j]
	}
	return m[:]
}

// parseSPS reads a seq_parameter_set_rbsp, keeping to the limits
// FFmpeg's ff_h264_decode_seq_parameter_set keeps to.
func parseSPS(r *bitReader, s *sps) bool {
	*s = sps{}
	s.profile = int(r.u(8))
	for i := range 6 {
		s.constraints |= int(r.u1()) << i // constraint_set<i>_flag
	}
	r.skip(2)
	s.level = int(r.u(8))
	id := r.ue()
	if id >= 32 {
		return false
	}
	s.id = int(id)
	s.chromaFormat = 1
	s.bitDepth = 8
	for i := range s.scaling4 {
		copy(s.scaling4[i][:], flat16[:16])
	}
	for i := range s.scaling8 {
		copy(s.scaling8[i][:], flat16[:])
	}
	switch s.profile {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 144:
		cf := r.ue()
		if cf > 3 {
			return false
		}
		s.chromaFormat = int(cf)
		if cf == 3 && r.flag() {
			return false // separate_colour_plane_flag, which FFmpeg refuses
		}
		bl, bc := r.ue(), r.ue()
		if bl != bc || bl > 6 {
			return false
		}
		s.bitDepth = int(bl) + 8
		s.bypass = r.flag()
		if r.flag() {
			if !scalingMatrices(r, &s.scaling4, &s.scaling8,
				[2][]uint8{defaultRaster4(0), defaultRaster4(1)},
				[2][]uint8{defaultRaster8(0), defaultRaster8(1)}, true, s.chromaFormat == 3) {
				return false
			}
			s.scalingPresent = true
		}
	}
	lf := r.ue()
	if lf > 12 {
		return false
	}
	s.log2MaxFrameNum = int(lf) + 4
	pt := r.ue()
	switch pt {
	case 0:
		t := r.ue()
		if t > 12 {
			return false
		}
		s.log2MaxPocLsb = int(t) + 4
	case 1:
		s.deltaPicOrderZero = r.flag()
		s.offsetNonRef = r.se()
		s.offsetTopToBottom = r.se()
		n := r.ue()
		if n >= 256 {
			return false
		}
		s.pocCycle = int(n)
		for i := range s.pocCycle {
			s.offsetRefFrame[i] = r.se()
		}
		if s.offsetNonRef == -1<<31 || s.offsetTopToBottom == -1<<31 {
			return false
		}
	case 2:
	default:
		return false
	}
	s.pocType = int(pt)
	refs := r.ue()
	if refs > 16 {
		return false
	}
	s.maxRefs = int(refs)
	s.gapsAllowed = r.flag()
	w, h := r.ue(), r.ue()
	if w >= 1<<16 || h >= 1<<16 {
		return false
	}
	s.mbW, s.mbH = int(w)+1, int(h)+1
	s.frameMbsOnly = r.flag()
	if !s.frameMbsOnly {
		s.mbH *= 2
		s.mbaff = r.flag()
	}
	s.direct8x8 = r.flag()
	if r.flag() {
		l, rr, t, b := r.ue(), r.ue(), r.ue(), r.ue()
		sx, sy := 1, 2
		if s.frameMbsOnly {
			sy = 1
		}
		switch s.chromaFormat {
		case 1:
			sx, sy = 2, sy*2
		case 2:
			sx = 2
		}
		W, H := 16*s.mbW, 16*s.mbH
		if l > 1<<20 || rr > 1<<20 || t > 1<<20 || b > 1<<20 ||
			int(l+rr)*sx >= W || int(t+b)*sy >= H {
			return false
		}
		s.cropL, s.cropR = int(l)*sx, int(rr)*sx
		s.cropT, s.cropB = int(t)*sy, int(b)*sy
	}
	s.colour = Colour{Primaries: 2, Transfer: 2, Matrix: 2}
	s.vui = r.flag()
	if s.vui && !parseVUI(r, s) {
		return false
	}
	if r.over() {
		return false
	}
	s.valid = true
	return true
}

// parseVUI reads vui_parameters (E.1.1) as FFmpeg's decode_vui_parameters
// does.
func parseVUI(r *bitReader, s *sps) bool {
	if r.flag() {
		ar := r.u(8)
		if ar == 255 {
			s.sarNum, s.sarDen = int(r.u(16)), int(r.u(16))
		} else if int(ar) < len(sarTable) {
			s.sarNum, s.sarDen = sarTable[ar][0], sarTable[ar][1]
		}
	}
	if r.flag() {
		r.skip(1) // overscan_appropriate_flag
	}
	if r.flag() {
		r.skip(3) // video_format
		s.colour.FullRange = r.flag()
		if r.flag() {
			s.colour.Primaries = int(r.u(8))
			s.colour.Transfer = int(r.u(8))
			s.colour.Matrix = int(r.u(8))
		}
	}
	if r.flag() {
		r.ue()
		r.ue() // chroma_sample_loc_type
	}
	if r.u1() != 0 && r.left() < 10 {
		return true
	}
	r.pos--
	s.timing = r.flag()
	if s.timing {
		s.unitsInTick, s.timeSc = r.u(32), r.u(32)
		if s.unitsInTick == 0 || s.timeSc == 0 {
			s.timing = false
		}
		r.skip(1)
	}
	nal := r.flag()
	if nal && !hrd(r) {
		return false
	}
	vcl := r.flag()
	if vcl && !hrd(r) {
		return false
	}
	if nal || vcl {
		r.skip(1)
	}
	r.skip(1) // pic_struct_present_flag
	if r.left() <= 0 {
		return true
	}
	s.restriction = r.flag()
	if s.restriction {
		r.skip(1)
		r.ue()
		r.ue()
		r.ue()
		r.ue()
		s.numReorder = int(r.ue())
		s.maxDecFrameBuffer = int(r.ue())
		if r.over() {
			s.numReorder, s.restriction = 0, false
		}
		if s.numReorder > 16 {
			return false
		}
	}
	return true
}

func hrd(r *bitReader) bool {
	n := r.ue() + 1
	if n > 32 {
		return false
	}
	r.skip(8)
	for range n {
		r.ue()
		r.ue()
		r.skip(1)
	}
	r.skip(20)
	return true
}

var sarTable = [...][2]int{
	{0, 1}, {1, 1}, {12, 11}, {10, 11}, {16, 11}, {40, 33}, {24, 11}, {20, 11},
	{32, 11}, {80, 33}, {18, 11}, {15, 11}, {64, 33}, {160, 99}, {4, 3}, {3, 2}, {2, 1},
}

// parsePPS reads a pic_parameter_set_rbsp against the SPSs, refusing what
// FFmpeg's ff_h264_decode_picture_parameter_set refuses: slice groups
// (FMO) among them.
func parsePPS(r *bitReader, p *pps, spss *[32]sps) bool {
	*p = pps{}
	id := r.ue()
	if id >= 256 {
		return false
	}
	p.id = int(id)
	sid := r.ue()
	if sid >= 32 || !spss[sid].valid {
		return false
	}
	s := &spss[sid]
	p.spsID = int(sid)
	if s.bitDepth > 14 || s.bitDepth == 11 || s.bitDepth == 13 {
		return false
	}
	p.cabac = r.flag()
	p.bottomPresent = r.flag()
	p.sliceGroups = int(r.ue()) + 1
	if p.sliceGroups > 1 {
		return false
	}
	p.refIdxDefault[0] = int(r.ue()) + 1
	p.refIdxDefault[1] = int(r.ue()) + 1
	if p.refIdxDefault[0]-1 > 31 || p.refIdxDefault[1]-1 > 31 {
		return false
	}
	p.weighted = r.flag()
	p.bipred = int(r.u(2))
	p.initQP = int(r.se()) + 26
	p.initQS = int(r.se()) + 26
	co := r.se()
	if co < -12 || co > 12 {
		return false
	}
	p.chromaOffset = [2]int{int(co), int(co)}
	p.deblockControl = r.flag()
	p.constrainedIntr = r.flag()
	p.redundant = r.flag()
	p.scaling4, p.scaling8 = s.scaling4, s.scaling8
	// more_rbsp_data_in_pps: FFmpeg reads nothing more from the PPS of a
	// constrained Baseline, Main or Extended stream.
	if r.moreRBSP() && !((s.profile == 66 || s.profile == 77 || s.profile == 88) && s.constraints&7 != 0) {
		p.transform8x8 = r.flag()
		if r.flag() {
			fb4 := [2][]uint8{defaultRaster4(0), defaultRaster4(1)}
			fb8 := [2][]uint8{defaultRaster8(0), defaultRaster8(1)}
			if s.scalingPresent {
				fb4 = [2][]uint8{s.scaling4[0][:], s.scaling4[3][:]}
				fb8 = [2][]uint8{s.scaling8[0][:], s.scaling8[3][:]}
			}
			if !scalingMatrices(r, &p.scaling4, &p.scaling8, fb4, fb8, p.transform8x8, s.chromaFormat == 3) {
				return false
			}
			p.scalingPresent = true
		}
		c2 := r.se()
		if c2 < -12 || c2 > 12 {
			return false
		}
		p.chromaOffset[1] = int(c2)
	}
	if r.over() {
		return false
	}
	p.valid = true
	return true
}
