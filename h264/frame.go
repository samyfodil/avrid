package h264

// slice decodes a slice NAL unit, as FFmpeg's ff_h264_queue_decode_slice
// and the decoding it queues do.
func (d *Decoder) slice(r *bitReader, nalType, refIdc int) error {
	sh := &d.sh
	if !d.parseSliceHeader(r, sh, nalType, refIdc) {
		return ErrFormat
	}
	if sh.redundant > 0 {
		return nil
	}
	if sh.firstMB == 0 {
		if d.curSlice > 0 {
			switch {
			case d.cur != nil && d.structure != picFrame && d.firstField:
				if !d.fieldEnd() && d.explode() {
					return ErrFormat
				}
			case d.cur != nil && d.structure == picFrame && !d.firstField && d.nalType == 5:
				ok := d.fieldEnd()
				d.cur = nil
				if !ok && d.explode() {
					return ErrFormat
				}
			default:
				return ErrFormat
			}
		}
		if !d.firstField {
			d.cur = nil
		}
	}
	p := &d.ppss[sh.ppsID]
	if d.curSlice > 0 {
		if d.pps == nil || d.pps.spsID != p.spsID || d.pps.transform8x8 != p.transform8x8 || d.spss[p.spsID] != d.sps {
			return ErrFormat
		}
	}
	if d.curSlice == 0 {
		if err := d.fieldStart(sh, p, nalType, refIdc); err != nil {
			return err
		}
	} else if d.structure != sh.structure || d.droppable != (refIdc == 0) || d.cur == nil {
		return ErrFormat
	}
	d.pps = p
	if err := d.sliceInit(sh); err != nil {
		return err
	}
	if d.Accel != nil {
		return d.accelSlice(r)
	}
	if !d.decodeSlice(r) {
		return ErrFormat
	}
	return nil
}

// initPS makes the SPS of p the active one, as h264_init_ps does, giving
// back what Chrome's FFmpeg refuses.
func (d *Decoder) initPS(p *pps) error {
	s := &d.spss[p.spsID]
	if !s.sizeOK() || d.maxPixels > 0 && s.mbW*s.mbH*256 > d.maxPixels {
		return ErrTooLarge
	}
	if !s.frameSizeOK() {
		return ErrFrameSize
	}
	if d.MaxBitDepth > 0 && s.bitDepth > d.MaxBitDepth {
		return ErrUnsupported
	}
	if !d.hasSPS || *s != d.sps {
		if d.hasSPS && (s.mbW != d.sps.mbW || s.mbH != d.sps.mbH || s.chromaFormat != d.sps.chromaFormat || s.bitDepth != d.sps.bitDepth) {
			d.flushChange()
			d.newArena()
		}
		d.sps = *s
		d.hasSPS = true
	}
	d.mbW, d.mbH = s.mbW, s.mbH
	d.chroma = s.chromaFormat
	d.bitDepth = s.bitDepth
	d.pixShift = 0
	if d.bitDepth > 8 {
		d.pixShift = 1
	}
	switch d.chroma {
	case 0, 1:
		d.cw, d.ch = 8, 8
	case 2:
		d.cw, d.ch = 8, 16
	case 3:
		d.cw, d.ch = 16, 16
	}
	d.ensureTables()
	return nil
}

// sizeOK is whether Chrome's FFmpeg decodes pictures of s's size. It
// refuses an SPS whose coded size av_image_check_size refuses
// (ff_h264_decode_seq_parameter_set), and a picture whose cropped size, the
// width aligned to STRIDE_ALIGN, 64 in Chrome's x64 build, it refuses
// (ff_get_buffer). Page memory bounds the rest.
func (s *sps) sizeOK() bool {
	w, h := s.mbW*16, s.mbH*16
	cw := (w - s.cropL - s.cropR + 63) &^ 63
	ch := h - s.cropT - s.cropB
	return ImageSizeOK(w, h) && ImageSizeOK(cw, ch)
}

// frameSizeOK is whether FFmpegVideoDecoder::OnNewFrame takes a picture
// FFmpeg decodes for s: none wider or taller than limits::kMaxDimension
// (VideoFrame::IsValidConfig).
func (s *sps) frameSizeOK() bool { return s.mbW*16 <= 1<<15-1 && s.mbH*16 <= 1<<15-1 }

