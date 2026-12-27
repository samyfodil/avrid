package h264

func mid(a, b, c int16) int16 {
	if a > b {
		a, b = b, a
	}
	if b > c {
		b = c
	}
	if a > b {
		return a
	}
	return b
}

// diagonal is fetch_diagonal_mv: the motion of the block above and right
// of the partition at idx, part blocks wide, or of the one above and left
// where that is not available.
func (s *slice) diagonal(idx, part, l int) (int8, mvec) {
	if s.mbaff {
		if r, mv, ok := s.diagonalMBAFF(idx, part, l); ok {
			return r, mv
		}
	}
	if r := s.refCache[l][idx-8+part]; r != refNA {
		return r, s.mvCache[l][idx-8+part]
	}
	return s.refCache[l][idx-8-1], s.mvCache[l][idx-8-1]
}

// predMotion is the motion vector prediction of 8.4.1.3, as FFmpeg's
// pred_motion does it.
func (s *slice) predMotion(idx, part, l, ref int) (int, int) {
	r := int8(ref)
	topRef, leftRef := s.refCache[l][idx-8], s.refCache[l][idx-1]
	a, b := s.mvCache[l][idx-1], s.mvCache[l][idx-8]
	diagRef, c := s.diagonal(idx, part, l)
	n := 0
	if diagRef == r {
		n++
	}
	if topRef == r {
		n++
	}
	if leftRef == r {
		n++
	}
	switch {
	case n > 1:
	case n == 1:
		switch {
		case leftRef == r:
			return int(a[0]), int(a[1])
		case topRef == r:
			return int(b[0]), int(b[1])
		}
		return int(c[0]), int(c[1])
	case topRef == refNA && diagRef == refNA && leftRef != refNA:
		return int(a[0]), int(a[1])
	}
	return int(mid(a[0], b[0], c[0])), int(mid(a[1], b[1], c[1]))
}

// predPartMV predicts the motion vector of partition i of a 16×16, 16×8
// or 8×16 macroblock (8.4.1.3, with the directional rules for 16×8 and
// 8×16).
func (s *slice) predPartMV(typ uint32, i, l, ref int) (int, int) {
	r := int8(ref)
	switch {
	case typ&mb16x8 != 0:
		if i == 0 {
			if s.refCache[l][c8(0, -1)] == r {
				v := s.mvCache[l][c8(0, -1)]
				return int(v[0]), int(v[1])
			}
			return s.predMotion(c8(0, 0), 4, l, ref)
		}
		if s.refCache[l][c8(-1, 2)] == r {
			v := s.mvCache[l][c8(-1, 2)]
			return int(v[0]), int(v[1])
		}
		return s.predMotion(c8(0, 2), 4, l, ref)
	case typ&mb8x16 != 0:
		if i == 0 {
			if s.refCache[l][c8(-1, 0)] == r {
				v := s.mvCache[l][c8(-1, 0)]
				return int(v[0]), int(v[1])
			}
			return s.predMotion(c8(0, 0), 2, l, ref)
		}
		if dr, c := s.diagonal(c8(2, 0), 2, l); dr == r {
			return int(c[0]), int(c[1])
		}
		return s.predMotion(c8(2, 0), 2, l, ref)
	}
	return s.predMotion(c8(0, 0), 4, l, ref)
}

// predPSkip sets the motion of a P_Skip macroblock (8.4.1.1).
func (d *Decoder) predPSkip() {
	s := &d.s
	s.fillRef(0, c8(0, 0), 4, 4, 0)
	var mx, my int
	zero := s.left < 0 || s.top < 0
	if !zero {
		a, b := s.mvCache[0][c8(-1, 0)], s.mvCache[0][c8(0, -1)]
		if s.refCache[0][c8(-1, 0)] == 0 && a == (mvec{}) || s.refCache[0][c8(0, -1)] == 0 && b == (mvec{}) {
			zero = true
		}
	}
	if !zero {
		mx, my = s.predMotion(c8(0, 0), 4, 0, 0)
	}
	s.fillMV(0, c8(0, 0), 4, 4, mvec{int16(mx), int16(my)})
}
