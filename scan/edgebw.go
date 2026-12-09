package scan

// The aliased filler Skia falls back to when coordinates are too large for
// the analytic one, filling as SkEdge, SkBasicEdgeBuilder and
// SkScan::FillPath do.

type bedge struct {
	next, prev *bedge

	x, dxdy        int32
	firstY, lastY  int32
	edgeType       int8
	winding        int8
	segmentCount   uint8
	curveShift     uint8
	toFixedShift   uint8
	cx, cy         int32
	cdx, cdy       int32
	cddx, cddy     int32
	cdddx, cdddy   int32
	clastX, clastY int32
}

func (e *bedge) setLine(p0, p1 Point) bool {
	x0, y0 := f2i(p0.X*64), f2i(p0.Y*64)
	x1, y1 := f2i(p1.X*64), f2i(p1.Y*64)
	winding := int8(1)
	if y0 > y1 {
		x0, x1 = x1, x0
		y0, y1 = y1, y0
		winding = -1
	}
	top, bot := fdot6Round(y0), fdot6Round(y1)
	if top == bot {
		return false
	}
	slope := fdot6Div(x1-x0, y1-y0)
	dy := leftShift(top, 6) + 32 - y0
	e.x = fdot6ToFixed(x0 + fixedMul(slope, dy))
	e.dxdy = slope
	e.firstY = top
	e.lastY = bot - 1
	e.edgeType = lineEdge
	e.segmentCount = 0
	e.winding = winding
	e.curveShift = 0
	return true
}

func (e *bedge) updateLine(xs, ys, xe, ye int32) bool {
	y0, y1 := fixedToFDot6(ys), fixedToFDot6(ye)
	top, bot := fdot6Round(y0), fdot6Round(y1)
	if top == bot {
		return false
	}
	x0, x1 := fixedToFDot6(xs), fixedToFDot6(xe)
	slope := fdot6Div(x1-x0, y1-y0)
	dy := leftShift(top, 6) + 32 - y0
	e.x = fdot6ToFixed(x0 + fixedMul(slope, dy))
	e.dxdy = slope
	e.firstY = top
	e.lastY = bot - 1
	return true
}

func diffToSteps(dx, dy int32, accuracy uint) int32 {
	dx, dy = abs32(dx), abs32(dy)
	var dist int32
	if dx > dy {
		dist = dx + dy/2
	} else {
		dist = dy + dx/2
	}
	dist = (dist + (1 << (2 + accuracy))) >> (3 + accuracy)
	return (32 - clz32(uint32(dist))) >> 1
}

func (e *bedge) setQuadratic(pts []Point) bool {
	x0, y0 := f2i(pts[0].X*64), f2i(pts[0].Y*64)
	x1, y1 := f2i(pts[1].X*64), f2i(pts[1].Y*64)
	x2, y2 := f2i(pts[2].X*64), f2i(pts[2].Y*64)
	winding := int8(1)
	if y0 > y2 {
		x0, x2 = x2, x0
		y0, y2 = y2, y0
		winding = -1
	}
	if fdot6Round(y0) == fdot6Round(y2) {
		return false
	}
	shift := diffToSteps((2*x1-x0-x2)>>2, (2*y1-y0-y2)>>2, 0)
	if shift == 0 {
		shift = 1
	} else if shift > 6 {
		shift = 6
	}
	s := uint(shift)
	e.winding = winding
	e.edgeType = quadEdge
	e.segmentCount = uint8(1 << s)
	e.curveShift = uint8(shift - 1)

	A := fdot6ToFixedDiv2(x0 - x1 - x1 + x2)
	B := fdot6ToFixed(x1 - x0)
	e.cdx = B + (A >> s)
	e.cddx = A >> (s - 1)
	A = fdot6ToFixedDiv2(y0 - y1 - y1 + y2)
	B = fdot6ToFixed(y1 - y0)
	e.cdy = B + (A >> s)
	e.cddy = A >> (s - 1)
	e.cx, e.cy = fdot6ToFixed(x0), fdot6ToFixed(y0)
	e.clastX, e.clastY = fdot6ToFixed(x2), fdot6ToFixed(y2)
	return e.nextQuad()
}