// ImageSizeOK is whether FFmpeg's av_image_check_size takes a w×h picture.
func ImageSizeOK(w, h int) bool {
	return w > 0 && h > 0 && (8*int64(w)+1024)*(int64(h)+128) < 1<<31-1
}

// flushChange is ff_h264_flush_change, for a stream that changes size:
// pictures still waiting are output first, which Chrome's decoder, flushed
// at a configuration change, does too.
func (d *Decoder) flushChange() {
	d.drain()
	d.removeAllRefs()
	d.reset()
	d.cur = nil
	d.firstField = false
}

func (d *Decoder) format() format {
	s := &d.sps
	return format{
		mbW: s.mbW, mbH: s.mbH, chroma: s.chromaFormat, bitDepth: s.bitDepth,
		cropL: s.cropL, cropR: s.cropR, cropT: s.cropT, cropB: s.cropB,
		colour: s.colour, sarNum: s.sarNum, sarDen: s.sarDen,
	}
}

// fieldStart is h264_field_start: it starts a frame or a field, the second
// of a pair in the frame of the first.
func (d *Decoder) fieldStart(sh *sliceHeader, p *pps, nalType, refIdc int) error {
	if err := d.initPS(p); err != nil {
		return err
	}
	s := &d.sps
	if s.restriction && d.hasBFrames < s.numReorder {
		d.hasBFrames = s.numReorder
	}
	lastStructure, lastDroppable := d.structure, d.droppable
	d.droppable = refIdc == 0
	d.structure = sh.structure
	d.poc.frameNum = sh.frameNum
	d.poc.pocLsb = sh.pocLsb
	d.poc.deltaPocBottom = sh.deltaPocBottom
	d.poc.deltaPoc = sh.deltaPoc
	maxFrameNum := 1 << s.log2MaxFrameNum
	if d.poc.frameNum != d.poc.prevFrameNum {
		prev := d.poc.prevFrameNum
		if prev > d.poc.frameNum {
			prev -= maxFrameNum
		}
		if d.poc.frameNum-prev > s.maxRefs {
			prev = d.poc.frameNum - s.maxRefs - 1
			if prev < 0 {
				prev += maxFrameNum
			}
			d.poc.prevFrameNum = prev
		}
	}
	field := d.structure != picFrame
	if d.firstField && field && d.structure != lastStructure && d.cur.frameNum == d.poc.frameNum {
		if !(lastStructure == picTop && d.structure == picBottom || lastStructure == picBottom && d.structure == picTop) {
			d.structure, d.droppable = lastStructure, lastDroppable
			return ErrFormat
		}
		if lastDroppable != d.droppable {
			d.structure, d.droppable = lastStructure, lastDroppable
			return ErrUnsupported
		}
	}
	for d.poc.frameNum != d.poc.prevFrameNum && !d.firstField && d.poc.frameNum != (d.poc.prevFrameNum+1)%maxFrameNum {
		if err := d.fillGap(); err != nil {
			d.firstField = false
			return err
		}
	}
	if d.firstField {
		switch {
		case !field || d.structure == lastStructure:
			d.missingFields++
			d.cur = nil
			d.firstField = field
		case d.cur.frameNum != d.poc.frameNum, d.cur.reference&delayedRef != 0:
			d.missingFields = 0
			d.firstField = true
			d.cur = nil
		default:
			d.missingFields = 0
			d.firstField = false
		}
	} else {
		d.firstField = field
	}
	if !field || d.firstField {
		if err := d.frameStart(sh); err != nil {
			d.firstField = false
			return err
		}
	}
	d.resetSliceTable()
	if !d.initPOC(refIdc) {
		return ErrFormat
	}
	d.mmco = sh.mmco
	d.nMMCO = sh.nMMCO
	d.explicitMk = sh.explicitMarking
	d.picIDR = nalType == 5
	if n := d.seiRecovery; n >= 0 {
		if d.poc.frameNum != n || sh.nos != sliceI {
			d.validRecovery = true
		}
		mask := 1<<d.sps.log2MaxFrameNum - 1
		if d.recoveryFrame < 0 || (d.recoveryFrame-d.poc.frameNum)&mask > n {
			d.recoveryFrame = (d.poc.frameNum + n) & mask
			if !d.validRecovery {
				d.recoveryFrame = d.poc.frameNum
			}
		}
	}
	if nalType == 5 {
		d.cur.key = true
		d.cur.recovered |= recoveredIDR
		d.frameRecov |= recoveredIDR
	}
	if d.recoveryFrame == d.poc.frameNum && refIdc != 0 {
		d.recoveryFrame = -1
		d.cur.recovered |= recoveredSEI
	}
	d.cur.recovered |= d.frameRecov
	if !field || !d.firstField || d.missingFields > 1 {
		d.selectOutput()
	}
	return nil
}

