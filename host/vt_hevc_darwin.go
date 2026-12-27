//go:build darwin

package host

import (
	"fmt"
	"unsafe"

	"github.com/samyfodil/avrid/h265"
	"github.com/samyfodil/avrid/video"
)

// vtHEVC follows an HEVC stream VideoToolbox decodes with an h265.Decoder
// that decodes nothing, for what Chrome's VideoToolboxVideoDecoder learns
// from its H265Decoder: the pictures it drops, as the RASL pictures of a
// CRA that starts the stream or follows a seek, which VideoToolbox fails
// to decode (VideoToolboxH265Accelerator::SubmitFrameMetadata), and each
// picture's visible rectangle, the conformance window of its SPS, and the
// parameter sets each picture uses.
type vtHEVC struct {
	dec     h265.Decoder
	off     bool // the decoder failed: VideoToolbox decodes all, uncropped
	started bool
	rect    [4]int
	rects   map[int][4]int // by frame tag
	hvcC    []byte
	nalLen  int
	// seen are the parameter sets the stream gave last and active those
	// of the format description, by NAL unit type<<8 | id.
	seen, active map[int][]byte
	irap         bool
	ids          [3]int // the picture's VPS, SPS and PPS keys
}

func newVTHEVC(hvcC []byte) *vtHEVC {
	h := &vtHEVC{rects: map[int][4]int{}, hvcC: hvcC, nalLen: int(hvcC[21]&3) + 1}
	h.dec.Accel = h
	h.dec.Configure(hvcC)
	h.configure()
	return h
}

// configure takes the parameter sets of the hvcC the format description
// is made from.
func (h *vtHEVC) configure() {
	h.seen, h.active = map[int][]byte{}, map[int][]byte{}
	for _, n := range hvcCUnits(h.hvcC) {
		if k := paramKey(n); k >= 0 {
			h.seen[k], h.active[k] = n, n
		}
	}
}

// paramKey is NAL unit type<<8 | id of a VPS, SPS or PPS; -1 for other
// NAL units.
func paramKey(nal []byte) int {
	if len(nal) < 3 || nal[0]&1 != 0 || nal[1]>>3 != 0 {
		return -1 // not of the base layer
	}
	t, id := int(nal[0]>>1&63), -1
	switch t {
	case 32:
		id = int(nal[2] >> 4)
	case 33:
		if r, _ := spsHead(nal); r != nil {
			if id = r.ue(); r.bad {
				id = -1
			}
		}
	case 34:
		id = firstUE(nal[2:])
	}
	if id < 0 {
		return -1
	}
	return t<<8 | id
}

// params keeps the parameter sets of access unit au.
func (h *vtHEVC) params(au []byte) {
	for p := au; len(p) >= h.nalLen; {
		n := 0
		for i := range h.nalLen {
			n = n<<8 | int(p[i])
		}
		if n > len(p)-h.nalLen {
			return
		}
		nal := p[h.nalLen : h.nalLen+n]
		p = p[h.nalLen+n:]
		if k := paramKey(nal); k >= 0 && string(h.seen[k]) != string(nal) {
			h.seen[k] = append([]byte(nil), nal...)
		}
	}
}

func (h *vtHEVC) StartFrame(p *h265.PictureParams) error {
	s := p.SPS
	h.started = true
	h.rect = [4]int{s.ConfLeft, s.ConfTop, s.Width - s.ConfLeft - s.ConfRight, s.Height - s.ConfTop - s.ConfBottom}
	h.irap = p.IRAP
	h.ids = [3]int{32<<8 | s.VPSID, 33<<8 | s.ID, 34<<8 | p.PPS.ID}
	return nil
}

func (h *vtHEVC) Slice(*h265.PictureParams, *h265.SliceParams) error { return nil }
func (h *vtHEVC) EndFrame() error                                    { return nil }

// decodes reports whether VideoToolbox is to decode access unit au of
// frame tag: all but those H265Decoder drops. From one the decoder fails
// to parse to the next reset, all go to VideoToolbox.
func (h *vtHEVC) decodes(au []byte, tag int) bool {
	h.started = false
	h.params(au)
	if h.off {
		return true
	}
	if h.dec.Decode(au, int64(tag)) != nil {
		h.off = true
		return true
	}
	if h.started {
		h.rects[tag] = h.rect
	}
	return h.started
}

// format is a format description of the parameter sets of an IRAP
// picture where they are not the active format's, as
// VideoToolboxH265Accelerator::SubmitDecode makes one (CreateFormat) at a
// key frame after the parameter sets changed; 0 where the format holds.
func (h *vtHEVC) format() (uintptr, error) {
	if !h.started || !h.irap {
		return 0, nil
	}
	changed := false
	var sets [3]uintptr
	var sizes [3]uint64
	for i, k := range h.ids {
		n := h.seen[k]
		if len(n) == 0 {
			return 0, nil
		}
		changed = changed || string(n) != string(h.active[k])
		sets[i], sizes[i] = uintptr(unsafe.Pointer(&n[0])), uint64(len(n))
	}
	if !changed {
		return 0, nil
	}
	var format uintptr
	if st := vt.formatFromHEVC(0, 3, &sets[0], &sizes[0], int32(h.nalLen), 0, &format); st != 0 {
		return 0, fmt.Errorf("host: CMVideoFormatDescriptionCreateFromHEVCParameterSets: %d", st)
	}
	clear(h.active)
	for _, k := range h.ids {
		h.active[k] = h.seen[k]
	}
	return format, nil
}

// crop cuts picture p of frame tag to its visible rectangle.
func (h *vtHEVC) crop(p *video.HWPicture, tag int) {
	r, ok := h.rects[tag]
	delete(h.rects, tag)
	if !ok || r[0]+r[2] > p.W || r[1]+r[3] > p.H || r[0]&1 != 0 || r[1]&1 != 0 {
		return
	}
	bps := 1
	if p.Depth > 8 {
		bps = 2
	}
	p.Y = p.Y[r[1]*p.YStride+r[0]*bps:]
	p.U = p.U[r[1]/2*p.CStride+r[0]*bps:]
	p.W, p.H = r[2], r[3]
}

func (h *vtHEVC) reset() {
	h.dec.Reset()
	h.off = false
	clear(h.rects)
	h.configure()
}
