package scan

// Analytic coverage of trapezoids between edges, as SkScan_AAAPath.cpp gives it.

const (
	maskKind = iota
	runKind
	safeRunKind
)

const (
	maskMaxWidth   = 32
	maskMaxStorage = 1024
)

type irect struct{ l, t, r, b int32 }

func (r irect) isEmpty() bool {
	w := int64(r.r) - int64(r.l)
	h := int64(r.b) - int64(r.t)
	if w <= 0 || h <= 0 {
		return true
	}
	return int64(int32(w|h)) != w|h
}

func (r irect) intersect(o irect) (irect, bool) {
	t := irect{max32(r.l, o.l), max32(r.t, o.t), min32(r.r, o.r), min32(r.b, o.b)}
	if t.isEmpty() {
		return r, false
	}
	return t, true
}

func (r irect) contains(o irect) bool {
	return !o.isEmpty() && !r.isEmpty() && r.l <= o.l && r.t <= o.t && r.r >= o.r && r.b >= o.b
}

// MaskSized says whether Skia fills a path whose pixels span w×h through
// a mask, which keeps its coverage within them, rather than in runs.
func MaskSized(w, h int32) bool { return maskCanHandle(irect{0, 0, w, h}) }

func maskCanHandle(r irect) bool {
	width := int64(r.r) - int64(r.l)
	if width > maskMaxWidth {
		return false
	}
	rb := (width + 3) &^ 3
	return rb*(int64(r.b)-int64(r.t)) <= maskMaxStorage
}

// adder is AdditiveBlitter: MaskAdditiveBlitter, RunBasedAdditiveBlitter or
// SafeRLEAdditiveBlitter depending on kind.
type adder struct {
	kind int
	real *a8

	// mask: pixel (x, y) is mask[1 + (y-mt)*mrb + (x-ml)].
	mask          []uint8
	ml, mt, mrb   int32
	mclip         irect
	maskRowY      int32
	maskRowOffset int

	// runs
	ar                      alphaRuns
	currY, width, left, top int32
	offsetX                 int32
}

func (b *adder) getRow(y int32) int {
	if y != b.maskRowY {
		b.maskRowY = y
		b.maskRowOffset = 1 + int((y-b.mt)*b.mrb-b.ml)
	}
	return b.maskRowOffset
}

func (b *adder) maskSet(i int, a uint8) {
	if uint(i) < uint(len(b.mask)) {
		b.mask[i] = a
	}
}

func (b *adder) maskAdd(i int, a uint8) {
	if uint(i) < uint(len(b.mask)) {
		b.mask[i] = catchOverflow(int32(b.mask[i]) + int32(a))
	}
}

func (b *adder) maskSafeAdd(i int, a uint8) {
	if uint(i) < uint(len(b.mask)) {
		v := int32(b.mask[i]) + int32(a)
		if v > 255 {
			v = 255
		}
		b.mask[i] = uint8(v)
	}
}

func snapAlpha(a uint8) uint8 {
	if a > 247 {
		return 0xFF
	}
	if a < 8 {
		return 0
	}
	return a
}

func (b *adder) flush() {
	if b.currY >= b.top {
		r := &b.ar
		for x := int32(0); x < b.width && r.runs[x] > 0; x += int32(r.runs[x]) {
			r.alpha[x] = snapAlpha(r.alpha[x])
		}
		if !r.empty() {
			b.real.blitAntiH(b.left, b.currY, r.alpha, r.runs)
			r.reset(b.width)
			b.offsetX = 0
		}
		b.currY = b.top - 1
	}
}

func (b *adder) checkY(y int32) {
	if y != b.currY {
		b.flush()
		b.currY = y
	}
}

func (b *adder) flushIfYChanged(y, nextY int32) {
	if b.kind != maskKind && fixedFloorToInt(y) != fixedFloorToInt(nextY) {
		b.flush()
	}
}

