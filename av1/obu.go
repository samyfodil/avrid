package av1

// Tile is the coded data of a tile of a frame.
type Tile struct {
	Row, Col int
	Data     []byte
	// Off is where Data starts in the data given to Parse.
	Off int
}

// Frame is a frame a stream completes: one to decode, or a reference
// frame shown again (ShowExisting).
type Frame struct {
	// Header is the frame's header; for ShowExisting, the header of the
	// frame shown, as dav1d outputs it.
	Header       *FrameHeader
	ShowExisting bool
	Slot         int // the slot ShowExisting shows
	Tiles        []Tile
	// TemporalUnit counts the stream's temporal units, as dav1d's
	// temporal_unit does, and Highest is whether the frame is of the
	// highest spatial layer of the operating point: dav1d outputs only
	// those, or the last frame shown of a temporal unit without one.
	TemporalUnit int
	Highest      bool
	// NewSequence is set on the first frame after a sequence header
	// unlike the one before, which dropped the reference frames.
	NewSequence bool
}

// ContentLight and MasteringDisplay are HDR metadata OBUs (5.8.3, 5.8.4).
type ContentLight struct{ MaxCLL, MaxFALL int }

type MasteringDisplay struct {
	Primaries        [3][2]int
	WhitePoint       [2]int
	MaxLuma, MinLuma uint32
}

// Parser parses an AV1 stream of low-overhead OBUs (Section 5), keeping the
// headers of the reference frames its frames refer to. It parses the
// OBUs of operating point 0, as dav1d does by default.
type Parser struct {
	Seq    SequenceHeader
	HasSeq bool
	// MaxPixels, if set, refuses larger frames, as dav1d's
	// frame_size_limit.
	MaxPixels int

	CLL     ContentLight
	HasCLL  bool
	MDCV    MasteringDisplay
	HasMDCV bool

	opIdc         int
	maxSpatialID  int
	refs          [numRefFrames]FrameHeader
	refOK         [numRefFrames]bool
	hdr           FrameHeader
	inFrame       bool // a frame header awaits its tiles
	nTiles        int
	tiles         []Tile
	frame         Frame
	newSeq        bool
	tu            int
	tuSpatialID   int
	tuDelimiter   bool
	calls, tuCall int

	// onHeader, if set, is given each frame header parsed and its length
	// in bits.
	onHeader func(h *FrameHeader, bits int)
}

// Reset forgets the stream: the sequence header and the references.
func (p *Parser) Reset() {
	tiles := p.tiles[:0]
	*p = Parser{MaxPixels: p.MaxPixels, tiles: tiles}
}

// Ref is the header of the frame in reference slot i, nil if there is
// none.
func (p *Parser) Ref(i int) *FrameHeader {
	if !p.refOK[i] {
		return nil
	}
	return &p.refs[i]
}

// Parse parses the OBUs of data, a temporal unit, and calls fn with each
// frame they complete, in decode order. After fn returns, the frame's
// header takes the reference slots it refreshes; if fn fails, those
// slots are emptied, as dav1d empties them when a frame fails to decode,
// and Parse returns the error.
func (p *Parser) Parse(data []byte, fn func(*Frame) error) error {
	p.calls++
	off := 0
	for off < len(data) {
		n, err := p.parseOBU(data, off, fn)
		if err != nil {
			p.inFrame = false
			return err
		}
		off += n
	}
	return nil
}

