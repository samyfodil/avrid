package page

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/style"
)

// FaceStatus is the status of a font face, as FontFace.status names it.
type FaceStatus uint8

const (
	FaceUnloaded FaceStatus = iota
	FaceLoading
	FaceLoaded
	FaceError
)

// FaceDescriptors is how many descriptors a FontFace has besides its
// family: font-style, font-weight, font-stretch and unicode-range, then
// those css.FontFaceMore names.
const FaceDescriptors = 12

// faceDefaults are the descriptors of a FontFace that leaves them out.
var faceDefaults = [FaceDescriptors]string{"normal", "normal", "normal", "U+0-10FFFF", "normal", "normal", "normal", "auto",
	"normal", "normal", "normal", "100%"}

// FontFace is a font face of the document, as FontFace has it: its id,
// family and descriptors, as CSS text, and status.
type FontFace struct {
	ID          uint32
	Family      string
	Descriptors [FaceDescriptors]string
	Status      FaceStatus
}

// FaceChange is a font face's status changing.
type FaceChange struct {
	ID     uint32
	Status FaceStatus
}

// fontFaces are the font faces of a document: those of the @font-face
// rules of its style sheets, kept across reads of the sheets for rules
// alike, and those its scripts made.
type fontFaces struct {
	recs map[uint32]*faceRec
	// byKey is the faces of the rules by the text of their descriptors,
	// and the number of rules before them alike.
	byKey map[uint64]uint32
	// css is the faces of the rules of the sheets as read at read, and
	// added those of the faces scripts made the document's FontFaceSet
	// has, in the order added.
	css, added []uint32
	read       uint64
	next       uint32
	changes    []FaceChange
}

// faceRec is a font face: its descriptors, the URLs of the sources of
// its font a page reads, its status, and once loaded, its font cache
// face.
type faceRec struct {
	css    bool
	ff     style.FontFace
	family string
	desc   [FaceDescriptors]string
	srcs   []string
	status FaceStatus
	face   uint8
}

// readFaces reads the faces of the @font-face rules of the style sheets
// as last read, if they were read again since.
func (p *Page) readFaces() {
	f := &p.fonts
	if f.recs == nil {
		f.recs, f.byKey = map[uint32]*faceRec{}, map[uint64]uint32{}
	}
	if f.read == p.sheetReads {
		return
	}
	f.read = p.sheetReads
	sh := &p.sheet
	base := documentBase(p.doc, &p.opt)
	keys := make(map[uint64]bool, sh.Fonts.Len())
	f.css = f.css[:0]
	for i := range sh.Fonts.Len() {
		r := sh.Fonts.At(i)
		ff, ok := style.ReadFontFace(sh, r)
		if !ok {
			continue
		}
		desc := faceText(sh, r, ff.Ranges)
		text := css.AppendTokens(nil, sh.Mem, sh.Tokens(r.Src))
		for _, d := range desc {
			text = append(append(text, 0), d...)
		}
		key := fnv(append(append(text, 0), ff.Family...))
		for keys[key] {
			key++
		}
		keys[key] = true
		id, ok := f.byKey[key]
		if !ok {
			f.next++
			id = f.next
			f.byKey[key] = id
			ff.Family, ff.Ranges = bytes.Clone(ff.Family), append([]rune(nil), ff.Ranges...)
			if ff.Ranges != nil && len(ff.Ranges) == 0 {
				ff.Ranges = nil
			}
			rec := &faceRec{css: true, ff: ff, family: string(ff.Family), desc: desc}
			for ref := range style.FontSources(sh, r) {
				if u, err := base.Parse(strings.TrimSpace(string(ref))); err == nil {
					rec.srcs = append(rec.srcs, u.String())
				}
			}
			f.recs[id] = rec
		}
		f.css = append(f.css, id)
	}
	for key, id := range f.byKey {
		if !keys[key] {
			delete(f.byKey, key)
			delete(f.recs, id)
		}
	}
}

