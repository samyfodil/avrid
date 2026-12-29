package layout

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"
	"unsafe"

	"github.com/samyfodil/avrid/css"
	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/font"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/style"
)

// Replaced elements and form controls are atomic boxes whose content the
// renderer draws itself, in the look of Chrome's default controls.

const (
	edgeGray = 0xff767676
	// disabledBorder is the edge of a disabled range's or progress
	// bar's track, translucent over its two grays.
	disabledBorder = 0x4d767676
	accentBlue     = 0xffff7500 // rgb(0, 117, 255)
	accentDark     = 0xffffc899 // rgb(153, 200, 255), the dark scheme's
	fieldDark      = 0xff3b3b3b
	edgeDark       = 0xff858585
	placeholder    = 0xff757575
	trackFill      = 0xffefefef
	white          = 0xffffffff

	disabledEdge = 0xffd0d0d0
	// The dark scheme's.
	buttonDark       = 0xff6b6b6b
	disabledEdgeDark = 0xff626262
	disabledDark     = 0xff757575
	trackDark        = 0xff363636
	// A disabled control's, translucent as Chrome paints them.
	disabledGray  = 0x4d767676
	disabledWhite = 0x99ffffff
	disabledFill  = 0x4defefef
	lightenLayer  = 0x33a9a9a9
	swatchEdge    = 0xff777777
)

func (e *engine) isReplaced(n dom.Ref) bool {
	d := e.doc
	if !e.isElement(n) {
		return false
	}
	if d.NS(n) != dom.NSHTML {
		return e.isSVGRoot(n)
	}
	switch d.Tag(n) {
	case dom.TagImg, dom.TagIframe, dom.TagVideo, dom.TagCanvas, dom.TagAudio,
		dom.TagInput, dom.TagSelect, dom.TagTextarea, dom.TagMeter, dom.TagProgress:
		return true
	case dom.TagEmbed, dom.TagObject:
		return e.objectKind(n) != objectNone
	}
	return false
}

func hasPrefixFold(b []byte, p string) bool {
	return len(b) >= len(p) && equalFold(b[:len(p)], p)
}

// menuLineHeight is the line height of a drop-down select's text: for
// line-height: normal, Chrome's is its font's ascent and descent, each
// rounded, without the line gap.
func (e *engine) menuLineHeight(s *style.Style) float32 {
	if s.LineHeight != 0 || s.Flags&style.LineHeightPx != 0 {
		return e.lineHeight(s)
	}
	a, d, _ := e.vmetrics(s)
	return a + d
}

// fieldLineHeight is the line height a single-line control's content box
// takes: a normal line, for a built-in face.
func (e *engine) fieldLineHeight(s *style.Style) float32 {
	if e.face(s) >= builtinFaces || s.LineHeight != 0 || s.Flags&style.LineHeightPx != 0 {
		return e.lineHeight(s)
	}
	_, _, lh := e.vmetrics(&style.Style{Face: s.Face, Gen: s.Gen, Size: s.Size})
	return lh
}

// charWidths are the character width Blink sizes text controls by and the
// widest glyph's width: the average character width, rounded up from a
// half but never down, and the bbox width, rounded.
func (e *engine) charWidths(s *style.Style) (avg, widest float32) {
	f := e.fc.Face(e.face(s))
	scale := s.Size / f.UnitsPerEm
	avg, bbox := float32(f.AvgWidth*scale), float32(f.BBoxWidth*scale)
	if avg <= 0 {
		return e.measure([]byte("0"), s), 0
	}
	avg = max(avg, float32(math.Round(float64(avg))))
	return avg, float32(math.Round(float64(bbox)))
}

// fieldWidth is the content width Blink gives a text field of size
// characters: size average characters, plus the widest glyph's excess over
// the average.
func (e *engine) fieldWidth(s *style.Style, size int) float32 {
	avg, widest := e.charWidths(s)
	w := float32(avg * float32(size))
	if widest > 0 {
		w += widest - avg
	}
	return float32(math.Ceil(float64(w)))
}

func (e *engine) lineHeight(s *style.Style) float32 {
	_, _, lh := e.vmetrics(s)
	return lh
}

func (e *engine) attrInt(n dom.Ref, name string, def int) int {
	if v, ok := e.doc.Attr(n, name); ok {
		if k, ok := parseInt(v); ok && k > 0 {
			return k
		}
	}
	return def
}

var fileButton, fileNone = []byte("Choose File"), []byte("No file chosen")

// fileLayout is the line of a file input: its ::file-selector-button, in
// the button's sans-serif face at the input's size, padded 1px 6px inside
// a 2px border and 4px from the label after it, whose baselines align.
type fileLayout struct {
	btn            style.Style
	btnW, btnH     float32
	btnAsc, asc, h float32
}

func (e *engine) fileLine(s *style.Style, off bool) fileLayout {
	l := fileLayout{btn: style.Style{Gen: style.GenSans, Size: s.Size, Weight: 400, Color: s.Color, Scheme: s.Scheme}}
	switch {
	case off && s.Scheme == style.SchemeDark:
		l.btn.Color = 0x4dffffff
	case off:
		l.btn.Color = 0x4d101010
	case s.Scheme == style.SchemeDark:
		l.btn.Color = white
	default:
		l.btn.Color = 0xff000000
	}
	ba, bd, blh := e.vmetrics(&l.btn)
	blh = e.fieldLineHeight(&l.btn)
	l.btnW = ceil64(e.measure(fileButton, &l.btn)) + 16
	l.btnH = blh + 6
	l.btnAsc = 3 + float32(math.Floor(float64((blh-ba-bd)/2))) + ba
	a, d, lh := e.vmetrics(s)
	la := float32(math.Floor(float64((lh-a-d)/2))) + a
	l.asc = max(la, l.btnAsc)
	l.h = l.asc + max(lh-la, l.btnH-l.btnAsc)
	return l
}

// FileButton is where the button of a file input with style s is in its
// content box, ch tall: y down from its top, from its left, w wide and h
// tall.
func (t *TextShaper) FileButton(s *style.Style, ch float32) (y, w, h float32) {
	l := t.e.fileLine(s, false)
	return (ch-l.h)/2 + l.asc - l.btnAsc, l.btnW, l.btnH
}

// label is the text a button-like input shows.
func (e *engine) label(n dom.Ref, typ string) []byte {
	if v, ok := e.doc.Attr(n, "value"); ok {
		return v
	}
	switch typ {
	case "submit":
		return []byte("Submit")
	case "reset":
		return []byte("Reset")
	}
	return nil
}