func (e *bedge) nextQuad() bool {
	var success bool
	count := int32(e.segmentCount)
	oldx, oldy := e.cx, e.cy
	dx, dy := e.cdx, e.cdy
	var newx, newy int32
	shift := uint(e.curveShift)
	for {
		count--
		if count > 0 {
			newx = oldx + (dx >> shift)
			dx += e.cddx
			newy = oldy + (dy >> shift)
			dy += e.cddy
		} else {
			newx, newy = e.clastX, e.clastY
		}
		success = e.updateLine(oldx, oldy, newx, newy)
		oldx, oldy = newx, newy
		if !(count > 0 && !success) {
			break
		}
	}
	e.cx, e.cy = newx, newy
	e.cdx, e.cdy = dx, dy
	e.segmentCount = uint8(count)
	return success
}

func (e *bedge) setCubic(pts []Point) bool {
	x0, y0 := f2i(pts[0].X*64), f2i(pts[0].Y*64)
	x1, y1 := f2i(pts[1].X*64), f2i(pts[1].Y*64)
	x2, y2 := f2i(pts[2].X*64), f2i(pts[2].Y*64)
	x3, y3 := f2i(pts[3].X*64), f2i(pts[3].Y*64)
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
	step := diffToSteps(cubicDeltaFromLine(x0, x1, x2, x3), cubicDeltaFromLine(y0, y1, y2, y3), 2) + 1
	if step > 6 {
		step = 6
	}
	up := int32(6)
	toFixed := step + up - 10
	if toFixed < 0 {
		toFixed = 0
		up = 10 - step
	}
	s, us := uint(step), uint(up)
	e.winding = winding
	e.edgeType = cubicEdge
	e.segmentCount = uint8(leftShift(1, s))
	e.curveShift = uint8(step)
	e.toFixedShift = uint8(toFixed)

	A := leftShift(x3+3*(x1-x2)-x0, us)
	B := leftShift(3*(x0-2*x1+x2), us)
	C := leftShift(3*(x1-x0), us)
	e.cdx = (A >> (2 * s)) + (B >> s) + C
	e.cddx = (3 * A >> (s - 1)) + 2*B
	e.cdddx = 3 * A >> (s - 1)
	A = leftShift(y3+3*(y1-y2)-y0, us)
	B = leftShift(3*(y0-2*y1+y2), us)
	C = leftShift(3*(y1-y0), us)
	e.cdy = (A >> (2 * s)) + (B >> s) + C
	e.cddy = (3 * A >> (s - 1)) + 2*B
	e.cdddy = 3 * A >> (s - 1)
	e.cx, e.cy = fdot6ToFixed(x0), fdot6ToFixed(y0)
	e.clastX, e.clastY = fdot6ToFixed(x3), fdot6ToFixed(y3)
	return e.nextCubic()
}

func (e *bedge) nextCubic() bool {
	var success bool
	count := int32(e.segmentCount)
	oldx, oldy := e.cx, e.cy
	var newx, newy int32
	step := uint(e.curveShift)
	toFixed := uint(e.toFixedShift)
	for {
		count--
		if count > 0 {
			newx = oldx + (e.cdx >> toFixed)
			e.cdx += e.cddx >> step
			e.cddx += e.cdddx
			newy = oldy + (e.cdy >> toFixed)
			e.cdy += e.cddy >> step
			e.cddy += e.cdddy
		} else {
			newx, newy = e.clastX, e.clastY
		}
		if newy < oldy {
			newy = oldy
		}
		success = e.updateLine(oldx, oldy, newx, newy)
		oldx, oldy = newx, newy
		if !(count > 0 && !success) {
			break
		}
	}
	e.cx, e.cy = newx, newy
	e.segmentCount = uint8(count)
	return success
}

func (e *bedge) nextSegment() bool {
	switch e.edgeType {
	case quadEdge:
		return e.nextQuad()
	case cubicEdge:
		return e.nextCubic()
	}
	return false
}

func bremoveEdge(e *bedge) {
	e.prev.next = e.next
	e.next.prev = e.prev
}

func binsertEdgeAfter(e, after *bedge) {
	e.prev = after
	e.next = after.next
	after.next.prev = e
	after.next = e
}

