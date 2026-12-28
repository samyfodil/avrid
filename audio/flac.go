package audio

import (
	"bytes"

	"github.com/samyfodil/avrid/media"
)

// decodeFLAC decodes a FLAC stream as FFmpeg's flac decoder gives it to
// Chrome: samples shifted up to 16 bits, or to 32 for more than 16, then
// converted to floats as media::AudioBus does.
func decodeFLAC(data []byte) ([][]float32, int, bool) {
	data = skipID3(data)
	if !bytes.HasPrefix(data, []byte("fLaC")) {
		return nil, 0, false
	}
	p := data[4:]
	var (
		rate, channels, bps int
		info                bool
	)
	for {
		if len(p) < 4 {
			return nil, 0, false
		}
		last, typ, size := p[0]&0x80 != 0, p[0]&0x7f, int(p[1])<<16|int(p[2])<<8|int(p[3])
		p = p[4:]
		if len(p) < size {
			return nil, 0, false
		}
		if typ == 0 && size >= 18 {
			s := p[10:18]
			rate = int(s[0])<<12 | int(s[1])<<4 | int(s[2])>>4
			channels = int(s[2]>>1&7) + 1
			bps = int(s[2]&1)<<4 | int(s[3]>>4) + 1
			info = true
		}
		p = p[size:]
		if last {
			break
		}
	}
	if !info || bps < 4 || bps > 32 {
		return nil, 0, false
	}
	d := flacDecoder{bps: bps, rate: rate, channels: channels}
	out, ok := d.frames(p, make([][]float32, channels), maxBufferSamples)
	return out, rate, ok
}

// frames appends to out the samples of the frames in p, as float32,
// failing past max samples in all.
func (d *flacDecoder) frames(p []byte, out [][]float32, max int) ([][]float32, bool) {
	shift := 16 - d.bps
	conv := func(v int64) float32 { return s16Float(int16(v << shift)) }
	if d.bps > 16 {
		shift = 32 - d.bps
		conv = func(v int64) float32 { return s32Float(int32(v << shift)) }
	}
	total := 0
	for len(p) > 0 {
		block, n, ok := d.frame(p)
		if !ok {
			// FFmpeg resyncs to the next frame header; what was decoded
			// stays.
			i := nextSync(p[1:])
			if i < 0 {
				break
			}
			p = p[1+i:]
			continue
		}
		if total += d.channels * len(block[0]); total > max {
			return nil, false
		}
		for c := range d.channels {
			for _, v := range block[c] {
				out[c] = append(out[c], conv(v))
			}
		}
		p = p[n:]
	}
	return out, true
}

// flacPackets decodes a FLAC track's packets, each frames whole, as
// FFmpeg's flac decoder does with the packets its parser makes.
type flacPackets struct {
	d   flacDecoder
	out [][]float32
}

func (f *flacPackets) Decode(pkt []byte) ([][]float32, error) {
	for c := range f.out {
		f.out[c] = f.out[c][:0]
	}
	out, ok := f.d.frames(pkt, f.out, maxBufferSamples)
	if !ok {
		return nil, ErrDecode
	}
	f.out = out
	return out, nil
}

func (f *flacPackets) Reset() {}

// newFLACPackets is the decoder of a FLAC track whose Private is its
// STREAMINFO.
func newFLACPackets(t *media.Track) (PacketDecoder, DecoderConfig, error) {
	s := flacStreamInfo(t.Private)
	if len(s) < 18 {
		return nil, DecoderConfig{}, ErrCodec
	}
	s = s[10:18]
	rate := int(s[0])<<12 | int(s[1])<<4 | int(s[2])>>4
	channels := int(s[2]>>1&7) + 1
	bps := int(s[2]&1)<<4 | int(s[3]>>4) + 1
	if rate == 0 || bps < 4 || bps > 32 {
		return nil, DecoderConfig{}, ErrCodec
	}
	f := &flacPackets{d: flacDecoder{bps: bps, rate: rate, channels: channels}, out: make([][]float32, channels)}
	return f, DecoderConfig{Rate: rate, Channels: channels}, nil
}

