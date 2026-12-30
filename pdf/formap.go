package pdf

import (
	"bytes"
	"math"
	"strconv"
	"strings"

	"github.com/samyfodil/avrid/font"
)

// Filling in a form: the values fields are given, and the appearances
// their widgets get for them, as PDFium's CPDFSDK_AppStream makes them
// for Chrome's viewer (SetAsTextField, SetAsComboBox, SetAsListBox),
// laid out as CPVT_VariableText lays text out; and what a field being
// edited shows, as CPWL_Edit draws it.

// A FormFiller fills in a document's form.
type FormFiller struct {
	d     *Document
	Form  *Form
	fc    *font.Cache
	fonts map[Name]*pdfFont
}

// FormFiller is a filler of the document's form, nil if it has none.
// Fonts the file does not embed are measured in fc's faces.
func (d *Document) FormFiller(fc *font.Cache) *FormFiller {
	f := d.Form()
	if f == nil {
		return nil
	}
	return &FormFiller{d: d, Form: f, fc: fc, fonts: map[Name]*pdfFont{}}
}

// fmFontSizes are the sizes a field whose size is 0 is fitted to,
// CPVT_VariableText's kFontSizeSteps.
var fmFontSizes = [...]float64{4, 6, 8, 9, 10, 12, 14, 18, 20, 25, 30, 35, 40, 45, 50, 55, 60, 70, 80, 90, 100, 110, 120, 130, 144}

// The color of the selection in a field being edited, as Chrome 143
// draws it.
var fmSelection = [3]float64{153.0 / 255, 193.0 / 255, 218.0 / 255}

// fmStyle is what a widget's appearance is made of.
type fmStyle struct {
	w, h   float64 // its box, from 0, 0
	bw     float64 // border width
	border byte    // S, D, B, I or U
	bc, bg []float64
	// client is the box within the border, x0, y0, x1, y1.
	client [4]float64
	font   *pdfFont
	fname  Name
	size   float64
	color  []float64
	res    Object
}

// FieldLayout is a text field's or combo box's text laid out in its
// widget: the size of its font, its ascent and descent at that size,
// its lines and each character's place, in the widget's appearance's
// space (its rectangle's lower left at 0, 0).
type FieldLayout struct {
	Size, Ascent, Descent float64
	Plate                 [4]float64
	Lines                 []FieldLine
	Chars                 []FieldChar
	comb                  int
}

// A FieldLine is a line of a field's text: its characters, Start to End,
// left at X, and its baseline at Y.
type FieldLine struct {
	Start, End int
	X, Y       float64
}

// A FieldChar is a character's place: its left and width, and its line.
type FieldChar struct {
	X, W float64
	Line int
}

// Caret is where the caret goes at character index k: its x and its
// line.
func (l *FieldLayout) Caret(k int) (x float64, line int) {
	if len(l.Lines) == 0 {
		return l.Plate[0], 0
	}
	if k >= 0 && k < len(l.Chars) {
		return l.Chars[k].X, l.Chars[k].Line
	}
	ln := l.Lines[len(l.Lines)-1]
	if ln.End > ln.Start {
		c := l.Chars[ln.End-1]
		return c.X + c.W, len(l.Lines) - 1
	}
	return ln.X, len(l.Lines) - 1
}

// Hit is the character index the caret goes to for a point x, y in the
// widget's space.
func (l *FieldLayout) Hit(x, y float64) int {
	if len(l.Lines) == 0 {
		return 0
	}
	li := 0
	if len(l.Lines) > 1 {
		h := l.Ascent - l.Descent
		li = int(math.Floor((l.Lines[0].Y + l.Ascent - y) / h))
		li = max(0, min(li, len(l.Lines)-1))
	}
	ln := l.Lines[li]
	for k := ln.Start; k < ln.End; k++ {
		if c := l.Chars[k]; x < c.X+c.W/2 {
			return k
		}
	}
	return ln.End
}

// style reads widget a's appearance characteristics (§12.5.6.19), its
// border (§12.5.4) and its default appearance's font, size and color.
func (ff *FormFiller) style(a Dict) *fmStyle {
	d := ff.d
	rc, ok := d.rectOf(a["Rect"])
	if !ok {
		return nil
	}
	s := &fmStyle{w: rc.x1 - rc.x0, h: rc.y1 - rc.y0, bw: 1, border: 'S'}
	mk, _ := d.resolve(a["MK"]).(Dict)
	s.bc = d.nums(mk["BC"])
	s.bg = d.nums(mk["BG"])
	bs, _ := d.resolve(a["BS"]).(Dict)
	if v, ok := num(d.resolve(bs["W"])); ok {
		s.bw = v
	} else if b := d.nums(a["Border"]); len(b) >= 3 {
		s.bw = b[2]
	}
	if st, ok := d.resolve(bs["S"]).(Name); ok && len(st) == 1 {
		s.border = st[0]
	}
	if len(s.bc) == 0 {
		s.bw = 0
	}
	in := s.bw
	if s.border == 'B' || s.border == 'I' {
		in *= 2
	}
	s.client = [4]float64{in, in, s.w - in, s.h - in}
	da, _ := d.formAttr(a, "DA").(String)
	if da == nil {
		acro, _ := d.resolve(d.catalog()["AcroForm"]).(Dict)
		da, _ = d.resolve(acro["DA"]).(String)
	}
	s.fname, s.size, s.color = fmParseDA(da)
	acro, _ := d.resolve(d.catalog()["AcroForm"]).(Dict)
	s.res = acro["DR"]
	s.font = ff.font(s.fname)
	return s
}

