package imgdec

import (
	"encoding/binary"
	"errors"

	"github.com/samyfodil/avrid/pagemem"
)

// What becomes of a frame's rectangle once the next frame is drawn.
const (
	DisposeNone       = iota // it stays
	DisposeBackground        // it is cleared to transparent
	DisposePrevious          // the canvas goes back to what it was before the frame
)

// The formats an Anim reads.
const (
	animGIF = iota + 1
	animPNG
	animWebP
)

// Frame is one frame of an animated image: the part of the canvas it
// covers, clipped to the canvas, how long it shows, and how it is drawn
// and disposed of.
type Frame struct {
	X, Y, W, H int
	// Duration is the frame's delay in ms, as the file gives it.
	Duration int
	Dispose  uint8
	// Over blends the frame over the canvas; otherwise it replaces the
	// pixels it covers.
	Over bool
	// at is where the frame is in the file: a GIF's image descriptor, an
	// APNG's fcTL chunk, a WebP's ANMF chunk.
	at int
	// trans is a GIF frame's transparent index, or -1.
	trans int
}

// Anim is an animated image's frames, read without decoding them. Its
// canvas is W×H, as Decode makes the image of the file.
type Anim struct {
	W, H int
	// Plays is how many times the animation plays, 0 for ever, as Blink
	// counts them (BitmapImage::RepetitionCount).
	Plays  int
	Frames pagemem.Vec[Frame]
	kind   uint8
	// palAt and palN are a GIF's global color table: palN entries at palAt.
	palAt, palN int
	// png is an APNG's header, palette and transparency, and hidden is
	// set if its IDAT image is not its first frame.
	png    pngInfo
	hidden bool
}

var errAnim = errors.New("imgdec: corrupt animation frame")

// Animation reads the frames of image file src, an animated GIF, APNG or
// WebP, into a, or reports false, leaving a as it was, if src is not one
// of two frames or more.
func Animation(src []byte, a *pagemem.Arena) (an Anim, ok bool) {
	m := a.Mark()
	defer func() {
		if recover() != nil {
			an, ok = Anim{}, false
		}
		if !ok {
			a.Release(m)
		}
	}()
	an, ok = animation(src, a)
	return an, ok
}

func animation(src []byte, a *pagemem.Arena) (an Anim, ok bool) {
	an.Frames = pagemem.NewVec[Frame](a, 8)
	switch Type(src) {
	case "image/gif":
		ok = an.gif(src)
	case "image/png":
		ok = an.apng(src)
	case "image/webp":
		ok = an.webp(src)
	}
	return an, ok && an.Frames.Len() > 1
}

