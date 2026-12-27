// Package vorbis decodes Vorbis I audio as Chrome 143 does: with the
// float decoder of its FFmpeg (libavcodec/vorbisdec.c), whose inverse
// MDCT runs av_tx's AVX2 and FMA3 codelets on the x86-64 machines Chrome
// is checked on. Every sample comes out with the bits Chrome gives there,
// on any CPU.
package vorbis

import (
	"encoding/binary"
	"errors"
)

// Decoder decodes the packets of one Vorbis stream in order.
type Decoder struct {
	// rate and channels are the codec context's, which only a valid
	// identification header changes.
	rate, channels int

	ch     int
	srate  uint32
	bs     [2]int
	win    [2][]float32
	books  []book
	floors []floor
	// residues, mappings and modes are nil until a setup header is read;
	// res and saved until an identification header is.
	residues []residue
	mappings []mapping
	modes    []mode
	prev     int  // the last block's flag, -1 before the first
	first    bool // whether a first frame was decoded and skipped
	res      []float32
	saved    []float32
	mdct     [2]*imdct
	planes   [][]float32 // the frame's, in FFmpeg's channel order
	chans    [][]float32 // planes by Vorbis channel
	view     [][]float32 // what Decode gives
}

var (
	errHeaders = errors.New("vorbis: invalid headers")
	errPacket  = errors.New("vorbis: invalid packet")
)

// NewDecoder opens a decoder on the three headers in private, laced as
// avpriv_split_xiph_headers takes them, as vorbis_decode_init does.
func NewDecoder(private []byte) (d *Decoder, err error) {
	defer func() {
		if recover() != nil {
			d, err = nil, errHeaders
		}
	}()
	return newDecoder(private)
}

func newDecoder(private []byte) (*Decoder, error) {
	h, ok := splitHeaders(private)
	if !ok {
		return nil, errHeaders
	}
	d := &Decoder{}
	r := newReader(h[0].mem, h[0].size)
	if r.bits(8) != 1 || !d.parseID(&r) {
		return nil, errHeaders
	}
	r = newReader(h[2].mem, h[2].size)
	if r.bits(8) != 5 || !d.parseSetup(&r) {
		return nil, errHeaders
	}
	d.rate, d.channels = int(int32(d.srate)), d.ch
	return d, nil
}

type header struct {
	mem  []byte
	size int
}

// splitHeaders is avpriv_split_xiph_headers with a first header of 30
// bytes: each header with the bytes after it, which a read past its end
// sees.
func splitHeaders(p []byte) ([3]header, bool) {
	var h [3]header
	if len(p) >= 6 && binary.BigEndian.Uint16(p) == 30 {
		total, at := 6, 0
		for i := range h {
			if at+2 > len(p) {
				return h, false
			}
			n := int(binary.BigEndian.Uint16(p[at:]))
			at += 2
			if total > len(p)-n {
				return h, false
			}
			h[i] = header{p[at:], n * 8}
			at += n
			total += n
		}
		return h, true
	}
	if len(p) < 3 || p[0] != 2 {
		return h, false
	}
	// Past its end, FFmpeg reads the zeros of the extradata padding.
	byteAt := func(i int) int {
		if i < len(p) {
			return int(p[i])
		}
		return 0
	}
	total, at := 3, 1
	var n [2]int
	for i := range n {
		for total < len(p) && byteAt(at) == 0xff {
			n[i] += 0xff
			total += 0xff + 1
			at++
		}
		n[i] += byteAt(at)
		total += byteAt(at)
		at++
		if total > len(p) {
			return h, false
		}
	}
	h[0] = header{p[at:], n[0] * 8}
	h[1] = header{p[at+n[0]:], n[1] * 8}
	h[2] = header{p[at+n[0]+n[1]:], (len(p) - total) * 8}
	return h, true
}

// Rate is the stream's sample rate.
func (d *Decoder) Rate() int { return d.rate }

// Channels is the stream's channel count.
func (d *Decoder) Channels() int { return d.channels }

// Decode decodes packet pkt as vorbis_decode_frame does, with what
// decode.c's discard_samples drops removed: the samples it completes,
// one slice per channel in FFmpeg's order, which the decoder owns until
// its next call. It gives none for a header, for the first audio packet
// after opening or Reset, whose samples the decoder skips, and for an
// error.
func (d *Decoder) Decode(pkt []byte) (planes [][]float32, err error) {
	defer func() {
		if recover() != nil {
			planes, err = nil, errPacket
		}
	}()
	return d.decode(pkt)
}

func (d *Decoder) decode(pkt []byte) ([][]float32, error) {
	if len(pkt) == 0 {
		// avcodec_send_packet takes no empty packet.
		return nil, errPacket
	}
	if len(pkt) > 7 {
		switch {
		case pkt[0] == 1:
			r := newReader(pkt[1:], (len(pkt)-1)*8)
			d.free()
			if !d.parseID(&r) {
				d.free()
				return nil, errHeaders
			}
			d.rate, d.channels = int(int32(d.srate)), d.ch
			return nil, nil
		case pkt[0] == 3:
			return nil, nil
		case pkt[0] == 5 && d.res != nil && d.modes == nil:
			r := newReader(pkt[1:], (len(pkt)-1)*8)
			if !d.parseSetup(&r) {
				d.free()
				return nil, errHeaders
			}
			return nil, nil
		}
	}
	if d.res == nil || d.modes == nil {
		return nil, errHeaders
	}
	r := newReader(pkt, len(pkt)*8)
	n, ok := d.audio(&r)
	if !ok {
		return nil, errPacket
	}
	if !d.first {
		d.first = true
		return nil, nil
	}
	for i, p := range d.planes {
		d.view[i] = p[:n]
	}
	return d.view, nil
}

// Reset forgets the stream's past, before a seek, as vorbis_decode_flush
// does.
func (d *Decoder) Reset() {
	clear(d.saved)
	d.prev = -1
	d.first = false
}

// free is vorbis_free: what the headers set up goes, until they come
// again.
func (d *Decoder) free() {
	d.res, d.saved = nil, nil
	d.books, d.floors, d.residues, d.mappings, d.modes = nil, nil, nil, nil, nil
	d.mdct = [2]*imdct{}
}
