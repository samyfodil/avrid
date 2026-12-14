package page

import (
	"bytes"
	"sync"

	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// webFonts gives the document's font faces to style and layout: the
// families they make, for style.Env, and their faces, for
// layout.Resources. A live page's faces load as Blink's do, once text
// laid out in their family needs them. Otherwise, as Blink loads a face
// whose unicode-range leaves out some characters only for text with one
// of them, a rule whose range leaves out the space is left for layout to
// load where a rule of its family and descriptors that draws a space
// loaded: that face gives the family its metrics.
func (p *Page) webFonts(scratch *pagemem.Arena) ([]style.Family, *layout.WebFonts) {
	p.readFaces()
	f := &p.fonts
	if len(f.css)+len(f.added) == 0 {
		return nil, nil
	}
	ids := make([]uint32, 0, len(f.css)+len(f.added))
	ids = append(append(ids, f.css...), f.added...)
	ffs, oks := make([]style.FontFace, len(ids)), make([]bool, len(ids))
	for i, id := range ids {
		ffs[i], oks[i] = f.recs[id].ff, true
	}
	lazy := p.opt.cache != nil
	var families []style.Family
	var rules []layout.WebFamily
	for i, id := range ids {
		rec := f.recs[id]
		ff := &rec.ff
		family := -1
		for j, name := range families {
			if bytes.EqualFold(name.Name, ff.Family) {
				family = j
			}
		}
		if family < 0 && len(families) == style.MaxFamilies {
			continue
		}
		rule := layout.WebRule{Lo: ff.WeightLo, Hi: ff.WeightHi, Italic: ff.Italic, SLo: ff.StretchLo, SHi: ff.StretchHi, SAuto: ff.StretchAuto,
			WAuto: ff.WeightAuto, WebFace: layout.WebFace{Ranges: ff.Ranges}}
		later := lazy && rec.status == FaceUnloaded
		if j := spaceSibling(ffs, oks, i); !lazy && j >= 0 {
			later = p.loadFace(ids[j], f.recs[ids[j]]) == FaceLoaded
		}
		if later {
			rule.Load = func() (uint8, bool) { return rec.face, p.loadFace(id, rec) == FaceLoaded }
		} else {
			if p.loadFace(id, rec) != FaceLoaded {
				continue
			}
			rule.Face = rec.face
		}
		if family < 0 {
			family = len(families)
			families = append(families, style.Family{Name: bytes.ToLower(ff.Family)})
			rules = append(rules, nil)
		}
		rules[family] = append(rules[family], rule)
	}
	fonts := layout.NewWebFonts(p.fc, rules)
	for i := range families {
		if face, ok := fonts.Primary(i); ok {
			families[i].FontUnits = units(p.fc.Face(int(face)))
		}
	}
	return families, fonts
}

// spaceSibling is a rule of ffs that draws a space and has the family,
// weights and style of rule i, which draws some characters only, or -1:
// rule i is then left to load until text needs it. Rules whose weights
// are those of their font, known once it loads, have none.
func spaceSibling(ffs []style.FontFace, oks []bool, i int) int {
	f := &ffs[i]
	if style.InRanges(f.Ranges, ' ') || f.WeightAuto {
		return -1
	}
	for j := range ffs {
		g := &ffs[j]
		if oks[j] && j != i && !g.WeightAuto && style.InRanges(g.Ranges, ' ') &&
			g.WeightLo == f.WeightLo && g.WeightHi == f.WeightHi && g.Italic == f.Italic && g.StretchLo == f.StretchLo && g.StretchHi == f.StretchHi &&
			bytes.EqualFold(g.Family, f.Family) {
			return j
		}
	}
	return -1
}

// units is face f's ex, ch and cap units.
func units(f *font.Font) style.FontUnits {
	u := style.FontUnits{
		Ex:  f.XHeight / f.UnitsPerEm,
		Ch:  f.Advance(f.Index('0')) / f.UnitsPerEm,
		Cap: f.CapHeight / f.UnitsPerEm,
		Asc: f.Ascent, Desc: -f.Descent, Gap: f.LineGap, Em: f.UnitsPerEm,
	}
	if g := f.Index(0x6C34); g != 0 {
		u.Ic = f.Advance(g) / f.UnitsPerEm
	}
	if f.HasMath() {
		u.Math = true
		u.ScriptDown, _ = f.MathConstant(font.MathScriptPercentScaleDown, 0)
		u.ScriptScriptDown, _ = f.MathConstant(font.MathScriptScriptPercentScaleDown, 0)
	}
	return u
}

// builtinUnits gives the units of the built-in faces of fc, the
// process-wide cache, each worked out, and its face decompressed, the
// first time it is asked for.
func builtinUnits(fc *font.Cache) func(int) style.FontUnits {
	return func(i int) style.FontUnits {
		builtinOnce[i].Do(func() { builtin[i] = units(fc.Face(i)) })
		return builtin[i]
	}
}

var (
	builtinOnce [font.BuiltinFaces]sync.Once
	builtin     [font.BuiltinFaces]style.FontUnits
)

// unitsStale reports whether a web font family whose units lengths were
// resolved in, those of the generic family standing in for its, has its
// font now.
func (p *Page) unitsStale() bool {
	if !p.faces.Loaded() {
		return false
	}
	for i := range p.families {
		if p.families[i].StoodIn {
			if _, ok := p.faces.Primary(i); ok {
				return true
			}
		}
	}
	return false
}
