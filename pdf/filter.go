package pdf

import (
	"bytes"
	"compress/flate"
	"errors"
	"io"
	"sync"
)

var (
	errBudget = errors.New("pdf: the file decodes to more than its limit")
	errFilter = errors.New("pdf: unsupported filter")
)

// filters are stream s's filters and their parameters, in order.
func (d *Document) filters(dict Dict) ([]Name, []Dict) {
	var names []Name
	var parms []Dict
	switch f := d.resolve(dict["Filter"]).(type) {
	case Name:
		names = []Name{f}
	case Array:
		for _, o := range f {
			if n, ok := d.resolve(o).(Name); ok {
				names = append(names, n)
			}
		}
	}
	switch p := d.resolve(dict["DecodeParms"]).(type) {
	case Dict:
		parms = []Dict{p}
	case Array:
		for _, o := range p {
			q, _ := d.resolve(o).(Dict)
			parms = append(parms, q)
		}
	}
	for len(parms) < len(names) {
		parms = append(parms, nil)
	}
	return names, parms
}

// imageFilter reports whether filter f encodes an image only an image
// decoder reads, so stream data stops there.
func imageFilter(f Name) bool {
	switch f {
	case "DCTDecode", "DCT", "JPXDecode", "CCITTFaxDecode", "CCF", "JBIG2Decode":
		return true
	}
	return false
}

// decode is stream s's data with its filters undone, up to an image
// filter, which it leaves for the image to decode, as decodeImage does.
func (d *Document) decode(s *Stream) ([]byte, error) {
	b, _, _, err := d.decodeTo(s)
	return b, err
}

// decodeTo is decode, with the image filter left and its parameters.
func (d *Document) decodeTo(s *Stream) (b []byte, img Name, imgParms Dict, err error) {
	defer func() {
		if err == errBudget {
			d.overBudget++
		}
	}()
	b = s.Raw
	if d.crypt != nil && s.ref.Num != 0 {
		b = d.crypt.stream(s, b)
	}
	names, parms := d.filters(s.Dict)
	if len(names) > 8 {
		return nil, "", nil, errFilter
	}
	for i, f := range names {
		if imageFilter(f) {
			return b, f, parms[i], nil
		}
		room := d.lim.Decoded - d.used
		if room <= 0 {
			return nil, "", nil, errBudget
		}
		var err error
		switch f {
		case "FlateDecode", "Fl":
			b, err = inflateData(b, room)
			if err == nil {
				b, err = predict(b, parms[i], d)
			}
		case "LZWDecode", "LZW":
			early := 1
			if v, ok := num(d.resolve(parms[i]["EarlyChange"])); ok {
				early = int(v)
			}
			b, err = lzw(b, early != 0, room)
			if err == nil {
				b, err = predict(b, parms[i], d)
			}
		case "ASCII85Decode", "A85":
			b = ascii85(b)
		case "ASCIIHexDecode", "AHx":
			l := lexer{b: b}
			b = l.hex()
		case "RunLengthDecode", "RL":
			b, err = runLength(b, room)
		case "Crypt":
		default:
			return nil, "", nil, errFilter
		}
		if err != nil {
			return nil, "", nil, err
		}
		d.used += len(b)
	}
	return b, "", nil, nil
}

// inflateData inflates zlib or raw deflate data, keeping what came before
// an error, as PDFium's FlateUncompress keeps a truncated stream's output,
// and failing past limit bytes. The zlib checksum is not checked: what
// it covers is kept either way.
func inflateData(b []byte, limit int) ([]byte, error) {
	var out bytes.Buffer
	out.Grow(min(4*len(b), limit) + bytes.MinRead)
	src := b
	if len(b) >= 2 && b[0]&0x0f == 8 && b[0]>>4 <= 7 && (uint(b[0])<<8|uint(b[1]))%31 == 0 && b[1]&0x20 == 0 {
		src = b[2:]
	}
	err := inflateTo(&out, src, limit)
	if err == errBudget {
		return nil, err
	}
	if err != nil && out.Len() == 0 && len(b) > 2 && len(src) == len(b) {
		// A stream with a broken zlib header may still be raw deflate.
		out.Reset()
		if inflateTo(&out, b[2:], limit) == errBudget {
			return nil, errBudget
		}
	}
	return out.Bytes(), nil
}

var inflaters sync.Pool

// inflateTo inflates raw deflate data b onto out, up to limit bytes.
func inflateTo(out *bytes.Buffer, b []byte, limit int) error {
	br := bytes.NewReader(b)
	fr, _ := inflaters.Get().(io.ReadCloser)
	if fr == nil {
		fr = flate.NewReader(br)
	} else {
		fr.(flate.Resetter).Reset(br, nil)
	}
	defer inflaters.Put(fr)
	n, err := out.ReadFrom(io.LimitReader(fr, int64(limit)+1))
	if n > int64(limit) {
		return errBudget
	}
	return err
}

