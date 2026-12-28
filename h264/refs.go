package h264

// ref is an entry of a reference picture list: a frame, or one field of
// a frame, FFmpeg's H264Ref.
type ref struct {
	pic       *picture
	structure int // picFrame, picTop or picBottom
	poc       int
	picID     int
}

func (d *Decoder) removeAllRefs() {
	for i := range 16 {
		d.removeLong(i, 0)
	}
	for i := range d.nShort {
		d.unreference(d.shortRef[i], 0)
		d.shortRef[i] = nil
	}
	d.nShort = 0
	d.defaultRef = [2]ref{}
}

// unreference is unreference_pic: it keeps the fields of mask referenced,
// and reports whether none is.
func (d *Decoder) unreference(p *picture, mask int) bool {
	p.reference &= mask
	if p.reference != 0 {
		return false
	}
	for i := 0; d.delayed[i] != nil; i++ {
		if d.delayed[i] == p {
			p.reference = delayedRef
			break
		}
	}
	return true
}

func (d *Decoder) findShort(frameNum int) (*picture, int) {
	for i := range d.nShort {
		if d.shortRef[i].frameNum == frameNum {
			return d.shortRef[i], i
		}
	}
	return nil, -1
}

func (d *Decoder) removeShortAt(i int) {
	copy(d.shortRef[i:], d.shortRef[i+1:d.nShort])
	d.nShort--
	d.shortRef[d.nShort] = nil
}

func (d *Decoder) removeShort(frameNum, mask int) *picture {
	p, i := d.findShort(frameNum)
	if p != nil && d.unreference(p, mask) {
		d.removeShortAt(i)
	}
	return p
}

func (d *Decoder) removeLong(i, mask int) *picture {
	p := d.longRef[i]
	if p != nil && d.unreference(p, mask) {
		p.long = false
		d.longRef[i] = nil
		d.nLong--
	}
	return p
}

// picNumExtract gives the frame number or long-term index of a picture
// number, and the structure it refers to (pic_num_extract).
func (d *Decoder) picNumExtract(n int) (int, int) {
	st := d.structure
	if st != picFrame {
		if n&1 == 0 {
			st ^= picFrame
		}
		n >>= 1
	}
	return n, st
}

// markRefs is ff_h264_execute_ref_pic_marking (8.2.5); false where that
// gives an error.
func (d *Decoder) markRefs() bool {
	cur := d.cur
	failed := false
	mm := d.mmco[:d.nMMCO]
	if !d.explicitMk {
		mm = d.mmco[:0]
		if d.nShort > 0 && d.nLong+d.nShort >= d.sps.maxRefs &&
			!(d.structure != picFrame && !d.firstField && cur.reference != 0) {
			n := d.shortRef[d.nShort-1].frameNum
			if d.structure != picFrame {
				d.mmco[0] = mmcoOp{op: mmcoShort2Unused, picNum: 2 * n}
				d.mmco[1] = mmcoOp{op: mmcoShort2Unused, picNum: 2*n + 1}
				mm = d.mmco[:2]
			} else {
				d.mmco[0] = mmcoOp{op: mmcoShort2Unused, picNum: n}
				mm = d.mmco[:1]
			}
		}
	}
	assigned := false
	for _, m := range mm {
		switch m.op {
		case mmcoShort2Unused, mmcoShort2Long:
			fn, st := d.picNumExtract(m.picNum)
			p, j := d.findShort(fn)
			if p == nil {
				if m.op != mmcoShort2Long || d.longRef[m.longArg] == nil || d.longRef[m.longArg].frameNum != fn {
					failed = true
				}
				continue
			}
			if m.op == mmcoShort2Unused {
				d.removeShort(fn, st^picFrame)
			} else {
				if d.longRef[m.longArg] != p {
					d.removeLong(m.longArg, 0)
				}
				d.removeShortAt(j)
				d.longRef[m.longArg] = p
				p.long = true
				d.nLong++
			}
		case mmcoLong2Unused:
			j, st := d.picNumExtract(m.longArg)
			if j < 32 && d.longRef[j] != nil {
				d.removeLong(j, st^picFrame)
			}
		case mmcoLong:
			if d.nShort > 0 && d.shortRef[0] == cur {
				d.removeShortAt(0)
			}
			if cur.long {
				for j := range d.longRef {
					if d.longRef[j] == cur {
						d.removeLong(j, 0)
					}
				}
			}
			if d.longRef[m.longArg] != cur {
				d.removeLong(m.longArg, 0)
				d.longRef[m.longArg] = cur
				cur.long = true
				d.nLong++
			}
			cur.reference |= d.structure
			assigned = true
		case mmcoSetMaxLong:
			for j := m.longArg; j < 16; j++ {
				d.removeLong(j, 0)
			}
		case mmcoReset:
			for d.nShort > 0 {
				d.removeShort(d.shortRef[0].frameNum, 0)
			}
			for j := range 16 {
				d.removeLong(j, 0)
			}
			d.poc.frameNum = 0
			cur.frameNum = 0
			d.mmcoReset = true
			cur.mmcoReset = true
			for j := range d.lastPocs {
				d.lastPocs[j] = intMin
			}
		}
	}
	if !assigned {
		switch {
		case d.nShort > 0 && d.shortRef[0] == cur:
			cur.reference |= d.structure
		case cur.long:
			failed = true
		default:
			if d.removeShort(cur.frameNum, 0) != nil {
				failed = true
			}
			copy(d.shortRef[1:d.nShort+1], d.shortRef[:d.nShort])
			d.shortRef[0] = cur
			d.nShort++
			cur.reference |= d.structure
		}
	}
	if d.nLong+d.nShort > max(d.sps.maxRefs, 1) {
		failed = true
		if d.nLong > 0 && d.nShort == 0 {
			for i := range 16 {
				if d.longRef[i] != nil {
					d.removeLong(i, 0)
					break
				}
			}
		} else {
			d.removeShort(d.shortRef[d.nShort-1].frameNum, 0)
		}
	}
	for i := 0; i < d.nShort; i++ {
		p := d.shortRef[i]
		if p.invalidGap {
			if (cur.frameNum-p.frameNum)&(1<<d.sps.log2MaxFrameNum-1) > d.sps.maxRefs {
				d.removeShort(p.frameNum, 0)
			}
		}
	}

	// FFmpeg's detection of unmarked random access points.
	var rc [2]int
	for i := range d.ppss {
		if d.ppss[i].valid {
			rc[0] = max(rc[0], d.ppss[i].refIdxDefault[0])
			rc[1] = max(rc[1], d.ppss[i].refIdxDefault[1])
		}
	}
	field := 0
	if d.structure != picFrame {
		field = 1
	}
	noRecovery := 1
	if d.hasRecovery {
		noRecovery = 0
	}
	if !failed && d.nLong == 0 &&
		(d.nShort <= 2 || rc[0] <= 2 && rc[1] <= 1 && d.hasBFrames > 0 || rc[0] <= 1+field && rc[1] <= 1) &&
		rc[0] <= 2+field+2*noRecovery && cur.iType {
		cur.recovered |= recoveredHeuristic
		if d.hasBFrames == 0 {
			d.frameRecov |= recoveredHeuristic
		}
	}
	return !failed
}