// replacedSize is the content size of replaced element n, cw the
// containing block's width for percentages.
func (e *engine) replacedSize(n dom.Ref, s *style.Style, cw float32) (w, h float32) {
	d := e.doc
	lh := e.lineHeight(s)
	switch d.Tag(n) {
	case dom.TagInput:
		lh = e.fieldLineHeight(s)
	case dom.TagSelect:
		lh = e.menuLineHeight(s)
	}
	// Natural sizes are zoomed, as the lengths in s are.
	z := s.ZoomFactor()
	switch d.Tag(n) {
	case dom.TagInput:
		switch typ := style.InputType(d, n); typ {
		case "checkbox", "radio":
			if !s.X(e.mem).NoAppearance {
				w, h = 13*z, 13*z
			}
		case "submit", "reset", "button":
			// Its label is a text, as wide as its glyphs rounded up to
			// a 64th.
			w, h = ceil64(e.measure(e.cased(e.label(n, typ), s), s)), lh
		case "color":
			// html.css sizes its border box 50px by 27px.
			w, h = max(50*z-hExtra(s), 0), max(27*z-vExtra(s), 0)
		case "date", "time", "datetime-local", "month", "week":
			w, h = e.dateSize(n, typ, s, lh)
		case "range":
			// The track of the author's, if any, sets its height, with
			// its margins.
			w, h = 129*z, 16*z
			if g := SliderIn(e.mem, s, [4]float32{0, 0, w, 0}); g.track != nil {
				h = max(g.Track[3]+g.track.Margin[style.Top]+g.track.Margin[style.Bottom], 0)
			}
		case "image":
			w, h = e.imageSize(n, s, cw)
			w, h = w*z, h*z
		case "file":
			// LayoutFileUploadControl's default: 34 zeros wide.
			w = float32(math.Ceil(float64(34 * e.measure([]byte("0"), s))))
			h = e.fileLine(s, false).h
		default:
			w, h = e.fieldWidth(s, e.attrInt(n, "size", 20)), lh
		}
	case dom.TagSelect:
		var mx float32
		count := 0
		e.options(n, func(o dom.Ref, text []byte, selected bool) {
			mx = max(mx, e.measureWords(e.cased(text, s), s))
			count++
		})
		if _, multiple := d.Attr(n, "multiple"); multiple {
			// Blink's MenuListIntrinsicInlineSize makes room for the
			// text it shows with any number of options selected too, as
			// it is before text-transform.
			mx = max(mx, e.measureWords(selectedText(count), s))
		}
		if rows := e.listRows(n); rows > 0 {
			w, h = e.listWidth(n, s), float32(rows)*e.optionHeight(s)
		} else if s.X(e.mem).NoAppearance {
			w, h = float32(math.Ceil(float64(mx))), lh
		} else {
			start, end, top := menuPads(z)
			w, h = float32(math.Ceil(float64(mx)))+start+end, lh+2*top
		}
	case dom.TagTextarea:
		// It has room for the scroll bars it may show, a vertical one
		// unless it hides its overflow and a horizontal one if it always
		// shows it, which those it shows take their room from.
		avg, _ := e.charWidths(s)
		w = float32(math.Ceil(float64(avg * float32(e.attrInt(n, "cols", 20)))))
		h = float32(e.attrInt(n, "rows", 2)) * lh
		if y := s.OverflowY(); y == style.OverflowScroll || y == style.OverflowAuto {
			w += s.BarWidth()
		}
		if s.OverflowX() == style.OverflowScroll {
			h += s.BarWidth()
		}
		gx, gy := s.Gutters()
		w, h = max(w-gx, 0), max(h-gy, 0)
	case dom.TagMeter:
		w, h = lu(5*s.Size), lu(s.Size)
	case dom.TagProgress:
		w, h = lu(10*s.Size), lu(s.Size)
	case dom.TagAudio:
		w, h = 300*z, 54*z
	case dom.TagImg:
		w, h = e.imageSize(n, s, cw)
		w, h = w*z, h*z
	case dom.TagObject, dom.TagEmbed:
		switch e.objectKind(n) {
		case objectImage:
			w, h = e.imageSize(n, s, cw)
		case objectEmpty:
			w, h = 0, 0
		default:
			w, h = 300, 150
		}
		w, h = w*z, h*z
	case dom.TagCanvas:
		w, h = float32(e.attrInt(n, "width", 300))*z, float32(e.attrInt(n, "height", 150))*z
	case dom.TagVideo:
		// LayoutVideo::CalculateIntrinsicSize: the poster's while it
		// shows, otherwise the video's once it has its metadata.
		w, h = 300, 150
		if ie := e.imageEntry(n); ie != nil && ie.Video {
			w, h = float32(ie.VideoW), float32(ie.VideoH)
		} else if _, img := e.loaded(n); img != nil {
			w, h = float32(img.W), float32(img.H)
		}
		w, h = w*z, h*z
	default:
		w, h = 300*z, 150*z
	}
	// Size containment takes away an image's or a document's natural
	// size and ratio.
	contained := false
	switch d.Tag(n) {
	case dom.TagInput, dom.TagSelect, dom.TagTextarea, dom.TagMeter, dom.TagProgress, dom.TagAudio:
	default:
		if iw, ok := e.containedSize(n, 0); ok {
			if ih, ok := e.containedSize(n, 1); ok {
				w, h, contained = iw, ih, true
			}
		}
	}
	if (w > 0 || h > 0) && !contained {
		if label := e.brokenLabel(n); label != nil || e.brokenIcon(n) {
			sw, sh := specWidth(s, cw), e.heightOf(s)
			if d.Tag(n) == dom.TagInput {
				// An image input's style sizes each side it gives.
				if sw != style.Auto {
					w = sw
				}
				if sh != style.Auto {
					h = sh
				}
				return w, h
			}
			// A broken image shows its alt text or icon inline unless
			// its style sizes both sides and it has no alt text or the
			// document is in quirks mode, as Chrome's fallback has it.
			if sw == style.Auto || sh == style.Auto || label != nil && d.Mode != dom.Quirks {
				return w, h
			}
		}
	}
	nw := w
	r, border := e.ratio(s)
	if d.Tag(n) == dom.TagAudio {
		r = 0
	}
	natural := false
	svg, vr := e.isSVGRoot(n), float32(0)
	if svg && !contained {
		vr = e.svgRatio(n)
	}
	sized := true
	if root := e.svgImage(n); root != 0 && !contained {
		nw, nh, ratio := e.svgNatural(root)
		if sized = nw > 0 && nh > 0; !sized {
			svg, vr = true, ratio
		}
	}
	if e.naturalRatio(n) && !contained && sized && w > 0 && h > 0 && (r == 0 || s.X(e.mem).RatioAuto) {
		r, border, natural = w/h, false, true
	}
	// An outer <svg>'s viewBox gives it a ratio without a natural size:
	// with an auto width and height it fills the line. So does an SVG
	// image's.
	if svg && vr > 0 && (r == 0 || s.X(e.mem).RatioAuto) {
		r, border = vr, false
		if cw > 0 && specWidth(s, cw) == style.Auto && e.heightOf(s) == style.Auto {
			w = max(cw-s.Margin[style.Left]-s.Margin[style.Right]-hExtra(s), 0)
		}
	}
	sw, sh := specWidth(s, cw), e.heightOf(s)
	mnW, mxW := minMaxWidth(s, cw)
	mnH, mxH := minMaxHeight(s)
	// A min-height or max-height of a content size keyword, the height the
	// ratio gives the width, keeps the height from giving the width.
	loKw, hiKw := e.sizeKw(s, style.SlotMinHeight) != 0, s.MaxHeight == style.MaxContent
	fixedH := sh
	if loKw || hiKw {
		sh = style.Auto
	}
	switch {
	case sw != style.Auto && sh != style.Auto:
		w, h = sw, sh
	case sw != style.Auto:
		w = clampTo(sw, mnW, mxW)
		if r > 0 {
			h = ratioHeight(s, r, border, w)
		}
	case sh != style.Auto:
		h = clampTo(sh, mnH, mxH)
		if r > 0 {
			w = ratioWidth(s, r, border, h)
			if !e.replacedContent(n) && s.Flags&style.AutoMinWidth != 0 && !scrolls(s) {
				w = max(w, nw)
			}
		}
	case r > 0:
		if !natural {
			h = ratioHeight(s, r, border, w)
		}
		w, h = ratioConstrain(s, r, border, w, h, mnW, mxW, mnH, mxH)
	}
	kh := h
	if fixedH != sh {
		sh = fixedH
		if sh != style.Auto {
			h = sh
		}
	}
	// Blink takes lengths as layout units, cut to 1/64 px.
	w, h = max(clampWidth(s, w, cw), 0), clampHeight(s, h)
	if sw != style.Auto {
		w = lu(w)
	}
	if sh != style.Auto {
		h = lu(h)
	}
	if loKw || hiKw {
		if r > 0 {
			kh = ratioHeight(s, r, border, w)
		}
		if hiKw {
			h = min(h, kh)
		}
		if loKw {
			h = max(h, kh)
		}
	}
	return w, h
}

// ratioConstrain applies min and max content sizes to replaced box s of
// auto width and height, tentatively w by h, keeping its ratio r where it
// can (the table of CSS 2.1 section 10.4).
func ratioConstrain(s *style.Style, r float32, border bool, w, h, mnW, mxW, mnH, mxH float32) (float32, float32) {
	mxW, mxH = max(mxW, mnW), max(mxH, mnH)
	rh := func(w float32) float32 { return ratioHeight(s, r, border, w) }
	rw := func(h float32) float32 { return ratioWidth(s, r, border, h) }
	switch {
	case w > mxW && h > mxH:
		if mxW/w <= mxH/h {
			return mxW, max(mnH, rh(mxW))
		}
		return max(mnW, rw(mxH)), mxH
	case w < mnW && h < mnH:
		if mnW/w <= mnH/h {
			return min(mxW, rw(mnH)), mnH
		}
		return mnW, min(mxH, rh(mnW))
	case w < mnW && h > mxH:
		return mnW, mxH
	case w > mxW && h < mnH:
		return mxW, mnH
	case w > mxW:
		return mxW, max(rh(mxW), mnH)
	case w < mnW:
		return mnW, min(rh(mnW), mxH)
	case h > mxH:
		return max(rw(mxH), mnW), mxH
	case h < mnH:
		return min(rw(mnH), mxW), mnH
	}
	return w, h
}

// naturalRatio reports whether replaced element n's natural size, when it
// has one, gives it a natural aspect ratio: an image, a canvas, or a video
// showing its poster or its video.
func (e *engine) naturalRatio(n dom.Ref) bool {
	switch e.doc.Tag(n) {
	case dom.TagImg, dom.TagCanvas:
		return true
	case dom.TagObject, dom.TagEmbed:
		return e.objectKind(n) == objectImage
	case dom.TagVideo:
		if ie := e.imageEntry(n); ie != nil && ie.Video {
			return true
		}
		_, img := e.loaded(n)
		return img != nil
	}
	return false
}

// replacedContent reports whether n is replaced content proper, an image
// or embedded document, rather than a form control, whose automatic
// minimum size is its content's.
func (e *engine) replacedContent(n dom.Ref) bool {
	switch e.doc.Tag(n) {
	case dom.TagImg, dom.TagIframe, dom.TagVideo, dom.TagCanvas, dom.TagEmbed, dom.TagAudio, dom.TagObject:
		return true
	}
	return e.isSVGRoot(n)
}

// semiReplaced reports whether n is a form control that, unlike replaced
// content, an absolutely positioned box stretches between its insets, as
// Chrome lays every one but an image input out as a box.
func (e *engine) semiReplaced(n dom.Ref) bool {
	d := e.doc
	switch d.Tag(n) {
	case dom.TagInput:
		return style.InputType(d, n) != "image"
	case dom.TagSelect, dom.TagTextarea, dom.TagMeter, dom.TagProgress:
		return true
	}
	return false
}

// listRows is the number of rows a select shows as a list box, as Blink's
// ListBoxSize, or 0 for a drop-down.
func (e *engine) listRows(n dom.Ref) int {
	if !style.ListBox(e.doc, n) {
		return 0
	}
	if size := e.attrInt(n, "size", 0); size >= 1 {
		return size
	}
	return 4
}

// options visits a select's options in order, with their text and whether
// they are selected.
func (e *engine) options(n dom.Ref, visit func(o dom.Ref, text []byte, selected bool)) {
	d := e.doc
	d.EachOption(n, func(o dom.Ref) { visit(o, e.optionText(o), d.Selected(o)) })
}

// optionText is the first text child of an option, trimmed.
func (e *engine) optionText(o dom.Ref) []byte {
	d := e.doc
	if v, ok := d.Attr(o, "label"); ok {
		return v
	}
	for c := d.FirstChild(o); c != 0; c = d.Next(c) {
		if d.Kind(c) == dom.KindText {
			t := d.Data(c)
			for len(t) > 0 && isSpace(t[0]) {
				t = t[1:]
			}
			for len(t) > 0 && isSpace(t[len(t)-1]) {
				t = t[:len(t)-1]
			}
			return t
		}
	}
	return nil
}

// replacedInline lays out replaced element n with its margin box at the
// origin and draws it.
func (e *engine) replacedInline(n dom.Ref, s *style.Style, avail float32, kind uint8) (w, h, asc float32) {
	bs := e.enter(n, s, kind, avail)
	w, h, asc = e.replacedBox(n, s, avail)
	e.contentEnd(&bs, s, 0, 0, 0, 0)
	e.leave(&bs, s)
	return w, h, asc
}

