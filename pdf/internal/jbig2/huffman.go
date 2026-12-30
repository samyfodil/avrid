package jbig2

// line is a Huffman table line (T.88 §B.2): prefix length, range length
// and the range's low value.
type line struct{ pref, rng, low int }

// huffTable is a Huffman table whose lines are its ordinary lines, then
// its lower range line, its upper range line and, if oob, its OOB line.
// A table with no lower range has a placeholder line of prefix 0 there.
type huffTable struct {
	oob   bool
	lines []line
	// Canonical codes (T.88 §B.3): per prefix length, the first code, how
	// many lines have it, and where they start in byLen.
	first, count, start []int
	byLen               []int
	maxLen              int
}

func newHuffTable(oob bool, lines []line) (*huffTable, bool) {
	t := &huffTable{oob: oob, lines: lines}
	for _, l := range lines {
		t.maxLen = max(t.maxLen, l.pref)
	}
	n := t.maxLen + 1
	t.count = make([]int, n)
	for _, l := range lines {
		t.count[l.pref]++
	}
	t.count[0] = 0
	t.first = make([]int, n)
	t.start = make([]int, n)
	code, next := 0, 0
	for k := 1; k < n; k++ {
		code = (code + t.count[k-1]) << 1
		if code > 0xffffffff {
			return nil, false
		}
		t.first[k], t.start[k] = code, next
		next += t.count[k]
	}
	t.byLen = make([]int, next)
	filled := make([]int, n)
	for i, l := range lines {
		if l.pref == 0 {
			continue
		}
		t.byLen[t.start[l.pref]+filled[l.pref]] = i
		filled[l.pref]++
	}
	return t, true
}

const (
	huffOK = iota
	huffOOB
	huffErr
)

// decode decodes a value, reading prefix bits one at a time, as PDFium's
// CJBig2_HuffmanDecoder::DecodeAValue.
func (t *huffTable) decode(s *stream) (int, int) {
	code := 0
	for k := 1; k <= t.maxLen; k++ {
		b, ok := s.readBit()
		if !ok {
			return 0, huffErr
		}
		code = code<<1 | b
		if code > 0xffffffff {
			return 0, huffErr
		}
		if code < t.first[k] || code-t.first[k] >= t.count[k] {
			continue
		}
		i := t.byLen[t.start[k]+code-t.first[k]]
		if t.oob && i == len(t.lines)-1 {
			return 0, huffOOB
		}
		v, ok := s.bits(t.lines[i].rng)
		if !ok {
			return 0, huffErr
		}
		lower := len(t.lines) - 2
		if t.oob {
			lower--
		}
		if i == lower {
			return t.lines[i].low - v, huffOK
		}
		return t.lines[i].low + v, huffOK
	}
	return 0, huffErr
}