// fmParseDA reads a default appearance string (§12.7.3.3): its font, size
// and fill color.
func fmParseDA(da []byte) (Name, float64, []float64) {
	p := parser{lexer: lexer{b: da}}
	var args []Object
	var name Name
	size := 0.0
	color := []float64{0}
	for range 64 {
		o, op, ok := p.object(0)
		if !ok {
			break
		}
		if op == nil {
			args = append(args, o)
			continue
		}
		nums := func() []float64 {
			var v []float64
			for _, x := range args {
				if f, ok := num(x); ok {
					v = append(v, f)
				}
			}
			return v
		}
		switch string(op) {
		case "Tf":
			if len(args) == 2 {
				name, _ = args[0].(Name)
				size, _ = num(args[1])
			}
		case "g":
			if v := nums(); len(v) == 1 {
				color = v
			}
		case "rg":
			if v := nums(); len(v) == 3 {
				color = v
			}
		case "k":
			if v := nums(); len(v) == 4 {
				color = v
			}
		}
		args = args[:0]
	}
	return name, max(size, 0), color
}

// font is the form's resource font name, Helvetica if it has none of
// that name.
func (ff *FormFiller) font(name Name) *pdfFont {
	if f, ok := ff.fonts[name]; ok {
		return f
	}
	d := ff.d
	acro, _ := d.resolve(d.catalog()["AcroForm"]).(Dict)
	dr, _ := d.resolve(acro["DR"]).(Dict)
	fonts, _ := d.resolve(dr["Font"]).(Dict)
	fd, ok := d.resolve(fonts[name]).(Dict)
	if !ok || fd["Subtype"] == Name("Type0") {
		fd = Dict{"Type": Name("Font"), "Subtype": Name("Type1"), "BaseFont": Name("Helvetica"), "Encoding": Name("WinAnsiEncoding")}
	}
	f := d.loadFont(fd, ff.fc)
	if !f.embedded {
		// The standard fonts' widths, whole thousandths as their AFMs
		// have them, which the built-in faces match to within one.
		for c := range f.width {
			f.width[c] = math.Round(f.width[c])
		}
	}
	ff.fonts[name] = f
	return f
}

// code is the font's code for rune r and its width, in thousandths.
func fmCode(f *pdfFont, r rune) (byte, float64, bool) {
	if r < 0x80 && r >= 0x20 && f.uni[r] == r {
		return byte(r), f.width[r], true
	}
	for c := range 256 {
		if f.uni[c] == r && r != 0 {
			return byte(c), f.width[c], true
		}
	}
	return 0, 0, false
}

// metrics are the font's ascent and descent in thousandths, as
// CPDF_Font::GetTypeAscent and GetTypeDescent give them, whole.
func fmMetrics(f *pdfFont) (float64, float64) {
	return math.Trunc(f.ascent), math.Trunc(f.descent)
}

