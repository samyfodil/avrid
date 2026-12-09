package font

// Reading the OpenType layout tables, GSUB, GPOS and GDEF, in place: every
// read is bounds checked, a table that is cut short reading as zeros.

// u32 is the big-endian uint32 at off in b, or 0 past its end.
func u32(b []byte, off int) int {
	return u16(b, off)<<16 | u16(b, off+2)
}

// layoutTable is a GSUB or GPOS table.
type layoutTable struct {
	scripts, features, lookups []byte
	nLookups                   int
	variations                 []byte // the FeatureVariations table
	subst                      []byte // its feature table substitution at the font's location
}

func parseLayout(t []byte) layoutTable {
	if u16(t, 0) != 1 {
		return layoutTable{}
	}
	l := layoutTable{scripts: sub(t, u16(t, 4)), features: sub(t, u16(t, 6)), lookups: sub(t, u16(t, 8))}
	l.nLookups = min(u16(l.lookups, 0), max(len(l.lookups)-2, 0)/2)
	if u16(t, 2) >= 1 && len(t) >= 14 {
		if off := int(be.Uint32(t[10:])); off > 0 && off < len(t) {
			l.variations = t[off:]
		}
	}
	l.vary(nil)
	return l
}

// vary picks the feature table substitution of the first of the
// FeatureVariations records whose conditions coords meet, as HarfBuzz's
// find_index.
func (l *layoutTable) vary(coords []int16) {
	l.subst = nil
	v := l.variations
	if len(v) < 8 {
		return
	}
	n := int(be.Uint32(v[4:]))
	for i := range n {
		r := 8 + 8*i
		if r+8 > len(v) {
			return
		}
		cs, fs := int(be.Uint32(v[r:])), int(be.Uint32(v[r+4:]))
		if cs >= len(v) || fs >= len(v) || !conditionsMet(v[cs:], cs == 0, coords) {
			continue
		}
		if fs != 0 {
			l.subst = v[fs:]
		}
		return
	}
}

// conditionsMet reports whether coords meet every condition of condition
// set s, as HarfBuzz's ConditionSet::evaluate; none, for a null set.
func conditionsMet(s []byte, null bool, coords []int16) bool {
	if null {
		return true
	}
	for i := range u16(s, 0) {
		c := sub(s, int(u32(s, 2+4*i)))
		if u16(c, 0) != 1 || len(c) < 8 {
			return false
		}
		var x int16
		if a := u16(c, 2); a < len(coords) {
			x = coords[a]
		}
		if x < int16(u16(c, 4)) || x > int16(u16(c, 6)) {
			return false
		}
	}
	return true
}

func (l *layoutTable) present() bool { return l.lookups != nil || l.scripts != nil }

// findRecord is the index of tag in a tag-sorted list of records of size
// size after a count at b, or -1.
func findRecord(b []byte, size int, t uint32) int {
	n := min(u16(b, 0), max(len(b)-2, 0)/size)
	lo, hi := 0, n
	for lo < hi {
		m := (lo + hi) / 2
		switch v := uint32(u32(b, 2+size*m)); {
		case t < v:
			hi = m
		case t > v:
			lo = m + 1
		default:
			return m
		}
	}
	return -1
}

// script is the script table at index i, or nil.
func (l *layoutTable) script(i int) []byte {
	if i < 0 {
		return nil
	}
	return sub(l.scripts, u16(l.scripts, 2+6*i+4))
}

// langSys is language system i of script s, its default one if i is -1.
func langSys(s []byte, i int) []byte {
	if i < 0 {
		return sub(s, u16(s, 0))
	}
	return sub(s, u16(s, 2+6*i+4))
}

func (l *layoutTable) featureCount() int {
	return min(u16(l.features, 0), max(len(l.features)-2, 0)/6)
}

func (l *layoutTable) featureTag(i int) uint32 {
	return uint32(u32(l.features, 2+6*i))
}