// Standard Huffman tables B.1 to B.15 (T.88 Annex B, Tables B.1 to B.15).
var stdLines = [16]struct {
	oob   bool
	lines []line
}{
	1: {false, []line{{1, 4, 0}, {2, 8, 16}, {3, 16, 272}, {0, 32, -1}, {3, 32, 65808}}},
	2: {true, []line{{1, 0, 0}, {2, 0, 1}, {3, 0, 2}, {4, 3, 3}, {5, 6, 11}, {0, 32, -1}, {6, 32, 75}, {6, 0, 0}}},
	3: {true, []line{{8, 8, -256}, {1, 0, 0}, {2, 0, 1}, {3, 0, 2}, {4, 3, 3}, {5, 6, 11}, {8, 32, -257}, {7, 32, 75}, {6, 0, 0}}},
	4: {false, []line{{1, 0, 1}, {2, 0, 2}, {3, 0, 3}, {4, 3, 4}, {5, 6, 12}, {0, 32, -1}, {5, 32, 76}}},
	5: {false, []line{{7, 8, -255}, {1, 0, 1}, {2, 0, 2}, {3, 0, 3}, {4, 3, 4}, {5, 6, 12}, {7, 32, -256}, {6, 32, 76}}},
	6: {false, []line{{5, 10, -2048}, {4, 9, -1024}, {4, 8, -512}, {4, 7, -256}, {5, 6, -128}, {5, 5, -64}, {4, 5, -32},
		{2, 7, 0}, {3, 7, 128}, {3, 8, 256}, {4, 9, 512}, {4, 10, 1024}, {6, 32, -2049}, {6, 32, 2048}}},
	7: {false, []line{{4, 9, -1024}, {3, 8, -512}, {4, 7, -256}, {5, 6, -128}, {5, 5, -64}, {4, 5, -32}, {4, 5, 0},
		{5, 5, 32}, {5, 6, 64}, {4, 7, 128}, {3, 8, 256}, {3, 9, 512}, {3, 10, 1024}, {5, 32, -1025}, {5, 32, 2048}}},
	8: {true, []line{{8, 3, -15}, {9, 1, -7}, {8, 1, -5}, {9, 0, -3}, {7, 0, -2}, {4, 0, -1}, {2, 1, 0}, {5, 0, 2},
		{6, 0, 3}, {3, 4, 4}, {6, 1, 20}, {4, 4, 22}, {4, 5, 38}, {5, 6, 70}, {5, 7, 134}, {6, 7, 262}, {7, 8, 390},
		{6, 10, 646}, {9, 32, -16}, {9, 32, 1670}, {2, 0, 0}}},
	9: {true, []line{{8, 4, -31}, {9, 2, -15}, {8, 2, -11}, {9, 1, -7}, {7, 1, -5}, {4, 1, -3}, {3, 1, -1}, {3, 1, 1},
		{5, 1, 3}, {6, 1, 5}, {3, 5, 7}, {6, 2, 39}, {4, 5, 43}, {4, 6, 75}, {5, 7, 139}, {5, 8, 267}, {6, 8, 523},
		{7, 9, 779}, {6, 11, 1291}, {9, 32, -32}, {9, 32, 3339}, {2, 0, 0}}},
	10: {true, []line{{7, 4, -21}, {8, 0, -5}, {7, 0, -4}, {5, 0, -3}, {2, 2, -2}, {5, 0, 2}, {6, 0, 3}, {7, 0, 4},
		{8, 0, 5}, {2, 6, 6}, {5, 5, 70}, {6, 5, 102}, {6, 6, 134}, {6, 7, 198}, {6, 8, 326}, {6, 9, 582}, {6, 10, 1094},
		{7, 11, 2118}, {8, 32, -22}, {8, 32, 4166}, {2, 0, 0}}},
	11: {false, []line{{1, 0, 1}, {2, 1, 2}, {4, 0, 4}, {4, 1, 5}, {5, 1, 7}, {5, 2, 9}, {6, 2, 13}, {7, 2, 17},
		{7, 3, 21}, {7, 4, 29}, {7, 5, 45}, {7, 6, 77}, {0, 32, 0}, {7, 32, 141}}},
	12: {false, []line{{1, 0, 1}, {2, 0, 2}, {3, 1, 3}, {5, 0, 5}, {5, 1, 6}, {6, 1, 8}, {7, 0, 10}, {7, 1, 11},
		{7, 2, 13}, {7, 3, 17}, {7, 4, 25}, {8, 5, 41}, {0, 32, 0}, {8, 32, 73}}},
	13: {false, []line{{1, 0, 1}, {3, 0, 2}, {4, 0, 3}, {5, 0, 4}, {4, 1, 5}, {3, 3, 7}, {6, 1, 15}, {6, 2, 17},
		{6, 3, 21}, {6, 4, 29}, {6, 5, 45}, {7, 6, 77}, {0, 32, 0}, {7, 32, 141}}},
	14: {false, []line{{3, 0, -2}, {3, 0, -1}, {1, 0, 0}, {3, 0, 1}, {3, 0, 2}, {0, 32, -3}, {0, 32, 3}}},
	15: {false, []line{{7, 4, -24}, {6, 2, -8}, {5, 1, -4}, {4, 0, -2}, {3, 0, -1}, {1, 0, 0}, {3, 0, 1}, {4, 0, 2},
		{5, 1, 3}, {6, 2, 5}, {7, 4, 9}, {7, 32, -25}, {7, 32, 25}}},
}

var stdTables [16]*huffTable

func init() {
	for i := 1; i < 16; i++ {
		stdTables[i], _ = newHuffTable(stdLines[i].oob, stdLines[i].lines)
	}
}

// parseTable reads a code table segment (T.88 §7.4.13, §B.2).
func parseTable(s *stream) (*huffTable, bool) {
	f, ok := s.u8()
	if !ok {
		return nil, false
	}
	oob := f&1 != 0
	ps, rs := (f>>1&7)+1, (f>>4&7)+1
	lo32, ok1 := s.u32()
	hi32, ok2 := s.u32()
	low, high := int(int32(lo32)), int(int32(hi32))
	if !ok1 || !ok2 || low > high {
		return nil, false
	}
	var lines []line
	cur := low
	for {
		p, ok1 := s.bits(ps)
		r, ok2 := s.bits(rs)
		if !ok1 || !ok2 || r >= 32 || len(lines) > 1<<16 {
			return nil, false
		}
		lines = append(lines, line{p, r, cur})
		cur += 1 << r
		if cur > 1<<31-1 {
			return nil, false
		}
		if cur >= high {
			break
		}
	}
	p, ok := s.bits(ps)
	if !ok || low == -1<<31 {
		return nil, false
	}
	lines = append(lines, line{p, 32, low - 1})
	if p, ok = s.bits(ps); !ok {
		return nil, false
	}
	lines = append(lines, line{p, 32, high})
	if oob {
		if p, ok = s.bits(ps); !ok {
			return nil, false
		}
		lines = append(lines, line{p, 0, 0})
	}
	return newHuffTable(oob, lines)
}

// lengthTable is a table of values 0 to len(lengths)-1 with those prefix
// lengths, as text regions code symbol IDs (T.88 §7.4.3.1.7).
func lengthTable(lengths []int) (*huffTable, bool) {
	lines := make([]line, len(lengths)+2)
	for i, n := range lengths {
		lines[i] = line{n, 0, i}
	}
	return newHuffTable(false, lines)
}
