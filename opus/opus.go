// Package opus decodes Opus (RFC 6716, with RFC 8251's updates) as
// Chrome 143 does: with libopus 1.5's float build, as FFmpeg's libopus
// wrapper opens it from an OpusHead. Its output matches libopus's on
// x86-64 sample for sample, the float rounding included.
package opus

import "encoding/binary"

// vorbisOrder is FFmpeg's ff_vorbis_channel_layout_offsets: the Vorbis
// channel each of FFmpeg's channels is, for 3 to 8 channels.
var vorbisOrder = [8][8]uint8{
	{0},
	{0, 1},
	{0, 2, 1},
	{0, 1, 2, 3},
	{0, 2, 1, 3, 4},
	{0, 2, 1, 5, 3, 4},
	{0, 2, 1, 6, 5, 3, 4},
	{0, 2, 1, 7, 5, 6, 3, 4},
}

// Decoder is libopus's multistream decoder, configured as FFmpeg's
// libopus_decode_init configures it.
type Decoder struct {
	channels int
	preSkip  int
	coupled  int
	mapping  []uint8
	streams  []streamDecoder
	buf      [2 * maxFrame]float32
	out16    [][]int16
	outF     [][]float32
}

// NewDecoder opens a decoder for the stream an OpusHead describes, as
// libopus_decode_init does: channels, from a track's own count, serves
// only when head is shorter than 10 bytes. head may be empty.
func NewDecoder(head []byte, channels int) (*Decoder, error) {
	if len(head) >= 10 {
		channels = int(head[9])
	} else if channels != 1 {
		channels = 2
	}
	if channels <= 0 {
		channels = 2
	}
	d := &Decoder{channels: channels}
	family := 0
	if len(head) >= 19 {
		d.preSkip = int(binary.LittleEndian.Uint16(head[10:]))
		family = int(head[18])
	}
	gain := 0
	if len(head) >= 19 {
		gain = int(int16(binary.LittleEndian.Uint16(head[16:])))
	}
	nstreams, coupled := 1, 0
	mapping := []uint8{0, 1}
	if len(head) >= 21+channels {
		nstreams, coupled = int(head[19]), int(head[20])
		mapping = head[21 : 21+channels]
	} else {
		if channels > 2 || family != 0 {
			return nil, ErrBadArg
		}
		if channels > 1 {
			coupled = 1
		}
	}
	m := make([]uint8, channels)
	copy(m, mapping)
	if channels > 2 && channels <= 8 {
		for c := range channels {
			m[c] = mapping[vorbisOrder[channels-1][c]]
		}
	}
	if channels > 255 || coupled > nstreams || nstreams < 1 || coupled < 0 || nstreams > 255-coupled {
		return nil, ErrBadArg
	}
	for _, v := range m {
		if int(v) >= nstreams+coupled && v != 255 {
			return nil, ErrBadArg
		}
	}
	d.coupled, d.mapping = coupled, m
	d.streams = make([]streamDecoder, nstreams)
	for s := range d.streams {
		c := 1
		if s < coupled {
			c = 2
		}
		d.streams[s].init(c)
		d.streams[s].decodeGain = gain
		d.streams[s].celt.disableInv = false
	}
	d.out16 = make([][]int16, channels)
	d.outF = make([][]float32, channels)
	for c := range channels {
		d.out16[c] = make([]int16, maxFrame)
		d.outF[c] = make([]float32, maxFrame)
	}
	return d, nil
}

// OpusHead makes the OpusHead of an MP4 dOps box's payload, as FFmpeg's
// mov_read_dops does.
func OpusHead(dops []byte) ([]byte, error) {
	if len(dops) < 11 || dops[0] != 0 {
		return nil, ErrBadArg
	}
	h := make([]byte, len(dops)+8)
	copy(h, "OpusHead")
	h[8] = 1
	copy(h[9:], dops[1:])
	binary.LittleEndian.PutUint16(h[10:], binary.BigEndian.Uint16(h[10:]))
	binary.LittleEndian.PutUint32(h[12:], binary.BigEndian.Uint32(h[12:]))
	binary.LittleEndian.PutUint16(h[16:], binary.BigEndian.Uint16(h[16:]))
	return h, nil
}

// Channels is how many channels the decoder gives.
func (d *Decoder) Channels() int { return d.channels }

// PreSkip is the OpusHead's pre-skip, the samples FFmpeg drops first.
func (d *Decoder) PreSkip() int { return d.preSkip }