// layout lays text out in style s's client box: one line centered down
// it, the field's quadding across, or lines from its top wrapped at its
// width when multiline, or a character a cell when comb.
func (ff *FormFiller) layout(f *Field, s *fmStyle, text []rune, plate [4]float64) *FieldLayout {
	asc, desc := fmMetrics(s.font)
	multi := f.Kind == FieldText && f.Flags&FieldMultiline != 0
	comb := 0
	if f.Kind == FieldText && f.Flags&(FieldComb|FieldMultiline|FieldPassword) == FieldComb && f.MaxLen > 0 {
		comb = f.MaxLen
	}
	widths := make([]float64, len(text))
	for k, r := range text {
		if _, w, ok := fmCode(s.font, r); ok {
			widths[k] = w
		}
	}
	size := s.size
	pw, ph := plate[2]-plate[0], plate[3]-plate[1]
	if size == 0 {
		// GetAutoFontSize: a binary search of the sizes for the largest
		// whose text fits.
		n := len(fmFontSizes)
		if multi {
			n /= 4
		}
		bigger := func(sz float64) bool {
			l := fmWrap(text, widths, sz, pw, multi)
			w := 0.0
			for _, ln := range l {
				w = max(w, ln.w)
			}
			return w > pw+1e-4 || float64(len(l))*(asc-desc)*sz/1000 > ph+1e-4
		}
		lo, hi, mid := 0, n-1, n/2
		for lo <= hi {
			if bigger(fmFontSizes[mid]) {
				hi = mid - 1
			} else {
				lo = mid + 1
			}
			mid = (lo + hi) / 2
		}
		size = fmFontSizes[max(mid, 0)]
	}
	l := &FieldLayout{Size: size, Ascent: asc * size / 1000, Descent: desc * size / 1000, Plate: plate, comb: comb}
	l.Chars = make([]FieldChar, len(text))
	lh := l.Ascent - l.Descent
	if comb > 0 {
		cw := pw / float64(comb)
		y := plate[1] + (ph-lh)/2 - l.Descent
		for k := range text {
			w := widths[k] * size / 1000
			l.Chars[k] = FieldChar{X: plate[0] + float64(k)*cw + (cw-w)/2, W: w}
		}
		l.Lines = []FieldLine{{0, len(text), plate[0], y}}
		return l
	}
	lines := fmWrap(text, widths, size, pw, multi)
	for i, ln := range lines {
		x := plate[0]
		switch f.Align {
		case 1:
			x += (pw - ln.w) / 2
		case 2:
			x += pw - ln.w
		}
		y := plate[1] + (ph-lh)/2 - l.Descent
		if multi {
			y = plate[3] - l.Ascent - float64(i)*lh
		}
		l.Lines = append(l.Lines, FieldLine{ln.start, ln.end, x, y})
		cx := x
		for k := ln.start; k < ln.end; k++ {
			w := widths[k] * size / 1000
			l.Chars[k] = FieldChar{X: cx, W: w, Line: i}
			cx += w
		}
		for k := ln.end; k < len(text) && (i+1 >= len(lines) || k < lines[i+1].start); k++ {
			l.Chars[k] = FieldChar{X: cx, Line: i}
		}
	}
	return l
}

type fmLine struct {
	start, end int
	w          float64
}

// fmWrap breaks text into lines: at its line breaks, and when wrap,
// before a word that would pass width w, a word wider than the line
// broken where it passes it (CPVT_Section's word wrap).
func fmWrap(text []rune, widths []float64, size, w float64, wrap bool) []fmLine {
	var out []fmLine
	start := 0
	for start <= len(text) {
		end := start
		for end < len(text) && text[end] != '\r' && text[end] != '\n' {
			end++
		}
		if !wrap {
			// One line: breaks are shown as nothing.
			end = len(text)
		}
		para := fmLine{start: start}
		lineW, lastSpace := 0.0, -1
		for k := start; k < end; k++ {
			if !wrap {
				if text[k] != '\r' && text[k] != '\n' {
					lineW += widths[k] * size / 1000
				}
				continue
			}
			cw := widths[k] * size / 1000
			if lineW+cw > w+1e-4 && k > para.start && text[k] != ' ' {
				brk := k
				if lastSpace >= para.start {
					brk = lastSpace + 1
				}
				lw := 0.0
				for j := para.start; j < brk; j++ {
					lw += widths[j] * size / 1000
				}
				out = append(out, fmLine{para.start, brk, lw})
				para = fmLine{start: brk}
				lineW, lastSpace = 0, -1
				for j := brk; j < k; j++ {
					lineW += widths[j] * size / 1000
				}
			}
			if text[k] == ' ' {
				lastSpace = k
			}
			lineW += cw
		}
		para.end, para.w = end, lineW
		out = append(out, para)
		if end >= len(text) {
			break
		}
		start = end + 1
		if text[end] == '\r' && start < len(text) && text[start] == '\n' {
			start++
		}
	}
	return out
}

// Layout is text laid out in widget w of field f, as it would show.
func (ff *FormFiller) Layout(f *Field, w int, text string) *FieldLayout {
	a, _ := ff.d.resolve(ff.Form.Widgets[w].Ref).(Dict)
	s := ff.style(a)
	if s == nil {
		return &FieldLayout{}
	}
	return ff.layout(f, s, ff.shown(f, text), ff.plate(f, s))
}

// plate is the box a field's text is laid out in: its client box, less
// a combo box's button.
func (ff *FormFiller) plate(f *Field, s *fmStyle) [4]float64 {
	p := s.client
	if f.Kind == FieldCombo {
		p[2] = max(p[0], p[2]-13)
	}
	return p
}

// shown is a field's text as shown: a password's an asterisk for each
// character, a text field's cut at its MaxLen.
func (ff *FormFiller) shown(f *Field, text string) []rune {
	r := []rune(text)
	if f.Kind == FieldText && f.MaxLen > 0 && len(r) > f.MaxLen {
		r = r[:f.MaxLen]
	}
	if f.Kind == FieldText && f.Flags&FieldPassword != 0 {
		for k := range r {
			r[k] = '*'
		}
	}
	return r
}

