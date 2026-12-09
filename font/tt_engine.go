package font

import "errors"

// The TrueType bytecode interpreter, giving what Skrifa 0.39's gives, which
// matches FreeType's v40 interpreter. Skia never runs it pedantically, so
// Skrifa's pedantic checks are left out: a pop from an empty stack gives 0
// and out of range CVT and storage accesses are ignored.

var (
	errTTEnd       = errors.New("font: TrueType hinting: unexpected end of bytecode")
	errTTOpcode    = errors.New("font: TrueType hinting: unhandled opcode")
	errTTDef       = errors.New("font: TrueType hinting: bad function or instruction definition")
	errTTStack     = errors.New("font: TrueType hinting: value stack overflow")
	errTTUnderflow = errors.New("font: TrueType hinting: value stack underflow")
	errTTCalls     = errors.New("font: TrueType hinting: call stack overflow or underflow")
	errTTPoint     = errors.New("font: TrueType hinting: point index out of bounds")
	errTTContour   = errors.New("font: TrueType hinting: contour index out of bounds")
	errTTCVT       = errors.New("font: TrueType hinting: CVT index out of bounds")
	errTTValue     = errors.New("font: TrueType hinting: invalid stack value")
	errTTDivide    = errors.New("font: TrueType hinting: divide by zero")
	errTTZone      = errors.New("font: TrueType hinting: invalid zone")
	errTTJump      = errors.New("font: TrueType hinting: invalid jump")
	errTTBudget    = errors.New("font: TrueType hinting: too many instructions executed")
)

// Programs, indexing ttEngine.code.
const (
	ttFont uint8 = iota
	ttControlValue
	ttGlyph
)

// ttDef is a function or instruction definition: a range of its
// program's bytecode.
type ttDef struct {
	start, end uint32
	key        int32
	program    uint8
	active     bool
}

func ttAllocate(defs []ttDef, key int32) (*ttDef, error) {
	ix := -1
	if key >= 0 && int(key) < len(defs) && (!defs[key].active || defs[key].key == key) {
		ix = int(key)
	} else {
		for i := len(defs) - 1; i >= 0; i-- {
			if defs[i].active {
				if defs[i].key == key {
					ix = i
					break
				}
			} else if ix < 0 {
				ix = i
			}
		}
		if ix < 0 {
			return nil, errTTDef
		}
	}
	defs[ix] = ttDef{key: key, active: true}
	return &defs[ix], nil
}

func ttLookup(defs []ttDef, key int32) (ttDef, error) {
	if key >= 0 && int(key) < len(defs) {
		if d := defs[key]; d.active && d.key == key {
			return d, nil
		}
	}
	for i := len(defs) - 1; i >= 0; i-- {
		if d := defs[i]; d.active && d.key == key {
			return d, nil
		}
	}
	return ttDef{}, errTTDef
}

// ttCow matches Skrifa's CowSlice: a glyph program reads the instance's CVT or
// storage until it first writes, which copies them into its own buffer.
type ttCow struct {
	data, mut []int32
	useMut    bool
}

func (c *ttCow) len() int {
	if c.useMut {
		return len(c.mut)
	}
	return len(c.data)
}

func (c *ttCow) get(i uint) (int32, error) {
	s := c.data
	if c.useMut {
		s = c.mut
	}
	if i >= uint(len(s)) {
		return 0, errTTCVT
	}
	return s[i], nil
}

func (c *ttCow) set(i uint, v int32) error {
	if !c.useMut {
		copy(c.mut, c.data)
		c.useMut = true
	}
	if i >= uint(len(c.mut)) {
		return errTTCVT
	}
	c.mut[i] = v
	return nil
}

type ttCall struct {
	caller uint8
	ret    int
	count  uint32
	def    ttDef
}

type ttIns struct {
	op    byte
	pc    int
	args  []byte
	words bool
}

// ttOpLens are the instructions' sizes in bytes; a negative size is
// NPUSHB's or NPUSHW's, whose count byte follows, times the operand size.
var ttOpLens = func() (t [256]int8) {
	for op := range t {
		switch {
		case op == 0x40:
			t[op] = -1
		case op == 0x41:
			t[op] = -2
		case op >= 0xB0 && op <= 0xB7:
			t[op] = int8(op-0xB0) + 2
		case op >= 0xB8 && op <= 0xBF:
			t[op] = 2*int8(op-0xB8) + 3
		default:
			t[op] = 1
		}
	}
	return t
}()