// faceText is the descriptors of rule r of sheet sh as FontFace gives
// them, the ranges of its unicode-range read as ranges.
func faceText(sh *css.Sheet, r *css.FontFace, ranges []rune) [FaceDescriptors]string {
	d := faceDefaults
	vs := [4]css.Value{r.Style, r.Weight, r.Stretch, r.UnicodeRange}
	for i := range FaceDescriptors {
		var v css.Value
		if i < 4 {
			v = vs[i]
		} else {
			v = r.More[i-4]
		}
		if v.N == 0 {
			continue
		}
		if i == 3 {
			if ranges != nil {
				d[i] = rangesText(ranges)
			}
			continue
		}
		d[i] = descriptorText(css.AppendTokens(nil, sh.Mem, sh.Tokens(v)), i)
	}
	return d
}

// descriptorText is descriptor i's CSS text t as Chrome serializes it:
// its keywords in lower case, and a font feature's value of 1 left out.
func descriptorText(t []byte, i int) string {
	s := string(t)
	if i != 5 && i != 6 {
		s = strings.ToLower(s)
	}
	if i == 5 {
		parts := strings.Split(s, ",")
		for k, part := range parts {
			part = strings.TrimSpace(part)
			if strings.HasSuffix(part, " 1") || strings.HasSuffix(part, " on") {
				part = part[:strings.LastIndexByte(part, ' ')]
			}
			parts[k] = part
		}
		s = strings.Join(parts, ", ")
	}
	return s
}

// rangesText is ranges, the first and last character of each, as Chrome
// serializes a unicode-range.
func rangesText(ranges []rune) string {
	var b []byte
	for i := 0; i+1 < len(ranges); i += 2 {
		if i > 0 {
			b = append(b, ", "...)
		}
		b = append(b, "U+"...)
		b = strconv.AppendUint(b, uint64(ranges[i]), 16)
		if ranges[i+1] != ranges[i] {
			b = append(b, '-')
			b = strconv.AppendUint(b, uint64(ranges[i+1]), 16)
		}
	}
	return strings.ToUpper(string(b))
}

// setFaceStatus sets the status of face id, rec, noting the change for
// FontFaceChanges.
func (p *Page) setFaceStatus(id uint32, rec *faceRec, st FaceStatus) {
	if rec.status != st {
		rec.status = st
		p.fonts.changes = append(p.fonts.changes, FaceChange{id, st})
	}
}

// loadFace loads the font of face id, rec, unless it is loaded or failed
// to, and is its status: the first of its sources that is a font avrid
// reads gives it, the others left untried while one before is on its
// way.
func (p *Page) loadFace(id uint32, rec *faceRec) FaceStatus {
	if rec.status == FaceLoaded || rec.status == FaceError {
		return rec.status
	}
	p.setFaceStatus(id, rec, FaceLoading)
	opt := &p.opt
	by := byCSS(false)
	if !rec.css {
		by = Initiator{Type: "other"}
	}
	for _, s := range rec.srcs {
		if opt.Resources == nil && !(len(s) >= 5 && strings.EqualFold(s[:5], "data:")) {
			continue
		}
		data, err := load(opt, &p.scratch, s, KindFont, by)
		if errors.Is(err, ErrPending) {
			return FaceLoading
		}
		if err != nil {
			continue
		}
		var face uint8
		if opt.cache != nil {
			face, err = opt.cache.font(s, data, p.fc)
		} else {
			face, err = p.fc.Add(data)
		}
		if err == nil {
			rec.face = face
			p.setFaceStatus(id, rec, FaceLoaded)
			return FaceLoaded
		}
	}
	p.setFaceStatus(id, rec, FaceError)
	return FaceError
}

// faceArrived has the next render draw text in face rec, which a script
// asked for and which came, if the document's FontFaceSet has it.
func (p *Page) faceArrived(rec *faceRec) {
	if rec.status == FaceLoaded {
		p.fontsKey = 0
		p.changed()
	}
}

// CSSFontFaces is the font faces of the @font-face rules of the
// document's style sheets, in order, as the document's FontFaceSet lists
// them, the sheets read first if the document was never styled.
func (p *Page) CSSFontFaces() []FontFace {
	if !p.live {
		return nil
	}
	if !p.rendered {
		p.readSheets(&p.scratch)
	} else {
		p.styleNow()
	}
	p.readFaces()
	f := &p.fonts
	out := make([]FontFace, len(f.css))
	for i, id := range f.css {
		rec := f.recs[id]
		out[i] = FontFace{ID: id, Family: rec.family, Descriptors: rec.desc, Status: rec.status}
	}
	return out
}

