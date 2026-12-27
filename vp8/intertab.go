package vp8

// The tables of inter frames, from RFC 6386 sections 16 to 18.

var (
	// modeContexts are the probabilities of the inter modes' tree, by the
	// weights find_near_mvs gives (vp8_mode_contexts).
	modeContexts = [6][4]uint8{
		{7, 1, 1, 143},
		{14, 18, 14, 107},
		{135, 64, 57, 68},
		{60, 56, 128, 65},
		{159, 134, 128, 34},
		{234, 188, 128, 28},
	}

	defaultYModeProb  = [4]uint8{112, 86, 140, 37}
	defaultUVModeProb = [3]uint8{162, 101, 204}
	// bModeProb are the subblock modes' probabilities in inter frames,
	// which no header changes.
	bModeProb = [9]uint8{120, 90, 79, 133, 87, 85, 80, 111, 151}

	defaultMVProb = [2][mvProbs]uint8{
		{162, 128, 225, 146, 172, 147, 214, 39, 156, 128, 129, 132, 75, 145, 178, 206, 239, 254, 254},
		{164, 128, 204, 170, 119, 235, 140, 230, 228, 128, 130, 130, 74, 148, 180, 203, 236, 254, 254},
	}
	mvUpdateProb = [2][mvProbs]uint8{
		{237, 246, 253, 253, 254, 254, 254, 254, 254, 254, 254, 254, 254, 254, 250, 250, 252, 254, 254},
		{231, 243, 245, 253, 254, 254, 254, 254, 254, 254, 254, 254, 254, 254, 251, 251, 254, 254, 254},
	}

	// subMVRefProb are the split modes' subblock reference probabilities,
	// by whether the left and above vectors are equal and zero.
	subMVRefProb = [5][3]uint8{
		{147, 136, 18}, // normal
		{223, 1, 34},   // left and above the same
		{106, 145, 1},  // left zero
		{208, 1, 1},    // left and above zero
		{179, 121, 1},  // above zero
	}

	// splitFill lists, for each split, the partition of each 4×4 block.
	splitFill = [4][16]uint8{
		{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1},
		{0, 0, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1, 0, 0, 1, 1},
		{0, 0, 1, 1, 0, 0, 1, 1, 2, 2, 3, 3, 2, 2, 3, 3},
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	}
	splitCount = [4]int{2, 2, 4, 16}
	// splitFirst is the first block of each partition.
	splitFirst = [4][16]uint8{
		{0, 8},
		{0, 2},
		{0, 2, 8, 10},
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
	}

	// sixtap are the six-tap subpixel filters by eighth of a pixel
	// (vp8_sub_pel_filters), and bilinear the two-tap ones.
	sixtap = [8][6]int32{
		{0, 0, 128, 0, 0, 0},
		{0, -6, 123, 12, -1, 0},
		{2, -11, 108, 36, -8, 1},
		{0, -9, 93, 50, -6, 0},
		{3, -16, 77, 77, -16, 3},
		{0, -6, 50, 93, -9, 0},
		{1, -8, 36, 108, -11, 2},
		{0, -1, 12, 123, -6, 0},
	}
	bilinear = [8][2]int32{
		{128, 0}, {112, 16}, {96, 32}, {80, 48}, {64, 64}, {48, 80}, {32, 96}, {16, 112},
	}
)

// The motion vector probabilities of a component (MV_CONTEXT).
const (
	mvIsShort  = 0
	mvSign     = 1
	mvShort    = 2 // 7 of the short tree
	mvLong     = 9 // 10 of the long bits
	mvProbs    = 19
	mvLongBits = 10
)
