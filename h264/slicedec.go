package h264

// sliceInit prepares the decoding of a slice's macroblocks, as FFmpeg's
// h264_slice_init does.
func (d *Decoder) sliceInit(sh *sliceHeader) error {
	if d.picIDR && sh.nalType != 5 {
		return ErrFormat
	}
	fieldOrMBAFF := d.structure != picFrame || d.sps.mbaff
	mbs := d.mbW * d.mbH
	first := sh.firstMB
	if fieldOrMBAFF {
		first <<= 1
	}
	if first >= mbs || sh.firstMB >= mbs {
		return ErrFormat
	}
	s := &d.s
	s.sh = *sh
	sh = &s.sh
	d.mbaffFrame = d.sps.mbaff && d.structure == picFrame
	s.mbaff = d.mbaffFrame
	s.pic, s.mbW = d.cur, d.mbW
	s.mbX = sh.firstMB % d.mbW
	s.mbY = sh.firstMB / d.mbW
	if fieldOrMBAFF {
		s.mbY <<= 1
	}
	if d.structure == picBottom {
		s.mbY++
	}
	if sh.nos != sliceI && !d.buildRefLists() {
		return ErrFormat
	}
	s.useImplicit = false
	if d.pps.bipred == 2 && sh.nos == sliceB {
		d.implicitWeights(-1)
		if d.mbaffFrame {
			d.implicitWeights(0)
			d.implicitWeights(1)
		}
	}
	if sh.nos == sliceB && !sh.directSpatial {
		d.distScaleFactor()
	}
	d.directRefInit()
	d.curSlice++
	s.num = int32(d.curSlice)
	d.setRef2frm()
	if sh.nos == sliceI {
		d.cur.gray = false
		d.nonGray = true
	} else {
		gray := false
		for l := range sh.listCount {
			for i := range sh.refCount[l] {
				gray = gray || s.refList[l][i].pic.gray
			}
		}
		d.cur.gray = gray
	}
	d.setupDequant()
	return nil
}

// setRef2frm records which reference picture each reference index of the
// slice is, for deblocking, as h264_slice_init fills ref2frm.
func (d *Decoder) setRef2frm() {
	s := &d.s
	sh := &s.sh
	for l := range 2 {
		var ids [16]int32
		for i := range 16 {
			ids[i] = 60
			if l >= sh.listCount || i >= sh.refCount[l] || s.refList[l][i].pic == nil {
				continue
			}
			p := s.refList[l][i].pic
			for k := range d.nShort {
				if d.shortRef[k] == p {
					ids[i] = int32(k)
					break
				}
			}
			for k := range d.nLong {
				if d.longRef[k] == p {
					ids[i] = int32(d.nShort + k)
					break
				}
			}
		}
		t := &d.ref2frm[s.num&31][l]
		t[0], t[1] = -1, -1
		for i := range 16 {
			t[i+2] = 4*ids[i] + int32(s.refList[l][i].structure&3)
		}
		t[18], t[19] = -1, -1
		for i := 16; i < 48; i++ {
			t[i+4] = 4*ids[(i-16)>>1] + int32(s.refList[l][i].structure&3)
		}
	}
}

// implicitWeights is FFmpeg's implicit_weight_table (8.4.2.3.1): for the
// frame, or for field (0 top, 1 bottom) of an MBAFF frame.
func (d *Decoder) implicitWeights(field int) {
	s := &d.s
	sh := &s.sh
	wt := &sh.wt
	wt.lumaFlag = [2]bool{}
	wt.chromaFlag = [2]bool{}
	var cur, start, n0, n1 int
	if field < 0 {
		switch d.structure {
		case picFrame:
			cur = int(d.cur.poc)
		default:
			cur = int(d.cur.fieldPoc[d.structure-1])
		}
		if sh.refCount[0] == 1 && sh.refCount[1] == 1 && !d.mbaffFrame &&
			int64(s.refList[0][0].poc)+int64(s.refList[1][0].poc) == 2*int64(cur) {
			wt.use, wt.useChroma = 0, 0
			return
		}
		n0, n1 = sh.refCount[0], sh.refCount[1]
	} else {
		cur = int(d.cur.fieldPoc[field])
		start = 16
		n0, n1 = 16+2*sh.refCount[0], 16+2*sh.refCount[1]
	}
	wt.use, wt.useChroma = 2, 2
	wt.lumaDenom, wt.chromaDenom = 5, 5
	s.useImplicit = true
	for r0 := start; r0 < n0; r0++ {
		poc0 := int(s.refList[0][r0].poc)
		for r1 := start; r1 < n1; r1++ {
			w := 32
			if !s.refList[0][r0].pic.long && !s.refList[1][r1].pic.long {
				poc1 := int(s.refList[1][r1].poc)
				td := clip8(poc1 - poc0)
				if td != 0 {
					tb := clip8(cur - poc0)
					tx := (16384 + abs(td)>>1) / td
					dsf := (tb*tx + 32) >> 8
					if dsf >= -64 && dsf <= 128 {
						w = 64 - dsf
					}
				}
			}
			if field < 0 {
				s.implicit[r0][r1] = [2]int16{int16(w), int16(w)}
			} else {
				s.implicit[r0][r1][field] = int16(w)
			}
		}
	}
}

