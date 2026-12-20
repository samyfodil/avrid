package style

import (
	"unicode/utf8"

	"github.com/samyfodil/avrid/dom"
)

// hints applies the presentational attributes the HTML standard's rendering
// section maps to CSS. They sit between the built-in sheet and style="".
func hints(d *dom.Document, n dom.Ref, t dom.Tag, s *Style, ps *Style, cs *counterStyles) {
	if len(d.Attrs(n)) == 0 && t != dom.TagTd && t != dom.TagTh {
		return // cells take hints from their table's attributes
	}
	attr := func(name string) ([]byte, bool) { return d.Attr(n, name) }
	// Their lengths are zoomed, as the properties' are.
	z := s.ZoomFactor()
	zpx := func(px float32, pct bool) float32 {
		if pct {
			return px
		}
		return px * z
	}
	if d.NS(n) == dom.NSSVG {
		if t == dom.TagSvg {
			// An outer <svg>'s width and height map to the properties.
			if v, ok := attr("width"); ok {
				if px, pct, ok := svgLength(v); ok {
					s.Width = zpx(px, pct)
					s.Flags &^= PctWidth | FitContent
					if pct {
						s.Flags |= PctWidth
					}
				}
			}
			if v, ok := attr("height"); ok {
				if px, pct, ok := svgLength(v); ok {
					s.Height = zpx(px, pct)
					s.Flags &^= PctHeight
					if pct {
						s.Flags |= PctHeight
					}
				}
			}
		}
		return
	}
	if v, ok := attr("contenteditable"); ok {
		switch {
		case len(v) == 0 || equalFold(v, "true") || equalFold(v, "false"):
			s.PlainEdit = false
			if !equalFold(v, "false") {
				s.OverflowWrap = WrapBreakWord
			}
		case equalFold(v, "plaintext-only"):
			s.PlainEdit = true
			s.OverflowWrap = WrapBreakWord
		}
	}
	if v, ok := attr("bgcolor"); ok {
		switch t {
		case dom.TagBody, dom.TagTable, dom.TagThead, dom.TagTbody, dom.TagTfoot, dom.TagTr,
			dom.TagTd, dom.TagTh, dom.TagMarquee:
			if c, ok := legacyColor(v); ok {
				s.Background = c
			}
		}
	}
	width := func(nonzero bool) {
		if v, ok := attr("width"); ok {
			if px, pct, ok := dimension(v); ok && (!nonzero || px > 0) {
				s.Width = zpx(px, pct)
				s.Flags &^= PctWidth | FitContent
				if pct {
					s.Flags |= PctWidth
				}
			}
		}
	}
	height := func(nonzero, pctOK bool) {
		if v, ok := attr("height"); ok {
			if px, pct, ok := dimension(v); ok && (pctOK || !pct) && (!nonzero || px > 0) {
				s.Height = zpx(px, pct)
				s.Flags &^= PctHeight
				if pct {
					s.Flags |= PctHeight
				}
			}
		}
	}
	// textAlign maps the align attribute to text-align, its -webkit-
	// values for webkit, as Chrome maps a div's, a p's and table parts'.
	textAlign := func(webkit bool) {
		v, ok := attr("align")
		if !ok {
			return
		}
		w := Align(0)
		if webkit {
			w = AlignWebkit
		}
		var a Align
		switch {
		case equalFold(v, "left"):
			a = AlignLeft | w
		case equalFold(v, "right"):
			a = AlignRight | w
		case equalFold(v, "center"), equalFold(v, "middle"):
			a = AlignCenter | w
		case equalFold(v, "absmiddle") && webkit && t != dom.TagDiv && t != dom.TagP:
			a = AlignCenter
		case equalFold(v, "justify"):
			a = AlignJustify
		default:
			return
		}
		s.Align = s.Align&^(AlignText|AlignWebkit) | a
	}
	valign := func() {
		v, ok := attr("valign")
		if !ok {
			return
		}
		switch {
		case equalFold(v, "top"):
			s.VAlign = VTop
		case equalFold(v, "middle"), equalFold(v, "center"):
			s.VAlign = VMiddle
		case equalFold(v, "bottom"):
			s.VAlign = VBottom
		case equalFold(v, "baseline"):
			s.VAlign = VBaseline
		}
	}
	replaced := func() {
		width(false)
		height(false, true)
		if v, ok := attr("hspace"); ok {
			if px, pct, ok := dimension(v); ok && !pct {
				s.Margin[Left], s.Margin[Right] = px*z, px*z
			}
		}
		if v, ok := attr("vspace"); ok {
			if px, pct, ok := dimension(v); ok && !pct {
				s.Margin[Top], s.Margin[Bottom] = px*z, px*z
			}
		}
		if v, ok := attr("align"); ok {
			switch {
			case equalFold(v, "top"):
				s.VAlign = VTop
			case equalFold(v, "middle"), equalFold(v, "absmiddle"), equalFold(v, "abscenter"):
				s.VAlign = VMiddle
			case equalFold(v, "bottom"), equalFold(v, "baseline"):
				s.VAlign = VBaseline
			case equalFold(v, "texttop"):
				s.VAlign = VTextTop
			case equalFold(v, "left"):
				s.Float, s.VAlign = FloatLeft, VTop
			case equalFold(v, "right"):
				s.Float, s.VAlign = FloatRight, VTop
			}
		}
	}
	switch t {
	case dom.TagBody:
		if v, ok := attr("text"); ok {
			if c, ok := legacyColor(v); ok {
				s.Color = c
			}
		}
		margin := func(name string, sides ...int) {
			if v, ok := attr(name); ok {
				if px, pct, ok := dimension(v); ok && !pct {
					for _, i := range sides {
						s.Margin[i] = px * z
					}
				}
			}
		}
		margin("marginheight", Top, Bottom)
		margin("topmargin", Top)
		margin("bottommargin", Bottom)
		margin("marginwidth", Left, Right)
		margin("leftmargin", Left)
		margin("rightmargin", Right)
	case dom.TagCaption:
		// A caption's align is its caption-side.
		if v, ok := attr("align"); ok {
			switch {
			case equalFold(v, "bottom"):
				s.Flags |= CaptionBottom
			case equalFold(v, "top"):
				s.Flags &^= CaptionBottom
			}
		}
	case dom.TagDiv, dom.TagThead, dom.TagTbody, dom.TagTfoot, dom.TagTr, dom.TagTd, dom.TagTh:
		textAlign(true)
		switch t {
		case dom.TagThead, dom.TagTbody, dom.TagTfoot, dom.TagTr:
			valign()
			if t == dom.TagTr {
				height(false, false)
			}
		case dom.TagTd, dom.TagTh:
			valign()
			width(true)
			height(true, false)
			if _, ok := attr("nowrap"); ok {
				s.WhiteSpace = WSNoWrap
			}
			if table := ancestorTable(d, n); table != 0 {
				if v, ok := d.Attr(table, "cellpadding"); ok {
					if px, ok := nonNegative(v); ok {
						px *= z
						s.Pad = [4]float32{px, px, px, px}
					}
				}
				if px, ok := tableBorder(d, table); ok && px > 0 {
					s.SetBorder(lineSnap(z), BorderInset)
				}
			}
		}
	case dom.TagP:
		textAlign(true)
	case dom.TagH1, dom.TagH2, dom.TagH3, dom.TagH4, dom.TagH5, dom.TagH6, dom.TagLegend:
		textAlign(false)
	case dom.TagTable:
		width(true)
		height(false, true)
		if px, ok := tableBorder(d, n); ok && px > 0 {
			s.SetBorder(lineSnap(px*z), BorderOutset)
		}
		if v, ok := attr("cellspacing"); ok {
			if px, ok := nonNegative(v); ok {
				px *= z
				s.Spacing = [2]float32{px, px}
			}
		}
		if v, ok := attr("align"); ok {
			switch {
			case equalFold(v, "center"):
				s.Flags |= AutoLeft | AutoRight
			case equalFold(v, "left"):
				s.Float = FloatLeft
			case equalFold(v, "right"):
				s.Float = FloatRight
			}
		}
	case dom.TagBr:
		if v, ok := attr("clear"); ok {
			switch {
			case equalFold(v, "left"):
				s.Clear = ClearLeft
			case equalFold(v, "right"):
				s.Clear = ClearRight
			case equalFold(v, "all"), equalFold(v, "both"):
				s.Clear = ClearBoth
			}
		}
	case dom.TagCol, dom.TagColgroup:
		width(false)
	case dom.TagHr:
		if v, ok := attr("align"); ok {
			switch {
			case equalFold(v, "left"):
				s.Flags &^= AutoLeft
			case equalFold(v, "right"):
				s.Flags &^= AutoRight
			}
		}
		width(true)
		_, noshade := attr("noshade")
		if v, ok := attr("color"); ok {
			if c, ok := legacyColor(v); ok {
				s.SideStyle = [4]BorderStyle{BorderSolid, BorderSolid, BorderSolid, BorderSolid}
				s.SetBorderColor(c)
				s.Background = c
			}
		} else if noshade {
			s.SideStyle = [4]BorderStyle{BorderSolid, BorderSolid, BorderSolid, BorderSolid}
			s.SetBorderColor(0xff808080)
			s.Background = 0xff808080
		}
		if v, ok := attr("size"); ok {
			if px, ok := nonNegative(v); ok {
				if px == 1 {
					s.Border[Bottom] = 0
				} else if px > 1 {
					s.Height = (px - 2) * z
				}
			}
		}
	case dom.TagFont:
		if v, ok := attr("color"); ok {
			if c, ok := legacyColor(v); ok {
				s.Color = c
			}
		}
		if v, ok := attr("size"); ok {
			if k, ok := legacyFontSize(v); ok {
				// Blink maps it to a keyword, x-small to xxx-large.
				s.Size = keywordSizes[0][k] * z
				s.FontBits = s.FontBits&^(FontAbsSize|fontKeyword) | uint8(k+1)<<FontKeywordShift
			}
		}
	case dom.TagImg, dom.TagObject, dom.TagEmbed, dom.TagIframe, dom.TagVideo,
		dom.TagApplet, dom.TagMarquee:
		replaced()
		if t == dom.TagImg || t == dom.TagObject {
			if v, ok := attr("border"); ok {
				if px, ok := nonNegative(v); ok {
					s.SetBorder(px, BorderSolid)
				}
			}
		}
		if t == dom.TagIframe {
			if v, ok := attr("frameborder"); ok && (len(v) == 1 && v[0] == '0' || equalFold(v, "no")) {
				s.SetBorder(0, BorderNone)
			}
		}
	case dom.TagInput:
		if inputType(d, n) == "image" {
			replaced()
		}
	case dom.TagOl, dom.TagUl, dom.TagLi:
		if v, ok := attr("type"); ok {
			if name := listType(v); name != "" {
				s.List = cs.named([]byte(name))
			}
		}
	case dom.TagPre:
		if _, ok := attr("wrap"); ok {
			s.WhiteSpace = WSPreWrap
		}
	case dom.TagTextarea:
		// HTMLTextAreaElement::CollectStyleForPresentationAttribute.
		if v, ok := attr("wrap"); ok && equalFold(v, "off") {
			s.WhiteSpace = WSPre
			s.OverflowWrap = 0
		}
	}
}