// fmWriter writes an appearance's content, numbers as PDFium's WriteFloat
// and colors as GetColorAppStream write them.
type fmWriter struct{ bytes.Buffer }

func (w *fmWriter) num(v float64) *fmWriter {
	f := float64(float32(v))
	if math.Abs(f) < 1e-5 {
		w.WriteByte('0')
		return w
	}
	if f == math.Trunc(f) && math.Abs(f) < 1<<31 {
		w.WriteString(strconv.FormatInt(int64(f), 10))
		return w
	}
	s := strconv.FormatFloat(f, 'f', max(0, 8-1-int(math.Floor(math.Log10(math.Abs(f))))), 64)
	if strings.ContainsRune(s, '.') {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	w.WriteString(s)
	return w
}

func (w *fmWriter) nums(op string, v ...float64) {
	for i, x := range v {
		if i > 0 {
			w.WriteByte(' ')
		}
		w.num(x)
	}
	w.WriteString(" " + op + "\n")
}

// color writes color c's operator, op the gray one (g or G), with the
// six significant digits of a C++ stream.
func (w *fmWriter) color(c []float64, fill bool) {
	ops := [5]string{"", "G", "", "RG", "K"}
	if fill {
		ops = [5]string{"", "g", "", "rg", "k"}
	}
	if len(c) != 1 && len(c) != 3 && len(c) != 4 {
		return
	}
	for _, x := range c {
		w.WriteString(strconv.FormatFloat(x, 'g', 6, 64) + " ")
	}
	w.WriteString(ops[len(c)] + "\n")
}

// frame writes a widget's background and border (GetBackgroundAppStream,
// GetBorderAppStream).
func (w *fmWriter) frame(s *fmStyle) {
	if len(s.bg) > 0 {
		w.WriteString("q\n")
		w.color(s.bg, true)
		w.nums("re", 0, 0, s.w, s.h)
		w.WriteString("f\nQ\n")
	}
	if s.bw <= 0 || len(s.bc) == 0 {
		return
	}
	b := s.bw
	w.WriteString("q\n")
	switch s.border {
	case 'D':
		w.color(s.bc, false)
		w.nums("w", b)
		w.WriteString("[3] 0 d\n")
		w.nums("re", b/2, b/2, s.w-b, s.h-b)
		w.WriteString("S\n")
	case 'U':
		w.color(s.bc, true)
		w.nums("re", 0, 0, s.w, b)
		w.WriteString("f\n")
	default:
		w.color(s.bc, true)
		w.nums("re", 0, 0, s.w, s.h)
		w.nums("re", b, b, s.w-2*b, s.h-2*b)
		w.WriteString("f*\n")
	}
	w.WriteString("Q\n")
}

// text writes layout l's text, in its font's codes, each line moved to
// from the last (GetEditAppStream).
func (w *fmWriter) text(s *fmStyle, l *FieldLayout, text []rune, dx float64) {
	px, py := 0.0, 0.0
	first := true
	for _, ln := range l.Lines {
		if l.comb > 0 {
			for k := ln.Start; k < ln.End; k++ {
				c := l.Chars[k]
				w.nums("Td", c.X+dx-px, ln.Y-py)
				if first {
					w.WriteString("/" + s.fname.encode() + " ")
					w.nums("Tf", l.Size)
					first = false
				}
				px, py = c.X+dx, ln.Y
				w.show(s.font, text[k:k+1])
			}
			continue
		}
		w.nums("Td", ln.X+dx-px, ln.Y-py)
		if first {
			w.WriteString("/" + s.fname.encode() + " ")
			w.nums("Tf", l.Size)
			first = false
		}
		px, py = ln.X+dx, ln.Y
		if ln.End > ln.Start {
			w.show(s.font, text[ln.Start:ln.End])
		}
	}
}

func (w *fmWriter) show(f *pdfFont, text []rune) {
	var b bytes.Buffer
	for _, r := range text {
		if c, _, ok := fmCode(f, r); ok {
			b.WriteByte(c)
		}
	}
	writeString(&w.Buffer, String(b.Bytes()))
	w.WriteString(" Tj\n")
}

// FieldEdit is what a text field or combo box being edited shows: its
// text, the caret at a character index (-1 for none), the characters
// Sel0 to Sel1 selected, and its text moved left by Scroll points.
type FieldEdit struct {
	Text       string
	Caret      int
	Sel0, Sel1 int
	Scroll     float64
}

// appearance makes widget a's appearance for text, or, with e, for the
// field being edited as CPWL_Edit draws it: clipped to its box, the
// selection under the text, the caret over it.
func (ff *FormFiller) textAppearance(f *Field, a Dict, text string, e *FieldEdit) *Stream {
	s := ff.style(a)
	if s == nil {
		return nil
	}
	runes := ff.shown(f, text)
	plate := ff.plate(f, s)
	l := ff.layout(f, s, runes, plate)
	var w fmWriter
	w.frame(s)
	if l.comb > 0 && s.bw > 0 && len(s.bc) > 0 {
		w.WriteString("q\n")
		w.nums("w", s.bw)
		w.color(s.bc, false)
		w.WriteString(" 2 J 0 j\n")
		cw := (plate[2] - plate[0]) / float64(l.comb)
		for k := 1; k < l.comb; k++ {
			x := plate[0] + float64(k)*cw
			w.nums("m", x, plate[1])
			w.nums("l", x, plate[3])
			w.WriteString("S\n")
		}
		w.WriteString("Q\n")
	}
	color := s.color
	dx := 0.0
	if e != nil {
		dx = -e.Scroll
		// Chrome 143 draws the text of a field being edited with its
		// red and blue swapped.
		if len(color) == 3 {
			color = []float64{color[2], color[1], color[0]}
		}
	}
	if len(runes) > 0 || e != nil {
		w.WriteString("/Tx BMC\nq\n")
		cw, ch := 0.0, 0.0
		for _, c := range l.Chars {
			cw = max(cw, c.X+c.W-plate[0])
		}
		ch = float64(len(l.Lines)) * (l.Ascent - l.Descent)
		if e != nil || cw > plate[2]-plate[0]+1e-4 || ch > plate[3]-plate[1]+1e-4 {
			w.nums("re", plate[0], plate[1], plate[2]-plate[0], plate[3]-plate[1])
			w.WriteString("W\nn\n")
		}
		if e != nil && e.Sel1 > e.Sel0 {
			w.WriteString("q\n")
			w.color(fmSelection[:], true)
			for _, ln := range l.Lines {
				a, b := max(e.Sel0, ln.Start), min(e.Sel1, ln.End)
				if b <= a {
					continue
				}
				x0, x1 := l.Chars[a].X, l.Chars[b-1].X+l.Chars[b-1].W
				w.nums("re", x0+dx, ln.Y+l.Descent, x1-x0, l.Ascent-l.Descent)
			}
			w.WriteString("f\nQ\n")
		}
		if len(runes) > 0 {
			w.WriteString("BT\n")
			w.color(color, true)
			w.text(s, l, runes, dx)
			w.WriteString("ET\n")
		}
		if e != nil && e.Caret >= 0 {
			x, li := l.Caret(min(e.Caret, len(runes)))
			y := plate[1] + (plate[3]-plate[1]-(l.Ascent-l.Descent))/2 - l.Descent
			if li < len(l.Lines) {
				y = l.Lines[li].Y
			}
			w.WriteString("q\n0 G\n0 w\n")
			w.nums("m", x+dx, y+l.Descent)
			w.nums("l", x+dx, y+l.Ascent)
			w.WriteString("S\nQ\n")
		}
		w.WriteString("Q\nEMC\n")
	}
	if f.Kind == FieldCombo {
		w.comboButton(s)
	}
	return ff.formStream(s, w.Bytes())
}

// comboButton writes a combo box's drop button: a beveled gray box at
// its right with a triangle (SetAsComboBox, GetDropButtonAppStream).
func (w *fmWriter) comboButton(s *fmStyle) {
	x1, y0, y1 := s.client[2], s.client[1], s.client[3]
	x0 := x1 - 13
	if x0 < s.client[0] {
		return
	}
	w.WriteString("q\n0.862745 0.862745 0.862745 rg\n")
	w.nums("re", x0, y0, 13, y1-y0)
	w.WriteString("f\nQ\nq\nq\n1 g\n")
	pts := func(p ...float64) {
		for i := 0; i+1 < len(p); i += 2 {
			op := "l"
			if i == 0 {
				op = "m"
			}
			w.nums(op, p[i], p[i+1])
		}
		w.WriteString("f\n")
	}
	pts(x0+1, y0+1, x0+1, y1-1, x1-1, y1-1, x1-2, y1-2, x0+2, y1-2, x0+2, y0+2)
	w.WriteString("0.5 g\n")
	pts(x1-1, y1-1, x1-1, y0+1, x0+1, y0+1, x0+2, y0+2, x1-2, y0+2, x1-2, y1-2)
	w.WriteString("0 g\n")
	w.nums("re", x0, y0, 13, y1-y0)
	w.nums("re", x0+1, y0+1, 11, y1-y0-2)
	w.WriteString("f*\nQ\nQ\nq\n 0 g\n")
	cx, cy := x0+6.5, (y0+y1)/2
	w.nums("m", cx-3, cy+1.5)
	w.nums("l", cx+3, cy+1.5)
	w.nums("l", cx, cy-1.5)
	w.nums("l", cx-3, cy+1.5)
	w.WriteString("f\nQ\n")
}

// listAppearance makes a list box widget's appearance: its options from
// the top index down, the selected ones on the selection's navy in white
// (SetAsListBox); focused, as CPWL_ListBox draws it, the selected ones on
// the edit selection's blue, with a scroll bar if they do not all fit.
func (ff *FormFiller) listAppearance(f *Field, a Dict, sel []int, top int, focused bool) *Stream {
	s := ff.style(a)
	if s == nil {
		return nil
	}
	size := s.size
	if size == 0 {
		size = 12
	}
	asc, desc := fmMetrics(s.font)
	A, D := asc*size/1000, desc*size/1000
	var w fmWriter
	w.frame(s)
	c := s.client
	bar := focused && float64(len(f.Options))*(A-D) > c[3]-c[1]+1e-4 && c[2]-c[0] > 24
	if bar {
		c[2] -= 12
	}
	w.WriteString("/Tx BMC\nq\n")
	w.nums("re", c[0], c[1], c[2]-c[0], c[3]-c[1])
	w.WriteString("W\nn\n")
	y := c[3]
	for k := max(top, 0); k < len(f.Options); k++ {
		if y < c[1]-(A-D) {
			break
		}
		on := false
		for _, i := range sel {
			on = on || i == k
		}
		if on {
			w.WriteString("q\n")
			if focused {
				w.color(fmSelection[:], true)
			} else {
				w.WriteString("0 0.2 0.443137 rg\n")
			}
			w.nums("re", c[0], y-(A-D), c[2]-c[0], A-D)
			w.WriteString("f\nQ\n")
		}
		w.WriteString("BT\n")
		if on && !focused {
			w.WriteString("1 g\n")
		} else {
			w.color(s.color, true)
		}
		w.nums("Td", c[0], y-A)
		w.WriteString("/" + s.fname.encode() + " ")
		w.nums("Tf", size)
		w.show(s.font, []rune(f.Options[k].Label))
		w.WriteString("ET\n")
		y -= A - D
	}
	w.WriteString("Q\nEMC\n")
	if bar {
		rows := (s.client[3] - s.client[1]) / (A - D)
		w.scrollBar(c[2], s.client[1], s.client[3], float64(top), rows, float64(len(f.Options)))
	}
	return ff.formStream(s, w.Bytes())
}

// scrollBar writes a list's scroll bar, 12 wide from x between y0 and
// y1, as CPWL_ScrollBar draws it: a button at each end with its arrow,
// the track between, and the thumb over it for rows shown of n from top.
func (w *fmWriter) scrollBar(x, y0, y1, top, rows, n float64) {
	const bw = 12
	btn := func(by float64, up bool) {
		w.WriteString("q\n0.866667 g\n")
		w.nums("re", x, by, bw, bw)
		w.WriteString("f\n0.6 G\n")
		w.nums("re", x+0.5, by+0.5, bw-1, bw-1)
		w.WriteString("S\n0.5 g\n")
		cx, cy := x+bw/2, by+bw/2
		if up {
			w.nums("m", cx-2.5, cy-1.25)
			w.nums("l", cx+2.5, cy-1.25)
			w.nums("l", cx, cy+1.25)
		} else {
			w.nums("m", cx-2.5, cy+1.25)
			w.nums("l", cx+2.5, cy+1.25)
			w.nums("l", cx, cy-1.25)
		}
		w.WriteString("f\nQ\n")
	}
	w.WriteString("q\n1 g\n")
	w.nums("re", x, y0, bw, y1-y0)
	w.WriteString("f\n0.65 G\n")
	w.nums("m", x+2.5, y0+bw)
	w.nums("l", x+2.5, y1-bw)
	w.WriteString("S\n0.7 G\n")
	w.nums("m", x+bw-2.5, y0+bw)
	w.nums("l", x+bw-2.5, y1-bw)
	w.WriteString("S\nQ\n")
	btn(y1-bw, true)
	btn(y0, false)
	track := y1 - y0 - 2*bw
	if track > 4 && n > 0 {
		th := max(track*min(rows/n, 1), 6)
		ty := y1 - bw - (track-th)*min(top/max(n-rows, 1), 1) - th
		w.WriteString("q\n0.85 g\n")
		w.nums("re", x+1, ty, bw-2, th)
		w.WriteString("f\n0.6 G\n")
		w.nums("re", x+1.5, ty+0.5, bw-3, th-1)
		w.WriteString("S\nQ\n")
	}
}

// formStream is an appearance stream of content b for style s.
func (ff *FormFiller) formStream(s *fmStyle, b []byte) *Stream {
	dict := Dict{
		"Type": Name("XObject"), "Subtype": Name("Form"), "FormType": int64(1),
		"BBox":   Array{int64(0), int64(0), fmNum(s.w), fmNum(s.h)},
		"Matrix": Array{int64(1), int64(0), int64(0), int64(1), int64(0), int64(0)},
	}
	if r := ff.d.resolve(s.res); r != nil {
		dict["Resources"] = r
	}
	return &Stream{Dict: dict, Raw: b}
}

func fmNum(v float64) Object {
	if v == math.Trunc(v) {
		return int64(v)
	}
	return v
}

// FieldChange is the objects a change to a form made: their numbers, and
// the pages whose appearance it changed.
type FieldChange struct {
	Objects []int
	Pages   []int
}

func (c *FieldChange) add(n, page int) {
	c.Objects = append(c.Objects, n)
	for _, p := range c.Pages {
		if p == page {
			return
		}
	}
	if page >= 0 {
		c.Pages = append(c.Pages, page)
	}
}

// setAP gives widget wi the normal appearance s, as a new object, the one
// it had taken away (CPDFSDK_AppStream::Write).
func (ff *FormFiller) setAP(wi int, a Dict, s *Stream, ch *FieldChange) Dict {
	d := ff.d
	ap, _ := d.resolve(a["AP"]).(Dict)
	if old, ok := ap["N"].(Ref); ok {
		if _, ok := d.resolve(old).(*Stream); ok {
			d.SetObject(old.Num, nil)
			ch.add(old.Num, -1)
		}
	}
	n := d.NewObject()
	d.SetObject(n, s)
	ch.add(n, -1)
	nap := Dict{}
	if ap != nil {
		nap = ap.Clone()
	}
	nap["N"] = Ref{Num: n}
	a["AP"] = nap
	return a
}

// fieldDict is field f's dictionary, a copy to change.
func (ff *FormFiller) fieldDict(f *Field) Dict {
	a, _ := ff.d.resolve(f.Ref).(Dict)
	if a == nil {
		return Dict{}
	}
	return a.Clone()
}

// SetText gives a text field or editable combo box the value text, and
// each of its widgets the appearance of it (CPDF_FormField::SetValue,
// then the widgets' ResetAppearance).
func (ff *FormFiller) SetText(f *Field, text string) FieldChange {
	if f.Kind == FieldText && f.MaxLen > 0 {
		if r := []rune(text); len(r) > f.MaxLen {
			text = string(r[:f.MaxLen])
		}
	}
	var ch FieldChange
	fd := ff.fieldDict(f)
	fd["V"] = EncodeText(text)
	if f.Kind == FieldCombo {
		delete(fd, "I")
		for k, o := range f.Options {
			if o.Label == text || o.Export == text {
				fd["I"] = Array{int64(k)}
				break
			}
		}
	}
	ff.commit(f, fd, &ch, func(a Dict) *Stream { return ff.textAppearance(f, a, text, nil) })
	return ch
}

// SetSelected selects a choice field's options sel, its value their
// export values (CPDF_FormField::SetItemSelection).
func (ff *FormFiller) SetSelected(f *Field, sel []int) FieldChange {
	var ch FieldChange
	fd := ff.fieldDict(f)
	var vals Array
	var idx Array
	for _, k := range sel {
		if k >= 0 && k < len(f.Options) {
			vals = append(vals, EncodeText(f.Options[k].Export))
			idx = append(idx, int64(k))
		}
	}
	switch len(vals) {
	case 0:
		delete(fd, "V")
		delete(fd, "I")
	case 1:
		fd["V"] = vals[0]
		fd["I"] = idx
	default:
		fd["V"] = vals
		fd["I"] = idx
	}
	text := ""
	if len(sel) > 0 && sel[0] >= 0 && sel[0] < len(f.Options) {
		text = f.Options[sel[0]].Label
	}
	ff.commit(f, fd, &ch, func(a Dict) *Stream {
		if f.Kind == FieldList {
			top, _ := num(ff.d.resolve(a["TI"]))
			return ff.listAppearance(f, a, sel, int(top), false)
		}
		return ff.textAppearance(f, a, text, nil)
	})
	return ch
}

// commit puts field dictionary fd in place, and each widget's new
// appearance ap gives it.
func (ff *FormFiller) commit(f *Field, fd Dict, ch *FieldChange, ap func(Dict) *Stream) {
	d := ff.d
	for _, wi := range f.Widgets {
		w := &ff.Form.Widgets[wi]
		a := fd
		if w.Ref != f.Ref {
			old, _ := d.resolve(w.Ref).(Dict)
			if old == nil {
				continue
			}
			a = old.Clone()
		}
		if s := ap(a); s != nil {
			ff.setAP(wi, a, s, ch)
		}
		d.SetObject(w.Ref.Num, a)
		ch.add(w.Ref.Num, w.Page)
	}
	if !ff.isWidget(f) {
		d.SetObject(f.Ref.Num, fd)
		ch.add(f.Ref.Num, -1)
	}
}

func (ff *FormFiller) isWidget(f *Field) bool {
	for _, wi := range f.Widgets {
		if ff.Form.Widgets[wi].Ref == f.Ref {
			return true
		}
	}
	return false
}

// SetChecked turns check box or radio button widget wi on or off: the
// field's value its on state or Off, each widget's appearance state its
// own on state if that is the value, else Off (CPDF_FormField::
// CheckControl).
func (ff *FormFiller) SetChecked(f *Field, wi int, on bool) FieldChange {
	var ch FieldChange
	d := ff.d
	v := Name("Off")
	if on {
		v = ff.Form.Widgets[wi].On
	}
	fd := ff.fieldDict(f)
	fd["V"] = v
	for _, k := range f.Widgets {
		w := &ff.Form.Widgets[k]
		var a Dict
		if w.Ref == f.Ref {
			a = fd
		} else {
			old, _ := d.resolve(w.Ref).(Dict)
			if old == nil {
				continue
			}
			a = old.Clone()
		}
		state := Name("Off")
		if on && (k == wi || f.Flags&FieldRadiosInUnison != 0 || f.Kind == FieldCheckBox) && w.On == v {
			state = v
		}
		a["AS"] = state
		d.SetObject(w.Ref.Num, a)
		ch.add(w.Ref.Num, w.Page)
	}
	if !ff.isWidget(f) {
		d.SetObject(f.Ref.Num, fd)
		ch.add(f.Ref.Num, -1)
	}
	return ch
}

// EditAppearance is widget wi of text field or combo box f as it shows
// while being edited, e.
func (ff *FormFiller) EditAppearance(f *Field, wi int, e FieldEdit) *Stream {
	a, _ := ff.d.resolve(ff.Form.Widgets[wi].Ref).(Dict)
	if a == nil {
		return nil
	}
	return ff.textAppearance(f, a, e.Text, &e)
}

// ListAppearance is list box widget wi with options sel selected and
// option top at its top.
func (ff *FormFiller) ListAppearance(f *Field, wi int, sel []int, top int) *Stream {
	a, _ := ff.d.resolve(ff.Form.Widgets[wi].Ref).(Dict)
	if a == nil {
		return nil
	}
	return ff.listAppearance(f, a, sel, top, true)
}

// ListRow is the height of a list box widget's rows, and its client box.
func (ff *FormFiller) ListRow(wi int) (float64, [4]float64) {
	a, _ := ff.d.resolve(ff.Form.Widgets[wi].Ref).(Dict)
	s := ff.style(a)
	if s == nil {
		return 0, [4]float64{}
	}
	size := s.size
	if size == 0 {
		size = 12
	}
	asc, desc := fmMetrics(s.font)
	return (asc - desc) * size / 1000, s.client
}

// PopupAppearance is the list a combo box widget wi drops down, as
// CPWL_ComboBox shows it under the box: rows of its options in its font,
// white inside a black border, option cur on the selection's blue; at
// most rows of them. Its rectangle is in the page's default user space.
func (ff *FormFiller) PopupAppearance(f *Field, wi int, cur, top, rows int) (*Stream, [4]float64) {
	w := &ff.Form.Widgets[wi]
	a, _ := ff.d.resolve(w.Ref).(Dict)
	s := ff.style(a)
	if s == nil || len(f.Options) == 0 || rows <= 0 {
		return nil, [4]float64{}
	}
	size := s.size
	if size == 0 {
		size = 12
	}
	asc, desc := fmMetrics(s.font)
	A, D := asc*size/1000, desc*size/1000
	rows = min(rows, len(f.Options))
	ww, hh := s.w, float64(rows)*(A-D)+2
	var b fmWriter
	b.WriteString("q\n1 g\n")
	b.nums("re", 0, 0, ww, hh)
	b.WriteString("f\n0 g\n")
	b.nums("re", 0, 0, ww, hh)
	b.nums("re", 1, 1, ww-2, hh-2)
	b.WriteString("f*\n")
	b.nums("re", 1, 1, ww-2, hh-2)
	b.WriteString("W\nn\n")
	y := hh - 1
	for k := max(top, 0); k < len(f.Options) && k < top+rows; k++ {
		if k == cur {
			b.WriteString("q\n")
			b.color(fmSelection[:], true)
			b.nums("re", 1, y-(A-D), ww-2, A-D)
			b.WriteString("f\nQ\n")
		}
		b.WriteString("BT\n")
		b.color(s.color, true)
		b.nums("Td", 2, y-A)
		b.WriteString("/" + s.fname.encode() + " ")
		b.nums("Tf", size)
		b.show(s.font, []rune(f.Options[k].Label))
		b.WriteString("ET\n")
		y -= A - D
	}
	b.WriteString("Q\n")
	st := &fmStyle{w: ww, h: hh, res: s.res}
	r := w.Rect
	return ff.formStream(st, b.Bytes()), [4]float64{r[0], r[1] - hh, r[0] + ww, r[1]}
}
