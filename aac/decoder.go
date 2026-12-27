package aac

import (
	"bytes"
	"fmt"
	"math/bits"
)

// Decoder decodes the packets of one AAC stream as FFmpeg's aac decoder
// (libavcodec/aac/aacdec.c) does for Chrome: raw access units after an
// AudioSpecificConfig, or ADTS frames.
type Decoder struct {
	oc         [2]outputConfig
	che        [4][maxElemID]*element
	tagCheMap  [4][maxElemID]*element
	tagsMapped int
	outElem    [maxChannels]*channel

	// The codec context's: the sample rate frames have, and the channels
	// and channel mask of the output (mask 0 for channels in no known
	// order).
	rate     int
	channels int
	mask     uint64

	randomState uint32
	skip        int
	pulse       pulseData

	mdct1024, mdct128, mdct960, mdct120, mdct512, mdct480, mdctLTP *mdct
	mdctLong, mdctShort                                            *mdct

	bufMDCT [2048]float32
	temp    [128]float32

	haveFrame bool
	frame     [][]float32
	acc       [][]float32
	out       [][]float32
}

// New returns a decoder for a stream whose container gives the
// AudioSpecificConfig asc (nil if there is none, as for ADTS), the sample
// rate and the channel count, as ff_aac_decode_init takes them.
func New(asc []byte, rate, channels int) (*Decoder, error) {
	if rate > 96000 {
		return nil, errInvalid
	}
	initTables()
	d := &Decoder{rate: rate, channels: channels, randomState: 0x1f2e3d4c, skip: -1}
	d.oc[1].m4ac.sampleRate = rate
	if len(asc) > 0 {
		var r bitReader
		r.init(asc)
		if err := d.decodeASC(&d.oc[1], &r); err != nil {
			return nil, err
		}
	} else {
		m := &d.oc[1].m4ac
		m.samplingIndex = rateIndex(rate)
		m.channels = channels
		m.sbr, m.ps = -1, -1
		for i, n := range configChannels {
			if n == channels {
				m.chanConfig = i
				break
			}
		}
		if m.chanConfig != 0 {
			var layout [maxTags][3]uint8
			if tags, err := defaultChannelConfig(&layout, m.chanConfig); err == nil {
				d.outputConfigure(&layout, tags, ocGlobalHdr, false)
			}
		}
	}
	if d.channels > maxChannels {
		return nil, errInvalid
	}
	d.mdct1024 = newMDCT(1024, true, float32(1.0/1024/32768.0))
	d.mdct128 = newMDCT(128, true, float32(1.0/128/32768.0))
	d.mdct960 = newMDCT(960, true, float32(float64(1.0/960.0)/32768))
	d.mdct120 = newMDCT(120, true, float32(float64(1.0/120.0)/32768))
	d.mdct512 = newMDCT(512, true, float32(1.0/512/32768.0))
	d.mdct480 = newMDCT(480, true, float32(float64(1.0/480.0)/32768))
	d.mdctLTP = newMDCT(1024, false, -32786.0*2+36)
	return d, nil
}

// rateIndex is ff_aac_sample_rate_idx: the index of the standard rate a
// rate is nearest.
func rateIndex(rate int) int {
	for i, lo := range [...]int{92017, 75132, 55426, 46009, 37566, 27713, 23004, 18783, 13856, 11502, 9391} {
		if rate >= lo {
			return i
		}
	}
	return 11
}

// Rate is the sample rate of the frames Decode gives, which implicit SBR
// doubles once the first frame shows it.
func (d *Decoder) Rate() int { return d.rate }

// Channels is the number of channels Decode gives.
func (d *Decoder) Channels() int { return d.channels }

// Layout is the channel mask of FFmpeg's channel layout (AV_CH_*), 0 when
// the channels are in no known order.
func (d *Decoder) Layout() uint64 { return d.mask }

// Skip is the samples the last Decode asked to drop from the start of the
// output, as decode_fill sets AVCodecInternal.skip_samples: 1024 for a
// stream libfaac wrote.
func (d *Decoder) Skip() (int, bool) { return d.skip, d.skip >= 0 }