// listType is the list style a type attribute names, "" if none.
func listType(v []byte) string {
	if len(v) == 1 {
		switch v[0] {
		case '1':
			return "decimal"
		case 'a':
			return "lower-alpha"
		case 'A':
			return "upper-alpha"
		case 'i':
			return "lower-roman"
		case 'I':
			return "upper-roman"
		}
	}
	switch {
	case equalFold(v, "disc"):
		return "disc"
	case equalFold(v, "circle"), equalFold(v, "round"):
		return "circle"
	case equalFold(v, "square"):
		return "square"
	case equalFold(v, "none"):
		return "none"
	}
	return ""
}

// ancestorTable is the table a cell belongs to.
func ancestorTable(d *dom.Document, n dom.Ref) dom.Ref {
	for p, k := d.Parent(n), 0; p != 0 && k < 3; p, k = d.Parent(p), k+1 {
		if d.IsHTML(p, dom.TagTable) {
			return p
		}
	}
	return 0
}

// tableBorder parses a table's border attribute; present but empty or
// invalid means 1.
func tableBorder(d *dom.Document, table dom.Ref) (float32, bool) {
	v, ok := d.Attr(table, "border")
	if !ok {
		return 0, false
	}
	if px, ok := nonNegative(v); ok {
		return px, true
	}
	return 1, true
}

