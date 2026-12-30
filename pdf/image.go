package pdf

import (
	"bytes"
	"math"

	"github.com/samyfodil/avrid/canvas"
	"github.com/samyfodil/avrid/imgdec"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/scan"
)

// maxImagePixels bounds an image's pixels.
const maxImagePixels = 1 << 26

// xobject draws external object o (§8.8, §8.10).
func (r *renderer) xobject(o Object, res Dict) {
	s, ok := r.d.resolve(o).(*Stream)
	if !ok {
		return
	}
	switch sub, _ := r.d.resolve(s.Dict["Subtype"]).(Name); sub {
	case "Image":
		if !r.textOnly {
			r.image(s.Dict, s, nil, res)
		}
	case "Form":
		r.form(s, res)
	}
}

// form runs form XObject s (§8.10), its resources or else the page's. A
// transparency group, or a form with a soft mask, is drawn in a layer as
// PDFium's CPDF_RenderStatus::ProcessTransparency draws it: a group's
// alpha and blend mode apply to it as a whole, and its content starts with
// none (CPDF_ContentParser).
func (r *renderer) form(s *Stream, res Dict) {
	if r.depth >= maxFormDepth {
		return
	}
	isGroup, isolated := r.d.group(s)
	gs := &r.gs
	if !r.textOnly && (gs.smask != nil || isGroup && (gs.fillA != 1 || gs.op != canvas.OpSourceOver || isolated)) {
		fm := r.mat()
		if m := r.d.nums(s.Dict["Matrix"]); len(m) == 6 {
			fm = fm.Mul(canvas.Matrix{m[0], m[1], m[2], m[3], m[4], m[5]})
		}
		box := gs.clip
		if b, ok := r.d.rectOf(s.Dict["BBox"]); ok {
			box = deviceBox(b, fm)
		}
		alpha := 1.0
		if isGroup {
			alpha = gs.fillA
		}
		r.layer(box, gs.smask, alpha, gs.op, !isGroup, func() { r.formContent(s, res, isGroup) })
		return
	}
	r.formContent(s, res, isGroup)
}

// formContent runs form s's content, from no transparency if it is a
// group.
func (r *renderer) formContent(s *Stream, res Dict, isGroup bool) {
	data, err := r.d.decode(s)
	if err != nil {
		return
	}
	r.depth++
	defer func() { r.depth-- }()
	saved, savedStack, savedBase := r.gs, len(r.stack), r.base
	defer func() { r.base = savedBase }()
	r.c.Save()
	if isGroup {
		r.gs.op, r.gs.fillA, r.gs.strokeA, r.gs.smask = canvas.OpSourceOver, 1, 1, nil
	}
	if m := r.d.nums(s.Dict["Matrix"]); len(m) == 6 {
		r.gs.ctm = r.gs.ctm.Mul(canvas.Matrix{m[0], m[1], m[2], m[3], m[4], m[5]})
	}
	r.base = r.gs.ctm
	if b, ok := r.d.rectOf(s.Dict["BBox"]); ok {
		var p canvas.Path
		p.Rect(b.x0, b.y0, b.x1-b.x0, b.y1-b.y0)
		r.clipPath(&p, scan.NonZero, r.mat())
	}
	fres, ok := r.d.resolve(s.Dict["Resources"]).(Dict)
	if !ok {
		fres = res
	}
	r.path.Reset()
	r.run(data, fres)
	for len(r.stack) > savedStack {
		r.stack = r.stack[:len(r.stack)-1]
		r.c.Restore()
	}
	r.gs = saved
	r.c.Restore()
}