// DisablePhaseInversion is OPUS_SET_PHASE_INVERSION_DISABLED, which
// FFmpeg sets from its apply_phase_inv option, and Chrome's
// FFmpegAudioDecoder clears for a mono output.
func (d *Decoder) DisablePhaseInversion(disabled bool) {
	for s := range d.streams {
		d.streams[s].celt.disableInv = disabled
	}
}

// Reset is OPUS_RESET_STATE.
func (d *Decoder) Reset() {
	for s := range d.streams {
		d.streams[s].reset()
	}
}

// Decode16 decodes pkt as opus_multistream_decode does into 120 ms of
// room: soft-clipped and rounded to 16 bits. The planes, one per
// channel, are the decoder's until the next call.
func (d *Decoder) Decode16(pkt []byte) ([][]int16, error) {
	n, err := d.decode(pkt, true)
	if err != nil {
		return nil, err
	}
	for c := range d.out16 {
		d.out16[c] = d.out16[c][:n]
	}
	return d.out16, nil
}

// DecodeFloat decodes pkt as opus_multistream_decode_float does.
func (d *Decoder) DecodeFloat(pkt []byte) ([][]float32, error) {
	n, err := d.decode(pkt, false)
	if err != nil {
		return nil, err
	}
	for c := range d.outF {
		d.outF[c] = d.outF[c][:n]
	}
	return d.outF, nil
}

// decode is opus_multistream_decode_native.
func (d *Decoder) decode(pkt []byte, short bool) (int, error) {
	frameSize := maxFrame
	plc := len(pkt) == 0
	ns := len(d.streams)
	if !plc && len(pkt) < 2*ns-1 {
		return 0, ErrInvalidPacket
	}
	if !plc {
		n, err := d.validate(pkt)
		if err != nil {
			return 0, err
		}
		if n > frameSize {
			return 0, ErrBufferTooSmall
		}
	}
	data := pkt
	for s := range d.streams {
		if !plc && len(data) <= 0 {
			return 0, ErrInternal
		}
		st := &d.streams[s]
		n, used, err := st.decodeNative(data, d.buf[:], frameSize, s != ns-1, short)
		if err != nil {
			return 0, err
		}
		if !plc {
			data = data[used:]
		}
		if n <= 0 {
			return 0, nil
		}
		frameSize = n
		if s < d.coupled {
			for c, m := range d.mapping {
				if int(m) == 2*s {
					d.copyOut(c, 0, 2, n, short)
				}
			}
			for c, m := range d.mapping {
				if int(m) == 2*s+1 {
					d.copyOut(c, 1, 2, n, short)
				}
			}
		} else {
			for c, m := range d.mapping {
				if int(m) == s+d.coupled {
					d.copyOut(c, 0, 1, n, short)
				}
			}
		}
	}
	for c, m := range d.mapping {
		if m == 255 {
			if short {
				clear(d.out16[c][:frameSize])
			} else {
				clear(d.outF[c][:frameSize])
			}
		}
	}
	return frameSize, nil
}

func (d *Decoder) copyOut(c, off, stride, n int, short bool) {
	if short {
		o := d.out16[c][:n]
		for i := range o {
			o[i] = float2int16(d.buf[i*stride+off])
		}
		return
	}
	o := d.outF[c][:n]
	for i := range o {
		o[i] = d.buf[i*stride+off]
	}
}

// float2int16 is FLOAT2INT16 with float2int as cvtss2si rounds: to
// nearest, ties to even.
func float2int16(x float32) int16 {
	x = float32(x * 32768)
	x = fmax(x, -32768)
	x = fmin(x, 32767)
	return int16(roundEven(x))
}

func roundEven(x float32) int32 {
	r := int32(x)
	f := x - float32(r)
	switch {
	case f > .5 || f == .5 && r&1 == 1:
		r++
	case f < -.5 || f == -.5 && r&1 == 1:
		r--
	}
	return r
}

// validate is opus_multistream_packet_validate.
func (d *Decoder) validate(data []byte) (int, error) {
	var p parsedPacket
	samples := 0
	ns := len(d.streams)
	for s := range ns {
		if len(data) <= 0 {
			return 0, ErrInvalidPacket
		}
		if err := parsePacket(data, s != ns-1, &p); err != nil {
			return 0, err
		}
		n, err := packetSamples(data[:p.end], 48000)
		if err != nil {
			return 0, err
		}
		if s != 0 && samples != n {
			return 0, ErrInvalidPacket
		}
		samples = n
		data = data[p.end:]
	}
	return samples, nil
}
