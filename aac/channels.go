package aac

// Syntactic element types (Table 4.85).
const (
	typeSCE = iota
	typeCPE
	typeCCE
	typeLFE
	typeDSE
	typePCE
	typeFIL
	typeEND
)

// Channel positions of a layout map entry.
const (
	chOff = iota
	chFront
	chSide
	chBack
	chLFE
	chCC
)

// Output configuration states (enum OCStatus).
const (
	ocNone = iota
	ocTrialPCE
	ocTrialFrame
	ocGlobalHdr
	ocLocked
)

const (
	maxChannels = 64
	maxElemID   = 64
	maxTags     = maxElemID * 4
)

// FFmpeg's AVChannel numbers.
const (
	chanNone   = -1
	chanUnused = 0x200

	chanFL, chanFR, chanFC, chanLFE, chanBL, chanBR, chanFLC, chanFRC, chanBC, chanSL, chanSR = 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10
	chanTC, chanTFL, chanTFC, chanTFR, chanTBL, chanTBC, chanTBR                              = 11, 12, 13, 14, 15, 16, 17
	chanLFE2, chanTSL, chanTSR, chanBFC, chanBFL, chanBFR                                     = 35, 36, 37, 38, 39, 40
)

// layout22p2 is AV_CH_LAYOUT_22POINT2.
const layout22p2 = 1<<chanFL | 1<<chanFR | 1<<chanFC | 1<<chanLFE | 1<<chanBL | 1<<chanBR |
	1<<chanFLC | 1<<chanFRC | 1<<chanBC | 1<<chanSL | 1<<chanSR | 1<<chanTC | 1<<chanTFL |
	1<<chanTFC | 1<<chanTFR | 1<<chanTBL | 1<<chanTBC | 1<<chanTBR | 1<<chanLFE2 |
	1<<chanTSL | 1<<chanTSR | 1<<chanBFC | 1<<chanBFL | 1<<chanBFR

// tagsPerConfig and defaultLayouts are ff_tags_per_config and
// ff_aac_channel_layout_map: the elements of each channelConfiguration.
var tagsPerConfig = [16]int{0, 1, 1, 2, 3, 3, 4, 5, 0, 0, 0, 5, 5, 16, 5, 0}

var defaultLayouts = [16][16][3]uint8{
	{{typeSCE, 0, chFront}},
	{{typeCPE, 0, chFront}},
	{{typeSCE, 0, chFront}, {typeCPE, 0, chFront}},
	{{typeSCE, 0, chFront}, {typeCPE, 0, chFront}, {typeSCE, 1, chBack}},
	{{typeSCE, 0, chFront}, {typeCPE, 0, chFront}, {typeCPE, 1, chBack}},
	{{typeSCE, 0, chFront}, {typeCPE, 0, chFront}, {typeCPE, 1, chBack}, {typeLFE, 0, chLFE}},
	{{typeSCE, 0, chFront}, {typeCPE, 0, chFront}, {typeCPE, 1, chFront}, {typeCPE, 2, chBack}, {typeLFE, 0, chLFE}},
	{},
	{},
	{},
	{{typeSCE, 0, chFront}, {typeCPE, 0, chFront}, {typeCPE, 1, chBack}, {typeSCE, 1, chBack}, {typeLFE, 0, chLFE}},
	{{typeSCE, 0, chFront}, {typeCPE, 0, chFront}, {typeCPE, 1, chBack}, {typeCPE, 2, chBack}, {typeLFE, 0, chLFE}},
	{
		{typeSCE, 0, chFront}, {typeCPE, 0, chFront}, {typeCPE, 1, chFront}, {typeCPE, 2, chBack},
		{typeCPE, 3, chBack}, {typeSCE, 1, chBack}, {typeLFE, 0, chLFE}, {typeLFE, 1, chLFE},
		{typeSCE, 2, chFront}, {typeCPE, 4, chFront}, {typeCPE, 5, chSide}, {typeSCE, 3, chSide},
		{typeCPE, 6, chBack}, {typeSCE, 4, chBack}, {typeSCE, 5, chFront}, {typeCPE, 7, chFront},
	},
	{{typeSCE, 0, chFront}, {typeCPE, 0, chFront}, {typeCPE, 1, chBack}, {typeLFE, 0, chLFE}, {typeCPE, 2, chFront}},
	{},
}

// channelMap is ff_aac_channel_map: the channels of each position, by
// height layer.
var channelMap = [3][4][6]int{
	{
		{chanFC, chanFLC, chanFRC, chanFL, chanFR, chanNone},
		{chanUnused, chanNone, chanNone, chanNone, chanNone, chanNone},
		{chanUnused, chanSL, chanSR, chanBL, chanBR, chanBC},
		{chanLFE, chanLFE2, chanNone, chanNone, chanNone, chanNone},
	},
	{
		{chanTFC, chanNone, chanNone, chanTFL, chanTFR, chanNone},
		{chanUnused, chanTSL, chanTSR, chanNone, chanNone, chanTC},
		{chanUnused, chanNone, chanNone, chanTBL, chanTBR, chanTBC},
		{chanNone, chanNone, chanNone, chanNone, chanNone, chanNone},
	},
	{
		{chanBFC, chanNone, chanNone, chanBFL, chanBFR, chanNone},
		{chanNone, chanNone, chanNone, chanNone, chanNone, chanNone},
		{chanNone, chanNone, chanNone, chanNone, chanNone, chanNone},
		{chanNone, chanNone, chanNone, chanNone, chanNone, chanNone},
	},
}

