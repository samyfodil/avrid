package media

import (
	"bytes"
	"encoding/binary"
)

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
	// vorbis is the Vorbis header packets, as they come.
	vorbis [][]byte
	// The Opus pre-skip, and the timestamps oggparseopus.c keeps to trim
	// the last packet: the pts ogg_calc_pts leaves (none if !ptsSet) and
	// the running dts.
	preSkip   int64
	pts       int64
	ptsSet    bool
	dts       int64
	startTrim uint32
}

// oggPage is the page a packet ends on: its flags and granule position,
// and the lacing and data of the packets after it.
type oggPage struct {
	flags   byte
	granule int64
	lacing  []byte
	rest    []byte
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
	// A packet the codec's parser rejects ends the stream of packets,
	// as av_read_frame then fails.
	dead := false
	for p := 0; p+27 <= len(b); {
		// ogg_read_page looks for the next capture pattern and drops a
		// page whose CRC or version is wrong.
		if string(b[p:p+4]) != "OggS" {
			i := bytes.Index(b[p+1:], []byte("OggS"))
			if i < 0 {
				break
			}
			p += 1 + i
			continue
		}
		if p+27 > len(b) {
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
		if oggCRC(b[p:body+size]) != binary.LittleEndian.Uint32(b[p+22:]) || b[p+4] != 0 {
			p += 4
			continue
		}
		s := find(serial)
		if s == nil {
			if typ&2 == 0 && len(streams) > 0 {
				p = body + size
				continue
			}
			s = &oggStream{serial: serial, track: -1, last: -1, ptsSet: true}
			streams = append(streams, s)
		}
		q := body
		first := 0
		if typ&1 == 0 {
			s.packet = s.packet[:0]
		} else if len(s.packet) == 0 {
			// The rest of a packet whose start was not read.
			for first < len(lacing) {
				q += int(lacing[first])
				first++
				if lacing[first-1] < 255 {
					break
				}
			}
		}
		for i := first; i < len(lacing); i++ {
			l := lacing[i]
			s.packet = append(s.packet, b[q:q+int(l)]...)
			q += int(l)
			if l < 255 {
				if !dead {
					dead = !oggPacket(f, s, s.packet, &oggPage{flags: typ, granule: granule, lacing: lacing[i+1:], rest: b[q : body+size]})
				}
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

// oggPacket takes packet d of stream s, which ends on page pg: its
// codec's identification header, which makes its track, another header,
// or a data packet, a frame of it. It reports false where FFmpeg's ogg
// demuxer fails on the packet.
func oggPacket(f *File, s *oggStream, d []byte, pg *oggPage) bool {
	s.packets++
	if s.packets == 1 {
		t := Track{Number: int(s.serial), Default: true}
		switch {
		case len(d) >= 19 && string(d[:8]) == "OpusHead":
			t.Kind, t.Codec, t.Channels, t.Rate = Audio, Opus, int(d[9]), int(binary.LittleEndian.Uint32(d[12:]))
			s.rate, s.headers = 48000, 2
			s.preSkip = int64(binary.LittleEndian.Uint16(d[10:]))
			s.startTrim = uint32(s.preSkip)
			t.Delay = rescale(s.preSkip, 48000)
			t.Private = append([]byte(nil), d...)
		case len(d) >= 30 && string(d[:7]) == "\x01vorbis":
			t.Kind, t.Codec, t.Channels, t.Rate = Audio, Vorbis, int(d[11]), int(binary.LittleEndian.Uint32(d[12:]))
			s.rate, s.headers = int64(t.Rate), 3
			s.vorbis = append(s.vorbis, append([]byte(nil), d...))
		case len(d) >= 51 && string(d[:5]) == "\x7FFLAC" && string(d[9:13]) == "fLaC":
			rate, ch, bits, _, ok := flacInfo(d[17:])
			if !ok {
				return true
			}
			t.Kind, t.Codec, t.Channels, t.Rate, t.Bits = Audio, FLAC, ch, rate, bits
			t.Private = append([]byte(nil), d[17:51]...)
			s.rate, s.headers = int64(rate), 1+int(binary.BigEndian.Uint16(d[7:]))
		case len(d) >= 26 && string(d[:5]) == "OVP80" && d[5] == 1:
			t.Kind, t.Codec = Video, VP8
			t.Width, t.Height = int(binary.BigEndian.Uint16(d[8:])), int(binary.BigEndian.Uint16(d[10:]))
			t.CodedW, t.CodedH = t.Width, t.Height
			s.vp8, s.headers = true, 2
			s.num, s.den = int64(binary.BigEndian.Uint32(d[18:])), int64(binary.BigEndian.Uint32(d[22:]))
			if s.num <= 0 || s.den <= 0 {
				return true
			}
		case len(d) >= 7 && string(d[:7]) == "\x80theora":
			t.Kind, t.Codec = Video, Theora
			s.headers = 3
		default:
			return true
		}
		if s.rate <= 0 && !s.vp8 && t.Codec != Theora {
			return true
		}
		s.track = len(f.Tracks)
		f.Tracks = append(f.Tracks, t)
		return true
	}
	if s.track < 0 {
		return true
	}
	t := &f.Tracks[s.track]
	if s.packets <= s.headers {
		if t.Codec == Vorbis {
			s.vorbisHeader(t, d)
		}
		return true
	}
	fr := Frame{Track: s.track, PTS: NoTime, DTS: NoTime}
	if t.Codec == Opus {
		ok, drop := s.opusPacket(d, pg, &fr)
		if !ok || drop {
			return ok
		}
	}
	fr.Data = append([]byte(nil), d...)
	f.Frames = append(f.Frames, fr)
	return true
}

// vorbisHeader takes Vorbis header packet d: the comment header, then
// the setup header, which with the others makes the track's
// configuration, laced as FFmpeg's fixup_vorbis_headers laces them.
func (s *oggStream) vorbisHeader(t *Track, d []byte) {
	if len(s.vorbis) == 0 || len(d) == 0 || int(d[0]) != 2*len(s.vorbis)+1 {
		return
	}
	s.vorbis = append(s.vorbis, append([]byte(nil), d...))
	if len(s.vorbis) < 3 {
		return
	}
	p := []byte{2}
	for _, h := range s.vorbis[:2] {
		n := len(h)
		for ; n >= 255; n -= 255 {
			p = append(p, 255)
		}
		p = append(p, byte(n))
	}
	for _, h := range s.vorbis {
		p = append(p, h...)
	}
	t.Private = p
}

// opusPacket times Opus data packet d as oggparseopus.c's opus_packet
// does, to set fr's trims: the pre-skip on the first packet, and what
// the last page's granule position cuts from the last. It reports false
// where opus_packet fails, and drop for a header it skips.
func (s *oggStream) opusPacket(d []byte, pg *oggPage, fr *Frame) (ok, drop bool) {
	const eos = 4
	if len(d) == 0 || uint64(pg.granule) > 1<<62 {
		return false, false
	}
	if len(d) > 8 && (string(d[:8]) == "OpusHead" || string(d[:8]) == "OpusTags") {
		return true, true
	}
	var end uint32
	n, valid := oggOpusDuration(d)
	switch {
	case (!s.ptsSet || s.pts == 0) && pg.flags&eos == 0 && !valid:
		// A packet whose length opus_duration cannot read is passed
		// on, marked corrupt, without its timestamps.
	default:
		if (!s.ptsSet || s.pts == 0) && pg.flags&eos == 0 {
			// The first page starts where its granule position less its
			// packets' durations puts it.
			dur, b, e := n, 0, 0
			for _, l := range pg.lacing {
				e += int(l)
				if l < 255 && e != b {
					if m, ok := oggOpusDuration(pg.rest[b:e]); ok && m > 0 {
						dur += m
					}
					b = e
				}
			}
			s.pts, s.ptsSet = pg.granule-dur, true
		}
		if !valid {
			return false, false
		}
		if s.ptsSet {
			s.pts -= s.preSkip
			s.dts = s.pts
		}
		s.dts += n
		if pg.flags&eos != 0 {
			if skip := min(s.dts-pg.granule+s.preSkip, n); skip > 0 {
				end = uint32(skip)
			}
		}
	}
	// ogg_calc_pts: the page's granule position times the packet after
	// its last.
	s.ptsSet = false
	pageEnd := true
	for _, l := range pg.lacing {
		if l < 255 {
			pageEnd = false
			break
		}
	}
	if pageEnd && pg.granule != -1 {
		s.pts, s.ptsSet = pg.granule, true
	}
	if s.startTrim != 0 || end != 0 {
		fr.Trim, fr.Skip, fr.Pad = true, s.startTrim, end
		s.startTrim = 0
	}
	return true, false
}

// oggOpusDuration is how many 48 kHz samples Opus packet d holds, from its
// TOC byte, as oggparseopus.c's opus_duration reads it.
func oggOpusDuration(d []byte) (int64, bool) {
	toc := int(d[0])
	config, count := toc>>3, toc&3
	var size int
	switch {
	case config < 12:
		size = max(480, 960*(config&3))
	case config < 16:
		size = 480 << (config & 1)
	default:
		size = 120 << (config & 3)
	}
	frames := 1
	switch count {
	case 3:
		if len(d) < 2 {
			return 0, false
		}
		frames = int(d[1] & 0x3f)
	case 1, 2:
		frames = 2
	}
	return int64(size * frames), true
}

// oggCRC is the CRC of an Ogg page, its own CRC field taken as zeros.
func oggCRC(page []byte) uint32 {
	var c uint32
	for i, v := range page {
		if i >= 22 && i < 26 {
			v = 0
		}
		c = c<<8 ^ oggCRCTable[byte(c>>24)^v]
	}
	return c
}

var oggCRCTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return
}()