// Reset forgets the overlap of the last frame, as flush does for
// avcodec_flush_buffers.
func (d *Decoder) Reset() {
	for t := 3; t >= 0; t-- {
		for _, e := range d.che[t] {
			if e != nil {
				e.ch[0].saved = [1536]float32{}
				e.ch[1].saved = [1536]float32{}
			}
		}
	}
}

// decodeASC is decode_audio_specific_config_gb.
func (d *Decoder) decodeASC(oc *outputConfig, r *bitReader) error {
	m := &oc.m4ac
	bak := *m
	gb := *r
	n, err := parseM4A(m, &gb)
	if err != nil {
		*m = bak
		return err
	}
	if m.samplingIndex > 12 || m.objectType == aotERLD && (m.samplingIndex < 3 || m.samplingIndex > 7) {
		*m = bak
		return errInvalid
	}
	alignRef := r.pos
	r.skip(n)
	switch m.objectType {
	case aotMain, aotLC, aotSSR, aotLTP, aotERLC, aotERLD:
		return d.decodeGASpecific(r, alignRef, m)
	case aotERELD:
		return d.decodeELDSpecific(r, m)
	}
	// Chromium's FFmpeg reads a USAC config as a GASpecificConfig and
	// then decodes no frame of the stream, so Chrome fails every USAC
	// file; failing at open fails it the same.
	return errUnsupported
}

// decodeGASpecific is decode_ga_specific_config.
func (d *Decoder) decodeGASpecific(r *bitReader, alignRef int, m *m4aConfig) error {
	var layout [maxTags][3]uint8
	m.frameLengthShort = r.flag()
	if m.frameLengthShort && m.sbr == 1 {
		m.sbr, m.ps = 0, 0
	}
	if r.flag() {
		r.skip(14)
	}
	ext := r.flag()
	tags := 0
	if m.chanConfig == 0 {
		r.skip(4)
		t, err := decodePCE(&layout, r, alignRef)
		if err != nil {
			return err
		}
		tags = t
	} else {
		t, err := defaultChannelConfig(&layout, m.chanConfig)
		if err != nil {
			return err
		}
		tags = t
	}
	if countChannels(layout[:tags]) > 1 {
		m.ps = 0
	} else if m.sbr == 1 && m.ps == -1 {
		m.ps = 1
	}
	if err := d.outputConfigure(&layout, tags, ocGlobalHdr, false); err != nil {
		return err
	}
	if ext {
		switch m.objectType {
		case aotERBSAC:
			r.skip(16)
		case aotERLC, aotERLD:
			if r.bits(3) != 0 {
				// Error resilience tools, which FFmpeg does not decode.
				return errUnsupported
			}
		}
		r.skip(1)
	}
	if (m.objectType == aotERLC || m.objectType == aotERLD) && r.bits(2) != 0 {
		return errUnsupported
	}
	return nil
}

// decodeELDSpecific is decode_eld_specific_config.
func (d *Decoder) decodeELDSpecific(r *bitReader, m *m4aConfig) error {
	var layout [maxTags][3]uint8
	m.ps, m.sbr = 0, 0
	m.frameLengthShort = r.flag()
	if r.bits(3) != 0 {
		return errUnsupported
	}
	if r.flag() {
		// Low delay SBR, which FFmpeg does not decode.
		return errUnsupported
	}
	for r.bits(4) != 0 {
		n := int(r.bits(4))
		if n == 15 {
			n += int(r.bits(8))
		}
		if n == 15+255 {
			n += int(r.bits(16))
		}
		if r.left() < n*8+4 {
			return errInvalid
		}
		r.skip(8 * n)
	}
	tags, err := defaultChannelConfig(&layout, m.chanConfig)
	if err != nil {
		return err
	}
	if err := d.outputConfigure(&layout, tags, ocGlobalHdr, false); err != nil {
		return err
	}
	if r.bits(2) != 0 {
		return errUnsupported
	}
	return nil
}

