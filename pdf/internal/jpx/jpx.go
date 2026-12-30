// Package jpx decodes JPEG 2000 images (ITU-T T.800 | ISO/IEC 15444-1):
// JP2 files and raw codestreams, into one array of samples per component.
package jpx

import (
	"encoding/binary"
	"errors"
	"fmt"
)

var (
	errFormat = errors.New("jpx: invalid data")
	errLimit  = errors.New("jpx: image too large")
)

// ColorSpace is what a JP2 file's colour specification box says, as
// OpenJPEG names it (opj_jp2_decode).
type ColorSpace int8

const (
	Unspecified ColorSpace = iota // a raw codestream
	Unknown                       // an ICC profile, or an enumerated space not listed
	SRGB
	Gray
	SYCC
	EYCC
	CMYK
)

// Component is one decoded component: W×H samples in rows, each subsampled
// DX×DY on the reference grid.
type Component struct {
	W, H   int
	DX, DY int
	Prec   int
	Signed bool
	// Alpha is the channel's cdef type: 0 colour, 1 opacity, 2
	// premultiplied opacity.
	Alpha int
	Data  []int32
}

// Image is a decoded image.
type Image struct {
	Space ColorSpace
	ICC   []byte
	Comps []Component
}

// Options bound and place a decode.
type Options struct {
	// MaxSamples bounds the samples of all components together, and so
	// the work.
	MaxSamples int
	// Alloc returns n zeroed int32s; component samples and the tile
	// buffers come from it. Nil allocates on the Go heap.
	Alloc func(n int) []int32
	// IgnorePalette leaves a palette image's indices as they are, without
	// its palette, component mapping or channel definitions, as OpenJPEG's
	// OPJ_DPARAMETERS_IGNORE_PCLR_CMAP_CDEF_FLAG does.
	IgnorePalette bool
	// Reduce drops that many of the highest resolutions, as OpenJPEG's
	// cp_reduce: each halves the components' sizes.
	Reduce int
}

var jp2Sig = []byte{0, 0, 0, 0x0c, 'j', 'P', ' ', ' ', 0x0d, 0x0a, 0x87, 0x0a}

// Decode decodes a JP2 file or a raw codestream.
func Decode(data []byte, opt Options) (img *Image, err error) {
	defer func() {
		if r := recover(); r != nil {
			img, err = nil, fmt.Errorf("jpx: %v", r)
		}
	}()
	return decode(data, opt)
}

func decode(data []byte, opt Options) (img *Image, err error) {
	if opt.Alloc == nil {
		opt.Alloc = func(n int) []int32 { return make([]int32, n) }
	}
	if opt.Reduce < 0 || opt.Reduce > maxLevels {
		return nil, errFormat
	}
	if opt.MaxSamples <= 0 {
		opt.MaxSamples = 1 << 26
	}
	var box jp2Boxes
	cs := data
	jp2 := len(data) >= len(jp2Sig) && string(data[:len(jp2Sig)]) == string(jp2Sig)
	if jp2 {
		if err := box.parse(data); err != nil {
			return nil, err
		}
		cs = box.codestream
	}
	d := &decoder{opt: opt}
	comps, err := d.decode(cs)
	if err != nil {
		return nil, err
	}
	img = &Image{Comps: comps}
	if !jp2 {
		return img, nil
	}
	img.Space = box.space
	img.ICC = box.icc
	if opt.IgnorePalette {
		return img, nil
	}
	if box.pclr != nil {
		if box.cmap == nil {
			box.pclr = nil
		} else if err := box.applyPalette(img, opt); err != nil {
			return nil, err
		}
	}
	if box.cdef != nil {
		if err := box.applyCdef(img); err != nil {
			return nil, err
		}
	}
	return img, nil
}

type palette struct {
	entries int
	cols    int
	prec    []uint8
	signed  []bool
	values  []int32 // entries × cols
}

type cmapEntry struct {
	cmp  uint16
	mtyp uint8
	pcol uint8
}

type cdefEntry struct{ cn, typ, asoc uint16 }

type jp2Boxes struct {
	codestream []byte
	haveColr   bool
	space      ColorSpace
	icc        []byte
	pclr       *palette
	cmap       []cmapEntry
	cdef       []cdefEntry
}

// box reads the box at data[pos:]: its type, contents and the offset of
// the next (T.800 Annex I.4).
func box(data []byte, pos int) (typ string, body []byte, next int, err error) {
	if len(data)-pos < 8 {
		return "", nil, 0, errFormat
	}
	l := uint64(binary.BigEndian.Uint32(data[pos:]))
	typ = string(data[pos+4 : pos+8])
	hdr := uint64(8)
	switch l {
	case 0:
		l = uint64(len(data) - pos)
	case 1:
		if len(data)-pos < 16 {
			return "", nil, 0, errFormat
		}
		l = binary.BigEndian.Uint64(data[pos+8:])
		hdr = 16
	}
	if l < hdr || l > uint64(len(data)-pos) {
		return "", nil, 0, errFormat
	}
	return typ, data[pos+int(hdr) : pos+int(l)], pos + int(l), nil
}

func (b *jp2Boxes) parse(data []byte) error {
	for pos := 0; pos < len(data); {
		typ, body, next, err := box(data, pos)
		if err != nil {
			if b.codestream != nil {
				break
			}
			return err
		}
		switch typ {
		case "jp2h":
			if err := b.parseHeader(body); err != nil {
				return err
			}
		case "jp2c":
			if b.codestream == nil {
				b.codestream = body
			}
		}
		pos = next
	}
	if b.codestream == nil {
		return errFormat
	}
	return nil
}

