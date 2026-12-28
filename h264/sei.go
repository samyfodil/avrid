package h264

import "bytes"

// decodeSEI reads the SEI messages FFmpeg's decoding depends on, as
// ff_h264_sei_decode does: recovery points, and the x264 version string
// of unregistered user data. It gives the errors that function does for a
// broken message.
func (d *Decoder) decodeSEI(p []byte) error {
	var err error
	for len(p) > 2 && (p[0] != 0 || p[1] != 0) {
		typ, size := 0, 0
		for {
			if len(p) == 0 {
				return ErrFormat
			}
			b := p[0]
			typ += int(b)
			p = p[1:]
			if b != 255 {
				break
			}
		}
		for {
			if len(p) == 0 {
				return ErrFormat
			}
			b := p[0]
			size += int(b)
			p = p[1:]
			if b != 255 {
				break
			}
		}
		if size > len(p) {
			return ErrFormat
		}
		m := p[:size]
		p = p[size:]
		switch typ {
		case 0:
			// decode_buffering_period: the SPS it names must exist.
			var r bitReader
			r.init(m)
			id := r.ue()
			if id > 31 {
				return ErrFormat
			}
			if !d.spss[id].valid {
				err = ErrFormat
			}
		case 1:
			if size > 40 {
				return ErrFormat
			}
		case 4:
			if !registeredOK(m) {
				return ErrFormat
			}
		case 5:
			if size < 16 {
				return ErrFormat
			}
			d.x264SEI(m)
		case 19:
			if !filmGrainOK(m) {
				return ErrFormat
			}
		case 137:
			if size < 24 {
				return ErrFormat
			}
		case 144:
			if size < 4 {
				return ErrFormat
			}
		case 147:
			if size < 1 {
				return ErrFormat
			}
		case 148:
			// decode_ambient_viewing_environment
			if size < 8 || m[0]|m[1]|m[2]|m[3] == 0 || int(m[4])<<8|int(m[5]) > 50000 || int(m[6])<<8|int(m[7]) > 50000 {
				return ErrFormat
			}
		case 6:
			var r bitReader
			r.init(m)
			c := r.ue()
			if c >= 1<<16 {
				return ErrFormat
			}
			d.seiRecovery = int(c)
			d.hasRecovery = true
		}
	}
	return err
}

// registeredOK is whether decode_registered_user_data takes ITU-T T.35
// user data m: ATSC's active format description and A/53 captions, and
// V-Nova's LCEVC, are checked.
func registeredOK(m []byte) bool {
	if len(m) < 3 {
		return false
	}
	country := m[0]
	m = m[1:]
	if country == 0xff {
		if len(m) < 3 {
			return false
		}
		m = m[1:]
	}
	provider := int(m[0])<<8 | int(m[1])
	m = m[2:]
	switch {
	case country == 0xb5 && provider == 0x31:
		if len(m) < 4 {
			return false
		}
		id, m := string(m[:4]), m[4:]
		switch id {
		case "DTG1":
			return len(m) > 0 && (m[0]&0x40 == 0 || len(m) > 1)
		case "GA94":
			// ff_parse_a53_cc
			if len(m) < 3 {
				return false
			}
			if m[0] != 3 || m[1]&0x40 == 0 {
				return true
			}
			n := int(m[1] & 31)
			return n == 0 || n*3 < len(m)-3
		}
	case country == 0xb4 && provider == 0x50:
		return len(m) >= 2
	}
	return true
}

// filmGrainOK is whether decode_film_grain_characteristics takes the
// film grain characteristics m: it refuses more than six model values.
func filmGrainOK(m []byte) bool {
	var r bitReader
	r.init(m)
	if r.u1() != 0 {
		return true
	}
	r.skip(2)
	if r.u1() != 0 {
		r.skip(31)
	}
	r.skip(6)
	var present [3]bool
	for c := range present {
		present[c] = r.u1() != 0
	}
	for c := range present {
		if !present[c] {
			continue
		}
		intervals := int(r.u(8)) + 1
		values := int(r.u(3)) + 1
		if values > 6 {
			return false
		}
		for range intervals {
			r.skip(16)
			for range values {
				r.ue()
			}
		}
	}
	return true
}

// x264SEI takes the build of x264 from its version string, as
// decode_unregistered_user_data does.
func (d *Decoder) x264SEI(m []byte) {
	if len(m) < 16 {
		return
	}
	s := m[16:]
	if i := bytes.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	const prefix = "x264 - core "
	if !bytes.HasPrefix(s, []byte(prefix)) {
		return
	}
	s = s[len(prefix):]
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t' || s[0] == '\n') {
		s = s[1:]
	}
	b, digits := 0, 0
	for _, c := range s {
		if c < '0' || c > '9' || b > 1<<24 {
			break
		}
		b = b*10 + int(c-'0')
		digits++
	}
	if digits == 0 {
		return
	}
	if b > 0 {
		d.x264Build = b
	}
	if b == 1 && bytes.HasPrefix(s, []byte("0000")) {
		d.x264Build = 67
	}
}