// gif lists a GIF's frames as Wuffs, which Skia's SkWuffsCodec decodes
// GIFs with in Chrome, reads them: a graphic control extension applies
// to the next frame only, disposal 2 clears to transparent and 3
// restores the previous canvas (any other value keeps the frame), the
// canvas grows to fit the first frame and later frames are clipped to it,
// and a NETSCAPE2.0 or ANIMEXTS1.0 loop count n > 0 plays n+1 times, 0
// for ever; without one the animation plays once.
func (an *Anim) gif(src []byte) bool {
	if len(src) < 13 {
		return false
	}
	an.kind, an.Plays = animGIF, 1
	sw, sh := int(binary.LittleEndian.Uint16(src[6:])), int(binary.LittleEndian.Uint16(src[8:]))
	pos := 13
	if flags := src[10]; flags&0x80 != 0 {
		an.palAt, an.palN = pos, 2<<(flags&7)
		pos += 3 * an.palN
	}
	trans, dispose, delay := -1, 0, 0
	loops := false
	for pos < len(src) {
		switch src[pos] {
		case 0x21:
			if pos+2 > len(src) {
				return true
			}
			label := src[pos+1]
			pos += 2
			switch {
			case label == 0xf9 && pos+6 <= len(src) && src[pos] == 4:
				trans, dispose = -1, 0
				if src[pos+1]&1 != 0 {
					trans = int(src[pos+4])
				}
				switch src[pos+1] >> 2 & 7 {
				case 2:
					dispose = DisposeBackground
				case 3:
					dispose = DisposePrevious
				}
				delay = 10 * int(binary.LittleEndian.Uint16(src[pos+2:]))
			case label == 0xff && !loops && pos+12+5 <= len(src) && src[pos] == 11 &&
				(string(src[pos+1:pos+12]) == "NETSCAPE2.0" || string(src[pos+1:pos+12]) == "ANIMEXTS1.0") &&
				src[pos+12] >= 3 && src[pos+13] == 1:
				loops = true
				n := int(binary.LittleEndian.Uint16(src[pos+14:]))
				if n == 0 {
					an.Plays = 0
				} else {
					an.Plays = n + 1
				}
			}
			var err error
			if pos, err = skipBlocks(src, pos); err != nil {
				return true
			}
		case 0x2c:
			if pos+10 > len(src) {
				return true
			}
			b := src[pos+1:]
			fx, fy := int(binary.LittleEndian.Uint16(b)), int(binary.LittleEndian.Uint16(b[2:]))
			fw, fh := int(binary.LittleEndian.Uint16(b[4:])), int(binary.LittleEndian.Uint16(b[6:]))
			f := Frame{Duration: delay, Dispose: uint8(dispose), Over: true, at: pos, trans: trans}
			if an.Frames.Len() == 0 {
				an.W, an.H = max(sw, fx+fw), max(sh, fy+fh)
			}
			f.X, f.Y = min(fx, an.W), min(fy, an.H)
			f.W, f.H = min(fx+fw, an.W)-f.X, min(fy+fh, an.H)-f.Y
			end := pos + 10
			if ff := b[8]; ff&0x80 != 0 {
				end += 3 * (2 << (ff & 7))
			}
			if end >= len(src) {
				return true
			}
			next, err := skipBlocks(src, end+1)
			if err != nil {
				return true
			}
			an.Frames.Push(f)
			trans, dispose, delay = -1, 0, 0
			pos = next
		default:
			return true
		}
	}
	return true
}

// apng lists an APNG's frames as Skia's SkPngRustCodec does: those of
// its fcTL chunks, the first the IDAT image if its fcTL comes before it,
// no more than acTL counts, each delay_num/delay_den s long (1/100 s
// units if delay_den is 0); acTL's num_plays is how many times it plays,
// 0 for ever. A frame outside the canvas, or a first one not the
// canvas's size, makes it not animate.
func (an *Anim) apng(src []byte) bool {
	p := &an.png
	if p.parse(src) != nil {
		return false
	}
	an.kind, an.W, an.H = animPNG, p.w, p.h
	frames, idat := -1, false
	for pos := 8; pos+12 <= len(src); {
		n := int(binary.BigEndian.Uint32(src[pos:]))
		if n > len(src)-pos-12 {
			break
		}
		data := src[pos+8 : pos+8+n]
		switch string(src[pos+4 : pos+8]) {
		case "acTL":
			if n == 8 && !idat && frames < 0 {
				frames, an.Plays = int(binary.BigEndian.Uint32(data)), int(binary.BigEndian.Uint32(data[4:]))
			}
		case "IDAT":
			idat = true
		case "fcTL":
			if frames < 0 || n != 26 {
				break
			}
			fw, fh := int(binary.BigEndian.Uint32(data[4:])), int(binary.BigEndian.Uint32(data[8:]))
			fx, fy := int(binary.BigEndian.Uint32(data[12:])), int(binary.BigEndian.Uint32(data[16:]))
			if fw <= 0 || fh <= 0 || fx < 0 || fy < 0 || fw > an.W-fx || fh > an.H-fy ||
				!idat && (fx != 0 || fy != 0 || fw != an.W || fh != an.H) {
				return false
			}
			num, den := int(binary.BigEndian.Uint16(data[20:])), int(binary.BigEndian.Uint16(data[22:]))
			f := Frame{X: fx, Y: fy, W: fw, H: fh, Over: data[25] == 1, at: pos, trans: -1}
			if den == 0 {
				f.Duration = 10 * num
			} else {
				f.Duration = 1000 * num / den
			}
			switch data[24] {
			case 1:
				f.Dispose = DisposeBackground
			case 2:
				f.Dispose = DisposePrevious
			}
			if an.Frames.Len() == 0 {
				an.hidden = idat
			}
			an.Frames.Push(f)
		case "IEND":
			pos = len(src)
			continue
		}
		pos += 12 + n
	}
	if frames <= 1 {
		return false
	}
	if an.Frames.Len() > frames {
		an.Frames.Truncate(frames)
	}
	return true
}