func (e *engine) replacedBox(n dom.Ref, s *style.Style, avail float32) (w, h, asc float32) {
	cw, ch := e.replacedSize(n, s, avail)
	x0, y0 := s.Margin[style.Left], s.Margin[style.Top]
	bw, bh := cw+hExtra(s), ch+vExtra(s)
	cx, cy := x0+s.Border[style.Left]+s.Pad[style.Left], y0+s.Border[style.Top]+s.Pad[style.Top]
	w = x0 + bw + s.Margin[style.Right]
	h = y0 + bh + s.Margin[style.Bottom]
	asc = h
	d := e.doc
	if s.Flags&style.Hidden != 0 {
		// Hidden, it still has its box, and a control its baseline.
		if t := d.Tag(n); t == dom.TagInput || t == dom.TagSelect || t == dom.TagTextarea {
			m := e.markStream()
			dry, mk := e.dry, e.marker
			e.dry, e.marker.active = true, false
			shown := *s
			shown.Flags &^= style.Hidden
			_, _, asc = e.replacedBox(n, &shown, avail)
			e.dry, e.marker = dry, mk
			e.rewind(m)
		}
		e.decorate(s, e.background(n, s), x0, y0, bw, bh)
		return w, h, asc
	}
	bg := e.background(n, s)
	textBaseIn := func(lh float32) float32 {
		a, desc, _ := e.vmetrics(s)
		return cy + lu((ch-lh)/2) + float32(math.Floor(float64((lh-a-desc)/2))) + a
	}
	textBase := func() float32 {
		_, _, lh := e.vmetrics(s)
		return textBaseIn(lh)
	}
	switch d.Tag(n) {
	case dom.TagInput:
		typ := style.InputType(d, n)
		none := s.X(e.mem).NoAppearance
		switch typ {
		case "checkbox", "radio":
			if !none {
				on := d.Checked(n)
				p := e.palette(n, s)
				// Chrome's native theme draws in the largest square
				// centered in the box, which ThemePainterDefault cuts to
				// whole unzoomed pixels and scales by the zoom.
				z := s.ZoomFactor()
				bw, bh := float32(math.Round(float64(cw))), float32(math.Round(float64(ch)))
				if z != 1 {
					bw, bh = float32(int(bw/z)), float32(int(bh/z))
				}
				size := min(bw, bh)
				x, y := cx+(bw-size)/2*z, cy+(bh-size)/2*z
				switch {
				case size <= 2:
					e.controlPath(p.edge, 0, 0, func() { e.svgRoundRect(x, y, size*z, size*z, 0, 0) })
				case typ == "checkbox":
					e.checkbox(x, y, size, z, on, &p)
				default:
					e.radio(x, y, size, z, on, &p)
				}
			}
			e.decorate(s, bg, x0, y0, bw, bh)
			if none {
				return w, h, asc
			}
			return w, h, y0 + bh // Blink puts the box, not its margin, on the baseline
		case "submit", "reset", "button":
			e.decorate(s, bg, x0, y0, bw, bh)
			b := textBase()
			label := e.cased(e.label(n, typ), s)
			e.text(label, s, cx+alignOffset(lineAlign(s), s.RTL(), cw-e.measure(label, s)), b)
			return w, h, b
		case "color":
			e.decorate(s, bg, x0, y0, bw, bh)
			c := uint32(0xff000000)
			if v := d.ScriptValue(n); len(v) == 7 && v[0] == '#' {
				var rgb uint32
				for _, ch := range v[1:] {
					rgb = rgb<<4 | hexDigit(ch)
				}
				c = 0xff000000 | rgb>>16 | rgb&0xff00 | (rgb&0xff)<<16
			}
			// The swatch's wrapper pads it 4px by 2px; its edge is 1px.
			z := s.ZoomFactor()
			px, py, sb := 2*z, 4*z, float32(max(math.Floor(float64(z)), 1))
			e.rect(cx+px, cy+py, cw-2*px, ch-2*py, swatchEdge)
			e.rect(cx+px+sb, cy+py+sb, cw-2*px-2*sb, ch-2*py-2*sb, c)
			return w, h, cy + ch - py // the swatch's bottom
		case "range":
			e.themed = !none
			e.decorate(s, bg, x0, y0, bw, bh)
			e.slider(n, s, cx, cy, cw, ch, [4]float32{x0, y0, bw, bh}, none)
			return w, h, y0 + bh
		case "date", "time", "datetime-local", "month", "week":
			e.decorate(s, bg, x0, y0, bw, bh)
			c0 := e.list.Cmds.Len()
			b := textBase()
			e.dateFields(e.dateText(n, typ), typ, s, cx, b)
			e.clip(c0, cx, cy-s.Pad[style.Top], cx+cw, cy+ch+s.Pad[style.Bottom])
			if e.pickerShown(n) {
				e.pickerIcon(typ == "time", s.Scheme == style.SchemeDark, s.Size, cx+cw, cy+ch/2)
			}
			return w, h, b
		case "image":
			e.image(n, s, cx, cy, cw, ch)
			e.decorate(s, bg, x0, y0, bw, bh)
			if e.brokenLabel(n) != nil {
				asc = e.brokenBase(s, cy, ch)
			}
			return w, h, asc
		case "file":
			e.decorate(s, bg, x0, y0, bw, bh)
			// What overflows it is clipped to its padding box.
			saved := e.list.clip
			c := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
			c.X, c.Y = snap(cx-s.Pad[style.Left]), snap(cy-s.Pad[style.Top])
			c.W = max(snap(cx+cw+s.Pad[style.Right])-c.X, 0)
			c.H = max(snap(cy+ch+s.Pad[style.Bottom])-c.Y, 0)
			off := css.Disabled(e.doc, n)
			fl := e.fileLine(s, off)
			b := cy + (ch-fl.h)/2 + fl.asc
			// Its ::file-selector-button is a push button in the native
			// look, in its own state.
			dark := s.Scheme == style.SchemeDark
			k, st := uint8(style.NativeLook|style.NativeButton), ctlNormal
			face := buttonFace[0][0]
			if dark {
				face = buttonFace[1][0]
			}
			switch {
			case off && dark:
				k, face = k|style.NativeDisabled, trackDark
			case off:
				k, face = k|style.NativeDisabled, 0xffeeeeee
			default:
				st = e.partState(n)
			}
			top := b - fl.btnAsc
			slot := e.list.add(CmdRect, 0, 0, 0, 0, face, 0)
			e.native(k, st, dark, 0, slot, snap(cx), snap(top), snap(cx+fl.btnW), snap(top+fl.btnH), s.ZoomFactor())
			e.text(fileButton, &fl.btn, cx+8, b)
			e.text(fileNone, s, cx+fl.btnW+4, b)
			e.list.clip = saved
			return w, h, b
		}
		e.decorate(s, bg, x0, y0, bw, bh)
		// A number input's spin button or a search field's cancel button
		// takes the end of the content box from its text, shown or not.
		ex, ew, sw := cx, cw, float32(0)
		switch typ {
		case "number":
			sw = min(SpinWidth(e.mem, s), cw)
		case "search":
			_, _, sw, _ = CancelButton(e.mem, s, cw)
		}
		ew -= sw
		if s.RTL() {
			ex += sw
		}
		// Blink clips the text to the content box, padded above and below.
		saved := e.list.clip
		k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
		k.X, k.Y = snap(ex), snap(cy-s.Pad[style.Top])
		k.W, k.H = max(snap(ex+ew)-k.X, 0), max(snap(cy+ch+s.Pad[style.Bottom])-k.Y, 0)
		text, color := e.fieldText(n, typ, s)
		b := textBase()
		ts := *s
		ts.Color = color
		own := false
		if !e.hasValue(n) && s.Ext != 0 {
			if ph := s.X(e.mem).Placeholder; ph != 0 {
				ts, own = *style.Get(e.mem, ph), true
			}
		}
		if p, ok := d.Attr(n, "placeholder"); ok && len(d.Value(n)) == 0 && e.hits && !e.dry {
			// Blink's placeholder is a block in the text's box, its line
			// of its own style high: the sheet's, with a normal line
			// height, unless rules style it.
			ps := ts
			if !own {
				ps.LineHeight, ps.Width, ps.Height = 0, style.Auto, style.Auto
				ps.Flags &^= style.LineHeightPx | style.BorderBox | style.PctWidth | style.PctHeight
				ps.Margin, ps.Pad, ps.Border = [4]float32{}, [4]float32{}, [4]float32{}
			}
			var ph float32
			if len(p) > 0 {
				_, _, ph = e.vmetrics(&ps)
			}
			pw := ew - ps.Margin[style.Left] - ps.Margin[style.Right]
			gx := ps.Pad[style.Left] + ps.Pad[style.Right] + ps.Border[style.Left] + ps.Border[style.Right]
			gy := ps.Pad[style.Top] + ps.Pad[style.Bottom] + ps.Border[style.Top] + ps.Border[style.Bottom]
			if ps.Flags&style.BorderBox != 0 {
				gx, gy = 0, 0
			}
			if ps.Width != style.Auto && ps.Width >= 0 && ps.Flags&style.PctWidth == 0 {
				pw = ps.Width + gx
			}
			ph += gy
			if ps.Height != style.Auto && ps.Height >= 0 && ps.Flags&style.PctHeight == 0 {
				ph = ps.Height + gy
			}
			e.list.Placeholders.Push(PseudoBox{n, pw, ph})
		}
		text = e.cased(text, &ts)
		// The caret is as high as the text: centered in the line if there
		// is none, else from the baseline.
		a, dsc, lh := e.vmetrics(s)
		lineTop := cy + (ch-lh)/2
		ct := lineTop + (lh-a-dsc)/2
		if e.hasValue(n) {
			ct = b - a
		}
		// Its line, or the placeholder's, is aligned in the box Blink's
		// way, right to left if the bidi algorithm makes it one such run.
		cls := text
		if typ == "password" && e.hasValue(n) {
			cls = d.Value(n)
		}
		rtlRun, _, one := fieldRun(cls, ts.RTL())
		line := func() {
			if typ != "password" && (!one || ts.RTL()) {
				if sp := e.fieldSpans(text, ts.RTL()); len(sp) > 1 {
					e.fieldRuns(text, sp, &ts, ex, ew, b)
					return
				}
			}
			e.textDir(text, &ts, ex+fieldAlign(&ts, ew, ceil64(e.measure(text, &ts))), b, rtlRun, 0)
		}
		switch {
		case !e.selField(n):
			line()
		case !e.hasValue(n):
			// The placeholder, with the caret on the empty line.
			e.selOrigin = [2]float32{x0, y0}
			if !e.dry {
				e.list.Stops.Truncate(0)
			}
			o := fieldAlign(s, ew, 0)
			e.stop(0, ex+o, ct, a+dsc, false)
			line()
			if e.editing(n) {
				e.caret(s, ex+caretLeft(s, ew, o, 0, o), ct, a+dsc)
			}
		default:
			var value []byte
			if typ == "password" {
				value = d.Value(n)
			}
			e.inputSel(n, text, value, &ts, ex, ew, b, lineTop, lh, x0, y0, [2]float32{ct, a + dsc})
		}
		e.list.clip = saved
		if sw > 0 && e.spinShown(n) {
			// It is clipped to the padding box, as Chrome clips what an
			// input holds; a spin button is as tall as the line the text
			// is in.
			k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
			k.X, k.Y = snap(x0+s.Border[style.Left]), snap(y0+s.Border[style.Top])
			k.W = max(snap(x0+bw-s.Border[style.Right])-k.X, 0)
			k.H = max(snap(y0+bh-s.Border[style.Bottom])-k.Y, 0)
			if typ == "search" {
				e.cancel(n, s, cx, cy, cw, ch)
			} else {
				sx := cx + cw - sw
				if s.RTL() {
					sx = cx
				}
				e.spin(n, s, sx, lineTop, sw, lh)
			}
			e.list.clip = saved
		}
		return w, h, b
	case dom.TagSelect:
		e.decorate(s, bg, x0, y0, bw, bh)
		if e.listRows(n) > 0 {
			e.listbox(n, s, x0, y0, bw, bh, cx, cy, cw)
			return w, h, asc - 3 // Blink's list box baseline, whatever its font
		}
		var text []byte
		selected := 0
		e.options(n, func(o dom.Ref, t []byte, sel bool) {
			if sel {
				if text == nil {
					text = t
				}
				selected++
			}
		})
		if _, multiple := e.doc.Attr(n, "multiple"); multiple && selected != 1 {
			// Blink's MenuListSelectType::UpdateTextStyleInternal shows
			// how many are selected, but for one.
			text = selectedText(selected)
		}
		text = e.cased(text, s)
		b := textBaseIn(e.menuLineHeight(s))
		c0 := e.list.Cmds.Len()
		if s.X(e.mem).NoAppearance {
			e.text(text, s, cx, b)
			e.clip(c0, cx, cy, cx+cw, cy+ch)
			return w, h, b
		}
		// Blink clips it to the inner box, which the arrow pads 1+15px
		// at its end, through the glyphs it reaches.
		z := s.ZoomFactor()
		start, end, _ := menuPads(z)
		saved := e.list.clip
		k := e.list.Cmds.At(e.list.openClip(uint32(e.xformRec)))
		k.X, k.Y = snap(cx+start), snap(cy)
		k.W, k.H = max(snap(cx+cw-end)-k.X, 0), max(snap(cy+ch)-k.Y, 0)
		e.text(text, s, cx+start, b)
		e.list.clip = saved
		e.chevron(x0, y0, bw, bh, s.Border[style.Right], z, s.Color)
		return w, h, b
	case dom.TagTextarea:
		start := uint32(e.list.Cmds.Len())
		if bg >= 0 {
			start = uint32(bg)
		}
		e.decorate(s, bg, x0, y0, bw, bh)
		e.textArea(n, s, start, x0, y0, bw, bh, cx, cy, cw, ch)
		return w, h, asc
	case dom.TagMeter, dom.TagProgress:
		e.fillBox(bg, x0, y0, bw, bh)
		e.meter(n, s, cx, cy, cw, ch)
		return w, h, asc
	}
	// What an image or a document shows is its contents, which
	// content-visibility may skip.
	if s.Ext != 0 && e.skips(n, s.X(e.mem)) {
		if e.brokenLabel(n) != nil {
			asc = e.brokenBase(s, cy, ch)
		}
		e.decorate(s, bg, x0, y0, bw, bh)
		return w, h, asc
	}
	switch d.Tag(n) {
	case dom.TagCanvas:
		if _, img := e.loaded(n); img != nil {
			e.image(n, s, cx, cy, cw, ch)
		}
		e.decorate(s, bg, x0, y0, bw, bh)
		return w, h, asc
	case dom.TagImg, dom.TagVideo:
		e.image(n, s, cx, cy, cw, ch)
		// Blink always clips an image's background to its border box
		// (LayoutImage::BackgroundShouldAlwaysBeClipped), a video's not.
		e.clipDeco = d.Tag(n) == dom.TagImg
		e.decorate(s, bg, x0, y0, bw, bh)
		e.clipDeco = false
		if e.brokenLabel(n) != nil {
			asc = e.brokenBase(s, cy, ch)
		}
		return w, h, asc
	case dom.TagAudio:
		e.decorate(s, bg, x0, y0, bw, bh)
		e.audio(cx, cy, cw, ch)
		return w, h, asc
	}
	if e.isSVGRoot(n) {
		p := e.doc.Parent(n)
		if p == 0 || e.doc.Kind(p) == dom.KindDocument {
			e.svg(n, cx, cy, cw, ch, true)
		} else {
			e.svgInline(n, cx, cy, cw, ch)
		}
		e.decorate(s, bg, x0, y0, bw, bh)
		return w, h, asc
	}
	switch t := d.Tag(n); t {
	case dom.TagIframe:
		e.frameImage(n, cx, cy, cw, ch, false)
	case dom.TagObject, dom.TagEmbed:
		switch e.objectKind(n) {
		case objectImage:
			if root := e.svgImage(n); root != 0 {
				e.svgDocument(root, cx, cy, cw, ch)
			} else {
				e.image(n, s, cx, cy, cw, ch)
			}
		case objectDoc:
			e.frameImage(n, cx, cy, cw, ch, false)
		case objectPlugin:
			e.frameImage(n, cx, cy, cw, ch, true)
		}
	}
	e.decorate(s, bg, x0, y0, bw, bh)
	return w, h, asc
}

