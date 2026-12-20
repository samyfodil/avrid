package gpu

import (
	"github.com/gogpu/gputypes"
	"github.com/gogpu/wgpu"
)

// Stencil operations.
const (
	Keep     = 0x1E00
	Replace  = 0x1E01
	Incr     = 0x1E02
	Decr     = 0x1E03
	Invert   = 0x150A
	IncrWrap = 0x8507
	DecrWrap = 0x8508
)

var stencilOps = map[uint32]gputypes.StencilOperation{Keep: gputypes.StencilOperationKeep, Zero: gputypes.StencilOperationZero,
	Replace: gputypes.StencilOperationReplace, Incr: gputypes.StencilOperationIncrementClamp, Decr: gputypes.StencilOperationDecrementClamp,
	Invert: gputypes.StencilOperationInvert, IncrWrap: gputypes.StencilOperationIncrementWrap, DecrWrap: gputypes.StencilOperationDecrementWrap}

// A stencilFace is the stencil state of front or back faces.
type stencilFace struct {
	fn                         uint32
	ref                        int32
	valueMask, writeMask       uint32
	fail, depthFail, depthPass uint32
}

var defaultStencil = stencilFace{fn: Always, valueMask: ^uint32(0), writeMask: ^uint32(0), fail: Keep, depthFail: Keep, depthPass: Keep}

// faces are the indices into GL.stencil of the faces face names.
func faces(face uint32) []int {
	switch face {
	case Front:
		return []int{0}
	case Back:
		return []int{1}
	}
	return []int{0, 1}
}

// StencilFunc sets the stencil test of face.
func (g *GL) StencilFunc(face, fn uint32, ref int32, mask uint32) {
	for _, i := range faces(face) {
		g.stencil[i].fn, g.stencil[i].ref, g.stencil[i].valueMask = fn, ref, mask
	}
}

// StencilOp sets what the stencil test of face does to the stencil.
func (g *GL) StencilOp(face, fail, depthFail, depthPass uint32) {
	for _, i := range faces(face) {
		g.stencil[i].fail, g.stencil[i].depthFail, g.stencil[i].depthPass = fail, depthFail, depthPass
	}
}

// StencilMask sets which bits of the stencil face writes.
func (g *GL) StencilMask(face, mask uint32) {
	for _, i := range faces(face) {
		g.stencil[i].writeMask = mask
	}
}

// ClearStencil sets the value Clear clears the stencil to.
func (g *GL) ClearStencil(s int32) { g.clearStencil = s }

// stencilOn is whether draws into t test the stencil.
func (g *GL) stencilOn(t target) bool {
	return g.caps[StencilTest] && t.depth != nil && t.depthFormat.HasStencil()
}

// stencilState is the pipeline's stencil state of g's stencil test.
func (g *GL) stencilState(ds *wgpu.DepthStencilState) {
	face := func(s stencilFace) wgpu.StencilFaceState {
		return wgpu.StencilFaceState{Compare: compareFn[s.fn], FailOp: stencilOps[s.fail], DepthFailOp: stencilOps[s.depthFail],
			PassOp: stencilOps[s.depthPass]}
	}
	ds.StencilFront, ds.StencilBack = face(g.stencil[0]), face(g.stencil[1])
	ds.StencilReadMask, ds.StencilWriteMask = g.stencil[0].valueMask&0xFF, g.stencil[0].writeMask&0xFF
}

// stencilRef is the reference value of g's stencil test, clamped to the
// stencil's 8 bits as GL clamps it.
func (g *GL) stencilRef() uint32 { return uint32(min(max(g.stencil[0].ref, 0), 255)) }

// DepthStencilBits are the bits of depth and stencil the framebuffer
// drawn to has.
func (g *GL) DepthStencilBits() (depth, stencil int) {
	if g.fb == 0 {
		if g.attrs.Depth {
			depth = 24
		}
		if g.attrs.Stencil {
			stencil = 8
		}
		return depth, stencil
	}
	f := g.framebuffers[g.fb]
	if f == nil {
		return 0, 0
	}
	if f.depth != (fbAttachment{}) {
		depth, _ = formatBits(g.attachmentFormat(f.depth))
	}
	if f.stencil != (fbAttachment{}) {
		_, stencil = formatBits(g.attachmentFormat(f.stencil))
	}
	return depth, stencil
}

// AttachmentBits are the bits of depth and stencil of the format of
// what is at attachment of the framebuffer bound to target.
func (g *GL) AttachmentBits(target, attachment uint32) (depth, stencil int) {
	id, ok := g.boundFB(target)
	f := g.framebuffers[id]
	if !ok || f == nil {
		return 0, 0
	}
	switch attachment {
	case DepthAttachment, DepthStencilAttachment:
		return formatBits(g.attachmentFormat(f.depth))
	case StencilAttachment:
		return formatBits(g.attachmentFormat(f.stencil))
	}
	return 0, 0
}

func (g *GL) attachmentFormat(a fbAttachment) uint32 {
	if a.tex != 0 {
		if t := g.textures[a.tex]; t != nil {
			return t.ifmt
		}
	} else if r := g.renderbuffers[a.rb]; r != nil {
		return r.ifmt
	}
	return 0
}

// formatBits are the bits of depth and stencil sized format ifmt has.
func formatBits(ifmt uint32) (depth, stencil int) {
	switch ifmt {
	case DepthComponent16:
		return 16, 0
	case DepthComponent24:
		return 24, 0
	case DepthComponent32F:
		return 32, 0
	case Depth24Stencil8:
		return 24, 8
	case Depth32FStencil8:
		return 32, 8
	case StencilIndex8:
		return 0, 8
	}
	return 0, 0
}
