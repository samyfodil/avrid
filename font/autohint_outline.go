package font

// Directions, with skrifa's (FreeType's) values.
const (
	ahDirNone  int8 = 4
	ahDirRight int8 = 1
	ahDirLeft  int8 = -1
	ahDirUp    int8 = 2
	ahDirDown  int8 = -2
)

func ahDirection(dx, dy int32) int8 {
	var dir int8
	var long, short int32
	if dy >= dx {
		if dy >= -dx {
			dir, long, short = ahDirUp, dy, dx
		} else {
			dir, long, short = ahDirLeft, -dx, dy
		}
	} else if dy >= -dx {
		dir, long, short = ahDirRight, dx, dy
	} else {
		dir, long, short = ahDirDown, -dy, dx
	}
	if long <= 14*ahAbsI(short) {
		return ahDirNone
	}
	return dir
}

func ahOpposite(a, b int8) bool { return a+b == 0 }

func ahSameAxis(a, b int8) bool {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	return a == b
}

func ahNormalize(d int8) int8 {
	switch d {
	case ahDirLeft:
		return ahDirRight
	case ahDirDown:
		return ahDirUp
	}
	return d
}

// Point flag bits: read-fonts' on-curve bit and its point markers.
const (
	ahOnCurve  = 0x01
	ahWeak     = 0x02
	ahNear     = 0x08
	ahTouchedX = 0x10
	ahTouchedY = 0x20
)

const (
	ahOrientNone = iota
	ahOrientCW
	ahOrientCCW
)

type ahOutlinePoint struct {
	flags          uint8
	fx, fy         int32
	ox, oy         int32
	x, y           int32
	inDir, outDir  int8
	u, v           int32
	nextIx, prevIx uint16
}

type ahContour struct{ first, last uint16 }

func (c ahContour) next(i int) int {
	if i >= int(c.last) {
		return int(c.first)
	}
	return i + 1
}

func (c ahContour) prev(i int) int {
	if i <= int(c.first) {
		return int(c.last)
	}
	return i - 1
}

type ahOutline struct {
	upem        int32
	orientation int
	points      []ahOutlinePoint
	contours    []ahContour
	advance     int32
}

// fill matches skrifa's Outline::fill in its JIT quirks mode.
func (o *ahOutline) fill(f *Font, g uint32, l *ahGlyfLoader) error {
	o.points, o.contours = o.points[:0], o.contours[:0]
	o.upem, o.advance = 0, 0
	adv, err := l.load(f, g, o.push)
	if err != nil {
		return err
	}
	o.advance = adv
	o.upem = int32(f.UnitsPerEm)
	near := 20 * o.upem / 2048
	o.linkPoints()
	o.markNearPoints(near)
	o.computeDirections(near)
	o.simplifyTopology()
	o.checkWeakPoints()
	o.computeOrientation()
	return nil
}

func (o *ahOutline) push(p ahUnscaled) error {
	ix := len(o.points)
	if ix > 0xFFFF {
		return errAhGlyph
	}
	switch {
	case p.contour, len(o.contours) == 0:
		o.contours = append(o.contours, ahContour{uint16(ix), uint16(ix)})
	default:
		o.contours[len(o.contours)-1].last++
	}
	var fl uint8
	if p.on {
		fl = ahOnCurve
	}
	o.points = append(o.points, ahOutlinePoint{flags: fl, fx: int32(p.x), fy: int32(p.y), inDir: ahDirNone, outDir: ahDirNone})
	return nil
}

func (o *ahOutline) linkPoints() {
	for _, c := range o.contours {
		if int(c.last) >= len(o.points) {
			continue
		}
		prev := c.last
		for ix := int(c.first); ix <= int(c.last); ix++ {
			p := &o.points[ix]
			p.prevIx = prev
			prev = uint16(ix)
			p.nextIx = uint16(ix + 1)
		}
		o.points[c.last].nextIx = c.first
	}
}

func (o *ahOutline) markNearPoints(near int32) {
	pts := o.points
	for _, c := range o.contours {
		prev := int(c.last)
		for ix := int(c.first); ix <= int(c.last); ix++ {
			p := pts[ix]
			q := &pts[prev]
			if ahAbsI(p.fx-q.fx)+ahAbsI(p.fy-q.fy) < near {
				q.flags |= ahNear
			}
			prev = ix
		}
	}
}

