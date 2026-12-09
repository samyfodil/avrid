package font

// ttZone is a set of points the interpreter moves: the twilight zone or
// the glyph's own points, phantom points last.
type ttZone struct {
	unscaled []ahPoint // font units; for a composite, its scaled points
	original []ahPoint
	points   []ahPoint
	flags    []uint8
	contours []uint16
}

func (z *ttZone) point(i uint) (ahPoint, error) {
	if i >= uint(len(z.points)) {
		return ahPoint{}, errTTPoint
	}
	return z.points[i], nil
}

func (z *ttZone) orig(i uint) (ahPoint, error) {
	if i >= uint(len(z.original)) {
		return ahPoint{}, errTTPoint
	}
	return z.original[i], nil
}

func (z *ttZone) unscaledAt(i uint) ahPoint {
	if i >= uint(len(z.unscaled)) {
		return ahPoint{}
	}
	return z.unscaled[i]
}

func (z *ttZone) contour(i uint) (uint, error) {
	if i >= uint(len(z.contours)) {
		return 0, errTTContour
	}
	return uint(z.contours[i]), nil
}

func (z *ttZone) touch(i uint, axis uint8) error {
	if i >= uint(len(z.flags)) {
		return errTTPoint
	}
	z.flags[i] |= ttTouchMarker(axis)
	return nil
}

func (z *ttZone) untouch(i uint, axis uint8) error {
	if i >= uint(len(z.flags)) {
		return errTTPoint
	}
	z.flags[i] &^= ttTouchMarker(axis)
	return nil
}

func (z *ttZone) isTouched(i uint, axis uint8) (bool, error) {
	if i >= uint(len(z.flags)) {
		return false, errTTPoint
	}
	return z.flags[i]&ttTouchMarker(axis) != 0, nil
}

func ttCoord(p *ahPoint, axis uint8) *int32 {
	if axis == ttAxisX {
		return &p.x
	}
	return &p.y
}

// iup is IUP: it moves each contour's untouched points along axis as its
// touched neighbors moved.
func (z *ttZone) iup(axis uint8) error {
	point := uint(0)
	for i := range z.contours {
		end := uint(z.contours[i])
		first := point
		if end >= uint(len(z.points)) {
			end = uint(len(z.points)) - 1
		}
		for point <= end {
			t, err := z.isTouched(point, axis)
			if err != nil {
				return err
			}
			if t {
				break
			}
			point++
		}
		if point > end {
			continue
		}
		firstTouched, cur := point, point
		point++
		for point <= end {
			t, err := z.isTouched(point, axis)
			if err != nil {
				return err
			}
			if t {
				if err := z.iupInterpolate(axis, cur+1, point-1, cur, point); err != nil {
					return err
				}
				cur = point
			}
			point++
		}
		if cur == firstTouched {
			if err := z.iupShift(axis, first, end, cur); err != nil {
				return err
			}
			continue
		}
		if err := z.iupInterpolate(axis, cur+1, end, cur, firstTouched); err != nil {
			return err
		}
		if firstTouched > 0 {
			if err := z.iupInterpolate(axis, first, firstTouched-1, cur, firstTouched); err != nil {
				return err
			}
		}
	}
	return nil
}

func (z *ttZone) iupShift(axis uint8, p1, p2, p uint) error {
	if p1 > p2 || p1 > p || p > p2 {
		return nil
	}
	pt, err := z.point(p)
	if err != nil {
		return err
	}
	o, err := z.orig(p)
	if err != nil {
		return err
	}
	delta := *ttCoord(&pt, axis) - *ttCoord(&o, axis)
	if delta == 0 {
		return nil
	}
	if p2 >= uint(len(z.points)) {
		return errTTPoint
	}
	for i := p1; i <= p2; i++ {
		if i != p {
			*ttCoord(&z.points[i], axis) += delta
		}
	}
	return nil
}