func isSpaceByte(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

// nonNegative is the standard's rules for parsing non-negative integers.
func nonNegative(v []byte) (float32, bool) {
	i := 0
	for i < len(v) && isSpaceByte(v[i]) {
		i++
	}
	if i < len(v) && v[i] == '+' {
		i++
	}
	start := i
	var n float32
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		n = min(float32(n*10)+float32(v[i]-'0'), 1e7)
		i++
	}
	return n, i > start
}

// dimension is the standard's rules for parsing dimension values: a
// non-negative number of px, or a percentage, ignoring trailing garbage.
func dimension(v []byte) (px float32, pct, ok bool) {
	i := 0
	for i < len(v) && isSpaceByte(v[i]) {
		i++
	}
	if i < len(v) && v[i] == '+' {
		i++
	}
	if i == len(v) || v[i] < '0' || v[i] > '9' {
		return 0, false, false
	}
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		px = min(float32(px*10)+float32(v[i]-'0'), 1e7)
		i++
	}
	if i < len(v) && v[i] == '.' {
		i++
		scale := float32(0.1)
		for i < len(v) && v[i] >= '0' && v[i] <= '9' {
			px += float32(float32(v[i]-'0') * scale)
			scale /= 10
			i++
		}
	}
	return px, i < len(v) && v[i] == '%', true
}

