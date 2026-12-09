package scan

// Edges as SkAnalyticEdge and SkAnalyticEdgeBuilder build and step them.

const (
	lineEdge int8 = iota
	quadEdge
	cubicEdge
)

const defaultAccuracy = 2

type aedge struct {
	next, prev *aedge

	x, dx, upperX, y, upperY, lowerY, dy int32

	edgeType     int8
	curveCount   int8
	curveShift   uint8
	toFixedShift uint8
	winding      int8

	// Quad and cubic forward differencing state. Quads use the first eight
	// as fQx, fQy, fQDx, fQDy, fQDDx, fQDDy, fQLastX, fQLastY.
	cx, cy, cdx, cdy, cddx, cddy, clastX, clastY int32
	cdddx, cdddy                                 int32
	snappedX, snappedY                           int32
}

func quickInverse(x int32) int32 {
	if x > 0 {
		i := 1024 - x
		if i < 0 {
			return 0
		}
		return -quickInverseTable[i]
	}
	i := 1024 + x
	if i < 0 {
		return 0
	}
	return quickInverseTable[i]
}

func quickDiv(a, b int32) int32 {
	absA, absB := abs32(a), abs32(b)
	if absB >= 8 && absB < 1024 && absA < 1<<12 {
		return (a * quickInverse(b)) >> 6
	}
	return fdot6Div(a, b)
}

func snapY(y int32) int32 {
	return int32((uint32(y) + (fixed1 >> (defaultAccuracy + 1))) >> (16 - defaultAccuracy) << (16 - defaultAccuracy))
}

func edgeDY(dx, slope, dy int32) int32 {
	if dx == 0 || slope == 0 {
		return maxS32
	}
	if abs := abs32(slope); abs < 1024 {
		return quickInverse(abs)
	}
	return abs32(quickDiv(dy, dx))
}

func (e *aedge) setLine(p0, p1 Point) bool {
	x0 := fdot6ToFixed(f2i(p0.X*4*64)) >> defaultAccuracy
	y0 := snapY(fdot6ToFixed(f2i(p0.Y*4*64)) >> defaultAccuracy)
	x1 := fdot6ToFixed(f2i(p1.X*4*64)) >> defaultAccuracy
	y1 := snapY(fdot6ToFixed(f2i(p1.Y*4*64)) >> defaultAccuracy)
	winding := int8(1)
	if y0 > y1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
		winding = -1
	}
	dy := fixedToFDot6(y1 - y0)
	if dy == 0 {
		return false
	}
	dx := fixedToFDot6(x1 - x0)
	slope := quickDiv(dx, dy)
	e.x = x0
	e.dx = slope
	e.upperX = x0
	e.y = y0
	e.upperY = y0
	e.lowerY = y1
	e.dy = edgeDY(dx, slope, dy)
	e.edgeType = lineEdge
	e.curveCount = 0
	e.winding = winding
	e.curveShift = 0
	return true
}

func (e *aedge) updateLine(x0, y0, x1, y1, slope int32) bool {
	if y0 > y1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
		e.winding = -e.winding
	}
	dx := fixedToFDot6(x1 - x0)
	dy := fixedToFDot6(y1 - y0)
	if dy == 0 {
		return false
	}
	absSlope := abs32(fixedToFDot6(slope))
	e.x = x0
	e.dx = slope
	e.upperX = x0
	e.y = y0
	e.upperY = y0
	e.lowerY = y1
	if dx == 0 || slope == 0 {
		e.dy = maxS32
	} else if absSlope < 1024 {
		e.dy = quickInverse(absSlope)
	} else {
		e.dy = abs32(quickDiv(dy, dx))
	}
	return true
}

func (e *aedge) goY(y int32) {
	if y == e.y+fixed1 {
		e.x = e.x + e.dx
		e.y = y
	} else if y != e.y {
		e.x = e.upperX + fixedMul(e.dx, y-e.upperY)
		e.y = y
	}
}

func (e *aedge) goYShift(y int32, yShift uint) {
	e.y = y
	e.x += e.dx >> yShift
}

func (e *aedge) update() bool {
	if e.curveCount < 0 {
		return e.updateCubic()
	} else if e.curveCount > 0 {
		return e.updateQuadratic()
	}
	return false
}

func cheapDistance(dx, dy int32) int32 {
	dx = abs32(dx)
	dy = abs32(dy)
	if dx > dy {
		dx += dy >> 1
	} else {
		dx = dy + (dx >> 1)
	}
	return dx
}

func diffToShift(dx, dy int32, shiftAA uint) int32 {
	dist := cheapDistance(dx, dy)
	dist = (dist + (1 << (2 + shiftAA))) >> (3 + shiftAA)
	return (32 - clz32(uint32(dist))) >> 1
}

