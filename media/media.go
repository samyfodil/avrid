package media

import (
	"errors"
	"math"
)

// Time is a media timestamp or duration in microseconds, as Chrome's
// base::TimeDelta keeps them.
type Time int64

// NoTime is a timestamp a frame or file does not have.
const NoTime Time = math.MinInt64

// Seconds is t in seconds.
func (t Time) Seconds() float64 { return float64(t) / 1e6 }

// Kind is what a track carries.
type Kind uint8

const (
	Video Kind = iota + 1
	Audio
	Text
)

// Track is one stream of a file.
type Track struct {
	Number  int // the container's track number or ID
	Kind    Kind
	Codec   Codec
	Default bool
	Name    string
	Lang    string

	// Video: the size frames show at, their coded size, and the color
	// space the container gives.
	Width, Height  int
	CodedW, CodedH int
	Color          Color
	// Alpha is whether frames may carry an alpha channel, which WebM's
	// AlphaMode tells.
	Alpha bool

	// Audio.
	Rate, Channels, Bits int
	Delay                Time // samples a decoder drops at the start, Opus's pre-skip

	// Private is the codec's configuration: WebM's CodecPrivate, MP4's
	// avcC, esds, dOps or dfLa payload, FLAC's STREAMINFO, from Ogg too,
	// WAV's fmt chunk.
	Private []byte
	// Encrypted is whether frames are encrypted, which nothing here
	// decrypts.
	Encrypted bool

	duration  Time // DefaultDuration, if the container gives one
	scale     int64
	alphaMode uint64
}

// Color is a video's color space as ISO/IEC 23091-2 numbers it, which
// WebM's Colour element and MP4's colr box give; the zero Color is none.
type Color struct {
	Primaries, Transfer, Matrix uint8
	// Range is 1 for limited, 2 for full, 0 if not given.
	Range uint8
}

// Frame is one coded frame of a track.
type Frame struct {
	Track    int // index into the file's tracks
	PTS, DTS Time
	Dur      Time
	Key      bool
	Data     []byte
	// Trim is whether the demuxer has the decoder drop samples of this
	// audio frame, as FFmpeg's demuxers add AV_PKT_DATA_SKIP_SAMPLES to a
	// packet: Skip from its start and Pad from its end, at the track's
	// rate. A LAME tag's encoder delay and padding, Ogg Opus's pre-skip
	// and WebM's DiscardPadding make them.
	Trim      bool
	Skip, Pad uint32
	// Discard is whether the decoder decodes this audio frame only to
	// drop its samples, as AV_PKT_FLAG_DISCARD has it: MP4's frames
	// outside its edits.
	Discard bool
	// Early is how much of Dur is before time 0, where the demuxer gives
	// it: Dur less the duration and negative PTS summed in the
	// container's ticks and rescaled, which is how
	// LegacyAudioFileReader::OnNewFrame counts an AAC frame's duration.
	Early Time
	// Alpha is the frame's alpha channel, coded as the Y plane of a
	// frame of its own: WebM's BlockAdditional of BlockAddID 1.
	Alpha []byte
}

// File is a whole media file, demuxed.
type File struct {
	Container string
	Tracks    []Track
	Frames    []Frame
	// Duration is the duration Chrome reports, NoTime when unknown
	// (a live stream).
	Duration Time
	// Start is the earliest timestamp, which the timeline starts at.
	Start Time
}

// ErrFormat is a file in no format this package reads, or one broken
// beyond reading.
var ErrFormat = errors.New("media: unknown or malformed format")

// Open demuxes file b, recognizing its container by its bytes, as
// FFmpeg's probing does for Chrome.
func Open(b []byte) (f *File, err error) {
	defer func() {
		if recover() != nil {
			f, err = nil, ErrFormat
		}
	}()
	switch {
	case len(b) >= 4 && b[0] == 0x1A && b[1] == 0x45 && b[2] == 0xDF && b[3] == 0xA3:
		return openWebM(b)
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE":
		return openWAV(b)
	case len(b) >= 8 && isoBox(string(b[4:8])):
		return openMP4(b)
	case len(b) >= 4 && string(b[:4]) == "OggS":
		return openOgg(b)
	case len(b) >= 4 && string(b[id3v2End(b):min(len(b), id3v2End(b)+4)]) == "fLaC":
		return openFLAC(b)
	case sniffADTS(b):
		return openADTS(b)
	case sniffMP3(b):
		return openMP3(b)
	}
	return nil, ErrFormat
}

// finish sets f's duration and start, as FFmpegDemuxer::OnFindStreamInfoDone
// has them: the later of the container's duration and streams, the
// longest of the streams that give theirs; NoTime when the container
// gives none. The timeline starts at the earliest frame, or 0 if that is
// before 0.
func (f *File) finish(container, streams Time) {
	start := NoTime
	for _, fr := range f.Frames {
		if fr.PTS != NoTime && (start == NoTime || fr.PTS < start) {
			start = fr.PTS
		}
	}
	f.Start = max(start, 0)
	if container == NoTime {
		f.Duration = NoTime
		return
	}
	f.Duration = max(container, streams)
}

// isoBox is whether typ is a box an MP4 file starts with.
func isoBox(typ string) bool {
	switch typ {
	case "ftyp", "moov", "mdat", "free", "skip", "wide", "styp", "moof", "pnot":
		return true
	}
	return false
}

// Plays is whether Chrome on Linux decodes c: a track in a codec it does
// not is left out of the file, as FFmpegDemuxer leaves it.
func (c Codec) Plays() bool {
	switch c {
	case invalidCodec, HEVC, DolbyVision, AC3, EAC3, MPEG4XHEAAC, DTS, DTSE, DTSXP2, AC4, Theora:
		return false
	}
	return true
}

// rescaleRnd is a*b/c rounded to nearest, halves away from zero, as
// av_rescale_rnd gives it with AV_ROUND_NEAR_INF for b and c that fit in
// 31 bits: math.MinInt64 where it overflows.
func rescaleRnd(a, b, c int64) int64 {
	if c <= 0 || b < 0 {
		return math.MinInt64
	}
	if a < 0 {
		return -rescaleRnd(-max(a, -math.MaxInt64), b, c)
	}
	r := c / 2
	if a <= math.MaxInt32 {
		return (a*b + r) / c
	}
	ad, a2 := a/c, (a%c*b+r)/c
	if ad >= math.MaxInt32 && b != 0 && ad > (math.MaxInt64-a2)/b {
		return math.MinInt64
	}
	return ad*b + a2
}
