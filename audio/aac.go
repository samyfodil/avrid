package audio

import (
	"github.com/samyfodil/avrid/aac"
	"github.com/samyfodil/avrid/media"
)

// aacDecoder is Chrome's FFmpeg aac decoder for an AAC track.
type aacDecoder struct {
	*aac.Decoder
	asc []byte
}

// newAAC opens the decoder of AAC track t with the rate and channels
// FFmpeg's demuxers give the stream: those the MP4 demuxer reads from the
// AudioSpecificConfig, and none for ADTS, whose parser leaves them unset.
func newAAC(t *media.Track) (PacketDecoder, DecoderConfig, error) {
	rate, channels := 0, 0
	if len(t.Private) > 0 {
		var err error
		if rate, channels, err = aac.StreamConfig(t.Private); err != nil {
			return nil, DecoderConfig{}, err
		}
	}
	d, err := aac.New(t.Private, rate, channels)
	if err != nil {
		return nil, DecoderConfig{}, err
	}
	return &aacDecoder{d, t.Private}, DecoderConfig{Rate: rate, Channels: d.Channels()}, nil
}

// probe reopens the decoder as LegacyAudioFileReader opens it: with the
// rate and channels avformat_find_stream_info leaves in the stream once
// it has decoded the first packet, and more packets until those are
// known, which implicit SBR and PS change. A layout Chrome has no
// ChannelLayout for, more than 8 channels in no known order, fails.
func (d *aacDecoder) probe(f *media.File, ti int) (DecoderConfig, error) {
	read := 0
	for i := range f.Frames {
		fr := &f.Frames[i]
		if fr.Track != ti {
			continue
		}
		_, err := d.Decoder.Decode(fr.Data)
		read += len(fr.Data)
		if err == nil || d.Rate() > 0 && d.Channels() > 0 || read >= 5000000 {
			break
		}
	}
	rate, channels := d.Rate(), d.Channels()
	nd, err := aac.New(d.asc, rate, channels)
	if err != nil {
		return DecoderConfig{}, err
	}
	d.Decoder = nd
	if d.Channels() < 1 || d.Channels() > 8 {
		return DecoderConfig{}, ErrCodec
	}
	return DecoderConfig{Rate: rate, Channels: d.Channels()}, nil
}

func (d *aacDecoder) rate() int { return d.Rate() }

func (d *aacDecoder) decoderSkip() (int, bool) { return d.Skip() }