func (b *adder) addAlpha(a *uint8, d uint8) {
	if b.kind == safeRunKind {
		v := int32(*a) + int32(d)
		if v > 255 {
			v = 255
		}
		*a = uint8(v)
	} else {
		*a = catchOverflow(int32(*a) + int32(d))
	}
}

// blitAntiHArr is AdditiveBlitter::blitAntiH(x, y, antialias[], len) for the
// run based blitters.
func (b *adder) blitAntiHArr(x, y int32, aa []uint8, n int32) {
	b.checkY(y)
	x -= b.left
	if x < 0 {
		n += x
		aa = aa[-x:]
		x = 0
	}
	if n > b.width-x {
		n = b.width - x
	}
	if n <= 0 {
		return
	}
	if x < b.offsetX {
		b.offsetX = 0
	}
	r := &b.ar
	b.offsetX = r.add(x, 0, n, 0, 0, b.offsetX)
	for i := int32(0); i < n; {
		c := int32(r.runs[x+i])
		if c <= 0 {
			break
		}
		for j := int32(1); j < c; j++ {
			r.runs[x+i+j] = 1
			r.alpha[x+i+j] = r.alpha[x+i]
		}
		r.runs[x+i] = 1
		i += 1
	}
	for i := int32(0); i < n; i++ {
		b.addAlpha(&r.alpha[x+i], aa[i])
	}
}

func (b *adder) blitAntiH1(x, y int32, a uint8) {
	if b.kind == maskKind {
		b.maskAdd(b.getRow(y)+int(x), a)
		return
	}
	b.checkY(y)
	x -= b.left
	if x < b.offsetX {
		b.offsetX = 0
	}
	if x >= 0 && x+1 <= b.width {
		if b.kind == runKind {
			b.offsetX = b.ar.add(x, 0, 1, 0, a, b.offsetX)
		} else {
			b.offsetX = b.ar.add(x, 0, 1, 0, 0, b.offsetX)
			b.addAlpha(&b.ar.alpha[x], a)
		}
	}
}

func (b *adder) blitAntiHN(x, y, width int32, a uint8) {
	if b.kind == maskKind {
		row := b.getRow(y)
		for i := int32(0); i < width; i++ {
			b.maskAdd(row+int(x+i), a)
		}
		return
	}
	b.checkY(y)
	x -= b.left
	if x < b.offsetX {
		b.offsetX = 0
	}
	if x >= 0 && x+width <= b.width {
		if b.kind == runKind {
			b.offsetX = b.ar.add(x, 0, width, 0, a, b.offsetX)
		} else {
			b.offsetX = b.ar.add(x, 0, width, 0, 0, b.offsetX)
			for i := x; i < x+width; {
				b.addAlpha(&b.ar.alpha[i], a)
				n := int32(b.ar.runs[i])
				if n <= 0 {
					break
				}
				i += n
			}
		}
	}
}

// Real blitter calls: the mask blitter acts as its own real blitter.

func (b *adder) realBlitV(x, y, height int32, a uint8) {
	if b.kind != maskKind {
		b.real.blitV(x, y, height, a)
		return
	}
	if a == 0 {
		return
	}
	row := b.getRow(y)
	for i := int32(0); i < height; i++ {
		b.maskSet(row+int(x), a)
		row += int(b.mrb)
	}
}

func (b *adder) realBlitRect(x, y, width, height int32) {
	if b.kind != maskKind {
		b.real.blitRect(x, y, width, height)
		return
	}
	row := b.getRow(y)
	for i := int32(0); i < height; i++ {
		for j := int32(0); j < width; j++ {
			b.maskSet(row+int(x+j), 0xFF)
		}
		row += int(b.mrb)
	}
}

func (b *adder) realBlitAntiRect(x, y, width, height int32, la, ra uint8) {
	if b.kind != maskKind {
		b.real.blitAntiRect(x, y, width, height, la, ra)
		return
	}
	b.realBlitV(x, y, height, la)
	b.realBlitV(x+1+width, y, height, ra)
	b.realBlitRect(x+1, y, width, height)
}

func trapezoidToAlpha(l1, l2 int32) uint8 {
	area := (l1 + l2) / 2
	return uint8(area >> 8)
}

