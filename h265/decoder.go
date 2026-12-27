package h265

import (
	"cmp"
	"errors"
	"slices"
)

// An Accelerator decodes a Decoder's pictures, as H265Decoder's
// H265Accelerator does: the Decoder parses the stream, keeps the
// references and gives the pictures in output order, and the Accelerator
// decodes each picture's slice segments into the surface it keeps for
// the picture's slot.
type Accelerator interface {
	// StartFrame starts a picture, after its first slice segment header,
	// as SubmitFrameMetadata does.
	StartFrame(p *PictureParams) error
	// Slice decodes a slice segment of it, as SubmitSlice does.
	Slice(p *PictureParams, s *SliceParams) error
	// EndFrame ends it, as SubmitDecode does.
	EndFrame() error
}

// MaxSlots is how many pictures a Decoder keeps, the slots a PicRef names:
// a full decoded picture buffer, the picture being decoded, and those it
// gave since it was last asked to decode.
const MaxSlots = 34

// PicRef is a picture as the one decoded or a reference, as VAPictureHEVC
// describes one.
type PicRef struct {
	Slot int
	POC  int32
	// LongTerm is set for a long-term reference, and StCurrBefore,
	// StCurrAfter and LtCurr for one in those sets of the picture.
	LongTerm                          bool
	StCurrBefore, StCurrAfter, LtCurr bool
}

// PictureParams are what an accelerator needs of a picture: its
// parameter sets and the decoder's state for it.
type PictureParams struct {
	SPS *SPS
	PPS *PPS
	Cur PicRef
	// Refs are the pictures of the decoded picture buffer the picture's
	// reference picture set marks, which SliceParams' lists index.
	Refs    []PicRef
	NALType int
	IRAP    bool
	// StRPSBits is the bits of the short-term reference picture set the
	// first slice segment header has of its own, 0 for one of the SPS's.
	StRPSBits int
}

// SliceParams are a slice segment's.
type SliceParams struct {
	Header *SliceHeader
	// NAL is the slice segment's NAL unit, from its header, with its
	// emulation prevention bytes.
	NAL []byte
	// RefPicList is the slice's reference picture lists (8.3.4), as
	// indexes in PictureParams.Refs, -1 where a picture is missing.
	RefPicList [2][16]int
}

// Frame is a picture the decoder gave.
type Frame struct {
	Slot int
	Tag  int64
	POC  int32
	// X, Y, W and H are the conformance window.
	X, Y, W, H   int
	BitDepth     int
	ChromaFormat int
	Colour       Colour
	HDR          HDR
}

const (
	refUnused = iota
	refStCurrBefore
	refStCurrAfter
	refStFoll
	refLtCurr
	refLtFoll
)

type picture struct {
	slot          int
	poc           int32
	pocLsb        int
	pocMsb        int32
	ref           int
	output, done  bool // PicOutputFlag, and given
	latency       int
	tag           int64
	nalType       int
	irap          bool
	noRaslOutput  bool
	first         bool
	noOutputPrior bool
	validTid0     bool
	dropped       bool // a RASL picture not decoded
	sps           *SPS
	hdr           HDR
}

func (p *picture) longTerm() bool { return p.ref == refLtCurr || p.ref == refLtFoll }

// Decoder parses an H.265 stream and has its Accel decode the pictures.
type Decoder struct {
	Accel  Accelerator
	nalLen int
	sps    [16]*SPS
	pps    [64]*PPS
	pics   [MaxSlots]picture
	used   [MaxSlots]bool
	dpb    []*picture
	cur    *picture
	last   *SliceHeader // the current picture's last slice segment header
	curSPS *SPS
	curPPS *PPS
	params PictureParams
	refs   []*picture // the pictures params.Refs are
	// The reference picture sets of the current picture.
	stBefore, stAfter, ltCurr []*picture
	// The stream's state.
	prevTid0       bool
	prevLsb        int
	prevMsb        int32
	first          bool
	noRaslOutput   bool
	afterReset     bool
	active         bool
	size           [2]int
	dpbSize        int
	profile, depth int
	chroma         int
	hdr            HDR
	out            []Frame
	started        bool
}

// Configure sets up d for the samples of a track with HEVC decoder
// configuration record hvcC: their NAL units' lengths, and the parameter
// sets it has.
func (d *Decoder) Configure(hvcC []byte) error {
	size, units, ok := parseHvcC(hvcC)
	if !ok {
		return ErrStream
	}
	d.Reset()
	d.started = true
	d.nalLen = size
	for _, u := range units {
		h, ok := parseNALHeader(u)
		if !ok || h.layer != 0 {
			continue
		}
		if _, err := d.paramSet(h, u); err != nil {
			return err
		}
	}
	return nil
}