// flacStreamInfo is the STREAMINFO body in a FLAC track's Private, as
// ff_flac_is_extradata_valid finds it: the whole of it, or after "fLaC"
// and the block header, as Matroska carries it, or after the version and
// flags and the block header of MP4's dfLa.
func flacStreamInfo(p []byte) []byte {
	switch {
	case len(p) >= 42 && string(p[:4]) == "fLaC":
		return p[8:]
	case len(p) >= 42 && p[4]&0x7f == 0:
		return p[8:]
	}
	return p
}

func skipID3(d []byte) []byte {
	if len(d) >= 10 && string(d[:3]) == "ID3" {
		n := int(d[6]&0x7f)<<21 | int(d[7]&0x7f)<<14 | int(d[8]&0x7f)<<7 | int(d[9]&0x7f)
		if d[5]&0x10 != 0 {
			n += 10
		}
		if 10+n <= len(d) {
			return d[10+n:]
		}
	}
	return d
}

func nextSync(p []byte) int {
	for i := 0; i+1 < len(p); i++ {
		if p[i] == 0xff && p[i+1]&0xfe == 0xf8 {
			return i
		}
	}
	return -1
}

type flacDecoder struct {
	bps, rate, channels int
}

type bitReader struct {
	b   []byte
	pos int
	bad bool
}

func (r *bitReader) bit() uint64 { return r.bits(1) }

func (r *bitReader) bits(n int) uint64 {
	var v uint64
	for range n {
		i := r.pos >> 3
		if i >= len(r.b) {
			r.bad = true
			return 0
		}
		v = v<<1 | uint64(r.b[i]>>(7-r.pos&7)&1)
		r.pos++
	}
	return v
}

func (r *bitReader) signed(n int) int64 {
	if n == 0 {
		return 0
	}
	v := r.bits(n)
	return int64(v<<(64-n)) >> (64 - n)
}

func (r *bitReader) unary() int {
	n := 0
	for r.bit() == 0 {
		if r.bad {
			return 0
		}
		n++
	}
	return n
}

func (r *bitReader) align() { r.pos = (r.pos + 7) &^ 7 }

// utf8 reads the frame or sample number of a frame header.
func (r *bitReader) utf8() bool {
	b := r.bits(8)
	n := 0
	switch {
	case b&0x80 == 0:
	case b&0xe0 == 0xc0:
		n = 1
	case b&0xf0 == 0xe0:
		n = 2
	case b&0xf8 == 0xf0:
		n = 3
	case b&0xfc == 0xf8:
		n = 4
	case b&0xfe == 0xfc:
		n = 5
	case b == 0xfe:
		n = 6
	default:
		return false
	}
	for range n {
		if r.bits(8)&0xc0 != 0x80 {
			return false
		}
	}
	return !r.bad
}

// frame decodes the frame at the start of p: each channel's samples and
// the frame's size.
func (d *flacDecoder) frame(p []byte) ([][]int64, int, bool) {
	r := &bitReader{b: p}
	if r.bits(15) != 0x7ffc {
		return nil, 0, false
	}
	r.bit()
	bsCode, rateCode := int(r.bits(4)), int(r.bits(4))
	assign, bpsCode := int(r.bits(4)), int(r.bits(3))
	if r.bit() != 0 || !r.utf8() {
		return nil, 0, false
	}
	var size int
	switch {
	case bsCode == 0:
		return nil, 0, false
	case bsCode == 1:
		size = 192
	case bsCode <= 5:
		size = 576 << (bsCode - 2)
	case bsCode == 6:
		size = int(r.bits(8)) + 1
	case bsCode == 7:
		size = int(r.bits(16)) + 1
	default:
		size = 256 << (bsCode - 8)
	}
	switch rateCode {
	case 12:
		r.bits(8)
	case 13, 14:
		r.bits(16)
	case 15:
		return nil, 0, false
	}
	bps := d.bps
	switch bpsCode {
	case 0:
	case 1:
		bps = 8
	case 2:
		bps = 12
	case 4:
		bps = 16
	case 5:
		bps = 20
	case 6:
		bps = 24
	case 7:
		bps = 32
	default:
		return nil, 0, false
	}
	if bps != d.bps {
		return nil, 0, false
	}
	channels := assign + 1
	if assign > 7 {
		if assign > 10 {
			return nil, 0, false
		}
		channels = 2
	}
	if channels != d.channels {
		return nil, 0, false
	}
	r.bits(8)
	if r.bad {
		return nil, 0, false
	}
	out := make([][]int64, channels)
	for c := range channels {
		sbps := bps
		switch {
		case assign == 8 && c == 1, assign == 9 && c == 0, assign == 10 && c == 1:
			sbps++
		}
		s, ok := subframe(r, size, sbps)
		if !ok {
			return nil, 0, false
		}
		out[c] = s
	}
	switch assign {
	case 8:
		for i := range size {
			out[1][i] = out[0][i] - out[1][i]
		}
	case 9:
		for i := range size {
			out[0][i] += out[1][i]
		}
	case 10:
		for i := range size {
			mid, side := out[0][i], out[1][i]
			mid -= side >> 1
			out[0][i], out[1][i] = mid+side, mid
		}
	}
	r.align()
	r.bits(16)
	if r.bad {
		return nil, 0, false
	}
	return out, r.pos >> 3, true
}