func partialTriangleToAlpha(a, b int32) uint8 {
	area := (a >> 11) * (a >> 11) * (b >> 11)
	return uint8((area >> 8) & 0xFF)
}

func partialAlphaFixed(alpha uint8, h int32) uint8 {
	return uint8(fixedRoundToInt(int32(alpha) * h))
}

func partialAlpha(alpha, full uint8) uint8 {
	return uint8((int32(alpha) * int32(full)) >> 8)
}

func fixedToAlpha(f int32) uint8 { return partialAlphaFixed(0xFF, f) }

func approximateIntersection(l1, r1, l2, r2 int32) int32 {
	if l1 > r1 {
		l1, r1 = r1, l1
	}
	if l2 > r2 {
		l2, r2 = r2, l2
	}
	return (max32(l1, l2) + min32(r1, r2)) / 2
}

func computeAlphaAboveLine(alphas []uint8, l, r, dY int32, full uint8) {
	R := fixedCeilToInt(r)
	if R == 0 {
		return
	} else if R == 1 {
		alphas[0] = partialAlpha(uint8(((R<<17)-l-r)>>9), full)
	} else {
		first := fixed1 - l
		last := r - ((R - 1) << 16)
		firstH := fixedMul(first, dY)
		alphas[0] = uint8(fixedMul(first, firstH) >> 9)
		alpha16 := satAdd(firstH, dY>>1)
		for i := int32(1); i < R-1; i++ {
			alphas[i] = uint8(alpha16 >> 8)
			alpha16 = satAdd(alpha16, dY)
		}
		alphas[R-1] = full - partialTriangleToAlpha(last, dY)
	}
}

func computeAlphaBelowLine(alphas []uint8, l, r, dY int32, full uint8) {
	R := fixedCeilToInt(r)
	if R == 0 {
		return
	} else if R == 1 {
		alphas[0] = partialAlpha(trapezoidToAlpha(l, r), full)
	} else {
		first := fixed1 - l
		last := r - ((R - 1) << 16)
		lastH := fixedMul(last, dY)
		alphas[R-1] = uint8(fixedMul(last, lastH) >> 9)
		alpha16 := satAdd(lastH, dY>>1)
		for i := R - 2; i > 0; i-- {
			alphas[i] = uint8((alpha16 >> 8) & 0xFF)
			alpha16 = satAdd(alpha16, dY)
		}
		alphas[0] = full - partialTriangleToAlpha(first, dY)
	}
}

// mrow is the mask row offset when the blitter is a mask blitter.

func (f *Filler) blitSingleAlpha(b *adder, y, x int32, alpha, full uint8, mrow int, noReal bool) {
	if b.kind == maskKind {
		if full == 0xFF && !noReal {
			b.maskSet(mrow+int(x), alpha)
		} else {
			b.maskSafeAdd(mrow+int(x), partialAlpha(alpha, full))
		}
		return
	}
	if full == 0xFF && !noReal {
		b.real.blitV(x, y, 1, alpha)
	} else {
		b.blitAntiH1(x, y, partialAlpha(alpha, full))
	}
}

func (f *Filler) blitTwoAlphas(b *adder, y, x int32, a1, a2, full uint8, mrow int, noReal bool) {
	if b.kind == maskKind {
		b.maskSafeAdd(mrow+int(x), a1)
		b.maskSafeAdd(mrow+int(x)+1, a2)
		return
	}
	if full == 0xFF && !noReal {
		b.real.blitAntiH2(x, y, a1, a2)
	} else {
		b.blitAntiH1(x, y, a1)
		b.blitAntiH1(x+1, y, a2)
	}
}

func (f *Filler) blitFullAlpha(b *adder, y, x, n int32, full uint8, mrow int, noReal bool) {
	if b.kind == maskKind {
		for i := int32(0); i < n; i++ {
			b.maskSafeAdd(mrow+int(x+i), full)
		}
		return
	}
	if full == 0xFF && !noReal {
		b.real.blitH(x, y, n)
	} else {
		b.blitAntiHN(x, y, n, full)
	}
}