// type3Glyph runs the glyph procedure of code in Type 3 font f (§9.6.5).
func (r *renderer) type3Glyph(f *pdfFont, code byte, trm canvas.Matrix, res Dict) {
	p := f.type3.procs[code]
	if p == nil || r.depth >= maxFormDepth {
		return
	}
	data, err := r.d.decode(p)
	if err != nil {
		return
	}
	gres := f.type3.res
	if gres == nil {
		gres = res
	}
	// CPDF_RenderStatus::ProcessType3Text draws a glyph that is a sole
	// image as a mask in the fill color, which a pattern does not have.
	if r.gs.fillCS != nil && r.gs.fillCS.kind == 'p' && r.soleImage(f.type3, code, data, gres) {
		return
	}
	r.depth++
	defer func() { r.depth-- }()
	saved, savedStack, tm, tlm, inText := r.gs, len(r.stack), r.tm, r.tlm, r.inText
	r.c.Save()
	m := f.type3.matrix
	r.gs.ctm = r.gs.ctm.Mul(trm).Mul(canvas.Matrix{m[0], m[1], m[2], m[3], m[4], m[5]})
	r.path.Reset()
	r.run(data, gres)
	for len(r.stack) > savedStack {
		r.stack = r.stack[:len(r.stack)-1]
		r.c.Restore()
	}
	r.c.Restore()
	r.gs, r.tm, r.tlm, r.inText = saved, tm, tlm, inText
}

// soleImage is whether glyph procedure data of code starts with d1 and
// paints one object, an image XObject, as CPDF_Type3Char's
// LoadBitmapFromSoleImageOfForm takes it.
func (r *renderer) soleImage(t *type3, code byte, data []byte, res Dict) bool {
	if v, ok := t.sole[code]; ok {
		return v
	}
	xo, _ := r.d.resolve(res["XObject"]).(Dict)
	p := parser{lexer: lexer{b: data}}
	var args []Object
	first, objects, image := "", 0, false
	for n := 0; n < maxOps; n++ {
		o, op, ok := p.object(0)
		if !ok {
			break
		}
		if op == nil {
			args = append(args, o)
			continue
		}
		if first == "" {
			first = string(op)
		}
		switch string(op) {
		case "S", "s", "f", "F", "f*", "B", "B*", "b", "b*", "Tj", "TJ", "'", "\"", "sh":
			objects++
		case "BI":
			objects = 2
		case "Do":
			objects++
			if len(args) > 0 {
				name, _ := args[len(args)-1].(Name)
				s, _ := r.d.resolve(xo[name]).(*Stream)
				if s != nil {
					sub, _ := r.d.resolve(s.Dict["Subtype"]).(Name)
					image = sub == "Image"
				}
			}
		}
		args = args[:0]
		if objects > 1 {
			break
		}
	}
	v := first == "d1" && objects == 1 && image
	if t.sole == nil {
		t.sole = map[byte]bool{}
	}
	t.sole[code] = v
	return v
}

// type3Width is the width a Type 3 glyph procedure's d0 or d1 gives.
func (r *renderer) type3Width(p *Stream) float64 {
	data, err := r.d.decode(p)
	if err != nil {
		return 0
	}
	l := parser{lexer: lexer{b: data}}
	var args []float64
	for range 16 {
		o, op, ok := l.object(0)
		if !ok {
			return 0
		}
		if op != nil {
			if (string(op) == "d0" || string(op) == "d1") && len(args) >= 2 {
				return args[len(args)-2]
			}
			return 0
		}
		if v, ok := num(o); ok {
			args = append(args, v)
		}
	}
	return 0
}

