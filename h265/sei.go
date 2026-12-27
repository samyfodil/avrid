package h265

// HDR is the HDR metadata of a stream's prefix SEI messages, which
// H265Decoder gives the pictures after them.
type HDR struct {
	// Mastering is set where a mastering_display_colour_volume message
	// (D.2.28) came, in its units.
	Mastering        bool
	DisplayPrimaries [3][2]uint16
	WhitePoint       [2]uint16
	MaxLuminance     uint32
	MinLuminance     uint32
	// ContentLight is set where a content_light_level_info message
	// (D.2.35) came.
	ContentLight       bool
	MaxContentLight    uint16
	MaxPicAverageLight uint16
}

// parseSEI reads the messages of a prefix SEI NAL unit's payload into hdr,
// as H265Parser::ParseSEI does those H265Decoder takes.
func parseSEI(b []byte, hdr *HDR) {
	r := &reader{b: b}
	for r.moreData() {
		typ, size := 0, 0
		for {
			c := int(r.u(8))
			typ += c
			if c != 255 || r.bad {
				break
			}
		}
		for {
			c := int(r.u(8))
			size += c
			if c != 255 || r.bad {
				break
			}
		}
		if r.bad || size > len(b) {
			return
		}
		start := r.bitPos()
		switch {
		case typ == 137 && size >= 24:
			for i := range 3 {
				hdr.DisplayPrimaries[i][0], hdr.DisplayPrimaries[i][1] = uint16(r.u(16)), uint16(r.u(16))
			}
			hdr.WhitePoint[0], hdr.WhitePoint[1] = uint16(r.u(16)), uint16(r.u(16))
			hdr.MaxLuminance, hdr.MinLuminance = r.u(32), r.u(32)
			hdr.Mastering = !r.bad
		case typ == 144 && size >= 4:
			hdr.MaxContentLight, hdr.MaxPicAverageLight = uint16(r.u(16)), uint16(r.u(16))
			hdr.ContentLight = !r.bad
		}
		r.skip(start + 8*size - r.bitPos())
		if r.bad {
			return
		}
	}
}