// parseOBU parses the OBU at data[off:] as dav1d_parse_obus does, and
// gives its size.
func (p *Parser) parseOBU(data []byte, off int, fn func(*Frame) error) (int, error) {
	var r bitReader
	r.init(data[off:])
	r.bit() // obu_forbidden_bit, which dav1d checks only in strict mode
	typ := r.fi(4)
	ext := r.flag()
	hasSize := r.flag()
	r.bit()
	tid, sid := 0, 0
	if ext {
		tid = r.fi(3)
		sid = r.fi(2)
		r.f(3)
	}
	hdrLen := r.pos >> 3
	size := len(data) - off - hdrLen
	if hasSize {
		n, ok := r.leb128()
		hdrLen = r.pos >> 3
		if !ok || n > uint64(len(data)-off-hdrLen) {
			return 0, ErrFormat
		}
		size = int(n)
	}
	if r.over {
		return 0, ErrFormat
	}
	start := off + hdrLen
	body := data[start : start+size]
	total := hdrLen + size
	if typ != obuSequenceHeader && typ != obuTemporalDelimiter && ext && p.opIdc != 0 {
		if p.opIdc>>tid&1 == 0 || p.opIdc>>(sid+8)&1 == 0 {
			return total, nil
		}
	}
	switch typ {
	case obuSequenceHeader:
		var s SequenceHeader
		if err := parseSequenceHeader(&s, body); err != nil {
			return 0, err
		}
		if p.HasSeq && s == p.Seq {
			break
		}
		p.opIdc = s.OperatingPoints[0].IDC
		p.maxSpatialID = 0
		if m := p.opIdc >> 8; m != 0 {
			for m > 1 {
				m >>= 1
				p.maxSpatialID++
			}
		}
		if p.HasSeq && !sameSequence(&s, &p.Seq) {
			if p.inFrame {
				p.inFrame = false
				p.Seq = s
				return 0, ErrFormat
			}
			p.refOK = [numRefFrames]bool{}
			p.HasCLL, p.HasMDCV = false, false
			p.tu++
			p.newSeq = true
		} else if !p.HasSeq {
			p.newSeq = true
		}
		p.Seq, p.HasSeq = s, true
	case obuRedundantFrameHeader, obuFrame, obuFrameHeader:
		if typ == obuRedundantFrameHeader && p.inFrame {
			break
		}
		if !p.HasSeq {
			return 0, ErrNoSequence
		}
		if p.inFrame {
			// A new frame before the last had all its tiles: dav1d's
			// incomplete_frame.
			return 0, ErrFormat
		}
		h := &p.hdr
		*h = FrameHeader{TemporalID: tid, SpatialID: sid}
		r.init(body)
		if err := p.parseFrameHeader(&r, h); err != nil {
			return 0, err
		}
		if p.onHeader != nil {
			p.onHeader(h, r.pos)
		}
		if typ != obuFrame {
			r.bit()
			if r.over {
				return 0, ErrFormat
			}
		}
		p.updateTemporalUnit(h)
		if p.MaxPixels > 0 && h.UpscaledWidth*h.FrameHeight > p.MaxPixels {
			return 0, ErrTooLarge
		}
		p.inFrame, p.nTiles = true, 0
		p.tiles = p.tiles[:0]
		if typ != obuFrame {
			break
		}
		if h.ShowExistingFrame {
			p.inFrame = false
			return 0, ErrFormat
		}
		r.byteAlign()
		if err := p.tileGroup(&r, body, start); err != nil {
			return 0, err
		}
	case obuTileGroup:
		if !p.inFrame {
			return 0, ErrFormat
		}
		r.init(body)
		if err := p.tileGroup(&r, body, start); err != nil {
			return 0, err
		}
	case obuMetadata:
		r.init(body)
		p.metadata(&r)
	case obuTemporalDelimiter:
		p.tu++
		p.tuSpatialID = 0
		p.tuDelimiter = true
	}
	if !p.inFrame {
		return total, nil
	}
	h := &p.hdr
	if h.ShowExistingFrame {
		p.inFrame = false
		i := h.FrameToShowMapIdx
		if !p.refOK[i] {
			return 0, ErrFormat
		}
		p.frame = Frame{Header: &p.refs[i], ShowExisting: true, Slot: i, TemporalUnit: p.tu,
			Highest: h.SpatialID >= p.maxSpatialID, NewSequence: p.takeNewSeq()}
		if err := fn(&p.frame); err != nil {
			return 0, err
		}
		if p.refs[i].FrameType == KeyFrame {
			for j := range p.refs {
				if j != i {
					p.refs[j], p.refOK[j] = p.refs[i], true
				}
			}
		}
		return total, nil
	}
	if p.nTiles < h.Tile.Cols*h.Tile.Rows {
		return total, nil
	}
	p.inFrame = false
	p.frame = Frame{Header: h, Tiles: p.tiles, TemporalUnit: p.tu, Highest: h.SpatialID >= p.maxSpatialID,
		NewSequence: p.takeNewSeq()}
	err := fn(&p.frame)
	for i := range numRefFrames {
		if h.RefreshFrameFlags>>i&1 == 0 {
			continue
		}
		if err != nil {
			p.refOK[i] = false
			continue
		}
		p.refs[i], p.refOK[i] = *h, true
	}
	if err != nil {
		return 0, err
	}
	return total, nil
}