// inlineImage reads an inline image, BI already read, and draws it
// (§8.9.7).
func (r *renderer) inlineImage(p *parser, res Dict) {
	dict := Dict{}
	for {
		o, op, ok := p.object(0)
		if !ok {
			return
		}
		if op != nil {
			if string(op) == "ID" {
				break
			}
			continue
		}
		k, isName := o.(Name)
		if !isName {
			continue
		}
		v, _, ok := p.object(0)
		if !ok {
			return
		}
		dict[inlineKey(k)] = inlineValue(v)
	}
	p.peek = p.peek[:0]
	pos := p.pos
	if pos < len(p.b) && isSpace(p.b[pos]) {
		pos++
	}
	// The data ends at EI between white space; its length is known if it
	// is not filtered.
	end := -1
	if dict["Filter"] == nil {
		w, _ := num(dict["Width"])
		h, _ := num(dict["Height"])
		bpc, _ := num(dict["BitsPerComponent"])
		comps := 1
		if mask, _ := dict["ImageMask"].(bool); !mask {
			comps = r.d.colorSpace(dict["ColorSpace"], res, 0).n
		} else {
			bpc = 1
		}
		if bpc == 0 {
			bpc = 8
		}
		if w > 0 && h > 0 && w*h < maxImagePixels {
			n := (int(w)*comps*int(bpc) + 7) / 8 * int(h)
			if pos+n <= len(p.b) {
				end = pos + n
			}
		}
	}
	ei := func(from int) int {
		for i := from; i+2 <= len(p.b); i++ {
			if p.b[i] == 'E' && p.b[i+1] == 'I' && (i == 0 || isSpace(p.b[i-1])) && (i+2 == len(p.b) || isSpace(p.b[i+2])) {
				return i
			}
		}
		return -1
	}
	if end < 0 {
		end = ei(pos)
	}
	// Without an EI after its data the image and the rest of the content
	// are dropped, as CPDF_StreamContentParser::Handle_BeginImage drops
	// them.
	at := -1
	if end >= 0 {
		at = ei(end)
		if i := bytes.Index(p.b[end:min(len(p.b), end+64)], []byte("EI")); i >= 0 {
			at = end + i
		}
	}
	if at < 0 {
		p.pos = len(p.b)
		return
	}
	data := p.b[pos:end]
	p.pos = at + 2
	if !r.textOnly {
		r.image(dict, &Stream{Dict: dict, Raw: data}, nil, res)
	}
}

func inlineKey(k Name) Name {
	switch k {
	case "BPC":
		return "BitsPerComponent"
	case "CS":
		return "ColorSpace"
	case "D":
		return "Decode"
	case "DP":
		return "DecodeParms"
	case "F":
		return "Filter"
	case "H":
		return "Height"
	case "IM":
		return "ImageMask"
	case "I":
		return "Interpolate"
	case "W":
		return "Width"
	}
	return k
}

func inlineValue(v Object) Object {
	switch n := v.(type) {
	case Name:
		switch n {
		case "G":
			return Name("DeviceGray")
		case "RGB":
			return Name("DeviceRGB")
		case "CMYK":
			return Name("DeviceCMYK")
		case "I":
			return Name("Indexed")
		case "AHx":
			return Name("ASCIIHexDecode")
		case "A85":
			return Name("ASCII85Decode")
		case "LZW":
			return Name("LZWDecode")
		case "Fl":
			return Name("FlateDecode")
		case "RL":
			return Name("RunLengthDecode")
		case "DCT":
			return Name("DCTDecode")
		case "CCF":
			return Name("CCITTFaxDecode")
		}
	case Array:
		for i := range n {
			n[i] = inlineValue(n[i])
		}
	}
	return v
}

// image draws image s, of dictionary dict, in the unit square of user
// space (§8.9).
func (r *renderer) image(dict Dict, s *Stream, _ []byte, res Dict) {
	// An image with a soft mask of its own ignores the graphics state's.
	if r.gs.smask != nil && dict["SMask"] == nil {
		r.layer(deviceBox(rect{0, 0, 1, 1}, r.mat()), r.gs.smask, 1, r.gs.op, false, func() { r.image(dict, s, nil, res) })
		return
	}
	pix, w, h, ok := r.decodeImage(dict, s, res, 0)
	if !ok {
		return
	}
	if stencil, _ := r.d.resolve(dict["ImageMask"]).(bool); stencil && r.gs.fillCS.kind == 'p' && r.gs.fillPat != nil && r.uncolored == nil {
		r.stencilPattern(dict, pix, w, h)
		return
	}
	if t := r.gs.tr; t != nil {
		transferPix(pix, t)
	}
	// Image space has its first row at the top of the unit square.
	m := r.mat().Mul(canvas.Matrix{1, 0, 0, -1, 0, 1})
	r.setMatrix(m)
	r.c.SetOp(r.gs.op)
	r.c.SetAlpha(r.gs.fillA)
	r.c.SetSmoothing(smoothImage(dict, r.d, m, w, h))
	r.c.DrawImage(pix, w, h, 4*w, 0, 0, float64(w), float64(h), 0, 0, 1, 1)
	r.c.SetAlpha(1)
}

