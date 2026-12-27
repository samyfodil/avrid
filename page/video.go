package page

import (
	"cmp"
	"slices"
	"unsafe"

	"github.com/samyfodil/avrid/dom"
	"github.com/samyfodil/avrid/kern"
	"github.com/samyfodil/avrid/layout"
	"github.com/samyfodil/avrid/media"
	"github.com/samyfodil/avrid/pagemem"
	"github.com/samyfodil/avrid/video"
)

// videoPic is what a video element shows of its video, kept by the
// Handle of the element.
type videoPic struct {
	a    pagemem.Arena
	img  pagemem.Ref // a layout.Image, 0 until a picture is shown
	w, h int         // its size
	// natW and natH are the video's natural size, 0 before its metadata.
	natW, natH int
	// poster is the show poster flag, frame whether a frame is available
	// (WebMediaPlayer::HasAvailableVideoFrame).
	poster, frame bool
	changed       bool
}

// VideoFrame is a decoded picture a video element shows: its planes, as
// kern.VideoToRGBA takes them, and the matrix that converts them.
type VideoFrame struct {
	Y, U, V          []byte
	YStride, CStride int
	W, H             int
	Chroma, Depth    int
	Matrix           *kern.YUVMatrix
	// A is the alpha plane, rows AStride apart, nil for an opaque frame.
	A       []byte
	AStride int
}

func (n Node) video() *videoPic {
	p := n.p
	if p.videos == nil {
		p.videos = map[uint32]*videoPic{}
	}
	id := n.Handle()
	v := p.videos[id]
	if v == nil {
		v = &videoPic{poster: true}
		v.a.Init(p.mem)
		p.videos[id] = v
	}
	return v
}

// VideoPlayer is a player of track ti of f that keeps its pictures in the
// page's memory, or nil if its frames do not decode here.
func (p *Page) VideoPlayer(f *media.File, ti int) *video.Player {
	return video.NewPlayerOn(f, ti, p.mem, p.opt.HWVideo)
}

// Memory is the page's memory, which media bytes are kept in as they
// arrive.
func (p *Page) Memory() *pagemem.Memory { return p.mem }

// HWVideo is when the page's videos decode on hardware.
func (p *Page) HWVideo() video.HWMode { return p.opt.HWVideo }

// MuteAudio is whether the page's audio plays to nothing.
func (p *Page) MuteAudio() bool { return p.opt.MuteAudio }

// SetVideoState tells video element n's state: its video's natural size
// once it has metadata (0×0 before), its show poster flag, and whether a
// frame is available to show.
func (n Node) SetVideoState(w, h int, poster, frame bool) {
	if n.LocalName() != "video" {
		return
	}
	v := n.video()
	if v.natW != w || v.natH != h || v.poster != poster || v.frame != frame {
		v.natW, v.natH, v.poster, v.frame = w, h, poster, frame
		n.p.changed()
	}
}

// ShowVideoFrame makes f the picture video element n shows, converted to
// RGB as PaintCanvasVideoRenderer::ConvertVideoFrameToRGBPixels does
// with libyuv for the compositor to draw.
func (n Node) ShowVideoFrame(f *VideoFrame) {
	if n.LocalName() != "video" || f.W <= 0 || f.H <= 0 {
		return
	}
	v := n.video()
	if v.img == 0 || v.w != f.W || v.h != f.H {
		v.a.Reset()
		v.w, v.h = f.W, f.H
		stride := 4 * (f.W + 1)
		pix := v.a.AllocUninit(uint32(stride*(f.H+1)), 16)
		v.img = v.a.Alloc(uint32(unsafe.Sizeof(layout.Image{})), 8)
		*(*layout.Image)(v.a.Memory().Ptr(v.img)) = layout.Image{Pix: pix, W: uint32(f.W), H: uint32(f.H), Video: true}
		n.p.changed()
	}
	p := n.p
	mem := v.a.Memory()
	im := (*layout.Image)(mem.Ptr(v.img))
	stride := 4 * (f.W + 1)
	pix := mem.Slice(im.Pix, uint32(stride*(f.H+1)))
	if im.Alpha != (f.A != nil) {
		im.Alpha = f.A != nil
		n.p.changed()
	}
	kern.VideoToRGBA(pix, stride, f.Y, f.U, f.V, f.YStride, f.CStride, f.W, f.H, f.Chroma, f.Depth, f.Matrix)
	if f.A != nil {
		kern.VideoAlpha(pix, stride, f.A, f.AStride, f.W, f.H)
	}
	for y := range f.H {
		copy(pix[y*stride+4*f.W:y*stride+4*f.W+4], pix[y*stride+4*(f.W-1):])
	}
	copy(pix[f.H*stride:], pix[(f.H-1)*stride:f.H*stride])
	p.videoVer = (p.videoVer + 1) &^ (3 << 30)
	im.Ver = 1<<30 | p.videoVer
	v.changed = true
	if p.list == nil || p.list.Copied {
		p.changed()
		return
	}
	p.repaint = true
}

// VideoPixels is the picture video element n shows, opaque RGBA, w×h,
// rows stride apart; nil if it shows none.
func (n Node) VideoPixels() (pix []byte, w, h, stride int) {
	v := n.p.videos[n.Handle()]
	if v == nil || v.img == 0 {
		return nil, 0, 0, 0
	}
	im := (*layout.Image)(v.a.Memory().Ptr(v.img))
	stride = 4 * (v.w + 1)
	return v.a.Memory().Slice(im.Pix, uint32(stride*v.h)), v.w, v.h, stride
}

// videoImages sets the images of the video elements that show their
// video rather than a poster, as LayoutVideo::GetDisplayMode decides:
// the poster while the show poster flag is set or no frame is
// available, if there is one.
func (p *Page) videoImages(res *layout.Resources, a *pagemem.Arena) {
	if len(p.videos) == 0 || res == nil {
		return
	}
	if res.Images.Cap() == 0 {
		res.Images = pagemem.NewVec[layout.ImageEntry](a, len(p.videos))
	}
	// The entries before sorted is pushed onto are sorted.
	sorted := res.Images.Len()
	for id, v := range p.videos {
		n := p.NodeOf(id)
		if n.p == nil || n.ref() == 0 {
			continue
		}
		ref := n.ref()
		imgs := res.Images.Slice()[:sorted]
		i, found := slices.BinarySearchFunc(imgs, ref, func(e layout.ImageEntry, r dom.Ref) int { return cmp.Compare(e.Node, r) })
		if found && (v.poster || !v.frame) {
			continue
		}
		if v.natW <= 0 || v.natH <= 0 {
			if found {
				imgs[i].Image = 0
			}
			continue
		}
		e := layout.ImageEntry{Node: ref, Video: true, VideoW: int32(v.natW), VideoH: int32(v.natH)}
		if v.frame && v.img != 0 {
			e.Image = v.img
		}
		if found {
			imgs[i] = e
			continue
		}
		res.Images.Push(e)
	}
	if res.Images.Len() > sorted {
		slices.SortFunc(res.Images.Slice(), func(a, b layout.ImageEntry) int { return cmp.Compare(a.Node, b.Node) })
	}
}

// dropVideos frees the pictures of the video elements of handles dead.
func (p *Page) dropVideos(dead []uint32) {
	for _, id := range dead {
		if v := p.videos[id]; v != nil {
			v.a.Reset()
			delete(p.videos, id)
		}
	}
}