// webp lists an animated WebP's frames, its ANMF chunks, as Blink's
// WEBPImageDecoder has them: on a canvas of VP8X's size, clearing a frame
// disposed of to the background to transparent, whatever ANIM's
// background color, and played ANIM's loop count times, 0 for ever.
func (an *Anim) webp(src []byte) bool {
	if n := int(binary.LittleEndian.Uint32(src[4:])); n < 12 {
		return false
	} else if n+8 < len(src) {
		src = src[:n+8]
	}
	an.kind = animWebP
	animated := false
	for pos := 12; pos+8 <= len(src); {
		n := int(binary.LittleEndian.Uint32(src[pos+4:]))
		body := pos + 8
		if n < 0 || n > len(src)-body {
			break
		}
		b := src[body : body+n]
		switch string(src[pos : pos+4]) {
		case "VP8X":
			if pos != 12 || n != 10 || b[0]&2 == 0 {
				return false
			}
			animated = true
			an.W, an.H = 1+u24(b[4:]), 1+u24(b[7:])
		case "ANIM":
			if n >= 6 {
				an.Plays = int(binary.LittleEndian.Uint16(b[4:]))
			}
		case "ANMF":
			if !animated || n < 16 {
				return false
			}
			f := Frame{X: 2 * u24(b), Y: 2 * u24(b[3:]), W: 1 + u24(b[6:]), H: 1 + u24(b[9:]), Duration: u24(b[12:]),
				Over: b[15]&2 == 0, at: pos, trans: -1}
			if f.W > an.W-f.X || f.H > an.H-f.Y {
				return false
			}
			if b[15]&1 != 0 {
				f.Dispose = DisposeBackground
			}
			an.Frames.Push(f)
		}
		pos = body + n + n&1
	}
	return animated
}

func u24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

// Previous reports whether a frame disposes to the previous canvas, which
// Draw then needs saved.
func (an *Anim) Previous() bool {
	for _, f := range an.Frames.Slice() {
		if f.Dispose == DisposePrevious {
			return true
		}
	}
	return false
}

// Draw draws frame i onto canvas pix, an Image's pixels of an's size,
// which holds frame i-1 as it was drawn, or anything if i is 0: frame
// i-1 is disposed of first, from prev if it disposes to the previous
// canvas, and the canvas is saved to prev before frame i is drawn if it
// does. prev, as long as pix, is needed only if a frame disposes so.
// Working state is allocated from scratch, which the caller resets.
func (an *Anim) Draw(src []byte, i int, pix, prev []byte, scratch *pagemem.Arena) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = ErrInternal
		}
	}()
	return an.draw(src, i, pix, prev, scratch)
}

func (an *Anim) draw(src []byte, i int, pix, prev []byte, scratch *pagemem.Arena) error {
	frames := an.Frames.Slice()
	stride := 4 * (an.W + 1)
	if i == 0 {
		clear(pix)
	} else {
		switch p := &frames[i-1]; p.Dispose {
		case DisposeBackground:
			for y := p.Y; y < p.Y+p.H; y++ {
				clear(pix[y*stride+4*p.X : y*stride+4*(p.X+p.W)])
			}
		case DisposePrevious:
			copy(pix, prev)
		}
	}
	f := &frames[i]
	if f.Dispose == DisposePrevious {
		copy(prev, pix)
	}
	d := dst{out: scratch, scratch: scratch, max: 1 << 30, img: Image{W: uint32(an.W), H: uint32(an.H)}, pix: pix}
	var err error
	switch an.kind {
	case animGIF:
		err = an.drawGIF(src, f, &d)
	case animPNG:
		var fr Image
		if fr, err = an.pngFrame(src, f, scratch); err == nil {
			an.put(pix, f, scratch.Memory().Slice(fr.Pix, uint32(fr.Stride()*int(fr.H))), fr.Stride())
		}
	case animWebP:
		var fr Image
		if fr, err = webpFrame(src, f.at, scratch, false); err == nil {
			an.put(pix, f, scratch.Memory().Slice(fr.Pix, uint32(fr.Stride()*int(fr.H))), fr.Stride())
		}
	}
	if err != nil {
		return err
	}
	d.finish()
	return nil
}