func (f *Filler) blitAAATrapezoidRow(b *adder, y, ul, ur, ll, lr, lDY, rDY int32, full uint8, mrow int, noReal bool) {
	L, R := fixedFloorToInt(ul), fixedCeilToInt(lr)
	n := R - L
	if n == 1 {
		f.blitSingleAlpha(b, y, L, trapezoidToAlpha(ur-ul, lr-ll), full, mrow, noReal)
		return
	}
	if n <= 0 {
		return
	}
	if int(2*(n+1)) > len(f.trapAlpha) {
		f.trapAlpha = make([]uint8, 2*(n+1))
		f.trapRuns = make([]int16, n+1)
	}
	alphas := f.trapAlpha[:n+1]
	temp := f.trapAlpha[n+1 : 2*(n+1)]
	runs := f.trapRuns[:n+1]
	for i := int32(0); i < n; i++ {
		runs[i] = 1
		alphas[i] = full
	}
	runs[n] = 0

	uL := fixedFloorToInt(ul)
	lL := fixedCeilToInt(ll)
	if uL+2 == lL {
		first := intToFixed(uL) + fixed1 - ul
		second := ll - ul - first
		a1 := full - partialTriangleToAlpha(first, lDY)
		a2 := partialTriangleToAlpha(second, lDY)
		alphas[0] = sub0(alphas[0], a1)
		alphas[1] = sub0(alphas[1], a2)
	} else {
		computeAlphaBelowLine(temp[uL-L:], ul-intToFixed(uL), ll-intToFixed(uL), lDY, full)
		for i := uL; i < lL; i++ {
			alphas[i-L] = sub0(alphas[i-L], temp[i-L])
		}
	}

	uR := fixedFloorToInt(ur)
	lR := fixedCeilToInt(lr)
	if uR+2 == lR {
		first := intToFixed(uR) + fixed1 - ur
		second := lr - ur - first
		a1 := partialTriangleToAlpha(first, rDY)
		a2 := full - partialTriangleToAlpha(second, rDY)
		alphas[n-2] = sub0(alphas[n-2], a1)
		alphas[n-1] = sub0(alphas[n-1], a2)
	} else {
		computeAlphaAboveLine(temp[uR-L:], ur-intToFixed(uR), lr-intToFixed(uR), rDY, full)
		for i := uR; i < lR; i++ {
			alphas[i-L] = sub0(alphas[i-L], temp[i-L])
		}
	}

	if b.kind == maskKind {
		for i := int32(0); i < n; i++ {
			b.maskSafeAdd(mrow+int(L+i), alphas[i])
		}
	} else if full == 0xFF && !noReal {
		b.real.blitAntiH(L, y, alphas, runs)
	} else {
		b.blitAntiHArr(L, y, alphas, n)
	}
}

func sub0(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return 0
}

