package host

import "encoding/binary"

// hevcReorder is sps_max_num_reorder_pics of the highest sub-layer of the
// first SPS in an hvcC (ISO/IEC 14496-15 8.3.3.1, H.265 7.3.2.2), the
// pictures a decoder holds back to put them in order, as Chrome's
// VTVideoDecodeAccelerator takes its reorder window from the SPS; -1 if
// it has none.
func hevcReorder(hvcC []byte) int {
	for _, n := range hvcCUnits(hvcC) {
		if len(n) > 0 && n[0]>>1&63 == 33 {
			return spsReorder(n)
		}
	}
	return -1
}

// hvcCUnits are the NAL units of an hvcC's arrays.
func hvcCUnits(hvcC []byte) [][]byte {
	if len(hvcC) < 23 {
		return nil
	}
	var out [][]byte
	p := hvcC[23:]
	for n := int(hvcC[22]); n > 0 && len(p) >= 3; n-- {
		count := int(binary.BigEndian.Uint16(p[1:]))
		p = p[3:]
		for ; count > 0 && len(p) >= 2; count-- {
			l := int(binary.BigEndian.Uint16(p))
			if l > len(p)-2 {
				return out
			}
			out = append(out, p[2:2+l])
			p = p[2+l:]
		}
	}
	return out
}

// rbspReader reads the bits of a NAL unit's payload, its emulation
// prevention bytes skipped, or with raw set those of a stream that has
// none.
type rbspReader struct {
	b    []byte
	i    int // the next byte
	bit  int // bits read of b[i]
	zero int // zero bytes before b[i]
	bad  bool
	raw  bool
}

func (r *rbspReader) u(n int) uint32 {
	var v uint32
	for range n {
		if r.bit == 0 && r.zero >= 2 && !r.raw && r.i < len(r.b) && r.b[r.i] == 3 {
			r.i++
			r.zero = 0
		}
		if r.i >= len(r.b) {
			r.bad = true
			return 0
		}
		v = v<<1 | uint32(r.b[r.i]>>(7-r.bit)&1)
		if r.bit++; r.bit == 8 {
			if r.b[r.i] == 0 {
				r.zero++
			} else {
				r.zero = 0
			}
			r.i++
			r.bit = 0
		}
	}
	return v
}

func (r *rbspReader) ue() int {
	z := 0
	for r.u(1) == 0 {
		if z++; z > 31 || r.bad {
			r.bad = true
			return 0
		}
	}
	return int(1<<z - 1 + r.u(z))
}

// spsHead reads an SPS NAL unit to its sps_seq_parameter_set_id, giving
// sps_max_sub_layers_minus1; nil if it is too short.
func spsHead(nal []byte) (*rbspReader, int) {
	if len(nal) < 3 {
		return nil, 0
	}
	r := &rbspReader{b: nal[2:]}
	r.u(4)
	subLayers := int(r.u(3))
	r.u(1)
	r.u(96) // general_profile_space to general_level_idc
	var profile, level [8]bool
	for i := range subLayers {
		profile[i], level[i] = r.u(1) == 1, r.u(1) == 1
	}
	if subLayers > 0 {
		r.u(2 * (8 - subLayers))
	}
	for i := range subLayers {
		if profile[i] {
			r.u(88)
		}
		if level[i] {
			r.u(8)
		}
	}
	return r, subLayers
}

func spsReorder(nal []byte) int {
	r, subLayers := spsHead(nal)
	if r == nil {
		return -1
	}
	r.ue()
	if r.ue() == 3 {
		r.u(1)
	}
	r.ue()
	r.ue()
	if r.u(1) == 1 {
		for range 4 {
			r.ue()
		}
	}
	r.ue()
	r.ue()
	r.ue()
	from := subLayers
	if r.u(1) == 1 {
		from = 0
	}
	reorder := 0
	for i := from; i <= subLayers; i++ {
		r.ue()
		reorder = r.ue()
		r.ue()
	}
	if r.bad || reorder > 16 {
		return -1
	}
	return reorder
}
