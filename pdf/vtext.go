package pdf

import "math"

// Text laid out in a box, for the appearances made for form fields and
// free text annotations, as PDFium's CPVT_VariableText and CPWL_EditImpl
// lay it out: one character at a time, in sections split at line breaks,
// each wrapped into lines where a word may break.
//
// It is a simpler layout that gives the same result for the common cases
// (one line or wrapped lines, left, centered or right aligned, comb
// fields, a fitted font size), with these approximations: there is no
// bidirectional reordering, characters the field's font cannot show are
// drawn in Helvetica if it can and else left out (PDFium looks for a
// system font with them), and the word breaks are those of the ASCII and
// Latin rules of CPVT_Section::NeedDivision, CJK breaking anywhere.

// maxVText bounds the characters laid out.
const maxVText = 1 << 12

// A vtFont is a font text is laid out and drawn in: its resource name
// and object, and its codes by character.
type vtFont struct {
	f     *pdfFont
	name  Name
	obj   Object
	codes map[rune]byte
}

func newVTFont(f *pdfFont, name Name, obj Object) *vtFont {
	v := &vtFont{f: f, name: name, obj: obj, codes: map[rune]byte{}}
	any := false
	for c := 255; c >= 0; c-- {
		if r := f.uni[c]; r != 0 {
			v.codes[r] = byte(c)
			any = true
		}
	}
	if !any {
		// A font whose codes name no characters shows them as their
		// codes, as CPDF_BAFontMap::CharCodeFromUnicode has it.
		for c := range 255 {
			v.codes[rune(c)] = byte(c)
		}
	}
	return v
}

// asc and desc are the font's ascent and descent at size, from its
// ascent and descent in whole thousandths (CPDF_Font::GetTypeAscent and
// GetTypeDescent).
func (v *vtFont) asc(size float64) float64  { return math.Trunc(v.f.ascent) * size / 1000 }
func (v *vtFont) desc(size float64) float64 { return math.Trunc(v.f.descent) * size / 1000 }

type vtChar struct {
	r    rune
	font int
	code byte
	i    int     // its index in the text
	w    float64 // advance, in thousandths of the font size
}

// A vtSection is the characters of a section, and the indices in the
// text it starts at and ends at, before the line break that ends it.
type vtSection struct {
	chars      []vtChar
	start, end int
}

// A vtLine is a laid out line: its characters, the baseline position of
// the first, in default user space, and its width; and the indices in
// the text it starts at and ends at.
type vtLine struct {
	chars      []vtChar
	x, y       float64
	width      float64
	start, end int
}

// A vtext is text to lay out in plate, in fonts[0] (or fonts[1], the
// stand-in, for what it cannot show).
type vtext struct {
	plate  rect
	fonts  []*vtFont
	size   float64 // 0: the largest of fontSteps that fits
	align  int     // 0 left, 1 centered, 2 right
	valign int     // 0 top, 1 middle (CPWL_EditImpl's), -1 none
	multi  bool    // line breaks start sections
	wrap   bool    // lines wrap at the plate's width
	comb   int     // a comb of this many cells
	limit  int     // at most this many characters
	pass   rune    // shown for every character
	// The result: the lines, the box they fill, and how many of the
	// text's characters they show or leave out.
	lines              []vtLine
	contentW, contentH float64
	count              int
}

// fontSteps is the font sizes an automatic size is chosen from
// (CPVT_VariableText's kFontSizeSteps), the first six for many lines.
var fontSteps = [...]float64{4, 6, 8, 9, 10, 12, 14, 18, 20, 25, 30, 35, 40, 45, 50, 55, 60, 70, 80, 90, 100, 110, 120, 130, 144}

// char is r in the first font that can show it.
func (t *vtext) char(r rune) (vtChar, bool) {
	if t.pass != 0 {
		r = t.pass
	}
	for i, f := range t.fonts {
		if c, ok := f.codes[r]; ok {
			return vtChar{r: r, font: i, code: c, w: f.f.width[c]}, true
		}
	}
	return vtChar{}, false
}

