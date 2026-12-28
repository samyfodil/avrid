package audio

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"

	"github.com/samyfodil/avrid/media"
)

// Decode decodes the audio file data, as decodeAudioData does in a
// context of the given sample rate: its channels, resampled to rate as
// Blink's AudioBus::CreateBySampleRateConverting does if the file's rate
// is another. It reports false for a file it cannot decode. It decodes
// WAV (PCM of 8, 16, 24 and 32 bits, 32-bit float, A-law and μ-law),
// FLAC, and the first audio track of the other files media.Open demuxes
// in a codec NewPacketDecoder decodes, each sample becoming the float
// Chrome's FFmpeg decoders and media::AudioBus give it.
func Decode(data []byte, rate float32) (*Buffer, bool) {
	var (
		chans [][]float32
		src   int
		ok    bool
	)
	switch {
	case bytes.HasPrefix(data, []byte("RIFF")):
		chans, src, ok = decodeWAV(data)
	case bytes.HasPrefix(skipID3(data), []byte("fLaC")):
		chans, src, ok = decodeFLAC(data)
	default:
		chans, src, ok = decodeCompressed(data)
	}
	if !ok || len(chans) == 0 || len(chans[0]) == 0 || !layoutSupported(len(chans)) || src < 3000 || src > 768000 {
		return nil, false
	}
	if len(chans)*len(chans[0]) > maxBufferSamples {
		return nil, false
	}
	b := &Buffer{Rate: float32(src), Data: chans}
	if b.Rate == rate {
		return b, true
	}
	ratio := float64(b.Rate) / float64(rate)
	n := int(float64(len(chans[0])) / ratio)
	if n < 1 || len(chans)*n > maxBufferSamples {
		return nil, false
	}
	out := &Buffer{Rate: rate, Data: make([][]float32, len(chans))}
	for i, c := range chans {
		out.Data[i] = make([]float32, n)
		newSincResampler(ratio).process(c, out.Data[i])
	}
	return out, true
}

// decodeCompressed decodes the first audio track of a file media.Open
// demuxes, as LegacyAudioFileReader::Read does: every packet of the track
// in turn, until one fails to decode or its samples change channels or
// rate, each frame's samples trimmed as FFmpeg's discard_samples trims
// them, and AAC frames shortened to their packets' durations as
// OnNewFrame shortens them. It gives the samples and their rate.
func decodeCompressed(data []byte) ([][]float32, int, bool) {
	f, err := media.Open(data)
	if err != nil {
		return nil, 0, false
	}
	ti := slices.IndexFunc(f.Tracks, func(t media.Track) bool { return t.Kind == media.Audio })
	// FLAC in Ogg, MP4 or Matroska crashes Chrome's renderer.
	if ti < 0 || f.Tracks[ti].Codec == media.FLAC {
		return nil, 0, false
	}
	dec, cfg, err := NewPacketDecoder(&f.Tracks[ti])
	if p, ok := dec.(prober); ok && err == nil {
		cfg, err = p.probe(f, ti)
	}
	if err != nil || cfg.Channels < 1 || cfg.Channels > maxChannels {
		return nil, 0, false
	}
	return decodeTrack(f, ti, dec, cfg)
}

// decodeTrack decodes track ti of f with dec, as decodeCompressed does.
func decodeTrack(f *media.File, ti int, dec PacketDecoder, cfg DecoderConfig) ([][]float32, int, bool) {
	out := make([][]float32, cfg.Channels)
	aac := f.Tracks[ti].Codec == media.MPEG4AAC || f.Tracks[ti].Codec == media.MPEG2AAC
	skip, total := cfg.Skip, 0
	failed := false
	for i := 0; i < len(f.Frames) && !failed; i++ {
		fr := &f.Frames[i]
		if fr.Track != ti || f.Container == "mp3" && !mpegFrame(fr.Data) {
			continue
		}
		planes, err := dec.Decode(fr.Data)
		// The frames of a packet decoded before one that fails reach
		// OnNewFrame, from avcodec_receive_frame, before the failure does.
		if failed = err != nil; failed && len(planes) == 0 {
			break
		}
		if d, ok := dec.(decoderSkipper); ok {
			if n, ok := d.decoderSkip(); ok {
				skip = n
			}
		}
		if len(planes) == 0 || len(planes[0]) == 0 {
			continue
		}
		// discard_samples trims the frame before OnNewFrame sees it.
		lo, hi := 0, len(planes[0])
		var pad uint32
		if fr.Trim {
			skip, pad = max(int(int32(fr.Skip)), 0), fr.Pad
		}
		if fr.Discard {
			skip = max(0, skip-hi)
			continue
		}
		if skip > 0 {
			if hi <= skip {
				skip -= hi
				continue
			}
			lo, skip = skip, 0
		}
		if pad > 0 && pad <= uint32(hi-lo) {
			if pad == uint32(hi-lo) {
				continue
			}
			hi -= int(pad)
		}
		if len(planes) != cfg.Channels || decodedRate(dec, cfg.Rate) != cfg.Rate {
			break
		}
		if aac {
			if hi = lo + aacFrames(fr, hi-lo, cfg.Rate); hi == lo {
				continue
			}
		}
		if total += hi - lo; total*cfg.Channels > maxBufferSamples {
			return nil, 0, false
		}
		for c, p := range planes {
			out[c] = append(out[c], p[lo:hi]...)
		}
	}
	return out, cfg.Rate, total > 0
}

