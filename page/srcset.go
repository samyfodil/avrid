package page

import (
	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/pagemem"
)

// imageSource is the URL image element n shows and the pixel density of
// that image (HTML "select an image source", at a device pixel ratio of 1):
// the first matching source of a parent picture, else its own srcset with
// src as the 1x candidate, else src.
func imageSource(d *dom.Document, n dom.Ref, md *css.Media, scratch *pagemem.Arena) (url []byte, density float32, ok bool) {
	if p := d.Parent(n); p != 0 && d.IsHTML(p, dom.TagPicture) {
		for c := d.FirstChild(p); c != 0 && c != n; c = d.Next(c) {
			if !d.IsHTML(c, dom.TagSource) {
				continue
			}
			set, ok := d.Attr(c, "srcset")
			if !ok || isSpace(set) {
				continue
			}
			if ref, l, ok := attrRef(d, c, "media"); ok && !md.MatchMediaText(scratch, ref, l) {
				continue
			}
			if t, ok := d.Attr(c, "type"); ok && !imageType(t) {
				continue
			}
			if url, density, ok := pickCandidate(set, nil, sourceSize(d, c, md, scratch)); ok {
				return url, density, true
			}
		}
	}
	src, hasSrc := d.Attr(n, "src")
	if hasSrc && isSpace(src) {
		src, hasSrc = nil, false
	}
	if set, ok := d.Attr(n, "srcset"); ok {
		if url, density, ok := pickCandidate(set, src, sourceSize(d, n, md, scratch)); ok {
			return url, density, true
		}
	}
	return src, 1, hasSrc
}

// ImageURL is the URL of the image img element n shows, as its currentSrc
// gives it: its picture's first matching source's, else its srcset's or
// src's; "" if it has none.
func (n Node) ImageURL() string {
	p := n.p
	if n.Type() != ElementNode || !p.doc.IsHTML(n.ref(), dom.TagImg) {
		return ""
	}
	defer p.scratch.Reset()
	md := p.opt.media()
	src, _, ok := imageSource(p.doc, n.ref(), &md, &p.scratch)
	if !ok {
		return ""
	}
	return string(resolve(&p.scratch, heldBase(&p.scratch, &p.opt, n.ref(), heldLoad, []byte(p.baseOf(n.ref()).String())), src))
}

// imageType reports whether MIME type t, as in a source's type attribute,
// is one the decoders read, or empty, which Chrome takes as any.
func imageType(t []byte) bool {
	t = trimSpace(t)
	for i, c := range t {
		if c == ';' {
			t = trimSpace(t[:i])
			break
		}
	}
	if len(t) == 0 {
		return true
	}
	for _, s := range [...]string{"image/png", "image/apng", "image/jpeg", "image/jpg", "image/pjpeg", "image/gif", "image/webp", "image/svg+xml"} {
		if asciiEqualFold(t, s) {
			return true
		}
	}
	return false
}

// pickCandidate chooses from srcset set, with src (if not nil) as a 1x
// candidate unless set has one or uses width descriptors, the lowest
// density of at least 1, or failing that the highest. size is the source
// size in px that width descriptors are relative to.
func pickCandidate(set, src []byte, size float32) (url []byte, density float32, ok bool) {
	var best []byte
	var bestD float32
	hasOne, hasW := false, false
	consider := func(u []byte, d float32) {
		switch {
		case best == nil,
			d >= 1 && (bestD < 1 || d < bestD),
			d < 1 && bestD < 1 && d > bestD:
			best, bestD = u, d
		}
	}
	forCandidates(set, func(u []byte, d float32, w bool) {
		hasOne = hasOne || !w && d == 1
		hasW = hasW || w
		if w {
			d /= max(size, 1)
		}
		if d > 0 {
			consider(u, d)
		}
	})
	if src != nil && !hasOne && !hasW {
		consider(src, 1)
	}
	return best, bestD, best != nil
}

// forCandidates calls f for each valid image candidate of srcset set with
// its URL and either its density or, with w set, its width descriptor.
func forCandidates(set []byte, f func(url []byte, v float32, w bool)) {
	i := 0
	for i < len(set) {
		for i < len(set) && (isHTMLSpace(set[i]) || set[i] == ',') {
			i++
		}
		start := i
		for i < len(set) && !isHTMLSpace(set[i]) {
			i++
		}
		url := set[start:i]
		if len(url) == 0 {
			return
		}
		var desc []byte
		if url[len(url)-1] == ',' {
			for len(url) > 0 && url[len(url)-1] == ',' {
				url = url[:len(url)-1]
			}
		} else {
			start, depth := i, 0
			for i < len(set) && (set[i] != ',' || depth > 0) {
				switch set[i] {
				case '(':
					depth++
				case ')':
					depth = max(depth-1, 0)
				}
				i++
			}
			desc = set[start:i]
		}
		if len(url) == 0 {
			continue
		}
		v, w, valid, seen := float32(1), false, true, false
		for j := 0; j < len(desc) && valid; {
			for j < len(desc) && isHTMLSpace(desc[j]) {
				j++
			}
			k := j
			for j < len(desc) && !isHTMLSpace(desc[j]) {
				j++
			}
			if j == k {
				break
			}
			tok := desc[k:j]
			unit := tok[len(tok)-1]
			if unit == 'h' {
				continue
			}
			num, ok := parseDecimal(tok[:len(tok)-1])
			switch {
			case seen || !ok || num <= 0:
				valid = false
			case unit == 'x':
				v = float32(num)
			case unit == 'w' && num == float64(int64(num)):
				v, w = float32(num), true
			default:
				valid = false
			}
			seen = true
		}
		if valid {
			f(url, v, w)
		}
	}
}