func (p *Parser) takeNewSeq() bool {
	n := p.newSeq
	p.newSeq = false
	return n
}

// sameSequence reports whether two sequence headers start the same coded
// video sequence: they may differ only in their operating parameters
// (7.5), as dav1d compares them.
func sameSequence(a, b *SequenceHeader) bool {
	x, y := *a, *b
	for i := range x.OperatingPoints {
		for _, o := range []*OperatingPoint{&x.OperatingPoints[i], &y.OperatingPoints[i]} {
			o.DecoderBufferDelay, o.EncoderBufferDelay, o.LowDelayMode = 0, 0, false
		}
	}
	return x == y
}

// updateTemporalUnit is dav1d's update_temporal_unit, each call to Parse
// taking the place of a new timestamp.
func (p *Parser) updateTemporalUnit(h *FrameHeader) {
	if h.SpatialID < p.tuSpatialID || !p.tuDelimiter && p.calls != p.tuCall {
		p.tu++
		p.tuCall = p.calls
		p.tuDelimiter = false
	}
	p.tuSpatialID = h.SpatialID
	if h.ShowFrame || h.ShowExistingFrame {
		p.tuSpatialID++
	}
}

// tileGroup reads a tile group (5.11.1) and splits it into tiles, as
// dav1d's parse_tile_hdr and dav1d_decode_frame_init do.
func (p *Parser) tileGroup(r *bitReader, body []byte, base int) error {
	t := &p.hdr.Tile
	n := t.Cols * t.Rows
	first, last := 0, n-1
	if n > 1 && r.flag() {
		bits := t.ColsLog2 + t.RowsLog2
		first, last = r.fi(bits), r.fi(bits)
	}
	r.byteAlign()
	if r.over || first > last || first != p.nTiles || last >= n {
		return ErrFormat
	}
	pos := r.pos >> 3
	data := body[pos:]
	off := base + pos
	for i := first; i <= last; i++ {
		size := len(data)
		if i != last {
			b := t.SizeBytes
			if b > len(data) {
				return ErrFormat
			}
			size = 0
			for k := range b {
				size |= int(data[k]) << (8 * k)
			}
			size++
			data, off = data[b:], off+b
			if size > len(data) {
				return ErrFormat
			}
		}
		p.tiles = append(p.tiles, Tile{Row: i / t.Cols, Col: i % t.Cols, Data: data[:size], Off: off})
		data, off = data[size:], off+size
	}
	p.nTiles = last + 1
	return nil
}

// metadata reads the HDR metadata OBUs, as dav1d keeps them for the
// frames that follow.
func (p *Parser) metadata(r *bitReader) {
	typ, ok := r.leb128()
	if !ok {
		return
	}
	switch typ {
	case 1: // METADATA_TYPE_HDR_CLL
		c := ContentLight{MaxCLL: r.fi(16), MaxFALL: r.fi(16)}
		if !r.over {
			p.CLL, p.HasCLL = c, true
		}
	case 2: // METADATA_TYPE_HDR_MDCV
		var m MasteringDisplay
		for i := range 3 {
			m.Primaries[i][0] = r.fi(16)
			m.Primaries[i][1] = r.fi(16)
		}
		m.WhitePoint[0] = r.fi(16)
		m.WhitePoint[1] = r.fi(16)
		m.MaxLuma = r.f(32)
		m.MinLuma = r.f(32)
		if !r.over {
			p.MDCV, p.HasMDCV = m, true
		}
	}
}