// predict undoes the PNG or TIFF predictor parms names (§7.4.4.4).
func predict(b []byte, parms Dict, d *Document) ([]byte, error) {
	if parms == nil {
		return b, nil
	}
	p, _ := num(d.resolve(parms["Predictor"]))
	if p <= 1 {
		return b, nil
	}
	colors, bpc, cols := 1.0, 8.0, 1.0
	if v, ok := num(d.resolve(parms["Colors"])); ok {
		colors = v
	}
	if v, ok := num(d.resolve(parms["BitsPerComponent"])); ok {
		bpc = v
	}
	if v, ok := num(d.resolve(parms["Columns"])); ok {
		cols = v
	}
	if colors < 1 || colors > 32 || bpc < 1 || bpc > 16 || cols < 1 || cols > 1<<20 {
		return b, nil
	}
	bpp := max(1, int(colors*bpc+7)/8)
	row := (int(colors*bpc*cols) + 7) / 8
	if p == 2 {
		// TIFF predictor 2, for 8-bit components.
		if bpc != 8 {
			return b, nil
		}
		for i := 0; i+row <= len(b); i += row {
			for j := bpp; j < row; j++ {
				b[i+j] += b[i+j-bpp]
			}
		}
		return b, nil
	}
	// PNG predictors: each row starts with its filter type.
	out := make([]byte, 0, len(b)/(row+1)*row)
	prev := make([]byte, row)
	for i := 0; i < len(b); i += row + 1 {
		ft := b[i]
		cur := b[i+1 : min(i+1+row, len(b))]
		line := make([]byte, row)
		copy(line, cur)
		for j := range line {
			var a, c byte
			if j >= bpp {
				a, c = line[j-bpp], prev[j-bpp]
			}
			up := prev[j]
			switch ft {
			case 1:
				line[j] += a
			case 2:
				line[j] += up
			case 3:
				line[j] += byte((int(a) + int(up)) / 2)
			case 4:
				line[j] += paeth(a, up, c)
			}
		}
		out = append(out, line[:len(cur)]...)
		prev = line
	}
	return out, nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	}
	return c
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// ascii85 decodes ASCII base-85 data up to its "~>" (§7.4.3).
func ascii85(b []byte) []byte {
	out := make([]byte, 0, len(b)*4/5)
	var v uint32
	n := 0
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == '~':
			i = len(b)
			continue
		case c == 'z' && n == 0:
			out = append(out, 0, 0, 0, 0)
			continue
		case c < '!' || c > 'u':
			continue
		}
		v = v*85 + uint32(c-'!')
		if n++; n == 5 {
			out = append(out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
			v, n = 0, 0
		}
	}
	if n > 1 {
		for k := n; k < 5; k++ {
			v = v*85 + 84
		}
		for k := 0; k < n-1; k++ {
			out = append(out, byte(v>>(24-8*k)))
		}
	}
	return out
}

// runLength decodes run-length data (§7.4.5).
func runLength(b []byte, limit int) ([]byte, error) {
	var out []byte
	for i := 0; i < len(b); {
		n := int(b[i])
		i++
		switch {
		case n == 128:
			return out, nil
		case n < 128:
			end := min(i+n+1, len(b))
			out = append(out, b[i:end]...)
			i = end
		default:
			if i >= len(b) {
				return out, nil
			}
			for range 257 - n {
				out = append(out, b[i])
			}
			i++
		}
		if len(out) > limit {
			return nil, errBudget
		}
	}
	return out, nil
}

// lzw decodes LZW data (§7.4.4), its code width growing a code early if
// early is set.
func lzw(b []byte, early bool, limit int) ([]byte, error) {
	var out []byte
	type entry struct {
		prev  int
		c     byte
		first byte
		n     int
	}
	table := make([]entry, 4096)
	for i := range 256 {
		table[i] = entry{prev: -1, c: byte(i), first: byte(i), n: 1}
	}
	next, width, prev := 258, 9, -1
	var bits uint32
	nb := 0
	pos := 0
	buf := make([]byte, 4096)
	emit := func(code int) byte {
		e := table[code]
		n := e.n
		if n > len(buf) {
			n = len(buf)
		}
		for k, c := n-1, code; k >= 0 && c >= 0; k-- {
			buf[k] = table[c].c
			c = table[c].prev
		}
		out = append(out, buf[:n]...)
		return e.first
	}
	for {
		for nb < width && pos < len(b) {
			bits = bits<<8 | uint32(b[pos])
			pos++
			nb += 8
		}
		if nb < width {
			return out, nil
		}
		code := int(bits >> uint(nb-width) & (1<<width - 1))
		nb -= width
		switch {
		case code == 256:
			next, width, prev = 258, 9, -1
			continue
		case code == 257:
			return out, nil
		case code < next:
			first := emit(code)
			if prev >= 0 && next < 4096 {
				table[next] = entry{prev: prev, c: first, first: table[prev].first, n: table[prev].n + 1}
				next++
			}
		case code == next && prev >= 0:
			first := table[prev].first
			if next < 4096 {
				table[next] = entry{prev: prev, c: first, first: first, n: table[prev].n + 1}
				next++
			}
			emit(code)
		default:
			return out, nil
		}
		prev = code
		e := 0
		if early {
			e = 1
		}
		if next+e >= 1<<width && width < 12 {
			width++
		}
		if len(out) > limit {
			return nil, errBudget
		}
	}
}