// smoothImage reports whether an image of w×h pixels drawn through m is
// sampled bilinearly, as PDFium's CFX_SkiaDeviceDriver::StartDIBitsSkia
// samples it: if it asks to be interpolated, or is shrunk enough that its
// destination height in eighths is less than its pixels per destination
// column (CStretchEngine::UseInterpolateBilinear); else at the nearest
// pixel.
func smoothImage(dict Dict, d *Document, m canvas.Matrix, w, h int) bool {
	if in, _ := d.resolve(dict["Interpolate"]).(bool); in {
		return true
	}
	dw, dh := int(math.Ceil(math.Hypot(m[0], m[1]))), int(math.Ceil(math.Hypot(m[2], m[3])))
	if dw <= 0 || dh <= 0 || dw > 1<<28 || dh > 1<<28 {
		return false
	}
	return int64(dh/8) < int64(w)*int64(h)/int64(dw)
}

// decodeImage decodes image s into premultiplied RGBA in the renderer's
// scratch memory.
func (r *renderer) decodeImage(dict Dict, s *Stream, res Dict, depth int) (pix []byte, w, h int, ok bool) {
	d := r.d
	wf, _ := num(d.resolve(dict["Width"]))
	hf, _ := num(d.resolve(dict["Height"]))
	w, h = int(wf), int(hf)
	if w <= 0 || h <= 0 || w > imgdec.MaxSide || h > imgdec.MaxSide || w*h > maxImagePixels {
		return nil, 0, 0, false
	}
	data, filter, parms, err := d.decodeTo(s)
	if err != nil {
		return nil, 0, 0, false
	}
	a := r.scratch
	alloc := func(n int) []byte {
		ref := a.Alloc(uint32(n), 8)
		return a.Memory().Slice(ref, uint32(n))
	}
	if filter != "JPXDecode" {
		pix = alloc(4 * w * h)
	}
	stencil, _ := d.resolve(dict["ImageMask"]).(bool)
	decode := d.nums(dict["Decode"])
	bilevel := filter == "CCITTFaxDecode" || filter == "CCF" || filter == "JBIG2Decode"
	if bilevel {
		if data, ok = r.bilevel(filter, parms, data, w, h, stencil, decode, alloc); !ok {
			return nil, 0, 0, false
		}
		filter = ""
	}
	switch filter {
	case "DCTDecode", "DCT":
		scratch := pagemem.NewArena(a.Memory())
		img, cmyk, err := imgdec.DecodeJPEGCMYK(data, a, scratch, maxImagePixels*2)
		scratch.Reset()
		if err != nil || int(img.W) != w && int(img.H) != h {
			if err != nil {
				return nil, 0, 0, false
			}
		}
		w, h = int(img.W), int(img.H)
		src := a.Memory().Slice(img.Pix, uint32(img.Stride()*(h+1)))
		pix = alloc(4 * w * h)
		for y := range h {
			copy(pix[4*w*y:4*w*(y+1)], src[img.Stride()*y:])
		}
		// A Decode of [1 0 ...] inverts, as Adobe's inverted CMYK JPEGs
		// in PDFs ask.
		invert := len(decode) >= 2 && decode[0] == 1 && decode[1] == 0
		if cmyk {
			// PDFium converts libjpeg's CMYK samples with its CMYK table.
			for i := 0; i+3 < len(pix); i += 4 {
				p := pix[i : i+4 : i+4]
				if invert {
					p[0], p[1], p[2], p[3] = 255-p[0], 255-p[1], 255-p[2], 255-p[3]
				}
				p[0], p[1], p[2] = adobeCMYK(p[0], p[1], p[2], p[3])
				p[3] = 255
			}
		} else if invert {
			for i := 0; i+3 < len(pix); i += 4 {
				pix[i], pix[i+1], pix[i+2] = 255-pix[i], 255-pix[i+1], 255-pix[i+2]
			}
		}
	case "":
		bpc := 1
		var cs *colorSpace
		if !stencil {
			b, _ := num(d.resolve(dict["BitsPerComponent"]))
			bpc = int(b)
			cs = d.colorSpace(dict["ColorSpace"], res, 0)
			if cs.kind == 'c' {
				// CPDF_CalRGB::TranslateImageLine copies samples as RGB.
				cs = csRGB
			}
			if bilevel {
				// One 1-bit component, as PDFium's ValidateDictParam has.
				bpc = 1
				if cs == nil || cs.n != 1 {
					cs = csGray
				}
			}
		}
		switch bpc {
		case 1, 2, 4, 8, 16:
		default:
			return nil, 0, 0, false
		}
		n := 1
		if cs != nil {
			n = cs.n
		}
		row := (w*n*bpc + 7) / 8
		if len(data) < row*h {
			// A short image is drawn as far as it goes, the rest blank.
			data = append(data[:len(data):len(data)], make([]byte, row*h-len(data))...)
		}
		maxv := float64(int(1)<<bpc - 1)
		dmin := func(i int) (float64, float64) {
			if 2*i+1 < len(decode) {
				return decode[2*i], decode[2*i+1]
			}
			if cs != nil && cs.kind == 'i' {
				return 0, maxv
			}
			return 0, 1
		}
		comp := make([]float64, n)
		var fillR, fillG, fillB float64
		if stencil {
			if k := r.gs.fillRef; k != nil {
				fillR, fillG, fillB = k.cs.rgb(k.comps)
			} else {
				fillR, fillG, fillB = r.gs.fillCS.rgb(r.gs.fill)
			}
		}
		// Gray and RGB 8-bit images without a Decode are copied as they
		// are, the common case.
		// A Mask array is a color key: a pixel whose every sample lies in
		// its range does not show (CPDF_DIB::LoadColorInfo; a short array
		// leaves the ranges at zero). Chrome 143 does not key CMYK images,
		// which PDFium has since done (crbug.com/346766787).
		var key []int
		if ka, ok := d.resolve(dict["Mask"]).(Array); ok && !stencil && bpc <= 8 && cs.kind != 'k' {
			key = make([]int, 2*n)
			if len(ka) >= 2*n {
				for i := range n {
					lo, _ := num(d.resolve(ka[2*i]))
					hi, _ := num(d.resolve(ka[2*i+1]))
					key[2*i], key[2*i+1] = max(int(lo), 0), min(max(int(hi), 0), int(maxv))
				}
			}
		}
		fast := !stencil && key == nil && bpc == 8 && len(decode) == 0 && (cs.kind == 'g' || cs.kind == 'r' || cs.kind == 'k')
		// One component of at most 8 bits has few enough values to
		// convert each once.
		var lut [][3]byte
		if !stencil && !fast && n == 1 && bpc <= 8 {
			lut = make([][3]byte, 1<<bpc)
			lo, hi := dmin(0)
			for v := range lut {
				comp[0] = lo + float64(v)*(hi-lo)/maxv
				rr, g, b := cs.rgb(comp)
				lut[v] = [3]byte{byte(rr*255 + 0.5), byte(g*255 + 0.5), byte(b*255 + 0.5)}
			}
		}
		for y := range h {
			line := data[y*row:]
			for x := range w {
				o := 4 * (w*y + x)
				if fast {
					switch cs.kind {
					case 'g':
						v := line[x]
						pix[o], pix[o+1], pix[o+2], pix[o+3] = v, v, v, 255
					case 'k':
						q := line[4*x : 4*x+4 : 4*x+4]
						pix[o], pix[o+1], pix[o+2] = adobeCMYK(q[0], q[1], q[2], q[3])
						pix[o+3] = 255
					default:
						pix[o], pix[o+1], pix[o+2], pix[o+3] = line[3*x], line[3*x+1], line[3*x+2], 255
					}
					continue
				}
				keyed := key != nil
				if lut != nil {
					bit := x * bpc
					v := int(line[bit/8]>>(8-bpc-bit%8)) & (1<<bpc - 1)
					if keyed && v >= key[0] && v <= key[1] {
						pix[o], pix[o+1], pix[o+2], pix[o+3] = 0, 0, 0, 0
						continue
					}
					c := lut[v]
					pix[o], pix[o+1], pix[o+2], pix[o+3] = c[0], c[1], c[2], 255
					continue
				}
				for k := range n {
					bit := (x*n + k) * bpc
					var v int
					switch bpc {
					case 8:
						v = int(line[bit/8])
					case 16:
						v = int(line[bit/8])<<8 | int(line[bit/8+1])
					default:
						v = int(line[bit/8]>>(8-bpc-bit%8)) & (1<<bpc - 1)
					}
					lo, hi := dmin(k)
					comp[k] = lo + float64(v)*(hi-lo)/maxv
					keyed = keyed && v >= key[2*k] && v <= key[2*k+1]
				}
				if keyed {
					pix[o], pix[o+1], pix[o+2], pix[o+3] = 0, 0, 0, 0
					continue
				}
				if stencil {
					// Sample 0 paints, unless Decode is [1 0] (§8.9.6.2).
					if comp[0] < 0.5 {
						pix[o], pix[o+1], pix[o+2], pix[o+3] = byte(fillR*255+0.5), byte(fillG*255+0.5), byte(fillB*255+0.5), 255
					} else {
						pix[o], pix[o+1], pix[o+2], pix[o+3] = 0, 0, 0, 0
					}
					continue
				}
				rr, g, b := cs.rgb(comp)
				pix[o], pix[o+1], pix[o+2], pix[o+3] = byte(rr*255+0.5), byte(g*255+0.5), byte(b*255+0.5), 255
			}
		}
	case "JPXDecode":
		var inData bool
		pix, w, h, inData, ok = r.decodeJPX(dict, data, res, w, h, depth)
		if !ok {
			return nil, 0, 0, false
		}
		if inData {
			return pix, w, h, true
		}
	default:
		// Other filters are not decoded.
		return nil, 0, 0, false
	}
	// A soft mask (§11.6.5.3) or a stencil mask gives the image alpha.
	sm, soft := d.resolve(dict["SMask"]).(*Stream)
	if !soft {
		sm, _ = d.resolve(dict["Mask"]).(*Stream)
	}
	if sm != nil && depth == 0 {
		if mp, mw, mh, ok := r.decodeImage(sm.Dict, sm, res, depth+1); ok {
			// PDFium scales an image and its mask to the page each on its
			// own: a mask finer than its image keeps its detail.
			if nw, nh := max(w, mw), max(h, mh); (nw != w || nh != h) && nw*nh <= maxImagePixels {
				big := alloc(4 * nw * nh)
				for y := range nh {
					sy := y * h / nh
					for x := range nw {
						copy(big[4*(y*nw+x):4*(y*nw+x)+4], pix[4*(sy*w+x*w/nw):])
					}
				}
				pix, w, h = big, nw, nh
			}
			applyMask(pix, w, h, mp, mw, mh, !soft)
		}
	}
	return pix, w, h, true
}