func hexDigit(c byte) uint32 {
	switch {
	case c >= '0' && c <= '9':
		return uint32(c - '0')
	case c >= 'a' && c <= 'f':
		return uint32(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return uint32(c-'A') + 10
	}
	return 0
}

// fieldText is what a text field shows: its value (as dots for a
// password) or its placeholder in gray.
func (e *engine) fieldText(n dom.Ref, typ string, s *style.Style) ([]byte, uint32) {
	d := e.doc
	if v := d.Value(n); len(v) > 0 {
		if typ != "password" {
			return v, s.Color
		}
		k := min(utf8.RuneCount(v), 256)
		ref := e.scratch.Alloc(uint32(3*k), 1)
		dots := e.mem.Slice(ref, uint32(3*k))
		for i := range k {
			copy(dots[3*i:], "•")
		}
		return dots, s.Color
	}
	if p, ok := d.Attr(n, "placeholder"); ok {
		return p, placeholder
	}
	return nil, s.Color
}

// cased is a control's text as style s's text-transform shows it.
func (e *engine) cased(text []byte, s *style.Style) []byte {
	if t := s.TextTransform; t == style.TransformNone || t == style.TransformMathAuto || len(text) == 0 {
		return text
	}
	out := e.scratch.AllocUninit(uint32(3*len(text)), 1)
	return CaseText(e.scratch.Memory().Slice(out, uint32(3*len(text)))[:0], text, s.TextTransform, ' ')
}

// alignOffset is where a line free wide of space to spare starts in its
// box aligned a, as Blink's LineOffsetForTextAlign places it.
func alignOffset(a style.Align, rtl bool, free float32) float32 {
	switch a {
	case style.AlignCenter:
		if !rtl || free > 0 {
			return max(luHalf(free), 0)
		}
		return free
	case style.AlignRight:
		if rtl || free > 0 {
			return free
		}
		return 0
	}
	if rtl {
		return min(free, 0)
	}
	return 0
}

// hasValue reports whether text field n has a value to show.
func (e *engine) hasValue(n dom.Ref) bool { return len(e.doc.Value(n)) > 0 }

// caret draws the text caret Chrome shows in a focused text field, at
// the start of its text: 1px wide, a line high, in caret-color.
func (e *engine) caret(s *style.Style, x, y, h float32) {
	i := e.caretRect(s, x, y, h)
	if !e.dry {
		e.caretCmd = i + 1
	}
}

// caretRect draws a caret from (x, y), h high, and returns its command.
func (e *engine) caretRect(s *style.Style, x, y, h float32) int {
	c := s.Color
	if p := &s.X(e.mem).Paint; p.CaretSet {
		c = p.Caret
	}
	if e.doc.HideCaret {
		c = 0
	}
	return e.list.add(CmdRect, snap(x), snap(y), 1, snap(y+h)-snap(y), c, 0)
}

// editing reports whether text field n shows a caret: focused, with the
// document's selection, and not read-only.
func (e *engine) editing(n dom.Ref) bool {
	if n != e.focus || e.doc.Blurred || e.sel.Away {
		return false
	}
	_, ro := e.doc.Attr(n, "readonly")
	return !ro
}

// native draws a text field, button, text area or menu list in its native
// look, in state st, into the border box [x0, x1)×[y0, y1): its background
// (the reserved slot bg) and a 1px edge whose corner pixels are left out,
// Chrome's 2px rounding at this size, in border color border if k has
// NativeEdge and it is not hovered or pressed. At zoom z the edge is
// floor(z) wide and the rounding floor(2z), each at least 1px, as
// NativeTheme::AdjustBorderWidthByZoom has them.
func (e *engine) native(k uint8, st ctlState, dark bool, border uint32, bg int, x0, y0, x1, y1 int32, z float32) {
	if bg >= 0 && e.focus != 0 && !e.dry {
		e.natives.Push(uint32(bg))
	}
	bw, r := int32(max(math.Floor(float64(z)), 1)), int32(max(math.Floor(float64(2*z)), 1))
	if bg >= 0 {
		c := e.list.Cmds.At(bg)
		c.X, c.Y, c.W, c.H = x0+bw, y0+bw, max(x1-x0-2*bw, 0), max(y1-y0-2*bw, 0)
	}
	cb := r + bw
	if k&(style.NativeButton|style.NativeEdge) == 0 && k&style.NativeDisabled != 0 && !dark && x1-x0 >= 6 && y1-y0 >= 6 && cb == 3 {
		e.disabledField(bg, x0, y0, x1, y1)
		return
	}
	scheme := 0
	if dark {
		scheme = 1
	}
	c := stateEdge[scheme][st]
	switch {
	case k&style.NativeEdge != 0 && st == ctlNormal:
		c = border
	case k&style.NativeDisabled != 0 && k&style.NativeButton != 0 && dark:
		c = 0xff363636
	case k&style.NativeDisabled != 0 && dark:
		c = disabledEdgeDark
	case k&style.NativeDisabled != 0:
		c = disabledEdge
	case k&style.NativeButton != 0 && dark:
		c = buttonFace[1][st]
	}
	if k&style.NativeButton != 0 && x1-x0 >= 2*cb && y1-y0 >= 2*cb {
		// NativeThemeBase::PaintButton fills the face and strokes the edge
		// as antialiased rounded rectangles half a pixel in: straight
		// between their corners, which are drawn on their own so that the
		// edges can snap apart. A disabled button's are over a lighten
		// layer, translucent in the light scheme, so that its corners are
		// drawn over what is under it.
		face := uint32(0)
		if bg >= 0 {
			b := e.list.Cmds.At(bg)
			if st != ctlNormal {
				b.Color = buttonFace[scheme][st]
			}
			face = b.Color
		}
		corner, cornerEdge := []uint32{face}, c
		if k&style.NativeDisabled != 0 && dark {
			corner = []uint32{fieldDark, face}
		}
		if k&style.NativeDisabled != 0 && !dark {
			corner, cornerEdge = []uint32{lightenLayer, disabledFill}, disabledGray
			if bg >= 0 {
				b := e.list.Cmds.At(bg)
				b.X, b.Y, b.W, b.H = x0+cb, y0+bw, x1-x0-2*cb, y1-y0-2*bw
				e.list.add(CmdRect, x0+bw, y0+cb, cb-bw, y1-y0-2*cb, face, 0)
				e.list.add(CmdRect, x1-cb, y0+cb, cb-bw, y1-y0-2*cb, face, 0)
			}
		}
		e.list.add(CmdRect, x0+cb, y0, x1-x0-2*cb, bw, c, 0)
		e.list.add(CmdRect, x0+cb, y1-bw, x1-x0-2*cb, bw, c, 0)
		e.list.add(CmdRect, x0, y0+cb, bw, y1-y0-2*cb, c, 0)
		e.list.add(CmdRect, x1-bw, y0+cb, bw, y1-y0-2*cb, c, 0)
		in := float32(bw) / 2
		x, y, w, h := float32(x0)+in, float32(y0)+in, float32(x1-x0-bw), float32(y1-y0-bw)
		rf := float32(r)
		for _, q := range [4][2]int32{{x0, y0}, {x1 - cb, y0}, {x0, y1 - cb}, {x1 - cb, y1 - cb}} {
			b := [4]float32{float32(q[0]), float32(q[1]), float32(q[0] + cb), float32(q[1] + cb)}
			for _, f := range corner {
				e.controlPathIn(f, 0, 0, b, func() { e.svgRoundRect(x, y, w, h, rf, rf) })
			}
			e.controlPathIn(cornerEdge, float32(bw), 0, b, func() { e.svgRoundRect(x, y, w, h, rf, rf) })
		}
		return
	}
	if cb != 3 {
		e.roundEdge(x0, y0, x1, y1, bw, r, c)
		return
	}
	e.edge(x0, y0, x1, y1, c)
	if k&style.NativeEdge != 0 && k&style.NativeDisabled != 0 && !dark && x1-x0 >= 6 && y1-y0 >= 6 {
		// A disabled select is a disabled field at 0.7 opacity, its colors
		// here as they come out over white: its edge is darker where the
		// field's fill is not under it.
		const bare = 0xffdddddd
		e.list.add(CmdRect, x0+2, y0, x1-x0-4, 1, bare, 0)
		e.list.add(CmdRect, x0, y0+3, 1, y1-y0-5, bare, 0)
		e.list.add(CmdRect, x1-1, y0+2, 1, 1, bare, 0)
		e.list.add(CmdRect, x0+2, y1-1, 1, 1, bare, 0)
	}
}

// disabledField draws a disabled text field into [x0, x1)×[y0, y1) as
// NativeThemeBase::PaintTextField does, translucent over what is under it:
// the lighten layer an antialiased rounded rectangle half a pixel in, then
// the fill and the edge the same rectangle unantialiased, which Skia fills
// a pixel short at the top and left and a pixel over at the right and
// bottom. Each part is rectangles or a corner of its own, so that the field
// still snaps its edges apart when moved.
func (e *engine) disabledField(bg int, x0, y0, x1, y1 int32) {
	// The lighten layer where its edge covers half a pixel.
	const half = 0x19a9a9a9
	if bg >= 0 {
		c := e.list.Cmds.At(bg)
		c.X, c.Y, c.W, c.H, c.Color = x0+3, y0+1, x1-x0-6, y1-y0-2, lightenLayer
	} else {
		e.list.add(CmdRect, x0+3, y0+1, x1-x0-6, y1-y0-2, lightenLayer, 0)
	}
	e.list.add(CmdRect, x0+1, y0+3, 2, y1-y0-6, lightenLayer, 0)
	e.list.add(CmdRect, x1-3, y0+3, 2, y1-y0-6, lightenLayer, 0)
	e.list.add(CmdRect, x0+3, y0, x1-x0-6, 1, half, 0)
	e.list.add(CmdRect, x0+3, y1-1, x1-x0-6, 1, half, 0)
	e.list.add(CmdRect, x0, y0+3, 1, y1-y0-6, half, 0)
	e.list.add(CmdRect, x1-1, y0+3, 1, y1-y0-6, half, 0)
	x, y, w, h := float32(x0)+0.5, float32(y0)+0.5, float32(x1-x0-1), float32(y1-y0-1)
	for _, q := range [4][2]int32{{x0, y0}, {x1 - 3, y0}, {x0, y1 - 3}, {x1 - 3, y1 - 3}} {
		b := [4]float32{float32(q[0]), float32(q[1]), float32(q[0] + 3), float32(q[1] + 3)}
		e.controlPathIn(lightenLayer, 0, 0, b, func() { e.svgRoundRect(x, y, w, h, 2, 2) })
	}
	e.list.add(CmdRect, x0+1, y0+1, x1-x0-2, 1, disabledWhite, 0)
	e.list.add(CmdRect, x0, y0+2, x1-x0-1, 1, disabledWhite, 0)
	e.list.add(CmdRect, x0+1, y0+3, x1-x0-1, y1-y0-5, disabledWhite, 0)
	e.list.add(CmdRect, x0+1, y1-2, x1-x0-2, 1, disabledWhite, 0)
	e.list.add(CmdRect, x0+3, y1-1, x1-x0-5, 1, disabledWhite, 0)
	e.edge(x0, y0, x1, y1, disabledGray)
}

// roundEdge is the frame bw wide of [x0, x1)×[y0, y1) with corners r
// round, as Skia strokes a rounded rectangle bw/2 in without antialiasing:
// the pixels whose centers the stroke covers.
func (e *engine) roundEdge(x0, y0, x1, y1, bw, r int32, c uint32) {
	cb := r + bw
	if x1-x0 < 2*cb || y1-y0 < 2*cb {
		e.edge(x0, y0, x1, y1, c)
		return
	}
	e.list.add(CmdRect, x0+cb, y0, x1-x0-2*cb, bw, c, 0)
	e.list.add(CmdRect, x0+cb, y1-bw, x1-x0-2*cb, bw, c, 0)
	e.list.add(CmdRect, x0, y0+cb, bw, y1-y0-2*cb, c, 0)
	e.list.add(CmdRect, x1-bw, y0+cb, bw, y1-y0-2*cb, c, 0)
	half := float64(bw) / 2
	o := half + float64(r)
	outer, inner := float64(r)+half, float64(r)-half
	in := func(i, j int32) bool {
		px, py := float64(i)+0.5, float64(j)+0.5
		if px >= o || py >= o {
			return px < float64(bw) || py < float64(bw)
		}
		d := math.Hypot(o-px, o-py)
		return d <= outer && (inner <= 0 && (px < float64(bw) || py < float64(bw)) || inner > 0 && d >= inner)
	}
	for j := range cb {
		for i := int32(0); i < cb; {
			if !in(i, j) {
				i++
				continue
			}
			k := i
			for k < cb && in(k, j) {
				k++
			}
			n := k - i
			e.list.add(CmdRect, x0+i, y0+j, n, 1, c, 0)
			e.list.add(CmdRect, x1-k, y0+j, n, 1, c, 0)
			e.list.add(CmdRect, x0+i, y1-1-j, n, 1, c, 0)
			e.list.add(CmdRect, x1-k, y1-1-j, n, 1, c, 0)
			i = k
		}
	}
}

// edge is a 1px frame without its corner pixels.
func (e *engine) edge(x0, y0, x1, y1 int32, c uint32) {
	if x1-x0 < 3 || y1-y0 < 3 {
		return
	}
	e.list.add(CmdRect, x0+1, y0, x1-x0-2, 1, c, 0)
	e.list.add(CmdRect, x0+1, y1-1, x1-x0-2, 1, c, 0)
	e.list.add(CmdRect, x0, y0+1, 1, y1-y0-2, c, 0)
	e.list.add(CmdRect, x1-1, y0+1, 1, y1-y0-2, c, 0)
}

// checkbox draws a checkbox, size unzoomed px square at (x, y) scaled by
// z, as Chrome's native theme does: a rounded square filled with the
// accent, over the background of the scheme its marks are drawn in, and a
// check mark stroked across it, or else white inside a 1px gray edge.
func (e *engine) checkbox(x, y, size, z float32, on bool, p *palette) {
	r := 2 * z
	back := p.box
	if on {
		back = p.gap
	}
	e.controlBack(x, y, size*z, r, 0.2*z, p.lighten, back)
	if !on {
		e.controlPath(p.edge, z, 0, func() { e.svgRoundRect(x+0.5*z, y+0.5*z, (size-1)*z, (size-1)*z, r, r) })
		return
	}
	at := func(v, k float64) float32 { return float32(float64(v) + float64(float64(size)*k)*float64(z)) }
	e.controlPath(p.accent, 0, 0, func() { e.svgRoundRect(x, y, size*z, size*z, r, r) })
	e.controlPath(p.on, float32(float64(size)*0.16*float64(z)), 0, func() {
		e.svgMove(font.Point{X: at(float64(x), 0.2), Y: at(float64(y), 0.5)})
		e.svgLine(font.Point{X: at(float64(x), 0.4), Y: at(float64(y), 0.7)})
		e.svgLine(font.Point{X: at(float64(x), 0.8), Y: at(float64(y), 0.2)})
	})
}

// radio draws a radio button, size unzoomed px across at (x, y) scaled by
// z, as Chrome's native theme does: a circle with a 1px edge, the
// accent's when checked, and then a dot of the accent inset a fifth of its
// size.
func (e *engine) radio(x, y, size, z float32, on bool, p *palette) {
	r := size / 2 * z
	fill, edge := p.box, p.edge
	if on {
		fill, edge = p.gap, p.accent
	}
	e.controlBack(x, y, size*z, r, 0.2*z, p.lighten, fill)
	e.controlPath(edge, z, 0, func() {
		e.svgRoundRect(x+0.5*z, y+0.5*z, (size-1)*z, (size-1)*z, r-0.5*z, r-0.5*z)
	})
	if on {
		in := float32(float64(size) * 0.2)
		d := (size - 2*in) * z
		in *= z
		e.controlPath(p.accent, 0, 0, func() { e.svgRoundRect(x+in, y+in, d, d, d/2, d/2) })
	}
}

// controlBack paints the background fill of a checkbox or radio size px
// across at (x, y), its corners r round, over lighten, the layer a
// disabled one has: inset a fifth of the border's width, so that its
// antialiased corners stay inside the border's. Skia cuts r to half the
// inset side, as a radio's would overlap.
func (e *engine) controlBack(x, y, size, r, in float32, lighten, fill uint32) {
	r = min(r, (size-2*in)/2)
	for _, c := range [2]uint32{lighten, fill} {
		e.controlPath(c, 0, 0, func() { e.svgRoundRect(x+in, y+in, size-2*in, size-2*in, r, r) })
	}
}

// controlPath fills the path build adds, or strokes it width wide with
// line caps cap, in color c.
func (e *engine) controlPath(c uint32, width float32, cap uint32, build func()) {
	e.controlPathIn(c, width, cap, [4]float32{-1 << 20, -1 << 20, 1 << 20, 1 << 20}, build)
}

// controlPathIn is controlPath drawn only within cut: x0, y0, x1, y1.
func (e *engine) controlPathIn(c uint32, width float32, cap uint32, cut [4]float32, build func()) {
	e.controlPathClip(c, width, cap, cut, svgMask{}, build)
}

// controlMask is the antialiased coverage of the path build adds, as
// Skia fills it.
func (e *engine) controlMask(build func()) svgMask {
	if e.dry {
		return svgMask{}
	}
	e.svgReady()
	clip, bounds := e.svgClip, e.svgBounds
	e.svgClip.ok, e.svgBounds = false, [4]float32{-1 << 20, -1 << 20, 1 << 20, 1 << 20}
	e.svgPathStart(0.05)
	build()
	m := e.svgRaster(svgXform{a: 1, d: 1}, e.svgPts.Slice(), e.svgSubs.Slice(), false)
	e.svgClip, e.svgBounds = clip, bounds
	return m
}

// controlPathClip is controlPathIn drawn through mask clip too, if ok, as
// through Skia's antialiased clip.
func (e *engine) controlPathClip(c uint32, width float32, cap uint32, cut [4]float32, mask svgMask, build func()) {
	if c>>24 == 0 || e.dry {
		return
	}
	e.svgReady()
	clip, bounds := e.svgClip, e.svgBounds
	e.svgClip, e.svgBounds = mask, cut
	e.svgPathStart(0.05)
	build()
	id := svgXform{a: 1, d: 1}
	var m, over svgMask
	if width == 0 {
		m = e.svgRaster(id, e.svgPts.Slice(), e.svgSubs.Slice(), false)
	} else {
		var hair uint32
		m, over, hair = e.svgStroke(svgPaint{stroke: c, alpha: 1, width: width, flags: cap, miter: 4}, id)
		c = hairAlpha(c, hair)
	}
	if m.ok && c != 0 {
		e.svgMaskColor(m, c)
	}
	if over.ok && c != 0 {
		e.svgMaskColor(over, c)
	}
	e.svgClip, e.svgBounds = clip, bounds
}

// disc draws a filled circle of diameter size centered at (cx, cy).
func (e *engine) disc(cx, cy, size float32, color uint32) {
	r := size / 2
	e.controlPath(color, 0, 0, func() { e.svgRoundRect(cx-r, cy-r, size, size, r, r) })
}

// chevron draws the drop-down arrow of a select whose border box is
// (x, y, w, h) as Chrome's native theme does: a "v" 8px wide and 4px tall
// stroked 2px wide, centered in the 15px at the right end inside the right
// border, on the box's middle row.
func (e *engine) chevron(x, y, w, h, border, z float32, c uint32) {
	y0 := snap(y)
	right := snap(x+w) - int32(border)
	// ThemePainterDefault::SetupMenuListArrow scales the arrow and the
	// space it is centered in with that space, in whole pixels.
	box := arrowBox(z)
	aw := int32(8 * box / 15)
	ah := aw / 2
	ax := float32(int32(float32(right) - (box+8*box/15)/2))
	ay := float32(y0 + (snap(y+h)-y0)/2 - ah/2)
	e.controlPath(c, 2, 0, func() {
		e.svgMove(font.Point{X: ax, Y: ay})
		e.svgLine(font.Point{X: ax + float32(aw/2), Y: ay + float32(ah)})
		e.svgLine(font.Point{X: ax + float32(aw), Y: ay})
	})
}

// menuPads are the space Blink's LayoutThemeDefault keeps in a drop-down's
// content box at zoom z, in whole pixels: 4px at its start, 1px and the
// arrow's box at its end, and 1px above and below.
func menuPads(z float32) (start, end, top float32) {
	return float32(int32(4 * z)), float32(int32(z + arrowBox(z))), float32(int32(z))
}

// arrowBox is the width of a drop-down's arrow box at zoom z: 15px zoomed,
// but never less than the scroll bar's 15px, as
// LayoutThemeDefault::ClampedMenuListArrowPaddingSize keeps it.
func arrowBox(z float32) float32 { return 15 * max(z, 1) }

// optionHeight is the height of a list box's row: Chrome's option takes at
// least 1.2em, and 1px of padding below.
func (e *engine) optionHeight(s *style.Style) float32 {
	em := float32(math.Floor(float64(1.2*s.Size)*64) / 64)
	return max(e.optionLine(s), em) + 1
}

// optionLine is the line height of a list box's options of style s, of
// line-height normal, which html.css's !important rule gives them.
func (e *engine) optionLine(s *style.Style) float32 {
	t := *s
	t.LineHeight, t.Flags = 0, t.Flags&^style.LineHeightPx
	return e.fieldLineHeight(&t)
}

// listbox lays out list box n of style s, its border box (x0, y0) bw by
// bh and its content box (cx, cy) cw wide: its options in rows, in a
// scroll container clipped to its padding box and
// scrolled where Resources has it, or else to show its first selected
// option, as Blink's HTMLSelectElement::FinishParsingChildren does, or
// the option Resources says to show, with its scroll bars.
func (e *engine) listbox(n dom.Ref, s *style.Style, x0, y0, bw, bh, cx, cy, cw float32) {
	b := &s.Border
	px, py := x0+b[style.Left], y0+b[style.Top]
	pw, ph := bw-b[style.Left]-b[style.Right], bh-b[style.Top]-b[style.Bottom]
	clip := e.list.clip
	bs := boxState{node: n, clipAt: int32(e.list.openClip(uint32(e.xformRec))), maskAt: -1, localAt: -1, itemsTop: posInf, port: e.port}
	outer := [4]float32{e.left, e.right, e.top, e.bottom}
	e.left, e.right, e.top, e.bottom = posInf, negInf, posInf, negInf
	lh := e.optionHeight(s)
	a, desc, _ := e.vmetrics(s)
	half := float32(math.Floor(float64((e.optionLine(s) - a - desc) / 2)))
	var show dom.Ref
	scrolled := false
	if e.res != nil {
		show = e.res.ShowOption[n]
		_, scrolled = e.res.Scrolls[n]
	}
	// Its rows are Blink's list items: an optgroup takes one, its label
	// in bold, and indents its options 20px, as html.css has it, and an
	// hr none but the 0.5em top margin html.css gives it there.
	gap := hrGap(s)
	k, hrs, row, first, ring := 0, 0, -1, -1, -1
	rowTop := func(k, hrs int) float32 { return cy + mul(float32(k), lh) + mul(float32(hrs), gap) }
	d := e.doc
	d.EachListItem(n, func(o dom.Ref) {
		top := rowTop(k, hrs)
		switch d.Tag(o) {
		case dom.TagHr:
			hrs++
			return
		case dom.TagOptgroup:
			t := e.groupStyle(o, s)
			c0 := e.list.Cmds.Len()
			e.rowText(e.groupLabel(o, t), t, cx, cw, top+half+a, 2)
			e.clip(c0, cx, cy, cx+cw, top+lh)
			k++
			return
		}
		indent := float32(2)
		if e.optgroup(o) != 0 {
			indent = 20
		}
		// Its own color and background, which html.css's option rules
		// set as it is selected, disabled and in a focused list box.
		ts := s
		if d.Aux(o) != 0 {
			os := e.styleOf(o)
			if os.Background != 0 {
				e.rect(cx, top, cw, lh, os.Background)
			}
			t := *s
			t.Color = os.Color
			ts = &t
		}
		if d.Selected(o) && first < 0 {
			first = k
		}
		if o == show && show != 0 {
			row = k
		}
		if e.res != nil && o == e.res.RingOption {
			ring = k
		}
		c0 := e.list.Cmds.Len()
		e.rowText(e.cased(e.optionText(o), ts), ts, cx, cw, top+half+a, indent)
		e.clip(c0, cx, cy, cx+cw, top+lh)
		k++
	})
	if ring >= 0 && n == e.focus && e.doc.FocusVisible {
		// html.css's outline: auto 1px -webkit-focus-ring-color with
		// outline-offset: -1px on the option.
		t := *s
		t.Border = [4]float32{}
		top := rowTop(ring, e.hrsBefore(n, ring))
		e.focusRing(&t, &style.Ext{OutlineOffset: -1}, 0xff101010, snap(cx), snap(top), snap(cx+cw), snap(top+lh), &[4][2]float32{})
	}
	bs.extent = rowTop(k, hrs) - cy
	c := e.list.Cmds.At(int(bs.clipAt))
	c.X, c.Y = snap(px), snap(py)
	c.W, c.H = max(snap(px+pw)-c.X, 0), max(snap(py+ph)-c.Y, 0)
	if e.dry {
		e.left, e.right, e.top, e.bottom = outer[0], outer[1], outer[2], outer[3]
		e.list.clip = clip
		return
	}
	ki := e.scrollContent(&bs, s, px, py, pw, ph)
	sk := e.list.Scrollers.At(ki)
	sk.Rows = [3]float32{cy - float32(snap(py)), lh, gap}
	if row < 0 && !scrolled {
		row = first
	}
	if row >= 0 {
		// Blink's ScrollToOptionTask scrolls the option's row to the
		// nearer edge, if it is not all in view.
		rt := rowTop(row, e.hrsBefore(n, row))
		top := snap(rt) - snap(py)
		bottom := snap(rt+lh) - snap(py)
		at := sk.Top
		switch {
		case top < at:
			at = top
		case bottom > at+sk.H:
			at = bottom - sk.H
		}
		e.list.rescroll(sk, sk.Left, at)
	}
	var looks [2][2]BarPart
	if e.res != nil && e.res.Look.Box == n {
		i := 1
		if e.res.Look.Vertical {
			i = 0
		}
		looks[i] = [2]BarPart{e.res.Look.Hover, e.res.Look.Press}
	}
	sk.thumbs = e.scrollBars(s, px, py, pw, ph, bs.extent, sk, looks, false)
	e.left, e.right, e.top, e.bottom = outer[0], outer[1], outer[2], outer[3]
	e.list.clip = clip
}

// hrGap is the room an hr takes between the rows of a list box of style
// s: html.css's 0.5em top margin, in Blink's layout units.
func hrGap(s *style.Style) float32 {
	return float32(math.Floor(float64(s.Size/2)*64) / 64)
}

// hrsBefore is the number of hr elements before row k of list box n.
func (e *engine) hrsBefore(n dom.Ref, k int) int {
	d := e.doc
	i, hrs := 0, 0
	d.EachListItem(n, func(o dom.Ref) {
		switch {
		case i > k:
		case d.Tag(o) == dom.TagHr:
			hrs++
		default:
			i++
		}
	})
	return hrs
}

// selectedText is the text a select multiple shown as a drop-down shows
// with n options selected: Chrome's IDS_FORM_SELECT_MENU_LIST_TEXT in
// en-US.
func selectedText(n int) []byte {
	return append(strconv.AppendInt(nil, int64(n), 10), " selected"...)
}

// optgroup is the optgroup option o is in, if any.
func (e *engine) optgroup(o dom.Ref) dom.Ref {
	if g := e.doc.Parent(o); e.doc.IsHTML(g, dom.TagOptgroup) {
		return g
	}
	return 0
}

// groupStyle is the style of optgroup g's label in a list box of style s:
// bold, and GrayText if g is disabled.
func (e *engine) groupStyle(g dom.Ref, s *style.Style) *style.Style {
	t := *s
	t.Weight, t.Face = 700, t.Face|font.Bold
	if e.doc.Aux(g) != 0 {
		t.Color = e.styleOf(g).Color
	}
	return &t
}

func (e *engine) groupLabel(g dom.Ref, s *style.Style) []byte {
	label, _ := e.doc.Attr(g, "label")
	return e.cased([]byte(label), s)
}

// listWidth is the content width of list box n of style s: its widest
// row's text, rounded up to a 64th, with an option's 2px of padding at
// each side, 20px at the start of one in an optgroup.
func (e *engine) listWidth(n dom.Ref, s *style.Style) float32 {
	var w float32
	d := e.doc
	d.EachListItem(n, func(o dom.Ref) {
		switch d.Tag(o) {
		case dom.TagHr:
		case dom.TagOptgroup:
			t := e.groupStyle(o, s)
			w = max(w, ceil64(e.measure(e.groupLabel(o, t), t))+4)
		default:
			pad := float32(4)
			if e.optgroup(o) != 0 {
				pad = 22
			}
			w = max(w, ceil64(e.measure(e.cased(e.optionText(o), s), s))+pad)
		}
	})
	return w
}

// rowText draws text of style s on a list box's row from x, w wide, on
// baseline b: within 2px of padding at its end and indent at its start,
// aligned by s.
func (e *engine) rowText(text []byte, s *style.Style, x, w, b, indent float32) {
	left := indent
	if s.RTL() {
		left = 2
	}
	e.text(text, s, x+left+alignOffset(lineAlign(s), s.RTL(), w-indent-2-ceil64(e.measure(text, s))), b)
}

// meter draws progress and meter bars: an 8px rounded track in the middle
// of the box, filled up to the value.
func (e *engine) meter(n dom.Ref, s *style.Style, x, y, w, h float32) {
	d := e.doc
	num := func(name string, def float64) float64 { return e.numAttr(n, name, def) }
	lo, hi := 0.0, 1.0
	p := e.palette(n, s)
	frac := -1.0
	if d.Tag(n) == dom.TagProgress {
		hi = max(num("max", 1), 0)
		if hi <= 0 {
			hi = 1
		}
		if _, ok := d.Attr(n, "value"); ok {
			frac = max(0, min(1, num("value", 0)/hi))
		} else if !s.X(e.mem).NoAppearance {
			// An indeterminate bar is drawn as the first frame of Chrome's
			// animation: a fifth of the track, from the left.
			frac = 0.2
		}
	} else {
		lo, hi = num("min", 0), num("max", 1)
		if hi < lo {
			hi = lo
		}
		v := max(lo, min(hi, num("value", 0)))
		low, high := max(lo, min(hi, num("low", lo))), max(lo, min(hi, num("high", hi)))
		opt := max(lo, min(hi, num("optimum", (lo+hi)/2)))
		frac = 0
		if hi > lo {
			frac = (v - lo) / (hi - lo)
		}
		p.track, p.trackEdge, p.fillEdge = trackFill, 0xffcbcbcb, 0xffcbcbcb
		fill := uint32(0xff107c10)
		if s.Scheme == style.SchemeDark {
			p.track, p.trackEdge, p.fillEdge, fill = fieldDark, edgeDark, edgeDark, 0xff74b374
		}
		region := func(x float64) int {
			switch {
			case x < low:
				return 0
			case x > high:
				return 2
			}
			return 1
		}
		if region(v) != region(opt) {
			fill = 0xff00b9ff
			if (region(v) == 0 && region(opt) == 2) || (region(v) == 2 && region(opt) == 0) {
				fill = 0xff0000ff
			}
		}
		p.fill = fill
	}
	x0, x1 := snap(x), snap(x+w)
	fx := x0
	if frac > 0 {
		fx = x0 + int32(math.Round(frac*float64(x1-x0)))
	}
	// Right to left, the value fills the bar from the right.
	rtl := s.RTL()
	switch {
	case !s.X(e.mem).NoAppearance && d.Tag(n) == dom.TagProgress:
		// Chrome's track is half the snapped box's height thick, centered
		// in it, the value at least 2px long.
		y0, y1 := float32(snap(y)), float32(snap(y+h))
		cy, half := y0+(y1-y0)/2, (y1-y0)*8/16/2
		v := fx - x0
		if v > 0 {
			v = max(v, 2)
		}
		v0, v1 := float32(x0), float32(x0+v)
		if rtl {
			v0, v1 = float32(x1-v), float32(x1)
		}
		e.progressBar([4]float32{float32(x0), max(y0, cy-half), float32(x1), min(y1, cy+half)}, v0, v1, zoomEdge(s.ZoomFactor()), &p)
	case !s.X(e.mem).NoAppearance:
		if rtl {
			fx = x1 - (fx - x0)
		}
		// Its bar is the middle row of the grid its shadow tree lays out,
		// half its height.
		z := s.ZoomFactor()
		e.meterBar(x0, x1, snap(y+h/4), snap(y+h/4+h/2), zoomEdge(z), fx, z, rtl, &p)
	case d.Tag(n) == dom.TagProgress:
		// Without its native look a progress bar is its gray bar and
		// green value, the defaults of their pseudo-elements.
		e.rect(x, y, w, h, 0xff808080)
		vx := x
		if rtl {
			vx = x + w - float32(fx-x0)
		}
		e.rect(vx, y, float32(fx-x0), h, 0xff008000)
	}
}

// parseFloat parses a decimal number attribute.
func parseFloat(v []byte) (float64, bool) {
	i, neg := 0, false
	for i < len(v) && isSpace(v[i]) {
		i++
	}
	if i < len(v) && (v[i] == '-' || v[i] == '+') {
		neg = v[i] == '-'
		i++
	}
	start := i
	var f float64
	for i < len(v) && v[i] >= '0' && v[i] <= '9' {
		f = mul64(f, 10) + float64(v[i]-'0')
		i++
	}
	if i < len(v) && v[i] == '.' {
		i++
		for scale := 0.1; i < len(v) && v[i] >= '0' && v[i] <= '9'; scale /= 10 {
			f += mul64(float64(v[i]-'0'), scale)
			i++
		}
	}
	if i == start {
		return 0, false
	}
	if neg {
		f = -f
	}
	return f, true
}

// clip limits the commands emitted since c0 to [x0, x1)×[y0, y1): glyphs
// wholly outside are dropped and rows outside are cut; rectangles are cut.
func (e *engine) clip(c0 int, x0, y0, x1, y1 float32) {
	ix0, iy0, ix1, iy1 := snap(x0), snap(y0), snap(x1), snap(y1)
	cmds := e.list.Cmds.Slice()[c0:]
	for i := range cmds {
		c := &cmds[i]
		if c.X >= ix1 || c.X+c.W <= ix0 || c.Y >= iy1 || c.Y+c.H <= iy0 || ((c.Kind == CmdGlyph || c.Kind == CmdGlyphLCD || c.Kind == CmdGlyphGray) && c.X+c.W > ix1+1) {
			c.W, c.H = 0, 0
			continue
		}
		if top := iy0 - c.Y; top > 0 {
			switch c.Kind {
			case CmdGlyph:
				c.Mask += pagemem.Ref(top * c.W)
			case CmdGlyphLCD, CmdGlyphGray:
				c.Mask += pagemem.Ref(top * int32(font.LCDStride(int(c.W))))
			case CmdGlyphColor:
				c.Mask += pagemem.Ref(4 * top * c.W)
			}
			c.Y, c.H = iy0, c.H-top
		}
		if c.Y+c.H > iy1 {
			c.H = iy1 - c.Y
		}
		if c.Kind == CmdRect {
			if c.X < ix0 {
				c.W -= ix0 - c.X
				c.X = ix0
			}
			if c.X+c.W > ix1 {
				c.W = ix1 - c.X
			}
		}
	}
}

// replacedBlock lays out a block-level replaced element.
func (e *engine) replacedBlock(n dom.Ref, cx, cw, y float32, st *strut, floor float32, cleared bool) float32 {
	s := e.styleOf(n)
	above := *st
	st.add(s.Margin[style.Top])
	y = e.clearTop(st, above, y, floor, cleared)
	c0 := e.list.Cmds.Len()
	out := e.asideEdges()
	w, h, _ := e.replacedInline(n, s, cw, kindFlow)
	dx := boxOffset(s, e.parentAlign(n), cw, w, 0, 0)
	bx, by := cx+dx, y-s.Margin[style.Top]
	e.moveBy(c0, e.list.Cmds.Len(), bx, by)
	e.addEdges(e.takeEdges(out), bx, by)
	st.add(s.Margin[style.Bottom])
	return y - s.Margin[style.Top] + h - s.Margin[style.Bottom]
}

// The audio controls' time display and icons, Chrome's ic_play_arrow.svg
// and ic_volume_up.svg paths in a 24 unit square.
var (
	audioTime     = []byte("0:00")
	audioDuration = []byte("/ 0:00")
	playIcon      = []byte("M8 5v14l11-7z")
	volumeIcon    = []byte("M3 9v6h4l5 5V4L7 9H3zm13.5 3c0-1.77-1.02-3.29-2.5-4.03v8.05c1.48-.73 2.5-2.25 2.5-4.02zM14 3.23v2.06c2.89.86 5 3.54 5 6.71s-2.11 5.85-5 6.71v2.06c4.01-.91 7-4.49 7-8.77s-2.99-7.86-7-8.77z")
)

// audio draws the controls of an audio element that has no media in its
// content box (x, y), w×h, as Chrome's mediaControls.css lays them out,
// at whole pixels since their contain: paint isolates them: an enclosure
// at most 54px tall at the bottom, #f1f3f4 with radius 100px, holding a
// panel padded 10px across of, centered down it, the play button, the
// current time 5px on and the duration 4px on that in 14px sans-serif at
// opacity .87 over a white glow blurred 10px, the timeline growing into
// what is left, padded 16px across around its 4px track of radius 2px at
// alpha .2, the mute button and the overflow button. The buttons are 32px
// with a 20px icon centered; play and mute are disabled, at opacity .3.
// The time's opacity is drawn as its colors' alpha: Chrome composites it
// as a layer that keeps the glyphs' LCD coverage at full precision, so
// their edges here can be up to 12 levels lighter; matching that needs
// LCD text in translucent layers.
func (e *engine) audio(x, y, w, h float32) {
	const btn, pad = 32, 10
	c0, pens, icons := e.list.Cmds.Len(), e.pens.Len(), e.iconPens.Len()
	sp := snapPen{c0: uint32(c0), x: x, y: y}
	x, y = float32(snap(x)), float32(snap(y))
	eh := min(h, 54)
	ey := y + h - eh
	var round style.Ext
	round.Radius = [4][2]float32{{100, 100}, {100, 100}, {100, 100}, {100, 100}}
	x0, y0, x1, y1 := snap(x), snap(ey), snap(x+w), snap(ey+eh)
	r, _ := radii(&round, x1-x0, y1-y0)
	e.shape(x0, y0, x1, y1, &r, 0xfff4f3f1, nil, 0)

	sh := e.frame.Alloc(4+uint32(unsafe.Sizeof(style.Shadow{})), 4)
	*(*uint32)(e.mem.Ptr(sh)) = 1
	*(*style.Shadow)(e.mem.Ptr(sh + 4)) = style.Shadow{Blur: 10, Color: 0xdeffffff}
	ts := style.Style{Gen: style.GenSans, Size: 14, Color: 0xde000000, TextShadow: sh}
	asc, _, lh := e.vmetrics(&ts)
	ceil := func(v float32) float32 { return float32(math.Ceil(float64(v)*64) / 64) }
	tw, dw := ceil(e.measure(audioTime, &ts)), ceil(e.measure(audioDuration, &ts))

	n := audioFit(w)
	fixed := float32(2*pad + btn + 32)
	for i, v := range [...]float32{btn, btn, 5 + tw, 4 + dw} {
		if i < n {
			fixed += v
		}
	}
	track := max(w-fixed, 0)
	bt := ey + lu((eh-btn)/2)
	button := func(icon uint8, bx float32, c uint32) {
		e.icon(iconPen{x: bx + 6, y: bt + 6, k: 20. / 24, icon: icon}, c)
	}
	// The panel is no narrower than its content less 16px, and the
	// enclosure keeps it at its right.
	px := x + pad + min(0, w+16-fixed)
	if n > 0 {
		button(iconPlay, px, 0x4d000000)
		px += btn
	}
	base := ey + lu((eh-lh)/2) + asc
	if n > 2 {
		e.text(audioTime, &ts, px+5, base)
		px += 5 + tw
	}
	if n > 3 {
		e.text(audioDuration, &ts, px+4, base)
		px += 4 + dw
	}
	px += 16
	if track > 0 {
		tr := [4][2]float32{{2, 2}, {2, 2}, {2, 2}, {2, 2}}
		e.shape(snap(px), snap(bt+14), snap(px+track), snap(bt+18), &tr, 0x33000000, nil, 0)
	}
	px += track + 16
	if n > 1 {
		button(iconVolume, px, 0x4d000000)
		px += btn
	}
	button(iconMenu, px, 0xff000000)
	e.clip(c0, x, y, x+w, y+h)
	e.pens.Truncate(pens)
	e.iconPens.Truncate(icons)
	sp.c1 = uint32(e.list.Cmds.Len())
	if e.snapPens.Cap() == 0 {
		e.snapPens = pagemem.NewVec[snapPen](e.scratch, 4)
	}
	e.snapPens.Push(sp)
}

// svgInline draws inline <svg> root n into its content box (x, y, w, h),
// to move with its corner snapped as it is placed and clip to its box
// snapped where it ends up.
func (e *engine) svgInline(n dom.Ref, x, y, w, h float32) {
	c0, pens, icons := e.list.Cmds.Len(), e.pens.Len(), e.iconPens.Len()
	d := svgDrawn{n: n, at: [2]float32{x, y}, clip: e.list.clip, key: e.list.key, xf: e.xformRec, xn: e.xformN, xp: e.xformP,
		r0: uint32(e.svgRefills.Len()), g0: uint32(e.groups.Len()), k0: uint32(e.list.runs.Len()), run: *e.list.runs.Last()}
	root := e.svgRoot
	e.svgRoot = n
	e.svg(n, x, y, w, h, false)
	e.svgRoot = root
	if e.dry || e.list.Cmds.Len() == c0 {
		return
	}
	e.pens.Truncate(pens)
	e.iconPens.Truncate(icons)
	if e.snapPens.Cap() == 0 {
		e.snapPens = pagemem.NewVec[snapPen](e.scratch, 4)
	}
	clip := e.list.Cmds.At(c0).Kind == cmdClip
	d.r1, d.g1, d.k1 = uint32(e.svgRefills.Len()), uint32(e.groups.Len()), uint32(e.list.runs.Len())
	e.snapPens.Push(snapPen{c0: uint32(c0), c1: uint32(e.list.Cmds.Len()), x: x, y: y, w: w, h: h, clip: clip, svg: d})
}

// snapPen is a box whose content Chrome paints at whole pixels, its
// commands [c0, c1) drawn at its origin (x, y) snapped. Placing it at a
// fraction of a pixel moves them whole pixels, to where that snaps. If
// clip is set, command c0 clips them to the box, w×h, snapped, unless it
// is the clip of an SVG root whose overflow shows, which reaches svgOpen
// each way.
type snapPen struct {
	c0, c1 uint32
	x, y   float32
	w, h   float32
	clip   bool
	svg    svgDrawn
}

// svgDrawn is how inline SVG root n was drawn: at (x, y), within the clip
// and run key and in the box transformed by command xf, xn, seen in
// perspective if xp, its masks kept for retile svgRefills [r0, r1), its
// paint groups [g0, g1) and the stream's runs [k0, k1), after run, the
// last before it as it began. n is 0 for a box that is no inline SVG.
type svgDrawn struct {
	n         dom.Ref
	at        [2]float32
	clip, key uint32
	xf        int32
	xn        dom.Ref
	xp        bool
	r0, r1    uint32
	g0, g1    uint32
	k0, k1    uint32
	run       run
}

// repenSnaps moves the snapped boxes among commands [c0, c1) dx right and
// dy down, under a whole pixel each.
func (e *engine) repenSnaps(c0, c1 int, dx, dy float32) {
	ps := e.snapPens.Slice()
	// Recorded as they end, so in the order of end.
	i, _ := slices.BinarySearchFunc(ps, uint32(c0), func(p snapPen, c uint32) int { return cmp.Compare(p.c1, c) })
	for ; i < len(ps) && ps[i].c1 <= uint32(c1); i++ {
		p := &ps[i]
		if p.c0 < uint32(c0) {
			continue
		}
		e.list.translate(int(p.c0), int(p.c1), snap(p.x+dx)-snap(p.x), snap(p.y+dy)-snap(p.y))
		p.x, p.y = p.x+dx, p.y+dy
		if c := e.list.Cmds.At(int(p.c0)); p.clip && c.W != 2*svgOpen {
			c.W, c.H = max(snap(p.x+p.w)-snap(p.x), 0), max(snap(p.y+p.h)-snap(p.y), 0)
		}
	}
}

// audioFit is how many of the play button, the mute button, the current
// time and the duration an audio element's controls w wide show, as
// MediaControlsImpl::UpdateOverflowMenuWanted decides: each in turn while
// it fits the width less 20px, then the last one taken back if what is
// left cannot hold the 32px overflow button. It takes the buttons at their
// 48px default size and the times at their estimates, 8px a digit, 3px a
// colon and 9px for the duration's "/ ".
func audioFit(w float32) int {
	room := float32(math.Round(float64(w))) - 20
	n := 0
	for _, v := range [...]float32{48, 48, 3*8 + 3, 9 + 3*8 + 3} {
		if room < v {
			break
		}
		room -= v
		n++
	}
	if n > 0 && room < 32 {
		n--
	}
	return n
}