func clip8(v int) int { return min(max(v, -128), 127) }

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// decodeSlice decodes the macroblocks of the slice, as FFmpeg's
// decode_slice does, then deblocks those it decoded; false where FFmpeg
// fails the slice.
func (d *Decoder) decodeSlice(r *bitReader) bool {
	s := &d.s
	sh := &s.sh
	s.skipRun = -1
	s.qp = sh.qp
	s.lastDQ = 0
	d.setChromaQP()
	s.mbField = d.structure != picFrame
	x0, y0 := s.mbX, s.mbY
	rowStep := 1
	if d.structure != picFrame || s.mbaff {
		rowStep = 2
	}
	if d.pps.cabac {
		if !d.cabacStart(r) {
			return false
		}
	}
	// The macroblocks decoded end at (x1, y1), and so does the deblocking,
	// except that after an error FFmpeg leaves the row of the error
	// unfiltered.
	x1, y1 := s.mbX, s.mbY
	ok := true
	for {
		if s.mbX+s.mbY*d.mbW >= d.mbW*d.mbH {
			ok = false
			break
		}
		good := d.decodeMB(r)
		if good && s.mbaff {
			s.mbY++
			good = d.decodeMB(r)
			s.mbY--
		}
		if !good {
			ok = false
			break
		}
		if d.pps.cabac {
			end := s.cab.terminate()
			if s.mbX++; s.mbX >= d.mbW {
				s.mbX = 0
				s.mbY += rowStep
				if s.mbaff && s.mbY < d.mbH {
					d.predictFieldFlag()
				}
			}
			if end || s.mbY >= d.mbH {
				break
			}
			continue
		}
		if s.mbX++; s.mbX >= d.mbW {
			s.mbX = 0
			s.mbY += rowStep
			if s.mbaff && s.mbY < d.mbH {
				d.predictFieldFlag()
			}
			if s.mbY >= d.mbH {
				ok = r.left() >= 0
				break
			}
		}
		if r.left() <= 0 && s.skipRun <= 0 {
			if r.left() != 0 {
				ok = false
			}
			break
		}
	}
	if ok {
		x1, y1 = s.mbX, s.mbY
	} else {
		x1, y1 = 0, s.mbY
		if s.mbY < y0 || s.mbY == y0 && s.mbX <= x0 {
			x1, y1 = x0, y0
		}
	}
	if sh.deblock != 0 {
		d.deblockSlice(x0, y0, x1, y1, rowStep)
	}
	return ok
}

// predictFieldFlag is FFmpeg's predict_field_decoding_flag: the field
// decoding flag a skipped pair at the start of an MBAFF row takes.
func (d *Decoder) predictFieldFlag() {
	s := &d.s
	a := s.mbY * d.mbW
	var t uint32
	switch {
	case s.mbX > 0 && d.sliceTable[a-1] == s.num:
		t = d.cur.mbType[a-1]
	case s.mbY > 0 && d.sliceTable[a-d.mbW] == s.num:
		t = d.cur.mbType[a-d.mbW]
	}
	s.mbField = t&mbInterlaced != 0
}

// deblockSlice filters the macroblocks of the slice from (x0, y0) up to
// (x1, y1) in decoding order, rows rowStep apart, as FFmpeg's loop_filter
// does after each row.
func (d *Decoder) deblockSlice(x0, y0, x1, y1, rowStep int) {
	for y := y0; y <= y1 && y < d.mbH; y += rowStep {
		xa, xb := 0, d.mbW
		if y == y0 {
			xa = x0
		}
		if y == y1 {
			xb = x1
		}
		for x := xa; x < xb; x++ {
			d.deblockMB(x, y)
			if d.mbaffFrame {
				d.deblockMB(x, y+1)
			}
		}
	}
}

func (d *Decoder) decodeMB(r *bitReader) bool {
	s := &d.s
	s.addr = s.mbX + s.mbY*d.mbW
	var ok bool
	if d.pps.cabac {
		ok = d.decodeMBCabac()
	} else {
		ok = d.decodeMBCavlc(r)
	}
	return ok
}
