//go:build linux && (amd64 || arm64)

package host

import (
	"unsafe"

	"github.com/samyfodil/avrid/h264"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/video"
	"github.com/samyfodil/avrid/vp9"
)

const (
	vaProfileVP9Profile0 = 19
	vaProfileVP9Profile2 = 21
)

// vaPicParamVP9 is VADecPictureParameterBufferVP9.
type vaPicParamVP9 struct {
	frameWidth, frameHeight uint16
	referenceFrames         [8]uint32
	picFields               uint32
	filterLevel             uint8
	sharpnessLevel          uint8
	log2TileRows            uint8
	log2TileColumns         uint8
	frameHeaderLength       uint8
	firstPartitionSize      uint16
	mbSegmentTreeProbs      [7]uint8
	segmentPredProbs        [3]uint8
	profile, bitDepth       uint8
	reserved                [8]uint32
}

// vaSegParamVP9 is VASegmentParameterVP9.
type vaSegParamVP9 struct {
	segmentFlags       uint16
	filterLevel        [4][2]uint8
	lumaACQuantScale   int16
	lumaDCQuantScale   int16
	chromaACQuantScale int16
	chromaDCQuantScale int16
	reserved           [4]uint32
}

// vaSliceParamVP9 is VASliceParameterBufferVP9.
type vaSliceParamVP9 struct {
	sliceDataSize   uint32
	sliceDataOffset uint32
	sliceDataFlag   uint32
	segParam        [8]vaSegParamVP9
	reserved        [4]uint32
}

var (
	_ [92 - unsafe.Sizeof(vaPicParamVP9{})]byte
	_ [unsafe.Sizeof(vaPicParamVP9{}) - 92]byte
	_ [316 - unsafe.Sizeof(vaSliceParamVP9{})]byte
	_ [unsafe.Sizeof(vaSliceParamVP9{}) - 316]byte
)

// vaVP9Profile is the VA profile of VP9 profile p, as Chrome's
// VaapiWrapper maps them (profiles 0 and 2), if the display has it; -1
// otherwise. A track that names no profile takes either.
func vaVP9Profile(p int) int32 {
	switch {
	case p < 0 && (va.profiles[vaProfileVP9Profile0] || va.profiles[vaProfileVP9Profile2]):
		return vaProfileVP9Profile0
	case p == 0 && va.profiles[vaProfileVP9Profile0]:
		return vaProfileVP9Profile0
	case p == 2 && va.profiles[vaProfileVP9Profile2]:
		return vaProfileVP9Profile2
	}
	return -1
}

// vaVP9 decodes a vp9.Decoder's frames on the VA-API display, as
// Chromium's VP9VaapiVideoDecoderDelegate does.
type vaVP9 struct {
	vaAccel
	pp vaPicParamVP9
	sp vaSliceParamVP9
}

// vp9HW is a video.HWDecoder of a vp9.Decoder whose frames a vaVP9
// decodes.
type vp9HW struct {
	dec   vp9.Decoder
	acc   *vaVP9
	track *media.Track
	pics  []video.HWPicture
}

func newVAVP9(t *media.Track) (*vp9HW, error) {
	if vaVP9Profile(video.TrackProfile(t)) < 0 || t.Width > int(va.maxW) || t.Height > int(va.maxH) {
		return nil, errHWVideo
	}
	d := &vp9HW{acc: &vaVP9{vaAccel: vaAccel{ctx: vaInvalidID, config: vaInvalidID}}, track: t}
	d.dec.Accel = d.acc
	return d, nil
}

func (d *vp9HW) Decode(data []byte, tag int, pts media.Time) error {
	d.acc.release()
	d.pics = d.pics[:0]
	if err := d.dec.Decode(data, int64(tag)); err != nil {
		return err
	}
	if d.dec.Frames() == 0 {
		return nil
	}
	f := d.dec.Frame(0)
	// VP9Decoder shows the render_size where the frame holds it.
	w, h := f.W, f.H
	if f.RenderW <= w && f.RenderH <= h {
		w, h = f.RenderW, f.RenderH
	}
	p, err := d.acc.readAt(f.Slot, 0, 0, w, h)
	if err != nil {
		return err
	}
	p.W, p.H, p.Chroma, p.Tag = w, h, 1, int(f.Tag)
	if p.MSB {
		p.Depth = f.BitDepth
	}
	p.Colour = h264.Colour{Primaries: 2, Transfer: 2, Matrix: 2}
	p.Color = video.VP9Color(&f, d.track.Color)
	d.pics = append(d.pics, p)
	return nil
}

func (d *vp9HW) Flush() error {
	d.acc.release()
	d.pics = d.pics[:0]
	return nil
}