func (b *jp2Boxes) parseHeader(data []byte) error {
	for pos := 0; pos < len(data); {
		typ, body, next, err := box(data, pos)
		if err != nil {
			return err
		}
		pos = next
		switch typ {
		case "colr":
			// Only the first colour specification counts (opj_jp2_read_colr).
			if b.haveColr || len(body) < 3 {
				continue
			}
			b.haveColr = true
			b.space = Unknown
			switch body[0] {
			case 1:
				if len(body) < 7 {
					return errFormat
				}
				switch binary.BigEndian.Uint32(body[3:]) {
				case 16:
					b.space = SRGB
				case 17:
					b.space = Gray
				case 18:
					b.space = SYCC
				case 24:
					b.space = EYCC
				case 12:
					b.space = CMYK
				}
			case 2:
				b.icc = body[3:]
			}
		case "pclr":
			if b.pclr != nil {
				continue
			}
			p, err := parsePclr(body)
			if err != nil {
				return err
			}
			b.pclr = p
		case "cmap":
			if b.cmap != nil || len(body)%4 != 0 {
				continue
			}
			for i := 0; i+4 <= len(body); i += 4 {
				b.cmap = append(b.cmap, cmapEntry{binary.BigEndian.Uint16(body[i:]), body[i+2], body[i+3]})
			}
		case "cdef":
			if b.cdef != nil || len(body) < 2 {
				continue
			}
			n := int(binary.BigEndian.Uint16(body))
			if n == 0 || len(body) < 2+6*n {
				return errFormat
			}
			for i := range n {
				o := 2 + 6*i
				b.cdef = append(b.cdef, cdefEntry{binary.BigEndian.Uint16(body[o:]), binary.BigEndian.Uint16(body[o+2:]), binary.BigEndian.Uint16(body[o+4:])})
			}
		}
	}
	return nil
}

// parsePclr reads a palette box (T.800 I.5.3.4).
func parsePclr(body []byte) (*palette, error) {
	if len(body) < 3 {
		return nil, errFormat
	}
	p := &palette{entries: int(binary.BigEndian.Uint16(body)), cols: int(body[2])}
	if p.entries < 1 || p.entries > 1024 || p.cols < 1 || len(body) < 3+p.cols {
		return nil, errFormat
	}
	size := 0
	for i := range p.cols {
		b := body[3+i]
		prec := b&0x7f + 1
		if prec > 32 {
			return nil, errFormat
		}
		p.prec = append(p.prec, prec)
		p.signed = append(p.signed, b&0x80 != 0)
		size += (int(prec) + 7) / 8
	}
	pos := 3 + p.cols
	if len(body)-pos < size*p.entries {
		return nil, errFormat
	}
	p.values = make([]int32, p.entries*p.cols)
	for e := range p.entries {
		for c := range p.cols {
			n := (int(p.prec[c]) + 7) / 8
			var v uint32
			for range n {
				v = v<<8 | uint32(body[pos])
				pos++
			}
			p.values[e*p.cols+c] = int32(v)
		}
	}
	return p, nil
}

// applyPalette replaces the components by those the component mapping
// box names, looking indices up in the palette (opj_jp2_apply_pclr).
func (b *jp2Boxes) applyPalette(img *Image, opt Options) error {
	p := b.pclr
	n := len(b.cmap)
	for _, m := range b.cmap {
		if int(m.cmp) >= len(img.Comps) || m.mtyp > 1 || m.mtyp == 1 && int(m.pcol) >= p.cols || m.mtyp == 1 && int(m.pcol) >= n {
			return errFormat
		}
	}
	out := make([]Component, n)
	total := 0
	for i, m := range b.cmap {
		src := img.Comps[m.cmp]
		k := i
		if m.mtyp == 1 {
			k = int(m.pcol)
		}
		total += src.W * src.H
		if total > opt.MaxSamples {
			return errLimit
		}
		dst := src
		if m.mtyp == 1 {
			dst.Prec = int(p.prec[m.pcol])
			dst.Signed = p.signed[m.pcol]
			dst.Data = opt.Alloc(src.W * src.H)
			top := int32(p.entries - 1)
			for j, v := range src.Data {
				v = max(0, min(v, top))
				dst.Data[j] = p.values[int(v)*p.cols+int(m.pcol)]
			}
		}
		out[k] = dst
	}
	for i := range out {
		if out[i].Data == nil {
			return errFormat
		}
	}
	img.Comps = out
	return nil
}

// applyCdef checks the channel definitions and puts each colour channel at
// the place of the colour it is associated with (opj_jp2_check_color,
// opj_jp2_apply_cdef).
func (b *jp2Boxes) applyCdef(img *Image) error {
	n := len(img.Comps)
	info := append([]cdefEntry(nil), b.cdef...)
	for _, e := range info {
		if int(e.cn) >= n || e.asoc != 65535 && e.asoc > 0 && int(e.asoc)-1 >= n {
			return errFormat
		}
	}
	for c := range n {
		found := false
		for _, e := range info {
			if int(e.cn) == c {
				found = true
				break
			}
		}
		if !found {
			return errFormat
		}
	}
	for i, e := range info {
		cn := int(e.cn)
		if e.asoc == 0 || e.asoc == 65535 {
			img.Comps[cn].Alpha = int(e.typ)
			continue
		}
		acn := int(e.asoc) - 1
		if cn != acn && e.typ == 0 {
			img.Comps[cn], img.Comps[acn] = img.Comps[acn], img.Comps[cn]
			for j := i + 1; j < len(info); j++ {
				switch int(info[j].cn) {
				case cn:
					info[j].cn = uint16(acn)
				case acn:
					info[j].cn = uint16(cn)
				}
			}
		}
		img.Comps[cn].Alpha = int(e.typ)
	}
	return nil
}