func (z *ttZone) iupInterpolate(axis uint8, p1, p2, ref1, ref2 uint) error {
	if p1 > p2 {
		return nil
	}
	n := uint(len(z.points))
	if ref1 >= n || ref2 >= n {
		return nil
	}
	u1, u2 := z.unscaledAt(ref1), z.unscaledAt(ref2)
	orus1, orus2 := *ttCoord(&u1, axis), *ttCoord(&u2, axis)
	if orus1 > orus2 {
		orus1, orus2 = orus2, orus1
		ref1, ref2 = ref2, ref1
	}
	o1, err := z.orig(ref1)
	if err != nil {
		return err
	}
	o2, err := z.orig(ref2)
	if err != nil {
		return err
	}
	org1, org2 := *ttCoord(&o1, axis), *ttCoord(&o2, axis)
	cur1, cur2 := *ttCoord(&z.points[ref1], axis), *ttCoord(&z.points[ref2], axis)
	delta1, delta2 := cur1-org1, cur2-org2
	if p2 >= uint(len(z.original)) || p2 >= uint(len(z.unscaled)) || p2 >= n {
		return errTTPoint
	}
	same := cur1 == cur2 || orus1 == orus2
	var scale int32
	if !same {
		scale = ttDiv(cur2-cur1, orus2-orus1)
	}
	for i := p1; i <= p2; i++ {
		a := *ttCoord(&z.original[i], axis)
		var v int32
		switch {
		case a <= org1:
			v = a + delta1
		case a >= org2:
			v = a + delta2
		case same:
			v = cur1
		default:
			v = cur1 + ahFixedMul(*ttCoord(&z.unscaled[i], axis)-orus1, scale)
		}
		*ttCoord(&z.points[i], axis) = v
	}
	return nil
}

// inBounds reports whether the points lie in their zones, allowing one
// past the end as Skrifa does.
func (g *ttGraphics) inBounds(zp uint8, i uint) bool {
	return i <= uint(len(g.zones[zp].points))
}

func (g *ttGraphics) moveOriginal(zp uint8, i uint, d int32) error {
	z := &g.zones[zp]
	if i >= uint(len(z.original)) {
		return errTTPoint
	}
	p := &z.original[i]
	switch g.fAxis {
	case ttAxisX:
		p.x += d
	case ttAxisY:
		p.y += d
	default:
		if g.fv.x != 0 {
			p.x += ttMulDiv(d, g.fv.x, g.fdotp)
		}
		if g.fv.y != 0 {
			p.y += ttMulDiv(d, g.fv.y, g.fdotp)
		}
	}
	return nil
}

// movePoint moves point i of zone zp d along the projection vector, in
// the freedom vector's direction, touching it; backward compatibility
// keeps x, and y once both IUPs ran.
func (g *ttGraphics) movePoint(zp uint8, i uint, d int32) error {
	backCompat := g.backCompat
	frozenY := backCompat && g.didIUPX && g.didIUPY
	z := &g.zones[zp]
	if i >= uint(len(z.points)) {
		return errTTPoint
	}
	p := &z.points[i]
	switch g.fAxis {
	case ttAxisX:
		if !backCompat {
			p.x += d
		}
		return z.touch(i, ttAxisX)
	case ttAxisY:
		if !frozenY {
			p.y += d
		}
		return z.touch(i, ttAxisY)
	}
	if g.fv.x != 0 {
		if !backCompat {
			p.x += ttMulDiv(d, g.fv.x, g.fdotp)
		}
		if err := z.touch(i, ttAxisX); err != nil {
			return err
		}
	}
	if g.fv.y != 0 {
		if !frozenY {
			p.y += ttMulDiv(d, g.fv.y, g.fdotp)
		}
		return z.touch(i, ttAxisY)
	}
	return nil
}

func (g *ttGraphics) moveZP2Point(i uint, dx, dy int32, touch bool) error {
	backCompat := g.backCompat
	frozenY := backCompat && g.didIUPX && g.didIUPY
	z := &g.zones[g.zp2]
	if g.fv.x != 0 {
		if !backCompat {
			if i >= uint(len(z.points)) {
				return errTTPoint
			}
			z.points[i].x += dx
		}
		if touch {
			if err := z.touch(i, ttAxisX); err != nil {
				return err
			}
		}
	}
	if g.fv.y != 0 {
		if !frozenY {
			if i >= uint(len(z.points)) {
				return errTTPoint
			}
			z.points[i].y += dy
		}
		if touch {
			return z.touch(i, ttAxisY)
		}
	}
	return nil
}