// paramSet keeps a parameter set, giving the PPS it is.
func (d *Decoder) paramSet(h nalHeader, nal []byte) (*PPS, error) {
	switch h.typ {
	case SpsNut:
		s, err := parseSPS(nal[2:])
		if err != nil {
			return nil, err
		}
		d.sps[s.ID] = s
	case PpsNut:
		p, err := parsePPS(nal[2:])
		if err != nil {
			return nil, err
		}
		d.pps[p.ID] = p
		return p, nil
	case SeiPre:
		parseSEI(nal[2:], &d.hdr)
	}
	return nil, nil
}

// Decode parses access unit au, in Annex B format unless Configure gave
// the length of its NAL units, and has the accelerator decode its
// picture; Frames then gives the pictures it completed. The picture is
// tagged tag.
func (d *Decoder) Decode(au []byte, tag int64) error {
	if !d.started {
		d.Reset()
		d.started = true
	}
	d.out = d.out[:0]
	var err error
	ok := nals(au, d.nalLen, func(nal []byte) bool {
		err = d.nal(nal, tag)
		return err == nil
	})
	if err == nil && !ok {
		err = ErrStream
	}
	if err == nil {
		err = d.finishPicture()
	}
	if err != nil {
		d.drop()
	}
	return err
}

// drop abandons the picture being decoded after an error.
func (d *Decoder) drop() {
	if d.cur != nil {
		d.remove(d.cur)
		d.cur = nil
	}
	d.last = nil
}

func (d *Decoder) nal(nal []byte, tag int64) error {
	h, ok := parseNALHeader(nal)
	if !ok {
		return ErrStream
	}
	if h.layer != 0 {
		return nil
	}
	switch t := h.typ; {
	case t <= RaslR || t >= BlaWLP && t <= CraNut:
		return d.slice(nal, h, tag)
	case t == VpsNut:
		return d.finishPicture()
	case t == SpsNut || t == PpsNut:
		if err := d.finishPicture(); err != nil {
			return err
		}
		p, err := d.paramSet(h, nal)
		if err != nil {
			return err
		}
		// H265Decoder takes the first PPS's format before an IRAP
		// picture does.
		if p != nil && !d.active && d.sps[p.SPSID] != nil {
			return d.activate(d.sps[p.SPSID])
		}
	case t == EosNut:
		if err := d.finishPicture(); err != nil {
			return err
		}
		d.first = true
	case t == EobNut || t == AudNut || t >= 41 && t <= 44 || t >= 48 && t <= 55:
		return d.finishPicture()
	case t == SeiPre:
		parseSEI(nal[2:], &d.hdr)
	}
	return nil
}

func (d *Decoder) slice(nal []byte, nh nalHeader, tag int64) error {
	h, s, p, err := parseSlice(nal, nh, &d.sps, &d.pps, d.last)
	if errors.Is(err, errNoPS) {
		if d.cur != nil {
			// FinishPrevFrameIfPresent fails a picture that lost a slice.
			return ErrStream
		}
		return nil
	}
	if err != nil {
		return err
	}
	if d.cur == nil && d.afterReset && !h.IRAP() {
		return nil
	}
	if h.FirstSliceSegment {
		if err := d.finishPicture(); err != nil {
			return err
		}
	}
	if d.cur == nil {
		d.afterReset = false
		if h.IRAP() {
			if err := d.activate(s); err != nil {
				return err
			}
		}
		if err := d.startPicture(h, s, p, tag); err != nil {
			return err
		}
	} else if d.last == nil || h.PPSID != d.last.PPSID {
		return ErrStream
	}
	d.last = h
	return d.submitSlice(h, nal)
}

// profileBitDepths is IsValidBitDepth's: the bit depths each
// general_profile_idc allows, by ProfileIDCToVideoCodecProfile.
var profileBitDepths = [12][]int{
	1: {8}, 2: {8, 10}, 3: {8}, 4: {8, 10, 12, 16}, 5: {8, 10, 14, 16},
	6: {8}, 7: {8, 10}, 8: {8}, 9: {8, 10}, 10: {8, 12, 16}, 11: {8, 10, 14},
}