// FontFaceChanges is the changes of the statuses of the document's font
// faces since it was last called, it having looked, in the order the faces
// were made, for the fonts on their way that came.
func (p *Page) FontFaceChanges() []FaceChange {
	f := &p.fonts
	var loading []uint32
	for id, rec := range f.recs {
		if rec.status == FaceLoading {
			loading = append(loading, id)
		}
	}
	slices.Sort(loading)
	for _, id := range loading {
		if rec := f.recs[id]; p.loadFace(id, rec) == FaceLoaded {
			p.faceArrived(rec)
		}
	}
	c := f.changes
	f.changes = nil
	return c
}

// FontsPending reports whether a font face's font is on its way, or its
// status changed since FontFaceChanges was last called.
func (p *Page) FontsPending() bool {
	f := &p.fonts
	if len(f.changes) > 0 {
		return true
	}
	for _, rec := range f.recs {
		if rec.status == FaceLoading {
			return true
		}
	}
	return false
}

// LoadFontFace loads the font of face id, if it is not loaded or loading,
// and is its status.
func (p *Page) LoadFontFace(id uint32) FaceStatus {
	rec := p.fonts.recs[id]
	if rec == nil {
		return FaceError
	}
	if rec.status == FaceUnloaded && p.loadFace(id, rec) == FaceLoaded {
		p.faceArrived(rec)
	}
	return rec.status
}

// NewFontFace makes a font face a script makes, of family, with
// descriptors desc, from src, the CSS text of an @font-face src
// descriptor, or else, if isData, from data, the bytes of its font. It is
// its id, status, and, failed, the name and message of its error: a
// SyntaxError for a descriptor or source that does not parse, or font
// data that is not a font avrid reads.
func (p *Page) NewFontFace(family, src string, data []byte, isData bool, desc [FaceDescriptors]string) (id uint32, st FaceStatus, errName, msg string) {
	f := &p.fonts
	if f.recs == nil {
		f.recs, f.byKey = map[uint32]*faceRec{}, map[uint64]uint32{}
	}
	f.next++
	id = f.next
	rec := &faceRec{family: family}
	f.recs[id] = rec
	m := p.scratch.Mark()
	defer p.scratch.Release(m)
	ff, out, bad, srcs, srcOK := p.parseFace(family, src, isData, desc)
	rec.ff, rec.desc = ff, out
	rec.ff.Family = []byte(family)
	switch {
	case bad >= 0:
		rec.status = FaceError
		return id, FaceError, "SyntaxError", "Failed to set '" + desc[bad] + "' as a property value."
	case !isData && !srcOK:
		rec.status = FaceError
		return id, FaceError, "SyntaxError", "The source provided ('" + src + "') could not be parsed as a value list."
	case isData:
		face, err := p.fc.Add(data)
		if err != nil {
			rec.status = FaceError
			return id, FaceError, "SyntaxError", "Invalid font data in ArrayBuffer."
		}
		rec.face, rec.status = face, FaceLoaded
	default:
		base := documentBase(p.doc, &p.opt)
		for _, s := range srcs {
			if u, err := base.Parse(s); err == nil {
				rec.srcs = append(rec.srcs, u.String())
			}
		}
	}
	return id, rec.status, "", ""
}

// FontFaceDescriptors is face id's descriptors, as the CSS text FontFace
// gives them.
func (p *Page) FontFaceDescriptors(id uint32) (d [FaceDescriptors]string) {
	if rec := p.fonts.recs[id]; rec != nil {
		return rec.desc
	}
	return faceDefaults
}

// SetFontFaceDescriptor sets descriptor i of face id, a face a script
// made, to v, reporting whether v is one, and if it is, its CSS text.
func (p *Page) SetFontFaceDescriptor(id uint32, i int, v string) (string, bool) {
	rec := p.fonts.recs[id]
	if rec == nil || i < 0 || i >= FaceDescriptors {
		return "", false
	}
	d := rec.desc
	d[i] = v
	m := p.scratch.Mark()
	defer p.scratch.Release(m)
	ff, out, bad, _, _ := p.parseFace(rec.family, "url(x)", false, d)
	if bad >= 0 {
		return "", false
	}
	if rec.css {
		rec.desc[i] = out[i]
		return out[i], true
	}
	ff.Family, rec.ff, rec.desc = rec.ff.Family, ff, out
	if p.addedFace(id) {
		p.fontsKey = 0
		p.changed()
	}
	return out[i], true
}