// featureLookups is the lookup index list of feature i: a count, then
// the indices.
func (l *layoutTable) featureLookups(i int) []byte {
	f := sub(l.features, u16(l.features, 2+6*i+4))
	if s := l.subst; s != nil {
		lo, hi := 0, min(u16(s, 4), max(len(s)-6, 0)/6)
		for lo < hi {
			m := (lo + hi) / 2
			switch fi := u16(s, 6+6*m); {
			case i < fi:
				hi = m
			case i > fi:
				lo = m + 1
			default:
				if alt := sub(s, int(u32(s, 6+6*m+2))); alt != nil {
					f = alt
				}
				lo = hi
			}
		}
	}
	return sub(f, 2)
}

// lookup is lookup i.
func (l *layoutTable) lookup(i int) []byte {
	if i < 0 || i >= l.nLookups {
		return nil
	}
	return sub(l.lookups, u16(l.lookups, 2+2*i))
}

// Lookup flags.
const (
	lfRightToLeft         = 0x0001
	lfIgnoreBase          = 0x0002
	lfIgnoreLigatures     = 0x0004
	lfIgnoreMarks         = 0x0008
	lfIgnoreFlags         = 0x000e
	lfUseMarkFilteringSet = 0x0010
	lfMarkAttachmentType  = 0xff00
)

// lookupProps is lookup lk's flag with, if it uses one, its mark filtering
// set in the high half.
func lookupProps(lk []byte) uint32 {
	flag := uint32(u16(lk, 2))
	if flag&lfUseMarkFilteringSet != 0 {
		flag |= uint32(u16(lk, 6+2*u16(lk, 4))) << 16
	}
	return flag
}

// Glyph properties, as GDEF classes them, and what substitution did.
const (
	gpBase        = 0x02
	gpLigature    = 0x04
	gpMark        = 0x08
	gpSubstituted = 0x10
	gpLigated     = 0x20
	gpMultiplied  = 0x40
	gpPreserve    = gpSubstituted | gpLigated | gpMultiplied
)

// gdef is the GDEF table's glyph classes and mark sets.
type gdef struct {
	classes, markClasses, markSets []byte
	store                          []byte // the item variation store of GPOS's device deltas
}

func parseGDEF(t []byte) gdef {
	if u16(t, 0) != 1 {
		return gdef{}
	}
	g := gdef{classes: sub(t, u16(t, 4)), markClasses: sub(t, u16(t, 10))}
	if u16(t, 2) >= 2 {
		g.markSets = sub(t, u16(t, 12))
	}
	if u16(t, 2) >= 3 && len(t) >= 18 {
		if off := int(be.Uint32(t[14:])); off > 0 && off < len(t) {
			g.store = t[off:]
		}
	}
	return g
}

func (g *gdef) props(gl int) uint16 {
	switch class(g.classes, gl) {
	case 1:
		return gpBase
	case 2:
		return gpLigature
	case 3:
		return gpMark | uint16(class(g.markClasses, gl))<<8
	}
	return 0
}

func (g *gdef) markSetCount() int {
	if u16(g.markSets, 0) != 1 {
		return 0
	}
	return min(u16(g.markSets, 2), max(len(g.markSets)-4, 0)/4)
}

func (g *gdef) markSetCovers(set, gl int) bool {
	if set >= g.markSetCount() {
		return false
	}
	return coverage(sub(g.markSets, u32(g.markSets, 4+4*set)), gl) >= 0
}

// anchor is anchor table a's point, in font units, moved by its device
// tables' variation deltas at f's location as HarfBuzz moves it.
func (f *Font) anchor(a []byte) (float32, float32) {
	fm := u16(a, 0)
	if fm < 1 || fm > 3 {
		return 0, 0
	}
	x, y := float32(int16(u16(a, 2))), float32(int16(u16(a, 4)))
	if fm == 3 && f.coords != nil {
		x += f.deviceDelta(sub(a, u16(a, 6)))
		y += f.deviceDelta(sub(a, u16(a, 8)))
	}
	return x, y
}