// ttEngine runs one program at a time over a graphics state, CVT, storage
// and value stack.
type ttEngine struct {
	code             [3][]byte
	initial, current uint8
	pc               int
	calls            [32]ttCall
	ncalls           int
	g                ttGraphics
	funcs, idefs     []ttDef
	defsMut          bool
	cvt, storage     ttCow
	stack            []int32
	sp               int
	limit            int
	backJumps        int
	loopCalls        int
	axes             int     // the font's variation axes, none if it is static
	coords           []int16 // its location, nil at the default
}

// decode reads the instruction at pc into ins, reporting false at the end
// of the current program.
func (e *ttEngine) decode(ins *ttIns) (bool, error) {
	code, pc := e.code[e.current], e.pc
	if uint(pc) >= uint(len(code)) {
		return false, nil
	}
	op := code[pc]
	*ins = ttIns{op: op, pc: pc}
	n := int(ttOpLens[op])
	if n == 1 {
		e.pc = pc + 1
		return true, nil
	}
	start := pc + 1
	if n < 0 {
		if pc+1 >= len(code) {
			return true, errTTEnd
		}
		n = -n*int(code[pc+1]) + 2
		start++
	}
	if next := pc + n; next > start {
		if next > len(code) {
			return true, errTTEnd
		}
		ins.args = code[start:next]
		ins.words = op == 0x41 || op >= 0xB8
	}
	e.pc = pc + n
	return true, nil
}

func (e *ttEngine) runProgram(p uint8) error {
	e.reset(p)
	var ins ttIns
	for count := 1; ; count++ {
		ok, err := e.decode(&ins)
		if !ok {
			return nil
		}
		if err != nil {
			return err
		}
		if err := e.dispatch(&ins); err != nil {
			return err
		}
		if count > 1_000_000 {
			return errTTBudget
		}
	}
}

func (e *ttEngine) reset(p uint8) {
	e.initial, e.current, e.pc, e.ncalls = p, p, 0, 0
	e.g.reset()
	e.backJumps, e.loopCalls = 0, 0
	switch p {
	case ttFont:
		if e.defsMut {
			clear(e.funcs)
			clear(e.idefs)
		}
	case ttControlValue:
		e.g.backCompat = false
	case ttGlyph:
		if e.g.instructControl&2 != 0 {
			e.g.ttRetained = ttDefaultRetained(e.g.scale, e.g.ppem)
		}
		// Chrome's target is smooth and does not preserve linear metrics.
		e.g.backCompat = e.g.instructControl&4 == 0
	}
}

func (e *ttEngine) pop() int32 {
	if e.sp == 0 {
		return 0
	}
	e.sp--
	return e.stack[e.sp]
}

func (e *ttEngine) push(v int32) error {
	if e.sp >= len(e.stack) {
		return errTTStack
	}
	e.stack[e.sp] = v
	e.sp++
	return nil
}

func (e *ttEngine) pushArgs(ins *ttIns) error {
	n := len(ins.args)
	if ins.words {
		n /= 2
	}
	if e.sp+n > len(e.stack) {
		return errTTStack
	}
	for i := range n {
		if ins.words {
			e.stack[e.sp+i] = int32(int16(be.Uint16(ins.args[2*i:])))
		} else {
			e.stack[e.sp+i] = int32(ins.args[i])
		}
	}
	e.sp += n
	return nil
}

func (e *ttEngine) binary(f func(a, b int32) int32) error {
	b := e.pop()
	return e.push(f(e.pop(), b))
}

func (e *ttEngine) unary(f func(a int32) int32) error {
	return e.push(f(e.pop()))
}

