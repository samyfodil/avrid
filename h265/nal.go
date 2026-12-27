// Package h265 parses H.265 (ITU-T H.265 / ISO/IEC 23008-2) streams for a
// hardware decoder, as Chromium's H265Parser and H265Decoder do for its
// accelerators: the parameter sets and slice segment headers, the picture
// order counts, the reference picture sets and lists, and the decoded
// picture buffer, which gives the pictures in output order. It decodes no
// samples: an Accelerator decodes each picture.
package h265

import "encoding/binary"

// NAL unit types (Table 7-1).
const (
	TrailN   = 0
	TrailR   = 1
	TsaN     = 2
	TsaR     = 3
	StsaN    = 4
	StsaR    = 5
	RadlN    = 6
	RadlR    = 7
	RaslN    = 8
	RaslR    = 9
	BlaWLP   = 16
	BlaWRadl = 17
	BlaNLP   = 18
	IdrWRadl = 19
	IdrNLP   = 20
	CraNut   = 21
	VpsNut   = 32
	SpsNut   = 33
	PpsNut   = 34
	AudNut   = 35
	EosNut   = 36
	EobNut   = 37
	FdNut    = 38
	SeiPre   = 39
	SeiSuf   = 40
)

// nalHeader is a NAL unit's header (7.3.1.2).
type nalHeader struct {
	typ, layer, tid int
}

func parseNALHeader(nal []byte) (nalHeader, bool) {
	if len(nal) < 2 || nal[0]&0x80 != 0 || nal[1]&7 == 0 {
		return nalHeader{}, false
	}
	return nalHeader{typ: int(nal[0] >> 1 & 63), layer: int(nal[0]&1)<<5 | int(nal[1]>>3), tid: int(nal[1]&7) - 1}, true
}

// nals calls fn with each NAL unit of au: length-prefixed in fields of
// size bytes, or in Annex B byte stream format for size 0; false if au
// does not split.
func nals(au []byte, size int, fn func([]byte) bool) bool {
	if size > 0 {
		for len(au) > 0 {
			if len(au) < size {
				return false
			}
			var n uint64
			for _, c := range au[:size] {
				n = n<<8 | uint64(c)
			}
			au = au[size:]
			if n > uint64(len(au)) {
				return false
			}
			if n > 0 && !fn(au[:n]) {
				return true
			}
			au = au[n:]
		}
		return true
	}
	start := -1
	for i := 0; i+2 < len(au); i++ {
		if au[i] != 0 || au[i+1] != 0 || au[i+2] != 1 {
			continue
		}
		if start >= 0 {
			end := i
			for end > start && au[end-1] == 0 {
				end--
			}
			if end > start && !fn(au[start:end]) {
				return true
			}
		}
		start = i + 3
		i += 2
	}
	if start < 0 {
		return false
	}
	end := len(au)
	for end > start && au[end-1] == 0 {
		end--
	}
	if end > start {
		fn(au[start:end])
	}
	return true
}

// hvcC is an HEVCDecoderConfigurationRecord (ISO/IEC 14496-15 8.3.3.1):
// the size of its samples' NAL unit lengths and its parameter set and SEI
// NAL units.
func parseHvcC(b []byte) (size int, units [][]byte, ok bool) {
	if len(b) < 23 || b[0] != 1 {
		return 0, nil, false
	}
	size = int(b[21]&3) + 1
	if size == 3 {
		return 0, nil, false
	}
	p := b[23:]
	for n := int(b[22]); n > 0; n-- {
		if len(p) < 3 {
			return 0, nil, false
		}
		count := int(binary.BigEndian.Uint16(p[1:]))
		p = p[3:]
		for ; count > 0; count-- {
			if len(p) < 2 {
				return 0, nil, false
			}
			l := int(binary.BigEndian.Uint16(p))
			if l > len(p)-2 {
				return 0, nil, false
			}
			units = append(units, p[2:2+l])
			p = p[2+l:]
		}
	}
	return size, units, true
}