// splitFieldCopy is split_field_copy: the reference to the field parity
// of p, or the frame, if p has it.
func splitFieldCopy(dst *ref, p *picture, parity, idAdd int) bool {
	if p.reference&parity == 0 {
		return false
	}
	*dst = ref{pic: p, structure: picFrame, poc: p.poc, picID: p.picID}
	if parity != picFrame {
		dst.structure = parity
		dst.poc = p.fieldPoc[0]
		if parity == picBottom {
			dst.poc = p.fieldPoc[1]
		}
		dst.picID = 2*dst.picID + idAdd
	}
	return true
}

// buildDefList is build_def_list: frames in order, or fields alternating
// in parity starting with sel.
func buildDefList(def []ref, in []*picture, long bool, sel int) int {
	var i [2]int
	n := 0
	for i[0] < len(in) || i[1] < len(in) {
		for i[0] < len(in) && !(in[i[0]] != nil && in[i[0]].reference&sel != 0) {
			i[0]++
		}
		for i[1] < len(in) && !(in[i[1]] != nil && in[i[1]].reference&(sel^3) != 0) {
			i[1]++
		}
		if i[0] < len(in) && n < len(def) {
			p := in[i[0]]
			p.picID = p.frameNum
			if long {
				p.picID = i[0]
			}
			splitFieldCopy(&def[n], p, sel, 1)
			n++
			i[0]++
		}
		if i[1] < len(in) && n < len(def) {
			p := in[i[1]]
			p.picID = p.frameNum
			if long {
				p.picID = i[1]
			}
			splitFieldCopy(&def[n], p, sel^3, 0)
			n++
			i[1]++
		}
	}
	return n
}

// addSorted is add_sorted: pictures with POC above limit in ascending
// order if dir is 0, below it in descending order if 1.
func addSorted(sorted []*picture, src []*picture, limit int, dir bool) int {
	n := 0
	for {
		none := intMax
		if dir {
			none = intMin
		}
		best := none
		for _, p := range src {
			if (p.poc > limit) != dir && (p.poc < best) != dir {
				best = p.poc
				sorted[n] = p
			}
		}
		if best == none {
			return n
		}
		limit = sorted[n].poc
		if dir {
			limit--
		}
		n++
	}
}

