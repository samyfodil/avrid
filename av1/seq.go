package av1

// OperatingPoint is an operating point of a sequence header (5.5.1).
type OperatingPoint struct {
	IDC                 int // operating_point_idc
	Level               int // seq_level_idx
	Tier                int
	DecoderParams       bool
	DecoderBufferDelay  uint32
	EncoderBufferDelay  uint32
	LowDelayMode        bool
	DisplayParams       bool
	InitialDisplayDelay int // initial_display_delay_minus_1 + 1, 10 if absent
}

// ColorConfig is a sequence header's color_config (5.5.2).
type ColorConfig struct {
	BitDepth             int
	Mono                 bool
	ColorDescription     bool
	Primaries            int // 2 (unspecified) where not described
	Transfer             int
	Matrix               int
	FullRange            bool
	SubX, SubY           int
	ChromaSamplePosition int
	SeparateUVDeltaQ     bool
}

// SequenceHeader is a sequence header OBU (5.5).
type SequenceHeader struct {
	Profile                   int
	StillPicture              bool
	ReducedStillPictureHeader bool

	TimingInfo            bool
	NumUnitsInDisplayTick uint32
	TimeScale             uint32
	EqualPictureInterval  bool
	NumTicksPerPicture    uint32

	DecoderModelInfo            bool
	BufferDelayLength           int
	NumUnitsInDecodingTick      uint32
	BufferRemovalTimeLength     int
	FramePresentationTimeLength int

	InitialDisplayDelayPresent bool
	OperatingPoints            [32]OperatingPoint
	NumOperatingPoints         int

	FrameWidthBits, FrameHeightBits int
	MaxFrameWidth, MaxFrameHeight   int

	FrameIDNumbers     bool
	DeltaFrameIDLength int // delta_frame_id_length_minus_2 + 2
	FrameIDLength      int // additional_frame_id_length_minus_1 + 1 + DeltaFrameIDLength

	Use128                   bool
	EnableFilterIntra        bool
	EnableIntraEdgeFilter    bool
	EnableInterintraCompound bool
	EnableMaskedCompound     bool
	EnableWarpedMotion       bool
	EnableDualFilter         bool
	EnableOrderHint          bool
	EnableJntComp            bool
	EnableRefFrameMvs        bool
	// SeqForceScreenContentTools and SeqForceIntegerMv are 0, 1 or
	// selectScreenContentTools / selectIntegerMv.
	SeqForceScreenContentTools int
	SeqForceIntegerMv          int
	OrderHintBits              int
	EnableSuperres             bool
	EnableCdef                 bool
	EnableRestoration          bool
	Color                      ColorConfig
	FilmGrainParamsPresent     bool
}

const (
	selectScreenContentTools = 2
	selectIntegerMv          = 2
)

