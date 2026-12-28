package h264

// vlc is a two-level lookup table for a prefix code: the first level is
// indexed by the next bits bits; an entry of n < 0 points to a second-level
// table of -n bits at sym.
type vlc struct {
	bits int
	tab  []vlcEntry
}

type vlcEntry struct {
	sym int16
	n   int8 // code length; 0 for no code
}

// newVLC builds the table of the codes whose lengths and values are
// lens[i] and codes[i] for symbol i; codes of length 0 are absent.
func newVLC(bits int, lens, codes []uint8) vlc {
	v := vlc{bits: bits, tab: make([]vlcEntry, 1<<bits)}
	type long struct{ sym, n, code int }
	var longs []long
	for i, n := range lens {
		if n == 0 {
			continue
		}
		c := int(codes[i])
		if int(n) <= bits {
			sh := bits - int(n)
			for j := range 1 << sh {
				v.tab[c<<sh|j] = vlcEntry{int16(i), int8(n)}
			}
		} else {
			longs = append(longs, long{i, int(n), c})
		}
	}
	for len(longs) > 0 {
		prefix := longs[0].code >> (longs[0].n - bits)
		maxN := 0
		for _, l := range longs {
			if l.code>>(l.n-bits) == prefix {
				maxN = max(maxN, l.n-bits)
			}
		}
		base := len(v.tab)
		v.tab = append(v.tab, make([]vlcEntry, 1<<maxN)...)
		v.tab[prefix] = vlcEntry{int16(base), int8(-maxN)}
		rest := longs[:0]
		for _, l := range longs {
			if l.code>>(l.n-bits) != prefix {
				rest = append(rest, l)
				continue
			}
			n := l.n - bits
			c := l.code & (1<<n - 1)
			sh := maxN - n
			for j := range 1 << sh {
				v.tab[base+(c<<sh|j)] = vlcEntry{int16(l.sym), int8(n)}
			}
		}
		longs = rest
	}
	return v
}

// read decodes a symbol, or gives -1 for bits that are no code.
func (v *vlc) read(r *bitReader) int {
	b := r.peek32()
	e := v.tab[b>>(32-v.bits)]
	if e.n > 0 {
		r.pos = min(r.pos+int(e.n), r.lim)
		return int(e.sym)
	}
	if e.n == 0 {
		return -1
	}
	n := int(-e.n)
	e = v.tab[int(e.sym)+int(b<<v.bits>>(32-n))]
	if e.n == 0 {
		return -1
	}
	r.pos = min(r.pos+v.bits+int(e.n), r.lim)
	return int(e.sym)
}

var (
	coeffTokenVLC    [4]vlc
	chromaDCTokenVLC vlc
	chroma422DCVLC   vlc
	totalZerosVLC    [15]vlc
	chromaDCTZVLC    [3]vlc
	chroma422TZVLC   [7]vlc
	runVLC           [7]vlc
)

func init() {
	for i := range 4 {
		coeffTokenVLC[i] = newVLC(8, coeffTokenLen[i][:], coeffTokenBits[i][:])
	}
	chromaDCTokenVLC = newVLC(8, chromaDCTokenLen[:], chromaDCTokenBits[:])
	chroma422DCVLC = newVLC(8, chroma422DCTokenLen[:], chroma422DCTokenBits[:])
	for i := range 15 {
		totalZerosVLC[i] = newVLC(9, totalZerosLen[i][:], totalZerosBits[i][:])
	}
	for i := range 3 {
		chromaDCTZVLC[i] = newVLC(3, chromaDCTotalZerosLen[i][:], chromaDCTotalZerosBits[i][:])
	}
	for i := range 7 {
		chroma422TZVLC[i] = newVLC(5, chroma422DCTotalZerosLen[i][:], chroma422DCTotalZerosBits[i][:])
		runVLC[i] = newVLC(6, runLen[i][:], runBits[i][:])
	}
}