func subframe(r *bitReader, size, bps int) ([]int64, bool) {
	if r.bit() != 0 {
		return nil, false
	}
	typ := int(r.bits(6))
	wasted := 0
	if r.bit() == 1 {
		wasted = r.unary() + 1
		if wasted >= bps {
			return nil, false
		}
		bps -= wasted
	}
	out := make([]int64, size)
	switch {
	case typ == 0:
		v := r.signed(bps)
		for i := range out {
			out[i] = v
		}
	case typ == 1:
		for i := range out {
			out[i] = r.signed(bps)
		}
	case typ >= 8 && typ <= 12:
		order := typ - 8
		if order > size {
			return nil, false
		}
		for i := range order {
			out[i] = r.signed(bps)
		}
		if !residual(r, out, order) {
			return nil, false
		}
		fixedPredict(out, order)
	case typ >= 32:
		order := typ - 31
		if order > size {
			return nil, false
		}
		for i := range order {
			out[i] = r.signed(bps)
		}
		prec := int(r.bits(4)) + 1
		if prec == 16 {
			return nil, false
		}
		shift := int(r.signed(5))
		if shift < 0 {
			return nil, false
		}
		coefs := make([]int64, order)
		for i := range coefs {
			coefs[i] = r.signed(prec)
		}
		if !residual(r, out, order) {
			return nil, false
		}
		for i := order; i < size; i++ {
			var sum int64
			for j, c := range coefs {
				sum += c * out[i-1-j]
			}
			out[i] += sum >> shift
		}
	default:
		return nil, false
	}
	if r.bad {
		return nil, false
	}
	if wasted > 0 {
		for i := range out {
			out[i] <<= wasted
		}
	}
	return out, true
}

func fixedPredict(s []int64, order int) {
	for i := order; i < len(s); i++ {
		switch order {
		case 1:
			s[i] += s[i-1]
		case 2:
			s[i] += 2*s[i-1] - s[i-2]
		case 3:
			s[i] += 3*s[i-1] - 3*s[i-2] + s[i-3]
		case 4:
			s[i] += 4*s[i-1] - 6*s[i-2] + 4*s[i-3] - s[i-4]
		}
	}
}

// residual reads the Rice-coded residual of a subframe into s after its
// warm-up samples.
func residual(r *bitReader, s []int64, order int) bool {
	method := r.bits(2)
	if method > 1 {
		return false
	}
	pbits, escape := 4, uint64(15)
	if method == 1 {
		pbits, escape = 5, 31
	}
	porder := int(r.bits(4))
	parts := 1 << porder
	if len(s)%parts != 0 || len(s)>>porder < order {
		return false
	}
	i := order
	for p := range parts {
		n := len(s) >> porder
		if p == 0 {
			n -= order
		}
		k := r.bits(pbits)
		if k == escape {
			b := int(r.bits(5))
			for range n {
				s[i] = r.signed(b)
				i++
			}
			continue
		}
		for range n {
			q := uint64(r.unary())
			v := q<<k | r.bits(int(k))
			s[i] = int64(v>>1) ^ -int64(v&1)
			i++
		}
		if r.bad {
			return false
		}
	}
	return true
}
