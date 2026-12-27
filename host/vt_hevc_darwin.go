//go:build darwin

package host

import (
	"github.com/samyfodil/avrid/h265"
	"github.com/samyfodil/avrid/video"
)

// vtHEVC follows an HEVC stream VideoToolbox decodes with an h265.Decoder
// that decodes nothing, for what Chrome's VideoToolboxVideoDecoder learns
// from its H265Decoder: the pictures it drops, as the RASL pictures of a
// CRA that starts the stream or follows a seek, which VideoToolbox fails
// to decode (VideoToolboxH265Accelerator::SubmitFrameMetadata), and each
// picture's visible rectangle, the conformance window of its SPS.
type vtHEVC struct {
	dec     h265.Decoder
	off     bool // the decoder failed: VideoToolbox decodes all, uncropped
	started bool
	rect    [4]int
	rects   map[int][4]int // by frame tag
}

func newVTHEVC(hvcC []byte) *vtHEVC {
	h := &vtHEVC{rects: map[int][4]int{}}
	h.dec.Accel = h
	h.dec.Configure(hvcC)
	return h
}

func (h *vtHEVC) StartFrame(p *h265.PictureParams) error {
	s := p.SPS
	h.started = true
	h.rect = [4]int{s.ConfLeft, s.ConfTop, s.Width - s.ConfLeft - s.ConfRight, s.Height - s.ConfTop - s.ConfBottom}
	return nil
}

func (h *vtHEVC) Slice(*h265.PictureParams, *h265.SliceParams) error { return nil }
func (h *vtHEVC) EndFrame() error                                    { return nil }

// decodes reports whether VideoToolbox is to decode access unit au of
// frame tag: all but those H265Decoder drops. From one the decoder fails
// to parse to the next reset, all go to VideoToolbox.
func (h *vtHEVC) decodes(au []byte, tag int) bool {
	h.started = false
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
}