// legacyFontSize maps <font size> (1-7, or relative to 3) to its size
// keyword's index in keywordSizes.
func legacyFontSize(v []byte) (int, bool) {
	i := 0
	for i < len(v) && isSpaceByte(v[i]) {
		i++
	}
	if i == len(v) {
		return 0, false
	}
	mode := byte(0)
	if v[i] == '+' || v[i] == '-' {
		mode = v[i]
		i++
	}
	n, ok := nonNegative(v[i:])
	if !ok || (i < len(v) && isSpaceByte(v[i])) {
		return 0, false
	}
	k := int(n)
	switch mode {
	case '+':
		k = 3 + k
	case '-':
		k = 3 - k
	}
	return max(1, min(7, k)), true
}

func containsFold(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if equalFold(b[i:i+len(s)], s) {
			return true
		}
	}
	return false
}

func hexVal(c byte) (uint32, bool) {
	switch {
	case c >= '0' && c <= '9':
		return uint32(c - '0'), true
	case c >= 'a' && c <= 'f':
		return uint32(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return uint32(c-'A') + 10, true
	}
	return 0, false
}

// legacyColor is the standard's rules for parsing a legacy color value, the
// lenient parser behind bgcolor="chucknorris".
func legacyColor(v []byte) (uint32, bool) {
	start, end := 0, len(v)
	for start < end && isSpaceByte(v[start]) {
		start++
	}
	for end > start && isSpaceByte(v[end-1]) {
		end--
	}
	v = v[start:end]
	if len(v) == 0 || equalFold(v, "transparent") {
		return 0, false
	}
	var lb [32]byte
	if len(v) <= len(lb) {
		if c, ok := namedColors[string(lowerBytes(lb[:], v))]; ok {
			return rgb(c>>16, c>>8&0xff, c&0xff), true
		}
	}
	if len(v) == 4 && v[0] == '#' {
		r, ok1 := hexVal(v[1])
		g, ok2 := hexVal(v[2])
		b, ok3 := hexVal(v[3])
		if ok1 && ok2 && ok3 {
			return rgb(r*17, g*17, b*17), true
		}
	}
	var buf [128]byte
	n := 0
	for i := 0; i < len(v) && n < len(buf); {
		r, size := utf8.DecodeRune(v[i:])
		i += size
		switch {
		case r > 0xffff:
			buf[n] = '0'
			n++
			if n < len(buf) {
				buf[n] = '0'
				n++
			}
		case r < utf8.RuneSelf:
			buf[n] = byte(r)
			n++
		default:
			buf[n] = '0'
			n++
		}
	}
	s := buf[:n]
	if len(s) > 0 && s[0] == '#' {
		s = s[1:]
	}
	for i, c := range s {
		if _, ok := hexVal(c); !ok {
			s[i] = '0'
		}
	}
	var padded [130]byte
	m := copy(padded[:], s)
	for m == 0 || m%3 != 0 {
		padded[m] = '0'
		m++
	}
	l := m / 3
	parts := [3][]byte{padded[:l], padded[l : 2*l], padded[2*l : m]}
	if l > 8 {
		for i := range parts {
			parts[i] = parts[i][l-8:]
		}
		l = 8
	}
	for l > 2 && parts[0][0] == '0' && parts[1][0] == '0' && parts[2][0] == '0' {
		for i := range parts {
			parts[i] = parts[i][1:]
		}
		l--
	}
	var c [3]uint32
	for i := range parts {
		p := parts[i][:min(l, 2)]
		for _, ch := range p {
			h, _ := hexVal(ch)
			c[i] = c[i]*16 + h
		}
	}
	return rgb(c[0], c[1], c[2]), true
}