// frameStart is h264_frame_start.
func (d *Decoder) frameStart(sh *sliceHeader) error {
	d.cur = nil
	var pic *picture
	for i := range d.pics {
		if q := &d.pics[i]; q.reference == 0 && !d.outputting(q) {
			pic = q
			break
		}
	}
	if pic == nil {
		return ErrFormat
	}
	d.allocPicture(pic, d.format())
	pic.reference = 0
	pic.long = false
	pic.fieldPic = d.structure != picFrame
	pic.frameNum = d.poc.frameNum
	pic.key = false
	pic.mmcoReset = false
	pic.recovered = 0
	pic.invalidGap = false
	pic.bType = sh.typ == sliceB
	pic.iType = sh.typ == sliceI
	pic.fieldPoc = [2]int{intMax, intMax}
	pic.mbaff = d.sps.mbaff && d.structure == picFrame
	pic.tag = d.tag
	pic.refCount = [2][2]int{}
	d.cur = pic
	d.nextOut = nil
	return nil
}

// outputting is whether p was given by the call in progress.
func (d *Decoder) outputting(p *picture) bool {
	for _, q := range d.out[:d.nOut] {
		if q == p {
			return true
		}
	}
	return false
}

func (d *Decoder) resetSliceTable() {
	t := d.sliceTable
	if d.structure == picFrame {
		for i := range t {
			t[i] = -1
		}
		return
	}
	for y := 0; y < d.mbH; y++ {
		if (y&1 == 1) == (d.structure == picBottom) {
			row := t[y*d.mbW : (y+1)*d.mbW]
			for i := range row {
				row[i] = -1
			}
		}
	}
}

// fillGap makes a frame for a missing frame_num, as h264_field_start
// does: a copy of the latest reference.
func (d *Decoder) fillGap() error {
	if d.Accel != nil {
		return ErrUnsupported
	}
	var prev *picture
	if d.nShort > 0 {
		prev = d.shortRef[0]
	}
	if !d.sps.gapsAllowed {
		for i := range d.lastPocs {
			d.lastPocs[i] = intMin
		}
	}
	savedStructure := d.structure
	if err := d.frameStart(&sliceHeader{}); err != nil {
		return err
	}
	d.structure = savedStructure
	d.poc.prevFrameNum = (d.poc.prevFrameNum + 1) % (1 << d.sps.log2MaxFrameNum)
	d.cur.frameNum = d.poc.prevFrameNum
	d.cur.invalidGap = !d.sps.gapsAllowed
	d.explicitMk = false
	if !d.markRefs() && d.explode() {
		return ErrFormat
	}
	if d.nShort > 0 {
		g := d.shortRef[0]
		switch {
		case g == prev:
		case prev != nil && g.f.same(&prev.f):
			copy(g.buf, prev.buf)
			copy(g.mbType, prev.mbType)
			for l := range 2 {
				copy(g.mv[l], prev.mv[l])
				copy(g.ref[l], prev.ref[l])
			}
			g.poc = prev.poc + 2
			g.fieldPoc = prev.fieldPoc
			g.gray = prev.gray
		case d.frameRecov == 0:
			d.grey(g)
			g.gray = true
		default:
			// FFmpeg leaves the frame as get_buffer2 gave it, which
			// Chrome's FrameBufferPool zeroes when it makes a buffer.
			d.zero(g)
		}
		g.frameNum = d.poc.prevFrameNum
	}
	return nil
}

// zero clears a picture as a buffer Chrome's FrameBufferPool makes, and
// the tables of FFmpeg's pools, are cleared.
func (d *Decoder) zero(p *picture) {
	clear(p.buf)
	clear(p.mbType)
	for l := range 2 {
		clear(p.mv[l])
		clear(p.ref[l])
	}
}