// pushOutputConfig is push_output_configuration.
func (d *Decoder) pushOutputConfig() bool {
	pushed := false
	if d.oc[1].status == ocLocked || d.oc[0].status == ocNone {
		d.oc[0] = d.oc[1]
		pushed = true
	}
	d.oc[1].status = ocNone
	return pushed
}

// popOutputConfig is pop_output_configuration.
func (d *Decoder) popOutputConfig() {
	if d.oc[1].status != ocLocked && d.oc[0].status != ocNone {
		d.oc[1] = d.oc[0]
		d.channels, d.mask = d.oc[1].channels, d.oc[1].layout
		d.outputConfigure(&d.oc[1].layoutMap, d.oc[1].tags, d.oc[1].status, false)
	}
}

// outputConfigure is ff_aac_output_configure.
func (d *Decoder) outputConfigure(layout *[maxTags][3]uint8, tags, status int, newFrame bool) error {
	oc := &d.oc[1]
	if &oc.layoutMap != layout {
		copy(oc.layoutMap[:tags], layout[:tags])
		oc.tags = tags
	}
	var idMap [typeEND][maxElemID]uint8
	var counts [typeEND]uint8
	for i := 0; i < tags; i++ {
		t, id := layout[i][0], layout[i][1]
		idMap[t][id] = counts[t]
		counts[t]++
		if idMap[t][id] >= maxElemID {
			return errUnsupported
		}
	}
	mask := sniffChannelOrder(layout[:tags])
	channels := 0
	for i := 0; i < tags; i++ {
		t, id, pos := int(layout[i][0]), int(layout[i][1]), int(layout[i][2])
		iid := int(idMap[t][id])
		if err := d.cheConfigure(pos, t, iid, &channels); err != nil {
			return err
		}
		d.tagCheMap[t][id] = d.che[t][iid]
	}
	if oc.m4ac.ps == 1 && channels == 2 {
		if mask == 1<<chanFC {
			mask = 1<<chanFL | 1<<chanFR
		} else {
			mask = 0
		}
	}
	if mask != 0 {
		channels = bits.OnesCount64(mask)
	}
	oc.layout, oc.channels = mask, channels
	d.mask, d.channels = mask, channels
	oc.status = status
	if newFrame {
		d.frameConfigure()
	}
	return nil
}

// cheConfigure is che_configure.
func (d *Decoder) cheConfigure(pos, t, id int, channels *int) error {
	if *channels >= maxChannels {
		return errInvalid
	}
	if pos == chOff {
		d.che[t][id] = nil
		d.outElem = [maxChannels]*channel{}
		return nil
	}
	if d.che[t][id] == nil {
		d.che[t][id] = &element{typ: t}
	}
	if t == typeCCE {
		return nil
	}
	two := t == typeCPE || t == typeSCE && d.oc[1].m4ac.ps == 1
	if *channels >= maxChannels-b2i(two) {
		return errInvalid
	}
	e := d.che[t][id]
	d.outElem[*channels] = &e.ch[0]
	*channels++
	if two {
		d.outElem[*channels] = &e.ch[1]
		*channels++
	}
	return nil
}

// frameConfigure is frame_configure_elements: every channel's output in
// its own buffer, and the output channels' in the frame's.
func (d *Decoder) frameConfigure() {
	for t := range d.che {
		for _, e := range d.che[t] {
			if e != nil {
				e.ch[0].output = e.ch[0].retBuf[:]
				e.ch[1].output = e.ch[1].retBuf[:]
			}
		}
	}
	d.haveFrame = d.channels != 0
	if !d.haveFrame {
		return
	}
	for len(d.frame) < d.channels {
		d.frame = append(d.frame, make([]float32, 2048))
	}
	for ch := 0; ch < d.channels; ch++ {
		clear(d.frame[ch])
		if d.outElem[ch] != nil {
			d.outElem[ch].output = d.frame[ch]
		}
	}
}