// decoderSkipper is a decoder that may set how many samples to skip
// while it decodes a packet, as FFmpeg's aac decoder sets
// AVCodecInternal.skip_samples on a libfaac fill element: decoderSkip
// gives the count, and whether the last Decode set it.
type decoderSkipper interface{ decoderSkip() (int, bool) }

// aacFrames is how many of the n samples AAC frame fr decodes to
// LegacyAudioFileReader::OnNewFrame keeps: it shortens a frame whose
// packet's duration from time 0 on is positive and shorter than the
// samples'.
func aacFrames(fr *media.Frame, n, rate int) int {
	if fr.Dur == 0 || fr.PTS == media.NoTime {
		return n
	}
	pkt := fr.Dur - fr.Early
	// base::Seconds of a double truncates to microseconds.
	frame := media.Time(float64(n) / float64(rate) * 1e6)
	if pkt <= 0 || pkt >= frame {
		return n
	}
	return int(math.Floor(float64(n) * (float64(pkt) / float64(frame))))
}

// mpegFrame is whether MP3 packet p, past the zeros it starts with, starts
// with an MPEG audio frame header MPEG1AudioStreamParser::ParseHeader
// takes: AudioFileReader drops the packets of an MP3 file that do not.
func mpegFrame(p []byte) bool {
	p = bytes.TrimLeft(p, "\x00")
	if len(p) < 4 {
		return false
	}
	h := binary.BigEndian.Uint32(p)
	return h>>21 == 0x7ff && h>>19&3 != 1 && h>>17&3 != 0 && h>>12&15 != 0 && h>>12&15 != 15 && h>>10&3 != 3
}

// rater is a decoder whose samples' rate may change with a packet: rate
// is that of the samples it gave last.
type rater interface{ rate() int }

func decodedRate(d PacketDecoder, r int) int {
	if d, ok := d.(rater); ok {
		return d.rate()
	}
	return r
}

// maxBufferSamples is the most samples a decoded buffer may hold, as an
// AudioBuffer may.
const maxBufferSamples = 1 << 29

// layoutSupported is whether Chrome takes a file of n channels without a
// channel mask it knows, as GuessChannelLayout does.
func layoutSupported(n int) bool { return n >= 1 && n <= 8 || n == 10 }

// decodeWAV reads a RIFF WAVE file as FFmpeg's wav demuxer and PCM
// decoders do: its channels and sample rate.
func decodeWAV(data []byte) ([][]float32, int, bool) {
	if len(data) < 12 || string(data[8:12]) != "WAVE" {
		return nil, 0, false
	}
	var (
		tag, channels, bits int
		rate                int
		fmtSeen             bool
	)
	p := data[12:]
	for len(p) >= 8 {
		id, size := string(p[:4]), int64(binary.LittleEndian.Uint32(p[4:8]))
		p = p[8:]
		switch id {
		case "fmt ":
			if size < 14 || int64(len(p)) < size {
				return nil, 0, false
			}
			f := p[:size]
			tag = int(binary.LittleEndian.Uint16(f))
			channels = int(binary.LittleEndian.Uint16(f[2:]))
			rate = int(binary.LittleEndian.Uint32(f[4:]))
			bits = 8
			if size >= 16 {
				bits = int(binary.LittleEndian.Uint16(f[14:]))
			}
			if tag == 0xfffe && size >= 40 && binary.LittleEndian.Uint16(f[16:]) >= 22 {
				guid := f[24:40]
				if !bytes.Equal(guid[2:], []byte{0, 0, 0, 0, 0x10, 0, 0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}) {
					return nil, 0, false
				}
				tag = int(binary.LittleEndian.Uint16(guid))
			}
			fmtSeen = true
		case "data":
			if !fmtSeen {
				return nil, 0, false
			}
			if size > int64(len(p)) {
				size = int64(len(p))
			}
			return decodePCM(p[:size], tag, channels, bits, rate)
		}
		if size > int64(len(p)) {
			break
		}
		p = p[size:]
		if size&1 == 1 && len(p) > 0 {
			p = p[1:]
		}
	}
	return nil, 0, false
}

