package opus

import "errors"

// Errors a packet decodes to, as libopus's error codes.
var (
	// ErrInvalidPacket is OPUS_INVALID_PACKET: a packet whose framing or
	// contents libopus rejects.
	ErrInvalidPacket = errors.New("opus: invalid packet")
	// ErrBufferTooSmall is OPUS_BUFFER_TOO_SMALL: a packet longer than
	// the 120 ms a decode call takes.
	ErrBufferTooSmall = errors.New("opus: packet too long")
	// ErrInternal is OPUS_INTERNAL_ERROR, which a SILK frame that fails
	// to decode gives.
	ErrInternal = errors.New("opus: internal error")
	// ErrBadArg is OPUS_BAD_ARG.
	ErrBadArg = errors.New("opus: bad argument")
)

// Codec modes, as a packet's TOC byte gives them.
const (
	modeSILK   = 1000
	modeHybrid = 1001
	modeCELT   = 1002
)

// Audio bandwidths.
const (
	bandNarrow = 1101 + iota
	bandMedium
	bandWide
	bandSuperWide
	bandFull
)

// maxFrames is the most frames a packet holds.
const maxFrames = 48

// packetMode is opus_packet_get_mode.
func packetMode(toc byte) int {
	switch {
	case toc&0x80 != 0:
		return modeCELT
	case toc&0x60 == 0x60:
		return modeHybrid
	}
	return modeSILK
}

// packetBandwidth is opus_packet_get_bandwidth.
func packetBandwidth(toc byte) int {
	switch {
	case toc&0x80 != 0:
		b := bandMedium + int(toc>>5&3)
		if b == bandMedium {
			b = bandNarrow
		}
		return b
	case toc&0x60 == 0x60:
		if toc&0x10 != 0 {
			return bandFull
		}
		return bandSuperWide
	}
	return bandNarrow + int(toc>>5&3)
}

// packetChannels is opus_packet_get_nb_channels.
func packetChannels(toc byte) int {
	if toc&4 != 0 {
		return 2
	}
	return 1
}

// samplesPerFrame is opus_packet_get_samples_per_frame at rate fs.
func samplesPerFrame(toc byte, fs int) int {
	switch {
	case toc&0x80 != 0:
		return (fs << (toc >> 3 & 3)) / 400
	case toc&0x60 == 0x60:
		if toc&0x08 != 0 {
			return fs / 50
		}
		return fs / 100
	}
	n := int(toc >> 3 & 3)
	if n == 3 {
		return fs * 60 / 1000
	}
	return (fs << n) / 100
}

// packetSamples is opus_packet_get_nb_samples.
func packetSamples(p []byte, fs int) (int, error) {
	if len(p) < 1 {
		return 0, ErrBadArg
	}
	count := 2
	switch p[0] & 3 {
	case 0:
		count = 1
	case 3:
		if len(p) < 2 {
			return 0, ErrInvalidPacket
		}
		count = int(p[1] & 0x3f)
	}
	n := count * samplesPerFrame(p[0], fs)
	if n*25 > fs*3 {
		return 0, ErrInvalidPacket
	}
	return n, nil
}

// parseSize is libopus's parse_size: a frame length of one or two bytes.
func parseSize(d []byte) (size, n int) {
	if len(d) < 1 {
		return -1, -1
	}
	if d[0] < 252 {
		return int(d[0]), 1
	}
	if len(d) < 2 {
		return -1, -1
	}
	return 4*int(d[1]) + int(d[0]), 2
}

// parsedPacket is a packet's framing, as opus_packet_parse_impl gives it.
type parsedPacket struct {
	toc     byte
	count   int
	size    [maxFrames]int
	payload int // offset of the first frame
	end     int // offset past the packet and its padding
}

// parsePacket is opus_packet_parse_impl: the frames of packet d, which
// is self-delimited when it is one of a multistream packet's but last.
func parsePacket(d []byte, selfDelimited bool, p *parsedPacket) error {
	if len(d) == 0 {
		return ErrInvalidPacket
	}
	framesize := samplesPerFrame(d[0], 48000)
	cbr := false
	toc := d[0]
	pos := 1
	n := len(d) - 1
	last := n
	pad := 0
	var count int
	switch toc & 3 {
	case 0:
		count = 1
	case 1:
		count = 2
		cbr = true
		if !selfDelimited {
			if n&1 != 0 {
				return ErrInvalidPacket
			}
			last = n / 2
			p.size[0] = last
		}
	case 2:
		count = 2
		s, b := parseSize(d[pos:])
		n -= b
		if s < 0 || s > n {
			return ErrInvalidPacket
		}
		p.size[0] = s
		pos += b
		last = n - s
	default:
		if n < 1 {
			return ErrInvalidPacket
		}
		ch := d[pos]
		pos++
		count = int(ch & 0x3f)
		if count <= 0 || framesize*count > 5760 {
			return ErrInvalidPacket
		}
		n--
		if ch&0x40 != 0 {
			for {
				if n <= 0 {
					return ErrInvalidPacket
				}
				v := int(d[pos])
				pos++
				n--
				t := v
				if v == 255 {
					t = 254
				}
				n -= t
				pad += t
				if v != 255 {
					break
				}
			}
		}
		if n < 0 {
			return ErrInvalidPacket
		}
		cbr = ch&0x80 == 0
		if !cbr {
			last = n
			for i := 0; i < count-1; i++ {
				s, b := parseSize(d[pos:min(len(d), pos+max(n, 0))])
				n -= b
				if s < 0 || s > n {
					return ErrInvalidPacket
				}
				p.size[i] = s
				pos += b
				last -= b + s
			}
			if last < 0 {
				return ErrInvalidPacket
			}
		} else if !selfDelimited {
			last = n / count
			if last*count != n {
				return ErrInvalidPacket
			}
			for i := 0; i < count-1; i++ {
				p.size[i] = last
			}
		}
	}
	if selfDelimited {
		s, b := parseSize(d[pos:min(len(d), pos+max(n, 0))])
		n -= b
		if s < 0 || s > n {
			return ErrInvalidPacket
		}
		p.size[count-1] = s
		pos += b
		if cbr {
			if s*count > n {
				return ErrInvalidPacket
			}
			for i := 0; i < count-1; i++ {
				p.size[i] = s
			}
		} else if b+s > last {
			return ErrInvalidPacket
		}
	} else {
		if last > 1275 {
			return ErrInvalidPacket
		}
		p.size[count-1] = last
	}
	p.toc = toc
	p.count = count
	p.payload = pos
	end := pos
	for i := 0; i < count; i++ {
		end += p.size[i]
	}
	p.end = end + pad
	return nil
}