func (d *vp9HW) Pictures() int                 { return len(d.pics) }
func (d *vp9HW) Picture(i int) video.HWPicture { return d.pics[i] }

func (d *vp9HW) Reset() {
	d.acc.release()
	d.pics = d.pics[:0]
	d.dec.Reset()
}

func (d *vp9HW) Close() {
	d.Reset()
	d.acc.close()
}

// DecodeFrame decodes p as SubmitDecode does: the picture parameters,
// the slice parameters with each segment's, and the whole frame as the
// slice data.
func (a *vaVP9) DecodeFrame(p *vp9.Picture) error {
	prof := vaVP9Profile(p.Profile)
	rt := uint32(vaRTFormatYUV420)
	if p.Profile == 2 {
		rt = vaRTFormatYUV420_10
	}
	// VP9Decoder takes 4:2:0 alone, and the delegate profile 0 at 8 bits
	// and profile 2 at 10.
	if p.Profile != 0 && p.Profile != 2 || prof < 0 || p.SubX != 1 || p.SubY != 1 || p.BitDepth != 8+p.Profile {
		return errHWVideo
	}
	va.mu.Lock()
	err := a.frame(p, prof, rt)
	va.mu.Unlock()
	if err != nil {
		return err
	}
	return a.EndFrame()
}

func (a *vaVP9) frame(p *vp9.Picture, prof int32, rt uint32) error {
	a.dropBuffers()
	if err := a.open(prof, rt, p.W, p.H); err != nil {
		return err
	}
	cur, err := a.surface(p.Slot)
	if err != nil {
		return err
	}
	a.cur = cur
	pp := &a.pp
	*pp = vaPicParamVP9{
		frameWidth: uint16(p.W), frameHeight: uint16(p.H),
		filterLevel: uint8(p.FilterLevel), sharpnessLevel: uint8(p.Sharpness),
		log2TileRows: uint8(p.TileRowsLog2), log2TileColumns: uint8(p.TileColsLog2),
		frameHeaderLength: uint8(p.HeaderSize), firstPartitionSize: uint16(p.CompressedSize),
		mbSegmentTreeProbs: p.TreeProbs, segmentPredProbs: p.PredProbs,
		profile: uint8(p.Profile), bitDepth: uint8(p.BitDepth),
	}
	// A slot whose surface is of another size or format holds a frame
	// from before VP9Decoder's last new configuration, which cleared it.
	for i, slot := range p.Refs {
		pp.referenceFrames[i] = vaInvalidID
		if s := &a.surf[max(slot, 0)]; slot >= 0 && s.w == a.w && s.h == a.h && s.rt == a.rt {
			pp.referenceFrames[i] = s.id
		}
	}
	f := uint32(1) | 1<<1 // subsampling_x, subsampling_y
	set := func(v bool, bit uint) {
		if v {
			f |= 1 << bit
		}
	}
	set(!p.Key, 2)
	set(p.Show, 3)
	set(p.ErrorResilient, 4)
	set(p.IntraOnly, 5)
	set(p.AllowHighPrecMV, 6)
	f |= uint32(p.Interp) << 7
	set(p.Parallel, 10)
	f |= uint32(p.ResetContext) << 11
	set(p.RefreshContext, 13)
	f |= uint32(p.Context) << 14
	set(p.SegEnabled, 16)
	set(p.SegTemporal, 17)
	set(p.SegUpdateMap, 18)
	for i := range 3 {
		f |= uint32(p.RefIdx[i]) << (19 + 4*i)
		set(p.SignBias[i], uint(22+4*i))
	}
	set(p.Lossless, 31)
	pp.picFields = f
	sp := &a.sp
	*sp = vaSliceParamVP9{sliceDataSize: uint32(len(p.Data))}
	for i, s := range p.Seg {
		g := &sp.segParam[i]
		if s.RefEnabled {
			g.segmentFlags |= 1
		}
		g.segmentFlags |= uint16(s.Ref&3) << 1
		if s.Skip {
			g.segmentFlags |= 1 << 3
		}
		g.filterLevel = s.Filter
		g.lumaDCQuantScale, g.lumaACQuantScale = s.YDC, s.YAC
		g.chromaDCQuantScale, g.chromaACQuantScale = s.UVDC, s.UVAC
	}
	if err := a.buffer(vaPictureParameterBufferType, unsafe.Pointer(pp), int(unsafe.Sizeof(*pp))); err != nil {
		return err
	}
	if err := a.buffer(vaSliceParameterBufferType, unsafe.Pointer(sp), int(unsafe.Sizeof(*sp))); err != nil {
		return err
	}
	return a.buffer(vaSliceDataBufferType, unsafe.Pointer(&p.Data[0]), len(p.Data))
}
