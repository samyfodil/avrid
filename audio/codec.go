package audio

import (
	"encoding/binary"
	"errors"

	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/opus"
)

// PacketDecoder decodes the packets of an audio track in order, as the
// FFmpeg decoder Chrome has for its codec does.
type PacketDecoder interface {
	// Decode decodes packet pkt into the samples it completes, one slice
	// per channel, which the decoder owns and keeps until it is called
	// again; none for a packet that completes none. With an error, it may
	// give those of the frames of pkt before the one that failed.
	Decode(pkt []byte) ([][]float32, error)
	// Reset forgets the stream, before a seek, as avcodec_flush_buffers
	// does.
	Reset()
}

// DecoderConfig is what a track's decoder has once open, as
// avcodec_open2 leaves it in the codec context.
type DecoderConfig struct {
	// Rate and Channels are those of the samples it gives.
	Rate, Channels int
	// Skip is how many samples it drops from the start of its output,
	// as a decoder sets AVCodecInternal.skip_samples when it opens:
	// Opus's pre-skip.
	Skip int
}

// ErrCodec is a track in a codec Chrome has no decoder for.
var ErrCodec = errors.New("audio: codec not decoded")

// ErrDecode is a packet the decoder failed on.
var ErrDecode = errors.New("audio: decode error")

// NewPacketDecoder makes the decoder of audio track t, from its codec,
// configuration, rate and channels, as avcodec_open2 opens the decoder
// FFmpeg finds for the stream.
func NewPacketDecoder(t *media.Track) (PacketDecoder, DecoderConfig, error) {
	switch t.Codec {
	case media.Opus:
		return newOpus(t)
	case media.MPEG4AAC, media.MPEG2AAC:
		return newAAC(t)
	case media.MP3:
		return newMP3Decoder(t.Rate), DecoderConfig{Rate: t.Rate, Channels: t.Channels}, nil
	case media.Vorbis:
		return newVorbis(t)
	case media.PCM:
		return newPCMPackets(t)
	case media.FLAC:
		return newFLACPackets(t)
	default:
		return nil, DecoderConfig{}, ErrCodec
	}
}

// opusDecoder is FFmpeg's libopus wrapper as Chrome's AudioFileReader
// opens it, asking for 16-bit samples, which it then converts as
// SignedInt16SampleTypeTraits does.
type opusDecoder struct {
	d   *opus.Decoder
	out [][]float32
}

// newOpus opens libopus_decode_init's decoder, from the OpusHead an Ogg
// or WebM track carries or the one mov_read_dops makes of MP4's dOps.
func newOpus(t *media.Track) (PacketDecoder, DecoderConfig, error) {
	head := t.Private
	if len(head) > 0 && head[0] == 0 {
		h, err := opus.OpusHead(head)
		if err != nil {
			return nil, DecoderConfig{}, err
		}
		head = h
	}
	d, err := opus.NewDecoder(head, t.Channels)
	if err != nil {
		return nil, DecoderConfig{}, err
	}
	o := &opusDecoder{d: d, out: make([][]float32, d.Channels())}
	return o, DecoderConfig{Rate: 48000, Channels: d.Channels(), Skip: d.PreSkip()}, nil
}

func (o *opusDecoder) Decode(pkt []byte) ([][]float32, error) {
	planes, err := o.d.Decode16(pkt)
	if err != nil {
		return nil, err
	}
	for c, p := range planes {
		out := o.out[c][:0]
		for _, v := range p {
			out = append(out, s16Float(v))
		}
		o.out[c] = out
	}
	return o.out, nil
}

func (o *opusDecoder) Reset() { o.d.Reset() }

// prober is a decoder whose configuration, as avformat_find_stream_info
// leaves the stream's parameters, depends on the track's first packets:
// probe reopens it with them.
type prober interface {
	probe(f *media.File, ti int) (DecoderConfig, error)
}

// pcmPackets decodes the packets of a WAV file's PCM track, whose
// Private is its fmt chunk, as FFmpeg's pcm decoders do.
type pcmPackets struct {
	size int
	conv func([]byte) float32
	out  [][]float32
}

func newPCMPackets(t *media.Track) (PacketDecoder, DecoderConfig, error) {
	f := t.Private
	if len(f) < 16 || t.Channels < 1 {
		return nil, DecoderConfig{}, ErrCodec
	}
	tag := int(binary.LittleEndian.Uint16(f))
	if tag == 0xfffe && len(f) >= 26 {
		tag = int(binary.LittleEndian.Uint16(f[24:]))
	}
	size, conv := pcmFormat(tag, int(binary.LittleEndian.Uint16(f[14:])))
	if conv == nil {
		return nil, DecoderConfig{}, ErrCodec
	}
	d := &pcmPackets{size: size, conv: conv, out: make([][]float32, t.Channels)}
	return d, DecoderConfig{Rate: t.Rate, Channels: t.Channels}, nil
}

func (d *pcmPackets) Decode(pkt []byte) ([][]float32, error) {
	return pcmInto(d.out, pkt, d.size, d.conv), nil
}

func (d *pcmPackets) Reset() {}
