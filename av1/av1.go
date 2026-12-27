// Package av1 decodes AV1 (AV1 Bitstream & Decoding Process Specification,
// version 1.0.0 with errata 1) as dav1d, which Chrome decodes it with,
// does. Parser reads a stream's OBUs into frame headers and tiles, for the
// software decoder and for hardware ones.
package av1

import "errors"

var (
	// ErrFormat is data that is not AV1 or breaks its rules where dav1d
	// refuses it.
	ErrFormat = errors.New("av1: invalid data")
	// ErrUnsupported is a stream dav1d does not decode.
	ErrUnsupported = errors.New("av1: unsupported stream")
	// ErrTooLarge is a frame larger than the decoder takes.
	ErrTooLarge = errors.New("av1: frame too large")
	// ErrNoSequence is a frame before any sequence header, which dav1d
	// refuses and Chrome's hardware decoders skip.
	ErrNoSequence = errors.New("av1: frame without a sequence header")
)

// OBU types (6.2.2).
const (
	obuSequenceHeader       = 1
	obuTemporalDelimiter    = 2
	obuFrameHeader          = 3
	obuTileGroup            = 4
	obuMetadata             = 5
	obuFrame                = 6
	obuRedundantFrameHeader = 7
	obuTileList             = 8
	obuPadding              = 15
)

// Frame types (6.8.2).
const (
	KeyFrame       = 0
	InterFrame     = 1
	IntraOnlyFrame = 2
	SwitchFrame    = 3
)

// Reference frames (6.10.24): Intra is 0, Last to Altref 1 to 7.
const (
	IntraFrame   = 0
	LastFrame    = 1
	Last2Frame   = 2
	Last3Frame   = 3
	GoldenFrame  = 4
	BwdrefFrame  = 5
	Altref2Frame = 6
	AltrefFrame  = 7
)

const (
	numRefFrames    = 8
	refsPerFrame    = 7
	maxSegments     = 8
	segLvlMax       = 8
	maxTileCols     = 64
	maxTileRows     = 64
	maxTileArea     = 4096 * 2304
	maxTileWidth    = 4096
	primaryRefNone  = 7
	superresNum     = 8
	superresDenMin  = 9
	superresDenBits = 3
)

// Segmentation features (6.8.13).
const (
	SegLvlAltQ = iota
	SegLvlAltLfYV
	SegLvlAltLfYH
	SegLvlAltLfU
	SegLvlAltLfV
	SegLvlRefFrame
	SegLvlSkip
	SegLvlGlobalMv
)

// Interpolation filters (6.8.9).
const (
	FilterEightTap       = 0
	FilterEightTapSmooth = 1
	FilterEightTapSharp  = 2
	FilterBilinear       = 3
	FilterSwitchable     = 4
)

// Tx modes (6.8.21).
const (
	Only4x4       = 0
	TxModeLargest = 1
	TxModeSelect  = 2
)

// Restoration types (6.10.15).
const (
	RestoreNone       = 0
	RestoreWiener     = 1
	RestoreSgrproj    = 2
	RestoreSwitchable = 3
)

// Warped motion types (6.8.17).
const (
	Identity    = 0
	Translation = 1
	RotZoom     = 2
	Affine      = 3
)

// WarpedModelPrecBits is WARPEDMODEL_PREC_BITS.
const WarpedModelPrecBits = 16