// SetFontFaceFamily sets the family of face id to family. As Blink's
// FontFaceSet keeps a face by the family it had when added, a face a
// script made draws the text of its new family only once added after.
func (p *Page) SetFontFaceFamily(id uint32, family string) {
	rec := p.fonts.recs[id]
	if rec == nil {
		return
	}
	rec.family = family
	if !rec.css && !p.addedFace(id) {
		rec.ff.Family = []byte(family)
	}
}

// parseFace reads a face a script makes, of family, from src, the CSS
// text of its sources, unless isData, and the descriptors desc: their
// values, their CSS text, the index of the first that does not parse, or
// -1, its sources' URLs, unresolved, and whether src parses.
func (p *Page) parseFace(family, src string, isData bool, desc [FaceDescriptors]string) (ff style.FontFace, out [FaceDescriptors]string, bad int, srcs []string, srcOK bool) {
	a := &p.scratch
	var sh css.Sheet
	sh.Init(a, p.opt.media(), style.Props)
	names := [4]string{"font-style", "font-weight", "font-stretch", "unicode-range"}
	var b strings.Builder
	b.WriteString("@font-face{font-family:")
	writeCSSString(&b, family)
	b.WriteString(";src:")
	if isData {
		b.WriteString("url(x)")
	} else {
		b.WriteString(src)
	}
	for i := range FaceDescriptors {
		name := ""
		if i < 4 {
			name = names[i]
		} else {
			name = css.FontFaceMore[i-4]
		}
		b.WriteString(";" + name + ":")
		b.WriteString(desc[i])
	}
	b.WriteString("}")
	sh.Add([]byte(b.String()), "")
	sh.Finish()
	bad = -1
	if sh.Fonts.Len() != 1 {
		return ff, faceDefaults, 0, nil, false
	}
	r := sh.Fonts.At(0)
	ff, _ = style.ReadFontFace(&sh, r)
	ff.Ranges = append([]rune(nil), ff.Ranges...)
	if len(ff.Ranges) == 0 {
		ff.Ranges = nil
	}
	vs := [4]css.Value{r.Style, r.Weight, r.Stretch, r.UnicodeRange}
	for i := range FaceDescriptors {
		var v css.Value
		if i < 4 {
			v = vs[i]
		} else {
			v = r.More[i-4]
		}
		if v.N == 0 || !style.FaceDescriptorValid(&sh, i, v) {
			if bad < 0 {
				bad = i
			}
			out[i] = faceDefaults[i]
			continue
		}
		if i == 3 {
			out[i] = rangesText(ff.Ranges)
			continue
		}
		out[i] = descriptorText(css.AppendTokens(nil, sh.Mem, sh.Tokens(v)), i)
	}
	if !isData {
		srcOK = style.FontSrcValid(&sh, r)
		for ref := range style.FontSources(&sh, r) {
			srcs = append(srcs, strings.TrimSpace(string(ref)))
		}
	}
	return ff, out, bad, srcs, srcOK
}

// writeCSSString writes s as a CSS string.
func writeCSSString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < ' ' || r == 0x7f:
			b.WriteString("\\" + strconv.FormatInt(int64(r), 16) + " ")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

// addedFace reports whether the document's FontFaceSet has face id, a
// face a script made.
func (p *Page) addedFace(id uint32) bool {
	for _, a := range p.fonts.added {
		if a == id {
			return true
		}
	}
	return false
}

// AddFontFace adds face id, which a script made, to the document's
// faces, after those it has, for its text to be drawn in.
func (p *Page) AddFontFace(id uint32) {
	if p.fonts.recs[id] == nil || p.addedFace(id) {
		return
	}
	rec := p.fonts.recs[id]
	rec.ff.Family = []byte(rec.family)
	p.fonts.added = append(p.fonts.added, id)
	p.fontsKey = 0
	p.changed()
}

// DeleteFontFace takes face id, which a script made, from the document's
// faces.
func (p *Page) DeleteFontFace(id uint32) {
	f := &p.fonts
	for i, a := range f.added {
		if a == id {
			f.added = append(f.added[:i], f.added[i+1:]...)
			p.fontsKey = 0
			p.changed()
			return
		}
	}
}