func ttBool(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

func (e *ttEngine) cindex(move bool) error {
	if e.sp == 0 {
		return errTTUnderflow
	}
	top := e.sp - 1
	ix := uint(e.stack[top])
	if ix > uint(top) {
		return errTTUnderflow
	}
	el := top - int(ix)
	if !move {
		e.stack[top] = e.stack[el]
		return nil
	}
	if top == 0 {
		return errTTUnderflow
	}
	v := e.stack[el]
	copy(e.stack[el:], e.stack[el+1:e.sp])
	e.stack[top-1] = v
	e.sp--
	return nil
}

func (e *ttEngine) jump(test bool) error {
	off := e.pop() - 1
	if !test {
		return nil
	}
	if off < 0 {
		if off == -1 {
			return errTTJump
		}
		e.backJumps++
		if e.backJumps > e.limit {
			return errTTBudget
		}
	}
	e.pc += int(off)
	return nil
}

func (e *ttEngine) nextOpcode() (byte, error) {
	var ins ttIns
	ok, err := e.decode(&ins)
	if !ok {
		return 0, errTTEnd
	}
	return ins.op, err
}

func (e *ttEngine) opIF() error {
	if e.pop() != 0 {
		return nil
	}
	for depth := 1; ; {
		op, err := e.nextOpcode()
		if err != nil {
			return err
		}
		switch op {
		case 0x58:
			depth++
		case 0x1B:
			if depth == 1 {
				return nil
			}
		case 0x59:
			depth--
			if depth == 0 {
				return nil
			}
		}
	}
}

func (e *ttEngine) opELSE() error {
	for depth := 1; depth != 0; {
		op, err := e.nextOpcode()
		if err != nil {
			return err
		}
		switch op {
		case 0x58:
			depth++
		case 0x59:
			depth--
		}
	}
	return nil
}

func (e *ttEngine) def(funcs bool, key int32) error {
	if e.initial == ttGlyph || !e.defsMut {
		return errTTDef
	}
	defs := e.idefs
	if funcs {
		defs = e.funcs
	}
	d, err := ttAllocate(defs, key)
	if err != nil {
		return err
	}
	start := e.pc
	var ins ttIns
	for {
		ok, err := e.decode(&ins)
		if !ok {
			return errTTEnd
		}
		if err != nil {
			return err
		}
		switch ins.op {
		case 0x2C, 0x89:
			return errTTDef
		case 0x2D:
			*d = ttDef{start: uint32(start), end: uint32(ins.pc + 1), key: key, program: e.current, active: true}
			return nil
		}
	}
}

func (e *ttEngine) call(funcs bool, count uint32, key int32) error {
	if count == 0 {
		return nil
	}
	defs := e.idefs
	if funcs {
		defs = e.funcs
	}
	d, err := ttLookup(defs, key)
	if err != nil {
		if !funcs {
			return errTTOpcode
		}
		return err
	}
	if e.ncalls == len(e.calls) {
		return errTTCalls
	}
	e.calls[e.ncalls] = ttCall{caller: e.current, ret: e.pc, count: count, def: d}
	e.ncalls++
	e.current = min(d.program, ttGlyph)
	e.pc = int(d.start)
	return nil
}

func (e *ttEngine) opENDF() error {
	if e.ncalls == 0 {
		return errTTCalls
	}
	c := &e.calls[e.ncalls-1]
	if c.count > 1 {
		c.count--
		e.pc = int(c.def.start)
		return nil
	}
	e.ncalls--
	e.current, e.pc = c.caller, c.ret
	return nil
}

func (e *ttEngine) dispatch(ins *ttIns) error {
	g := &e.g
	op := ins.op
	switch {
	case op >= 0xE0:
		return e.opMIRP(op)
	case op >= 0xC0:
		return e.opMDRP(op)
	}
	switch op {
	case 0x00, 0x01, 0x02, 0x03, 0x04, 0x05:
		x := int32(op&1) << 14
		y := x ^ 0x4000
		if op < 4 {
			g.pv, g.dpv = ahPoint{x, y}, ahPoint{x, y}
		}
		if op&2 == 0 {
			g.fv = ahPoint{x, y}
		}
		g.updateProjection()
	case 0x06, 0x07, 0x08, 0x09:
		i1, i2 := uint(e.pop()), uint(e.pop())
		p1, err := g.zones[g.zp1].point(i2)
		if err != nil {
			return err
		}
		p2, err := g.zones[g.zp2].point(i1)
		if err != nil {
			return err
		}
		v := ttLineVector(p1, p2, op&1 == 0)
		if op < 8 {
			g.pv, g.dpv = v, v
		} else {
			g.fv = v
		}
		g.updateProjection()
	case 0x0A, 0x0B:
		y, x := int32(int16(e.pop())), int32(int16(e.pop()))
		v := g.fv
		if op == 0x0A {
			v = g.pv
		}
		if x != 0 || y != 0 {
			v = ttNormalize14(x, y)
		}
		if op == 0x0A {
			g.pv, g.dpv = v, v
		} else {
			g.fv = v
		}
		g.updateProjection()
	case 0x0C, 0x0D:
		v := g.pv
		if op == 0x0D {
			v = g.fv
		}
		if err := e.push(v.x); err != nil {
			return err
		}
		return e.push(v.y)
	case 0x0E:
		g.fv = g.pv
		g.updateProjection()
	case 0x0F:
		return e.opISECT()
	case 0x10:
		g.rp0 = uint(e.pop())
	case 0x11:
		g.rp1 = uint(e.pop())
	case 0x12:
		g.rp2 = uint(e.pop())
	case 0x13, 0x14, 0x15, 0x16:
		n := e.pop()
		if n != 0 && n != 1 {
			return errTTZone
		}
		zp := uint8(n)
		switch op {
		case 0x13:
			g.zp0 = zp
		case 0x14:
			g.zp1 = zp
		case 0x15:
			g.zp2 = zp
		default:
			g.zp0, g.zp1, g.zp2 = zp, zp, zp
		}
	case 0x17:
		n := e.pop()
		if n < 0 {
			return errTTValue
		}
		g.loop = min(uint32(n), 0xFFFF)
	case 0x18:
		g.rs.mode = ttRoundGrid
	case 0x19:
		g.rs.mode = ttRoundHalfGrid
	case 0x1A:
		g.minDistance = e.pop()
	case 0x1B:
		return e.opELSE()
	case 0x1C:
		return e.jump(true)
	case 0x1D:
		g.cvtCutin = e.pop()
	case 0x1E:
		g.singleWidthCutin = e.pop()
	case 0x1F:
		g.singleWidth = ahFixedMul(e.pop(), g.scale)
	case 0x20:
		v := int32(0)
		if e.sp > 0 {
			v = e.stack[e.sp-1]
		}
		return e.push(v)
	case 0x21:
		e.pop()
	case 0x22:
		e.sp = 0
	case 0x23:
		a, b := e.pop(), e.pop()
		if err := e.push(a); err != nil {
			return err
		}
		return e.push(b)
	case 0x24:
		return e.push(int32(e.sp))
	case 0x25:
		return e.cindex(false)
	case 0x26:
		return e.cindex(true)
	case 0x27:
		return e.opAlignPts()
	case 0x29:
		return e.opUTP()
	case 0x2A:
		f, n := e.pop(), e.pop()
		if n <= 0 {
			return nil
		}
		e.loopCalls += int(n)
		if e.loopCalls > e.limit {
			return errTTBudget
		}
		return e.call(true, uint32(n), f)
	case 0x2B:
		return e.call(true, 1, e.pop())
	case 0x2C:
		return e.def(true, e.pop())
	case 0x2D:
		return e.opENDF()
	case 0x2E, 0x2F:
		return e.opMDAP(op)
	case 0x30, 0x31:
		return e.opIUP(op)
	case 0x32, 0x33:
		return e.opSHP(op)
	case 0x34, 0x35:
		return e.opSHC(op)
	case 0x36, 0x37:
		return e.opSHZ(op)
	case 0x38:
		return e.opSHPIX()
	case 0x39:
		return e.opIP()
	case 0x3A, 0x3B:
		return e.opMSIRP(op)
	case 0x3C:
		return e.opAlignRP()
	case 0x3D:
		g.rs.mode = ttRoundDoubleGrid
	case 0x3E, 0x3F:
		return e.opMIAP(op)
	case 0x40, 0x41, 0xB0, 0xB1, 0xB2, 0xB3, 0xB4, 0xB5, 0xB6, 0xB7, 0xB8, 0xB9, 0xBA, 0xBB, 0xBC, 0xBD, 0xBE, 0xBF:
		return e.pushArgs(ins)
	case 0x42:
		v := e.pop()
		e.storage.set(uint(e.pop()), v)
	case 0x43:
		v, err := e.storage.get(uint(e.pop()))
		if err != nil {
			v = 0
		}
		return e.push(v)
	case 0x44:
		v := e.pop()
		e.cvt.set(uint(e.pop()), v)
	case 0x45:
		v, err := e.cvt.get(uint(e.pop()))
		if err != nil {
			v = 0
		}
		return e.push(v)
	case 0x46, 0x47:
		return e.opGC(op)
	case 0x48:
		return e.opSCFS()
	case 0x49, 0x4A:
		return e.opMD(op)
	case 0x4B:
		return e.push(g.ppem)
	case 0x4C:
		return e.push(g.ppem * 64)
	case 0x4D:
		g.autoFlip = true
	case 0x4E:
		g.autoFlip = false
	case 0x4F:
		e.pop()
	case 0x50:
		return e.binary(func(a, b int32) int32 { return ttBool(a < b) })
	case 0x51:
		return e.binary(func(a, b int32) int32 { return ttBool(a <= b) })
	case 0x52:
		return e.binary(func(a, b int32) int32 { return ttBool(a > b) })
	case 0x53:
		return e.binary(func(a, b int32) int32 { return ttBool(a >= b) })
	case 0x54:
		return e.binary(func(a, b int32) int32 { return ttBool(a == b) })
	case 0x55:
		return e.binary(func(a, b int32) int32 { return ttBool(a != b) })
	case 0x56:
		return e.unary(func(a int32) int32 { return ttBool(g.rs.round(a)&127 == 64) })
	case 0x57:
		return e.unary(func(a int32) int32 { return ttBool(g.rs.round(a)&127 == 0) })
	case 0x58:
		return e.opIF()
	case 0x59:
	case 0x5A:
		return e.binary(func(a, b int32) int32 { return ttBool(a != 0 && b != 0) })
	case 0x5B:
		return e.binary(func(a, b int32) int32 { return ttBool(a != 0 || b != 0) })
	case 0x5C:
		return e.unary(func(a int32) int32 { return ttBool(a == 0) })
	case 0x5D, 0x71, 0x72:
		return e.opDeltaP(op)
	case 0x5E:
		g.deltaBase = uint16(e.pop())
	case 0x5F:
		n := e.pop()
		if uint32(n) > 6 {
			return errTTValue
		}
		g.deltaShift = uint16(n)
	case 0x60:
		return e.binary(func(a, b int32) int32 { return a + b })
	case 0x61:
		return e.binary(func(a, b int32) int32 { return a - b })
	case 0x62:
		b, a := e.pop(), e.pop()
		if b == 0 {
			return errTTDivide
		}
		return e.push(ttMulDivNoRound(a, 64, b))
	case 0x63:
		return e.binary(func(a, b int32) int32 { return ttMulDiv(a, b, 64) })
	case 0x64:
		return e.unary(ahAbs)
	case 0x65:
		return e.unary(func(a int32) int32 { return -a })
	case 0x66:
		return e.unary(ttFloor)
	case 0x67:
		return e.unary(ttCeil)
	case 0x68, 0x69, 0x6A, 0x6B:
		return e.unary(g.rs.round)
	case 0x6C, 0x6D, 0x6E, 0x6F:
	case 0x70:
		v := e.pop()
		e.cvt.set(uint(e.pop()), ahFixedMul(v, g.scale))
	case 0x73, 0x74, 0x75:
		return e.opDeltaC(op)
	case 0x76, 0x77:
		period := int32(0x4000)
		g.rs.mode = ttRoundSuper
		if op == 0x77 {
			period, g.rs.mode = 0x2D41, ttRoundSuper45
		}
		g.rs.superRound(period, e.pop())
	case 0x78:
		return e.jump(e.pop() != 0)
	case 0x79:
		return e.jump(e.pop() == 0)
	case 0x7A:
		g.rs.mode = ttRoundOff
	case 0x7C:
		g.rs.mode = ttRoundUpToGrid
	case 0x7D:
		g.rs.mode = ttRoundDownToGrid
	case 0x7E:
		e.pop()
	case 0x7F:
	case 0x80:
		return e.opFlipPt()
	case 0x81, 0x82:
		return e.opFlipRange(op == 0x81)
	case 0x85:
		e.opScanCtrl(e.pop())
	case 0x86, 0x87:
		return e.opSDPVTL(op)
	case 0x88:
		sel := e.pop()
		r := ttGetInfo(sel)
		if sel&(1<<3) != 0 && e.axes != 0 {
			r |= 1 << 10
		}
		return e.push(r)
	case 0x89:
		return e.def(false, e.pop())
	case 0x8A:
		a, b, c := e.pop(), e.pop(), e.pop()
		if err := e.push(b); err != nil {
			return err
		}
		if err := e.push(a); err != nil {
			return err
		}
		return e.push(c)
	case 0x8B:
		return e.binary(func(a, b int32) int32 { return max(a, b) })
	case 0x8C:
		return e.binary(func(a, b int32) int32 { return min(a, b) })
	case 0x8D:
		g.scanType = e.pop() & 0xFFFF
	case 0x8E:
		e.opInstCtrl()
	case 0x91:
		if e.axes == 0 {
			return e.call(false, 1, int32(op))
		}
		for i := range e.axes {
			var c int32
			if i < len(e.coords) {
				c = int32(e.coords[i])
			}
			if err := e.push(c); err != nil {
				return err
			}
		}
	case 0x92:
		if e.axes == 0 {
			return e.call(false, 1, int32(op))
		}
		return e.push(17)
	default:
		return e.call(false, 1, int32(op))
	}
	return nil
}

func ttLineVector(p1, p2 ahPoint, parallel bool) ahPoint {
	a, b := p1.x-p2.x, p1.y-p2.y
	if a == 0 && b == 0 {
		a = 0x4000
	} else if !parallel {
		a, b = -b, a
	}
	return ttNormalize14(a, b)
}

func (e *ttEngine) opSDPVTL(op byte) error {
	g := &e.g
	i1, i2 := uint(e.pop()), uint(e.pop())
	z1, z2 := &g.zones[g.zp1], &g.zones[g.zp2]
	parallel := op&1 == 0
	p1, err := z1.orig(i2)
	if err != nil {
		return err
	}
	p2, err := z2.orig(i1)
	if err != nil {
		return err
	}
	g.dpv = ttLineVector(p1, p2, parallel)
	if p1, err = z1.point(i2); err != nil {
		return err
	}
	if p2, err = z2.point(i1); err != nil {
		return err
	}
	g.pv = ttLineVector(p1, p2, parallel)
	g.updateProjection()
	return nil
}

func (r *ttRoundState) superRound(gridPeriod, sel int32) {
	var period int32
	switch sel & 0xC0 {
	case 0:
		period = gridPeriod / 2
	case 0x80:
		period = gridPeriod * 2
	default:
		period = gridPeriod
	}
	var phase int32
	switch sel & 0x30 {
	case 0x10:
		phase = period / 4
	case 0x20:
		phase = period / 2
	case 0x30:
		phase = period * 3 / 4
	}
	threshold := period - 1
	if sel&0x0F != 0 {
		threshold = (sel&0x0F - 4) * period / 8
	}
	r.period, r.phase, r.threshold = period>>8, phase>>8, threshold>>8
}

func (e *ttEngine) opInstCtrl() {
	sel, v := uint32(e.pop()), uint32(e.pop())
	if sel < 1 || sel > 3 {
		return
	}
	flag := uint32(1) << (sel - 1)
	if v != 0 && v != flag {
		return
	}
	switch {
	case e.initial == ttControlValue:
		e.g.instructControl &^= uint8(flag)
		e.g.instructControl |= uint8(v)
	case e.initial == ttGlyph && sel == 3:
		e.g.backCompat = v != 4
	}
}

func (e *ttEngine) opScanCtrl(n int32) {
	g := &e.g
	switch t := n & 0xFF; t {
	case 0xFF:
		g.scanControl = true
	case 0:
		g.scanControl = false
	default:
		if n&0x100 != 0 && g.ppem <= t {
			g.scanControl = true
		}
		if n&0x200 != 0 && g.isRotated {
			g.scanControl = true
		}
		if n&0x400 != 0 && g.isStretched {
			g.scanControl = true
		}
		if n&0x800 != 0 && g.ppem > t {
			g.scanControl = false
		}
		if n&0x1000 != 0 && g.isRotated {
			g.scanControl = false
		}
		if n&0x2000 != 0 && g.isStretched {
			g.scanControl = false
		}
	}
}

// ttGetInfo answers GETINFO for Chrome's target: smooth, in the LCD mode
// Skia asks Skrifa for when it fully hints LCD text, so not grayscale
// ClearType; symmetric rendering; and an unrotated, unstretched, static
// face.
func ttGetInfo(sel int32) int32 {
	var r int32
	if sel&1 != 0 {
		r = 40
	}
	if sel&(1<<6) != 0 {
		r |= 1 << 13
	}
	if sel&(1<<10) != 0 {
		r |= 1 << 17
	}
	if sel&(1<<11) != 0 {
		r |= 1 << 18
	}
	return r
}

func (e *ttEngine) opGC(op byte) error {
	g := &e.g
	p := uint(e.pop())
	if !g.inBounds(g.zp2, p) {
		return e.push(0)
	}
	z := &g.zones[g.zp2]
	var v int32
	if op&1 != 0 {
		o, err := z.orig(p)
		if err != nil {
			return err
		}
		v = g.dualProject(o, ahPoint{})
	} else {
		pt, err := z.point(p)
		if err != nil {
			return err
		}
		v = g.project(pt, ahPoint{})
	}
	return e.push(v)
}

func (e *ttEngine) opSCFS() error {
	g := &e.g
	v := e.pop()
	p := uint(e.pop())
	pt, err := g.zones[g.zp2].point(p)
	if err != nil {
		return err
	}
	if err := g.movePoint(g.zp2, p, v-g.project(pt, ahPoint{})); err != nil {
		return err
	}
	if g.zp2 == 0 {
		z := &g.zones[0]
		if p >= uint(len(z.original)) {
			return errTTPoint
		}
		z.original[p] = z.points[p]
	}
	return nil
}

func (e *ttEngine) opMD(op byte) error {
	g := &e.g
	p1, p2 := uint(e.pop()), uint(e.pop())
	if !g.inBounds(g.zp0, p2) || !g.inBounds(g.zp1, p1) {
		return e.push(0)
	}
	z0, z1 := &g.zones[g.zp0], &g.zones[g.zp1]
	var d int32
	switch {
	case op&1 != 0:
		a, err := z0.point(p2)
		if err != nil {
			return err
		}
		b, err := z1.point(p1)
		if err != nil {
			return err
		}
		d = g.project(a, b)
	case g.zp0 == 0 || g.zp1 == 0:
		a, err := z0.orig(p2)
		if err != nil {
			return err
		}
		b, err := z1.orig(p1)
		if err != nil {
			return err
		}
		d = g.dualProject(a, b)
	default:
		d = ahFixedMul(g.dualProject(z0.unscaledAt(p2), z1.unscaledAt(p1)), g.unscaledToPixels())
	}
	return e.push(d)
}

func ttDeltaBias(op byte, base uint16) uint32 {
	switch op {
	case 0x71, 0x74:
		return 16 + uint32(base)
	case 0x72, 0x75:
		return 32 + uint32(base)
	}
	return uint32(base)
}

func (e *ttEngine) deltaCount() int {
	n := e.pop()
	return min(int(max(n, 0)), e.sp/2)
}

func (e *ttEngine) opDeltaP(op byte) error {
	g := &e.g
	ppem := uint32(g.ppem)
	count := uint(len(g.zones[g.zp0].points))
	n := e.deltaCount()
	bias := ttDeltaBias(op, g.deltaBase)
	backCompat := g.backCompat
	didIUP := g.didIUPX && g.didIUPY
	for range n {
		p := uint(e.pop())
		b := e.pop()
		if p >= count {
			continue
		}
		if ppem != (uint32(b)&0xF0)>>4+bias {
			continue
		}
		b = b&0xF - 8
		if b >= 0 {
			b++
		}
		b *= 1 << (6 - g.deltaShift)
		if backCompat {
			if didIUP {
				continue
			}
			if !(g.isComposite && g.fv.y != 0) {
				t, err := g.zones[g.zp0].isTouched(p, ttAxisY)
				if err != nil {
					return err
				}
				if !t {
					continue
				}
			}
		}
		if err := g.movePoint(g.zp0, p, b); err != nil {
			return err
		}
	}
	return nil
}

func (e *ttEngine) opDeltaC(op byte) error {
	g := &e.g
	ppem := uint32(g.ppem)
	n := e.deltaCount()
	bias := ttDeltaBias(op, g.deltaBase)
	for range n {
		c := uint(e.pop())
		b := e.pop()
		if ppem != (uint32(b)&0xF0)>>4+bias {
			continue
		}
		b = b&0xF - 8
		if b >= 0 {
			b++
		}
		b *= 1 << (6 - g.deltaShift)
		v, err := e.cvt.get(c)
		if err != nil {
			return err
		}
		if err := e.cvt.set(c, v+b); err != nil {
			return err
		}
	}
	return nil
}
