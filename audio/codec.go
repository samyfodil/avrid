package audio

import (
	"errors"

	"github.com/samyfodil/avrid/media"
)

// PacketDecoder decodes the packets of an audio track in order, as the
// FFmpeg decoder Chrome has for its codec does.
type PacketDecoder interface {
	// Decode decodes packet pkt into the samples it completes, one slice
	// per channel, which the decoder owns and keeps until it is called
	// again; none for a packet that completes none.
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

// NewPacketDecoder makes the decoder of audio track t, from its codec,
// configuration, rate and channels, as avcodec_open2 opens the decoder
// FFmpeg finds for the stream.
func NewPacketDecoder(t *media.Track) (PacketDecoder, DecoderConfig, error) {
	switch t.Codec {
	default:
		return nil, DecoderConfig{}, ErrCodec
	}
}
