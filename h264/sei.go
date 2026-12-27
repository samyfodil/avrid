package h264

import "bytes"

// decodeSEI reads the SEI messages FFmpeg's decoding depends on, as
// ff_h264_sei_decode does: recovery points, and the x264 version string
// of unregistered user data.
func (d *Decoder) decodeSEI(nal []byte) {
	var n int
	d.rbsp, n = unescape(d.rbsp, nal)
	p := d.rbsp[:n/8]
	for len(p) > 2 && (p[0] != 0 || p[1] != 0) {
		typ, size := 0, 0
		for {
			if len(p) == 0 {
				return
			}
			typ += int(p[0])
			p = p[1:]
			if typ&255 != 255 {
				break
			}
		}
		for {
			if len(p) == 0 {
				return
			}
			size += int(p[0])
			p = p[1:]
			if size&255 != 255 {
				break
			}
		}
		if size > len(p) {
			return
		}
		m := p[:size]
		p = p[size:]
		switch typ {
		case 5:
			d.x264SEI(m)
		case 6:
			var r bitReader
			r.init(m)
			c := r.ue()
			if c >= 1<<16 {
				return
			}
			d.seiRecovery = int(c)
			d.hasRecovery = true
		}
	}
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