type ttDisplacement struct {
	zone   uint8
	point  uint
	dx, dy int32
}

func (g *ttGraphics) displacement(op byte) (ttDisplacement, error) {
	zone, i := g.zp1, g.rp2
	if op&1 != 0 {
		zone, i = g.zp0, g.rp1
	}
	z := &g.zones[zone]
	p, err := z.point(i)
	if err != nil {
		return ttDisplacement{}, err
	}
	o, err := z.orig(i)
	if err != nil {
		return ttDisplacement{}, err
	}
	d := g.project(p, o)
	return ttDisplacement{zone, i, ttMulDiv(d, g.fv.x, g.fdotp), ttMulDiv(d, g.fv.y, g.fdotp)}, nil
}

func (e *ttEngine) opFlipPt() error {
	g := &e.g
	n := g.loop
	g.loop = 1
	if g.backCompat && g.didIUPX && g.didIUPY {
		for range n {
			e.pop()
		}
		return nil
	}
	z := &g.zones[1]
	for range n {
		p := uint(e.pop())
		if p >= uint(len(z.flags)) {
			return errTTPoint
		}
		z.flags[p] ^= 1
	}
	return nil
}

func (e *ttEngine) opFlipRange(on bool) error {
	hi, lo := uint(e.pop()), uint(e.pop())
	if hi == ^uint(0) {
		return errTTPoint
	}
	hi++
	g := &e.g
	if g.backCompat && g.didIUPX && g.didIUPY {
		return nil
	}
	z := &g.zones[1]
	if lo > hi || hi > uint(len(z.flags)) {
		return errTTPoint
	}
	for i := lo; i < hi; i++ {
		if on {
			z.flags[i] |= 1
		} else {
			z.flags[i] &^= 1
		}
	}
	return nil
}

func (e *ttEngine) opSHP(op byte) error {
	g := &e.g
	d, err := g.displacement(op)
	if err != nil {
		return err
	}
	n := g.loop
	g.loop = 1
	for range n {
		if err := g.moveZP2Point(uint(e.pop()), d.dx, d.dy, true); err != nil {
			return err
		}
	}
	return nil
}

