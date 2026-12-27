package media

import "encoding/binary"

var annexBStart = [4]byte{0, 0, 0, 1}

// avcAnnexB is sample b of an avc1 or avc3 track whose avcC record is
// avcC, as MP4StreamParser hands it on (AVCBitstreamConverter::
// ConvertAndAnalyzeFrame): its NAL units with start codes rather than
// lengths, and the record's parameter sets before those of a key frame,
// after its access unit delimiter. A key frame is one whose first slice
// is an IDR slice, or one the container marks if it has no slice. It is
// false for a sample whose lengths do not add up.
func avcAnnexB(b, avcC []byte, key bool) ([]byte, bool, bool) {
	if len(avcC) < 6 {
		return nil, key, false
	}
	n := int(avcC[4]&3) + 1
	if n == 3 {
		return nil, key, false
	}
	// AVC::ConvertFrameToAnnexB.
	out := make([]byte, 0, len(b)+32)
	pos := 0
	for pos+n < len(b) {
		var l int
		switch n {
		case 1:
			l = int(b[pos])
		case 2:
			l = int(binary.BigEndian.Uint16(b[pos:]))
		default:
			l = int(binary.BigEndian.Uint32(b[pos:]))
		}
		pos += n
		if n != 4 && l == 0 || l > len(b)-pos {
			return nil, key, false
		}
		out = append(out, annexBStart[:]...)
		out = append(out, b[pos:pos+l]...)
		pos += l
	}
	if pos != len(b) {
		return nil, key, false
	}
	// AVC::AnalyzeAnnexB: the first slice tells.
	firstAUD := false
	for i, nal := range annexBUnits(out) {
		t := nal[0] & 0x1f
		if i == 0 && t == 9 {
			firstAUD = true
		}
		if t == 1 || t == 5 {
			key = t == 5
			break
		}
	}
	if !key {
		return out, key, true
	}
	// AVC::InsertParamSetsAnnexB with AVC::ConvertConfigToAnnexB.
	var ps []byte
	p := avcC[5:]
	for set := range 2 {
		if len(p) == 0 {
			return nil, key, false
		}
		count := int(p[0])
		if set == 0 {
			count &= 0x1f
		}
		p = p[1:]
		for range count {
			if len(p) < 2 || int(binary.BigEndian.Uint16(p)) > len(p)-2 {
				return nil, key, false
			}
			l := int(binary.BigEndian.Uint16(p))
			ps = append(ps, annexBStart[:]...)
			ps = append(ps, p[2:2+l]...)
			p = p[2+l:]
		}
	}
	at := 0
	if firstAUD {
		at = 4 + len(annexBUnits(out)[0])
	}
	res := make([]byte, 0, len(out)+len(ps))
	res = append(res, out[:at]...)
	res = append(res, ps...)
	res = append(res, out[at:]...)
	return res, key, true
}

// annexBUnits is the NAL units of b, which avcAnnexB made: each after a
// four-byte start code.
func annexBUnits(b []byte) [][]byte {
	var out [][]byte
	for len(b) >= 4 {
		b = b[4:]
		end := len(b)
		for i := 0; i+4 <= len(b); i++ {
			if b[i] == 0 && b[i+1] == 0 && b[i+2] == 0 && b[i+3] == 1 {
				end = i
				break
			}
		}
		if end > 0 {
			out = append(out, b[:end])
		}
		b = b[end:]
	}
	return out
}
