package media

import "encoding/binary"

// flacInfo reads a FLAC STREAMINFO block: its sample rate, channels, bits
// per sample and total samples, 0 if unknown.
func flacInfo(b []byte) (rate, channels, bits int, total int64, ok bool) {
	if len(b) < 18 {
		return 0, 0, 0, 0, false
	}
	v := binary.BigEndian.Uint64(b[10:])
	rate = int(v >> 44)
	channels = int(v>>41&7) + 1
	bits = int(v>>36&31) + 1
	total = int64(v & (1<<36 - 1))
	return rate, channels, bits, total, rate > 0
}

// openFLAC demuxes a native FLAC file, whose duration is STREAMINFO's
// total samples, as flac_read_header has it. Its frames are not split:
// the stream after the metadata is one frame.
func openFLAC(b []byte) (*File, error) {
	start := id3v2End(b)
	if len(b) < start+8 || string(b[start:start+4]) != "fLaC" {
		return nil, ErrFormat
	}
	p := start + 4
	var info []byte
	for {
		if p+4 > len(b) {
			return nil, ErrFormat
		}
		last, typ := b[p]&0x80 != 0, b[p]&0x7F
		n := int(b[p+1])<<16 | int(b[p+2])<<8 | int(b[p+3])
		p += 4
		if p+n > len(b) {
			return nil, ErrFormat
		}
		if typ == 0 {
			info = b[p : p+n]
		}
		p += n
		if last {
			break
		}
	}
	rate, channels, bits, total, ok := flacInfo(info)
	if !ok {
		return nil, ErrFormat
	}
	f := &File{Container: "flac", Tracks: []Track{{Number: 1, Kind: Audio, Codec: FLAC, Default: true, Rate: rate, Channels: channels, Bits: bits, Private: info}}}
	dur := NoTime
	if total > 0 {
		dur = rescale(total, int64(rate))
	}
	if p < len(b) {
		f.Frames = []Frame{{PTS: 0, DTS: 0, Dur: max(dur, 0), Key: true, Data: b[p:]}}
	}
	f.finish(dur, 0)
	return f, nil
}