// activate is H265Decoder::ProcessPPS: it checks the SPS's profile and
// bit depth, and where the picture size, the DPB's or the format change,
// gives the pictures held and starts again.
func (d *Decoder) activate(s *SPS) error {
	if s.BitDepthLuma != s.BitDepthChroma || s.ProfileIdc < 1 || s.ProfileIdc > 11 || !slices.Contains(profileBitDepths[s.ProfileIdc], s.BitDepthLuma) {
		return ErrStream
	}
	d.active = true
	if d.size != [2]int{s.Width, s.Height} || d.dpbSize != s.MaxDpbSize || d.profile != s.ProfileIdc || d.depth != s.BitDepthLuma || d.chroma != s.ChromaFormatIdc {
		d.flush()
		d.size, d.dpbSize, d.profile, d.depth, d.chroma = [2]int{s.Width, s.Height}, s.MaxDpbSize, s.ProfileIdc, s.BitDepthLuma, s.ChromaFormatIdc
	}
	return nil
}

func (d *Decoder) alloc() *picture {
	for i := range d.pics {
		if d.used[i] {
			continue
		}
		busy := false
		for _, f := range d.out {
			busy = busy || f.Slot == i
		}
		if !busy {
			d.used[i] = true
			d.pics[i] = picture{slot: i}
			return &d.pics[i]
		}
	}
	return nil
}

func (d *Decoder) remove(p *picture) {
	d.used[p.slot] = false
	if i := slices.Index(d.dpb, p); i >= 0 {
		d.dpb = slices.Delete(d.dpb, i, i+1)
	}
}

// startPicture is H265Decoder::StartNewFrame.
func (d *Decoder) startPicture(h *SliceHeader, s *SPS, p *PPS, tag int64) error {
	pic := d.alloc()
	if pic == nil {
		return ErrStream
	}
	d.cur, d.curSPS, d.curPPS = pic, s, p
	pic.tag, pic.nalType, pic.irap, pic.sps, pic.hdr = tag, h.NALType, h.IRAP(), s, d.hdr
	pic.first, d.first = d.first, false
	// CalcPicOutputFlags (8.1.3, C.5.2.2).
	if pic.irap {
		pic.noRaslOutput = h.NALType <= IdrNLP || pic.first
		d.noRaslOutput = pic.noRaslOutput
	} else {
		pic.noRaslOutput = d.noRaslOutput
	}
	if pic.irap && pic.noRaslOutput && !pic.first {
		pic.noOutputPrior = h.NALType == CraNut || h.NoOutputOfPriorPics
	}
	rasl := h.NALType == RaslN || h.NALType == RaslR
	pic.output = h.PicOutput && !(rasl && pic.noRaslOutput)
	pic.dropped = rasl && pic.noRaslOutput
	// CalcPictureOrderCount (8.3.1).
	pic.validTid0 = h.TemporalID == 0 && (h.NALType < RadlN || h.NALType > 14)
	pic.pocLsb = h.PocLsb
	maxLsb := 1 << s.Log2MaxPocLsb
	if (!pic.irap || !pic.noRaslOutput) && d.prevTid0 {
		switch {
		case h.PocLsb < d.prevLsb && d.prevLsb-h.PocLsb >= maxLsb/2:
			pic.pocMsb = d.prevMsb + int32(maxLsb)
		case h.PocLsb > d.prevLsb && h.PocLsb-d.prevLsb > maxLsb/2:
			pic.pocMsb = d.prevMsb - int32(maxLsb)
		default:
			pic.pocMsb = d.prevMsb
		}
	}
	pic.poc = pic.pocMsb + int32(h.PocLsb)
	if err := d.markRefs(h, s); err != nil {
		return err
	}
	if err := d.bumpBefore(s); err != nil {
		return err
	}
	d.dpb = append(d.dpb, pic)
	pic.ref = refStFoll
	d.params = PictureParams{SPS: s, PPS: p, Cur: PicRef{Slot: pic.slot, POC: pic.poc}, NALType: h.NALType, IRAP: pic.irap}
	if !h.ShortTermRefPicSetSPS {
		d.params.StRPSBits = h.StRPSBits
	}
	d.params.Refs = d.params.Refs[:0]
	d.refs = d.refs[:0]
	for _, r := range d.dpb {
		if r == pic || r.ref == refUnused {
			continue
		}
		d.refs = append(d.refs, r)
		d.params.Refs = append(d.params.Refs, PicRef{Slot: r.slot, POC: r.poc, LongTerm: r.longTerm(),
			StCurrBefore: r.ref == refStCurrBefore, StCurrAfter: r.ref == refStCurrAfter, LtCurr: r.ref == refLtCurr})
	}
	if pic.dropped {
		return nil
	}
	return d.Accel.StartFrame(&d.params)
}