func (f *Filler) blitTrapezoidRow(b *adder, y, ul, ur, ll, lr, lDY, rDY int32, full uint8, mrow int, noReal bool) {
	if ul > ur {
		return
	}
	if ll > lr {
		ll = approximateIntersection(ul, ll, ur, lr)
		lr = ll
	}
	if ul == ur && ll == lr {
		return
	}
	if ul > ll {
		ul, ll = ll, ul
	}
	if ur > lr {
		ur, lr = lr, ur
	}
	joinLeft := fixedCeilToFixed(ll)
	joinRite := fixedFloorToFixed(ur)
	if joinLeft <= joinRite {
		if ul < joinLeft {
			n := fixedCeilToInt(joinLeft - ul)
			if n == 1 {
				f.blitSingleAlpha(b, y, ul>>16, trapezoidToAlpha(joinLeft-ul, joinLeft-ll), full, mrow, noReal)
			} else if n == 2 {
				first := joinLeft - fixed1 - ul
				second := ll - ul - first
				a1 := partialTriangleToAlpha(first, lDY)
				a2 := full - partialTriangleToAlpha(second, lDY)
				f.blitTwoAlphas(b, y, ul>>16, a1, a2, full, mrow, noReal)
			} else {
				f.blitAAATrapezoidRow(b, y, ul, joinLeft, ll, joinLeft, lDY, maxS32, full, mrow, noReal)
			}
		}
		if joinLeft < joinRite {
			f.blitFullAlpha(b, y, fixedFloorToInt(joinLeft), fixedFloorToInt(joinRite-joinLeft), full, mrow, noReal)
		}
		if lr > joinRite {
			n := fixedCeilToInt(lr - joinRite)
			if n == 1 {
				f.blitSingleAlpha(b, y, joinRite>>16, trapezoidToAlpha(ur-joinRite, lr-joinRite), full, mrow, noReal)
			} else if n == 2 {
				first := joinRite + fixed1 - ur
				second := lr - ur - first
				a1 := full - partialTriangleToAlpha(first, rDY)
				a2 := partialTriangleToAlpha(second, rDY)
				f.blitTwoAlphas(b, y, joinRite>>16, a1, a2, full, mrow, noReal)
			} else {
				f.blitAAATrapezoidRow(b, y, joinRite, ur, joinRite, lr, maxS32, rDY, full, mrow, noReal)
			}
		}
	} else {
		f.blitAAATrapezoidRow(b, y, ul, ur, ll, lr, lDY, rDY, full, mrow, noReal)
	}
}

func isSmoothEnough(this, next *aedge) bool {
	if this.curveCount < 0 {
		dd := uint(this.curveShift)
		return abs32(this.cdx)>>1 >= abs32(this.cddx)>>dd &&
			abs32(this.cdy)>>1 >= abs32(this.cddy)>>dd &&
			(this.cdy-(this.cddy>>dd))>>this.toFixedShift >= fixed1
	} else if this.curveCount > 0 {
		return abs32(this.cdx)>>1 >= abs32(this.cddx) &&
			abs32(this.cdy)>>1 >= abs32(this.cddy) &&
			(this.cdy-this.cddy)>>this.curveShift >= fixed1
	}
	return abs32(satSub(next.dx, this.dx)) <= fixed1 && next.lowerY-next.upperY >= fixed1
}

func isSmoothEnough3(leftE, riteE, currE *aedge, stopY int32) bool {
	if currE.upperY >= leftShift(stopY, 16) {
		return false
	}
	if leftE.lowerY+fixed1 < riteE.lowerY {
		return isSmoothEnough(leftE, currE)
	} else if leftE.lowerY > riteE.lowerY+fixed1 {
		return isSmoothEnough(riteE, currE)
	}
	nextCurrE := currE.next
	if nextCurrE.upperY >= stopY<<16 {
		return false
	}
	if nextCurrE.upperX < currE.upperX {
		currE, nextCurrE = nextCurrE, currE
	}
	return isSmoothEnough(leftE, currE) && isSmoothEnough(riteE, nextCurrE)
}