// fillUndecoded clears the macroblocks of the current field or frame that
// no slice decoded. Chrome's FFmpeg is built without error resilience, so
// nothing conceals them: they keep what the buffer held, which is zeros
// where FrameBufferPool made it and an older picture where it reuses one.
func (d *Decoder) fillUndecoded() {
	p := d.cur
	if p == nil || p.buf == nil || d.Accel != nil || d.sliceTable == nil {
		return
	}
	field := d.structure != picFrame
	for y := range d.mbH {
		if field && (y&1 == 1) != (d.structure == picBottom) {
			continue
		}
		for x, n := range d.sliceTable[y*d.mbW : (y+1)*d.mbW] {
			if n < 0 {
				d.clearMB(p, x, y, field)
			}
		}
	}
}

// clearMB zeroes the samples and motion of macroblock (x, y), which in a
// field picture has the field's lines.
func (d *Decoder) clearMB(p *picture, x, y int, field bool) {
	for c := range 3 {
		w, h := 16, 16
		if c > 0 {
			if d.chroma == 0 {
				break
			}
			w, h = d.cw, d.ch
		}
		w <<= d.pixShift
		y0, step := y*h, 1
		if field {
			y0, step = (y>>1)*2*h+y&1, 2
		}
		for k := range h {
			o := p.off[c] + (y0+k*step)*p.stride[c] + x*w
			clear(p.buf[o : o+w])
		}
	}
	a := y*d.mbW + x
	p.mbType[a] = 0
	for l := range 2 {
		clear(p.mv[l][a*16 : a*16+16])
		clear(p.ref[l][a*4 : a*4+4])
	}
}

// grey fills a picture with mid-grey, as FFmpeg's color_frame does.
func (d *Decoder) grey(p *picture) {
	v := 1 << (p.f.bitDepth - 1)
	if p.f.bitDepth == 8 {
		for i := range p.buf {
			p.buf[i] = byte(v)
		}
		return
	}
	for i := 0; i+1 < len(p.buf); i += 2 {
		p.buf[i], p.buf[i+1] = byte(v), byte(v>>8)
	}
}

// initPOC is ff_h264_init_poc (8.2.1).
func (d *Decoder) initPOC(refIdc int) bool {
	s := &d.sps
	pc := &d.poc
	maxFrameNum := 1 << s.log2MaxFrameNum
	pc.frameNumOffset = pc.prevFrameNumOffset
	if pc.frameNum < pc.prevFrameNum {
		pc.frameNumOffset += maxFrameNum
	}
	var fp [2]int64
	switch s.pocType {
	case 0:
		maxLsb := 1 << s.log2MaxPocLsb
		if pc.prevPocLsb < 0 {
			pc.prevPocLsb = pc.pocLsb
		}
		switch {
		case pc.pocLsb < pc.prevPocLsb && pc.prevPocLsb-pc.pocLsb >= maxLsb/2:
			pc.pocMsb = pc.prevPocMsb + maxLsb
		case pc.pocLsb > pc.prevPocLsb && pc.prevPocLsb-pc.pocLsb < -maxLsb/2:
			pc.pocMsb = pc.prevPocMsb - maxLsb
		default:
			pc.pocMsb = pc.prevPocMsb
		}
		fp[0] = int64(pc.pocMsb + pc.pocLsb)
		fp[1] = fp[0]
		if d.structure == picFrame {
			fp[1] += int64(pc.deltaPocBottom)
		}
	case 1:
		abs := 0
		if s.pocCycle != 0 {
			abs = pc.frameNumOffset + pc.frameNum
		}
		if refIdc == 0 && abs > 0 {
			abs--
		}
		var perCycle, expected int64
		for i := range s.pocCycle {
			perCycle += int64(s.offsetRefFrame[i])
		}
		if abs > 0 {
			cnt := (abs - 1) / s.pocCycle
			in := (abs - 1) % s.pocCycle
			expected = int64(cnt) * perCycle
			for i := 0; i <= in; i++ {
				expected += int64(s.offsetRefFrame[i])
			}
		}
		if refIdc == 0 {
			expected += int64(s.offsetNonRef)
		}
		fp[0] = expected + int64(pc.deltaPoc[0])
		fp[1] = fp[0] + int64(s.offsetTopToBottom)
		if d.structure == picFrame {
			fp[1] += int64(pc.deltaPoc[1])
		}
	default:
		poc := int64(2 * (pc.frameNumOffset + pc.frameNum))
		if refIdc == 0 {
			poc--
		}
		fp[0], fp[1] = poc, poc
	}
	if fp[0] != int64(int32(fp[0])) || fp[1] != int64(int32(fp[1])) {
		return false
	}
	c := d.cur
	if d.structure != picBottom {
		c.fieldPoc[0] = int(fp[0])
	}
	if d.structure != picTop {
		c.fieldPoc[1] = int(fp[1])
	}
	c.poc = min(c.fieldPoc[0], c.fieldPoc[1])
	return true
}