// outputConfig is OutputConfiguration.
type outputConfig struct {
	m4ac      m4aConfig
	layoutMap [maxTags][3]uint8
	tags      int
	// layout is the channel mask, 0 for channels in no known order.
	layout   uint64
	channels int
	status   int
}

func countChannels(layout [][3]uint8) int {
	n := 0
	for _, e := range layout {
		if e[2] != chOff && e[2] != chCC {
			n++
			if e[0] == typeCPE {
				n++
			}
		}
	}
	return n
}

// defaultChannelConfig is ff_aac_set_default_channel_config.
func defaultChannelConfig(layout *[maxTags][3]uint8, config int) (int, error) {
	if config < 1 || config > 7 && config < 11 || config > 14 {
		return 0, errInvalid
	}
	tags := tagsPerConfig[config]
	copy(layout[:], defaultLayouts[config-1][:tags])
	// FFmpeg takes channelConfiguration 7 for 7.1 with its second front
	// pair at the sides, as encoders write it.
	if config == 7 {
		layout[2][2] = chBack
	}
	return tags, nil
}

type elemChannel struct {
	pos            uint64
	synEle, elemID uint8
	aacPos         uint8
}

func countPairedChannels(layout [][3]uint8, pos, current int) int {
	n, firstCPE, parity := 0, false, false
	for i := current; i < len(layout); i++ {
		if int(layout[i][2]) != pos {
			break
		}
		if layout[i][0] == typeCPE {
			if parity {
				if pos == chFront && !firstCPE {
					parity = false
				} else {
					return -1
				}
			}
			n += 2
			firstCPE = true
		} else {
			n++
			if pos != chLFE {
				parity = !parity
			}
		}
	}
	if parity && pos == chFront && firstCPE {
		return -1
	}
	return n
}

func chanBit(c int) uint64 { return 1 << uint(c&63) }

// assignChannels is assign_channels.
func assignChannels(e2c []elemChannel, layout [][3]uint8, mask *uint64, layer, pos int, current *int) bool {
	i := *current
	n := countPairedChannels(layout, pos, i)
	if n < 0 || n > 5 {
		return true
	}
	m := &channelMap[layer][pos-1]
	put := func(i, c int) {
		e2c[i] = elemChannel{chanBit(c), layout[i][0], layout[i][1], uint8(pos)}
		*mask |= e2c[i].pos
	}
	if pos == chLFE {
		for j := 0; n > 0; j, n = j+1, n-1 {
			if m[j] == chanNone {
				return false
			}
			put(i, m[j])
			i++
		}
		*current = i
		return true
	}
	for n&1 != 0 {
		if m[0] == chanNone {
			return false
		}
		if m[0] == chanUnused {
			break
		}
		put(i, m[0])
		i++
		n--
	}
	j := 1
	if pos != chSide && n <= 3 {
		j = 3
	}
	for n >= 2 {
		if m[j] == chanNone || m[j+1] == chanNone {
			return false
		}
		left, right := chanBit(m[j]), chanBit(m[j+1])
		if layout[i][0] == typeCPE {
			e2c[i] = elemChannel{left | right, typeCPE, layout[i][1], uint8(pos)}
			*mask |= left | right
			i++
		} else {
			e2c[i] = elemChannel{left, typeSCE, layout[i][1], uint8(pos)}
			e2c[i+1] = elemChannel{right, typeSCE, layout[i+1][1], uint8(pos)}
			*mask |= left | right
			i += 2
		}
		j += 2
		n -= 2
	}
	for n&1 != 0 {
		if m[5] == chanNone {
			return false
		}
		put(i, m[5])
		i++
		n--
	}
	if n != 0 {
		return false
	}
	*current = i
	return true
}

// sniffChannelOrder is sniff_channel_order: the layout's channel mask, the
// layout reordered to it; 0 if the positions make no known layout.
func sniffChannelOrder(layout [][3]uint8) uint64 {
	var e2c [4 * maxElemID]elemChannel
	if len(layout) > len(e2c) {
		return 0
	}
	var mask uint64
	i := 0
	for n := 0; n < 3 && i < len(layout); n++ {
		for _, pos := range [...]int{chFront, chSide, chBack, chLFE} {
			if !assignChannels(e2c[:], layout, &mask, n, pos, &i) {
				return 0
			}
		}
	}
	total := i
	if mask == layout22p2 {
		for _, s := range [...][2]int{{2, 0}, {2, 1}, {6, 2}, {4, 3}, {6, 4}, {7, 6}, {9, 8}, {11, 10}, {12, 11}} {
			e2c[s[0]], e2c[s[1]] = e2c[s[1]], e2c[s[0]]
		}
	} else {
		for n := total; n > 0; {
			next := 0
			for i := 1; i < n; i++ {
				if e2c[i-1].pos > e2c[i].pos {
					e2c[i-1], e2c[i] = e2c[i], e2c[i-1]
					next = i
				}
			}
			n = next
		}
	}
	for i := 0; i < total; i++ {
		layout[i] = [3]uint8{e2c[i].synEle, e2c[i].elemID, e2c[i].aacPos}
	}
	return mask
}
