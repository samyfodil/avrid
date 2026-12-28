package media

import "encoding/binary"

// WAVE format tags FFmpeg's wav demuxer plays for Chrome.
const (
	wavPCM        = 1
	wavFloat      = 3
	wavALaw       = 6
	wavMuLaw      = 7
	wavExtensible = 0xFFFE
)

// wavPacket is how many bytes of samples wav_read_packet reads into a
// packet, MAX_SIZE, in whole sample frames.
const wavPacket = 4096

// openWAV demuxes a RIFF WAVE file: its fmt chunk's format and its data
// chunk's samples, in frames of as many whole sample frames as fit in
// wavPacket bytes, one at least. Its duration is its
// samples at its rate, to the microsecond, as FFmpeg rescales it.
func openWAV(b []byte) (*File, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, ErrFormat
	}
	var (
		fmtOK      bool
		fmtBody    []byte
		tag        uint16
		channels   int
		rate       int
		blockAlign int
		bits       int
		data       []byte
	)
	for p := 12; p+8 <= len(b); {
		id, size := string(b[p:p+4]), int64(binary.LittleEndian.Uint32(b[p+4:]))
		p += 8
		end := int64(p) + size
		if end > int64(len(b)) || size == 0xFFFFFFFF {
			end = int64(len(b))
		}
		body := b[p:end]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, ErrFormat
			}
			tag = binary.LittleEndian.Uint16(body)
			channels = int(binary.LittleEndian.Uint16(body[2:]))
			rate = int(binary.LittleEndian.Uint32(body[4:]))
			blockAlign = int(binary.LittleEndian.Uint16(body[12:]))
			bits = int(binary.LittleEndian.Uint16(body[14:]))
			if tag == wavExtensible && len(body) >= 26 {
				tag = binary.LittleEndian.Uint16(body[24:])
			}
			fmtOK, fmtBody = true, body
		case "data":
			data = body
		}
		if data != nil {
			break
		}
		p = int(end) + int(end&1)
	}
	switch {
	case !fmtOK || data == nil || channels <= 0 || rate <= 0 || blockAlign <= 0:
		return nil, ErrFormat
	case tag != wavPCM && tag != wavFloat && tag != wavALaw && tag != wavMuLaw:
		return nil, ErrFormat
	}
	f := &File{Container: "wav", Tracks: []Track{{Number: 1, Kind: Audio, Codec: PCM, Default: true, Lang: "und", Rate: rate, Channels: channels, Bits: bits, Private: fmtBody}}}
	at := func(n int64) Time { return Time((n*1e6 + int64(rate)/2) / int64(rate)) }
	samples := int64(len(data) / blockAlign)
	per := int64(max(wavPacket/blockAlign, 1))
	for n := int64(0); n < samples; n += per {
		k := min(per, samples-n)
		pts := at(n)
		f.Frames = append(f.Frames, Frame{PTS: pts, DTS: pts, Dur: at(n+k) - pts, Key: true, Data: data[n*int64(blockAlign) : (n+k)*int64(blockAlign)]})
	}
	f.finish(at(samples), 0)
	return f, nil
}