// selectOutput is h264_select_output_frame: the current picture joins
// those waiting to be output, and the one to output after it, if any, is
// chosen.
func (d *Decoder) selectOutput() {
	s := &d.sps
	cur := d.cur
	cur.mmcoReset = d.mmcoReset
	d.mmcoReset = false
	if s.restriction {
		d.hasBFrames = max(d.hasBFrames, s.numReorder)
	}
	const maxDPB = 16
	i := 0
	for ; ; i++ {
		if i == maxDPB || cur.poc < d.lastPocs[i] {
			if i > 0 {
				d.lastPocs[i-1] = cur.poc
			}
			break
		} else if i > 0 {
			d.lastPocs[i-1] = d.lastPocs[i]
		}
	}
	ooo := maxDPB - i
	if cur.bType || (d.lastPocs[maxDPB-2] > intMin && int64(d.lastPocs[maxDPB-1])-int64(d.lastPocs[maxDPB-2]) > 2) {
		ooo = max(ooo, 1)
	}
	if ooo == maxDPB {
		for j := 1; j < maxDPB; j++ {
			d.lastPocs[j] = intMin
		}
		d.lastPocs[0] = cur.poc
		cur.mmcoReset = true
	} else if d.hasBFrames < ooo && !s.restriction {
		d.hasBFrames = ooo
	}
	pics := 0
	for d.delayed[pics] != nil {
		pics++
	}
	if pics >= len(d.delayed)-1 {
		return
	}
	d.delayed[pics] = cur
	pics++
	if cur.reference == 0 {
		cur.reference = delayedRef
	}
	out, idx := d.delayed[0], 0
	for j := 1; d.delayed[j] != nil && !d.delayed[j].key && !d.delayed[j].mmcoReset; j++ {
		if d.delayed[j].poc < out.poc {
			out, idx = d.delayed[j], j
		}
	}
	if d.hasBFrames == 0 && (d.delayed[0].key || d.delayed[0].mmcoReset) {
		d.nextOutPoc = intMin
	}
	outOfOrder := out.poc < d.nextOutPoc
	if outOfOrder || pics > d.hasBFrames {
		out.reference &^= delayedRef
		copy(d.delayed[idx:], d.delayed[idx+1:])
		d.delayed[len(d.delayed)-1] = nil
	}
	if !outOfOrder && pics > d.hasBFrames {
		d.nextOut = out
		if idx == 0 && d.delayed[0] != nil && (d.delayed[0].key || d.delayed[0].mmcoReset) {
			d.nextOutPoc = intMin
		} else {
			d.nextOutPoc = out.poc
		}
		d.frameRecov |= out.recovered
		out.recovered |= d.frameRecov & recoveredSEI
		if out.recovered == 0 && !outputCorrupt {
			d.nextOut = nil
		}
	}
}

// outputCorrupt is FFmpeg's AV_CODEC_FLAG_OUTPUT_CORRUPT, which Chrome
// leaves unset: pictures decoded before the stream recovers are dropped.
const outputCorrupt = false

// fieldEnd is ff_h264_field_end; false where the reference marking
// failed.
func (d *Decoder) fieldEnd() bool {
	ok := true
	d.fillUndecoded()
	if !d.droppable {
		ok = d.markRefs()
		d.poc.prevPocMsb = d.poc.pocMsb
		d.poc.prevPocLsb = d.poc.pocLsb
	}
	d.poc.prevFrameNumOffset = d.poc.frameNumOffset
	d.poc.prevFrameNum = d.poc.frameNum
	d.curSlice = 0
	if d.accelOn {
		d.accelOn = false
		if err := d.Accel.EndFrame(); err != nil && d.accelErr == nil {
			d.accelErr = err
		}
	}
	return ok
}