// put draws frame f's pixels, rows fs apart, on canvas pix: over what is
// there if it blends, as Blink blends a WebP frame
// (skia::BlendSrcOver) and Skia an APNG one (its lowp srcover, dividing
// by 255 exactly), else in its place.
func (an *Anim) put(pix []byte, f *Frame, fp []byte, fs int) {
	stride := 4 * (an.W + 1)
	for y := range f.H {
		s := fp[y*fs : y*fs+4*f.W]
		o := pix[(f.Y+y)*stride+4*f.X : (f.Y+y)*stride+4*(f.X+f.W)]
		if !f.Over {
			copy(o, s)
			continue
		}
		for x := 0; x < len(s); x += 4 {
			sa := uint32(s[x+3])
			switch {
			case sa == 255:
				copy(o[x:x+4], s[x:x+4])
			case an.kind == animWebP:
				for c := x; c < x+4; c++ {
					o[c] = s[c] + uint8(uint32(o[c])*(256-sa)>>8)
				}
			default:
				for c := x; c < x+4; c++ {
					o[c] = s[c] + uint8(div255(uint32(o[c])*(255-sa)))
				}
			}
		}
	}
}

// pngFrame decodes APNG frame f, of the fcTL chunk at f.at, from the
// IDAT or fdAT chunks after it, into scratch.
func (an *Anim) pngFrame(src []byte, f *Frame, scratch *pagemem.Arena) (Image, error) {
	q := an.png
	q.w, q.h = f.W, f.H
	d := dst{out: scratch, scratch: scratch, max: 1 << 30}
	total := 0
	pos := f.at + 12 + 26
	for p := pos; p+12 <= len(src); {
		n := int(binary.BigEndian.Uint32(src[p:]))
		if n > len(src)-p-12 {
			break
		}
		typ := string(src[p+4 : p+8])
		if typ == "fcTL" || typ == "IEND" {
			break
		}
		if typ == "IDAT" {
			total += n
		} else if typ == "fdAT" && n >= 4 {
			total += n - 4
		}
		p += 12 + n
	}
	z := d.bytes(total, 0)[:0]
	for p := pos; p+12 <= len(src); {
		n := int(binary.BigEndian.Uint32(src[p:]))
		if n > len(src)-p-12 {
			break
		}
		typ := string(src[p+4 : p+8])
		if typ == "fcTL" || typ == "IEND" {
			break
		}
		if typ == "IDAT" {
			z = append(z, src[p+8:p+8+n]...)
		} else if typ == "fdAT" && n >= 4 {
			z = append(z, src[p+12:p+8+n]...)
		}
		p += 12 + n
	}
	if len(z) == 0 {
		return Image{}, errAnim
	}
	if err := d.alloc(q.w, q.h); err != nil {
		return Image{}, err
	}
	if err := q.rows(z, &d); err != nil {
		return Image{}, err
	}
	return d.img, nil
}

// firstFrame decodes the first frame of an APNG, src, whose IDAT image is
// not a frame, onto its canvas in d, as Skia's SkPngRustCodec has it, or
// reports false if src is not such an animation.
func firstFrame(src []byte, p *pngInfo, d *dst) (Image, bool) {
	mark := d.scratch.Mark()
	defer d.scratch.Release(mark)
	an := Anim{png: *p}
	an.Frames = pagemem.NewVec[Frame](d.scratch, 8)
	if !an.apng(src) || !an.hidden || an.Frames.Len() < 2 {
		return Image{}, false
	}
	f := an.Frames.At(0)
	fr, err := an.pngFrame(src, f, d.scratch)
	if err != nil || d.alloc(an.W, an.H) != nil {
		return Image{}, false
	}
	an.put(d.pix, f, d.scratch.Memory().Slice(fr.Pix, uint32(fr.Stride()*int(fr.H))), fr.Stride())
	img, _ := d.finish()
	return img, true
}