// markRefs derives the picture's reference picture set and marks the
// pictures of the DPB with it, as CalcRefPicPocs and BuildRefPicLists do
// (8.3.2).
func (d *Decoder) markRefs(h *SliceHeader, s *SPS) error {
	d.stBefore, d.stAfter, d.ltCurr = d.stBefore[:0], d.stAfter[:0], d.ltCurr[:0]
	for _, p := range d.dpb {
		p.ref = refUnused
	}
	if h.IDR() {
		return nil
	}
	cur := d.cur.poc
	maxLsb := int32(1) << s.Log2MaxPocLsb
	find := func(poc int32, mask int32, ref int) *picture {
		for _, p := range d.dpb {
			if mask != 0 && p.poc&mask == poc || mask == 0 && p.poc == poc {
				p.ref = ref
				return p
			}
		}
		return nil
	}
	total := 0
	mark := func(p *picture) *picture {
		if p != nil {
			total++
		}
		return p
	}
	for i := range h.NumLongTermSPS + h.NumLongTermPics {
		poc := int32(h.PocLsbLt[i])
		mask := maxLsb - 1
		if h.DeltaPocMsbPresent[i] {
			poc += cur - int32(h.DeltaPocMsbCycleLt[i])*maxLsb - cur&(maxLsb-1)
			mask = 0
		}
		if h.UsedByCurrPicLt[i] {
			d.ltCurr = append(d.ltCurr, mark(find(poc, mask, refLtCurr)))
		} else {
			mark(find(poc, mask, refLtFoll))
		}
	}
	rps := &h.RPS
	for i := range rps.NumNegative {
		if rps.UsedS0[i] {
			d.stBefore = append(d.stBefore, mark(find(cur+rps.DeltaPocS0[i], 0, refStCurrBefore)))
		} else {
			mark(find(cur+rps.DeltaPocS0[i], 0, refStFoll))
		}
	}
	for i := range rps.NumPositive {
		if rps.UsedS1[i] {
			d.stAfter = append(d.stAfter, mark(find(cur+rps.DeltaPocS1[i], 0, refStCurrAfter)))
		} else {
			mark(find(cur+rps.DeltaPocS1[i], 0, refStFoll))
		}
	}
	if (h.NALType == CraNut || h.NALType >= BlaWLP && h.NALType <= BlaNLP) && h.NumPicTotalCurr != 0 {
		return ErrStream
	}
	n := 0
	for _, p := range d.dpb {
		if p.ref != refUnused {
			n++
		}
	}
	if n != total {
		return ErrStream
	}
	return nil
}

// bumpBefore removes pictures from the DPB, giving those it must, before
// the picture is decoded (C.5.2.2), as PerformDpbOperations does.
func (d *Decoder) bumpBefore(s *SPS) error {
	pic := d.cur
	if pic.irap && pic.noRaslOutput && !pic.first {
		if !pic.noOutputPrior {
			d.outputAll()
		}
		for _, p := range slices.Clone(d.dpb) {
			d.remove(p)
		}
		return nil
	}
	top := s.MaxSubLayersMinus1
	for {
		d.deleteUnused()
		pending := d.pending()
		n := len(pending) - s.MaxNumReorderPics[top]
		n = max(n, len(d.dpb)-s.MaxDecPicBufferingMinus1[top])
		if s.MaxLatencyIncreasePlus1[top] != 0 {
			late := 0
			for _, p := range pending {
				if p.latency >= s.MaxNumReorderPics[top]+s.MaxLatencyIncreasePlus1[top]-1 {
					late++
				}
			}
			n = max(n, late)
		}
		n = min(max(n, 0), len(pending))
		if n == 0 && len(d.dpb) >= s.MaxDpbSize {
			// H265Decoder outputs pictures until one leaves the DPB.
			for _, p := range pending {
				n++
				if p.ref == refUnused {
					break
				}
			}
		}
		for _, p := range pending[:n] {
			d.give(p)
		}
		d.deleteUnused()
		if len(d.dpb) < s.MaxDpbSize || n == 0 {
			break
		}
	}
	if len(d.dpb) >= s.MaxDpbSize {
		return ErrStream
	}
	return nil
}

// pending is the DPB's pictures waiting to be given, in POC order.
func (d *Decoder) pending() []*picture {
	var out []*picture
	for _, p := range d.dpb {
		if p.output && !p.done {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, b *picture) int { return cmp.Compare(a.poc, b.poc) })
	return out
}

func (d *Decoder) deleteUnused() {
	for _, p := range slices.Clone(d.dpb) {
		if (!p.output || p.done) && p.ref == refUnused && p != d.cur {
			d.remove(p)
		}
	}
}

