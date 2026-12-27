package audio

import (
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/vorbis"
)

// vorbisDecoder is FFmpeg's vorbis decoder, whose rate an identification
// header among the packets changes.
type vorbisDecoder struct{ *vorbis.Decoder }

func (d vorbisDecoder) rate() int { return d.Rate() }

// newVorbis opens the decoder of a Vorbis track on the headers its
// container gives, Ogg's packets or WebM's CodecPrivate, laced together.
func newVorbis(t *media.Track) (PacketDecoder, DecoderConfig, error) {
	d, err := vorbis.NewDecoder(t.Private)
	if err != nil {
		return nil, DecoderConfig{}, err
	}
	return vorbisDecoder{d}, DecoderConfig{Rate: d.Rate(), Channels: d.Channels()}, nil
}