// initRefLists is h264_initialise_ref_list (8.2.4.2).
func (d *Decoder) initRefLists() {
	s := &d.s
	if s.sh.nos == sliceB {
		cur := d.cur.poc
		if d.structure != picFrame {
			cur = d.cur.fieldPoc[0]
			if d.structure == picBottom {
				cur = d.cur.fieldPoc[1]
			}
		}
		var sorted [32]*picture
		var lens [2]int
		short := d.shortRef[:d.nShort]
		for l := range 2 {
			n := addSorted(sorted[:], short, cur, l == 0)
			n += addSorted(sorted[n:], short, cur, l != 0)
			n = buildDefList(s.refList[l][:32], sorted[:n], false, d.structure)
			n += buildDefList(s.refList[l][n:32], d.longRef[:16], true, d.structure)
			for i := n; i < s.sh.refCount[l]; i++ {
				s.refList[l][i] = ref{}
			}
			lens[l] = n
		}
		if lens[0] == lens[1] && lens[1] > 1 {
			i := 0
			for i < lens[0] && s.refList[0][i].pic == s.refList[1][i].pic {
				i++
			}
			if i == lens[0] {
				s.refList[1][0], s.refList[1][1] = s.refList[1][1], s.refList[1][0]
			}
		}
	} else {
		n := buildDefList(s.refList[0][:32], d.shortRef[:d.nShort], false, d.structure)
		n += buildDefList(s.refList[0][n:32], d.longRef[:16], true, d.structure)
		for i := n; i < s.sh.refCount[0]; i++ {
			s.refList[0][i] = ref{}
		}
	}
	for l := range s.sh.listCount {
		for i := range s.sh.refCount[l] {
			if r := &s.refList[l][i]; r.pic != nil && !r.pic.f.same(&d.cur.f) {
				*r = ref{}
			}
		}
	}
	for l := range s.sh.listCount {
		d.defaultRef[l] = s.refList[l][0]
	}
}

// buildRefLists is ff_h264_build_ref_list: the initial lists, modified as
// the slice header says (8.2.4.3), with missing entries replaced.
func (d *Decoder) buildRefLists() bool {
	s := &d.s
	sh := &s.sh
	d.initRefLists()
	for l := range sh.listCount {
		pred := sh.currPicNum
		for idx := range sh.nMods[l] {
			m := sh.mods[l][idx]
			var p *picture
			var st int
			found := false
			switch m.op {
			case 0, 1:
				abs := int(m.val) + 1
				if m.val >= 1<<31 || abs > sh.maxPicNum {
					return false
				}
				if m.op == 0 {
					pred -= abs
				} else {
					pred += abs
				}
				pred &= sh.maxPicNum - 1
				var fn int
				fn, st = d.picNumExtract(pred)
				for i := d.nShort - 1; i >= 0; i-- {
					p = d.shortRef[i]
					if p.frameNum == fn && p.reference&st != 0 {
						found = true
						break
					}
				}
				if found {
					p.picID = pred
				}
			case 2:
				var li int
				li, st = d.picNumExtract(int(min(m.val, 1<<20)))
				if li > 31 {
					return false
				}
				p = d.longRef[li]
				if p != nil && p.reference&st != 0 {
					p.picID = int(m.val)
					found = true
				}
			}
			if !found || !p.f.same(&d.cur.f) {
				if d.explode() {
					return false
				}
				s.refList[l][idx] = ref{}
				continue
			}
			i := idx
			for ; i+1 < sh.refCount[l]; i++ {
				q := &s.refList[l][i]
				if q.pic != nil && p.long == q.pic.long && p.picID == q.picID {
					break
				}
			}
			for ; i > idx; i-- {
				s.refList[l][i] = s.refList[l][i-1]
			}
			s.refList[l][idx] = ref{pic: p, structure: picFrame, poc: p.poc, picID: p.picID}
			if d.structure != picFrame {
				r := &s.refList[l][idx]
				r.structure = st
				r.poc = p.fieldPoc[0]
				if st == picBottom {
					r.poc = p.fieldPoc[1]
				}
			}
		}
	}
	for l := range sh.listCount {
		for i := range sh.refCount[l] {
			r := &s.refList[l][i]
			if r.pic == nil || (d.structure == picFrame && r.pic.reference&3 != 3) {
				if d.explode() {
					return false
				}
				for j := range d.lastPocs {
					d.lastPocs[j] = intMin
				}
				dr := d.defaultRef[l]
				if dr.pic != nil && !(d.structure == picFrame && dr.pic.reference&3 != 3) {
					*r = dr
				} else {
					return false
				}
			}
			// noref_gray, on by default: a grey gap frame is not used where
			// a default reference that is not grey can be.
			if r.pic.gray && d.nonGray {
				for j := range sh.listCount {
					dr := d.defaultRef[(l+j)&1]
					if dr.pic != nil && !dr.pic.gray && !(d.structure == picFrame && dr.pic.reference&3 != 3) {
						*r = dr
						break
					}
				}
			}
		}
	}
	if d.mbaffFrame {
		for l := range sh.listCount {
			for i := range sh.refCount[l] {
				fr := s.refList[l][i]
				s.refList[l][16+2*i] = ref{pic: fr.pic, structure: picTop, poc: fr.pic.fieldPoc[0], picID: fr.picID}
				s.refList[l][16+2*i+1] = ref{pic: fr.pic, structure: picBottom, poc: fr.pic.fieldPoc[1], picID: fr.picID}
			}
		}
	}
	return true
}