func (f *Filler) walkConvexEdges(prevHead *aedge, b *adder, startY, stopY, leftBound, riteBound int32, isUsingMask bool) {
	leftE := prevHead.next
	riteE := leftE.next
	currE := riteE.next
	y := max32(leftE.upperY, riteE.upperY)
	mrow := 0

	for {
		for leftE.lowerY <= y {
			if !leftE.update() {
				if fixedFloorToInt(currE.upperY) >= stopY {
					return
				}
				leftE = currE
				currE = currE.next
			}
		}
		for riteE.lowerY <= y {
			if !riteE.update() {
				if fixedFloorToInt(currE.upperY) >= stopY {
					return
				}
				riteE = currE
				currE = currE.next
			}
		}
		if fixedFloorToInt(y) >= stopY {
			break
		}
		leftE.goY(y)
		riteE.goY(y)
		if leftE.x > riteE.x || (leftE.x == riteE.x && leftE.dx > riteE.dx) {
			leftE, riteE = riteE, leftE
		}
		localBot := min32(leftE.lowerY, riteE.lowerY)
		if isSmoothEnough3(leftE, riteE, currE, stopY) {
			localBot = fixedCeilToFixed(localBot)
		}
		localBot = min32(localBot, intToFixed(stopY))

		left := max32(leftBound, leftE.x)
		dLeft := leftE.dx
		rite := min32(riteBound, riteE.x)
		dRite := riteE.dx
		if dLeft|dRite == 0 {
			fullLeft := fixedCeilToInt(left)
			fullRite := fixedFloorToInt(rite)
			partialLeft := intToFixed(fullLeft) - left
			partialRite := rite - intToFixed(fullRite)
			fullTop := fixedCeilToInt(y)
			fullBot := fixedFloorToInt(localBot)
			partialTop := intToFixed(fullTop) - y
			partialBot := localBot - intToFixed(fullBot)
			if fullTop > fullBot {
				partialTop -= fixed1 - partialBot
				partialBot = 0
			}
			if fullRite >= fullLeft {
				if partialTop > 0 {
					if partialLeft > 0 {
						b.blitAntiH1(fullLeft-1, fullTop-1, fixedToAlpha(fixedMul(partialTop, partialLeft)))
					}
					b.blitAntiHN(fullLeft, fullTop-1, fullRite-fullLeft, fixedToAlpha(partialTop))
					if partialRite > 0 {
						b.blitAntiH1(fullRite, fullTop-1, fixedToAlpha(fixedMul(partialTop, partialRite)))
					}
					b.flushIfYChanged(y, y+partialTop)
				}
				if fullBot > fullTop && (fullRite > fullLeft || fixedToAlpha(partialLeft) > 0 || fixedToAlpha(partialRite) > 0) {
					b.realBlitAntiRect(fullLeft-1, fullTop, fullRite-fullLeft, fullBot-fullTop,
						fixedToAlpha(partialLeft), fixedToAlpha(partialRite))
				}
				if partialBot > 0 {
					if partialLeft > 0 {
						b.blitAntiH1(fullLeft-1, fullBot, fixedToAlpha(fixedMul(partialBot, partialLeft)))
					}
					b.blitAntiHN(fullLeft, fullBot, fullRite-fullLeft, fixedToAlpha(partialBot))
					if partialRite > 0 {
						b.blitAntiH1(fullRite, fullBot, fixedToAlpha(fixedMul(partialBot, partialRite)))
					}
				}
			} else {
				width := rite - left
				if width > 0 {
					if partialTop > 0 {
						b.blitAntiHN(fullLeft-1, fullTop-1, 1, fixedToAlpha(fixedMul(partialTop, width)))
						b.flushIfYChanged(y, y+partialTop)
					}
					if fullBot > fullTop {
						b.realBlitV(fullLeft-1, fullTop, fullBot-fullTop, fixedToAlpha(width))
					}
					if partialBot > 0 {
						b.blitAntiHN(fullLeft-1, fullBot, 1, fixedToAlpha(fixedMul(partialBot, width)))
					}
				}
			}
			y = localBot
		} else {
			const snapDigit = fixed1 >> 4
			const snapHalf = snapDigit >> 1
			const snapMask = -1 ^ (snapDigit - 1)
			left += snapHalf
			rite += snapHalf
			count := fixedCeilToInt(localBot) - fixedFloorToInt(y)
			if isUsingMask {
				mrow = b.getRow(y >> 16)
			}
			if count > 1 {
				if int32(uint32(y)&0xFFFF0000) != y {
					count--
					nextY := fixedCeilToFixed(y + 1)
					dY := nextY - y
					nextLeft := left + fixedMul(dLeft, dY)
					nextRite := rite + fixedMul(dRite, dY)
					f.blitTrapezoidRow(b, y>>16, left&snapMask, rite&snapMask, nextLeft&snapMask, nextRite&snapMask,
						leftE.dy, riteE.dy, partialAlphaFixed(0xFF, dY), mrow, false)
					b.flushIfYChanged(y, nextY)
					left, rite, y = nextLeft, nextRite, nextY
				}
				for count > 1 {
					count--
					if isUsingMask {
						mrow = b.getRow(y >> 16)
					}
					nextY, nextLeft, nextRite := y+fixed1, left+dLeft, rite+dRite
					f.blitTrapezoidRow(b, y>>16, left&snapMask, rite&snapMask, nextLeft&snapMask, nextRite&snapMask,
						leftE.dy, riteE.dy, 0xFF, mrow, false)
					b.flushIfYChanged(y, nextY)
					left, rite, y = nextLeft, nextRite, nextY
				}
			}
			if isUsingMask {
				mrow = b.getRow(y >> 16)
			}
			dY := localBot - y
			nextLeft := max32(left+fixedMul(dLeft, dY), leftBound+snapHalf)
			nextRite := min32(rite+fixedMul(dRite, dY), riteBound+snapHalf)
			f.blitTrapezoidRow(b, y>>16, left&snapMask, rite&snapMask, nextLeft&snapMask, nextRite&snapMask,
				leftE.dy, riteE.dy, partialAlphaFixed(0xFF, dY), mrow, false)
			b.flushIfYChanged(y, localBot)
			left, rite, y = nextLeft, nextRite, localBot
			left -= snapHalf
			rite -= snapHalf
		}
		leftE.x = left
		riteE.x = rite
		leftE.y = y
		riteE.y = y
	}
}