// parseSequenceHeader reads a sequence header OBU as dav1d's
// parse_seq_hdr does: it refuses what dav1d refuses outside its strict
// mode, and takes the trailing bits without checking them.
func parseSequenceHeader(s *SequenceHeader, b []byte) error {
	var r bitReader
	r.init(b)
	*s = SequenceHeader{}
	s.Profile = r.fi(3)
	if s.Profile > 2 {
		return ErrFormat
	}
	s.StillPicture = r.flag()
	s.ReducedStillPictureHeader = r.flag()
	if s.ReducedStillPictureHeader && !s.StillPicture {
		return ErrFormat
	}
	if s.ReducedStillPictureHeader {
		s.NumOperatingPoints = 1
		s.OperatingPoints[0].Level = r.fi(5)
		s.OperatingPoints[0].InitialDisplayDelay = 10
	} else {
		s.TimingInfo = r.flag()
		if s.TimingInfo {
			s.NumUnitsInDisplayTick = r.f(32)
			s.TimeScale = r.f(32)
			s.EqualPictureInterval = r.flag()
			if s.EqualPictureInterval {
				v, ok := r.uvlc()
				if !ok || v == 0xffffffff {
					return ErrFormat
				}
				s.NumTicksPerPicture = v + 1
			}
			s.DecoderModelInfo = r.flag()
			if s.DecoderModelInfo {
				s.BufferDelayLength = r.fi(5) + 1
				s.NumUnitsInDecodingTick = r.f(32)
				s.BufferRemovalTimeLength = r.fi(5) + 1
				s.FramePresentationTimeLength = r.fi(5) + 1
			}
		}
		s.InitialDisplayDelayPresent = r.flag()
		s.NumOperatingPoints = r.fi(5) + 1
		for i := range s.NumOperatingPoints {
			op := &s.OperatingPoints[i]
			op.IDC = r.fi(12)
			if op.IDC != 0 && (op.IDC&0xff == 0 || op.IDC&0xf00 == 0) {
				return ErrFormat
			}
			op.Level = r.fi(5)
			if op.Level > 7 {
				op.Tier = r.bit()
			}
			if s.DecoderModelInfo {
				op.DecoderParams = r.flag()
				if op.DecoderParams {
					op.DecoderBufferDelay = r.f(s.BufferDelayLength)
					op.EncoderBufferDelay = r.f(s.BufferDelayLength)
					op.LowDelayMode = r.flag()
				}
			}
			if s.InitialDisplayDelayPresent {
				op.DisplayParams = r.flag()
			}
			op.InitialDisplayDelay = 10
			if op.DisplayParams {
				op.InitialDisplayDelay = r.fi(4) + 1
			}
		}
	}
	s.FrameWidthBits = r.fi(4) + 1
	s.FrameHeightBits = r.fi(4) + 1
	s.MaxFrameWidth = r.fi(s.FrameWidthBits) + 1
	s.MaxFrameHeight = r.fi(s.FrameHeightBits) + 1
	if !s.ReducedStillPictureHeader {
		s.FrameIDNumbers = r.flag()
		if s.FrameIDNumbers {
			s.DeltaFrameIDLength = r.fi(4) + 2
			s.FrameIDLength = r.fi(3) + s.DeltaFrameIDLength + 1
		}
	}
	s.Use128 = r.flag()
	s.EnableFilterIntra = r.flag()
	s.EnableIntraEdgeFilter = r.flag()
	if s.ReducedStillPictureHeader {
		s.SeqForceScreenContentTools = selectScreenContentTools
		s.SeqForceIntegerMv = selectIntegerMv
	} else {
		s.EnableInterintraCompound = r.flag()
		s.EnableMaskedCompound = r.flag()
		s.EnableWarpedMotion = r.flag()
		s.EnableDualFilter = r.flag()
		s.EnableOrderHint = r.flag()
		if s.EnableOrderHint {
			s.EnableJntComp = r.flag()
			s.EnableRefFrameMvs = r.flag()
		}
		if r.flag() {
			s.SeqForceScreenContentTools = selectScreenContentTools
		} else {
			s.SeqForceScreenContentTools = r.bit()
		}
		s.SeqForceIntegerMv = selectIntegerMv
		if s.SeqForceScreenContentTools != 0 {
			if !r.flag() {
				s.SeqForceIntegerMv = r.bit()
			}
		}
		if s.EnableOrderHint {
			s.OrderHintBits = r.fi(3) + 1
		}
	}
	s.EnableSuperres = r.flag()
	s.EnableCdef = r.flag()
	s.EnableRestoration = r.flag()
	if err := parseColorConfig(s, &r); err != nil {
		return err
	}
	s.FilmGrainParamsPresent = r.flag()
	// trailing_one_bit
	r.bit()
	if r.over {
		return ErrFormat
	}
	return nil
}

// Color values of H.273 the color config tests.
const (
	cpBT709       = 1
	cpUnspecified = 2
	tcSRGB        = 13
	mcIdentity    = 0
)

func parseColorConfig(s *SequenceHeader, r *bitReader) error {
	c := &s.Color
	c.BitDepth = 8
	if r.flag() {
		c.BitDepth = 10
		if s.Profile == 2 && r.flag() {
			c.BitDepth = 12
		}
	}
	if s.Profile != 1 {
		c.Mono = r.flag()
	}
	c.ColorDescription = r.flag()
	c.Primaries, c.Transfer, c.Matrix = cpUnspecified, cpUnspecified, cpUnspecified
	if c.ColorDescription {
		c.Primaries = r.fi(8)
		c.Transfer = r.fi(8)
		c.Matrix = r.fi(8)
	}
	switch {
	case c.Mono:
		c.FullRange = r.flag()
		c.SubX, c.SubY = 1, 1
		return nil
	case c.Primaries == cpBT709 && c.Transfer == tcSRGB && c.Matrix == mcIdentity:
		c.FullRange = true
		if s.Profile != 1 && !(s.Profile == 2 && c.BitDepth == 12) {
			return ErrFormat
		}
	default:
		c.FullRange = r.flag()
		switch s.Profile {
		case 0:
			c.SubX, c.SubY = 1, 1
		case 2:
			if c.BitDepth == 12 {
				c.SubX = r.bit()
				if c.SubX != 0 {
					c.SubY = r.bit()
				}
			} else {
				c.SubX = 1
			}
		}
		if c.SubX != 0 && c.SubY != 0 {
			c.ChromaSamplePosition = r.fi(2)
		}
	}
	c.SeparateUVDeltaQ = r.flag()
	return nil
}