// getChe is ff_aac_get_che: the element a frame's element of type t and
// instance tag id decodes into.
func (d *Decoder) getChe(t, id int) *element {
	m := &d.oc[1].m4ac
	if m.chanConfig == 0 {
		return d.tagCheMap[t][id]
	}
	if d.tagsMapped == 0 && t == typeCPE && m.chanConfig == 1 {
		var layout [maxTags][3]uint8
		d.pushOutputConfig()
		tags, err := defaultChannelConfig(&layout, 2)
		if err != nil {
			return nil
		}
		if d.outputConfigure(&layout, tags, ocTrialFrame, true) != nil {
			return nil
		}
		m.chanConfig = 2
		m.ps = 0
	}
	if d.tagsMapped == 0 && t == typeSCE && m.chanConfig == 2 {
		var layout [maxTags][3]uint8
		d.pushOutputConfig()
		layout[0] = [3]uint8{typeSCE, 0, chFront}
		layout[1] = [3]uint8{typeSCE, 1, chFront}
		if d.outputConfigure(&layout, 2, ocTrialFrame, true) != nil {
			return nil
		}
		if m.sbr != 0 {
			m.ps = -1
		}
	}
	mapTo := func(e *element) *element {
		d.tagsMapped++
		d.tagCheMap[t][id] = e
		return e
	}
	cc := m.chanConfig
	in := func(cs ...int) bool {
		for _, c := range cs {
			if c == cc {
				return true
			}
		}
		return false
	}
	last := tagsPerConfig[cc] - 1
	tm := d.tagsMapped
	switch {
	case in(14) && tm > 2 && (t == typeCPE && id < 3 || t == typeLFE && id < 1):
		return mapTo(d.che[t][id])
	case in(13, 14) && tm > 3 && (t == typeCPE && id < 8 || t == typeSCE && id < 6 || t == typeLFE && id < 2):
		return mapTo(d.che[t][id])
	case in(7, 12, 13, 14) && tm == 3 && t == typeCPE:
		return mapTo(d.che[typeCPE][2])
	case in(7, 11, 12, 13, 14) && tm == 3 && t == typeSCE:
		return mapTo(d.che[typeSCE][1])
	case in(6, 7, 11, 12, 13, 14) && tm == last && (t == typeLFE || t == typeSCE):
		return mapTo(d.che[typeLFE][0])
	case in(5, 6, 7, 11, 12, 13, 14) && tm == 2 && t == typeCPE:
		return mapTo(d.che[typeCPE][1])
	case in(4, 5, 6, 7, 11, 12, 13, 14) && (tm == last && (t == typeLFE || t == typeSCE) || tm == 2 && cc == 4 && t == typeSCE):
		return mapTo(d.che[typeSCE][1])
	case in(2, 3, 4, 5, 6, 7, 11, 12, 13, 14) && (tm == b2i(cc != 2) && t == typeCPE):
		return mapTo(d.che[typeCPE][0])
	case in(2, 3, 4, 5, 6, 7, 11, 12, 13, 14) && tm == 1 && cc == 2 && t == typeSCE:
		return mapTo(d.che[typeSCE][1])
	case in(1, 2, 3, 4, 5, 6, 7, 11, 12, 13, 14) && tm == 0 && t == typeSCE:
		return mapTo(d.che[typeSCE][0])
	}
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// recoverPanics turns a panic in Decode into an error; the fuzz tests
// turn it off to find them.
var recoverPanics = true

// Decode decodes one packet into planar samples, which the decoder owns
// until the next call; it gives none for a packet that makes no frame. A
// packet with more after its frame decodes on into a second, as
// libavcodec feeds an audio decoder the rest of a packet: an error there
// comes with the samples before it.
func (d *Decoder) Decode(pkt []byte) (out [][]float32, err error) {
	if recoverPanics {
		defer func() {
			if p := recover(); p != nil {
				out, err = nil, fmt.Errorf("aac: %v", p)
			}
		}()
	}
	d.out = d.out[:0]
	d.skip = -1
	multi := false
	for len(pkt) > 0 {
		n, samples, err := d.decodeFrame(pkt)
		if err != nil {
			if len(d.out) == 0 {
				return nil, err
			}
			return d.out, err
		}
		if samples > 0 {
			if multi && len(d.out) != d.channels {
				break
			}
			for ch := 0; ch < d.channels; ch++ {
				f := d.frame[ch][:samples]
				if multi {
					d.out[ch] = append(d.out[ch], f...)
				} else {
					d.out = append(d.out, f)
				}
			}
		}
		if n >= len(pkt) {
			break
		}
		pkt = pkt[n:]
		if !multi && len(d.out) > 0 {
			// The next frame reuses the frame buffers.
			for len(d.acc) < len(d.out) {
				d.acc = append(d.acc, nil)
			}
			for ch := range d.out {
				d.acc[ch] = append(d.acc[ch][:0], d.out[ch]...)
				d.out[ch] = d.acc[ch]
			}
			multi = true
		}
	}
	if len(d.out) == 0 {
		return nil, nil
	}
	return d.out, nil
}

// decodeFrame is aac_decode_frame: the bytes it takes and the frame's
// samples.
func (d *Decoder) decodeFrame(pkt []byte) (int, int, error) {
	var r bitReader
	r.init(pkt)
	var samples int
	var err error
	switch d.oc[1].m4ac.objectType {
	case aotERLC, aotERLTP, aotERLD, aotERELD:
		samples, err = d.decodeERFrame(&r)
	default:
		samples, err = d.decodeFrameInt(&r)
	}
	if err != nil {
		return 0, 0, err
	}
	used := (r.pos + 7) >> 3
	for i := used; i < len(pkt); i++ {
		if pkt[i] != 0 {
			return used, samples, nil
		}
	}
	return len(pkt), samples, nil
}

// decodeFrameInt is aac_decode_frame_int.
func (d *Decoder) decodeFrameInt(r *bitReader) (int, error) {
	samples, err := func() (int, error) {
		if r.show(12) == 0xfff {
			if err := d.parseADTSHeader(r); err != nil {
				return 0, err
			}
			if d.oc[1].m4ac.samplingIndex > 12 {
				return 0, errInvalid
			}
		}
		d.frameConfigure()
		d.tagsMapped = 0
		return d.decodeFrameGA(r)
	}()
	if err != nil {
		d.popOutputConfig()
	}
	return samples, err
}

// parseADTSHeader is parse_adts_frame_header.
func (d *Decoder) parseADTSHeader(r *bitReader) error {
	h, ok := parseADTS(r)
	if !ok {
		return errInvalid
	}
	d.pushOutputConfig()
	m := &d.oc[1].m4ac
	if h.chanConfig != 0 {
		var layout [maxTags][3]uint8
		m.chanConfig = h.chanConfig
		tags, err := defaultChannelConfig(&layout, h.chanConfig)
		if err != nil {
			return err
		}
		if err := d.outputConfigure(&layout, tags, max(d.oc[1].status, ocTrialFrame), false); err != nil {
			return err
		}
	} else {
		m.chanConfig = 0
	}
	m.sampleRate = h.sampleRate
	m.samplingIndex = h.samplingIndex
	m.objectType = h.objectType
	m.frameLengthShort = false
	if d.oc[0].status != ocLocked || d.oc[0].m4ac.chanConfig != h.chanConfig || d.oc[0].m4ac.sampleRate != h.sampleRate {
		m.sbr, m.ps = -1, -1
	}
	if !h.crcAbsent {
		r.skip(16)
	}
	return nil
}

// decodeERFrame is aac_decode_er_frame.
func (d *Decoder) decodeERFrame(r *bitReader) (int, error) {
	m := &d.oc[1].m4ac
	samples := 1024
	if m.frameLengthShort {
		samples = 960
	}
	aot := m.objectType
	if aot == aotERLD || aot == aotERELD {
		samples >>= 1
	}
	d.frameConfigure()
	d.tagsMapped = 0
	cc := m.chanConfig
	if cc < 0 || cc >= 8 && cc < 11 || cc >= 13 {
		return 0, errUnsupported
	}
	for i := 0; i < tagsPerConfig[cc]; i++ {
		t, id := int(defaultLayouts[cc-1][i][0]), int(defaultLayouts[cc-1][i][1])
		e := d.getChe(t, id)
		if e == nil {
			return 0, errInvalid
		}
		e.present = true
		if aot != aotERELD {
			r.skip(4)
		}
		var err error
		switch t {
		case typeSCE, typeLFE:
			err = d.decodeICS(&e.ch[0], r, false)
		case typeCPE:
			err = d.decodeCPE(r, e)
		}
		if err != nil {
			return 0, err
		}
	}
	d.spectralToSample(samples)
	if !d.haveFrame {
		return 0, errInvalid
	}
	r.skip(r.left())
	return samples, nil
}

// decodeCPE is decode_cpe.
func (d *Decoder) decodeCPE(r *bitReader, e *element) error {
	aot := d.oc[1].m4ac.objectType
	common := aot == aotERELD || r.flag()
	ms := 0
	if common {
		if err := d.decodeICSInfo(&e.ch[0].ics, r); err != nil {
			return err
		}
		kb := e.ch[1].ics.useKBWindow[0]
		e.ch[1].ics = e.ch[0].ics
		e.ch[1].ics.useKBWindow[1] = kb
		if e.ch[1].ics.predictorPresent && aot != aotMain {
			if e.ch[1].ics.ltp.present = r.flag(); e.ch[1].ics.ltp.present {
				decodeLTP(&e.ch[1].ics.ltp, r, e.ch[1].ics.maxSFB)
			}
		}
		ms = int(r.bits(2))
		if ms == 3 {
			return errInvalid
		}
		if ms != 0 {
			s := &e.ch[0].ics
			e.maxSFBSte = s.maxSFB
			for i := 0; i < s.numWindowGroups*s.maxSFB; i++ {
				e.msMask[i] = ms == 2 || r.flag()
			}
		}
	}
	if err := d.decodeICS(&e.ch[0], r, common); err != nil {
		return err
	}
	if err := d.decodeICS(&e.ch[1], r, common); err != nil {
		return err
	}
	if common {
		if ms != 0 {
			applyMS(e)
		}
		if aot == aotMain {
			d.applyPrediction(&e.ch[0])
			d.applyPrediction(&e.ch[1])
		}
	}
	applyIS(e, ms)
	return nil
}

// decodeFrameGA is decode_frame_ga: the elements of one raw_data_block.
func (d *Decoder) decodeFrameGA(r *bitReader) (int, error) {
	var presence [4][maxElemID]uint8
	var e, prev *element
	prevType := typeEND
	samples, audio, pceFound := 0, false, false
	alignRef := r.pos
	for {
		t := int(r.bits(3))
		if t == typeEND {
			break
		}
		id := int(r.bits(4))
		if d.channels == 0 && t != typePCE {
			return 0, errInvalid
		}
		if t < typeDSE {
			if presence[t][id] > 1 {
				return 0, errInvalid
			}
			presence[t][id]++
			if e = d.getChe(t, id); e == nil {
				return 0, errInvalid
			}
			samples = 1024
			if d.oc[1].m4ac.frameLengthShort {
				samples = 960
			}
			e.present = true
		}
		var err error
		switch t {
		case typeSCE, typeLFE:
			err = d.decodeICS(&e.ch[0], r, false)
			audio = true
		case typeCPE:
			err = d.decodeCPE(r, e)
			audio = true
		case typeCCE:
			err = d.decodeCCE(r, e)
		case typeDSE:
			err = skipDSE(r)
		case typePCE:
			var layout [maxTags][3]uint8
			pushed := d.pushOutputConfig()
			if pceFound && !pushed {
				return 0, errInvalid
			}
			tags, perr := decodePCE(&layout, r, alignRef)
			if perr != nil {
				err = perr
				break
			}
			if pceFound {
				d.popOutputConfig()
			} else {
				err = d.outputConfigure(&layout, tags, ocTrialPCE, true)
				if err == nil {
					d.oc[1].m4ac.chanConfig = 0
				}
				pceFound = true
			}
		case typeFIL:
			if id == 15 {
				id += int(r.bits(8)) - 1
			}
			if r.left() < 8*id {
				return 0, errInvalid
			}
			for id > 0 {
				id -= d.decodeExtension(r, id, prev, prevType)
			}
		}
		if t < typeDSE {
			prev, prevType = e, t
		}
		if err != nil {
			return 0, err
		}
		if r.left() < 3 {
			return 0, errInvalid
		}
	}
	if d.channels == 0 {
		return 0, nil
	}
	m := &d.oc[1].m4ac
	mult := 0
	if m.sbr == 1 && m.extSampleRate > m.sampleRate {
		mult = 1
	}
	samples <<= mult
	d.spectralToSample(samples)
	if d.oc[1].status != ocNone && audio {
		d.rate = m.sampleRate << mult
		d.oc[1].status = ocLocked
	}
	if !d.haveFrame && samples != 0 {
		return 0, errInvalid
	}
	return samples, nil
}

func skipDSE(r *bitReader) error {
	align := r.flag()
	n := int(r.bits(8))
	if n == 255 {
		n += int(r.bits(8))
	}
	if align {
		r.align()
	}
	if r.left() < 8*n {
		return errInvalid
	}
	r.skip(8 * n)
	return nil
}

// Extension payload types.
const (
	extFill         = 0
	extDynamicRange = 0xb
	extSBRData      = 0xd
	extSBRDataCRC   = 0xe
)

// decodeExtension is decode_extension_payload: the bytes of the fill
// element it takes.
func (d *Decoder) decodeExtension(r *bitReader, cnt int, e *element, t int) int {
	m := &d.oc[1].m4ac
	switch typ := int(r.bits(4)); typ {
	case extSBRData, extSBRDataCRC:
		switch {
		case e == nil:
			return cnt
		case m.frameLengthShort, m.sbr == 0, m.sbr == -1 && d.oc[1].status == ocLocked:
			r.skip(8*cnt - 4)
			return cnt
		case m.ps == -1 && d.oc[1].status < ocLocked && d.channels == 1:
			m.sbr, m.ps = 1, 1
			d.outputConfigure(&d.oc[1].layoutMap, d.oc[1].tags, d.oc[1].status, true)
		default:
			m.sbr = 1
		}
		if e.sbr == nil {
			e.sbr = newSBR(e.typ)
		}
		host := *r
		r.skip(8*cnt - 4)
		e.sbr.decodeExtension(m, &host, typ == extSBRDataCRC, cnt, t)
		return cnt
	case extDynamicRange:
		return skipDRC(r)
	case extFill:
		d.decodeFill(r, 8*cnt-4)
		return cnt
	default:
		r.skip(8*cnt - 4)
		return cnt
	}
}

// skipDRC reads dynamic_range_info as decode_dynamic_range does, which
// nothing applies: the bytes it counts.
func skipDRC(r *bitReader) int {
	n, bands := 1, 1
	if r.flag() {
		r.skip(8)
		n++
	}
	if r.flag() {
		k := 0
		for {
			r.skip(7)
			k += 7
			if k >= maxChannels-7 || !r.flag() {
				break
			}
		}
		n += k / 7
	}
	if r.flag() {
		incr := int(r.bits(4))
		r.skip(4)
		n++
		bands += incr
		for i := 0; i < bands; i++ {
			r.skip(8)
			n++
		}
	}
	if r.flag() {
		r.skip(8)
		n++
	}
	for i := 0; i < bands; i++ {
		r.skip(8)
		n++
	}
	return n
}

// decodeFill is decode_fill: a libfaac stream is recognized by its fill
// text, and its first 1024 samples skipped.
func (d *Decoder) decodeFill(r *bitReader, n int) {
	if n < 13+7*8 {
		r.skip(n)
		return
	}
	r.skip(13)
	n -= 13
	var buf [256]byte
	i := 0
	for ; i+1 < len(buf) && n >= 8; i, n = i+1, n-8 {
		buf[i] = byte(r.bits(8))
	}
	if isLibfaac(buf[:i]) {
		d.skip = 1024
	}
	r.skip(n)
}

// isLibfaac is whether text, cut at a NUL, scans as "libfaac %d.%d".
func isLibfaac(text []byte) bool {
	if k := bytes.IndexByte(text, 0); k >= 0 {
		text = text[:k]
	}
	rest, ok := bytes.CutPrefix(text, []byte("libfaac"))
	if !ok {
		return false
	}
	num := func() bool {
		for len(rest) > 0 && (rest[0] == ' ' || rest[0] >= '\t' && rest[0] <= '\r') {
			rest = rest[1:]
		}
		if len(rest) > 0 && (rest[0] == '+' || rest[0] == '-') {
			rest = rest[1:]
		}
		k := 0
		for k < len(rest) && rest[k] >= '0' && rest[k] <= '9' {
			k++
		}
		rest = rest[k:]
		return k > 0
	}
	if !num() || len(rest) == 0 || rest[0] != '.' {
		return false
	}
	rest = rest[1:]
	return num()
}

// applyCoupling is apply_channel_coupling.
func (d *Decoder) applyCoupling(e *element, t, id, point int, apply func(*channel, *element, int)) {
	for _, cce := range d.che[typeCCE] {
		if cce == nil || cce.coup.point != point {
			continue
		}
		cp := &cce.coup
		index := 0
		for c := 0; c <= cp.numCoupled; c++ {
			if cp.typ[c] == t && cp.idSelect[c] == id {
				if cp.chSelect[c] != 1 {
					apply(&e.ch[0], cce, index)
					if cp.chSelect[c] != 0 {
						index++
					}
				}
				if cp.chSelect[c] != 2 {
					apply(&e.ch[1], cce, index)
					index++
				}
			} else {
				index += 1 + b2i(cp.chSelect[c] == 3)
			}
		}
	}
}

// spectralToSample is spectral_to_sample.
func (d *Decoder) spectralToSample(samples int) {
	m := &d.oc[1].m4ac
	if m.frameLengthShort {
		d.mdctLong, d.mdctShort = d.mdct960, d.mdct120
	} else {
		d.mdctLong, d.mdctShort = d.mdct1024, d.mdct128
	}
	imdct := func(c *channel) {
		switch {
		case m.objectType == aotERLD:
			d.imdctAndWindowLD(c)
		case m.objectType == aotERELD:
			d.imdctAndWindowELD(c)
		case m.frameLengthShort:
			d.imdctAndWindow(c, 960)
		default:
			d.imdctAndWindow(c, 1024)
		}
	}
	ltp := m.objectType == aotLTP
	for t := 3; t >= 0; t-- {
		for i, e := range d.che[t] {
			if e == nil || !e.present {
				continue
			}
			if t <= typeCPE {
				d.applyCoupling(e, t, i, beforeTNS, d.applyDependentCoupling)
			}
			if ltp && e.ch[0].ics.predictorPresent {
				if e.ch[0].ics.ltp.present {
					d.applyLTP(&e.ch[0])
				}
				if e.ch[1].ics.ltp.present && t == typeCPE {
					d.applyLTP(&e.ch[1])
				}
			}
			if e.ch[0].tns.present {
				applyTNS(e.ch[0].coeffs[:], &e.ch[0].tns, &e.ch[0].ics, true)
			}
			if e.ch[1].tns.present {
				applyTNS(e.ch[1].coeffs[:], &e.ch[1].tns, &e.ch[1].ics, true)
			}
			if t <= typeCPE {
				d.applyCoupling(e, t, i, betweenTNSAndIMDCT, d.applyDependentCoupling)
			}
			if t != typeCCE || e.coup.point == afterIMDCT {
				imdct(&e.ch[0])
				if ltp {
					d.updateLTP(&e.ch[0])
				}
				if t == typeCPE {
					imdct(&e.ch[1])
					if ltp {
						d.updateLTP(&e.ch[1])
					}
				}
				if m.sbr > 0 {
					if e.sbr == nil {
						e.sbr = newSBR(e.typ)
					}
					e.sbr.apply(m, t, e.ch[0].output, e.ch[1].output)
				}
			}
			if t <= typeCCE {
				d.applyCoupling(e, t, i, afterIMDCT, d.applyIndependentCoupling)
			}
			e.present = false
		}
	}
}