// decodePCM converts the samples of a WAV file's data to floats, as
// FFmpeg's PCM decoders give them and AudioBus::FromInterleaved converts
// them.
func decodePCM(d []byte, tag, channels, bits, rate int) ([][]float32, int, bool) {
	size, conv := pcmFormat(tag, bits)
	if channels < 1 || conv == nil {
		return nil, 0, false
	}
	return pcmInto(make([][]float32, channels), d, size, conv), rate, true
}

// pcmFormat is the size of a sample of WAV format tag of bits bits and
// how it converts to a float; a nil func for a format Chrome does not
// decode.
func pcmFormat(tag, bits int) (int, func([]byte) float32) {
	switch {
	case tag == 1 && bits == 8:
		return 1, func(b []byte) float32 { return u8Float(b[0]) }
	case tag == 1 && bits == 16:
		return 2, func(b []byte) float32 { return s16Float(int16(binary.LittleEndian.Uint16(b))) }
	case tag == 1 && bits == 24:
		return 3, func(b []byte) float32 {
			return s32Float(int32(uint32(b[0])<<8 | uint32(b[1])<<16 | uint32(b[2])<<24))
		}
	case tag == 1 && bits == 32:
		return 4, func(b []byte) float32 { return s32Float(int32(binary.LittleEndian.Uint32(b))) }
	case tag == 3 && bits == 32:
		return 4, func(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }
	case tag == 6 && bits == 8:
		return 1, func(b []byte) float32 { return s16Float(int16(alaw(b[0]))) }
	case tag == 7 && bits == 8:
		return 1, func(b []byte) float32 { return s16Float(int16(ulaw(b[0]))) }
	}
	return 0, nil
}

// pcmInto converts the interleaved samples of d into out's planes,
// reusing their arrays.
func pcmInto(out [][]float32, d []byte, size int, conv func([]byte) float32) [][]float32 {
	channels := len(out)
	frames := len(d) / (size * channels)
	for c := range out {
		out[c] = slices.Grow(out[c][:0], frames)[:frames]
	}
	for i := range frames {
		for c := range channels {
			o := (i*channels + c) * size
			out[c][i] = conv(d[o : o+size])
		}
	}
	return out
}

// u8Float, s16Float and s32Float are media::FixedSampleTypeTraits'
// ToFloat: the offset from the zero point times the float inverse of the
// range on its side of it.
func u8Float(v uint8) float32 {
	o := float32(int(v) - 128)
	if o < 0 {
		return o * (1 / float32(128))
	}
	return o * (1 / float32(127))
}

func s16Float(v int16) float32 {
	o := float32(v)
	if o < 0 {
		return o * (1 / float32(32768))
	}
	return o * (1 / float32(32767))
}

func s32Float(v int32) float32 {
	o := float32(v)
	if o < 0 {
		return o * (1 / float32(2147483648))
	}
	return o * (1 / float32(2147483647))
}

// alaw and ulaw are FFmpeg's alaw2linear and ulaw2linear.
func alaw(a byte) int {
	a ^= 0x55
	t := int(a & 0x0f)
	seg := int(a&0x70) >> 4
	if seg != 0 {
		t = (t + t + 1 + 32) << (seg + 2)
	} else {
		t = (t + t + 1) << 3
	}
	if a&0x80 != 0 {
		return t
	}
	return -t
}

func ulaw(u byte) int {
	u = ^u
	t := (int(u&0x0f) << 3) + 0x84
	t <<= int(u&0x70) >> 4
	if u&0x80 != 0 {
		return 0x84 - t
	}
	return t - 0x84
}