func bbackwardInsertEdgeBasedOnX(e *bedge) {
	x := e.x
	prev := e.prev
	for prev.prev != nil && prev.x > x {
		prev = prev.prev
	}
	if prev.next != e {
		bremoveEdge(e)
		binsertEdgeAfter(e, prev)
	}
}

func binsertNewEdges(newEdge *bedge, currY int32) {
	if newEdge.firstY != currY {
		return
	}
	prev := newEdge.prev
	if prev.x <= newEdge.x {
		return
	}
	start := prev
	for start.prev != nil && start.x > newEdge.x {
		start = start.prev
	}
	for {
		next := newEdge.next
		for {
			if start.next == newEdge {
				goto nextEdge
			}
			after := start.next
			if after.x >= newEdge.x {
				break
			}
			start = after
		}
		bremoveEdge(newEdge)
		binsertEdgeAfter(newEdge, start)
	nextEdge:
		start = newEdge
		newEdge = next
		if newEdge.firstY != currY {
			break
		}
	}
}

func bwalkEdges(prevHead *bedge, evenOdd bool, b *a8, startY, stopY, rightClip int32) {
	currY := startY
	windingMask := int32(-1)
	if evenOdd {
		windingMask = 1
	}
	for {
		w := int32(0)
		var left int32
		currE := prevHead.next
		prevX := prevHead.x
		for currE.firstY <= currY {
			x := fixedRoundToInt(currE.x)
			if w&windingMask == 0 {
				left = x
			}
			w += int32(currE.winding)
			if w&windingMask == 0 {
				if width := x - left; width > 0 {
					b.blitH(left, currY, width)
				}
			}
			next := currE.next
			if currE.lastY == currY {
				if currE.segmentCount != 0 && currE.nextSegment() {
					newX := currE.x
					if newX < prevX {
						bbackwardInsertEdgeBasedOnX(currE)
					} else {
						prevX = newX
					}
				} else {
					bremoveEdge(currE)
				}
			} else {
				newX := currE.x + currE.dxdy
				currE.x = newX
				if newX < prevX {
					bbackwardInsertEdgeBasedOnX(currE)
				} else {
					prevX = newX
				}
			}
			currE = next
		}
		if w&windingMask != 0 {
			if width := rightClip - left; width > 0 {
				b.blitH(left, currY, width)
			}
		}
		currY++
		if currY >= stopY {
			break
		}
		binsertNewEdges(currE, currY)
	}
}

func bupdateEdge(e *bedge, lastY int32) bool {
	if lastY != e.lastY {
		return true
	}
	if e.segmentCount == 0 {
		return false
	}
	return e.nextSegment()
}

func bwalkSimpleEdges(prevHead *bedge, b *a8, startY, stopY int32) {
	leftE := prevHead.next
	riteE := leftE.next
	currE := riteE.next
	localTop := max32(leftE.firstY, riteE.firstY)
	if localTop < startY {
		return
	}
	for localTop < stopY {
		localBot := min32(leftE.lastY, riteE.lastY)
		localBot = min32(localBot, stopY-1)
		if localTop > localBot {
			return
		}
		left, dLeft := leftE.x, leftE.dxdy
		rite, dRite := riteE.x, riteE.dxdy
		count := localBot - localTop
		if dLeft == 0 && dRite == 0 {
			L, R := fixedRoundToInt(left), fixedRoundToInt(rite)
			if L > R {
				L, R = R, L
			}
			if L < R {
				b.blitRect(L, localTop, R-L, count+1)
			}
			localTop = localBot + 1
		} else {
			for {
				L, R := fixedRoundToInt(left), fixedRoundToInt(rite)
				if L > R {
					L, R = R, L
				}
				if L < R {
					b.blitH(L, localTop, R-L)
				}
				left += dLeft
				rite += dRite
				localTop++
				count--
				if count < 0 {
					break
				}
			}
		}
		leftE.x = left
		riteE.x = rite
		if !bupdateEdge(leftE, localBot) {
			if currE.firstY >= stopY {
				return
			}
			leftE = currE
			currE = currE.next
			if leftE.firstY != localTop {
				return
			}
		}
		if !bupdateEdge(riteE, localBot) {
			if currE.firstY >= stopY {
				return
			}
			riteE = currE
			currE = currE.next
			if riteE.firstY != localTop {
				return
			}
		}
	}
}