func updateNextNextY(y, nextY int32, nextNextY *int32) {
	if y > nextY && y < *nextNextY {
		*nextNextY = y
	}
}

func checkIntersection(e *aedge, nextY int32, nextNextY *int32) {
	if e.prev.prev != nil && e.prev.x+e.prev.dx > e.x+e.dx {
		*nextNextY = nextY + (fixed1 >> defaultAccuracy)
	}
}

func checkIntersectionFwd(e *aedge, nextY int32, nextNextY *int32) {
	if e.next.next != nil && e.x+e.dx > e.next.x+e.next.dx {
		*nextNextY = nextY + (fixed1 >> defaultAccuracy)
	}
}

func removeEdge(e *aedge) {
	e.prev.next = e.next
	e.next.prev = e.prev
}

func insertEdgeAfter(e, after *aedge) {
	e.prev = after
	e.next = after.next
	after.next.prev = e
	after.next = e
}

func backwardInsertEdgeBasedOnX(e *aedge) {
	x := e.x
	prev := e.prev
	for prev.prev != nil && prev.x > x {
		prev = prev.prev
	}
	if prev.next != e {
		removeEdge(e)
		insertEdgeAfter(e, prev)
	}
}

func backwardInsertStart(prev *aedge, x int32) *aedge {
	for prev.prev != nil && prev.x > x {
		prev = prev.prev
	}
	return prev
}

func insertNewEdges(newEdge *aedge, y int32, nextNextY *int32) {
	if newEdge.upperY > y {
		updateNextNextY(newEdge.upperY, y, nextNextY)
		return
	}
	prev := newEdge.prev
	if prev.x <= newEdge.x {
		for newEdge.upperY <= y {
			checkIntersection(newEdge, y, nextNextY)
			updateNextNextY(newEdge.lowerY, y, nextNextY)
			newEdge = newEdge.next
		}
		updateNextNextY(newEdge.upperY, y, nextNextY)
		return
	}
	start := backwardInsertStart(prev, newEdge.x)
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
		removeEdge(newEdge)
		insertEdgeAfter(newEdge, start)
	nextEdge:
		checkIntersection(newEdge, y, nextNextY)
		checkIntersectionFwd(newEdge, y, nextNextY)
		updateNextNextY(newEdge.lowerY, y, nextNextY)
		start = newEdge
		newEdge = next
		if !(newEdge.upperY <= y) {
			break
		}
	}
	updateNextNextY(newEdge.upperY, y, nextNextY)
}

func edgesTooClose(prev, next *aedge, lowerY int32) bool {
	return next != nil && prev != nil && next.upperY < lowerY && prev.x+fixed1 >= next.x-abs32(next.dx)
}

