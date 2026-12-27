package aac

import "errors"

// Audio object types (ISO/IEC 14496-3 Table 1.17).
const (
	aotMain   = 1
	aotLC     = 2
	aotSSR    = 3
	aotLTP    = 4
	aotSBR    = 5
	aotERLC   = 17
	aotERLTP  = 19
	aotERBSAC = 22
	aotERLD   = 23
	aotERELD  = 39
	aotPS     = 29
	aotUSAC   = 42
)

var (
	errInvalid     = errors.New("aac: invalid data")
	errUnsupported = errors.New("aac: unsupported stream")
)

var sampleRates = [16]int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// configChannels is ff_mpeg4audio_channels: the channels of each
// channelConfiguration.
var configChannels = [15]int{0, 1, 2, 3, 4, 5, 6, 8, 0, 0, 0, 7, 8, 24, 8}

// m4aConfig is MPEG4AudioConfig: an AudioSpecificConfig, or what ADTS
// headers and the stream have told of it. sbr and ps are -1 while unknown.
type m4aConfig struct {
	objectType       int
	samplingIndex    int
	sampleRate       int
	chanConfig       int
	channels         int
	sbr, ps          int
	extObjectType    int
	extSamplingIndex int
	extSampleRate    int
	frameLengthShort bool
}

func readObjectType(r *bitReader) int {
	t := int(r.bits(5))
	if t == 31 {
		t = 32 + int(r.bits(6))
	}
	return t
}

func readSampleRate(r *bitReader) (rate, index int) {
	index = int(r.bits(4))
	if index == 15 {
		return int(r.bits(24)), index
	}
	return sampleRates[index], index
}

// parseM4A is ff_mpeg4audio_get_config_gb with sync extensions looked for:
// the bits read up to the object type's specific config.
func parseM4A(c *m4aConfig, r *bitReader) (int, error) {
	start := r.pos
	c.objectType = readObjectType(r)
	c.sampleRate, c.samplingIndex = readSampleRate(r)
	c.chanConfig = int(r.bits(4))
	if c.chanConfig >= len(configChannels) {
		return 0, errInvalid
	}
	c.channels = configChannels[c.chanConfig]
	c.sbr, c.ps = -1, -1
	if c.objectType == aotSBR || c.objectType == aotPS && !(r.show(3)&3 != 0 && r.show(9)&0x3f == 0) {
		if c.objectType == aotPS {
			c.ps = 1
		}
		c.extObjectType = aotSBR
		c.sbr = 1
		c.extSampleRate, c.extSamplingIndex = readSampleRate(r)
		c.objectType = readObjectType(r)
		if c.objectType == aotERBSAC {
			r.skip(4)
		}
	} else {
		c.extObjectType = 0
		c.extSampleRate = 0
	}
	specific := r.pos
	if c.objectType == 36 {
		return 0, errUnsupported
	}
	if c.extObjectType != aotSBR {
		for r.left() > 15 {
			if r.show(11) == 0x2b7 {
				r.skip(11)
				c.extObjectType = readObjectType(r)
				if c.extObjectType == aotSBR {
					c.sbr = int(r.bit())
					if c.sbr == 1 {
						c.extSampleRate, c.extSamplingIndex = readSampleRate(r)
						if c.extSampleRate == c.sampleRate {
							c.sbr = -1
						}
					}
				}
				if r.left() > 11 && r.bits(11) == 0x548 {
					c.ps = int(r.bit())
				}
				break
			}
			r.skip(1)
		}
	}
	if c.sbr == 0 {
		c.ps = 0
	}
	if c.ps == -1 && c.objectType != aotLC || c.channels&^1 != 0 {
		c.ps = 0
	}
	return specific - start, nil
}

// adtsHeader is AACADTSHeaderInfo.
type adtsHeader struct {
	objectType, chanConfig, samplingIndex, sampleRate int
	crcAbsent                                         bool
	frames, size                                      int
}

// parseADTS is ff_adts_header_parse.
func parseADTS(r *bitReader) (adtsHeader, bool) {
	var h adtsHeader
	if r.bits(12) != 0xfff {
		return h, false
	}
	r.skip(3)
	h.crcAbsent = r.flag()
	h.objectType = int(r.bits(2)) + 1
	h.samplingIndex = int(r.bits(4))
	h.sampleRate = sampleRates[h.samplingIndex]
	if h.sampleRate == 0 {
		return h, false
	}
	r.skip(1)
	h.chanConfig = int(r.bits(3))
	r.skip(4)
	h.size = int(r.bits(13))
	if h.size < 7 {
		return h, false
	}
	r.skip(11)
	h.frames = int(r.bits(2)) + 1
	return h, true
}

// decodePCE is decode_pce: the elements of a program_config_element into
// layout, and their number.
func decodePCE(layout *[maxTags][3]uint8, r *bitReader, alignRef int) (int, error) {
	r.skip(2)
	r.skip(4)
	front, side, back := int(r.bits(4)), int(r.bits(4)), int(r.bits(4))
	lfe, assoc, cc := int(r.bits(2)), int(r.bits(3)), int(r.bits(4))
	for k := 0; k < 2; k++ {
		if r.flag() {
			r.skip(4)
		}
	}
	if r.flag() {
		r.skip(3)
	}
	if r.left() < 5*(front+side+back+cc)+4*(lfe+assoc+cc) {
		return 0, errInvalid
	}
	tags := 0
	channelMap := func(pos, n int) {
		for ; n > 0; n-- {
			var t uint8
			switch pos {
			case chFront, chSide, chBack:
				t = uint8(r.bit())
			case chCC:
				r.skip(1)
				t = typeCCE
			case chLFE:
				t = typeLFE
			}
			layout[tags] = [3]uint8{t, uint8(r.bits(4)), uint8(pos)}
			tags++
		}
	}
	channelMap(chFront, front)
	channelMap(chSide, side)
	channelMap(chBack, back)
	channelMap(chLFE, lfe)
	r.skip(4 * assoc)
	channelMap(chCC, cc)
	if n := (alignRef - r.pos) & 7; n != 0 {
		r.skip(n)
	}
	comment := int(r.bits(8)) * 8
	if r.left() < comment {
		return 0, errInvalid
	}
	r.skip(comment)
	return tags, nil
}

// StreamConfig is what an AudioSpecificConfig tells FFmpeg's MP4 demuxer
// of a stream, as ff_mp4_read_dec_config_descr reads it with
// avpriv_mpeg4audio_get_config2: the SBR rate if the config signals SBR,
// else the core rate, and the channels its channelConfiguration gives, 0
// for one a PCE gives.
func StreamConfig(asc []byte) (rate, channels int, err error) {
	var c m4aConfig
	var r bitReader
	r.init(asc)
	if _, err := parseM4A(&c, &r); err != nil {
		return 0, 0, err
	}
	if c.extSampleRate != 0 {
		return c.extSampleRate, c.channels, nil
	}
	return c.sampleRate, c.channels, nil
}
