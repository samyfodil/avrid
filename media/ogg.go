package media

import "encoding/binary"

// oggStream is a logical bitstream of an Ogg file as it is read.
type oggStream struct {
	serial uint32
	track  int // index in the file's tracks, -1 if none
	// What a granule position counts: samples at rate, or VP8 frames at
	// num/den a second.
	rate     int64
	vp8      bool
	num, den int64
	// headers is how many header packets the codec starts with.
	headers int
	packet  []byte
	packets int
	last    int64 // the last page's granule position
}

// openOgg demuxes an Ogg file of Opus, Vorbis, FLAC or VP8, as FFmpeg's
// ogg demuxer does: each stream lasts from its start to its last page's
// granule position (ogg_get_length).
func openOgg(b []byte) (*File, error) {
	f := &File{Container: "ogg"}
	var streams []*oggStream
	find := func(serial uint32) *oggStream {
		for _, s := range streams {
			if s.serial == serial {
				return s
			}
		}
		return nil
	}
	for p := 0; p+27 <= len(b); {
		if string(b[p:p+4]) != "OggS" || b[p+4] != 0 {
			break
		}
		typ := b[p+5]
		granule := int64(binary.LittleEndian.Uint64(b[p+6:]))
		serial := binary.LittleEndian.Uint32(b[p+14:])
		nseg := int(b[p+26])
		if p+27+nseg > len(b) {
			break
		}
		lacing := b[p+27 : p+27+nseg]
		body := p + 27 + nseg
		size := 0
		for _, l := range lacing {
			size += int(l)
		}
		if body+size > len(b) {
			break
		}
		s := find(serial)
		if s == nil {
			if typ&2 == 0 && len(streams) > 0 {
				p = body + size
				continue
			}
			s = &oggStream{serial: serial, track: -1, last: -1}
			streams = append(streams, s)
		}
		if typ&1 == 0 {
			s.packet = s.packet[:0]
		}
		q := body
		for _, l := range lacing {
			s.packet = append(s.packet, b[q:q+int(l)]...)
			q += int(l)
			if l < 255 {
				oggPacket(f, s, s.packet)
				s.packet = s.packet[:0]
			}
		}
		if granule != -1 && s.track >= 0 {
			s.last = granule
		}
		p = body + size
	}
	var streamsEnd Time
	// A stream lasts from its start to its last page's granule position.
	// FFmpeg takes the start from the first data page, less the packets
	// on it, which encoders start at 0.
	for _, s := range streams {
		if s.track >= 0 && s.last > 0 {
			streamsEnd = max(streamsEnd, s.time(s.last))
		}
	}
	if len(f.Tracks) == 0 {
		return nil, ErrFormat
	}
	dur := NoTime
	if streamsEnd > 0 {
		dur = streamsEnd
	}
	f.finish(dur, 0)
	f.Start = 0
	return f, nil
}

// time is granule position g as a time in the stream.
func (s *oggStream) time(g int64) Time {
	if s.vp8 {
		invisible := int64(0)
		if g>>30&3 == 0 {
			invisible = 1
		}
		return rescale((g>>32-invisible)*s.den, s.num)
	}
	return rescale(g, s.rate)
}

// oggPacket takes packet d of stream s: its codec's identification
// header, which makes its track, or a data packet, a frame of it.
func oggPacket(f *File, s *oggStream, d []byte) {
	s.packets++
	if s.packets == 1 {
		t := Track{Number: int(s.serial), Default: true}
		switch {
		case len(d) >= 19 && string(d[:8]) == "OpusHead":
			t.Kind, t.Codec, t.Channels, t.Rate = Audio, Opus, int(d[9]), int(binary.LittleEndian.Uint32(d[12:]))
			s.rate, s.headers = 48000, 2
			t.Delay = rescale(int64(binary.LittleEndian.Uint16(d[10:])), 48000)
		case len(d) >= 30 && string(d[:7]) == "\x01vorbis":
			t.Kind, t.Codec, t.Channels, t.Rate = Audio, Vorbis, int(d[11]), int(binary.LittleEndian.Uint32(d[12:]))
			s.rate, s.headers = int64(t.Rate), 3
		case len(d) >= 51 && string(d[:5]) == "\x7FFLAC" && string(d[9:13]) == "fLaC":
			rate, ch, bits, _, ok := flacInfo(d[17:])
			if !ok {
				return
			}
			t.Kind, t.Codec, t.Channels, t.Rate, t.Bits = Audio, FLAC, ch, rate, bits
			s.rate, s.headers = int64(rate), 1+int(binary.BigEndian.Uint16(d[7:]))
		case len(d) >= 26 && string(d[:5]) == "OVP80" && d[5] == 1:
			t.Kind, t.Codec = Video, VP8
			t.Width, t.Height = int(binary.BigEndian.Uint16(d[8:])), int(binary.BigEndian.Uint16(d[10:]))
			t.CodedW, t.CodedH = t.Width, t.Height
			s.vp8, s.headers = true, 2
			s.num, s.den = int64(binary.BigEndian.Uint32(d[18:])), int64(binary.BigEndian.Uint32(d[22:]))
			if s.num <= 0 || s.den <= 0 {
				return
			}
		case len(d) >= 7 && string(d[:7]) == "\x80theora":
			t.Kind, t.Codec = Video, Theora
			s.headers = 3
		default:
			return
		}
		if s.rate <= 0 && !s.vp8 && t.Codec != Theora {
			return
		}
		s.track = len(f.Tracks)
		f.Tracks = append(f.Tracks, t)
		return
	}
	if s.track < 0 || s.packets <= s.headers {
		return
	}
	f.Frames = append(f.Frames, Frame{Track: s.track, PTS: NoTime, DTS: NoTime, Data: append([]byte(nil), d...)})
}