func (d *Decoder) give(p *picture) {
	p.done = true
	s := p.sps
	d.out = append(d.out, Frame{Slot: p.slot, Tag: p.tag, POC: p.poc, X: s.ConfLeft, Y: s.ConfTop,
		W: s.Width - s.ConfLeft - s.ConfRight, H: s.Height - s.ConfTop - s.ConfBottom,
		BitDepth: s.BitDepthLuma, ChromaFormat: s.ChromaFormatIdc, Colour: s.Colour, HDR: p.hdr})
}

func (d *Decoder) outputAll() {
	for _, p := range d.pending() {
		d.give(p)
	}
}

// submitSlice builds the slice's reference picture lists (8.3.4) and has
// the accelerator decode it.
func (d *Decoder) submitSlice(h *SliceHeader, nal []byte) error {
	sp := SliceParams{Header: h, NAL: nal}
	for l := range 2 {
		for i := range sp.RefPicList[l] {
			sp.RefPicList[l][i] = -1
		}
		n := h.NumRefIdxActive[l]
		if n == 0 {
			continue
		}
		sets := [][]*picture{d.stBefore, d.stAfter, d.ltCurr}
		if l == 1 {
			sets[0], sets[1] = sets[1], sets[0]
		}
		var temp [64]*picture
		total := min(max(n, h.NumPicTotalCurr), len(temp))
		for k := 0; k < total; {
			added := false
			for _, set := range sets {
				for _, p := range set {
					if k < total {
						temp[k] = p
						k++
						added = true
					}
				}
			}
			if !added {
				break
			}
		}
		for i := range n {
			e := i
			if h.ListModification[l] {
				e = h.ListEntry[l][i]
			}
			if p := temp[e]; p != nil {
				sp.RefPicList[l][i] = slices.Index(d.refs, p)
			}
		}
	}
	if d.cur.dropped {
		return nil
	}
	return d.Accel.Slice(&d.params, &sp)
}

// finishPicture ends the picture being decoded and gives the pictures
// the DPB must (C.5.2.3), as FinishPrevFrameIfPresent and FinishPicture
// do.
func (d *Decoder) finishPicture() error {
	pic := d.cur
	if pic == nil {
		return nil
	}
	if !pic.dropped {
		if err := d.Accel.EndFrame(); err != nil {
			return err
		}
	}
	d.cur, d.last = nil, nil
	if pic.validTid0 {
		d.prevTid0, d.prevLsb, d.prevMsb = true, pic.pocLsb, pic.pocMsb
	}
	s := d.curSPS
	top := s.MaxSubLayersMinus1
	if pic.output {
		for _, p := range d.pending() {
			if pic.poc < p.poc {
				p.latency++
			}
		}
		pic.latency = 0
	}
	pending := d.pending()
	n := len(pending) - s.MaxNumReorderPics[top]
	if s.MaxLatencyIncreasePlus1[top] != 0 {
		late := 0
		for _, p := range pending {
			if p.latency >= s.MaxNumReorderPics[top]+s.MaxLatencyIncreasePlus1[top]-1 {
				late++
			}
		}
		n = max(n, late)
	}
	for _, p := range pending[:min(max(n, 0), len(pending))] {
		d.give(p)
	}
	d.deleteUnused()
	return nil
}

// flush gives the pictures held and empties the DPB.
func (d *Decoder) flush() {
	d.outputAll()
	for _, p := range slices.Clone(d.dpb) {
		d.remove(p)
	}
	d.prevTid0 = false
}

// Flush completes the pictures held back at the end of the stream;
// Frames then gives them.
func (d *Decoder) Flush() error {
	d.out = d.out[:0]
	err := d.finishPicture()
	if err != nil {
		d.drop()
	}
	d.flush()
	return err
}

// Frames is how many pictures the last Decode or Flush gave, and Frame
// gives them in output order.
func (d *Decoder) Frames() int       { return len(d.out) }
func (d *Decoder) Frame(i int) Frame { return d.out[i] }

// Reset forgets the pictures and the stream but its parameter sets,
// before a seek, as H265Decoder::Reset does: decoding starts again at an
// IRAP picture.
func (d *Decoder) Reset() {
	d.drop()
	for _, p := range slices.Clone(d.dpb) {
		d.remove(p)
	}
	d.used = [MaxSlots]bool{}
	d.out = d.out[:0]
	d.first, d.noRaslOutput, d.afterReset, d.active = true, true, true, false
	d.prevTid0 = false
}