func fdot6ToFixedDiv2(v int32) int32 { return leftShift(v, 16-6-1) }

func (e *aedge) setQuadratic(pts []Point) bool {
	const scale = float32(1 << (defaultAccuracy + 6))
	x0, y0 := f2i(pts[0].X*scale), f2i(pts[0].Y*scale)
	x1, y1 := f2i(pts[1].X*scale), f2i(pts[1].Y*scale)
	x2, y2 := f2i(pts[2].X*scale), f2i(pts[2].Y*scale)
	winding := int8(1)
	if y0 > y2 {
		x0, x2 = x2, x0
		y0, y2 = y2, y0
		winding = -1
	}
	if fdot6Round(y0) == fdot6Round(y2) {
		return false
	}
	shift := diffToShift((leftShift(x1, 1)-x0-x2)>>2, (leftShift(y1, 1)-y0-y2)>>2, defaultAccuracy)
	if shift == 0 {
		shift = 1
	} else if shift > 6 {
		shift = 6
	}
	e.winding = winding
	e.edgeType = quadEdge
	e.curveCount = int8(1 << shift)
	e.curveShift = uint8(shift - 1)

	s := uint(shift)
	A := fdot6ToFixedDiv2(x0 - x1 - x1 + x2)
	B := fdot6ToFixed(x1 - x0)
	e.cx = fdot6ToFixed(x0)
	e.cdx = B + (A >> s)
	e.cddx = A >> (s - 1)

	A = fdot6ToFixedDiv2(y0 - y1 - y1 + y2)
	B = fdot6ToFixed(y1 - y0)
	e.cy = fdot6ToFixed(y0)
	e.cdy = B + (A >> s)
	e.cddy = A >> (s - 1)

	e.clastX = fdot6ToFixed(x2)
	e.clastY = fdot6ToFixed(y2)

	e.cx >>= defaultAccuracy
	e.cy >>= defaultAccuracy
	e.cdx >>= defaultAccuracy
	e.cdy >>= defaultAccuracy
	e.cddx >>= defaultAccuracy
	e.cddy >>= defaultAccuracy
	e.clastX >>= defaultAccuracy
	e.clastY >>= defaultAccuracy
	e.cy = snapY(e.cy)
	e.clastY = snapY(e.clastY)
	e.snappedX = e.cx
	e.snappedY = e.cy
	return e.updateQuadratic()
}

func (e *aedge) updateQuadratic() bool {
	success := false
	count := int32(e.curveCount)
	oldx, oldy := e.cx, e.cy
	dx, dy := e.cdx, e.cdy
	var newx, newy, newSnappedX, newSnappedY int32
	shift := uint(e.curveShift)
	for {
		var slope int32
		count--
		if count > 0 {
			newx = oldx + (dx >> shift)
			newy = oldy + (dy >> shift)
			if abs32(dy>>shift) >= fixed1*2 && int64(abs32(dy))<<6 > int64(abs32(dx)) {
				diffY := fixedToFDot6(newy - e.snappedY)
				if diffY != 0 {
					slope = quickDiv(fixedToFDot6(newx-e.snappedX), diffY)
				} else {
					slope = maxS32
				}
				newSnappedY = min32(e.clastY, fixedRoundToFixed(newy))
				newSnappedX = newx - fixedMul(slope, newy-newSnappedY)
			} else {
				newSnappedY = min32(e.clastY, snapY(newy))
				newSnappedX = newx
				diffY := fixedToFDot6(newSnappedY - e.snappedY)
				if diffY != 0 {
					slope = quickDiv(fixedToFDot6(newx-e.snappedX), diffY)
				} else {
					slope = maxS32
				}
			}
			dx += e.cddx
			dy += e.cddy
		} else {
			newx = e.clastX
			newy = e.clastY
			newSnappedY = newy
			newSnappedX = newx
			diffY := fixedToFDot6(newy - e.snappedY)
			if diffY != 0 {
				slope = quickDiv(fixedToFDot6(newx-e.snappedX), diffY)
			} else {
				slope = maxS32
			}
		}
		if slope < maxS32 {
			success = e.updateLine(e.snappedX, e.snappedY, newSnappedX, newSnappedY, slope)
		}
		oldx = newx
		oldy = newy
		if !(count > 0 && !success) {
			break
		}
	}
	e.cx = newx
	e.cy = newy
	e.cdx = dx
	e.cdy = dy
	e.snappedX = newSnappedX
	e.snappedY = newSnappedY
	e.curveCount = int8(count)
	return success
}

func cubicDeltaFromLine(a, b, c, d int32) int32 {
	oneThird := (a*8 - b*15 + 6*c + d) * 19 >> 9
	twoThird := (a + 6*b - c*15 + d*8) * 19 >> 9
	return max32(abs32(oneThird), abs32(twoThird))
}