func (o *ahOutline) computeDirections(near int32) {
	near2 := 2*near - 1
	pts := o.points
	for _, c := range o.contours {
		first := int(c.first)
		ix := first
		prev := c.prev(first)
		point := pts[first]
		for prev != first {
			q := pts[prev]
			if ahAbsI(point.fx-q.fx)+ahAbsI(point.fy-q.fy) >= near2 {
				break
			}
			point = q
			ix = prev
			prev = c.prev(prev)
		}
		first = ix
		pts[first].u = int32(first)
		pts[first].v = int32(first)
		next := first
		ix = first
		var outX, outY int32
		for {
			pi := next
			next = c.next(pi)
			p := pts[pi]
			n := &pts[next]
			outX += n.fx - p.fx
			outY += n.fy - p.fy
			if ahAbsI(outX)+ahAbsI(outY) < near {
				n.flags |= ahWeak
				if next == first {
					break
				}
				continue
			}
			dir := ahDirection(outX, outY)
			n.inDir = dir
			n.v = int32(ix)
			cur := &pts[ix]
			cur.u = int32(next)
			cur.outDir = dir
			for in := c.next(ix); in != next; in = c.next(in) {
				pts[in].inDir = dir
				pts[in].outDir = dir
			}
			ix = next
			pts[ix].u = int32(first)
			pts[first].v = int32(ix)
			outX, outY = 0, 0
			if next == first {
				break
			}
		}
	}
}

func (o *ahOutline) simplifyTopology() {
	pts := o.points
	for i := range pts {
		p := pts[i]
		if p.flags&ahWeak != 0 {
			continue
		}
		if p.inDir == ahDirNone && p.outDir == ahDirNone {
			ui, vi := int(p.u), int(p.v)
			nu, pv := pts[ui], pts[vi]
			inX, inY := p.fx-pv.fx, p.fy-pv.fy
			outX, outY := nu.fx-p.fx, nu.fy-p.fy
			if inX^outX >= 0 && inY^outY >= 0 {
				pts[i].flags |= ahWeak
				pts[vi].u = int32(ui)
				pts[ui].v = int32(vi)
			}
		}
	}
}

func ahAbs3(x, y int32) int32 {
	x, y = ahAbsI(x), ahAbsI(y)
	if x > y {
		return x + (3*y)>>3
	}
	return y + (3*x)>>3
}

func ahCornerFlat(inX, inY, outX, outY int32) bool {
	dIn := ahAbs3(inX, inY)
	dOut := ahAbs3(outX, outY)
	dh := ahAbs3(inX+outX, inY+outY)
	return dIn+dOut-dh < dh>>4
}

func (o *ahOutline) checkWeakPoints() {
	pts := o.points
	for i := range pts {
		p := pts[i]
		if p.flags&ahWeak != 0 {
			continue
		}
		weak := false
		switch {
		case p.flags&ahOnCurve == 0:
			weak = true
		case p.outDir == p.inDir:
			if p.outDir != ahDirNone {
				weak = true
			} else {
				ui, vi := int(p.u), int(p.v)
				nu, pv := pts[ui], pts[vi]
				if ahCornerFlat(p.fx-pv.fx, p.fy-pv.fy, nu.fx-p.fx, nu.fy-p.fy) {
					weak = true
					pts[vi].u = int32(ui)
					pts[ui].v = int32(vi)
				}
			}
		case ahOpposite(p.inDir, p.outDir):
			weak = true
		}
		if weak {
			pts[i].flags |= ahWeak
		}
	}
}

func (o *ahOutline) computeOrientation() {
	o.orientation = ahOrientNone
	if len(o.points) == 0 {
		return
	}
	var area int64
	for _, c := range o.contours {
		prev := o.points[c.last]
		px, py := int64(prev.fx), int64(prev.fy)
		for _, p := range o.points[c.first : int(c.last)+1] {
			x, y := int64(p.fx), int64(p.fy)
			area += (y - py) * (x + px)
			px, py = x, y
		}
	}
	switch {
	case area < 0:
		o.orientation = ahOrientCCW
	case area > 0:
		o.orientation = ahOrientCW
	}
}

func (o *ahOutline) scale(s *ahScale) {
	for i := range o.points {
		p := &o.points[i]
		x := ahFixedMul(p.fx, s.xScale) + s.xDelta
		y := ahFixedMul(p.fy, s.yScale) + s.yDelta
		p.ox, p.x = x, x
		p.oy, p.y = y, y
	}
}