func (e *ttEngine) opSHC(op byte) error {
	g := &e.g
	c := uint(e.pop())
	z := &g.zones[g.zp2]
	if c >= uint(len(z.contours)) {
		return nil
	}
	d, err := g.displacement(op)
	if err != nil {
		return err
	}
	start := uint(0)
	if c != 0 {
		s, err := z.contour(c - 1)
		if err != nil {
			return err
		}
		start = s + 1
	}
	var end uint
	if g.zp2 == 0 {
		end = uint(len(z.points))
	} else {
		s, err := z.contour(c)
		if err != nil {
			return err
		}
		end = s + 1
	}
	for i := start; i < end; i++ {
		if d.zone != g.zp2 || d.point != i {
			if err := g.moveZP2Point(i, d.dx, d.dy, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *ttEngine) opSHZ(op byte) error {
	if v := e.pop(); v != 0 && v != 1 {
		return errTTZone
	}
	g := &e.g
	d, err := g.displacement(op)
	if err != nil {
		return err
	}
	z := &g.zones[g.zp2]
	var end uint
	switch {
	case g.zp2 == 0:
		end = uint(len(z.points))
	case len(z.contours) > 0:
		end = uint(z.contours[len(z.contours)-1]) + 1
	}
	for i := range end {
		if d.zone != g.zp2 || i != d.point {
			if err := g.moveZP2Point(i, d.dx, d.dy, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *ttEngine) opSHPIX() error {
	g := &e.g
	twilight := g.zp0 == 0 || g.zp1 == 0 || g.zp2 == 0
	amount := e.pop()
	dx, dy := ttMul14(amount, g.fv.x), ttMul14(amount, g.fv.y)
	n := g.loop
	g.loop = 1
	didIUP := g.didIUPX && g.didIUPY
	for range n {
		p := uint(e.pop())
		move := true
		if g.backCompat {
			move = twilight
			if !move && !didIUP {
				if g.isComposite && g.fv.y != 0 {
					move = true
				} else {
					t, err := g.zones[g.zp2].isTouched(p, ttAxisY)
					if err != nil {
						return err
					}
					move = t
				}
			}
		}
		if move {
			if err := g.moveZP2Point(p, dx, dy, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *ttEngine) opMSIRP(op byte) error {
	g := &e.g
	dist := e.pop()
	p := uint(e.pop())
	if !g.inBounds(g.zp1, p) || !g.inBounds(g.zp0, g.rp0) {
		return nil
	}
	z0, z1 := &g.zones[g.zp0], &g.zones[g.zp1]
	if g.zp1 == 0 {
		o, err := z0.orig(g.rp0)
		if err != nil {
			return err
		}
		if p >= uint(len(z1.points)) {
			return errTTPoint
		}
		z1.points[p] = o
		if err := g.moveOriginal(g.zp1, p, dist); err != nil {
			return err
		}
		z1.points[p] = z1.original[p]
	}
	a, err := z1.point(p)
	if err != nil {
		return err
	}
	b, err := z0.point(g.rp0)
	if err != nil {
		return err
	}
	if err := g.movePoint(g.zp1, p, dist-g.project(a, b)); err != nil {
		return err
	}
	g.rp1, g.rp2 = g.rp0, p
	if op&1 != 0 {
		g.rp0 = p
	}
	return nil
}

func (e *ttEngine) opMDAP(op byte) error {
	g := &e.g
	p := uint(e.pop())
	if !g.inBounds(g.zp0, p) {
		g.rp0, g.rp1 = p, p
		return nil
	}
	var d int32
	if op&1 != 0 {
		pt, err := g.zones[g.zp0].point(p)
		if err != nil {
			return err
		}
		cur := g.project(pt, ahPoint{})
		d = g.rs.round(cur) - cur
	}
	if err := g.movePoint(g.zp0, p, d); err != nil {
		return err
	}
	g.rp0, g.rp1 = p, p
	return nil
}

func (e *ttEngine) opMIAP(op byte) error {
	g := &e.g
	entry := uint(e.pop())
	p := uint(e.pop())
	dist, err := e.cvt.get(entry)
	if err != nil {
		return err
	}
	z := &g.zones[g.zp0]
	if g.zp0 == 0 {
		if p >= uint(len(z.original)) {
			return errTTPoint
		}
		o := ahPoint{ttMul14(dist, g.fv.x), ttMul14(dist, g.fv.y)}
		z.original[p] = o
		if p >= uint(len(z.points)) {
			return errTTPoint
		}
		z.points[p] = o
	}
	pt, err := z.point(p)
	if err != nil {
		return err
	}
	od := g.project(pt, ahPoint{})
	if op&1 != 0 {
		if ahAbs(dist-od) > g.cvtCutin {
			dist = od
		}
		dist = g.rs.round(dist)
	}
	if err := g.movePoint(g.zp0, p, dist-od); err != nil {
		return err
	}
	g.rp0, g.rp1 = p, p
	return nil
}

func (e *ttEngine) opMDRP(op byte) error {
	g := &e.g
	p := uint(e.pop())
	if !g.inBounds(g.zp1, p) || !g.inBounds(g.zp0, g.rp0) {
		g.rp1, g.rp2 = g.rp0, p
		if op&16 != 0 {
			g.rp0 = p
		}
		return nil
	}
	z0, z1 := &g.zones[g.zp0], &g.zones[g.zp1]
	var od int32
	if g.zp0 == 0 || g.zp1 == 0 {
		a, err := z1.orig(p)
		if err != nil {
			return err
		}
		b, err := z0.orig(g.rp0)
		if err != nil {
			return err
		}
		od = g.dualProject(a, b)
	} else {
		od = ahFixedMul(g.dualProject(z1.unscaledAt(p), z0.unscaledAt(g.rp0)), g.unscaledToPixels())
	}
	cutin, sw := g.singleWidthCutin, g.singleWidth
	if cutin > 0 && od < sw+cutin && od > sw-cutin {
		if od >= 0 {
			od = sw
		} else {
			od = -sw
		}
	}
	d := od
	if op&4 != 0 {
		d = g.rs.round(od)
	}
	if op&8 != 0 {
		md := g.minDistance
		if od >= 0 {
			if d < md {
				d = md
			}
		} else if d > -md {
			d = -md
		}
	}
	a, err := z1.point(p)
	if err != nil {
		return err
	}
	b, err := z0.point(g.rp0)
	if err != nil {
		return err
	}
	if err := g.movePoint(g.zp1, p, d-g.project(a, b)); err != nil {
		return err
	}
	g.rp1, g.rp2 = g.rp0, p
	if op&16 != 0 {
		g.rp0 = p
	}
	return nil
}

func (e *ttEngine) opMIRP(op byte) error {
	g := &e.g
	n := uint(e.pop() + 1)
	p := uint(e.pop())
	if !g.inBounds(g.zp1, p) || !g.inBounds(g.zp0, g.rp0) || n > uint(e.cvt.len()) {
		g.rp1 = g.rp0
		if op&16 != 0 {
			g.rp0 = p
		}
		g.rp2 = p
		return nil
	}
	var cvtDist int32
	if n != 0 {
		v, err := e.cvt.get(n - 1)
		if err != nil {
			return err
		}
		cvtDist = v
	}
	cutin, sw := g.singleWidthCutin, g.singleWidth
	if ahAbs(cvtDist-sw) < cutin {
		if cvtDist >= 0 {
			cvtDist = sw
		} else {
			cvtDist = -sw
		}
	}
	z0, z1 := &g.zones[g.zp0], &g.zones[g.zp1]
	if g.zp1 == 0 {
		o, err := z0.orig(g.rp0)
		if err != nil {
			return err
		}
		if p >= uint(len(z1.original)) {
			return errTTPoint
		}
		q := ahPoint{o.x + ahFixedMul(cvtDist, g.fv.x), o.y + ahFixedMul(cvtDist, g.fv.y)}
		z1.original[p] = q
		if p >= uint(len(z1.points)) {
			return errTTPoint
		}
		z1.points[p] = q
	}
	a, err := z1.orig(p)
	if err != nil {
		return err
	}
	b, err := z0.orig(g.rp0)
	if err != nil {
		return err
	}
	od := g.dualProject(a, b)
	a, err = z1.point(p)
	if err != nil {
		return err
	}
	b, err = z0.point(g.rp0)
	if err != nil {
		return err
	}
	cur := g.project(a, b)
	if g.autoFlip && od^cvtDist < 0 {
		cvtDist = -cvtDist
	}
	d := cvtDist
	if op&4 != 0 {
		if g.zp0 == g.zp1 && ahAbs(cvtDist-od) > g.cvtCutin {
			cvtDist = od
		}
		d = g.rs.round(cvtDist)
	}
	if op&8 != 0 {
		md := g.minDistance
		if od >= 0 {
			if d < md {
				d = md
			}
		} else if d > -md {
			d = -md
		}
	}
	if err := g.movePoint(g.zp1, p, d-cur); err != nil {
		return err
	}
	g.rp1 = g.rp0
	if op&16 != 0 {
		g.rp0 = p
	}
	g.rp2 = p
	return nil
}

func (e *ttEngine) opAlignRP() error {
	g := &e.g
	n := g.loop
	g.loop = 1
	for range n {
		p := uint(e.pop())
		a, err := g.zones[g.zp1].point(p)
		if err != nil {
			return err
		}
		b, err := g.zones[g.zp0].point(g.rp0)
		if err != nil {
			return err
		}
		if err := g.movePoint(g.zp1, p, -g.project(a, b)); err != nil {
			return err
		}
	}
	return nil
}

func (e *ttEngine) opISECT() error {
	g := &e.g
	b1, b0 := uint(e.pop()), uint(e.pop())
	a1, a0 := uint(e.pop()), uint(e.pop())
	p := uint(e.pop())
	z1, z0 := &g.zones[g.zp1], &g.zones[g.zp0]
	pa0, err := z1.point(a0)
	if err != nil {
		return err
	}
	pa1, err := z1.point(a1)
	if err != nil {
		return err
	}
	pb0, err := z0.point(b0)
	if err != nil {
		return err
	}
	pb1, err := z0.point(b1)
	if err != nil {
		return err
	}
	dbx, dby := pb1.x-pb0.x, pb1.y-pb0.y
	dax, day := pa1.x-pa0.x, pa1.y-pa0.y
	dx, dy := pb0.x-pa0.x, pb0.y-pa0.y
	disc := ttMulDiv(dax, -dby, 0x40) + ttMulDiv(day, dbx, 0x40)
	dot := ttMulDiv(dax, dbx, 0x40) + ttMulDiv(day, dby, 0x40)
	z2 := &g.zones[g.zp2]
	if p >= uint(len(z2.points)) {
		return errTTPoint
	}
	if ahAbs(disc)*19 > ahAbs(dot) {
		v := ttMulDiv(dx, -dby, 0x40) + ttMulDiv(dy, dbx, 0x40)
		z2.points[p] = ahPoint{pa0.x + ttMulDiv(v, dax, disc), pa0.y + ttMulDiv(v, day, disc)}
	} else {
		z2.points[p] = ahPoint{(pa0.x + pa1.x + pb0.x + pb1.x) / 4, (pa0.y + pa1.y + pb0.y + pb1.y) / 4}
	}
	return z2.touch(p, ttBoth)
}

func (e *ttEngine) opAlignPts() error {
	p2, p1 := uint(e.pop()), uint(e.pop())
	g := &e.g
	a, err := g.zones[g.zp0].point(p2)
	if err != nil {
		return err
	}
	b, err := g.zones[g.zp1].point(p1)
	if err != nil {
		return err
	}
	d := g.project(a, b) / 2
	if err := g.movePoint(g.zp1, p1, d); err != nil {
		return err
	}
	return g.movePoint(g.zp0, p2, -d)
}

func (e *ttEngine) opIP() error {
	g := &e.g
	n := g.loop
	g.loop = 1
	if !g.inBounds(g.zp0, g.rp1) || !g.inBounds(g.zp1, g.rp2) {
		return nil
	}
	twilight := g.zp0 == 0 || g.zp1 == 0 || g.zp2 == 0
	z0, z1, z2 := &g.zones[g.zp0], &g.zones[g.zp1], &g.zones[g.zp2]
	var base, rp2 ahPoint
	if twilight {
		var err error
		if base, err = z0.orig(g.rp1); err != nil {
			return err
		}
		if rp2, err = z1.orig(g.rp2); err != nil {
			return err
		}
	} else {
		base, rp2 = z0.unscaledAt(g.rp1), z1.unscaledAt(g.rp2)
	}
	curBase, err := z0.point(g.rp1)
	if err != nil {
		return err
	}
	oldRange := g.dualProject(rp2, base)
	c, err := z1.point(g.rp2)
	if err != nil {
		return err
	}
	curRange := g.project(c, curBase)
	for range n {
		p := uint(e.pop())
		if !g.inBounds(g.zp2, p) {
			continue
		}
		var o ahPoint
		if twilight {
			if o, err = z2.orig(p); err != nil {
				return err
			}
		} else {
			o = z2.unscaledAt(p)
		}
		od := g.dualProject(o, base)
		pt, err := z2.point(p)
		if err != nil {
			return err
		}
		cur := g.project(pt, curBase)
		var nd int32
		if od != 0 {
			nd = od
			if oldRange != 0 {
				nd = ttMulDiv(od, curRange, oldRange)
			}
		}
		if err := g.movePoint(g.zp2, p, nd-cur); err != nil {
			return err
		}
	}
	return nil
}

func (e *ttEngine) opIUP(op byte) error {
	g := &e.g
	axis := uint8(ttAxisY)
	if op&1 != 0 {
		axis = ttAxisX
	}
	run := true
	if g.backCompat {
		if g.didIUPX && g.didIUPY {
			run = false
		}
		if axis == ttAxisX {
			g.didIUPX = true
		} else {
			g.didIUPY = true
		}
	}
	if !run {
		return nil
	}
	return g.zones[1].iup(axis)
}

func (e *ttEngine) opUTP() error {
	p := uint(e.pop())
	g := &e.g
	var axis uint8
	switch {
	case g.fv.x != 0 && g.fv.y != 0:
		axis = ttBoth
	case g.fv.x != 0:
		axis = ttAxisX
	case g.fv.y != 0:
		axis = ttAxisY
	default:
		return nil
	}
	return g.zones[g.zp0].untouch(p, axis)
}