func (e *aedge) setCubic(pts []Point) bool {
	const scale = float32(1 << (defaultAccuracy + 6))
	x0, y0 := f2i(pts[0].X*scale), f2i(pts[0].Y*scale)
	x1, y1 := f2i(pts[1].X*scale), f2i(pts[1].Y*scale)
	x2, y2 := f2i(pts[2].X*scale), f2i(pts[2].Y*scale)
	x3, y3 := f2i(pts[3].X*scale), f2i(pts[3].Y*scale)
	winding := int8(1)
	if y0 > y3 {
		x0, x3 = x3, x0
		x1, x2 = x2, x1
		y0, y3 = y3, y0
		y1, y2 = y2, y1
		winding = -1
	}
	if fdot6Round(y0) == fdot6Round(y3) {
		return false
	}
	shift := diffToShift(cubicDeltaFromLine(x0, x1, x2, x3), cubicDeltaFromLine(y0, y1, y2, y3), 2) + 1
	if shift > 6 {
		shift = 6
	}
	upShift := int32(6)
	downShift := shift + upShift - 10
	if downShift < 0 {
		downShift = 0
		upShift = 10 - shift
	}
	e.winding = winding
	e.edgeType = cubicEdge
	e.curveCount = int8(leftShift(-1, uint(shift)))
	e.curveShift = uint8(shift)
	e.toFixedShift = uint8(downShift)

	s, us := uint(shift), uint(upShift)
	B := leftShift(3*(x1-x0), us)
	C := leftShift(3*(x0-x1-x1+x2), us)
	D := leftShift(x3+3*(x1-x2)-x0, us)
	e.cx = fdot6ToFixed(x0)
	e.cdx = B + (C >> s) + (D >> (2 * s))
	e.cddx = int32(2*int64(C) + ((3 * int64(D)) >> (s - 1)))
	e.cdddx = int32((3 * int64(D)) >> (s - 1))

	B = leftShift(3*(y1-y0), us)
	C = leftShift(3*(y0-y1-y1+y2), us)
	D = leftShift(y3+3*(y1-y2)-y0, us)
	e.cy = fdot6ToFixed(y0)
	e.cdy = B + (C >> s) + (D >> (2 * s))
	e.cddy = int32(2*int64(C) + ((3 * int64(D)) >> (s - 1)))
	e.cdddy = int32((3 * int64(D)) >> (s - 1))

	e.clastX = fdot6ToFixed(x3)
	e.clastY = fdot6ToFixed(y3)

	e.cx >>= defaultAccuracy
	e.cy >>= defaultAccuracy
	e.cdx >>= defaultAccuracy
	e.cdy >>= defaultAccuracy
	e.cddx >>= defaultAccuracy
	e.cddy >>= defaultAccuracy
	e.cdddx >>= defaultAccuracy
	e.cdddy >>= defaultAccuracy
	e.clastX >>= defaultAccuracy
	e.clastY >>= defaultAccuracy
	e.cy = snapY(e.cy)
	e.snappedY = e.cy
	e.clastY = snapY(e.clastY)
	return e.updateCubic()
}

func (e *aedge) updateCubic() bool {
	var success bool
	count := int32(e.curveCount)
	oldx, oldy := e.cx, e.cy
	var newx, newy int32
	ddshift := uint(e.curveShift)
	dshift := uint(e.toFixedShift)
	for {
		count++
		if count < 0 {
			newx = oldx + (e.cdx >> dshift)
			e.cdx += e.cddx >> ddshift
			e.cddx += e.cdddx
			newy = oldy + (e.cdy >> dshift)
			e.cdy += e.cddy >> ddshift
			e.cddy += e.cdddy
		} else {
			newx = e.clastX
			newy = e.clastY
		}
		if newy < oldy {
			newy = oldy
		}
		newSnappedY := snapY(newy)
		if e.clastY < newSnappedY {
			newSnappedY = e.clastY
			count = 0
		}
		var slope int32
		if fixedToFDot6(newSnappedY-e.snappedY) == 0 {
			slope = maxS32
		} else {
			slope = fdot6Div(fixedToFDot6(newx-oldx), fixedToFDot6(newSnappedY-e.snappedY))
		}
		success = e.updateLine(oldx, e.snappedY, newx, newSnappedY, slope)
		oldx = newx
		oldy = newy
		e.snappedY = newSnappedY
		if !(count < 0 && !success) {
			break
		}
	}
	e.cx = newx
	e.cy = newy
	e.curveCount = int8(count)
	return success
}

func (e *aedge) quadKeepContinuous() {
	e.snappedX = e.x
	e.snappedY = e.y
}

func (e *aedge) cubicKeepContinuous() {
	e.cx = e.x
	e.snappedY = e.y
}