// sections splits text into its sections' characters.
func (t *vtext) sections(text []rune) []vtSection {
	secs := []vtSection{{}}
	n := 0
	for i := 0; i < len(text) && n < maxVText; i++ {
		if t.limit > 0 && n >= t.limit || t.comb > 0 && n >= t.comb {
			break
		}
		n++
		sec := &secs[len(secs)-1]
		sec.end = i + 1
		switch r := text[i]; r {
		case '\r', '\n':
			if t.multi {
				sec.end = i
				if i+1 < len(text) && text[i+1] == '\r'+'\n'-r {
					i++
				}
				secs = append(secs, vtSection{start: i + 1, end: i + 1})
			}
		default:
			if r == '\t' {
				r = ' '
			}
			if c, ok := t.char(r); ok {
				c.i = i
				sec.chars = append(sec.chars, c)
			}
		}
		t.count = i + 1
	}
	return secs
}

// Character classes of CPVT_Section's word breaking.
func isLatin(r rune) bool {
	return r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= 0xc0 && r <= 0x24f || r >= 0x1e00 && r <= 0x1eff ||
		r >= 0x2c60 && r <= 0x2c7f || r >= 0xa720 && r <= 0xa7ff || r >= 0xff21 && r <= 0xff3a || r >= 0xff41 && r <= 0xff5a
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

func isBlank(r rune) bool { return r == ' ' || r == 0x3000 }

func isPunct(r rune) bool {
	switch r {
	case 1, 2, 3, 4, '!', '"', '\'', '(', ')', ',', '-', '.', '/', ':', ';', '?', '[', ']', '{', '}',
		0x82, 0x84, 0x85, 0x91, 0x92, 0x93, 0x94, 0x96, 0xb4, 0xb8,
		0x2010, 0x2011, 0x2012, 0x2013, 0x2018, 0x2019, 0x201a, 0x201b, 0x201c, 0x201d, 0x201e, 0x201f,
		0x2032, 0x2033, 0x2034, 0x2035, 0x2036, 0x2037, 0x203c, 0x203d, 0x203e, 0x2044,
		0x3001, 0x3002, 0x3003, 0x3005, 0x3009, 0x300a, 0x300b, 0x300c, 0x300d, 0x300f, 0x300e, 0x3010,
		0x3011, 0x3014, 0x3015, 0x3016, 0x3017, 0x3018, 0x3019, 0x301a, 0x301b, 0x301d, 0x301e, 0x301f,
		0xfe63, 0xff01, 0xff02, 0xff07, 0xff08, 0xff09, 0xff0c, 0xff0e, 0xff0f, 0xff1a, 0xff1b, 0xff1f,
		0xff3b, 0xff3d, 0xff40, 0xff5b, 0xff5c, 0xff5d, 0xff61, 0xff62, 0xff63, 0xff64, 0xff65, 0xff9e, 0xff9f:
		return true
	}
	return r >= 0xfe50 && r <= 0xfe5e
}

func isConnective(r rune) bool {
	return r == 6 || r == '\'' || r == ',' || r == '-' || r == '.' || r == '/'
}

func isOpenPunct(r rune) bool {
	switch r {
	case 1, 3, '(', '[', '{', 0x300a, 0x300c, 0x300e, 0x3010, 0x3014, 0x3016, 0x3018, 0x301a, 0xff08, 0xff3b, 0xff5b, 0xff62:
		return true
	}
	return false
}

func isPrefix(r rune) bool {
	return r == '$' || r == 0x80 || r >= 0xa2 && r <= 0xa5 || r >= 0x20a0 && r <= 0x20cf || r == 0xfe69 || r == 0xff04 ||
		r == 0xffe0 || r == 0xffe1 || r == 0xffe5 || r == 0xffe6 || r == 0x2116
}

func isCJK(r rune) bool {
	return r >= 0x1100 && r <= 0x11ff || r >= 0x2e80 && r <= 0x2fff || r >= 0x3040 && r <= 0x9fbf || r >= 0xac00 && r <= 0xd7af ||
		r >= 0xf900 && r <= 0xfaff || r >= 0xfe30 && r <= 0xfe4f || r >= 0x20000 && r <= 0x2a6df || r >= 0x2f800 && r <= 0x2fa1f ||
		r >= 0xff66 && r <= 0xff9d
}

// breaks is whether a word may start at cur after prev.
func breaks(prev, cur rune) bool {
	switch {
	case (isLatin(prev) || isDigit(prev)) && (isLatin(cur) || isDigit(cur)):
		return false
	case isBlank(cur) || isPunct(cur):
		return false
	case isConnective(prev) || isConnective(cur):
		return false
	case isBlank(prev) || isPunct(prev):
		return true
	case isPrefix(prev):
		return false
	}
	return isPrefix(cur) || isCJK(cur) || isCJK(prev)
}

// split breaks a section's characters into lines at font size size, as
// CPVT_Section::SplitLines does: a line ends before the word, else the
// character, that would pass the width, spaces staying on the line.
func (t *vtext) split(cs []vtChar, size float64, fn func(from, to int, width, asc, desc float64)) {
	if len(cs) == 0 {
		fn(0, 0, 0, t.fonts[0].asc(size), t.fonts[0].desc(size))
		return
	}
	width := t.plate.x1 - t.plate.x0
	head, wordStart, words, n := 0, 0, 0, 0
	lineW, backupW, asc, desc, backupAsc, backupDesc := 0.0, 0.0, 0.0, 0.0, 0.0, 0.0
	opened := false
	for i := 0; i < len(cs); {
		c := cs[i]
		f := t.fonts[c.font]
		asc, desc = max(asc, f.asc(size)), min(desc, f.desc(size))
		w := c.w * size / 1000
		full := false
		if !opened {
			if isOpenPunct(c.r) {
				opened, full = true, true
			} else if i > 0 && breaks(cs[i-1].r, c.r) {
				full = true
			}
		} else if !isBlank(c.r) && !isOpenPunct(c.r) {
			opened = false
		}
		if full {
			if n > 0 {
				words++
			}
			wordStart, backupW, backupAsc, backupDesc = i, lineW, asc, desc
		}
		n++
		if t.wrap && width > 0 && lineW+w > width {
			if words > 0 {
				i, lineW, asc, desc = wordStart, backupW, backupAsc, backupDesc
			}
			if n == 1 {
				lineW = w
				i++
			}
			fn(head, i, lineW, asc, desc)
			head, lineW, asc, desc, n, words, opened = i, 0, 0, 0, 0, 0, false
			continue
		}
		lineW += w
		i++
	}
	if head < len(cs) {
		fn(head, len(cs), lineW, asc, desc)
	}
}

// fits is whether the text fits the plate at font size size
// (CPVT_VariableText::IsBigger).
func (t *vtext) fits(secs []vtSection, size float64) bool {
	w, h := 0.0, 0.0
	pw, ph := t.plate.x1-t.plate.x0, t.plate.y1-t.plate.y0
	for _, sec := range secs {
		t.split(sec.chars, size, func(_, _ int, lw, asc, desc float64) {
			w, h = max(w, lw), h+asc-desc
		})
		if w > pw+1e-4 || h > ph+1e-4 {
			return false
		}
	}
	return true
}

// autoSize is the font size the text is fitted to: a binary search of
// fontSteps for the largest it fits at (CPVT_VariableText::
// GetAutoFontSize).
func (t *vtext) autoSize(secs []vtSection) float64 {
	if t.plate.x1-t.plate.x0 <= 0 {
		return 0
	}
	steps := fontSteps[:]
	if t.multi {
		steps = steps[:len(steps)/4]
	}
	lo, hi, mid := 0, len(steps)-1, len(steps)/2
	for lo <= hi {
		if t.fits(secs, steps[mid]) {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
		mid = (lo + hi) / 2
	}
	return steps[max(mid, 0)]
}

// layout lays text out, setting lines and the content's box.
func (t *vtext) layout(text []rune) {
	secs := t.sections(text)
	if t.size == 0 {
		t.size = t.autoSize(secs)
	}
	size := t.size
	pw := t.plate.x1 - t.plate.x0
	offset := func(w float64) float64 {
		switch t.align {
		case 1:
			return (pw - w) / 2
		case 2:
			return pw - w
		}
		return 0
	}
	y := 0.0
	if t.comb > 0 {
		t.combLine(secs[0].chars)
	} else {
		for _, sec := range secs {
			cs := sec.chars
			t.split(cs, size, func(from, to int, lw, asc, desc float64) {
				y += asc
				l := vtLine{chars: cs[from:to], x: t.plate.x0 + offset(lw), y: t.plate.y1 - y, width: lw, start: sec.start, end: sec.end}
				if from > 0 {
					l.start = cs[from].i
				}
				if to < len(cs) {
					l.end = cs[to].i
				}
				t.lines = append(t.lines, l)
				t.contentW = max(t.contentW, lw)
				y -= desc
			})
		}
		t.contentH = y
	}
	dy := 0.0
	switch t.valign {
	case 1:
		dy = (t.plate.y1 - t.plate.y0 - t.contentH) / 2
	}
	for i := range t.lines {
		t.lines[i].y -= dy
	}
}

// combLine lays a comb field's characters out, each centered in its
// cell (CPVT_Section::RearrangeCharArray).
func (t *vtext) combLine(cs []vtChar) {
	size := t.size
	cell := (t.plate.x1 - t.plate.x0) / float64(t.comb)
	start := 0
	switch t.align {
	case 1:
		start = (t.comb - len(cs)) / 2
	case 2:
		start = t.comb - len(cs)
	}
	asc, desc := t.fonts[0].asc(size), t.fonts[0].desc(size)
	x := 0.0
	for i, c := range cs {
		f := t.fonts[c.font]
		w := c.w * size / 1000
		x = cell*(float64(i+start)+0.5) - w/2
		t.lines = append(t.lines, vtLine{chars: cs[i : i+1], x: t.plate.x0 + x, width: w, start: c.i, end: c.i + 1})
		x += w
		asc, desc = max(asc, f.asc(size)), min(desc, f.desc(size))
	}
	for i := range t.lines {
		t.lines[i].y = t.plate.y1 - asc
	}
	t.contentW, t.contentH = x, asc-desc
}

// write draws the laid out text into w, in BT … ET, offset by dx, dy,
// each line moved to when it starts elsewhere and shown at once
// (GetEditAppStream).
func (t *vtext) write(w *apWriter, dx, dy float64) {
	cur := -1
	px, py := 0.0, 0.0
	for _, l := range t.lines {
		if len(l.chars) == 0 {
			continue
		}
		x, y := l.x+dx, l.y+dy
		if x != px || y != py {
			w.num(x-px, y-py)
			w.op("Td")
		}
		px, py = x, y
		from := 0
		for k, c := range l.chars {
			if c.font != cur {
				t.show(w, l.chars[from:k])
				from = k
				cur = c.font
				w.name(t.fonts[cur].name)
				w.streamNum(t.size)
				w.op("Tf")
			}
		}
		t.show(w, l.chars[from:])
	}
}

// show writes characters cs as a string shown.
func (t *vtext) show(w *apWriter, cs []vtChar) {
	if len(cs) == 0 {
		return
	}
	w.b = append(w.b, '(')
	for _, c := range cs {
		w.b = appendStringByte(w.b, c.code)
	}
	w.op(") Tj")
}

// usedFonts marks in used, grown to t's fonts, those its text uses.
func (t *vtext) usedFonts(used []bool) []bool {
	for len(used) < len(t.fonts) {
		used = append(used, false)
	}
	for _, l := range t.lines {
		for _, c := range l.chars {
			used[c.font] = true
		}
	}
	return used
}

// overflows is whether the content passes the plate.
func (t *vtext) overflows() bool {
	return t.contentW > t.plate.x1-t.plate.x0 || t.contentH > t.plate.y1-t.plate.y0
}