// parseDecimal reads a valid floating-point number, digits with an
// optional fraction and exponent.
func parseDecimal(b []byte) (float64, bool) {
	var v float64
	i, digits := 0, 0
	for ; i < len(b) && '0' <= b[i] && b[i] <= '9'; i++ {
		v, digits = float64(v*10)+float64(b[i]-'0'), digits+1
	}
	if i < len(b) && b[i] == '.' {
		i++
		for f := 0.1; i < len(b) && '0' <= b[i] && b[i] <= '9'; i, f = i+1, f/10 {
			v, digits = v+float64(float64(b[i]-'0')*f), digits+1
		}
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		i++
		neg := false
		if i < len(b) && (b[i] == '+' || b[i] == '-') {
			neg = b[i] == '-'
			i++
		}
		e, n := 0, 0
		for ; i < len(b) && '0' <= b[i] && b[i] <= '9'; i++ {
			e, n = min(e*10+int(b[i]-'0'), 400), n+1
		}
		if n == 0 {
			return 0, false
		}
		for ; e > 0; e-- {
			if neg {
				v /= 10
			} else {
				v *= 10
			}
		}
	}
	return v, i == len(b)
}

// sourceSize is the px width element n's sizes attribute picks: the
// length of its first entry whose media condition matches, else 100vw.
func sourceSize(d *dom.Document, n dom.Ref, md *css.Media, scratch *pagemem.Arena) float32 {
	vw := float32(md.Width)
	ref, l, ok := attrRef(d, n, "sizes")
	if !ok {
		return vw
	}
	toks := pagemem.NewVec[css.Token](scratch, 16)
	css.Tokenize(scratch, ref, l, &toks)
	t := toks.Slice()
	mem := scratch.Memory()
	start, depth := 0, 0
	for i := range t {
		switch t[i].Kind {
		case css.Function, css.LParen, css.LBracket, css.LBrace:
			depth++
		case css.RParen, css.RBracket, css.RBrace:
			depth--
		}
		if depth > 0 || t[i].Kind != css.Comma && t[i].Kind != css.EOF {
			continue
		}
		last := i - 1
		for last >= start && t[last].Kind == css.Whitespace {
			last--
		}
		if last >= start {
			if px, ok := sizeLength(mem, &t[last], md); ok && md.MatchMedia(mem, t, start, last) {
				return px
			}
		}
		start = i + 1
	}
	return vw
}

// sizeLength is the px value of length token t in a sizes entry.
func sizeLength(mem *pagemem.Memory, t *css.Token, md *css.Media) (float32, bool) {
	if t.Kind == css.Number && t.Num == 0 {
		return 0, true
	}
	if t.Kind != css.Dimension || t.Num < 0 {
		return 0, false
	}
	v := float32(t.Num)
	switch u := css.Text(mem, t); {
	case asciiEqualFold(u, "px"):
		return v, true
	case asciiEqualFold(u, "vw"):
		return v * float32(md.Width) / 100, true
	case asciiEqualFold(u, "vh"):
		return v * float32(md.Height) / 100, true
	case asciiEqualFold(u, "vmin"):
		return v * float32(min(md.Width, md.Height)) / 100, true
	case asciiEqualFold(u, "vmax"):
		return v * float32(max(md.Width, md.Height)) / 100, true
	case asciiEqualFold(u, "em"), asciiEqualFold(u, "rem"):
		return v * 16, true
	}
	return 0, false
}

// attrRef is where the value of n's attribute name lies in page memory.
func attrRef(d *dom.Document, n dom.Ref, name string) (pagemem.Ref, uint32, bool) {
	attrs := d.Attrs(n)
	for i := range attrs {
		at := &attrs[i]
		if at.NS == dom.NSNone && string(d.AttrName(at)) == name {
			return at.Value, at.ValueLen, true
		}
	}
	return 0, 0, false
}

func isHTMLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && isHTMLSpace(b[0]) {
		b = b[1:]
	}
	for len(b) > 0 && isHTMLSpace(b[len(b)-1]) {
		b = b[:len(b)-1]
	}
	return b
}

func asciiEqualFold(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		c := b[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != s[i] {
			return false
		}
	}
	return true
}
