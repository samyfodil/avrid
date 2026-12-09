package font

import "sort"

const (
	ahGroupDefault = iota
	ahGroupCjk
	ahGroupIndic
)

// Blue zone flags, as skrifa's BlueZones.
const (
	ahBlueTop        = 1 << 1
	ahBlueSubTop     = 1 << 2
	ahBlueNeutral    = 1 << 3
	ahBlueAdjustment = 1 << 4
	ahBlueXHeight    = 1 << 5
	ahBlueLong       = 1 << 6
	ahBlueHorizontal = 1 << 2
	ahBlueRight      = ahBlueTop
)

type ahBlueString struct {
	chars string
	zones uint16
}

type ahScript struct {
	name        string
	group       int
	tag         string
	topToBottom bool
	stdChars    string
	blues       []ahBlueString
}

type ahStyle struct {
	script  int
	feature string
}

type ahStyleRange struct {
	first, last uint32
	style       uint16
}

// Glyph style bits, as skrifa's GlyphStyle.
const (
	ahStyleMask  = 0xFF
	ahUnassigned = ahStyleMask
	ahNonBase    = 0x100
	ahDigit      = 0x200
	ahFromGsub   = 0x8000
)

const ahUnmapped = 0xFF

// ahStyleMap matches skrifa's GlyphStyleMap: each glyph's style and the order
// styles get metrics slots in.
type ahStyleMap struct {
	styles       []uint16
	metricsMap   [len(ahStyles)]uint8
	metricsCount int
}

func (m *ahStyleMap) use(si int) {
	if m.metricsMap[si] == ahUnmapped {
		m.metricsMap[si] = uint8(m.metricsCount)
		m.metricsCount++
	}
}

func newAhStyleMap(s *ahShaper, glyphCount int) *ahStyleMap {
	m := &ahStyleMap{styles: make([]uint16, glyphCount)}
	for i := range m.styles {
		m.styles[i] = ahUnassigned
	}
	for i := range m.metricsMap {
		m.metricsMap[i] = ahUnmapped
	}
	var visited []byte
	if s.gsub != nil && s.gsub.lookupCount > 0 {
		visited = make([]byte, (s.gsub.lookupCount+7)/8)
	}
	for si := range ahStyles {
		if ahStyles[si].feature != "" && s.computeCoverage(si, false, m.styles, visited) {
			m.use(si)
		}
	}
	var last *ahStyleRange
	s.cmap.each(func(cp, g uint32) {
		if int64(g) >= int64(len(m.styles)) {
			return
		}
		st := &m.styles[g]
		if last != nil && cp >= last.first && cp <= last.last {
			ahMaybeAssign(st, last.style)
			return
		}
		i := sort.Search(len(ahStyleRanges), func(i int) bool { return ahStyleRanges[i].first >= cp })
		if i == len(ahStyleRanges) || ahStyleRanges[i].first != cp {
			i = max(i-1, 0)
		}
		r := &ahStyleRanges[i]
		if cp >= r.first && cp <= r.last {
			ahMaybeAssign(st, r.style)
			if r.style&ahStyleMask != ahUnassigned {
				m.use(int(r.style & ahStyleMask))
			}
			last = r
		}
	})
	for si := range ahStyles {
		if ahStyles[si].feature == "" && s.computeCoverage(si, false, m.styles, visited) {
			m.use(si)
		}
	}
	if s.computeCoverage(ahStyleLatn, true, m.styles, visited) {
		m.use(ahStyleLatn)
	}
	needHani := false
	for i, st := range m.styles {
		if st&ahStyleMask == ahUnassigned {
			m.styles[i] = st&^ahStyleMask | ahStyleHani
			needHani = true
		}
	}
	if needHani {
		m.use(ahStyleHani)
	}
	for r := '0'; r <= '9'; r++ {
		if g, ok := s.cmap.lookup(r); ok && int64(g) < int64(len(m.styles)) {
			m.styles[g] |= ahDigit
		}
	}
	return m
}

func ahMaybeAssign(st *uint16, other uint16) {
	if other&ahStyleMask <= *st&ahStyleMask {
		*st = *st&^ahStyleMask | other
	}
}