// DropFontFace forgets face id, which a script made, whose FontFace is
// gone.
func (p *Page) DropFontFace(id uint32) {
	if rec := p.fonts.recs[id]; rec != nil && !rec.css {
		p.DeleteFontFace(id)
		delete(p.fonts.recs, id)
	}
}

// MatchFontFaces is the document's font faces FontFaceSet.load loads for
// a font, as a CSS font shorthand gives it, and the text it is for, as
// Blink's CSSSegmentedFontFace matches them: of each family of the font
// that has faces, those whose descriptors font matching picks for the
// font and whose unicode-range has a character of text. It reports false
// if font does not parse.
func (p *Page) MatchFontFaces(font, text string) ([]uint32, bool) {
	var ids []uint32
	ok := p.eachSegment(font, func(id uint32, rec *faceRec) {
		if intersects(rec.ff.Ranges, text) {
			ids = append(ids, id)
		}
	})
	return ids, ok
}

// CheckFontFaces reports whether the faces of the document's font faces
// that would draw text in font, as MatchFontFaces matches them, are
// loaded, as FontFaceSet.check does, and whether font parses.
func (p *Page) CheckFontFaces(font, text string) (loaded, ok bool) {
	loaded = true
	ok = p.eachSegment(font, func(id uint32, rec *faceRec) {
		if rec.status == FaceLoaded {
			return
		}
		for _, r := range text {
			if style.InRanges(rec.ff.Ranges, r) {
				loaded = false
				return
			}
		}
	})
	return loaded, ok
}

// intersects reports whether a character of text is in ranges.
func intersects(ranges []rune, text string) bool {
	for _, r := range text {
		if style.InRanges(ranges, r) {
			return true
		}
	}
	return false
}

// eachSegment calls fn for each face of each family of font, a CSS font
// shorthand, that font matching picks for it, of the rules first, then
// the faces scripts made, reporting whether font parses.
func (p *Page) eachSegment(src string, fn func(id uint32, rec *faceRec)) bool {
	if !p.live {
		return false
	}
	if !p.rendered {
		p.readSheets(&p.scratch)
	} else {
		p.styleNow()
	}
	p.readFaces()
	f := &p.fonts
	ids := append(append([]uint32(nil), f.css...), f.added...)
	var env style.Env
	var groups [][]uint32
	for _, id := range ids {
		rec := f.recs[id]
		k := -1
		for j, fam := range env.Families {
			if bytes.EqualFold(fam.Name, rec.ff.Family) {
				k = j
			}
		}
		if k < 0 {
			if len(env.Families) == style.MaxFamilies {
				continue
			}
			k = len(env.Families)
			env.Families = append(env.Families, style.Family{Name: bytes.ToLower(rec.ff.Family)})
			groups = append(groups, nil)
		}
		groups[k] = append(groups[k], id)
	}
	a := &p.scratch
	m := a.Mark()
	defer a.Release(m)
	s, _, ok := style.CanvasFont(a, src, nil, &env)
	if !ok {
		return false
	}
	italic := s.Face&font.Italic != 0
	for _, k := range [3]uint8{s.Face >> style.FamilyShift, s.MoreFaces[0], s.MoreFaces[1]} {
		if k == 0 || int(k) > len(groups) {
			continue
		}
		g := groups[k-1]
		fam := make(layout.WebFamily, len(g))
		for i, id := range g {
			rec := f.recs[id]
			ff := &rec.ff
			fam[i] = layout.WebRule{Lo: ff.WeightLo, Hi: ff.WeightHi, Italic: ff.Italic, SLo: ff.StretchLo, SHi: ff.StretchHi, SAuto: ff.StretchAuto, WAuto: ff.WeightAuto}
			if rec.status == FaceLoaded {
				fam[i].Face = rec.face
				fam[i].FontWeights(p.fc)
			}
		}
		for _, i := range layout.Segment(fam, s.Weight, italic, 100) {
			fn(g[i], f.recs[g[i]])
		}
	}
	return true
}

// LayOutNow styles and lays out a changed document, as Blink does before
// a FontFaceSet reports its fonts loaded, which may set some loading.
func (p *Page) LayOutNow() { p.layoutNow() }