func edgesTooCloseRite(prevRite, ul, ll int32) bool {
	return prevRite > fixedFloorToInt(ul) || prevRite > fixedFloorToInt(ll)
}

func (f *Filler) walkEdges(prevHead, nextTail *aedge, evenOdd bool, b *adder, startY, stopY, leftClip, rightClip int32, isUsingMask, skipIntersect bool) {
	prevHead.x, prevHead.upperX = leftClip, leftClip
	nextTail.x, nextTail.upperX = rightClip, rightClip
	y := max32(prevHead.next.upperY, intToFixed(startY))
	nextNextY := int32(maxS32)
	{
		e := prevHead.next
		for ; e.upperY <= y; e = e.next {
			e.goY(y)
			updateNextNextY(e.lowerY, y, &nextNextY)
		}
		updateNextNextY(e.upperY, y, &nextNextY)
	}
	windingMask := int32(-1)
	if evenOdd {
		windingMask = 1
	}
	mrow := 0
	for {
		w := int32(0)
		inInterval := false
		prevX := prevHead.x
		nextY := min32(nextNextY, fixedCeilToFixed(y+1))
		currE := prevHead.next
		leftE := prevHead
		left := leftClip
		leftDY := int32(0)
		prevRite := fixedFloorToInt(leftClip)
		nextNextY = maxS32

		var yShift uint
		if (nextY-y)&(fixed1>>2) != 0 {
			yShift = 2
			nextY = y + (fixed1 >> 2)
		} else if (nextY-y)&(fixed1>>1) != 0 {
			yShift = 1
		}
		full := fixedToAlpha(nextY - y)
		if isUsingMask {
			mrow = b.getRow(fixedFloorToInt(y))
		}
		for currE.upperY <= y {
			w += int32(currE.winding)
			prevIn := inInterval
			inInterval = w&windingMask != 0
			isLeft := inInterval && !prevIn
			isRite := !inInterval && prevIn
			if isRite {
				rite := currE.x
				currE.goYShift(nextY, yShift)
				nextLeft := max32(leftClip, leftE.x)
				rite = min32(rightClip, rite)
				nextRite := min32(rightClip, currE.x)
				f.blitTrapezoidRow(b, y>>16, left, rite, nextLeft, nextRite, leftDY, currE.dy, full, mrow,
					f.RLE || full == 0xFF && (edgesTooCloseRite(prevRite, left, leftE.x) || edgesTooClose(currE, currE.next, nextY)))
				prevRite = fixedCeilToInt(max32(rite, currE.x))
			} else {
				if isLeft {
					left = max32(currE.x, leftClip)
					leftDY = currE.dy
					leftE = currE
				}
				currE.goYShift(nextY, yShift)
			}
			next := currE.next
			for currE.lowerY <= nextY {
				if currE.curveCount < 0 {
					currE.cubicKeepContinuous()
					if !currE.updateCubic() {
						break
					}
				} else if currE.curveCount > 0 {
					currE.quadKeepContinuous()
					if !currE.updateQuadratic() {
						break
					}
				} else {
					break
				}
			}
			if currE.lowerY <= nextY {
				removeEdge(currE)
			} else {
				updateNextNextY(currE.lowerY, nextY, &nextNextY)
				newX := currE.x
				if newX < prevX {
					backwardInsertEdgeBasedOnX(currE)
				} else {
					prevX = newX
				}
				if !skipIntersect {
					checkIntersection(currE, nextY, &nextNextY)
				}
			}
			currE = next
		}
		if inInterval {
			f.blitTrapezoidRow(b, y>>16, left, rightClip, max32(leftClip, leftE.x), rightClip, leftDY, 0, full, mrow,
				f.RLE || full == 0xFF && edgesTooClose(leftE.prev, leftE, nextY))
		}
		y = nextY
		if y >= intToFixed(stopY) {
			break
		}
		insertNewEdges(currE, y, &nextNextY)
	}
}