// webpFrame decodes the image of the WebP ANMF chunk at at into scratch.
func webpFrame(src []byte, at int, scratch *pagemem.Arena, straight bool) (Image, error) {
	if at+8+16 > len(src) {
		return Image{}, errTruncated
	}
	n := int(binary.LittleEndian.Uint32(src[at+4:]))
	if n < 16 || n > len(src)-at-8 {
		return Image{}, errTruncated
	}
	b := src[at+8 : at+8+n]
	d := dst{out: scratch, scratch: scratch, max: 1 << 30, straight: straight}
	return webpChunks(b, 16, &d, true, 1+u24(b[6:]), 1+u24(b[9:]))
}

// webpFirstFrame decodes the first frame of an animated WebP, src, onto
// its cw×ch canvas in d.
func webpFirstFrame(src []byte, d *dst, cw, ch int) (Image, error) {
	for pos := 12; pos+8 <= len(src); {
		n := int(binary.LittleEndian.Uint32(src[pos+4:]))
		if n < 0 || n > len(src)-pos-8 {
			break
		}
		if string(src[pos:pos+4]) != "ANMF" {
			pos += 8 + n + n&1
			continue
		}
		if n < 16 {
			return Image{}, errFormat
		}
		b := src[pos+8:]
		f := Frame{X: 2 * u24(b), Y: 2 * u24(b[3:]), W: 1 + u24(b[6:]), H: 1 + u24(b[9:])}
		if f.W > cw-f.X || f.H > ch-f.Y {
			return Image{}, errFormat
		}
		if err := d.alloc(cw, ch); err != nil {
			return Image{}, err
		}
		fr, err := webpFrame(src, pos, d.scratch, d.straight)
		if err != nil {
			return Image{}, err
		}
		an := Anim{W: cw, kind: animWebP}
		an.put(d.pix, &f, d.scratch.Memory().Slice(fr.Pix, uint32(fr.Stride()*int(fr.H))), fr.Stride())
		return d.finish()
	}
	return Image{}, errTruncated
}

// drawGIF decodes GIF frame f into d's canvas over what is there, leaving
// its transparent pixels as they are.
func (an *Anim) drawGIF(src []byte, f *Frame, d *dst) error {
	b := src[f.at+1:]
	fx, fy := int(binary.LittleEndian.Uint16(b)), int(binary.LittleEndian.Uint16(b[2:]))
	fw, fh := int(binary.LittleEndian.Uint16(b[4:])), int(binary.LittleEndian.Uint16(b[6:]))
	ff := b[8]
	pos := f.at + 10
	var pal [256]uint32
	if ff&0x80 != 0 {
		n := 2 << (ff & 7)
		readPalette(&pal, src[pos:], n)
		pos += 3 * n
	} else if an.palN > 0 {
		readPalette(&pal, src[an.palAt:], an.palN)
	} else {
		return errGIFNoPal
	}
	if fw == 0 || fh == 0 {
		return errGIF
	}
	lit := int(src[pos])
	if lit < 2 || lit > 8 {
		return errLZW
	}
	data, err := gatherBlocks(d, src, pos+1)
	if err != nil {
		return err
	}
	// Rows below the canvas are not decoded, unless interlaced.
	rows := fh
	if ff&0x40 == 0 {
		rows = min(fh, f.Y+f.H-fy)
	}
	if rows <= 0 {
		return nil
	}
	idx := d.bytes(fw*rows, lzwSlack)
	if err := lzwDecode(d, data, lit, idx); err != nil {
		return err
	}
	stride := d.img.Stride()
	for r := range rows {
		y := fy + interlacedRow(r, fh, ff&0x40 != 0)
		if y < f.Y || y >= f.Y+f.H {
			continue
		}
		for i, c := range idx[r*fw : r*fw+fw] {
			x := fx + i
			if x < f.X || x >= f.X+f.W || int(c) == f.trans {
				continue
			}
			put(d.pix[y*stride+4*x:], pal[c])
		}
	}
	return nil
}
