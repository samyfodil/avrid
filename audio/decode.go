package audio

import (
	"bytes"
	"encoding/binary"
	"math"
)

// Decode decodes the audio file data, as decodeAudioData does in a
// context of the given sample rate: its channels, resampled to rate as
// Blink's AudioBus::CreateBySampleRateConverting does if the file's rate
// is another. It reports false for a file it cannot decode. It decodes
// WAV (PCM of 8, 16, 24 and 32 bits, 32-bit float, A-law and μ-law) and
// FLAC, each sample becoming the float Chrome's FFmpeg decoders and
// media::AudioBus give it.
func Decode(data []byte, rate float32) (*Buffer, bool) {
	var (
		chans [][]float32
		src   int
		ok    bool
	)
	switch {
	case bytes.HasPrefix(data, []byte("RIFF")):
		chans, src, ok = decodeWAV(data)
	default:
		chans, src, ok = decodeFLAC(data)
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
	if channels < 1 {
		return nil, 0, false
	}
	var (
		size int
		conv func([]byte) float32
	)
	switch {
	case tag == 1 && bits == 8:
		size, conv = 1, func(b []byte) float32 { return u8Float(b[0]) }
	case tag == 1 && bits == 16:
		size, conv = 2, func(b []byte) float32 { return s16Float(int16(binary.LittleEndian.Uint16(b))) }
	case tag == 1 && bits == 24:
		size, conv = 3, func(b []byte) float32 {
			return s32Float(int32(uint32(b[0])<<8 | uint32(b[1])<<16 | uint32(b[2])<<24))
		}
	case tag == 1 && bits == 32:
		size, conv = 4, func(b []byte) float32 { return s32Float(int32(binary.LittleEndian.Uint32(b))) }
	case tag == 3 && bits == 32:
		size, conv = 4, func(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }
	case tag == 6 && bits == 8:
		size, conv = 1, func(b []byte) float32 { return s16Float(int16(alaw(b[0]))) }
	case tag == 7 && bits == 8:
		size, conv = 1, func(b []byte) float32 { return s16Float(int16(ulaw(b[0]))) }
	default:
		return nil, 0, false
	}
	frames := len(d) / (size * channels)
	out := make([][]float32, channels)
	for c := range out {
		out[c] = make([]float32, frames)
	}
	for i := range frames {
		for c := range channels {
			o := (i*channels + c) * size
			out[c][i] = conv(d[o : o+size])
		}
	}
	return out, rate, true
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