// applyMask multiplies pix by mask, sampled at its nearest pixel: by its
// gray level, or by its alpha for a stencil.
func applyMask(pix []byte, w, h int, mask []byte, mw, mh int, stencil bool) {
	for y := range h {
		my := y * mh / h
		for x := range w {
			mx := x * mw / w
			mo := 4 * (my*mw + mx)
			a := int(mask[mo])
			if stencil {
				// The image shows where the mask, drawn as a stencil, would
				// paint (§8.9.6.3).
				a = int(mask[mo+3])
			}
			o := 4 * (y*w + x)
			for k := range 4 {
				pix[o+k] = byte((int(pix[o+k])*a + 127) / 255)
			}
		}
	}
}

// transferPix maps premultiplied pixels' colors through transfer table t,
// as CPDF_TransferFunc::TranslateImage maps an image's.
func transferPix(pix []byte, t *[3][256]byte) {
	for i := 0; i+3 < len(pix); i += 4 {
		p := pix[i : i+4 : i+4]
		a := int(p[3])
		switch a {
		case 0:
		case 255:
			p[0], p[1], p[2] = t[0][p[0]], t[1][p[1]], t[2][p[2]]
		default:
			for c := range 3 {
				v := min(255, (int(p[c])*255+a/2)/a)
				p[c] = byte((int(t[c][v])*a + 127) / 255)
			}
		}
	}
}
